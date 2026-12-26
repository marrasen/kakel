//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"golang.zx2c4.com/wireguard/conn"

	"github.com/marrasen/kakel/network"
)

// The tests of QUIC beside WireGuard: one or more for each row of "What
// issue 2 must get right" (review/network-from-nothing-plan.md).

// newHubNet is newWGNet with QUIC beside its WireGuard.
func newHubNet(t *testing.T) *wgNet {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("the relay's WireGuard must run as a normal user: run the tests as one")
	}
	n := &wgNet{testNet: newTestNet(t), logs: &wgLog{}, door: NewDoorKey()}
	n.withWireGuard(0)
	n.pushed()
	n.cur = n.r1
	return n
}

// newOpenHubNet is newHubNet listening on every address, as a hub does: it
// has another socket under it then (everyBind).
func newOpenHubNet(t *testing.T, listen string) *wgNet {
	t.Helper()
	n := &wgNet{testNet: newTestNet(t), logs: &wgLog{}, door: NewDoorKey()}
	s, _ := n.running()
	s.Log = n.logs.logf
	bound, err := s.StartHub(listen, n.door)
	if err != nil {
		t.Fatal(err)
	}
	n.bound = netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), bound.Port())
	n.pushed()
	n.cur = n.r1
	return n
}

func (n *wgNet) hub() *hub {
	s, _ := n.running()
	return s.wireGuard().hub
}

// over is a client that reaches the hub at addr over QUIC alone: its TCP
// address is nobody's.
func (n *wgNet) over(addr string, key ed25519.PrivateKey, pool *HubPool) *NetworkClient {
	if pool == nil {
		pool = &HubPool{}
	}
	s, _ := n.running()
	c := &NetworkClient{Addr: "relay.invalid:1", Pin: s.Pin(), Key: key, Hub: &HubWay{Addr: addr, Door: n.door, Pool: pool}}
	n.t.Cleanup(func() {
		c.Close()
		pool.Close()
	})
	return c
}

// quic is over, straight to the hub.
func (n *wgNet) quic(key ed25519.PrivateKey) *NetworkClient {
	return n.over(n.bound.String(), key, nil)
}

// far is a kakel that answers knocks: serve gets each stream brought.
func far(t *testing.T, c *NetworkClient, serve func(net.Conn)) *NetControl {
	t.Helper()
	ctl, err := c.Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ctl.Close() })
	go func() {
		for {
			e, err := ctl.Next(context.Background())
			if err != nil {
				return
			}
			if e.Knock == "" {
				continue
			}
			go func() {
				in, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				if s, err := c.Accept(in, e.Knock, e.From); err == nil {
					serve(s)
				}
			}()
		}
	}()
	return ctl
}

func echoHub(c net.Conn) {
	defer func() { _ = c.Close() }()
	_, _ = io.Copy(c, c)
}

// joinHub opens a stream to device, and has it closed with the test.
func joinHub(t *testing.T, in context.Context, c *NetworkClient, device string) net.Conn {
	t.Helper()
	s, err := c.Join(in, device)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// awaitHub waits for ok.
func awaitHub(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not within %v: %s", limit, what)
		}
	}
}

func (n *wgNet) connsOf(key ed25519.PrivateKey) int {
	h := n.hub()
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.conns[string(key.Public().(ed25519.PublicKey))])
}

// link is pool's connection of lane.
func link(t *testing.T, p *HubPool, lane hubLane) *hubLink {
	t.Helper()
	for _, l := range p.all() {
		if l.k.lane == lane {
			<-l.ready
			if l.err != nil {
				t.Fatal(l.err)
			}
			return l
		}
	}
	t.Fatal("no such connection")
	return nil
}

// Everything kakels do over TCP works over QUIC, with a phone's WireGuard
// on the same port, and no proxy is asked.
func TestHubKakelsAndPhonesOnOnePort(t *testing.T) {
	n := newHubNet(t)
	pixel := newTestPhone(t, "10.98.98.2")
	n.push(func(r *network.Roster) {
		n.ownWG(n.key[:])(r)
		r.Phones = []network.Phone{pixel.entry()}
	})
	laptop := n.quic(n.laptop.key)
	laptop.Proxy = func(*http.Request) (*url.URL, error) { return nil, errors.New("a proxy was asked") }
	laptop.Dial = func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("TCP was dialled") }
	var ends atomic.Pointer[[2]net.Addr]
	laptop.Verified = func(l, r net.Addr) { ends.Store(&[2]net.Addr{l, r}) }
	rs, err := laptop.Rosters(ctx(t), 0)
	if err != nil || len(rs.Rosters) != 2 {
		t.Fatalf("%d rosters: %v", len(rs.Rosters), err)
	}
	// The real ends, as Direct at home needs them.
	e := ends.Load()
	if e == nil {
		t.Fatal("nobody was told where the hub is")
	}
	if at, ok := HostOfAddr(e[0]); !ok || at != netip.MustParseAddr("127.0.0.1") {
		t.Errorf("this end is told as %v", e[0])
	}
	if e[1].String() != n.bound.String() {
		t.Errorf("the hub at %s is told as %v", n.bound, e[1])
	}

	far(t, n.quic(n.desktop.key), echoHub)
	ph := n.up(pixel)
	if err := ph.AwaitHandshake(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	c := joinHub(t, ctx(t), laptop, n.desktop.dev.ID)
	if got := c.RemoteAddr(); got == nil {
		t.Error("the stream has no far end")
	}
	phone := echoes(t, ph)
	big := make([]byte, 4<<20)
	_, _ = rand.Read(big)
	go func() { _, _ = c.Write(big) }()
	back := make([]byte, len(big))
	if _, err := io.ReadFull(c, back); err != nil || !bytes.Equal(back, big) {
		t.Fatalf("4 MiB didn't come back whole: %v", err)
	}
	stillEchoes(t, phone)
	stillEchoes(t, c)

	// The connection at the hub knows where the kakel calls from.
	h := n.hub()
	for _, hc := range h.all() {
		if a := hubPeerOf(hc.c.RemoteAddr()); a == nil || a.addr.IP.String() != "127.0.0.1" || a.addr.Port == 0 {
			t.Errorf("a kakel calls from %v", hc.c.RemoteAddr())
		}
	}
	if d := h.bind.dropped.Load(); d > 0 {
		t.Logf("%d datagrams dropped", d)
	}
}

// The relay says where it answers over QUIC beside where it does over TCP,
// and in a field of its own: an older kakel reads the TCP ones only.
func TestHubSaysItsLANAddresses(t *testing.T) {
	fakeInterfaces(t, map[string][]string{"eth0": {"192.168.1.5/24"}})
	s := &NetworkServer{bound: []net.Addr{&net.TCPAddr{IP: net.IPv6unspecified, Port: 7443}, &net.UDPAddr{IP: net.IPv6unspecified, Port: 51820}}}
	tcp, udp := s.lanLocked()
	if !slices.Equal(tcp, []string{"192.168.1.5:7443"}) || !slices.Equal(udp, []string{"192.168.1.5:51820"}) {
		t.Errorf("TCP at %v, UDP at %v", tcp, udp)
	}
}

// One connection takes as many streams as a kakel may have, and the one
// after waits.
func TestHub900Streams(t *testing.T) {
	n := newHubNet(t)
	pool := &HubPool{}
	c := n.over(n.bound.String(), n.laptop.key, pool)
	for i := range mostHubStreams {
		s, err := pool.dial(ctx(t), c.Hub, c.Pin, c.Key, laneTyping)
		if err != nil {
			t.Fatalf("stream %d: %v", i, err)
		}
		// The hub hears of a stream with its first byte. It starts a TLS
		// record of a hello, which never ends.
		if _, err := s.Write([]byte{22}); err != nil {
			t.Fatal(err)
		}
	}
	h := n.hub()
	awaitHub(t, 10*time.Second, "900 streams at the hub", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		hc := h.conns[string(c.Key.Public().(ed25519.PublicKey))]
		return len(hc) == 1 && hc[0].streams == mostHubStreams
	})
	short, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, err := pool.dial(short, c.Hub, c.Pin, c.Key, laneTyping); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("one more stream: %v", err)
	}
}

