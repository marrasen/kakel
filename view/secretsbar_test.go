package view

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/access"
	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// barProblems are the bar's and the header's buttons drawn now outside the
// pane w wide, over one another, or narrower than their icons.
func barProblems(t *testing.T, p *secretsPane, w float32) []string {
	t.Helper()
	var out []string
	type box struct {
		name string
		r    geom.Rect
	}
	var boxes []box
	th := lastUI.Theme()
	type sized interface {
		gunim.Node
		Widths(*theme.Live) (float32, float32)
	}
	buttons := []sized{p.typ, p.cp, p.reveal, p.edit, p.remove, p.more, p.add, p.note, p.recent, p.lock, p.autoLock}
	for _, b := range buttons {
		r, ok := lastUI.Bounds(b)
		if !ok || r.Size().W < 1 || r.Size().H < 1 {
			continue
		}
		name := "More"
		if wb, ok := b.(*widget.Button); ok {
			name = wb.Label
		}
		// Show, Edit and Remove inside the fold that takes them away are
		// cut by it: what is in sight of them is what counts.
		if b == sized(p.reveal) || b == sized(p.edit) || b == sized(p.remove) {
			f, ok := lastUI.Bounds(p.rowActs)
			if !ok || f.Size().W < 1 {
				continue
			}
			r.Max.X = min(r.Max.X, f.Max.X)
			if r.Size().W < 1 {
				continue
			}
			if r.Max.X < f.Max.X || r.Min.X > f.Min.X {
				// Whole in the fold: it may be no narrower than its icon.
				if _, folded := b.Widths(th); r.Size().W < folded-0.5 && r.Max.X < f.Max.X {
					out = append(out, fmt.Sprintf("%s %.0f px, under its icon's %.0f", name, r.Size().W, folded))
				}
			}
		} else if _, folded := b.Widths(th); r.Size().W < folded-0.5 {
			out = append(out, fmt.Sprintf("%s %.0f px, under its icon's %.0f", name, r.Size().W, folded))
		}
		if r.Min.X < -0.5 || r.Max.X > w+0.5 {
			out = append(out, name+" outside the pane")
		}
		boxes = append(boxes, box{name, r})
	}
	for i := range boxes {
		for j := i + 1; j < len(boxes); j++ {
			a, b := boxes[i].r, boxes[j].r
			if a.Min.X+1 < b.Max.X && b.Min.X+1 < a.Max.X && a.Min.Y+1 < b.Max.Y && b.Min.Y+1 < a.Max.Y {
				out = append(out, boxes[i].name+" over "+boxes[j].name)
			}
		}
	}
	return out
}

// cutAtTheEdge counts the words of the list, titles and cells, drawn now
// where the list's edge cuts them, but for Name's, which fade where a long
// name is cut.
func cutAtTheEdge(t *testing.T, p *secretsPane) int {
	t.Helper()
	r, ok := lastUI.Bounds(p.table)
	if !ok {
		t.Fatal("the list is not drawn")
	}
	th := lastUI.Theme()
	name := r.Min.X + widget.RowInset.Get(th) + widget.TableCellPadding.Get(th)
	n := 0
	for _, op := range lastWindow.Offscreen().Ops() {
		o, ok := op.(*paint.TextOp)
		if !ok || len(o.Glyphs) == 0 || o.Color.A == 0 || o.Transform.F < r.Min.Y || o.Transform.F > r.Max.Y {
			continue
		}
		first, last := o.Transform.C+o.Glyphs[0].At.X, o.Transform.C+o.Glyphs[len(o.Glyphs)-1].At.X
		if first > name-1 && first < name+1 {
			continue
		}
		if first < r.Max.X && last+o.Size/2 > r.Max.X {
			n++
		}
	}
	return n
}

// barStage is a Secrets pane of a long name, at w.
func barStage(t *testing.T, w float32) *secretsPane {
	t.Helper()
	win, _, publish := windowStageOf(t, geom.Sz(w, 760))
	publish(ssSecrets(ssOn(), ssItems(true, nil, "A secret with a very long name indeed, longer than any column"))())
	settle()
	return win.secrets
}

// barWatch checks the pane on every frame, and keeps the first width each
// problem was seen at.
type barWatch struct {
	t   *testing.T
	p   *secretsPane
	bad map[string]string
}

