//go:build !js

package relay

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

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

// The WireGuard stack's sizes and limits (review/phones-plan.md, "The
// relay"). The later issues take the relay's limits from here.
const (
	// WGMTU is the tunnel's MTU on the relay's side. A phone's 1280 is
	// smaller, so its packets fit.
	WGMTU = 1420
	// WGMaxConns is how many phone connections one relay holds open at
	// once, all phones together. Past it, a new connection is reset.
	WGMaxConns = 1024
	// WGConnBuffer is a connection's buffer each way while the shared cap
	// has room for it (the big tier).
	WGConnBuffer = 256 << 10
	// WGSmallConnBuffer is a connection's buffer each way once the big
	// tier is used up (the small tier).
	WGSmallConnBuffer = 16 << 10
	// WGConnOverhead is what the cap counts for gVisor's own state of
	// each connection, on top of its buffers. It is 0: the cap is for
	// buffers, as the plan says, and that state is bounded by WGMaxConns
	// already.
	WGConnOverhead = 0
	// WGSharedBuffer caps the buffers of all phone connections together.
	// A connection takes the big tier only while that still leaves room
	// for every other connection WGMaxConns allows at the small tier. So
	// WGMaxConns connections always fit, and all of them together never
	// hold more than WGSharedBuffer: at the defaults, the first 68 get
	// 256 KiB each way and the rest 16 KiB.
	WGSharedBuffer = 64 << 20
	// WGHoldLimit is how long the TCP callback may hold a connection
	// before deciding. Then the connection is reset.
	WGHoldLimit = 10 * time.Second
	// WGAnswerLimit is how long the relay waits for a kakel to answer a
	// phone's knock. The three limits nest, each with time left for what
	// comes after it: the kakel gives the port 6 s to answer
	// (phoneDialWithin in app/netphones.go), so 2 s are left for it to
	// bring the stream or say why not; the relay then gives up at 8 s, so
	// 2 s of the hold limit are left to finish the phone's handshake, and
	// the phone gets the page that says its kakel didn't answer rather
	// than a bare reset.
	WGAnswerLimit = 8 * time.Second
	// WGPhoneConns is how many connections one phone may hold at once,
	// those waiting for a decision counted with those open. Past it, a
	// new one is reset.
	WGPhoneConns = 64
	// WGPhoneRate is how many new connections a second one phone may
	// make, after a burst of WGPhoneBurst. Past it, a new one is reset.
	WGPhoneRate  = 20
	WGPhoneBurst = 40
	// WGDNSRate is how many DNS queries a second one phone may send, after
	// a burst of as many. More are dropped; the phone asks again.
	WGDNSRate = 50
	// WGKnocksPerKakel is how many phone knocks may wait for one kakel at
	// once, all phones together. A phone may have as many waiting as there
	// are places left besides: WGKnocksPerPhone when it is the only one,
	// and always some for the next phone (host.phoneMayKnockLocked).
	WGKnocksPerKakel = 64
	WGKnocksPerPhone = WGKnocksPerKakel / 2
	// WGKakelConns is how many phone connections one kakel carries at once
	// through the relay, all phones together, those waiting for it
	// counted: half of WGMaxConns, so one kakel's ports never take the
	// whole relay. Past it, a phone is told the kakel is busy. They are
	// not among the kakel's own requests to the relay (mostLive).
	WGKakelConns = WGMaxConns / 2
	// WGPhoneBigConns is how many of one phone's connections may have the
	// big tier's buffers at once, so one phone doesn't take them all.
	WGPhoneBigConns = 16

	// wgSynRetries is how often the stack sends its SYN-ACK again before
	// it gives up on a handshake (about 15 s in all), so a SYN that is
	// never followed by an ACK isn't held for minutes.
	wgSynRetries = 3
	// wgTimeWait is how long the stack remembers a connection it closed
	// first. Until then it drops a new one from the phone's same port
	// without a word, as it takes connections with a forwarder and has no
	// listening socket. A phone sends its first packet again after about a
	// second, which then gets through (#432).
	wgTimeWait = time.Second
	// A connection that goes quiet is probed after wgKeepIdle, every
	// wgKeepInterval, and dropped after wgKeepCount probes unanswered. Sent
	// data unacknowledged for wgUserTimeout drops it too. So a phone that
	// vanished gives its connections back within a few minutes.
	wgKeepIdle     = 2 * time.Minute
	wgKeepInterval = 30 * time.Second
	wgKeepCount    = 4
	wgUserTimeout  = 2 * time.Minute
	// wgHandshakes is how many TCP handshakes may wait for a decision at
	// once. More SYNs are dropped until one is decided; the phone sends
	// them again.
	wgHandshakes = 1024
	// wgDNSForwardsPerPhone is how many names one phone may have looked up
	// outside the map at once, and wgDNSForwards how many all phones
	// together. A lookup may hang for wgDNSTimeout, so a phone whose names
	// hang holds its own share and no more. A page opened on a phone asks
	// for tens of names at once, each twice (A and AAAA), hence 32. More
	// are dropped; the phone asks again.
	wgDNSForwardsPerPhone = 32
	wgDNSForwards         = 256
	// wgDNSAtOnce is how many DNS queries the hook may answer at once.
	// More are dropped; the phone asks again. It is 64 more than may be
	// looked up outside, so names of the map, which are answered at once,
	// always have room.
	wgDNSAtOnce = wgDNSForwards + 64
	// wgDNSMax is the largest DNS query or answer, in bytes, the stack
	// passes. Larger ones are dropped.
	wgDNSMax = 1232
	// wgDNSTimeout bounds each DNS hook call. After it the query's slot
	// is free again and a late answer is dropped.
	wgDNSTimeout = 2 * time.Second
	// wgLogEvery is how often one phone address may be logged as refused.
	wgLogEvery = time.Minute
)

