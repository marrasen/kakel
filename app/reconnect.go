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
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
)

// Reconnecting. A connection to a kakel of the user's own, reached by remote access rather than through a share, that
// drops is made again by itself, with no question: soon at first, then less often, and at once as the computer wakes
// or its network changes. Its panes here wait, saying so, and each shows the same pane there again once it is back.
// So is one to a server with tunnels open that connect automatically (reconnectserver.go).

// rejoin is a dropped connection being made again: to a kakel of the user's own, or to a server.
type rejoin struct {
	// server says it is to a server, over SSH, which has no panes waiting: only tunnels.
	server bool
	// name is the machine it is to.
	name machines.ID
	// was is what its panes here showed there and still wait to show: the pane here by the ID there. run is the run
	// of kakel there that showed them.
	was map[string]string
	run string
	// again is how it is connected to again.
	again ConnectWindow
	// tries counts the tries made, timer is the next, trying says one is on its way, and soon has the next made at
	// once.
	tries  int
	timer  *time.Timer
	trying bool
	soon   bool
	// stuck says the tries stopped on a sign-in only the user can answer, and its panes ended to be reconnected.
	stuck bool
	// since is when the connection on was first found to be to another run of that kakel, whose windows are waited for.
	since time.Time
	on    *machines.Window
	// shown says its panes were shown again on the connection made. rest opens the tabs left once they are, and
	// restDone is called in its place should it stop first.
	shown          bool
	rest, restDone func()
	// stop ends the watch for the computer waking and its network changing.
	stop context.CancelFunc
}

// rejoinPaces are the waits before each try to connect again, the last over and over.
var rejoinPaces = []time.Duration{300 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second,
	8 * time.Second, 15 * time.Second, 30 * time.Second}

// wakeEvery is how often the watch for waking and networks changing looks.
var wakeEvery = 2 * time.Second

// dropWait is how long a pane that ended with no status waits to hear whether its whole connection dropped.
var dropWait = 2 * time.Second

// halt stops r's tries.
func (r *rejoin) halt() {
	if r.timer != nil {
		r.timer.Stop()
	}
	if r.stop != nil {
		r.stop()
	}
}

// holds reports whether pane id waits for r.
func (r *rejoin) holds(id string) bool {
	return slices.Contains(slices.Collect(maps.Values(r.was)), id)
}

// ownWindow reports whether w, the connection to name, is to a kakel of the user's own: remote access to the whole
// of it, rather than a share.
func (a *app) ownWindow(name machines.ID, w *machines.Window) bool {
	return a.mshares[name] == nil && w.Serve.Whole()
}

// comesBack reports whether w, the connection to name that dropped, is made again by itself: one to a kakel of the
// user's own, or one being made again already. One that went before it said anything of itself cannot say it is the
// user's own: a kakel whose windows are kept is taken for one, unless it was connected to for a share.
func (a *app) comesBack(name machines.ID, w *machines.Window) bool {
	if a.ownWindow(name, w) || a.rejoins[name] != nil {
		return true
	}
	return w.Serve.Run() == "" && a.mshares[name] == nil && a.keepsWindows(name)
}

// reconnectOwn makes the dropped connection w to name again by itself, its panes here waiting for it.
func (a *app) reconnectOwn(name machines.ID, w *machines.Window) {
	r := &rejoin{name: name, was: map[string]string{}, run: w.Serve.Run(),
		again: ConnectWindow{Addr: w.Addr, KeyFile: w.KeyFile, ID: name, Via: w.Via, ViaSet: true, Only: true, InPlace: true, NoAsk: true}}
	for farID, id := range w.Bound {
		// A pane whose program ended before the drop stays ended
		if !a.paneNamed(id).Ended || a.restarting[id] {
			r.was[farID] = id
		}
	}
	if old := a.rejoins[name]; old != nil {
		// Dropped again before every pane was shown again: those still waiting wait on
		old.halt()
		for farID, id := range old.was {
			if _, ok := r.was[farID]; !ok {
				r.was[farID] = id
			}
		}
		r.run = old.run
		r.rest, r.restDone = old.rest, old.restDone
	}
	a.rejoins[name] = r
	for _, id := range r.was {
		a.waitForRejoin(id)
	}
	ctx, cancel := context.WithCancel(a.ctx)
	r.stop = cancel
	go watchWake(ctx, func() { a.events <- func() { a.wokeFor(name, r) } })
	a.nextRejoin(name, r)
}

