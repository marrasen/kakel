package app

import (
	"context"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// takeOverAnyway has lap, whose move the old hub on desk turns down, take its
// place with the recovery sheet: Take over anyway, the sheet, and the list
// with desk's kakel unticked. edit, if not nil, changes what lap knows of the
// old hub before the sheet is used. It returns once the hub on lap runs.
func takeOverAnyway(t *testing.T, lap, desk *app, edit func(b *becoming), others ...*app) {
	t.Helper()
	code := desk.st.Network.Code
	all := append([]*app{lap, desk}, others...)
	refusingHub(t, false)
	lap.handle(NetworkMoveHub{})
	answer(t, lap, "Move the hub here?", true)
	waitAll(t, "Take over anyway", func() bool { return len(lap.st.Asks) > 0 }, all...)
	answer(t, lap, lap.st.Asks[0].Title, true)
	if edit != nil {
		edit(lap.hub.becoming)
	}
	lap.handle(NetworkNewHubGo{Sheet: "Recovery code: " + code})
	waitAll(t, "who stays", func() bool { return len(lap.st.Asks) > 0 }, all...)
	list := lap.st.Asks[0]
	var ticked []string
	for _, r := range list.Later.Rows {
		if r.Ticked && r.ID != desk.net.info.Device {
			ticked = append(ticked, r.ID)
		}
	}
	lap.handle(AskAnswered{ID: list.ID, Yes: true, Rows: ticked})
	waitAll(t, "the hub on the laptop", func() bool { return lap.st.Network.Hub != nil && lap.st.Network.Hub.Runs }, all...)
}

// After Take over anyway (#577, 18) the old hub answers still. Where it was
// reached by an address of its own, as a server's that a thief keeps, the new
// hub's entry doesn't name it, or every computer would go on calling the
// thief; a name stays, for its user to move. A computer away types the new
// hub's address as The hub's new address, and ends at the new hub, although
// the old one answers it too. The old hub, healthy after all, is told, and
// stands down. Phones are said to need new codes.
func TestComputersFollowAHubTakenOverAnyway(t *testing.T) {
	desk, laps, _ := hubAndKakels(t, 2)
	lap, away := laps[0], laps[1]
	priv, err := netmember.NewWireGuardKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lap.net.m.AddPhone(t.Context(), adminOf(t, lap), network.NewID(), "pixel", priv.PublicKey().Bytes()); err != nil {
		t.Fatal(err)
	}
	old := lap.net.roster.Relays[0]
	takeOverAnyway(t, lap, desk, func(b *becoming) {
		h := *b.old.Hub
		h.Hosts = []string{"198.51.100.7", "robin-home.example.net"}
		b.old.Hub = &h
	}, away)
	own, named := lap.hubNamed(lap.net.roster)
	if !named {
		t.Fatal("the roster doesn't name the laptop's hub")
	}
	if !slices.Equal(own.Hub.Hosts, []string{"robin-home.example.net"}) {
		t.Errorf("the new hub's hosts are %v: the old hub's address leads every computer to it", own.Hub.Hosts)
	}
	if s := lap.st.Network.Sheet; s == nil || !strings.Contains(s.Phones, "pixel") {
		t.Errorf("the new sheet doesn't say the phone needs new codes: %+v", s)
	}

	// The computer away holds the old roster, and the old hub answers it.
	if away.net.roster.RelayByPin(own.Pin) != nil {
		t.Fatal("the computer away was told of the new hub some other way")
	}
	away.handle(NetworkHubAt{Relay: old.Address, At: "127.0.0.1:" + strconv.Itoa(lap.hub.port)})
	waitAll(t, "the computer away at the new hub", func() bool {
		away.showNetwork()
		return away.net.roster.RelayByPin(own.Pin) != nil && away.st.Network.Reached && sameRoster(lap, away)
	}, lap, desk, away)
	waitAll(t, "the old hub to stand down", func() bool { return desk.hub.srv == nil }, lap, desk, away)
}

// kakel ends in the middle of Take over anyway (#577, 18). Before the sheet
// is used, nothing changed: the old hub is the hub, and no hub runs here. Once
// the sheet's version is signed, but before the hub here serves, the network
// names this computer the hub: it serves as kakel starts again, and the old
// hub is told and stands down.
func TestTakeOverAnywayEndedHalfway(t *testing.T) {
	t.Run("before the sheet", func(t *testing.T) {
		desk, lap, _ := hubAndLaptop(t)
		was := lap.net.roster.Version
		refusingHub(t, false)
		lap.handle(NetworkMoveHub{})
		answer(t, lap, "Move the hub here?", true)
		waitAll(t, "Take over anyway", func() bool { return len(lap.st.Asks) > 0 }, lap, desk)
		answer(t, lap, lap.st.Asks[0].Title, true)
		if lap.st.Network.NewHub == nil {
			t.Fatal("the page isn't shown")
		}
		lap.net.stop()
		lap.hubClose()
		again := wokenUp(t, lap)
		again.showNetwork()
		if again.net.roster.Version != was || again.hub.srv != nil && again.hub.srv.Owned() || again.st.Network.NewHub != nil {
			t.Fatalf("ended before the sheet: version %d (was %d), hub here %v, page %+v", again.net.roster.Version, was, again.hub.srv, again.st.Network.NewHub)
		}
		if desk.hub.srv == nil {
			t.Fatal("the old hub stopped")
		}
	})
	t.Run("after the sheet, before the hub serves", func(t *testing.T) {
		desk, lap, _ := hubAndLaptop(t)
		old := lap.net.roster.Relays[0]
		pin, err := lap.hubFolderFor(old)
		if err != nil {
			t.Fatal(err)
		}
		code, err := network.ParseRecoveryCode(desk.st.Network.Code)
		if err != nil {
			t.Fatal(err)
		}
		m := lap.net.m
		look, err := m.Look(t.Context(), old.Address)
		if err != nil {
			t.Fatal(err)
		}
		if row := look.Row(desk.net.info.Device); row != nil {
			row.Keep = false
		}
		// As newHubSign does: on from here, then the sheet; and kakel ends.
		lap.hubKeepQuietly(func(k *hubKept) { k.On = true })
		rl := network.Relay{Address: network.HubAddress(), Pin: pin, Hub: &network.Hub{Device: lap.net.info.Device, Port: lap.hubKept().Port}}
		if err := m.TakeOverHub(t.Context(), netmember.TakeOverHub{Old: old.Address, Hub: rl, Code: &code, Look: &look, Admin: adminOf(t, lap)}); err != nil {
			t.Fatal(err)
		}
		lap.net.stop()
		lap.hubClose()
		again := wokenUp(t, lap)
		waitAll(t, "the hub here to serve", func() bool { return again.hub.srv != nil && again.hub.srv.Owned() }, again, desk)
		if _, in := again.net.roster.Device(desk.net.info.Device); in {
			t.Error("unticked, the old hub's kakel is in the network")
		}
		waitAll(t, "the old hub to stand down", func() bool { return desk.hub.srv == nil }, again, desk)
	})
}

// The hosts a hub taken over anyway keeps: names, and of addresses only this
// place's own, which takes the place of the old hub's when it is known.
func TestAHubTakenOverAnywayKeepsNoAddressOfTheOldOne(t *testing.T) {
	here := netip.MustParseAddr("203.0.113.20")
	for _, c := range []struct {
		hosts []string
		here  netip.Addr
		want  []string
	}{
		{[]string{"198.51.100.7"}, netip.Addr{}, nil},
		{[]string{"198.51.100.7"}, here, []string{"203.0.113.20"}},
		{[]string{"robin-home.example.net", "198.51.100.7"}, here, []string{"robin-home.example.net", "203.0.113.20"}},
		{[]string{"203.0.113.20", "198.51.100.7"}, here, []string{"203.0.113.20"}},
		{[]string{"robin-home.example.net"}, here, []string{"robin-home.example.net"}},
	} {
		if got := anywayHosts(c.hosts, c.here); !slices.Equal(got, c.want) {
			t.Errorf("anywayHosts(%v, %v) = %v, want %v", c.hosts, c.here, got, c.want)
		}
	}
}

// shortAsks has every kakel look for a new hub soon and often, as it does
// in minutes, so a test needn't wait for them.
func shortAsks(t *testing.T) {
	t.Helper()
	s, o := hubAskSoon, hubAskOften
	hubAskSoon, hubAskOften = 500*time.Millisecond, 2*time.Second
	t.Cleanup(func() { hubAskSoon, hubAskOften = s, o })
}

// waitedFor is waitAllFor, which reports whether ok came within, and
// doesn't fail.
func waitedFor(within time.Duration, ok func() bool, apps ...*app) bool {
	deadline := time.After(within)
	for !ok() {
		ran := false
		for _, a := range apps {
			select {
			case f := <-a.events:
				f()
				ran = true
			default:
			}
		}
		if ran {
			continue
		}
		select {
		case <-time.After(10 * time.Millisecond):
		case <-deadline:
			return false
		}
	}
	return true
}

// netSays logs what a's Network page says of its hubs, to read.
func netSays(t *testing.T, name string, a *app) {
	t.Helper()
	a.showNetwork()
	n := a.st.Network
	ver := uint64(0)
	if a.net.roster != nil {
		ver = a.net.roster.Version
	}
	t.Logf("%s: version %d, reached %v, in %v, hub here %+v, hub else %+v, moved %+v", name, ver, n.Reached, a.net.m != nil, n.Hub, n.HubElse, a.hubMovedState())
	for _, r := range n.Relays {
		t.Logf("%s:   relay %s hub %v lost %q", name, r.Address, r.Hub, r.Lost)
	}
	for _, x := range a.st.Notices {
		t.Logf("%s:   notice %q: %q", name, x.Title, x.Body)
	}
	for _, q := range a.st.Asks {
		t.Logf("%s:   asks %q: %q", name, q.Title, q.Text)
	}
}

// atNewHub reports whether k follows the hub on lap.
func atNewHub(lap, k *app) bool {
	own, _ := lap.hubNamed(lap.net.roster)
	k.showNetwork()
	return k.net.roster != nil && k.net.roster.RelayByPin(own.Pin) != nil && k.st.Network.Reached && sameRoster(lap, k)
}

// A healthy hub taken over anyway (#577, 18). It is told, and stands down at
// once: the computers still with it, which never heard of the new hub, lose it. On this
// one computer the new hub has another port, so they can't find it on the LAN
// as they would at home; away from home it is so too. Each shows its hub as
// lost, with the field for its new address open, and why in words, and
// typed, that takes it to the new hub.
func TestAHealthyHubTakenOverAnywayEndsInOneNetwork(t *testing.T) {
	shortAsks(t)
	desk, laps, _ := hubAndKakels(t, 3)
	lap, away, third := laps[0], laps[1], laps[2]
	old := lap.net.roster.Relays[0]
	takeOverAnyway(t, lap, desk, nil, away, third)
	all := []*app{lap, desk, away, third}
	waitAllFor(t, 60*time.Second, "the old hub to stand down", func() bool { return desk.hub.srv == nil }, all...)
	for _, k := range []*app{away, third} {
		if atNewHub(lap, k) {
			continue
		}
		waitAllFor(t, losesHubWithin, "the hub shown as lost, with the field open", func() bool {
			k.showNetwork()
			rls := k.st.Network.Relays
			return len(rls) > 0 && rls[0].Hub == NetHubIn && rls[0].Lost != ""
		}, all...)
		netSays(t, "still with the old hub", k)
		// #577, 7: these words say nothing to a person.
		if l := k.st.Network.Relays[0].Lost; strings.Contains(l, "frame header") {
			t.Errorf("the hub that stood down is said to be lost as %q", l)
		}
		k.handle(NetworkHubAt{Relay: old.Address, At: "127.0.0.1:" + strconv.Itoa(lap.hub.port)})
	}
	waitAllFor(t, 60*time.Second, "every computer at the new hub", func() bool { return atNewHub(lap, away) && atNewHub(lap, third) }, all...)
}

// thiefHub has the hub on desk take no tell, as a hub whose program was
// changed: it counts each, and keeps the newest version it was handed.
type thiefHub struct {
	mu     sync.Mutex
	tells  int
	newest uint64
}

func (h *thiefHub) told(_ context.Context, rs []network.SignedRoster) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.tells++
	for _, sr := range rs {
		if v, err := sr.Version(); err == nil && v > h.newest {
			h.newest = v
		}
	}
	return false
}

