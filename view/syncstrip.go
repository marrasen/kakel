package view

import (
	"image/color"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/look"
)

// The foot of the Machines pane, while this kakel is in a network, says
// how its copy of the network stands against the relay's: "Synced", "2
// changes waiting: the relay can't be reached". The words fade from one
// state's to the next, a dot before them fades to the state's colour,
// and the strip slides up from the pane's foot as the kakel joins a
// network and back down as it leaves one.

// syncStripHeight is how tall the foot strip stands once in.
var syncStripHeight = theme.Length("kakel.machines.sync.height", 30)

// syncInks are the dot's colour for each tone the app gives.
var syncInks = map[string]*theme.Token[color.NRGBA]{
	"synced":  &widget.ToastSuccessInk,
	"busy":    &widget.ToastInfoInk,
	"waiting": &widget.ToastWarningInk,
	"away":    &look.Faint,
	"problem": &widget.ToastErrorInk,
}

// syncStrip is the Machines pane's foot strip.
type syncStrip struct {
	anim.Group
	words *widget.Label
	// in is how far the strip has slid in, 0 to 1.
	in *anim.Float
	// tone is the tone shown; inked is how far the dot has faded from
	// inkFrom to the tone's colour, and drawn the colour last drawn.
	tone           string
	inked          *anim.Float
	inkFrom, drawn color.NRGBA
	set1           bool
}

func newSyncStrip() *syncStrip {
	s := &syncStrip{words: widget.NewLabel(""), in: anim.NewFloat(0), inked: anim.NewFloat(1)}
	s.words.Fades = true
	s.words.Color = look.Faint
	s.words.NoWrap = true
	s.Add(s.in, s.inked)
	return s
}

// set shows the sync state in words and its tone, "" words for no
// network: the strip slides out, keeping its last words as it goes.
func (s *syncStrip) set(words, tone string, u *gunim.UI) {
	shows := words != ""
	if !s.set1 || u == nil {
		s.set1 = true
		s.in.Jump(anim.OnOff(shows))
		if shows {
			s.words.Text, s.tone = words, tone
		}
		s.inked.Jump(1)
		return
	}
	if to := anim.OnOff(shows); s.in.Target() != to {
		s.in.Animate(to, widget.Settle.Get(u.Theme()))
		u.Invalidate()
	}
	if !shows || (words == s.words.Text && tone == s.tone) {
		return
	}
	s.words.Text = words
	if tone != s.tone {
		if s.in.Value() <= 0.01 {
			// Sliding in from nothing: the colour is there already.
			s.inked.Jump(1)
		} else {
			s.inkFrom = s.drawn
			s.inked.Jump(0)
			s.inked.Animate(1, widget.Quick.Get(u.Theme()))
		}
		s.tone = tone
	}
	u.Invalidate()
}

// height is how much of the pane's foot the strip takes now.
func (s *syncStrip) height(th *theme.Live) float32 {
	return syncStripHeight.Get(th) * min(max(s.in.Value(), 0), 1)
}

// Children implements [gunim.Composite].
func (s *syncStrip) Children() []gunim.Node { return []gunim.Node{s.words} }

// Layout implements [gunim.Node]: the dot, then the words, centred down
// the strip's full height.
func (s *syncStrip) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	h := syncStripHeight.Get(f.Theme)
	const left, dot, gap = 16, 8, 8
	x := float32(left + dot + gap)
	ws := kids.At(0).Layout(gunim.Constraints{Max: geom.Sz(max(0, c.Max.W-x-left), h)})
	kids.At(0).Place(geom.Pt(x, (h-ws.H)/2))
	return geom.Sz(c.Max.W, h)
}

// Paint implements [gunim.Node]: a line along the top, the dot in the
// tone's colour, faded from the one before, and the words.
func (s *syncStrip) Paint(p *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	th := f.Theme
	defer p.Layer(paint.LayerOpts{Bounds: geom.Rect{Max: box.Point()}, Opacity: min(max(s.in.Value(), 0), 1)})()
	p.RRect(geom.Rect{Max: box.Point()}, 0, paint.Solid(look.TermBackground.Get(th)))
	p.RRect(geom.Rc(0, 0, box.W, 1), 0, paint.Solid(widget.DialogBorder.Get(th)))
	to := look.Faint.Get(th)
	if tok := syncInks[s.tone]; tok != nil {
		to = tok.Get(th)
	}
	s.drawn = mixColour(s.inkFrom, to, s.inked.Value())
	p.RRect(geom.Rc(16, box.H/2-4, 8, 8), 4, paint.Solid(s.drawn))
	for k := range kids.All {
		k.Paint(p)
	}
}
