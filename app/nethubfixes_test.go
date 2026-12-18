package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/netip"
	"os"
	"strings"
	"testing"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// A kakel reached through a hub with a made-up name has the hub's public
// name on its card, or "the hub" for one with none: never the made-up
// name. A relay with a real address keeps it.
func TestAKakelCardNeverSaysAMadeUpName(t *testing.T) {
	named := network.Relay{Address: network.HubAddress(), Hub: &network.Hub{Port: 51820, Hosts: []string{"home.example.net"}}}
	bare := network.Relay{Address: network.HubAddress(), Hub: &network.Hub{Port: 51820}}
	plain := network.Relay{Address: "picard.example.net:7443"}
	r := &network.Roster{Relays: []network.Relay{named, bare, plain}}
	for _, c := range []struct{ addr, want string }{
		{named.Address, "home.example.net"},
		{bare.Address, "the hub"},
		{network.HubAddress(), "the hub"},
		{plain.Address, plain.Address},
	} {
		got := relayCalled(r, c.addr)
		if got != c.want || strings.Contains(got, ".invalid") {
			t.Errorf("%s is called %q, want %q", c.addr, got, c.want)
		}
	}
}

// The cards showNetwork builds, for a network on a hub with a made-up
// name: the relay each kakel is reached through, and the relay a card
// with no way of its own falls back to, are called by the hub's public
// name, and nothing the network page or a card shows says the made-up
// name.
func TestKakelCardsOnAHubNeverSayTheMadeUpName(t *testing.T) {
	l := startHubLaptop(t)
	a := netApp(t)
	l.joined(t, a, network.RoleServer)
	waitFor(t, a, "the laptop's card", func() bool { _, ok := device(a, "admin"); return ok })
	n := a.st.Network
	if len(n.Relays) != 1 || n.Relays[0].Called != "127.0.0.1" {
		t.Fatalf("the hub is called %+v", n.Relays)
	}
	if w := n.Relays[0].Where; !strings.HasPrefix(w, "127.0.0.1, UDP port ") {
		t.Errorf("the hub is at %q", w)
	}
	for _, d := range n.Devices {
		if strings.Contains(d.Via, ".invalid") || strings.Contains(d.Via, "UDP port") {
			t.Errorf("%s is reached via %q", d.Name, d.Via)
		}
	}
	shown := fmt.Sprintf("%v %v %q %q %v", n.Devices, n.Relays[0].Called, n.Relays[0].Where, n.Relay, n.ForkWait)
	if strings.Contains(shown, ".invalid") {
		t.Errorf("the network page says the made-up name: %s", shown)
	}
}

// A hub with no public name needs one for phones: its made-up name is
// never looked up nor given to a phone as an endpoint, and Add a phone
// says where the hub is instead.
func TestAHubWithNoPublicNameNeedsOneForPhones(t *testing.T) {
	looked := 0
	was := network.LookupHost
	network.LookupHost = func(ctx context.Context, host string) ([]netip.Addr, error) {
		looked++
		return nil, errors.New("no such host")
	}
	t.Cleanup(func() { network.LookupHost = was })
	rl := network.Relay{Address: network.HubAddress(), Hub: &network.Hub{Port: 51820},
		WireGuard: &network.RelayWG{Key: make([]byte, 32), Port: 51820}}
	if !phoneHostPrivate(rl) {
		t.Error("a hub with no public name counts as public")
	}
	if looked != 0 {
		t.Errorf("the made-up name was looked up %d times", looked)
	}
	if ep := relay.WGEndpoint(rl); ep != "" {
		t.Errorf("a phone would dial %q", ep)
	}
	if says := phoneHostWords("Home", rl); strings.Contains(says, ".invalid") || !strings.Contains(says, "UDP port 51820 at home") {
		t.Errorf("Add a phone says %q", says)
	}
	rl.Hub.Hosts = []string{"home.example.net"}
	if ep := relay.WGEndpoint(rl); ep != "home.example.net:51820" {
		t.Errorf("with a public name a phone dials %q", ep)
	}
}

