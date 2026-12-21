package app

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
)

// The user's own kakels. One joined by remote access, its Everything, is saved in Machines, opens its tabs as they
// were when connected to, and is connected to again as kakel starts.

// rememberOwn saves window name, a quick connection reached at addr as in says, in Machines, and returns its ID there.
func (a *app) rememberOwn(name machines.ID, addr string, in ConnectWindow) (machines.ID, error) {
	if a.book == nil {
		return "", errors.New("the saved servers could not be read")
	}
	h := remote.Host{Window: true, Via: string(in.Via)}
	if k := strings.TrimSpace(in.KeyFile); k != "" {
		h.Identities = []string{k}
	}
	if relay.IsLink(addr) {
		l, err := relay.ParseLink(addr)
		if err != nil {
			return "", err
		}
		h.Address, h.Code = l.Relay.String(), l.Code
	} else {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return "", err
		}
		if h.Port, err = strconv.Atoi(port); err != nil {
			return "", err
		}
		h.Address = host
	}
	called := oneLine(a.machines.Name(name))
	h.Name = called
	for n := 2; ; n++ {
		if _, taken := a.book.Lookup(h.Name); !taken {
			break
		}
		h.Name = fmt.Sprintf("%s %d", called, n)
	}
	if err := a.book.Put(h, ""); err != nil {
		return "", err
	}
	a.st.Saved = a.book.Hosts()
	saved, ok := a.book.Lookup(h.Name)
	if !ok {
		return "", fmt.Errorf("%q was saved, and then could not be found", h.Name)
	}
	id := machines.ID(saved.ID)
	// Its log goes with it
	a.machines.At(id).Log = a.machines.Get(name).Log
	log.Printf("saved the kakel %s in Machines", oneLine(h.Name))
	return id, nil
}

// remembers reports whether window name, reached as sharedAs and askErr say, is joined for the first time as the
// user's own, to be saved in Machines: its remote access, by a quick connection with nothing open on it yet. With no
// server list, which could not be read and said so, it is not.
func (a *app) remembers(name machines.ID, sharedAs string, askErr error) bool {
	return a.book != nil && sharedAs == "" && errors.Is(askErr, serve.ErrNotAShare) && a.mshares[name] == nil &&
		a.machines.IsQuick(name) && a.rejoins[name] == nil &&
		!slices.ContainsFunc(a.st.Panes, func(p Pane) bool { return p.Machine == name && p.Kind != KindLog })
}

// tabsComing are the tabs of the window on being opened here, and what waits for them to be. front says the first goes
// in front: asked for so by any that asked for them.
type tabsComing struct {
	on    *machines.Window
	front bool
	then  []func()
}

// openOwnTabs opens the tabs that window name has open, in its order, in window win here, once it has said what
// they are, and after any panes here waiting for it show theirs again. It opens a new shell there only when it has
// none, or when it is not a kakel of the user's own. then, when not nil, is called once they are open, or cannot be.
func (a *app) openOwnTabs(name machines.ID, win int, then func()) { a.openTabs(name, win, true, then) }

// openTabs is openOwnTabs, the first tab put in front where front says.
func (a *app) openTabs(name machines.ID, win int, front bool, then func()) {
	w := a.machines.Get(name).Window
	if w == nil {
		if then != nil {
			then()
		}
		return
	}
	// Asked for twice, as by a double click, they open once: in front, if either asked for that, as the user's click
	// does while a connection made again by itself opens them behind
	if c := a.tabsComing[name]; c != nil && c.on == w {
		c.front = c.front || front
		c.then = append(c.then, then)
		return
	}
	coming := &tabsComing{on: w, front: front, then: []func(){then}}
	a.tabsComing[name] = coming
	// Counted as opening, the window stays while the tabs come
	a.starting++
	done := func() {
		a.starting--
		if a.tabsComing[name] == coming {
			delete(a.tabsComing, name)
		}
		for _, then := range coming.then {
			if then != nil {
				then()
			}
		}
	}
	go func() {
		select {
		case <-w.Serve.Listed():
		case <-a.ctx.Done():
			return
		}
		a.events <- func() {
			if a.machines.Get(name).Window != w {
				done()
				return
			}
			if r := a.rejoins[name]; r != nil && !r.shown {
				a.afterShown(r, func() { a.openTabsOf(name, win, coming.front, done) }, done)
				return
			}
			a.openTabsOf(name, win, coming.front, done)
		}
	}()
}