// WGStackConfig sets up a WGStack.
type WGStackConfig struct {
	// Self is the relay's own address in the tunnel, 10.98.99.1. It is
	// the only address the stack holds as its own; DNS is served on it.
	Self netip.Addr
	// Range is the phones' range of addresses, 10.98.99.0/24. A TCP
	// connection to an address outside it and outside Also is reset
	// without asking TCP.
	Range netip.Prefix
	// Also are more ranges TCP is asked about: the hubs' own addresses for
	// kakel's page, 10.98.100.0/24.
	Also []netip.Prefix
	// MTU is the tunnel's; 0 means WGMTU.
	MTU int
	// MaxConns is how many connections may be open at once; 0 means
	// WGMaxConns.
	MaxConns int
	// ConnBuffer is a big-tier connection's buffer each way; 0 means
	// WGConnBuffer.
	ConnBuffer int
	// SharedBuffer caps the buffers of all connections together; 0 means
	// WGSharedBuffer.
	SharedBuffer int64
	// HoldLimit is how long TCP may hold a connection; 0 means
	// WGHoldLimit.
	HoldLimit time.Duration
	// PhoneConns is how many connections one phone address may hold at
	// once, waiting for a decision or open; 0 means no limit. The relay
	// sets WGPhoneConns.
	PhoneConns int
	// PhoneBigConns is how many of one phone address's connections may
	// have the big tier's buffers at once; 0 means no limit. The relay
	// sets WGPhoneBigConns.
	PhoneBigConns int
	// PhoneRate is how many new connections a second one phone address
	// may make, after a burst of PhoneBurst; 0 means no limit. The relay
	// sets WGPhoneRate and WGPhoneBurst.
	PhoneRate  float64
	PhoneBurst int
	// DNSRate is how many DNS queries a second one phone address may
	// send, after a burst of as many; 0 means no limit. The relay sets
	// WGDNSRate.
	DNSRate float64
	// TCP is asked about each new TCP connection, in a goroutine of its
	// own, while the phone's SYN waits. It decides by the address and
	// the port the phone called, req.To: it calls req.Accept to finish
	// the handshake, or req.Reset. It may take its time, up to the hold
	// limit; the phone sends its SYN again meanwhile. When TCP returns
	// without deciding, or req.Context ends first, the connection is
	// reset. TCP should return once req.Context ends. Nil resets them
	// all.
	TCP func(req *WGRequest)
	// DNS answers a query sent to Self:53, or returns nil to drop it. It
	// is called in a goroutine of its own, and should return once ctx
	// ends: after wgDNSTimeout, or when the stack closes. An answer then,
	// or one over 1232 bytes, is dropped. Nil serves no DNS.
	DNS func(ctx context.Context, from netip.AddrPort, query []byte) []byte
	// Logf says what the stack did on its own: a reset over the limits,
	// at most once a minute per phone address and reason. Nil
	// logs nothing.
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
	// dns is the socket on Self:53 while DNS is served, under mu, and
	// dnsHook the hook that answers it.
	dns     *gonet.UDPConn
	dnsHook atomic.Pointer[func(ctx context.Context, from netip.AddrPort, query []byte) []byte]
	// ctx ends when the stack closes: held decisions and DNS hook calls
	// end with it.
	ctx    context.Context
	cancel context.CancelFunc
	// busy counts the stack's own goroutines still running: forwarder
	// requests and DNS hook calls.
	busy atomic.Int32

	mu       sync.Mutex
	reserved int64
	conns    map[*wgConn]struct{}
	// held are the requests waiting for a decision, so CloseFrom can
	// reset a phone's.
	held map[*WGRequest]struct{}
	// perPhone counts, by phone address, the requests held and the
	// connections open, for PhoneConns, and bigs its connections in the
	// big tier, for PhoneBigConns.
	perPhone, bigs map[netip.Addr]int
	// rate and dnsRate are the phones' buckets for PhoneRate and DNSRate.
	rate, dnsRate buckets
	// refused are phones whose new connections are reset (Refuse).
	refused map[netip.Addr]bool
	logged  map[logKey]time.Time
	closed  bool

	// beforeAdmit, set by tests only, runs in Accept between the
	// handshake and admit.
	beforeAdmit func()
	// beforeRead, set by tests only, runs in Read once it has a packet,
	// before WireGuard gets it.
	beforeRead atomic.Pointer[func()]
}

