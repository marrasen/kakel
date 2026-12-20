package app

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	mrand "math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
)

// lineServer answers each connection with line, on an address of the
// loopback other than 127.0.0.1, so the kakel using the port can listen
// at the same port number on 127.0.0.1 in the same test. The number is
// below the ports the system hands out for outgoing connections (from
// 32768 on Linux, 49152 on Windows), so no connection made meanwhile
// takes it on 127.0.0.1 while a test closes the port there and opens it
// again.
func lineServer(t *testing.T, line string) string {
	t.Helper()
	if ln, err := net.Listen("tcp", "127.0.0.2:0"); err != nil {
		t.Skipf("no second loopback address here: %v", err)
	} else {
		_ = ln.Close()
	}
	var ln net.Listener
	for try := 0; ln == nil; try++ {
		if try == 200 {
			t.Fatal("no port free on both 127.0.0.1 and 127.0.0.2")
		}
		port := strconv.Itoa(20000 + mrand.IntN(12000))
		free, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", port))
		if err != nil {
			continue
		}
		_ = free.Close()
		if l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.2", port)); err == nil {
			ln = l
		}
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
				// Held open until the other end goes, so a test sees a
				// connection cut off.
				_, _ = io.Copy(io.Discard, c)
				_ = c.Close()
			}()
		}
	}()
	return ln.Addr().String()
}

// portOf is the port named name in a's network state, from any kakel.
func portOf(a *app, name string) (NetPort, bool) {
	i := slices.IndexFunc(a.st.Network.Ports, func(p NetPort) bool { return p.Name == name })
	if i < 0 {
		return NetPort{}, false
	}
	return a.st.Network.Ports[i], true
}

// readLine dials addr and reads the first line it says.
func readLine(t *testing.T, addr string) (net.Conn, string) {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		t.Fatalf("read from %s: %q, %v", addr, line, err)
	}
	_ = c.SetReadDeadline(time.Time{})
	return c, line
}

// offerT3 has srv offer T3 Code at a server of its own, and waits for
// desk to see it, and srv to show it: the record desk reads is written
// just before. It returns the address offered.
func offerT3(t *testing.T, srv, desk *app) string {
	t.Helper()
	addr := lineServer(t, "t3 code here\n")
	srv.handle(NetworkOffer{Ports: []netmember.Port{{Name: "T3 Code", Addr: addr}}})
	waitAll(t, "the desktop to see T3 Code offered", func() bool {
		desk.showNetwork()
		p, ok := portOf(desk, "T3 Code")
		return ok && !p.On && len(srv.st.Network.Offers) == 1
	}, srv, desk)
	return addr
}

// The goal of the issue: the server offers T3 Code; the desktop turns it
// on by hand, and it answers on the desktop's 127.0.0.1 at the same port.
// Turned on, it opens at start, kept in the network's folder. Offered no
// more, it closes on the desktop.
func TestAPortTheServerOffersAnswersOnTheDesktop(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	addr := offerT3(t, srv, desk)
	if own := srv.st.Network.Offers; len(own) != 1 || own[0].Addr != addr {
		t.Fatalf("the server says it offers %+v", own)
	}
	p, _ := portOf(desk, "T3 Code")
	_, port, _ := net.SplitHostPort(addr)
	server, _ := device(desk, "server")
	if p.Local != "127.0.0.1:"+port || p.Where != addr || p.KakelName != server.Name || p.Kakel != server.ID {
		t.Fatalf("the desktop shows %+v", p)
	}
	desk.handle(NetworkPort{Kakel: p.Kakel, Name: "T3 Code", On: true})
	p, _ = portOf(desk, "T3 Code")
	if !p.On || !p.AtStart || p.Problem != "" {
		t.Fatalf("turned on, the desktop shows %+v (%+v)", p, desk.st.Notices)
	}
	got := make(chan string, 1)
	go func() {
		c, line := readLine(t, p.Local)
		_ = c.Close()
		got <- line
	}()
	var line string
	waitAll(t, "T3 Code to answer on the desktop", func() bool {
		select {
		case line = <-got:
			return true
		default:
			return false
		}
	}, srv, desk)
	if line != "t3 code here\n" {
		t.Fatalf("the port said %q", line)
	}
	if c := desk.net.m.PortChoices(); len(c) != 1 || !c[0].AtStart || c[0].Kakel != p.Kakel {
		t.Fatalf("kept %+v", c)
	}

	// Offered no more: it closes on the desktop, and the port is free.
	srv.handle(NetworkOffer{})
	waitAll(t, "T3 Code to close on the desktop", func() bool {
		desk.showNetwork()
		_, ok := portOf(desk, "T3 Code")
		return !ok && len(desk.net.ports.runs) == 0
	}, srv, desk)
	if _, err := net.DialTimeout("tcp", p.Local, time.Second); err == nil {
		t.Fatalf("%s still answers", p.Local)
	}
}

