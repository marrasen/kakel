//go:build !js

package relay

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/marrasen/kakel/network"
)

// Carrying a phone's connection to the kakel (review/phones-plan.md,
// "Relay → kakel"). Each TCP connection a phone opens to an address of
// the roster's map is one knock on the control socket of the kakel the
// entry names, carrying the phone's ID and the address it opened. The
// kakel checks the knock against its own roster (app/netphones.go) and
// brings a stream, or refuses with a reason. The relay holds the
// phone's first packet until then, so a phone refused gets a reset, not
// a connection that dies after it was taken.

// wgPhoneRoute is where a phone's new connection goes, as the newest
// roster and the control sockets say: the phone, the map entry, and the
// kakel's control socket. why is why it goes nowhere, "" when it goes.
type wgPhoneRoute struct {
	phone network.Phone
	entry network.PhoneAddr
	ctl   *control
	why   string
}

// Why a phone's connection is refused by the relay itself.
const (
	wgNotMapped  = "nothing is mapped there"
	wgNotCarried = "this hub doesn't carry that address"
	wgAway       = "its kakel isn't on this hub now"
	wgTooOld     = "its kakel is too old to take phones' streams"
	wgNotAPhone  = "the caller is no phone in the roster"
)

// carryAll, set only in a build for the end-to-end tests (e2e.go),
// says the relay with -dir dir skips its own check of an address's Via,
// as a compromised relay would.
var carryAll func(dir string) bool

// phoneRouteLocked works out where the phone at from, opening to, goes,
// with s.mu held. own is this relay's WireGuard key.
func (s *NetworkServer) phoneRouteLocked(from netip.Addr, to netip.AddrPort, own [32]byte) wgPhoneRoute {
	out := s.phoneMayLocked(from, to, own)
	if out.why != "" {
		return out
	}
	out.ctl = s.controls[out.entry.Device]
	switch {
	case out.ctl == nil:
		out.why = wgAway
	case !out.ctl.phones:
		out.why = wgTooOld
	}
	return out
}

// phoneMayLocked is the part of phoneRouteLocked the newest roster alone
// says: the phone, the entry, and that this relay carries it.
func (s *NetworkServer) phoneMayLocked(from netip.Addr, to netip.AddrPort, own [32]byte) wgPhoneRoute {
	var out wgPhoneRoute
	r := s.rosters.newest()
	if r == nil {
		out.why = wgNotMapped
		return out
	}
	i := slices.IndexFunc(r.LivePhones(), func(p network.Phone) bool { return p.Addr == from })
	if i < 0 {
		out.why = wgNotAPhone
		return out
	}
	out.phone = r.LivePhones()[i]
	addrs := r.LivePhoneAddrs()
	j := slices.IndexFunc(addrs, func(a network.PhoneAddr) bool {
		return netip.AddrPortFrom(a.Addr.Addr().Unmap().WithZone(""), a.Addr.Port()) == to
	})
	if j < 0 {
		out.why = wgNotMapped
		return out
	}
	out.entry = addrs[j]
	if !out.entry.Carries(own[:]) && (carryAll == nil || !carryAll(s.dir)) {
		out.why = wgNotCarried
	}
	return out
}

// wgCarry is a phone's connection the relay took for a kakel, from its
// knock until it ends: what it was let through as, to look at again as a
// new roster arrives.
type wgCarry struct {
	from         netip.Addr
	to           netip.AddrPort
	who          string
	phone        string
	device, port string
	// page says it is a stream of kakel's page (wgkakel.go), which the
	// roster allows by other rules.
	page bool

	mu sync.Mutex
	// cancel ends what it is at: the knock, and then the connection.
	// ended says that was done, as the roster no longer allows it.
	cancel context.CancelFunc
	ended  bool
}

// end ends c.
func (c *wgCarry) end() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ended = true
	c.cancel()
}

// isEnded reports whether c was ended.
func (c *wgCarry) isEnded() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ended
}

// now has cancel end c from here on, at once when c was ended already.
func (c *wgCarry) now(cancel context.CancelFunc) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cancel = cancel
	if c.ended {
		cancel()
	}
}

