//go:build !js

package relay

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"

	"github.com/marrasen/kakel/network"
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

// Who came in over IPv6 is known too, though it says nothing of the port
// forward. The last of either kind is the last one.
func TestAVisitorOverIPv6IsKnown(t *testing.T) {
	onLinks(t)
	s := &NetworkServer{}
	s.sawFrom(&net.UDPAddr{IP: net.ParseIP("2001:db8::7"), Port: 4000}, nil)
	if in, ok := s.LastFromAway(); !ok || !in.V6() {
		t.Errorf("a laptop came in from outside over IPv6, and the hub says %+v, %v", in, ok)
	}
	if s.ReachedFromAway() {
		t.Error("IPv6 shows the port forward to work")
	}
	s.sawFromAt("203.0.113.7:51820", "p1")
	if in, _ := s.LastFromAway(); in.V6() || in.ID != "p1" || !s.ReachedFromAway() {
		t.Errorf("after a phone over IPv4 the last one is %+v", in)
	}
	s.sawFromAt("[2001:db8::9]:51820", "p2")
	if in, _ := s.LastFromAway(); in.ID != "p2" || !s.ReachedFromAway() {
		t.Errorf("after another over IPv6 the last one is %+v", in)
	}
}

// Some routers send a connection from home to the home's own public address back
// in with that address as its sender. It comes from inside, also when the address
// is known only after it came.
func TestBackInThroughTheHomesRouterIsNotOutside(t *testing.T) {
	onLinks(t)
	at := func(s *NetworkServer) {
		s.sawFrom(&net.UDPAddr{IP: net.ParseIP("203.0.113.7"), Port: 4000}, nil)
		s.sawFromAt("[2001:db8::7]:51820", "p1")
	}
	own := []netip.Addr{netip.MustParseAddr("203.0.113.7"), netip.MustParseAddr("2001:db8::7")}
	for name, tell := range map[string]func(*NetworkServer){
		"as the hub's names": func(s *NetworkServer) { s.SetHubHosts([]string{"home.example.com", "203.0.113.7", "2001:db8::7"}) },
		"as the home's own":  func(s *NetworkServer) { s.SetHomeAddrs(own) },
		"as IPv4 within IPv6": func(s *NetworkServer) {
			s.SetHomeAddrs([]netip.Addr{netip.MustParseAddr("::ffff:203.0.113.7"), own[1]})
		},
	} {
		before, after := &NetworkServer{}, &NetworkServer{}
		tell(before)
		at(before)
		at(after)
		tell(after)
		for _, s := range []*NetworkServer{before, after} {
			if in, ok := s.LastFromAway(); ok || s.ReachedFromAway() {
				t.Errorf("%s: a computer at home counts as from outside: %+v", name, in)
			}
		}
	}
}

// A kakel that was removed knocks to ask why. The last one who came in stays the
// last.
func TestARemovedKakelIsNotTheLastFromOutside(t *testing.T) {
	was := cameFromAway
	cameFromAway = func(netip.Addr) bool { return true }
	t.Cleanup(func() { cameFromAway = was })
	n := newHubNet(t)
	n.withoutDesktop()
	s, _ := n.running()
	if _, err := n.quic(n.laptop.key).Rosters(ctx(t), 0); err != nil {
		t.Fatal(err)
	}
	laptop := n.laptop.dev.ID
	awaitHub(t, 5*time.Second, "the laptop is in", func() bool { in, _ := s.LastFromAway(); return in.ID == laptop })
	if proof, err := n.quic(n.desktop.key).Removal(ctx(t)); err != nil || len(proof) == 0 {
		t.Fatalf("the removed kakel couldn't ask why: %v", err)
	}
	if in, _ := s.LastFromAway(); in.ID != laptop {
		t.Errorf("the last one from outside is %+v, and %s came in", in, laptop)
	}
}

// A kakel from outside says which address it called, so the hub knows which of
// home's addresses leads here. A phone's visit after it doesn't hide that.
func TestAKakelSaysWhichAddressItCalled(t *testing.T) {
	was := cameFromAway
	cameFromAway = func(netip.Addr) bool { return true }
	t.Cleanup(func() { cameFromAway = was })
	n := newHubNet(t)
	s, _ := n.running()
	if in, ok := s.LastFromAwayBy(); ok {
		t.Fatalf("somebody came in before anybody did: %+v", in)
	}
	if _, err := n.quic(n.laptop.key).Rosters(ctx(t), 0); err != nil {
		t.Fatal(err)
	}
	awaitHub(t, 5*time.Second, "the hub hears the address", func() bool { _, ok := s.LastFromAwayBy(); return ok })
	s.sawFromAt("203.0.113.7:51820", "p1")
	in, ok := s.LastFromAwayBy()
	if !ok || in.By != netip.MustParseAddr("127.0.0.1") || in.ID == "p1" || in.At.IsZero() {
		t.Errorf("the hub says %+v, %v", in, ok)
	}
}

