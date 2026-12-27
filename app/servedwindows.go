package app

import (
	"fmt"
	"log"
	"slices"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/session"
)

// A kakel of the user's own, connected to with their key, shows one of this kakel's windows as a window of its own:
// it arranges that window here as it has it there, and opens new terminals in it. A pane it takes out of the window
// leaves for a window of its own here, its shell running on.

// arrangeFor arranges window as root says, for a kakel that reaches the whole of this one.
func (a *app) arrangeFor(window int, root *serve.Node, known []string, by string) error {
	_, err := onApp(a, func() (struct{}, error) { return struct{}{}, a.arrangeWindow(window, root, known, by) })
	return err
}

// arrangeWindow arranges window as root says: its panes there, in its splits and tabs. A pane root names that is in
// another window moves in. One of the window's that root leaves out moves to a window of its own when the other kakel
// knew of it, and stays where it is when not. The window's layout says by from then on.
func (a *app) arrangeWindow(window int, root *serve.Node, known []string, by string) error {
	win := a.winByID(window)
	lw := a.layout.Window(window)
	if win == nil || win.gone || lw == nil {
		return fmt.Errorf("there is no window %d here", window)
	}
	offered := func(id string) bool {
		return a.has(id) && servedKind(a.paneNamed(id).Kind) != ""
	}
	named := map[string]bool{}
	tree := mappedTree(root, func(id string) string {
		if !offered(id) || named[id] {
			return ""
		}
		named[id] = true
		return id
	}, a.namesLike(lw.Root))
	// What root leaves out: known there, it leaves the window; else it stays
	knew := map[string]bool{}
	for _, id := range known {
		knew[id] = true
	}
	var out, stay []string
	walkItems(lw.Root, func(id string) {
		switch {
		case named[id]:
		case offered(id) && knew[id]:
			out = append(out, id)
		default:
			stay = append(stay, id)
		}
	})
	tree = keepBeside(tree, lw.Root, stay, false)
	// Those in another window here first leave it, and one leaving for a window of its own stays
	for id := range named {
		delete(a.serving.leaving, id)
		if from := a.ownerOf(id); from != nil && from != win {
			i := slices.IndexFunc(a.st.Panes, func(p Pane) bool { return p.ID == id })
			next := a.take(id)
			a.refocus(from, id, next, i)
		}
	}
	// Those leaving stay in a group of their own until their windows open, unseen by the other kakels
	kept := tree
	if len(out) > 0 {
		g := &dock.Node{Kind: dock.Group, Front: out[0]}
		for _, id := range out {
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
	win.arrangedBy = by
	if slices.Contains(out, a.focusIn(win)) {
		if f := frontOf(kept); f != "" {
			a.setFocusIn(win, f)
		}
	} else {
		a.focusShown(win, tree)
	}
	for _, id := range out {
		a.toOwnWindow(id)
	}
	log.Printf("arranged window %d as another kakel of the user's own has it", window)
	return nil
}

// endPaneFor closes pane id here, ending what runs in it, for a kakel that reaches the whole of this one.
func (a *app) endPaneFor(id string) error {
	_, err := onApp(a, func() (struct{}, error) {
		p := a.paneNamed(id)
		if !a.has(id) || a.kindOfPane(id) != KindTerminal {
			return struct{}{}, fmt.Errorf("there is no terminal %s here", id)
		}
		if p.Machine != "" || p.Joined != "" {
			return struct{}{}, fmt.Errorf("%s runs on another computer, and only it can end it", a.paneForLog(p))
		}
		log.Printf("%s: closed by another kakel of the user's own", a.paneForLog(p))
		a.closePane(id)
		if a.has(id) {
			return struct{}{}, fmt.Errorf("%s stays open here", a.paneForLog(p))
		}
		return struct{}{}, nil
	})
	return err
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
	// Out of a window that doesn't show here, into another that doesn't
	hidden := a.ownerOf(id) != nil && a.ownerOf(id).hidden
	a.openWindowHow(nil, geom.Pt(40, 40), a.opts.WindowSize(), nil, hidden, func(w *ownWin) bool {
		// Named in a window since, it stays there
		still := a.serving.leaving[id] && a.has(id)
		delete(a.serving.leaving, id)
		if !still {
			return false
		}
		if from := a.ownerOf(id); hidden && from != nil {
			w.hiddenFor, w.said = slices.Clone(from.hiddenFor), slices.Clone(from.said)
		}
		a.moveToWindow(id, w)
		return true
	}, func() { delete(a.serving.leaving, id) })
}

// openInWindowFor opens a new terminal here in window, as a tab beside pane beside, or in the window's first group,
// for a kakel that reaches the whole of this one, in a pane that kakel watches.
func (a *app) openInWindowFor(window int, beside string, cols, rows int) (session.Session, serve.Attached, error) {
	return a.openInWindowFrom(nil, window, beside, cols, rows)
}

// openInWindowFrom is openInWindowFor for the kakel signed in with from,
// nil for none known.
func (a *app) openInWindowFrom(from ssh.PublicKey, window int, beside string, cols, rows int) (session.Session, serve.Attached, error) {
	type opened struct {
		sess session.Session
		id   string
	}
	got, err := onApp(a, func() (opened, error) {
		defer a.openingFor(from)()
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
		a.noteOpenedFor(id, from)
		sess, err := a.watchPane(a.terminal(id), cols, rows, true)
		return opened{sess, id}, err
	})
	if err != nil {
		return nil, serve.Attached{}, err
	}
	return got.sess, serve.Attached{ID: got.id, Kind: serve.OpenTerminal}, nil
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
