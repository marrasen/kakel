package guestview

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/guestconn"
)

// fitsOf are the sizes the host was asked for pane id, over every time it
// was open.
func (s *fakeSession) fitsOf(id string) [][2]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out [][2]int
	for _, p := range s.panes {
		if p.id == id {
			p.mu.Lock()
			out = append(out, p.fits...)
			p.mu.Unlock()
		}
	}
	return out
}

// lastFit is the size the host was last asked for pane id.
func (s *fakeSession) lastFit(id string) ([2]int, bool) {
	all := s.fitsOf(id)
	if len(all) == 0 {
		return [2]int{}, false
	}
	return all[len(all)-1], true
}

// The page tells the host what fits a pane only where the share has the
// guest set the size, and only of the panes on the screen: one that goes
// off it has the host's size again.
func TestThePageSaysWhatFitsOnlyWhereItSetsTheSize(t *testing.T) {
	quick(t)
	s := newFake(in("p1", "p2"))
	c := newCourse(t, true, nil, s)
	c.on(PageWindow)
	c.do(Shown{[]string{"p1", "p2"}})
	c.until("both open", func() bool { return len(s.opened()) == 2 })
	c.do(Fits{Pane: "p1", Cols: 100, Rows: 30})
	c.do(Fits{Pane: "p2", Cols: 50, Rows: 20})
	time.Sleep(20 * time.Millisecond)
	if a, b := s.fitsOf("p1"), s.fitsOf("p2"); len(a)+len(b) > 0 {
		t.Fatalf("while the host sets the size, the page asked for %v and %v", a, b)
	}

	v := in("p1", "p2")
	v.State.GuestSizes = true
	s.say(v)
	c.until("both asked for", func() bool {
		a, _ := s.lastFit("p1")
		b, _ := s.lastFit("p2")
		return a == [2]int{100, 30} && b == [2]int{50, 20}
	})
	c.do(Shown{[]string{"p1"}})
	c.until("p2 has the host's size", func() bool { b, _ := s.lastFit("p2"); return b == [2]int{} })
	c.do(Fits{Pane: "p2", Cols: 60, Rows: 20})
	c.do(Fits{Pane: "p1", Cols: 90, Rows: 25})
	c.until("p1 asked for again", func() bool { a, _ := s.lastFit("p1"); return a == [2]int{90, 25} })
	if b, _ := s.lastFit("p2"); b != [2]int{} {
		t.Errorf("a pane off the screen was asked for at %v", b)
	}

	// Back to the host's sizes, nothing more is asked.
	s.say(in("p1", "p2"))
	c.until("the host sets the size", func() bool { return !c.state().GuestSizes })
	n := len(s.fitsOf("p1"))
	c.do(Fits{Pane: "p1", Cols: 80, Rows: 20})
	time.Sleep(20 * time.Millisecond)
	if got := s.fitsOf("p1"); len(got) != n {
		t.Errorf("with the host setting the size the page asked for %v", got[n:])
	}
}

// However often the page's size changes, a pane is asked for no more often
// than paces.fits, and at the latest.
func TestThePageAsksForSizesAtAPace(t *testing.T) {
	quick(t)
	paces.fits = 50 * time.Millisecond
	v := in("p1")
	v.State.GuestSizes = true
	s := newFake(v)
	c := newCourse(t, true, nil, s)
	c.on(PageWindow)
	c.do(Shown{[]string{"p1"}})
	c.until("open", func() bool { return len(s.opened()) == 1 })
	start := time.Now()
	for i := range 200 {
		c.do(Fits{Pane: "p1", Cols: 40 + i, Rows: 10})
	}
	c.until("the latest", func() bool { a, _ := s.lastFit("p1"); return a == [2]int{239, 10} })
	if n, most := len(s.fitsOf("p1")), int(time.Since(start)/paces.fits)+2; n > most {
		t.Errorf("asked %d times in %v, more than %d", n, time.Since(start), most)
	}
}