// One key has a share of the hub's streams, over all its connections.
func TestHubStreamsPerKey(t *testing.T) {
	h := &hub{conns: map[string][]*hubConn{}}
	a, b := &hubConn{key: ed25519.PublicKey("a")}, &hubConn{key: ed25519.PublicKey("a")}
	other := &hubConn{key: ed25519.PublicKey("b")}
	for _, hc := range []*hubConn{a, b, other} {
		if why := h.add(hc); why != "" {
			t.Fatal(why)
		}
		hc.in.Store(true)
	}
	a.streams, b.streams = mostHubStreamsPer-1, 0
	if !h.stream(b) {
		t.Error("the last stream was refused")
	}
	if h.stream(b) || h.stream(a) {
		t.Error("a key got more streams than its share")
	}
	if !h.stream(other) {
		t.Error("one key's streams took another's")
	}
	h.streamGone(b)
	if !h.stream(a) {
		t.Error("a stream given back isn't free")
	}
}

// stall writes to each of cs, which nobody reads, until they stand still,
// and leaves them so.
func stall(t *testing.T, cs ...net.Conn) {
	t.Helper()
	var wrote atomic.Int64
	ended := make(chan error, len(cs))
	for _, c := range cs {
		go func() {
			for {
				n, err := c.Write(make([]byte, 64<<10))
				if err != nil {
					ended <- err
					return
				}
				wrote.Add(int64(n))
			}
		}()
	}
	for last := int64(-1); ; {
		select {
		case err := <-ended:
			t.Fatalf("the copy failed rather than stood still: %v", err)
		case <-time.After(150 * time.Millisecond):
		}
		now := wrote.Load()
		if now == last && now > 0 {
			return
		}
		last = now
	}
}

// A copy that nobody reads stops no typing: on both ends copies have a
// connection of their own.
func TestHubAStalledCopyDoesNotStopTyping(t *testing.T) {
	n := newHubNet(t)
	brought := make(chan net.Conn, 16)
	laptop, desktop := n.quic(n.laptop.key), n.quic(n.desktop.key)
	far(t, desktop, func(c net.Conn) {
		first := make([]byte, 1)
		if _, err := io.ReadFull(c, first); err != nil {
			return
		}
		if first[0] == 'c' {
			brought <- c // a copy: never read further
			return
		}
		echoHub(c)
	})
	typing := joinHub(t, ctx(t), laptop, n.desktop.dev.ID)
	_, _ = typing.Write([]byte("t"))
	stillEchoes(t, typing)
	for range 8 {
		c := joinHub(t, ForCopies(ctx(t)), laptop, n.desktop.dev.ID)
		if _, err := c.Write([]byte("c")); err != nil {
			t.Fatal(err)
		}
		<-brought
		stall(t, c)
	}
	var worst time.Duration
	for range 50 {
		start := time.Now()
		stillEchoes(t, typing)
		worst = max(worst, time.Since(start))
	}
	t.Logf("a line echoed in at most %v beside 8 copies that stand still", worst.Round(10*time.Microsecond))
	if worst > 2*time.Second {
		t.Errorf("typing took %v", worst)
	}
	// And a window opened now works too.
	again := joinHub(t, ctx(t), laptop, n.desktop.dev.ID)
	_, _ = again.Write([]byte("t"))
	stillEchoes(t, again)
	for who, key := range map[string]ed25519.PrivateKey{"laptop": n.laptop.key, "desktop": n.desktop.key} {
		if got := n.connsOf(key); got != 2 {
			t.Errorf("the %s has %d connections, not one for typing and one for copies", who, got)
		}
	}
}

// Many copies that stand still on one connection leave it room: a phone
// beside them goes on.
func TestHubStalledStreamsLeaveTheConnectionRoom(t *testing.T) {
	n := newHubNet(t)
	far(t, n.quic(n.desktop.key), func(c net.Conn) {
		first := make([]byte, 1)
		if _, err := io.ReadFull(c, first); err == nil && first[0] == 't' {
			echoHub(c)
		}
	})
	laptop := n.quic(n.laptop.key)
	var copies []net.Conn
	for range 40 {
		c := joinHub(t, ForCopies(ctx(t)), laptop, n.desktop.dev.ID)
		_, _ = c.Write([]byte("c"))
		copies = append(copies, c)
	}
	stall(t, copies...)
	c := joinHub(t, ForCopies(ctx(t)), laptop, n.desktop.dev.ID)
	_, _ = c.Write([]byte("t"))
	stillEchoes(t, c)
}

// streamPair is a QUIC connection between two ends in this test, and opens
// streams with both their ends in hand.
func streamPair(t *testing.T) func() (near, there *hubStream) {
	t.Helper()
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	cert, err := keyCert(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := hubConfig(hubStreamMost)
	cfg.MaxIncomingStreams = mostHubStreams
	ln, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{hubProto}}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	c, err := quic.DialAddr(ctx(t), ln.Addr().String(), &tls.Config{InsecureSkipVerify: true, NextProtos: []string{hubProto}}, hubConfig(hubStreamMost)) //nolint:gosec // the test's own
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.CloseWithError(hubBye, "") })
	sc, err := ln.Accept(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	return func() (near, there *hubStream) {
		t.Helper()
		a, err := c.OpenStreamSync(ctx(t))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = a.Write([]byte{1})
		b, err := sc.AcceptStream(ctx(t))
		if err != nil {
			t.Fatal(err)
		}
		at := func() net.Addr { return &net.UDPAddr{} }
		near, there = newHubStream(a, at, at, func() {}), newHubStream(b, at, at, func() {})
		_, _ = io.ReadFull(there, make([]byte, 1))
		return near, there
	}
}

