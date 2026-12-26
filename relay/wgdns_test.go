//go:build !js

package relay

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/network"
)

// fakeResolve stands in for the relay host's resolver for the test:
// example.com has an IPv4 and an IPv6 address, many.example has 300
// IPv4 addresses, rebind.example has one address outside and the rest
// inside the tunnel, and any other name is not found. It keeps the names
// asked, as they were passed on.
func fakeResolve(t *testing.T) *[]string {
	t.Helper()
	asked := &[]string{}
	old := wgResolve
	t.Cleanup(func() { wgResolve = old })
	wgResolve = func(_ context.Context, host string) ([]netip.Addr, error) {
		*asked = append(*asked, host)
		switch host {
		case "example.com.":
			return []netip.Addr{netip.MustParseAddr("93.184.215.14"), netip.MustParseAddr("2606:2800:21f:cb07:6820:80da:af6b:8b2c")}, nil
		case "relay.example.":
			return []netip.Addr{netip.MustParseAddr("127.0.1.1")}, nil
		case "nas.", "localhost.", "nas.localdomain.", "printer.local.", "db.prod.internal.", "tv.home.arpa.", "router.lan.", "2.1.98.10.in-addr.arpa.":
			return []netip.Addr{netip.MustParseAddr("192.168.1.9")}, nil
		case "rebind.example.":
			var out []netip.Addr
			for _, a := range []string{"10.98.99.2", "::ffff:10.98.99.2", "10.98.96.1", "::ffff:10.98.98.2", "10.98.97.2", "192.0.2.7", "2001:db8::7"} {
				out = append(out, netip.MustParseAddr(a))
			}
			return out, nil
		case "many.example.":
			var out []netip.Addr
			for i := range 300 {
				out = append(out, netip.AddrFrom4([4]byte{198, 51, byte(i / 250), byte(i%250 + 1)}))
			}
			return out, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return asked
}

// askDNS sends one query for name and typ to the relay's name server
// through ph, with EDNS saying size when size > 0, and reads the reply,
// or fails within a second.
func askDNS(ph *wgphone.Phone, name string, typ dnsmessage.Type, size int) (dnsmessage.Message, int, error) {
	q := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: 0x4b4b, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name), Type: typ, Class: dnsmessage.ClassINET}},
	}
	if size > 0 {
		var opt dnsmessage.ResourceHeader
		if err := opt.SetEDNS0(size, dnsmessage.RCodeSuccess, false); err != nil {
			return dnsmessage.Message{}, 0, err
		}
		q.Additionals = []dnsmessage.Resource{{Header: opt, Body: &dnsmessage.OPTResource{}}}
	}
	b, err := q.Pack()
	if err != nil {
		return dnsmessage.Message{}, 0, err
	}
	c, err := ph.Dial("udp", "10.98.99.1:53", 5*time.Second)
	if err != nil {
		return dnsmessage.Message{}, 0, err
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(time.Second))
	if _, err := c.Write(b); err != nil {
		return dnsmessage.Message{}, 0, err
	}
	buf := make([]byte, 4096)
	n, err := c.Read(buf)
	if err != nil {
		return dnsmessage.Message{}, 0, err
	}
	var reply dnsmessage.Message
	if err := reply.Unpack(buf[:n]); err != nil {
		return dnsmessage.Message{}, n, err
	}
	if reply.ID != q.ID {
		return reply, n, fmt.Errorf("reply ID %#x", reply.ID)
	}
	return reply, n, nil
}

// addrsOf are the A and AAAA answers of m.
func addrsOf(m dnsmessage.Message) []netip.Addr {
	var out []netip.Addr
	for _, a := range m.Answers {
		switch b := a.Body.(type) {
		case *dnsmessage.AResource:
			out = append(out, netip.AddrFrom4(b.A))
		case *dnsmessage.AAAAResource:
			out = append(out, netip.AddrFrom16(b.AAAA))
		}
	}
	return out
}

