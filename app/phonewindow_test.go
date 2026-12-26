package app

import (
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/serve"
)

// What a phone opens goes in a window of its own here, hidden (#597).

// pixel is the phone of these tests, and pixelToo another the user called the same.
var (
	pixel    = serve.Phone{ID: "phone-1", Name: "pixel"}
	pixelToo = serve.Phone{ID: "phone-2", Name: "pixel"}
)

// phoneOpens is what a phone signed in as phone may open here, as serve hands it.
func phoneOpens(a *app, phone serve.Phone) serve.Opens {
	return a.serveConfig().ForClient(&serve.Client{Phone: phone})
}

// phoneOpen opens what open opens, as the phone's call comes, and waits until it is in a window here.
func phoneOpen(t *testing.T, a *app, open func() (io.ReadWriteCloser, error)) string {
	t.Helper()
	had := map[string]bool{}
	for _, p := range a.st.Panes {
		had[p.ID] = true
	}
	openAsAgent(t, a, open)
	id := ""
	settleFor(t, a, "the phone's terminal in a window", func() bool {
		for _, p := range a.st.Panes {
			if !had[p.ID] {
				id = p.ID
			}
		}
		w := a.ownerOf(id)
		return id != "" && a.opening == 0 && w != nil && !w.gone
	})
	return id
}

// openTerminalFor opens a terminal for phone with Open.
func openTerminalFor(t *testing.T, a *app, phone serve.Phone) string {
	t.Helper()
	return phoneOpen(t, a, func() (io.ReadWriteCloser, error) {
		sess, _, err := phoneOpens(a, phone).Open(80, 24)
		return sess, err
	})
}

// countWindows has a's windows open with gunimtest, counting those opened shown and hidden.
func countWindows(t *testing.T, a *app) (shown, hidden *int) {
	t.Helper()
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
	return shown, hidden
}

// With a window of kakel in front here, a terminal the phone opens goes in a window of its own, hidden and named after
// the phone, and the window in front keeps the front and the keyboard. Nothing rings and no notice shows. What the phone
// opens next, by Open, OpenOn or OpenIn, goes in the same window.
func TestWhatAPhoneOpensGoesInItsOwnHiddenWindow(t *testing.T) {
	a, win := servedApp(t)
	n := &notes{}
	a.traySet = n.tray(&fakeTray{})
	a.publish()
	shown, hidden := countWindows(t, a)
	front, focus := a.cur, a.st.Focus

	id := openTerminalFor(t, a, pixel)
	w := a.ownerOf(id)
	switch {
	case w == front || !w.hidden || *hidden != 1 || *shown != 0:
		t.Fatalf("it opened in window %d, hidden %v, after %d windows opened hidden and %d shown", w.id, w.hidden, *hidden, *shown)
	case w.phone != pixel || w.called != "pixel":
		t.Fatalf("its window is for %+v, called %q", w.phone, w.called)
	case a.cur != front || a.st.Focus != focus:
		t.Fatalf("the window in front is %d with %q, not %d with %q", a.cur.id, a.st.Focus, front.id, focus)
	case len(n.said) != 0 || w.bells != 0 || front.bells != 0:
		t.Fatalf("notices %q, bells %d and %d", n.said, w.bells, front.bells)
	}

	more := []string{
		phoneOpen(t, a, func() (io.ReadWriteCloser, error) { return pickOpen(phoneOpens(a, pixel).OpenOn("", "", "", 80, 24)) }),
		phoneOpen(t, a, func() (io.ReadWriteCloser, error) { return pickOpen(phoneOpens(a, pixel).OpenIn("", "", "", 80, 24)) }),
	}
	for _, id := range more {
		if a.ownerOf(id) != w {
			t.Fatalf("the phone's next terminal went in window %d, not its own %d", a.ownerOf(id).id, w.id)
		}
	}
	if *hidden != 1 || *shown != 0 || a.cur != front || len(n.said) != 0 {
		t.Fatalf("after the next, %d windows opened hidden and %d shown, in front %d, notices %q", *hidden, *shown, a.cur.id, n.said)
	}

	// The phone finds its terminals by the window they are in, and their titles: also another kakel of the user's
	// sees whose window they are in.
	a.publish()
	for _, o := range a.opens().Open {
		if want := slices.Contains(append(more, id), o.ID); (o.Phone == pixel.ID) != want {
			t.Errorf("%s says it is in the window of phone %q", o.ID, o.Phone)
		}
	}
	waitFor(t, a, "the client to hear", func() bool {
		return slices.ContainsFunc(win.Opens(), func(o serve.Open) bool { return o.ID == id && o.Phone == pixel.ID })
	})
}

