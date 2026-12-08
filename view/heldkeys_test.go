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

// Keys typed into a window before it has given its first shell the
// keyboard, as kakel starts, reach the shell once it has.
func TestKeysTypedBeforeTheFirstShellReachIt(t *testing.T) {
	_, sh, publish := windowStageOf(t, geom.Sz(900, 600))
	publish(app.State{})
	frames(2)
	if lastUI.Focused() != nil {
		t.Fatalf("with no pane, %T has the keyboard", lastUI.Focused())
	}
	typeKeys("ls\r")
	s := typedShell(t, sh, "p1")
	publish(app.State{Panes: []app.Pane{{ID: "p1", Title: "bash"}}, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1"})
	frames(2)
	sent(t, s, "ls\r")
}

// Keys typed as a picked tab comes to the front, before the program has
// said it is in front and the window has given it the keyboard, reach
// its terminal: the pane that had the keyboard has left the screen with
// its tab, and nothing has it meanwhile.
func TestKeysTypedAsATabComesToTheFrontReachIt(t *testing.T) {
	_, sh, publish := windowStageOf(t, geom.Sz(900, 600))
	first, second := typedShell(t, sh, "p1"), typedShell(t, sh, "p2")
	panes := []app.Pane{{ID: "p1", Title: "alpha"}, {ID: "p2", Title: "beta"}}
	publish(app.State{Panes: panes, Layout: tabsLayout("p1", "p1", "p2"), Focus: "p1"})
	frames(2)
	// The tab picked here: what had the keyboard has gone with its tab.
	lastUI.Focus(nil)
	typeKeys("pwd\r")
	publish(app.State{Panes: panes, Layout: tabsLayout("p2", "p1", "p2"), Focus: "p2"})
	frames(2)
	sent(t, second, "pwd\r")
	if got := first.Sent(); got != "" {
		t.Errorf("the pane left was sent %q", got)
	}
}

// Keys held for a terminal are let go once they are old: typed long
// before any pane takes the keyboard, they are not typed into it.
func TestKeysHeldTooLongAreNotTyped(t *testing.T) {
	var h heldKeys
	long := time.Now().Add(-2 * heldFor)
	if !h.hold(gi.TextInput{Text: "x"}, long) {
		t.Fatal("typed text was not held")
	}
	if h.hold(gi.KeyPress{Key: gi.KeyTab}, time.Now()) || h.hold(gi.KeyPress{Key: gi.KeyF10}, time.Now()) {
		t.Fatal("Tab or F10 was held, which move the keyboard or open the menus")
	}
	if !h.hold(gi.TextInput{Text: "y"}, time.Now()) || len(h.keys) != 1 {
		t.Fatalf("held %v after an old key and a new one", h.keys)
	}
}