// newNamesNet is a carryNet with names on, T3 Code named
// t3.desktop.kakel, and pixel's tunnel up.
func newNamesNet(t *testing.T) (*carryNet, *wgphone.Phone) {
	t.Helper()
	n := newCarryNet(t)
	n.push(func(r *network.Roster) {
		r.PhoneNames = true
		r.PhoneAddrs[0].Name = "t3.desktop.kakel"
	})
	ph := n.up(n.pixel)
	if err := ph.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	n.logs.await(t, time.Second, "names for phones on, at 10.98.99.1:53")
	return n, ph
}

// With names on, the relay answers the map's names with authority,
// start.kakel with its own address, any other .kakel name with
// NXDOMAIN and AAAA for a .kakel name with an empty answer; every other
// name is looked up with the relay host's resolver. No answer is ever
// truncated.
func TestWGNames(t *testing.T) {
	asked := fakeResolve(t)
	n, ph := newNamesNet(t)
	for _, c := range []struct {
		name  string
		typ   dnsmessage.Type
		rcode dnsmessage.RCode
		auth  bool
		want  []string
	}{
		{"t3.desktop.kakel.", dnsmessage.TypeA, dnsmessage.RCodeSuccess, true, []string{"10.98.99.2"}},
		{"T3.Desktop.Kakel.", dnsmessage.TypeA, dnsmessage.RCodeSuccess, true, []string{"10.98.99.2"}},
		{"t3.desktop.kakel.", dnsmessage.TypeAAAA, dnsmessage.RCodeSuccess, true, nil},
		{"start.kakel.", dnsmessage.TypeA, dnsmessage.RCodeSuccess, true, []string{"10.98.99.1"}},
		{"nope.kakel.", dnsmessage.TypeA, dnsmessage.RCodeNameError, true, nil},
		{"nope.kakel.", dnsmessage.TypeAAAA, dnsmessage.RCodeNameError, true, nil},
		{"example.com.", dnsmessage.TypeA, dnsmessage.RCodeSuccess, false, []string{"93.184.215.14"}},
		{"example.com.", dnsmessage.TypeAAAA, dnsmessage.RCodeSuccess, false, []string{"2606:2800:21f:cb07:6820:80da:af6b:8b2c"}},
		{"example.com.", dnsmessage.TypeTXT, dnsmessage.RCodeSuccess, false, nil},
		{"rebind.example.", dnsmessage.TypeA, dnsmessage.RCodeSuccess, false, []string{"192.0.2.7"}},
		{"rebind.example.", dnsmessage.TypeAAAA, dnsmessage.RCodeSuccess, false, []string{"2001:db8::7"}},
		{"missing.example.", dnsmessage.TypeA, dnsmessage.RCodeNameError, false, nil},
		// The relay host's own full name, as Debian's hosts file has it.
		{"relay.example.", dnsmessage.TypeA, dnsmessage.RCodeSuccess, false, nil},
		// What only the relay's computer or its network knows (N3).
		{"nas.", dnsmessage.TypeA, dnsmessage.RCodeNameError, false, nil},
		{"NAS.", dnsmessage.TypeAAAA, dnsmessage.RCodeNameError, false, nil},
		{"localhost.", dnsmessage.TypeA, dnsmessage.RCodeNameError, false, nil},
		{"printer.local.", dnsmessage.TypeA, dnsmessage.RCodeNameError, false, nil},
		{"db.prod.internal.", dnsmessage.TypeA, dnsmessage.RCodeNameError, false, nil},
		{"tv.home.arpa.", dnsmessage.TypeA, dnsmessage.RCodeNameError, false, nil},
		{"router.lan.", dnsmessage.TypeA, dnsmessage.RCodeNameError, false, nil},
		{"nas.localdomain.", dnsmessage.TypeA, dnsmessage.RCodeNameError, false, nil},
		{"1.1.168.192.in-addr.arpa.", dnsmessage.TypePTR, dnsmessage.RCodeNameError, false, nil},
		{"2.1.98.10.in-addr.arpa.", dnsmessage.TypeA, dnsmessage.RCodeNameError, false, nil},
	} {
		m, _, err := askDNS(ph, c.name, c.typ, 0)
		if err != nil {
			t.Fatalf("%s %v: %v", c.name, c.typ, err)
		}
		var got []string
		for _, a := range addrsOf(m) {
			got = append(got, a.String())
		}
		if m.RCode != c.rcode || m.Authoritative != c.auth || m.Truncated || fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s %v: %v, authority %v, truncated %v, %v; want %v, %v, %v", c.name, c.typ, m.RCode, m.Authoritative, m.Truncated, got, c.rcode, c.auth, c.want)
		}
	}
	// .kakel names never leave the relay, and outside names are passed on
	// whole, with their final dot: without it the resolver would add the
	// relay host's search domains.
	if want := []string{"example.com.", "example.com.", "rebind.example.", "rebind.example.", "missing.example.", "relay.example."}; !slices.Equal(*asked, want) {
		t.Errorf("looked up outside: %q, not %q", *asked, want)
	}
	// The log counts; it names no name.
	if s := n.logs.String(); strings.Contains(s, "example.com") || strings.Contains(s, "t3.desktop.kakel") {
		t.Errorf("the log names a name:\n%s", s)
	}
}