// Closing a stream ends both its directions, at both ends, and cuts a
// Write that waits. What was written before still arrives.
func TestHubCloseEndsBothWays(t *testing.T) {
	open := streamPair(t)
	near, there := open()
	if _, err := near.Write([]byte("last words")); err != nil {
		t.Fatal(err)
	}
	_ = near.Close()
	if b, err := io.ReadAll(there); err != nil || string(b) != "last words" {
		t.Errorf("after Close the other end read %q, %v", b, err)
	}
	if _, err := near.Read(make([]byte, 1)); !errors.Is(err, net.ErrClosed) {
		t.Errorf("Read after Close: %v", err)
	}
	if _, err := near.Write([]byte{1}); !errors.Is(err, net.ErrClosed) {
		t.Errorf("Write after Close: %v", err)
	}
	awaitHub(t, 5*time.Second, "the other end's Write failing", func() bool {
		_, err := there.Write([]byte("x"))
		return errors.Is(err, syscall.ECONNRESET)
	})

	// A Write that waits for the other end to read.
	near, there = open()
	wrote := make(chan error, 1)
	go func() {
		_, err := near.Write(make([]byte, 64<<20))
		wrote <- err
	}()
	// Close only once the Write is under way: a Close before it closes
	// the stream as a whole, and the other end reads an end, not a cut.
	awaitHub(t, 5*time.Second, "the Write under way", func() bool {
		if near.wmu.TryLock() {
			near.wmu.Unlock()
			return false
		}
		return true
	})
	time.Sleep(100 * time.Millisecond)
	_ = near.Close()
	select {
	case err := <-wrote:
		if !errors.Is(err, net.ErrClosed) {
			t.Errorf("the Write that waited: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close left a Write waiting")
	}
	if _, err := io.Copy(io.Discard, there); !errors.Is(err, syscall.ECONNRESET) {
		t.Errorf("the other end of a stream cut short read: %v", err)
	}

	// And through the hub the place is given back.
	n := newHubNet(t)
	pool := &HubPool{}
	c := n.over(n.bound.String(), n.laptop.key, pool)
	s, err := pool.dial(ctx(t), c.Hub, c.Pin, c.Key, laneTyping)
	if err != nil {
		t.Fatal(err)
	}
	h := n.hub()
	count := func() (got int) {
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, cs := range h.conns {
			for _, hc := range cs {
				got += hc.streams
			}
		}
		return got
	}
	_, _ = s.Write([]byte{22})
	awaitHub(t, 5*time.Second, "the stream at the hub", func() bool { return count() == 1 })
	_ = s.Close()
	awaitHub(t, 5*time.Second, "the hub letting the stream go", func() bool { return count() == 0 })
}

// A kakel removed from the network is told why, and then loses its whole
// connection. It can't read the roster any more, and can ask why, as over
// TCP.
func TestHubRemovedKakelLosesItsConnection(t *testing.T) {
	n := newHubNet(t)
	pool := &HubPool{}
	desk := n.over(n.bound.String(), n.desktop.key, pool)
	ctl, err := desk.Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ctl.Close() }()
	was := link(t, pool, laneTyping).c
	start := time.Now()
	n.withoutDesktop()
	told := false
	for !told {
		e, err := ctl.Next(ctx(t))
		if err != nil {
			t.Fatalf("cut before it was told: %v", err)
		}
		told = e.Event == EventRemoved && len(e.Rosters) > 0
	}
	select {
	case <-was.Context().Done():
	case <-time.After(proofWithin + 5*time.Second):
		t.Fatal("the removed kakel kept its connection")
	}
	var ae *quic.ApplicationError
	if err := context.Cause(was.Context()); !errors.As(err, &ae) || !ae.Remote || ae.ErrorCode != hubCut {
		t.Errorf("the connection ended with %v", err)
	}
	t.Logf("told, and cut %v after the version", time.Since(start).Round(time.Millisecond))
	if _, err := desk.Rosters(ctx(t), 0); !KeyRefused(err) {
		t.Errorf("the removed kakel's next request: KeyRefused(%v) = false", err)
	}
	if proof, err := desk.Removal(ctx(t)); err != nil || len(proof) == 0 {
		t.Errorf("the removed kakel couldn't ask why: %v", err)
	}
	// The others go on.
	if _, err := n.quic(n.laptop.key).Rosters(ctx(t), 0); err != nil {
		t.Error(err)
	}
}

// Without a control socket to tell, the connection goes at once, and what
// was under way on it.
func TestHubRemovedKakelsStreamsEnd(t *testing.T) {
	n := newHubNet(t)
	far(t, n.quic(n.laptop.key), echoHub)
	pool := &HubPool{}
	desk := n.over(n.bound.String(), n.desktop.key, pool)
	c := joinHub(t, ctx(t), desk, n.laptop.dev.ID)
	stillEchoes(t, c)
	was := link(t, pool, laneTyping).c
	n.withoutDesktop()
	select {
	case <-was.Context().Done():
	case <-time.After(2 * time.Second):
		t.Fatal("the removed kakel kept its connection")
	}
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("its stream goes on: %v", err)
	}
}

// Serve answers on several listeners, each until it is closed, and Close
// ends them all.
func TestServeTakesSeveralListeners(t *testing.T) {
	n := newHubNet(t)
	s, first := n.running()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- s.Serve(ln) }()
	on := func(addr string) error {
		c := &NetworkClient{Addr: addr, Pin: s.Pin(), Key: n.laptop.key}
		defer c.Close()
		_, err := c.Rosters(ctx(t), 0)
		return err
	}
	for _, addr := range []string{first, ln.Addr().String()} {
		if err := on(addr); err != nil {
			t.Errorf("%s: %v", addr, err)
		}
	}
	laptop := n.quic(n.laptop.key)
	if _, err := laptop.Rosters(ctx(t), 0); err != nil {
		t.Errorf("QUIC: %v", err)
	}
	bound := func() int {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.bound)
	}
	if got := bound(); got != 3 {
		t.Errorf("the relay knows %d listeners", got)
	}
	// One of them closed, the others go on.
	_ = ln.Close()
	<-ended
	if got := bound(); got != 2 {
		t.Errorf("with one closed it knows %d", got)
	}
	if err := on(first); err != nil {
		t.Errorf("with another listener closed: %v", err)
	}
	_ = s.Close()
	if err := on(first); err == nil {
		t.Error("a closed relay answers")
	}
	laptop.Close()
	if _, err := laptop.Rosters(ctx(t), 0); err == nil {
		t.Error("a closed relay answers over QUIC")
	}
}

// A key turned away reads as over TCP, and a hub that is down, or another
// one, doesn't.
func TestHubKeyRefused(t *testing.T) {
	n := newHubNet(t)
	for i := range 30 {
		_, stranger, _ := ed25519.GenerateKey(rand.Reader)
		if _, err := n.quic(stranger).Rosters(ctx(t), 0); !KeyRefused(err) {
			t.Fatalf("try %d: a stranger's key: KeyRefused(%v) = false", i, err)
		}
	}
	wrong := n.quic(n.laptop.key)
	wrong.Pin = make([]byte, 32)
	if _, err := wrong.Rosters(ctx(t), 0); err == nil || KeyRefused(err) || errors.Is(err, ErrHubSilent) {
		t.Errorf("a hub with another certificate: %v", err)
	} else {
		t.Logf("another certificate: %v", err)
	}
	// Nobody there, and somebody who isn't asked rightly.
	quiet, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = quiet.Close() }()
	door := n.quic(n.laptop.key)
	door.Hub.Door = NewDoorKey()
	for what, c := range map[string]*NetworkClient{"nobody there": n.over(quiet.LocalAddr().String(), n.laptop.key, nil), "another door key": door} {
		start := time.Now()
		_, err := c.Rosters(ctx(t), 0)
		if !errors.Is(err, ErrHubSilent) || KeyRefused(err) {
			t.Errorf("%s: %v", what, err)
		}
		if took := time.Since(start); took > hubShake+3*time.Second {
			t.Errorf("%s: it took %v to say so", what, took)
		}
	}
}

// A hub that crashed and started again is noticed at the next word to it,
// with nothing else going on.
func TestHubCrashIsNoticedByItsReset(t *testing.T) {
	n := newHubNet(t)
	way := newUDPWay(t, n.bound)
	pool := &HubPool{}
	laptop := n.over(way.name, n.laptop.key, pool)
	ctl, err := laptop.Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ctl.Close() }()
	l := link(t, pool, laneTyping)
	// It goes without a word.
	way.quiet(true)
	port := int(n.bound.Port())
	n.restart()
	n.withWireGuard(port)
	// The old hub said goodbye as it closed. A crashed one wouldn't have, so
	// that isn't to get through once the router does its work again.
	way.drained()
	way.quiet(false)
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	// The beat, which comes every hubBeat.
	go hubBeats(l.c, 50*time.Millisecond, nil)
	select {
	case <-l.c.Context().Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the kakel still waits for the hub that crashed")
	}
	err = context.Cause(l.c.Context())
	var reset *quic.StatelessResetError
	if !errors.As(err, &reset) {
		t.Errorf("the connection ended with %v, not with the hub's reset", err)
	}
	if err := hubErr("read", err); !errors.Is(err, ErrHubLost) || errors.Is(err, net.ErrClosed) {
		t.Errorf("that is told as %v", err)
	}
	t.Logf("noticed %v after the hub was back", time.Since(start).Round(time.Millisecond))
	if _, err := laptop.Rosters(ctx(t), 0); err != nil {
		t.Errorf("the next request: %v", err)
	}
}

