package netmember

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// takenOver is a network whose hub is dead, and whose laptop is the hub
// now at at, named with the recovery code. The desktop knows nothing yet,
// and only the hub's old addresses.
func takenOver(t *testing.T, h *hubHome, at string, search []netip.AddrPort) *ownHub {
	t.Helper()
	t.Cleanup(relay.SetSearch(func(uint16) []netip.AddrPort { return search }))
	was := roster(t, h.laptop)
	_ = h.old.srv.Close()
	o := hubOf(t, h.laptop)
	port := int(netip.MustParseAddrPort(at).Port())
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: was.Relays[0].Address, Hub: o.entry(port), Code: &h.code}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.srv.StartHub(at, was.DoorKey); err != nil {
		t.Fatal(err)
	}
	o.found(at)
	return o
}

// The new hub answers where the others never looked: the search on the LAN
// finds it by the door key, and its certificate is checked as any other.
func TestTheLANSearchFindsAReplacementHub(t *testing.T) {
	h := newHubHome(t)
	at := "127.0.0.1:" + strconv.Itoa(freeUDP(t))
	o := takenOver(t, h, at, []netip.AddrPort{netip.MustParseAddrPort(at)})
	if ats, _ := h.desktop.hubPlaces(roster(t, h.desktop)); slices.Contains(ats, at) {
		t.Fatal("the test's desktop knows where the new hub is")
	}
	if !asksNew(t, h.desktop) {
		t.Fatal("the desktop didn't find the new hub on its LAN")
	}
	rl := roster(t, h.desktop).RelayByPin(o.srv.Pin())
	if rl == nil {
		t.Fatal("the desktop holds another roster")
	}
	// It calls it there from now on.
	if !slices.Contains(h.desktop.HubLAN(rl.Address), at) {
		t.Errorf("the desktop forgot where the new hub answered: %v", h.desktop.HubLAN(rl.Address))
	}
	syncOK(t, h.desktop)
}

// Where no search gets through, the addresses at home in the laptops' and
// desktops' own records are tried, at the hub's port.
func TestAReplacementHubIsFoundWhereItsKakelListens(t *testing.T) {
	h := newHubHome(t)
	// The laptop listens for other kakels on another port of its own
	// address, which the desktop holds from before.
	if err := h.laptop.SetLAN(ctxOf(t), []string{"127.0.0.9:4711"}); err != nil {
		t.Fatal(err)
	}
	h.syncAll()
	if got := h.desktop.LANs()[h.laptop.Info.Device]; len(got) != 1 {
		t.Fatalf("the desktop knows the laptop's addresses as %v", got)
	}
	at := "127.0.0.9:" + strconv.Itoa(h.old.line.Port)
	if c, err := net.ListenPacket("udp", at); err != nil {
		t.Skip("this system has no 127.0.0.9")
	} else {
		_ = c.Close()
	}
	o := takenOver(t, h, at, nil)
	if slices.Contains(h.old.at, at) {
		t.Fatal("the test's new hub is at the old one's address")
	}
	if !asksNew(t, h.desktop) || roster(t, h.desktop).RelayByPin(o.srv.Pin()) == nil {
		t.Fatal("the desktop didn't find the new hub where its kakel listens")
	}
}

// A hub that holds the network's own newer roster, and shows a certificate
// that roster doesn't name, is refused: it passes on what it can't be.
func TestAHubWithAnotherCertificateIsRefused(t *testing.T) {
	h := newHubHome(t)
	was := roster(t, h.desktop)
	_ = h.old.srv.Close()
	o := hubOf(t, h.laptop)
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: was.Relays[0].Address, Hub: o.entry(h.old.line.Port), Code: &h.code}); err != nil {
		t.Fatal(err)
	}
	// Somebody with the door key and the rosters runs it, with a key of
	// their own, at the old hub's address.
	thief, err := relay.NewNetworkServer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = thief.Close() })
	asked := make(chan struct{}, 8)
	if err := thief.Gather(relay.Gathering{Key: adminKey(t),
		After: func(after uint64) []network.SignedRoster {
			asked <- struct{}{}
			rs, _ := h.laptop.Store.Rosters(after)
			return rs
		},
		Roster: func() *network.Roster { r, _ := h.laptop.Roster(); return r }}); err != nil {
		t.Fatal(err)
	}
	if _, err := thief.StartHub(h.old.at[0], was.DoorKey); err != nil {
		t.Fatal(err)
	}
	if took, err := h.desktop.AskNewHubs(ctxOf(t)); took || err == nil {
		t.Fatalf("a hub with another certificate: %v, %v", took, err)
	}
	if len(asked) == 0 {
		t.Fatal("the test's hub was never asked for its roster")
	}
	if !bytes.Equal(roster(t, h.desktop).Hash(), was.Hash()) {
		t.Fatal("its roster was taken")
	}
}

