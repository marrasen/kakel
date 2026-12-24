package app

import (
	"io"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/serve"
)

// What a window opened from afar must keep off this screen (#577).

// settleFor runs what a posts, settling after each as the run loop does,
// until ok or the time is up.
func settleFor(t *testing.T, a *app, what string, ok func() bool) {
	t.Helper()
	deadline := time.After(20 * time.Second)
	for !ok() {
		select {
		case f := <-a.events:
			f()
			a.settle()
		case <-time.After(10 * time.Millisecond):
			a.settle()
		case <-deadline:
			t.Fatalf("waited twenty seconds for %s", what)
		}
	}
}

// servedInTray is servedApp with no window left, only the tray, whose
// windows say whether they opened shown.
func servedInTray(t *testing.T) (a *app, win *serve.Window, n *notes, shown, hidden *int) {
	t.Helper()
	a, win = servedApp(t)
	n = &notes{}
	a.traySet = n.tray(&fakeTray{})
	a.publish()
	shown, hidden = new(int), new(int)
	a.openWindow = func(_ *gunim.Window, _ geom.Point, s geom.Size, _ *driver.Placement) (gunim.Client, *gunim.Window, error) {
		*shown++
		return gunimtest.New(t, s, nil).Client(), nil, nil
	}
	a.openHidden = func(_ *gunim.Window, _ geom.Point, s geom.Size, _ *driver.Placement) (gunim.Client, *gunim.Window, error) {
		*hidden++
		return gunimtest.New(t, s, nil).Client(), nil, nil
	}
	for _, w := range a.liveWins() {
		for _, p := range a.panesIn(w) {
			a.remove(p.ID)
		}
		a.letWindowGo(w)
	}
	a.settle()
	return a, win, n, shown, hidden
}

// openAsAgent runs open on its own goroutine, as a far kakel's call
// comes, with the run loop settling after each event.
func openAsAgent(t *testing.T, a *app, open func() (io.ReadWriteCloser, error)) io.ReadWriteCloser {
	t.Helper()
	done := make(chan struct{})
	var sess io.ReadWriteCloser
	var err error
	go func() {
		defer close(done)
		sess, err = open()
	}()
	settleFor(t, a, "the open", func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

// A terminal a far kakel opens with OpenOn (a command, a terminal on a
// machine it reaches through this one) or OpenIn (a pane of a layout)
// while kakel here is only in the tray must open unseen, as one opened
// with Open does. It is noted as opened for another kakel only in a
// second call to the program's goroutine, after the run loop has settled
// once with the pane in no window: rehome opens a window shown for it,
// on this screen, with what is typed in it (serving.go openOnHow).
func TestAWindowOpenedFromAfarByOpenOnOrOpenInStaysHidden(t *testing.T) {
	for _, how := range []string{"OpenOn", "OpenIn"} {
		t.Run(how, func(t *testing.T) {
			a, win, _, shown, hidden := servedInTray(t)
			openAsAgent(t, a, func() (io.ReadWriteCloser, error) {
				if how == "OpenOn" {
					return win.OpenOn("", "", "", 80, 24, func(serve.Attached) {})
				}
				return win.OpenIn("", "", "", 80, 24, func(serve.Attached) {})
			})
			settleFor(t, a, "the terminal in a window", func() bool {
				// The far kakel's call may be back before the terminal is placed here.
				if len(a.st.Panes) != 1 || a.opening != 0 {
					return false
				}
				w := a.ownerOf(a.st.Panes[0].ID)
				return w != nil && !w.gone
			})
			if w := a.ownerOf(a.st.Panes[0].ID); w.hidden == false || *shown != 0 {
				t.Fatalf("opened from afar in the tray, %d windows opened shown and %d hidden; its window %d hidden %v; shown windows %d", *shown, *hidden, w.id, w.hidden, len(a.shownWins()))
			}
		})
	}
}

// A window the user opens from the tray beside the hidden one, and then
// closes, leaves kakel in the tray as before. But the window that closed
// hands "in front" to the first window left, the hidden one
// (ownwindows.go windowLeft): from then on a notice, a question kakel
// asks, and what is opened with no window named go into the window that
// doesn't show here, where nobody sees them or can answer, though kakel
// is only in the tray.
func TestTheHiddenWindowNeverBecomesTheWindowInFront(t *testing.T) {
	a, _, _, _ := trayOnly(t)
	openedFromAfar(a, "far")
	waitFor(t, a, "the hidden window", func() bool { a.settle(); return len(a.hiddenWins()) == 1 })
	hidden := a.hiddenWins()[0]
	a.newWindow(func() {})
	waitFor(t, a, "a window shown", func() bool { return len(a.shownWins()) == 1 })
	a.closeWindow(a.shownWins()[0])
	a.settle()
	if len(a.shownWins()) != 0 || !a.inTray() {
		t.Fatalf("after closing it, %d windows show, in the tray %v", len(a.shownWins()), a.inTray())
	}
	if a.cur == hidden {
		t.Errorf("the hidden window is in front: what kakel says or asks next goes there")
	}
	a.notify("Something to read", "", "")
	if n := a.st.Notices[len(a.st.Notices)-1]; n.win == hidden.id {
		t.Errorf("a notice went into the hidden window, unseen")
	}
}

// A program in the hidden window that copies with OSC 52, as vim or tmux
// does for the far user, puts what it copied on this computer's
// clipboard and says so, naming the pane, in the window the user here has
// open: what is in the hidden window reaches this screen and this
// clipboard (app.go programCopied). notePanes keeps a program's own
// notices from a hidden window off this screen; this one isn't.
func TestACopyInTheHiddenWindowStaysOffThisScreen(t *testing.T) {
	a, _, _, _ := trayOnly(t)
	openedFromAfar(a, "far")
	waitFor(t, a, "the hidden window", func() bool { a.settle(); return len(a.hiddenWins()) == 1 })
	a.setPane("far", func(p *Pane) { p.Title = "vim payroll.txt" })
	a.newWindow(func() {})
	waitFor(t, a, "a window shown", func() bool { return len(a.shownWins()) == 1 })
	shown := a.shownWins()[0]
	before := len(a.st.Notices)
	a.programCopied("far", "the far user's secret line")
	for _, n := range a.st.Notices[before:] {
		if n.win == shown.id || n.Clipboard != "" {
			t.Fatalf("shown in the window here: %q %q, putting %q on this clipboard", n.Title, n.Body, n.Clipboard)
		}
	}
}

// The notice that a kakel opened a window here goes through popUp, which
// drops any pop-up less than two seconds after the last (programs.go
// toastGap), as when two of the user's kakels open windows here at once,
// or one opens just after another pop-up. sayHidden notes the kakel as
// said all the same, so the notice never comes: the screen here never
// says a window was opened (farwindows.go sayHidden).
func TestTheNoticeIsNotLostToAnotherPopUp(t *testing.T) {
	a, n, _, _ := trayOnly(t)
	a.toast("Another pop-up", "a moment ago")
	n.said = nil
	openedFromAfar(a, "far1")
	waitFor(t, a, "the hidden window", func() bool { a.settle(); return len(a.hiddenWins()) == 1 && len(a.panesIn(a.hiddenWins()[0])) == 1 })
	a.lastToast = a.lastToast.Add(-time.Minute)
	openedFromAfar(a, "far2")
	a.settle()
	if len(n.said) == 0 {
		t.Fatal("the tray never said that a window was opened here")
	}
}
