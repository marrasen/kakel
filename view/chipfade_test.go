package view

import (
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/paint"
)

// textRuns is how many runs of text the window painted last.
func textRuns() int {
	n := 0
	for _, op := range lastWindow.Offscreen().Ops() {
		if _, ok := op.(*paint.TextOp); ok {
			n++
		}
	}
	return n
}

// A chip whose words change, as a share is renamed, stays where it is
// and cross-fades its words: it never leaves the bar to come back.
func TestAChipsNewWordsCrossFade(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(900, 400))
	st := splitTabs()
	st.Layout = tabsLayout("p1", "p1", "p2")
	publish(st)
	settle()
	win.chips.show([]chip{{text: "Share 1", key: "shares"}})
	settle()
	if len(win.chips.order) != 1 {
		t.Fatalf("the bar holds %d chips", len(win.chips.order))
	}
	s, rest := win.chips.order[0], textRuns()
	win.chips.show([]chip{{text: `Window "log"`, key: "shares"}})
	both := 0
	for i := range 60 {
		lastWindow.Frame(time.Second / 60)
		if len(win.chips.order) != 1 || win.chips.order[0] != s || s.gone {
			t.Fatalf("frame %d: the chip left the bar for one with its new words", i)
		}
		if v := s.on.Value(); v < 0.99 {
			t.Fatalf("frame %d: the chip shrank to %v", i, v)
		}
		if textRuns() == rest+1 {
			both++
		}
	}
	if both < 2 {
		t.Errorf("the old and new words were painted together on %d frames, want a cross-fade", both)
	}
	if got := textRuns(); got != rest {
		t.Errorf("after the fade the window paints %d texts, %d before", got, rest)
	}
	if s.label.Text != `Window "log"` {
		t.Errorf("the chip says %q", s.label.Text)
	}

	// A new chip in a slot used before shows its own words at once.
	win.chips.show(nil)
	settle()
	win.chips.show([]chip{{text: "Agent", key: "agents"}})
	lastWindow.Frame(time.Second / 60)
	lastWindow.Frame(time.Second / 60)
	if got := textRuns(); got != rest {
		t.Errorf("a new chip in an old slot paints %d texts, want %d: its words faded from the last chip's", got, rest)
	}
}