// A hub that stops says goodbye, so nobody waits.
func TestHubSaysGoodbye(t *testing.T) {
	n := newHubNet(t)
	ctl, err := n.quic(n.laptop.key).Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ctl.Close() }()
	s, _ := n.running()
	start := time.Now()
	_ = s.Close()
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("Close took %v", took)
	}
	for {
		if _, err := ctl.Next(ctx(t)); err != nil {
			break
		}
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the kakel heard of it after %v", took)
	}
}

// A kakel that gets its connection just as the hub stops hears that too. It
// would wait hubIdle otherwise, before it tried again.
func TestHubSaysGoodbyeToOneJustLetIn(t *testing.T) {
	let, left := 0, 0
	for round := range 40 {
		n := newHubNet(t)
		s, _ := n.running()
		in, cancel := context.WithCancel(ctx(t))
		var all sync.WaitGroup
		links := make([]*hubLink, 8)
		for i := range links {
			pool := &HubPool{}
			c := n.over(n.bound.String(), n.laptop.key, pool)
			all.Go(func() {
				go func() { _, _ = c.Rosters(in, 0) }()
				for in.Err() == nil {
					if ls := pool.all(); len(ls) > 0 {
						select {
						case <-ls[0].ready:
							links[i] = ls[0]
						case <-in.Done():
						}
						return
					}
					time.Sleep(50 * time.Microsecond)
				}
			})
		}
		// Somewhere in the handshakes, another place each round.
		time.Sleep(time.Duration(round) * 250 * time.Microsecond)
		_ = s.Close()
		// Those let in know it by now, and nobody answers the others.
		time.AfterFunc(50*time.Millisecond, cancel)
		all.Wait()
		end := time.Now().Add(2 * time.Second)
		for _, l := range links {
			if l == nil || l.err != nil {
				continue
			}
			let++
			for l.c.Context().Err() == nil && time.Now().Before(end) {
				time.Sleep(time.Millisecond)
			}
			if l.c.Context().Err() == nil {
				left++
			}
		}
	}
	t.Logf("%d connections were made as the hub stopped", let)
	if left > 0 {
		t.Errorf("%d of them still wait for the hub 2 seconds after it stopped", left)
	}
}

// Closing hangs on nobody: not on a kakel that is gone, a stream that
// stands still or a handshake half done.
func TestHubCloseDoesNotHang(t *testing.T) {
	n := newHubNet(t)
	way := newUDPWay(t, n.bound)
	far(t, n.over(way.name, n.desktop.key, nil), func(net.Conn) {})
	pool := &HubPool{}
	laptop := n.over(way.name, n.laptop.key, pool)
	c := joinHub(t, ForCopies(ctx(t)), laptop, n.desktop.dev.ID)
	wrote := make(chan struct{})
	go func() {
		defer close(wrote)
		_, _ = c.Write(make([]byte, 64<<20))
	}()
	time.Sleep(200 * time.Millisecond)
	way.quiet(true)
	half := make(chan struct{})
	go func() {
		defer close(half)
		_, _ = n.over(way.name, n.server.key, nil).Rosters(ctx(t), 0)
	}()
	time.Sleep(50 * time.Millisecond)
	for what, end := range map[string]func(){
		"the hub":  func() { s, _ := n.running(); _ = s.Close() },
		"the pool": pool.Close,
	} {
		done := make(chan struct{})
		go func() { end(); close(done) }()
		select {
		case <-done:
		case <-time.After(hubCloseWithin + 5*time.Second):
			t.Fatalf("closing %s hangs", what)
		}
	}
	select {
	case <-wrote:
	case <-time.After(5 * time.Second):
		t.Fatal("a Write waits on a closed pool")
	}
	<-half
}

// A socket that fails is opened anew under the connection, which goes on:
// the kakel's, after a move to another network too, and its streams stay.
func TestHubKakelGetsANewSocket(t *testing.T) {
	n := newHubNet(t)
	far(t, n.quic(n.desktop.key), echoHub)
	way := newUDPWay(t, n.bound)
	pool := &HubPool{}
	laptop := n.over(way.name, n.laptop.key, pool)
	c := joinHub(t, ctx(t), laptop, n.desktop.dev.ID)
	stillEchoes(t, c)
	l := link(t, pool, laneTyping)
	port := func() string { return l.sock.LocalAddr().String() }

	was := port()
	pool.Moved()
	if port() == was {
		t.Error("Moved kept the socket")
	}
	stillEchoes(t, c)

	// The system takes the socket away.
	was = port()
	time.Sleep(reopenEvery)
	_ = l.sock.now().Close()
	stillEchoes(t, c)
	if port() == was {
		t.Error("the dead socket is still in use")
	}

	// The router gives another port, as after it forgot this kakel.
	way.newPorts()
	stillEchoes(t, c)
	if l.c.Context().Err() != nil || n.connsOf(n.laptop.key) != 1 {
		t.Error("the kakel made another connection")
	}
}

// failing is WireGuard's bind with a socket that breaks: while bad is set,
// receiving gives an error each time.
type failing struct {
	conn.Bind
	bad   atomic.Bool
	opens atomic.Int32
}

func (f *failing) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	fns, got, err := f.Bind.Open(port)
	f.opens.Add(1)
	for i, fn := range fns {
		fns[i] = func(b [][]byte, s []int, e []conn.Endpoint) (int, error) {
			n, err := fn(b, s, e)
			if err == nil && f.bad.Load() {
				return 0, errors.New("the test's socket broke")
			}
			return n, err
		}
	}
	return fns, got, err
}

// The hub's socket too is opened anew after errors that go on, with the
// connections and the phones kept; one that passes costs nothing.
func TestHubSocketIsOpenedAnew(t *testing.T) {
	var f *failing
	wrapBind = func(b conn.Bind) conn.Bind {
		f = &failing{Bind: b}
		return f
	}
	t.Cleanup(func() { wrapBind = nil })
	n := newHubNet(t)
	pixel := newTestPhone(t, "10.98.98.2")
	n.push(func(r *network.Roster) {
		n.ownWG(n.key[:])(r)
		r.Phones = []network.Phone{pixel.entry()}
	})
	ph := n.up(pixel)
	if err := ph.AwaitHandshake(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	phone := echoes(t, ph)
	far(t, n.quic(n.desktop.key), echoHub)
	c := joinHub(t, ctx(t), n.quic(n.laptop.key), n.desktop.dev.ID)
	stillEchoes(t, c)
	opens := f.opens.Load()

	f.bad.Store(true)
	// Each datagram that comes is an error now.
	go func() { _, _ = io.WriteString(c, "") }()
	s, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(n.bound))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for end := time.Now().Add(10 * time.Second); f.opens.Load() == opens; {
		_, _ = s.Write([]byte("x"))
		time.Sleep(2 * time.Millisecond)
		if time.Now().After(end) {
			t.Fatal("the hub keeps a socket that only fails")
		}
	}
	f.bad.Store(false)
	n.logs.await(t, 5*time.Second, "receiving failed", "the test's socket broke")
	n.logs.await(t, 5*time.Second, "open again")
	stillEchoes(t, c)
	stillEchoes(t, phone)
}

