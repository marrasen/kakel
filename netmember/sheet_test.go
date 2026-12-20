package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/serve"
)

// somePhone is a phone with the address 10.98.98.n.
func somePhone(n byte) network.Phone {
	return network.Phone{ID: network.NewID(), WireGuard: bytes.Repeat([]byte{n}, 32), Addr: netip.AddrFrom4([4]byte{10, 98, 98, n})}
}

func phoneMore(n byte) func(*network.Roster) {
	return func(r *network.Roster) { r.Phones = append(r.Phones, somePhone(n)) }
}

// byHub syncs m with the hub rl, in full.
func byHub(t *testing.T, m *Member, rl network.Relay) error {
	t.Helper()
	c := m.ClientOf(m.Current(rl))
	defer c.Close()
	_, _, err := m.Sync(longCtx(t), c, 0)
	return err
}

// outOf fails when the hub s still lets gone in, or a kakel of left doesn't
// sync with it, or holds a roster that names gone.
func outOf(t *testing.T, s *serverHub, gone *Member, left ...*Member) {
	t.Helper()
	rl := *roster(t, left[0]).RelayByPin(s.line.Pin)
	for _, m := range left {
		if err := byHub(t, m, rl); err != nil {
			t.Errorf("%s doesn't sync with the hub after the removal: %v", m.Info.Device, err)
		}
		if _, in := roster(t, m).Device(gone.Info.Device); in {
			t.Errorf("%s still has the stolen computer in its roster", m.Info.Device)
		}
	}
	c := clientFor(rl, gone.Keys.Device)
	c.Close()
	c = gone.clientAs(rl, gone.Keys.Device)
	defer c.Close()
	if _, err := c.Rosters(ctxOf(t), 0); err == nil {
		t.Error("removed, the stolen computer is let in by the hub")
	}
}

// A yes beside a version counts only when it is the hub's own: with junk for
// one, the hub is asked first all the same.
func TestAJunkYesKeepsNoVersionFromTheHub(t *testing.T) {
	for what, take := range map[string]func(m *Member, was *network.Roster, sr network.SignedRoster){
		"handed over": func(m *Member, _ *network.Roster, sr network.SignedRoster) {
			_ = m.HandRosters(ctxOf(t), []network.SignedRoster{sr})
		},
		"as they meet": func(m *Member, was *network.Roster, sr network.SignedRoster) {
			raw, _ := json.Marshal([]network.SignedRoster{sr})
			_, _, _ = m.Heard(ctxOf(t), serve.NetHello{Network: was.Network, Roster: was.Version + 1, Rosters: raw})
		},
	} {
		t.Run(what, func(t *testing.T) {
			h := newHubHome(t)
			was := roster(t, h.laptop)
			a, b := h.byThief(was, phoneMore(2)), h.byThief(was, phoneMore(3))
			a.Yes = &network.HubYes{Cert: []byte{1}, Sig: []byte{1}}
			if err := h.thiefPushes(was.Version, b); err != nil {
				t.Fatal(err)
			}
			take(h.laptop, was, a)
			if err := byHub(t, h.laptop, was.Relays[0]); err != nil {
				t.Errorf("the laptop is cut off from its hub: %v", err)
			}
			if _, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Admin: h.admin}); err != nil {
				t.Errorf("the stolen computer isn't removed: %v", err)
			}
		})
	}
}

// swallows is a relay that takes connections and says nothing.
func swallows(t *testing.T, n byte) network.Relay {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return network.Relay{Address: l.Addr().String(), Pin: bytes.Repeat([]byte{n}, 32)}
}