// twoHubs gives h's network a second hub, and has all know it.
func twoHubs(t *testing.T, h *hubHome) *serverHub {
	t.Helper()
	second := startServerHub(t)
	if err := h.laptop.AddHub(ctxOf(t), second.line, h.admin); err != nil {
		t.Fatal(err)
	}
	h.syncAll()
	if r := roster(t, h.desktop); len(r.Relays) != 2 {
		t.Fatalf("the desktop knows %d hubs", len(r.Relays))
	}
	return second
}

// handOver gives to what from holds after version after.
func handOver(t *testing.T, from, to *Member, after uint64) error {
	t.Helper()
	rs, err := from.Store.Rosters(after)
	if err != nil {
		t.Fatal(err)
	}
	return to.HandRosters(ctxOf(t), rs)
}

// A hub that is alive goes with its own yes, asked as it is dropped:
// nobody else is asked. A version that drops it with an admin key alone
// waits for the user on the others, as a stolen laptop could sign one.
func TestAHubGoesWithItsYes(t *testing.T) {
	h := newHubHome(t)
	twoHubs(t, h)
	was := roster(t, h.desktop)
	if err := h.laptop.RemoveRelay(ctxOf(t), was.Relays[0].Address, h.admin); err != nil {
		t.Fatal(err)
	}
	// Handed by the kakel, not by a hub: the yes alone speaks for it.
	if err := handOver(t, h.laptop, h.desktop, was.Version); err != nil {
		t.Fatalf("with the hub's yes, the desktop said %v", err)
	}
	if got := roster(t, h.desktop); len(got.Relays) != 1 {
		t.Fatalf("the desktop holds %d hubs", len(got.Relays))
	}
}

func TestAHubIsNotDroppedSilently(t *testing.T) {
	h := newHubHome(t)
	twoHubs(t, h)
	was := roster(t, h.desktop)
	drop := was.Next()
	drop.Relays = drop.Relays[1:]
	sr, _, err := network.Sign(drop, h.admin)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.desktop.HandRosters(ctxOf(t), []network.SignedRoster{sr}); !hubWaits(err) {
		t.Fatalf("a live hub dropped with no yes: %v", err)
	}
	if roster(t, h.desktop).Version != was.Version {
		t.Fatal("the desktop dropped the hub")
	}
	q, asks := h.desktop.HubAsks()
	if !asks || !q.Drops || q.Replaces {
		t.Fatalf("the desktop asks %+v, %v", q, asks)
	}
	// Dead, it goes by the user's yes.
	_ = h.old.srv.Close()
	if err := h.desktop.AnswerHub(q.Hash, true); err != nil {
		t.Fatal(err)
	}
	if got := roster(t, h.desktop); len(got.Relays) != 1 {
		t.Fatalf("after a yes the desktop holds %d hubs", len(got.Relays))
	}
}

// A dead hub is dropped with the recovery code, and nobody is asked.
func TestADeadHubIsDroppedWithTheSheet(t *testing.T) {
	h := newHubHome(t)
	second := twoHubs(t, h)
	was := roster(t, h.desktop)
	_ = h.old.srv.Close()
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: was.Relays[0].Address, Admin: h.admin}); !errors.Is(err, errNeedsCode) {
		t.Fatalf("without the code: %v", err)
	}
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: was.Relays[0].Address, Code: &h.code}); err != nil {
		t.Fatal(err)
	}
	if fresh, ok := h.laptop.NewCode(); !ok || fresh == h.code {
		t.Error("the code was used, and no new one is shown")
	}
	takesHeal(t, h.laptop, h.desktop)
	if got := roster(t, h.desktop); len(got.Relays) != 1 || !bytes.Equal(got.Relays[0].Pin, second.line.Pin) {
		t.Fatalf("the desktop holds %+v", got.Relays)
	}
	if _, asks := h.desktop.HubAsks(); asks {
		t.Error("with the code's word the desktop asks")
	}
}

