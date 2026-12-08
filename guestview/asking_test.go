package guestview

import (
	"strconv"
	"testing"

	"github.com/marrasen/gunim/geom"
)

// A guest's page shows what the host's agent asks to have typed into a
// terminal over the pane, growing in as the state says so and shrinking
// away once it says no more, as the host's own window does.
func TestTheHostsAskShowsOverThePane(t *testing.T) {
	s := newStage(t, geom.Sz(1000, 420), inWindow("ask"))
	s.settle()
	tm := s.page.win.panes["ask"].term
	width := func() float32 {
		box, _ := s.u.Bounds(tm.Term.Children()[1])
		return box.Size().W
	}
	if w := width(); w > 0 {
		t.Fatalf("with nothing asked, the chip is %v wide", w)
	}
	s.show(func(st *State) { st.Panes[0].Asking = "NPM-lösenordet (2 av 2, proxy-host)" })
	if got := tm.Asking(); got == "" {
		t.Fatal("the state says the host asks, and the pane shows nothing")
	}
	// gunim sets a box at rest on whole pixels, so the last frame may
	// round the width down by less than one.
	last := float32(0)
	for i := range 30 {
		s.frames(1)
		if w := width(); w < last-0.5 {
			t.Fatalf("frame %d of coming: the chip shrank from %v to %v", i, last, w)
		} else {
			last = w
		}
		if i < 6 && i%2 == 0 {
			s.shot("guest-asking-in-" + strconv.Itoa(i))
		}
	}
	if last <= 0 {
		t.Fatal("the chip never came")
	}
	s.shot("guest-asking")
	s.show(func(st *State) { st.Panes[0].Asking = "" })
	for i := range 60 {
		s.frames(1)
		if w := width(); w > last+0.5 {
			t.Fatalf("frame %d of going: the chip grew from %v to %v", i, last, w)
		} else {
			last = w
		}
	}
	if last > 0.01 {
		t.Fatalf("the ask is over, and the chip is %v wide", last)
	}
	s.shot("guest-asked")
}
