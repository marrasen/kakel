package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
)

// notes records what the tray's icon says.
type notes struct{ said []string }

func (n *notes) tray(f *fakeTray) Tray {
	t := f.tray()
	t.Notify = func(title, body string) error {
		n.said = append(n.said, title+"\n"+body)
		return nil
	}
	return t
}

// trayOnly is an app in the tray with no window left, whose windows open
// with what open and hide say, each counted.
func trayOnly(t *testing.T) (a *app, n *notes, shown, hidden *int) {
	t.Helper()
	a, one, two := twoWindowApp(t)
	n = &notes{}
	a.traySet = n.tray(&fakeTray{})
	a.publish()
	shown, hidden = new(int), new(int)
	a.openWindow = func(_ *gunim.Window, _ geom.Point, s geom.Size, _ *driver.Placement) (gunim.Client, *gunim.Window, error) {
		*shown++
		return gunimtest.New(t, s, nil).Client(), nil, nil
	}
	a.openHidden = func(from *gunim.Window, _ geom.Point, s geom.Size, _ *driver.Placement) (gunim.Client, *gunim.Window, error) {
		if from != nil {
			t.Error("a hidden window opened from another window")
		}
		*hidden++
		return gunimtest.New(t, s, nil).Client(), nil, nil
	}
	for _, w := range []*ownWin{one, two} {
		for _, p := range a.panesIn(w) {
			a.remove(p.ID)
		}
		a.letWindowGo(w)
	}
	return a, n, shown, hidden
}

// openedFromAfar adds pane id as one opened for another kakel, in no window yet,
// as openFrom does in the tray.
func openedFromAfar(a *app, id string) {
	a.noteOpenedFor(id, nil)
	a.addPane(Pane{ID: id, Kind: KindFileManager}, nil, Placement{})
}

// A window another kakel opens while kakel is only in the tray opens
// unseen, and the tray says once which kakel opened it, naming nothing in
// it; what that kakel opens next goes in the same window, with no more
// notices.
func TestAWindowOpenedFromAfarInTheTrayStaysHidden(t *testing.T) {
	said := logged(t)
	a, n, shown, hidden := trayOnly(t)
	openedFromAfar(a, "far1")
	waitFor(t, a, "a window for it", func() bool { a.settle(); w := a.ownerOf("far1"); return w != nil && !w.gone })
	w := a.ownerOf("far1")
	if !w.hidden || *hidden != 1 || *shown != 0 {
		t.Fatalf("hidden %v, opened hidden %d and shown %d", w.hidden, *hidden, *shown)
	}
	if a.cur == w {
		t.Fatal("the hidden window is the window in front, where notices and questions go")
	}
	if len(n.said) != 1 || !strings.HasPrefix(n.said[0], "Another kakel of yours opened a window here\n") {
		t.Fatalf("the tray said %q", n.said)
	}
	if !strings.Contains(said.String(), "Another kakel of yours opened a window here") {
		t.Fatal("the Window Log doesn't say it")
	}
	a.lastToast = a.lastToast.AddDate(0, 0, -1)
	openedFromAfar(a, "far2")
	a.settle()
	if a.ownerOf("far2") != w || *hidden != 1 || *shown != 0 || len(n.said) != 1 {
		t.Fatalf("the next went in window %v, opened hidden %d and shown %d, notices %q", a.ownerOf("far2"), *hidden, *shown, n.said)
	}
	if got := a.windowNames()[w.id].Name; got != "Hidden window from Another kakel of yours" {
		t.Fatalf("the window is called %q", got)
	}
}

// With a window of kakel shown here, what another kakel opens opens there,
// as it always did.
func TestAWindowOpenedFromAfarShowsBesideAWindowShown(t *testing.T) {
	a, one, _ := twoWindowApp(t)
	n := &notes{}
	a.traySet = n.tray(&fakeTray{})
	a.front(one)
	openedFromAfar(a, "far")
	a.settle()
	if a.ownerOf("far") != one || len(a.hiddenWins()) != 0 || len(n.said) != 0 {
		t.Fatalf("it opened in %v, hidden windows %d, notices %q", a.ownerOf("far"), len(a.hiddenWins()), n.said)
	}
}

// What the user opens from the tray opens in a window shown, not in the
// hidden one, which the tray's menu shows; and the hidden window never
// keeps where it is, which it never chose.
func TestTheTrayShowsTheHiddenWindow(t *testing.T) {
	a, _, shown, _ := trayOnly(t)
	a.settings = mustSettings(t)
	asked := 0
	a.placed = func(*ownWin) (driver.Placement, bool) {
		asked++
		return driver.Placement{Bounds: geom.Rect{Max: geom.Pt(300, 200)}}, true
	}
	openedFromAfar(a, "far")
	waitFor(t, a, "the hidden window", func() bool { a.settle(); return len(a.hiddenWins()) == 1 })
	w := a.hiddenWins()[0]
	a.keepPlaces()
	a.keepPlaceOf(w)
	if asked != 0 {
		t.Fatalf("where the hidden window is was kept %d times", asked)
	}
	a.toTray(func() {})
	waitFor(t, a, "a window shown", func() bool { return len(a.shownWins()) == 1 })
	if *shown != 1 || !w.hidden || a.cur == w {
		t.Fatalf("opened %d shown, the hidden one hidden %v, in front %v", *shown, w.hidden, a.cur == w)
	}
	a.tray.was = ""
	a.showTray()
	items, actions := a.trayMenu(a.tray.gen + 1)
	i := slices.Index(titles(items), "Show Hidden window from Another kakel of yours")
	if i < 0 {
		t.Fatalf("the tray's menu is %v", titles(items))
	}
	actions[items[i].ID]()
	if w.hidden || a.cur != w {
		t.Fatalf("shown from the tray, hidden %v, in front %v", w.hidden, a.cur == w)
	}
}