// A port turned on opens at start: as the copy held shows it offered,
// with no click. Turned off, it doesn't.
func TestAPortOpensAtStart(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	offerT3(t, srv, desk)
	p, _ := portOf(desk, "T3 Code")
	desk.handle(NetworkPort{Kakel: p.Kakel, Name: "T3 Code", On: true})
	// As after a restart: nothing listens, and the choice is read again.
	k := portKey{p.Kakel, "T3 Code"}
	desk.netPortClose(k, "")
	desk.net.ports.choices = desk.net.m.PortChoices()
	desk.netPortsKnow(false)
	desk.showNetwork()
	if p, _ := portOf(desk, "T3 Code"); !p.On {
		t.Fatalf("not open at start: %+v", p)
	}
	desk.handle(NetworkPort{Kakel: p.Kakel, Name: "T3 Code", On: false})
	desk.netPortsKnow(false)
	desk.showNetwork()
	if p, _ := portOf(desk, "T3 Code"); p.On || p.AtStart {
		t.Fatalf("turned off, it shows %+v", p)
	}
	if c := desk.net.m.PortChoices(); len(c) != 0 {
		t.Fatalf("turned off, kept %+v", c)
	}
}

// kakel -serve -use-port turns on a port another kakel offers, by the
// kakel's name and the port's, as Settings › Network does: it opens as
// soon as it is offered, and opens at start, kept in ports.json. Started
// again without it, the port closes, and opens at start no more.
func TestUsePortTurnsOnAPortHeadless(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	server, _ := device(desk, "server")
	desk.opts.serve.on, desk.opts.serve.uses = true, strings.ToUpper(server.Name)+"/T3 Code"
	srv.handle(NetworkOffer{Ports: []netmember.Port{{Name: "T3 Code", Addr: lineServer(t, "t3 code here\n")}}})
	waitAll(t, "T3 Code to open on the headless kakel", func() bool {
		desk.showNetwork()
		p, _ := portOf(desk, "T3 Code")
		return p.On && p.AtStart
	}, srv, desk)
	p, _ := portOf(desk, "T3 Code")
	got := make(chan string, 1)
	go func() {
		c, line := readLine(t, p.Local)
		_ = c.Close()
		got <- line
	}()
	var line string
	waitAll(t, "T3 Code to answer", func() bool {
		select {
		case line = <-got:
			return true
		default:
			return false
		}
	}, srv, desk)
	if line != "t3 code here\n" {
		t.Fatalf("the port said %q", line)
	}
	if c := desk.net.m.PortChoices(); len(c) != 1 || !c[0].AtStart || !c[0].UsePort || c[0].Kakel != server.ID || c[0].Local != p.Local {
		t.Fatalf("kept %+v", c)
	}
	desk.opts.serve.uses = ""
	desk.netPortsKnow(false)
	desk.showNetwork()
	if p, _ := portOf(desk, "T3 Code"); p.On || p.AtStart {
		t.Fatalf("no longer named, it shows %+v", p)
	}
	if c := desk.net.m.PortChoices(); len(c) != 0 {
		t.Fatalf("no longer named, kept %+v", c)
	}
}

