package view

import (
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
)

// Dragging a saved server's card, or a folder's heading, onto a folder: its heading or the cards under it, or its row
// on the rail. The card or heading dims while it is away, a picture of it follows the pointer and says where a drop
// moves it, and the group it would land in rings.

// machineDrag is a saved server's card on its way to a folder.
type machineDrag struct{ m machines.ID }

// folderDrag is a folder's heading on its way into another folder.
type folderDrag struct{ id string }

// dragGrab is where the picture of a card or a heading hangs from the pointer.
var dragGrab = geom.Pt(18, 16)

// dragPicture is the picture a drag of name carries: its icon and its name on a card.
func dragPicture(ic *icon.Icon, name string) gunim.Node {
	l := widget.NewLabel(name)
	l.MaxLines = 1
	row := widget.Row(widget.NewIcon(ic, ""), l)
	row.Gap = theme.Fixed[float32](8)
	return widget.NewDragGhost(widget.NewCard(row), dragGrab)
}

// dropInto says what a drop of data into the folder to, "" for none, does: the hint its picture shows, and the intent
// to send, nil where the drop is refused. mine is false for data that is no folder's or machine's.
func (w *Window) dropInto(data any, to string) (hint widget.DropHint, in gunim.Intent, mine bool) {
	f := w.folders
	if to != "" {
		if _, ok := f.Folder(to); !ok {
			return widget.DropHint{}, nil, false
		}
	}
	where := "Move to " + folderPath(f, to)
	refused := func(text string) (widget.DropHint, gunim.Intent, bool) {
		return widget.DropHint{Text: text, Effect: widget.DropRefused}, nil, true
	}
	switch d := data.(type) {
	case machineDrag:
		if !w.isSaved(d.m) {
			return widget.DropHint{}, nil, false
		}
		now := f.In[string(d.m)]
		if _, ok := f.Folder(now); !ok {
			now = ""
		}
		switch {
		case now == to && to == "":
			return refused("Not in a folder already")
		case now == to:
			return refused("In " + folderPath(f, to) + " already")
		case to == "":
			where = "Move out of " + folderPath(f, now)
		}
		return widget.DropHint{Text: where, Effect: widget.DropMove}, app.FileMachines{Machines: []machines.ID{d.m}, Folder: to}, true
	case folderDrag:
		d0, ok := f.Folder(d.id)
		if !ok {
			return widget.DropHint{}, nil, false
		}
		switch {
		case to != "" && f.Within(to, d.id):
			return refused("A folder cannot contain itself")
		case d0.Parent == to && to == "":
			return refused("At the top level already")
		case d0.Parent == to:
			return refused("In " + folderPath(f, to) + " already")
		}
		for _, o := range f.Folders {
			if o.Parent == to && o.ID != d.id && strings.EqualFold(strings.TrimSpace(o.Name), strings.TrimSpace(d0.Name)) {
				if to == "" {
					return refused("A folder called " + o.Name + " is at the top level already")
				}
				return refused(folderPath(f, to) + " has a folder called " + o.Name + " already")
			}
		}
		if to == "" {
			where = "Move to Top Level"
		}
		return widget.DropHint{Text: where, Effect: widget.DropMove}, app.MoveMachineFolder{ID: d.id, Parent: to}, true
	}
	return widget.DropHint{}, nil, false
}

// dropOn sends what a drop of data into the folder to does, and reports whether it did anything.
func (w *Window) dropOn(data any, to string, u *gunim.UI) bool {
	_, in, _ := w.dropInto(data, to)
	switch in := in.(type) {
	case app.MoveMachineFolder:
		w.moveFolder(in, u)
	case nil:
		return false
	default:
		u.Send(w, in)
	}
	return true
}

// railTarget is the folder a rail row stands for, and false for a row that stands for none.
func railTarget(key widget.Key) (string, bool) {
	if id, ok := strings.CutPrefix(string(key), railFolder); ok {
		return id, true
	}
	return "", key == railUnfiled
}

