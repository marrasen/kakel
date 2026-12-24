//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"net"
	"net/http/httptrace"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/quic-go/quic-go"
)

// The kakel's side of QUIC (hubdoor.go, hubserve.go).

const (
	// hubKeep is how long a connection with nothing on it is kept.
	hubKeep = time.Minute
	// hubStale is how long the hub has been silent when its connection is
	// given up for a new one. It answers each hubBeat, so this one is dead,
	// as after the computer slept.
	hubStale = hubBeat + 5*time.Second
	// hubDialWithin is how long one try for a connection may take.
	hubDialWithin = 12 * time.Second
	// hubNext is how long after one of the hub's addresses the next is
	// tried beside it.
	hubNext = 250 * time.Millisecond
	// hubBusyWait is how long a kakel waits about before it calls a hub
	// again that was busy.
	hubBusyWait = 300 * time.Millisecond
	// mostHubAddrs is how many addresses of one name are tried.
	mostHubAddrs = 8
	// reopenEvery is how often a socket that fails is opened anew.
	reopenEvery = time.Second
	// hubBuffer is how large the socket's buffers are asked to be.
	hubBuffer = 7 << 20
)

// HubWay is the way to a network relay over QUIC, on the UDP port it has
// WireGuard on.
type HubWay struct {
	// Addr is the UDP host:port. A name is looked up at each connection
	// made, and its addresses are tried beside each other.
	Addr string
	// Addrs are more UDP host:port of the same hub, tried at once beside
	// Addr: its addresses at home, and its other public names. The first
	// whose certificate is right wins.
	Addrs []string
	// TCP says the relay also takes kakels over TCP, at the client's Addr
	// (with its Dial and Proxy). It is tried TCPAfter after UDP, or at
	// once when UDP fails, and the first of the two whose certificate is
	// right wins.
	TCP bool
	// TCPFirst says TCP won last time: it goes first, and UDP TCPAfter
	// after it.
	TCPFirst bool
	// TCPLast says the relay may still take kakels over TCP at the
	// client's Addr, though the roster says it no longer does: TCP is a
	// last try, TCPLastAfter after UDP or at once when UDP fails. A kakel
	// that was away when TCP was turned off, while UDP doesn't reach the
	// hub from where it is, learns the newer roster that way, as when
	// TCP was turned on again.
	TCPLast bool
	// TCPAt are where TCP is tried for a hub whose client's Addr is
	// made up (network.HubAddress), as host:port, in order: its public
	// names at its port, where it also listens on TCP. Empty, such a hub
	// has no TCP.
	TCPAt []string
	// Won, when not nil, is told which way won each new connection: "udp"
	// or "tcp".
	Won func(way string)
	// Door is the network's door key, DoorKeyBytes long.
	Door []byte
	// Pool holds the connections, shared by all clients that have it. A
	// nil one gives the client a pool of its own.
	Pool *HubPool
}

// TCPAfter is how long after the first way the second is tried beside it.
const TCPAfter = 500 * time.Millisecond

// TCPLastAfter is how long after UDP a last try over TCP starts
// (HubWay.TCPLast), when UDP hasn't failed before.
var TCPLastAfter = 5 * time.Second

// all are the UDP host:port the way tries, each once, Addr first.
func (w *HubWay) all() []string {
	var out []string
	for _, a := range append([]string{w.Addr}, w.Addrs...) {
		if a != "" && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// hubLane is which of a kakel's two connections to a hub a stream goes on.
// QUIC limits what is sent and not yet read over a whole connection, so a
// copy that stands still would stop the typing beside it.
type hubLane int

const (
	// laneTyping is for the control socket, the requests and the windows.
	laneTyping hubLane = iota
	// laneCopies is for file copies and phones.
	laneCopies
)

// HubPool holds a kakel's QUIC connections to hubs: one for control and
// typing and one for copies and phones, for each hub, pin and key. Its
// zero value is ready to use.
type HubPool struct {
	mu    sync.Mutex
	links map[hubKey]*hubLink
	// quiet are told of connections for control that go quiet, or are heard
	// again (WatchQuiet), by number.
	quiet     map[int]func(HubQuiet)
	quietNext int
}

// HubQuiet is a kakel's connection for control to the hub with the
// certificate Pin, as the kakel with the device key Key: its beat went
// unanswered (Quiet), or the hub was heard again.
type HubQuiet struct {
	Pin   []byte
	Key   ed25519.PublicKey
	Quiet bool
}

// WatchQuiet has f told, on a goroutine of its own, each time a connection for
// control goes quiet, or is heard again, until stop. A quiet one isn't closed:
// it may come back, and it ends as before once the hub was silent for hubIdle.
func (p *HubPool) WatchQuiet(f func(HubQuiet)) (stop func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.quiet == nil {
		p.quiet = map[int]func(HubQuiet){}
	}
	n := p.quietNext
	p.quietNext++
	p.quiet[n] = f
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.quiet, n)
	}
}

