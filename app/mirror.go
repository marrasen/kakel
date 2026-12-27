package app

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/serve"
)

// A window of a kakel of the user's own, shown here as a window of its own: its tabs and splits as they are there,
// and kept so both ways. A change there is shown here as it is heard, and a change here is said there. A pane
// taken out of the window here leaves the window there too, its shell running on. A pane of this computer's put in
// stays here only.

// OpenServerWindow opens window Window of the kakel Machine, as its list numbers it, in a window here.
type OpenServerWindow struct {
	Machine machines.ID
	Window  int
}

// ServerWindow is one of the windows of a kakel of the user's own, as its card offers it.
type ServerWindow struct {
	Window int
	Name   string
	// Title is what it is called there, or, where that kakel does not say, Window and its place in the list. Named
	// says its user or a layout named it.
	Title string
	Named bool
	// Renames says it can be renamed from here: not where that kakel is too old, or the window shows one of another
	// kakel's.
	Renames bool
	// Mirror says it shows a window of a third kakel, or of this one.
	Mirror bool
	// Here says a window here shows it.
	Here bool
	// Tabs are what it has open, by their IDs there, and Panes the panes here showing any of them.
	Tabs, Panes []string
}

// mirror is how a window here shows window window of the kakel machine.
type mirror struct {
	machine machines.ID
	window  int
	// name is what the window is called there, "" where that kakel does not say, and run the run of that kakel that
	// numbers it window: started again, it numbers its windows afresh, and this one is found by its name. lost is
	// when it was first not found there so, on the connection lostOn, zero for found.
	name, run string
	lost      time.Time
	lostOn    *machines.Window
	// on is the connection the window there was last shown over.
	on *machines.Window
	// dead are the panes here whose shells went as that kakel started again, until the window's panes of the new run
	// are in: they leave then.
	dead []string
	// cover is the waiting pane the window here has until the first pane of the window there is in, "" for none.
	cover string
	// heard is the window's arrangement there as last heard, and sent as it was last said there, both by the
	// panes' IDs there.
	heard, sent *serve.Node
	// asking counts the arrangements said there and not answered yet, opening the terminals asked for there and
	// not here yet, and attaching the panes there being shown here.
	asking, opening, attaching int
	// shown are the panes there being shown here, by their IDs there.
	shown map[string]bool
	// waitBy is what the last arrangement said there is called, "" for none: arrangements heard before the window
	// there says it is arranged so are not shown.
	waitBy string
	// out are the panes there this window said leave it, by their IDs there, until heard gone.
	out map[string]bool
	// ending are the panes here being closed there too, by their IDs here.
	ending map[string]bool
	// failed are the panes there that could not be shown here, by their IDs there, not tried again.
	failed map[string]bool
}

// arrangedWait is how long a window here waits for the window there to say it is arranged as last said.
const arrangedWait = 2 * time.Second

// layoutOf is window window of the kakel connected to as w, and whether it has it.
func layoutOf(w *machines.Window, window int) (serve.WindowLayout, bool) {
	for _, l := range w.Serve.Layout() {
		if l.Window == window {
			return l, true
		}
	}
	return serve.WindowLayout{}, false
}

// serverWindows are the windows the kakel of the user's own connected to as w has, as its card offers them.
func (a *app) serverWindows(name machines.ID, w *machines.Window) []ServerWindow {
	if !a.ownWindow(name, w) {
		return nil
	}
	var out []ServerWindow
	for i, l := range w.Serve.Layout() {
		if l.Root == nil {
			continue
		}
		sw := calledThere(l, i+1)
		sw.Name, sw.Here = windowName(w, l, i+1), a.mirrorOf(name, l.Window) != nil
		for _, id := range itemsOf(l.Root, nil) {
			sw.Tabs = append(sw.Tabs, id)
			if pane, ok := w.Bound[id]; ok && a.has(pane) {
				sw.Panes = append(sw.Panes, pane)
			}
		}
		out = append(out, sw)
	}
	return out
}

// calledThere is the window l, the n'th of a kakel's, as it is called there.
func calledThere(l serve.WindowLayout, n int) ServerWindow {
	sw := ServerWindow{Window: l.Window, Title: l.Name, Named: l.Title != "", Renames: l.Name != "" && !l.Mirror, Mirror: l.Mirror}
	if sw.Title == "" {
		sw.Title = l.Title
	}
	if sw.Title == "" {
		sw.Title = "Window " + strconv.Itoa(n)
	}
	return sw
}

// itemsOf appends the IDs of the panes under n to out, in the order they stand.
func itemsOf(n *serve.Node, out []string) []string {
	if n == nil {
		return out
	}
	if n.Kind == serve.NodeItem {
		return append(out, n.ID)
	}
	for _, k := range n.Kids {
		out = itemsOf(k, out)
	}
	return out
}

