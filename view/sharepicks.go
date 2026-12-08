package view

import (
	"image/color"
	"strconv"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/settings"
)

// pickNotes is what a share's page says about its windows and panes,
// over the list to pick them from: that it has nothing left, that a
// layout it has panes of is open twice, what came back as its layout
// opened again, each window or pane not open now with Remove, and each
// window to save as a layout so what is picked in it lasts. Each line
// grows in and shrinks out as it comes and goes, and one whose words
// change cross-fades to them.
type pickNotes struct {
	node                 gunim.Node
	empty, twice, back   *widget.Fold
	emptySays, twiceSays *fadeSays
	backSays             *fadeSays
	gone, unkept         *widget.List
	goneFold, keptFold   *widget.Fold
	p                    *sharingPane
	id                   string
}

func (p *sharingPane) newPickNotes(id string) *pickNotes {
	n := &pickNotes{p: p, id: id, gone: widget.NewList(), unkept: widget.NewList(),
		emptySays: newFadeSays(look.Guest), twiceSays: newFadeSays(look.Guest), backSays: newFadeSays(look.Faint)}
	n.empty = widget.NewFold(n.emptySays.node, false)
	n.twice = widget.NewFold(n.twiceSays.node, false)
	n.back = widget.NewFold(n.backSays.node, false)
	n.goneFold = widget.NewFold(n.gone, false)
	n.keptFold = widget.NewFold(n.unkept, false)
	n.node = folded(n.empty, n.twice, n.back, n.goneFold, n.keptFold)
	return n
}

// sync shows notes, of a share on or off.
func (n *pickNotes) sync(notes app.PickNotes, on bool, u *gunim.UI) {
	if notes.Empty {
		says := "Nothing it gave is open now. It stays on: what it gave comes back as its layout opens, or pick something again."
		if !on {
			says = "Nothing it gave is open now. What it gave comes back as its layout opens, or pick something again."
		}
		n.emptySays.set(says, u)
	}
	n.empty.SetOpen(notes.Empty, u)
	if len(notes.Twice) > 0 {
		n.twiceSays.set(twiceWords(notes.Twice, notes.TwiceFirst), u)
	}
	n.twice.SetOpen(len(notes.Twice) > 0, u)
	if len(notes.Back) > 0 {
		n.backSays.set(backWords(notes.Back), u)
	}
	n.back.SetOpen(len(notes.Back) > 0, u)
	n.goneFold.SetOpen(len(notes.Gone) > 0, u)
	n.keptFold.SetOpen(len(notes.Unkept) > 0, u)
	widget.Sync(n.gone, u, notes.Gone, goneKey,
		func(g app.GonePick) *goneRow {
			r := n.newGoneRow(g)
			r.show(g, nil)
			return r
		},
		func(r *goneRow, g app.GonePick, u *gunim.UI) { r.show(g, u) })
	widget.Sync(n.unkept, u, notes.Unkept,
		func(w app.PickWindow) widget.Key { return widget.Key(strconv.Itoa(w.N)) },
		func(w app.PickWindow) *unkeptRow {
			r := n.newUnkeptRow(w.N)
			r.title.Text = w.Title
			r.title.Fades = true
			return r
		},
		func(r *unkeptRow, w app.PickWindow, _ *gunim.UI) { r.title.Text = w.Title })
}

// twiceWords says that the layouts named are each open in more than one
// window, and which window of each the share has: first says the one
// that opened first.
func twiceWords(names []string, first bool) string {
	quoted := make([]string, 0, len(names))
	for _, n := range names {
		quoted = append(quoted, `"`+n+`"`)
	}
	says := `The layout ` + quoted[0] + ` is open in more than one window.`
	if len(quoted) > 1 {
		says = `The layouts ` + strings.Join(quoted[:len(quoted)-1], ", ") + ` and ` + quoted[len(quoted)-1] + ` are each open in more than one window.`
	}
	which := "the window that opened first"
	if len(quoted) > 1 {
		which = "the window of each that opened first"
	}
	if first {
		return says + ` This share has ` + which + `.`
	}
	return says + ` This share has what was picked; after kakel restarts, it has ` + which + `.`
}