// saidQuiet tells the watchers that the connection k went quiet, or was heard.
func (p *HubPool) saidQuiet(k hubKey, quiet bool) {
	if k.lane != laneTyping {
		return
	}
	p.mu.Lock()
	fs := slices.Collect(maps.Values(p.quiet))
	p.mu.Unlock()
	q := HubQuiet{Pin: []byte(k.pin), Key: ed25519.PublicKey(k.key), Quiet: quiet}
	for _, f := range fs {
		f(q)
	}
}

// hubKey is which connection it is.
type hubKey struct {
	addr, door, pin, key string
	lane                 hubLane
}

// hubLink is one QUIC connection, or one being made.
type hubLink struct {
	pool *HubPool
	k    hubKey
	// ready is closed once c, sock and at are set, or err.
	ready chan struct{}
	c     *quic.Conn
	sock  *hubSocket
	err   error
	stop  context.CancelFunc
	// users are the streams on it and those waiting for one, and idle
	// closes it once there have been none for hubKeep. The pool's mu
	// guards both.
	users int
	idle  *time.Timer
	// moved is the computer's last move to another network, nil for
	// never: a connection that heard nothing since for hubMovedWait is
	// given up for a new one, which tries every way again.
	moved atomic.Pointer[hubMove]
	// again is the pool's connection for the same hub and lane, as link
	// gives it: this one, or a new one once this one is dead.
	again func() *hubLink
}

// hubMove is a move of the computer to another network, as one connection
// saw it.
type hubMove struct {
	// at is when, in Unix nanoseconds.
	at int64
	// heard is how many datagrams the hub had sent over the sockets before
	// (hubSocket.count). The clock can't say what came since: Windows' reads
	// the same for a while, and what came just before the move would seem
	// to have come after it.
	heard uint64
}

// since reports whether the hub said something over s since m.
func (m *hubMove) since(s *hubSocket) bool {
	return s.count.Load() > m.heard
}

// hubMovedWait is how long a connection has after the computer moved to
// another network to hear from the hub again, before the next stream
// goes over a new one.
const hubMovedWait = time.Second

// Moved says this computer may be on another network now: each connection
// gets a new socket, and goes on over it. One the hub is silent on then, as
// its address was one at home, is ended once another reaches the hub
// (replace).
func (p *HubPool) Moved() {
	for _, l := range p.all() {
		select {
		case <-l.ready:
			if l.err == nil {
				// What came over the socket before says nothing (hear).
				m := &hubMove{heard: l.sock.fresh(), at: time.Now().UnixNano()}
				l.moved.Store(m)
				// Asked at once, so a hub that still answers says so
				// within hubMovedWait.
				_ = l.c.SendDatagram(make([]byte, 32))
				go l.replace(m)
			}
		default:
		}
	}
}

// replace ends l, on which the hub has been silent since the computer moved
// (m), once another connection reaches the hub. Nothing on l would notice
// for hubIdle, and the hub would go on calling this kakel there, its control
// socket, in vain. With no other way to the hub, l may yet come back: it goes
// on.
func (l *hubLink) replace(m *hubMove) {
	for {
		select {
		case <-l.c.Context().Done():
			return
		case <-time.After(hubMovedWait + hubMovedWait/10):
		}
		l.pool.mu.Lock()
		used := l.users > 0
		l.pool.mu.Unlock()
		// Moved again, that move's replace sees to it.
		if !used || l.moved.Load() != m || m.since(l.sock) {
			return
		}
		n := l.again()
		<-n.ready
		over := n != l && n.err == nil && !m.since(l.sock)
		n.release()
		if over {
			// What waits on it for an answer is asked again over n
			// (ErrHubMoved).
			_ = l.c.CloseWithError(hubMoved, "")
			return
		}
	}
}

