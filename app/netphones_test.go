package app

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/settings"
)

// phoneRoster is a roster with Home and picard running WireGuard, an
// old relay without it, this kakel and another, pixel, and the map:
// T3 Code here carried by Home only, SSH here by both, LAN (a SOCKS
// port) here, and T3 Code on the other kakel.
type phoneRoster struct {
	r                       *network.Roster
	self, other, pixel      string
	home, picard, old, fake []byte
}

func randBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

func newPhoneRoster() phoneRoster {
	p := phoneRoster{self: network.NewID(), other: network.NewID(), pixel: network.NewID(),
		home: randBytes(32), picard: randBytes(32), old: randBytes(32), fake: randBytes(32)}
	homeWG, picardWG := randBytes(32), randBytes(32)
	addr := func(s string) netip.AddrPort { return netip.MustParseAddrPort(s) }
	p.r = &network.Roster{
		Version: 7,
		Devices: []network.Device{{ID: p.self, Role: network.RoleServer}, {ID: p.other, Role: network.RoleAdmin}},
		Relays: []network.Relay{
			{Address: "home:7443", Pin: p.home, WireGuard: &network.RelayWG{Key: homeWG, Port: 51820}},
			{Address: "picard:7443", Pin: p.picard, WireGuard: &network.RelayWG{Key: picardWG, Port: 51820}},
			{Address: "old:7443", Pin: p.old},
		},
		Phones: []network.Phone{{ID: p.pixel, WireGuard: randBytes(32), Addr: netip.MustParseAddr("10.98.98.2")}},
		PhoneAddrs: []network.PhoneAddr{
			{Addr: addr("10.98.99.2:3773"), Device: p.self, Port: "T3 Code", Via: [][]byte{homeWG}},
			{Addr: addr("10.98.99.2:22"), Device: p.self, Port: "SSH", Via: [][]byte{homeWG, picardWG}},
			{Addr: addr("10.98.99.2:1080"), Device: p.self, Port: "LAN", Via: [][]byte{homeWG}},
			{Addr: addr("10.98.99.3:3773"), Device: p.other, Port: "T3 Code", Via: [][]byte{homeWG}},
			// Carried by the old relay only: its key isn't one a relay
			// has in the roster.
			{Addr: addr("10.98.99.4:80"), Device: p.self, Port: "Web", Via: [][]byte{randBytes(32)}},
		},
	}
	return p
}

var phonePorts = []netmember.Port{
	{Name: "T3 Code", Addr: "127.0.0.1:3773"},
	{Name: "SSH", Addr: "127.0.0.1:22"},
	{Name: "LAN", SOCKS: true},
	{Name: "Web", Addr: "127.0.0.1:80"},
}

// Each of the five checks refuses on its own, against the roster this
// kakel holds, whatever the relay says.
func TestPhoneCheck(t *testing.T) {
	p := newPhoneRoster()
	for _, c := range []struct {
		what  string
		phone string
		pin   []byte
		own   []netmember.Port
		off   bool
		addr  string
		want  phoneWhy
		port  string
	}{
		{"T3 Code through Home", p.pixel, p.home, phonePorts, false, "10.98.99.2:3773", "", "T3 Code"},
		{"SSH through picard", p.pixel, p.picard, phonePorts, false, "10.98.99.2:22", "", "SSH"},
		{"the address as IPv4 in IPv6", p.pixel, p.home, phonePorts, false, "[::ffff:10.98.99.2]:3773", "", "T3 Code"},
		// 1.
		{"a phone not in the roster", network.NewID(), p.home, phonePorts, false, "10.98.99.2:3773", phoneNotIn, ""},
		// 2.
		{"a relay not in the roster (a fake one)", p.pixel, p.fake, phonePorts, false, "10.98.99.2:3773", phoneRelayUnknown, ""},
		{"no pin", p.pixel, nil, phonePorts, false, "10.98.99.2:3773", phoneRelayUnknown, ""},
		{"a relay with no WireGuard key in the roster", p.pixel, p.old, phonePorts, false, "10.98.99.2:22", phoneRelayNoWG, ""},
		{"a relay not in the entry's Via", p.pixel, p.picard, phonePorts, false, "10.98.99.2:3773", phoneNotVia, ""},
		{"an entry whose Via names no relay of the roster", p.pixel, p.home, phonePorts, false, "10.98.99.4:80", phoneNotVia, ""},
		// 3.
		{"an address nothing is mapped at", p.pixel, p.home, phonePorts, false, "10.98.99.9:3773", phoneNotMapped, ""},
		{"a port not mapped", p.pixel, p.home, phonePorts, false, "10.98.99.2:8080", phoneNotMapped, ""},
		{"another kakel's address", p.pixel, p.home, phonePorts, false, "10.98.99.3:3773", phoneNotMapped, ""},
		{"no address", p.pixel, p.home, phonePorts, false, "nonsense", phoneNotMapped, ""},
		{"an address with a zone", p.pixel, p.home, phonePorts, false, "[::ffff:10.98.99.2%a\nFAKE: line]:3773", phoneNotMapped, ""},
		// 4.
		{"a port no longer offered", p.pixel, p.home, phonePorts[1:], false, "10.98.99.2:3773", phoneNotOffered, ""},
		{"a SOCKS port", p.pixel, p.home, phonePorts, false, "10.98.99.2:1080", phoneSOCKS, ""},
		// 5.
		{"Everything off", p.pixel, p.home, phonePorts, true, "10.98.99.2:3773", phoneEverythingOff, ""},
	} {
		port, why := phoneCheck(p.r, p.self, c.pin, c.own, !c.off, c.phone, c.addr)
		if why != c.want || port.Name != c.port {
			t.Errorf("%s: %q, %q; want %q, %q", c.what, port.Name, why, c.port, c.want)
		}
	}
	if _, why := phoneCheck(nil, p.self, p.home, phonePorts, true, p.pixel, "10.98.99.2:3773"); why != phoneNotIn {
		t.Errorf("with no roster: %q", why)
	}
}