// waitForRejoin has pane id wait for its connection, saying so.
func (a *app) waitForRejoin(id string) {
	delete(a.dropWaits, id)
	a.setPane(id, func(p *Pane) { p.Reconnecting, p.Ended = true, false })
	if t := a.terminal(id); t != nil && t.Asking() != "" {
		t.Ask("")
	}
}

// rejoining reports whether pane id waits for its connection to come back.
func (a *app) rejoining(id string) bool {
	r := a.rejoins[a.machineOf(id)]
	return r != nil && !r.stuck && r.holds(id)
}

// waitsForDrop has pane id, ended with no status on a window of the user's own, wait to hear whether the whole
// connection dropped, and reports whether it waits. It is ended again, with ask, once that is known.
func (a *app) waitsForDrop(id string, ask bool) bool {
	t := a.terminal(id)
	if t == nil || !t.Exited() {
		return false
	}
	// known says it said how it ended, which a connection that dropped does not
	why, over := t.Ending()
	known := over && !errors.Is(why, serve.ErrNoEnding)
	if waiting, ok := a.dropWaits[id]; ok {
		if waiting && known {
			// Its status came in: an end of its own
			delete(a.dropWaits, id)
			return false
		}
		return waiting
	}
	name := a.machineOf(id)
	w := a.machines.Get(name).Window
	if known || w == nil || w.Gone == nil || !a.ownWindow(name, w) || !slices.Contains(slices.Collect(maps.Values(w.Bound)), id) {
		return false
	}
	a.dropWaits[id] = true
	go func() {
		select {
		case <-w.Gone:
		case <-time.After(dropWait):
		case <-a.ctx.Done():
			return
		}
		a.events <- func() {
			if !a.dropWaits[id] {
				return
			}
			a.dropWaits[id] = false
			a.endPane(id, ask)
			delete(a.dropWaits, id)
		}
	}()
	return true
}

// nextRejoin tries r again once its wait is over.
func (a *app) nextRejoin(name machines.ID, r *rejoin) {
	d := rejoinPaces[min(r.tries, len(rejoinPaces)-1)]
	r.tries++
	if r.soon {
		r.soon, d = false, 0
	}
	if r.timer != nil {
		r.timer.Stop()
	}
	r.timer = time.AfterFunc(d, func() { a.events <- func() { a.tryRejoin(name, r) } })
}

// wokeFor tries r at once as the computer wakes or its network changes, giving up a try on its way, which may wait
// on a network that went.
func (a *app) wokeFor(name machines.ID, r *rejoin) {
	if a.rejoins[name] != r || r.stuck {
		return
	}
	if !r.trying {
		a.tryRejoin(name, r)
		return
	}
	r.soon = true
	if cancel := a.machines.Get(name).Dialing; cancel != nil {
		cancel()
	}
}

// tryRejoin connects to name again for r, unless a try is on its way or it is connected already.
func (a *app) tryRejoin(name machines.ID, r *rejoin) {
	if a.gone || a.rejoins[name] != r || r.stuck || r.trying || a.machines.Get(name).Window != nil {
		return
	}
	if r.server && a.machines.Get(name).Dialing != nil {
		// The user connects to it already
		a.nextRejoin(name, r)
		return
	}
	r.trying = true
	if r.timer != nil {
		r.timer.Stop()
	}
	failed := func(err error) {
		r.trying = false
		if a.rejoins[name] != r || a.gone {
			return
		}
		logLine(a.machines.Get(name).Log, "", "not back yet: "+oneLine(err.Error()))
		if signInRefused(err) {
			a.rejoinStuck(name, r, err)
			return
		}
		if _, gone := errors.AsType[notListedError](err); gone && r.server {
			a.stopRejoin(name, r)
			return
		}
		a.nextRejoin(name, r)
	}
	then := func(err error) {
		if err != nil {
			failed(err)
			return
		}
		r.trying = false
	}
	var err error
	if r.server {
		err = a.dialServerBack(name, r, then)
	} else {
		err = a.reachWindow(r.again, true, then)
	}
	if err != nil {
		failed(err)
	}
}