// Names that merely look like a local network's are ordinary, and so are
// the reverse names of public addresses.
func TestLocalName(t *testing.T) {
	for name, want := range map[string]bool{
		"nas.": true, "router.home.": true, "a.b.corp.": true, "x.localhost.": true, "home.arpa.": true,
		"168.192.in-addr.arpa.": true, "5.16.172.in-addr.arpa.": true, "10.in-addr.arpa.": true, "1.64.100.in-addr.arpa.": true,
		"b._dns-sd._udp.0.1.168.192.in-addr.arpa.": true, "1.254.169.in-addr.arpa.": true, "1.0.0.127.in-addr.arpa.": true,
		"a.0.d.f.ip6.arpa.": true, "8.e.f.ip6.arpa.": true,
		".": false, "example.com.": false, "local.example.com.": false, "lan.com.": false, "mylocal.de.": false,
		"8.8.8.8.in-addr.arpa.": false, "1.32.172.in-addr.arpa.": false, "1.0.0.2.ip6.arpa.": false, "e164.arpa.": false,
	} {
		if got := localName(name); got != want {
			t.Errorf("localName(%q) = %v", name, got)
		}
	}
}

// An answer too big for the query's size leaves records out until it
// fits: 512 bytes without EDNS, what EDNS says up to 1232 with it. It
// never sets the truncated bit: a phone that asks again over TCP gets a
// reset.
func TestWGNamesFit(t *testing.T) {
	fakeResolve(t)
	_, ph := newNamesNet(t)
	for _, c := range []struct{ size, most int }{{0, 512}, {800, 800}, {4096, 1232}} {
		m, n, err := askDNS(ph, "many.example.", dnsmessage.TypeA, c.size)
		if err != nil {
			t.Fatal(err)
		}
		if n > c.most || m.Truncated || len(m.Answers) == 0 || m.RCode != dnsmessage.RCodeSuccess {
			t.Errorf("EDNS %d: %d bytes, truncated %v, %d answers, %v", c.size, n, m.Truncated, len(m.Answers), m.RCode)
		}
	}
	// TCP to the name server is reset.
	resetSoon(t, ph, "10.98.99.1:53")
}

// Names follow the roster's switch: off, nothing listens at
// 10.98.99.1:53, and a query gets nothing back; on again, it answers.
func TestWGNamesOff(t *testing.T) {
	fakeResolve(t)
	n, ph := newNamesNet(t)
	n.push(func(r *network.Roster) { r.PhoneNames = false })
	n.logs.await(t, time.Second, "names for phones off: nothing listens at 10.98.99.1:53")
	s, _ := n.running()
	if s.wireGuard().stack.DNSOn() {
		t.Fatal("names off, the stack still listens on 53")
	}
	if m, _, err := askDNS(ph, "example.com.", dnsmessage.TypeA, 0); err == nil {
		t.Fatalf("names off, a query was answered: %+v", m)
	}
	// The start page says no names either.
	if page := phonePage(t, ph, "http://10.98.99.1/", 200); strings.Contains(page, "t3.desktop.kakel") {
		t.Errorf("names off, the start page shows a name:\n%s", page)
	}
	n.push(func(r *network.Roster) { r.PhoneNames = true })
	n.logs.await(t, time.Second, "names for phones on")
	if m, _, err := askDNS(ph, "t3.desktop.kakel.", dnsmessage.TypeA, 0); err != nil || len(addrsOf(m)) != 1 {
		t.Fatalf("names on again: %+v, %v", m, err)
	}
	// A relay that serves no phones serves no names, whatever the switch.
	n.push(func(r *network.Roster) { r.Relays[0].WireGuard = nil })
	waitFor(t, func() bool { return !s.wireGuard().stack.DNSOn() })
}