// Where the page sets the size, the panes glide to fill the page, keep
// their edges and rings, their text the page's own size, and each shown
// terminal says what it has room for; back to the host's size, the host's
// window comes whole again.
func TestThePageSetsTheSizeOfItsPanes(t *testing.T) {
	s, _ := hostStage(t, geom.Sz(1100, 640), geom.Sz(1600, 900))
	w := s.page.win
	pc := w.picture
	s.intents()
	s.show(func(st *State) { st.GuestSizes = true })
	for i := range 3 {
		s.frames(3)
		s.shot("guest-sizing-" + string(rune('1'+i)))
	}
	if on := pc.on.Value(); on <= 0.01 || on >= 0.99 {
		t.Errorf("the picture is %v of the way at once", on)
	}
	s.settle()
	s.shot("guest-sized")
	page, _ := s.u.Bounds(pc)
	if pc.on.Value() > 0.01 || pc.lines.Value() < 0.99 || pc.laid != page.Size() || pc.scale != 1 {
		t.Errorf("the panes are laid out at %v, scaled %v, framed %v, lined %v", pc.laid, pc.scale, pc.on.Value(), pc.lines.Value())
	}
	if pc.guest.lit.Value() < 0.99 {
		t.Error("the guest's pane has no ring")
	}
	fits := map[string]Fits{}
	said := map[string][]Fits{}
	for _, in := range s.intents() {
		if f, ok := in.(Fits); ok {
			fits[f.Pane] = f
			said[f.Pane] = append(said[f.Pane], f)
		}
	}
	for id, all := range said {
		if len(all) != 1 {
			t.Errorf("%s said what fits it %d times on the way: %+v", id, len(all), all)
		}
	}
	for _, id := range []string{"p1", "p3"} {
		tm := w.panes[id].term
		if tm.Fitted() {
			t.Errorf("%s's text is fitted to the host's screen", id)
		}
		box, _ := s.u.Bounds(tm)
		cell := tm.Cells().CellSize()
		cols, rows := int(box.Size().W/cell.W), int(box.Size().H/cell.H)
		if f := fits[id]; f.Cols != cols || f.Rows != rows || cols < 1 {
			t.Errorf("%s has room for %dx%d, and said %+v", id, cols, rows, f)
		}
	}
	if _, said := fits["p2"]; said {
		t.Error("a tab behind another said what fits it")
	}
	// The host takes the size: the screen fills the pane, from its top left.
	for _, id := range []string{"p1", "p3"} {
		tm := w.panes[id].term
		f := fits[id]
		tm.Shell().T.Hold(f.Cols, f.Rows)
		tm.Sync()
	}
	s.u.Invalidate()
	s.settle()
	s.shot("guest-sized-held")
	if at, cell := w.panes["p1"].term.Drawn(); at != (geom.Point{}) || cell != w.panes["p1"].term.Cells().CellSize() {
		t.Errorf("the screen is drawn at %v, with cells of %v", at, cell)
	}

	s.show(func(st *State) { st.GuestSizes = false })
	s.settle()
	if pc.on.Value() < 0.99 || !w.panes["p1"].term.Fitted() {
		t.Errorf("back to the host's size, the picture is %v of the way", pc.on.Value())
	}
}

// On a narrow page the one pane shown fills it, and says what fits it.
func TestANarrowPageSetsTheSizeOfThePaneShown(t *testing.T) {
	st := inWindow("p1", "p2")
	st.GuestSizes = true
	s := newStage(t, geom.Sz(420, 760), st)
	s.settle()
	s.shot("guest-sized-narrow")
	w := s.page.win
	if !w.narrow || len(w.dock.Shown()) != 1 {
		t.Fatalf("the page shows %v", w.dock.Shown())
	}
	var fits []Fits
	for _, in := range s.intents() {
		if f, ok := in.(Fits); ok {
			fits = append(fits, f)
		}
	}
	shown := w.dock.Shown()[0]
	tm := w.panes[shown].term
	box, _ := s.u.Bounds(tm)
	cell := tm.Cells().CellSize()
	if len(fits) == 0 || fits[len(fits)-1].Pane != shown || fits[len(fits)-1].Cols != int(box.Size().W/cell.W) {
		t.Errorf("the pane of %v said %+v", box.Size(), fits)
	}
	for _, f := range fits {
		if f.Pane != shown {
			t.Errorf("%s, not shown, said %+v", f.Pane, f)
		}
	}
}

