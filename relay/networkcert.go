//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/marrasen/kakel/internal/newfile"
	"github.com/marrasen/kakel/network"
)

// Replacing the network relay's certificate, as an admin kakel asks:
//
//  1. The admin kakel asks for a new certificate (PUT cert). The relay
//     makes one, keeps it beside its own as the next, and answers its
//     pin. It answers on it at once, so the kakel checks it works.
//  2. The kakel signs a roster version with the new pin in place of the
//     old, and pushes it.
//  3. The relay sees its newest roster pin the next certificate, not
//     its own: the next becomes its own, and its own the old one.
//  4. The old one still answers, so a kakel holding the roster before
//     fetches the new one with no question, until every kakel in the
//     roster has come in on the new one, or oldCertKeep has passed.
//     Then it answers no more, and connections made on it are cut.
//
// Nothing here can add a device or read a record: the pin only says
// which relay a kakel talks to, and the roster carrying it is signed.

// The files a replaced certificate leaves, beside NetworkKeyFile.
const (
	// NetworkNextKeyFile is a certificate made for an admin kakel to
	// pin, not pinned yet.
	NetworkNextKeyFile = "network_tls.next.pem"
	// NetworkOldKeyFile is the certificate the newest roster stopped
	// pinning, kept answering for a while, and oldUntilFile until when.
	NetworkOldKeyFile = "network_tls.old.pem"
	oldUntilFile      = "network_tls.old.json"
)

// oldCertKeep is how long a replaced certificate keeps answering at
// most, for a kakel that was away when it was replaced.
const oldCertKeep = 7 * 24 * time.Hour

// relayCert is one certificate the relay answers on: its key pair, its
// pin, and the TLS server name a kakel sends for it.
type relayCert struct {
	cert tls.Certificate
	pin  []byte
	name string
}

func newRelayCert(cert tls.Certificate, pin []byte) relayCert {
	return relayCert{cert: cert, pin: pin, name: NetworkServerName(pin)}
}

// oldCert is the certificate the newest roster stopped pinning: until
// when it answers, and the kakels seen on the new one since.
type oldCert struct {
	relayCert
	until time.Time
	seen  map[string]bool
}

// oldUntil is oldUntilFile.
type oldUntil struct {
	Until time.Time `json:"until"`
}

// NetCert is what PUT cert answers: the pin of the certificate made for
// the roster to pin next.
type NetCert struct {
	Pin []byte `json:"pin"`
}

// readCert reads a key pair kept in path, and false when there is none.
func readCert(path string) (relayCert, bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return relayCert{}, false, nil
	}
	if err != nil {
		return relayCert{}, false, err
	}
	cert, err := tls.X509KeyPair(b, b)
	if err != nil {
		return relayCert{}, false, fmt.Errorf("the network relay's key in %s: %w", path, err)
	}
	sum := sha256.Sum256(cert.Certificate[0])
	return newRelayCert(cert, sum[:]), true, nil
}

// readCerts reads the next and old certificates kept in dir, if any. An
// old one past its time is let go.
func readCerts(dir string, now time.Time) (next *relayCert, old *oldCert, err error) {
	if c, ok, err := readCert(filepath.Join(dir, NetworkNextKeyFile)); err != nil {
		return nil, nil, err
	} else if ok {
		next = &c
	}
	c, ok, err := readCert(filepath.Join(dir, NetworkOldKeyFile))
	if err != nil || !ok {
		return next, nil, err
	}
	var u oldUntil
	if b, err := os.ReadFile(filepath.Join(dir, oldUntilFile)); err == nil {
		_ = json.Unmarshal(b, &u)
	}
	if u.Until.IsZero() || !now.Before(u.Until) {
		dropOld(dir)
		return next, nil, nil
	}
	return next, &oldCert{relayCert: c, until: u.Until, seen: map[string]bool{}}, nil
}

// dropOld takes the old certificate's files away.
func dropOld(dir string) {
	_ = os.Remove(filepath.Join(dir, NetworkOldKeyFile))
	_ = os.Remove(filepath.Join(dir, oldUntilFile))
}

// certFor is the certificate a TLS hello naming name is answered with,
// and false for a name the relay does not answer to.
func (s *NetworkServer) certFor(name string) (*tls.Certificate, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g := s.gather; g != nil {
		return &g.cert.cert, name == g.cert.name
	}
	switch {
	case name == s.cur.name:
		return &s.cur.cert, true
	case s.next != nil && name == s.next.name:
		return &s.next.cert, true
	case s.old != nil && name == s.old.name && time.Now().Before(s.old.until):
		return &s.old.cert, true
	}
	return nil, false
}

// certAsked is the certificate whose pin asks says yes to, of those the
// relay answers on, or else its own.
func (s *NetworkServer) certAsked(asks func(pin []byte) bool) *tls.Certificate {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g := s.gather; g != nil {
		return &g.cert.cert
	}
	switch {
	case s.next != nil && asks(s.next.pin):
		return &s.next.cert
	case s.old != nil && time.Now().Before(s.old.until) && asks(s.old.pin):
		return &s.old.cert
	}
	return &s.cur.cert
}

