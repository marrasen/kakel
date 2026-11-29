package termview

import (
	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/look"
)

// While an agent waits for the user to type something into the pane, a
// chip says what it asks for, at the end of the cursor's row, where the
// typing goes. It grows in as the ask starts, glides with the cursor's
// row, and shrinks away once the user has typed it, or the ask ends any
// other way. Asked for something else while it shows, it shrinks away
// saying the one and grows in again saying the other. Nothing of it is on the program's screen: the program's
// text, its cursor and the lines kept to scroll back through are its own.

// askingRoom is how far the chip stands in from the pane's right edge.
var askingRoom = theme.Length("kakel.term.asking.room", 6)

// Kids is how many children a Term has. A node that embeds one puts its
// own after them.
const Kids = 2

// asking is the chip, and where it stands.
type asking struct {
	chip *widget.Badge
	// y is the top of the chip, gliding as the cursor's row moves, and
	// laid says it has stood somewhere, so it comes in where it is.
	y    *anim.Float
	laid bool
	// w is how wide it was last laid out, and next what it says once it
	// has shrunk away, while swap says it is on its way to saying it.
	w    float32
	next string
	swap bool
}

func (a *asking) init(g *anim.Group) {
	a.chip = widget.NewBadge("")
	a.chip.Back = look.TermBackground
	a.chip.SetHidden(true, nil)
	a.y = anim.NewFloat(0)
	g.Add(a.y)
}

// AskingWords is what the chip says while an agent asks for what.
func AskingWords(what string) string { return "Agent asks for “" + what + "”" }

// SetAsking shows the chip saying an agent asks for what, or takes it
// away, for "". u may be nil.
func (t *Term) SetAsking(what string, u *gunim.UI) {
	a := &t.asking
	switch words := AskingWords(what); {
	case what == "":
		// It shrinks away still saying what it said.
		a.swap = false
		a.chip.SetHidden(true, u)
	case a.chip.Hidden() && !a.swap:
		a.chip.Text = words
		a.chip.SetHidden(false, u)
	case words != a.chip.Text || a.swap:
		// Something else, while it shows: away with the one first, and
		// [asking.step] brings the other.
		a.next, a.swap = words, words != a.chip.Text
		a.chip.SetHidden(a.swap, u)
	}
}

// Asking is what the chip says, or is on its way to saying, and "" while
// it is hidden or on its way out.
func (t *Term) Asking() string {
	switch {
	case t.asking.swap:
		return t.asking.next
	case t.asking.chip.Hidden():
		return ""
	}
	return t.asking.chip.Text
}

// step brings the chip's new words once the old have shrunk away, and
// reports whether it is still on the way to them.
func (a *asking) step() bool {
	if !a.swap {
		return false
	}
	if a.w > 0 {
		return true
	}
	a.chip.Text, a.swap = a.next, false
	a.chip.SetHidden(false, nil)
	return true
}

// layoutAsking stands the chip at the right end of the cursor's row, or
// as near as the pane has room for, kept inside the screen where the
// screen is narrower than the pane.
func (t *Term) layoutAsking(k gunim.Child, size geom.Size, f gunim.Frame) {
	room := askingRoom.Get(f.Theme)
	at, cell := t.Drawn()
	cols, _ := t.cells.GridSize()
	right := min(size.W, at.X+float32(cols)*cell.W)
	if right <= 0 {
		right = size.W
	}
	s := k.Layout(gunim.Constraints{Max: geom.Sz(max(right-2*room, 0), size.H)})
	t.asking.w = s.W
	// At its full height, as it is on its way in and out at its own.
	h := widget.BadgeHeight.Get(f.Theme)
	caret := t.TextCaret()
	y := caret.Min.Y + (caret.Size().H-h)/2
	y = min(max(y, room), max(size.H-h-room, room))
	switch {
	case !t.asking.laid || s.W <= 0:
		// Nowhere yet, or not showing: it comes in where it is.
		t.asking.y.Jump(y)
	case t.asking.y.Target() != y:
		t.asking.y.Animate(y, widget.Settle.Get(f.Theme))
	}
	t.asking.laid = true
	k.Place(geom.Pt(right-room-s.W, t.asking.y.Value()+(h-s.H)/2))
}