// Relays that say nothing, put before the hub, don't keep the hub from being
// asked first, nor hold up the sheet.
func TestRelaysThatStallDontHoldTheHubUp(t *testing.T) {
	h := newHubHome(t)
	was := roster(t, h.laptop)
	dead := []network.Relay{swallows(t, 1), swallows(t, 2), swallows(t, 3)}
	if err := h.thiefPushes(was.Version, h.byThief(was, func(r *network.Roster) { r.Relays = append(dead, r.Relays...) })); err != nil {
		t.Fatal(err)
	}
	if err := byHub(t, h.laptop, was.Relays[0]); err != nil {
		t.Fatal(err)
	}
	now := roster(t, h.laptop)
	if len(now.Relays) != 4 {
		t.Fatalf("the laptop knows %d relays", len(now.Relays))
	}
	a, b := h.byThief(now, phoneMore(2)), h.byThief(now, phoneMore(3))
	at := time.Now()
	if err := h.laptop.HandRosters(ctxOf(t), []network.SignedRoster{a}); err != nil {
		t.Fatal(err)
	}
	// Waiting for one that stalls takes all of hubFirstWithin.
	if d := time.Since(at); d >= hubFirstWithin {
		t.Errorf("the hub was asked after %v", d)
	}
	if err := h.thiefPushes(now.Version, b); err == nil {
		t.Error("the hub took the other version: it wasn't asked about the one handed over")
	}
	if err := byHub(t, h.laptop, was.Relays[0]); err != nil {
		t.Errorf("the laptop is cut off from its hub: %v", err)
	}
	at = time.Now()
	out, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Relays: []string{dead[0].Address, dead[1].Address, dead[2].Address}})
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(at); d > answerWithin {
		t.Errorf("the removal took %v", d)
	}
	if n := len(roster(t, h.laptop).Relays); n != 1 || len(out.Problems) > 0 {
		t.Errorf("%d relays are left, and it says %q", n, out.Problems)
	}
}

// The same relays don't hold up another kakel, as it hears of the sheet: a
// relay the sheet takes off is waited for only while nobody it keeps
// answered.
func TestTheSheetReachesTheOthersPastStallingRelays(t *testing.T) {
	h := newHubHome(t)
	own := h.old.joinOwn(t, t.TempDir())
	was := roster(t, h.laptop)
	dead := swallows(t, 1)
	if err := h.thiefPushes(was.Version, h.byThief(was, func(r *network.Roster) { r.Relays = append([]network.Relay{dead}, r.Relays...) })); err != nil {
		t.Fatal(err)
	}
	for _, m := range []*Member{h.laptop, own} {
		if err := byHub(t, m, was.Relays[0]); err != nil {
			t.Fatal(err)
		}
	}
	// The hub's own kakel hears one version more, which the sheet drops.
	look := shownTo(t, h.laptop)
	if err := h.thiefPushes(roster(t, own).Version, h.byThief(roster(t, own), phoneMore(9))); err != nil {
		t.Fatal(err)
	}
	if err := byHub(t, own, was.Relays[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: look, Relays: []string{dead.Address}}); err != nil {
		t.Fatal(err)
	}
	outOf(t, h.old, h.desktop, h.laptop, own)
}

// The thief's own relay, which goes first and holds another version than the
// hub, keeps nobody from the hub. And where it did, the sheet settles it.
func TestAThiefsOwnRelayBarsNoRemoval(t *testing.T) {
	h := newHubHome(t)
	tr := startRelay(t)
	hub, was := roster(t, h.laptop).Relays[0], roster(t, h.desktop)
	if err := h.thiefPushes(was.Version, h.byThief(was, func(r *network.Roster) { r.Relays = append([]network.Relay{tr.rl}, r.Relays...) })); err != nil {
		t.Fatal(err)
	}
	if err := byHub(t, h.laptop, hub); err != nil {
		t.Fatal(err)
	}
	now := roster(t, h.laptop)
	a, b := h.byThief(now, phoneMore(2)), h.byThief(now, phoneMore(3))
	chain, err := h.laptop.Store.Rosters(0)
	if err != nil {
		t.Fatal(err)
	}
	c := h.desktop.ClientOf(tr.rl)
	_, err = c.PushRosters(ctxOf(t), relay.RosterPush{Rosters: append(chain, a), Claim: tr.claim})
	c.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := h.thiefPushes(now.Version, b); err != nil {
		t.Fatal(err)
	}
	if c, err = h.laptop.answering(ctxOf(t)); err != nil {
		t.Fatal(err)
	}
	c.Close()
	if err := byHub(t, h.laptop, hub); err != nil {
		t.Errorf("the laptop went with the thief's relay: %v", err)
	}
	// Say it did: an older kakel would have.
	if err := h.desktop.Store.PutRoster(b); err != nil && !errors.Is(err, network.ErrRosterGap) {
		t.Fatal(err)
	}
	lost := lostTo(t, h, a)
	look := shownTo(t, lost)
	if !look.Parted {
		t.Fatalf("that the hub holds another version isn't seen: %+v", look)
	}
	if _, err := lost.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: look, Relays: []string{tr.rl.Address}}); err != nil {
		t.Fatalf("the sheet doesn't remove it: %v", err)
	}
	outOf(t, h.old, h.desktop, lost)
}