// A relay asking at which ports this kakel offers what some addresses lead
// to hears of the ports it offers, whatever their port in the tunnel, and
// of none a knock from it would be refused at.
func TestPhonePortsAt(t *testing.T) {
	p := newPhoneRoster()
	own := []netmember.Port{{Name: "T3 Code", Addr: "192.168.1.1:443"}, {Name: "SSH", Addr: "127.0.0.1:22"},
		{Name: "LAN", SOCKS: true}, {Name: "Web", Addr: "127.0.0.1:443"}}
	all := []string{"10.98.99.2:3773", "10.98.99.2:22", "10.98.99.2:1080", "10.98.99.3:3773", "10.98.99.4:80",
		"10.98.99.9:80", "[::ffff:10.98.99.2]:3773", "[::ffff:10.98.99.2%a]:3773", "nonsense"}
	for _, c := range []struct {
		what  string
		pin   []byte
		phone string
		own   []netmember.Port
		on    bool
		want  map[string]uint16
	}{
		{"through Home", p.home, p.pixel, own, true, map[string]uint16{all[0]: 443, all[1]: 22, all[6]: 443}},
		{"through picard, which may carry SSH only", p.picard, p.pixel, own, true, map[string]uint16{all[1]: 22}},
		{"offered at another port", p.home, p.pixel, phonePorts, true, map[string]uint16{all[0]: 3773, all[1]: 22, all[6]: 3773}},
		{"a phone not in the roster", p.home, network.NewID(), own, true, nil},
		{"a relay not in the roster", p.fake, p.pixel, own, true, nil},
		{"a relay without WireGuard", p.old, p.pixel, own, true, nil},
		{"Everything off", p.home, p.pixel, own, false, nil},
	} {
		got := phonePortsAt(p.r, p.self, c.pin, c.own, c.on, c.phone, all)
		if !maps.Equal(got, c.want) {
			t.Errorf("%s: %v, not %v", c.what, got, c.want)
		}
		// Each as a knock at it.
		for _, addr := range all {
			port, why := phoneCheck(p.r, p.self, c.pin, c.own, c.on, c.phone, addr)
			if n, ok := got[addr]; ok != (why == "") || int(n) != port.Number() {
				t.Errorf("%s: %s: %d, but a knock there: %+v, %q", c.what, addr, n, port, why)
			}
		}
	}
	if got := phonePortsAt(nil, p.self, p.home, own, true, p.pixel, all); len(got) != 0 {
		t.Errorf("without a roster: %v", got)
	}
}

// However many addresses a relay asks about, the live map is worked out
// once.
func TestPhonePortsAtWorksTheMapOutOnce(t *testing.T) {
	p := newPhoneRoster()
	var addrs []string
	for i := range network.MostPhoneAddrs {
		a := netip.AddrPortFrom(netip.MustParseAddr("10.98.99.2"), uint16(10000+i))
		addrs = append(addrs, a.String())
		if i < network.MostPhoneAddrs-len(p.r.PhoneAddrs) {
			p.r.PhoneAddrs = append(p.r.PhoneAddrs, network.PhoneAddr{Addr: a, Device: p.self, Port: "Web", Via: p.r.PhoneAddrs[0].Via})
		}
	}
	allocs := func(addrs []string) float64 {
		return testing.AllocsPerRun(5, func() { phonePortsAt(p.r, p.self, p.home, phonePorts, true, p.pixel, addrs) })
	}
	if one, all := allocs(addrs[:1]), allocs(addrs); all > 3*one {
		t.Errorf("%d addresses took %.0f allocations, one took %.0f: the map was worked out for each", len(addrs), all, one)
	}
}

