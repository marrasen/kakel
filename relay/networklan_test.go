package relay

import (
	"net"
	"slices"
	"strconv"
	"testing"

	"github.com/marrasen/kakel/network"
)

// A relay says where it answers on its LANs: the private address it is
// bound to, or every private address of the computer when it listens
// on all of them; never loopback, link-local or public ones.
func TestTheRelaySaysItsLANAddresses(t *testing.T) {
	fakeInterfaces(t, map[string][]string{
		"lo":   {"127.0.0.1/8", "::1/128"},
		"eth0": {"10.0.0.7/8", "192.168.1.5/24", "203.0.113.9/24", "169.254.3.3/16", "fd00::5/64"},
	})
	for _, c := range []struct {
		bound string
		want  []string
	}{
		{"[::]:7443", []string{"192.168.1.5:7443", "10.0.0.7:7443", "[fd00::5]:7443"}},
		{"0.0.0.0:7443", []string{"192.168.1.5:7443", "10.0.0.7:7443"}},
		{"192.168.1.5:7443", []string{"192.168.1.5:7443"}},
		{"127.0.0.1:7443", nil},
		{"203.0.113.9:7443", nil},
	} {
		a, err := net.ResolveTCPAddr("tcp", c.bound)
		if err != nil {
			t.Fatal(err)
		}
		if got := lanAddrs(a); !slices.Equal(got, c.want) {
			t.Errorf("bound to %s: %v, want %v", c.bound, got, c.want)
		}
	}
}

// fakeInterfaces gives lanAddrs these interfaces, by name, with their
// addresses as CIDR, for the test.
func fakeInterfaces(t *testing.T, ifcs map[string][]string) {
	t.Helper()
	was := lanInterfaces
	var out []lanIfc
	for name, cidrs := range ifcs {
		ifc := lanIfc{name: name}
		for _, s := range cidrs {
			ip, n, err := net.ParseCIDR(s)
			if err != nil {
				t.Fatal(err)
			}
			n.IP = ip
			ifc.addrs = append(ifc.addrs, n)
		}
		out = append(out, ifc)
	}
	lanInterfaces = func() ([]lanIfc, error) { return out, nil }
	t.Cleanup(func() { lanInterfaces = was })
}

// A computer with many Docker bridges has more private addresses than a
// kakel takes. The relay says the likeliest ones, the home LAN's first,
// and no more than a kakel takes.
func TestTheRelaySaysItsLikeliestLANAddressesFirst(t *testing.T) {
	ifcs := map[string][]string{"enp3s0": {"192.168.1.5/24"}, "docker0": {"172.17.0.1/16"}}
	for i := range 12 {
		ifcs["br-"+strconv.Itoa(i)] = []string{"172." + strconv.Itoa(18+i) + ".0.1/16"}
	}
	fakeInterfaces(t, ifcs)
	got := lanAddrs(&net.UDPAddr{IP: net.IPv4zero, Port: 51820})
	if len(got) != network.MostInviteLAN {
		t.Fatalf("%d addresses, want %d: %v", len(got), network.MostInviteLAN, got)
	}
	if got[0] != "192.168.1.5:51820" {
		t.Errorf("the home LAN's address is not first: %v", got)
	}
}