// The table of addresses forgets those gone quiet, and is no longer than
// it may be. An address there is no room for has a way back all the same.
func TestHubForgetsQuietAddresses(t *testing.T) {
	ps := hubPeers{by: map[string]*hubPeer{}, most: 3}
	bind := &hostBind{}
	ep := func(port int) conn.Endpoint {
		e, err := bind.ParseEndpoint(fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	now := time.Now()
	for port := 1; port <= 3; port++ {
		if ps.at(ep(port), now) == nil {
			t.Fatalf("address %d has no place", port)
		}
	}
	if p := ps.at(ep(4), now); p == nil || p.addr.Port != 4 || (*p.ep.Load()).DstToString() != "127.0.0.1:4" {
		t.Errorf("one address more is %v", p)
	}
	if got := ps.count(); got != 3 {
		t.Errorf("the table grew to %d", got)
	}
	kept := ps.at(ep(1), now.Add(peerQuiet-time.Second))
	if ps.at(ep(4), now.Add(peerQuiet+time.Second)) == nil || ps.count() != 2 {
		t.Errorf("after the others went quiet there are %d", ps.count())
	}
	if ps.at(ep(1), now.Add(peerQuiet+time.Second)) != kept {
		t.Error("one still heard from was forgotten")
	}
}

// No datagram is longer than 1208 bytes, which with the headers of UDP and
// IPv6 is under 1280.
func TestHubDatagramsFitEveryNetwork(t *testing.T) {
	n := newHubNet(t)
	far(t, n.quic(n.desktop.key), echoHub)
	way := newUDPWay(t, n.bound)
	c := joinHub(t, ctx(t), n.over(way.name, n.laptop.key, nil), n.desktop.dev.ID)
	go func() { _, _ = c.Write(make([]byte, 2<<20)) }()
	if _, err := io.ReadFull(c, make([]byte, 2<<20)); err != nil {
		t.Fatal(err)
	}
	way.set(func() {
		if way.longest > hubPacket+hubTag || way.longest < hubPacket {
			t.Errorf("the longest of %d datagrams is %d bytes", way.count, way.longest)
		}
	})
}

// One key has at most 8 connections: the oldest with nothing on it gives
// way, and with none such the new one is told why.
func TestHubConnectionsPerKey(t *testing.T) {
	n := newHubNet(t)
	var held []net.Conn
	dial := func() (net.Conn, error) {
		pool := &HubPool{}
		c := n.over(n.bound.String(), n.laptop.key, pool)
		return pool.dial(ctx(t), c.Hub, c.Pin, c.Key, laneTyping)
	}
	for i := range mostHubConnsPer {
		s, err := dial()
		if err != nil {
			t.Fatal(err)
		}
		_, _ = s.Write([]byte{22})
		held = append(held, s)
		awaitHub(t, 5*time.Second, "its stream at the hub", func() bool {
			h := n.hub()
			h.mu.Lock()
			defer h.mu.Unlock()
			cs := h.conns[string(n.laptop.key.Public().(ed25519.PublicKey))]
			return len(cs) == i+1 && cs[i].streams == 1
		})
	}
	// QUIC's handshake ends before the hub says no.
	s, err := dial()
	if err == nil {
		_ = s.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, err = s.Read(make([]byte, 1))
	}
	if err == nil || !strings.Contains(err.Error(), "8 connections") {
		t.Errorf("a ninth connection: %v", err)
	}
	n.logs.await(t, time.Second, "turned away", "8 connections")
	// Another kakel isn't held up.
	if _, err := n.quic(n.desktop.key).Rosters(ctx(t), 0); err != nil {
		t.Error(err)
	}
	// With one of them idle, and not new, there is room.
	_ = held[2].Close()
	h := n.hub()
	awaitHub(t, 5*time.Second, "an idle one", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, hc := range h.conns[string(n.laptop.key.Public().(ed25519.PublicKey))] {
			if hc.streams == 0 {
				hc.since = hc.since.Add(-time.Minute)
				return true
			}
		}
		return false
	})
	if _, err := n.quic(n.laptop.key).Rosters(ctx(t), 0); err != nil {
		t.Errorf("with one idle: %v", err)
	}
	if got := n.connsOf(n.laptop.key); got != mostHubConnsPer {
		t.Errorf("the kakel has %d connections", got)
	}
}

// With 256 connections one more caller gets no answer, and those in go on.
func TestHubFullIsSilent(t *testing.T) {
	n := newHubNet(t)
	in := n.quic(n.laptop.key)
	if _, err := in.Rosters(ctx(t), 0); err != nil {
		t.Fatal(err)
	}
	h := n.hub()
	fill := func(by int) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.total += by
	}
	fill(mostHubConns - 1)
	way := newUDPWay(t, n.bound)
	answered := false
	way.set(func() { way.fromHub = func([]byte) bool { answered = true; return true } })
	if _, err := n.over(way.name, n.desktop.key, nil).Rosters(ctx(t), 0); !errors.Is(err, ErrHubSilent) {
		t.Errorf("one more: %v", err)
	}
	way.set(func() {
		if answered {
			t.Error("a full hub answered")
		}
	})
	if _, err := in.Rosters(ctx(t), 0); err != nil {
		t.Errorf("one already in: %v", err)
	}
	fill(1 - mostHubConns)
	if _, err := n.over(way.name, n.desktop.key, nil).Rosters(ctx(t), 0); err != nil {
		t.Errorf("with room again: %v", err)
	}
}

// Past 32 handshakes not finished, or 4 of one address, the hub has a
// caller show its address first (QUIC's Retry), and still lets it in: who
// only writes another's address takes no place of theirs. Those given up on
// are counted no more.
func TestHubChecksAddressesWhenCrowded(t *testing.T) {
	// Each caller but those through home is at an address of its own.
	var home atomic.Pointer[udpWay]
	n := newPlacedNet(t, func(port uint16) netip.Addr {
		at := netip.AddrFrom4([4]byte{10, 1, byte(port >> 8), byte(port)})
		if w := home.Load(); w != nil {
			w.set(func() {
				for _, c := range w.outs {
					if c.LocalAddr().(*net.UDPAddr).Port == int(port) {
						at = netip.MustParseAddr("203.0.113.7")
					}
				}
			})
		}
		return at
	})
	h := n.hub()
	shaking := func() int {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.shaking.shown + h.shaking.others
	}
	var wg sync.WaitGroup
	// stop lets the kakels started last give up.
	stop := func() {}
	// start has count kakels call through way, which hear no answer. They
	// keep calling until gone, not for a time: on a slow machine they
	// would give up before the hub was looked at, crowded.
	start := func(way *udpWay, count int) {
		way.set(func() { way.fromHub = func([]byte) bool { return false } })
		in, cancel := context.WithTimeout(context.Background(), time.Minute)
		stop = cancel
		for range count {
			wg.Go(func() {
				_, _ = n.over(way.name, n.server.key, nil).Rosters(in, 0)
			})
		}
	}
	// retries is how many times a kakel that calls through way is asked to
	// show its address.
	retries := func(way *udpWay) (int, error) {
		got := 0
		way.set(func() {
			way.fromHub = func(d []byte) bool {
				if d[hubTag]&0xf0 == 0xf0 {
					got++
				}
				return true
			}
		})
		_, err := n.over(way.name, n.laptop.key, nil).Rosters(ctx(t), 0)
		way.mu.Lock()
		defer way.mu.Unlock()
		return got, err
	}
	// hold keeps count places taken at the address at, until what it returns
	// is called. The callers of start give up after hubShake, many at once,
	// and for a moment the hub then has room.
	hold := func(at netip.Addr, count int) func() {
		taken := func(by int) {
			h.mu.Lock()
			defer h.mu.Unlock()
			p := h.places[at]
			if p == nil {
				p = &unfinished{}
				h.places[at] = p
			}
			p.add(false, by)
			h.shaking.add(false, by)
			if *p == (unfinished{}) {
				delete(h.places, at)
			}
		}
		taken(count)
		return func() { taken(-count) }
	}
	gone := func() {
		t.Helper()
		stop()
		wg.Wait()
		awaitHub(t, 2*hubShake+5*time.Second, "those given up on going", func() bool { return shaking() == 0 })
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.places)+len(h.callers) != 0 {
			t.Errorf("%d places and %d callers are kept", len(h.places), len(h.callers))
		}
	}

	// Many at one address.
	one := newUDPWay(t, n.bound)
	home.Store(one)
	start(one, 4*mostShakingPer)
	awaitHub(t, 4*time.Second, "4 handshakes half done from one address", func() bool { return shaking() == mostShakingPer })
	let := hold(netip.MustParseAddr("203.0.113.7"), mostShakingPer)
	if got, err := retries(newUDPWay(t, n.bound)); err != nil || got != 0 {
		t.Errorf("from elsewhere: %d Retry packets, %v", got, err)
	}
	if got, err := retries(one); err != nil || got == 0 {
		t.Errorf("from that address: %d Retry packets, %v", got, err)
	}
	let()
	gone()

	// Many at many.
	start(newUDPWay(t, n.bound), 2*mostShaking)
	awaitHub(t, 4*time.Second, "32 handshakes half done", func() bool { return shaking() >= mostShaking })
	// Of those who haven't shown their address, that is. A caller at the one
	// address above has, once it was asked to, and its last datagram may
	// come only now: such callers have a limit of their own.
	h.mu.Lock()
	got := h.shaking.others
	h.mu.Unlock()
	if got > mostShaking {
		t.Errorf("%d handshakes are under way, past %d", got, mostShaking)
	}
	let = hold(netip.MustParseAddr("192.0.2.1"), mostShaking)
	if got, err := retries(newUDPWay(t, n.bound)); err != nil || got == 0 {
		t.Errorf("at a crowded hub: %d Retry packets, %v", got, err)
	}
	let()
	gone()
	if got, err := retries(newUDPWay(t, n.bound)); err != nil || got != 0 {
		t.Errorf("at a quiet hub: %d Retry packets, %v", got, err)
	}
}