// An address the relay sent is said on one line in the log, a zone
// included.
func TestPhoneAddrSaid(t *testing.T) {
	for _, addr := range []string{"[::ffff:10.98.99.2%a\nFAKE: line]:3773", "10.98.99.2:3773\nFAKE: line"} {
		if got := phoneAddrSaid(addr); strings.ContainsAny(got, "\r\n") {
			t.Errorf("%q is said as %q", addr, got)
		}
	}
	if got := phoneAddrSaid("10.98.99.2:3773"); got != "10.98.99.2:3773" {
		t.Errorf("a plain address is said as %q", got)
	}
}

// After Replace the relay certificate, a knock on the control socket
// still open on the old pin finds no relay in the roster and is refused
// by check 2; a knock on the socket opened again on the new pin goes
// through.
func TestPhoneCheckAfterNewRelayCert(t *testing.T) {
	p := newPhoneRoster()
	next := p.r.Next()
	newPin := randBytes(32)
	next.Relays[0].Pin = newPin
	if _, why := phoneCheck(&next, p.self, p.home, phonePorts, true, p.pixel, "10.98.99.2:3773"); why != phoneRelayUnknown {
		t.Errorf("the old pin: %q", why)
	}
	if port, why := phoneCheck(&next, p.self, newPin, phonePorts, true, p.pixel, "10.98.99.2:3773"); why != "" || port.Name != "T3 Code" {
		t.Errorf("the new pin: %q, %q", port.Name, why)
	}
}

// A phone's refusals at one address, for one reason, make one line a
// minute.
func TestPhoneLogsOnceAMinute(t *testing.T) {
	var l phoneLogs
	now := time.Now()
	k := func(phone, addr, why string) phoneLogKey { return phoneLogFor("home:7443", phone, addr, why) }
	said := 0
	for i := range 30 {
		if l.say(k("pixel", "10.98.99.2:3773", "why"), now.Add(time.Duration(i)*time.Second)) {
			said++
		}
	}
	if said != 1 {
		t.Fatalf("30 refusals in a minute made %d lines", said)
	}
	if !l.say(k("pixel", "10.98.99.2:3773", "another reason"), now) || !l.say(k("pixel", "10.98.99.2:22", "why"), now) ||
		!l.say(k("tablet", "10.98.99.2:3773", "why"), now) {
		t.Fatal("another reason, address or phone was left out")
	}
	if !l.say(k("pixel", "10.98.99.2:3773", "why"), now.Add(phoneLogEvery)) {
		t.Fatal("a minute later, the line was left out")
	}
}

// A relay making up phones and addresses gets one line a minute for
// each reason that only its word reaches, not one a knock; and, all
// told, the Window Log takes phoneLogMost lines a minute, then one
// saying more were held back.
func TestPhoneLogsHoldARelayBack(t *testing.T) {
	var said syncLog
	log.SetOutput(&said)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	var l phoneLogs
	now := time.Now()
	n := 0
	for i := range 100 {
		for _, why := range []phoneWhy{phoneNotIn, phoneNotMapped, phoneRelayUnknown, phoneRelayNoWG, phoneBusy} {
			if l.say(phoneLogFor("home:7443", network.NewID(), fmt.Sprintf("10.98.99.%d:80", i), string(why)), now) {
				n++
			}
		}
	}
	if n != 5 {
		t.Fatalf("500 made-up knocks made %d lines, not one for each of the 5 reasons", n)
	}
	n = 0
	for i := range 100 {
		if l.say(phoneLogKey{who: fmt.Sprint("phone ", i), addr: "10.98.99.2:22", why: "dial"}, now) {
			n++
		}
	}
	if n != phoneLogMost-5 {
		t.Fatalf("100 more lines in the minute let %d through, not %d", n, phoneLogMost-5)
	}
	if c := said.count("leaves them out until"); c != 1 {
		t.Fatalf("the line saying more were held back was said %d times:\n%s", c, said.String())
	}
	if !l.say(phoneLogKey{who: "phone 0", addr: "10.98.99.2:22", why: "another"}, now.Add(phoneLogEvery)) {
		t.Fatal("a minute later, lines were still held back")
	}
}