// -use-port's whole list is of the ports -use-port turned on: a port
// turned on in Settings, or kept from before choices had a source,
// stays on at a start that names other ports, or none; and named for a
// while, then no longer, it is still the user's.
func TestUsePortLeavesSettingsChoices(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	offerT3(t, srv, desk)
	p, _ := portOf(desk, "T3 Code")
	desk.handle(NetworkPort{Kakel: p.Kakel, Name: "T3 Code", On: true})
	if c := desk.net.m.PortChoices(); len(c) != 1 || c[0].UsePort {
		t.Fatalf("turned on in Settings, kept %+v", c)
	}
	k := portKey{p.Kakel, "T3 Code"}
	restart := func(uses string) {
		t.Helper()
		desk.netPortClose(k, "")
		desk.opts.serve.on, desk.opts.serve.uses = true, uses
		desk.net.ports.used = nil
		desk.net.ports.choices = desk.net.m.PortChoices()
		desk.netPortsKnow(false)
		desk.showNetwork()
	}
	check := func(when string) {
		t.Helper()
		if p, _ := portOf(desk, "T3 Code"); !p.On || !p.AtStart {
			t.Fatalf("%s, the Settings port shows %+v", when, p)
		}
		if c := desk.net.m.PortChoices(); len(c) != 1 || c[0].UsePort {
			t.Fatalf("%s, kept %+v", when, c)
		}
	}
	restart("nobody/else")
	check("started with -use-port naming another port")
	server, _ := device(desk, "server")
	restart(server.Name + "/T3 Code")
	check("named by -use-port too")
	restart("")
	check("no longer named")
	// A ports.json from before choices had a source.
	raw, err := os.ReadFile(filepath.Join(desk.net.m.Dir, "ports.json"))
	if err != nil || strings.Contains(string(raw), "usePort") {
		t.Fatalf("ports.json: %s, %v", raw, err)
	}
	restart("nobody/else")
	check("an old choice, with -use-port naming another port")
}

// A server can't move a port on the desktop without a click: offered
// at another port, or as a SOCKS proxy, a port that was on closes, stops
// opening at start, and the desktop says to turn it on again. Nothing
// listens at the new place until then, at start neither.
func TestAChangedPortWaitsForAClick(t *testing.T) {
	for _, tc := range []struct {
		name string
		to   func(t *testing.T) netmember.Port
	}{
		{"another port", func(t *testing.T) netmember.Port {
			return netmember.Port{Name: "T3 Code", Addr: lineServer(t, "moved\n")}
		}},
		{"a SOCKS proxy", func(t *testing.T) netmember.Port {
			return netmember.Port{Name: "T3 Code", SOCKS: true}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, srv, desk := deskOnServer(t)
			offerT3(t, srv, desk)
			p, _ := portOf(desk, "T3 Code")
			desk.handle(NetworkPort{Kakel: p.Kakel, Name: "T3 Code", On: true})
			if c := desk.net.m.PortChoices(); len(c) != 1 || c[0].Local != p.Local || c[0].SOCKS {
				t.Fatalf("turned on, kept %+v", c)
			}
			to := tc.to(t)
			srv.handle(NetworkOffer{Ports: []netmember.Port{to}})
			waitAll(t, "the desktop to see the port changed", func() bool {
				desk.showNetwork()
				got, ok := portOf(desk, "T3 Code")
				return ok && got.Local == to.Local()
			}, srv, desk)
			got, _ := portOf(desk, "T3 Code")
			if got.On || got.AtStart {
				t.Fatalf("changed, the desktop shows %+v", got)
			}
			if c := desk.net.m.PortChoices(); len(c) != 0 {
				t.Fatalf("changed, kept %+v", c)
			}
			if !slices.ContainsFunc(desk.st.Notices, func(n Notice) bool {
				return strings.Contains(n.Body, "T3 Code on "+got.KakelName+" changed; turn it on again.") && n.Kind == NoticeFailed
			}) {
				t.Fatalf("no notice says it: %+v", desk.st.Notices)
			}
			if c, err := net.DialTimeout("tcp", to.Local(), time.Second); err == nil {
				_ = c.Close()
				if len(desk.net.ports.runs) != 0 {
					t.Fatalf("the desktop listens at %s with no click", to.Local())
				}
			}
			// Turned on again, by hand, it opens where it is offered now.
			desk.handle(NetworkPort{Kakel: p.Kakel, Name: "T3 Code", On: true})
			if got, _ := portOf(desk, "T3 Code"); !got.On || !got.AtStart {
				t.Skipf("turned on again: %+v (%+v); the port may be in use here", got, desk.st.Notices)
			}
			if c := desk.net.m.PortChoices(); len(c) != 1 || c[0].Local != to.Local() || c[0].SOCKS != to.SOCKS {
				t.Fatalf("turned on again, kept %+v", c)
			}
		})
	}
}

