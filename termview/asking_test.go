package termview

import (
	"image/color"
	"strings"
	"testing"

	"github.com/marrasen/gunim/geom"

	"github.com/marrasen/kakel/grid"
	"github.com/marrasen/kakel/internal/sessiontest"
	"github.com/marrasen/kakel/screen"
)

// The chip that says what an agent asks for grows in at the right end of
// the cursor's row, glides with the row as the cursor moves, and shrinks
// away once the ask ends, on every frame of each, and never touches the
// program's screen.
func TestTheAskingChipComesGlidesAndGoes(t *testing.T) {
	tm := onStage(t, geom.Sz(900, 400), sessiontest.NewPrinted([]byte("$ ./reset.sh\r\nPassword: ")), screen.Hooks{})
	tm.await(t, "the prompt", func() bool { return strings.Contains(tm.sh.T.Text(), "Password:") })
	screenText := tm.sh.T.Text()
	chip := func() geom.Rect {
		box, _ := tm.stage.u.Bounds(tm.asking.chip)
		return box
	}
	// rowMiddle is the middle of the cursor's row.
	rowMiddle := func() float32 {
		c := tm.TextCaret()
		return c.Min.Y + c.Size().H/2
	}
	if w := chip().Size().W; w > 0 {
		t.Fatalf("asking for nothing, the chip is %v wide", w)
	}

	tm.SetAsking("the sudo password", tm.stage.u)
	if got := tm.Asking(); got != AskingWords("the sudo password") {
		t.Fatalf("the chip says %q", got)
	}
	last := float32(0)
	for i := range 40 {
		tm.frames(1)
		box := chip()
		if box.Size().W < last-0.01 {
			t.Fatalf("frame %d of coming: the chip shrank from %v to %v", i, last, box.Size().W)
		}
		if i == 1 && (box.Size().W <= 0 || box.Size().W >= 300) {
			t.Fatalf("frame %d of coming: the chip is %v wide, want part of the way", i, box.Size().W)
		}
		last = box.Size().W
		if box.Size().W > 0 {
			if d := box.Max.X - 900; d > 0 || d < -20 {
				t.Fatalf("frame %d: the chip ends %v from the pane's right edge", i, -d)
			}
			if mid := box.Min.Y + box.Size().H/2; mid-rowMiddle() > 1 || rowMiddle()-mid > 1 {
				t.Fatalf("frame %d: the chip's middle is at %v, the cursor's row's at %v", i, mid, rowMiddle())
			}
		}
	}
	if last <= 0 {
		t.Fatal("the chip never came")
	}

	// The cursor moves down three rows: the chip glides there.
	from := chip().Min.Y + chip().Size().H/2
	tm.sh.T.Say("one\r\ntwo")
	tm.Sync()
	tm.stage.u.Invalidate()
	to := rowMiddle()
	between := false
	for range 60 {
		tm.frames(1)
		y := chip().Min.Y + chip().Size().H/2
		if y > from+0.5 && y < to-0.5 {
			between = true
		}
	}
	if !between {
		t.Fatal("the chip jumped to the cursor's new row, and did not glide")
	}
	if mid := chip().Min.Y + chip().Size().H/2; mid-to > 1 || to-mid > 1 {
		t.Fatalf("the chip came to rest at %v, the cursor's row at %v", mid, to)
	}

	tm.SetAsking("", tm.stage.u)
	if tm.Asking() != "" {
		t.Fatalf("the ask is over, and the chip says %q", tm.Asking())
	}
	last = chip().Size().W
	for i := range 60 {
		tm.frames(1)
		w := chip().Size().W
		if w > last+0.01 {
			t.Fatalf("frame %d of going: the chip grew from %v to %v", i, last, w)
		}
		if i == 1 && (w <= 0 || w >= last) {
			t.Fatalf("frame %d of going: the chip is %v wide, want part of the way", i, w)
		}
		last = w
	}
	if last > 0.01 {
		t.Fatalf("the ask is over, and the chip is still %v wide", last)
	}
	if got := tm.sh.T.Text(); !strings.HasPrefix(got, strings.TrimRight(screenText, "\n ")) || strings.Contains(got, "sudo") {
		t.Fatalf("the program's screen changed under the chip:\n%s", got)
	}
}

// Asked for something else while the chip shows, it shrinks away saying
// the one and grows in again saying the other, on every frame, and never
// changes its words while it shows them.
func TestTheAskingChipSaysSomethingElseByGoingAndComing(t *testing.T) {
	tm := onStage(t, geom.Sz(900, 400), sessiontest.NewPrinted([]byte("Password: ")), screen.Hooks{})
	tm.await(t, "the prompt", func() bool { return strings.Contains(tm.sh.T.Text(), "Password:") })
	width := func() float32 {
		box, _ := tm.stage.u.Bounds(tm.asking.chip)
		return box.Size().W
	}
	tm.SetAsking("the sudo password", tm.stage.u)
	tm.frames(60)
	first := AskingWords("the sudo password")
	if w := width(); w <= 0 || tm.asking.chip.Text != first {
		t.Fatalf("the chip is %v wide, saying %q", w, tm.asking.chip.Text)
	}
	tm.SetAsking("the one-time code", tm.stage.u)
	next := AskingWords("the one-time code")
	if got := tm.Asking(); got != next {
		t.Fatalf("on its way to the next ask, the chip says it asks %q", got)
	}
	last, gone, back := width(), false, false
	for i := range 120 {
		tm.frames(1)
		w := width()
		switch {
		case !gone && w > last+0.01:
			t.Fatalf("frame %d: the chip grew from %v to %v before it had gone", i, last, w)
		case !gone && w > 0 && tm.asking.chip.Text != first:
			t.Fatalf("frame %d: the chip, %v wide, changed its words before it had gone", i, w)
		case !gone && w <= 0:
			gone = true
		case gone && w < last-0.01:
			t.Fatalf("frame %d: the chip shrank from %v to %v as it came back", i, last, w)
		case gone && w > 0:
			back = true
			if tm.asking.chip.Text != next {
				t.Fatalf("frame %d: the chip came back saying %q", i, tm.asking.chip.Text)
			}
		}
		last = w
	}
	if !gone || !back || last <= 0 {
		t.Fatalf("gone %v, back %v, %v wide at the end", gone, back, last)
	}
}