// windowName is what window l, the nth, of the kakel connected to as w is called: its layout's name, or what its
// tabs show.
func windowName(w *machines.Window, l serve.WindowLayout, nth int) string {
	if l.Title != "" {
		return l.Title
	}
	var tabs []string
	for _, id := range itemsOf(l.Root, nil) {
		if o, ok := w.Serve.OpenNamed(id); ok && o.Label != "" {
			tabs = append(tabs, oneLine(o.Label))
		}
	}
	switch {
	case len(tabs) == 0:
		return "Window " + strconv.Itoa(nth)
	case len(tabs) > 3:
		return strings.Join(tabs[:3], ", ") + fmt.Sprintf(" and %d more", len(tabs)-3)
	}
	return strings.Join(tabs, ", ")
}

// mirrorFound says why the window m shows cannot be asked for anything now: that kakel started again, and has not
// brought it back yet, so its number may be another window's. nil for it can.
func (a *app) mirrorFound(m *mirror) error {
	if sw := a.machines.Get(m.machine).Window; sw != nil && m.name != "" && m.run != sw.Serve.Run() {
		return fmt.Errorf("%s started again, and has not brought this window back yet. Try again in a moment", a.machines.Name(m.machine))
	}
	return nil
}

// newMirror is what a window here showing window window of the kakel name starts with.
func newMirror(name machines.ID, window int) *mirror {
	return &mirror{machine: name, window: window, shown: map[string]bool{}, out: map[string]bool{}, failed: map[string]bool{}}
}

// mirrorOf is the window here showing window window of the kakel name, nil for none.
func (a *app) mirrorOf(name machines.ID, window int) *ownWin {
	for _, w := range a.wins {
		if !w.gone && w.mirror != nil && w.mirror.machine == name && w.mirror.window == window && a.mirrorFound(w.mirror) == nil {
			return w
		}
	}
	return nil
}

// openServerWindow opens window in.Window of the kakel in.Machine in a window here, arranged as it is there, or
// brings forward the window here that shows it already.
func (a *app) openServerWindow(in OpenServerWindow) error {
	called := a.machines.Name(in.Machine)
	w := a.machines.Get(in.Machine).Window
	switch {
	case w == nil:
		return fmt.Errorf("kakel is not connected to %s", called)
	case !w.Serve.Heard():
		return fmt.Errorf("%s hasn't said what windows it has yet", called)
	case !a.ownWindow(in.Machine, w):
		return fmt.Errorf("%s is not a kakel of your own: only its own key opens its windows", called)
	}
	if here := a.mirrorOf(in.Machine, in.Window); here != nil {
		a.front(here)
		here.c.ToFront()
		return nil
	}
	if _, ok := layoutOf(w, in.Window); !ok {
		return fmt.Errorf("%s has no such window now", called)
	}
	a.openWindowOr(nil, geom.Pt(40, 40), a.opts.WindowSize(), nil, func(nw *ownWin) bool {
		if a.machines.Get(in.Machine).Window != w {
			a.failed("Couldn't open the window of "+called, "kakel is not connected to "+called+" any more.")
			return false
		}
		if here := a.mirrorOf(in.Machine, in.Window); here != nil {
			a.front(here)
			return false
		}
		nw.mirror = newMirror(in.Machine, in.Window)
		log.Printf("opened a window of the kakel %s here, as it is there", oneLine(called))
		a.syncMirror(nw)
		return true
	}, nil)
	return nil
}

// mirrorsHeard shows each window here showing a window of the kakel name as that window is now.
func (a *app) mirrorsHeard(name machines.ID) {
	for _, w := range slices.Clone(a.wins) {
		if !w.gone && w.mirror != nil && w.mirror.machine == name {
			a.syncMirror(w)
		}
	}
	a.keptHeard(name)
}

// broughtBackWait is how long a window here waits for the one it shows, after the kakel there started again, to be
// brought back there.
const broughtBackWait = 5 * time.Second

// mirrored is the window there that win shows, as the kakel connected to as sw says it now, and whether it is there.
// wait says that cannot be told yet. Where kakel there started again, the window is the one called the same.
func (a *app) mirrored(win *ownWin, sw *machines.Window) (l serve.WindowLayout, ok, wait bool) {
	m, run := win.mirror, sw.Serve.Run()
	if !sw.Serve.LaidOut() {
		// Connected to a moment ago: its windows are still to come
		return l, false, true
	}
	if m.run == "" || m.name == "" {
		m.run = run
	}
	if run != m.run {
		if run == "" {
			// It has not said yet
			return l, false, true
		}
		if l, ok := windowNamed(sw, m.name); ok {
			a.mirrorAnew(win, sw, l.Window)
			return l, true, false
		}
		if m.lost.IsZero() || m.lostOn != sw {
			m.lost, m.lostOn = time.Now(), sw
			go func() {
				select {
				case <-time.After(broughtBackWait):
				case <-a.ctx.Done():
					return
				}
				select {
				case a.events <- func() {
					if win.mirror == m {
						a.syncMirror(win)
					}
				}:
				case <-a.ctx.Done():
				}
			}()
		}
		return l, false, time.Since(m.lost) < broughtBackWait
	}
	if l, ok = layoutOf(sw, m.window); ok {
		m.name = l.Name
		if m.on != sw && m.sent != nil && a.servedFormOf(win) == nil {
			// Connected to again with no pane here shown again, as after the user ended the connection: those went with
			// it, and did not leave the window there.
			a.mirrorAnew(win, sw, m.window)
		}
	}
	m.on = sw
	return l, ok, false
}