// lostTo is another laptop of h, let in before, that holds a, which the hub
// doesn't.
func lostTo(t *testing.T, h *hubHome, a network.SignedRoster) *Member {
	t.Helper()
	// The laptop's own store, put back to the version before a, and on to a.
	rs, err := h.laptop.Store.Rosters(0)
	if err != nil {
		t.Fatal(err)
	}
	v, err := a.Version()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(h.laptop.Dir, "copy")
	st, err := network.OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	first, err := openSigned(rs[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := st.StartRoster(rs[0], first); err != nil {
		t.Fatal(err)
	}
	for _, sr := range append(slices.Clone(rs[1:]), a) {
		if n, _ := sr.Version(); n < v || bytes.Equal(sr.Data, a.Data) {
			if err := st.PutRoster(sr); err != nil {
				t.Fatal(err)
			}
		}
	}
	was := h.laptop.Store
	h.laptop.Store = st
	t.Cleanup(func() { h.laptop.Store = was })
	return h.laptop
}

// busyThief signs and pushes version after version, without pause, until the
// hub lets it in no more or stop is called, which says how many it took.
func busyThief(t *testing.T, h *hubHome, hub network.Relay) (stop func() int) {
	t.Helper()
	return busyWith(t, h.desktop, hub, h.admin2)
}

// busyWith is busyThief with the stolen laptop m, which signs with each of
// keys in turn.
func busyWith(t *testing.T, m *Member, hub network.Relay, keys ...ed25519.PrivateKey) (stop func() int) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	took := 0
	wg.Go(func() {
		c := m.ClientOf(m.Current(hub))
		defer c.Close()
		var cur *network.Roster
		for i := 0; ctx.Err() == nil; i++ {
			if cur == nil {
				p, err := c.Rosters(ctx, 0)
				if relay.KeyRefused(err) {
					return
				}
				if err != nil || len(p.Rosters) == 0 {
					continue
				}
				if cur, err = openSigned(p.Rosters[len(p.Rosters)-1]); err != nil {
					return
				}
			}
			n := cur.Next()
			n.PhoneNames = !n.PhoneNames
			if i%5 == 0 {
				// And lets somebody in with it.
				if k, err := NewKeys(); err == nil {
					n.Devices = append(n.Devices, k.Line(network.RoleServer))
				}
			}
			sr, after, err := network.Sign(n, keys[i%len(keys)])
			if err != nil {
				cur = nil
				continue
			}
			if _, err := c.PushRosters(ctx, relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{sr}}); err != nil {
				if relay.KeyRefused(err) {
					return
				}
				cur = nil
				continue
			}
			cur = after
			took++
		}
	})
	return func() int { cancel(); wg.Wait(); return took }
}

