package phoneview

import (
	"iter"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/termview"
)

// pageView is the view's half of the page: one screen at a time, each
// coming in as the one before goes. The list, with the terminal open
// pushed over it, the PIN's screen, and the page that says the browser
// isn't paired.
type pageView struct {
	cfg    Config
	shells *screen.Shells
	st     State
	output termview.Output
	// pages shows one of main, pin and unpaired. main stacks the
	// terminal over the list.
	pages    *widget.Pages
	main     *widget.Stack
	list     *listScreen
	pin      *pinScreen
	unpaired *messageScreen
	term     *termScreen
	shown    gunim.Node
	drawn    bool
}

func newPageView(shells *screen.Shells, cfg Config, st State) *pageView {
	v := &pageView{cfg: cfg, shells: shells}
	v.list = newListScreen()
	v.pin = newPINScreen()
	v.unpaired = newMessageScreen()
	v.main = widget.NewStack(v.list)
	v.main.OnPop = widget.Sends(Back{})
	v.pages = widget.NewPages(v.main)
	v.shown = v.main
	return v
}

// update shows st.
func (v *pageView) update(st State, u *gunim.UI) {
	v.st = st
	// A screen not on the page now takes what changed as it stands, with
	// no UI, and comes in with it.
	in := func(n gunim.Node) *gunim.UI {
		if u.Holds(n) {
			return u
		}
		return nil
	}
	v.list.update(st, in(v.list))
	v.pin.update(st, in(v.pin))
	v.unpaired.update(st.Unpaired, st.UnpairedSays, in(v.unpaired))
	switch mu := in(v.main); {
	case st.Term != nil && v.term == nil:
		v.term = newTermScreen(v)
		v.term.update(st, nil)
		v.main.Push(v.term, mu)
		v.term.takeKeys(mu)
	case st.Term == nil && v.term != nil:
		v.term.leave(in(v.term))
		v.term = nil
		if v.main.Len() > 1 {
			v.main.Pop(mu)
		}
	case v.term != nil:
		v.term.update(st, in(v.term))
	}
	var want gunim.Node = v.main
	switch st.Screen {
	case ScreenPIN:
		want = v.pin
	case ScreenUnpaired:
		want = v.unpaired
	}
	if want != v.shown {
		// The PIN's screen comes up from below, and goes down again;
		// the others fade where they stand.
		from := geom.Point{}
		if want == v.pin {
			from = geom.Pt(0, 1)
		}
		was := v.shown
		v.shown = want
		v.pages.Show(want, from, u)
		if want == v.pin {
			v.pin.shown(u)
		}
		if was == v.pin && want == v.main && v.term != nil {
			// The PIN's screen had the keyboard: the terminal it went
			// down over takes it back, to be typed in on.
			v.term.focus = true
			v.term.takeKeys(u)
		}
	}
	u.Invalidate()
}

// terms are the terminals shown, for their screens to be copied.
func (v *pageView) terms() iter.Seq[*termview.Term] {
	return func(yield func(*termview.Term) bool) {
		if v.term != nil && v.term.t != nil {
			yield(v.term.t.Term)
		}
	}
}

// Children implements [gunim.Composite].
func (v *pageView) Children() []gunim.Node { return []gunim.Node{v.pages} }

// Layout implements [gunim.Node]: clear of what the system draws over the
// page, and of a phone's keyboard.
func (v *pageView) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	v.output.Copy(v.terms())
	in := f.Safe
	in.Bottom = max(in.Bottom, f.Keyboard)
	box := geom.Rect{Max: c.Max.Point()}.Inset(in)
	k := kids.At(0)
	k.Layout(gunim.Tight(box.Size()))
	k.Place(box.Min)
	if !v.drawn && v.cfg.Drawn != nil {
		v.drawn = true
		v.cfg.Drawn()
	}
	return c.Max
}

// Paint implements [gunim.Node]: the page's ground, to the screen's edges.
func (v *pageView) Paint(p *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	p.RRect(geom.Rect{Max: box.Point()}, 0, paint.Solid(widget.Background.Get(f.Theme)))
	kids.At(0).Paint(p)
}

// holder is a node that is its body, for the screens and cards.
type holder struct{ body gunim.Node }

// Children implements [gunim.Composite].
func (h *holder) Children() []gunim.Node { return []gunim.Node{h.body} }

// Layout implements [gunim.Node].
func (h *holder) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	k := kids.At(0)
	s := k.Layout(c)
	k.Place(geom.Point{})
	return s
}

// Paint implements [gunim.Node].
func (h *holder) Paint(p *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	kids.At(0).Paint(p)
}

// filling is a screen: its body fills the room it is given, on the page's
// ground, so a screen sliding over another hides it.
type filling struct{ holder }

// Layout implements [gunim.Node].
func (s *filling) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	k := kids.At(0)
	k.Layout(gunim.Tight(c.Max))
	k.Place(geom.Point{})
	return c.Max
}

// Paint implements [gunim.Node].
func (s *filling) Paint(p *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	p.RRect(geom.Rect{Max: box.Point()}, 0, paint.Solid(widget.Background.Get(f.Theme)))
	kids.At(0).Paint(p)
}

// The page's measures.
var (
	// sayGap is the room between a title and its words, and cardGap
	// between a card's parts.
	sayGap  = theme.Length("kakel.phone.say.gap", 12)
	cardGap = theme.Length("kakel.phone.card.gap", 6)
)

// screenOf is a screen: its bar at the top, and under it body, which
// takes the rest of the room.
func screenOf(bar *widget.TopBar, body gunim.Node) gunim.Node {
	col := widget.Column(bar, body)
	col.Cross = widget.CrossStretch
	col.Grow(body, 1)
	return col
}

// fading is a label whose words fade from the ones before.
func fading(s string) *widget.Label {
	l := widget.NewLabel(s)
	l.Fades = true
	return l
}

// setText fades l to s.
func setText(l *widget.Label, s string, u *gunim.UI) {
	if l.Text != s {
		l.Text = s
		u.Invalidate()
	}
}

// messageScreen says one thing, filling the page: a title and words.
type messageScreen struct {
	filling
	title, text *widget.Label
}

func newMessageScreen() *messageScreen {
	m := &messageScreen{title: fading(""), text: fading("")}
	m.title.Size, m.title.Face = widget.HeadingSize, widget.BoldFont
	m.text.Color = look.Faint
	col := widget.Column(m.title, m.text)
	col.Gap, col.Cross = sayGap, widget.CrossStretch
	m.body = screenOf(widget.NewTopBar(pageTitle), widget.NewScroll(widget.NewPad(col)))
	return m
}

func (m *messageScreen) update(title, text string, u *gunim.UI) {
	if title == "" {
		// Going, or not shown: it keeps its words as it fades.
		return
	}
	setText(m.title, title, u)
	setText(m.text, text, u)
}
