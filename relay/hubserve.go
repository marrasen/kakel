//go:build !js

package relay

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
)

// The hub's side of QUIC (hubdoor.go, hubsocket.go): a listener whose
// connections are the streams of the kakels' QUIC connections, served as
// the ones over TCP are.

const (
	// mostHubConns is how many QUIC connections the hub holds, and
	// mostHubConnsPer how many of them one key: a window and a few
	// programs beside it, each with one for typing and one for copies.
	mostHubConns    = 256
	mostHubConnsPer = 8
	// mostHubStreamsPer is how many streams one key holds over all its
	// connections, so no kakel takes all of mostConns.
	mostHubStreamsPer = 1024
	// mostShaking is how many handshakes may be unfinished before QUIC
	// has a caller show first that it is at the address it calls from.
	mostShaking = 32
	// knockLasts is how long the first datagrams of one caller are let in
	// once its first was.
	knockLasts = 15 * time.Second
	// hubCloseWithin is how long saying goodbye to the kakels may take.
	hubCloseWithin = 3 * time.Second
)

// hub is a network relay's QUIC, beside its WireGuard.
type hub struct {
	s    *NetworkServer
	wg   *relayWG
	bind *hubBind
	addr *net.UDPAddr
	tr   *quic.Transport
	ln   *quic.Listener
	// streams are the kakels' streams, for Accept.
	streams chan net.Conn
	done    chan struct{}
	once    sync.Once
	// reopen is told why the socket is to be opened anew.
	reopen chan error

	mu sync.Mutex
	// conns are the connections by key, oldest first, and total how many.
	conns map[string][]*hubConn
	total int
	// shaking is how many handshakes are unfinished.
	shaking int
}

// hubConn is one kakel's QUIC connection.
type hubConn struct {
	c     *quic.Conn
	key   ed25519.PublicKey
	since time.Time
	// streams is how many it holds. The hub's mu guards it.
	streams int
	// in says the key was one of the network's, or of an open invite. It
	// is cut once it no longer is. The server's mu guards it.
	in bool
}

// StartHub runs WireGuard for phones on listen, as StartWireGuard does,
// and QUIC for kakels beside it on the same UDP port. door is the door key
// (DoorKeyBytes long): a datagram made without it gets no answer. It
// returns where it listens, with the port it bound.
func (s *NetworkServer) StartHub(listen string, door []byte) (netip.AddrPort, error) {
	d, err := newHubDoor(door)
	if err != nil {
		return netip.AddrPort{}, err
	}
	return s.startWireGuard(listen, d)
}

// newHub starts QUIC on bind, which WireGuard w has opened. secret is
// WireGuard's private key.
func newHub(s *NetworkServer, w *relayWG, bind *hubBind, at netip.AddrPort, secret []byte) (*hub, error) {
	h := &hub{s: s, wg: w, bind: bind, addr: net.UDPAddrFromAddrPort(at), streams: make(chan net.Conn), done: make(chan struct{}),
		reopen: make(chan error, 1), conns: map[string][]*hubConn{}}
	// A hub that lost its memory answers a connection it doesn't know with
	// a token made from this key, so the kakel sees at once that it has to
	// connect again. It is made from WireGuard's key, as that one stays
	// when the hub's certificate is replaced.
	reset := quic.StatelessResetKey(derived(secret, "kakel hub: stateless reset"))
	h.tr = &quic.Transport{Conn: newHubSide(bind, h.addr), ConnectionIDLength: 8, StatelessResetKey: &reset,
		DisableVersionNegotiationPackets: true, VerifySourceAddress: h.crowded, ConnContext: h.shake}
	cfg := hubConfig(hubStreamMost)
	cfg.MaxIncomingStreams = mostHubStreams
	ln, err := h.tr.Listen(h.tls(), cfg)
	if err != nil {
		return nil, err
	}
	h.ln = ln
	bind.use.Store(h)
	go h.accept()
	go h.mend()
	return h, nil
}

