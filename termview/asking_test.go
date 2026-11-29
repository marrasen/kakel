package termview

import (
	"strings"
	"testing"

	"github.com/marrasen/gunim/geom"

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