// A terminal the host keeps at its own size, where the page sets the
// others', is drawn as the host's, fitted to its pane, and says so.
func TestATerminalAtTheHostsSizeSaysSo(t *testing.T) {
	s, _ := hostStage(t, geom.Sz(1100, 640), geom.Sz(1600, 900))
	w := s.page.win
	s.show(func(st *State) {
		st.GuestSizes = true
		st.Panes[0].HostSized = true
	})
	s.settle()
	s.shot("guest-sized-host")
	p1, p3 := w.panes["p1"], w.panes["p3"]
	if !p1.term.Fitted() || p1.hostSized.Hidden() {
		t.Errorf("at the host's size, p1 is fitted %v, its note hidden %v", p1.term.Fitted(), p1.hostSized.Hidden())
	}
	if p3.term.Fitted() || !p3.hostSized.Hidden() {
		t.Error("p3, at the page's size, is fitted or says it is the host's")
	}
	if p1.term.SizedHere() || !p3.term.SizedHere() {
		t.Errorf("p1, at the host's size, is sized here %v; p3, at the page's, %v", p1.term.SizedHere(), p3.term.SizedHere())
	}
	for _, in := range s.intents() {
		if f, ok := in.(Fits); ok && f.Pane == "p1" {
			t.Errorf("p1 said what fits it: %+v", f)
		}
	}
	s.show(func(st *State) { st.Panes[0].HostSized = false })
	s.settle()
	if p1.term.Fitted() || !p1.hostSized.Hidden() || !p1.term.SizedHere() {
		t.Error("back at the page's size, p1 is still the host's")
	}
}

// phoneStage is a phone's page where the page sets the size, with a
// finger at the terminal and every key of the row out, and what it said
// so far taken.
func phoneStage(t *testing.T, change ...func(*Config)) (*stage, *term) {
	t.Helper()
	st := inWindow("p1")
	st.GuestSizes = true
	s := newStage(t, geom.Sz(390, 844), st, append([]func(*Config){func(c *Config) { c.Touch = true }}, change...)...)
	s.settle()
	tm := s.page.win.panes["p1"].term
	s.tap(tm)
	s.settle()
	s.page.win.keys.more.SetOpen(true, s.u)
	s.settle()
	s.intents()
	return s, tm
}

// tap touches the middle of a node with a finger.
func (s *stage) tap(n gunim.Node) {
	s.t.Helper()
	box, ok := s.u.Bounds(n)
	if !ok {
		s.t.Fatalf("%T is not drawn", n)
	}
	s.win.Input(gi.PointerDown{Pos: box.Center(), Button: gi.ButtonPrimary, Clicks: 1, Touch: true, Time: time.Now()})
	s.frames(2)
	s.win.Input(gi.PointerUp{Pos: box.Center(), Button: gi.ButtonPrimary, Touch: true, Time: time.Now()})
	s.frames(2)
}

// fitsSaid are the sizes the page said since it was last asked.
func (s *stage) fitsSaid() []Fits {
	var out []Fits
	for _, in := range s.intents() {
		if f, ok := in.(Fits); ok {
			out = append(out, f)
		}
	}
	return out
}

// roomOf is how many columns and rows a terminal has room for.
func roomOf(s *stage, tm *term) Fits {
	box, _ := s.u.Bounds(tm)
	cell := tm.Cells().CellSize()
	return Fits{Pane: tm.v.id, Cols: int(box.Size().W / cell.W), Rows: int(box.Size().H / cell.H)}
}