// tls is QUIC's TLS at the hub: the certificate the hello asks for, or
// the relay's own, and the keys let in that are over TCP.
func (h *hub) tls() *tls.Config {
	base := kakelsOnly(h.s.lets)
	base.NextProtos = []string{hubProto}
	base.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		cfg := base.Clone()
		cfg.GetConfigForClient = nil
		cfg.Certificates = []tls.Certificate{*h.s.certAsked(func(pin []byte) bool {
			return h.bind.door.asksFor(hello.ServerName, pin)
		})}
		return cfg, nil
	}
	return base
}

// shakingKey keeps a handshake's end in its connection's context.
type shakingKey struct{}

// shake counts a handshake until it is finished or given up on.
func (h *hub) shake(ctx context.Context, _ *quic.ClientInfo) (context.Context, error) {
	h.mu.Lock()
	h.shaking++
	h.mu.Unlock()
	over := sync.OnceFunc(func() {
		h.mu.Lock()
		h.shaking--
		h.mu.Unlock()
	})
	context.AfterFunc(ctx, over)
	return context.WithValue(ctx, shakingKey{}, over), nil
}

// crowded reports whether a caller first has to show it is at the address
// it calls from.
func (h *hub) crowded(net.Addr) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.shaking >= mostShaking
}

// room reports whether p's first datagram is let in: there is room for one
// more connection, or p is making one. One that isn't gets no answer.
func (h *hub) room(p *hubPeer) bool {
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	if now.Before(p.knocks) {
		return true
	}
	if h.total+h.shaking >= mostHubConns {
		return false
	}
	p.knocks = now.Add(knockLasts)
	return true
}

// broke has the socket opened anew.
func (h *hub) broke(err error) {
	select {
	case h.reopen <- err:
	default:
	}
}

// accept takes the kakels' connections until the hub closes.
func (h *hub) accept() {
	for {
		c, err := h.ln.Accept(context.Background())
		if err != nil {
			return
		}
		if over, ok := c.Context().Value(shakingKey{}).(func()); ok {
			over()
		}
		go h.serve(c)
	}
}

// serve hands out the streams of c until it ends.
func (h *hub) serve(c *quic.Conn) {
	certs := c.ConnectionState().TLS.PeerCertificates
	if len(certs) == 0 {
		_ = c.CloseWithError(hubCut, "")
		return
	}
	key, _ := certs[0].PublicKey.(ed25519.PublicKey)
	hc := &hubConn{c: c, key: key, since: time.Now()}
	if why := h.add(hc); why != "" {
		h.s.logf("network relay: QUIC from %s turned away: %s", c.RemoteAddr(), why)
		_ = c.CloseWithError(hubFull, why)
		return
	}
	defer h.drop(hc)
	h.s.hubConnIn(hc)
	remote := func() net.Addr {
		if p, ok := c.RemoteAddr().(*hubPeer); ok {
			return p.addr
		}
		return c.RemoteAddr()
	}
	for {
		st, err := c.AcceptStream(context.Background())
		if err != nil {
			return
		}
		if !h.stream(hc) {
			st.CancelRead(hubDone)
			st.CancelWrite(hubDone)
			continue
		}
		s := newHubStream(st, func() net.Addr { return h.addr }, remote, func() { h.streamGone(hc) })
		select {
		case h.streams <- s:
		case <-h.done:
			_ = s.Close()
			return
		}
	}
}

// add keeps hc, or says why not. A key with as many as it may have loses
// the oldest one with nothing on it.
func (h *hub) add(hc *hubConn) string {
	k := string(hc.key)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.total >= mostHubConns {
		return fmt.Sprintf("the hub holds %d connections already", mostHubConns)
	}
	if len(h.conns[k]) >= mostHubConnsPer {
		var idle *hubConn
		for _, o := range h.conns[k] {
			if o.streams == 0 && time.Since(o.since) > hubShake {
				idle = o
				break
			}
		}
		if idle == nil {
			return fmt.Sprintf("this kakel has %d connections to the hub already", mostHubConnsPer)
		}
		h.dropLocked(idle)
		go func() { _ = idle.c.CloseWithError(hubBye, "") }()
	}
	h.conns[k] = append(h.conns[k], hc)
	h.total++
	return ""
}