// ErrWGOverCap is Accept's error when the stack holds as many connections
// as it may: the connection was reset.
var ErrWGOverCap = errors.New("phone connections are at their limit")

// errWGCut is Accept's error when CloseFrom cut the phone's connections
// while this one was being accepted: it was reset.
var errWGCut = errors.New("wireguard stack: the phone's connections were cut")

// NewWGStack makes a stack. Hand it to device.NewDevice as the tun.
func NewWGStack(cfg WGStackConfig) (*WGStack, error) {
	if !cfg.Self.Is4() || !cfg.Range.Addr().Is4() || !cfg.Range.Contains(cfg.Self) {
		return nil, fmt.Errorf("wireguard stack: %s is not an IPv4 address in %s", cfg.Self, cfg.Range)
	}
	if cfg.MTU == 0 {
		cfg.MTU = WGMTU
	}
	if cfg.MaxConns == 0 {
		cfg.MaxConns = WGMaxConns
	}
	if cfg.ConnBuffer == 0 {
		cfg.ConnBuffer = WGConnBuffer
	}
	if cfg.ConnBuffer < WGSmallConnBuffer {
		cfg.ConnBuffer = WGSmallConnBuffer
	}
	if cfg.SharedBuffer == 0 {
		cfg.SharedBuffer = WGSharedBuffer
	}
	if cfg.HoldLimit == 0 {
		cfg.HoldLimit = WGHoldLimit
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &WGStack{
		cfg: cfg,
		ep:  channel.New(1024, uint32(cfg.MTU), ""),
		stack: stack.New(stack.Options{
			NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
			TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol, icmp.NewProtocol4},
		}),
		events:   make(chan tun.Event, 1),
		out:      make(chan *buffer.View),
		done:     make(chan struct{}),
		ctx:      ctx,
		cancel:   cancel,
		conns:    map[*wgConn]struct{}{},
		held:     map[*WGRequest]struct{}{},
		perPhone: map[netip.Addr]int{},
		bigs:     map[netip.Addr]int{},
		rate:     buckets{rate: cfg.PhoneRate, burst: float64(cfg.PhoneBurst), at: map[netip.Addr]bucket{}},
		dnsRate:  buckets{rate: cfg.DNSRate, burst: cfg.DNSRate, at: map[netip.Addr]bucket{}},
		logged:   map[logKey]time.Time{},
	}
	if err := s.setUp(); err != nil {
		cancel()
		s.stack.Close()
		s.ep.Close()
		return nil, fmt.Errorf("wireguard stack: %w", err)
	}
	// It sends no tun.EventUp: the device would bring itself up on that,
	// beside the one who made it and calls Up. With the port taken, the
	// first of the two fails and forgets the port, and the second then
	// opens any port there is, and says nothing.
	return s, nil
}