// Close ends every connection, and the streams on them.
func (p *HubPool) Close() {
	for _, l := range p.all() {
		p.forget(l)
		l.close()
	}
}

// CloseKey ends the connections of the kakel with the device key pub, and the
// streams on them, saying goodbye: the hub tells the others at once that it
// is offline, not once it has been silent for hubIdle.
func (p *HubPool) CloseKey(pub ed25519.PublicKey) {
	for _, l := range p.all() {
		if l.k.key == string(pub) {
			p.forget(l)
			l.close()
		}
	}
}

func (p *HubPool) all() []*hubLink {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]*hubLink, 0, len(p.links))
	for _, l := range p.links {
		out = append(out, l)
	}
	return out
}

// forget has l used for no more streams. Those on it go on.
func (p *HubPool) forget(l *hubLink) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.links[l.k] == l {
		delete(p.links, l.k)
	}
}

// dial opens a stream to the hub way leads to, whose certificate has pin,
// as key, on lane's connection, made when there is none.
func (p *HubPool) dial(ctx context.Context, way *HubWay, pin []byte, key ed25519.PrivateKey, lane hubLane) (net.Conn, error) {
	k := hubKey{addr: strings.Join(way.all(), " "), door: string(way.Door), pin: string(pin), key: string(key.Public().(ed25519.PublicKey)), lane: lane}
	for try := 0; ; try++ {
		l, fresh := p.link(k, way, pin, key)
		select {
		case <-l.ready:
		case <-ctx.Done():
			l.release()
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				// Nothing answered over UDP in all that time: said so, in
				// words, beside the time that ran out.
				return nil, fmt.Errorf("%w (%w)", ErrHubSilent, ctx.Err())
			}
			return nil, ctx.Err()
		}
		if l.err != nil {
			l.release()
			if !fresh && try == 0 && ctx.Err() == nil {
				// It was being made before this call, maybe while the hub was
				// still away, and QUIC asks ever more seldom: one of its own.
				continue
			}
			return nil, l.err
		}
		st, err := l.c.OpenStreamSync(ctx)
		if err == nil {
			if t := httptrace.ContextClientTrace(ctx); t != nil && t.ConnectDone != nil {
				// As net.Dialer tells it: the hub is reached.
				t.ConnectDone("udp", way.Addr, nil)
			}
			return newHubStream(st, l.sock.localAddr, func() net.Addr { return l.sock.to }, l.release), nil
		}
		l.release()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if fresh || try > 0 {
			return nil, hubErr("dial", err)
		}
		// It ended as it was picked: one new one.
		p.forget(l)
	}
}

// link is the connection for k with one more user, and whether it was made
// for this call.
func (p *HubPool) link(k hubKey, way *HubWay, pin []byte, key ed25519.PrivateKey) (*hubLink, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if l := p.links[k]; l != nil && !l.dead() {
		l.users++
		if l.idle != nil {
			l.idle.Stop()
			l.idle = nil
		}
		return l, false
	}
	ctx, stop := context.WithTimeout(context.Background(), hubDialWithin)
	l := &hubLink{pool: p, k: k, ready: make(chan struct{}), users: 1, stop: stop}
	l.again = func() *hubLink {
		n, _ := p.link(k, way, pin, key)
		return n
	}
	if p.links == nil {
		p.links = map[hubKey]*hubLink{}
	}
	p.links[k] = l
	go l.make(ctx, way.all(), way.Door, bytes.Clone(pin), key)
	return l, true
}

// dead reports whether the connection ended, or the hub is silent on it.
func (l *hubLink) dead() bool {
	select {
	case <-l.ready:
	default:
		return false
	}
	if l.err != nil || l.c.Context().Err() != nil || l.sock.silentFor() > hubStale {
		return true
	}
	m := l.moved.Load()
	return m != nil && !m.since(l.sock) && time.Since(time.Unix(0, m.at)) > hubMovedWait
}

// release gives back a user's place.
func (l *hubLink) release() {
	p := l.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if l.users--; l.users > 0 {
		return
	}
	if p.links[l.k] != l {
		// Forgotten already: nobody comes for it any more.
		go l.close()
		return
	}
	l.idle = time.AfterFunc(hubKeep, func() {
		p.mu.Lock()
		unused := l.users == 0
		if unused && p.links[l.k] == l {
			delete(p.links, l.k)
		}
		p.mu.Unlock()
		if unused {
			l.close()
		}
	})
}

