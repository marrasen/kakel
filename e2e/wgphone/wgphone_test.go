package wgphone

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/netstack"
	"golang.org/x/crypto/curve25519"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
)

// keyPair is a WireGuard private key and its public key.
func keyPair(t *testing.T) (priv, pub [32]byte) {
	t.Helper()
	if _, err := rand.Read(priv[:]); err != nil {
		t.Fatal(err)
	}
	p, err := curve25519.X25519(priv[:], curve25519.Basepoint)
	if err != nil {
		t.Fatal(err)
	}
	copy(pub[:], p)
	return priv, pub
}

func b64(k [32]byte) string { return base64.StdEncoding.EncodeToString(k[:]) }

// relay is a WireGuard end on 127.0.0.1, in user space as kakel's relay
// will be, taking one phone key. Its page at http://10.98.99.1/ says
// who asked.
func relay(t *testing.T, phone [32]byte) (pub [32]byte, port string) {
	t.Helper()
	priv, pub := keyPair(t)
	tun, tnet, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr("10.98.99.1")}, nil, 1280)
	if err != nil {
		t.Fatal(err)
	}
	dev := device.NewDevice(tun, conn.NewStdNetBind(), device.NewLogger(device.LogLevelError, "relay: "))
	t.Cleanup(dev.Close)
	if err := dev.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=0\npublic_key=%s\nallowed_ip=10.98.98.2/32\n",
		hex.EncodeToString(priv[:]), hex.EncodeToString(phone[:]))); err != nil {
		t.Fatal(err)
	}
	if err := dev.Up(); err != nil {
		t.Fatal(err)
	}
	got, err := dev.IpcGet()
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(got, "\n") {
		if v, ok := strings.CutPrefix(line, "listen_port="); ok {
			port = v
		}
	}
	l, err := tnet.ListenTCP(&net.TCPAddr{IP: net.IPv4(10, 98, 99, 1), Port: 80})
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		_, _ = fmt.Fprintf(w, "hello %s", host)
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return pub, port
}

// config is the text a QR code would hold for the phone key priv and
// the relay at port.
func config(priv, relay [32]byte, port string) string {
	return `[Interface]
PrivateKey = ` + b64(priv) + `
Address = 10.98.98.2/32
MTU = 1280

[Peer]
PublicKey = ` + b64(relay) + `
Endpoint = 127.0.0.1:` + port + `
AllowedIPs = 10.98.99.0/24
PersistentKeepalive = 25
`
}

// TestThroughTheTunnel turns a tunnel on from a config's text, has a
// handshake with the relay, and fetches the relay's page through it.
func TestThroughTheTunnel(t *testing.T) {
	priv, pub := keyPair(t)
	rpub, port := relay(t, pub)
	p, err := Up(config(priv, rpub, port))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.AwaitHandshake(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	r, err := p.HTTP(10 * time.Second).Get("http://10.98.99.1/")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Body.Close() }()
	b, err := io.ReadAll(r.Body)
	if err != nil || string(b) != "hello 10.98.98.2" {
		t.Fatalf("the page said %q, %v; want %q", b, err, "hello 10.98.98.2")
	}
}

// TestAKeyNotTaken has no handshake: the relay takes another key.
func TestAKeyNotTaken(t *testing.T) {
	_, pub := keyPair(t)
	rpub, port := relay(t, pub)
	other, _ := keyPair(t)
	p, err := Up(config(other, rpub, port))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.AwaitHandshake(time.Second); err == nil {
		t.Fatal("a handshake with a key the relay doesn't take")
	}
	if _, err := p.Dial("tcp", "10.98.99.1:80", time.Second); err == nil {
		t.Fatal("a connection through a tunnel with no handshake")
	}
}

// TestParse reads what the app reads, and refuses what it might read
// differently.
func TestParse(t *testing.T) {
	priv, pub := keyPair(t)
	good := config(priv, pub, "51820")
	c, err := Parse(good)
	if err != nil {
		t.Fatal(err)
	}
	if c.PrivateKey != priv || c.PublicKey != pub || c.Address != netip.MustParseAddr("10.98.98.2") ||
		c.MTU != 1280 || c.Endpoint != "127.0.0.1:51820" || c.Keepalive != 25 || c.DNS.IsValid() ||
		len(c.AllowedIPs) != 1 || c.AllowedIPs[0] != netip.MustParsePrefix("10.98.99.0/24") {
		t.Fatalf("read %+v", c)
	}
	named := strings.Replace(good, "MTU = 1280", "DNS = 10.98.99.1", 1)
	named = strings.Replace(named, "127.0.0.1:51820", "home.example.net:51820", 1)
	if c, err = Parse(named); err != nil || c.DNS != netip.MustParseAddr("10.98.99.1") || c.MTU != 1420 ||
		c.Endpoint != "home.example.net:51820" {
		t.Fatalf("with DNS and a host name: %+v, %v", c, err)
	}
	// Parse refuses only what kakel must never send. Some of these the
	// WireGuard app itself would take (a PresharedKey, an Address with
	// no /32); kakel's codes never hold them.
	for name, text := range map[string]string{
		"no endpoint":     strings.Replace(good, "Endpoint = 127.0.0.1:51820\n", "", 1),
		"no port":         strings.Replace(good, "127.0.0.1:51820", "127.0.0.1", 1),
		"a short key":     strings.Replace(good, b64(pub), "AAAA", 1),
		"a PresharedKey":  good + "PresharedKey = " + b64(pub) + "\n",
		"two peers":       good + "[Peer]\n",
		"no allowed IPs":  strings.Replace(good, "AllowedIPs = 10.98.99.0/24\n", "", 1),
		"no /32":          strings.Replace(good, "10.98.98.2/32", "10.98.98.2", 1),
		"another section": good + "[Other]\n",
	} {
		if _, err := Parse(text); err == nil {
			t.Errorf("%s: read", name)
		}
	}
}
