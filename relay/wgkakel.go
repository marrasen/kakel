//go:build !js

package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/marrasen/kakel/network"
)

// kakel's page on a phone (review/phone-kakel-plan.md, "An address for each
// hub", "The page", "Reaching a computer" and "What passes between the page,
// the hub and a computer"). A hub ticked to show it (network.Roster.
// KakelHubOf) answers at its own address in network.KakelRange, port 80, to
// a phone whose entry has kakel (PhoneKakelOf). An unticked hub, and one
// asked at another hub's address, answers nothing there: the phone gets a
// reset.
//
//   - / is the web client's first file, never kept by the browser. It names
//     the client's other files at /c/<bundle>/, which never change and are
//     kept for good, and has the browser check each by its hash before it
//     runs it (pageIndex).
//   - GET /computers lists the computers the phone may use, by the roster
//     the hub holds: their IDs alone, as the hub knows no computer's name.
//   - /to/<device> is a WebSocket of binary messages: the bytes of one serve
//     connection, carried unread to the computer as a share's stream is.
//     The hub knocks the computer with the address PageAddr; one it can't
//     reach is closed with PageRefused and one of the Page… reasons.
//
// Each request answers only a browser that asked for the page's own
// address (forHosts), and each WebSocket only one opened by the page
// itself (Origin). Each is decided again by the newest roster, and a new
// roster that unticks the hub, removes the phone, or takes a computer off
// its list ends the streams it no longer allows at once (endCarries).

// kakelRange holds the hubs' own addresses for kakel's page.
var kakelRange = netip.MustParsePrefix(network.KakelRange)

// PageAddr is the address a knock for kakel's page names, in place of an
// address in the tunnel (NetEvent.Addr). Only a kakel whose control socket
// said page=1 is knocked so.
const PageAddr = "kakel"

// PageRefused is the WebSocket close code of a stream to a computer the
// hub can't open, with one of the Page… reasons.
const PageRefused websocket.StatusCode = 4000

// Why a stream to a computer can't be opened, as the page is told.
const (
	// PageOffline: the computer's kakel isn't on this hub now.
	PageOffline = "offline"
	// PageOld: its kakel is too old for kakel's page.
	PageOld = "old"
	// PageNotAllowed: it doesn't let phones in now, or this phone may not
	// use it.
	PageNotAllowed = "not-allowed"
	// PageBehind: its roster doesn't have this phone, or this hub, as the
	// hub's does, yet.
	PageBehind = "behind"
	// PageEverythingOff: its kakel has Everything off.
	PageEverythingOff = "everything-off"
	// PageBusy: it, or this hub, carries as many of the page's streams as
	// it may.
	PageBusy = "busy"
)

// The words a kakel refuses a knock for kakel's page with, besides
// RefusePhoneNotIn, RefuseEverythingOff and RefuseBusy, which it says as
// for a phone's other knocks. Any other refusal is PageNotAllowed.
const (
	// RefusePageOff: it doesn't let phones in to kakel now.
	RefusePageOff = "this kakel doesn't let phones in now"
	// RefusePageNotListed: the phone's entry doesn't have this kakel.
	RefusePageNotListed = "that phone may not use this kakel"
	// RefusePageHub: the hub that knocked doesn't show kakel in this
	// kakel's roster.
	RefusePageHub = "the hub that knocked doesn't show kakel"
)

// pageReason is the reason the page is told for a kakel's refusal, why.
// The hub knocks only for what its own roster allows, so a kakel whose
// roster says otherwise is behind.
func pageReason(why string) string {
	switch why {
	case RefusePhoneNotIn, RefusePageNotListed, RefusePageHub:
		return PageBehind
	case RefuseEverythingOff:
		return PageEverythingOff
	case RefuseBusy:
		return PageBusy
	}
	return PageNotAllowed
}

// The limits on the page's streams, each counted with the phones' other
// connections to their kakels (keepCarry).
const (
	// WGPagePerPhone is how many streams one phone's page may hold open at
	// once, to all its computers together: one each, and room for a
	// page that opens again before the hub sees the last one end.
	WGPagePerPhone = 16
	// WGPagePerKakel is how many streams one computer's kakel is carried
	// for pages at once, all phones together. A kakel's own place at the
	// hub is never among them, so no phone keeps a computer from the
	// network.
	WGPagePerKakel = 64
)

// Why a phone gets no answer at kakel's page's address.
const (
	wgKakelOff     = "this hub doesn't show kakel"
	wgKakelElse    = "that isn't this hub's address for kakel"
	wgKakelPort    = "kakel's page is at port 80 only"
	wgKakelNoEntry = "the phone doesn't open kakel in its browser"
	wgKakelNoHub   = "the newest roster doesn't list this hub"
	wgKakelNoList  = "the phone may no longer use that computer"
)