// mirrorAnew has win show window window of the kakel connected to as sw, which is the one it showed, found after that
// kakel started again, or connected to again with its panes here ended. Started again, its panes there have new IDs,
// some the same as others had before: nothing known by the old ones holds, and what is here is not said there before the window there has been shown as it is.
func (a *app) mirrorAnew(win *ownWin, sw *machines.Window, window int) {
	m := win.mirror
	m.window, m.run, m.lost, m.lostOn, m.on = window, sw.Serve.Run(), time.Time{}, nil, sw
	m.heard, m.sent, m.waitBy = nil, nil, ""
	clear(m.out)
	clear(m.failed)
	m.dead = nil
	theirs := a.boundOf(sw)
	for _, p := range a.panesIn(win) {
		if t := a.terminal(p.ID); p.Machine == m.machine && theirs[p.ID] == "" && t != nil && t.Exited() && !a.restarting[p.ID] && a.farHost[p.ID] == "" {
			m.dead = append(m.dead, p.ID)
		}
	}
}

// syncMirror arranges window win as the window it shows is there. A pane there not shown here yet is opened here;
// one that left the window there leaves it here; one of this computer's stays beside the pane it was beside.
func (a *app) syncMirror(win *ownWin) {
	m := win.mirror
	if m == nil || win.gone {
		return
	}
	sw := a.machines.Get(m.machine).Window
	if sw == nil || m.asking > 0 || a.rejoins[m.machine] != nil {
		// Dropped, said to change, or coming back: heard again later
		return
	}
	// Asked before what it has is read: a list that arrives in between is not taken for one without the window
	said := sw.Serve.Heard()
	l, ok, wait := a.mirrored(win, sw)
	if wait {
		return
	}
	if !ok {
		if said {
			a.unmirror(win, "it has closed there")
		}
		return
	}
	lw := a.layout.Window(win.id)
	if lw == nil {
		return
	}
	heard := l.Root
	if now := a.toSay(win); !sameServed(now, m.sent) && panesWithin(now, m.sent) {
		// Rearranged here and not said yet: said first
		a.tellMirrors()
		return
	}
	if m.waitBy != "" {
		if l.By != m.waitBy {
			// Heard before the last change said there took
			return
		}
		m.waitBy = ""
	}
	there := map[string]bool{}
	walkServed(heard, func(id string) { there[id] = true })
	for far := range m.out {
		if !there[far] {
			delete(m.out, far)
		}
	}
	shows := func(far string) bool { id := sw.Bound[far]; return id != "" && a.has(id) }
	missing := false
	for far := range there {
		missing = missing || !m.out[far] && !m.failed[far] && (!shows(far) || a.ownerOf(sw.Bound[far]) != win)
	}
	if !missing && sameServed(heard, m.heard) && sameServed(a.servedFormOf(win), m.sent) {
		// As it was
		return
	}
	theirs := a.boundOf(sw)
	// Left the window there: it leaves here too, its shell running on
	var left []string
	walkItems(lw.Root, func(id string) {
		if far, ok := theirs[id]; ok && !there[far] && inServed(m.heard, far) {
			left = append(left, id)
		}
	})
	for _, id := range left {
		log.Printf("%s: it left the window of %s", a.paneForLog(a.paneNamed(id)), oneLine(a.machines.Name(m.machine)))
		a.remove(id)
	}
	for far := range there {
		if shows(far) && a.ownerOf(sw.Bound[far]) == win {
			// One of the window's is in: before it is arranged, so nothing of it is said there
			a.deadLeave(win)
			break
		}
	}
	if lw = a.layout.Window(win.id); lw == nil {
		return
	}
	// There, and not shown here yet: opened here
	for far := range there {
		if shows(far) || m.shown[far] || m.out[far] || m.failed[far] || m.opening > 0 {
			continue
		}
		if open, ok := sw.Serve.OpenNamed(far); !ok || open.Kind != serve.OpenTerminal {
			// Not heard of yet, shown once it is; or one only the kakel there shows
			continue
		}
		a.showInMirror(win, sw, far)
	}
	tree := mappedTree(heard, func(far string) string {
		if shows(far) && !m.out[far] {
			return sw.Bound[far]
		}
		return ""
	}, a.namesLike(lw.Root))
	// What is here that the window there does not have: this computer's, or one said there and not heard back yet
	var kept []string
	inTree := map[string]bool{}
	walkItems(tree, func(id string) { inTree[id] = true })
	walkItems(lw.Root, func(id string) {
		if !inTree[id] && a.has(id) && id != m.cover {
			kept = append(kept, id)
		}
	})
	if m.cover != "" && len(inTree) == 0 {
		// None in yet: the waiting pane stays
		a.nothingShown(win, l, sw)
		return
	}
	tree = keepBeside(tree, lw.Root, kept, true)
	// One shown in another window here comes in
	walkItems(tree, func(id string) {
		if from := a.ownerOf(id); from != nil && from != win {
			i := slices.IndexFunc(a.st.Panes, func(p Pane) bool { return p.ID == id })
			next := a.take(id)
			a.refocus(from, id, next, i)
		}
	})
	lw.Root = tree
	a.layout.Mend(nil)
	a.focusShown(win, tree)
	if m.cover != "" {
		a.coverGone(win)
	}
	m.heard = heard
	m.sent = a.servedFormOf(win)
}