// With the sheet, the first try removes a thief who signs without pause, and
// whoever it let in meanwhile.
func TestTheSheetBeatsAThiefThatNeverStops(t *testing.T) {
	h := newHubHome(t)
	own := h.old.joinOwn(t, t.TempDir())
	h.syncAll()
	hub := roster(t, h.laptop).Relays[0]
	seen, look := roster(t, h.laptop), shownTo(t, h.laptop)
	stop := busyThief(t, h, hub)
	at := time.Now()
	for roster(t, own).Version < seen.Version+10 && time.Since(at) < 30*time.Second {
		_ = byHub(t, own, hub)
	}
	// The laptop follows some of it too, as it does in the app.
	_ = byHub(t, h.laptop, hub)
	at = time.Now()
	_, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: look})
	if err != nil {
		t.Fatalf("the sheet didn't remove it at the first try: %v", err)
	}
	t.Logf("removed in %v, while the thief had %d versions taken", time.Since(at), stop())
	outOf(t, h.old, h.desktop, h.laptop, own)
	if n := len(roster(t, h.laptop).Devices); n != len(seen.Devices)-1 {
		t.Errorf("%d computers are in the network, of the %d there were", n, len(seen.Devices))
	}
}

// An admin key alone gives up against such a thief soon, and says what helps.
func TestTheAdminKeyGivesUpSoon(t *testing.T) {
	h := newHubHome(t)
	hub := roster(t, h.laptop).Relays[0]
	stop := busyThief(t, h, hub)
	defer stop()
	at := time.Now()
	_, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Admin: h.admin})
	if d := time.Since(at); d > adminWithin+5*time.Second {
		t.Errorf("it took %v", d)
	}
	if err != nil && !strings.Contains(err.Error(), "The recovery sheet ") {
		t.Errorf("it says %v", err)
	}
}

// Whom the thief removed, and what it did with the laptop itself, since the
// user was asked is undone with the sheet.
func TestTheSheetPutsBackWhatTheThiefTookSince(t *testing.T) {
	h := newHubHome(t)
	server := join(t, h.laptop, h.admin, network.RoleServer, "server")
	h.syncAll()
	seen, look := roster(t, h.laptop), shownTo(t, h.laptop)
	hub := seen.Relays[0]
	if err := h.thiefPushes(seen.Version, h.byThief(seen, func(r *network.Roster) {
		r.Drop(h.laptop.Info.Device)
		r.Drop(server.Info.Device)
	})); err != nil {
		t.Fatal(err)
	}
	if err := byHub(t, h.laptop, hub); err == nil {
		t.Fatal("the hub lets the laptop in")
	}
	if _, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: look}); err != nil {
		t.Fatal(err)
	}
	outOf(t, h.old, h.desktop, h.laptop, server)
	if _, in := roster(t, h.laptop).Device(server.Info.Device); !in {
		t.Error("the server the thief took off isn't back")
	}
}

// What somebody else changed since the user was shown the list isn't in what
// the sheet signs, at the first try. It is said what to do again.
func TestTheSheetSaysWhatOthersDidSince(t *testing.T) {
	h := newHubHome(t)
	third, key := joinAdmin(t, h.laptop, h.admin, "third")
	server := join(t, h.laptop, h.admin, network.RoleServer, "server")
	h.syncAll()
	syncOK(t, third)
	look := shownTo(t, h.laptop)
	push := func(key ed25519.PrivateKey, edit func(*network.Roster)) {
		t.Helper()
		c := third.ClientOf(look.Top.Relays[0])
		defer c.Close()
		if _, err := third.pullWith(ctxOf(t), c); err != nil {
			t.Fatal(err)
		}
		cur := roster(t, third)
		if _, err := c.PushRosters(ctxOf(t), relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{signedBy(t, cur, key, edit)}}); err != nil {
			t.Fatal(err)
		}
	}
	guest, spy := newDevice(t), newDevice(t)
	push(key, func(r *network.Roster) { r.Devices = append(r.Devices, guest) })
	push(key, func(r *network.Roster) { r.Drop(server.Info.Device) })
	push(key, phoneMore(7))
	push(h.admin2, func(r *network.Roster) { r.Devices = append(r.Devices, spy) })
	// The laptop heard of some of it, as it does while a question is open.
	syncOK(t, h.laptop)
	push(h.admin2, phoneMore(8))
	out, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: look})
	if err != nil {
		t.Fatal(err)
	}
	r := roster(t, h.laptop)
	if len(r.Devices) != len(look.Top.Devices)-1 || len(r.Phones) != len(look.Top.Phones) {
		t.Errorf("%d computers and %d phones are in it", len(r.Devices), len(r.Phones))
	}
	if _, in := r.Device(server.Info.Device); !in {
		t.Error("the server isn't in it, as the list said")
	}
	var kinds []NewsKind
	for _, n := range out.Lost.News {
		kinds = append(kinds, n.Kind)
		if n.By != third.Info.Device {
			t.Errorf("%+v is said to be by %s", n, n.By)
		}
	}
	if !slices.Equal(kinds, []NewsKind{NewsLetIn, NewsRemoved, NewsPhones}) || out.Lost.News[0].Device.ID != guest.ID || out.Lost.News[1].Device.ID != server.Info.Device {
		t.Errorf("it says these are gone: %+v", out.Lost.News)
	}
	if !slices.Equal(out.Lost.Undone, []string{h.desktop.Info.Device}) || out.Lost.More {
		t.Errorf("of the stolen computer's it says %+v", out.Lost)
	}
	outOf(t, h.old, h.desktop, h.laptop, third)
}