// close ends the connection, once it is made.
func (l *hubLink) close() {
	l.stop()
	<-l.ready
	if l.err == nil {
		_ = l.c.CloseWithError(hubBye, "")
	}
}

// make makes the connection.
func (l *hubLink) make(ctx context.Context, addrs []string, doorKey, pin []byte, key ed25519.PrivateKey) {
	defer l.stop()
	l.c, l.sock, l.err = dialHub(ctx, addrs, doorKey, pin, key, l.k.lane)
	if l.err != nil {
		l.pool.forget(l)
		close(l.ready)
		return
	}
	close(l.ready)
	sayCalled(l.c, l.sock.to)
	go hubBeats(l.c, beatEvery.get(), func(quiet bool) { l.pool.saidQuiet(l.k, quiet) })
	<-l.c.Context().Done()
	l.pool.forget(l)
}

// beatEvery is hubBeat. Tests shorten it, while connections of a test
// before may still read it.
var beatEvery = waitOf(hubBeat)

// wait is a wait that tests change while connections read it.
type wait struct{ d atomic.Int64 }

func waitOf(d time.Duration) *wait {
	w := &wait{}
	w.set(d)
	return w
}

func (w *wait) get() time.Duration  { return time.Duration(w.d.Load()) }
func (w *wait) set(d time.Duration) { w.d.Store(int64(d)) }

// dialHub makes a QUIC connection to the hub at addrs: each is looked up,
// and they are tried at once, each of its addresses one hubNext after the
// other, until one shows the right certificate. A stranger at the same
// private address can't answer, and another hub of the network shows
// another certificate.
func dialHub(ctx context.Context, addrs []string, doorKey, pin []byte, key ed25519.PrivateKey, lane hubLane) (*quic.Conn, *hubSocket, error) {
	door, err := newHubDoor(doorKey)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := clientTLS(pin, key)
	if err != nil {
		return nil, nil, err
	}
	// Anybody on the way can read QUIC's hello, so it names no server.
	cfg.ServerName = ""
	cfg.NextProtos = []string{hubProto}
	if len(addrs) == 0 {
		return nil, nil, errors.New("no address for the hub: give its address")
	}
	type made struct {
		c    *quic.Conn
		sock *hubSocket
		err  error
	}
	tries := newHubTries(ctx)
	cfg = tries.quits(cfg)
	got := make(chan made, len(addrs))
	for _, addr := range addrs {
		go func() {
			ats, err := hubAddrs(tries.ctx, addr)
			if err != nil {
				got <- made{err: err}
				return
			}
			c, sock, err := dialHubAll(tries, ats, door, pin, cfg, lane)
			got <- made{c, sock, err}
		}()
	}
	var errs []error
	for range addrs {
		m := <-got
		if m.err == nil {
			left := len(addrs) - len(errs) - 1
			go func() {
				for range left {
					if m := <-got; m.err == nil {
						_ = m.c.CloseWithError(hubBye, "")
					}
				}
			}()
			return m.c, m.sock, nil
		}
		errs = append(errs, m.err)
	}
	tries.stop(nil)
	return nil, nil, worstOf(errs)
}

// hubTries are the tries for one connection, at all of the hub's addresses.
//
// Once one of them is through, the others aren't dropped: the hub would keep a
// place for each of those handshakes until it gives up on it, after hubShake, and
// it has few places for callers from one address (mostShownPer). A kakel that is
// turned away, and asks again, would soon get no answer at all. So they go on
// until they hear the hub, and then tell it that they end.
//
// They aren't cut off after a while either: QUIC drops a handshake it is
// cancelled in without a word, so one that hears the hub late, as over a network
// that loses datagrams, would leave the hub the same place. One that never hears
// it ends when its handshake has heard nothing for hubShake, as the hub's does.
type hubTries struct {
	ctx  context.Context
	stop context.CancelCauseFunc
	// own says that stop follows the caller's context still.
	own func() bool
	// over is closed once one is through.
	over chan struct{}
	once sync.Once
}

func newHubTries(ctx context.Context) *hubTries {
	t := &hubTries{over: make(chan struct{})}
	t.ctx, t.stop = context.WithCancelCause(context.WithoutCancel(ctx))
	t.own = context.AfterFunc(ctx, func() { t.stop(context.Cause(ctx)) })
	return t
}