func (h *thiefHub) seen() (int, uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.tells, h.newest
}

// A thief's hub, which refuses and never stands down, taken over anyway. The
// computers it serves see nothing wrong; typed, the new address takes one to
// the new hub. The others go on telling the thief, but never a version after
// the one that removed it, also once the network changed again.
func TestAThiefsHubTakenOverAnywayIsHandedNothingLater(t *testing.T) {
	shortAsks(t)
	desk, laps, _ := hubAndKakels(t, 3)
	lap, away, third := laps[0], laps[1], laps[2]
	thief := &thiefHub{}
	desk.hub.srv.SetHubHooks(relay.HubHooks{Told: thief.told})
	old := lap.net.roster.Relays[0]
	takeOverAnyway(t, lap, desk, nil, away, third)
	removal := lap.net.roster.Version
	all := []*app{lap, desk, away, third}
	waitedFor(20*time.Second, func() bool { return false }, all...)
	tells, newest := thief.seen()
	t.Logf("in 20 seconds the thief was told %d times, up to version %d (the removal is %d)", tells, newest, removal)
	if newest > removal {
		t.Errorf("the thief was handed version %d, after the one that removed it, %d", newest, removal)
	}
	if desk.hub.srv == nil {
		t.Fatal("the thief's hub stood down")
	}
	netSays(t, "away, still with the thief", away)

	// The network changes again: the thief is never handed that.
	priv, err := netmember.NewWireGuardKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lap.net.m.AddPhone(t.Context(), adminOf(t, lap), network.NewID(), "pixel", priv.PublicKey().Bytes()); err != nil {
		t.Fatal(err)
	}
	lap.netTell()
	waitedFor(10*time.Second, func() bool { return false }, all...)
	tells, newest = thief.seen()
	t.Logf("after the next change (version %d) the thief was told %d times, up to version %d", lap.net.roster.Version, tells, newest)
	if newest > removal {
		t.Errorf("the thief was handed version %d, after the one that removed it, %d", newest, removal)
	}

	// Typed on the computer away, the new address takes it to the new hub,
	// although the thief answers it too.
	away.handle(NetworkHubAt{Relay: old.Address, At: "127.0.0.1:" + strconv.Itoa(lap.hub.port)})
	if !waitedFor(60*time.Second, func() bool { return atNewHub(lap, away) }, all...) {
		netSays(t, "away", away)
		t.Fatal("the computer away isn't at the new hub")
	}
	netSays(t, "away, typed", away)
	netSays(t, "lap", lap)
}

