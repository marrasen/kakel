package view

import (
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
)

// marksIn counts gunim's row marks in the last frame w painted whose
// middles lie in r, in the window's own pixels: quads as wide as
// RowMarkWidth, no taller than RowMark, shown whole.
func marksIn(w *gunim.Window, r geom.Rect) int {
	width, tall := widget.RowMarkWidth.Default(), widget.RowMark.Default()
	n := 0
	for _, op := range w.Offscreen().Ops() {
		q, ok := op.(*paint.RRectOp)
		if !ok || q.Stroke.Width != 0 || q.Fill.Solid.A < 0xf0 {
			continue
		}
		if s := q.Rect.Size(); s.W < width-0.01 || s.W > width+0.01 || s.H <= 0 || s.H > tall+0.01 {
			continue
		}
		if r.Contains(q.Transform.Apply(q.Rect.Center())) {
			n++
		}
	}
	return n
}

// settled runs w a second on, for every glide and fade to land.
func settled(w *gunim.Window) {
	for range 60 {
		w.Frame(time.Second / 60)
	}
}

// kakel's own rows draw gunim's mark on the row chosen, and one only:
// the sidebar's row in front, the launcher's lit line, the shortcut
// list's chosen row, and the split chooser's pane picture lit.
func TestKakelsOwnChosenRowsDrawGunimsMark(t *testing.T) {
	t.Run("sidebar", func(t *testing.T) {
		win, _, publish := windowStage(t)
		publish(withServers(twoPanes("p2", nil)))
		lastWindow.Input(gi.KeyPress{Key: gi.KeyL, Mods: gi.ModControl | gi.ModShift})
		settled(lastWindow)
		rows := win.cards.cards[machines.Local].items
		if len(rows) < 2 {
			t.Fatalf("this computer's card has %d rows", len(rows))
		}
		for _, r := range rows {
			r.setActive(false, lastUI)
		}
		rows[1].setActive(true, lastUI)
		settled(lastWindow)
		for i, r := range rows {
			b, ok := lastUI.Bounds(r)
			if !ok {
				t.Fatalf("row %d was not drawn", i)
			}
			want := 0
			if i == 1 {
				want = 1
			}
			if got := marksIn(lastWindow, b); got != want {
				t.Fatalf("row %d drew %d marks, want %d", i, got, want)
			}
		}
	})
	t.Run("launcher", func(t *testing.T) {
		l, w := launcherStage(t)
		settled(w)
		top, h := l.glide.Place()
		lit := geom.Rc(0, top, LauncherSize.W, h)
		if got, all := marksIn(w, lit), marksIn(w, geom.Rect{Max: LauncherSize.Point()}); got != 1 || all != 1 {
			t.Fatalf("the lit line drew %d marks, and the launcher %d", got, all)
		}
	})
	t.Run("shortcuts", func(t *testing.T) {
		win, _, _ := shortcutsStage(t)
		p := win.shortcuts
		lastUI.Focus(p.search)
		lastWindow.Input(gi.KeyPress{Key: gi.KeyDown})
		lastWindow.Input(gi.KeyRelease{Key: gi.KeyDown})
		settled(lastWindow)
		b, ok := lastUI.Bounds(p.under)
		if !ok {
			t.Fatal("the shortcut list was not drawn")
		}
		top, h := p.under.glide.Place()
		chosen := geom.Rc(b.Min.X, b.Min.Y+top-p.list.Offset(), b.Size().W, h)
		if got, all := marksIn(lastWindow, chosen), marksIn(lastWindow, b); got != 1 || all != 1 {
			t.Fatalf("the chosen shortcut drew %d marks, and the list %d", got, all)
		}
	})
	t.Run("chooser", func(t *testing.T) {
		win, _, publish := windowStage(t)
		st := app.State{Panes: []app.Pane{{ID: "p1", Title: "left", Kind: app.KindFileManager}, {ID: "p2", Title: "right", Kind: app.KindFileManager},
			{ID: "c1", Title: "Split", Kind: app.KindChooser, SplitFrom: "p1"}},
			Layout: boxLayout(&app.Box{ID: "s1", A: &app.Box{Pane: "p1"}, B: &app.Box{Pane: "c1"}, Share: 0.5}), Focus: "c1"}
		publish(st)
		settled(lastWindow)
		c := win.choosers["c1"]
		if c == nil || len(c.thumbs) != 1 {
			t.Fatalf("the chooser offers %+v", c)
		}
		th := c.thumbs[0]
		b, ok := lastUI.Bounds(th)
		if !ok {
			t.Fatal("the pane picture was not drawn")
		}
		around := b.Inset(geom.Uniform(-8))
		if got := marksIn(lastWindow, around); got != 0 {
			t.Fatalf("the pane picture drew %d marks before it lit", got)
		}
		th.walked.Jump(1)
		settled(lastWindow)
		if got := marksIn(lastWindow, around); got != 1 {
			t.Fatalf("the pane picture lit drew %d marks", got)
		}
	})
}
