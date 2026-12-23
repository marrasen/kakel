package view

import (
	"slices"

	"github.com/marrasen/kakel/look"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// buttonBar is a strip along a pane: a line of text at the start, and
// the buttons that fit what the pane shows now at the end.
type buttonBar struct {
	label *widget.Label
	// shown are the buttons in the bar now.
	shown []gunim.Node
	// keep is the room the text keeps where the buttons would take it,
	// and squeeze the button that gives its own up for it, its label
	// ending in "…": as the bar narrows, a little at a time.
	keep    float32
	squeeze gunim.Node
	// squeezeTo is the width squeeze keeps before the text gives up room.
	squeezeTo float32
}

func newButtonBar() *buttonBar {
	b := &buttonBar{label: widget.NewLabel("")}
	b.label.Size, b.label.Color, b.label.MaxLines = widget.CaptionSize, look.Faint, 1
	return b
}

// set says text, beside buttons: those new to the bar arrive, and
// those it had and has no more go.
func (b *buttonBar) set(text string, u *gunim.UI, buttons ...gunim.Node) {
	b.label.Text = text
	want := slices.Clone(buttons)
	if u == nil || !u.Holds(b) {
		// Out of the window, as on a page not shown: they are there as it
		// comes.
		b.shown = want
		return
	}
	for _, n := range b.shown {
		if !slices.Contains(want, n) {
			u.Remove(n)
		}
	}
	for _, n := range want {
		if !slices.Contains(b.shown, n) {
			u.Insert(b, n)
		}
	}
	b.shown = want
}

// Children implements [gunim.Composite].
func (b *buttonBar) Children() []gunim.Node { return append([]gunim.Node{b.label}, b.shown...) }

// Layout implements [gunim.Node]: the label at the start, the buttons
// at the end, in the order they were given.
func (b *buttonBar) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	const padX, gap, height = 12, 8, 44
	// The children arrive in the order they were inserted, which is
	// not the order asked for; each is placed by its place in shown.
	sizes := map[gunim.Node]geom.Size{}
	byNode := map[gunim.Node]gunim.Child{}
	for i := 1; i < kids.Len(); i++ {
		k := kids.At(i)
		byNode[k.Node()] = k
		sizes[k.Node()] = k.Layout(gunim.Constraints{Max: geom.Sz(c.Max.W, height)})
	}
	// Short of room, room is found, a step at a time, from: the end of
	// squeeze's label past what it keeps, as Type into a long title gives
	// up its end; the room the text keeps; the others, each down to its
	// least (leastOf); squeeze, down to its own. So, as the pane jumps
	// narrower while the labels fold, no button lies over another or goes
	// under its icon, and Type keeps its width.
	var want, least []float32
	var nodes []gunim.Node
	for _, n := range b.shown {
		if s, ok := sizes[n]; ok {
			nodes = append(nodes, n)
			want = append(want, s.W)
			least = append(least, leastOf(n, s.W, f.Theme))
		}
	}
	room := c.Max.W - 2*padX - gap*float32(len(nodes))
	sq := slices.Index(nodes, b.squeeze)
	keep := b.keep
	used := func() float32 {
		var t float32
		for _, w := range want {
			t += w
		}
		return t
	}
	if over := used() + keep - room; over > 0 && sq >= 0 && b.squeezeTo > 0 && want[sq] > b.squeezeTo {
		want[sq] = max(b.squeezeTo, want[sq]-over)
	}
	if over := used() + keep - room; over > 0 {
		keep = max(0, keep-over)
	}
	if over := used() + keep - room; over > 0 {
		hold := least
		if sq >= 0 {
			hold = slices.Clone(least)
			hold[sq] = want[sq]
		}
		want = fitWidths(want, hold, room-keep)
	}
	if over := used() + keep - room; over > 0 && sq >= 0 {
		want[sq] = max(least[sq], want[sq]-over)
	}
	for i, n := range nodes {
		if want[i] < sizes[n].W-0.01 {
			sizes[n] = byNode[n].Layout(gunim.Constraints{Max: geom.Sz(want[i], height)})
		}
	}
	x := c.Max.W - padX
	for i := len(b.shown) - 1; i >= 0; i-- {
		k, ok := byNode[b.shown[i]]
		if !ok {
			continue
		}
		s := sizes[b.shown[i]]
		x -= s.W
		k.Place(geom.Pt(x, (height-s.H)/2))
		x -= gap
	}
	k := kids.At(0)
	s := k.Layout(gunim.Constraints{Max: geom.Sz(max(0, x-padX), height)})
	k.Place(geom.Pt(padX, (height-s.H)/2))
	return c.Constrain(geom.Sz(c.Max.W, height))
}

