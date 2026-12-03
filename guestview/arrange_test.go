package guestview

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/guestconn"
)

// tabAt is where pane id's tab stands on the page.
func (s *stage) tabAt(id string) geom.Point {
	s.t.Helper()
	d := s.page.win.dock
	at, ok := d.TabRect(id)
	if !ok {
		s.t.Fatalf("%s has no tab", id)
	}
	return s.onPage(at).Center()
}

// onPage is r, in the panes' own space, where it stands on the page, the
// host's window drawn whole or not.
func (s *stage) onPage(r geom.Rect) geom.Rect {
	pc := s.page.win.picture
	box, _ := s.u.Bounds(pc)
	r = pc.inPage(r)
	return geom.Rect{Min: r.Min.Add(box.Min), Max: r.Max.Add(box.Min)}
}

// paneAt is where on the page a point of pane id is, x and y of the way
// across and down it.
func (s *stage) paneAt(id string, x, y float32) geom.Point {
	s.t.Helper()
	d := s.page.win.dock
	r, ok := d.Rect(id)
	if !ok {
		s.t.Fatalf("%s is not shown", id)
	}
	r = s.onPage(r)
	return geom.Pt(r.Min.X+r.Size().W*x, r.Min.Y+r.Size().H*y)
}

// drag presses at from, drags to to in steps, a frame each, and lets go.
func (s *stage) drag(from, to geom.Point) {
	s.win.Input(gi.PointerMove{Pos: from, Time: time.Now()})
	s.win.Input(gi.PointerDown{Pos: from, Button: gi.ButtonPrimary, Clicks: 1, Time: time.Now()})
	s.frames(1)
	for i := 1; i <= 12; i++ {
		f := float32(i) / 12
		s.win.Input(gi.PointerMove{Pos: geom.Pt(from.X+(to.X-from.X)*f, from.Y+(to.Y-from.Y)*f), Time: time.Now()})
		s.frames(1)
	}
	s.win.Input(gi.PointerUp{Pos: to, Button: gi.ButtonPrimary, Time: time.Now()})
	s.frames(2)
}

// closeTab closes pane id's tab as kakel does, with the middle button.
func (s *stage) closeTab(id string) {
	s.t.Helper()
	at := s.tabAt(id)
	s.win.Input(gi.PointerMove{Pos: at, Time: time.Now()})
	s.win.Input(gi.PointerDown{Pos: at, Button: gi.ButtonMiddle, Clicks: 1, Time: time.Now()})
	s.frames(1)
	s.win.Input(gi.PointerUp{Pos: at, Button: gi.ButtonMiddle, Time: time.Now()})
	s.frames(2)
}

// lastShown is the panes the page last said are on the screen.
func lastShown(in []gunim.Intent) ([]string, bool) {
	for i := len(in) - 1; i >= 0; i-- {
		if sh, ok := in[i].(Shown); ok {
			return sh.Panes, true
		}
	}
	return nil, false
}

// arrangement is what d shows.
func arrangement(d *dock.Dock) *dock.Layout {
	l := d.Arrangement()
	return &l
}

// together reports whether a and b are tabs of one group in l.
func together(l dock.Layout, a, b string) bool {
	ga, gb := l.GroupOf(a), l.GroupOf(b)
	return ga != nil && ga == gb
}

