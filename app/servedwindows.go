package app

import (
	"fmt"
	"log"
	"slices"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/session"
)

// A kakel of the user's own, connected to with their key, shows one of this kakel's windows as a window of its own:
// it arranges that window here as it has it there, and opens new terminals in it. A pane it takes out of the window
// leaves for a window of its own here, its shell running on.

// arrangeFor arranges window as root says, for a kakel that reaches the whole of this one.
func (a *app) arrangeFor(window int, root *serve.Node) error {
	_, err := onApp(a, func() (struct{}, error) { return struct{}{}, a.arrangeWindow(window, root) })
	return err
}

// arrangeWindow arranges window as root says: its panes there, in its splits and tabs. A pane root names that is in
// another window moves in, and one of the window's that root leaves out moves to a window of its own.
func (a *app) arrangeWindow(window int, root *serve.Node) error {
	win := a.winByID(window)
	lw := a.layout.Window(window)
	if win == nil || win.gone || lw == nil {
		return fmt.Errorf("there is no window %d here", window)
	}
	offered := func(id string) bool {
		p := a.paneNamed(id)
		return p.ID != "" && servedKind(p.Kind) != ""
	}
	named := map[string]bool{}
	var walk func(n *serve.Node) *dock.Node
	walk = func(n *serve.Node) *dock.Node {
		if n == nil {
			return nil
		}
		if n.Kind == serve.NodeItem {
			if !offered(n.ID) || named[n.ID] {
				return nil
			}
			named[n.ID] = true
			return &dock.Node{ID: n.ID, Kind: dock.Item}
		}
		out := &dock.Node{Kind: dock.Kind(n.Kind), Share: n.Share}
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
		case len(out.Kids) == 1 && out.Kind != dock.Group:
			return out.Kids[0]
		}
		return out
	}
	tree := walk(root)
	// What root leaves out: offered, it leaves the window; kept back, it stays
	var out, stay []string
	walkItems(lw.Root, func(id string) {
		switch {
		case named[id]:
		case offered(id):
			out = append(out, id)
		default:
			stay = append(stay, id)
		}
	})
	// Those in another window here first leave it
	for id := range named {
		if from := a.ownerOf(id); from != nil && from != win {
			i := slices.IndexFunc(a.st.Panes, func(p Pane) bool { return p.ID == id })
			next := a.take(id)
			a.refocus(from, id, next, i)
		}
	}
	// Those leaving stay in a group of their own until their windows open, unseen by the other kakels
	if left := append(stay, out...); len(left) > 0 {
		g := &dock.Node{Kind: dock.Group, Front: left[0]}
		for _, id := range left {
			g.Kids = append(g.Kids, &dock.Node{ID: id, Kind: dock.Item})
		}
		if tree == nil {
			tree = g
		} else {
			tree = &dock.Node{Kind: dock.Row, Share: 0.5, Kids: []*dock.Node{tree, g}}
		}
	}
	lw.Root = tree
	a.layout.Mend(nil)
	if !slices.Contains(a.panesOf(win), a.focusIn(win)) {
		if f := frontOf(tree); f != "" {
			a.setFocusIn(win, f)
		}
	}
	for _, id := range out {
		a.toOwnWindow(id)
	}
	log.Printf("arranged window %d as another kakel of the user's own has it", window)
	return nil
}

// panesOf are the IDs of the panes in window w.
func (a *app) panesOf(w *ownWin) []string {
	var ids []string
	for _, p := range a.panesIn(w) {
		ids = append(ids, p.ID)
	}
	return ids
}

// toOwnWindow moves pane id, taken out of its window by another kakel, to a window of its own, and keeps it from
// the other kakels until it is there.
func (a *app) toOwnWindow(id string) {
	if a.serving.leaving[id] {
		return
	}
	if a.serving.leaving == nil {
		a.serving.leaving = map[string]bool{}
	}
	a.serving.leaving[id] = true
	done := func() { delete(a.serving.leaving, id) }
	a.openWindowOr(nil, geom.Pt(40, 40), a.opts.WindowSize(), nil, func(w *ownWin) bool {
		done()
		if !a.has(id) {
			return false
		}
		a.moveToWindow(id, w)
		return true
	}, done)
}

// openInWindowFor opens a new terminal here in window, as a tab beside pane beside, or in the window's first group,
// for a kakel that reaches the whole of this one, in a pane that kakel watches.
func (a *app) openInWindowFor(window int, beside string, cols, rows int) (session.Session, serve.Attached, error) {
	type opened struct {
		sess session.Session
		id   string
	}
	got, err := onApp(a, func() (opened, error) {
		win := a.winByID(window)
		lw := a.layout.Window(window)
		if win == nil || win.gone || lw == nil {
			return opened{}, fmt.Errorf("there is no window %d here", window)
		}
		at := Placement{Win: window}
		if g := a.layout.GroupOf(beside); g != nil && a.ownerOf(beside) == win {
			at.Group = g.ID
		} else if g := firstGroup(lw.Root); g != nil {
			at.Group = g.ID
		}
		var id string
		if err := a.openThen("", at, func(pane string, _ error) { id = pane }); err != nil {
			return opened{}, err
		}
		if a.ownerOf(id) != win {
			// Opened where the window asked is not: it goes there
			a.moveToWindow(id, win)
		}
		a.openedFor[id] = true
		sess, err := a.watchPane(a.terminal(id), cols, rows, true)
		return opened{sess, id}, err
	})
	if err != nil {
		return nil, serve.Attached{}, err
	}
	return got.sess, serve.Attached{ID: got.id, Kind: "Terminal"}, nil
}

// firstGroup is the first group of tabs in n, nil for none.
func firstGroup(n *dock.Node) *dock.Node {
	if n == nil {
		return nil
	}
	if n.Kind == dock.Group {
		return n
	}
	for _, k := range n.Kids {
		if g := firstGroup(k); g != nil {
			return g
		}
	}
	return nil
}
