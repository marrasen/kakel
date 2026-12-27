//go:build !js

package relay

import (
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/marrasen/kakel/internal/build"
)

// tokenHeader carries a served window's token: kept with its code, so
// the relay can tell the same window coming back after its network
// dropped from another trying to take the code.
const tokenHeader = "Kakel-Token"

// Limits, so somebody given the relay's URL can tie up a little of it
// and no more. Everyone a link was ever sent to has the secret.
const (
	// mostHosts is how many windows may be registered at once, and
	// mostHostsFrom how many of them from one address.
	mostHosts     = 1000
	mostHostsFrom = 16
	// mostWaiting is how many windows may be waiting for one served
	// window to answer them.
	mostWaiting = 8
	// mostTickets is how many may be waiting on the relay as a whole, and
	// mostPhoneTickets how many phones' knocks besides, on a network relay:
	// counted apart, so phones never keep a kakel from joining another.
	mostTickets      = 512
	mostPhoneTickets = 512
	// mostMisses is how many codes one address may ask for that nobody
	// serves, in missWindow, before it is told to wait: a code is not
	// guessed by asking a few at a time.
	mostMisses = 30
	missWindow = time.Minute
	// mostMissing is how many addresses the relay counts misses for at
	// once; past that it forgets the counts that have run out.
	mostMissing = 10000
)

// answerWithin is how long a served window has to bring the stream for
// a window connecting. It is up and listening, so a few seconds is all
// it should take; this is for a slow proxy.
var answerWithin = 20 * time.Second

// knock is what the relay tells a served window about a window wanting
// it: the ticket to bring a stream with, and where it came from. A
// phone's knock, on a network relay, names the phone's ID and the
// address in the tunnel it opened, as 10.98.99.2:3773, and no From. One
// with Ask instead of Addr wants no stream: it asks which of those
// addresses is offered at which port (askPorts).
type knock struct {
	Ticket string `json:"knock"`
	From   string `json:"from,omitempty"`
	Phone  string `json:"phone,omitempty"`
	Addr   string `json:"addr,omitempty"`
	Copies bool   `json:"copies,omitempty"`

	Ask []string `json:"ask,omitempty"`
}

// Server is a relay: an http.Handler joining served windows and the
// windows connecting to them, and shared windows and their guests.
type Server struct {
	secret string
	// Log is told what happened, a line at a time. A nil one is quiet.
	Log func(format string, args ...any)
	// AllowUnsigned takes a web client no release key has signed: for
	// trying one that is not released. Whoever has the relay's URL can
	// then put a page of their own on its domain.
	AllowUnsigned bool

	// within is answerWithin as it was when the relay was made, as grace
	// is graceFor and back is backWithin.
	within, grace, back time.Duration
	// key is whose signature a web client needs.
	key ed25519.PublicKey
	// proxies are the proxies whose word is taken for whom a request
	// came from.
	proxies atomic.Pointer[[]netip.Prefix]
	// settled is when a share the relay does not know is one it will not
	// hear of: the hosts of a relay that started again come back to it
	// first.
	settled time.Time
	// shareJoins and guestJoins are how often a share may be joined, and
	// how often from one address.
	shareJoins, guestJoins pace

	mu      sync.Mutex
	hosts   map[string]*host
	tickets map[string]*ticket
	// phoneTickets is how many of tickets are phones' knocks.
	phoneTickets int
	// misses counts, by address, the codes asked for that nobody
	// serves, and lost the links no share has. They are counted apart,
	// as a code takes the relay's secret to ask for.
	misses, lost map[string]*misses
	// shares are the shares by id, and past those there were.
	shares map[string]*share
	past   map[string]pastShare
	// turn counts what is remembered and used, in the order it was, which
	// the clock may not tell apart.
	turn uint64
	// bundles are the web clients kept, by hash, and bundleBytes how
	// much that is.
	bundles     map[string]*keptBundle
	bundleBytes int
	// uploading are the addresses a web client is being uploaded from,
	// and uploaded is closed, and made again, as one of them is done.
	uploading map[string]bool
	uploaded  chan struct{}
}

// misses are the codes one address asked for that nobody serves, since
// from.
type misses struct {
	from  time.Time
	count int
}

