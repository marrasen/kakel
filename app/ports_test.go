package app

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// lineServer answers each connection with line, on an address of the
// loopback other than 127.0.0.1, so the kakel using the port can listen
// at the same port number on 127.0.0.1 in the same test.
func lineServer(t *testing.T, line string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.2:0")
	if err != nil {
		t.Skipf("no second loopback address here: %v", err)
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
// desk to see it. It returns the address offered.
func offerT3(t *testing.T, srv, desk *app) string {
	t.Helper()
	addr := lineServer(t, "t3 code here\n")
	srv.handle(NetworkOffer{Ports: []netmember.Port{{Name: "T3 Code", Addr: addr}}})
	waitAll(t, "the desktop to see T3 Code offered", func() bool {
		desk.showNetwork()
		p, ok := portOf(desk, "T3 Code")
		return ok && !p.On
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

// kakel -relay-pipe takes a kakel of the network by its name: the pipe
// reaches its serve, which says it speaks SSH. A name nobody goes by
// says which names there are.
func TestARelayPipeTakesAKakelByName(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	server, _ := device(desk, "server")
	c, err := pipeByName(t.Context(), desk.networkAt, "", strings.ToUpper(server.Name), relay.Dialer{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	got := make(chan string, 1)
	go func() {
		_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
		line, _ := bufio.NewReader(c).ReadString('\n')
		got <- line
	}()
	var line string
	waitAll(t, "the server to answer the pipe", func() bool {
		select {
		case line = <-got:
			return true
		default:
			return false
		}
	}, srv, desk)
	if !strings.HasPrefix(line, "SSH-2.0-") {
		t.Fatalf("the pipe heard %q", line)
	}
	_, err = pipeByName(t.Context(), desk.networkAt, "", "nobody", relay.Dialer{})
	if err == nil || !strings.Contains(err.Error(), server.Name) {
		t.Fatalf("a name nobody goes by: %v", err)
	}
}