// keepCarry keeps c, to be looked at again with each roster, until
// dropCarry. It is false, with c not kept, when the phones' connections
// to c's kakel are at WGKakelConns, or all of them at WGMaxConns. This
// is the only limit on the streams a kakel brings for phones, as each
// answers a knock made for a carry kept here (mostLive).
//
// A stream of kakel's page is held to WGPagePerPhone and WGPagePerKakel
// too.
func (w *relayWG) keepCarry(c *wgCarry) bool {
	w.carryMu.Lock()
	defer w.carryMu.Unlock()
	if len(w.carries) >= WGMaxConns || w.carriesTo[c.device] >= WGKakelConns {
		return false
	}
	if c.page && (w.pagesBy[c.phone] >= WGPagePerPhone || w.pagesTo[c.device] >= WGPagePerKakel) {
		return false
	}
	if w.carries == nil {
		w.carries, w.carriesTo = map[*wgCarry]struct{}{}, map[string]int{}
		w.pagesBy, w.pagesTo = map[string]int{}, map[string]int{}
	}
	w.carries[c] = struct{}{}
	w.carriesTo[c.device]++
	if c.page {
		w.pagesBy[c.phone]++
		w.pagesTo[c.device]++
	}
	return true
}

func (w *relayWG) dropCarry(c *wgCarry) {
	w.carryMu.Lock()
	defer w.carryMu.Unlock()
	if _, kept := w.carries[c]; !kept {
		return
	}
	delete(w.carries, c)
	if w.carriesTo[c.device]--; w.carriesTo[c.device] <= 0 {
		delete(w.carriesTo, c.device)
	}
	if c.page {
		if w.pagesBy[c.phone]--; w.pagesBy[c.phone] <= 0 {
			delete(w.pagesBy, c.phone)
		}
		if w.pagesTo[c.device]--; w.pagesTo[c.device] <= 0 {
			delete(w.pagesTo, c.device)
		}
	}
}

// endCarries ends each connection, held or open, that the newest roster no
// longer allows: its phone left, its address is gone or leads elsewhere,
// or this relay may not carry it now. The others are not touched, whatever
// else the roster changed.
func (s *NetworkServer) endCarries(w *relayWG) {
	w.carryMu.Lock()
	var all []*wgCarry
	for c := range w.carries {
		all = append(all, c)
	}
	w.carryMu.Unlock()
	for _, c := range all {
		s.endIfRefused(w, c)
	}
}

// endIfRefused ends c when the newest roster no longer allows it, and says
// so in the log.
func (s *NetworkServer) endIfRefused(w *relayWG, c *wgCarry) {
	why := ""
	if c.page {
		why = s.pageRefusedNow(c)
	} else {
		s.mu.Lock()
		rt := s.phoneMayLocked(c.from, c.to, w.pub)
		s.mu.Unlock()
		why = rt.why
		switch {
		case why != "":
		case rt.phone.ID != c.phone:
			why = wgNotAPhone
		case rt.entry.Device != c.device || rt.entry.Port != c.port:
			why = "that address leads elsewhere now"
		}
	}
	if why == "" {
		return
	}
	if c.isEnded() {
		return
	}
	c.end()
	w.logOnce(c.from, c.to, "ended: "+why, "hub: WireGuard: ended %s → %s: %s (more like it are left out for a minute)", c.who, c.to, why)
}