// Paint implements [gunim.Node].
func (b *buttonBar) Paint(p *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	p.RRect(geom.Rect{Max: box.Point()}, 0, paint.Solid(widget.MenuFill.Get(f.Theme)))
	p.RRect(geom.Rect{Max: geom.Pt(box.W, 1)}, 0, paint.Solid(widget.MenuBorder.Get(f.Theme)))
	for k := range kids.All {
		k.Paint(p)
	}
}

// widths is a node that says how wide it is with its label and with it
// folded away, as a button does: the least it may be given is the folded.
type widths interface {
	Widths(th *theme.Live) (label, folded float32)
}

// leastOf is the least room the node n may be given, natural its width now:
// a button's folded width, a line's least, the share of it a fold shows,
// and for any other node all it has.
func leastOf(n gunim.Node, natural float32, th *theme.Live) float32 {
	switch n := n.(type) {
	case widths:
		_, folded := n.Widths(th)
		return min(natural, folded)
	case *line:
		return min(natural, n.least)
	case *widget.Fold:
		if kids := n.Children(); len(kids) == 1 {
			if pl, ok := kids[0].(*paddedLine); ok {
				return min(natural, n.Shown()*(pl.lead+pl.line.least))
			}
		}
	}
	return natural
}

// fitWidths shares out room among widths wanted, each down to its least,
// in proportion to what it has above that, once the room is short: none
// goes under its least while another is over its own.
func fitWidths(want, least []float32, room float32) []float32 {
	out := slices.Clone(want)
	var total, spare float32
	for i := range want {
		total += want[i]
		spare += want[i] - least[i]
	}
	over := total - room
	if over <= 0 || spare <= 0 {
		return out
	}
	cut := min(1, over/spare)
	for i := range out {
		out[i] = want[i] - (want[i]-least[i])*cut
	}
	return out
}

// line lays its children out left to right, gap apart, each as wide as it
// is while they fit; short of room, each gives up its own down to its least
// (leastOf), so none is cut under its icon nor laid over the next. It has
// no motion of its own: its children move, and on every frame it puts each
// against the one before.
type line struct {
	kids []gunim.Node
	gap  float32
	// least is the least room the line may be given, as its last layout
	// found it.
	least float32
}

func newLine(gap float32, kids ...gunim.Node) *line { return &line{kids: kids, gap: gap} }

// Children implements [gunim.Composite].
func (l *line) Children() []gunim.Node { return l.kids }

// Layout implements [gunim.Node].
func (l *line) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	n := kids.Len()
	want, least := make([]float32, n), make([]float32, n)
	sizes := make([]geom.Size, n)
	gaps := l.gap * float32(max(0, n-1))
	l.least = gaps
	for i := range n {
		k := kids.At(i)
		sizes[i] = k.Layout(gunim.Constraints{Max: geom.Sz(c.Max.W, c.Max.H)})
		want[i] = sizes[i].W
		least[i] = leastOf(k.Node(), want[i], f.Theme)
		l.least += least[i]
	}
	fit := fitWidths(want, least, c.Max.W-gaps)
	var h float32
	for i := range n {
		if fit[i] < want[i]-0.01 {
			sizes[i] = kids.At(i).Layout(gunim.Constraints{Max: geom.Sz(fit[i], c.Max.H)})
		}
		h = max(h, sizes[i].H)
	}
	x := float32(0)
	for i := range n {
		kids.At(i).Place(geom.Pt(x, (h-sizes[i].H)/2))
		x += sizes[i].W
		if i < n-1 {
			x += l.gap
		}
	}
	return c.Constrain(geom.Sz(x, h))
}

// Paint implements [gunim.Node].
func (l *line) Paint(p *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	for k := range kids.All {
		k.Paint(p)
	}
}

// paddedLine is a line with room before it, lead, as the bar's Show, Edit
// and Remove have after Copy, inside the fold that takes them away.
type paddedLine struct {
	line *line
	// leadOf is the room before it in the theme, and lead as last laid out.
	leadOf func(th *theme.Live) float32
	lead   float32
}

// Children implements [gunim.Composite].
func (p *paddedLine) Children() []gunim.Node { return []gunim.Node{p.line} }

// Layout implements [gunim.Node].
func (p *paddedLine) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	p.lead = p.leadOf(f.Theme)
	k := kids.At(0)
	s := k.Layout(gunim.Constraints{Max: geom.Sz(max(0, c.Max.W-p.lead), c.Max.H)})
	k.Place(geom.Pt(p.lead, 0))
	return c.Constrain(geom.Sz(s.W+p.lead, s.H))
}

// Paint implements [gunim.Node].
func (p *paddedLine) Paint(pt *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	kids.At(0).Paint(pt)
}
