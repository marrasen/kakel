package guestview

import (
	"bytes"
	"image"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/guestlook"
)

// hostWindow is a window of the host's, its panes as guestconn says them:
// the first two of ids in a group, and the rest each to the right.
func hostWindow(t *testing.T, title string, ids ...string) guestconn.Window {
	t.Helper()
	l := dock.NewLayout(true, ids[:min(2, len(ids))]...)
	for _, id := range ids[min(2, len(ids)):] {
		l.Add(id, dock.Target{Win: 0, Side: dock.Right})
	}
	raw, err := guestlook.Layout(l.Windows[0].Root, func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	return guestconn.Window{Title: title, Layout: raw}
}

// inWindows is the state of a guest of a share of the host's windows,
// as the flow makes it of what guestconn says.
func inWindows(t *testing.T, wins ...guestconn.Window) State {
	t.Helper()
	st := State{Page: PageWindow, HostName: "Anna", CanType: true}
	here := map[string]bool{}
	for _, w := range wins {
		l, err := guestlook.ReadLayout(w.Layout)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range l.Items() {
			st.Panes = append(st.Panes, termPane(id))
			here[id] = true
		}
	}
	st.HostIn = st.Panes[0].ID
	st.Layout, st.Windows = hostLayout(guestconn.State{Windows: wins}, here)
	return st
}

// twoWindows is a share of p1 and p2 in the host's window "work", and p3
// in "logs".
func twoWindows(t *testing.T) State {
	return inWindows(t, hostWindow(t, "work", "p1", "p2"), hostWindow(t, "", "p3"))
}

// Each of the host's windows is its own branch of the one tree, its parts
// named apart from the others', and the first window's says the room
// guestconn's Layout does, for a host that says one window alone.
func TestEveryWindowIsABranch(t *testing.T) {
	st := twoWindows(t)
	root := st.Layout.Windows[0].Root
	if root == nil || root.Kind != dock.Row || len(root.Kids) != 2 {
		t.Fatalf("the tree is %+v", root)
	}
	if got := root.Kids[0].Items(); !slices.Equal(got, []string{"p1", "p2"}) {
		t.Errorf("the first branch has %v", got)
	}
	if got := root.Kids[1].Items(); !slices.Equal(got, []string{"p3"}) {
		t.Errorf("the second branch has %v", got)
	}
	if g1, g3 := st.Layout.GroupOf("p1"), st.Layout.GroupOf("p3"); g1 == nil || g3 == nil || g1.ID == g3.ID {
		t.Errorf("the windows' groups are %v and %v", g1, g3)
	}
	if want := []Window{{"p1", "work", []string{"p1", "p2"}}, {"p3", "", []string{"p3"}}}; !slices.EqualFunc(st.Windows, want, func(a, b Window) bool {
		return a.ID == b.ID && a.Title == b.Title && slices.Equal(a.Panes, b.Panes)
	}) {
		t.Errorf("the windows are %+v", st.Windows)
	}
	// One window said as guestconn's Layout alone is the one window.
	one := hostWindow(t, "", "p1", "p2")
	l, wins := hostLayout(guestconn.State{Layout: one.Layout}, map[string]bool{"p1": true, "p2": true})
	if got := l.Items(); !slices.Equal(got, []string{"p1", "p2"}) || len(wins) != 1 {
		t.Errorf("one window alone is %v, %+v", got, wins)
	}
	// A window with none of the panes here is none.
	l, wins = hostLayout(guestconn.State{Windows: []guestconn.Window{one, hostWindow(t, "", "p9")}}, map[string]bool{"p1": true, "p2": true})
	if l.Windows[0].Root.Kind != dock.Group || len(wins) != 1 {
		t.Errorf("a window of no pane here stands as %+v, %+v", l.Windows[0].Root, wins)
	}
}

// On a desktop page every window of the share shows, side by side, and
// the guest arranges their panes as freely as one window's: a tab of one
// window goes into the other.
func TestEveryWindowShowsOnADesktop(t *testing.T) {
	s := newStage(t, geom.Sz(1200, 700), twoWindows(t))
	s.settle()
	w := s.page.win
	d := w.dock
	if w.narrow || d.Locked || w.windows.fold.Open() {
		t.Fatalf("on a desktop page: narrow %v, locked %v, switcher %v", w.narrow, d.Locked, w.windows.fold.Open())
	}
	if shown := d.Shown(); !slices.Contains(shown, "p1") || !slices.Contains(shown, "p3") {
		t.Fatalf("it shows %v", shown)
	}
	r1, _ := d.Rect("p1")
	r3, _ := d.Rect("p3")
	if !(r3.Min.X >= r1.Max.X-1) || r1.Size().W < 300 || r3.Size().W < 300 {
		t.Errorf("p1 at %v and p3 at %v do not stand side by side", r1, r3)
	}
	s.shot("windows-desktop")
	s.drag(s.tabAt("p3"), s.tabAt("p2"))
	s.settle()
	l := d.Arrangement()
	if !w.arranged || !together(l, "p1", "p3") {
		t.Errorf("p3 dragged to p2's tabs: arranged %v, %v", w.arranged, l.Items())
	}
}

// A window the host opens with a pane of the share in it comes, sliding
// in beside the others, whether the guest has arranged the panes or not.
func TestANewWindowComes(t *testing.T) {
	for _, arranged := range []bool{false, true} {
		s := newStage(t, geom.Sz(1200, 700), twoWindows(t))
		s.settle()
		w := s.page.win
		d := w.dock
		if arranged {
			s.closeTab("p2")
			s.settle()
			if !w.arranged {
				t.Fatal("closing a tab did not arrange the panes")
			}
		}
		three := inWindows(t, hostWindow(t, "work", "p1", "p2"), hostWindow(t, "", "p3"), hostWindow(t, "build", "p4"))
		s.show(func(st *State) { st.Panes, st.Layout, st.Windows = three.Panes, three.Layout, three.Windows })
		var widths []float32
		for range 40 {
			s.frames(1)
			if r, ok := d.Rect("p4"); ok {
				widths = append(widths, r.Size().W)
			}
		}
		s.settle()
		l := d.Arrangement()
		if l.Node("p4") == nil || !slices.Contains(d.Shown(), "p4") {
			t.Fatalf("arranged %v: the new window's p4 is not shown in %v", arranged, l.Items())
		}
		if g := l.GroupOf("p4"); g == nil || len(g.Items()) != 1 {
			t.Errorf("arranged %v: p4 joined a group of %v", arranged, g.Items())
		}
		if r4, _ := d.Rect("p4"); r4.Max.X < 1199 {
			t.Errorf("arranged %v: the new window stands at %v, not at the right", arranged, r4)
		}
		steps := map[float32]bool{}
		for _, wd := range widths {
			steps[wd] = true
		}
		if len(steps) < 4 {
			t.Errorf("arranged %v: the new window popped in: p4 was %v wide", arranged, widths)
		}
		if arranged && l.Node("p2") != nil {
			t.Errorf("the closed p2 came back with the new window: %v", l.Items())
		}
	}
}

// onPhone is a stage of st on a phone.
func onPhone(t *testing.T, st State) *stage {
	t.Helper()
	return newStage(t, geom.Sz(390, 800), st, func(c *Config) { c.Touch = true })
}

// pickWindow taps option i of the window switcher.
func (s *stage) pickWindow(i int) {
	s.t.Helper()
	seg := s.page.win.windows.seg
	box, ok := s.u.Bounds(seg)
	if !ok {
		s.t.Fatal("the window switcher is not drawn")
	}
	at := geom.Pt(box.Min.X+box.Size().W*(float32(i)+0.5)/float32(seg.Len()), box.Center().Y)
	s.win.Input(gi.PointerDown{Pos: at, Button: gi.ButtonPrimary, Clicks: 1, Touch: true, Time: time.Now()})
	s.frames(1)
	s.win.Input(gi.PointerUp{Pos: at, Button: gi.ButtonPrimary, Touch: true, Time: time.Now()})
}

// pixelsIn is the page's pixels inside r.
func (s *stage) pixelsIn(r geom.Rect) []byte {
	s.t.Helper()
	img := gunimtest.Pixels(s.t, s.win)
	sub, ok := img.SubImage(image.Rect(int(r.Min.X), int(r.Min.Y), int(r.Max.X), int(r.Max.Y))).(*image.RGBA)
	if !ok || sub.Rect.Empty() {
		s.t.Fatalf("nothing to look at in %v", r)
	}
	var out []byte
	for y := sub.Rect.Min.Y; y < sub.Rect.Max.Y; y++ {
		at := sub.PixOffset(sub.Rect.Min.X, y)
		out = append(out, sub.Pix[at:at+4*sub.Rect.Dx()]...)
	}
	return out
}

// On a phone, one window's panes stand at a time, and a switcher under
// the bar moves between the windows: the next window slides in as the
// last goes, a frame at a time, and its pane takes the keyboard.
func TestAPhoneSwitchesWindows(t *testing.T) {
	s := onPhone(t, twoWindows(t))
	s.settle()
	w := s.page.win
	d := w.dock
	if !w.narrow || !w.windows.fold.Open() {
		t.Fatalf("on a phone: narrow %v, switcher %v", w.narrow, w.windows.fold.Open())
	}
	if got := arrangement(d).Items(); !slices.Equal(got, []string{"p1", "p2"}) {
		t.Fatalf("the first window shows %v", got)
	}
	if got := segLabels(w.windows.seg); !slices.Equal(got, []string{"work", "Window 2"}) || w.windows.seg.Selected() != 0 {
		t.Errorf("the switcher has %v, at %d", got, w.windows.seg.Selected())
	}
	bar, _ := s.u.Bounds(w.bar)
	sw, _ := s.u.Bounds(w.windows.fold)
	tabs, _ := d.TabRect("p1")
	if sw.Min.Y < bar.Max.Y-0.5 || s.onPage(tabs).Min.Y < sw.Max.Y-0.5 {
		t.Errorf("the switcher at %v is not between the bar at %v and the tabs at %v", sw, bar, s.onPage(tabs))
	}
	s.shot("windows-phone-1")
	s.intents()
	s.pickWindow(1)
	// A frame at a time: count the pictures on the way.
	var seen [][]byte
	for i := range 30 {
		s.frames(1)
		if i%3 == 0 {
			s.shot("windows-phone-switch-" + strconv.Itoa(i))
		}
		px := gunimtest.Pixels(s.t, s.win)
		if len(seen) == 0 || !bytes.Equal(seen[len(seen)-1], px.Pix) {
			seen = append(seen, px.Pix)
		}
	}
	s.settle()
	if got := arrangement(d).Items(); !slices.Equal(got, []string{"p3"}) || d.Active() != "p3" {
		t.Fatalf("after the switch it shows %v, in %s", got, d.Active())
	}
	if len(seen) < 6 {
		t.Errorf("the switch popped: %d pictures on the way", len(seen))
	}
	if w.windows.seg.Selected() != 1 || w.follow {
		t.Errorf("after the switch the switcher is at %d, following %v", w.windows.seg.Selected(), w.follow)
	}
	if !s.u.HasFocus(w.pane("p3")) {
		t.Error("p3 does not have the keyboard")
	}
	if sh, ok := lastShown(s.intents()); !ok || !slices.Equal(sh, []string{"p3"}) {
		t.Errorf("the host was told the page shows %v", sh)
	}
	s.shot("windows-phone-2")
	// A third window comes, and the switcher has it.
	// It fades to the switcher of three a frame at a time: nothing in it
	// jumps in one frame.
	three := inWindows(t, hostWindow(t, "work", "p1", "p2"), hostWindow(t, "", "p3"), hostWindow(t, "build", "p4"))
	swBox, _ := s.u.Bounds(w.windows.fold)
	looks := [][]byte{s.pixelsIn(swBox)}
	s.show(func(st *State) { st.Panes, st.Layout, st.Windows = three.Panes, three.Layout, three.Windows })
	for i := range 30 {
		if i%2 == 0 {
			s.shot("windows-phone-three-" + strconv.Itoa(i))
		}
		if px := s.pixelsIn(swBox); !bytes.Equal(looks[len(looks)-1], px) {
			looks = append(looks, px)
		}
		s.frames(1)
	}
	s.settle()
	if len(looks) < 5 {
		t.Errorf("the switcher changed to three windows in %d pictures, not a frame at a time", len(looks)-1)
	}
	if got := segLabels(w.windows.seg); !slices.Equal(got, []string{"work", "Window 2", "build"}) || w.windows.seg.Selected() != 1 {
		t.Errorf("with a third window the switcher has %v, at %d", got, w.windows.seg.Selected())
	}
	s.pickWindow(2)
	s.settle()
	if got := arrangement(d).Items(); !slices.Equal(got, []string{"p4"}) {
		t.Errorf("the third window shows %v", got)
	}
	// And back.
	s.pickWindow(0)
	s.settle()
	if got := arrangement(d).Items(); !slices.Equal(got, []string{"p1", "p2"}) {
		t.Errorf("back, it shows %v", got)
	}
	// Following the host again, the page goes where the host is.
	w.followHost(s.u)
	s.show(func(st *State) { st.HostIn = "p3" })
	s.settle()
	if d.Active() != "p3" || w.windows.seg.Selected() != 1 {
		t.Errorf("following the host into p3, the page is in %s, the switcher at %d", d.Active(), w.windows.seg.Selected())
	}
}

// The switcher comes as a second window does, and goes with it, folding
// a frame at a time; a share of one window never has it.
func TestTheSwitcherComesWithASecondWindow(t *testing.T) {
	s := onPhone(t, inWindows(t, hostWindow(t, "", "p1", "p2")))
	s.settle()
	w := s.page.win
	if w.windows.fold.Open() {
		t.Fatal("a share of one window has a switcher")
	}
	two := twoWindows(t)
	s.show(func(st *State) { st.Panes, st.Layout, st.Windows = two.Panes, two.Layout, two.Windows })
	var heights []float32
	for range 30 {
		s.frames(1)
		if b, ok := s.u.Bounds(w.windows.fold); ok {
			heights = append(heights, b.Size().H)
		}
	}
	steps := map[float32]bool{}
	for _, h := range heights {
		steps[h] = true
	}
	if !w.windows.fold.Open() || len(steps) < 4 {
		t.Errorf("the switcher came open %v, %v tall a frame at a time", w.windows.fold.Open(), heights)
	}
	one := inWindows(t, hostWindow(t, "", "p1", "p2"))
	s.show(func(st *State) { st.Panes, st.Layout, st.Windows = one.Panes, one.Layout, one.Windows })
	s.settle()
	if w.windows.fold.Open() {
		t.Error("the switcher stayed with one window")
	}
}

// segLabels are the labels of seg's options.
func segLabels(seg *widget.Segmented) []string {
	var out []string
	for _, it := range seg.Items() {
		out = append(out, it.Label)
	}
	return out
}
