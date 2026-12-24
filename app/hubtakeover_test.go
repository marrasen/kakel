package app

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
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
