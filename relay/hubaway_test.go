//go:build !js

package relay

import (
	"net"
	"testing"
)

// Only an address out on the internet says the router forwards the
// hub's port: not this computer, a home, a link or a carrier's own.
func TestReachedFromAway(t *testing.T) {
	for at, want := range map[string]bool{
		"127.0.0.1": false, "192.168.1.20": false, "10.0.0.5": false, "172.16.4.4": false,
		"100.64.1.1": false, "169.254.3.3": false, "::1": false, "fe80::1": false, "fd00::5": false,
		"203.0.113.7": true, "2001:db8::7": true, "::ffff:198.51.100.2": true,
	} {
		s := &NetworkServer{}
		s.sawFrom(&net.UDPAddr{IP: net.ParseIP(at), Port: 4000})
		if got := s.ReachedFromAway(); got != want {
			t.Errorf("a kakel from %s: %v", at, got)
		}
		s = &NetworkServer{}
		s.sawFromAt(net.JoinHostPort(at, "51820"))
		if got := s.ReachedFromAway(); got != want {
			t.Errorf("a phone from %s: %v", at, got)
		}
	}
	s := &NetworkServer{}
	s.sawFrom(&net.TCPAddr{IP: net.ParseIP("203.0.113.9"), Port: 443})
	if !s.ReachedFromAway() {
		t.Error("a kakel over TCP from away isn't seen")
	}
}