// A port kept to open at start doesn't open at start once it is offered
// somewhere else here: as after a restart, the choice is turned off and
// the user told.
func TestAChangedPortDoesntOpenAtStart(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	offerT3(t, srv, desk)
	p, _ := portOf(desk, "T3 Code")
	desk.handle(NetworkPort{Kakel: p.Kakel, Name: "T3 Code", On: true})
	// As while this kakel was closed: nothing listens, and the server
	// offers a SOCKS proxy under the name.
	k := portKey{p.Kakel, "T3 Code"}
	desk.netPortClose(k, "")
	srv.handle(NetworkOffer{Ports: []netmember.Port{{Name: "T3 Code", SOCKS: true}}})
	waitAll(t, "the desktop to see the SOCKS port", func() bool {
		desk.showNetwork()
		got, ok := portOf(desk, "T3 Code")
		return ok && got.SOCKS
	}, srv, desk)
	desk.net.ports.choices = desk.net.m.PortChoices()
	desk.netPortsKnow(false)
	desk.showNetwork()
	if got, _ := portOf(desk, "T3 Code"); got.On || got.AtStart || len(desk.net.ports.runs) != 0 {
		t.Fatalf("it opened at start as a SOCKS proxy: %+v", got)
	}
	if c := desk.net.m.PortChoices(); len(c) != 0 {
		t.Fatalf("kept %+v", c)
	}
}

// A port in use on the desktop is said so, plainly, in a notice and
// beside the port; no other port is picked.
func TestAPortInUseIsSaid(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	offerT3(t, srv, desk)
	p, _ := portOf(desk, "T3 Code")
	taken, err := net.Listen("tcp", p.Local)
	if err != nil {
		t.Skipf("the port is in use already: %v", err)
	}
	defer taken.Close()
	desk.handle(NetworkPort{Kakel: p.Kakel, Name: "T3 Code", On: true})
	got, _ := portOf(desk, "T3 Code")
	if got.On || !strings.Contains(got.Problem, p.Local+" is in use on this computer") {
		t.Fatalf("the port shows %+v", got)
	}
	if !slices.ContainsFunc(desk.st.Notices, func(n Notice) bool {
		return strings.Contains(n.Body, "is in use on this computer") && n.Kind == NoticeFailed
	}) {
		t.Fatalf("no notice says it: %+v", desk.st.Notices)
	}
	if len(desk.net.ports.runs) != 0 {
		t.Fatalf("it listens somewhere else: %+v", desk.net.ports.runs)
	}
}

// The server dials only what it offers, and only for the kakels of its
// network: no port by another name, no key from outside it, and a SOCKS
// target only through a SOCKS port it offers.
func TestOnlyTheNetworkReachesOnlyTheOfferedPorts(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	addr := offerT3(t, srv, desk)
	ctx := t.Context()
	deskKey, err := ssh.NewPublicKey(desk.net.m.Keys.Device.Public())
	if err != nil {
		t.Fatal(err)
	}
	c, err := srv.portTo(ctx, deskKey.Marshal(), "the desktop", "T3 Code", "ignored:1")
	if err != nil {
		t.Fatalf("the desktop was refused: %v", err)
	}
	_ = c.Close()
	_, stranger, _ := ed25519.GenerateKey(rand.Reader)
	strangerKey, _ := ssh.NewPublicKey(stranger.Public())
	if _, err := srv.portTo(ctx, strangerKey.Marshal(), "a stranger", "T3 Code", ""); err == nil {
		t.Fatal("a key outside the network reached the port")
	}
	if _, err := srv.portTo(ctx, nil, "nobody", "T3 Code", ""); err == nil {
		t.Fatal("no key reached the port")
	}
	if _, err := srv.portTo(ctx, deskKey.Marshal(), "the desktop", "ssh", ""); err == nil {
		t.Fatal("a port not offered was reached")
	}
	// The server kakel itself is no kakel let in to its own ports.
	srvKey, _ := ssh.NewPublicKey(srv.net.m.Keys.Device.Public())
	if _, err := srv.portTo(ctx, srvKey.Marshal(), "the server", "T3 Code", ""); err == nil {
		t.Fatal("the server's own key reached its port")
	}

	// A SOCKS port offered reaches what the client names.
	srv.handle(NetworkOffer{Ports: []netmember.Port{{Name: "T3 Code", Addr: addr}, {Name: "LAN", SOCKS: true}}})
	waitAll(t, "the server to offer LAN", func() bool {
		own := srv.net.ports.own.Load()
		return own != nil && len(*own) == 2
	}, srv, desk)
	c, err = srv.portTo(ctx, deskKey.Marshal(), "the desktop", "LAN", addr)
	if err != nil {
		t.Fatalf("the SOCKS port: %v", err)
	}
	_ = c.Close()
	if _, err := srv.portTo(ctx, deskKey.Marshal(), "the desktop", "LAN", "no port"); err == nil {
		t.Fatal("the SOCKS port took no address")
	}
}