// Phones' streams end when Everything goes off, and when the port they
// reach is offered no more, or elsewhere; one to a port still offered
// goes on.
func TestPhoneStreamsEnd(t *testing.T) {
	var said syncLog
	log.SetOutput(&said)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	var s phoneStreams
	var own atomic.Pointer[[]netmember.Port]
	r := newPhoneRoster()
	roster := func() (*network.Roster, error) { return r.r, nil }
	at := map[string]string{"T3 Code": "10.98.99.2:3773", "SSH": "10.98.99.2:22"}
	ports := []netmember.Port{{Name: "T3 Code", Addr: "127.0.0.1:3773"}, {Name: "SSH", Addr: "127.0.0.1:22"}}
	own.Store(&ports)
	open := func(port netmember.Port) (*phoneStream, chan struct{}) {
		t.Helper()
		a, b := net.Pipe()
		ps := &phoneStream{who: "pixel", addr: at[port.Name], port: port, conn: a, stream: b, phone: r.pixel, pin: r.home}
		if !s.add(ps, &own, r.self, roster) {
			t.Fatalf("%s wasn't kept", port.Name)
		}
		done := make(chan struct{})
		go func() { pipe(ps.conn, ps.stream); s.drop(ps); close(done) }()
		return ps, done
	}
	ended := func(done chan struct{}, what string) {
		t.Helper()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the stream went on", what)
		}
	}
	goesOn := func(done chan struct{}, what string) {
		t.Helper()
		select {
		case <-done:
			t.Fatalf("%s: the stream ended", what)
		case <-time.After(50 * time.Millisecond):
		}
	}
	t3Stream := func() *phoneStream {
		return &phoneStream{addr: at["T3 Code"], port: ports[0], phone: r.pixel, pin: r.home}
	}
	if s.add(t3Stream(), &own, r.self, roster) {
		t.Fatal("a stream was kept while Everything is off")
	}
	s.setOn(true, "")
	_, t3 := open(ports[0])
	_, ssh := open(ports[1])
	// T3 Code withdrawn: its stream ends, SSH's goes on.
	rest := ports[1:]
	own.Store(&rest)
	s.keep(rest)
	ended(t3, "T3 Code withdrawn")
	goesOn(ssh, "T3 Code withdrawn")
	if said.count("ended pixel's stream", "T3 Code", "no longer shares") != 1 {
		t.Fatalf("the Window Log didn't say T3 Code's stream ended:\n%s", said.String())
	}
	// SSH moved to another address: its stream ends too.
	_, ssh2 := open(ports[1])
	moved := []netmember.Port{{Name: "SSH", Addr: "127.0.0.1:2222"}}
	own.Store(&moved)
	s.keep(moved)
	ended(ssh, "SSH moved")
	ended(ssh2, "SSH moved")
	// A stream brought as its port went is refused.
	if s.add(t3Stream(), &own, r.self, roster) {
		t.Fatal("a stream to a port withdrawn was kept")
	}
	// Everything off: all end.
	_, again := open(moved[0])
	s.setOn(false, "Everything is off")
	ended(again, "Everything off")
	if said.count("ended pixel's stream", "Everything is off") != 1 {
		t.Fatalf("the Window Log didn't say the stream ended as Everything went off:\n%s", said.String())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.by) != 0 {
		t.Fatalf("streams ended are still kept: %v", s.by)
	}
}

// A new roster ends the streams it no longer allows, with a line each in
// the Window Log, and touches none it still allows, whatever else in it
// changed.
func TestPhoneStreamsFollowTheRoster(t *testing.T) {
	ports := phonePorts
	var own atomic.Pointer[[]netmember.Port]
	own.Store(&ports)
	for _, c := range []struct {
		what   string
		change func(p phoneRoster, r *network.Roster)
		want   phoneWhy
	}{
		// What is no business of the stream.
		{"nothing", func(phoneRoster, *network.Roster) {}, ""},
		{"a new relay certificate", func(_ phoneRoster, r *network.Roster) { r.Relays[0].Pin = randBytes(32) }, ""},
		{"a new WireGuard key, the ticks with it", func(_ phoneRoster, r *network.Roster) {
			key := randBytes(32)
			r.Relays[0].WireGuard = &network.RelayWG{Key: key, Port: 51820}
			r.PhoneAddrs[0].Via = [][]byte{key}
		}, ""},
		{"the relays in another order", func(_ phoneRoster, r *network.Roster) { slices.Reverse(r.Relays) }, ""},
		{"names on", func(_ phoneRoster, r *network.Roster) { r.PhoneNames, r.PhoneAddrs[0].Name = true, "t3.desk.kakel" }, ""},
		{"picard ticked too", func(_ phoneRoster, r *network.Roster) {
			r.PhoneAddrs[0].Via = append(slices.Clone(r.PhoneAddrs[0].Via), r.Relays[1].WireGuard.Key)
		}, ""},
		{"other addresses gone", func(_ phoneRoster, r *network.Roster) { r.PhoneAddrs = r.PhoneAddrs[:1] }, ""},
		{"another kakel gone", func(_ phoneRoster, r *network.Roster) { r.Devices = r.Devices[:1] }, ""},
		// What ends it.
		{"the relay unticked", func(_ phoneRoster, r *network.Roster) { r.PhoneAddrs[0].Via = [][]byte{r.Relays[1].WireGuard.Key} }, phoneNotVia},
		{"the address deleted", func(_ phoneRoster, r *network.Roster) { r.PhoneAddrs = r.PhoneAddrs[1:] }, phoneNotMapped},
		{"the address at another kakel", func(p phoneRoster, r *network.Roster) { r.PhoneAddrs[0].Device = p.other }, phoneNotMapped},
		{"the address to another port", func(_ phoneRoster, r *network.Roster) { r.PhoneAddrs[0].Port = "Web" }, phoneNotMapped},
		{"the phone removed", func(_ phoneRoster, r *network.Roster) { r.Phones = nil }, phoneNotIn},
		{"the relay removed", func(_ phoneRoster, r *network.Roster) { r.Relays = r.Relays[1:] }, phoneRelayUnknown},
	} {
		t.Run(c.what, func(t *testing.T) {
			var said syncLog
			log.SetOutput(&said)
			t.Cleanup(func() { log.SetOutput(os.Stderr) })
			p := newPhoneRoster()
			now := p.r
			roster := func() (*network.Roster, error) { return now, nil }
			var s phoneStreams
			s.setOn(true, "")
			a, b := net.Pipe()
			ps := &phoneStream{who: "pixel", addr: "10.98.99.2:3773", port: ports[0], conn: a, stream: b, phone: p.pixel, pin: p.home}
			if !s.add(ps, &own, p.self, roster) {
				t.Fatal("the stream wasn't kept")
			}
			next := p.r.Next()
			c.change(p, &next)
			now = &next
			s.follow(p.self, roster)
			_ = a.SetWriteDeadline(time.Now())
			_, err := a.Write([]byte("x"))
			if ended := errors.Is(err, io.ErrClosedPipe); ended != (c.want != "") {
				t.Fatalf("ended: %v (%v)", ended, err)
			}
			if n := said.count("ended pixel's stream", "10.98.99.2:3773", string(c.want)); (n == 1) != (c.want != "") {
				t.Fatalf("the Window Log: %q", said.String())
			}
			// And one brought as that roster came is kept, or not, alike.
			late := &phoneStream{who: "pixel", addr: "10.98.99.2:3773", port: ports[0], conn: a, stream: b, phone: p.pixel, pin: now.Relays[0].Pin}
			if len(now.Relays) == len(p.r.Relays) && c.what != "the relays in another order" && s.add(late, &own, p.self, roster) != (c.want == "") {
				t.Fatalf("one brought as the roster came is kept: %v", c.want != "")
			}
		})
	}
}