// A home's IPv6 addresses are one place, and an IPv4 address is one
// however it is written.
func TestHubPlaces(t *testing.T) {
	at := func(s string) netip.Addr { return placeOf(netip.MustParseAddr(s)) }
	if at("2001:db8:1:2::3") != at("2001:db8:1:2:ffff::4") || at("2001:db8:1:2::3") == at("2001:db8:1:3::3") {
		t.Error("IPv6 isn't counted by its /64")
	}
	if at("fe80::1%eth0") != at("fe80::2%eth1") {
		t.Error("the network card is counted")
	}
	if at("192.0.2.1") != at("::ffff:192.0.2.1") || at("192.0.2.1") == at("192.0.2.2") {
		t.Error("IPv4 isn't counted by its address")
	}
	// All of a /48 together have their own limit.
	h := &hub{places: map[netip.Addr]*unfinished{}, sites: map[netip.Addr]int{}}
	here, _ := siteOf(at("2001:db8:1:2::3"))
	h.sites[here] = mostShownSite
	if h.mayShakeLocked(at("2001:db8:1:ffff::1")) || !h.mayShakeLocked(at("2001:db8:2:2::3")) || !h.mayShakeLocked(at("192.0.2.1")) {
		t.Error("the limit of a /48 isn't for all of it, and it alone")
	}
}

// Nobody without the door key gets a byte: not for junk, a tag that is
// wrong or covers the start only, a first datagram sent again, or one of
// the hub's own sent back. What other datagrams sent again get is in
// TestHubAnswersACaughtDatagramOnce.
func TestHubIsSilentToStrangers(t *testing.T) {
	n := newHubNet(t)
	// One of the hub's datagrams, and the first one of a kakel that never
	// reached the hub.
	var mu sync.Mutex
	var first, theirs []byte
	caught := func(d *[]byte, on bool) func([]byte) bool {
		return func(b []byte) bool {
			mu.Lock()
			defer mu.Unlock()
			if *d == nil {
				*d = b
			}
			return on
		}
	}
	way := newUDPWay(t, n.bound)
	way.set(func() { way.fromHub = caught(&theirs, true) })
	if _, err := n.over(way.name, n.laptop.key, nil).Rosters(ctx(t), 0); err != nil {
		t.Fatal(err)
	}
	cut := newUDPWay(t, n.bound)
	cut.set(func() { cut.toHub = caught(&first, false) })
	if _, err := n.over(cut.name, n.laptop.key, nil).Rosters(ctx(t), 0); !errors.Is(err, ErrHubSilent) {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !isFirst(first[hubTag:]) {
		t.Fatalf("the first datagram starts %x", first[:16])
	}
	// answers sends d from a socket of its own and reports whether anything
	// came back.
	answers := func(d []byte) bool {
		t.Helper()
		c, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(n.bound))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		if _, err := c.Write(d); err != nil {
			t.Fatal(err)
		}
		_ = c.SetReadDeadline(time.Now().Add(400 * time.Millisecond))
		_, err = c.Read(make([]byte, 2000))
		return err == nil
	}
	junk := func(size int) []byte {
		b := make([]byte, size)
		_, _ = rand.Read(b)
		return b
	}
	flipped := bytes.Clone(first)
	flipped[len(flipped)-1] ^= 1
	untagged := first[hubTag:]
	other, err := newHubDoor(NewDoorKey())
	if err != nil {
		t.Fatal(err)
	}
	ours, err := newHubDoor(n.door)
	if err != nil {
		t.Fatal(err)
	}
	// The tag of the trial, over 32 bytes of the datagram.
	short := bytes.Clone(first)
	ours.to.put(short, first[hubTag:hubTag+32])
	oldVersion := bytes.Clone(untagged)
	copy(oldVersion[1:5], []byte{0xba, 0xba, 0xba, 0xba})
	for what, d := range map[string][]byte{
		"a byte":                        junk(1),
		"8 bytes":                       junk(8),
		"148 bytes":                     junk(148),
		"1200 bytes":                    junk(1200),
		"1500 bytes":                    junk(1500),
		"9000 bytes":                    junk(9000),
		"one that looks like a phone's": append([]byte{1, 0, 0, 0}, junk(144)...),
		"QUIC with no tag":              untagged,
		"QUIC with another door key":    other.to.seal(make([]byte, 2000), untagged),
		"a tag over the first 32 bytes": short,
		"its last bit changed":          flipped,
		"the hub's own, sent back":      theirs,
		// With the right tag, but QUIC's own answers to strangers are off.
		"an unknown QUIC version": ours.to.seal(make([]byte, 2000), oldVersion),
	} {
		if answers(d) {
			t.Errorf("%s got an answer", what)
		}
	}
	// This one was never there, so it gets an answer, and only once.
	if !answers(first) {
		t.Error("a kakel's own first datagram got no answer")
	}
	if answers(first) {
		t.Error("a first datagram sent again got an answer")
	}
}