func (b *barWatch) frame(w float32, how string) {
	b.t.Helper()
	frames(1)
	for _, s := range barProblems(b.t, b.p, w) {
		if _, ok := b.bad[s]; !ok {
			b.bad[s] = fmt.Sprintf("%s, at %v px", how, w)
		}
	}
	if n := cutAtTheEdge(b.t, b.p); n > 0 {
		k := fmt.Sprintf("%d words of the list run past its edge", n)
		if _, ok := b.bad[k]; !ok {
			b.bad[k] = fmt.Sprintf("%s, at %v px", how, w)
		}
	}
	if cut := cutTexts(b.t, b.p); len(cut) > 0 {
		k := fmt.Sprintf("%d words of the list cut short", len(cut))
		if _, ok := b.bad[k]; !ok {
			b.bad[k] = fmt.Sprintf("%s, at %v px", how, w)
		}
	}
}

func (b *barWatch) report() {
	b.t.Helper()
	for s, at := range b.bad {
		b.t.Errorf("%s: %s", at, s)
	}
}

// Dragged from 1100 px to 380 and back, at 1, 2, 6 and 20 px a frame: on
// no frame does a button of the bars leave the pane, lie on another, or
// grow narrower than its icon, and no word of the list is cut short.
func TestTheBarsFitOnEveryFrameAsThePaneIsDragged(t *testing.T) {
	for _, step := range []float32{1, 2, 6, 20} {
		t.Run(fmt.Sprintf("%v px a frame", step), func(t *testing.T) {
			b := &barWatch{t: t, p: barStage(t, 1100), bad: map[string]string{}}
			how := fmt.Sprintf("narrowing %v px a frame", step)
			for w := float32(1100); w >= 380; w -= step {
				lastWindow.Offscreen().Resize(geom.Sz(w, 760))
				b.frame(w, how)
			}
			for range 60 {
				b.frame(380, "at rest")
			}
			how = fmt.Sprintf("widening %v px a frame", step)
			for w := float32(380); w <= 1100; w += step {
				lastWindow.Offscreen().Resize(geom.Sz(w, 760))
				b.frame(w, how)
			}
			for range 60 {
				b.frame(1100, "at rest")
			}
			b.report()
		})
	}
}

// Jumped between widths about each step, as a split or a window's edge
// makes, both ways: on no frame does a button of the bars leave the pane,
// lie on another or grow narrower than its icon, and no word of the list
// is cut short, Where at the pane's edge included.
func TestTheBarsFitOnEveryFrameAsThePaneJumps(t *testing.T) {
	widths := []float32{1100, 900, 760, 740, 732, 600, 560, 497, 470, 420, 380}
	for _, from := range widths {
		t.Run(fmt.Sprintf("from %v px", from), func(t *testing.T) {
			b := &barWatch{t: t, p: barStage(t, from), bad: map[string]string{}}
			for _, to := range widths {
				if to == from {
					continue
				}
				for _, w := range []float32{to, from} {
					lastWindow.Offscreen().Resize(geom.Sz(w, 760))
					how := fmt.Sprintf("jumped from %v to %v px", from, to)
					if w == from {
						how = fmt.Sprintf("jumped back from %v to %v px", to, from)
					}
					for range 60 {
						b.frame(w, how)
					}
				}
			}
			b.report()
		})
	}
}

// Back and forth in the middle, from 732 to 420 and back after a few
// frames, again and again: nothing is cut, nothing lies on another, and the
// columns end shown.
func TestTheBarsFitGoingBackAndForthBeforeTheyRest(t *testing.T) {
	p := barStage(t, 732)
	b := &barWatch{t: t, p: p, bad: map[string]string{}}
	for round := range 6 {
		for _, w := range []float32{420, 732} {
			lastWindow.Offscreen().Resize(geom.Sz(w, 760))
			for range 3 + round {
				b.frame(w, fmt.Sprintf("round %d", round))
			}
		}
	}
	b.report()
	settle()
	if !p.table.ColumnShown(1) || !p.table.ColumnShown(2) || !p.rowActs.Open() || p.stage != secretsFolded {
		t.Errorf("at 732 after it all: stage %d, columns %v %v, three in the bar %v", p.stage, p.table.ColumnShown(1), p.table.ColumnShown(2), p.rowActs.Open())
	}
}

