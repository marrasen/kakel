package termview

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/internal/sessiontest"
	"github.com/marrasen/kakel/screen"
)

// sizedHere puts a terminal this view sizes in a 900 by 600 window, with
// a screen as tall as the window and the cursor on its last row, under
// a page of output. It reports how many rows fit.
func sizedHere(t *testing.T) (*testTerm, int) {
	t.Helper()
	var out strings.Builder
	for i := range 80 {
		fmt.Fprintf(&out, "line %d\r\n", i)
	}
	out.WriteString("$ ")
	tm := onStage(t, geom.Sz(900, 600), sessiontest.NewPrinted([]byte(out.String())), screen.Hooks{})
	tm.SetSizedHere(true, tm.stage.u)
	fits := int(600 / tm.cells.CellSize().H)
	tm.become(80, fits)
	tm.await(t, "the program's output never arrived", func() bool { return strings.Contains(tm.sh.T.AllText(), "line 79") })
	tm.frames(60)
	if cur := tm.cursorAt; cur.Y != fits-1 {
		t.Fatalf("the cursor is on row %d of %d", cur.Y, fits)
	}
	return tm, fits
}

// room gives the terminal the window's width and h of its height, as a
// phone's keyboard leaves it.
func (tm *testTerm) room(h float32) {
	tm.stage.room = geom.Sz(900, h)
	tm.stage.u.Invalidate()
}

// caret is how far down the cursor's row is drawn.
func (tm *testTerm) caret() float32 { return tm.TextCaret().Min.Y }

// moves draws frames until the screen stands still, failing where it is
// drawn scaled, or the cursor's row goes back the way it came, and
// reports how many frames it moved in. With KAKEL_SHOTS set the first
// frames are written there, named after what, to see it move.
func (tm *testTerm) moves(t *testing.T, what string) int {
	t.Helper()
	dir := os.Getenv("KAKEL_SHOTS")
	moved, last, way := 0, tm.caret(), float32(0)
	for i := range 120 {
		if dir != "" && i < 30 {
			gunimtest.WritePNG(t, filepath.Join(dir, what+"-"+strconv.Itoa(i)+".png"), gunimtest.Pixels(t, tm.win))
		}
		tm.frames(1)
		if tm.scale != 1 {
			t.Fatalf("%s: frame %d is drawn scaled by %v", what, i, tm.scale)
		}
		y := tm.caret()
		if d := y - last; d != 0 {
			if d*way < 0 {
				t.Fatalf("%s: frame %d turned back, from %v to %v", what, i, last, y)
			}
			way, moved = d, moved+1
		}
		last = y
	}
	return moved
}

