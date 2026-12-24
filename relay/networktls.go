//go:build !js

package relay

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/marrasen/kakel/internal/newfile"
)

// NetworkKeyFile is the file a network relay keeps its TLS key and
// certificate in, in its -dir. The roster pins the certificate, so the
// file outlives a wipe of the roster and the records.
const NetworkKeyFile = "network_tls.pem"

// fingerprintPrefix starts a pin as it is printed and typed.
const fingerprintPrefix = "SHA256:"

// Fingerprint is a relay certificate's pin as people see it: the way
// ssh names keys.
func Fingerprint(pin []byte) string {
	return fingerprintPrefix + base64.RawStdEncoding.EncodeToString(pin)
}

// ParseFingerprint reads a pin as Fingerprint writes it, with or without
// base64's padding.
func ParseFingerprint(s string) ([]byte, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "=")
	rest, ok := strings.CutPrefix(s, fingerprintPrefix)
	if !ok {
		return nil, errors.New("a hub's fingerprint starts with SHA256:")
	}
	pin, err := base64.RawStdEncoding.DecodeString(rest)
	if err != nil || len(pin) != sha256.Size {
		return nil, errors.New("that is not a hub's fingerprint; check it for typing mistakes")
	}
	return pin, nil
}

// NetworkServerName is the TLS server name a kakel sends to the network
// relay whose certificate has pin. The relay closes a connection that
// sends another without a byte, so a scanner learns only that a port is
// open. It ends in .invalid, which is never a name in the DNS.
func NetworkServerName(pin []byte) string {
	return "kakel-" + hex.EncodeToString(pin[:min(len(pin), 16)]) + ".invalid"
}

// networkCert is the relay's key and self-signed certificate, kept in
// path: made the first time and read back after.
func networkCert(path string) (tls.Certificate, []byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if b, err = newNetworkCert(); err != nil {
			return tls.Certificate{}, nil, err
		}
		if err := newfile.Write(path, b, 0o600); err != nil && !errors.Is(err, fs.ErrExist) {
			return tls.Certificate{}, nil, fmt.Errorf("keep the hub's key: %w", err)
		}
		// Another relay may have made one at the same moment: the one
		// on disk is the one.
		b, err = os.ReadFile(path)
	}
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("read the hub's key: %w", err)
	}
	cert, err := tls.X509KeyPair(b, b)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("the hub's key in %s: %w", path, err)
	}
	sum := sha256.Sum256(cert.Certificate[0])
	return cert, sum[:], nil
}