// openTabsOf opens the tabs window name has open that no pane here waits to show again, as openOwnTabs says, and
// calls done once they are open.
func (a *app) openTabsOf(name machines.ID, win int, front bool, done func()) {
	w := a.machines.Get(name).Window
	if w == nil {
		done()
		return
	}
	all := ownTabs(w.Serve.Opens(), w.Serve.Layout())
	if !a.ownWindow(name, w) || len(all) == 0 {
		failed := func(err error) {
			a.failed("Couldn't open a shell on "+a.machines.Name(name), err.Error())
			a.stayIfEmpty()
			done()
		}
		if err := a.openThen(name, Placement{Win: win, quiet: !front, unsaid: true}, func(_ string, err error) {
			if err == nil {
				done()
				return
			}
			// Failed as the connection dropped, it opens once that is made again
			a.afterGone(w, func() {
				r := a.rejoins[name]
				switch {
				case a.machines.Get(name).Window == w || r == nil:
					failed(err)
				case r.start:
					// Its tabs open with it
					done()
				default:
					a.afterShown(r, func() { a.openTabsOf(name, win, false, done) }, done)
				}
			})
		}); err != nil {
			failed(err)
		}
		return
	}
	tabs := all
	if r := a.rejoins[name]; r != nil {
		tabs = slices.DeleteFunc(slices.Clone(all), func(tab string) bool { _, waits := r.was[tab]; return waits })
	}
	a.attachInTurn(name, tabs, win, front, done)
}

// attachInTurn shows each of tabs, open on window name, in a tab of window win here, one after the other so they keep
// their order, the first in front where front says, and calls done once they are shown. Should the connection drop
// meanwhile, those left open once it is made again.
func (a *app) attachInTurn(name machines.ID, tabs []string, win int, front bool, done func()) {
	if len(tabs) == 0 {
		done()
		return
	}
	if a.machines.Get(name).Window == nil {
		if r := a.rejoins[name]; r != nil {
			a.afterShown(r, func() { a.openTabsOf(name, win, false, done) }, done)
			return
		}
		done()
		return
	}
	failed := func(err error) {
		a.failed("Couldn't open a tab of "+a.machines.Name(name), err.Error())
	}
	err := a.attachWindowAt(name, tabs[0], Placement{Win: win}, !front, func(_ string, err error) {
		if err != nil && a.machines.Get(name).Window != nil {
			failed(err)
		}
		a.attachInTurn(name, tabs[1:], win, false, done)
	})
	if err != nil {
		failed(err)
		a.attachInTurn(name, tabs[1:], win, front, done)
	}
}

// ownTabs are the IDs of the terminals of opens on the kakel's own machine that a client can show, in the order its
// windows have them, then any its layout leaves out.
func ownTabs(opens []serve.Open, layout []serve.WindowLayout) []string {
	shown := map[string]bool{}
	for _, o := range opens {
		if o.Key() == "" && o.Kind == servedKind(KindTerminal) && o.HasScreen() && !o.Ended {
			shown[o.ID] = true
		}
	}
	var out []string
	take := func(id string) {
		if shown[id] {
			out = append(out, id)
			delete(shown, id)
		}
	}
	var walk func(n *serve.Node)
	walk = func(n *serve.Node) {
		if n == nil {
			return
		}
		if n.Kind == serve.NodeItem {
			take(n.ID)
		}
		for _, k := range n.Kids {
			walk(k)
		}
	}
	for _, l := range layout {
		walk(l.Root)
	}
	for _, o := range opens {
		take(o.ID)
	}
	return out
}

