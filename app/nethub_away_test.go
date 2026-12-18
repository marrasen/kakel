package app

import (
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// onIfaces has this computer seem to have the interfaces ifs alone, each
// with its addresses and prefixes, for the test.
func onIfaces(t *testing.T, ifs ...[]string) {
	t.Helper()
	var out [][]netip.Prefix
	for _, ifc := range ifs {
		var ps []netip.Prefix
		for _, p := range ifc {
			ps = append(ps, netip.MustParsePrefix(p))
		}
		out = append(out, ps)
	}
	f := func() [][]netip.Prefix { return out }
	was := ifaceNetsFor.Swap(&f)
	t.Cleanup(func() { ifaceNetsFor.Store(was) })
}

// A kakel that reaches the hub over UDP at a public address from a
// network that isn't home keeps so: the port forward works from outside.
// Over TCP, at a private address, from home, or at an address on a
// network this computer is on (home over IPv6, a public IPv4 LAN), it
// doesn't. IPv4 and IPv6 are kept apart.
func TestHubReachedFromAwayIsKept(t *testing.T) {
	home := lanNet{Addr: netip.MustParseAddr("192.168.1.23"), Prefix: netip.MustParsePrefix("192.168.1.0/24"), Key: "home", Known: true}
	// At home the one interface has the home network and a public IPv6
	// one; at a café another has neither.
	onIfaces(t, []string{"192.168.1.23/24", "2001:db8:1:1::23/64"}, []string{"10.9.9.9/8", "2001:db8:9:9::7/64"},
		[]string{"198.51.100.23/24"})
	rl := network.Relay{Address: network.HubAddress(), Hub: &network.Hub{Port: 51820, Hosts: []string{"home.example.net"}}}
	public := &net.UDPAddr{IP: net.ParseIP("203.0.113.9"), Port: 51820}
	public6 := &net.UDPAddr{IP: net.ParseIP("2001:db8:5::9"), Port: 51820}
	udp := func(ip string) *net.UDPAddr { return &net.UDPAddr{IP: net.ParseIP(ip), Port: 4000} }
	for _, c := range []struct {
		name          string
		local, remote net.Addr
		want4, want6  bool
	}{
		{"from a café over UDP", udp("10.9.9.9"), public, true, false},
		{"from a café over IPv6", udp("2001:db8:9:9::7"), public6, false, true},
		{"from home over UDP", udp(home.Addr.String()), public, false, false},
		{"from home over IPv6, at its public address", udp("2001:db8:1:1::23"), public6, false, false},
		{"at home over IPv6, on the same network", udp("2001:db8:1:1::23"), &net.UDPAddr{IP: net.ParseIP("2001:db8:1:1::5"), Port: 51820}, false, false},
		{"on a public IPv4 LAN", udp("198.51.100.23"), &net.UDPAddr{IP: net.ParseIP("198.51.100.5"), Port: 51820}, false, false},
		{"from a café over TCP", &net.TCPAddr{IP: net.ParseIP("10.9.9.9"), Port: 4000}, &net.TCPAddr{IP: public.IP, Port: 7443}, false, false},
		{"at the hub's LAN address", udp("10.9.9.9"), &net.UDPAddr{IP: net.ParseIP("192.168.1.5"), Port: 51820}, false, false},
		{"through Tailscale", udp("100.100.1.2"), &net.UDPAddr{IP: net.ParseIP("100.101.2.3"), Port: 51820}, false, false},
	} {
		a := &app{events: make(chan func(), 1)}
		a.net.lan.nets = []lanNet{home}
		a.net.lan.kept.mark(home.Key, lanWhyRelay, time.Now())
		m := &netmember.Member{Dir: t.TempDir()}
		a.netNoteAway(m, rl, nil)(c.local, c.remote)
		select {
		case f := <-a.events:
			f()
		default:
		}
		got4, got6 := !m.ReachedFromAway(rl.Address, false).IsZero(), !m.ReachedFromAway(rl.Address, true).IsZero()
		if got4 != c.want4 || got6 != c.want6 {
			t.Errorf("%s: kept IPv4 %v and IPv6 %v, want %v and %v", c.name, got4, got6, c.want4, c.want6)
		}
	}
}

// Stop using TCP… says when this kakel hasn't reached the hub from
// outside yet, and asks to try first; reached over IPv6 alone, it says
// IPv4 is untried. It always says where the door key is, for a recovery
// over UDP.
func TestStopTCPWordsAskToTryFirst(t *testing.T) {
	untried := stopTCPWords("home", "7443", 51820, false, false)
	if !strings.Contains(untried, "Try it first") || !strings.Contains(untried, "UDP port 51820") {
		t.Errorf("untried: %s", untried)
	}
	only6 := stopTCPWords("home", "7443", 51820, false, true)
	if !strings.Contains(only6, "Try it first") || !strings.Contains(only6, "IPv6 only") || !strings.Contains(only6, "over IPv4") {
		t.Errorf("over IPv6 alone: %s", only6)
	}
	for _, tried := range []string{stopTCPWords("home", "7443", 51820, true, false), stopTCPWords("home", "7443", 51820, true, true)} {
		if strings.Contains(tried, "Try it first") || !strings.Contains(tried, "over IPv4") {
			t.Errorf("tried: %s", tried)
		}
	}
	for _, s := range []string{untried, only6} {
		if !strings.Contains(s, "door_key") {
			t.Errorf("no word of where the door key is: %s", s)
		}
	}
}

// A public name typed beside a claim line may carry the hub's own port,
// or one when the line names none; another port is turned down in words,
// not dropped.
func TestHubFromClaimTakesThePortTyped(t *testing.T) {
	line := func(port string) string {
		s := "kakel-claim udp=192.168.1.5:51820 fingerprint=SHA256:" + strings.Repeat("A", 43) + " door=" +
			"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=" + " token=x"
		if port != "" {
			s = strings.Replace(s, " fingerprint", " port="+port+" fingerprint", 1)
		}
		return s
	}
	rl, _, _, _, err := hubFromClaim(line("51820"), "home.example.net:51820")
	if err != nil || rl.Hub.Port != 51820 || rl.Hub.Hosts[0] != "home.example.net" {
		t.Fatalf("the hub's own port: %+v, %v", rl.Hub, err)
	}
	if _, _, _, _, err := hubFromClaim(line("51820"), "home.example.net:4000"); err == nil || !strings.Contains(err.Error(), "51820") {
		t.Errorf("another port: %v", err)
	}
	if ClaimLineHasHost(line("51820")) || !ClaimLineHasHost(strings.Replace(line("51820"), " port=", " host=home.example.net port=", 1)) {
		t.Error("ClaimLineHasHost reads the line wrong")
	}
}