// parted is a network whose two laptops each became the hub while the old
// one was dead, without the sheet: each holds its own version.
func parted(t *testing.T) (h *hubHome, a, b *ownHub) {
	t.Helper()
	h = newHubHome(t)
	port, old := h.old.line.Port, h.oldAddr()
	_ = h.old.srv.Close()
	a, b = hubOf(t, h.laptop), hubOf(t, h.desktop)
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: a.entry(port), Admin: h.admin}); err != nil {
		t.Fatal(err)
	}
	if err := h.desktop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: b.entry(port), Admin: h.admin2}); err != nil {
		t.Fatal(err)
	}
	if err := handOver(t, h.laptop, h.desktop, 0); err == nil {
		t.Fatal("the desktop took the laptop's side")
	}
	if err := handOver(t, h.desktop, h.laptop, 0); err == nil {
		t.Fatal("the laptop took the desktop's side")
	}
	return h, a, b
}

// The other side of a network that went two ways comes with each sync, and a
// thief can make it as long as a hub takes. Known already, it is neither
// checked again nor written: the app waits for whoever writes there.
func TestAKnownSideLocksNothing(t *testing.T) {
	h, _, _ := parted(t)
	theirs, err := h.desktop.Store.Rosters(0)
	if err != nil {
		t.Fatal(err)
	}
	h.laptop.sawOther(theirs, network.ErrRosterFork)
	was := shownOf(h.laptop)
	hubsMu.RLock()
	done := make(chan bool, 1)
	go func() { done <- h.laptop.sawOther(theirs, network.ErrRosterFork) }()
	select {
	case joins := <-done:
		hubsMu.RUnlock()
		if !joins {
			t.Error("the side known says nothing of where it parted")
		}
	case <-time.After(5 * time.Second):
		hubsMu.RUnlock()
		t.Fatal("seen again, it waits to write")
	}
	if now := shownOf(h.laptop); now != was {
		t.Errorf("the split is %s, and was %s", now, was)
	}
}

// shownOf is the split m shows its user now.
func shownOf(m *Member) string { sp, _ := m.Split(); return fmt.Sprint(sp) }

// shownTo is the list the sheet signs, as m's user is shown it now.
func shownTo(t *testing.T, m *Member) *SheetLook {
	t.Helper()
	look, err := m.Look(ctxOf(t), "")
	if err != nil {
		t.Fatal(err)
	}
	return &look
}

// takesHeal has m take from's roster, with the hub that is dead for good
// waited for.
func takesHeal(t *testing.T, from, m *Member) {
	t.Helper()
	_ = handOver(t, from, m, 0)
	if !bytes.Equal(roster(t, m).Hash(), roster(t, from).Hash()) {
		t.Cleanup(SetNow(func() time.Time { return time.Now().Add(ForkWaitLong + time.Minute) }))
		if took, err := m.SettleFork(ctxOf(t)); !took {
			t.Fatalf("the version signed with the code wasn't taken: %v", err)
		}
	}
}