// keepReconnect writes down the saved kakels of the user's own connected now, being connected to again, or not
// reached yet since kakel started, to connect to again as kakel next starts.
func (a *app) keepReconnect() error {
	if a.settings == nil || !a.keepsReconnect {
		return nil
	}
	ids := a.reconnectList()
	if slices.Equal(ids, a.settings.Reconnect()) {
		return nil
	}
	a.keptReconnect = ids
	if err := a.settings.PutReconnect(ids); err != nil {
		if a.keepingAgain == nil {
			a.keep("the kakels to connect to again", err)
		} else {
			log.Printf("the kakels to connect to again still can't be kept: %v", err)
			a.keepingAgain.Stop()
		}
		a.keepingAgain = time.AfterFunc(keepAgainAfter, func() {
			a.toLoop(func() {
				if !a.gone {
					_ = a.keepReconnect()
				}
			})
		})
		return fmt.Errorf("keep the kakels to connect to again: %w", err)
	}
	if a.keepingAgain != nil {
		a.keepingAgain.Stop()
		a.keepingAgain = nil
		log.Printf("the kakels to connect to again are kept now")
	}
	return nil
}

// keepAgainAfter is how long after the list of them couldn't be written, as on a full disk, it is tried again; a
// variable so a test can change it.
var keepAgainAfter = time.Minute

// reconnectMoved keeps what to connect to again as it changes, so it is right also after a power cut, with nobody
// quitting kakel. One that couldn't be written is tried again at the next change, and every keepAgainAfter.
func (a *app) reconnectMoved() {
	if a.settings == nil || !a.keepsReconnect || a.gone {
		return
	}
	if ids := a.reconnectList(); a.keptReconnect == nil || !slices.Equal(ids, a.keptReconnect) {
		a.keptReconnect = ids
		_ = a.keepReconnect()
	}
}

// reconnectList is what keepReconnect writes down, sorted.
func (a *app) reconnectList() []string {
	keep := map[machines.ID]bool{}
	maps.Copy(keep, a.startReconnect)
	a.machines.Each(func(id machines.ID, m *machines.Machine) {
		if m.Window != nil && a.ownWindow(id, m.Window) || a.rejoins[id] != nil {
			keep[id] = true
		}
	})
	ids := []string{}
	for id := range keep {
		if h, saved := a.machines.Saved(id); saved && h.Window {
			ids = append(ids, string(id))
		}
		// A kakel of the network, kept while the network isn't read yet
		// as kakel starts (#360).
		if id.IsNetKakel() && (a.machines.IsKakel(id) || a.net.roster == nil) {
			ids = append(ids, string(id))
		}
	}
	slices.Sort(ids)
	return ids
}

// reconnectAtStart connects again to the kakels of the user's own connected as kakel last ended, each opening its
// tabs as they were. One not there yet is connected to once it is.
func (a *app) reconnectAtStart() {
	if a.settings == nil || a.opts.serve.on {
		return
	}
	a.keepsReconnect, a.startReconnect = true, map[machines.ID]bool{}
	for _, id := range a.settings.Reconnect() {
		if machines.ID(id).IsNetKakel() {
			// Connected to through the network once it knows the kakel.
			a.startReconnect[machines.ID(id)] = true
			a.moving.atStart = append(a.moving.atStart, machines.ID(id))
			continue
		}
		h, ok := a.machines.Saved(machines.ID(id))
		if !ok || !h.Window {
			continue
		}
		a.startReconnect[machines.ID(id)] = true
		in := ConnectWindow{Addr: h.ServeAddr(), KeyFile: h.KeyFile(), ID: machines.ID(id), Via: machines.ID(h.Via),
			ViaSet: true, InPlace: true}
		a.rejoinKept(machines.ID(id), in)
	}
	a.reconnectKakels()
}

// reconnectKakels connects again to the kakels of the network that were
// connected as kakel last ended, once the network knows them.
func (a *app) reconnectKakels() {
	if len(a.moving.atStart) == 0 || a.net.m == nil || !a.net.m.Joined() {
		return
	}
	var left []machines.ID
	for _, id := range a.moving.atStart {
		device, _ := id.NetDevice()
		if !a.machines.IsKakel(id) {
			// Still waited for, unless the roster says it was removed.
			if a.net.roster == nil {
				left = append(left, id)
			} else if _, in := a.net.roster.Device(device); in {
				left = append(left, id)
			} else {
				delete(a.startReconnect, id)
			}
			continue
		}
		if a.machines.Get(id).Window != nil || a.machines.Get(id).Dialing != nil {
			continue
		}
		a.rejoinKept(id, ConnectWindow{Addr: string(id)})
	}
	a.moving.atStart = left
}