// host is a served window, or the host of a shared one, registered on
// the relay.
type host struct {
	// name is what the log calls it.
	name, token string
	// from is the address it registered from.
	from string
	// knocks are the knocks waiting to be written to it, by the one
	// goroutine that writes them, and phoneKnocks the phones'.
	knocks, phoneKnocks chan []byte
	// waiting counts the tickets made for it not yet answered, and most
	// is how many there may be. Phones' knocks are counted apart, in
	// phoneWaiting, up to phoneMost: a phone's browser opens several
	// connections at once, and must not crowd out the kakels. phoneBy
	// counts them by phone, for each one's share (phoneMayKnockLocked).
	waiting, most           int
	phoneWaiting, phoneMost int
	phoneBy                 map[string]int
	// gone is closed once it has left the relay, and out when the relay
	// is to let it go, for the reason why.
	gone, out chan struct{}
	why       string
}

// newHost is a host the relay is told of under name, taking most knocks
// waiting at once and phoneMost phones' knocks besides.
func newHost(name, token, from string, most, phoneMost int) *host {
	return &host{name: name, token: token, from: from, most: most, phoneMost: phoneMost,
		knocks: make(chan []byte, most), phoneKnocks: make(chan []byte, phoneMost), phoneBy: map[string]int{}, gone: make(chan struct{}), out: make(chan struct{})}
}

// phoneMayKnockLocked reports whether one more knock of phone may wait on
// h: while it has fewer waiting than there are places left. So one phone
// alone gets half the places, and however many it fills, the next phone
// still gets half of what is left. As places come free they even out.
// The relay's mu is held.
func (h *host) phoneMayKnockLocked(phone string) bool {
	return h.phoneBy[phone] < h.phoneMost-h.phoneWaiting
}

// turnOut has the relay let h go, once.
func (h *host) turnOut(why string) {
	h.why = why
	close(h.out)
}

// ticket is one window connecting, or one guest, waiting for the stream
// the host brings for it.
type ticket struct {
	host *host
	// phone says it is a phone's knock.
	phone bool
	// brought is where the host's stream arrives.
	brought chan *websocket.Conn
	// done is closed once the two are no longer joined, for the
	// handler holding the host's stream.
	done chan struct{}
	// refused is closed when the host says no stream is coming, and
	// why is why, when it said, set before refused is closed.
	refused chan struct{}
	why     string
	// lost says the kakel came with its stream, and the relay could not
	// take it: why says what failed.
	lost bool
	// ports is a kakel's answer to askPorts, set as why is.
	ports map[string]uint16
}

// releaseKey is the key whose signatures on web clients a relay takes:
// kakel's release key, but in a build for the end-to-end tests (e2e.go).
var releaseKey = build.ReleaseKey

// NewServer makes a relay answering under secret. It takes the web
// clients kakel's release key has signed.
func NewServer(secret string) *Server {
	key, _ := base64.StdEncoding.DecodeString(releaseKey)
	s := &Server{secret: secret, key: key,
		within: answerWithin, grace: graceFor, back: backWithin,
		shareJoins: pace{burst: 20, every: 2 * time.Second}, guestJoins: pace{burst: 10, every: 4 * time.Second},
		uploading: map[string]bool{}, uploaded: make(chan struct{}),
		hosts: map[string]*host{}, tickets: map[string]*ticket{},
		misses: map[string]*misses{}, lost: map[string]*misses{},
		shares: map[string]*share{}, past: map[string]pastShare{}, bundles: map[string]*keptBundle{}}
	s.SetProxies(onThisMachine)
	return s
}

// logf says what happened, when anybody is listening.
func (s *Server) logf(format string, args ...any) {
	if s.Log != nil {
		s.Log(format, args...)
	}
}

