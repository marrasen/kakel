package view

import (
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/internal/sessiontest"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/vt"
)

// typeKeys types s as a keyboard does, a key at a time: the press,
// marked as typing, its text, and the release. A return is Enter.
func typeKeys(s string) {
	for _, r := range s {
		if r == '\r' {
			lastWindow.Input(gi.KeyPress{Key: gi.KeyEnter})
			lastWindow.Input(gi.KeyRelease{Key: gi.KeyEnter})
			continue
		}
		lastWindow.Input(gi.KeyPress{Key: gi.KeyA, Typed: true, Char: r})
		lastWindow.Input(gi.TextInput{Text: string(r)})
		lastWindow.Input(gi.KeyRelease{Key: gi.KeyA})
	}
}

// typedShell opens a terminal pane's shell as id, on a session that
// keeps what is typed.
func typedShell(t *testing.T, sh *screen.Shells, id string) *sessiontest.Typed {
	t.Helper()
	s := sessiontest.New()
	quiet := screen.Hooks{Output: func() {}, Title: func(string) {}, Exit: func() {}, Clipboard: func(string) {}}
	sh.Set(id, screen.Open(s, vt.DefaultPalette(), quiet))
	t.Cleanup(func() { _ = sh.Get(id).T.Close() })
	return s
}

// sent waits for s to have been sent want.
func sent(t *testing.T, s *sessiontest.Typed, want string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); s.Sent() != want; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the shell was sent %q, not %q", s.Sent(), want)
		}
		frames(1)
	}
}

// sentNothing gives s a while to be sent anything, and fails if it is.
func sentNothing(t *testing.T, s *sessiontest.Typed, what string) {
	t.Helper()
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		frames(1)
	}
	if got := s.Sent(); got != "" {
		t.Errorf("%s was sent %q", what, got)
	}
}

// A click into a terminal gives it the keyboard at once, before the
// program has heard of it: what is typed next goes there.
func TestAClickIntoATerminalGivesItTheKeyboard(t *testing.T) {
	win, sh, publish := windowStageOf(t, geom.Sz(900, 600))
	s := typedShell(t, sh, "p1")
	publish(app.State{Panes: []app.Pane{{ID: "p1", Title: "bash"}}, Layout: boxLayout(&app.Box{Pane: "p1"})})
	frames(2)
	if lastUI.Focused() != nil {
		t.Fatalf("with no pane in front, %T has the keyboard", lastUI.Focused())
	}
	at := geom.Pt(450, 300)
	lastWindow.Input(gi.PointerMove{Pos: at})
	lastWindow.Input(gi.PointerDown{Pos: at, Button: gi.ButtonPrimary, Clicks: 1})
	lastWindow.Input(gi.PointerUp{Pos: at, Button: gi.ButtonPrimary})
	if tm := win.terms["p1"]; tm == nil || lastUI.Focused() != tm {
		t.Fatalf("clicked into the terminal, the keyboard is with %T", lastUI.Focused())
	}
	typeKeys("ls\r")
	sent(t, s, "ls\r")
}

// Keys typed on a pane that takes no keyboard, as Settings, are not
// typed into a terminal switched to a moment later.
func TestKeysTypedOnSettingsDoNotReachATerminalSwitchedTo(t *testing.T) {
	_, sh, publish := windowStageOf(t, geom.Sz(900, 600))
	s := typedShell(t, sh, "p2")
	panes := []app.Pane{{ID: "p1", Title: "Settings", Kind: app.KindSettings}, {ID: "p2", Title: "beta"}}
	publish(app.State{Panes: panes, Layout: tabsLayout("p1", "p1", "p2"), Focus: "p1"})
	frames(2)
	typeKeys("y\r")
	frames(2)
	publish(app.State{Panes: panes, Layout: tabsLayout("p2", "p1", "p2"), Focus: "p2"})
	frames(4)
	sentNothing(t, s, "the terminal switched to")
}

