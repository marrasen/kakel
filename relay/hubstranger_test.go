//go:build !js

package relay

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"golang.zx2c4.com/wireguard/conn"

	"github.com/marrasen/kakel/network"
)

// The tests of what somebody can do to a hub with datagrams caught on the
// way, with the door key alone, or with a key let in no more.

// placedBind is WireGuard's bind in a world with more computers than this
// one: at says which address a datagram comes from, as the hub sees it. It
// leaves the address as it is where at gives none.
type placedBind struct {
	conn.Bind
	at func(port uint16) netip.Addr
}

// placed is an endpoint with such an address.
type placed struct {
	conn.Endpoint
	as netip.AddrPort
}

func (p *placed) DstToString() string { return p.as.String() }
func (p *placed) DstIP() netip.Addr   { return p.as.Addr() }
func (p *placed) DstToBytes() []byte  { b, _ := p.as.MarshalBinary(); return b }
func (p *placedBind) real(e conn.Endpoint) conn.Endpoint {
	if e, ok := e.(*placed); ok {
		return e.Endpoint
	}
	return e
}

func (p *placedBind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	fns, got, err := p.Bind.Open(port)
	for i, f := range fns {
		fns[i] = func(b [][]byte, s []int, eps []conn.Endpoint) (int, error) {
			n, err := f(b, s, eps)
			for i := range n {
				from, perr := netip.ParseAddrPort(eps[i].DstToString())
				if perr != nil {
					continue
				}
				if a := p.at(from.Port()); a.IsValid() {
					eps[i] = &placed{eps[i], netip.AddrPortFrom(a, from.Port())}
				}
			}
			return n, err
		}
	}
	return fns, got, err
}

func (p *placedBind) Send(b [][]byte, e conn.Endpoint) error { return p.Bind.Send(b, p.real(e)) }

// newPlacedNet is newHubNet whose callers come from where at says.
func newPlacedNet(t *testing.T, at func(port uint16) netip.Addr) *wgNet {
	t.Helper()
	wrapBind = func(b conn.Bind) conn.Bind { return &placedBind{b, at} }
	defer func() { wrapBind = nil }()
	return newHubNet(t)
}

// caught keeps the datagrams to the hub that way sees and that keep takes.
func caught(way *udpWay, keep func(q []byte) bool) func() [][]byte {
	var got [][]byte
	way.set(func() {
		way.toHub = func(d []byte) bool {
			if len(d) > hubTag && keep(d[hubTag:]) {
				got = append(got, d)
			}
			return true
		}
	})
	return func() (out [][]byte) {
		way.set(func() { out = slices.Clone(got) })
		return out
	}
}

// ordinary reports whether the QUIC packet q is one of a connection made.
func ordinary(q []byte) bool { return q[0]&0x80 == 0 }