// A hub on every address takes kakels over IPv4 and IPv6. A name with
// several addresses finds the one that answers.
func TestHubOnEveryAddress(t *testing.T) {
	n := newOpenHubNet(t, ":0")
	far(t, n.quic(n.desktop.key), echoHub)
	port := strconv.Itoa(int(n.bound.Port()))
	hosts := []string{"127.0.0.1", "localhost"}
	if c, err := net.ListenPacket("udp6", "[::1]:0"); err == nil {
		_ = c.Close()
		hosts = append(hosts, "::1")
	}
	for _, host := range hosts {
		c := joinHub(t, ctx(t), n.over(net.JoinHostPort(host, port), n.laptop.key, nil), n.desktop.dev.ID)
		stillEchoes(t, c)
		go func() { _, _ = c.Write(make([]byte, 1<<20)) }()
		if _, err := io.ReadFull(c, make([]byte, 1<<20)); err != nil {
			t.Errorf("a copy to %s: %v", host, err)
		}
	}
	// A phone's WireGuard shares that socket.
	n.key, _ = n.relay.WireGuardKey()
	n.relay.wgServe = n.echo
	pixel := newTestPhone(t, "10.98.98.2")
	n.push(func(r *network.Roster) {
		n.ownWG(n.key[:])(r)
		r.Phones = []network.Phone{pixel.entry()}
	})
	echoes(t, n.up(pixel))
	// The port is taken now, for both families.
	if _, _, _, err := openBoth(n.bound.Port()); !portTaken(err) {
		t.Errorf("a second hub on the port: %v", err)
	}
}

// twoAddrs are two IPv4 addresses of this computer that reach each other,
// or why there are none. KAKEL_TEST_ADDRS names them, as
// 10.98.96.1,10.98.96.2: GitHub's Windows machines are given two for it
// (.github/workflows/tests.yml).
func twoAddrs(t *testing.T) []netip.Addr {
	t.Helper()
	var out []netip.Addr
	if named := os.Getenv("KAKEL_TEST_ADDRS"); named != "" {
		for _, a := range strings.Split(named, ",") {
			out = append(out, netip.MustParseAddr(a))
		}
		if len(out) != 2 {
			t.Fatalf("KAKEL_TEST_ADDRS=%s: not two addresses", named)
		}
		return out
	}
	if runtime.GOOS == "linux" {
		// All of 127.0.0.0/8 is this computer's.
		return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("127.0.0.2")}
	}
	all, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		if p, ok := a.(*net.IPNet); ok {
			if ip, _ := netip.AddrFromSlice(p.IP); ip.Unmap().Is4() && ip.Unmap().IsGlobalUnicast() && len(out) < 2 {
				out = append(out, ip.Unmap())
			}
		}
	}
	if len(out) < 2 {
		t.Skipf("this computer has no two IPv4 addresses, but %v: name two in KAKEL_TEST_ADDRS", out)
	}
	return out
}

// A hub on every address answers from the one it was called at: a router
// in between lets no other through. Each caller here is at one address and
// calls the other.
func TestHubAnswersFromTheAddressCalled(t *testing.T) {
	addrs := twoAddrs(t)
	n := newOpenHubNet(t, ":0")
	// A socket that lets the system choose answers one of them at least from
	// another address, or the test would show nothing.
	shows := false
	plain, err := net.ListenUDP("udp4", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = plain.Close() }()
	for i, called := range addrs {
		// A kakel's first datagram, that didn't reach the hub.
		var first atomic.Pointer[[]byte]
		cut := newUDPWay(t, n.bound)
		cut.set(func() { cut.toHub = func(d []byte) bool { first.CompareAndSwap(nil, &d); return false } })
		in, cancel := context.WithTimeout(ctx(t), time.Second)
		_, _ = n.over(cut.name, n.laptop.key, nil).Rosters(in, 0)
		cancel()
		if first.Load() == nil {
			t.Fatal("the kakel sent nothing")
		}
		at := netip.AddrPortFrom(called, n.bound.Port())
		c, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(addrs[1-i], 0)))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		if _, err := plain.WriteToUDPAddrPort([]byte("x"), c.LocalAddr().(*net.UDPAddr).AddrPort()); err != nil {
			t.Fatal(err)
		}
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, from, err := c.ReadFromUDPAddrPort(make([]byte, 10)); err != nil {
			t.Fatal(err)
		} else if from.Addr().Unmap() != called {
			shows = true
		}
		if _, err := c.WriteToUDPAddrPort(*first.Load(), at); err != nil {
			t.Fatalf("calling %v from %v: %v", called, addrs[1-i], err)
		}
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, from, err := c.ReadFromUDPAddrPort(make([]byte, 2000))
		t.Logf("%v called %v: the answer came from %v, %v", addrs[1-i], called, from, err)
		if err != nil || netip.AddrPortFrom(from.Addr().Unmap(), from.Port()) != at {
			t.Errorf("called at %v, it answered from %v: %v", at, from, err)
			ownAddrSteps(t, addrs)
		}
	}
	if !shows {
		t.Errorf("the system itself answers from the address called at %v: they show nothing", addrs)
	}
}

// When the system refuses to send from the address called, which this
// computer may have no more, it picks one itself, and the answer arrives.
func TestHubSendsWithoutARefusedAddress(t *testing.T) {
	b := &everyBind{}
	_, _, err := b.Open(0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	for _, c := range []struct{ at, gone string }{{"127.0.0.1", "192.0.2.1"}, {"::1", "2001:db8::1"}} {
		to, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(netip.AddrPortFrom(netip.MustParseAddr(c.at), 0)))
		if err != nil {
			t.Logf("%s: %v", c.at, err)
			continue
		}
		defer func() { _ = to.Close() }()
		at := to.LocalAddr().(*net.UDPAddr).AddrPort()
		ep := &everyEndpoint{to: netip.AddrPortFrom(at.Addr().Unmap(), at.Port()), from: netip.MustParseAddr(c.gone)}
		sock := b.v6
		if ep.to.Addr().Is4() {
			sock = b.v4
		}
		if _, _, err := sock.WriteMsgUDPAddrPort([]byte("x"), fromOwnAddr(ep.from, 0), ep.to); err == nil {
			t.Errorf("%s: the system sent from %s, which this computer hasn't", c.at, c.gone)
			_, _ = to.Read(make([]byte, 10))
		}
		if err := b.Send([][]byte{[]byte("one"), []byte("two")}, ep); err != nil {
			t.Errorf("%s: %v", c.at, err)
		}
		for _, want := range []string{"one", "two"} {
			got := make([]byte, 10)
			_ = to.SetReadDeadline(time.Now().Add(5 * time.Second))
			if n, err := to.Read(got); err != nil || string(got[:n]) != want {
				t.Errorf("%s: %q arrived, not %q: %v", c.at, got[:n], want, err)
			}
		}
	}
}

// ownAddrSteps logs where answering from the address called goes wrong:
// asking the system for it, reading it, or sending from it. The bind goes
// on without it at each of them, and says nothing.
func ownAddrSteps(t *testing.T, addrs []netip.Addr) {
	t.Helper()
	v4, v6, port, err := openBoth(0)
	if err != nil {
		t.Log(err)
		return
	}
	defer func() { _ = v4.Close() }()
	if v6 != nil {
		defer func() { _ = v6.Close() }()
	}
	t.Logf("asking for the address: %v", askOwnAddr(v4, true))
	for i, host := range addrs {
		c, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(addrs[1-i], 0)))
		if err != nil {
			t.Log(err)
			return
		}
		defer func() { _ = c.Close() }()
		_, err = c.WriteToUDPAddrPort([]byte("x"), netip.AddrPortFrom(host, port))
		t.Logf("%s: calling: %v", host, err)
		b, oob := make([]byte, 100), make([]byte, mostControl)
		_ = v4.SetReadDeadline(time.Now().Add(time.Second))
		_, n, flags, from, err := v4.ReadMsgUDPAddrPort(b, oob)
		own, card := ownAddr(oob[:n], true)
		t.Logf("%s: the system said %x, flags %x, %v: called at %v on card %d", host, oob[:n], flags, err, own, card)
		if !own.IsValid() {
			continue
		}
		_, _, err = v4.WriteMsgUDPAddrPort(b[:1], fromOwnAddr(own, card), from)
		_ = c.SetReadDeadline(time.Now().Add(time.Second))
		_, at, rerr := c.ReadFromUDPAddrPort(b)
		t.Logf("%s: sending from it: %v; the answer came from %v, %v", host, err, at, rerr)
	}
}