// A click on the hidden window's name in Machines shows it.
func TestShowWindowShowsTheHiddenWindow(t *testing.T) {
	a, _, _, _ := trayOnly(t)
	openedFromAfar(a, "far")
	waitFor(t, a, "the hidden window", func() bool { a.settle(); return len(a.hiddenWins()) == 1 })
	w := a.hiddenWins()[0]
	a.handle(ShowWindow{Window: w.id})
	if w.hidden || a.cur != w {
		t.Fatalf("hidden %v, in front %v", w.hidden, a.cur == w)
	}
}

// Without a tray to find it in, the hidden window shows once no other
// does, so nothing runs on in it unseen.
func TestWithNoTrayTheHiddenWindowShows(t *testing.T) {
	a, _, _, _ := trayOnly(t)
	openedFromAfar(a, "far")
	waitFor(t, a, "the hidden window", func() bool { a.settle(); return len(a.hiddenWins()) == 1 })
	w := a.hiddenWins()[0]
	a.leaveTray()
	a.settle()
	if w.hidden || w.gone {
		t.Fatalf("with no tray, hidden %v, gone %v", w.hidden, w.gone)
	}
}

// Its panes all closed, as by the kakel that opened them, the hidden
// window goes, and kakel stays in the tray.
func TestTheHiddenWindowGoesWithItsPanes(t *testing.T) {
	a, _, _, _ := trayOnly(t)
	openedFromAfar(a, "far")
	waitFor(t, a, "the hidden window", func() bool { a.settle(); return len(a.hiddenWins()) == 1 })
	w := a.hiddenWins()[0]
	a.remove("far")
	a.settle()
	if !w.gone || a.gone {
		t.Fatalf("the hidden window gone %v, kakel gone %v", w.gone, a.gone)
	}
}

// Quit kakel on the tray asks about what is open in the hidden window,
// as about any other, in a window shown.
func TestQuitAsksAboutTheHiddenWindow(t *testing.T) {
	a, _, shown, _ := trayOnly(t)
	openedFromAfar(a, "far")
	waitFor(t, a, "the hidden window", func() bool { a.settle(); return len(a.hiddenWins()) == 1 })
	if got := a.whatIsOpen(); len(got) == 0 {
		t.Fatal("nothing is said to be open")
	}
	a.toTray(a.askToQuit)
	waitFor(t, a, "the question", func() bool { return len(a.st.Asks) > 0 })
	q := a.st.Asks[len(a.st.Asks)-1]
	if w := a.winByID(q.win); w == nil || w.hidden || *shown != 1 {
		t.Fatalf("asked in window %v, %d opened shown", w, *shown)
	}
}

// kakel -serve has no screen: what another kakel opens there is never
// hidden, and nothing is said of it.
func TestKakelServeHidesNothing(t *testing.T) {
	a, n, _, hidden := trayOnly(t)
	a.opts.serve.on = true
	openedFromAfar(a, "far")
	waitFor(t, a, "a window for it", func() bool { a.settle(); w := a.ownerOf("far"); return w != nil && !w.gone })
	if *hidden != 0 || a.ownerOf("far").hidden || len(n.said) != 0 {
		t.Fatalf("opened hidden %d, notices %q", *hidden, n.said)
	}
}

// Without a tray, closing the last window shown asks as Exit does, though
// a hidden window is open: closed, nothing would be left to find it by.
func TestTheLastShownWindowAsksBesideAHiddenOne(t *testing.T) {
	a, _, _, _ := trayOnly(t)
	openedFromAfar(a, "far")
	waitFor(t, a, "the hidden window", func() bool { a.settle(); return len(a.hiddenWins()) == 1 })
	a.newWindow(func() {})
	waitFor(t, a, "a window shown", func() bool { return len(a.shownWins()) == 1 })
	a.traySet = (&fakeTray{err: gunim.ErrNoTray}).tray()
	a.leaveTray()
	a.closeWindow(a.shownWins()[0])
	waitFor(t, a, "the question", func() bool { return len(a.st.Asks) > 0 })
	if q := a.st.Asks[len(a.st.Asks)-1]; q.Title != "Exit kakel?" {
		t.Fatalf("closing the last window shown asked %q", q.Title)
	}
}
