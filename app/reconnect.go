package app

import (
	"context"
	"errors"
	"log"
	"maps"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/machines"
)

// Reconnecting. A connection to a kakel of the user's own, reached by remote access rather than through a share, that
// drops is made again by itself, with no question: soon at first, then less often, and at once as the computer wakes
// or its network changes. Its panes here wait, saying so, and each shows the same pane there again once it is back.

// rejoin is a dropped connection to a kakel of the user's own being made again.
type rejoin struct {
	// was is what its panes here showed there: the pane here by the ID there. run is the run of kakel there that
	// showed them.
	was map[string]string
	run string
	// again is how it is connected to again.
	again ConnectWindow
	// tries counts the tries made, timer is the next, and trying says one is on its way.
	tries  int
	timer  *time.Timer
	trying bool
	// stop ends the watch for the computer waking and its network changing.
	stop context.CancelFunc
}

// rejoinPaces are the waits before each try to connect again, the last over and over.
var rejoinPaces = []time.Duration{300 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second,
	8 * time.Second, 15 * time.Second, 30 * time.Second}

// wakeEvery is how often the watch for waking and networks changing looks.
var wakeEvery = 2 * time.Second

// halt stops r's tries.
func (r *rejoin) halt() {
	if r.timer != nil {
		r.timer.Stop()
	}
	if r.stop != nil {
		r.stop()
	}
}

// ownWindow reports whether w, the connection to name, is to a kakel of the user's own: remote access to the whole
// of it, rather than a share.
func (a *app) ownWindow(name machines.ID, w *machines.Window) bool {
	return a.mshares[name] == nil && w.Serve.Whole()
}

// reconnectOwn makes the dropped connection w to name again by itself, its panes here waiting for it.
func (a *app) reconnectOwn(name machines.ID, w *machines.Window) {
	if old := a.rejoins[name]; old != nil {
		old.halt()
	}
	r := &rejoin{was: maps.Clone(w.Bound), run: w.Serve.Run(),
		again: ConnectWindow{Addr: w.Addr, KeyFile: w.KeyFile, ID: name, Via: w.Via, ViaSet: true, Only: true, InPlace: true, NoAsk: true}}
	a.rejoins[name] = r
	for _, id := range r.was {
		a.waitForRejoin(id)
	}
	ctx, cancel := context.WithCancel(a.ctx)
	r.stop = cancel
	go watchWake(ctx, func() { a.events <- func() { a.tryRejoin(name, r) } })
	a.nextRejoin(name, r)
}

// waitForRejoin has pane id wait for its connection, saying so.
func (a *app) waitForRejoin(id string) {
	a.setPane(id, func(p *Pane) { p.Reconnecting, p.Ended = true, false })
	if t := a.terminal(id); t != nil && t.Asking() != "" {
		t.Ask("")
	}
}

// rejoining reports whether pane id waits for its connection to come back.
func (a *app) rejoining(id string) bool {
	r := a.rejoins[a.machineOf(id)]
	return r != nil && slices.Contains(slices.Collect(maps.Values(r.was)), id)
}

// nextRejoin tries r again once its wait is over.
func (a *app) nextRejoin(name machines.ID, r *rejoin) {
	d := rejoinPaces[min(r.tries, len(rejoinPaces)-1)]
	r.tries++
	if r.timer != nil {
		r.timer.Stop()
	}
	r.timer = time.AfterFunc(d, func() { a.events <- func() { a.tryRejoin(name, r) } })
}

// tryRejoin connects to name again for r, unless a try is on its way or it is connected already.
func (a *app) tryRejoin(name machines.ID, r *rejoin) {
	if a.rejoins[name] != r || r.trying || a.machines.Get(name).Window != nil {
		return
	}
	r.trying = true
	if r.timer != nil {
		r.timer.Stop()
	}
	failed := func(err error) {
		r.trying = false
		if a.rejoins[name] != r {
			return
		}
		logLine(a.machines.Get(name).Log, "", "not back yet: "+oneLine(err.Error()))
		a.nextRejoin(name, r)
	}
	err := a.reachWindow(r.again, true, func(err error) {
		if err != nil {
			failed(err)
			return
		}
		r.trying = false
		a.rejoined(name)
	})
	if err != nil {
		failed(err)
	}
}