// A kakel taken off the roster loses the ports at once: the stream it
// has open is cut off, and a new one is refused.
func TestARemovedKakelLosesThePortsAtOnce(t *testing.T) {
	l, srv, desk := deskOnServer(t)
	offerT3(t, srv, desk)
	p, _ := portOf(desk, "T3 Code")
	desk.handle(NetworkPort{Kakel: p.Kakel, Name: "T3 Code", On: true})
	p, _ = portOf(desk, "T3 Code")
	type opened struct {
		c    net.Conn
		line string
	}
	got := make(chan opened, 1)
	go func() {
		c, line := readLine(t, p.Local)
		got <- opened{c, line}
	}()
	var o opened
	waitAll(t, "T3 Code to answer", func() bool {
		select {
		case o = <-got:
			return true
		default:
			return false
		}
	}, srv, desk)
	defer o.c.Close()

	held := *srv.net.roster
	fork := held
	fork.Devices = slices.DeleteFunc(slices.Clone(held.Devices), func(d network.Device) bool { return d.ID == desk.net.info.Device })
	_, r, err := network.Sign(fork, l.admin)
	if err != nil {
		t.Fatal(err)
	}
	srv.netKnows(r, srv.net.names)
	cut := make(chan error, 1)
	go func() {
		_ = o.c.SetReadDeadline(time.Now().Add(10 * time.Second))
		_, err := o.c.Read(make([]byte, 1))
		cut <- err
	}()
	var readErr error
	waitAll(t, "the open stream to be cut off", func() bool {
		select {
		case readErr = <-cut:
			return true
		default:
			return false
		}
	}, srv, desk)
	if ne, ok := readErr.(net.Error); ok && ne.Timeout() {
		t.Fatal("the stream was not cut off within ten seconds")
	}
	deskKey, _ := ssh.NewPublicKey(desk.net.m.Keys.Device.Public())
	if _, err := srv.portTo(t.Context(), deskKey.Marshal(), "the desktop", "T3 Code", ""); err == nil {
		t.Fatal("the removed desktop still reaches the port")
	}
	// And through the port on the desktop: the connection is made again,
	// and refused.
	again := make(chan error, 1)
	go func() {
		c, err := net.DialTimeout("tcp", p.Local, 5*time.Second)
		if err == nil {
			defer c.Close()
			_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
			_, err = c.Read(make([]byte, 1))
		}
		again <- err
	}()
	waitAll(t, "a new stream to be refused", func() bool {
		select {
		case readErr = <-again:
			return true
		default:
			return false
		}
	}, srv, desk)
	if ne, ok := readErr.(net.Error); readErr == nil || ok && ne.Timeout() {
		t.Fatalf("a new stream through the port: %v", readErr)
	}
}