// nextCertLocked is the certificate made for the roster to pin next:
// the one made already, or a new one.
func (s *NetworkServer) nextCertLocked() (relayCert, error) {
	if s.next != nil {
		return *s.next, nil
	}
	b, err := newNetworkCert()
	if err != nil {
		return relayCert{}, err
	}
	path := filepath.Join(s.dir, NetworkNextKeyFile)
	if err := newfile.Write(path, b, 0o600); err != nil {
		return relayCert{}, fmt.Errorf("keep the network relay's next key: %w", err)
	}
	c, ok, err := readCert(path)
	if err != nil || !ok {
		return relayCert{}, fmt.Errorf("read the network relay's next key back: %w", err)
	}
	s.next = &c
	return c, nil
}

// followPinLocked moves to the next certificate once the newest roster
// pins it in place of the relay's own: its own becomes the old one,
// still answering for a while (see the top of this file).
func (s *NetworkServer) followPinLocked(newest *network.Roster, now time.Time) {
	if newest == nil || s.next == nil {
		return
	}
	pins := func(pin []byte) bool {
		for _, rl := range newest.Relays {
			if bytes.Equal(rl.Pin, pin) {
				return true
			}
		}
		return false
	}
	if pins(s.cur.pin) || !pins(s.next.pin) {
		return
	}
	dir := s.dir
	until := now.Add(oldCertKeep)
	body, _ := json.Marshal(oldUntil{Until: until})
	// The old one first, so a crash between leaves the relay answering
	// on both, never on neither.
	if err := copyFile(networkKeyPath(dir), filepath.Join(dir, NetworkOldKeyFile)); err != nil {
		s.logf("network relay: keep the replaced certificate: %v", err)
	}
	if err := writeWhole(filepath.Join(dir, oldUntilFile), body); err != nil {
		s.logf("network relay: keep until when the replaced certificate answers: %v", err)
	}
	if err := os.Rename(filepath.Join(dir, NetworkNextKeyFile), networkKeyPath(dir)); err != nil {
		// In use all the same; after a restart the relay would answer
		// on the old one only, so say it loudly.
		s.logf("network relay: put the new certificate in place of %s: %v; it is lost when the relay restarts", NetworkKeyFile, err)
	}
	s.old = &oldCert{relayCert: s.cur, until: until, seen: map[string]bool{}}
	s.cur, s.next = *s.next, nil
	s.logf("network relay: the roster pins the new certificate %s; the old one answers until every kakel has come in on the new one, or %s",
		Fingerprint(s.cur.pin), until.Format("2006-01-02 15:04"))
}

// copyFile writes what is at from to to, in one step.
func copyFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return writeWhole(to, b)
}

// noteCertLocked notes that the device id came in naming name. Once
// every device in the newest roster has come in on the relay's own
// certificate, or the old one's time is up, the old one answers no more,
// and what was opened on it is cut.
func (s *NetworkServer) noteCertLocked(id, name string, now time.Time) {
	o := s.old
	if o == nil {
		return
	}
	if name == s.cur.name {
		o.seen[id] = true
	}
	newest := s.rosters.newest()
	all := newest != nil
	if all {
		for _, d := range newest.Devices {
			// A device that can't open the relay's door never sees the
			// new certificate, so it isn't waited for.
			if network.ReadsData(d) && !o.seen[d.ID] {
				all = false
				break
			}
		}
	}
	if !all && now.Before(o.until) {
		return
	}
	s.old = nil
	dropOld(s.dir)
	for lc := range s.live {
		if lc.name == o.name && lc.conn != nil {
			_ = lc.conn.Close()
		}
	}
	s.logf("network relay: the replaced certificate %s answers no more", Fingerprint(o.pin))
}

// serveCert makes the certificate an admin kakel will pin next.
func (s *NetworkServer) serveCert(w http.ResponseWriter, r *http.Request, c caller) {
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", "PUT")
		http.Error(w, "cert takes PUT", http.StatusMethodNotAllowed)
		return
	}
	if !c.isAdmin() {
		http.Error(w, "only an admin kakel replaces the relay's certificate", http.StatusForbidden)
		return
	}
	s.mu.Lock()
	next, err := s.nextCertLocked()
	s.mu.Unlock()
	if err != nil {
		s.logf("network relay: %v", err)
		answerJSON(w, http.StatusInternalServerError, NetRefused{Why: "the relay could not make a new certificate"})
		return
	}
	s.logf("network relay: made a new certificate %s for the roster to pin", Fingerprint(next.pin))
	answerJSON(w, http.StatusOK, NetCert{Pin: bytes.Clone(next.pin)})
}

// NewCert has the relay make a new certificate for the roster to pin in
// place of its own, and returns its pin. The relay answers on it at
// once. Only an admin kakel may.
func (c *NetworkClient) NewCert(ctx context.Context) ([]byte, error) {
	var out NetCert
	if _, err := c.do(ctx, http.MethodPut, netCert, nil, &out); err != nil {
		return nil, err
	}
	if len(out.Pin) != sha256.Size {
		return nil, fmt.Errorf("network relay %s: a garbled certificate pin", c.where())
	}
	return out.Pin, nil
}
