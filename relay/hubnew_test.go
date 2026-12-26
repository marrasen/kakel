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
	// The relay was a plain one: only the recovery code makes it a kakel's.
	r, err := n.pushNext(n.laptop, n.code.AdminKey(), func(r *network.Roster) {
		r.DoorKey = n.door
		r.Relays = []network.Relay{{Address: network.HubAddress(), Pin: s.Pin(), Hub: &network.Hub{Device: n.desktop.dev.ID, Port: int(n.bound.Port())}}}
	})
	if err != nil {
		t.Fatal(err)
	}
	n.cur = r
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
	if !errors.As(err, &ref) || !strings.Contains(err.Error(), "takes this hub off the network") {
		t.Fatalf("replaced by an admin key alone, the hub said %v", err)
	}
	// Two versions in one push are no way around it.
	a, ar := n.next(n.cur, n.admin, nil)
	b, _ := n.next(ar, n.admin, replace)
	if _, err := n.quic(n.laptop.key).PushRosters(ctx(t), RosterPush{Base: n.cur.Version, Rosters: []network.SignedRoster{a, b}}); err == nil {
		t.Fatal("as the second version of a push, it was taken")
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
	sr, r := n.next(n.cur, n.admin, func(r *network.Roster) { r.Relays = []network.Relay{rl} })
	ask := RosterPush{Base: n.cur.Version, Rosters: []network.SignedRoster{sr}}
	if _, err := server.MoveHub(ctx(t), ask); err == nil {
		t.Fatal("a server's kakel got the hub's yes")
	}
	old, _ := n.next(n.r1, n.admin, func(r *network.Roster) { r.DoorKey = n.door; r.Relays = []network.Relay{rl} })
	if yes, err := laptop.MoveHub(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{old}}); err == nil || yes != nil {
		t.Fatal("the hub said yes to a version after an older one")
	}
	if _, err := laptop.HandedHub(ctx(t)); err == nil {
		t.Fatal("the hub handed its WireGuard key over before it moved")
	}
	if err := laptop.HubMoved(ctx(t)); err == nil {
		t.Fatal("the hub took that another runs before it moved")
	}
	if err := laptop.PushRecords(ctx(t), RecordPush{}); err != nil {
		t.Fatalf("before it moved, the hub takes no records: %v", err)
	}
	yes, err := laptop.MoveHub(ctx(t), ask)
	if err != nil || !network.Consented(n.cur, r, yes) {
		t.Fatalf("the hub's yes: %v, %v", yes, err)
	}
	n.cur = r
	// The answer lost, it says the same again, and hands it on.
	if again, err := laptop.MoveHub(ctx(t), ask); err != nil || again == nil || !bytes.Equal(again.Sig, yes.Sig) {
		t.Fatalf("asked again, the hub said %v, %v", again, err)
	}
	if p, err := server.Rosters(ctx(t), r.Version-1); err != nil || len(p.Rosters) != 1 || p.Rosters[0].Yes == nil {
		t.Fatalf("the hub doesn't hand its yes on: %v", err)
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

// A yes got before its kakel was removed is worth nothing: the hub gives
// one only with the version it takes, so there is none to keep, and the one
// it gives is for that version alone.
func TestNoYesToAVersionTheHubDidNotTake(t *testing.T) {
	n := newRunHub(t)
	s, _ := n.running()
	rl := newHubEntry(n.laptop)
	laptop := n.quic(n.laptop.key)
	// The old way to ask, with what the next version would name alone.
	var got struct {
		HubTook
		Cert, Sig []byte
	}
	status, err := laptop.do(ctx(t), "POST", netMove, struct {
		Prev []byte   `json:"prev"`
		Pins [][]byte `json:"pins"`
	}{n.cur.Hash(), [][]byte{rl.Pin}}, &got)
	if err == nil || got.Yes != nil || got.Sig != nil {
		t.Fatalf("the hub said yes to a version it wasn't given: %v, %v", status, err)
	}
	sr, r := n.next(n.cur, n.admin, func(r *network.Roster) { r.Relays = []network.Relay{rl} })
	yes, err := laptop.MoveHub(ctx(t), RosterPush{Base: n.cur.Version, Rosters: []network.SignedRoster{sr}})
	if err != nil || yes == nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	newest := s.rosters.newest()
	s.mu.Unlock()
	if !bytes.Equal(newest.Hash(), r.Hash()) {
		t.Fatal("the hub said yes to a version it doesn't hold")
	}
	// Another admin's version that takes the place of one the hub took.
	late, _ := n.next(n.cur, n.admin, func(r *network.Roster) {
		r.Relays = []network.Relay{newHubEntry(n.desktop)}
		r.Relays[0].Pin = bytes.Repeat([]byte{8}, 32)
	})
	if yes, err := n.quic(n.desktop.key).MoveHub(ctx(t), RosterPush{Base: n.cur.Version, Rosters: []network.SignedRoster{late}}); err == nil || yes != nil {
		t.Fatal("the hub said yes twice, to two hubs")
	}
}

// Looking into a hub's folder says what it is, and changes nothing there:
// the hub may run.
func TestALookIntoAHubsFolderWritesNothing(t *testing.T) {
	n := newRunHub(t)
	s, _ := n.running()
	files := func() map[string]string {
		out := map[string]string{}
		es, err := os.ReadDir(s.dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range es {
			if e.IsDir() {
				continue
			}
			b, err := os.ReadFile(filepath.Join(s.dir, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			i, err := e.Info()
			if err != nil {
				t.Fatal(err)
			}
			out[e.Name()] = i.ModTime().String() + string(b)
		}
		return out
	}
	// The end of a record being written, as another process sees it.
	log, err := os.OpenFile(filepath.Join(s.dir, RecordsFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := log.WriteString(`{"half":`); err != nil {
		t.Fatal(err)
	}
	_ = log.Close()
	was := files()
	l, err := LookHub(s.dir)
	if err != nil || !bytes.Equal(l.Pin, s.Pin()) || l.Network != n.cur.Network || l.Moved || !l.Holds(n.cur.Hash()) || l.Holds([]byte("x")) {
		t.Fatalf("%+v, %v", l, err)
	}
	now := files()
	if len(now) != len(was) {
		t.Fatalf("looking left %d files, not %d", len(now), len(was))
	}
	for name := range was {
		if now[name] != was[name] {
			t.Errorf("looking wrote %s", name)
		}
	}
	empty := t.TempDir()
	if l, err := LookHub(empty); err != nil || l.Network != "" || l.Pin != nil {
		t.Fatalf("no hub: %+v, %v", l, err)
	}
	if es, _ := os.ReadDir(empty); len(es) != 0 {
		t.Error("looking made a hub")
	}
}

// A question to any hub is answered by each with the door key, also one
// that gathers, and by none with another.
func TestSearchingAnyHub(t *testing.T) {
	n := newRunHub(t)
	_, at := gathers(t, n, Gathering{Key: n.laptop.key,
		After:  func(uint64) []network.SignedRoster { return nil },
		Roster: func() *network.Roster { return n.cur }})
	where := netip.MustParseAddrPort(at)
	t.Cleanup(SetSearch(func(uint16) []netip.AddrPort { return []netip.AddrPort{where} }))
	found, err := SearchAnyHub(ctx(t), 1, n.door)
	if err != nil || len(found) != 1 || found[0] != where {
		t.Fatalf("found %v, %v", found, err)
	}
	if found, err := SearchAnyHub(ctx(t), 1, NewDoorKey()); err == nil {
		t.Errorf("a stranger found %v", found)
	}
	if found, err := SearchHub(ctx(t), 1, n.door, bytes.Repeat([]byte{7}, 32)); err == nil {
		t.Errorf("a hub with another certificate answered: %v", found)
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
	got := make(chan int, 1)
	s.SetHubHooks(HubHooks{Told: func(_ context.Context, rs []network.SignedRoster) bool { got <- len(rs); return false }})
	if stood, err := laptop.TellHub(ctx(t), []network.SignedRoster{good}); stood || err != nil {
		t.Fatalf("told: %v, %v", stood, err)
	}
	select {
	case k := <-got:
		if k != 1 {
			t.Fatalf("its kakel was handed %d versions", k)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("its kakel was handed nothing")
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

// A hub that stays, with its certificate, isn't given to another computer,
// made a plain relay, or left with no kakel, by an admin key alone: not by a
// push, nor by asking for its yes. The hub would run until it was started
// again, and then never.
func TestAHubIsNotGivenAwayByAnAdminKeyAlone(t *testing.T) {
	n := newRunHub(t)
	s, _ := n.running()
	laptop := n.quic(n.laptop.key)
	for what, edit := range map[string]func(*network.Roster){
		"another computer's": func(r *network.Roster) { r.Relays[0].Hub.Device = n.laptop.dev.ID },
		"nobody's":           func(r *network.Roster) { r.Relays[0].Hub.Device = "" },
		"a plain relay":      func(r *network.Roster) { r.Relays[0].Hub = nil },
		"a removed kakel's":  func(r *network.Roster) { r.Drop(n.desktop.dev.ID) },
		"unknown to this kakel": func(r *network.Roster) {
			r.Relays[0].Hub.Unknown = []byte(`{"later":1}`)
		},
	} {
		var ref *NetRefusedError
		if _, err := n.pushNext(n.laptop, n.admin, edit); !errors.As(err, &ref) {
			t.Errorf("made %s by an admin key alone, the hub said %v", what, err)
		}
		sr, _ := n.next(n.cur, n.admin, edit)
		if yes, err := laptop.MoveHub(ctx(t), RosterPush{Base: n.cur.Version, Rosters: []network.SignedRoster{sr}}); err == nil || yes != nil {
			t.Errorf("asked by a laptop, the hub said yes to being %s", what)
		}
		s.mu.Lock()
		newest := s.rosters.newest()
		s.mu.Unlock()
		if !bytes.Equal(newest.Hash(), n.cur.Hash()) {
			t.Fatalf("the hub took the version that makes it %s", what)
		}
	}
	if _, err := n.pushNext(n.laptop, n.code.AdminKey(), func(r *network.Roster) { r.Relays[0].Hub.Device = n.laptop.dev.ID }); err != nil {
		t.Errorf("with the recovery code: %v", err)
	}
}

// The hub's own kakel replaces its keys, and so its ID: the hub says yes to
// that, and stays the hub.
func TestAHubSaysYesToItsOwnKakelsNewKeys(t *testing.T) {
	n := newRunHub(t)
	s, _ := n.running()
	sr, r := n.next(n.cur, n.admin, func(r *network.Roster) { r.Relays[0].Hub.Device = n.laptop.dev.ID })
	yes, err := n.quic(n.desktop.key).MoveHub(ctx(t), RosterPush{Base: n.cur.Version, Rosters: []network.SignedRoster{sr}})
	if err != nil || !network.Consented(n.cur, r, yes) {
		t.Fatalf("asked by its own kakel: %v, %v", yes, err)
	}
	if s.HandedOver() {
		t.Error("the hub thinks that it moved")
	}
}

// A hub replaced with the recovery sheet waits for nobody, however it heard:
// the new one never comes to read what it holds. It takes no change either.
func TestAHubReplacedWithTheSheetWaitsForNobody(t *testing.T) {
	n := newRunHub(t)
	s, _ := n.running()
	if _, err := n.pushNext(n.laptop, n.code.AdminKey(), func(r *network.Roster) { r.Relays = []network.Relay{newHubEntry(n.laptop)} }); err != nil {
		t.Fatal(err)
	}
	if s.HandedOver() || s.Look().Moved {
		t.Error("replaced with the recovery code, the old hub waits for the new one")
	}
	if l, err := LookHub(s.dir); err != nil || l.Moved {
		t.Errorf("its folder says it waits: %+v, %v", l, err)
	}
	if err := n.quic(n.laptop.key).PushRecords(ctx(t), RecordPush{}); err == nil || !strings.Contains(err.Error(), "moved") {
		t.Errorf("replaced, the hub takes records: %v", err)
	}
}

// A phone goes on through a hub whose key, name or port for phones a stolen
// laptop changes with its admin key, pushed or given for the hub's yes. The
// hub takes none of it, as it knows its own.
func TestAPhoneGoesOnAfterAThiefsChanges(t *testing.T) {
	n := newRunHub(t)
	pixel := newTestPhone(t, "10.98.98.2")
	n.push(func(r *network.Roster) { r.Phones = []network.Phone{pixel.entry()} })
	n.pushBy(n.code.AdminKey(), n.ownWG(n.key[:]))
	ph := n.up(pixel)
	if err := ph.AwaitHandshake(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	phone := echoes(t, ph)
	other, _ := wgKey(t)
	for what, edit := range map[string]func(*network.Relay){
		"another key":                     func(r *network.Relay) { r.WireGuard.Key = other[:] },
		"another port":                    func(r *network.Relay) { r.WireGuard.Port++ },
		"no key":                          func(r *network.Relay) { r.WireGuard = nil },
		"another UDP port for the kakels": func(r *network.Relay) { r.Hub.Port++ },
	} {
		sr, _ := n.next(n.cur, n.admin, func(r *network.Roster) { edit(&r.Relays[0]) })
		p := RosterPush{Base: n.cur.Version, Rosters: []network.SignedRoster{sr}}
		if _, err := n.quic(n.laptop.key).PushRosters(ctx(t), p); err == nil {
			t.Errorf("%s, pushed, was taken", what)
		}
		if _, err := n.quic(n.laptop.key).MoveHub(ctx(t), p); err == nil {
			t.Errorf("the hub said yes to %s", what)
		}
		stillEchoes(t, phone)
	}
	// The phone turns its tunnel off and on again, as the app does. Not
	// two tunnels of one key at once: the first still sends, as an ACK of
	// the last echo, and a packet of the first's that the hub reads after
	// the second's handshake moves the hub's peer back to the first
	// (WireGuard's roaming). The hub's answer to the handshake then goes
	// to the first.
	ph.Close()
	again := n.up(pixel)
	// A packet the first sent just before it closed may still be on its
	// way through the hub, and do the same. The phone tries again 5 s
	// later.
	if err := again.AwaitHandshake(handshakeRetried); err != nil {
		t.Fatalf("the phone doesn't get in again: %v", err)
	}
	echoes(t, again)
	rs, err := n.quic(n.desktop.key).Rosters(ctx(t), n.cur.Version-1)
	if err != nil || len(rs.Rosters) != 1 {
		t.Fatalf("the hub holds %d versions after, %v", len(rs.Rosters), err)
	}
}