// replay sends ds to the hub from a socket of its own, and is how many
// answers come within a moment.
func (n *wgNet) replay(ds ...[]byte) (answers int) {
	n.t.Helper()
	c, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(n.bound))
	if err != nil {
		n.t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	for _, d := range ds {
		if _, err := c.Write(d); err != nil {
			n.t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
	b := make([]byte, 2000)
	for {
		_ = c.SetReadDeadline(time.Now().Add(400 * time.Millisecond))
		if _, err := c.Read(b); err != nil {
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				n.t.Fatal(err)
			}
			return answers
		}
		answers++
	}
}

// One datagram caught and sent again from more addresses than the hub
// keeps locks nobody out: not a new kakel, and not one whose router gives
// it a new port.
func TestHubReplaysFromManyAddressesLockNobodyOut(t *testing.T) {
	n := newHubNet(t)
	far(t, n.quic(n.desktop.key), echoHub)
	way := newUDPWay(t, n.bound)
	seen := caught(way, ordinary)
	c := joinHub(t, ctx(t), n.over(way.name, n.laptop.key, nil), n.desktop.dev.ID)
	stillEchoes(t, c)
	ds := seen()
	if len(ds) == 0 {
		t.Fatal("no ordinary datagram was caught")
	}
	h := n.hub()
	for i := range mostPeers + 100 {
		ep, err := h.bind.ParseEndpoint(fmt.Sprintf("192.0.2.%d:%d", 1+i%200, 1024+i))
		if err != nil {
			t.Fatal(err)
		}
		h.bind.take(ds[0], ep)
	}
	if got := h.bind.peers.count(); got > mostPeers {
		t.Errorf("the hub keeps %d addresses", got)
	}
	if _, err := n.quic(n.server.key).Rosters(ctx(t), 0); err != nil {
		t.Errorf("a new kakel: %v", err)
	}
	way.newPorts()
	stillEchoes(t, c)
	if got := n.connsOf(n.laptop.key); got != 1 {
		t.Errorf("the kakel with a new port has %d connections", got)
	}
}

// shaker holds handshakes open from one socket, with the door key alone.
type shaker struct {
	sock *hubSocket
	tr   *quic.Transport
	cfg  *tls.Config
	let  func()
	wg   sync.WaitGroup
}

func (n *wgNet) shaker() *shaker {
	n.t.Helper()
	door, err := newHubDoor(n.door)
	if err != nil {
		n.t.Fatal(err)
	}
	sock, err := newHubSocket(net.UDPAddrFromAddrPort(n.bound), door)
	if err != nil {
		n.t.Fatal(err)
	}
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	cfg, err := clientTLS(make([]byte, 32), key)
	if err != nil {
		n.t.Fatal(err)
	}
	stop := make(chan struct{})
	cfg.ServerName, cfg.NextProtos = "", []string{hubProto}
	// It never says whether the hub's certificate is right.
	cfg.VerifyConnection = func(tls.ConnectionState) error { <-stop; return errors.New("done") }
	s := &shaker{sock: sock, tr: &quic.Transport{Conn: sock, ConnectionIDLength: 8}, cfg: cfg, let: sync.OnceFunc(func() { close(stop) })}
	n.t.Cleanup(func() {
		s.let()
		s.wg.Wait()
		_ = s.tr.Close()
		_ = s.sock.Close()
	})
	return s
}

// port is where s calls from.
func (s *shaker) port() uint16 { return uint16(s.sock.LocalAddr().(*net.UDPAddr).Port) }

// start starts count handshakes that don't end.
func (s *shaker) start(t *testing.T, count int) {
	for range count {
		s.wg.Go(func() {
			if c, err := s.tr.Dial(ctx(t), s.sock.to, s.cfg, hubConfig(hubTypingMost)); err == nil {
				_ = c.CloseWithError(0, "")
			}
		})
	}
}

func (h *hub) unfinished() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.shaking.shown + h.shaking.others
}

// One address with the door key alone holds few handshakes open, also once
// it was let in, and keeps no kakel elsewhere out.
func TestHubUnfinishedHandshakesOfOneAddress(t *testing.T) {
	var bad atomic.Uint32
	n := newPlacedNet(t, func(port uint16) netip.Addr {
		if uint32(port) == bad.Load() {
			return netip.MustParseAddr("203.0.113.7")
		}
		return netip.Addr{}
	})
	s := n.shaker()
	bad.Store(uint32(s.port()))
	s.start(t, 600)
	most := 0
	h := n.hub()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		most = max(most, h.unfinished())
	}
	t.Logf("at most %d unfinished handshakes from one address", most)
	if most > 16 || most == 0 {
		t.Errorf("one address held %d handshakes open", most)
	}
	// The last places are for connections made, not for handshakes.
	h.mu.Lock()
	h.total += mostHubConns - 4
	h.mu.Unlock()
	for i := range 4 {
		start := time.Now()
		if _, err := n.quic(n.laptop.key).Rosters(ctx(t), 0); err != nil {
			t.Errorf("try %d: a kakel elsewhere: %v", i, err)
		} else if took := time.Since(start); took > 3*time.Second {
			t.Errorf("try %d: a kakel elsewhere took %v", i, took)
		}
	}
}

// Many kakels behind one router start at once, and all get in.
func TestHubManyKakelsOfOneRouterAtOnce(t *testing.T) {
	n := newHubNet(t)
	var wg sync.WaitGroup
	start := time.Now()
	for _, key := range []ed25519.PrivateKey{n.laptop.key, n.desktop.key, n.server.key} {
		for range mostHubConnsPer {
			c := n.quic(key)
			wg.Go(func() {
				_, err := c.Rosters(ctx(t), 0)
				// The hub answers two pulls of one key at once. A third was let in,
				// and is told to ask again.
				for err != nil && strings.Contains(err.Error(), "try again in a moment") {
					time.Sleep(50 * time.Millisecond)
					_, err = c.Rosters(ctx(t), 0)
				}
				if err != nil {
					t.Errorf("one of 24: %v", err)
				}
			})
		}
	}
	wg.Wait()
	t.Logf("24 connections from one address were made in %v", time.Since(start).Round(time.Millisecond))
}