// A dead server that had a hub, beside a live one, goes with the sheet, and
// its hub with it.
func TestADeadServersHubGoesWithTheSheet(t *testing.T) {
	h := newHubHome(t)
	second := twoHubs(t, h)
	r := roster(t, h.laptop)
	dev := r.RelayByPin(second.line.Pin).Hub.Device
	_ = second.srv.Close()
	if _, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: dev, Admin: h.admin}); err == nil || !strings.Contains(err.Error(), "recovery sheet") {
		t.Fatalf("with the admin key it says %v", err)
	}
	if _, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: dev, Code: &h.code}); err != nil {
		t.Fatal(err)
	}
	now := roster(t, h.laptop)
	if _, in := now.Device(dev); in || len(now.Relays) != 1 {
		t.Errorf("the server is in the network: %v, with %d hubs", in, len(now.Relays))
	}
}

// What the thief made the hub hold doesn't keep the sheet out, also when it
// holds as much as it takes.
func TestTheSheetWorksOnAFullHub(t *testing.T) {
	h := newHubHome(t)
	own := h.old.joinOwn(t, t.TempDir())
	// It has a key that belongs to no computer fill it.
	bare := plantKeys(t, h, 1)[0]
	syncOK(t, own)
	hub := roster(t, h.laptop).Relays[0]
	look := shownTo(t, h.laptop)
	c := h.desktop.ClientOf(h.desktop.Current(hub))
	defer c.Close()
	cur, n := roster(t, h.desktop), 0
	push := func(size int) error {
		nx := cur.Next()
		nx.Unknown = []byte(fmt.Sprintf(`{"zz1":%q}`, bytes.Repeat([]byte("x"), size)))
		sr, after, err := network.Sign(nx, bare)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.PushRosters(ctxOf(t), relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{sr}}); err != nil {
			return err
		}
		cur, n = after, n+1
		return nil
	}
	if err := push(900 << 10); err == nil {
		t.Error("the hub took a version of 900 KiB")
	}
	for size := network.MostRoster - 8<<10; size > 64; {
		if push(size) != nil {
			size /= 2
		}
	}
	if n < 40 {
		t.Errorf("%d versions fill the hub", n)
	}
	// The race detector makes reading all of it many times slower.
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	if _, err := h.laptop.Remove(ctx, RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: look}); err != nil {
		t.Fatalf("the sheet doesn't remove it from a full hub: %v", err)
	}
	outOf(t, h.old, h.desktop, h.laptop, own)
	// And the hub takes changes again.
	if err := h.laptop.changeRelays(ctxOf(t), h.admin, nil, func(r *network.Roster) bool { r.PhoneNames = !r.PhoneNames; return true }); err != nil {
		t.Errorf("after it, the hub takes nothing more: %v", err)
	}
}

