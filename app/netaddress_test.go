package app

import (
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
)

// Each kind of address a router may show is judged, with what to do, and the
// steps go on with all that somebody's router really shows.
func TestTheRoutersAddressIsJudged(t *testing.T) {
	for _, c := range []struct {
		typed      string
		kind       WANKind
		tone, says string
		goes, dead bool
	}{
		{"", WANEmpty, "", "", false, false},
		{" 8.8.4.4 ", WANPublic, "good", "can work", true, false},
		{"::ffff:8.8.4.4", WANPublic, "good", "can work", true, false},
		{"10.20.0.7", WANPrivate, "unsure", "leading to this router, 10.20.0.7", true, false},
		{"192.168.0.2", WANPrivate, "unsure", "behind another router", true, false},
		{"100.72.14.9", WANShared, "bad", "CGNAT", true, true},
		{"2001:db8::44", WANIPv6, "bad", "IPv6", true, true},
		{"[2001:db8::44]", WANIPv6, "bad", "IPv6", true, true},
		{"0.0.0.0", WANNone, "bad", "connected to the internet", true, true},
		{"169.254.3.4", WANNone, "bad", "not an address on the internet", true, true},
		{"127.0.0.1", WANNone, "bad", "not an address on the internet", true, true},
		{"fd00::1", WANNone, "bad", "not an address on the internet", true, true},
		{"192.168.1.1", WANHome, "bad", "your router's address at home", false, false},
		{"192.168.1.20", WANHome, "bad", "this computer's address at home", false, false},
		{"8.8.4", WANWrong, "bad", "four numbers with dots", false, false},
		{"home.example.com", WANWrong, "bad", "This is a name", false, false},
	} {
		w := JudgeWAN(c.typed, "192.168.1.1", "192.168.1.20")
		if w.Kind != c.kind || w.Says.Tone != c.tone || !strings.Contains(w.Says.Text, c.says) || w.Goes() != c.goes || w.Dead() != c.dead {
			t.Errorf("%q is judged %q, goes %v, dead %v: %+v", c.typed, w.Kind, w.Goes(), w.Dead(), w.Says)
		}
	}
}

// Where a name leads is compared with what the router shows.
func TestWhereTheNameLeadsIsCompared(t *testing.T) {
	ips := func(s ...string) (out []netip.Addr) {
		for _, a := range s {
			out = append(out, netip.MustParseAddr(a))
		}
		return out
	}
	const name = "home.example.com"
	public, private, shared, six := JudgeWAN("8.8.4.4", "", ""), JudgeWAN("10.20.0.7", "", ""), JudgeWAN("100.72.14.9", "", ""), JudgeWAN("2001:db8::44", "", "")
	for _, c := range []struct {
		what       string
		at         []netip.Addr
		err        error
		wan        WAN
		later      bool
		tone, says string
	}{
		{"there", ips("8.8.4.4"), nil, public, false, "good", "leads to 8.8.4.4, the address your router shows."},
		{"there among others", ips("2001:db8::44", "8.8.4.4"), nil, public, false, "good", "the address your router shows"},
		{"elsewhere", ips("8.8.8.8"), nil, public, false, "unsure", "but your router shows 8.8.4.4. A new name can take some minutes"},
		{"elsewhere, later", ips("8.8.8.8"), nil, public, true, "unsure", "but your router showed 8.8.4.4."},
		{"not found", nil, &net.DNSError{IsNotFound: true}, public, false, "bad", "has no address"},
		{"nothing", nil, nil, public, false, "bad", "has no address"},
		{"no internet", nil, errors.New("timeout"), public, false, "unsure", "isn't found. Check the spelling, and that the name is turned on in your router. If it is, check that this computer is on the internet."},
		{"a lookup that fails", nil, &net.DNSError{Err: "server misbehaving", IsTemporary: true}, public, false, "unsure", "turned on in your router"},
		{"at home", ips("192.168.1.20"), nil, public, false, "bad", "Nobody outside"},
		{"behind another router", ips("8.8.4.4"), nil, private, false, "unsure", "outer router"},
		{"shared", ips("8.8.4.4"), nil, shared, false, "unsure", "can't work"},
		{"IPv6", ips("2001:db8::44"), nil, six, false, "unsure", "Only networks with IPv6"},
		{"a server's", ips("8.8.4.4"), nil, WAN{}, false, "good", "leads to 8.8.4.4."},
		{"a server's, IPv6", ips("2001:db8::44"), nil, WAN{}, false, "unsure", "IPv6 only"},
	} {
		got := nameSays(name, c.at, c.err, c.wan, c.later)
		if got.Tone != c.tone || !strings.Contains(got.Text, c.says) {
			t.Errorf("%s: %+v", c.what, got)
		}
		if c.later && strings.Contains(got.Text, "go on") {
			t.Errorf("%s: the Network page speaks as the step does: %q", c.what, got.Text)
		}
	}
	for host, ok := range map[string]bool{"home.example.com": true, "8.8.4.4": true, "[2001:db8::44]": true, "nas": false, "": false, "a b.c": false, "home.": false} {
		if HomeName(host) != ok {
			t.Errorf("%q is a home's name: %v", host, !ok)
		}
	}
}