// On a desktop page the guest drags a tab to a pane's side, and the pane
// splits, sliding open; the panes stand as the guest has them from then
// on, whatever the host does, and the bar has the way back to the host's.
func TestTheGuestSplitsAPane(t *testing.T) {
	s := newStage(t, geom.Sz(1000, 700), inSplit())
	s.settle()
	w := s.page.win
	d := w.dock
	if d.Locked {
		t.Fatal("on a desktop page the panes are locked")
	}
	if w.bar.arrange.Open() {
		t.Error("before the guest arranged anything, there is a way back")
	}
	s.intents()
	s.drag(s.tabAt("p2"), s.paneAt("p3", 0.95, 0.3))
	// The split slides open: p2 comes in a frame at a time.
	var widths []float32
	for range 40 {
		s.frames(1)
		if r, ok := d.Rect("p2"); ok {
			widths = append(widths, r.Size().W)
		}
	}
	s.settle()
	l := d.Arrangement()
	if together(l, "p1", "p2") || l.Node("p2") == nil {
		t.Fatalf("p2 stayed with p1: %v", l.Items())
	}
	if !slices.Contains(d.Shown(), "p2") || !slices.Contains(d.Shown(), "p3") {
		t.Errorf("after the split it shows %v", d.Shown())
	}
	steps := map[float32]bool{}
	for _, wd := range widths {
		steps[wd] = true
	}
	if len(steps) < 4 {
		t.Errorf("the split popped open: p2 was %v wide", widths)
	}
	if sh, ok := lastShown(s.intents()); !ok || !slices.Contains(sh, "p2") {
		t.Errorf("the host was told the page shows %v", sh)
	}
	if !w.bar.arrange.Open() {
		t.Error("after a split there is no way back to the host's arrangement")
	}
	s.shot("arrange-split")

	// The host moves on, and the guest's arrangement stays.
	s.show(func(st *State) {
		st.Layout = st.Layout.Clone()
		st.Layout.Show("p1")
		st.HostIn = "p1"
	})
	s.settle()
	if l := d.Arrangement(); together(l, "p1", "p2") {
		t.Errorf("the host moved, and p2 went back to p1: %v", l.Items())
	}

	// A tab the host opens beside p1 joins p1 here too.
	s.show(func(st *State) {
		st.Panes = append(st.Panes, termPane("p4"))
		st.Layout = st.Layout.Clone()
		st.Layout.Add("p4", dock.Target{At: st.Layout.GroupOf("p1").ID})
	})
	s.settle()
	if l := d.Arrangement(); !together(l, "p1", "p4") || together(l, "p1", "p2") {
		t.Errorf("with p4 the guest has %v", l.Items())
	}
	// One the host closes goes.
	s.show(func(st *State) {
		st.Panes = slices.DeleteFunc(slices.Clone(st.Panes), func(p guestconn.Pane) bool { return p.ID == "p3" })
		st.Layout = st.Layout.Clone()
		st.Layout.Mend(func(id string) bool { return id != "p3" })
	})
	s.settle()
	if l := d.Arrangement(); l.Node("p3") != nil || l.Node("p2") == nil {
		t.Errorf("without p3 the guest has %v", l.Items())
	}

	// Arrange like the host has the host's arrangement back.
	s.click(w.bar.arrange)
	s.settle()
	if l := d.Arrangement(); !together(l, "p1", "p2") {
		t.Errorf("arranged like the host, it has %v", l.Items())
	}
	for range 60 {
		s.frames(1)
	}
	if w.bar.arrange.Open() {
		t.Error("arranged like the host, the way back is still there")
	}
}

// The guest moves a tab into another pane's group.
func TestTheGuestMovesATab(t *testing.T) {
	s := newStage(t, geom.Sz(1000, 700), inSplit())
	s.settle()
	d := s.page.win.dock
	s.drag(s.tabAt("p1"), s.paneAt("p3", 0.5, 0.5))
	s.settle()
	l := d.Arrangement()
	if !together(l, "p1", "p3") || together(l, "p1", "p2") {
		t.Errorf("p1 moved to %v", l.Items())
	}
	s.shot("arrange-move")
}

