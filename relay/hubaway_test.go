//go:build !js

package relay

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"net"
	"net/netip"
	"testing"
	"time"
)

// onLinks has this computer's interfaces be ifcs for the test.
func onLinks(t *testing.T, ifcs ...lanIfc) {
	t.Helper()
	was := lanInterfaces
	lanInterfaces = func() ([]lanIfc, error) { return ifcs, nil }
	t.Cleanup(func() { lanInterfaces = was })
}

// Only an address out on the internet says the router forwards the
// hub's port, over IPv4: not this computer, a home, a link or a
// carrier's own, and not IPv6.
func TestReachedFromAway(t *testing.T) {
	onLinks(t)
	for at, want := range map[string]bool{
		"127.0.0.1": false, "192.168.1.20": false, "10.0.0.5": false, "172.16.4.4": false,
		"100.64.1.1": false, "169.254.3.3": false, "::1": false, "fe80::1": false, "fd00::5": false,
		"203.0.113.7": true, "::ffff:198.51.100.2": true,
		"2001:db8::7": false, // IPv6 says nothing of the IPv4 forward
	} {
		s := &NetworkServer{}
		s.sawFrom(&net.UDPAddr{IP: net.ParseIP(at), Port: 4000}, nil)
		if got := s.ReachedFromAway(); got != want {
			t.Errorf("a kakel from %s: %v", at, got)
		}
		s = &NetworkServer{}
		s.sawFromAt(net.JoinHostPort(at, "51820"), "p1")
		if got := s.ReachedFromAway(); got != want {
			t.Errorf("a phone from %s: %v", at, got)
		}
	}
}

// A kakel of the house with a global IPv6 address, on the hub's own
// network, says nothing of the router; one from another network does.
func TestReachedFromAwayNotFromTheHubsOwnNetwork(t *testing.T) {
	_, home6, _ := net.ParseCIDR("2001:db8:1::5/64")
	home6.IP = net.ParseIP("2001:db8:1::5")
	_, home4, _ := net.ParseCIDR("198.51.100.5/24")
	home4.IP = net.ParseIP("198.51.100.5")
	onLinks(t, lanIfc{name: "eth0", addrs: []net.Addr{home6, home4}})
	for at, want := range map[string]bool{
		"2001:db8:1::9": false, "198.51.100.77": false,
		"2001:db8:2::9": false, "203.0.113.7": true, // IPv6 proves no IPv4 forward
	} {
		s := &NetworkServer{}
		s.sawFrom(&net.UDPAddr{IP: net.ParseIP(at), Port: 4000}, nil)
		if got := s.ReachedFromAway(); got != want {
			t.Errorf("a kakel from %s: %v", at, got)
		}
		s = &NetworkServer{}
		s.sawFromAt(net.JoinHostPort(at, "51820"), "p1")
		if got := s.ReachedFromAway(); got != want {
			t.Errorf("a phone from %s: %v", at, got)
		}
	}
}

// Only a QUIC connection let in, past the door key and the client
// certificate, says the router forwards the hub's UDP port: a TCP
// connection, bare or with its TLS done, says nothing, nor does QUIC
// without the door key or with a key not let in. Every address counts as
// away here, so only what came in decides.
func TestReachedFromAwayOnlyByALetInQUIC(t *testing.T) {
	was := cameFromAway
	cameFromAway = func(netip.Addr) bool { return true }
	t.Cleanup(func() { cameFromAway = was })
	n := newHubNet(t)
	s, addr := n.running()
	if s.ReachedFromAway() {
		t.Fatal("the roster pushed over TCP counts")
	}
	// A port scanner: a bare TCP connection.
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	_ = c.Close()
	// TCP with its TLS done, and a request answered.
	if _, err := n.client(n.laptop.key).Rosters(ctx(t), 0); err != nil {
		t.Fatal(err)
	}
	_, stranger, _ := ed25519.GenerateKey(rand.Reader)
	cfg, err := clientTLS(s.Pin(), stranger)
	if err != nil {
		t.Fatal(err)
	}
	if tc, err := tls.Dial("tcp", addr, cfg); err == nil {
		_ = tc.Handshake()
		_ = tc.Close()
	}
	if s.ReachedFromAway() {
		t.Fatal("a TCP connection counts")
	}
	// QUIC with another door key, and with a key not let in.
	door := n.quic(n.laptop.key)
	door.Hub.Door = NewDoorKey()
	_, _ = door.Rosters(ctx(t), 0)
	_, _ = n.quic(stranger).Rosters(ctx(t), 0)
	if s.ReachedFromAway() {
		t.Fatal("QUIC not let in counts")
	}
	// A kakel let in over QUIC.
	if _, err := n.quic(n.laptop.key).Rosters(ctx(t), 0); err != nil {
		t.Fatal(err)
	}
	awaitHub(t, 5*time.Second, "a kakel let in over QUIC counts", s.ReachedFromAway)
}