// deadLeave has the panes of win that ended as that kakel started again leave it.
func (a *app) deadLeave(win *ownWin) {
	dead := win.mirror.dead
	win.mirror.dead = nil
	for _, id := range dead {
		// Not one started again here meanwhile
		if t := a.terminal(id); t != nil && t.Exited() && !a.restarting[id] && a.ownerOf(id) == win {
			a.remove(id)
		}
	}
}

// focusShown gives window win's keyboard, arranged as tree, to a pane shown in front: the one it has when that is,
// else the one in front of its group, else the first in front.
func (a *app) focusShown(win *ownWin, tree *dock.Node) {
	f := a.focusIn(win)
	if f == "" || a.ownerOf(f) != win {
		if f := frontOf(tree); f != "" {
			a.setFocusIn(win, f)
		}
		return
	}
	if g := groupHolding(tree, f); g != nil {
		if front := frontOf(g); front != "" && !slices.ContainsFunc(g.Kids, func(k *dock.Node) bool { return k.ID == g.Front && holdsPane(k, f) }) {
			a.setFocusIn(win, front)
		}
	}
}

// showInMirror opens pane far of the kakel connected to as sw in window win here, and arranges win again once it is.
func (a *app) showInMirror(win *ownWin, sw *machines.Window, far string) {
	m := win.mirror
	m.shown[far] = true
	m.attaching++
	a.starting++
	still := func() bool { return !win.gone && win.mirror == m }
	err := a.attachWindowWhile(m.machine, far, Placement{Win: win.id}, true, still, func(_ string, err error) {
		a.starting--
		done := func() {
			m.attaching--
			delete(m.shown, far)
		}
		if err != nil && !errors.Is(err, errOpeningElsewhere) && !errors.Is(err, errNotWanted) {
			// Failed as the connection dropped, it is shown over the next one: until that is known it is on its way
			a.afterGone(sw, func() {
				done()
				if still() && a.machines.Get(m.machine).Window == sw {
					m.failed[far] = true
					a.failed("Couldn't show a tab of "+a.machines.Name(m.machine), err.Error())
				}
				a.syncMirror(win)
			})
			return
		}
		done()
		if errors.Is(err, errOpeningElsewhere) {
			// Arranged here once it is open: attachWindowAt says so
			return
		}
		if errors.Is(err, errNotWanted) {
			// The window closed, or what it waited for is shown in another
			return
		}
		a.syncMirror(win)
	})
	if err != nil {
		a.starting--
		m.attaching--
		delete(m.shown, far)
		m.failed[far] = true
		a.failed("Couldn't show a tab of "+a.machines.Name(m.machine), err.Error())
	}
}

// boundOf maps each pane here showing a pane of the kakel connected to as sw to that pane's ID there.
func (a *app) boundOf(sw *machines.Window) map[string]string {
	out := map[string]string{}
	for far, id := range sw.Bound {
		if a.has(id) {
			out[id] = far
		}
	}
	return out
}

// servedFormOf is window win's arrangement as said to the kakel it shows a window of: its panes of that kakel, by
// their IDs there, and none of this computer's.
func (a *app) servedFormOf(win *ownWin) *serve.Node {
	m := win.mirror
	lw := a.layout.Window(win.id)
	sw := a.machines.Get(m.machine).Window
	if lw == nil || sw == nil {
		return nil
	}
	theirs := a.boundOf(sw)
	var walk func(n *dock.Node) *serve.Node
	walk = func(n *dock.Node) *serve.Node {
		if n == nil {
			return nil
		}
		if n.Kind == dock.Item {
			far, ok := theirs[n.ID]
			if !ok {
				return nil
			}
			return &serve.Node{ID: far, Kind: serve.NodeItem}
		}
		out := &serve.Node{ID: n.ID, Kind: serve.NodeKind(n.Kind), Share: n.Share}
		for _, k := range n.Kids {
			if kid := walk(k); kid != nil {
				out.Kids = append(out.Kids, kid)
				if k.ID == n.Front {
					out.Front = kid.ID
				}
			}
		}
		switch {
		case len(out.Kids) == 0:
			return nil
		case len(out.Kids) == 1 && out.Kind != serve.NodeGroup:
			return out.Kids[0]
		}
		if out.Kind == serve.NodeGroup && out.Front == "" {
			// The tab in front here is this computer's: the one in front there stays
			out.Front = out.Kids[0].ID
			if g := servedGroupOf(m.heard, out.Kids[0]); g != nil && slices.ContainsFunc(out.Kids, func(k *serve.Node) bool { return k.ID == g.Front }) {
				out.Front = g.Front
			}
		}
		return out
	}
	return walk(lw.Root)
}