// wgPhone decides a phone's new TCP connection: the start page at
// 10.98.99.1:80; else to the kakel the map names, when this relay
// carries it and the kakel is here and takes phones' streams and brings
// one. When it can't be carried, the phone gets a page on the entry's
// own port saying why (wgpage.go), or a reset on SSH's and on every port
// nothing is mapped at; the log says why either way.
func (s *NetworkServer) wgPhone(req *WGRequest) {
	w := s.wireGuard()
	if w == nil {
		req.Reset()
		return
	}
	from, to := req.From.Addr(), req.To
	if kakelRange.Contains(to.Addr()) {
		s.wgKakel(w, req)
		return
	}
	s.mu.Lock()
	rt := s.phoneRouteLocked(from, to, w.pub)
	r := s.rosters.newest()
	relayName := "this hub"
	if me, ok := s.ownRelayLocked(r); ok {
		relayName = relayNameIn(r, me)
	}
	seen := s.lastSeen[rt.entry.Device]
	s.mu.Unlock()
	who := "phone " + network.IDPrefix(rt.phone.ID) + "…"
	if rt.phone.ID == "" {
		who = "phone at " + from.String()
	}
	// serve answers with h's page, to a browser that asked for one of
	// hosts only.
	serve := func(hosts []string, h http.HandlerFunc) { w.servePage(req, w.forHosts(from, to, who, hosts, h)) }
	if to == startAt && rt.phone.ID != "" {
		serve(startHosts, s.serveStart(w, from, rt.phone.ID, who))
		return
	}
	// refuse answers the phone a page on the entry's own port, or a
	// reset, and logs why.
	refuse := func(why, page, refused string) {
		if rt.entry.Port == "" || sshLike(rt.entry) || page == "" {
			w.logOnce(from, to, why, "hub: WireGuard: reset %s → %s: %s", who, to, why)
			req.Reset()
			return
		}
		w.logOnce(from, to, why, "hub: WireGuard: refused %s → %s: %s (answered with a page)", who, to, why)
		serve(hostsOf(r.LivePhoneAddrs(), rt.entry), s.servePlain(whyPage(r, rt.entry, w.pub, relayName, page, refused, seen, time.Now())))
	}
	switch rt.why {
	case "":
	case wgNotCarried, wgAway, wgTooOld:
		refuse(rt.why, rt.why, "")
		return
	default:
		refuse(rt.why, "", "")
		return
	}
	ask, cancelAsk := context.WithTimeout(req.Context(), WGAnswerLimit)
	held := &wgCarry{from: from, to: to, who: who, phone: rt.phone.ID, device: rt.entry.Device, port: rt.entry.Port, cancel: cancelAsk}
	if !w.keepCarry(held) {
		cancelAsk()
		refuse(fmt.Sprintf("its kakel carries as many phones' connections as it may (%s on %s)", rt.entry.Port, network.IDPrefix(rt.entry.Device)+"…"), wgBusy, "")
		return
	}
	// A roster taken since the route was worked out, before this was kept,
	// is looked at here; a later one finds it kept.
	s.endIfRefused(w, held)
	far, done, err := s.splice.askPhone(ask, rt.ctl.h, rt.phone.ID, to.String())
	cancelAsk()
	if held.isEnded() {
		// A roster that doesn't allow it came meanwhile: it is answered as
		// that one says.
		w.dropCarry(held)
		if err == nil {
			_ = far.Close(websocket.StatusGoingAway, "the phone may no longer open that address")
			done()
		}
		if req.Context().Err() != nil {
			req.Reset()
			return
		}
		s.wgPhone(req)
		return
	}
	if err != nil {
		w.dropCarry(held)
		var no *KnockRefused
		why, page, refused := "", wgNoAnswer, ""
		switch {
		case errors.As(err, &no) && no.Lost:
			why = "its kakel's stream could not be taken: " + no.Why
		case errors.As(err, &no):
			why, page, refused = "its kakel refused", wgRefused, no.Why
			if no.Why != "" {
				why += ": " + no.Why
			}
		case errors.Is(err, errBusy):
			why, page = "its kakel has as many phones' connections waiting as it takes", wgBusy
		case errors.Is(err, errLeft):
			why = "its kakel left the hub"
			s.mu.Lock()
			now := s.controls[rt.entry.Device]
			s.mu.Unlock()
			// With another control socket here already, it left only to
			// come back: asking again reaches it.
			if now == nil || now == rt.ctl {
				page, seen = wgAway, time.Now()
			}
		default:
			why = "its kakel didn't answer"
		}
		if req.Context().Err() != nil {
			// Held past the limit, or the stack closed: too late for a
			// page.
			page = ""
		}
		refuse(fmt.Sprintf("%s (%s on %s)", why, rt.entry.Port, network.IDPrefix(rt.entry.Device)+"…"), page, refused)
		return
	}
	conn, err := req.Accept()
	if err != nil {
		w.dropCarry(held)
		_ = far.Close(websocket.StatusGoingAway, "the phone's connection could not be taken")
		done()
		return
	}
	w.logOnce(from, to, wgOpened, "hub: WireGuard: %s → %s carried to %s on %s (more like it are left out for a minute)",
		who, to, rt.entry.Port, network.IDPrefix(rt.entry.Device)+"…")
	go func() {
		defer done()
		defer w.dropCarry(held)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		// What ends one end ends the other at once: the phone's is not
		// left open until it next sends something.
		end := func() { cancel(); _ = conn.Close() }
		held.now(func() {
			if c, ok := conn.(*wgConn); ok {
				// A reset, so the phone learns at once, as when it left
				// the roster.
				c.ep.Abort()
			}
			end()
		})
		go func() {
			select {
			case <-w.stop:
				cancel()
			case <-ctx.Done():
			}
		}()
		join(end, conn, carried(ctx, far))
	}()
}