// won says that one is through.
func (t *hubTries) won() {
	t.once.Do(func() {
		close(t.over)
		t.own()
	})
}

// lost reports whether one is through, so that the others are in vain.
func (t *hubTries) lost() bool {
	select {
	case <-t.over:
		return true
	default:
		return false
	}
}

// errHubLate is a try that came second.
var errHubLate = errors.New("another address of the hub was faster")

// quits is cfg for the tries: one that hears the hub when another is through already
// ends its handshake there, which tells the hub.
func (t *hubTries) quits(cfg *tls.Config) *tls.Config {
	cfg = cfg.Clone()
	check := cfg.VerifyConnection
	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		if t.lost() {
			return errHubLate
		}
		return check(cs)
	}
	return cfg
}

// dialHubAll makes a QUIC connection to the hub at one of ats, one hubNext
// after the other, until one shows the right certificate.
func dialHubAll(tries *hubTries, ats []*net.UDPAddr, door *hubDoor, pin []byte, cfg *tls.Config, lane hubLane) (*quic.Conn, *hubSocket, error) {
	type made struct {
		c    *quic.Conn
		sock *hubSocket
		err  error
	}
	got := make(chan made, len(ats))
	next := time.NewTimer(0)
	defer next.Stop()
	tried, over := 0, 0
	var errs []error
	for {
		select {
		case <-next.C:
			if tries.lost() {
				if over == tried {
					return nil, nil, errHubLate
				}
			} else if tried < len(ats) {
				at := ats[tried]
				tried++
				next.Reset(hubNext)
				go func() {
					c, sock, err := dialHubAt(tries, at, door, pin, cfg, lane)
					got <- made{c, sock, err}
				}()
			}
		case m := <-got:
			over++
			if m.err == nil {
				left := tried - over
				tries.won()
				go func() {
					for range left {
						if m := <-got; m.err == nil {
							_ = m.c.CloseWithError(hubBye, "")
						}
					}
				}()
				return m.c, m.sock, nil
			}
			errs = append(errs, m.err)
			if over == len(ats) || over == tried && tries.lost() {
				return nil, nil, worstOf(errs)
			}
			if over == tried {
				next.Reset(0)
			}
		}
	}
}

// worstOf is the error of errs that says most: one other than silence,
// and other than a name that can't be looked up.
func worstOf(errs []error) error {
	var dns *net.DNSError
	for _, err := range errs {
		if !errors.Is(err, ErrHubSilent) && !errors.As(err, &dns) {
			return err
		}
	}
	for _, err := range errs {
		if !errors.Is(err, ErrHubSilent) {
			return err
		}
	}
	return errs[0]
}