// A hub that takes no stream of one way, as an older one, isn't told, and nothing
// waits for it: the other streams go on.
func TestAnOlderHubIsNotToldWhichAddress(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	raw, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(1)}, &x509.Certificate{SerialNumber: big.NewInt(1)}, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{NextProtos: []string{hubProto}, Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: key}}},
		&quic.Config{MaxIncomingUniStreams: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	c, err := quic.DialAddr(ctx(t), ln.Addr().String(), &tls.Config{NextProtos: []string{hubProto}, InsecureSkipVerify: true}, hubConfig(hubStreamMost)) //nolint:gosec // a test's own
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	sayCalled(c, ln.Addr().(*net.UDPAddr))
	if d := time.Since(began); d > 5*time.Second {
		t.Errorf("it waited %v", d)
	}
	if _, err := c.OpenStream(); err != nil || c.Context().Err() != nil {
		t.Errorf("the connection: %v, %v", err, c.Context().Err())
	}
}

// Everybody is told who came in from outside last, at once and as they come online,
// but no more of it than they may know: a phone's ID is for laptops and desktops, and
// nobody is told of one that was removed.
func TestTheHubSaysWhoCameFromOutside(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	s, _ := n.running()
	control := func(k netMember) *NetControl {
		ctl, err := n.client(k.key).Control(ctx(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ctl.Close() })
		return ctl
	}
	said := func(ctl *NetControl) HubAway {
		t.Helper()
		e := waitEvent(t, ctl, func(e NetEvent) bool { return e.Event == EventAway })
		if e.Away == nil {
			t.Fatalf("%+v says nobody", e)
		}
		return *e.Away
	}
	server := control(n.server)
	waitEvent(t, server, func(e NetEvent) bool { return e.Event == EventPresence })
	first := HubAway{By: n.laptop.dev.ID, At: 1_800_000_000}
	s.SayAway(first)
	if got := said(server); got != first {
		t.Errorf("online, it is told %+v", got)
	}
	if got := said(control(n.desktop)); got != first {
		t.Errorf("as it comes, it is told %+v", got)
	}
	// Within the same minute there is nothing new to show: the next it hears is the
	// minute after, over IPv6 as before.
	s.SayAway(HubAway{By: first.By, At: first.At + 20})
	next := HubAway{By: n.desktop.dev.ID, At: first.At + 60, V6: true}
	s.SayAway(next)
	if got := said(server); got != next {
		t.Errorf("then it is told %+v", got)
	}
	// One the roster doesn't list is named to nobody.
	s.SayAway(HubAway{By: network.NewID(), At: first.At + 120})
	if got := said(server); got != (HubAway{At: first.At + 120}) {
		t.Errorf("of one not in the network it is told %+v", got)
	}

	phone := network.Phone{ID: network.NewID()}
	s.mu.Lock()
	r := *s.rosters.newest()
	r.Phones = []network.Phone{phone}
	s.rosters.opened[len(s.rosters.opened)-1] = &r
	s.mu.Unlock()
	s.SayAway(HubAway{By: phone.ID, At: first.At + 180})
	if got := said(server); got != (HubAway{At: first.At + 180}) {
		t.Errorf("a server is told %+v of a phone", got)
	}
	if got := said(control(n.laptop)); got != (HubAway{By: phone.ID, At: first.At + 180}) {
		t.Errorf("a laptop is told %+v of a phone", got)
	}
}

// A kakel's connection that moves from home to an address outside, as a laptop
// that goes from home to a phone's hotspot does without a new connection, is a
// visit from outside too (#475).
func TestAConnectionThatMovesOutsideIsAVisit(t *testing.T) {
	onLinks(t)
	was := awayEvery
	awayEvery = 10 * time.Millisecond
	t.Cleanup(func() { awayEvery = was })
	s := &NetworkServer{}
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	var at atomic.Pointer[net.UDPAddr]
	at.Store(&net.UDPAddr{IP: net.ParseIP("192.168.1.20"), Port: 4000})
	done := make(chan struct{})
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		s.watchMoves(func() net.Addr { return at.Load() }, pub, done)
	}()
	time.Sleep(50 * time.Millisecond)
	if s.ReachedFromAway() {
		t.Fatal("a connection from home is a visit from outside")
	}
	at.Store(&net.UDPAddr{IP: net.ParseIP("203.0.113.7"), Port: 5000})
	awaitHub(t, 5*time.Second, "the move noted", s.ReachedFromAway)
	if in, _ := s.LastFromAway(); in.ID != network.DeviceID(pub) || in.From != netip.MustParseAddr("203.0.113.7") {
		t.Errorf("the hub says %+v", in)
	}
	close(done)
	<-ended
}