// A tab the guest closes goes for the guest alone: the host keeps the
// pane, and the page stops showing it. Following the host into it brings
// it back; Arrange like the host brings it back where the host has it.
func TestTheGuestClosesATab(t *testing.T) {
	s := newStage(t, geom.Sz(1000, 700), inSplit())
	s.settle()
	w := s.page.win
	d := w.dock
	s.intents()
	s.closeTab("p3")
	// It shrinks out, and files grows over its room.
	var heights []float32
	for range 40 {
		s.frames(1)
		if r, ok := d.Rect("files"); ok {
			heights = append(heights, r.Size().H)
		}
	}
	s.settle()
	if l := d.Arrangement(); l.Node("p3") != nil {
		t.Fatalf("closed, p3 is still there: %v", l.Items())
	}
	steps := map[float32]bool{}
	for _, h := range heights {
		steps[h] = true
	}
	if len(steps) < 4 {
		t.Errorf("p3 popped away: files was %v tall", heights)
	}
	in := s.intents()
	if sh, ok := lastShown(in); !ok || slices.Contains(sh, "p3") {
		t.Errorf("the host was told the page shows %v", sh)
	}
	for _, i := range in {
		if _, ok := i.(Leave); ok {
			t.Errorf("closing a tab sent %v", i)
		}
	}
	if l := w.host; l.Node("p3") == nil {
		t.Error("the host's arrangement lost p3")
	}
	if !w.bar.arrange.Open() {
		t.Error("after a close there is no way back to the host's arrangement")
	}
	// The host's panes changing leave it closed.
	s.show(func(st *State) {
		st.Layout = st.Layout.Clone()
		st.Layout.Show("p2")
		st.HostIn = "p2"
	})
	s.settle()
	if arrangement(d).Node("p3") != nil {
		t.Error("the host moved, and p3 came back")
	}
	// Following the host into it brings it back.
	s.show(func(st *State) { st.HostIn = "p3" })
	s.settle()
	if arrangement(d).Node("p3") == nil || d.Active() != "p3" {
		t.Errorf("following the host into p3, it shows %v and is in %s", d.Shown(), d.Active())
	}

	// Not following, it stays closed.
	s.closeTab("p3")
	s.settle()
	s.click(w.panes["p2"])
	s.settle()
	s.show(func(st *State) { st.HostIn = "p1" })
	s.settle()
	s.show(func(st *State) { st.HostIn = "p3" })
	s.settle()
	if arrangement(d).Node("p3") != nil || d.Active() != "p2" {
		t.Errorf("not following, the host went into p3, and it shows %v and is in %s", d.Shown(), d.Active())
	}
	s.click(w.bar.arrange)
	s.settle()
	if l := d.Arrangement(); l.Node("p3") == nil || !slices.Equal(l.Items(), w.host.Items()) {
		t.Errorf("arranged like the host, it has %v", l.Items())
	}
}

// Closing every tab leaves the page empty for the guest, and a pane the
// host opens then comes to it.
func TestTheGuestClosesEveryTab(t *testing.T) {
	s := newStage(t, geom.Sz(1000, 700), inWindow("p1", "p2"))
	s.settle()
	d := s.page.win.dock
	s.click(s.page.win.panes["p1"])
	s.closeTab("p1")
	s.settle()
	s.closeTab("p2")
	s.settle()
	if got := arrangement(d).Items(); len(got) != 0 {
		t.Fatalf("all closed, it has %v", got)
	}
	s.show(func(st *State) {
		st.Panes = append(st.Panes, termPane("p3"))
		st.Layout = st.Layout.Clone()
		st.Layout.Add("p3", dock.Target{At: st.Layout.GroupOf("p1").ID})
	})
	s.settle()
	if got := arrangement(d).Items(); !slices.Equal(got, []string{"p3"}) {
		t.Errorf("the host opened p3, and it has %v", got)
	}
}

// A tab dragged off the page goes back: there is no window to give it.
func TestATabDraggedOffThePageGoesBack(t *testing.T) {
	s := newStage(t, geom.Sz(1000, 700), inSplit())
	s.settle()
	d := s.page.win.dock
	was := arrangement(d).Items()
	s.drag(s.tabAt("p2"), geom.Pt(-400, 300))
	s.settle()
	if got := arrangement(d).Items(); !slices.Equal(got, was) {
		t.Errorf("dragged off, the tabs are %v", got)
	}
	if _, ok := d.TabRect("p2"); !ok {
		t.Error("dragged off, p2 has no tab")
	}
}

// The host's window drawn whole as a picture glides to fill the page as
// the guest arranges it, and back as it is arranged like the host's.
func TestAnArrangementLeavesTheHostsPicture(t *testing.T) {
	st := inSplit()
	st.Room, st.Cell = geom.Sz(1200, 800), geom.Sz(8, 17)
	s := newStage(t, geom.Sz(1000, 700), st)
	s.settle()
	w := s.page.win
	if w.picture.on.Value() < 0.99 || w.cell() == (geom.Size{}) {
		t.Fatalf("the host's window is not drawn whole: %v", w.picture.on.Value())
	}
	s.closeTab("files")
	var on []float32
	for i := range 40 {
		s.frames(1)
		on = append(on, w.picture.on.Value())
		if i%8 == 0 {
			s.shot(fmt.Sprintf("arrange-unframe-%02d", i))
		}
	}
	s.settle()
	if w.picture.on.Value() > 0.01 || w.cell() != (geom.Size{}) {
		t.Errorf("arranged, the picture is %v on and the cells %v", w.picture.on.Value(), w.cell())
	}
	between := 0
	for _, v := range on {
		if v > 0.02 && v < 0.98 {
			between++
		}
	}
	if between < 3 {
		t.Errorf("the picture popped: %v", on)
	}
	s.click(w.bar.arrange)
	s.settle()
	if w.picture.on.Value() < 0.99 || w.cell() == (geom.Size{}) {
		t.Errorf("arranged like the host, the picture is %v on", w.picture.on.Value())
	}
}