// Only the computer that used the sheet tells the thief's hub (#577, 18): a
// computer that follows the new hub never calls it, at its old addresses, as
// each call shows the thief where that computer is.
func TestOnlyTheNewHubsComputerCallsTheThief(t *testing.T) {
	shortAsks(t)
	e, l := hubTellEvery, hubTellLongest
	hubTellEvery, hubTellLongest = 300*time.Millisecond, 600*time.Millisecond
	t.Cleanup(func() { hubTellEvery, hubTellLongest = e, l })
	desk, laps, _ := hubAndKakels(t, 2)
	lap, away := laps[0], laps[1]
	thief := &thiefHub{}
	desk.hub.srv.SetHubHooks(relay.HubHooks{Told: thief.told})
	old := lap.net.roster.Relays[0]
	takeOverAnyway(t, lap, desk, nil, away)
	away.handle(NetworkHubAt{Relay: old.Address, At: "127.0.0.1:" + strconv.Itoa(lap.hub.port)})
	all := []*app{lap, desk, away}
	waitAllFor(t, 60*time.Second, "the computer away at the new hub", func() bool { return atNewHub(lap, away) }, all...)
	// The new hub's kakel ends: only the computer away is left to call.
	lap.net.stop()
	lap.hubClose()
	before, _ := thief.seen()
	waitedFor(10*time.Second, func() bool { return false }, desk, away)
	after, _ := thief.seen()
	t.Logf("with the new hub's kakel ended, the computer away told the thief %d times in 10 seconds", after-before)
	if after > before {
		t.Errorf("a computer that isn't the hub calls the thief's hub %d times in 10 seconds, at its old addresses, for as long as it runs", after-before)
	}
}