func (s *WGStack) setUp() error {
	buf := s.cfg.ConnBuffer
	// A connection starts at the small tier and tuneWG grows the big
	// tier's: growing is safe, while data queued before a shrink would
	// stay past the cap.
	start := min(buf, WGSmallConnBuffer)
	sack := tcpip.TCPSACKEnabled(true)
	syn := tcpip.TCPSynRetriesOption(wgSynRetries)
	gone := tcpip.TCPTimeWaitTimeoutOption(wgTimeWait)
	opts := []tcpip.SettableTransportProtocolOption{
		&sack,
		&syn,
		&gone,
		&tcpip.TCPReceiveBufferSizeRangeOption{Min: 4 << 10, Default: start, Max: buf},
		&tcpip.TCPSendBufferSizeRangeOption{Min: 4 << 10, Default: start, Max: buf},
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
	// The SYN-ACK offers the big window, so the window scale it sets lets
	// a big-tier connection use its whole buffer once grown.
	fwd := tcp.NewForwarder(s.stack, buf, wgHandshakes, s.forward)
	s.stack.SetTransportProtocolHandler(tcp.ProtocolNumber, fwd.HandlePacket)

	if s.cfg.DNS != nil {
		if err := s.SetDNS(s.cfg.DNS); err != nil {
			return err
		}
	}
	return nil
}

// SetDNS serves DNS on Self:53 with hook, as WGStackConfig.DNS says, in
// place of the hook before; nil stops it, so nothing listens on Self:53
// and a query there gets nothing back. Queries being answered when the
// hook changes are answered by the hook they came to.
func (s *WGStack) SetDNS(hook func(ctx context.Context, from netip.AddrPort, query []byte) []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return net.ErrClosed
	}
	if hook == nil {
		if s.dns != nil {
			_ = s.dns.Close()
			s.dns = nil
		}
		s.dnsHook.Store(nil)
		return nil
	}
	s.dnsHook.Store(&hook)
	if s.dns != nil {
		return nil
	}
	c, err := gonet.DialUDP(s.stack, &tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom4(s.cfg.Self.As4()), Port: 53}, nil, ipv4.ProtocolNumber)
	if err != nil {
		s.dnsHook.Store(nil)
		return fmt.Errorf("DNS on %s:53: %v", s.cfg.Self, err)
	}
	s.dns = c
	go s.serveDNS(c)
	return nil
}

// DNSOn reports whether DNS is served on Self:53.
func (s *WGStack) DNSOn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dns != nil
}

// WGRequest is a phone's new TCP connection, waiting for a decision.
type WGRequest struct {
	// From is the phone's address and port; To is the address and port
	// it called.
	From, To netip.AddrPort

	s    *WGStack
	r    *tcp.ForwarderRequest
	ctx  context.Context
	mu   sync.Mutex
	done bool
	// cut is set, under the stack's mu, by a CloseFrom that found the
	// request held: an Accept already past its decision must not open
	// the connection after all.
	cut bool
	// slot says the request holds one of its phone's PhoneConns, under
	// the stack's mu. An accepted connection takes it over.
	slot bool
}

// Context ends when the stack closes, or after the hold limit. The
// connection is reset then, unless it was decided already. Anything the
// callback waits on while it decides should end with it.
func (q *WGRequest) Context() context.Context { return q.ctx }

