package app

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/marrasen/kakel/network"
)

// A hub that shows kakel on the phones sends its own address for the page
// into its tunnel, beside the services' range. Another hub's code doesn't.
func TestAPhoneCodeRoutesItsHubsKakelAddress(t *testing.T) {
	p := network.Phone{ID: network.NewID(), Addr: netip.MustParseAddr("10.98.98.2")}
	rl := network.Relay{Address: "home.example.net:7443", WireGuard: &network.RelayWG{Key: make([]byte, 32), Port: 51820}}
	ticked := phoneConfig("key", p, rl, false, "home.example.net:51820", netip.MustParseAddr("10.98.100.3"))
	if !strings.Contains(ticked, "\nAllowedIPs = 10.98.99.0/24, 10.98.100.3/32\n") {
		t.Errorf("a ticked hub's code:\n%s", ticked)
	}
	plain := phoneConfig("key", p, rl, false, "home.example.net:51820", netip.Addr{})
	if !strings.Contains(plain, "\nAllowedIPs = 10.98.99.0/24\n") {
		t.Errorf("an unticked hub's code:\n%s", plain)
	}
}