// Keys typed while nothing has the keyboard reach no pane: not the one
// that had it, nor the one that comes to the front next.
func TestKeysTypedWhileNothingHasTheKeyboardReachNoPane(t *testing.T) {
	_, sh, publish := windowStageOf(t, geom.Sz(900, 600))
	first, second := typedShell(t, sh, "p1"), typedShell(t, sh, "p2")
	panes := []app.Pane{{ID: "p1", Title: "alpha"}, {ID: "p2", Title: "beta"}}
	publish(app.State{Panes: panes, Layout: tabsLayout("p1", "p1", "p2"), Focus: "p1"})
	frames(2)
	lastUI.Focus(nil)
	typeKeys("pwd\r")
	publish(app.State{Panes: panes, Layout: tabsLayout("p2", "p1", "p2"), Focus: "p2"})
	frames(4)
	sentNothing(t, second, "the pane switched to")
	sentNothing(t, first, "the pane left")
}

// Keys typed while nothing has the keyboard are not typed into the
// terminal that gets it after a dialog has been and gone.
func TestKeysTypedBeforeADialogReachNoPane(t *testing.T) {
	win, sh, publish := windowStageOf(t, geom.Sz(900, 600))
	s := typedShell(t, sh, "p1")
	st := app.State{Panes: []app.Pane{{ID: "p1", Title: "bash"}}, Layout: boxLayout(&app.Box{Pane: "p1"})}
	publish(st)
	frames(2)
	typeKeys("rm\r")
	win.launcherKeyDialog(lastUI)
	frames(20)
	lastWindow.Input(gi.KeyPress{Key: gi.KeyEscape})
	lastWindow.Input(gi.KeyRelease{Key: gi.KeyEscape})
	frames(20)
	st.Focus = "p1"
	publish(st)
	frames(4)
	if tm := win.terms["p1"]; tm == nil || lastUI.Focused() != tm {
		t.Fatalf("the dialog gone and the pane in front, the keyboard is with %T", lastUI.Focused())
	}
	sentNothing(t, s, "the terminal")
}

// pickTab clicks pane id's tab, as a person picks it, and draws no frame
// after: the pane comes to the front, not yet laid out.
func pickTab(t *testing.T, win *Window, id string) {
	t.Helper()
	r, ok := win.dock.TabRect(id)
	if !ok {
		t.Fatalf("no tab for %s", id)
	}
	at := r.Center()
	lastWindow.Input(gi.PointerMove{Pos: at})
	lastWindow.Input(gi.PointerDown{Pos: at, Button: gi.ButtonPrimary, Clicks: 1})
	lastWindow.Input(gi.PointerUp{Pos: at, Button: gi.ButtonPrimary})
}

// tabBehindMachines is a window with a terminal p1 behind the Machines pane p2,
// which is in front with the keyboard, and the terminal's session.
func tabBehindMachines(t *testing.T) (*Window, *sessiontest.Typed) {
	t.Helper()
	win, sh, publish := windowStageOf(t, geom.Sz(900, 600))
	s := typedShell(t, sh, "p1")
	panes := []app.Pane{{ID: "p1", Title: "alpha"}, {ID: "p2", Title: "Machines", Kind: app.KindServers}}
	publish(app.State{Panes: panes, Layout: tabsLayout("p2", "p1", "p2"), Focus: "p2"})
	frames(4)
	if lastUI.Focused() == nil {
		t.Fatal("the Machines pane in front has no keyboard")
	}
	return win, s
}

// A terminal whose tab is picked has the keyboard as soon as it is laid
// out, before the program says it is in front: a click into it that
// came before that frame, which reaches nothing, does not leave it
// without.
func TestAClickJustAfterATabIsPickedLeavesItTheKeyboard(t *testing.T) {
	win, s := tabBehindMachines(t)
	pickTab(t, win, "p1")
	at := geom.Pt(450, 300)
	lastWindow.Input(gi.PointerMove{Pos: at})
	lastWindow.Input(gi.PointerDown{Pos: at, Button: gi.ButtonPrimary, Clicks: 1})
	lastWindow.Input(gi.PointerUp{Pos: at, Button: gi.ButtonPrimary})
	frames(1)
	if tm := win.terms["p1"]; tm == nil || lastUI.Focused() != tm {
		t.Fatalf("the tab picked and clicked into, the keyboard is with %T", lastUI.Focused())
	}
	typeKeys("ls\r")
	sent(t, s, "ls\r")
}

// Keys typed as a tab is picked, before its terminal is laid out, reach
// that terminal.
func TestKeysTypedAsATabIsPickedReachIt(t *testing.T) {
	win, s := tabBehindMachines(t)
	pickTab(t, win, "p1")
	typeKeys("pwd\r")
	frames(2)
	sent(t, s, "pwd\r")
}