func (s *WGStack) forward(r *tcp.ForwarderRequest) {
	s.busy.Add(1)
	defer s.busy.Add(-1)
	id := r.ID()
	ctx, cancel := context.WithTimeout(s.ctx, s.cfg.HoldLimit)
	defer cancel()
	req := &WGRequest{
		From: netip.AddrPortFrom(netip.AddrFrom4(id.RemoteAddress.As4()), id.RemotePort),
		To:   netip.AddrPortFrom(netip.AddrFrom4(id.LocalAddress.As4()), id.LocalPort),
		s:    s,
		r:    r,
		ctx:  ctx,
	}
	defer req.Reset()
	if s.cfg.TCP == nil || !s.asked(req.To.Addr()) {
		return
	}
	from := req.From.Addr()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.refused[from] {
		s.mu.Unlock()
		s.logRefused(from, "wireguard: reset %s → %s: the phone was removed, or has a new key", req.From, req.To)
		return
	}
	// The phone's limits count held requests as well as open
	// connections: a phone could otherwise hold up to wgHandshakes of
	// them for the hold limit each.
	if n := s.cfg.PhoneConns; n > 0 && s.perPhone[from] >= n {
		s.mu.Unlock()
		s.logRefused(from, "wireguard: reset %s → %s: the phone holds %d connections, its limit", req.From, req.To, n)
		return
	}
	if !s.rate.take(from, time.Now()) {
		s.mu.Unlock()
		s.logRefused(from, "wireguard: reset %s → %s: the phone opens more than %g connections a second", req.From, req.To, s.cfg.PhoneRate)
		return
	}
	s.held[req] = struct{}{}
	s.perPhone[from]++
	req.slot = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.held, req)
		if req.slot {
			req.slot = false
			s.unslotLocked(from)
		}
		s.mu.Unlock()
	}()
	// A held request ends with its context, even while the callback is
	// still busy.
	stop := context.AfterFunc(ctx, req.Reset)
	defer stop()
	s.cfg.TCP(req)
}

// asked reports whether TCP is asked about a connection to a: one in Range
// or Also.
func (s *WGStack) asked(a netip.Addr) bool {
	return s.cfg.Range.Contains(a) || slices.ContainsFunc(s.cfg.Also, func(p netip.Prefix) bool { return p.Contains(a) })
}

// decide marks the request decided, false when it already was.
// unslotLocked gives back one of from's PhoneConns.
func (s *WGStack) unslotLocked(from netip.Addr) {
	if s.perPhone[from]--; s.perPhone[from] <= 0 {
		delete(s.perPhone, from)
	}
}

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
// when done: its share of the limits is held until then. At the limits,
// the phone gets a reset instead, the log says so, and the error is
// ErrWGOverCap. On a closed stack the error is net.ErrClosed.
func (q *WGRequest) Accept() (net.Conn, error) {
	s := q.s
	if s.isClosed() {
		q.Reset()
		return nil, net.ErrClosed
	}
	if !q.decide() {
		return nil, errors.New("wireguard stack: connection already decided")
	}
	// The handshake comes first, so a SYN never followed by an ACK holds
	// none of the limits while it waits.
	var wq waiter.Queue
	ep, terr := q.r.CreateEndpoint(&wq)
	q.r.Complete(terr != nil)
	if terr != nil {
		return nil, fmt.Errorf("wireguard stack: %s → %s: %v", q.From, q.To, terr)
	}
	c := &wgConn{TCPConn: gonet.NewTCPConn(&wq, ep), ep: ep, s: s, from: q.From.Addr()}
	if s.beforeAdmit != nil {
		s.beforeAdmit()
	}
	buf, err := s.admit(c, q)
	if err != nil {
		ep.Abort()
		if errors.Is(err, ErrWGOverCap) {
			s.logRefused(q.From.Addr(), "wireguard: reset %s → %s: phone connections are at their limit of %d, or of %d KiB of buffers",
				q.From, q.To, s.cfg.MaxConns, s.cfg.SharedBuffer>>10)
		}
		return nil, err
	}
	tuneWG(ep, buf)
	return c, nil
}

// tuneWG sets an accepted connection's buffers, each way, and its
// keepalive.
func tuneWG(ep tcpip.Endpoint, buf int) {
	so := ep.SocketOptions()
	so.SetSendBufferSize(int64(buf), true)
	so.SetReceiveBufferSize(int64(buf), true)
	so.SetKeepAlive(true)
	idle := tcpip.KeepaliveIdleOption(wgKeepIdle)
	every := tcpip.KeepaliveIntervalOption(wgKeepInterval)
	user := tcpip.TCPUserTimeoutOption(wgUserTimeout)
	_ = ep.SetSockOpt(&idle)
	_ = ep.SetSockOpt(&every)
	_ = ep.SetSockOpt(&user)
	_ = ep.SetSockOptInt(tcpip.KeepaliveCountOption, wgKeepCount)
}