// A relay whose WireGuard key changed keeps the public name phones reach
// it at, whether Let kakels in over UDP or Add a phone writes the key.
func TestANewWireGuardKeyKeepsTheHost(t *testing.T) {
	rl := network.Relay{Address: "home.example.net:7443", WireGuard: &network.RelayWG{Key: make([]byte, 32), Port: 51820, Host: "phones.example.net"}}
	key := bytes.Repeat([]byte{7}, 32)
	wg := relayWGKeepingHost(rl, key, 51821)
	if wg.Host != "phones.example.net" || !bytes.Equal(wg.Key, key) || wg.Port != 51821 {
		t.Errorf("the new WireGuard is %+v", wg)
	}
	if wg := relayWGKeepingHost(network.Relay{Address: rl.Address}, key, 51820); wg.Host != "" {
		t.Errorf("a relay with none got the host %q", wg.Host)
	}
}

// A hub whose WireGuard key is live but which lost its public name has
// no endpoint a phone can dial: its code holds no text, never a config
// with "Endpoint = " and nothing after it.
func TestAPhoneCodeWithNoEndpointHasNoText(t *testing.T) {
	a := netApp(t)
	rl := network.Relay{Address: network.HubAddress(), Hub: &network.Hub{Port: 51820},
		WireGuard: &network.RelayWG{Key: bytes.Repeat([]byte{7}, 32), Port: 51820}}
	r := &network.Roster{Relays: []network.Relay{rl}}
	a.net.roster = r
	add := &phoneAdding{step: 1, codes: []phoneCodeAt{{addr: rl.Address}}, key: HidePhoneText("key"), reached: map[int]bool{}}
	c := a.phoneCode(add, r)
	if text := c.Text.Text(); text != "" {
		t.Fatalf("the code holds %q", text)
	}
	if strings.Contains(c.Relay, ".invalid") {
		t.Errorf("the code is for %q", c.Relay)
	}
	rl.Hub.Hosts = []string{"home.example.net"}
	if text := a.phoneCode(add, r).Text.Text(); !strings.Contains(text, "Endpoint = home.example.net:51820\n") {
		t.Errorf("with a public name the code holds %q", text)
	}
}

// What a sync with a hub that goes by a made-up name reports reaches the
// Window Log, the notice "The relay is behind" and the relay's line by
// where the hub is: the made-up name, kept for keys, is never said.
func TestAHubSyncReportSaysWhereTheHubIs(t *testing.T) {
	said := &syncLog{}
	log.SetOutput(io.MultiWriter(said, os.Stderr))
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	a := netApp(t)
	rl := network.Relay{Address: network.HubAddress(), Hub: &network.Hub{Port: 51820, Hosts: []string{"home.example.net"}}}
	a.net.roster = &network.Roster{Relays: []network.Relay{rl}}
	a.net.relays = map[string]*netRelayHere{rl.Address: {reached: true}}
	stale := "The relay at " + rl.Where() + " holds back the shared machine x: its head names revision 2, and this kakel holds 1."
	for _, rep := range []netmember.SyncReport{
		{Relay: rl.Address, Where: rl.Where(), RosterRefilled: true, Stale: []string{stale}},
		{Relay: rl.Address, Where: rl.Where(), Refilled: 3},
	} {
		a.netSynced(rl.Address, rep, errors.New("the relay at "+rl.Where()+" didn't take this kakel's edits"))
	}
	if s := said.String(); strings.Contains(s, ".invalid") || !strings.Contains(s, "the relay at home.example.net, UDP port 51820 lacked") ||
		!strings.Contains(s, "sync with the relay at home.example.net, UDP port 51820:") {
		t.Errorf("the Window Log says:\n%s", s)
	}
	// Its Key, the made-up name among it, is for telling notices apart,
	// and is never shown.
	var notices string
	for _, n := range a.st.Notices {
		notices += n.Title + ": " + n.Body + "\n"
	}
	if strings.Contains(notices, ".invalid") || !strings.Contains(notices, "The relay is behind: The relay at home.example.net") {
		t.Errorf("the notices are %s", notices)
	}
	if p := a.net.relays[rl.Address].problem; strings.Contains(p, ".invalid") {
		t.Errorf("the relay's line says %q", p)
	}
}