// Where the program has drawn under the right end of the cursor's row,
// the chip stands on the nearest row where it covers nothing, and glides
// on to another once text comes under it there.
func TestTheAskingChipStandsWhereItCoversNoText(t *testing.T) {
	tm := onStage(t, geom.Sz(900, 400), sessiontest.NewPrinted([]byte("$ ")), screen.Hooks{})
	tm.await(t, "the prompt", func() bool { return strings.Contains(tm.sh.T.Text(), "$") })
	cols, _ := tm.cells.GridSize()
	full := strings.Repeat("x", cols)
	chip := func() geom.Rect {
		box, _ := tm.stage.u.Bounds(tm.asking.chip)
		return box
	}
	// covered is the text under the chip, which may reach a quarter of
	// a row into the rows beside it, where no letters are drawn.
	covered := func() string {
		box := chip()
		at, cell := tm.Drawn()
		lines := strings.Split(tm.sh.T.Text(), "\n")
		var under strings.Builder
		for r, line := range lines {
			top := at.Y + float32(r)*cell.H
			if top+cell.H <= box.Min.Y+cell.H/4 || top >= box.Max.Y-cell.H/4 {
				continue
			}
			for c, ch := range []rune(line) {
				left := at.X + float32(c)*cell.W
				if left+cell.W > box.Min.X && left < box.Max.X && ch != ' ' {
					under.WriteRune(ch)
				}
			}
		}
		return under.String()
	}
	rowOf := func() int {
		at, cell := tm.Drawn()
		return int((chip().Min.Y + chip().Size().H/2 - at.Y) / cell.H)
	}
	draw := func(s string) {
		tm.sh.T.Say(s)
		tm.Sync()
		tm.stage.u.Invalidate()
	}

	// The cursor's row is full to its end: the chip stands on the row
	// below, from the first frame it shows.
	draw("\x1b[H\x1b[2J\x1b[2;1H" + full + "\x1b[1;1H")
	if tm.cursorAt.Y != 1 {
		t.Fatalf("the cursor is on row %d, want 1", tm.cursorAt.Y)
	}
	tm.SetAsking("the sudo password", tm.stage.u)
	for i := range 40 {
		tm.frames(1)
		if chip().Size().W <= 0 {
			continue
		}
		if got := covered(); got != "" {
			t.Fatalf("frame %d of coming: the chip covers %q", i, got)
		}
		if r := rowOf(); r != 2 {
			t.Fatalf("frame %d of coming: the chip stands on row %d, want 2", i, r)
		}
	}

	// Text comes on the row it stands on: it glides to another.
	from := chip().Min.Y
	draw("\x1b[3;1H" + full + "\x1b[1;1H")
	between := false
	for range 60 {
		tm.frames(1)
		if y := chip().Min.Y; y != from && y != tm.asking.y.Target() {
			between = true
		}
	}
	if !between {
		t.Fatal("the chip jumped from the text, and did not glide")
	}
	if got := covered(); got != "" {
		t.Fatalf("at rest, the chip covers %q", got)
	}
	if r := rowOf(); r == 1 || r == 2 {
		t.Fatalf("at rest, the chip stands on row %d, which is full", r)
	}
}

// What the chip stands clear of is what the program drew: the whole of
// a wide character, and a reversed blank, but not the user's selection.
func TestInkedToCountsWhatTheProgramDrew(t *testing.T) {
	fg, bg := color.RGBA{0xee, 0xee, 0xee, 0xff}, color.RGBA{0x11, 0x11, 0x11, 0xff}
	g := grid.New(10, 3, fg, bg)
	g.Set(0, 0, grid.Cell{Rune: 'a', FG: fg, BG: bg, Width: 1})
	g.Set(3, 0, grid.Cell{Rune: '漢', FG: fg, BG: bg, Width: 2})
	g.Set(4, 0, grid.Cell{FG: fg, BG: bg})
	g.Set(5, 1, grid.Cell{Rune: ' ', FG: fg, BG: bg, Width: 1, Attr: grid.AttrReverse})
	g.Set(1, 2, grid.Cell{Rune: 'b', FG: fg, BG: bg, Width: 1})
	g.SetSelection(grid.Selection{Anchor: grid.Point{X: 0, Y: 2}, Cursor: grid.Point{X: 9, Y: 2}, Active: true})
	for y, want := range []int{5, 6, 2} {
		if got := inkedTo(g, y, 10); got != want {
			t.Errorf("row %d is drawn in to %d, want %d", y, got, want)
		}
	}
}