// kakelRouteLocked is who the phone at from is, and what its kakel entry
// says (network.Roster.PhoneKakelOf), when this hub answers it at to; why
// is why not, "" when it does. s.mu is held.
func (s *NetworkServer) kakelRouteLocked(from netip.Addr, to netip.AddrPort) (phone string, k network.PhoneKakel, why string) {
	r := s.rosters.newest()
	if r == nil {
		return "", k, wgNotMapped
	}
	live := r.LivePhones()
	i := -1
	for j, p := range live {
		if p.Addr == from {
			i = j
			break
		}
	}
	if i < 0 {
		return "", k, wgNotAPhone
	}
	phone = live[i].ID
	me, ok := s.ownRelayLocked(r)
	if !ok {
		return phone, k, wgKakelNoHub
	}
	at, ok := r.KakelHubOf(me.Address)
	switch {
	case !ok:
		return phone, k, wgKakelOff
	case at != to.Addr():
		return phone, k, wgKakelElse
	case to.Port() != 80:
		return phone, k, wgKakelPort
	}
	k, ok = r.PhoneKakelOf(phone)
	if !ok {
		return phone, k, wgKakelNoEntry
	}
	return phone, k, ""
}

// pageRefusedNow is why the newest roster no longer allows the stream c of
// kakel's page, "" when it does.
func (s *NetworkServer) pageRefusedNow(c *wgCarry) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	phone, k, why := s.kakelRouteLocked(c.from, c.to)
	if why != "" {
		return why
	}
	if phone != c.phone {
		return wgNotAPhone
	}
	if _, in := s.rosters.newest().Device(c.device); !in || !k.Uses(c.device) {
		return wgKakelNoList
	}
	return ""
}

// kakelLinkLocked is the link to kakel's page on this hub, for the phone
// phone, or "" when the hub shows it none. s.mu is held.
func (s *NetworkServer) kakelLinkLocked(phone string) string {
	r := s.rosters.newest()
	me, ok := s.ownRelayLocked(r)
	if !ok {
		return ""
	}
	at, ok := r.KakelHubOf(me.Address)
	if !ok {
		return ""
	}
	if _, ok := r.PhoneKakelOf(phone); !ok {
		return ""
	}
	return "http://" + at.String() + "/"
}

// wgKakel decides a phone's new connection to an address of KakelRange:
// kakel's page, when this hub shows it to that phone there, and else a
// reset.
func (s *NetworkServer) wgKakel(w *relayWG, req *WGRequest) {
	from, to := req.From.Addr(), req.To
	s.mu.Lock()
	phone, _, why := s.kakelRouteLocked(from, to)
	s.mu.Unlock()
	who := "phone " + network.IDPrefix(phone) + "…"
	if phone == "" {
		who = "phone at " + from.String()
	}
	if why != "" {
		w.logOnce(from, to, why, "hub: WireGuard: reset %s → %s: %s", who, to, why)
		req.Reset()
		return
	}
	c, err := req.Accept()
	if err != nil {
		return
	}
	w.kakelPages.hand(c, w.forHosts(from, to, who, hostsAt(80, to.Addr().String()), s.serveKakel(w, from, to, phone, who)))
}

// serveKakel answers kakel's page at to, to the phone phone at from, which
// the log calls who.
func (s *NetworkServer) serveKakel(w *relayWG, from netip.Addr, to netip.AddrPort, phone, who string) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		// Decided afresh: a roster taken since the connection opened may
		// refuse it.
		s.mu.Lock()
		now, k, why := s.kakelRouteLocked(from, to)
		s.mu.Unlock()
		if why == "" && now != phone {
			why = wgNotAPhone
		}
		guestHeaders(rw, r)
		if why != "" {
			w.logOnce(from, to, why, "hub: WireGuard: refused %s's request to %s: %s", who, to, why)
			rw.Header().Set("Cache-Control", "no-store")
			rw.Header().Set("Connection", "close")
			http.Error(rw, "This hub doesn't show kakel to this phone now.", http.StatusForbidden)
			return
		}
		path := r.URL.Path
		if device, ok := strings.CutPrefix(path, "/to/"); ok {
			s.serveKakelTo(w, rw, r, from, to, phone, who, device)
			return
		}
		// Each answer here is small, or sent a part at a time with a limit
		// of its own (sendFile).
		c := http.NewResponseController(rw)
		_ = c.SetReadDeadline(time.Now().Add(partWithin))
		_ = c.SetWriteDeadline(time.Now().Add(partWithin))
		if !allowed(rw, r, http.MethodGet, http.MethodHead) {
			return
		}
		switch {
		case path == "/":
			s.serveKakelIndex(w, rw, r, from, to, who)
		case path == "/computers":
			s.serveComputers(rw, r, k)
		case strings.HasPrefix(path, "/c/"):
			hash, name, _ := strings.Cut(strings.TrimPrefix(path, "/c/"), "/")
			f := s.pageFile(hash, name)
			if f == nil {
				rw.Header().Set("Cache-Control", "no-store")
				http.NotFound(rw, r)
				return
			}
			// Named by the bundle's hash, which names its every byte.
			rw.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			sendFile(rw, r, f)
		default:
			rw.Header().Set("Cache-Control", "no-store")
			http.NotFound(rw, r)
		}
	}
}

