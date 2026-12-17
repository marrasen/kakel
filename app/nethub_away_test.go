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

// A kakel that reaches the hub over UDP at a public address from a
// network that isn't home keeps so: the port forward works from outside.
// Over TCP, at a private address, or from home, it doesn't.
func TestHubReachedFromAwayIsKept(t *testing.T) {
	home := lanNet{Addr: netip.MustParseAddr("192.168.1.23"), Prefix: netip.MustParsePrefix("192.168.1.0/24"), Key: "home", Known: true}
	rl := network.Relay{Address: network.HubAddress(), Hub: &network.Hub{Port: 51820, Hosts: []string{"home.example.net"}}}
	public := &net.UDPAddr{IP: net.ParseIP("203.0.113.9"), Port: 51820}
	for _, c := range []struct {
		name          string
		local, remote net.Addr
		want          bool
	}{
		{"from a café over UDP", &net.UDPAddr{IP: net.ParseIP("10.9.9.9"), Port: 4000}, public, true},
		{"from home over UDP", &net.UDPAddr{IP: home.Addr.AsSlice(), Port: 4000}, public, false},
		{"from a café over TCP", &net.TCPAddr{IP: net.ParseIP("10.9.9.9"), Port: 4000}, &net.TCPAddr{IP: public.IP, Port: 7443}, false},
		{"at the hub's LAN address", &net.UDPAddr{IP: net.ParseIP("10.9.9.9"), Port: 4000}, &net.UDPAddr{IP: net.ParseIP("192.168.1.5"), Port: 51820}, false},
		{"through Tailscale", &net.UDPAddr{IP: net.ParseIP("100.100.1.2"), Port: 4000}, &net.UDPAddr{IP: net.ParseIP("100.101.2.3"), Port: 51820}, false},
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
		if got := !m.ReachedFromAway(rl.Address).IsZero(); got != c.want {
			t.Errorf("%s: kept %v, want %v", c.name, got, c.want)
		}
	}
}

// Stop using TCP… says when this kakel hasn't reached the hub from
// outside yet, and asks to try first; it always says where the door key
// is, for a recovery over UDP.
func TestStopTCPWordsAskToTryFirst(t *testing.T) {
	untried := stopTCPWords("home", "7443", 51820, true)
	if !strings.Contains(untried, "Try it first") || !strings.Contains(untried, "UDP port 51820") {
		t.Errorf("untried: %s", untried)
	}
	tried := stopTCPWords("home", "7443", 51820, false)
	if strings.Contains(tried, "Try it first") {
		t.Errorf("tried: %s", tried)
	}
	for _, s := range []string{untried, tried} {
		if !strings.Contains(s, "door key") {
			t.Errorf("no word of the door key: %s", s)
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