// hubAddrs are the addresses addr names, IPv6 and IPv4 in turns as the
// system orders them.
func hubAddrs(ctx context.Context, addr string) ([]*net.UDPAddr, error) {
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return nil, fmt.Errorf("%q is not a port", portText)
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	var by [2][]netip.Addr
	for _, ip := range ips {
		ip = ip.Unmap()
		other := 0
		if ip.Is4() != ips[0].Unmap().Is4() {
			other = 1
		}
		if !slices.Contains(by[other], ip) {
			by[other] = append(by[other], ip)
		}
	}
	var out []*net.UDPAddr
	for i := range ips {
		for _, f := range by {
			if i < len(f) && len(out) < mostHubAddrs {
				out = append(out, net.UDPAddrFromAddrPort(netip.AddrPortFrom(f[i], uint16(port))))
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s has no address", host)
	}
	return out, nil
}

// dialHubAt makes a connection to the hub at one address. A hub that shows
// another certificate than the one pinned is asked for that one, once: it
// may be replacing it.
func dialHubAt(tries *hubTries, at *net.UDPAddr, door *hubDoor, pin []byte, cfg *tls.Config, lane hubLane) (*quic.Conn, *hubSocket, error) {
	// What was wrong with the certificate last shown. QUIC calls back from
	// a goroutine of its own.
	var other atomic.Pointer[error]
	cfg = cfg.Clone()
	check := cfg.VerifyConnection
	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		err := check(cs)
		if err != nil && !errors.Is(err, errHubLate) {
			other.Store(&err)
		}
		return err
	}
	ctx := tries.ctx
	c, sock, err := dialHubAs(ctx, tries.over, at, door, cfg, lane)
	if err != nil && !tries.lost() && other.Swap(nil) != nil {
		cfg.ServerName = door.askFor(pin)
		c, sock, err = dialHubAs(ctx, tries.over, at, door, cfg, lane)
	}
	if why := other.Load(); err != nil && why != nil {
		// In its own words, without QUIC's round them.
		err = *why
	}
	return c, sock, err
}

// dialHubAs makes a connection to the hub at one address, and waits its
// turn at a hub that is busy with others from here, unless late is closed
// first: another try is through then.
func dialHubAs(ctx context.Context, late <-chan struct{}, at *net.UDPAddr, door *hubDoor, cfg *tls.Config, lane hubLane) (*quic.Conn, *hubSocket, error) {
	for {
		c, sock, err := dialHubOnce(ctx, at, door, cfg, lane)
		if !hubCrowded(err) {
			if err != nil {
				err = hubErr("dial", err)
			}
			return c, sock, err
		}
		select {
		case <-time.After(hubBusyWait/2 + rand.N(hubBusyWait)):
		case <-ctx.Done():
			return nil, nil, hubErr("dial", err)
		case <-late:
			return nil, nil, errHubLate
		}
	}
}

func dialHubOnce(ctx context.Context, at *net.UDPAddr, door *hubDoor, cfg *tls.Config, lane hubLane) (*quic.Conn, *hubSocket, error) {
	sock, err := newHubSocket(at, door)
	if err != nil {
		return nil, nil, err
	}
	tr := &quic.Transport{Conn: sock, ConnectionIDLength: 8}
	end := func() {
		_ = tr.Close()
		_ = sock.Close()
	}
	most := uint64(hubStreamMost)
	if lane == laneTyping {
		most = hubTypingMost
	}
	c, err := tr.Dial(ctx, at, cfg, hubConfig(most))
	if err != nil {
		end()
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, nil, ErrHubSilent
		}
		return nil, nil, err
	}
	context.AfterFunc(c.Context(), end)
	return c, sock, nil
}

// hubSocket is a kakel's UDP socket to one hub, as QUIC has it: it tags
// what goes out and takes in only what is tagged. A socket that fails is
// replaced under QUIC, which goes on: the hub follows the connection to
// the new port.
type hubSocket struct {
	to   *net.UDPAddr
	at   netip.AddrPort
	door *hubDoor
	// heard is when the hub last said something, in Unix nanoseconds: the
	// clock on the wall, which goes on while the computer sleeps.
	heard atomic.Int64
	// count is how many datagrams the hub sent over the sockets in use when
	// they came (hear).
	count atomic.Uint64

	mu       sync.Mutex
	c        *net.UDPConn
	opened   time.Time
	deadline time.Time
	closed   bool
	shut     chan struct{}
}

func newHubSocket(to *net.UDPAddr, door *hubDoor) (*hubSocket, error) {
	s := &hubSocket{to: to, at: to.AddrPort(), door: door, shut: make(chan struct{})}
	c, err := s.listen()
	if err != nil {
		return nil, err
	}
	s.c, s.opened = c, time.Now()
	s.heard.Store(time.Now().UnixNano())
	return s, nil
}

// listen opens a socket of the hub's family, on every address.
func (s *hubSocket) listen() (*net.UDPConn, error) {
	family := "udp6"
	if s.at.Addr().Is4() {
		family = "udp4"
	}
	c, err := net.ListenUDP(family, nil)
	if err == nil {
		_ = c.SetReadBuffer(hubBuffer)
		_ = c.SetWriteBuffer(hubBuffer)
	}
	return c, err
}

// now is the socket in use, nil once it is closed.
func (s *hubSocket) now() *net.UDPConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	return s.c
}

// reopen replaces the socket. With failed, only if that is the one in use
// still, and not more often than reopenEvery. It reports whether another
// one is in use now.
func (s *hubSocket) reopen(failed *net.UDPConn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reopenLocked(failed)
}

// fresh replaces the socket, as the computer moved, and says how many
// datagrams came over the ones before: as hear, under the same lock, so
// that none is counted on both sides.
func (s *hubSocket) fresh() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reopenLocked(nil)
	return s.count.Load()
}

func (s *hubSocket) reopenLocked(failed *net.UDPConn) bool {
	if s.closed {
		return false
	}
	if failed != nil {
		if failed != s.c {
			return true
		}
		if time.Since(s.opened) < reopenEvery {
			return false
		}
	}
	s.opened = time.Now()
	c, err := s.listen()
	if err != nil {
		return false
	}
	_ = s.c.Close()
	_ = c.SetReadDeadline(s.deadline)
	s.c = c
	return true
}