// The keys size the terminal's text a step at a time, gliding there: the
// program is said the room it has once, at the size the text comes to,
// and the size is saved on the device.
func TestTheKeysSizeTheText(t *testing.T) {
	var saved []float32
	s, tm := phoneStage(t, func(c *Config) { c.SaveTextSize = func(size float32) { saved = append(saved, size) } })
	row := s.page.win.keys
	s.shot("phone-keys")
	was := tm.Cells().CellSize()
	before := roomOf(s, tm)
	s.tap(row.larger)
	s.tap(row.larger)
	s.shot("phone-larger-gliding")
	if _, cell := tm.Drawn(); cell.H <= was.H || cell.H >= tm.Cells().CellSize().H {
		t.Errorf("on its way, a cell is drawn %v, from %v to %v", cell, was, tm.Cells().CellSize())
	}
	s.settle()
	s.shot("phone-larger")
	if got := tm.Cells().Size; got != firstText+2*textStep {
		t.Errorf("the text is %v", got)
	}
	fits := s.fitsSaid()
	if after := roomOf(s, tm); len(fits) != 1 || fits[0] != after || after.Cols >= before.Cols || after.Rows >= before.Rows {
		t.Errorf("from %+v the page said %+v", before, fits)
	}
	s.tap(row.smaller)
	s.settle()
	if fits := s.fitsSaid(); len(fits) != 1 || fits[0] != roomOf(s, tm) {
		t.Errorf("smaller, the page said %+v", fits)
	}
	if want := []float32{16, 17, 16}; !slices.Equal(saved, want) {
		t.Errorf("saved %v, want %v", saved, want)
	}
	// At the least, Smaller is off.
	s.page.win.setText(leastText, s.u)
	s.settle()
	if !row.smaller.Disabled || row.larger.Disabled {
		t.Errorf("at the least, Smaller is off: %v, Larger: %v", row.smaller.Disabled, row.larger.Disabled)
	}
}

// The size saved on the device is the one the page starts with, within
// the least and most there are; with none saved, the first.
func TestTheTextSizeSavedIsReadBack(t *testing.T) {
	for _, c := range []struct{ saved, want float32 }{{0, firstText}, {12, 12}, {2, leastText}, {500, mostText}} {
		_, tm := phoneStage(t, func(cfg *Config) { cfg.TextSize = c.saved })
		if got := tm.Cells().Size; got != c.want {
			t.Errorf("saved %v, the text is %v, want %v", c.saved, got, c.want)
		}
	}
}

// Two fingers spreading on the terminal make its text larger, and the
// program is said the room it has once they lift.
func TestAPinchSizesTheText(t *testing.T) {
	var saved []float32
	s, tm := phoneStage(t, func(c *Config) { c.SaveTextSize = func(size float32) { saved = append(saved, size) } })
	box, _ := s.u.Bounds(tm)
	at := box.Center()
	s.win.Input(gi.Pinch{Pos: at, Scale: 1, Phase: gi.PinchStart, Time: time.Now()})
	for range 10 {
		s.win.Input(gi.Pinch{Pos: at, Scale: 1.05, Phase: gi.PinchMove, Time: time.Now()})
		s.frames(2)
	}
	s.frames(30)
	if fits := s.fitsSaid(); len(fits) != 0 {
		t.Errorf("while the fingers are down the page said %+v", fits)
	}
	s.win.Input(gi.Pinch{Pos: at, Scale: 1, Phase: gi.PinchEnd, Time: time.Now()})
	s.settle()
	// 15 grown by 1.05 ten times is 24.4.
	if got := tm.Cells().Size; got != 24 {
		t.Errorf("the text is %v", got)
	}
	if fits := s.fitsSaid(); len(fits) != 1 || fits[0] != roomOf(s, tm) {
		t.Errorf("the page said %+v", fits)
	}
	if !slices.Equal(saved, []float32{24}) {
		t.Errorf("saved %v", saved)
	}
}