// newNetworkCert makes an ed25519 key and a certificate for it, as PEM.
func newNetworkCert() ([]byte, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := selfSigned(key, "kakel network relay")
	if err != nil {
		return nil, err
	}
	p8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	_ = pem.Encode(&out, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	_ = pem.Encode(&out, &pem.Block{Type: "PRIVATE KEY", Bytes: p8})
	return out.Bytes(), nil
}

// selfSigned is a certificate for key signed by itself. Nobody checks
// its dates or names: the relay is known by its pin, and a kakel by its
// key.
func selfSigned(key ed25519.PrivateKey, name string) ([]byte, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    time.Unix(0, 0),
		NotAfter:     time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	return x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
}

// keyCert is a TLS client certificate made from a device key, or an
// invite's enrolment key.
func keyCert(key ed25519.PrivateKey) (tls.Certificate, error) {
	der, err := selfSigned(key, "kakel")
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

// peerKey is the ed25519 key of the leaf certificate in raw, or nil.
func peerKey(raw [][]byte) ed25519.PublicKey {
	if len(raw) == 0 {
		return nil
	}
	c, err := x509.ParseCertificate(raw[0])
	if err != nil {
		return nil
	}
	k, _ := c.PublicKey.(ed25519.PublicKey)
	return k
}

// errMuted is what a connection says that may not write yet.
var errMuted = errors.New("hub: not a byte to a caller that has not named the hub")

// mutedConn writes nothing until it is let speak: until the caller's
// TLS hello has named the relay. So a caller that sends anything else,
// or the wrong name, gets no byte back, not even a TLS alert.
type mutedConn struct {
	net.Conn
	speak atomic.Bool
	// gone gives back the connection's place in its listener, once.
	gone sync.Once
	l    *mutedListener
}

func (c *mutedConn) Write(p []byte) (int, error) {
	if !c.speak.Load() {
		return 0, errMuted
	}
	return c.Conn.Write(p)
}

func (c *mutedConn) Close() error {
	c.gone.Do(func() { c.l.open.Add(-1) })
	return c.Conn.Close()
}

// mutedListener hands out TLS connections that stay silent until their
// hello names the relay, up to mostConns at once: one more is closed
// as it comes.
type mutedListener struct {
	net.Listener
	cfg  *tls.Config
	open atomic.Int64
}

func (l *mutedListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if l.open.Add(1) > mostConns {
			l.open.Add(-1)
			_ = c.Close()
			continue
		}
		return tls.Server(&mutedConn{Conn: c, l: l}, l.cfg), nil
	}
}

// serverTLS is the network relay's TLS: 1.3 only, the certificate
// certFor gives for the server name the hello names, a client
// certificate required, and allowed saying whose key may come in. A
// hello naming none of the relay's certificates closes the connection
// without a byte.
func serverTLS(certFor func(name string) (*tls.Certificate, bool), allowed func(ed25519.PublicKey) bool) *tls.Config {
	base := kakelsOnly(allowed)
	base.NextProtos = []string{"http/1.1"}
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			mc, ok := hello.Conn.(*mutedConn)
			cert, known := certFor(hello.ServerName)
			if !ok || !known {
				if ok {
					_ = mc.Close()
				}
				return nil, errMuted
			}
			mc.speak.Store(true)
			cfg := base.Clone()
			cfg.Certificates = []tls.Certificate{*cert}
			return cfg, nil
		},
	}
}

// kakelsOnly is TLS 1.3 that lets in who shows a key allowed takes, with
// no certificate of its own yet.
func kakelsOnly(allowed func(ed25519.PublicKey) bool) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		ClientAuth: tls.RequireAnyClientCert,
		// No resumed sessions: each connection shows its key again, and
		// VerifyConnection runs on every one.
		SessionTicketsDisabled: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			var raw [][]byte
			for _, c := range cs.PeerCertificates {
				raw = append(raw, c.Raw)
			}
			k := peerKey(raw)
			if k == nil || !allowed(k) {
				return errors.New("hub: that key is not one of this network's")
			}
			return nil
		},
	}
}

// clientTLS is how a kakel reaches the network relay pinned by pin, with
// key as its client certificate.
func clientTLS(pin []byte, key ed25519.PrivateKey) (*tls.Config, error) {
	cert, err := keyCert(key)
	if err != nil {
		return nil, err
	}
	pin = bytes.Clone(pin)
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		ServerName: NetworkServerName(pin),
		// The pin is the check: the certificate is self-signed.
		InsecureSkipVerify: true, //nolint:gosec // checked against the pin below
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("the hub showed no certificate")
			}
			sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
			if !bytes.Equal(sum[:], pin) {
				return fmt.Errorf("%w: the hub's fingerprint is %s, not the %s this network pins", ErrOtherHub, Fingerprint(sum[:]), Fingerprint(pin))
			}
			return nil
		},
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{"http/1.1"},
	}, nil
}

// ErrOtherHub says another hub than the one the roster pins answered where
// this one was looked for: as an old hub, still running where the hub's name
// leads.
var ErrOtherHub = errors.New("another hub answers there")

// networkKeyPath is where a relay with directory dir keeps its key.
func networkKeyPath(dir string) string { return filepath.Join(dir, NetworkKeyFile) }
