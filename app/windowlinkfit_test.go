package app

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/marrasen/gunim/geom"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/termview"
	"github.com/marrasen/kakel/ui"
)

// laid gives pane id's terminal the room the window has for it.
func (r *linkRig) laid(id string, cols, rows int) {
	r.t.Helper()
	t := r.a.terminal(id)
	if t == nil {
		r.t.Fatalf("no terminal %s", id)
	}
	t.Layout(ui.Size{Cols: cols, Rows: rows})
}

// sizeOf is pane id's terminal's size, and whether somebody else has it.
func (r *linkRig) sizeOf(id string) (ui.Size, bool) {
	t := r.a.terminal(id)
	return t.Size(), t.Held()
}

// at waits for pane id to be cols by rows, held or not.
func (r *linkRig) at(id string, cols, rows int, held bool) {
	r.t.Helper()
	r.until("the size of "+id, func() bool {
		size, h := r.sizeOf(id)
		return size == ui.Size{Cols: cols, Rows: rows} && h == held
	})
}

// The guest's page sets a terminal's size only while the share says so,
// and the window's size is back as it stops.
func TestAGuestsPageSetsTheSizeOnlyWhileItMay(t *testing.T) {
	r := newLinkRig(t)
	r.laid("p1", 90, 25)
	l := r.share(true)
	v := r.visit(l.Link)
	v.in(l.ID, true)
	v.state("the window", func(st guestconn.State) bool { return len(st.Panes) == 3 && !st.GuestSizes })
	p, err := v.open("p1")
	if err != nil {
		t.Fatal(err)
	}
	v.s.Shown([]string{"p1"})
	p.Fit(100, 30)
	// Typed after it: once that is there, the size has been looked at.
	_, _ = p.Write([]byte("after"))
	r.until("what was typed after", func() bool { return strings.Contains(r.progs["p1"].sent(), "after") })
	if size, held := r.sizeOf("p1"); held || size != (ui.Size{Cols: 90, Rows: 25}) {
		t.Fatalf("sized for the window, the terminal is %v, held %v", size, held)
	}

	r.do(SetLinkSize{ID: l.ID, ForGuest: true})
	v.state("the guest sets the size", func(st guestconn.State) bool { return st.GuestSizes })
	p.Fit(100, 30)
	r.at("p1", 100, 30, true)
	if got := r.only().Sizes; !slices.Equal(got, []string{"p1"}) {
		t.Errorf("the share says it sizes %v", got)
	}
	v.state("the pane's new size", func(st guestconn.State) bool {
		return slices.ContainsFunc(st.Panes, func(p guestconn.Pane) bool { return p.ID == "p1" && p.Cols == 100 && p.Rows == 30 })
	})
	if size, held := r.sizeOf("p2"); held && size == (ui.Size{Cols: 100, Rows: 30}) {
		t.Error("a pane the guest did not size was sized")
	}

	r.do(SetLinkSize{ID: l.ID})
	if size, held := r.sizeOf("p1"); held || size != (ui.Size{Cols: 90, Rows: 25}) {
		t.Errorf("back to the window's size, the terminal is %v, held %v", size, held)
	}
	if got := r.only().Sizes; len(got) != 0 {
		t.Errorf("the share says it sizes %v", got)
	}

	// A size of a cell is no smaller than the window gives one.
	r.do(SetLinkSize{ID: l.ID, ForGuest: true})
	v.state("the guest sets the size again", func(st guestconn.State) bool { return st.GuestSizes })
	p.Fit(1, 1)
	r.at("p1", termview.LeastCols, termview.LeastRows, true)
}

// A guest that says no size, leaves, or whose share is stopped, gives the
// terminals the window's sizes again.
func TestTheWindowsSizesComeBack(t *testing.T) {
	for _, how := range []string{"no size", "leaves", "stopped"} {
		t.Run(how, func(t *testing.T) {
			r := newLinkRig(t)
			r.laid("p1", 90, 25)
			r.do(ShareWindow{Window: r.one.id, Name: "Anna", CanType: true, ForGuest: true, Relay: RelayPick{URL: r.url}})
			r.until("the link", func() bool { return len(r.a.windowLinks()) == 1 && r.only().Stands == LinkWaiting })
			l := r.only()
			v := r.visit(l.Link)
			v.in(l.ID, true)
			v.state("the guest sets the size", func(st guestconn.State) bool { return st.GuestSizes })
			p, err := v.open("p1")
			if err != nil {
				t.Fatal(err)
			}
			v.s.Shown([]string{"p1"})
			p.Fit(110, 35)
			r.at("p1", 110, 35, true)
			switch how {
			case "no size":
				p.Fit(0, 0)
			case "leaves":
				go v.s.Leave()
			case "stopped":
				r.do(StopLink{ID: l.ID})
			}
			r.at("p1", 90, 25, false)
		})
	}
}

// Two guests who size one terminal have it the smaller of the two, each
// way, and the other's alone once one stops.
func TestTwoGuestsHaveTheSmallerSize(t *testing.T) {
	r := newLinkRig(t)
	r.laid("p1", 90, 25)
	first, second := r.share(true), r.share(true)
	a, b := r.visit(first.Link), r.visit(second.Link)
	a.in(first.ID, true)
	b.in(second.ID, true)
	for _, l := range []WindowLink{first, second} {
		r.do(SetLinkSize{ID: l.ID, ForGuest: true})
	}
	a.state("the first sets the size", func(st guestconn.State) bool { return st.GuestSizes })
	b.state("the second sets the size", func(st guestconn.State) bool { return st.GuestSizes })
	pa, err := a.open("p1")
	if err != nil {
		t.Fatal(err)
	}
	pb, err := b.open("p1")
	if err != nil {
		t.Fatal(err)
	}
	a.s.Shown([]string{"p1"})
	b.s.Shown([]string{"p1"})
	pa.Fit(120, 30)
	pb.Fit(80, 40)
	r.at("p1", 80, 30, true)
	r.do(StopLink{ID: second.ID})
	r.at("p1", 120, 30, true)
}

