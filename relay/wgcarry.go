//go:build !js

package relay

import (
	"context"
	"errors"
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
	wgNotCarried = "this relay doesn't carry that address"
	wgAway       = "its kakel isn't on this relay now"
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

// wgPhone decides a phone's new TCP connection: to the kakel the map
// names, when this relay carries it and the kakel is here and takes
// phones' streams and brings one. Every other way, the phone gets a
// reset and the log says why. The relay's own start page and offline
// pages come with #412.
func (s *NetworkServer) wgPhone(req *WGRequest) {
	w := s.wireGuard()
	if w == nil {
		req.Reset()
		return
	}
	from, to := req.From.Addr(), req.To
	s.mu.Lock()
	rt := s.phoneRouteLocked(from, to, w.pub)
	s.mu.Unlock()
	who := "phone " + network.IDPrefix(rt.phone.ID) + "…"
	if rt.phone.ID == "" {
		who = "phone at " + from.String()
	}
	if rt.why != "" {
		w.logOnce(from, to, rt.why, "network relay: WireGuard: reset %s → %s: %s", who, to, rt.why)
		req.Reset()
		return
	}
	far, done, err := s.splice.askPhone(req.Context(), rt.ctl.h, rt.phone.ID, to.String())
	if err != nil {
		var no *KnockRefused
		why := ""
		switch {
		case errors.As(err, &no) && no.Lost:
			why = "its kakel's stream could not be taken: " + no.Why
		case errors.As(err, &no):
			why = "its kakel refused"
			if no.Why != "" {
				why += ": " + no.Why
			}
		case errors.Is(err, errBusy):
			why = "its kakel has as many phones' connections waiting as it takes"
		case errors.Is(err, errLeft):
			why = "its kakel left the relay"
		default:
			why = "its kakel didn't answer"
		}
		w.logOnce(from, to, why, "network relay: WireGuard: reset %s → %s (%s on %s): %s", who, to, rt.entry.Port,
			network.IDPrefix(rt.entry.Device)+"…", why)
		req.Reset()
		return
	}
	conn, err := req.Accept()
	if err != nil {
		_ = far.Close(websocket.StatusGoingAway, "the phone's connection could not be taken")
		done()
		return
	}
	w.logOnce(from, to, "opened", "network relay: WireGuard: %s → %s carried to %s on %s (more like it are left out for a minute)",
		who, to, rt.entry.Port, network.IDPrefix(rt.entry.Device)+"…")
	go func() {
		defer done()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-w.stop:
				cancel()
			case <-ctx.Done():
			}
		}()
		join(cancel, conn, carried(ctx, far))
	}()
}

// wgLogKey is what one line a minute is kept for: a phone, the address
// it opened, and what is said of it.
type wgLogKey struct {
	from netip.Addr
	to   netip.AddrPort
	what string
}

// wgLogs keeps when each line was last logged.
type wgLogs struct {
	mu   sync.Mutex
	last map[wgLogKey]time.Time
}

// logOnce logs a line about the phone at from opening to, at most once
// a minute for each what.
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