// ServeHTTP answers a request on any of the relay's doors. The path
// may have anything before /k/ or /s/, for a relay behind a proxy that
// hands it a folder of its own.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	holdToTime(w, r)
	at := strings.LastIndex(r.URL.Path, secretPath)
	if sat := strings.LastIndex(r.URL.Path, sharePath); sat > at {
		s.serveGuest(w, r, r.URL.Path[sat+len(sharePath):])
		return
	}
	if at < 0 {
		http.NotFound(w, r)
		return
	}
	secret, door, _ := strings.Cut(r.URL.Path[at+len(secretPath):], "/")
	// The same answer as a path that is not there at all, so the relay
	// says nothing about itself to someone without the secret.
	if !same(secret, s.secret) {
		http.NotFound(w, r)
		return
	}
	door, arg, _ := strings.Cut(door, "/")
	switch door {
	case doorAbout:
		s.serveAbout(w, r)
		return
	case doorBundle:
		s.serveBundle(w, r, arg)
		return
	case doorShare:
		if r.Method == http.MethodDelete {
			s.endShare(w, r)
			return
		}
	case doorAccept:
		if r.Method == http.MethodDelete {
			s.refuseTicket(w, r, arg)
			return
		}
	case doorHost, doorJoin:
	default:
		http.NotFound(w, r)
		return
	}
	// Turned away before anything is done for it, as a proxy in front
	// that does not pass WebSockets on would have the served window
	// bring a stream for every try.
	if !upgrading(r) {
		http.Error(w, noUpgrade, http.StatusUpgradeRequired)
		return
	}
	switch door {
	case doorHost:
		s.serveHost(w, r)
	case doorShare:
		s.serveShare(w, r)
	case doorJoin:
		s.serveJoin(w, r, arg)
	case doorAccept:
		s.serveAccept(w, r, arg)
	}
}

// noUpgrade is said to a request for a WebSocket that is not one.
const noUpgrade = "the relay was reached without a WebSocket upgrade: a proxy in front of it has to pass the Upgrade and Connection headers on"

// bodyWithin and replyWithin are how long a request may take that is no
// upload, no download and no stream: what it sends, and its answer.
var (
	bodyWithin  = 10 * time.Second
	replyWithin = time.Minute
)

// holdToTime bounds a request that does not say how long it takes: a
// caller sending its body a byte at a time, or never reading its answer,
// does not hold a connection for as long as it likes. A WebSocket taken
// is bound by neither, and the doors that carry much set their own.
func holdToTime(w http.ResponseWriter, r *http.Request) {
	c := http.NewResponseController(w)
	if r.ContentLength != 0 {
		_ = c.SetReadDeadline(time.Now().Add(bodyWithin))
	}
	_ = c.SetWriteDeadline(time.Now().Add(replyWithin))
}

// same compares two secrets in a time that says nothing of where they
// differ.
func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// upgrading reports whether r asks for a WebSocket.
func upgrading(r *http.Request) bool {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return false
	}
	for _, v := range r.Header.Values("Connection") {
		for t := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), "upgrade") {
				return true
			}
		}
	}
	return false
}

// accept takes a WebSocket on a request: binary, uncompressed, as what
// it carries is encrypted and does not compress.
func accept(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	return websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
}

// hostToken is the token a request to register gives, or "" once it has
// been told it gave none.
func hostToken(w http.ResponseWriter, r *http.Request) string {
	token := r.Header.Get(tokenHeader)
	if len(token) < 16 {
		http.Error(w, "a kakel registering gives a token with its code", http.StatusBadRequest)
		return ""
	}
	return token
}