// Whose size the terminals have is offered next as it was chosen last.
func TestTheNextShareIsSizedAsTheLast(t *testing.T) {
	r := newLinkRig(t)
	if r.a.linkSetup().ForGuest {
		t.Fatal("at first the guest sets the size")
	}
	r.do(ShareWindow{Window: r.one.id, Name: "Anna", CanType: true, ForGuest: true, Relay: RelayPick{URL: r.url}})
	if !r.a.linkSetup().ForGuest {
		t.Error("a share sized for the guest is not offered again")
	}
	if err := r.a.setLinkSetup(SetLinkSetup{Name: "Anna", Relay: RelayPick{URL: r.url}}); err != nil || r.a.linkSetup().ForGuest {
		t.Errorf("set back, it is %+v: %v", r.a.linkSetup(), err)
	}
}

// A terminal another kakel watches has that kakel's size, the guest is told
// so, and the guest's size comes back as it stops watching.
func TestAWatchedTerminalKeepsItsWatchersSize(t *testing.T) {
	r := newLinkRig(t)
	r.laid("p1", 90, 25)
	r.do(ShareWindow{Window: r.one.id, Name: "Anna", CanType: true, ForGuest: true, Relay: RelayPick{URL: r.url}})
	r.until("the link", func() bool { return len(r.a.windowLinks()) == 1 && r.only().Stands == LinkWaiting })
	l := r.only()
	v := r.visit(l.Link)
	v.in(l.ID, true)
	p, err := v.open("p1")
	if err != nil {
		t.Fatal(err)
	}
	v.s.Shown([]string{"p1"})
	p.Fit(110, 35)
	r.at("p1", 110, 35, true)
	hostSized := func(st guestconn.State) bool {
		i := slices.IndexFunc(st.Panes, func(p guestconn.Pane) bool { return p.ID == "p1" })
		return i >= 0 && st.Panes[i].HostSized
	}
	if hostSized(v.s.View().State) {
		t.Error("a terminal at the guest's size is said to be at the host's")
	}
	w, err := r.a.watchPane(r.a.terminal("p1"), 60, 20, true)
	if err != nil {
		t.Fatal(err)
	}
	// As a watcher comes from the program's own goroutine.
	r.a.publish()
	r.at("p1", 60, 20, true)
	v.state("the guest told it has the host's size", hostSized)
	if got := r.only().Sizes; len(got) != 0 {
		t.Errorf("the share says it sizes %v", got)
	}
	_ = w.Close()
	r.at("p1", 110, 35, true)
	v.state("the guest told it has its size again", func(st guestconn.State) bool { return !hostSized(st) })
}

// A guest's page makes a terminal no larger than some times its room in
// the window, or than a laptop's page where that room is small, so the
// host can read what it runs; and as the pane is made smaller here, the
// terminal is too.
func TestAGuestsPageMakesATerminalNoLargerThanTheWindowShows(t *testing.T) {
	r := newLinkRig(t)
	r.laid("p1", 100, 30)
	l := r.share(true)
	v := r.visit(l.Link)
	v.in(l.ID, true)
	r.do(SetLinkSize{ID: l.ID, ForGuest: true})
	v.state("the guest sets the size", func(st guestconn.State) bool { return st.GuestSizes })
	p1, err := v.open("p1")
	if err != nil {
		t.Fatal(err)
	}
	v.s.Shown([]string{"p1"})
	p1.Fit(190, 80)
	r.at("p1", 190, 80, true)

	r.laid("p1", 40, 10)
	r.a.overviewIn(r.one, StageSized{At: geom.Rc(0, 30, 400, 200), Window: geom.Sz(400, 230), Dock: geom.Sz(400, 200), Cell: geom.Sz(10, 20)})
	least := guestMost(ui.Size{})
	r.at("p1", least.Cols, least.Rows, true)
}

// However many terminals a guest's page sets, and however narrow and tall
// or wide and short, all of them hold no more history than a few times
// what they hold at this window's sizes: a history is kept at the
// terminal's width.
func TestGuestsPagesHoldNoMoreThanAFewTimesTheWindows(t *testing.T) {
	r := newLinkRig(t)
	want := map[string]fitted{}
	for i := range 12 {
		id := "m" + strconv.Itoa(i)
		r.terminal(id, id)
		r.laid(id, 80, 24)
		c := guestconn.Cells{Cols: 400, Rows: 3}
		if i%2 == 1 {
			c = guestconn.Cells{Cols: 20, Rows: 200}
		}
		want[id] = fitted{Cells: c}
	}
	r.a.guestMemory(want)
	held, own := 0, 0
	for _, f := range want {
		held += f.Cols * (f.Rows + guestKept)
		own += 80 * (24 + guestKept)
	}
	if held > guestMemoryTimes*own {
		t.Errorf("the guest's terminals hold %d cells, more than %d times the window's %d", held, guestMemoryTimes, own)
	}
	if f := want["m1"]; f.Rows != 200 {
		t.Errorf("a narrow terminal was made %v", f.Cells)
	}
}
