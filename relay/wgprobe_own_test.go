//go:build !js

package relay

import (
	"testing"

	"github.com/marrasen/kakel/network"
)

// The relay's own entry is found by any of its pins or by its WireGuard
// key, so a certificate change under way still finds it.
func TestOwnRosterHostsFindsTheEntry(t *testing.T) {
	key := make([]byte, 32)
	key[0] = 7
	relays := []network.Relay{
		{Address: "other.example:443", Pin: []byte("other")},
		{Address: "home.example:443", Pin: []byte("before"), WireGuard: &network.RelayWG{Key: key, Host: "wg.example"}},
	}
	for name, c := range map[string]struct {
		pins [][]byte
		key  []byte
	}{
		"by the pin before": {pins: [][]byte{[]byte("now"), []byte("before")}},
		"by its key":        {pins: [][]byte{[]byte("now")}, key: key},
	} {
		got := ownRosterHosts(relays, c.pins, c.key)
		if len(got) != 2 || got[0] != "home.example" || got[1] != "wg.example" {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := ownRosterHosts(relays, [][]byte{[]byte("now")}, nil); got != nil {
		t.Errorf("no entry of its own: %q", got)
	}
}

// A probe of an endpoint named as this relay's own host, or while its
// own host can't be looked up, is refused.
func TestProbeEndpointRefusesOwnHost(t *testing.T) {
	s := &NetworkServer{}
	if _, err := s.probeEndpoint(t.Context(), "Home.Example.:51820", []string{"home.example"}); err == nil {
		t.Fatal("probed this relay's own host by name")
	}
	if _, err := s.probeEndpoint(t.Context(), "93.184.215.14:51820", []string{"no-such-host.invalid"}); err == nil {
		t.Fatal("probed while this relay's own host couldn't be looked up")
	}
}