// serveHost registers a served window under its code, and tells it of
// each window connecting until it leaves.
func (s *Server) serveHost(w http.ResponseWriter, r *http.Request) {
	code, err := ParseCode(r.URL.Query().Get("code"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	token := hostToken(w, r)
	if token == "" {
		return
	}
	// Registered before the WebSocket is taken, so the window can be
	// joined the moment it hears it has been: a window connecting a
	// moment later finds it, and its knock waits until it is told.
	h := newHost(code, token, s.clientAddr(r), mostWaiting, 0)
	s.mu.Lock()
	why, status := s.mayRegisterLocked(code, token, h.from)
	if why != "" {
		s.mu.Unlock()
		http.Error(w, why, status)
		return
	}
	old := s.hosts[code]
	s.hosts[code] = h
	if old != nil {
		// The same window, back before the relay noticed it had gone.
		old.turnOut(registeredAgain)
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.hosts[code] == h {
			delete(s.hosts, code)
		}
		close(h.gone)
		s.mu.Unlock()
	}()
	s.hold(w, r, h)
}

// registeredAgain is why a host is let go that came back before the
// relay noticed it had gone.
const registeredAgain = "the same kakel registered again"

// hold takes the WebSocket of a host registered, and tells it of
// whoever asks for it until it leaves or the relay lets it go.
func (s *Server) hold(w http.ResponseWriter, r *http.Request, h *host) {
	ws, err := accept(w, r)
	if err != nil {
		return
	}
	defer func() { _ = ws.CloseNow() }()
	s.logf("relay: %s registered from %s", h.name, shownAddr(h.from))

	ctx := ws.CloseRead(r.Context())
	go keepUp(ctx, ws, nil)
	go s.tell(ctx, h, ws)
	select {
	case <-ctx.Done():
	case <-h.out:
		// Not waited for: a connection that went dead takes a while to
		// close, and the one that replaced it is served meanwhile.
		go func() { _ = ws.Close(websocket.StatusNormalClosure, h.why) }()
	}
	s.logf("relay: %s left", h.name)
}

// tell writes h's knocks to it, one at a time, until ctx ends. Writing
// them here rather than from the handler of each window connecting means
// one that gives up part way through a write cannot close the served
// window's connection under it.
func (s *Server) tell(ctx context.Context, h *host, ws *websocket.Conn) {
	for {
		select {
		case <-ctx.Done():
			return
		case line := <-h.knocks:
			wctx, cancel := context.WithTimeout(ctx, pingWait)
			err := ws.Write(wctx, websocket.MessageText, line)
			cancel()
			if err != nil {
				_ = ws.CloseNow()
				return
			}
		}
	}
}

// mayRegister says why a window may not register code with token from
// the address from now, and the status saying so, or "".
func (s *Server) mayRegister(code, token, from string) (string, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mayRegisterLocked(code, token, from)
}

// mayRegisterLocked is mayRegister, with s.mu held.
func (s *Server) mayRegisterLocked(code, token, from string) (string, int) {
	old := s.hosts[code]
	if old != nil {
		if !same(old.token, token) {
			return "that code is in use by another kakel; make a new code", http.StatusConflict
		}
		// Taking its own place back takes no more room.
		return "", 0
	}
	if len(s.hosts) >= mostHosts {
		return "the relay has as many kakels as it takes", http.StatusServiceUnavailable
	}
	n, key := 0, addrKey(from)
	for _, h := range s.hosts {
		if addrKey(h.from) == key {
			n++
		}
	}
	if n >= mostHostsFrom {
		return fmt.Sprintf("the relay takes %d kakels from one address", mostHostsFrom), http.StatusServiceUnavailable
	}
	return "", 0
}

// missed counts in all a code asked for from the address from that
// nobody serves, or a link no share has.
func (s *Server) missed(all map[string]*misses, from string, now time.Time) {
	from = addrKey(from)
	s.mu.Lock()
	defer s.mu.Unlock()
	m := all[from]
	if m == nil || now.Sub(m.from) > missWindow {
		if len(all) >= mostMissing {
			for k, old := range all {
				if now.Sub(old.from) > missWindow {
					delete(all, k)
				}
			}
			if len(all) >= mostMissing {
				// Too many to count: this one goes uncounted rather than
				// the relay growing without end.
				return
			}
		}
		m = &misses{from: now}
		all[from] = m
	}
	m.count++
}

// missing reports whether the address from has asked for too much that
// is not there, as all counts it, to be answered now.
func (s *Server) missing(all map[string]*misses, from string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := all[addrKey(from)]
	return m != nil && now.Sub(m.from) <= missWindow && m.count >= mostMisses
}

// Why a host brought no stream for somebody.
var (
	errBusy   = errors.New("relay: as many as may are waiting")
	errLeft   = errors.New("relay: the host left")
	errSilent = errors.New("relay: the host did not answer")
)

// ask has h bring a stream for somebody at the address from, or says
// why it did not. The stream is done with once done is called, which is
// nil with an error.
func (s *Server) ask(ctx context.Context, h *host, from string, copies bool) (far *websocket.Conn, done func(), err error) {
	far, done, err = s.knockFor(ctx, h, knock{From: from, Copies: copies}, false)
	var no *KnockRefused
	if errors.As(err, &no) {
		err = errBusy
	}
	return far, done, err
}

// KnockRefused is a host saying no stream is coming for a knock, and
// why, when it said.
type KnockRefused struct {
	Why string
	// Lost says the kakel brought its stream, and the relay could not
	// take it, rather than the kakel saying no.
	Lost bool
	// Ports is the answer to askPorts, as the kakel gave it.
	Ports map[string]uint16
}

func (e *KnockRefused) Error() string {
	if e.Lost {
		return "the kakel's stream could not be taken: " + e.Why
	}
	if e.Why == "" {
		return "the kakel refused"
	}
	return "the kakel refused: " + e.Why
}

// askPhone has h bring a stream for the phone phone, which opened addr
// in the tunnel. Its knock counts against the phones' allowance, not
// the kakels'. A host that refuses says why, in a *KnockRefused.
func (s *Server) askPhone(ctx context.Context, h *host, phone, addr string) (far *websocket.Conn, done func(), err error) {
	return s.knockFor(ctx, h, knock{Phone: phone, Addr: addr}, true)
}

// askPorts asks h, for the phone phone, at which port it offers what each
// of the tunnel's addresses addrs leads to. Its answer holds only
// addresses of addrs, whatever h says, and leaves out those h would refuse
// the phone. It counts against the phones' allowance, as
// a phone's knock does.
func (s *Server) askPorts(ctx context.Context, h *host, phone string, addrs []string) (map[string]uint16, error) {
	far, done, err := s.knockFor(ctx, h, knock{Phone: phone, Ask: addrs}, true)
	if err == nil {
		_ = far.Close(websocket.StatusPolicyViolation, "no stream was asked for")
		done()
		return nil, errors.New("the kakel brought a stream, not an answer")
	}
	var no *KnockRefused
	if !errors.As(err, &no) || no.Lost || no.Why != "" {
		return nil, err
	}
	out := map[string]uint16{}
	for _, a := range addrs {
		if port := no.Ports[a]; port != 0 {
			out[a] = port
		}
	}
	return out, nil
}

// knockFor writes k, with a new ticket, to h, and waits for the stream h
// brings for it. phone counts it against the phones' allowance.
func (s *Server) knockFor(ctx context.Context, h *host, k knock, phone bool) (far *websocket.Conn, done func(), err error) {
	id := NewSecret()
	t := &ticket{host: h, phone: phone, brought: make(chan *websocket.Conn, 1), done: make(chan struct{}), refused: make(chan struct{})}
	s.mu.Lock()
	full := h.waiting >= h.most || len(s.tickets)-s.phoneTickets >= mostTickets
	if phone {
		full = !h.phoneMayKnockLocked(k.Phone) || s.phoneTickets >= mostPhoneTickets
	}
	if full {
		s.mu.Unlock()
		return nil, nil, errBusy
	}
	if phone {
		h.phoneWaiting++
		h.phoneBy[k.Phone]++
		s.phoneTickets++
	} else {
		h.waiting++
	}
	s.tickets[id] = t
	s.mu.Unlock()
	// Taken back however this ends: a stream brought late finds no
	// ticket and is turned away.
	defer func() {
		s.mu.Lock()
		s.dropTicketLocked(id)
		if phone {
			h.phoneWaiting--
			if h.phoneBy[k.Phone]--; h.phoneBy[k.Phone] <= 0 {
				delete(h.phoneBy, k.Phone)
			}
		} else {
			h.waiting--
		}
		s.mu.Unlock()
		if err != nil {
			close(t.done)
		}
	}()

	k.Ticket = id
	line, _ := json.Marshal(k)
	// Room for it: no more knocks wait than tickets do, and those are
	// held to most and phoneMost. Full, its control socket is slow, and
	// the knocks in it have been given up on.
	knocks := h.knocks
	if phone {
		knocks = h.phoneKnocks
	}
	select {
	case knocks <- line:
	default:
		return nil, nil, errBusy
	}
	wctx, cancel := context.WithTimeout(ctx, s.within)
	defer cancel()
	select {
	case far = <-t.brought:
		return far, func() { close(t.done) }, nil
	case <-t.refused:
		return nil, nil, &KnockRefused{Why: t.why, Lost: t.lost, Ports: t.ports}
	case <-h.gone:
	case <-h.out:
	case <-wctx.Done():
		return nil, nil, errSilent
	}
	return nil, nil, errLeft
}

// serveJoin joins a window connecting to the served window registered
// under code, once that window has brought a stream for it.
func (s *Server) serveJoin(w http.ResponseWriter, r *http.Request, code string) {
	from := s.clientAddr(r)
	if s.missing(s.misses, from, time.Now()) {
		http.Error(w, "too many codes not on this relay were asked for from here; wait a minute", http.StatusTooManyRequests)
		return
	}
	code, err := ParseCode(code)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	h := s.hosts[code]
	s.mu.Unlock()
	if h == nil {
		s.missed(s.misses, from, time.Now())
		http.Error(w, "no kakel has code "+code+" on this relay", http.StatusNotFound)
		return
	}
	far, done, err := s.ask(r.Context(), h, from, false)
	switch err {
	case nil:
	case errBusy:
		http.Error(w, "too many kakels are connecting to "+code+" at once; try again", http.StatusServiceUnavailable)
		return
	case errLeft:
		http.Error(w, "the kakel with code "+code+" left the relay", http.StatusBadGateway)
		return
	default:
		http.Error(w, "the kakel with code "+code+" did not answer", http.StatusGatewayTimeout)
		return
	}
	defer done()
	near, err := accept(w, r)
	if err != nil {
		_ = far.Close(websocket.StatusGoingAway, "the kakel connecting left")
		return
	}
	s.logf("relay: %s joined from %s", code, shownAddr(from))
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	join(cancel, carried(ctx, near), carried(ctx, far))
}

// takeTicket takes ticket id off the relay for the host with token, once,
// or is nil when there is none for that host.
func (s *Server) takeTicket(id, token string) *ticket {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tickets[id]
	if t == nil || !same(token, t.host.token) {
		// Not the host it was made for: left for that one.
		return nil
	}
	s.dropTicketLocked(id)
	return t
}

// dropTicketLocked takes ticket id off the relay, with s.mu held.
func (s *Server) dropTicketLocked(id string) {
	if t := s.tickets[id]; t != nil {
		delete(s.tickets, id)
		if t.phone {
			s.phoneTickets--
		}
	}
}

// ticketFor reports whether ticket id waits on the host with token, and
// whether it is a phone's knock.
func (s *Server) ticketFor(id, token string) (waits, phone bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tickets[id]
	if t == nil || !same(token, t.host.token) {
		return false, false
	}
	return true, t.phone
}

// serveAccept takes the stream a host brings for a ticket, and holds it
// while it is joined.
func (s *Server) serveAccept(w http.ResponseWriter, r *http.Request, id string) {
	t := s.takeTicket(id, r.Header.Get(tokenHeader))
	if t == nil {
		http.Error(w, "no kakel is waiting for that", http.StatusNotFound)
		return
	}
	ws, err := accept(w, r)
	if err != nil {
		return
	}
	t.brought <- ws
	<-t.done
	// Closed here too, for one brought just as whoever it was for gave up
	// waiting, which nothing joined.
	_ = ws.CloseNow()
}

// refuseTicket is a host saying it brings no stream for a ticket, so
// whoever it was for is told the host is busy.
func (s *Server) refuseTicket(w http.ResponseWriter, r *http.Request, id string) {
	if t := s.takeTicket(id, r.Header.Get(tokenHeader)); t != nil {
		close(t.refused)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Error(w, "no kakel is waiting for that", http.StatusNotFound)
}

// join carries one stream into the other until either ends, and ends
// both with cancel.
func join(cancel context.CancelFunc, a, b net.Conn) {
	var wg sync.WaitGroup
	carry := func(to, from net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(to, from)
		cancel()
	}
	wg.Add(2)
	go carry(a, b)
	go carry(b, a)
	wg.Wait()
	_ = a.Close()
	_ = b.Close()
}

// addrKey is what an address is counted under where there is a limit to
// an address: the address itself, and for IPv6 its first 64 bits, as
// one machine has every address that begins with them.
func addrKey(addr string) string {
	ip, err := netip.ParseAddr(addr)
	if err != nil {
		// As some proxies write it, with a port.
		ap, perr := netip.ParseAddrPort(addr)
		if perr != nil {
			return addr
		}
		ip = ap.Addr()
	}
	ip = ip.Unmap().WithZone("")
	if ip.Is4() {
		return ip.String()
	}
	net64, err := ip.Prefix(64)
	if err != nil {
		return addr
	}
	return net64.String()
}

// answered is a relay's answer that turned a request away: its status,
// and why in words.
type answered struct {
	status int
	why    string
}

func (a answered) Error() string { return a.why }

// Is reports whether target is the error this answer stands for.
func (a answered) Is(target error) bool {
	return target == ErrNoBundle && a.status == http.StatusFailedDependency
}

// said turns a relay's refusal into a sentence: the text it answered
// with, or the status when it said nothing a person can read.
func said(resp *http.Response, err error) error {
	if resp == nil {
		return err
	}
	var text string
	if resp.Body != nil {
		kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if kind == "text/plain" {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
			text = strings.TrimSpace(string(b))
		}
	}
	switch {
	case resp.StatusCode == http.StatusNotFound && (text == "404 page not found" || text == ""):
		text = "the relay does not know that URL: check its secret, the part after /k/"
	case text == "":
		text = "the relay answered " + resp.Status
	}
	return answered{resp.StatusCode, text}
}
