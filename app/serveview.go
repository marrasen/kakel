package app

import (
	"fmt"
	"log"

	"github.com/marrasen/gunim/widget/dock"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// What this kakel tells the kakels it serves of how it stands, besides
// what it has open, and how it sizes the panes they are in: see serve's
// two-way control channel.

// SetShareSizeBy sets who sets the size of the panes a share gives, at
// once for everyone in it now and kept for the next time: SizeBy is
// settings.SizeByThem or settings.SizeByMe. Share is the share's ID,
// settings.EverythingID for remote access.
type SetShareSizeBy struct {
	Share  string
	SizeBy string
}

// setShareSizeBy does SetShareSizeBy.
func (a *app) setShareSizeBy(in SetShareSizeBy) error {
	if in.SizeBy != settings.SizeByThem && in.SizeBy != settings.SizeByMe {
		return fmt.Errorf("%q is not who sets the size", in.SizeBy)
	}
	if a.settings != nil {
		if err := a.settings.EditShare(in.Share, func(sh *settings.Share) { sh.SizeBy = in.SizeBy }); err != nil {
			return err
		}
	}
	a.sizeLiveBy(in.Share, in.SizeBy)
	return nil
}

// sizeLiveBy has everyone in share id now sized as by says: on remote
// access's server, and the shares', where a share's guests are.
func (a *app) sizeLiveBy(id, sizeBy string) {
	by := servedSizeBy(sizeBy)
	for _, srv := range []*serve.Server{a.serving.server, a.shares.server} {
		if srv == nil {
			continue
		}
		for _, c := range srv.Clients() {
			if shareOfClient(c) == id {
				srv.SetSizeBy(c, by)
			}
		}
	}
}

// shareOfClient is the ID of the share client c came in by, as the
// settings keep it: remote access is the Everything share.
func shareOfClient(c *serve.Client) string {
	if id := c.Share(); id != "" {
		return id
	}
	return settings.EverythingID
}

// servedSizeBy is a share's SizeBy as serve has it.
func servedSizeBy(by string) serve.SizeBy {
	if by == settings.SizeByMe {
		return serve.SizeByHost
	}
	return serve.SizeByClient
}

// sizeByFor is who sets the size of the panes client c is in, as its
// share says. It is called from a goroutine of the server's.
func (a *app) sizeByFor(c *serve.Client) serve.SizeBy {
	by, err := onApp(a, func() (serve.SizeBy, error) {
		if a.settings == nil {
			return serve.SizeByClient, nil
		}
		id := shareOfClient(c)
		if id == settings.EverythingID {
			return servedSizeBy(a.settings.Everything().SizeBy), nil
		}
		sh, _ := a.settings.Share(id)
		return servedSizeBy(sh.SizeBy), nil
	})
	if err != nil {
		// The window is closing: nobody is sized.
		return serve.SizeByHost
	}
	return by
}

// sizeServed notes the size serve gives a pane, 0 by 0 to give it back to
// the layout, for the program's goroutine to apply. It is called from
// the server's goroutines, in order, and must not wait on the program:
// the latest size of each pane is kept, and the program applies what is
// kept when it gets to it.
func (a *app) sizeServed(pane string, cols, rows int) {
	a.serving.mu.Lock()
	// One post is waiting already while sized holds anything: it
	// applies this size too, so a flood of sizes makes one goroutine.
	first := a.serving.sized == nil
	if first {
		a.serving.sized = map[string][2]int{}
	}
	a.serving.sized[pane] = [2]int{cols, rows}
	a.serving.mu.Unlock()
	if first {
		go post(a, a.applyServedSizes)
	}
}

// applyServedSizes gives each pane the size serve last gave it.
func (a *app) applyServedSizes() {
	a.serving.mu.Lock()
	sized := a.serving.sized
	a.serving.sized = nil
	a.serving.mu.Unlock()
	for pane, size := range sized {
		t := a.terminal(pane)
		if t == nil {
			continue
		}
		if size == [2]int{} {
			t.Release()
			continue
		}
		t.Hold(size[0], size[1])
	}
}

// tellServedView tells the kakels served where this window's user is,
// how its panes stand and its theme. serve says only what changed, and
// to a scoped client only of its own panes.
//
// Worked out only while somebody is connected: it runs on every change
// the program publishes. With nobody connected, how the panes stood is
// forgotten: a kakel arriving looks its windows up in what it is told
// first, so it hears nothing of them until it is counted in.
func (a *app) tellServedView() {
	if len(a.serving.clients) == 0 && len(a.shares.clients) == 0 {
		for _, srv := range []*serve.Server{a.serving.server, a.shares.server} {
			if srv != nil {
				srv.ForgetLayout()
			}
		}
		return
	}
	focus := ""
	for _, p := range a.st.Panes {
		if p.ID == a.st.Focus && servedKind(p.Kind) != "" {
			focus = p.ID
		}
	}
	layout, theme := a.servedLayout(), a.sharedTheme()
	for _, srv := range []*serve.Server{a.serving.server, a.shares.server} {
		if srv == nil {
			continue
		}
		srv.SetFocus(focus)
		srv.SetLayout(layout)
		if theme != nil {
			srv.SetTheme(theme)
		}
	}
	a.tellShareViews(focus)
}

// servedLayout is how the panes offered to another kakel stand in this
// one's windows.
func (a *app) servedLayout() []serve.WindowLayout {
	offered := map[string]bool{}
	for _, p := range a.st.Panes {
		offered[p.ID] = servedKind(p.Kind) != ""
	}
	keep := func(id string) bool { return offered[id] && !a.serving.leaving[id] }
	a.nameWindows()
	out := []serve.WindowLayout{}
	for _, w := range a.wins {
		win := a.layout.Window(w.id)
		if w.gone || win == nil {
			continue
		}
		// A name the user gave it is for their own kakels, and guests hear its layout's.
		guests := a.layoutName(w.fromLayout)
		title := w.name
		if title == "" {
			title = guests
		}
		name := w.called
		if w.mirror != nil {
			title, name = guests, ""
		}
		out = append(out, serve.WindowLayout{
			Window: w.id,
			Root:   serve.Pruned(servedNode(win.Root), keep),
			Room:   serve.Size{W: w.dock.W, H: w.dock.H},
			Cell:   serve.Size{W: w.cell.W, H: w.cell.H},
			Title:  title, GuestTitle: guests,
			Name: name, Mirror: w.mirror != nil,
			By: w.arrangedBy,
		})
	}
	return out
}

// layoutName is the name of the saved layout id, "" for none.
func (a *app) layoutName(id string) string {
	if id == "" {
		return ""
	}
	for _, l := range a.st.Layouts {
		if l.ID == id {
			return l.Name
		}
	}
	return ""
}

// servedNode is a dock's tree as serve carries it.
func servedNode(n *dock.Node) *serve.Node {
	if n == nil {
		return nil
	}
	out := &serve.Node{ID: n.ID, Kind: serve.NodeKind(n.Kind), Share: n.Share, Front: n.Front}
	for _, k := range n.Kids {
		out.Kids = append(out.Kids, servedNode(k))
	}
	return out
}

// sayVersionOf says, when the kakel at the other end speaks another
// protocol than this one, which of the two should update. who names
// it. It is logged, and returns the words for a notice, "" for none.
func sayVersionOf(who string, other serve.Version) string {
	built := ""
	if other.Build != "" {
		built = " (" + other.Build + ")"
	}
	var said string
	switch serve.Update(serve.This(), other) {
	case serve.Them:
		said = who + " runs an older kakel" + built + ". Update kakel there to use all this one can."
	case serve.Me:
		said = who + " runs a newer kakel" + built + ". Update this kakel to use all that one can."
	default:
		return ""
	}
	log.Print(said)
	return said
}
