package app

import (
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
	// Here says a window here shows it.
	Here bool
}

// mirror is how a window here shows window window of the kakel machine.
type mirror struct {
	machine machines.ID
	window  int
	// heard is the window's arrangement there as last heard, and sent as it was last said there, both by the
	// panes' IDs there.
	heard, sent *serve.Node
	// asking counts the arrangements said there and not answered yet, opening the terminals asked for there and
	// not here yet, and attaching the panes there being shown here.
	asking, opening, attaching int
	// shown are the panes there being shown here, by their IDs there.
	shown map[string]bool
	// stale is the arrangement heard before the last one said, not shown again as it is heard until one after it.
	stale *serve.Node
	// out are the panes there this window said leave it, by their IDs there, until heard gone.
	out map[string]bool
}

// staleFor is how long a window here waits for the window there to say how it stands after a change said there.
const staleFor = 2 * time.Second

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
		out = append(out, ServerWindow{Window: l.Window, Name: windowName(w, l, i+1), Here: a.mirrorOf(name, l.Window) != nil})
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
	var walk func(n *serve.Node)
	walk = func(n *serve.Node) {
		if n == nil {
			return
		}
		if n.Kind == serve.NodeItem {
			if o, ok := w.Serve.OpenNamed(n.ID); ok && o.Label != "" {
				tabs = append(tabs, oneLine(o.Label))
			}
			return
		}
		for _, k := range n.Kids {
			walk(k)
		}
	}
	walk(l.Root)
	switch {
	case len(tabs) == 0:
		return "Window " + strconv.Itoa(nth)
	case len(tabs) > 3:
		return strings.Join(tabs[:3], ", ") + fmt.Sprintf(" and %d more", len(tabs)-3)
	}
	return strings.Join(tabs, ", ")
}