// servedGroupOf is the group in n holding kid's first pane as a tab, nil for none.
func servedGroupOf(n, kid *serve.Node) *serve.Node {
	first := ""
	walkServed(kid, func(id string) {
		if first == "" {
			first = id
		}
	})
	var found *serve.Node
	var walk func(n *serve.Node)
	walk = func(n *serve.Node) {
		if n == nil || found != nil || n.Kind == serve.NodeItem {
			return
		}
		if n.Kind == serve.NodeGroup && slices.ContainsFunc(n.Kids, func(k *serve.Node) bool { return k.Kind == serve.NodeItem && k.ID == first }) {
			found = n
			return
		}
		for _, k := range n.Kids {
			walk(k)
		}
	}
	walk(n)
	return found
}

// tellMirrors says there each change made here to a window showing a window of a kakel of the user's own.
func (a *app) tellMirrors() {
	if a.gone {
		return
	}
	for _, win := range a.wins {
		m := win.mirror
		if m == nil || win.gone || a.rejoins[m.machine] != nil {
			continue
		}
		sw := a.machines.Get(m.machine).Window
		if sw == nil || m.on != sw || a.mirrorFound(m) != nil {
			// Not there, connected to again and not shown since, or started again there and the window not found yet
			continue
		}
		now := a.toSay(win)
		if sameServed(now, m.sent) {
			continue
		}
		// Those it had, it knew of; those it no longer has leave the window there
		var known []string
		walkServed(m.sent, func(far string) { known = append(known, far) })
		walkServed(now, func(far string) { delete(m.out, far) })
		var sentOut []string
		for _, far := range known {
			if !inServed(now, far) && !m.out[far] {
				m.out[far] = true
				sentOut = append(sentOut, far)
			}
		}
		before := m.sent
		m.sent = now
		m.asking++
		by := rand.Text()
		m.waitBy = by
		window := m.window
		go func() {
			err := sw.Serve.Arrange(window, now, known, by)
			answered := func() {
				m.asking--
				if err != nil {
					if m.waitBy == by {
						m.waitBy = ""
					}
					if a.machines.Get(m.machine).Window != sw && m.sent == now {
						// Dropped on the way: said again once connected
						m.sent = before
						for _, far := range sentOut {
							delete(m.out, far)
						}
					}
					if a.machines.Get(m.machine).Window == sw && win.mirror == m {
						name := a.machines.Name(m.machine)
						a.failed("Couldn't keep this window the same as on "+name, err.Error()+" It is now a window of this computer's own.")
						a.unmirror(win, "it could not be arranged there: "+err.Error())
					}
					return
				}
				if m.asking == 0 {
					a.syncMirror(win)
				}
			}
			select {
			case a.events <- answered:
			case <-a.ctx.Done():
				return
			}
			if err != nil {
				return
			}
			// Its layout said over another's, no word comes of it
			select {
			case <-time.After(arrangedWait):
			case <-a.ctx.Done():
				return
			}
			waited := func() {
				if m.waitBy == by && m.asking == 0 {
					m.waitBy = ""
					a.syncMirror(win)
				}
			}
			select {
			case a.events <- waited:
			case <-a.ctx.Done():
			}
		}()
	}
}

// unmirror has window win show its panes as any other window here does, no longer kept as the window it showed
// there is, for why.
func (a *app) unmirror(win *ownWin, why string) {
	if win.mirror == nil {
		return
	}
	log.Printf("a window here no longer shows the window of the kakel %s: %s", oneLine(a.machines.Name(win.mirror.machine)), why)
	k := a.kept.waits[win.mirror.cover]
	win.mirror = nil
	if k != nil {
		a.keptMissing(k)
	}
}

// mirrorAt is the window here that pane at would land in when it shows a window of the kakel machine, nil
// otherwise.
func (a *app) mirrorAt(at Placement) *ownWin {
	id := at.Win
	for _, of := range []string{at.Group, at.Beside, at.Instead} {
		if of == "" {
			continue
		}
		if win, ok := a.layout.Where(of); ok {
			id = win
			break
		}
	}
	if w := a.winByID(id); w != nil && !w.gone && w.mirror != nil {
		return w
	}
	return nil
}