// Type keeps its width as the pane narrows, at any speed: it never drops,
// to come back after.
func TestTypeKeepsItsWidthAsThePaneNarrows(t *testing.T) {
	for _, step := range []float32{1, 2, 6, 20, 700} {
		p := barStage(t, 1100)
		r0, _ := lastUI.Bounds(p.typ)
		full := r0.Size().W
		least, at := full, float32(0)
		for w := float32(1100); w >= 380; w = max(380, w-step) {
			lastWindow.Offscreen().Resize(geom.Sz(w, 760))
			frames(1)
			r, _ := lastUI.Bounds(p.typ)
			if r.Size().W < least {
				least, at = r.Size().W, w
			}
			if w == 380 {
				break
			}
		}
		for range 60 {
			frames(1)
			r, _ := lastUI.Bounds(p.typ)
			least = min(least, r.Size().W)
		}
		r1, _ := lastUI.Bounds(p.typ)
		if least < r1.Size().W-2 {
			t.Errorf("%v px a frame: Type drops to %v px at %v px and comes back to %v", step, least, at, r1.Size().W)
		}
	}
}

// The keyboard on Edit as it folds into More goes to something in sight,
// and Tab from there too; a screen reader no longer finds Edit in the bar.
func TestTheKeyboardOnEditGoesOnAsEditFoldsIntoMore(t *testing.T) {
	p := barStage(t, 732)
	if !lastUI.Focus(p.edit) {
		t.Fatal("Edit takes no focus")
	}
	settle()
	lastWindow.Offscreen().Resize(geom.Sz(420, 760))
	settle()
	settle()
	f := lastUI.Focused()
	r, ok := lastUI.Bounds(f)
	if f == nil {
		t.Fatal("the keyboard is nowhere")
	}
	if f == gunim.Node(p.edit) || !ok || r.Size().W < 1 {
		t.Errorf("the keyboard stays on a button folded away: %T at %v", f, r)
	}
	lastWindow.Input(gi.KeyPress{Key: gi.KeyTab})
	frames(2)
	f = lastUI.Focused()
	r, ok = lastUI.Bounds(f)
	if f == nil || !ok || r.Size().W < 1 {
		t.Errorf("after Tab, the keyboard is on %T at %v", f, r)
	}
	if seen(inSight(t), access.RoleButton, "Edit") {
		t.Error("a screen reader still finds Edit in the bar")
	}
}

// Pictures of the bar as it folds: dragged slowly about each step, jumped
// from 732 to 420 and back, and at rest about each step. Set KAKEL_SHOTS to
// a folder to take them.
func TestPicturesOfTheBarAsItFolds(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("no KAKEL_SHOTS")
	}
	p := barStage(t, 1100)
	for w := float32(1100); w >= 380; w -= 2 {
		lastWindow.Offscreen().Resize(geom.Sz(w, 760))
		frames(1)
		if (w <= 752 && w >= 728) || (w <= 500 && w >= 470) || w == 380 || w == 420 || w == 560 {
			ssWrite(t, filepath.Join(dir, fmt.Sprintf("drag-%04d.png", int(w))), geom.Sz(w, 760))
			t.Logf("%v: %v; stage %d", w, barProblems(t, p, w), p.stage)
		}
	}
	lastWindow.Offscreen().Resize(geom.Sz(732, 760))
	settle()
	for _, w := range []float32{420, 732} {
		lastWindow.Offscreen().Resize(geom.Sz(w, 760))
		for i := range 16 {
			frames(1)
			if i%2 == 0 {
				ssWrite(t, filepath.Join(dir, fmt.Sprintf("jump-%d-%02d.png", int(w), i)), geom.Sz(w, 760))
			}
		}
	}
	for _, w := range []float32{1100, 760, 740, 732, 600, 560, 497, 470, 420, 380} {
		lastWindow.Offscreen().Resize(geom.Sz(w, 760))
		settle()
		settle()
		ssWrite(t, filepath.Join(dir, fmt.Sprintf("rest-%04d.png", int(w))), geom.Sz(w, 760))
	}
}
