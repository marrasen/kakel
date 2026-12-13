package relay

import (
	"net"
	"slices"
	"testing"
)

// A relay says where it answers on its LANs: the private address it is
// bound to, or every private address of the computer when it listens
// on all of them; never loopback, link-local or public ones.
func TestTheRelaySaysItsLANAddresses(t *testing.T) {
	was := interfaceAddrs
	interfaceAddrs = func() ([]net.Addr, error) {
		var out []net.Addr
		for _, s := range []string{"127.0.0.1/8", "192.168.1.5/24", "10.0.0.7/8", "203.0.113.9/24", "169.254.3.3/16", "fd00::5/64", "::1/128"} {
			ip, n, err := net.ParseCIDR(s)
			if err != nil {
				t.Fatal(err)
			}
			n.IP = ip
			out = append(out, n)
		}
		return out, nil
	}
	t.Cleanup(func() { interfaceAddrs = was })
	for _, c := range []struct {
		bound string
		want  []string
	}{
		{"[::]:7443", []string{"10.0.0.7:7443", "192.168.1.5:7443", "[fd00::5]:7443"}},
		{"0.0.0.0:7443", []string{"10.0.0.7:7443", "192.168.1.5:7443"}},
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