// An ordinary datagram caught on the way gets no answer while its
// connection lives, and one at most after it ended: whether the kakel
// ended it or the hub did.
func TestHubAnswersACaughtDatagramOnce(t *testing.T) {
	for _, c := range []struct {
		who string
		end func(*wgNet, *HubPool)
	}{
		{"the kakel", func(_ *wgNet, p *HubPool) { p.Close() }},
		{"the hub", func(n *wgNet, _ *HubPool) { n.withoutDesktop() }},
	} {
		t.Run(c.who+" ends it", func(t *testing.T) {
			n := newHubNet(t)
			far(t, n.quic(n.laptop.key), echoHub)
			way := newUDPWay(t, n.bound)
			seen := caught(way, ordinary)
			pool := &HubPool{}
			s := joinHub(t, ctx(t), n.over(way.name, n.desktop.key, pool), n.laptop.dev.ID)
			for range 5 {
				stillEchoes(t, s)
			}
			ds := seen()
			ds = ds[len(ds)-5:]
			if got := n.replay(ds...); got != 0 {
				t.Errorf("while the connection lives: %d answers to %d datagrams", got, len(ds))
			}
			stillEchoes(t, s)
			l := link(t, pool, laneTyping)
			c.end(n, pool)
			<-l.c.Context().Done()
			// Until the hub has forgotten the connection it may say again
			// that it closed it, and from then on that it knows none.
			total := 0
			for range 8 {
				total += n.replay(ds...)
				time.Sleep(200 * time.Millisecond)
			}
			t.Logf("after it ended: %d answers to %d datagrams sent 8 times", total, len(ds))
			if total > len(ds) {
				t.Errorf("after it ended: %d answers to %d datagrams", total, len(ds))
			}
			if got := n.replay(ds...); got != 0 {
				t.Errorf("long after: %d answers", got)
			}
		})
	}
}

// The hub says "I don't know this connection" few times a second, and one
// caller who asks for it takes nobody else's.
func TestHubResetsAreFew(t *testing.T) {
	var bad atomic.Uint32
	n := newPlacedNet(t, func(port uint16) netip.Addr {
		if uint32(port) == bad.Load() {
			return netip.MustParseAddr("203.0.113.7")
		}
		return netip.Addr{}
	})
	door, err := newHubDoor(n.door)
	if err != nil {
		t.Fatal(err)
	}
	lost := func() []byte {
		q := make([]byte, 100)
		_, _ = rand.Read(q)
		q[0] = q[0]&0x3f | 0x40
		return door.to.seal(make([]byte, mostDatagram), q)
	}
	c, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(n.bound))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	bad.Store(uint32(c.LocalAddr().(*net.UDPAddr).Port))
	var answers atomic.Int32
	go func() {
		for {
			if _, err := c.Read(make([]byte, 2000)); err != nil {
				return
			}
			answers.Add(1)
		}
	}()
	start, others := time.Now(), 0
	for time.Since(start) < 1500*time.Millisecond {
		for range 20 {
			_, _ = c.Write(lost())
			time.Sleep(200 * time.Microsecond)
		}
		if others == 0 && time.Since(start) > 500*time.Millisecond {
			// QUIC answers a few at a time and drops the rest, so this one
			// asks some times, as a kakel does.
			others = n.replay(lost(), lost(), lost(), lost(), lost())
		}
	}
	took := time.Since(start)
	t.Logf("%d answers in %v to one caller, %d of 5 to another", answers.Load(), took.Round(time.Millisecond), others)
	if got, most := int(answers.Load()), mostResetsPer*(2+int(took/time.Second)); got == 0 || got > most {
		t.Errorf("%d answers in %v, not between 1 and %d", got, took, most)
	}
	if others == 0 {
		t.Error("another caller got none")
	}
}