// The hub remembers as many first datagrams as it says, and no more.
func TestHubFirsts(t *testing.T) {
	f := newFirsts(3)
	tag := func(b byte) [hubTag]byte { return [hubTag]byte{b} }
	for b := range byte(3) {
		if f.again(tag(b)) {
			t.Errorf("%d is new", b)
		}
	}
	if !f.again(tag(0)) {
		t.Error("the first is forgotten with room left")
	}
	f.again(tag(3))
	if len(f.seen) != 3 || !f.again(tag(3)) || !f.again(tag(1)) || f.again(tag(0)) {
		t.Errorf("it holds %v", f.seen)
	}
}

// While the hub's certificate is replaced both are answered over QUIC, for
// those who have the roster before and after.
func TestHubAnswersOnBothCertificates(t *testing.T) {
	n := newHubNet(t)
	old := n.relay.Pin()
	way := newUDPWay(t, n.bound)
	seen := [][]byte{}
	way.set(func() { way.toHub = func(d []byte) bool { seen = append(seen, d); return true } })
	on := func(pin []byte) error {
		c := n.over(way.name, n.desktop.key, nil)
		c.Pin = pin
		_, err := c.Rosters(ctx(t), 0)
		return err
	}
	pin, err := n.quic(n.laptop.key).NewCert(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	for what, p := range map[string][]byte{"old": old, "new": pin} {
		if err := on(p); err != nil {
			t.Errorf("before the roster pins the new one, the %s: %v", what, err)
		}
	}
	n.push(func(r *network.Roster) { r.Relays[0].Pin = pin })
	for what, p := range map[string][]byte{"old": old, "new": pin} {
		if err := on(p); err != nil {
			t.Errorf("after the roster pins the new one, the %s: %v", what, err)
		}
	}
	way.set(func() {
		for _, d := range seen {
			if bytes.Contains(d, []byte(NetworkServerName(old))) || bytes.Contains(d, []byte(NetworkServerName(pin))) {
				t.Error("a datagram names the hub")
			}
		}
	})
	// The name asks for one certificate, and only who has both keys can
	// make or read it.
	a, _ := newHubDoor(n.door)
	b, _ := newHubDoor(NewDoorKey())
	name := a.askFor(pin)
	if !a.asksFor(name, pin) || a.asksFor(name, old) || b.asksFor(name, pin) || a.asksFor("", pin) || a.asksFor(name[1:]+"x", pin) {
		t.Error("the name asks for another certificate than it should")
	}
	if a.askFor(pin) == name {
		t.Error("the name is the same each time")
	}
}

// The door key is made once and kept; a file that holds none is said, and
// not written over.
func TestDoorKeyFileKept(t *testing.T) {
	dir := t.TempDir()
	a, err := keptDoorKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := keptDoorKey(dir)
	if err != nil || !bytes.Equal(a, b) || len(a) != DoorKeyBytes {
		t.Fatalf("the door key changed: %v", err)
	}
	path := filepath.Join(dir, DoorKeyFile)
	if fi, _ := os.Stat(path); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("it is %v", fi.Mode().Perm())
	}
	if err := os.WriteFile(path, []byte("no key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := keptDoorKey(dir); err == nil || !strings.Contains(err.Error(), DoorKeyFile) {
		t.Errorf("a broken file: %v", err)
	}
	if left, _ := os.ReadFile(path); string(left) != "no key\n" {
		t.Error("the broken file was written over")
	}
}

// kakel -relay -network-quic serves QUIC with the door key it prints and
// keeps, and says both. Claimed, it prints the key no more at a start,
// only where it is kept, so it doesn't land in the journal each time.
func TestRelayCommandServesQUIC(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the relay's WireGuard must run as a normal user: run the tests as one")
	}
	dir := t.TempDir()
	run, stop := context.WithCancel(t.Context())
	defer stop()
	out := &wgLog{}
	done := make(chan error, 1)
	go func() {
		done <- Main(run, []string{"-relay", "-network-listen", "127.0.0.1:0", "-wireguard-listen", "127.0.0.1:0", "-network-quic", "-dir", dir}, dir, writerFunc(func(b []byte) {
			out.logf("%s", b)
		}))
	}()
	claim := regexp.MustCompile(`(?m)^ +([a-z2-7]{4}(?:-[a-z2-7]{1,4})+)$`)
	awaitHub(t, 10*time.Second, "its claim token", func() bool { return claim.MatchString(out.String()) })
	door, err := keptDoorKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	var at string
	for _, line := range strings.Split(out.String(), "\n") {
		if _, rest, ok := strings.Cut(line, "QUIC for your computers on UDP "); ok {
			at, _, _ = strings.Cut(rest, ",")
			if !strings.Contains(line, base64.StdEncoding.EncodeToString(door)) {
				t.Errorf("it prints another door key: %s", line)
			}
		}
	}
	// The kakel making the network claims it over QUIC.
	said := out.String()
	pin, err := ParseFingerprint(regexp.MustCompile(`SHA256:\S+`).FindString(said))
	if err != nil {
		t.Fatal(err)
	}
	token := claim.FindStringSubmatch(said)
	m := newNetMember(t, network.RoleAdmin)
	roster, err := probeRoster(m.key)
	if err != nil {
		t.Fatal(err)
	}
	c := &NetworkClient{Addr: "relay.invalid:1", Pin: pin, Key: m.key, Hub: &HubWay{Addr: at, Door: door}}
	defer c.Close()
	if _, err := c.PushRosters(ctx(t), RosterPush{Rosters: []network.SignedRoster{roster}, Claim: token[1]}); err != nil {
		t.Errorf("claiming it at %s: %v", at, err)
	}
	stop()
	if err := <-done; err != nil {
		t.Error(err)
	}

	again, stopAgain := context.WithCancel(t.Context())
	defer stopAgain()
	out2 := &wgLog{}
	go func() {
		done <- Main(again, []string{"-relay", "-network-listen", "127.0.0.1:0", "-wireguard-listen", "127.0.0.1:0", "-network-quic", "-dir", dir}, dir, writerFunc(func(b []byte) {
			out2.logf("%s", b)
		}))
	}()
	awaitHub(t, 10*time.Second, "its QUIC line", func() bool { return strings.Contains(out2.String(), "QUIC for your computers") })
	kept, err := keptDoorKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	said = out2.String()
	for _, k := range [][]byte{door, kept} {
		if strings.Contains(said, base64.StdEncoding.EncodeToString(k)) {
			t.Errorf("claimed, it prints its door key at a start:\n%s", said)
		}
	}
	if !strings.Contains(said, DoorKeyFile) {
		t.Errorf("claimed, it doesn't say where its door key is:\n%s", said)
	}
	stopAgain()
	if err := <-done; err != nil {
		t.Error(err)
	}
}

type writerFunc func([]byte)

func (f writerFunc) Write(b []byte) (int, error) { f(b); return len(b), nil }

// A hub given more public names than the roster takes still answers an
// admin kakel's ask for its WireGuard key, with the first ones. Phone
// setup and "Let kakels in over UDP" both ask it. (Its LAN addresses
// are capped where they are made: TestTheRelaySaysItsLikeliestLANAddressesFirst.)
func TestHubDoorWithManyNames(t *testing.T) {
	n := newHubNet(t)
	var hosts []string
	for i := range 12 {
		hosts = append(hosts, "h"+strconv.Itoa(i)+".example.net")
	}
	n.relay.SetHubHosts(hosts)
	info, err := n.client(n.laptop.key).WireGuard(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(info.Hosts, hosts[:network.MostHubHosts]) {
		t.Errorf("the hub said %v", info.Hosts)
	}
}
