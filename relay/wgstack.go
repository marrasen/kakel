//go:build !js

package relay

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"sync"

	"golang.zx2c4.com/wireguard/tun"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/icmp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"
)

// The WireGuard stack's sizes (review/phones-plan.md, "The relay").
const (
	// WGMTU is the tunnel's MTU on the relay's side. A phone's 1280 is
	// smaller, so its packets fit.
	WGMTU = 1420
	// WGConnBuffer is each phone connection's buffer, each way.
	WGConnBuffer = 256 << 10
	// WGSharedBuffer caps the buffers of all phone connections together.
	// Each live connection holds WGConnBuffer each way of it, so at the
	// defaults 128 connections fit. Past it, new connections are reset.
	WGSharedBuffer = 64 << 20
	// wgHandshakes is how many TCP handshakes may wait for a decision at
	// once. More SYNs are dropped until one is decided; the phone sends
	// them again.
	wgHandshakes = 1024
	// wgDNSAtOnce is how many DNS queries the hook may answer at once.
	// More are dropped; the phone asks again.
	wgDNSAtOnce = 64
)

// WGStackConfig sets up a WGStack.
type WGStackConfig struct {
	// Self is the relay's own address in the tunnel, 10.98.99.1. It is
	// the only address the stack holds as its own; DNS is served on it.
	Self netip.Addr
	// Range is the phones' range of addresses, 10.98.99.0/24. A TCP
	// connection to an address outside it is reset without asking TCP.
	Range netip.Prefix
	// MTU is the tunnel's; 0 means WGMTU.
	MTU int
	// ConnBuffer is each connection's buffer each way; 0 means
	// WGConnBuffer.
	ConnBuffer int
	// SharedBuffer caps the buffers of all connections together; 0 means
	// WGSharedBuffer.
	SharedBuffer int64
	// TCP is asked about each new TCP connection, in a goroutine of its
	// own, while the phone's SYN waits. It decides by the address and
	// the port the phone called, req.To: it calls req.Accept to finish
	// the handshake, or req.Reset. It may take its time; the phone sends
	// its SYN again meanwhile. When TCP returns without deciding, the
	// connection is reset. Nil resets them all.
	TCP func(req *WGRequest)
	// DNS answers a query sent to Self:53, or returns nil to drop it. It
	// is called in a goroutine of its own. Nil serves no DNS.
	DNS func(from netip.AddrPort, query []byte) []byte
	// Logf says what the stack did on its own: a reset over the shared
	// buffer cap. Nil logs nothing.
	Logf func(format string, args ...any)
}

// WGStack is a network stack in memory behind a WireGuard device. It is
// the device's tun.Device: what WireGuard decrypts goes in, what the
// stack sends goes out to be encrypted.
//
// It holds one address of its own, Self, and takes every other address
// in Range as it is called, so any number of addresses and ports can be
// served without adding each one. Which connection goes where is up to
// the TCP callback, by address and port.
type WGStack struct {
	cfg   WGStackConfig
	ep    *channel.Endpoint
	stack *stack.Stack
	note  *channel.NotificationHandle

	events chan tun.Event
	out    chan *buffer.View
	done   chan struct{}
	dns    *gonet.UDPConn

	mu       sync.Mutex
	reserved int64
	conns    map[*wgConn]struct{}
	closed   bool
}

// ErrWGOverCap is Accept's error when the shared buffer cap is reached:
// the connection was reset.
var ErrWGOverCap = errors.New("phone connections are over their shared buffer cap")

// NewWGStack makes a stack. Hand it to device.NewDevice as the tun.
func NewWGStack(cfg WGStackConfig) (*WGStack, error) {
	if !cfg.Self.Is4() || !cfg.Range.Addr().Is4() || !cfg.Range.Contains(cfg.Self) {
		return nil, fmt.Errorf("wireguard stack: %s is not an IPv4 address in %s", cfg.Self, cfg.Range)
	}
	if cfg.MTU == 0 {
		cfg.MTU = WGMTU
	}
	if cfg.ConnBuffer == 0 {
		cfg.ConnBuffer = WGConnBuffer
	}
	if cfg.SharedBuffer == 0 {
		cfg.SharedBuffer = WGSharedBuffer
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	s := &WGStack{
		cfg: cfg,
		ep:  channel.New(1024, uint32(cfg.MTU), ""),
		stack: stack.New(stack.Options{
			NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
			TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol, icmp.NewProtocol4},
		}),
		events: make(chan tun.Event, 1),
		out:    make(chan *buffer.View),
		done:   make(chan struct{}),
		conns:  map[*wgConn]struct{}{},
	}
	if err := s.setUp(); err != nil {
		s.stack.Close()
		s.ep.Close()
		return nil, fmt.Errorf("wireguard stack: %w", err)
	}
	s.events <- tun.EventUp
	return s, nil
}