// A key let in no more has two connections at most, with few streams on it, for a
// while, and can ask on it why.
func TestHubRefusedKeyHasTwoConnectionsForAWhile(t *testing.T) {
	n := newHubNet(t)
	n.withoutDesktop()
	h := n.hub()
	h.mu.Lock()
	h.askWithin = 2 * time.Second
	h.mu.Unlock()
	var pools []*HubPool
	for i := range 4 {
		pool := &HubPool{}
		pools = append(pools, pool)
		desk := n.over(n.bound.String(), n.desktop.key, pool)
		if _, err := desk.Rosters(ctx(t), 0); !KeyRefused(err) {
			t.Fatalf("connection %d: KeyRefused(%v) = false", i, err)
		}
		if proof, err := desk.Removal(ctx(t)); err != nil || len(proof) == 0 {
			t.Errorf("connection %d couldn't ask why: %v", i, err)
		}
		awaitHub(t, time.Second, "two connections of the refused key at most", func() bool { return n.connsOf(n.desktop.key) == min(i+1, 2) })
	}
	last := link(t, pools[3], laneTyping).c
	for range 40 {
		s, err := last.OpenStream()
		if err != nil {
			t.Fatal(err)
		}
		_, _ = s.Write([]byte{22})
	}
	time.Sleep(200 * time.Millisecond)
	h.mu.Lock()
	streams := 0
	for _, hc := range h.conns[string(n.desktop.key.Public().(ed25519.PublicKey))] {
		streams += hc.streams
	}
	h.mu.Unlock()
	if streams == 0 || streams > 2*8 {
		t.Errorf("it holds %d streams", streams)
	}
	select {
	case <-last.Context().Done():
	case <-time.After(6 * time.Second):
		t.Error("the refused key kept its connection")
	}
	// And it may ask again.
	if _, err := n.over(n.bound.String(), n.desktop.key, nil).Removal(ctx(t)); err != nil {
		t.Errorf("asking again: %v", err)
	}
}

// A key that comes back into the network on a connection made while it was
// out keeps that connection, and loses it when it is removed again.
func TestHubKeyBackAndRemovedAgain(t *testing.T) {
	n := newHubNet(t)
	devices := n.cur.Devices
	without := func(r *network.Roster) {
		r.Devices = slices.DeleteFunc(slices.Clone(devices), func(d network.Device) bool { return d.ID == n.desktop.dev.ID })
	}
	n.push(without)
	h := n.hub()
	h.mu.Lock()
	h.askWithin = time.Second
	h.mu.Unlock()
	pool := &HubPool{}
	desk := n.over(n.bound.String(), n.desktop.key, pool)
	if _, err := desk.Rosters(ctx(t), 0); !KeyRefused(err) {
		t.Fatalf("KeyRefused(%v) = false", err)
	}
	c := link(t, pool, laneTyping).c
	n.push(func(r *network.Roster) { r.Devices = devices })
	time.Sleep(1500 * time.Millisecond)
	if c.Context().Err() != nil {
		t.Fatal("a key back in the network lost its connection")
	}
	if _, err := desk.Rosters(ctx(t), 0); err != nil {
		t.Errorf("back in the network: %v", err)
	}
	n.push(without)
	select {
	case <-c.Context().Done():
	case <-time.After(proofWithin + 3*time.Second):
		t.Error("removed again, it kept its connection")
	}
}

// A kakel the hub refuses, as many from its address connect at the same
// moment, waits its turn rather than fails.
func TestHubBusyKakelWaitsItsTurn(t *testing.T) {
	var full atomic.Pointer[hub]
	// Its first datagrams are let in, as those of many at once are, and
	// the handshakes are then too many.
	n := newPlacedNet(t, func(port uint16) netip.Addr {
		if h := full.Load(); h != nil {
			h.mu.Lock()
			h.callers[fmt.Sprintf("127.0.0.1:%d", port)] = 1
			h.mu.Unlock()
		}
		return netip.Addr{}
	})
	h := n.hub()
	here := netip.MustParseAddr("127.0.0.1")
	h.mu.Lock()
	h.places[here] = &unfinished{shown: mostShownPer, others: mostShakingPer}
	h.mu.Unlock()
	full.Store(h)
	in, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, _, err := dialHub(in, []string{n.bound.String()}, n.door, n.relay.Pin(), n.laptop.key, laneTyping)
	if err == nil || !strings.Contains(err.Error(), "busy") && !errors.Is(err, ErrHubSilent) {
		t.Errorf("at a hub that stays busy: %v", err)
	}
	t.Logf("at a hub that stays busy: %v", err)
	start := time.Now()
	time.AfterFunc(700*time.Millisecond, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.places[here].shown = 0
	})
	if _, err := n.quic(n.laptop.key).Rosters(ctx(t), 0); err != nil {
		t.Errorf("at a hub busy for a moment: %v", err)
	}
	if took := time.Since(start); took < 600*time.Millisecond {
		t.Errorf("it got in after %v, while the hub was busy", took)
	}
}