// kakel -relay-pipe takes a kakel of the network by its name, as
// USAGE.md's ~/.ssh/config does: plain ssh signs in through the pipe
// with the user's own key once that key is let in on the kakel, and is
// refused before. A name nobody goes by says which names there are.
func TestARelayPipeTakesAKakelByName(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	server, _ := device(desk, "server")
	hostKey, err := netmember.HostKeyOf(desk.net.roster, server.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	userKey, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	// signIn signs in as plain ssh does: kakel -relay-pipe as its
	// ProxyCommand, the user's key, and the host key checked.
	signIn := func() error {
		done := make(chan error, 1)
		go func() {
			c, err := pipeByName(t.Context(), desk.networkAt, "", strings.ToUpper(server.Name), relay.Dialer{})
			if err != nil {
				done <- err
				return
			}
			defer func() { _ = c.Close() }()
			_ = c.SetDeadline(time.Now().Add(20 * time.Second))
			sc, chans, reqs, err := ssh.NewClientConn(c, server.Name, &ssh.ClientConfig{
				User: "kakel", Auth: []ssh.AuthMethod{ssh.PublicKeys(userKey)}, HostKeyCallback: ssh.FixedHostKey(hostKey),
			})
			if err != nil {
				done <- err
				return
			}
			client := ssh.NewClient(sc, chans, reqs)
			defer func() { _ = client.Close() }()
			done <- nil
		}()
		var err error
		waitAll(t, "the sign-in through the pipe", func() bool {
			select {
			case err = <-done:
				return true
			default:
				return false
			}
		}, srv, desk)
		return err
	}
	if err := signIn(); err == nil || !strings.Contains(err.Error(), "unable to authenticate") {
		t.Fatalf("a key not let in on the server signed in through the pipe: %v", err)
	}
	// Let in on the server, as -allow or People does
	if _, err := serve.Allow(srv.serving.allowed, string(ssh.MarshalAuthorizedKey(userKey.PublicKey()))); err != nil {
		t.Fatal(err)
	}
	srv.applyAllowedEverywhere()
	if err := signIn(); err != nil {
		t.Fatalf("signing in through the pipe with a key let in: %v", err)
	}
	_, err = pipeByName(t.Context(), desk.networkAt, "", "nobody", relay.Dialer{})
	if err == nil || !strings.Contains(err.Error(), server.Name) {
		t.Fatalf("a name nobody goes by: %v", err)
	}
}

// kakel -relay-pipe tries the roster's relays in order: with the first
// down, it reaches the kakel through the second, as kakel's own windows
// do.
func TestARelayPipeFallsBackToTheSecondRelay(t *testing.T) {
	l, srv, desk := deskOnServer(t)
	server, _ := device(desk, "server")
	bDir := testhome.Dir(t)
	claim, err := relay.NewNetworkClaim(bDir)
	if err != nil {
		t.Fatal(err)
	}
	bs, err := relay.NewNetworkServer(bDir)
	if err != nil {
		t.Fatal(err)
	}
	bln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = bs.Serve(bln) }()
	t.Cleanup(func() { _ = bs.Close() })
	rb := network.Relay{Address: bln.Addr().String(), Pin: bs.Pin()}
	cur, _ := l.m.Roster()
	next := cur.Next()
	next.Relays = []network.Relay{cur.Relays[0], rb}
	s2, _, err := network.Sign(next, l.admin)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := l.m.Client()
	defer ca.Close()
	if _, err := ca.PushRosters(t.Context(), relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{s2}}); err != nil {
		t.Fatal(err)
	}
	if err := l.m.Store.PutRoster(s2); err != nil {
		t.Fatal(err)
	}
	chain, _ := l.m.Store.Rosters(0)
	cb := &relay.NetworkClient{Addr: rb.Address, Pin: rb.Pin, Key: l.m.Keys.Device}
	if _, err := cb.PushRosters(t.Context(), relay.RosterPush{Rosters: chain, Claim: claim}); err != nil {
		t.Fatal(err)
	}
	cb.Close()
	for _, a := range []*app{srv, desk} {
		a.netRefresh(t.Context(), a.net.m, nil, 0)
	}
	waitAll(t, "both kakels to take the second relay", func() bool {
		return srv.net.roster != nil && len(srv.net.roster.Relays) == 2 && desk.net.roster != nil && len(desk.net.roster.Relays) == 2
	}, srv, desk)
	// The first relay goes down.
	_ = l.srv.Close()
	got := make(chan string, 1)
	go func() {
		var last error
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			c, err := pipeByName(t.Context(), desk.networkAt, "", server.Name, relay.Dialer{})
			if err != nil {
				last = err
				continue
			}
			_ = c.SetDeadline(time.Now().Add(10 * time.Second))
			line, err := bufio.NewReader(c).ReadString('\n')
			_ = c.Close()
			if err != nil {
				last = err
				continue
			}
			got <- line
			return
		}
		got <- "gave up: " + last.Error()
	}()
	var line string
	waitAll(t, "the pipe through the second relay", func() bool {
		select {
		case line = <-got:
			return true
		default:
			return false
		}
	}, srv, desk)
	if !strings.HasPrefix(line, "SSH-2.0-") {
		t.Fatalf("through the second relay, the kakel said %q", line)
	}
}

