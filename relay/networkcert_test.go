//go:build !js

package relay

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// Only an admin kakel has the relay make a new certificate; the relay
// answers on it at once, moves to it once the roster pins it, keeps it
// after a restart, and lets the old one go once its time is up.
func TestTheRelayMovesToTheCertificateTheRosterPins(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	old := n.relay.Pin()
	if _, err := n.client(n.server.key).NewCert(ctx(t)); err == nil {
		t.Fatal("a server had the relay make a certificate")
	}
	pin, err := n.client(n.laptop.key).NewCert(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	again, err := n.client(n.laptop.key).NewCert(ctx(t))
	if err != nil || !bytes.Equal(again, pin) {
		t.Fatalf("asked twice, the relay made two: %v", err)
	}
	onNew := &NetworkClient{Addr: n.addr, Pin: pin, Key: n.desktop.key}
	defer onNew.Close()
	if _, err := onNew.Rosters(ctx(t), 0); err != nil {
		t.Fatalf("the new certificate doesn't answer yet: %v", err)
	}
	if !bytes.Equal(n.relay.Pin(), old) {
		t.Fatal("the relay moved before the roster pinned the new certificate")
	}

	v2, _ := n.next(n.r1, n.admin, func(r *network.Roster) { r.Relays[0].Pin = pin })
	if _, err := n.client(n.laptop.key).PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{v2}}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(n.relay.Pin(), pin) {
		t.Fatal("the relay didn't move to the certificate the roster pins")
	}
	onOld := &NetworkClient{Addr: n.addr, Pin: old, Key: n.desktop.key}
	defer onOld.Close()
	if _, err := onOld.Rosters(ctx(t), 0); err != nil {
		t.Fatalf("the old certificate stopped answering at once: %v", err)
	}

	n.restart()
	if !bytes.Equal(n.relay.Pin(), pin) {
		t.Fatal("after a restart the relay is back on the old certificate")
	}
	onOld = &NetworkClient{Addr: n.addr, Pin: old, Key: n.desktop.key}
	defer onOld.Close()
	if _, err := onOld.Rosters(ctx(t), 0); err != nil {
		t.Fatalf("after a restart the old certificate doesn't answer in its time: %v", err)
	}

	// Its time up, the next request lets it go.
	n.relay.mu.Lock()
	n.relay.old.until = time.Now().Add(-time.Second)
	n.relay.mu.Unlock()
	onNew = &NetworkClient{Addr: n.addr, Pin: pin, Key: n.laptop.key}
	defer onNew.Close()
	if _, err := onNew.Rosters(ctx(t), 0); err != nil {
		t.Fatal(err)
	}
	gone := &NetworkClient{Addr: n.addr, Pin: old, Key: n.desktop.key}
	defer gone.Close()
	if _, err := gone.Rosters(ctx(t), 0); err == nil {
		t.Fatal("the old certificate still answers past its time")
	}
	for _, f := range []string{NetworkOldKeyFile, oldUntilFile, NetworkNextKeyFile} {
		if _, err := os.Stat(filepath.Join(n.dir, f)); err == nil {
			t.Fatalf("%s is still there", f)
		}
	}
}

// PUT cert takes only PUT.
func TestCertTakesOnlyPut(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	c := n.client(n.laptop.key)
	if status, err := c.do(ctx(t), http.MethodGet, netCert, nil, nil); err == nil || status != http.StatusMethodNotAllowed {
		t.Fatalf("GET cert: %d %v", status, err)
	}
}

// A relay that stopped after keeping a roster that pins its next
// certificate, but before moving to it, moves to it when it starts
// again, and still answers on the old one for a while.
func TestTheRelayMovesToThePinnedCertificateAfterACrash(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	old := n.relay.Pin()
	pin, err := n.client(n.laptop.key).NewCert(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	oldKey, err := os.ReadFile(networkKeyPath(n.dir))
	if err != nil {
		t.Fatal(err)
	}
	nextKey, err := os.ReadFile(filepath.Join(n.dir, NetworkNextKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	v2, _ := n.next(n.r1, n.admin, func(r *network.Roster) { r.Relays[0].Pin = pin })
	if _, err := n.client(n.laptop.key).PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{v2}}); err != nil {
		t.Fatal(err)
	}
	// Put the files back as they were between keeping the roster and
	// moving to the next certificate.
	s, _ := n.running()
	_ = s.Close()
	for f, b := range map[string][]byte{networkKeyPath(n.dir): oldKey, filepath.Join(n.dir, NetworkNextKeyFile): nextKey} {
		if err := os.WriteFile(f, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dropOld(n.dir)
	n.start()
	if !bytes.Equal(n.relay.Pin(), pin) {
		t.Fatal("after the crash the relay starts on the certificate the roster no longer pins")
	}
	if _, err := os.Stat(filepath.Join(n.dir, NetworkNextKeyFile)); err == nil {
		t.Fatalf("%s is still there", NetworkNextKeyFile)
	}
	onOld := &NetworkClient{Addr: n.addr, Pin: old, Key: n.desktop.key}
	defer onOld.Close()
	if _, err := onOld.Rosters(ctx(t), 0); err != nil {
		t.Fatalf("the old certificate stopped answering at once: %v", err)
	}
}