// A relay that has a roster before this kakel ends the stream first: once
// the roster is here, the Window Log says why it ended, one time. One that
// ended by itself, and is still allowed, gets no line.
func TestPhoneStreamEndedByItsRelayFirst(t *testing.T) {
	var said syncLog
	log.SetOutput(&said)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	ports := phonePorts
	var own atomic.Pointer[[]netmember.Port]
	own.Store(&ports)
	p := newPhoneRoster()
	now := p.r
	roster := func() (*network.Roster, error) { return now, nil }
	var s phoneStreams
	s.setOn(true, "")
	for i, addr := range []string{"10.98.99.2:3773", "10.98.99.2:22", "10.98.99.2:3773"} {
		a, b := net.Pipe()
		ps := &phoneStream{who: "pixel", addr: addr, port: ports[i%2], conn: a, stream: b, phone: p.pixel, pin: p.home}
		if !s.add(ps, &own, p.self, roster) {
			t.Fatal("the stream wasn't kept")
		}
		_, _ = a.Close(), b.Close()
		s.drop(ps)
	}
	s.follow(p.self, roster)
	if said.count("ended") != 0 {
		t.Fatalf("streams that ended by themselves: %s", said.String())
	}
	next := p.r.Next()
	next.PhoneAddrs = next.PhoneAddrs[1:]
	now = &next
	s.follow(p.self, roster)
	s.follow(p.self, roster)
	if said.count("pixel's stream", "had just ended") != 1 || said.count("10.98.99.2:3773", string(phoneNotMapped)) != 1 {
		t.Fatalf("the Window Log: %s", said.String())
	}
}

// slowClose is a relay's end that takes long to close, as one whose
// relay doesn't answer.
type slowClose struct {
	net.Conn
	let chan struct{}
}

func (c slowClose) Close() error { <-c.let; return c.Conn.Close() }

// A relay that doesn't answer holds up neither the program nor the end of
// the connection to the port.
func TestAPhonesStreamEndsWithoutTheRelay(t *testing.T) {
	a, port := net.Pipe()
	b, far := net.Pipe()
	let := make(chan struct{})
	t.Cleanup(func() { close(let); _ = far.Close() })
	ps := &phoneStream{who: "pixel", addr: "10.98.99.2:3773", port: phonePorts[0], conn: a, stream: slowClose{b, let}}
	done := make(chan struct{})
	go func() { ps.end("a test"); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("ending the stream waited for the relay")
	}
	_ = port.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := port.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("the connection to the port is still open: %v", err)
	}
}