// slowLine is the way to the relay at to over a slow line: while slow is set,
// what the relay says comes 16 KiB at a time, with a pause between.
func slowLine(t *testing.T, to string, slow *atomic.Bool) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			r, err := net.Dial("tcp", to)
			if err != nil {
				_ = c.Close()
				continue
			}
			go func() { _, _ = io.Copy(r, c); _ = r.Close() }()
			go func() {
				defer func() { _ = c.Close() }()
				for b := make([]byte, 16<<10); ; {
					n, err := r.Read(b)
					if slow.Load() && n > 1<<10 {
						time.Sleep(100 * time.Millisecond)
					}
					if _, werr := c.Write(b[:n]); err != nil || werr != nil {
						return
					}
				}
			}()
		}
	}()
	return l.Addr().String()
}

// A hub that a thief filled says what it holds slowly over a slow line. The
// sheet hears it out, as long as it goes on saying more.
func TestTheSheetHearsASlowHubOut(t *testing.T) {
	tr := startRelay(t)
	var slow atomic.Bool
	tr.rl.Address = slowLine(t, tr.rl.Address, &slow)
	m, code, admin := create(t, tr)
	out := join(t, m, admin, network.RoleServer, "server")
	seen, look := roster(t, m), shownTo(t, m)
	sr, _ := mustSign(t, seen, admin, func(r *network.Roster) {
		r.Unknown = []byte(fmt.Sprintf(`{"zz1":%q}`, bytes.Repeat([]byte("x"), 400<<10)))
	})
	c := m.ClientOf(tr.rl)
	defer c.Close()
	if _, err := c.PushRosters(ctxOf(t), relay.RosterPush{Base: seen.Version, Rosters: []network.SignedRoster{sr}}); err != nil {
		t.Fatal(err)
	}
	was := readSilent
	t.Cleanup(func() { readSilent = was })
	readSilent = 1500 * time.Millisecond
	slow.Store(true)
	at := time.Now()
	if _, err := m.Remove(ctxOf(t), RemoveRequest{Device: out.Info.Device, Code: &code, Look: look}); err != nil {
		t.Fatalf("after %v: %v", time.Since(at), err)
	}
	if d := time.Since(at); d < readSilent {
		t.Errorf("it took only %v: the line isn't slow", d)
	}
	if _, in := roster(t, m).Device(out.Info.Device); in {
		t.Error("the server is still in the network")
	}
}

// ---- Two sides that read each other.

// peerOf is m as it meets another over serve. What it hears it takes at once.
func peerOf(m *Member) *serve.NetPeer {
	return &serve.NetPeer{
		Of: func([]byte) bool { return true }, Hello: m.Hello, After: m.After, Back: m.Back,
		Heard: func(h serve.NetHello) error { _, _, err := m.Heard(context.Background(), h); return err },
	}
}

