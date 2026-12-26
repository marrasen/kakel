package app

import (
	"context"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// homeLeadsTo has the home's name, and any other, lead to at from now on.
func homeLeadsTo(t *testing.T, at string) {
	t.Helper()
	was := network.LookupHost
	t.Cleanup(func() { network.LookupHost = was })
	network.LookupHost = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr(at)}, nil
	}
}

// The hub's computer died, and the laptop, in another place, takes its place.
// The home's name leads to the old place's router: the page asks for this
// place's address, says that the name leads elsewhere and what to do, and so
// does the new sheet's page. Once the hub is known by another name, the page
// says who hasn't come to it, and what to do on each (#475).
func TestAHubTakenOverInAnotherPlaceSaysSo(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	code := desk.st.Network.Code
	home := oldHubName(lap.net.roster.Relays[0])
	if code == "" || home == "" {
		t.Fatalf("the test has no recovery code, or no home's name: %q", home)
	}
	homeLeadsTo(t, "203.0.113.10")
	desk.hubClose()
	desk.net.stop()
	waitAll(t, "the laptop to lose the hub", func() bool { lap.showNetwork(); return !lap.st.Network.Reached }, lap)
	lap.handle(NetworkNewHub{})
	waitAll(t, "the page to ask where this is", func() bool {
		lap.showNetwork()
		h := lap.st.Network.NewHub
		return h != nil && h.AskWAN
	}, lap)
	if h := lap.st.Network.NewHub; h.Elsewhere != "" || h.Home != home {
		t.Fatalf("before the address is known it says %+v", h)
	}
	logged := logInto(t)
	lap.handle(NetworkNewHubWAN{WAN: "203.0.113.20"})
	lap.showNetwork()
	h := lap.st.Network.NewHub
	if !h.AskWAN || h.WANSays.Tone != "good" || !strings.HasPrefix(h.Elsewhere, home+" leads to 203.0.113.10, and the router here has 203.0.113.20") {
		t.Fatalf("with the address typed it says %+v", h)
	}
	if !strings.Contains(logged.String(), "this computer is in another place than the old hub") {
		t.Error("that isn't logged")
	}
	if lap.hubKept().WAN != "203.0.113.20" {
		t.Errorf("the router's address isn't kept: %+v", lap.hubKept())
	}
	lap.handle(NetworkNewHubGo{Sheet: code})
	waitAll(t, "the new sheet", func() bool { return lap.st.Network.Sheet != nil }, lap)
	if s := lap.st.Network.Sheet; s.Elsewhere != h.Elsewhere || s.OldDevice != desk.net.info.Device {
		t.Errorf("the sheet's page says %q, and offers to remove %q", s.Elsewhere, s.OldDevice)
	}
	// Removed, the old one is offered no more.
	was := lap.net.roster
	gone := was.Next()
	gone.Drop(desk.net.info.Device)
	lap.net.roster = &gone
	if s := lap.sheetState(); s == nil || s.OldDevice != "" {
		t.Errorf("removed, the sheet's page offers %+v", s)
	}
	lap.net.roster = was
	if n := lastSaid(lap, "hub now"); !strings.HasPrefix(n.Body, "On the router here, forward UDP port") || strings.Contains(n.Body, "old hub") {
		t.Errorf("it says %+v", n)
	}
	if k := lap.hubKept(); k.MovedFrom != home {
		t.Fatalf("the move isn't noted: %+v", k)
	}
	// Still known by the old name: nobody is told anything.
	lap.showNetwork()
	if hub := lap.st.Network.Hub; hub == nil || hub.Moved != nil {
		t.Fatalf("the hub says %+v", hub)
	}
	// As Change router and address… gives this place's own name.
	r := lap.net.roster.Next()
	r.Relays[0].Hub.Hosts = []string{"office.example.net"}
	lap.net.roster = &r
	lap.showNetwork()
	mv := lap.st.Network.Hub.Moved
	name := lap.kakelCalled(desk.net.info.Device)
	if mv == nil || mv.Name != "office.example.net" || mv.Old != home || mv.OldIsAddress || !slices.Equal(mv.Laptops, []string{name}) || len(mv.Servers) > 0 {
		t.Fatalf("who hasn't come: %+v", mv)
	}
	// Seen since, it came. Saying so writes nothing to disk.
	dir, err := lap.hubDir()
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(filepath.Join(dir, hubFile))
	if err != nil {
		t.Fatal(err)
	}
	lap.net.seen[desk.net.info.Device] = time.Now()
	lap.showNetwork()
	if mv := lap.st.Network.Hub.Moved; mv != nil {
		t.Errorf("the desktop came, and the page says %+v", mv)
	}
	if after, err := os.Stat(filepath.Join(dir, hubFile)); err != nil || !after.ModTime().Equal(before.ModTime()) || after.Size() != before.Size() {
		t.Errorf("showing the hub wrote %s", hubFile)
	}
}