func (s *WGStack) setUp() error {
	buf := s.cfg.ConnBuffer
	sack := tcpip.TCPSACKEnabled(true)
	opts := []tcpip.SettableTransportProtocolOption{
		&sack,
		&tcpip.TCPReceiveBufferSizeRangeOption{Min: 4 << 10, Default: buf, Max: buf},
		&tcpip.TCPSendBufferSizeRangeOption{Min: 4 << 10, Default: buf, Max: buf},
	}
	for _, o := range opts {
		if err := s.stack.SetTransportProtocolOption(tcp.ProtocolNumber, o); err != nil {
			return fmt.Errorf("TCP option %T: %v", o, err)
		}
	}
	s.note = s.ep.AddNotify(s)
	if err := s.stack.CreateNIC(1, s.ep); err != nil {
		return fmt.Errorf("CreateNIC: %v", err)
	}
	// Self is added once. Every other address in Range is taken as it is
	// called (promiscuous) and answered from (spoofing), so two services
	// on one address never add it twice.
	if err := s.stack.AddProtocolAddress(1, tcpip.ProtocolAddress{
		Protocol:          ipv4.ProtocolNumber,
		AddressWithPrefix: tcpip.AddrFrom4(s.cfg.Self.As4()).WithPrefix(),
	}, stack.AddressProperties{}); err != nil {
		return fmt.Errorf("AddProtocolAddress(%s): %v", s.cfg.Self, err)
	}
	if err := s.stack.SetPromiscuousMode(1, true); err != nil {
		return fmt.Errorf("promiscuous: %v", err)
	}
	if err := s.stack.SetSpoofing(1, true); err != nil {
		return fmt.Errorf("spoofing: %v", err)
	}
	s.stack.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}})
	fwd := tcp.NewForwarder(s.stack, buf, wgHandshakes, s.forward)
	s.stack.SetTransportProtocolHandler(tcp.ProtocolNumber, fwd.HandlePacket)

	if s.cfg.DNS != nil {
		c, err := gonet.DialUDP(s.stack, &tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom4(s.cfg.Self.As4()), Port: 53}, nil, ipv4.ProtocolNumber)
		if err != nil {
			return fmt.Errorf("DNS on %s:53: %v", s.cfg.Self, err)
		}
		s.dns = c
		go s.serveDNS(c)
	}
	return nil
}

// WGRequest is a phone's new TCP connection, waiting for a decision.
type WGRequest struct {
	// From is the phone's address and port; To is the address and port
	// it called.
	From, To netip.AddrPort

	s    *WGStack
	r    *tcp.ForwarderRequest
	mu   sync.Mutex
	done bool
}

func (s *WGStack) forward(r *tcp.ForwarderRequest) {
	id := r.ID()
	req := &WGRequest{
		From: netip.AddrPortFrom(netip.AddrFrom4(id.RemoteAddress.As4()), id.RemotePort),
		To:   netip.AddrPortFrom(netip.AddrFrom4(id.LocalAddress.As4()), id.LocalPort),
		s:    s,
		r:    r,
	}
	defer req.Reset()
	if s.cfg.TCP == nil || !s.cfg.Range.Contains(req.To.Addr()) {
		return
	}
	s.cfg.TCP(req)
}

// decide marks the request decided, false when it already was.
func (q *WGRequest) decide() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.done {
		return false
	}
	q.done = true
	return true
}

// Reset refuses the connection: the phone gets a TCP reset. After Accept
// or Reset it does nothing.
func (q *WGRequest) Reset() {
	if q.decide() {
		q.r.Complete(true)
	}
}

