//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// The tests of the hub's part in a new hub (relay/hubnew.go).

// newRunHub is a network whose only relay is a hub, run by the desktop:
// the roster pins it, as its version 2.
func newRunHub(t *testing.T) *wgNet {
	t.Helper()
	n := newHubNet(t)
	s, _ := n.running()
	n.push(func(r *network.Roster) {
		r.DoorKey = n.door
		r.Relays = []network.Relay{{Address: network.HubAddress(), Pin: s.Pin(), Hub: &network.Hub{Device: n.desktop.dev.ID, Port: 24000}}}
	})
	return n
}

// newHubEntry is another hub, of by.
func newHubEntry(by netMember) network.Relay {
	pin := bytes.Repeat([]byte{7}, 32)
	return network.Relay{Address: network.HubAddress(), Pin: pin, Hub: &network.Hub{Device: by.dev.ID, Port: 24001}}
}

// pushNext pushes the version after the newest, edited, signed by key.
func (n *wgNet) pushNext(as netMember, key ed25519.PrivateKey, edit func(*network.Roster)) (*network.Roster, error) {
	sr, r := n.next(n.cur, key, edit)
	_, err := n.quic(as.key).PushRosters(ctx(n.t), RosterPush{Base: n.cur.Version, Rosters: []network.SignedRoster{sr}})
	return r, err
}