// backWords says what came back as its layout opened again.
func backWords(titles []string) string {
	named := make([]string, 0, len(titles))
	for _, t := range titles {
		if t == "" {
			t = "A pane"
		}
		named = append(named, `"`+t+`"`)
	}
	if len(named) == 1 {
		return named[0] + " closed, and came back as its layout opened again. This share has it again."
	}
	return strings.Join(named, ", ") + " closed, and came back as their layout opened again. This share has them again."
}

// goneKey tells apart the windows and panes not open now.
func goneKey(g app.GonePick) widget.Key {
	it := g.Item
	return widget.Key(it.Kind + "\x00" + it.ID + "\x00" + it.Layout + "\x00" + it.Slot)
}

// goneRow is a window or pane not open now: what it was called, why it
// is not shared now, and Remove.
type goneRow struct {
	held
	title *widget.Label
	says  *fadeSays
}

func (n *pickNotes) newGoneRow(g app.GonePick) *goneRow {
	r := &goneRow{title: widget.NewLabel(""), says: newFadeSays(look.Faint)}
	// A pane's title changes as it is named again: it fades to the new
	// one, as the line under it does.
	r.title.Fades = true
	remove := widget.NewButton("Remove")
	remove.Icon = icon.X
	remove.Tooltip = "Stop sharing it"
	id, it := n.id, g.Item
	remove.OnClick = countedDo(&n.p.edits, func(*gunim.UI) gunim.Intent { return app.RemovePick{ID: id, Item: it} })
	text := widget.Column(r.title, r.says.node)
	text.Cross, text.Gap = widget.CrossStretch, settingsDetail
	row := widget.NewLabelled(text, remove)
	r.node = &pickIndent{row}
	return r
}

// show says what it was and whether it comes back, cross-fading to new
// words with u, or in place with nil.
func (r *goneRow) show(g app.GonePick, u *gunim.UI) {
	it := g.Item
	r.title.Text = it.Title
	if r.title.Text == "" {
		r.title.Text = "A pane"
		if it.Kind == settings.ItemWindow {
			r.title.Text = "A window"
		}
	}
	says := "Not open since kakel restarted."
	if g.Closed {
		says = "Closed."
	}
	if g.Layout != "" {
		says += ` It comes back when the layout "` + g.Layout + `" opens.`
	} else {
		says += " It can't come back: remove it, and pick it again once it is open."
	}
	r.says.set(says, u)
}

// fadeSays is a line of words that cross-fades to new ones, rather than
// swapping them in place.
type fadeSays struct {
	node  *widget.Pages
	said  string
	color theme.Token[color.NRGBA]
}

func newFadeSays(c theme.Token[color.NRGBA]) *fadeSays {
	f := &fadeSays{color: c}
	f.node = widget.NewPages(f.label(""))
	f.node.InTurn = true
	return f
}

func (f *fadeSays) label(s string) *widget.Label {
	l := widget.NewLabel(s)
	l.Color = f.color
	return l
}

// set shows says, cross-fading to it with u: the old words out first,
// so the two never show over each other. With nil, before the line is
// mounted, it is in place at once.
func (f *fadeSays) set(says string, u *gunim.UI) {
	if says == f.said {
		return
	}
	f.said = says
	f.node.Show(f.label(says), geom.Point{}, u)
}

// unkeptRow is a window whose picks a restart loses, with the button
// that saves it as a layout, which they last by.
type unkeptRow struct {
	held
	title *widget.Label
}

func (n *pickNotes) newUnkeptRow(win int) *unkeptRow {
	r := &unkeptRow{title: widget.NewLabel("")}
	says := faintLabel("Save this window as a layout to keep it shared after a restart.")
	save := widget.NewButton("Save as Layout…")
	save.Icon = icon.Save
	w := n.p.w
	save.OnClick = func(u *gunim.UI) gunim.Intent {
		w.saveLayoutDialogFor(win, "", u)
		return nil
	}
	text := widget.Column(r.title, says)
	text.Cross, text.Gap = widget.CrossStretch, settingsDetail
	row := widget.NewLabelled(text, save)
	r.node = &pickIndent{row}
	return r
}