// With a resolver that hangs, a phone's lookups stop at its share: a
// .kakel name still answers it at once, and another phone's names are
// still looked up.
func TestWGNamesResolverHangs(t *testing.T) {
	old := wgResolve
	t.Cleanup(func() { wgResolve = old })
	var hanging, most atomic.Int32
	wgResolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
		if host == "example.com." {
			return []netip.Addr{netip.MustParseAddr("93.184.215.14")}, nil
		}
		n := hanging.Add(1)
		defer hanging.Add(-1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	n, pixel := newNamesNet(t)
	other := newTestPhone(t, "10.98.98.3")
	n.push(func(r *network.Roster) { r.Phones = append(r.Phones, other.entry()) })
	tablet := n.up(other)
	if err := tablet.AwaitHandshake(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	c, err := pixel.Dial("udp", "10.98.99.1:53", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	// More than the phone's share, and within its rate.
	for i := range wgDNSForwardsPerPhone + 10 {
		q := dnsmessage.Message{Header: dnsmessage.Header{ID: uint16(i)},
			Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(fmt.Sprintf("hang%d.example.", i)), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
		b, _ := q.Pack()
		if _, err := c.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, func() bool { return hanging.Load() == wgDNSForwardsPerPhone })
	// askDNS waits a second, half of what a hanging lookup takes.
	if m, _, err := askDNS(pixel, "t3.desktop.kakel.", dnsmessage.TypeA, 0); err != nil || len(addrsOf(m)) != 1 {
		t.Errorf("with its lookups hanging, the phone asked a name of the map: %+v, %v", m, err)
	}
	if m, _, err := askDNS(tablet, "example.com.", dnsmessage.TypeA, 0); err != nil || len(addrsOf(m)) != 1 {
		t.Errorf("with the first phone's lookups hanging, the second asked example.com: %+v, %v", m, err)
	}
	if hanging.Load() == 0 {
		t.Fatal("the lookups no longer hung when the names were asked")
	}
	if got := most.Load(); got != wgDNSForwardsPerPhone {
		t.Errorf("%d lookups at once for one phone, not %d", got, wgDNSForwardsPerPhone)
	}
	// Once they end, the phone's own lookups go through again.
	waitFor(t, func() bool { return hanging.Load() == 0 })
	if m, _, err := askDNS(pixel, "example.com.", dnsmessage.TypeA, 0); err != nil || len(addrsOf(m)) != 1 {
		t.Errorf("after the hanging lookups ended: %+v, %v", m, err)
	}
}

// The places for lookups: each phone its share, all phones the total,
// each given back; and the stack takes more queries at once than may be
// looked up, so names of the map always have room.
func TestDNSForwards(t *testing.T) {
	var f dnsForwards
	phone := func(i int) netip.Addr { return netip.AddrFrom4([4]byte{10, 98, 98, byte(i)}) }
	taken := 0
	for i := 1; i <= 20; i++ {
		mine := 0
		for f.take(phone(i)) {
			mine++
		}
		if taken += mine; mine > wgDNSForwardsPerPhone || (mine == 0) != (i > wgDNSForwards/wgDNSForwardsPerPhone) {
			t.Fatalf("phone %d took %d, %d in all", i, mine, taken)
		}
	}
	if taken != wgDNSForwards || wgDNSAtOnce <= wgDNSForwards {
		t.Fatalf("%d lookups at once, not %d; the stack takes %d queries", taken, wgDNSForwards, wgDNSAtOnce)
	}
	f.give(phone(1))
	if !f.take(phone(20)) {
		t.Error("a place given back wasn't free")
	}
}

// wgTunnel holds each range the tunnel uses.
func TestWGTunnelHoldsItsRanges(t *testing.T) {
	for _, r := range []netip.Prefix{netip.MustParsePrefix(network.PhonesRange), netip.MustParsePrefix(network.ServicesRange), wgTestRange,
		netip.MustParsePrefix(network.KakelRange)} {
		if !wgTunnel.Contains(r.Addr()) || r.Bits() < wgTunnel.Bits() {
			t.Errorf("%s is outside %s: an outside name could point into it", r, wgTunnel)
		}
	}
}

// A phone's queries are held to the rate limit: a burst of 200 gets at
// most the burst and what a second refills.
func TestWGNamesRate(t *testing.T) {
	fakeResolve(t)
	_, ph := newNamesNet(t)
	c, err := ph.Dial("udp", "10.98.99.1:53", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	start := time.Now()
	for i := range 200 {
		q := dnsmessage.Message{Header: dnsmessage.Header{ID: uint16(i)},
			Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("start.kakel."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
		b, _ := q.Pack()
		if _, err := c.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	got := 0
	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	for {
		if _, err := c.Read(make([]byte, 1500)); err != nil {
			break
		}
		got++
	}
	most := WGDNSRate + int(time.Since(start).Seconds()*WGDNSRate) + 1
	if got == 0 || got > most {
		t.Fatalf("%d of 200 queries answered, not 1 to %d", got, most)
	}
}

// A test peer (10.98.97.0/24) gets no answer from the name server, with
// names on: its queries never reach it.
func TestWGNamesNotForTestPeers(t *testing.T) {
	fakeResolve(t)
	n, _ := newNamesNet(t)
	priv, pub := wgKey(t)
	got, err := n.client(n.laptop.key).WGTest(ctx(t), pub[:])
	if err != nil {
		t.Fatal(err)
	}
	ph, err := wgphone.Up(n.testConfig(priv, got.Addr))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ph.Close)
	if err := testPage(ph); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"start.kakel.", "t3.desktop.kakel.", "example.com."} {
		if m, _, err := askDNS(ph, name, dnsmessage.TypeA, 0); err == nil {
			t.Fatalf("a test peer was answered %s: %+v", name, m)
		}
	}
}

// packDNS never sets the truncated bit, and drops what can't fit.
func TestPackDNS(t *testing.T) {
	name := dnsmessage.MustNewName("x.example.")
	qs := []dnsmessage.Question{{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}
	var ans []dnsmessage.Resource
	for i := range 200 {
		ans = append(ans, dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET},
			Body: &dnsmessage.AResource{A: [4]byte{192, 0, 2, byte(i)}}})
	}
	for _, limit := range []int{512, 1232} {
		b := packDNS(dnsmessage.Header{Response: true}, qs, ans, limit > 512, limit)
		var m dnsmessage.Message
		if err := m.Unpack(b); err != nil || len(b) > limit || m.Truncated || len(m.Answers) == 0 {
			t.Errorf("limit %d: %d bytes, %v, truncated %v, %d answers", limit, len(b), err, m.Truncated, len(m.Answers))
		}
	}
	// Queries that aren't: dropped, or answered as errors.
	s := &NetworkServer{}
	w := &relayWG{}
	if got := s.answerDNS(context.Background(), w, netip.Addr{}, []byte("junk")); got != nil {
		t.Errorf("junk answered %q", got)
	}
	two := dnsmessage.Message{Questions: append(qs, qs...)}
	b, _ := two.Pack()
	var m dnsmessage.Message
	if err := m.Unpack(s.answerDNS(context.Background(), w, netip.Addr{}, b)); err != nil || m.RCode != dnsmessage.RCodeFormatError || m.Truncated {
		t.Errorf("two questions: %v, %+v", err, m.Header)
	}
}