// kakelPolicy is the Content-Security-Policy of kakel's page at at: the
// web client's own files, at the folder its <base> names, and its own
// WebSockets. Some browsers read 'self' as https alone, so the address is
// named too.
func kakelPolicy(at netip.Addr) string {
	return "default-src 'none'; base-uri 'self'; form-action 'none'; frame-ancestors 'none'; " +
		"script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; img-src 'self'; font-src 'self'; frame-src 'self'; " +
		"connect-src 'self' ws://" + at.String()
}

// serveKakelIndex answers the web client's first file, or a page that says
// why the hub has none.
func (s *NetworkServer) serveKakelIndex(w *relayWG, rw http.ResponseWriter, r *http.Request, from netip.Addr, to netip.AddrPort, who string) {
	c, why := s.pageClient()
	if c == nil {
		w.logOnce(from, to, "no client", "hub: WireGuard: %s opened kakel's page, and the hub has no web client for it: %s", who, why)
		var b bytes.Buffer
		d := plainData{Title: "kakel can't open here", Style: template.CSS(pageStyle),
			Why:  "This hub has no web client to open kakel with.",
			More: "Update kakel on the hub to a released version."}
		if err := plainTemplate.Execute(&b, d); err != nil {
			s.logf("hub: WireGuard: kakel's page: %v", err)
		}
		pageHeaders(rw, plainPolicy)
		rw.Header().Set("Retry-After", "60")
		rw.WriteHeader(http.StatusServiceUnavailable)
		if r.Method != http.MethodHead {
			_, _ = rw.Write(b.Bytes())
		}
		return
	}
	h := rw.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", kakelPolicy(to.Addr()))
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", strconv.Itoa(len(c.index)))
	rw.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = rw.Write(c.index)
	}
}

// PageComputers is what GET /computers answers on kakel's page.
type PageComputers struct {
	Computers []PageComputer `json:"computers"`
}

// PageComputer is one computer the phone may use, as the hub knows it.
type PageComputer struct {
	// ID is its device ID.
	ID string `json:"id"`
	// Online says its kakel is on this hub now.
	Online bool `json:"online"`
	// Seen is when it was on this hub last, in Unix milliseconds: now
	// while it is, 0 for never since the hub started.
	Seen int64 `json:"seen"`
	// Page says its kakel takes kakel's page's streams (page=1), as it
	// said when it was here last.
	Page bool `json:"page"`
}

// serveComputers answers the computers the phone of entry k may use, by
// the newest roster, in its order.
func (s *NetworkServer) serveComputers(rw http.ResponseWriter, r *http.Request, k network.PhoneKakel) {
	out := PageComputers{Computers: []PageComputer{}}
	now := time.Now()
	s.mu.Lock()
	if roster := s.rosters.newest(); roster != nil {
		for _, d := range roster.Devices {
			if !k.Uses(d.ID) {
				continue
			}
			c := PageComputer{ID: d.ID, Page: s.pageSaid[d.ID]}
			ctl := s.controls[d.ID]
			c.Online = ctl != nil && !s.quiet[d.ID]
			switch {
			case c.Online:
				c.Seen = now.UnixMilli()
			case !s.lastSeen[d.ID].IsZero():
				c.Seen = s.lastSeen[d.ID].UnixMilli()
			}
			out.Computers = append(out.Computers, c)
		}
	}
	s.mu.Unlock()
	b, _ := json.Marshal(out)
	h := rw.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", strconv.Itoa(len(b)))
	rw.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = rw.Write(b)
	}
}

// pageOrigin reports whether origin is kakel's page at at: the WebSocket
// was opened by the page itself, not by another that the phone's browser
// shows.
func pageOrigin(origin string, at netip.Addr) bool {
	return origin == "http://"+at.String() || origin == "http://"+at.String()+":80"
}