// A healthy hub taken over anyway, off while it happened, comes back later:
// it is told, stands down, and says it was removed.
func TestAHubTakenOverAnywayComesBackLater(t *testing.T) {
	shortAsks(t)
	e, l := hubTellEvery, hubTellLongest
	hubTellEvery, hubTellLongest = 300*time.Millisecond, time.Second
	t.Cleanup(func() { hubTellEvery, hubTellLongest = e, l })
	desk, laps, _ := hubAndKakels(t, 2)
	lap, other := laps[0], laps[1]
	takeOverAnyway(t, lap, desk, func(*becoming) {
		desk.net.stop()
		desk.hubClose()
	}, other)
	waitedFor(3*time.Second, func() bool { return false }, lap, other)
	back := wokenUp(t, desk)
	ok := waitedFor(60*time.Second, func() bool {
		back.showNetwork()
		return back.hub.srv == nil && back.net.m == nil &&
			slices.ContainsFunc(back.st.Notices, func(n Notice) bool { return n.Title == "This kakel was removed from Home" })
	}, lap, other, back)
	netSays(t, "old hub, back", back)
	if !ok {
		t.Fatal("the old hub, back, didn't stand down")
	}
}

// What a wrong address typed as The hub's new address does, while the hub
// answers (#577, 18): a typo, and an address where another hub of the same
// door key answers, as a thief's old hub. Neither moves the computer, and
// neither is kept to be called on: only one where a hub of this network
// answered.
func TestAWrongNewAddressMovesNothingAndIsForgotten(t *testing.T) {
	shortAsks(t)
	desk, laps, _ := hubAndKakels(t, 2)
	lap, away := laps[0], laps[1]
	thief := &thiefHub{}
	desk.hub.srv.SetHubHooks(relay.HubHooks{Told: thief.told})
	old := lap.net.roster.Relays[0]
	takeOverAnyway(t, lap, desk, nil, away)
	away.handle(NetworkHubAt{Relay: old.Address, At: "127.0.0.1:" + strconv.Itoa(lap.hub.port)})
	all := []*app{lap, desk, away}
	waitAllFor(t, 60*time.Second, "the computer away at the new hub", func() bool { return atNewHub(lap, away) }, all...)
	own, _ := lap.hubNamed(lap.net.roster)
	n := len(away.st.Notices)

	// A typo.
	away.handle(NetworkHubAt{Relay: own.Address, At: "hoem.example.invalid"})
	waitAllFor(t, 30*time.Second, "the typo tried", func() bool { return away.net.hubTrying == "" && len(away.st.Notices) > n }, all...)
	for _, x := range away.st.Notices[n:] {
		t.Logf("typo: %q: %q", x.Title, x.Body)
	}
	if kept := away.net.m.HubAt(own.Address); len(kept) > 0 {
		t.Errorf("a typo is kept, and called on from now on: %v", kept)
	}
	n = len(away.st.Notices)

	// The thief's old hub, at its address.
	away.handle(NetworkHubAt{Relay: own.Address, At: "127.0.0.1:" + strconv.Itoa(desk.hub.port)})
	waitAllFor(t, 30*time.Second, "the thief's address tried", func() bool { return away.net.hubTrying == "" && len(away.st.Notices) > n }, all...)
	for _, x := range away.st.Notices[n:] {
		t.Logf("thief: %q: %q", x.Title, x.Body)
	}
	kept := away.net.m.HubAt(own.Address)
	t.Logf("thief: kept to call on: %v", kept)
	waitedFor(3*time.Second, func() bool { return false }, all...)
	if !atNewHub(lap, away) {
		netSays(t, "away", away)
		t.Fatal("the thief's address moved the computer away off the new hub")
	}
	if len(kept) > 0 {
		t.Errorf("an address where the hub didn't answer is kept, and called on from now on: %v", kept)
	}
}

// Where the hub's name leads to another hub, as to a stolen old one whose
// router still moves the name there, the hub's row says so in plain words,
// and to change the dynamic DNS account's password (#577, 18).
func TestAHubsNameThatLeadsToTheOldHubIsSaid(t *testing.T) {
	rl := network.Relay{Hub: &network.Hub{Hosts: []string{"robin-home.example.net"}}}
	err := "hub robin-home.example.net:24873, UDP: " + relay.ErrOtherHub.Error() + ": the hub's fingerprint is SHA256:a, not the SHA256:b this network pins"
	got := hubLost(err, rl)
	for _, want := range []string{"robin-home.example.net leads to another hub", "the old one", "password of your dynamic DNS account"} {
		if !strings.Contains(got, want) {
			t.Errorf("it says %q, not %q", got, want)
		}
	}
	if strings.Contains(got, "fingerprint") {
		t.Errorf("it says %q", got)
	}
	if w := elsewhereWords("robin-home.example.net", []netip.Addr{netip.MustParseAddr("203.0.113.10")}, netip.MustParseAddr("198.51.100.20")); !strings.Contains(w, "password of your dynamic DNS account") {
		t.Errorf("the new hub's page says %q", w)
	}
}