// mirrorOf is the window here showing window window of the kakel name, nil for none.
func (a *app) mirrorOf(name machines.ID, window int) *ownWin {
	for _, w := range a.wins {
		if !w.gone && w.mirror != nil && w.mirror.machine == name && w.mirror.window == window {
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
		if a.machines.Get(in.Machine).Window != w || a.mirrorOf(in.Machine, in.Window) != nil {
			return false
		}
		nw.mirror = &mirror{machine: in.Machine, window: in.Window, shown: map[string]bool{}, out: map[string]bool{}}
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
	l, ok := layoutOf(sw, m.window)
	if !ok {
		select {
		case <-sw.Serve.Listed():
			a.unmirror(win, "it has closed there")
		default:
		}
		return
	}
	lw := a.layout.Window(win.id)
	if lw == nil {
		return
	}
	heard := l.Root
	if m.stale != nil {
		if sameServed(heard, m.stale) {
			// Heard before the change said there took
			return
		}
		m.stale = nil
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
		missing = missing || !m.out[far] && (!shows(far) || a.ownerOf(sw.Bound[far]) != win)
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
	if lw = a.layout.Window(win.id); lw == nil {
		return
	}
	// There, and not shown here yet: opened here
	for far := range there {
		if shows(far) || m.shown[far] || m.out[far] || m.opening > 0 {
			continue
		}
		if _, ok := sw.Serve.OpenNamed(far); !ok {
			// Its pane not heard of yet: shown once it is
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
		if !inTree[id] && a.has(id) {
			kept = append(kept, id)
		}
	})
	tree = keepBeside(tree, lw.Root, kept)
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
	// The keyboard goes to a pane shown in front there
	if f := a.focusIn(win); f == "" || a.ownerOf(f) != win {
		if f := frontOf(tree); f != "" {
			a.setFocusIn(win, f)
		}
	} else if g := groupHolding(tree, f); g != nil {
		if front := frontOf(g); front != "" && !slices.ContainsFunc(g.Kids, func(k *dock.Node) bool { return k.ID == g.Front && holdsPane(k, f) }) {
			a.setFocusIn(win, front)
		}
	}
	m.heard = heard
	m.sent = a.servedFormOf(win)
}

// showInMirror opens pane far of the kakel connected to as sw in window win here, and arranges win again once it is.
func (a *app) showInMirror(win *ownWin, sw *machines.Window, far string) {
	m := win.mirror
	m.shown[far] = true
	m.attaching++
	a.starting++
	err := a.attachWindowAt(m.machine, far, Placement{Win: win.id}, true, func(_ string, err error) {
		a.starting--
		m.attaching--
		delete(m.shown, far)
		if errors.Is(err, errOpeningElsewhere) {
			// Arranged here once it is open: attachWindowAt says so
			return
		}
		if err != nil && a.machines.Get(m.machine).Window == sw {
			a.failed("Couldn't show a tab of "+a.machines.Name(m.machine), err.Error())
		}
		a.syncMirror(win)
	})
	if err != nil {
		a.starting--
		m.attaching--
		delete(m.shown, far)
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
			out.Front = out.Kids[0].ID
		}
		return out
	}
	return walk(lw.Root)
}

// tellMirrors says there each change made here to a window showing a window of a kakel of the user's own.
func (a *app) tellMirrors() {
	if a.gone {
		return
	}
	for _, win := range a.wins {
		m := win.mirror
		if m == nil || win.gone || m.attaching > 0 || m.opening > 0 || a.rejoins[m.machine] != nil {
			continue
		}
		sw := a.machines.Get(m.machine).Window
		if sw == nil {
			continue
		}
		now := a.servedFormOf(win)
		if sameServed(now, m.sent) {
			continue
		}
		// Those it had, it knew of; those it no longer has leave the window there
		var known []string
		walkServed(m.sent, func(far string) { known = append(known, far) })
		walkServed(now, func(far string) { delete(m.out, far) })
		for _, far := range known {
			if !inServed(now, far) {
				m.out[far] = true
			}
		}
		m.sent = now
		m.asking++
		stale := m.heard
		m.stale = stale
		window := m.window
		go func() {
			err := sw.Serve.Arrange(window, now, known)
			a.events <- func() {
				m.asking--
				if err != nil {
					m.stale = nil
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
			// Changed to just what it was there, no word comes of it
			time.Sleep(staleFor)
			a.events <- func() {
				if m.stale == stale && m.asking == 0 {
					m.stale = nil
					a.syncMirror(win)
				}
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
	win.mirror = nil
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
		best, most := "", 0
		for _, o := range olds {
			if o.n.Kind != n.Kind || o.n.ID == "" || used[o.n.ID] {
				continue
			}
			c := 0
			walkItems(n, func(id string) {
				if o.panes[id] {
					c++
				}
			})
			if c > most {
				best, most = o.n.ID, c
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

// keepBeside is tree with each of kept, panes of was, put back as a tab after the tab it followed in was, or else
// in tree's first group.
func keepBeside(tree, was *dock.Node, kept []string) *dock.Node {
	for _, id := range kept {
		after := tabBefore(was, id)
		if after != "" {
			if g := groupHolding(tree, after); g != nil {
				i := slices.IndexFunc(g.Kids, func(k *dock.Node) bool { return holdsPane(k, after) })
				g.Kids = slices.Insert(g.Kids, i+1, &dock.Node{ID: id, Kind: dock.Item})
				continue
			}
		}
		if g := firstGroup(tree); g != nil {
			g.Kids = append(g.Kids, &dock.Node{ID: id, Kind: dock.Item})
			continue
		}
		if tree == nil {
			tree = &dock.Node{Kind: dock.Group, Front: id, Kids: []*dock.Node{{ID: id, Kind: dock.Item}}}
			continue
		}
		tree = &dock.Node{Kind: dock.Row, Share: 0.5, Kids: []*dock.Node{tree, {Kind: dock.Group, Front: id, Kids: []*dock.Node{{ID: id, Kind: dock.Item}}}}}
	}
	return tree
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