// serveKakelTo carries the WebSocket of the page to the computer device:
// it knocks the computer's kakel, and joins the stream it brings to the
// page's until either ends.
func (s *NetworkServer) serveKakelTo(w *relayWG, rw http.ResponseWriter, r *http.Request, from netip.Addr, to netip.AddrPort, phone, who, device string) {
	if !upgrading(r) {
		rw.Header().Set("Cache-Control", "no-store")
		http.Error(rw, noUpgrade, http.StatusUpgradeRequired)
		return
	}
	if !pageOrigin(r.Header.Get("Origin"), to.Addr()) {
		w.logOnce(from, to, "origin", "hub: WireGuard: refused %s's stream to a computer: another page opened it (status 403)", who)
		rw.Header().Set("Cache-Control", "no-store")
		http.Error(rw, "kakel's page opens its own streams only.", http.StatusForbidden)
		return
	}
	// A stream lives as long as the page uses it: none of what an earlier
	// request on its connection was given holds for it.
	rc := http.NewResponseController(rw)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
	ws, err := accept(rw, r)
	if err != nil {
		return
	}
	defer func() { _ = ws.CloseNow() }()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	short := network.IDPrefix(device) + "…"
	if device == "" || len(device) > 128 {
		short = "a computer"
	}
	refuse := func(reason, why string) {
		w.logOnce(from, to, "to: "+why, "hub: WireGuard: %s's page can't reach %s: %s (closed as %s; more like it are left out for a minute)",
			who, short, why, reason)
		_ = ws.Close(PageRefused, reason)
	}
	s.mu.Lock()
	now, k, why := s.kakelRouteLocked(from, to)
	known := false
	if r := s.rosters.newest(); r != nil {
		_, known = r.Device(device)
	}
	ctl := s.controls[device]
	quiet := s.quiet[device]
	s.mu.Unlock()
	switch {
	case why != "" || now != phone:
		refuse(PageNotAllowed, "the phone may no longer open kakel here")
		return
	case !known || !k.Uses(device):
		refuse(PageNotAllowed, "the phone may not use that computer")
		return
	case ctl == nil || quiet:
		refuse(PageOffline, "its kakel isn't on this hub now")
		return
	case !ctl.page:
		refuse(PageOld, "its kakel is too old for kakel's page")
		return
	}
	held := &wgCarry{page: true, from: from, to: to, who: who, phone: phone, device: device, port: PageAddr, cancel: cancel}
	if !w.keepCarry(held) {
		refuse(PageBusy, "it, or this phone, has as many of the page's streams as it may")
		return
	}
	defer w.dropCarry(held)
	// A roster taken since the route was worked out, before this was kept,
	// is looked at here; a later one finds it kept.
	s.endIfRefused(w, held)
	near := newEarly(carried(ctx, ws))
	ask, cancelAsk := context.WithTimeout(ctx, WGAnswerLimit)
	go func() {
		// The page that leaves meanwhile is knocked for no more.
		select {
		case <-near.gone:
		case <-ask.Done():
		}
		cancelAsk()
	}()
	far, done, err := s.splice.askPhone(ask, ctl.h, phone, PageAddr)
	cancelAsk()
	if held.isEnded() {
		if err == nil {
			_ = far.Close(websocket.StatusGoingAway, "the phone may no longer use this kakel")
			done()
		}
		refuse(PageNotAllowed, "the newest roster doesn't allow it")
		return
	}
	if err != nil {
		var no *KnockRefused
		switch {
		case ctx.Err() != nil:
			// The page left.
		case errors.As(err, &no) && no.Lost:
			refuse(PageOffline, "its kakel's stream could not be taken: "+no.Why)
		case errors.As(err, &no):
			refuse(pageReason(no.Why), "its kakel refused: "+no.Why)
		case errors.Is(err, errBusy):
			refuse(PageBusy, "its kakel has as many phones' connections waiting as it takes")
		case errors.Is(err, errLeft):
			refuse(PageOffline, "its kakel left the hub")
		default:
			refuse(PageOffline, "its kakel didn't answer")
		}
		return
	}
	defer done()
	w.logOnce(from, to, wgOpened, "hub: WireGuard: %s's page carried to %s (more like it are left out for a minute)", who, short)
	held.now(func() {
		// Said to the page first, then cut: a stream the roster no
		// longer allows ends at once.
		go func() {
			_ = ws.Close(PageRefused, PageNotAllowed)
			cancel()
		}()
		time.AfterFunc(time.Second, cancel)
	})
	go func() {
		select {
		case <-w.stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	join(cancel, near, carried(ctx, far))
}