// connCost is what a connection with buf each way holds of the cap.
func connCost(buf int) int64 { return 2*int64(buf) + WGConnOverhead }

// admit takes c into the stack's limits and returns its buffer each way:
// the big tier while that still leaves room for every other connection
// MaxConns allows at the small tier, else the small tier. A request a
// CloseFrom cut while it was being accepted is refused with errWGCut.
func (s *WGStack) admit(c *wgConn, q *WGRequest) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, net.ErrClosed
	}
	if q.cut {
		return 0, errWGCut
	}
	small := connCost(WGSmallConnBuffer)
	if len(s.conns) >= s.cfg.MaxConns || s.reserved+small > s.cfg.SharedBuffer {
		return 0, ErrWGOverCap
	}
	buf, cost := WGSmallConnBuffer, small
	rest := int64(s.cfg.MaxConns-len(s.conns)-1) * small
	mayBig := s.cfg.PhoneBigConns == 0 || s.bigs[c.from] < s.cfg.PhoneBigConns
	if big := connCost(s.cfg.ConnBuffer); mayBig && s.reserved+big+rest <= s.cfg.SharedBuffer {
		buf, cost = s.cfg.ConnBuffer, big
		s.bigs[c.from]++
		c.big = true
	}
	s.reserved += cost
	c.cost = cost
	s.conns[c] = struct{}{}
	// The connection takes over the request's place in its phone's
	// count.
	if q.slot {
		q.slot = false
		c.slot = true
	}
	return buf, nil
}

func (s *WGStack) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// logKey is what one refusal line a minute is kept for: a phone's
// address, and why, as the line's format. Not the address it called: a
// phone calls any it likes.
type logKey struct {
	from netip.Addr
	why  string
}

// logRefused logs a refusal, at most once a minute per phone address and
// reason.
func (s *WGStack) logRefused(from netip.Addr, format string, args ...any) {
	now := time.Now()
	k := logKey{from, format}
	s.mu.Lock()
	if t, ok := s.logged[k]; ok && now.Sub(t) < wgLogEvery {
		s.mu.Unlock()
		return
	}
	if len(s.logged) >= 256 {
		for a, t := range s.logged {
			if now.Sub(t) >= wgLogEvery {
				delete(s.logged, a)
			}
		}
	}
	s.logged[k] = now
	s.mu.Unlock()
	s.cfg.Logf(format, args...)
}

// wgConn is an accepted connection. Closing it gives back its share of
// the limits.
type wgConn struct {
	*gonet.TCPConn
	ep   tcpip.Endpoint
	s    *WGStack
	from netip.Addr
	cost int64
	// slot says it holds one of its phone's PhoneConns, under the
	// stack's mu.
	slot bool
	// big says it has the big tier's buffers.
	big  bool
	once sync.Once
}

func (c *wgConn) Close() error {
	err := c.TCPConn.Close()
	c.release()
	return err
}

// release gives back c's share of the limits, once.
func (c *wgConn) release() {
	c.once.Do(func() {
		c.s.mu.Lock()
		delete(c.s.conns, c)
		c.s.reserved -= c.cost
		if c.big {
			if c.s.bigs[c.from]--; c.s.bigs[c.from] <= 0 {
				delete(c.s.bigs, c.from)
			}
		}
		if c.slot {
			c.slot = false
			c.s.unslotLocked(c.from)
		}
		c.s.mu.Unlock()
	})
}

// Live is how many accepted connections are open.
func (s *WGStack) Live() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

// Refuse resets every new connection from a phone at one of addrs, until
// RefuseNone.
func (s *WGStack) Refuse(addrs ...netip.Addr) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused == nil {
		s.refused = map[netip.Addr]bool{}
	}
	for _, a := range addrs {
		s.refused[a] = true
	}
}

// RefuseNone takes new connections from every phone again.
func (s *WGStack) RefuseNone() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.refused)
}

