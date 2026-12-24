//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"

	"github.com/marrasen/kakel/network"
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
	// mostAskStreams is how many streams a key let in no more holds, which
	// may still ask why, and askWithin how long its connection lasts.
	// QUIC gives every connection the same window, as it is set before the
	// key is known: the streams bound what such a key has under way.
	// mostAsking is how many such connections a key has: two, as a window
	// and a program beside it may both ask, just after both were cut.
	mostAskStreams = 8
	mostAsking     = 2
	askWithin      = 30 * time.Second
	// mostShaking is how many handshakes may be unfinished, and
	// mostShakingPer how many from one place, before QUIC has a caller
	// show first that it is at the address it calls from. So who writes
	// another's address takes no place of theirs.
	mostShaking    = 32
	mostShakingPer = 4
	// mostAsked is how many callers asked to show it are remembered.
	mostAsked = 256
	// mostShown is how many handshakes of callers who have shown that may
	// be unfinished, and mostShownPer how many from one place: more wait
	// their turn. They take none of mostHubConns' places.
	// mostShownSite is how many from one IPv6 /48.
	mostShown     = 256
	mostShownPer  = 12
	mostShownSite = 48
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
	// taken is closed once accept has ended: each connection let in is in
	// conns then.
	taken chan struct{}
	// reopen is told why the socket is to be opened anew.
	reopen chan error

	mu sync.Mutex
	// conns are the connections by key, oldest first, and total how many.
	conns map[string][]*hubConn
	total int
	// shaking are the unfinished handshakes, all of them and by place, and
	// callers how many each address has. sites are those of callers who
	// have shown where they are, by IPv6 /48.
	shaking unfinished
	places  map[netip.Addr]*unfinished
	sites   map[netip.Addr]int
	callers map[string]int
	// asked are the callers asked to show where they are, and when: they
	// stay asked for hubShake.
	asked map[string]time.Time
	// askWithin is the constant, shorter in a test.
	askWithin time.Duration
}

// unfinished counts handshakes: of callers who have shown that they are at
// the address they call from, and of others.
type unfinished struct{ shown, others int }

func (u *unfinished) add(shown bool, by int) {
	if shown {
		u.shown += by
	} else {
		u.others += by
	}
}

// hubConn is one kakel's QUIC connection.
type hubConn struct {
	c     *quic.Conn
	key   ed25519.PublicKey
	since time.Time
	// streams is how many it holds. The hub's mu guards it.
	streams int
	// in says the key was one of the network's, or of an open invite, when
	// last looked. It is cut once it no longer is. It is set under the
	// server's mu.
	in atomic.Bool
	// asks says the key was let in no more already when it came. The hub's
	// mu guards it.
	asks bool
	// quiet says the kakel's beat is overdue, and it didn't answer the hub
	// asking either (watchQuiet).
	quiet atomic.Bool
}

// A kakel's connection that the hub has heard nothing on for hubAskAfter, as
// its beat (hubBeat) is overdue, is asked whether it is there, each
// hubBeatAgain. One that answers none of hubAsks is quiet: the others are told
// that it is offline, as by now it is switched off, asleep or cut off. It stays
// until hubIdle, as before, and is online again once it is heard.
// Tests shorten hubAskAfter.
var hubAskAfter = waitOf(hubBeat + 3*hubBeatAgain)

const hubAsks = 3

// watchQuiet looks whether hc goes quiet, or is heard again, until it ends.
func (h *hub) watchQuiet(hc *hubConn) {
	id := network.DeviceID(hc.key)
	heard, at := hc.c.ConnectionStats().PacketsReceived, time.Now()
	t := time.NewTicker(hubBeatAgain)
	defer t.Stop()
	defer h.quietChanged(hc.key, id)
	for {
		select {
		case <-hc.c.Context().Done():
			return
		case <-t.C:
		}
		now := time.Now()
		if n := hc.c.ConnectionStats().PacketsReceived; n != heard {
			heard, at = n, now
			if hc.quiet.Swap(false) {
				h.quietChanged(hc.key, id)
			}
			continue
		}
		switch silent := now.Sub(at); {
		case silent >= hubAskAfter.get()+hubAsks*hubBeatAgain:
			if !hc.quiet.Swap(true) {
				h.quietChanged(hc.key, id)
			}
		case silent >= hubAskAfter.get():
			// Its answer is heard as above.
			_ = hc.c.SendDatagram(make([]byte, 32))
		}
	}
}

