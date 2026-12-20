package app

import (
	"context"
	"log"
	"slices"
	"time"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"
)

// Reconnecting to servers. A connection to a server that drops with tunnels open that connect automatically is made
// again by itself, as one to a kakel of the user's own is, and the tunnels open again over it.

// steadyAfter is how long a connection to a server has to last for the next drop to be tried again as soon as the first.
const steadyAfter = time.Minute

// silentFor is how long a connection with tunnels that connect automatically goes unanswered before it is closed, to
// be made again. A variable for the tests.
var silentFor = 30 * time.Second

// reconnectServer makes the dropped connection to the server name, which lasted lived, again by itself, where tunnels
// wait for it.
func (a *app) reconnectServer(name machines.ID, lived time.Duration) {
	if a.gone || a.rejoins[name] != nil || !a.tunnelsWait(name) {
		return
	}
	r := &rejoin{server: true, name: name}
	if lived < steadyAfter {
		r.tries = a.rejoinTries[name]
	}
	a.rejoins[name] = r
	log.Printf("connecting to %s again, for its tunnels", oneLine(a.machines.Name(name)))
	ctx, cancel := context.WithCancel(a.ctx)
	r.stop = cancel
	go watchWake(ctx, func() { a.events <- func() { a.wokeFor(name, r) } })
	a.nextRejoin(name, r)
}

// dialServerBack connects to the server name again for r, asking nothing. then hears how it went.
func (a *app) dialServerBack(name machines.ID, r *rejoin, then func(error)) error {
	in := ConnectTo{Quiet: true, Only: true, NoAsk: true, back: r}
	if target, _, ok := a.machines.Quick(name); ok {
		in.Target, in.As = target, name
	} else if _, saved := a.machines.Saved(name); saved {
		in.Server = name
	} else {
		return errNotListed(a.machines.Name(name))
	}
	return a.connectThen(in, then)
}

// serverBack hears that the server name is connected to, by itself where byItself says so, or by the user, and stops
// the tries.
func (a *app) serverBack(name machines.ID, byItself bool) {
	r := a.rejoins[name]
	if r == nil {
		delete(a.rejoinTries, name)
		return
	}
	r.halt()
	delete(a.rejoins, name)
	a.rejoinTries[name] = r.tries
	if !byItself {
		return
	}
	a.worked("Reconnected to "+a.machines.Name(name), "", "")
}

// tunnelsWait reports whether a tunnel over the machine name waits for it to be connected to again.
func (a *app) tunnelsWait(name machines.ID) bool {
	return slices.ContainsFunc(a.st.Tunnels, func(t Tunnel) bool { return t.Reconnecting && t.Machine.Of(name) })
}

// tunnelsNotBack has the tunnels still waiting for the machine name say they stopped.
func (a *app) tunnelsNotBack(name machines.ID) {
	for _, t := range slices.Clone(a.st.Tunnels) {
		if t.Reconnecting && t.Machine.Of(name) {
			a.setTunnel(t.ID, func(t *Tunnel) { t.Reconnecting, t.Note = false, "stopped" })
		}
	}
}

// stopIdleRejoin stops connecting to the server m again once no tunnel waits for it.
func (a *app) stopIdleRejoin(m machines.ID) {
	if r := a.rejoins[m]; r != nil && r.server && !a.tunnelsWait(m) {
		a.stopRejoin(m, r)
	}
}

// unanswered closes conn, the connection to the server id, which has not answered for silentFor, where tunnels that
// connect automatically are open over it, for it to be made again.
func (a *app) unanswered(id machines.ID, conn *remote.Conn) {
	a.quiet = true
	if a.gone || a.machines.Get(id).Conn != conn ||
		!slices.ContainsFunc(a.st.Tunnels, func(t Tunnel) bool { return t.Live && t.Machine == id && a.autoTunnel(t) }) {
		return
	}
	called := oneLine(a.machines.Name(id))
	go func() {
		// The jump hosts it goes through may be what went: the furthest one silent takes the rest with it
		var dead *remote.Conn
		for c := conn; c != nil; c = c.Via() {
			ctx, cancel := context.WithTimeout(a.ctx, pingWait)
			_, err := c.Ping(ctx)
			cancel()
			if err != nil {
				dead = c
			}
		}
		if dead == nil || a.ctx.Err() != nil {
			return
		}
		log.Printf("%s stopped answering, so it is connected to again", called)
		if err := dead.Close(); err != nil {
			log.Printf("closing the connection to %s: %v", called, err)
		}
	}()
}