// kakel -relay-pipe looks as Machines does: a machine saved in Machines
// by the name comes before a kakel of the network called the same, as a
// kakel picks its own name.
func TestARelayPipeTakesASavedMachineFirst(t *testing.T) {
	_, _, desk := deskOnServer(t)
	server, _ := device(desk, "server")
	at := filepath.Join(testhome.Dir(t), "servers.json")
	book, err := remote.LoadBook(at)
	if err != nil {
		t.Fatal(err)
	}
	if err := book.Put(remote.Host{Name: strings.ToLower(server.Name), Address: "127.0.0.1", Port: 22, User: "tester"}, ""); err != nil {
		t.Fatal(err)
	}
	_, err = pipeByName(t.Context(), desk.networkAt, at, server.Name, relay.Dialer{})
	if err == nil || !strings.Contains(err.Error(), "is saved in Machines, but not as a kakel sharing through a relay") {
		t.Fatalf("a saved machine called as the server: %v", err)
	}
}

// A name two kakels of the network share is refused, and the refusal
// says which kakels they are.
func TestARelayPipeRefusesANameTwoKakelsShare(t *testing.T) {
	l, srv, desk := deskOnServer(t)
	server, _ := device(desk, "server")
	twin := netApp(t)
	l.joined(t, twin, network.RoleServer, srv, desk)
	var err error
	waitAll(t, "the desktop to know both servers", func() bool {
		var c net.Conn
		c, err = pipeByName(t.Context(), desk.networkAt, "", server.Name, relay.Dialer{})
		if c != nil {
			_ = c.Close()
		}
		return err != nil
	}, srv, desk, twin)
	if !strings.Contains(err.Error(), "2 kakels of your network are called") || !strings.Contains(err.Error(), server.ID) ||
		!strings.Contains(err.Error(), twin.net.info.Device) {
		t.Fatalf("a name two kakels share: %v", err)
	}
}

// A kakel with Everything off offers ports nobody reaches: its state
// says so, for Settings › Network to grow in a note, and a stream on the
// kakel using the port fails, shown beside the port until one gets
// through again.
func TestAPortOfAKakelNotServingSaysSo(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	offerT3(t, srv, desk)
	srv.showNetwork()
	if !srv.st.Network.Serving {
		t.Fatal("serving, the server says Everything is off")
	}
	p, _ := portOf(desk, "T3 Code")
	desk.handle(NetworkPort{Kakel: p.Kakel, Name: "T3 Code", On: true})
	if err := srv.stopServing(); err != nil {
		t.Fatal(err)
	}
	srv.showServing()
	if srv.st.Network.Serving {
		t.Fatal("with Everything off, the server says it serves")
	}
	// One stream at a time, each read until it ends or says a byte.
	var dialing atomic.Bool
	dialOnce := func() {
		if dialing.Swap(true) {
			return
		}
		go func() {
			defer dialing.Store(false)
			c, err := net.DialTimeout("tcp", p.Local, 5*time.Second)
			if err == nil {
				_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
				_, _ = c.Read(make([]byte, 1))
				_ = c.Close()
			}
		}()
	}
	dialOnce()
	waitAll(t, "the desktop to show the stream failed", func() bool {
		desk.showNetwork()
		got, _ := portOf(desk, "T3 Code")
		return strings.HasPrefix(got.Stream, "A connection failed: ")
	}, srv, desk)
	if err := srv.serveNetworkOnly(); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "a stream to get through again", func() bool {
		dialOnce()
		desk.showNetwork()
		got, _ := portOf(desk, "T3 Code")
		return got.Stream == ""
	}, srv, desk)
}

// A port's connection is kept while the roster changes around it, but
// not once the other kakel's host key, or this kakel's own key, is
// another: a key replaced because it was stolen keeps no connection.
func TestAPortLinkKnowsANewKey(t *testing.T) {
	signer := func() ssh.Signer {
		_, k, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		s, err := ssh.NewSignerFromKey(k)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	own, host, other := signer(), signer(), signer()
	was := &remote.DeviceSignIn{Key: own, HostKey: host.PublicKey()}
	if !sameSignIn(was, &remote.DeviceSignIn{Key: own, HostKey: host.PublicKey()}) {
		t.Error("the same keys are taken as new")
	}
	if sameSignIn(was, &remote.DeviceSignIn{Key: own, HostKey: other.PublicKey()}) {
		t.Error("a new host key is taken as the same")
	}
	if sameSignIn(was, &remote.DeviceSignIn{Key: other, HostKey: host.PublicKey()}) {
		t.Error("a new own key is taken as the same")
	}
	if sameSignIn(was, nil) {
		t.Error("no sign-in is taken as the same")
	}
}
