//go:build !js

package relay

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"golang.zx2c4.com/wireguard/conn"
)

const (
	// hubQueue is how many datagrams may wait for QUIC to read them.
	// Further ones are dropped, as the system does with a full socket.
	hubQueue = 4096
	// mostPeers is how many addresses the hub keeps. It spares making one
	// for each datagram: one there is no room for works as well.
	mostPeers = 4096
	// peerQuiet is how long an address is quiet before it is forgotten. A
	// connection says something every hubBeat.
	peerQuiet = 2 * time.Minute
	// hubRecvErrs is how many times in a row receiving may fail before
	// the socket is opened anew.
	hubRecvErrs = 10
)

// datagrams are buffers a datagram fits in.
var datagrams = sync.Pool{New: func() any { return new([mostDatagram]byte) }}

// hubPeer is where a kakel calls the hub from, and the way back there as
// the bind gave it: it remembers which of this computer's
// addresses the kakel called. It is the net.Addr QUIC knows the kakel by.
type hubPeer struct {
	name string
	addr *net.UDPAddr
	ep   atomic.Pointer[conn.Endpoint]
	// last is when it was last heard, in Unix seconds.
	last atomic.Int64
	// old says it last knocked with the door key the hub let go of a
	// moment ago (hubBind.was): it is answered with that one.
	old atomic.Bool
}

// hubCame is who sent one datagram that isn't a connection's first. QUIC
// answers such a datagram to the hubCame it came with, so the answers to
// one caught and sent again are told from the others (hubBind.answers).
type hubCame struct {
	*hubPeer
	tag [hubTag]byte
	// known says it may be sent to: a connection that moved to a new port
	// goes on sending to the one it moved with.
	known atomic.Bool
}

// hubPeerOf is the caller a is the address of, nil when it is none.
func hubPeerOf(a net.Addr) *hubPeer {
	switch a := a.(type) {
	case *hubPeer:
		return a
	case *hubCame:
		return a.hubPeer
	}
	return nil
}

func (p *hubPeer) Network() string { return "udp" }
func (p *hubPeer) String() string  { return p.name }

// hubPeers are the addresses heard from lately.
type hubPeers struct {
	mu   sync.Mutex
	by   map[string]*hubPeer
	most int
	// swept is when the quiet ones were last let go.
	swept time.Time
}

// at is the peer at ep, made when it is new, and kept when there is room.
// One heard at another of this computer's addresses than the peer kept is
// made anew too and not kept: anybody can send a caught datagram there
// with the kakel's address on it, and the kakel would be answered from an
// address it never called. It is nil for an address that can't be read.
func (ps *hubPeers) at(ep conn.Endpoint, now time.Time) *hubPeer {
	key := ep.DstToBytes()
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if quiet := now.Sub(ps.swept); quiet >= peerQuiet/4 || quiet >= time.Second && len(ps.by) >= ps.most {
		ps.swept = now
		for k, p := range ps.by {
			if now.Unix()-p.last.Load() >= int64(peerQuiet/time.Second) {
				delete(ps.by, k)
			}
		}
	}
	kept := ps.by[string(key)]
	p := kept
	if p == nil || (*p.ep.Load()).SrcIP() != ep.SrcIP() {
		at, err := netip.ParseAddrPort(ep.DstToString())
		if err != nil {
			return nil
		}
		at = netip.AddrPortFrom(at.Addr().Unmap(), at.Port())
		p = &hubPeer{name: at.String(), addr: net.UDPAddrFromAddrPort(at)}
		if kept == nil && len(ps.by) < ps.most {
			ps.by[string(key)] = p
		}
	}
	p.ep.Store(&ep)
	p.last.Store(now.Unix())
	return p
}

func (ps *hubPeers) count() int {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return len(ps.by)
}

// hubDatagram is a datagram for QUIC: what it carries, without its tag.
type hubDatagram struct {
	buf  *[mostDatagram]byte
	n    int
	from net.Addr
}

// hubBind is WireGuard's bind, its wrapper of the UDP socket, with the
// datagrams for QUIC taken out as they come. QUIC sends through it too, so
// each answer goes out from the address the kakel called.
type hubBind struct {
	conn.Bind
	// door is the door key in use. It changes once, when the relay takes
	// the network's in place of its own (followDoorLocked). was is the
	// one before, still let in until wasUntil, in Unix nanoseconds: the
	// kakel that claimed the hub knocked with it, and the answer to its
	// claim goes out after the change.
	door     atomic.Pointer[hubDoor]
	was      atomic.Pointer[hubDoor]
	wasUntil atomic.Int64
	// grace is doorGrace, shorter in a test.
	grace  time.Duration
	firsts *firsts
	// searches remembers the LAN searches answered, so each gets one.
	searches *firsts
	// answered remembers the other datagrams QUIC had something to say to
	// besides its connection's own talk, and few is how often it may.
	answered *firsts
	few      fewResets
	peers    hubPeers
	in       chan hubDatagram
	// use is who the datagrams are for, nil while nobody reads them yet.
	// It says whether there is room for a caller (room), and is told when
	// receiving keeps failing and the socket is to be opened anew (broke).
	use atomic.Pointer[hub]
	// dropped counts the datagrams QUIC was too slow to read.
	dropped atomic.Int64
}