// pickOpen is sess, err of an open, its Attached left out.
func pickOpen(sess io.ReadWriteCloser, _ serve.Attached, err error) (io.ReadWriteCloser, error) {
	return sess, err
}

// Each phone has a window of its own: two the user called the same are told apart by their windows' names.
func TestEachPhoneHasAWindowOfItsOwn(t *testing.T) {
	a, _ := servedApp(t)
	countWindows(t, a)
	one, two := a.ownerOf(openTerminalFor(t, a, pixel)), a.ownerOf(openTerminalFor(t, a, pixelToo))
	if one == two || one.phone != pixel || two.phone != pixelToo {
		t.Fatalf("the phones' windows are %d for %+v and %d for %+v", one.id, one.phone, two.id, two.phone)
	}
	if one.called != "pixel" || two.called != "pixel 2" {
		t.Fatalf("the windows are called %q and %q", one.called, two.called)
	}
}

// With no window of kakel shown, only the tray, the phone's window opens hidden as it does beside one, says nothing,
// and stays hidden also when the tray is gone a long while: the phone reaches what runs in it, and kakel's window
// opened again finds it.
func TestAPhonesWindowStaysHiddenWithNoWindowShown(t *testing.T) {
	a, _, n, shown, hidden := servedInTray(t)
	id := openTerminalFor(t, a, pixel)
	w := a.ownerOf(id)
	if !w.hidden || *shown != 0 || *hidden != 1 || len(n.said) != 0 || a.cur == w {
		t.Fatalf("hidden %v, opened shown %d and hidden %d, notices %q, in front %v", w.hidden, *shown, *hidden, n.said, a.cur == w)
	}
	a.leaveTray()
	a.settle()
	a.noTraySince = a.noTraySince.Add(-trayGrace)
	a.settle()
	if !w.hidden || w.gone {
		t.Fatalf("with no tray a while, the phone's window is hidden %v, gone %v", w.hidden, w.gone)
	}
}

// The phone's window is found as other hidden windows are, by the phone's name: in the tray's menu, and in the list
// of every pane, with nothing of what is in it.
func TestAPhonesWindowIsFoundByThePhonesName(t *testing.T) {
	a, _ := servedApp(t)
	countWindows(t, a)
	a.traySet = (&fakeTray{}).tray()
	id := openTerminalFor(t, a, pixel)
	w := a.ownerOf(id)
	a.setPane(id, func(p *Pane) { p.Title = "vim notes.txt" })
	if got := a.windowNames()[w.id].Name; got != "pixel" {
		t.Fatalf("the window is called %q", got)
	}
	for _, p := range a.allPanes() {
		if p.ID == id && (p.Title != "Hidden pane" || p.Note != "opened from pixel" || p.Window != w.id) {
			t.Fatalf("the phone's pane is listed as %+v", p)
		}
	}
	a.tray.was = ""
	a.showTray()
	items, actions := a.trayMenu(a.tray.gen + 1)
	i := slices.Index(titles(items), "Show pixel")
	if i < 0 {
		t.Fatalf("the tray's menu is %v", titles(items))
	}
	actions[items[i].ID]()
	if w.hidden || a.cur != w {
		t.Fatalf("shown from the tray, hidden %v, in front %v", w.hidden, a.cur == w)
	}
	if got := a.windowNames()[w.id].Name; got != "pixel" {
		t.Fatalf("shown, the window is called %q", got)
	}
	a.publish()
	if i := slices.IndexFunc(a.st.Panes, func(p Pane) bool { return p.ID == id }); !strings.HasPrefix(a.st.Panes[i].Note, "opened from pixel") {
		t.Fatalf("shown, the phone's pane says %q", a.st.Panes[i].Note)
	}
}