// hear notes that the hub said something over c, if that is the socket in
// use: after a move, what still came over the one before counts for nothing.
func (s *hubSocket) hear(c *net.UDPConn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c == s.c {
		s.heard.Store(time.Now().UnixNano())
		s.count.Add(1)
	}
}

// tooLong is Windows' word (WSAEMSGSIZE) that a datagram was longer than
// the buffer: a stranger's, as none of the hub's is. Other systems cut it
// short and say nothing.
const tooLong = syscall.Errno(10040)

func (s *hubSocket) ReadFrom(to []byte) (int, net.Addr, error) {
	buf := datagrams.Get().(*[mostDatagram]byte)
	defer datagrams.Put(buf)
	for {
		c := s.now()
		if c == nil {
			return 0, nil, net.ErrClosed
		}
		n, _, err := c.ReadFromUDPAddrPort(buf[:])
		if err == nil {
			if q, ok := s.door.from.open(buf[:n]); ok {
				s.hear(c)
				return copy(to, q), s.to, nil
			}
			continue
		}
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return 0, nil, err
		}
		if errors.Is(err, tooLong) {
			continue
		}
		if !s.reopen(c) {
			select {
			case <-s.shut:
			case <-time.After(reopenEvery / 10):
			}
		}
	}
}

// WriteTo never fails: what can't be sent is a datagram lost, which QUIC
// sends again. Told of an error, it would end the connection, as when the
// computer is between two networks.
func (s *hubSocket) WriteTo(q []byte, _ net.Addr) (int, error) {
	c := s.now()
	if c == nil || len(q) > mostDatagram-hubTag {
		return len(q), nil
	}
	buf := datagrams.Get().(*[mostDatagram]byte)
	defer datagrams.Put(buf)
	if _, err := c.WriteToUDPAddrPort(s.door.to.seal(buf[:], q), s.at); err != nil {
		s.reopen(c)
	}
	return len(q), nil
}

func (s *hubSocket) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	close(s.shut)
	return s.c.Close()
}

func (s *hubSocket) SetReadDeadline(t time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deadline = t
	if s.closed {
		return nil
	}
	return s.c.SetReadDeadline(t)
}

func (s *hubSocket) SetDeadline(t time.Time) error    { return s.SetReadDeadline(t) }
func (s *hubSocket) SetWriteDeadline(time.Time) error { return nil }

func (s *hubSocket) LocalAddr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.c.LocalAddr()
}

// SetReadBuffer and SetWriteBuffer do nothing, as listen has set them.
func (s *hubSocket) SetReadBuffer(int) error  { return nil }
func (s *hubSocket) SetWriteBuffer(int) error { return nil }

// silentFor is how long the hub has said nothing.
func (s *hubSocket) silentFor() time.Duration {
	return time.Duration(time.Now().UnixNano() - s.heard.Load())
}

// localAddr is the address of this computer the hub is reached from now.
func (s *hubSocket) localAddr() net.Addr {
	port := 0
	if a, ok := s.LocalAddr().(*net.UDPAddr); ok {
		port = a.Port
	}
	return routeTo(s.to, port)
}

type copiesKey struct{}

// ForCopies says that the streams NetworkClient.Join opens with the
// context it returns are for copying files: over QUIC both ends put them
// on another connection than typing.
func ForCopies(ctx context.Context) context.Context {
	return context.WithValue(ctx, copiesKey{}, true)
}

func forCopies(ctx context.Context) bool {
	v, _ := ctx.Value(copiesKey{}).(bool)
	return v
}

// copyTickets are the knocks a client was told of whose stream is for
// copies or a phone.
type copyTickets struct {
	mu sync.Mutex
	by map[string]struct{}
}

// mostCopyTickets is how many are remembered: more than may wait at once.
const mostCopyTickets = 1024

func (c *copyTickets) note(ticket string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.by == nil || len(c.by) >= mostCopyTickets {
		c.by = map[string]struct{}{}
	}
	c.by[ticket] = struct{}{}
}

// take reports whether ticket was noted, and forgets it.
func (c *copyTickets) take(ticket string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.by[ticket]
	delete(c.by, ticket)
	return ok
}