func newHubBind(b conn.Bind, door *hubDoor) *hubBind {
	hb := &hubBind{Bind: b, firsts: newFirsts(mostFirsts), answered: newFirsts(mostFirsts), searches: newFirsts(mostSearches),
		grace: doorGrace, in: make(chan hubDatagram, hubQueue), peers: hubPeers{by: map[string]*hubPeer{}, most: mostPeers}}
	hb.door.Store(door)
	return hb
}

// Open opens the socket, the first time and each time it is opened anew.
func (b *hubBind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	fns, got, err := b.Bind.Open(port)
	for i, f := range fns {
		fns[i] = b.receive(f)
	}
	return fns, got, err
}

// receive is f without the datagrams for QUIC. WireGuard ends for good on
// some errors that pass, as Windows' word that a port it sent to is
// closed, so it isn't told of them. When they go on the socket is opened
// anew.
func (b *hubBind) receive(f conn.ReceiveFunc) conn.ReceiveFunc {
	return func(bufs [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
		for errs := 0; ; {
			n, err := f(bufs, sizes, eps)
			if err == nil {
				for i := range n {
					if b.take(bufs[i][:sizes[i]], eps[i]) {
						// WireGuard skips an empty one.
						sizes[i] = 0
					}
				}
				return n, nil
			}
			if errors.Is(err, net.ErrClosed) {
				return 0, err
			}
			if h := b.use.Load(); h != nil && errs >= hubRecvErrs {
				h.broke(err)
				return 0, net.ErrClosed
			}
			errs = min(errs+1, hubRecvErrs)
			time.Sleep(time.Duration(errs) * time.Millisecond)
		}
	}
}

// take hands datagram d from ep to QUIC when its tag is right, and reports
// whether it was QUIC's.
func (b *hubBind) take(d []byte, ep conn.Endpoint) bool {
	if isWireGuard(d) {
		return false
	}
	door, old := b.door.Load(), false
	q, ok := door.to.open(d)
	if !ok {
		if w := b.wasDoor(); w != nil {
			if q, ok = w.to.open(d); ok {
				door, old = w, true
			}
		}
	}
	if !ok {
		return false
	}
	h := b.use.Load()
	if h == nil {
		return true
	}
	if isSearch(q) {
		b.answerSearch(door, d, q, ep, h)
		return true
	}
	first, tag := isFirst(q), [hubTag]byte(d[:hubTag])
	if first && b.firsts.again(tag) {
		return true
	}
	p := b.peers.at(ep, time.Now())
	if p == nil || first && !h.room(p) {
		return true
	}
	p.old.Store(old)
	var from net.Addr = p
	if !first {
		from = &hubCame{hubPeer: p, tag: tag}
	}
	buf := datagrams.Get().(*[mostDatagram]byte)
	select {
	case b.in <- hubDatagram{buf, copy(buf[:], q), from}:
	default:
		b.dropped.Add(1)
		datagrams.Put(buf)
	}
	return true
}

// answers reports whether the QUIC packet q may be sent to c. QUIC sends
// to a datagram's own hubCame for three reasons: it doesn't know the
// connection (a stateless reset), it has closed it, or the connection
// comes from a new address. Each datagram gets the first two once, so one
// caught and sent again gets nothing, and they are few a second too. A
// connection that has moved to c is answered whatever others were.
func (b *hubBind) answers(c *hubCame, q []byte) bool {
	if c.known.Load() {
		return true
	}
	if h := b.use.Load(); h != nil && h.movedTo(c) {
		c.known.Store(true)
		return true
	}
	if b.answered.has(c.tag) || len(q) < hubPacket && !b.few.allow(c.addr.AddrPort().Addr(), time.Now()) || b.answered.again(c.tag) {
		return false
	}
	c.known.Store(true)
	return true
}

const (
	// mostResets is how many small answers besides its connections' own
	// talk the hub gives in a second, and mostResetsPer how many to one
	// place. A kakel needs one to notice that the hub started again, and a
	// home may have many behind one address.
	mostResets    = 64
	mostResetsPer = 32
)

// fewResets counts those answers.
type fewResets struct {
	mu    sync.Mutex
	since time.Time
	all   int
	by    map[netip.Addr]int
}

// allow reports whether one more may go to a now, and counts it.
func (f *fewResets) allow(a netip.Addr, now time.Time) bool {
	a = placeOf(a)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.by == nil || now.Sub(f.since) >= time.Second {
		f.since, f.all, f.by = now, 0, map[netip.Addr]int{}
	}
	if f.all >= mostResets || f.by[a] >= mostResetsPer {
		return false
	}
	f.all++
	f.by[a]++
	return true
}

// placeOf is what a caller's limits are counted by: its IPv4 address, or
// the /64 of its IPv6 one, as each home has one whole.
func placeOf(a netip.Addr) netip.Addr {
	a = a.Unmap().WithZone("")
	if a.Is4() {
		return a
	}
	p, _ := a.Prefix(64)
	return p.Addr()
}

// siteOf is the /48 that the place a is in, and whether it is IPv6: many
// get one whole, with all its 65536 places.
func siteOf(a netip.Addr) (netip.Addr, bool) {
	if a.Is4() {
		return netip.Addr{}, false
	}
	p, _ := a.Prefix(48)
	return p.Addr(), true
}

// send sends what QUIC has for p. An error is a datagram lost: QUIC sends
// it again, and would end the connection if it were told.
func (b *hubBind) send(q []byte, p *hubPeer) {
	if len(q) > mostDatagram-hubTag {
		return
	}
	buf := datagrams.Get().(*[mostDatagram]byte)
	defer datagrams.Put(buf)
	door := b.door.Load()
	if p.old.Load() {
		if w := b.wasDoor(); w != nil {
			door = w
		}
	}
	_ = b.Send([][]byte{door.from.seal(buf[:], q)}, *p.ep.Load())
}

// doorGrace is how long the hub still lets in the door key it let go of.
const doorGrace = 30 * time.Second

// change has the hub knock with d from now on, and still let in the door
// key before it for a while, doorGrace.
// Each caller known now knocked with the one before, and is answered
// with it until it knocks with d.
func (b *hubBind) change(d *hubDoor) {
	b.was.Store(b.door.Load())
	b.wasUntil.Store(time.Now().Add(b.grace).UnixNano())
	b.peers.mu.Lock()
	for _, p := range b.peers.by {
		p.old.Store(true)
	}
	b.peers.mu.Unlock()
	b.door.Store(d)
}

// wasDoor is the door key the hub let go of, while it is still let in.
func (b *hubBind) wasDoor() *hubDoor {
	w := b.was.Load()
	if w == nil || time.Now().UnixNano() > b.wasUntil.Load() {
		return nil
	}
	return w
}

// hubSide is the net.PacketConn QUIC has of the shared socket. It stays
// the same while the socket under it is opened anew.
type hubSide struct {
	b    *hubBind
	addr *net.UDPAddr

	mu sync.Mutex
	// wake is closed while the read deadline is past, as late says.
	wake chan struct{}
	late bool
}

func newHubSide(b *hubBind, addr *net.UDPAddr) *hubSide {
	return &hubSide{b: b, addr: addr, wake: make(chan struct{})}
}

func (c *hubSide) ReadFrom(to []byte) (int, net.Addr, error) {
	c.mu.Lock()
	wake := c.wake
	c.mu.Unlock()
	select {
	case <-wake:
		return 0, nil, os.ErrDeadlineExceeded
	case d := <-c.b.in:
		n := copy(to, d.buf[:d.n])
		datagrams.Put(d.buf)
		return n, d.from, nil
	}
}

func (c *hubSide) WriteTo(q []byte, to net.Addr) (int, error) {
	switch to := to.(type) {
	case *hubPeer:
		c.b.send(q, to)
	case *hubCame:
		if c.b.answers(to, q) {
			c.b.send(q, to.hubPeer)
		}
	}
	return len(q), nil
}

// SetReadDeadline has ReadFrom give up from now on, until it is given no
// deadline. That is all QUIC uses it for, to close: one to come is taken
// as none.
func (c *hubSide) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	late := !t.IsZero() && !t.After(time.Now())
	switch {
	case late && !c.late:
		close(c.wake)
	case !late && c.late:
		c.wake = make(chan struct{})
	}
	c.late = late
	return nil
}

func (c *hubSide) SetDeadline(t time.Time) error    { return c.SetReadDeadline(t) }
func (c *hubSide) SetWriteDeadline(time.Time) error { return nil }
func (c *hubSide) LocalAddr() net.Addr              { return c.addr }

// Close does nothing: WireGuard closes the socket.
func (c *hubSide) Close() error { return nil }

// SetReadBuffer and SetWriteBuffer do nothing: WireGuard's bind has made
// the socket's buffers large. QUIC asks for them, and logs where they are
// missing.
func (c *hubSide) SetReadBuffer(int) error  { return nil }
func (c *hubSide) SetWriteBuffer(int) error { return nil }