// A screen this view sizes is never drawn shrunk. While its new size is
// on its way it stands at its own size, with the cursor's row in view;
// when the new size comes it stands where it stood; and when the pane
// grows again and the program brings back lines from its history, they
// glide down to their place.
func TestAScreenSizedHereKeepsItsSizeAndPlace(t *testing.T) {
	tm, fits := sizedHere(t)
	h := tm.cells.CellSize().H

	// The keyboard opens: the screen glides up, a row at a time, to keep
	// the cursor's row in view.
	short := fits - 11
	tm.room((float32(short) + 0.5) * h)
	tm.frames(1)
	if moved := tm.moves(t, "open"); moved < 3 {
		t.Fatalf("the screen moved up in %d frames", moved)
	}
	top := fits - short
	if tm.offset != geom.Pt(0, -float32(top)*h) || tm.top != top || !tm.cut {
		t.Fatalf("over a pane %d rows tall the screen stands at %v, from row %d, want row %d", short, tm.offset, tm.top, top)
	}
	at := tm.caret()
	if at < 0 || at+h > float32(short)*h+0.5 {
		t.Fatalf("the cursor's row is drawn at %v, outside a pane %v tall", at, float32(short)*h)
	}
	// A click on the cursor's row lands there.
	if got := tm.cellAt(tm.TextCaret().Center()); got != tm.cursorAt {
		t.Fatalf("a click on the cursor at %v lands on %v", tm.cursorAt, got)
	}

	// The new size comes, and the screen stands where it stood.
	tm.become(80, short)
	tm.frames(1)
	if y := tm.caret(); y != at {
		t.Fatalf("as the new size came, the cursor's row went from %v to %v", at, y)
	}
	if moved := tm.moves(t, "came"); moved != 0 || tm.offset != (geom.Point{}) {
		t.Fatalf("at its new size the screen moved in %d frames, to %v", moved, tm.offset)
	}

	// The keyboard closes: the screen stays at the top, and the rows the
	// program brings back from its history glide down.
	tm.room(0)
	tm.stage.room = geom.Size{}
	tm.frames(1)
	if y := tm.caret(); y != at {
		t.Fatalf("as the pane grew, the cursor's row went from %v to %v", at, y)
	}
	tm.become(80, fits)
	tm.frames(1)
	if y := tm.caret(); y != at {
		t.Fatalf("as the taller size came, the cursor's row went from %v to %v", at, y)
	}
	if moved := tm.moves(t, "close"); moved < 3 {
		t.Fatalf("the lines brought back glided down in %d frames", moved)
	}
	if y, want := tm.caret(), float32(fits-1)*h; y != want || tm.offset != (geom.Point{}) {
		t.Fatalf("at rest the cursor's row is at %v, want %v", y, want)
	}
}

// Where the program keeps other rows than the view had in view, the
// lines glide from where they stood to their place.
func TestAScreenSizedHereGlidesWhereTheProgramKeptOtherRows(t *testing.T) {
	tm, fits := sizedHere(t)
	h := tm.cells.CellSize().H
	short := fits - 11
	tm.room((float32(short) + 0.5) * h)
	tm.frames(1)
	tm.moves(t, "other-open")
	at := tm.caret()
	// A size three rows shorter than the pane has room for.
	tm.become(80, short-3)
	tm.frames(1)
	if y := tm.caret(); y != at {
		t.Fatalf("as the new size came, the cursor's row went from %v to %v", at, y)
	}
	if moved := tm.moves(t, "other-came"); moved < 3 {
		t.Fatalf("the lines glided up in %d frames", moved)
	}
	if y, want := tm.caret(), float32(short-4)*h; y != want {
		t.Fatalf("at rest the cursor's row is at %v, want %v", y, want)
	}
}

// A screen somebody else sizes larger than the pane is drawn shrunk to
// fit, as ever, once this view no longer sizes it.
func TestAScreenNotSizedHereIsShrunkToFit(t *testing.T) {
	tm, fits := sizedHere(t)
	tm.room(300)
	tm.frames(60)
	if tm.scale != 1 {
		t.Fatalf("sized here, the screen is drawn scaled by %v", tm.scale)
	}
	tm.SetSizedHere(false, tm.stage.u)
	tm.frames(60)
	cell := tm.cells.CellSize()
	if tm.scale >= 1 || tm.scale <= 0 || float32(fits)*cell.H*tm.scale > 300.5 {
		t.Fatalf("not sized here, a screen %d rows tall over a pane 300 tall is drawn scaled by %v", fits, tm.scale)
	}
}

// A pane shorter than the least a program is given never has a size of
// its own come, so a screen sized here is shrunk to fit it as any other.
func TestAScreenSizedHereInATinyPaneIsShrunkToFit(t *testing.T) {
	tm, _ := sizedHere(t)
	cell := tm.cells.CellSize()
	tm.room(cell.H * (LeastRows - 0.5))
	tm.frames(60)
	if tm.scale >= 1 || tm.scale <= 0 {
		t.Fatalf("in a pane with room for under %d rows the screen is drawn scaled by %v", LeastRows, tm.scale)
	}
	if tm.cut {
		t.Fatal("in a pane with room for too few rows the screen is cut")
	}
}