// besideThere is the pane there, of the kakel win shows a window of, that a pane placed at goes beside: the pane
// it goes beside, or the front of its group. "" for none.
func (a *app) besideThere(win *ownWin, at Placement) string {
	sw := a.machines.Get(win.mirror.machine).Window
	if sw == nil {
		return ""
	}
	theirs := a.boundOf(sw)
	here := at.Beside
	if here == "" && at.Group != "" {
		if g := a.layout.Node(at.Group); g != nil {
			here = frontOf(g)
		}
	}
	return theirs[here]
}

// walkServed calls f with the ID of each pane in n.
func walkServed(n *serve.Node, f func(id string)) {
	if n == nil {
		return
	}
	if n.Kind == serve.NodeItem {
		f(n.ID)
		return
	}
	for _, k := range n.Kids {
		walkServed(k, f)
	}
}

// inServed reports whether n holds pane id.
func inServed(n *serve.Node, id string) bool {
	found := false
	walkServed(n, func(at string) { found = found || at == id })
	return found
}

// sameServed reports whether a and b are the same arrangement, whatever their splits and groups are named.
func sameServed(a, b *serve.Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Kind != b.Kind || a.Share != b.Share || len(a.Kids) != len(b.Kids) {
		return false
	}
	if a.Kind == serve.NodeItem {
		return a.ID == b.ID
	}
	if a.Kind == serve.NodeGroup && frontServed(a) != frontServed(b) {
		return false
	}
	for i := range a.Kids {
		if !sameServed(a.Kids[i], b.Kids[i]) {
			return false
		}
	}
	return true
}

// panesWithin reports whether every pane a holds b holds too.
func panesWithin(a, b *serve.Node) bool {
	within := true
	walkServed(a, func(id string) { within = within && inServed(b, id) })
	return within
}

// toSay is window win's arrangement as it is to be said there: while panes are still coming, only those said before.
func (a *app) toSay(win *ownWin) *serve.Node {
	m := win.mirror
	now := a.servedFormOf(win)
	if m.attaching == 0 && m.opening == 0 {
		return now
	}
	return prunedTo(now, m.sent)
}

// prunedTo is n with only the panes sent holds, each group's front kept, or else the one sent had.
func prunedTo(n, sent *serve.Node) *serve.Node {
	if n == nil {
		return nil
	}
	if n.Kind == serve.NodeItem {
		if !inServed(sent, n.ID) {
			return nil
		}
		return &serve.Node{ID: n.ID, Kind: serve.NodeItem}
	}
	out := &serve.Node{ID: n.ID, Kind: n.Kind, Share: n.Share}
	for _, k := range n.Kids {
		if kid := prunedTo(k, sent); kid != nil {
			out.Kids = append(out.Kids, kid)
			if k.ID == n.Front {
				out.Front = kid.ID
			}
		}
	}
	switch {
	case len(out.Kids) == 0:
		return nil
	case len(out.Kids) == 1 && out.Kind != serve.NodeGroup:
		return out.Kids[0]
	}
	if out.Kind == serve.NodeGroup && out.Front == "" {
		out.Front = out.Kids[0].ID
		if g := servedGroupOf(sent, out.Kids[0]); g != nil && slices.ContainsFunc(out.Kids, func(k *serve.Node) bool { return k.ID == g.Front }) {
			out.Front = g.Front
		}
	}
	return out
}

// frontServed is the pane shown first in group g: the front tab's first pane.
func frontServed(g *serve.Node) string {
	for _, k := range g.Kids {
		if k.ID == g.Front {
			first := ""
			walkServed(k, func(id string) {
				if first == "" {
					first = id
				}
			})
			return first
		}
	}
	if len(g.Kids) > 0 {
		first := ""
		walkServed(g.Kids[0], func(id string) {
			if first == "" {
				first = id
			}
		})
		return first
	}
	return ""
}

// mappedTree is n, a window's arrangement there, with each pane there as the pane here pane names, and those with
// none left out, each split and group named by name.
func mappedTree(n *serve.Node, pane func(far string) string, name func(*dock.Node)) *dock.Node {
	if n == nil {
		return nil
	}
	if n.Kind == serve.NodeItem {
		id := pane(n.ID)
		if id == "" {
			return nil
		}
		return &dock.Node{ID: id, Kind: dock.Item}
	}
	out := &dock.Node{Kind: dock.Kind(n.Kind), Share: n.Share}
	for _, k := range n.Kids {
		if kid := mappedTree(k, pane, name); kid != nil {
			out.Kids = append(out.Kids, kid)
			if k.ID == n.Front {
				out.Front = kid.ID
			}
		}
	}
	switch {
	case len(out.Kids) == 0:
		return nil
	case len(out.Kids) == 1 && out.Kind != dock.Group:
		return out.Kids[0]
	}
	name(out)
	if out.Kind == dock.Group && out.Front == "" {
		out.Front = out.Kids[0].ID
	}
	return out
}