// Accept finishes the handshake and returns the connection. Close it
// when done: its share of the buffer cap is held until then. Over the
// cap, the phone gets a reset instead, the log says so, and the error is
// ErrWGOverCap.
func (q *WGRequest) Accept() (net.Conn, error) {
	if !q.decide() {
		return nil, errors.New("wireguard stack: connection already decided")
	}
	s := q.s
	if !s.reserve() {
		q.r.Complete(true)
		s.cfg.Logf("wireguard: reset %s → %s: phone connections are over their %d KiB of buffers", q.From, q.To, s.cfg.SharedBuffer>>10)
		return nil, ErrWGOverCap
	}
	var wq waiter.Queue
	ep, terr := q.r.CreateEndpoint(&wq)
	q.r.Complete(terr != nil)
	if terr != nil {
		s.release()
		return nil, fmt.Errorf("wireguard stack: %s → %s: %v", q.From, q.To, terr)
	}
	c := &wgConn{TCPConn: gonet.NewTCPConn(&wq, ep), s: s}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = c.TCPConn.Close()
		s.release()
		return nil, net.ErrClosed
	}
	s.conns[c] = struct{}{}
	s.mu.Unlock()
	return c, nil
}

// perConn is what one connection holds of the shared cap: its buffer,
// each way.
func (s *WGStack) perConn() int64 { return 2 * int64(s.cfg.ConnBuffer) }

func (s *WGStack) reserve() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.reserved+s.perConn() > s.cfg.SharedBuffer {
		return false
	}
	s.reserved += s.perConn()
	return true
}

func (s *WGStack) release() {
	s.mu.Lock()
	s.reserved -= s.perConn()
	s.mu.Unlock()
}

// wgConn is an accepted connection. Closing it gives back its share of
// the buffer cap.
type wgConn struct {
	*gonet.TCPConn
	s    *WGStack
	once sync.Once
}

func (c *wgConn) Close() error {
	err := c.TCPConn.Close()
	c.once.Do(func() {
		c.s.mu.Lock()
		delete(c.s.conns, c)
		c.s.mu.Unlock()
		c.s.release()
	})
	return err
}

// Live is how many accepted connections are open.
func (s *WGStack) Live() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

func (s *WGStack) serveDNS(c *gonet.UDPConn) {
	slots := make(chan struct{}, wgDNSAtOnce)
	buf := make([]byte, 64<<10)
	for {
		n, from, err := c.ReadFrom(buf)
		if err != nil {
			return
		}
		ua, ok := from.(*net.UDPAddr)
		if !ok {
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			continue
		}
		q := append([]byte(nil), buf[:n]...)
		go func() {
			defer func() { <-slots }()
			if reply := s.cfg.DNS(ua.AddrPort(), q); reply != nil {
				_, _ = c.WriteTo(reply, ua)
			}
		}()
	}
}

// WriteNotify is called by the channel endpoint when the stack has a
// packet to send: it goes to Read, and from there into WireGuard.
func (s *WGStack) WriteNotify() {
	pkt := s.ep.Read()
	if pkt == nil {
		return
	}
	v := pkt.ToView()
	pkt.DecRef()
	select {
	case s.out <- v:
	case <-s.done:
		v.Release()
	}
}

// Read gives WireGuard the next packet the stack sends.
func (s *WGStack) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	select {
	case v := <-s.out:
		n, err := v.Read(bufs[0][offset:])
		v.Release()
		if err != nil {
			return 0, err
		}
		sizes[0] = n
		return 1, nil
	case <-s.done:
		return 0, os.ErrClosed
	}
}

// Write gives the stack packets WireGuard decrypted.
func (s *WGStack) Write(bufs [][]byte, offset int) (int, error) {
	for _, b := range bufs {
		p := b[offset:]
		if len(p) == 0 {
			continue
		}
		if p[0]>>4 != 4 {
			// The phones' range is IPv4; anything else is dropped.
			continue
		}
		pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(p)})
		s.ep.InjectInbound(header.IPv4ProtocolNumber, pkt)
		pkt.DecRef()
	}
	return len(bufs), nil
}

// Close stops the stack and closes every connection it accepted.
func (s *WGStack) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	conns := make([]*wgConn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
	if s.dns != nil {
		_ = s.dns.Close()
	}
	close(s.done)
	s.stack.RemoveNIC(1)
	s.stack.Close()
	s.ep.RemoveNotify(s.note)
	s.ep.Close()
	close(s.events)
	return nil
}

// File is nil: the stack has no file behind it.
func (s *WGStack) File() *os.File { return nil }

// MTU is the tunnel's.
func (s *WGStack) MTU() (int, error) { return s.cfg.MTU, nil }

// Name names the stack in WireGuard's logs.
func (s *WGStack) Name() (string, error) { return "kakel-wg", nil }

// Events says the stack is up, once.
func (s *WGStack) Events() <-chan tun.Event { return s.events }

// BatchSize is one packet a call.
func (s *WGStack) BatchSize() int { return 1 }