// signInRefused reports whether err is a sign-in that trying again will not mend: one with a question to answer, a
// host key that changed, or a key turned away.
func signInRefused(err error) bool {
	return errors.Is(err, errNoAsking) || errors.Is(err, remote.ErrHostKeyRefused) || remote.Refused(err)
}

// signInWords says in words why a sign-in that trying again will not mend failed.
func signInWords(err error) string {
	switch {
	case errors.Is(err, remote.ErrHostKeyRefused):
		return "Its host key was not accepted."
	case remote.Refused(err):
		return "It no longer lets your key in."
	}
	return "Signing in needs you to answer a question."
}

// rejoinStuck stops trying r, which only the user can sign in to, and has its panes end, saying so, to be
// reconnected from.
func (a *app) rejoinStuck(name machines.ID, r *rejoin, err error) {
	r.halt()
	a.tunnelsNotBack(name)
	if r.server {
		delete(a.rejoins, name)
		log.Printf("stopped reconnecting to %s: %s", oneLine(a.machines.Name(name)), oneLine(err.Error()))
		a.failed("Couldn't reconnect to "+a.machines.Name(name), signInWords(err)+" Connect to it to open its tunnels again.")
		return
	}
	r.stuck = true
	log.Printf("stopped reconnecting to the kakel %s: %s", oneLine(a.machines.Name(name)), oneLine(err.Error()))
	a.failed("Couldn't reconnect to "+a.machines.Name(name), signInWords(err)+" Choose Reconnect in one of its panes to sign in.")
	for _, id := range r.was {
		if a.has(id) {
			a.setPane(id, func(p *Pane) { p.Reconnecting = false })
			a.endPane(id, true)
		}
	}
	a.keptNotBack(name, signInWords(err)+" Choose Retry to sign in.")
}