// Shown by the user here, the phone's window takes what the phone opens later as a tab, and comes in front of nothing:
// the window in front stays so, and in the phone's own window the keyboard stays where it was.
func TestAPhonesWindowShownIsNotRaisedByItsNextTerminal(t *testing.T) {
	a, _ := servedApp(t)
	countWindows(t, a)
	front := a.cur
	first := openTerminalFor(t, a, pixel)
	w := a.ownerOf(first)
	a.showHidden(w)
	if a.cur != w || w.hidden {
		t.Fatalf("shown, in front %v, hidden %v", a.cur == w, w.hidden)
	}

	// In front of the phone's window, the window the user went back to stays in front.
	a.front(front)
	next := openTerminalFor(t, a, pixel)
	if a.ownerOf(next) != w || a.cur != front || a.focusIn(w) != first {
		t.Fatalf("the next went in %d, in front %d, the phone's window has %q", a.ownerOf(next).id, a.cur.id, a.focusIn(w))
	}

	// The phone's window in front, its keyboard stays with the pane the user is in.
	a.front(w)
	a.st.Focus = first
	last := openTerminalFor(t, a, pixel)
	if a.ownerOf(last) != w || a.cur != w || a.st.Focus != first {
		t.Fatalf("the last went in %d, in front %d with %q", a.ownerOf(last).id, a.cur.id, a.st.Focus)
	}
}

// Closed here, the phone's window ends its terminals, as closing any window does. What the phone opens next has a
// window of its own again, hidden.
func TestAPhonesWindowClosedOpensAgainHidden(t *testing.T) {
	a, _ := servedApp(t)
	_, hidden := countWindows(t, a)
	id := openTerminalFor(t, a, pixel)
	w := a.ownerOf(id)
	a.showHidden(w)
	a.closeWindow(w)
	a.settle()
	if a.has(id) || !w.gone {
		t.Fatalf("closed, its terminal is open %v, the window gone %v", a.has(id), w.gone)
	}
	again := a.ownerOf(openTerminalFor(t, a, pixel))
	if again == w || !again.hidden || again.phone != pixel || *hidden != 2 || again.called != "pixel" {
		t.Fatalf("opened again in window %d, hidden %v, for %+v, called %q, after %d hidden", again.id, again.hidden, again.phone, again.called, *hidden)
	}
}

// A client of an older build, and any other than a phone, opens where it always did.
func TestWhatAnotherKakelOpensStaysOutOfThePhonesWindow(t *testing.T) {
	a, _ := servedApp(t)
	countWindows(t, a)
	phoned := a.ownerOf(openTerminalFor(t, a, pixel))
	id := openTerminalFor(t, a, serve.Phone{})
	if w := a.ownerOf(id); w == phoned || w != a.cur {
		t.Fatalf("another kakel's terminal went in window %d, the phone's is %d", w.id, phoned.id)
	}
	for _, o := range func() []serve.Open { a.publish(); return a.opens().Open }() {
		if o.ID == id && o.Phone != "" {
			t.Fatalf("another kakel's terminal says it is in the window of phone %q", o.Phone)
		}
	}
	if strings.Contains(a.windowNames()[a.cur.id].Name, "pixel") {
		t.Fatalf("the window in front is called %q", a.windowNames()[a.cur.id].Name)
	}
}