// drop forgets hc.
func (h *hub) drop(hc *hubConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.dropLocked(hc)
}

func (h *hub) dropLocked(hc *hubConn) {
	k := string(hc.key)
	for i, o := range h.conns[k] {
		if o == hc {
			h.conns[k] = append(h.conns[k][:i:i], h.conns[k][i+1:]...)
			h.total--
			break
		}
	}
	if len(h.conns[k]) == 0 {
		delete(h.conns, k)
	}
}

// stream counts one more stream on hc, when its key may have one.
func (h *hub) stream(hc *hubConn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, o := range h.conns[string(hc.key)] {
		n += o.streams
	}
	if n >= mostHubStreamsPer {
		return false
	}
	hc.streams++
	return true
}

func (h *hub) streamGone(hc *hubConn) {
	h.mu.Lock()
	hc.streams--
	h.mu.Unlock()
}

// all are the connections held.
func (h *hub) all() []*hubConn {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []*hubConn
	for _, cs := range h.conns {
		out = append(out, cs...)
	}
	return out
}

// hubConnIn notes whether hc's key is one of the network's now.
func (s *NetworkServer) hubConnIn(hc *hubConn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, hc.in = s.whoLocked(hc.key, time.Now())
}

// cutHubLocked closes the QUIC connections of the keys let in no more.
// One whose control socket is sent the proof of its removal has
// proofWithin to take it first. A key refused already when it came is
// left: it may be asking why.
func (s *NetworkServer) cutHubLocked(now time.Time) {
	if s.wg == nil || s.wg.hub == nil {
		return
	}
	for _, hc := range s.wg.hub.all() {
		if _, ok := s.whoLocked(hc.key, now); ok || !hc.in {
			continue
		}
		hc.in = false
		wait := time.Duration(0)
		for lc := range s.live {
			if lc.control && lc.key.Equal(hc.key) {
				wait = proofWithin
			}
		}
		time.AfterFunc(wait, func() { _ = hc.c.CloseWithError(hubCut, "") })
	}
}

// mend opens the shared socket anew each time receiving on it fails for
// good. WireGuard's sessions and QUIC's connections go on over the new
// one.
func (h *hub) mend() {
	for {
		select {
		case <-h.done:
			return
		case err := <-h.reopen:
			h.s.logf("network relay: UDP %s: receiving failed: %v; opening the port again", h.addr, err)
		}
		for try := 0; ; try++ {
			err := h.wg.ipcSet(fmt.Sprintf("listen_port=%d\n", h.addr.Port))
			if err == nil {
				h.s.logf("network relay: UDP %s: open again", h.addr)
				break
			}
			if try == 0 {
				h.s.logf("network relay: UDP %s: can't open the port again yet: %v", h.addr, err)
			}
			select {
			case <-h.done:
				return
			case <-time.After(tryAgainAfter[min(try, len(tryAgainAfter)-1)]):
			}
		}
	}
}

// Accept, Close and Addr make the hub the listener NetworkServer.Serve
// takes.
func (h *hub) Accept() (net.Conn, error) {
	select {
	case c := <-h.streams:
		return c, nil
	case <-h.done:
		return nil, net.ErrClosed
	}
}

func (h *hub) Addr() net.Addr { return h.addr }

// Close says goodbye to the kakels, so they try again at once, and stops
// QUIC. WireGuard goes on.
func (h *hub) Close() error {
	h.once.Do(func() {
		close(h.done)
		over := make(chan struct{})
		go func() {
			defer close(over)
			var wg sync.WaitGroup
			for _, hc := range h.all() {
				wg.Go(func() { _ = hc.c.CloseWithError(hubBye, "the hub stopped") })
			}
			wg.Wait()
			_ = h.tr.Close()
		}()
		select {
		case <-over:
		case <-time.After(hubCloseWithin):
			h.s.logf("network relay: QUIC was slow to stop")
		}
	})
	return nil
}

// run serves the hub's streams as the relay's other connections.
func (h *hub) run() {
	if err := h.s.Serve(h); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
		h.s.logf("network relay: QUIC stopped: %v", err)
	}
}