// Past phoneKnocksMost knocks at once from one relay, another of its is
// refused at once, saying so in the Window Log, keyed on the relay; the
// other relay's are not touched. Streams open count to phoneStreamsMost.
func TestPhoneKnocksHeldToMost(t *testing.T) {
	var s phoneStreams
	for i := range phoneKnocksMost {
		if !s.takeKnock("picard:7443") {
			t.Fatalf("knock %d of %d wasn't taken", i+1, phoneKnocksMost)
		}
	}
	if s.takeKnock("picard:7443") {
		t.Fatalf("knock %d was taken", phoneKnocksMost+1)
	}
	if !s.takeKnock("home:7443") {
		t.Fatal("picard's knocks took Home's place")
	}
	s.giveKnock("picard:7443", false)
	if !s.takeKnock("picard:7443") {
		t.Fatal("a knock given back left no room")
	}
	for range phoneKnocksMost {
		s.giveKnock("picard:7443", false)
	}
	s.giveKnock("home:7443", false)
	if len(s.loads) != 0 {
		t.Fatalf("with nothing under way: %+v", s.loads)
	}
	for i := range phoneStreamsMost {
		if !s.takeKnock("picard:7443") {
			t.Fatalf("the knock for stream %d of %d wasn't taken", i+1, phoneStreamsMost)
		}
		s.giveKnock("picard:7443", true)
	}
	if s.takeKnock("picard:7443") {
		t.Fatalf("stream %d was taken", phoneStreamsMost+1)
	}
	s.giveStream("picard:7443")
	if !s.takeKnock("picard:7443") {
		t.Fatal("a stream that ended left no room")
	}
	if k := phoneLogFor("home:7443", network.NewID(), "10.98.99.2:22", string(phoneBusy)); k.who != "relay home:7443" || k.addr != "" {
		t.Fatalf("busy is kept for %+v, not the relay", k)
	}
}

// syncLog keeps what the program logs, safe from any goroutine.
type syncLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *syncLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *syncLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// count is how many lines hold all of words.
func (l *syncLog) count(words ...string) int {
	n := 0
	for _, line := range strings.Split(l.String(), "\n") {
		ok := true
		for _, w := range words {
			ok = ok && strings.Contains(line, w)
		}
		if ok {
			n++
		}
	}
	return n
}

// lineAt answers each connection with line, on 127.0.0.1.
func lineAt(t *testing.T, line string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, _ = io.WriteString(c, line)
				_, _ = io.Copy(io.Discard, c)
				_ = c.Close()
			}()
		}
	}()
	return ln.Addr().String()
}

// testPhoneConfig is the code of a phone with key priv at addr, for the
// relay whose WireGuard key is key, at bound.
func testPhoneConfig(priv []byte, addr netip.Addr, key []byte, bound netip.AddrPort) string {
	return fmt.Sprintf("[Interface]\nPrivateKey = %s\nAddress = %s/32\nMTU = 1280\n\n[Peer]\nPublicKey = %s\nEndpoint = %s\nAllowedIPs = %s\nPersistentKeepalive = 25\n",
		base64.StdEncoding.EncodeToString(priv), addr, base64.StdEncoding.EncodeToString(key), bound, network.ServicesRange)
}

// The limits on a phone's new connection nest, each with 2 s for what
// comes after it: the kakel's dial, the relay's wait for the kakel, and
// how long the stack holds the phone.
func TestPhoneLimitsNest(t *testing.T) {
	const after = 2 * time.Second
	if phoneDialWithin+after > relay.WGAnswerLimit {
		t.Errorf("a port may take %v and the relay waits %v: no %v to say it didn't answer", phoneDialWithin, relay.WGAnswerLimit, after)
	}
	if relay.WGAnswerLimit+after > relay.WGHoldLimit {
		t.Errorf("the relay waits %v and the stack holds %v: no %v to send the phone a page", relay.WGAnswerLimit, relay.WGHoldLimit, after)
	}
}

