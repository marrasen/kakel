package app

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"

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