// wgLogKey is what one line a minute is kept for: a phone, the address
// it opened, and what is said of it.
type wgLogKey struct {
	from netip.Addr
	to   netip.AddrPort
	what string
}

// wgLogMost is how many lines about one phone's refusals logOnce writes in
// a minute, and how many about what it opened: a phone that tries every
// port would fill the log. They are counted apart, so one that is refused
// often doesn't hide what it then opens.
const wgLogMost = 30

// wgOpened is what logOnce says of a connection carried.
const wgOpened = "opened"

// wgLogs keeps when each line was last logged, and how many lines of each
// sort each phone had in its last minute.
type wgLogs struct {
	mu   sync.Mutex
	last map[wgLogKey]time.Time
	by   map[wgLogSort]wgLogCount
}

// wgLogSort is one phone's lines about what it opened, or about what it was
// refused.
type wgLogSort struct {
	from   netip.Addr
	opened bool
}

// wgLogCount is how many lines of one sort were logged since since.
type wgLogCount struct {
	since time.Time
	n     int
}

// takeLocked reports whether another line of the sort from may be logged at
// now, and whether it is the first one left out.
func (l *wgLogs) takeLocked(from wgLogSort, now time.Time) (ok, firstOut bool) {
	c := l.by[from]
	if now.Sub(c.since) >= wgLogEvery {
		c = wgLogCount{since: now}
	}
	c.n++
	if l.by == nil {
		l.by = map[wgLogSort]wgLogCount{}
	}
	if len(l.by) >= 1024 {
		for a, o := range l.by {
			if now.Sub(o.since) >= wgLogEvery {
				delete(l.by, a)
			}
		}
	}
	l.by[from] = c
	return c.n <= wgLogMost, c.n == wgLogMost+1
}

// logOnce logs a line about the phone at from opening to, at most once
// a minute for each what, and at most wgLogMost a minute for each phone
// that say it opened something, and as many that say anything else.
func (w *relayWG) logOnce(from netip.Addr, to netip.AddrPort, what, format string, args ...any) {
	now := time.Now()
	k := wgLogKey{from, to, what}
	w.logs.mu.Lock()
	if w.logs.last == nil {
		w.logs.last = map[wgLogKey]time.Time{}
	}
	if t, ok := w.logs.last[k]; ok && now.Sub(t) < wgLogEvery {
		w.logs.mu.Unlock()
		return
	}
	if ok, firstOut := w.logs.takeLocked(wgLogSort{from, what == wgOpened}, now); !ok {
		w.logs.mu.Unlock()
		switch {
		case firstOut && what == wgOpened:
			w.logf("hub: WireGuard: more connections of the phone at %s are carried, and left out until its minute is over", from)
		case firstOut:
			w.logf("hub: WireGuard: more lines about the phone at %s are left out until its minute is over", from)
		}
		return
	}
	if len(w.logs.last) >= 1024 {
		for x, t := range w.logs.last {
			if now.Sub(t) >= wgLogEvery {
				delete(w.logs.last, x)
			}
		}
		if len(w.logs.last) >= 1024 {
			// All of them this minute: start again rather than grow.
			clear(w.logs.last)
		}
	}
	w.logs.last[k] = now
	w.logs.mu.Unlock()
	w.logf(format, args...)
}