// meets has here call on there, as two kakels on a LAN do. Without back, here
// is one that knows nothing of reading the other's side.
func meets(t *testing.T, here, there *Member, back bool) {
	t.Helper()
	mine, err := here.DeviceSigner()
	if err != nil {
		t.Fatal(err)
	}
	host, err := there.HostSigner()
	if err != nil {
		t.Fatal(err)
	}
	keys, err := serve.ParseAllowed(ssh.MarshalAuthorizedKey(mine.PublicKey()), "the test")
	if err != nil {
		t.Fatal(err)
	}
	s, err := serve.Listen(serve.Config{Addr: "127.0.0.1:0", HostKey: host, Allowed: keys, OnError: func(error) {}, Net: peerOf(there)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	w, err := serve.Dial(ctxOf(t), serve.DialConfig{Addr: s.Addr(), Keys: []ssh.Signer{mine}, HostKey: ssh.FixedHostKey(host.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	p := peerOf(here)
	if !back {
		p.Back = nil
	}
	_, _, _ = w.MeetNetwork(p)
}

// goOn has m sign n versions more with key.
func goOn(t *testing.T, m *Member, sign func(cur *network.Roster) network.SignedRoster, n int) {
	t.Helper()
	for range n {
		if err := m.Store.PutRoster(sign(roster(t, m))); err != nil {
			t.Fatal(err)
		}
	}
}

func flip(r *network.Roster) { r.PhoneNames = !r.PhoneNames }

// However far one side of a split went on, and however little the other, each
// computer sees as they meet all that the other side did: also that it took
// the stolen computer off, which a side of the thief's own was to hide.
func TestSidesThatPartedReadEachOtherInFull(t *testing.T) {
	for _, n := range []int{0, 2, 70, 300} {
		for _, calls := range []string{"laptop", "desktop"} {
			t.Run(fmt.Sprintf("%d versions, the %s calls", n, calls), func(t *testing.T) {
				t.Parallel()
				h := newHubHome(t)
				stolen, key := joinAdmin(t, h.laptop, h.admin, "stolen")
				h.syncAll()
				parent := roster(t, h.laptop)
				port, old := h.old.line.Port, h.oldAddr()
				_ = h.old.srv.Close()
				if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: hubOf(t, h.laptop).entry(port), Admin: h.admin}); err != nil {
					t.Fatal(err)
				}
				if err := h.desktop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: hubOf(t, h.desktop).entry(port), Admin: h.admin2}); err != nil {
					t.Fatal(err)
				}
				goOn(t, h.desktop, func(cur *network.Roster) network.SignedRoster { return signedBy(t, cur, key, flip) }, n)
				goOn(t, h.desktop, func(cur *network.Roster) network.SignedRoster {
					return h.byThief(cur, func(r *network.Roster) { r.Drop(stolen.Info.Device) })
				}, 1)
				held, err := h.laptop.Store.Rosters(0)
				if err != nil {
					t.Fatal(err)
				}
				_ = h.laptop.HandRosters(ctxOf(t), append(slices.Clone(held[:len(held)-1]), signedBy(t, parent, key, flip)))
				if calls == "laptop" {
					meets(t, h.laptop, h.desktop, true)
				} else {
					meets(t, h.desktop, h.laptop, true)
				}
				sp, ok := h.laptop.Split()
				if !ok || !slices.Equal(sp.Removed, []string{"stolen"}) || sp.Unread {
					t.Errorf("the laptop is shown %+v, %v", sp, ok)
				}
				if sp, ok := h.desktop.Split(); !ok || len(sp.OursRemoved) != 1 || sp.Unread {
					t.Errorf("the desktop is shown %+v, %v", sp, ok)
				}
				if n > 250 && !sp.More {
					t.Error("not all of the side is kept, and nothing says so")
				}
			})
		}
	}
}

// Where the other side can't be read back to where the two parted, that is
// said, and it is no split to settle as if nobody had been taken off.
func TestASideThatCantBeReadIsSaidToBe(t *testing.T) {
	h, _, _, _ := partedThree(t)
	goOn(t, h.desktop, func(cur *network.Roster) network.SignedRoster { return h.byThief(cur, flip) }, 80)
	// An older kakel calls, and hands over only its newest.
	meets(t, h.desktop, h.laptop, false)
	sp, ok := h.laptop.Split()
	if !ok || !sp.Unread || sp.Heals {
		t.Fatalf("shown as %+v, %v", sp, ok)
	}
	if _, err := h.laptop.HealSplit(ctxOf(t), h.code, nil, Unlocked{}, false); err == nil {
		t.Error("it was settled as if nobody had been taken off")
	}
	// Read as the laptop calls in its turn, it is a split like any.
	meets(t, h.laptop, h.desktop, true)
	if sp, ok = h.laptop.Split(); !ok || sp.Unread || !sp.Heals || !slices.Equal(sp.Removed, []string{"stolen"}) {
		t.Fatalf("read in full, it is shown as %+v, %v", sp, ok)
	}
	if _, err := h.laptop.HealSplit(ctxOf(t), h.code, nil, Unlocked{}, false); err != nil {
		t.Fatal(err)
	}
	if sp, ok := h.laptop.Split(); ok {
		t.Errorf("settled, it still shows %+v", sp)
	}
}