// On a phone the panes stand one at a time as ever, and the guest can
// pick them and change nothing.
func TestAPhonePageIsTheHostsArrangement(t *testing.T) {
	s := newStage(t, geom.Sz(390, 700), inSplit(), func(c *Config) { c.Touch = true })
	s.settle()
	w := s.page.win
	d := w.dock
	if !d.Locked {
		t.Fatal("on a phone the panes are not locked")
	}
	s.closeTab("p1")
	s.settle()
	if got := arrangement(d).Items(); len(got) != 4 || w.arranged || w.bar.arrangeIcon.Open() {
		t.Errorf("on a phone a close left %v", got)
	}
}

// A desktop page made narrow shows the guest's own panes one at a time,
// and with the room again stands them as the guest had them.
func TestAnArrangementMadeNarrow(t *testing.T) {
	s := newStage(t, geom.Sz(1000, 700), inSplit())
	s.settle()
	d := s.page.win.dock
	s.closeTab("p3")
	s.settle()
	s.drag(s.tabAt("p2"), s.paneAt("files", 0.5, 0.5))
	s.settle()
	s.win.Offscreen().Resize(geom.Sz(390, 700))
	s.settle()
	if !d.Locked || len(d.Shown()) != 1 || arrangement(d).Node("p3") != nil {
		t.Errorf("narrow, it shows %v of %v", d.Shown(), arrangement(d).Items())
	}
	if !s.page.win.bar.arrangeIcon.Open() {
		t.Error("narrow, there is no way back to the host's arrangement")
	}
	s.win.Offscreen().Resize(geom.Sz(1000, 700))
	s.settle()
	l := d.Arrangement()
	if d.Locked || l.Node("p3") != nil || !together(l, "p2", "files") {
		t.Errorf("with the room again it has %v", l.Items())
	}
}

// Following the host, the guest closes the tab the host is in: it stays
// closed whatever the host says next, until the host goes into it.
func TestATabClosedWhileFollowingStaysClosed(t *testing.T) {
	s := newStage(t, geom.Sz(1000, 700), inSplit())
	s.settle()
	w := s.page.win
	if !w.follow || w.hostIn != "p1" {
		t.Fatalf("following %v, the host in %s", w.follow, w.hostIn)
	}
	s.closeTab("p1")
	s.settle()
	if arrangement(w.dock).Node("p1") != nil {
		t.Fatal("p1 was not closed")
	}
	s.show(func(st *State) { st.Panes[1].Title = "p2 renamed" })
	s.settle()
	if arrangement(w.dock).Node("p1") != nil {
		t.Fatalf("closed p1 came back as a terminal retitled: %v", arrangement(w.dock).Items())
	}
	s.show(func(st *State) { st.HostIn = "p3" })
	s.settle()
	s.show(func(st *State) { st.HostIn = "p1" })
	s.settle()
	if arrangement(w.dock).Node("p1") == nil || w.dock.Active() != "p1" {
		t.Errorf("the host went into p1 and the page shows %v, in %s", arrangement(w.dock).Items(), w.dock.Active())
	}
}

// On a desktop, a host's window too large to read whole still lets the
// guest arrange the panes.
func TestALargeHostCanBeArrangedOnADesktop(t *testing.T) {
	st := inSplit()
	st.Room, st.Cell = geom.Sz(3800, 2100), geom.Sz(9, 19)
	s := newStage(t, geom.Sz(1280, 760), st)
	s.settle()
	w := s.page.win
	if w.narrow || w.dock.Locked {
		t.Fatalf("a desktop page of a 3800x2100 host is narrow %v, locked %v", w.narrow, w.dock.Locked)
	}
	s.closeTab("p3")
	s.settle()
	if !w.arranged || arrangement(w.dock).Node("p3") != nil {
		t.Errorf("closing p3 left arranged %v, %v", w.arranged, arrangement(w.dock).Items())
	}
}
