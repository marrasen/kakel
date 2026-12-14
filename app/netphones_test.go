package app

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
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
	said := 0
	for i := range 30 {
		if l.say("pixel", "10.98.99.2:3773", "why", now.Add(time.Duration(i)*time.Second)) {
			said++
		}
	}
	if said != 1 {
		t.Fatalf("30 refusals in a minute made %d lines", said)
	}
	if !l.say("pixel", "10.98.99.2:3773", "another reason", now) || !l.say("pixel", "10.98.99.2:22", "why", now) ||
		!l.say("tablet", "10.98.99.2:3773", "why", now) {
		t.Fatal("another reason, address or phone was left out")
	}
	if !l.say("pixel", "10.98.99.2:3773", "why", now.Add(phoneLogEvery)) {
		t.Fatal("a minute later, the line was left out")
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

// phoneConfig is the code of a phone with key priv at addr, for the
// relay whose WireGuard key is key, at bound.
func phoneConfig(priv []byte, addr netip.Addr, key []byte, bound netip.AddrPort) string {
	return fmt.Sprintf("[Interface]\nPrivateKey = %s\nAddress = %s/32\nMTU = 1280\n\n[Peer]\nPublicKey = %s\nEndpoint = %s\nAllowedIPs = %s\nPersistentKeepalive = 25\n",
		base64.StdEncoding.EncodeToString(priv), addr, base64.StdEncoding.EncodeToString(key), bound, network.ServicesRange)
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
	var said syncLog
	log.SetOutput(io.MultiWriter(&said, os.Stderr))
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	l := startNetLaptop(t)
	srv := netApp(t)
	dir := t.TempDir()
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
	offer(netmember.Port{Name: "T3 Code", Addr: t3}, netmember.Port{Name: "LAN", SOCKS: true})
	priv, err := netmember.NewWireGuardKey()
	if err != nil {
		t.Fatal(err)
	}
	pixel, err := l.m.AddPhone(ctx, l.admin, "pixel", priv.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}
	self := srv.net.info.Device
	t3At, lanAt := netip.MustParseAddrPort("10.98.99.2:3773"), netip.MustParseAddrPort("10.98.99.2:1080")
	if err := l.m.SetPhoneAddrs(ctx, l.admin, nil, []network.PhoneAddr{
		{Addr: t3At, Device: self, Port: "T3 Code", Via: [][]byte{key[:]}},
		{Addr: lanAt, Device: self, Port: "LAN", Via: [][]byte{key[:]}},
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
	ph, err := wgphone.Up(phoneConfig(priv.Bytes(), pixel.Addr, key[:], bound))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ph.Close)
	if err := ph.AwaitHandshake(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	reaches := func(what string) {
		t.Helper()
		var last error
		waitAll(t, what, func() bool {
			c, err := ph.Dial("tcp", t3At.String(), 5*time.Second)
			if err != nil {
				last = err
				return false
			}
			defer func() { _ = c.Close() }()
			_ = c.SetDeadline(time.Now().Add(5 * time.Second))
			line, err := bufio.NewReader(c).ReadString('\n')
			last = fmt.Errorf("%q, %v", line, err)
			return line == "t3 code here\n"
		}, srv)
		if last != nil && t.Failed() {
			t.Log(last)
		}
	}
	reaches("T3 Code through the relay")

	refused := func(to netip.AddrPort, why phoneWhy) {
		t.Helper()
		if c, err := ph.Dial("tcp", to.String(), 5*time.Second); err == nil {
			_ = c.Close()
			t.Fatalf("%s took the connection", to)
		}
		waitAll(t, "the Window Log to say "+string(why), func() bool {
			return said.count("refused", network.IDPrefix(pixel.ID), "stream to "+to.String(), string(why)) > 0
		}, srv)
	}
	// 4: a SOCKS port, 30 times more in a minute: one line.
	refused(lanAt, phoneSOCKS)
	for range 30 {
		if c, err := ph.Dial("tcp", lanAt.String(), 5*time.Second); err == nil {
			_ = c.Close()
			t.Fatal("the SOCKS port took the connection")
		}
	}
	if n := said.count("refused", network.IDPrefix(pixel.ID), "stream to "+lanAt.String()); n != 1 {
		t.Fatalf("31 refusals in a minute made %d lines in the Window Log:\n%s", n, said.String())
	}
	// 4: a port no longer offered.
	offer(netmember.Port{Name: "LAN", SOCKS: true})
	refused(t3At, phoneNotOffered)
	offer(netmember.Port{Name: "T3 Code", Addr: t3}, netmember.Port{Name: "LAN", SOCKS: true})
	reaches("T3 Code offered again")

	// 2: Home's certificate replaced. A knock on a socket still on the
	// old pin is refused; once the server is back on the new pin, the
	// phone gets through.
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

	// 5: Everything off.
	if err := srv.stopServing(); err != nil {
		t.Fatal(err)
	}
	refused(t3At, phoneEverythingOff)

	// 1: a phone the roster doesn't hold, as a relay could make up.
	stranger := network.NewID()
	srv.phoneTo(ctx, srv.net.m, srv.net.m.ClientOf(network.Relay{Address: l.addr, Pin: newPin}), "no-such-ticket", stranger, t3At.String())
	if said.count("phone "+network.IDPrefix(stranger), string(phoneNotIn)) != 1 {
		t.Fatalf("a phone not in the roster wasn't refused by check 1:\n%s", said.String())
	}
}
