package netmember

import (
	"net/netip"
	"testing"

	"github.com/marrasen/kakel/network"
)

// A hub put in its own place keeps its tick to show kakel on the phones
// when the same kakel runs it, with a new certificate. Moved to another
// computer, it starts unticked.
func TestPutHubCarriesTheKakelTick(t *testing.T) {
	const old = "hub-01020304.kakel.invalid:1"
	addr := netip.MustParseAddr("10.98.100.1")
	roster := func() *network.Roster {
		return &network.Roster{
			Relays:    []network.Relay{{Address: old, Pin: make([]byte, 32), Hub: &network.Hub{Device: "desk", Port: 51820}}},
			KakelHubs: []network.KakelHub{{Hub: old, Addr: addr}},
		}
	}
	for _, c := range []struct {
		name, device string
		keeps        bool
	}{
		{"the same kakel", "desk", true},
		{"another computer", "nas", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := roster()
			to := network.HubAddress()
			if err := putHub(r, old, network.Relay{Address: to, Pin: []byte{1}, Hub: &network.Hub{Device: c.device, Port: 51820}}); err != nil {
				t.Fatal(err)
			}
			got, ok := r.KakelHubEntry(to)
			if ok != c.keeps || ok && got.Addr != addr {
				t.Errorf("the new entry's address: %+v %v", got, ok)
			}
		})
	}
}