// quietChanged has the others told who is online, once each connection of the
// kakel with key, whose ID is id, is quiet, or one is heard again.
func (h *hub) quietChanged(key ed25519.PublicKey, id string) {
	h.mu.Lock()
	cs := h.conns[string(key)]
	quiet := len(cs) > 0
	for _, c := range cs {
		quiet = quiet && c.quiet.Load()
	}
	h.mu.Unlock()
	h.s.setQuiet(id, quiet)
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

// SetHubHosts gives the relay's public names, -network-host, which the
// wireguard door hands an admin kakel for the roster.
func (s *NetworkServer) SetHubHosts(hosts []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hubHosts = slices.Clone(hosts)
}

// DoorKey is the door key the relay's hub knocks with now, and nil when
// it runs no hub.
func (s *NetworkServer) DoorKey() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wg == nil || s.wg.hub == nil {
		return nil
	}
	return bytes.Clone(s.wg.hub.bind.door.Load().key)
}

// followDoorLocked has the hub take the network's door key, which newest
// holds, in place of its own: a relay on a server has one of its own
// until a roster names the network's. It is kept in DoorKeyFile for the
// next start. The kakels of the network knock with the roster's, so none
// was let in with the one let go.
func (s *NetworkServer) followDoorLocked(newest *network.Roster) {
	if newest == nil || len(newest.DoorKey) != DoorKeyBytes || s.wg == nil || s.wg.hub == nil {
		return
	}
	b := s.wg.hub.bind
	if bytes.Equal(b.door.Load().key, newest.DoorKey) {
		return
	}
	d, err := newHubDoor(bytes.Clone(newest.DoorKey))
	if err != nil {
		return
	}
	if err := writeWhole(filepath.Join(s.dir, DoorKeyFile), []byte(base64.StdEncoding.EncodeToString(d.key)+"\n")); err != nil {
		s.logf("hub: QUIC: keep the network's door key: %v; the hub takes it again from the roster at its next start", err)
	}
	b.change(d)
	s.logf("hub: QUIC: the roster holds the network's door key, and the hub knocks with it in place of its own")
}

// newHub starts QUIC on bind, which WireGuard w has opened. secret is
// WireGuard's private key.
func newHub(s *NetworkServer, w *relayWG, bind *hubBind, at netip.AddrPort, secret []byte) (*hub, error) {
	h := &hub{s: s, wg: w, bind: bind, addr: net.UDPAddrFromAddrPort(at), streams: make(chan net.Conn), done: make(chan struct{}), taken: make(chan struct{}),
		reopen: make(chan error, 1), conns: map[string][]*hubConn{}, places: map[netip.Addr]*unfinished{}, sites: map[netip.Addr]int{}, callers: map[string]int{}, asked: map[string]time.Time{}, askWithin: askWithin}
	// A hub that lost its memory answers a connection it doesn't know with
	// a token made from this key, so the kakel sees at once that it has to
	// connect again. It is made from WireGuard's key, as that one stays
	// when the hub's certificate is replaced.
	reset := quic.StatelessResetKey(derived(secret, "kakel hub: stateless reset"))
	h.tr = &quic.Transport{Conn: newHubSide(bind, h.addr), ConnectionIDLength: 8, StatelessResetKey: &reset,
		DisableVersionNegotiationPackets: true, VerifySourceAddress: h.crowded, ConnContext: h.shake}
	cfg := hubConfig(hubStreamMost)
	cfg.MaxIncomingStreams = mostHubStreams
	// For the one that hearCalled takes.
	cfg.MaxIncomingUniStreams = 1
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
			return h.bind.door.Load().asksFor(hello.ServerName, pin)
		})}
		return cfg, nil
	}
	return base
}

// shakingKey keeps a handshake's end in its connection's context.
type shakingKey struct{}

// errCrowded has QUIC refuse a connection.
var errCrowded = errors.New("too many unfinished handshakes")