// A network that went two ways says so on both sides, and the recovery
// sheet settles it: both take the version signed with it.
func TestTheSheetHealsASplit(t *testing.T) {
	h, a, _ := parted(t)
	for name, c := range map[string]struct {
		m     *Member
		other string
	}{"laptop": {h.laptop, "desktop"}, "desktop": {h.desktop, "laptop"}} {
		sp, ok := c.m.Split()
		if !ok || sp.By != c.other || sp.Left || !sp.Heals {
			t.Fatalf("the %s says %+v, %v", name, sp, ok)
		}
	}
	stranger, err := network.NewRecoveryCode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.laptop.HealSplit(ctxOf(t), stranger, nil, Unlocked{}, false); err == nil {
		t.Fatal("another code settled it")
	}
	if _, err := h.laptop.HealSplit(ctxOf(t), h.code, nil, Unlocked{}, false); err != nil {
		t.Fatal(err)
	}
	if roster(t, h.laptop).RelayByPin(a.srv.Pin()) == nil {
		t.Fatal("the laptop's side was settled, and its hub is gone")
	}
	if fresh, ok := h.laptop.NewCode(); !ok || fresh == h.code {
		t.Error("no new code to show")
	}
	takesHeal(t, h.laptop, h.desktop)
	if !bytes.Equal(roster(t, h.desktop).Hash(), roster(t, h.laptop).Hash()) {
		t.Fatal("the two sides don't agree")
	}
	for _, m := range []*Member{h.laptop, h.desktop} {
		if sp, ok := m.Split(); ok {
			t.Errorf("settled, %s still says %+v", m.Info.Device, sp)
		}
	}
	// Used up, the code settles nothing more.
	if _, err := h.desktop.HealSplit(ctxOf(t), h.code, nil, Unlocked{}, false); err == nil {
		t.Error("the code used up settled something")
	}
}

// The side on which the sheet was used wins by itself, also when an admin key
// signed first there. Once it was used on both, nothing settles them.
func TestASplitAfterTheSheetWasUsed(t *testing.T) {
	for _, both := range []bool{false, true} {
		h := newHubHome(t)
		port, old := h.old.line.Port, h.oldAddr()
		_ = h.old.srv.Close()
		a, b := hubOf(t, h.laptop), hubOf(t, h.desktop)
		// The laptop signs first, and then the sheet on top, unaware of the
		// desktop's own version.
		if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: a.entry(port), Admin: h.admin}); err != nil {
			t.Fatal(err)
		}
		if err := h.desktop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: b.entry(port), Admin: h.admin2}); err != nil {
			t.Fatal(err)
		}
		again := func(m *Member, o *ownHub) {
			t.Helper()
			if err := m.TakeOverHub(ctxOf(t), TakeOverHub{Old: roster(t, m).Relays[0].Address, Hub: o.entry(port), Code: &h.code}); err != nil {
				t.Fatal(err)
			}
		}
		again(h.laptop, hubOf(t, h.laptop))
		if both {
			again(h.desktop, hubOf(t, h.desktop))
		}
		_ = handOver(t, h.laptop, h.desktop, 0)
		_ = handOver(t, h.desktop, h.laptop, 0)
		if !both {
			for name, m := range map[string]*Member{"laptop": h.laptop, "desktop": h.desktop} {
				if sp, ok := m.Split(); ok {
					t.Errorf("the %s says %+v, though the laptop's side won", name, sp)
				}
			}
			takesHeal(t, h.laptop, h.desktop)
			if !bytes.Equal(roster(t, h.desktop).Hash(), roster(t, h.laptop).Hash()) {
				t.Error("the desktop didn't follow the side with the sheet")
			}
			continue
		}
		before := roster(t, h.desktop)
		for name, m := range map[string]*Member{"laptop": h.laptop, "desktop": h.desktop} {
			if sp, ok := m.Split(); !ok || sp.Heals {
				t.Errorf("the %s says %+v, %v", name, sp, ok)
			}
		}
		fresh, _ := h.desktop.NewCode()
		if _, err := h.desktop.HealSplit(ctxOf(t), fresh, nil, Unlocked{}, false); !errors.Is(err, errCodeUsed) {
			t.Fatalf("healing said %v", err)
		}
		if !bytes.Equal(roster(t, h.desktop).Hash(), before.Hash()) {
			t.Fatal("it changed the roster all the same")
		}
	}
}