// CloseFrom closes every connection from a phone at one of addrs, and
// resets every request of its still waiting, as when the phone leaves
// the roster. It returns how many connections it closed.
func (s *WGStack) CloseFrom(addrs ...netip.Addr) int {
	if len(addrs) == 0 {
		return 0
	}
	s.mu.Lock()
	var conns []*wgConn
	for c := range s.conns {
		if slices.Contains(addrs, c.from) {
			conns = append(conns, c)
		}
	}
	var reqs []*WGRequest
	for q := range s.held {
		if slices.Contains(addrs, q.From.Addr()) {
			// Decided ones too: an Accept between its handshake and
			// admit is in neither list yet, and admit refuses it now.
			q.cut = true
			reqs = append(reqs, q)
		}
	}
	s.mu.Unlock()
	for _, q := range reqs {
		q.Reset()
	}
	for _, c := range conns {
		// Abort sends the phone a reset, so it learns at once.
		c.ep.Abort()
		_ = c.Close()
	}
	return len(conns)
}

func (s *WGStack) serveDNS(c *gonet.UDPConn) {
	slots := make(chan struct{}, wgDNSAtOnce)
	// One byte more than the largest query passed, to see a larger one.
	buf := make([]byte, wgDNSMax+1)
	// Hooks still running, past their timeout included: a hook that
	// ignores its ctx keeps its goroutine, so queries are dropped while
	// too many are.
	var running atomic.Int32
	for {
		n, from, err := c.ReadFrom(buf)
		if err != nil {
			return
		}
		ua, ok := from.(*net.UDPAddr)
		if !ok || n > wgDNSMax || running.Load() >= 4*wgDNSAtOnce {
			continue
		}
		// A wgtest peer reaches only the relay's test page: never the
		// phones' names (#412 keeps this).
		if wgTestRange.Contains(ua.AddrPort().Addr().Unmap()) {
			continue
		}
		s.mu.Lock()
		within := s.dnsRate.take(ua.AddrPort().Addr().Unmap(), time.Now())
		s.mu.Unlock()
		if !within {
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			continue
		}
		hook := s.dnsHook.Load()
		if hook == nil {
			<-slots
			continue
		}
		q := append([]byte(nil), buf[:n]...)
		s.busy.Add(1)
		go func() {
			defer s.busy.Add(-1)
			defer func() { <-slots }()
			ctx, cancel := context.WithTimeout(s.ctx, wgDNSTimeout)
			defer cancel()
			// The hook runs apart, so one that ignores ctx frees its slot
			// at the timeout all the same.
			answer := make(chan []byte, 1)
			running.Add(1)
			go func() {
				defer running.Add(-1)
				answer <- (*hook)(ctx, ua.AddrPort(), q)
			}()
			select {
			case reply := <-answer:
				if len(reply) > 0 && len(reply) <= wgDNSMax {
					_, _ = c.WriteTo(reply, ua)
				}
			case <-ctx.Done():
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
		if f := s.beforeRead.Load(); f != nil {
			(*f)()
		}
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
	s.cancel()
	conns := make([]*wgConn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
	s.mu.Lock()
	if s.dns != nil {
		_ = s.dns.Close()
		s.dns = nil
	}
	s.mu.Unlock()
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

// buckets are token buckets by phone address: rate a second, up to
// burst. A zero rate takes everything.
type buckets struct {
	rate, burst float64
	at          map[netip.Addr]bucket
}

type bucket struct {
	tokens float64
	last   time.Time
}

// mostBuckets is how many phone addresses the buckets keep before full
// ones are let go. A full bucket is the same as none.
const mostBuckets = 1024

// take spends one token of from's bucket, false when it has none. The
// caller holds the stack's mu.
func (b *buckets) take(from netip.Addr, now time.Time) bool {
	if b.rate <= 0 {
		return true
	}
	k, ok := b.at[from]
	if !ok {
		k = bucket{tokens: b.burst, last: now}
	}
	k.tokens = min(b.burst, k.tokens+now.Sub(k.last).Seconds()*b.rate)
	k.last = now
	if k.tokens < 1 {
		b.at[from] = k
		return false
	}
	k.tokens--
	if len(b.at) >= mostBuckets {
		full := time.Duration(b.burst / b.rate * float64(time.Second))
		for a, o := range b.at {
			if now.Sub(o.last) >= full {
				delete(b.at, a)
			}
		}
	}
	b.at[from] = k
	return true
}