// shake counts a handshake until it is finished or given up on, or refuses
// it. room has turned most away before that, in silence; those it let in
// at the same moment are told, and try again (dialHubAs).
func (h *hub) shake(ctx context.Context, who *quic.ClientInfo) (context.Context, error) {
	p := hubPeerOf(who.RemoteAddr)
	if p == nil {
		return nil, errCrowded
	}
	shown, at := who.AddrVerified, placeOf(p.addr.AddrPort().Addr())
	h.mu.Lock()
	defer h.mu.Unlock()
	// Of the others there is no more than crowded allows: QUIC asks it
	// just before, and makes one connection at a time.
	if shown && !h.mayShakeLocked(at) {
		return nil, errCrowded
	}
	by := h.places[at]
	if by == nil {
		by = &unfinished{}
		h.places[at] = by
	}
	by.add(shown, 1)
	h.shaking.add(shown, 1)
	h.callers[p.name]++
	site, sited := siteOf(at)
	if sited = sited && shown; sited {
		h.sites[site]++
	}
	over := sync.OnceFunc(func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.shaking.add(shown, -1)
		if by.add(shown, -1); *by == (unfinished{}) {
			delete(h.places, at)
		}
		if sited {
			if h.sites[site]--; h.sites[site] == 0 {
				delete(h.sites, site)
			}
		}
		if h.callers[p.name]--; h.callers[p.name] == 0 {
			delete(h.callers, p.name)
		}
	})
	context.AfterFunc(ctx, over)
	return context.WithValue(ctx, shakingKey{}, over), nil
}

// mayShakeLocked reports whether one more caller at the place at, who has
// shown to be there, may start a handshake.
func (h *hub) mayShakeLocked(at netip.Addr) bool {
	if site, ok := siteOf(at); ok && h.sites[site] >= mostShownSite {
		return false
	}
	by := h.places[at]
	return h.shaking.shown < mostShown && (by == nil || by.shown < mostShownPer)
}

// crowded reports whether the caller at a first has to show it is there.
//
// One that was asked to stays asked, also with room again: its hello is of
// two datagrams, which may be sent again too, and it goes on with the answer
// to the first. Let in with a later one, it would leave a second handshake
// here that it knows nothing of, and never ends.
func (h *hub) crowded(a net.Addr) bool {
	p := hubPeerOf(a)
	if p == nil {
		return true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	by := h.places[placeOf(p.addr.AddrPort().Addr())]
	now := time.Now()
	if at, ok := h.asked[p.name]; ok && now.Sub(at) < hubShake {
		return true
	}
	if h.shaking.others < mostShaking && (by == nil || by.others < mostShakingPer) {
		return false
	}
	if len(h.asked) >= mostAsked {
		maps.DeleteFunc(h.asked, func(_ string, at time.Time) bool { return now.Sub(at) >= hubShake })
	}
	if len(h.asked) < mostAsked {
		h.asked[p.name] = now
	}
	return true
}

// room reports whether p's first datagram is let in: there is room for one
// more connection, or p is making one. One that isn't gets no answer.
func (h *hub) room(p *hubPeer) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.callers[p.name] > 0 || h.total < mostHubConns && h.mayShakeLocked(placeOf(p.addr.AddrPort().Addr()))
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
	defer close(h.taken)
	for {
		c, err := h.ln.Accept(context.Background())
		if err != nil {
			return
		}
		if over, ok := c.Context().Value(shakingKey{}).(func()); ok {
			over()
		}
		certs := c.ConnectionState().TLS.PeerCertificates
		if len(certs) == 0 {
			go func() { _ = c.CloseWithError(hubCut, "") }()
			continue
		}
		key, _ := certs[0].PublicKey.(ed25519.PublicKey)
		hc := &hubConn{c: c, key: key, since: time.Now()}
		// Here and not in serve, so Close misses none.
		if why := h.add(hc); why != "" {
			h.s.logf("hub: QUIC from %s turned away: %s", c.RemoteAddr(), why)
			go func() { _ = c.CloseWithError(hubFull, why) }()
			continue
		}
		go h.serve(hc)
	}
}

