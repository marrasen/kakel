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
	// mostPeers is how many addresses the hub keeps a way back to.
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
	// knocks is until when its first datagrams are let in without asking
	// again whether there is room. The hub's mu guards it.
	knocks time.Time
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

// at is the peer at ep, made when it is new. It is nil when there are too
// many.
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
	p := ps.by[string(key)]
	if p == nil {
		if len(ps.by) >= ps.most {
			return nil
		}
		at, err := netip.ParseAddrPort(ep.DstToString())
		if err != nil {
			return nil
		}
		at = netip.AddrPortFrom(at.Addr().Unmap(), at.Port())
		p = &hubPeer{name: at.String(), addr: net.UDPAddrFromAddrPort(at)}
		ps.by[string(key)] = p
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
	from *hubPeer
}

// hubBind is WireGuard's bind, its wrapper of the UDP socket, with the
// datagrams for QUIC taken out as they come. QUIC sends through it too, so
// each answer goes out from the address the kakel called.
type hubBind struct {
	conn.Bind
	door   *hubDoor
	firsts *firsts
	peers  hubPeers
	in     chan hubDatagram
	// use is who the datagrams are for, nil while nobody reads them yet.
	// It says whether there is room for a caller (room), and is told when
	// receiving keeps failing and the socket is to be opened anew (broke).
	use atomic.Pointer[hub]
	// dropped counts the datagrams QUIC was too slow to read.
	dropped atomic.Int64
}

func newHubBind(b conn.Bind, door *hubDoor) *hubBind {
	return &hubBind{Bind: b, door: door, firsts: newFirsts(mostFirsts), in: make(chan hubDatagram, hubQueue),
		peers: hubPeers{by: map[string]*hubPeer{}, most: mostPeers}}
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
	q, ok := b.door.to.open(d)
	if !ok {
		return false
	}
	h := b.use.Load()
	if h == nil {
		return true
	}
	first := isFirst(q)
	if first && b.firsts.again([hubTag]byte(d[:hubTag])) {
		return true
	}
	p := b.peers.at(ep, time.Now())
	if p == nil || first && !h.room(p) {
		return true
	}
	buf := datagrams.Get().(*[mostDatagram]byte)
	select {
	case b.in <- hubDatagram{buf, copy(buf[:], q), p}:
	default:
		b.dropped.Add(1)
		datagrams.Put(buf)
	}
	return true
}

// send sends what QUIC has for p. An error is a datagram lost: QUIC sends
// it again, and would end the connection if it were told.
func (b *hubBind) send(q []byte, p *hubPeer) {
	if len(q) > mostDatagram-hubTag {
		return
	}
	buf := datagrams.Get().(*[mostDatagram]byte)
	defer datagrams.Put(buf)
	_ = b.Send([][]byte{b.door.from.seal(buf[:], q)}, *p.ep.Load())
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
	if p, ok := to.(*hubPeer); ok {
		c.b.send(q, p)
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