// dragTarget is the folder of the group at p, in the grid's space, its key, and false where there is none to drop
// into there: a fixed section's, as THIS COMPUTER.
func (g *cardGrid) dragTarget(p geom.Point) (key, to string, ok bool) {
	for _, gr := range g.s.groups {
		if r, in := g.spans[gr.key]; !in || !r.Contains(p) {
			continue
		}
		switch {
		case gr.folder != "":
			return gr.key, gr.folder, true
		case gr.key == groupUnfiled:
			return gr.key, "", true
		}
		return "", "", false
	}
	return "", "", false
}

// lightDrop rings the group key, and fades every other's ring.
func (g *cardGrid) lightDrop(key string, u *gunim.UI) {
	for k, h := range g.s.heads {
		on := k == key
		if to := anim.OnOff(on); h.drop.Target() != to {
			if on {
				h.drop.Animate(to, widget.Quick.Get(u.Theme()))
			} else {
				h.drop.Animate(to, widget.Settle.Get(u.Theme()))
			}
		}
	}
	u.Invalidate()
}

// Handle implements [gunim.Handler]: a card or a heading dragged over a folder's group rings it, and a drop there
// moves it in.
func (g *cardGrid) Handle(e input.Event, u *gunim.UI) bool {
	switch e := e.(type) {
	case input.DragOver:
		key, to, ok := g.dragTarget(e.Pos)
		if !ok {
			g.lightDrop("", u)
			return false
		}
		hint, in, mine := g.s.w.dropInto(e.Data, to)
		if !mine {
			g.lightDrop("", u)
			return false
		}
		u.AnswerDrag(hint)
		if in == nil {
			key = ""
		}
		g.lightDrop(key, u)
		return true
	case input.DragLeave:
		g.lightDrop("", u)
		return true
	case input.Drop:
		g.lightDrop("", u)
		_, to, ok := g.dragTarget(e.Pos)
		return ok && g.s.w.dropOn(e.Data, to, u)
	}
	return false
}

// paintDrops rings each group a drag would land in, as far as it has lit.
func (g *cardGrid) paintDrops(p *paint.Painter, f gunim.Frame) {
	for _, gr := range g.s.groups {
		h := g.s.heads[gr.key]
		if h == nil {
			continue
		}
		t := min(h.drop.Value(), 1)
		if t <= 0.01 {
			continue
		}
		r, ok := g.spans[gr.key]
		if !ok {
			continue
		}
		c := widget.Accent.Get(f.Theme)
		fill := c
		fill.A = uint8(float32(fill.A) * 0.08 * t)
		c.A = uint8(float32(c.A) * t)
		p.RRect(r, 12, paint.Solid(fill))
		p.RRectStroke(r, 12, paint.Fill{}, paint.Stroke{Width: 2, Color: c})
	}
}

// dragFrom is where a drag can start from a press: its place, whether the button is down, and whether a drag is on.
type dragFrom struct {
	at       geom.Point
	down, on bool
}

// press notes a press of the primary button at p.
func (d *dragFrom) press(p geom.Point) { d.at, d.down, d.on = p, true, false }

// starts reports whether a move to p starts a drag, past dragSlop from the press.
func (d *dragFrom) starts(p geom.Point) bool {
	if !d.down || d.on || !moved(p, d.at) {
		return false
	}
	d.on = true
	return true
}

// carryCard starts dragging the saved server on r's card, the card dimming while it is away.
func (r *sideRow) carryCard(u *gunim.UI) {
	c := r.w.cards.cards[r.machine]
	if c == nil {
		return
	}
	c.away.Animate(1, widget.Quick.Get(u.Theme()))
	u.StartDrag(r, machineDrag{m: r.machine}, dragPicture(icon.Server, c.info.name), dragGrab)
}

// carryHead starts dragging the folder h heads, the heading dimming while it is away.
func (h *groupHead) carry(u *gunim.UI) {
	h.away.Animate(1, widget.Quick.Get(u.Theme()))
	u.StartDrag(h, folderDrag{id: h.g.folder}, dragPicture(icon.Folder, h.g.title), dragGrab)
}