// The goal of #411, with the real relay and a real server kakel: a
// phone reaches T3 Code the kakel offers; the kakel refuses a SOCKS
// port, a port no longer offered and Everything off, each with a line in
// its Window Log, one a minute for 30 refusals; and after Home's
// certificate is replaced, a knock on the old socket is refused by
// check 2, while the phone gets through again once the kakel is back on
// the new pin.
func TestAPhoneReachesAnOfferedPort(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the relay's WireGuard must run as a normal user")
	}
	// What the Window Log said in this minute is another test's.
	phoneLog.mu.Lock()
	phoneLog.last, phoneLog.since, phoneLog.n, phoneLog.held = nil, time.Time{}, 0, false
	phoneLog.mu.Unlock()
	var said syncLog
	log.SetOutput(io.MultiWriter(&said, os.Stderr))
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	l := startNetLaptop(t)
	srv := netApp(t)
	dir := testhome.Dir(t)
	srv.serving.hostKey, srv.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	var out bytes.Buffer
	srv.out = &out
	t.Cleanup(func() { _ = srv.stopServing() })
	l.joined(t, srv, network.RoleServer)
	if err := srv.serveNetworkOnly(); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	bound, err := l.srv.StartWireGuard("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	key, _ := l.srv.WireGuardKey()
	if err := l.m.SetRelayWireGuard(ctx, l.admin, l.addr, network.RelayWG{Key: key[:], Port: int(bound.Port())}); err != nil {
		t.Fatal(err)
	}
	t3 := lineAt(t, "t3 code here\n")
	offer := func(ports ...netmember.Port) {
		t.Helper()
		srv.handle(NetworkOffer{Ports: ports})
		waitAll(t, "the server to offer its ports", func() bool {
			own := srv.net.ports.own.Load()
			return own != nil && len(*own) == len(ports)
		}, srv)
	}
	// Router is offered at 443, so it speaks HTTPS; nothing dials it here.
	offer(netmember.Port{Name: "T3 Code", Addr: t3}, netmember.Port{Name: "LAN", SOCKS: true}, netmember.Port{Name: "Router", Addr: "127.0.0.1:443"})
	priv, err := netmember.NewWireGuardKey()
	if err != nil {
		t.Fatal(err)
	}
	pixel, err := l.m.AddPhone(ctx, l.admin, network.NewID(), "pixel", priv.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}
	self := srv.net.info.Device
	t3At, lanAt := netip.MustParseAddrPort("10.98.99.2:3773"), netip.MustParseAddrPort("10.98.99.2:1080")
	if err := l.m.SetPhoneAddrs(ctx, l.admin, nil, []network.PhoneAddr{
		{Addr: t3At, Device: self, Port: "T3 Code", Via: [][]byte{key[:]}},
		{Addr: lanAt, Device: self, Port: "LAN", Via: [][]byte{key[:]}},
		{Addr: netip.MustParseAddrPort("10.98.99.2:8443"), Device: self, Port: "Router", Via: [][]byte{key[:]}},
	}); err != nil {
		t.Fatal(err)
	}
	newest, err := l.m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the server to take the phone and the map", func() bool {
		r, err := srv.net.m.Roster()
		return err == nil && r.Version >= newest.Version
	}, srv)
	ph, err := wgphone.Up(testPhoneConfig(priv.Bytes(), pixel.Addr, key[:], bound))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ph.Close)
	if err := ph.AwaitHandshake(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	// reaches dials on a goroutine of its own, until T3 Code answers: the
	// program's events are taken meanwhile, not one for each try.
	reaches := func(what string) {
		t.Helper()
		there, stop := make(chan struct{}), make(chan struct{})
		var tries sync.WaitGroup
		tries.Go(func() {
			for {
				if c, err := ph.Dial("tcp", t3At.String(), 5*time.Second); err == nil {
					_ = c.SetDeadline(time.Now().Add(5 * time.Second))
					line, _ := bufio.NewReader(c).ReadString('\n')
					_ = c.Close()
					if line == "t3 code here\n" {
						close(there)
						return
					}
				}
				select {
				case <-stop:
					return
				case <-time.After(20 * time.Millisecond):
				}
			}
		})
		defer tries.Wait()
		defer close(stop)
		waitAll(t, what, func() bool {
			select {
			case <-there:
				return true
			default:
				return false
			}
		}, srv)
	}
	reaches("T3 Code through the relay")

	// The start page links each port by what its kakel says it speaks.
	start := func() string {
		t.Helper()
		r, err := ph.HTTP(10 * time.Second).Get("http://10.98.99.1/")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Body.Close() }()
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	page := start()
	for _, want := range []string{`<a href="https://10.98.99.2:8443/">`, `<a href="http://10.98.99.2:3773/">`} {
		if !strings.Contains(page, want) {
			t.Errorf("the start page lacks %s:\n%s", want, page)
		}
	}

	// held opens T3 Code and keeps it open, for a step to end.
	held := func() net.Conn {
		t.Helper()
		c, err := ph.Dial("tcp", t3At.String(), 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		if line, err := bufio.NewReader(c).ReadString('\n'); line != "t3 code here\n" {
			t.Fatalf("T3 Code said %q, %v", line, err)
		}
		_ = c.SetDeadline(time.Time{})
		return c
	}
	// ends waits for c to end, as the Window Log says why.
	ends := func(c net.Conn, why string) {
		t.Helper()
		_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
		// The phone's own network stack has a timeout that is not
		// os.ErrDeadlineExceeded.
		var ne net.Error
		if _, err := c.Read(make([]byte, 1)); err == nil || errors.As(err, &ne) && ne.Timeout() {
			t.Fatalf("the phone's stream went on (%v)", err)
		}
		waitAll(t, "the Window Log to say the stream ended: "+why, func() bool {
			// "had just ended" when the relay ended it first.
			return said.count("ended", network.IDPrefix(pixel.ID), "stream to "+t3At.String(), why) > 0
		}, srv)
	}

	// notCarried wants the phone at to answered not by the kakel but by
	// the relay's page saying why (#412): status 503.
	notCarried := func(to netip.AddrPort) {
		t.Helper()
		r, err := ph.HTTP(5 * time.Second).Get("http://" + to.String() + "/")
		if err != nil {
			t.Fatalf("%s: %v", to, err)
		}
		_ = r.Body.Close()
		if r.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("%s took the connection: %s", to, r.Status)
		}
	}
	refused := func(to netip.AddrPort, why phoneWhy) {
		t.Helper()
		notCarried(to)
		waitAll(t, "the Window Log to say "+string(why), func() bool {
			return said.count("refused", network.IDPrefix(pixel.ID), "stream to "+to.String(), string(why)) > 0
		}, srv)
	}
	// 4: a SOCKS port, 30 times more in a minute: one line.
	refused(lanAt, phoneSOCKS)
	for range 30 {
		notCarried(lanAt)
	}
	if n := said.count("refused", network.IDPrefix(pixel.ID), "stream to "+lanAt.String()); n != 1 {
		t.Fatalf("31 refusals in a minute made %d lines in the Window Log:\n%s", n, said.String())
	}
	// 4: a port no longer offered. A stream open to it ends; a new one
	// is refused.
	open := held()
	offer(netmember.Port{Name: "LAN", SOCKS: true})
	ends(open, "no longer shares T3 Code")
	refused(t3At, phoneNotOffered)
	offer(netmember.Port{Name: "T3 Code", Addr: t3}, netmember.Port{Name: "LAN", SOCKS: true})
	reaches("T3 Code offered again")

	// 2: Home's certificate replaced. A knock on a socket still on the
	// old pin is refused; once the server is back on the new pin, the
	// phone gets through.
	through := held()
	oldPin := slices.Clone(newest.Relays[0].Pin)
	newPin, err := l.m.ReplaceRelayCert(ctx, l.addr, l.admin)
	if err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the server to take the new pin", func() bool {
		r, err := srv.net.m.Roster()
		return err == nil && bytes.Equal(r.Relays[0].Pin, newPin)
	}, srv)
	old := srv.net.m.ClientOf(network.Relay{Address: l.addr, Pin: oldPin})
	defer old.Close()
	srv.phoneTo(ctx, srv.net.m, old, "no-such-ticket", pixel.ID, t3At.String())
	if said.count("refused", network.IDPrefix(pixel.ID), "stream to "+t3At.String(), string(phoneRelayUnknown)) != 1 {
		t.Fatalf("a knock on the old pin wasn't refused by check 2:\n%s", said.String())
	}
	reaches("T3 Code on the new pin")
	// The relay itself ended what it carried as it took its certificate.
	_ = through.Close()

	setAddrs := func(addrs ...network.PhoneAddr) {
		t.Helper()
		r, err := l.m.Roster()
		if err != nil {
			t.Fatal(err)
		}
		if err := l.m.SetPhoneAddrs(ctx, l.admin, r.PhoneAddrs, addrs); err != nil {
			t.Fatal(err)
		}
	}
	mapped := func(via ...[]byte) network.PhoneAddr {
		return network.PhoneAddr{Addr: t3At, Device: self, Port: "T3 Code", Via: append([][]byte{}, via...)}
	}
	// The address deleted: an open stream to it ends. The relay may take
	// the roster first and end it: the Window Log says why either way.
	deleted := held()
	setAddrs()
	ends(deleted, string(phoneNotMapped))
	setAddrs(mapped(key[:]))
	reaches("T3 Code mapped again")

	// As many knocks as the kakel works on at once: another is refused
	// at once.
	for range phoneKnocksMost {
		srv.net.phones.takeKnock(l.addr)
	}
	refused(t3At, phoneBusy)
	for range phoneKnocksMost {
		srv.net.phones.giveKnock(l.addr, false)
	}
	reaches("T3 Code once the kakel has room")

	// 5: Everything off. A stream open ends; a new one is refused.
	open = held()
	if err := srv.stopServing(); err != nil {
		t.Fatal(err)
	}
	ends(open, settings.EverythingName+" is off")
	refused(t3At, phoneEverythingOff)

	// The phone removed: its open stream ends.
	if err := srv.serveNetworkOnly(); err != nil {
		t.Fatal(err)
	}
	reaches("T3 Code with Everything on again")
	held()
	if err := l.m.RemovePhone(ctx, l.admin, pixel.ID); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the Window Log to say the removed phone's stream ended", func() bool {
		return said.count("ended", network.IDPrefix(pixel.ID), "stream to "+t3At.String(), string(phoneNotIn)) > 0
	}, srv)

	// 1: a phone the roster doesn't hold, as a relay could make up.
	stranger := network.NewID()
	srv.phoneTo(ctx, srv.net.m, srv.net.m.ClientOf(network.Relay{Address: l.addr, Pin: newPin}), "no-such-ticket", stranger, t3At.String())
	if said.count("phone "+network.IDPrefix(stranger), string(phoneNotIn)) != 1 {
		t.Fatalf("a phone not in the roster wasn't refused by check 1:\n%s", said.String())
	}
}