// A home with no name, whose hub the computers find at the router's address. A
// laptop in another place, where the router shows another address, takes the
// hub over: the page says that this is another place than the old hub's, and
// later who still looks for it at the old address (#475).
func TestAnOldHubFoundByAddressAloneIsInAnotherPlaceToo(t *testing.T) {
	a := &app{}
	b := &becoming{old: network.Relay{Address: "hub-x.invalid:1", Hub: &network.Hub{Port: 24873, Hosts: []string{"203.0.113.10"}}}}
	a.hubLookOld(b)
	if !b.oldLooked || !slices.Equal(b.oldAt, []netip.Addr{netip.MustParseAddr("203.0.113.10")}) {
		t.Fatalf("the old hub's address is %v, looked %v", b.oldAt, b.oldLooked)
	}
	b.wan = "203.0.113.20"
	says := a.hubElsewhere(b)
	if !strings.HasPrefix(says, "Your computers find the hub at 203.0.113.10, the address of the router where it was, and the router here has 203.0.113.20") {
		t.Errorf("the page says %q", says)
	}
	b.wan = "203.0.113.10"
	if says := a.hubElsewhere(b); says != "" {
		t.Errorf("at the same router, the page says %q", says)
	}
	// A private address is no place on the internet.
	if host := oldHubName(network.Relay{Hub: &network.Hub{Hosts: []string{"192.168.1.20"}}}); host != "" {
		t.Errorf("the hub at a private address is said to be found at %q", host)
	}
}

// A laptop that was away doesn't find the hub that took the old one's place in
// another place. Its new address, typed under Every hub, in order, finds it,
// though its certificate is another (#475).
func TestTheHubsNewAddressFindsAHubElsewhere(t *testing.T) {
	desk, laps, _ := hubAndKakels(t, 2)
	lap, away := laps[0], laps[1]
	code := desk.st.Network.Code
	away.net.stop()
	desk.hubClose()
	desk.net.stop()
	waitAll(t, "the laptop to lose the hub", func() bool { lap.showNetwork(); return !lap.st.Network.Reached }, lap)
	lap.handle(NetworkNewHub{})
	lap.handle(NetworkNewHubGo{Sheet: code})
	waitAll(t, "the hub on the laptop", func() bool { return lap.st.Network.Hub != nil && lap.st.Network.Hub.Runs }, lap)
	woke := wokenUp(t, away)
	old := woke.net.roster.Relays[0]
	pin := lap.hub.srv.Pin()
	if woke.net.roster.RelayByPin(pin) != nil {
		t.Fatal("the one away knows the new hub already")
	}
	woke.handle(NetworkHubAt{Relay: old.Address, At: net.JoinHostPort("127.0.0.1", strconv.Itoa(lap.hub.port))})
	waitAll(t, "the new hub found", func() bool { return woke.net.roster != nil && woke.net.roster.RelayByPin(pin) != nil }, lap, woke)
	waitAll(t, "it to say so", func() bool { return lastSaid(woke, "answered at 127.0.0.1:"+strconv.Itoa(lap.hub.port)).Title != "" }, lap, woke)
	if n := lastSaid(woke, "Couldn't reach the hub there"); n.Title != "" {
		t.Errorf("it says %+v", n)
	}
}