// rejoined hears that name is connected to again, by itself or by the user, and shows its panes here the same panes
// there again, once it has said what it has open.
func (a *app) rejoined(name machines.ID) {
	r := a.rejoins[name]
	w := a.machines.Get(name).Window
	if r == nil || w == nil {
		return
	}
	r.halt()
	delete(a.rejoins, name)
	a.machines.At(name).Dropped = false
	log.Printf("connected to the kakel %s again", oneLine(a.machines.Name(name)))
	go func() {
		select {
		case <-w.Serve.Listed():
		case <-a.ctx.Done():
			return
		}
		a.events <- func() { a.showAgainOn(name, w, r) }
	}()
}

// showAgainOn shows each pane here that waited for r the pane it showed on window w before. One whose pane there has
// gone, or that the connection could not show again, ends, and says so.
func (a *app) showAgainOn(name machines.ID, w *machines.Window, r *rejoin) {
	for farID, id := range r.was {
		t := a.terminal(id)
		if t == nil || !a.has(id) {
			continue
		}
		a.setPane(id, func(p *Pane) { p.Reconnecting = false })
		open, ok := w.Serve.OpenNamed(farID)
		if a.machines.Get(name).Window != w || w.Serve.Run() != r.run || !ok {
			log.Printf("%s: it is no longer open on %s", a.paneForLog(a.paneNamed(id)), oneLine(a.machines.Name(name)))
			a.endPane(id, true)
			continue
		}
		size := t.Size()
		go func() {
			sess, err := w.Serve.Attach(open, size.Cols, size.Rows)
			a.events <- func() {
				if a.terminal(id) != t {
					if err == nil {
						_ = sess.Close()
					}
					return
				}
				if err == nil {
					a.bindFar(w, farID, id)
					err = a.restarted(id, t, sess)
				}
				if err != nil {
					a.failed("Couldn't show "+a.paneNamed(id).Title+" again", err.Error())
					a.endPane(id, true)
				}
			}
		}()
	}
}

// giveUpRejoin stops connecting to name again, and has the panes that waited for it say their connection ended.
func (a *app) giveUpRejoin(name machines.ID) {
	r := a.rejoins[name]
	if r == nil {
		return
	}
	r.halt()
	delete(a.rejoins, name)
	for _, id := range r.was {
		if a.has(id) {
			a.setPane(id, func(p *Pane) { p.Reconnecting = false })
			a.endPane(id, true)
		}
	}
}

// lostWords says in words why a connection was lost, for err as the connection gave it.
func lostWords(err error) string {
	if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
		return "It stopped answering."
	}
	return "The connection broke."
}

// watchWake calls nudge as the computer wakes from sleep, or its network changes, until ctx ends.
func watchWake(ctx context.Context, nudge func()) {
	t := time.NewTicker(wakeEvery)
	defer t.Stop()
	read := netAddrs
	last, addrs := time.Now(), read()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		now := time.Now()
		// The wall clock runs on while the computer sleeps, and the monotonic one does not
		slept := now.Round(0).Sub(last.Round(0))-now.Sub(last) > wakeEvery
		last = now
		if got := read(); slept || got != addrs {
			addrs = got
			nudge()
		}
	}
}

// netAddrs reads the computer's network addresses; a variable so a test can change them.
var netAddrs = readNetAddrs

// readNetAddrs is the computer's network addresses, written down, and "" where they cannot be read.
func readNetAddrs() string {
	as, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	out := make([]string, len(as))
	for i, a := range as {
		out[i] = a.String()
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}