// A move that can't be made any more, as the hub was replaced with the
// sheet, is dropped, and not tried again.
func TestAMoveIsDroppedOnceTheHubIsReplaced(t *testing.T) {
	h := newHubHome(t)
	was := roster(t, h.laptop)
	o := hubOf(t, h.laptop)
	// The old hub never answers to the move, and is gone.
	next := was.Next()
	next.Relays = []network.Relay{o.entry(freeUDP(t))}
	sr, _, err := network.Sign(next, h.admin)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.laptop.keepMoving(moving{Roster: sr, Old: was.Relays[0]}); err != nil {
		t.Fatal(err)
	}
	_ = h.old.srv.Close()
	mine := hubOf(t, h.laptop)
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: was.Relays[0].Address, Hub: mine.entry(h.old.line.Port), Code: &h.code}); err != nil {
		t.Fatal(err)
	}
	if h.laptop.MovingHub() {
		t.Fatal("the move goes on being tried")
	}
	if _, err := h.laptop.GoOnMoving(ctxOf(t)); !errors.Is(err, ErrNotMoved) {
		t.Errorf("going on said %v", err)
	}
}

// The hour a recovery waits for relays that can't be read goes on after a
// restart, from where it was.
func TestTheRecoverysHourSurvivesARestart(t *testing.T) {
	h := newHubHome(t)
	port, old := h.old.line.Port, h.oldAddr()
	_ = h.old.srv.Close()
	a, b := hubOf(t, h.laptop), hubOf(t, h.desktop)
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: a.entry(port), Code: &h.code}); err != nil {
		t.Fatal(err)
	}
	if err := h.desktop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: b.entry(port), Admin: h.admin2}); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	at := began
	t.Cleanup(SetNow(func() time.Time { return at }))
	again := func() *Member {
		m, err := Open(h.desktop.Dir)
		if err != nil {
			t.Fatal(err)
		}
		m.SetHubAt(old, h.old.at)
		return m
	}
	_ = handOver(t, h.laptop, h.desktop, 0)
	m := h.desktop
	// Tried every twenty minutes, with a restart after each.
	for i := range 2 {
		at = at.Add(20 * time.Minute)
		if took, _ := m.SettleFork(ctxOf(t)); took {
			t.Fatalf("taken after %d minutes", 20*(i+1))
		}
		m = again()
		_ = handOver(t, h.laptop, m, 0)
	}
	at = at.Add(21 * time.Minute)
	if took, err := m.SettleFork(ctxOf(t)); !took {
		t.Fatalf("an hour over, restarted twice, it still waits: %v", err)
	}
}

// hubsOf are those of news about hubs.
func hubsOf(news []News) []News {
	return slices.DeleteFunc(news, func(n News) bool { return n.Kind != NewsHub })
}

// Every change of the hubs is told, with who signed it, also when one
// change was signed in two steps.
func TestHubNews(t *testing.T) {
	h := newHubHome(t)
	was := roster(t, h.desktop)
	second := twoHubs(t, h)
	added := hubsOf(h.desktop.News(was, nil))
	if len(added) != 1 || added[0].Edit != network.HubAdded || added[0].By != h.laptop.Info.Device || added[0].ByCode ||
		!bytes.Equal(added[0].Hub.Pin, second.line.Pin) {
		t.Fatalf("a hub added: %+v", added)
	}
	if err := h.laptop.RemoveRelay(ctxOf(t), was.Relays[0].Address, h.admin); err != nil {
		t.Fatal(err)
	}
	if err := handOver(t, h.laptop, h.desktop, 0); err != nil {
		t.Fatal(err)
	}
	both := hubsOf(h.desktop.News(was, nil))
	if len(both) != 2 || both[0].Edit != network.HubAdded || both[1].Edit != network.HubDropped || both[1].By != h.laptop.Info.Device {
		t.Fatalf("a hub added, and the old one dropped: %+v", both)
	}
	if none := hubsOf(h.desktop.News(roster(t, h.desktop), nil)); len(none) != 0 {
		t.Errorf("nothing changed: %+v", none)
	}
	_ = second.srv.Close()
	before := roster(t, h.laptop)
	o := hubOf(t, h.laptop)
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: before.Relays[0].Address, Hub: o.entry(second.line.Port), Code: &h.code}); err != nil {
		t.Fatal(err)
	}
	if got := hubsOf(h.laptop.News(before, nil)); len(got) != 1 || got[0].Edit != network.HubTaken || !got[0].ByCode || got[0].By != "" {
		t.Fatalf("replaced with the code: %+v", got)
	}
}