// namesLike names each split and group it is given after the one in was holding most of the same panes, so the dock
// moves it as it was, and names the rest anew.
func (a *app) namesLike(was *dock.Node) func(*dock.Node) {
	type old struct {
		n     *dock.Node
		panes map[string]bool
	}
	var olds []old
	var collect func(n *dock.Node)
	collect = func(n *dock.Node) {
		if n == nil || n.Kind == dock.Item {
			return
		}
		panes := map[string]bool{}
		walkItems(n, func(id string) { panes[id] = true })
		olds = append(olds, old{n, panes})
		for _, k := range n.Kids {
			collect(k)
		}
	}
	collect(was)
	used := map[string]bool{}
	return func(n *dock.Node) {
		has := map[string]bool{}
		walkItems(n, func(id string) { has[id] = true })
		best, most, lost := "", 0, 0
		for _, o := range olds {
			if o.n.Kind != n.Kind || o.n.ID == "" || used[o.n.ID] {
				continue
			}
			// Most panes the same, and of those alike the one with fewest gone
			c, l := 0, 0
			for id := range o.panes {
				if has[id] {
					c++
				} else {
					l++
				}
			}
			if c > most || c == most && c > 0 && l < lost {
				best, most, lost = o.n.ID, c, l
			}
		}
		if best == "" {
			a.layout.Next++
			best = "#" + strconv.Itoa(a.layout.Next)
		}
		used[best] = true
		n.ID = best
	}
}

// keepBeside puts the panes kept into tree where they were in was: a group of kept panes alone in a split as a split
// on the same side of what it was beside, and the rest as tabs after the tab before them, or in the first group, in
// front where they were when front is set.
func keepBeside(tree, was *dock.Node, kept []string, front bool) *dock.Node {
	keep := map[string]bool{}
	for _, id := range kept {
		keep[id] = true
	}
	done := map[string]bool{}
	for _, id := range kept {
		if done[id] {
			continue
		}
		done[id] = true
		g, parent, side := placeOf(was, id)
		// Alone when no group of tree took its name: its other panes are elsewhere now
		alone := g != nil && g.ID != "" && !hasNode(tree, g.ID)
		if alone && parent != nil && tree != nil {
			ng := &dock.Node{Kind: dock.Group, Front: g.Front}
			if !hasNode(tree, g.ID) {
				ng.ID = g.ID
			}
			walkItems(g, func(at string) {
				if keep[at] {
					done[at] = true
					ng.Kids = append(ng.Kids, &dock.Node{ID: at, Kind: dock.Item})
				}
			})
			if !slices.ContainsFunc(ng.Kids, func(k *dock.Node) bool { return k.ID == ng.Front }) {
				ng.Front = ng.Kids[0].ID
			}
			// Beside what it was beside, or the whole window
			var beside []string
			walkItems(parent.Kids[1-side], func(at string) {
				if holdsPane(tree, at) {
					beside = append(beside, at)
				}
			})
			target := holdingAll(tree, beside)
			split := &dock.Node{Kind: parent.Kind, Share: parent.Share, Kids: []*dock.Node{target, ng}}
			if side == 0 {
				split.Kids = []*dock.Node{ng, target}
			}
			if !hasNode(tree, parent.ID) && parent.ID != ng.ID {
				split.ID = parent.ID
			}
			tree = replaced(tree, target, split)
			continue
		}
		item := &dock.Node{ID: id, Kind: dock.Item}
		front := front && g != nil && g.Front == id
		if after := tabBefore(was, id); after != "" {
			if to := groupHolding(tree, after); to != nil {
				i := slices.IndexFunc(to.Kids, func(k *dock.Node) bool { return holdsPane(k, after) })
				to.Kids = slices.Insert(to.Kids, i+1, item)
				if front {
					to.Front = id
				}
				continue
			}
		}
		if to := firstGroup(tree); to != nil {
			to.Kids = append(to.Kids, item)
			if front {
				to.Front = id
			}
			continue
		}
		if tree == nil {
			tree = &dock.Node{Kind: dock.Group, Front: id, Kids: []*dock.Node{item}}
			continue
		}
		tree = &dock.Node{Kind: dock.Row, Share: 0.5, Kids: []*dock.Node{tree, {Kind: dock.Group, Front: id, Kids: []*dock.Node{item}}}}
	}
	return tree
}

// holdingAll is the smallest split or group in n holding every one of panes, n itself for none.
func holdingAll(n *dock.Node, panes []string) *dock.Node {
	if len(panes) == 0 {
		return n
	}
	for _, k := range n.Kids {
		if k.Kind == dock.Item {
			continue
		}
		all := true
		for _, id := range panes {
			all = all && holdsPane(k, id)
		}
		if all {
			return holdingAll(k, panes)
		}
	}
	return n
}

// replaced is n with node old in it, or n itself, put as with.
func replaced(n, old, with *dock.Node) *dock.Node {
	if n == old {
		return with
	}
	if n == nil {
		return nil
	}
	for i, k := range n.Kids {
		n.Kids[i] = replaced(k, old, with)
	}
	return n
}

// hasNode reports whether n is or holds a node named id.
func hasNode(n *dock.Node, id string) bool {
	if n == nil {
		return false
	}
	if n.ID == id {
		return true
	}
	return slices.ContainsFunc(n.Kids, func(k *dock.Node) bool { return hasNode(k, id) })
}