// A phone's keyboard sliding in, and out, has the program resized once
// each way, to the room the terminal comes to.
func TestTheKeyboardSlidingSaysTheSizeOnce(t *testing.T) {
	s, tm := phoneStage(t)
	slide := func(from, to float32) []Fits {
		for i := range 11 {
			s.win.Offscreen().SetKeyboardCover(from + (to-from)*float32(i)/10)
			s.frames(2)
		}
		s.settle()
		return s.fitsSaid()
	}
	before := roomOf(s, tm)
	fits := slide(0, 300)
	s.shot("phone-keyboard")
	if up := roomOf(s, tm); len(fits) != 1 || fits[0] != up || up.Rows >= before.Rows {
		t.Errorf("with the keyboard up the page said %+v, from %+v", fits, before)
	}
	if fits := slide(300, 0); len(fits) != 1 || fits[0] != before {
		t.Errorf("with the keyboard down the page said %+v, want %+v", fits, before)
	}
}

// As a phone's keyboard slides up, the screen is drawn at its own size
// at every frame, cut at the pane's foot, until the host has the new size
// and the screen is that: it is never shrunk to fit the pane meanwhile.
func TestTheKeyboardOpeningShrinksNothing(t *testing.T) {
	s, tm := phoneStage(t)
	hold := func() {
		f := roomOf(s, tm)
		tm.Shell().T.Hold(f.Cols, f.Rows)
		tm.Sync()
		s.u.Invalidate()
		s.settle()
	}
	unshrunk := func(when string) {
		t.Helper()
		if _, cell := tm.Drawn(); cell != tm.Cells().CellSize() {
			t.Fatalf("%s the cells are drawn %v, not their own %v", when, cell, tm.Cells().CellSize())
		}
	}
	hold()
	before := tm.Shell().T.Size()
	for i := range 11 {
		s.win.Offscreen().SetKeyboardCover(300 * float32(i) / 10)
		s.frames(2)
		s.shot("phone-opening-" + strconv.Itoa(i))
		unshrunk("as the keyboard slides up")
	}
	s.settle()
	if up := roomOf(s, tm); up.Rows >= before.Rows || tm.Shell().T.Size() != before {
		t.Fatalf("with the keyboard up there is room for %+v, and the screen is %+v", up, tm.Shell().T.Size())
	}
	unshrunk("with the keyboard up")
	hold()
	s.shot("phone-opened")
	unshrunk("at the new size")
	if at, _ := tm.Drawn(); at != (geom.Point{}) {
		t.Fatalf("at the new size the screen is drawn at %v", at)
	}
}

// Where the host sets the size, the text fills the pane as the host's
// screen does: the keys that size it are off, and a pinch is not the
// terminal's.
func TestTheTextSizeIsTheHostsWhereItSetsTheSize(t *testing.T) {
	s, tm := phoneStage(t)
	s.show(func(st *State) { st.GuestSizes = false })
	s.settle()
	row := s.page.win.keys
	if !tm.Fitted() || !row.smaller.Disabled || !row.larger.Disabled || row.larger.Why == "" || tm.ZoomsWithPinch() {
		t.Errorf("fitted %v, Smaller off %v, Larger off %v, pinch %v", tm.Fitted(), row.smaller.Disabled, row.larger.Disabled, tm.ZoomsWithPinch())
	}
	// A size chosen meanwhile is the one it has back at the page's size.
	s.page.win.setText(20, s.u)
	s.settle()
	if got := tm.Cells().Size; got == 20 {
		t.Error("a fitted screen took the size chosen")
	}
	s.show(func(st *State) { st.GuestSizes = true })
	s.settle()
	if row.smaller.Disabled || row.larger.Disabled || row.larger.Why != "" {
		t.Error("back at the page's size, the keys are off")
	}
	if got := tm.Cells().Size; got != 20 {
		t.Errorf("back at the page's size, the text is %v", got)
	}
}

