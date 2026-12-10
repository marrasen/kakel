package termview

import (
	"math"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/look"
)

// While an agent waits for the user to type something into the pane, a
// chip says what it asks for, at the end of the cursor's row, where the
// typing goes, or on the nearest row where it covers none of the
// program's text. It grows in as the ask starts, glides with the
// cursor's row, and shrinks away once the user has typed it, or the ask
// ends any other way. Asked for something else while it shows, it
// shrinks away saying the one and grows in again saying the other.
// Nothing of it is on the program's screen: the program's text, its
// cursor and the lines kept to scroll back through are its own.

// askingRoom is how far the chip stands in from the pane's right edge.
var askingRoom = theme.Length("kakel.term.asking.room", 6)

// Kids is how many children a Term has. A node that embeds one puts its
// own after them.
const Kids = 2

// asking is the chip, and where it stands.
type asking struct {
	chip *widget.Badge
	// y is the top of the chip, gliding as the row it stands on moves.
	y *anim.Float
	// w is how wide it was last laid out, and next what it says once it
	// has shrunk away, while swap says it is on its way to saying it.
	// full is how wide it is once grown in.
	w, full float32
	next    string
	swap    bool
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

// ReconnectingWords is what the chip says while the pane waits for its connection to come back.
const ReconnectingWords = "Reconnecting…"

// SetAsking shows the chip saying an agent asks for what, or takes it
// away, for "". u may be nil.
func (t *Term) SetAsking(what string, u *gunim.UI) {
	words := ""
	if what != "" {
		words = AskingWords(what)
	}
	t.SetChip(words, u)
}

// SetChip shows the chip saying words, or takes it away, for "". u may be nil.
func (t *Term) SetChip(words string, u *gunim.UI) {
	a := &t.asking
	switch {
	case words == "":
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
// screen is narrower than the pane. Where that would cover something the
// program drew, it stands on the nearest row where it covers nothing,
// and glides on to another as the text under it changes.
func (t *Term) layoutAsking(k gunim.Child, size geom.Size, f gunim.Frame) {
	room := askingRoom.Get(f.Theme)
	at, cell := t.Drawn()
	cols, _ := t.cells.GridSize()
	right := min(size.W, at.X+float32(cols)*cell.W)
	if right <= 0 {
		right = size.W
	}
	s := k.Layout(gunim.Constraints{Max: geom.Sz(max(right-2*room, 0), size.H)})
	was := t.asking.w
	t.asking.w = s.W
	h := widget.BadgeHeight.Get(f.Theme)
	if s.W <= 0 {
		// Not showing: it is placed once it grows in.
		k.Place(geom.Pt(right-room, t.asking.y.Value()+(h-s.H)/2))
		return
	}
	// Where it stands is found for it at its full width and height, as
	// it is on its way in and out at its own.
	if shown := t.asking.chip.Shown(); shown > 0.001 {
		t.asking.full = min(s.W/shown, max(right-2*room, 0))
	}
	// Already showing, it keeps to its side of the cursor's row, and
	// does not cross the text there.
	from := float32(math.Inf(1))
	if was > 0 {
		from = t.asking.y.Target()
	}
	y := t.askingRow(right-room-t.asking.full, h, from, size, room)
	switch {
	case was <= 0:
		// Nowhere yet, or only now growing in: it comes in where it is.
		t.asking.y.Jump(y)
	case t.asking.y.Target() != y:
		t.asking.y.Animate(y, widget.Settle.Get(f.Theme))
	}
	k.Place(geom.Pt(right-room-s.W, t.asking.y.Value()+(h-s.H)/2))
}

// askingRow is the top of the chip, h tall and starting at x: on the
// cursor's row, or on the nearest row to it where the chip covers
// nothing drawn. Of a row above and one below as
// near, it takes the one nearer to y, where it stands now. Where every
// row has something under the chip, it stands on the cursor's.
func (t *Term) askingRow(x, h, y float32, size geom.Size, room float32) float32 {
	at, cell := t.Drawn()
	caret := t.TextCaret()
	cur := caret.Min.Y + (caret.Size().H-h)/2
	clamp := func(v float32) float32 { return min(max(v, room), max(size.H-h-room, room)) }
	if cell.W <= 0 || cell.H <= 0 {
		return clamp(cur)
	}
	// first is the first column the chip covers.
	first := int(math.Floor(float64((x - at.X) / cell.W)))
	// A chip a little taller than a row may reach into the rows beside
	// it by up to a quarter of one, where no letters are drawn.
	slack := cell.H / 4
	// Rows outside the screen, in the pane's margin, have nothing drawn
	// on them. Over the screen, the chip leaves alone the program's text,
	// its images, its cursor where it shows one, and what an input method
	// composes at the cursor.
	images := t.sh.T.Images()
	taken := func(r int) bool {
		if r < 0 || r >= len(t.inked) {
			return false
		}
		if t.inked[r] > first {
			return true
		}
		if r == t.cursorAt.Y && (t.compose.on() || !t.cursorHidden && t.cursorAt.X >= first) {
			return true
		}
		for _, im := range images {
			if r >= im.Top && r < im.Top+im.Rows && im.Col+im.Cols > first {
				return true
			}
		}
		return false
	}
	free := func(v float32) bool {
		top := int(math.Floor(float64((v + slack - at.Y) / cell.H)))
		bottom := int(math.Ceil(float64((v+h-slack-at.Y)/cell.H))) - 1
		for r := top; r <= bottom; r++ {
			if taken(r) {
				return false
			}
		}
		return true
	}
	rows := int(size.H/cell.H) + len(t.inked) + 1
	for d := range rows {
		pair := [...]float32{cur + float32(d)*cell.H, cur - float32(d)*cell.H}
		if math.Abs(float64(pair[1]-y)) < math.Abs(float64(pair[0]-y)) {
			pair[0], pair[1] = pair[1], pair[0]
		}
		for _, top := range pair {
			// Only rows in the pane: kept inside it, the chip stands a
			// little off one at the pane's top or bottom.
			if mid := top + h/2; mid < 0 || mid > size.H {
				continue
			}
			if top = clamp(top); free(top) {
				return top
			}
		}
	}
	return clamp(cur)
}
