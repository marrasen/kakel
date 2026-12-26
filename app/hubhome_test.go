package app

import (
	"bytes"
	"net/netip"
	"strconv"
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// A hub run inside kakel listens over UDP alone, and says on each control
// socket where it answers at home (relay.EventLAN's HubLAN). The roster
// names it by the home's public name, which the router sends back in from
// inside the house, and the kakel beside the hub reaches it on loopback: the
// way that wins the control socket says nothing of the LAN. So kakel tries
// the hub at each address at home too, on its own and with the pin
// checked, and notes the way beside the roster's: the network it is reached
// on so is home, and the two kakels at home meet directly (#507). An address
// in no network this computer is on, or a hub showing another certificate,
// notes nothing.
func TestTheHubsAddressAtHomeMakesItHome(t *testing.T) {
	l := startHubLaptop(t)
	// Loopback stands in for the LAN: the test hub listens there.
	onNets(t, lanNet{Addr: netip.MustParseAddr("127.0.0.1"), Prefix: netip.MustParsePrefix("127.0.0.0/8"), Key: "home", Known: true})
	was := lanDialable
	lanDialable = func(s string) bool {
		ap, err := netip.ParseAddrPort(s)
		return dialableLAN(s) || err == nil && ap.Addr().IsLoopback()
	}
	t.Cleanup(func() { lanDialable = was })
	a := netApp(t)
	l.joined(t, a, network.RoleAdmin)
	r, err := a.net.m.Roster()
	must(t, err)
	rl := r.Relays[0]
	if rl.Hub == nil {
		t.Fatal("the network's relay is no hub")
	}
	at := rl.HubAddrs()[0]
	key := rl.Address + lanRouteSuffix
	heard := func(rl network.Relay, at string) {
		a.netHeardLAN(a.net.ctx, a.net.m, rl, relay.NetEvent{Event: relay.EventLAN, HubLAN: []string{at}})
	}

	heard(rl, "192.168.77.5:"+strconv.Itoa(portAt(t, at)))
	moment(t, lanRelayWithin/2, a)
	if rt := a.net.lan.routes.of(key); rt != nil {
		t.Fatalf("an address in no network this computer is on was tried: %+v", rt)
	}
	other := rl
	other.Pin = bytes.Repeat([]byte{7}, 32)
	heard(other, at)
	moment(t, lanRelayWithin/2, a)
	if rt := a.net.lan.routes.of(key); rt != nil {
		t.Fatalf("a hub showing another certificate noted the way %+v", rt)
	}
	heard(rl, at)
	waitFor(t, a, "the hub's way at home to be noted", func() bool { return a.net.lan.routes.of(key) != nil })
	if rt := a.net.lan.routes.of(key); rt.remote.String() != "127.0.0.1" || rt.key != "home" {
		t.Fatalf("the hub reached at home noted %+v", rt)
	}
}