// Fingers spread past the most turn the size back as soon as they close.
func TestAPinchTurnsBackFromTheMost(t *testing.T) {
	s, tm := phoneStage(t)
	box, _ := s.u.Bounds(tm)
	at := box.Center()
	s.win.Input(gi.Pinch{Pos: at, Scale: 1, Phase: gi.PinchStart, Time: time.Now()})
	s.win.Input(gi.Pinch{Pos: at, Scale: 4, Phase: gi.PinchMove, Time: time.Now()})
	s.frames(2)
	if got := s.page.win.text; got != mostText {
		t.Fatalf("spread wide, the text is %v", got)
	}
	s.win.Input(gi.Pinch{Pos: at, Scale: 0.95, Phase: gi.PinchMove, Time: time.Now()})
	s.frames(2)
	// 32 closed by 0.95 is 30.4.
	if got := s.page.win.text; got != 30 {
		t.Errorf("closing again, the text is %v", got)
	}
	s.win.Input(gi.Pinch{Pos: at, Scale: 1, Phase: gi.PinchEnd, Time: time.Now()})
}

// A pinch whose terminal leaves the page before the fingers lift, which
// gunim then hears no end of, ends all the same: the terminals say what
// they have room for again, and the size is saved.
func TestAPinchWhoseTerminalLeavesEnds(t *testing.T) {
	var saved []float32
	st := inWindow("p1", "p2")
	st.GuestSizes = true
	s := newStage(t, geom.Sz(390, 844), st, func(c *Config) {
		c.Touch = true
		c.SaveTextSize = func(size float32) { saved = append(saved, size) }
	})
	s.settle()
	tm := s.page.win.panes["p1"].term
	box, _ := s.u.Bounds(tm)
	at := box.Center()
	s.win.Input(gi.Pinch{Pos: at, Scale: 1, Phase: gi.PinchStart, Time: time.Now()})
	s.win.Input(gi.Pinch{Pos: at, Scale: 1.2, Phase: gi.PinchMove, Time: time.Now()})
	s.frames(2)
	s.intents()
	// The host closes p1, mid-pinch.
	s.show(func(st *State) {
		st.Panes, st.Layout, st.HostIn = st.Panes[1:], dock.NewLayout(true, "p2"), "p2"
	})
	s.settle()
	p2 := s.page.win.panes["p2"].term
	fits := s.fitsSaid()
	if len(fits) == 0 || fits[len(fits)-1] != roomOf(s, p2) {
		t.Errorf("after the pinch's terminal left, the page said %+v", fits)
	}
	if !slices.Equal(saved, []float32{18}) {
		t.Errorf("saved %v", saved)
	}
}

// A size said while the connection is lost, as with a phone asleep, is
// what the host is told once the connection is back: the flow keeps the
// latest, and tells it over each pane opened again.
func TestASizeSaidWhileLostReachesTheHostWhenBack(t *testing.T) {
	quick(t)
	v := in("p1")
	v.State.GuestSizes = true
	s, back := newFake(v), newFake(v)
	c := newCourse(t, true, nil, s)
	c.on(PageWindow)
	c.do(Shown{[]string{"p1"}})
	c.until("open", func() bool { return len(s.opened()) == 1 })
	c.do(Fits{Pane: "p1", Cols: 50, Rows: 20})
	c.until("told", func() bool { a, _ := s.lastFit("p1"); return a == [2]int{50, 20} })
	c.then(errors.New("no network"), back)
	s.end(guestconn.ErrLost)
	c.until("lost", func() bool { return c.state().Lost })
	c.do(Fits{Pane: "p1", Cols: 40, Rows: 12})
	c.until("back", func() bool { return !c.state().Lost && len(back.opened()) == 1 })
	c.until("told when back", func() bool { a, _ := back.lastFit("p1"); return a == [2]int{40, 12} })
}