// placeOf is the group in n that holds pane id as a tab, the split holding that group, nil for none, and the
// group's place in it.
func placeOf(n *dock.Node, id string) (g, parent *dock.Node, side int) {
	if n == nil || n.Kind == dock.Item {
		return nil, nil, 0
	}
	for i, k := range n.Kids {
		if k.Kind == dock.Item && k.ID == id && n.Kind == dock.Group {
			return n, nil, 0
		}
		if g, parent, side := placeOf(k, id); g != nil {
			if parent == nil && g == k && n.Kind != dock.Group {
				return g, n, i
			}
			return g, parent, side
		}
	}
	return nil, nil, 0
}

// tabBefore is the first pane of the tab before the one holding pane id in its group in n, "" for none.
func tabBefore(n *dock.Node, id string) string {
	g := groupHolding(n, id)
	if g == nil {
		return ""
	}
	i := slices.IndexFunc(g.Kids, func(k *dock.Node) bool { return holdsPane(k, id) })
	if i <= 0 {
		return ""
	}
	return frontOf(g.Kids[i-1])
}

// groupHolding is the innermost group in n with a tab holding pane id, nil for none.
func groupHolding(n *dock.Node, id string) *dock.Node {
	if n == nil || n.Kind == dock.Item {
		return nil
	}
	for _, k := range n.Kids {
		if g := groupHolding(k, id); g != nil {
			return g
		}
	}
	if n.Kind == dock.Group && slices.ContainsFunc(n.Kids, func(k *dock.Node) bool { return holdsPane(k, id) }) {
		return n
	}
	return nil
}

// holdsPane reports whether n is or holds pane id.
func holdsPane(n *dock.Node, id string) bool {
	found := false
	walkItems(n, func(at string) { found = found || at == id })
	return found
}

// endThere closes pane id, when it is a terminal of a window here that shows one there, there too, ending its shell,
// and asks first while a program runs. It reports whether id was such a pane.
func (a *app) endThere(id string) bool {
	w := a.ownerOf(id)
	if w == nil || w.mirror == nil || a.terminal(id) == nil || a.paneNamed(id).Machine != w.mirror.machine {
		return false
	}
	m := w.mirror
	name := a.machines.Name(m.machine)
	if m.ending[id] {
		// Being closed already
		return true
	}
	if a.rejoins[m.machine] != nil {
		a.failed("Couldn't close the tab on "+name, "kakel is connecting to "+name+" again. Try again once it has.")
		return true
	}
	sw, far, ok := a.farOfMirrored(id)
	if !ok {
		// Not connected, nor connecting again: closed here only
		return false
	}
	if m.ending == nil {
		m.ending = map[string]bool{}
	}
	m.ending[id] = true
	if !a.terminal(id).RunningAProgram() {
		a.endPaneThere(m, sw, name, id, far)
		return true
	}
	a.askThen(a.ctx, Ask{
		Title: "Close this tab?", Text: "A program is running in it on " + name + ". Closing the tab ends it there.",
		Yes: "Close Tab", Danger: true,
	}, func(ans AskAnswered) {
		delete(m.ending, id)
		if !ans.Yes || !a.has(id) {
			return
		}
		if a.rejoins[m.machine] != nil {
			a.failed("Couldn't close the tab on "+name, "kakel is connecting to "+name+" again. Try again once it has.")
			return
		}
		if now, farNow, ok := a.farOfMirrored(id); ok && farNow == far {
			m.ending[id] = true
			a.endPaneThere(m, now, name, id, far)
			return
		}
		// Moved out of the window, or no longer connected: closed here only, its shell running on there
		a.closePane(id)
	})
	return true
}

// farOfMirrored is the connection and the pane there that pane id shows, while id is in a window here showing one
// there and that kakel is connected.
func (a *app) farOfMirrored(id string) (sw *machines.Window, far string, ok bool) {
	w := a.ownerOf(id)
	if w == nil || w.mirror == nil || a.rejoins[w.mirror.machine] != nil || a.paneNamed(id).Machine != w.mirror.machine {
		return nil, "", false
	}
	if sw = a.machines.Get(w.mirror.machine).Window; sw == nil {
		return nil, "", false
	}
	far, ok = a.boundOf(sw)[id]
	return sw, far, ok
}

// endPaneThere asks the kakel called name, connected to as sw, to close its pane far, and closes pane id here, of
// mirror m, once it has.
func (a *app) endPaneThere(m *mirror, sw *machines.Window, name, id, far string) {
	go func() {
		err := sw.Serve.EndPane(far)
		select {
		case a.events <- func() {
			delete(m.ending, id)
			if err != nil {
				a.failed("Couldn't close the tab on "+name, err.Error())
				return
			}
			if a.has(id) {
				a.remove(id)
			}
		}:
		case <-a.ctx.Done():
		}
	}()
}