// serve hands out the streams of hc until it ends.
func (h *hub) serve(hc *hubConn) {
	c, key := hc.c, hc.key
	in := h.s.hubConnIn(hc)
	defer func() {
		h.drop(hc)
		if in {
			// The quiet one gone, those left may be heard.
			h.quietChanged(key, network.DeviceID(key))
		}
	}()
	if in {
		// Heard over a new connection, as on another network, it is online
		// again at once, while an old one goes quiet until hubIdle.
		h.quietChanged(key, network.DeviceID(key))
		go h.watchQuiet(hc)
		go h.s.hearCalled(c, h.s.sawFrom(c.RemoteAddr(), key))
		go h.s.watchMoves(c.RemoteAddr, key, c.Context().Done())
	} else {
		// One removed may knock to ask why. It didn't come in.
		defer h.asking(hc).Stop()
	}
	remote := func() net.Addr {
		if p := hubPeerOf(c.RemoteAddr()); p != nil {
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
			// hc stays in conns, for Close to say goodbye to.
			_ = s.Close()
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

// asking makes hc, whose key is let in no more, one of the mostAsking
// connections it has to ask why, and ends it after askWithin unless the key
// is let in again.
func (h *hub) asking(hc *hubConn) *time.Timer {
	h.mu.Lock()
	defer h.mu.Unlock()
	hc.asks = true
	n := 0
	for _, o := range slices.Backward(slices.Clone(h.conns[string(hc.key)])) {
		// One that is being cut first takes the proof of its removal.
		if !o.asks || o.in.Load() {
			continue
		}
		// The newest stay.
		if n++; n > mostAsking {
			h.dropLocked(o)
			go func() { _ = o.c.CloseWithError(hubBye, "") }()
		}
	}
	return time.AfterFunc(h.askWithin, func() {
		if !h.s.hubConnIn(hc) {
			_ = hc.c.CloseWithError(hubCut, "")
		}
	})
}

// stream counts one more stream on hc, when its key may have one.
func (h *hub) stream(hc *hubConn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !hc.in.Load() && hc.streams >= mostAskStreams {
		return false
	}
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

// movedTo reports whether a connection held has moved to c: QUIC moves one
// only for a datagram that nobody but its kakel can have made.
func (h *hub) movedTo(c *hubCame) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, cs := range h.conns {
		for _, hc := range cs {
			if hc.c.RemoteAddr() == net.Addr(c) {
				return true
			}
		}
	}
	return false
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

// hubConnIn notes whether hc's key is one of the network's now, and
// reports it.
func (s *NetworkServer) hubConnIn(hc *hubConn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.whoLocked(hc.key, time.Now())
	hc.in.Store(ok)
	return ok
}

// cutHubLocked closes the QUIC connections of the keys let in no more.
// One whose control socket is sent the proof of its removal, or that used
// the recovery code, has proofWithin to take the answer first. A key refused already when it came is
// left: it may be asking why, and has askWithin for it (hub.asking).
func (s *NetworkServer) cutHubLocked(now time.Time) {
	if s.wg == nil || s.wg.hub == nil {
		return
	}
	for _, hc := range s.wg.hub.all() {
		if _, ok := s.whoLocked(hc.key, now); ok {
			hc.in.Store(true)
			continue
		}
		if !hc.in.Swap(false) {
			continue
		}
		wait := time.Duration(0)
		for lc := range s.live {
			if (lc.control || lc.recovery) && lc.key.Equal(hc.key) {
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
			h.s.logf("hub: UDP %s: receiving failed: %v; opening the port again", h.addr, err)
		}
		for try := 0; ; try++ {
			err := h.wg.ipcSet(fmt.Sprintf("listen_port=%d\n", h.addr.Port))
			if err == nil {
				h.s.logf("hub: UDP %s: open again", h.addr)
				break
			}
			if try == 0 {
				h.s.logf("hub: UDP %s: can't open the port again yet: %v", h.addr, err)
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
			// Those let in this moment are told too: QUIC drops without a
			// word whoever is left as it stops, who would wait hubIdle.
			_ = h.ln.Close()
			<-h.taken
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
			h.s.logf("hub: QUIC was slow to stop")
		}
	})
	return nil
}

// run serves the hub's streams as the relay's other connections.
func (h *hub) run() {
	if err := h.s.Serve(h); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
		h.s.logf("hub: QUIC stopped: %v", err)
	}
}