// signInAgain connects to name again for r, which stopped on a sign-in, asking what it has to.
func (a *app) signInAgain(name machines.ID, r *rejoin) error {
	in := r.again
	in.NoAsk = false
	return a.reachWindow(in, false, func(err error) {
		if err == nil {
			return
		}
		// Said by the connection already: the question goes back up, to be answered again
		for _, id := range r.was {
			if t := a.terminal(id); t != nil && t.Exited() {
				a.askAgain(id)
			}
		}
	})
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
	r.stuck = false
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

// showAgainOn shows each pane here that waited for r the pane it showed on window w before, or, with kakel there
// started again meanwhile, its tabs in turn. One with nothing to show, or that the connection could not show again,
// ends, and says so. Should w drop meanwhile, those not shown yet wait for the next connection.
func (a *app) showAgainOn(name machines.ID, w *machines.Window, r *rejoin) {
	if a.rejoins[name] != r || a.machines.Get(name).Window != w {
		return
	}
	if w.Serve.Run() == "" && r.run != "" {
		// It went before it said what it has open: it drops, and the panes wait on
		return
	}
	// Started again there, its panes have new IDs: the panes here take its tabs in turn, which it keeps in order
	if w.Serve.Run() != r.run {
		if r.since.IsZero() {
			// By what no pane of the new run is called
			was := map[string]string{}
			for key, id := range r.was {
				was["was "+key] = id
			}
			r.was = was
		}
		if r.on != w {
			r.on, r.since = w, time.Now()
		}
		if a.mirroredLate(name, w) && time.Since(r.since) < broughtBackWait {
			// Its windows come back one by one
			go func() {
				select {
				case <-time.After(lateLook):
				case <-a.ctx.Done():
					return
				}
				select {
				case a.events <- func() { a.showAgainOn(name, w, r) }:
				case <-a.ctx.Done():
				}
			}()
			return
		}
		log.Printf("the kakel %s started again meanwhile, so its panes here show its tabs as they are now", oneLine(a.machines.Name(name)))
		tabs := a.pairRestarted(name, w, r)
		was := map[string]string{}
		for key, id := range r.was {
			if farID := tabs[key]; farID != "" {
				was[farID] = id
			} else {
				// Ended below, by a key the new run does not have
				was[key] = id
			}
		}
		r.was, r.run = was, w.Serve.Run()
	}
	for key, id := range r.was {
		t := a.terminal(id)
		if t == nil || !a.has(id) {
			delete(r.was, key)
			continue
		}
		open, ok := w.Serve.OpenNamed(key)
		if !t.Exited() || !ok {
			delete(r.was, key)
			a.setPane(id, func(p *Pane) { p.Reconnecting = false })
			if t.Exited() {
				log.Printf("%s: it is no longer open on %s", a.paneForLog(a.paneNamed(id)), oneLine(a.machines.Name(name)))
				a.endPane(id, true)
			}
			continue
		}
		size := t.Size()
		go func() {
			sess, err := w.Serve.Attach(open, size.Cols, size.Rows)
			a.events <- func() {
				if a.rejoins[name] != r || a.machines.Get(name).Window != w || a.terminal(id) != t {
					// Dropped, cleared or closed meanwhile
					if err == nil {
						_ = sess.Close()
					}
					if a.rejoins[name] == r && a.machines.Get(name).Window == w {
						delete(r.was, key)
						a.rejoinDone(name, r)
					}
					return
				}
				if err != nil {
					// Failed as the connection dropped, it waits for the next one
					a.afterGone(w, func() { a.notShownAgain(name, w, r, key, id, err) })
					return
				}
				delete(r.was, key)
				a.setPane(id, func(p *Pane) { p.Reconnecting = false })
				a.bindFar(w, key, id)
				if err := a.restarted(id, t, sess); err != nil {
					a.failed("Couldn't show "+a.paneNamed(id).Title+" again", err.Error())
					a.endPane(id, true)
				}
				a.rejoinDone(name, r)
			}
		}()
	}
	r.shown = true
	if open := r.rest; open != nil {
		r.rest, r.restDone = nil, nil
		open()
	}
	a.rejoinDone(name, r)
}

// afterShown runs open once the panes waiting for r show theirs again, or done should r stop first.
func (a *app) afterShown(r *rejoin, open, done func()) {
	if r.rest != nil {
		// Tabs open once
		done()
		return
	}
	r.rest, r.restDone = open, done
}

// lateLook is how often a kakel that started again is looked at for the windows shown here.
const lateLook = 100 * time.Millisecond

// windowNamed is the window called name of the kakel connected to as w.
func windowNamed(w *machines.Window, name string) (serve.WindowLayout, bool) {
	for _, l := range w.Serve.Layout() {
		if name != "" && l.Name == name && l.Root != nil {
			return l, true
		}
	}
	return serve.WindowLayout{}, false
}

// mirroredLate reports whether a window here shows one of the kakel name, connected to as w, that w does not have, by
// its name.
func (a *app) mirroredLate(name machines.ID, w *machines.Window) bool {
	return slices.ContainsFunc(a.wins, func(win *ownWin) bool {
		if win.gone || win.mirror == nil || win.mirror.machine != name || win.mirror.name == "" {
			return false
		}
		_, ok := windowNamed(w, win.mirror.name)
		return !ok
	})
}

// pairRestarted pairs the panes here that wait for r with the tabs window w of the kakel name has open and no pane
// here shows, in the order of both, and returns the tab for each by its key in r.was. Those of a window here that
// shows one there take that window's tabs, found by its name, and no others.
func (a *app) pairRestarted(name machines.ID, w *machines.Window, r *rejoin) map[string]string {
	keyOf := map[string]string{}
	for key, id := range r.was {
		keyOf[id] = key
	}
	var free []string
	for _, tab := range ownTabs(w.Serve.Opens(), w.Serve.Layout()) {
		if p, ok := w.Bound[tab]; !ok || !a.has(p) {
			free = append(free, tab)
		}
	}
	out := map[string]string{}
	pair := func(panes, tabs []string) {
		for _, id := range panes {
			key, ok := keyOf[id]
			t := a.terminal(id)
			// One that showed a machine the kakel reaches has no tab of its own there to take
			if !ok || t == nil || !t.Exited() || a.farHost[id] != "" || len(tabs) == 0 {
				continue
			}
			out[key], tabs = tabs[0], tabs[1:]
		}
	}
	mirrored := map[string]bool{}
	for _, win := range a.wins {
		m := win.mirror
		lw := a.layout.Window(win.id)
		if win.gone || m == nil || m.machine != name || m.name == "" || lw == nil {
			continue
		}
		var panes, tabs []string
		walkItems(lw.Root, func(id string) {
			panes = append(panes, id)
			mirrored[id] = true
		})
		l, _ := windowNamed(w, m.name)
		walkServed(l.Root, func(tab string) {
			if i := slices.Index(free, tab); i >= 0 {
				free = slices.Delete(free, i, i+1)
				tabs = append(tabs, tab)
			}
		})
		pair(panes, tabs)
	}
	var rest []string
	for _, p := range a.st.Panes {
		if !mirrored[p.ID] {
			rest = append(rest, p.ID)
		}
	}
	pair(rest, free)
	return out
}

// notShownAgain ends pane id, waiting for r as key, which window w could not show again for err, unless w dropped
// meanwhile.
func (a *app) notShownAgain(name machines.ID, w *machines.Window, r *rejoin, key, id string, err error) {
	if a.rejoins[name] != r || a.machines.Get(name).Window != w || r.was[key] != id {
		return
	}
	delete(r.was, key)
	a.setPane(id, func(p *Pane) { p.Reconnecting = false })
	a.failed("Couldn't show "+a.paneNamed(id).Title+" again", err.Error())
	a.endPane(id, true)
	a.rejoinDone(name, r)
}

// afterGone runs f on the program's goroutine once kakel has let go of window w, or after dropWait should it stay.
func (a *app) afterGone(w *machines.Window, f func()) {
	go func() {
		select {
		case <-w.Gone:
		case <-time.After(dropWait):
		case <-a.ctx.Done():
			return
		}
		a.events <- f
	}()
}

// rejoinDone forgets r, connected to name again, once every pane that waited for it is shown again.
func (a *app) rejoinDone(name machines.ID, r *rejoin) {
	if len(r.was) == 0 && a.rejoins[name] == r {
		delete(a.rejoins, name)
		// Its windows here take up how it is now, trying again what failed before
		for _, w := range a.wins {
			if w.mirror != nil && w.mirror.machine == name {
				clear(w.mirror.failed)
			}
		}
		a.mirrorsHeard(name)
	}
}

// giveUpRejoin stops connecting to name again, and has the panes that waited for it say their connection ended.
func (a *app) giveUpRejoin(name machines.ID) {
	r := a.rejoins[name]
	if r == nil {
		return
	}
	a.stopRejoin(name, r)
	for _, id := range r.was {
		if a.has(id) {
			a.setPane(id, func(p *Pane) { p.Reconnecting = false })
			a.endPane(id, true)
		}
	}
}

// stopRejoin stops r's tries for name, with the one on its way.
func (a *app) stopRejoin(name machines.ID, r *rejoin) {
	r.halt()
	delete(a.rejoins, name)
	a.tunnelsNotBack(name)
	if done := r.restDone; done != nil {
		r.rest, r.restDone = nil, nil
		done()
	}
	if cancel := a.machines.Get(name).Dialing; r.trying && cancel != nil {
		cancel()
	}
	if !a.gone {
		a.keptNotBack(name, "Connecting again was stopped.")
	}
}

// stopRejoins stops every connection being made again, as kakel leaves.
func (a *app) stopRejoins() {
	for name, r := range a.rejoins {
		a.stopRejoin(name, r)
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

// pingOnWake has window w, the connection to name, asked for an answer each time the computer wakes or its network
// changes, once it has said what it has open, and closed should none come, to be made again. It stops once gone closes.
func (a *app) pingOnWake(name machines.ID, w *machines.Window, gone <-chan struct{}) {
	select {
	case <-w.Serve.Listed():
	case <-gone:
		return
	case <-a.ctx.Done():
		return
	}
	a.events <- func() {
		if a.machines.Get(name).Window != w || !a.ownWindow(name, w) {
			return
		}
		called := oneLine(a.machines.Name(name))
		ctx, cancel := context.WithCancel(a.ctx)
		go func() {
			<-gone
			cancel()
		}()
		go watchWake(ctx, func() {
			go func() {
				if err := w.Serve.Ping(pingWait); errors.Is(err, serve.ErrNoAnswer) && ctx.Err() == nil {
					log.Printf("the kakel %s did not answer after waking, so it is connected to again", called)
					_ = w.Serve.Close()
				}
			}()
		})
	}
}

// pingWait is how long a connection has to answer after the computer wakes.
var pingWait = 5 * time.Second