// A hub takes no version that puts another in its place on an admin
// key's word alone: a copied admin key can't take the hub away. Its own
// yes, for that version, and the recovery code can.
func TestAHubIsNotReplacedByAnAdminKeyAlone(t *testing.T) {
	n := newRunHub(t)
	rl := newHubEntry(n.laptop)
	replace := func(r *network.Roster) { r.Relays = []network.Relay{rl} }
	_, err := n.pushNext(n.laptop, n.admin, replace)
	var ref *NetRefusedError
	if !errors.As(err, &ref) || !strings.Contains(err.Error(), "another hub in this one's place") {
		t.Fatalf("replaced by an admin key alone, the hub said %v", err)
	}
	// Two versions in one push are no way around it.
	a, ar := n.next(n.cur, n.admin, nil)
	b, _ := n.next(ar, n.admin, replace)
	if _, err := n.quic(n.laptop.key).PushRosters(ctx(t), RosterPush{Base: n.cur.Version, Rosters: []network.SignedRoster{a, b}}); err == nil {
		t.Fatal("as the second version of a push, it was taken")
	}
	// Its yes to another hub's pin doesn't count for this one.
	c := n.quic(n.laptop.key)
	other, err := c.MoveHub(ctx(t), HubMove{Prev: n.cur.Hash(), Pins: [][]byte{bytes.Repeat([]byte{9}, 32)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.pushNext(n.laptop, n.admin, func(r *network.Roster) { replace(r); r.HubConsent = other }); err == nil {
		t.Fatal("the hub's yes to another hub was taken for this one")
	}
	if _, err := n.pushNext(n.laptop, n.code.AdminKey(), replace); err != nil {
		t.Fatalf("with the recovery code: %v", err)
	}
}

// Only a laptop or desktop asks the hub to move, only for the version
// after the newest, and only the new hub's kakel gets the WireGuard key,
// once the hub took the version. The hub takes no records after.
func TestAHubMoves(t *testing.T) {
	n := newRunHub(t)
	s, _ := n.running()
	var mu sync.Mutex
	var asked []string
	moved := make(chan struct{}, 1)
	s.SetHubHooks(HubHooks{
		Asked: func(d string) { mu.Lock(); asked = append(asked, d); mu.Unlock() },
		Moved: func() { moved <- struct{}{} },
	})
	rl := newHubEntry(n.laptop)
	laptop, desktop, server := n.quic(n.laptop.key), n.quic(n.desktop.key), n.quic(n.server.key)
	ask := HubMove{Prev: n.cur.Hash(), Pins: [][]byte{rl.Pin}}
	if _, err := server.MoveHub(ctx(t), ask); err == nil {
		t.Fatal("a server's kakel got the hub's yes")
	}
	if _, err := laptop.MoveHub(ctx(t), HubMove{Prev: n.r1.Hash(), Pins: ask.Pins}); err == nil {
		t.Fatal("the hub said yes to a version after an older one")
	}
	if _, err := laptop.HandedHub(ctx(t)); err == nil {
		t.Fatal("the hub handed its WireGuard key over before it moved")
	}
	if err := laptop.HubMoved(ctx(t)); err == nil {
		t.Fatal("the hub took that another runs before it moved")
	}
	yes, err := laptop.MoveHub(ctx(t), ask)
	if err != nil {
		t.Fatal(err)
	}
	if s.HandedOver() {
		t.Fatal("the hub gave its place up at its yes, before the version came")
	}
	if err := laptop.PushRecords(ctx(t), RecordPush{}); err != nil {
		t.Fatalf("before it moved, the hub takes no records: %v", err)
	}
	if n.cur, err = n.pushNext(n.laptop, n.admin, func(r *network.Roster) { r.Relays = []network.Relay{rl}; r.HubConsent = yes }); err != nil {
		t.Fatal(err)
	}
	if !s.HandedOver() {
		t.Fatal("the hub doesn't know that it moved")
	}
	if err := laptop.PushRecords(ctx(t), RecordPush{}); err == nil || !strings.Contains(err.Error(), "moved") {
		t.Fatalf("after it moved, records: %v", err)
	}
	if _, err := laptop.Records(ctx(t), 0); err != nil {
		t.Fatalf("the new hub's kakel can't read what the old one holds: %v", err)
	}
	for who, c := range map[string]*NetworkClient{"another laptop": desktop, "a server": server} {
		if _, err := c.HandedHub(ctx(t)); err == nil {
			t.Errorf("%s got the hub's WireGuard key", who)
		}
		if err := c.HubMoved(ctx(t)); err == nil {
			t.Errorf("%s had the old hub stop", who)
		}
	}
	got, err := laptop.HandedHub(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	priv, _, err := wireGuardKey(filepath.Join(s.dir, WireGuardKeyFile), t.Logf)
	if err != nil || !bytes.Equal(got.WireGuard, priv[:]) {
		t.Fatalf("the key handed over isn't the hub's: %v", err)
	}
	dir := t.TempDir()
	if err := KeepWireGuardKey(dir, got.WireGuard); err != nil {
		t.Fatal(err)
	}
	if kept, _, err := wireGuardKey(filepath.Join(dir, WireGuardKeyFile), t.Logf); err != nil || kept != priv {
		t.Fatalf("the new hub doesn't start with the key handed over: %v", err)
	}
	if err := laptop.HubMoved(ctx(t)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-moved:
	case <-time.After(10 * time.Second):
		t.Fatal("the old hub's kakel wasn't told that the new one runs")
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(asked, n.laptop.dev.ID) {
		t.Errorf("the old hub's kakel was told of %v asking", asked)
	}
}

// gathers starts a hub that gathers for the laptop, whose kakel holds
// held, and returns where it is.
func gathers(t *testing.T, n *wgNet, g Gathering) (*NetworkServer, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, DoorKeyFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := NewNetworkServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Gather(g); err != nil {
		t.Fatal(err)
	}
	bound, err := s.StartHub("127.0.0.1:0", n.door)
	if err != nil {
		t.Fatal(err)
	}
	return s, netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), bound.Port()).String()
}

// shown is the certificate shown at at.
func shown(t *testing.T, at string, door []byte) HubShown {
	t.Helper()
	got := peeked(PeekHubs(ctx(t), []string{at}, door))
	if len(got) != 1 {
		t.Fatalf("%d certificates shown", len(got))
	}
	return got[0]
}

// A hub that gathers shows its kakel's own device key, and swaps rosters
// with the kakels of the roster alone: nothing else, and nobody removed.
// Given its network, it shows its own certificate, and serves.
func TestAHubGathers(t *testing.T) {
	n := newRunHub(t)
	held := []network.SignedRoster{n.v1}
	v2, r2 := n.next(n.r1, n.admin, func(r *network.Roster) { r.Drop(n.server.dev.ID) })
	held = append(held, v2)
	var mu sync.Mutex
	var heard []string
	var swapped int
	s, at := gathers(t, n, Gathering{Key: n.laptop.key,
		After:  func(after uint64) []network.SignedRoster { return held[min(int(after), len(held)):] },
		Roster: func() *network.Roster { return r2 },
		Heard:  func(d string) { mu.Lock(); heard = append(heard, d); mu.Unlock() },
		Swap: func(_ context.Context, _ string, rs []network.SignedRoster) {
			mu.Lock()
			swapped += len(rs)
			mu.Unlock()
		}})
	h := shown(t, at, n.door)
	if !bytes.Equal(h.Key, n.laptop.dev.DeviceKey) {
		t.Fatal("gathering, the hub doesn't show its kakel's device key")
	}
	if len(peeked(PeekHubs(ctx(t), []string{at}, NewDoorKey()))) != 0 {
		t.Error("the hub answered a stranger with another door key")
	}
	desktop := h.Client(n.desktop.key, n.door)
	defer desktop.Close()
	p, err := desktop.Rosters(ctx(t), 0)
	if err != nil || len(p.Rosters) != 2 {
		t.Fatalf("%d versions, %v", len(p.Rosters), err)
	}
	if err := desktop.SwapRosters(ctx(t), []network.SignedRoster{n.v1}); err != nil {
		t.Fatal(err)
	}
	for what, try := range map[string]func() error{
		"records": func() error { _, err := desktop.Records(ctx(t), 0); return err },
		"keys":    func() error { _, err := desktop.Keys(ctx(t)); return err },
		"push": func() error {
			_, err := desktop.PushRosters(ctx(t), RosterPush{Rosters: held})
			return err
		},
		"control": func() error { ctl, err := desktop.Control(ctx(t)); closeCtl(ctl); return err },
		"move":    func() error { _, err := desktop.HandedHub(ctx(t)); return err },
	} {
		if try() == nil {
			t.Errorf("gathering, the hub opened its door %s", what)
		}
	}
	gone := h.Client(n.server.key, n.door)
	defer gone.Close()
	if _, err := gone.Rosters(ctx(t), 0); err == nil {
		t.Error("a kakel removed was let in")
	}
	mu.Lock()
	if !slices.Contains(heard, n.desktop.dev.ID) || slices.Contains(heard, n.server.dev.ID) || swapped != 1 {
		t.Errorf("heard from %v, and %d versions swapped", heard, swapped)
	}
	mu.Unlock()

	// A roster that doesn't name the hub doesn't found it.
	if err := s.Found(held, nil, n.laptop.dev.DeviceKey); err == nil {
		t.Fatal("the hub took a network that doesn't name it")
	}
	v3, _ := n.next(r2, n.code.AdminKey(), func(r *network.Roster) {
		r.DoorKey = n.door
		r.Relays = []network.Relay{{Address: network.HubAddress(), Pin: s.Pin(), Hub: &network.Hub{Device: n.laptop.dev.ID, Port: 24001}}}
	})
	held = append(held, v3)
	if err := s.Found(held, nil, n.laptop.dev.DeviceKey); err != nil {
		t.Fatal(err)
	}
	// A crash right after leaves Found to be called again.
	if err := s.Found(held, nil, n.laptop.dev.DeviceKey); err != nil {
		t.Fatalf("called again: %v", err)
	}
	if h := shown(t, at, n.door); !bytes.Equal(h.Pin, s.Pin()) {
		t.Fatal("with its network, the hub doesn't show its own certificate")
	}
	own := (HubShown{At: at, Pin: s.Pin()}).Client(n.desktop.key, n.door)
	defer own.Close()
	if _, err := own.Records(ctx(t), 0); err != nil {
		t.Fatalf("with its network, the hub doesn't serve: %v", err)
	}
	if err := s.Gather(Gathering{Key: n.laptop.key}); err == nil {
		t.Error("a hub with a network gathers")
	}
}

// An old hub told of a newer roster hands it to its kakel, and a relay
// with no kakel keeps it as a push, checked the same way.
func TestAnOldHubIsTold(t *testing.T) {
	n := newRunHub(t)
	s, _ := n.running()
	bad, _ := n.next(n.cur, n.admin, func(r *network.Roster) { r.Relays = []network.Relay{newHubEntry(n.laptop)} })
	good, _ := n.next(n.cur, n.code.AdminKey(), func(r *network.Roster) { r.Relays = []network.Relay{newHubEntry(n.laptop)} })
	laptop := n.quic(n.laptop.key)
	if stood, err := laptop.TellHub(ctx(t), []network.SignedRoster{bad}); stood || err == nil && s.HandedOver() {
		t.Fatalf("told with an admin key's word alone, the hub stands down: %v", err)
	}
	var got []network.SignedRoster
	s.SetHubHooks(HubHooks{Told: func(_ context.Context, rs []network.SignedRoster) bool { got = rs; return false }})
	if stood, err := laptop.TellHub(ctx(t), []network.SignedRoster{good}); stood || err != nil || len(got) != 1 {
		t.Fatalf("its kakel was handed %d versions: %v, %v", len(got), stood, err)
	}
	s.SetHubHooks(HubHooks{})
	held, err := laptop.Rosters(ctx(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	if stood, err := laptop.TellHub(ctx(t), append(held.Rosters, good)); !stood || err != nil {
		t.Fatalf("told with the recovery code's word, the hub said %v, %v", stood, err)
	}
}

func peeked(c <-chan HubShown) (all []HubShown) {
	for h := range c {
		all = append(all, h)
	}
	return all
}
