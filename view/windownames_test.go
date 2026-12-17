package view

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/serve"
)

// namesState is a window here, a second, and one kept by the user's own kakel nine, the second and the kept called as
// said.
func namesState(second, kept string) app.State {
	st := withServers(app.State{Window: 1, Focus: "ps", Panes: []app.Pane{
		{ID: "t1", Title: "~/src/kakel", Kind: app.KindTerminal},
		{ID: "t2", Title: "htop", Kind: app.KindTerminal},
	}})
	st.AllPanes = []app.Pane{{ID: "ps", Kind: app.KindServers, Window: 1},
		{ID: "t1", Title: "~/src/kakel", Kind: app.KindTerminal, Window: 1},
		{ID: "t2", Title: "htop", Kind: app.KindTerminal, Window: 2}}
	st.Machines = []machines.Info{{ID: "nine", Name: "One of Nine", Since: time.Now().Add(-time.Hour)}}
	st.Windows = []app.RemoteWindow{{Name: "nine", Addr: "localhost:2222",
		Open: []serve.Open{{ID: "o2", Label: "marcusj@one-of-nine: ~/src", Cols: 80, Rows: 24}, {ID: "o3", Label: "tail -f build.log", Cols: 80, Rows: 24}},
		Windows: []app.ServerWindow{
			{Window: 3, Title: "Window 3", Renames: true, Tabs: []string{"o2"}},
			{Window: 4, Title: kept, Named: true, Renames: true, Tabs: []string{"o3"}},
		}}}
	st.WindowNames = map[int]app.WindowName{1: {Name: "Window 1"}, 2: {Name: second, Own: second != "Window 2"}}
	return st
}

// windowRow is the cards' row key, whole on screen.
func windowRow(t *testing.T, win *Window, key string) (*sideRow, geom.Rect) {
	t.Helper()
	r, ok := win.cards.row(widget.Key(key))
	if !ok {
		t.Fatalf("no row %s in %v", key, win.cards.keys())
	}
	box, ok := lastUI.Bounds(r)
	if !ok {
		t.Fatalf("the row %s is not on screen", key)
	}
	return r, box
}

const (
	keptRow  = "group:machine:nine:kept:nine:4"
	otherRow = "group:machine::here:2"
)

// F2 on a window's row asks for its name, and says where another window there has it. Enter asks the kakel that has
// the window.
func TestAWindowsRowRenamesIt(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	publish(namesState("Window 2", "build"))
	settle()
	r, _ := windowRow(t, win, keptRow)
	lastUI.Focus(r)
	frames(2)
	lastWindow.Input(gi.KeyPress{Key: gi.KeyF2})
	frames(20)
	drain()
	// The name there now is in the field, selected, so typing writes over it.
	lastWindow.Input(gi.TextInput{Text: "window 3"})
	lastWindow.Input(gi.KeyPress{Key: gi.KeyEnter})
	frames(3)
	if in := nextIntentOr(); in != nil {
		t.Fatalf("a name another window has sent %#v", in)
	}
	lastWindow.Input(gi.KeyPress{Key: gi.KeyA, Mods: gi.ModControl})
	lastWindow.Input(gi.TextInput{Text: "logs"})
	lastWindow.Input(gi.KeyPress{Key: gi.KeyEnter})
	frames(3)
	if in := nextIntentOr(); in != (app.RenameServerWindow{Machine: "nine", Window: 4, Name: "logs"}) {
		t.Fatalf("Enter sent %#v", in)
	}
}

// A right click on a window's row opens its menu where it was clicked, growing in, and Rename Window there asks for the
// name of a window here.
func TestAWindowsRowHasAMenu(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	publish(namesState("Window 2", "build"))
	settle()
	r, box := windowRow(t, win, otherRow)
	lastWindow.Input(gi.PointerDown{Pos: box.Center(), Button: gi.ButtonSecondary, Clicks: 1})
	lastWindow.Input(gi.PointerUp{Pos: box.Center(), Button: gi.ButtonSecondary})
	frames(20)
	if r.menu == nil || len(r.menu.Items()) != 2 || r.menu.Items()[1].Label != "Rename Window…" {
		t.Fatalf("a right click opened %+v", r.menu)
	}
	lastWindow.Input(gi.KeyPress{Key: gi.KeyEnd})
	lastWindow.Input(gi.KeyPress{Key: gi.KeyEnter})
	frames(20)
	drain()
	lastWindow.Input(gi.TextInput{Text: "ops"})
	lastWindow.Input(gi.KeyPress{Key: gi.KeyEnter})
	frames(3)
	if in := nextIntentOr(); in != (app.RenameWindow{Window: 2, Name: "ops"}) {
		t.Fatalf("Rename Window sent %#v", in)
	}
}

// A window renamed has its card's label in All Panes fade from the old name to the new.
func TestACardsLabelFadesToTheNewName(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	state := func(name string) app.State {
		st := app.State{Window: 1, Panes: []app.Pane{{ID: "p1", Title: "a", Kind: app.KindFileManager}},
			Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1"}
		st.Overview = []app.OverWindow{{ID: 1, Name: app.WindowName{Name: name, Own: true}, Stage: geom.Sz(900, 600), Size: geom.Sz(1100, 700),
			Tabs: []app.OverTab{{Group: 1, Pane: "p1", Box: &app.Box{Pane: "p1"}}}, Front: 1}}
		return st
	}
	publish(state("one"))
	win.openSwitcher(lastUI)
	settle()
	publish(state("two"))
	c := win.sw.cards[0]
	if c.name != "two" || c.renamed.Value() >= 1 {
		t.Fatalf("the card is called %q, %v of the way there", c.name, c.renamed.Value())
	}
	last := c.renamed.Value()
	for range 60 {
		frames(1)
		if v := min(c.renamed.Value(), 1); v < last-0.001 {
			t.Fatalf("the label went back, from %v to %v", last, v)
		} else {
			last = v
		}
	}
	if last < 0.99 {
		t.Fatalf("settled, the new name shows %v", last)
	}
}

// TestShotsWindowNames writes the Machines pane as a window is renamed, with KAKEL_SHOTS naming the folder.
func TestShotsWindowNames(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	win, _, publish := windowStageOf(t, geom.Sz(1000, 640))
	publish(namesState("Window 2", "build"))
	settle()
	r, box := windowRow(t, win, keptRow)
	lastWindow.Input(gi.PointerDown{Pos: box.Center(), Button: gi.ButtonSecondary, Clicks: 1})
	lastWindow.Input(gi.PointerUp{Pos: box.Center(), Button: gi.ButtonSecondary})
	frames(30)
	shot("names-menu")
	r.closeMenu(lastUI)
	frames(20)
	r.rename(win, lastUI)
	frames(6)
	shot("names-dialog-opening")
	settle()
	shot("names-dialog")
	lastWindow.Input(gi.KeyPress{Key: gi.KeyEscape})
	settle()
	publish(namesState("Window 2", "nightly"))
	for i := 1; i <= 4; i++ {
		shot("names-fading-" + strconv.Itoa(i))
		frames(3)
	}
	settle()
	shot("names-done")
}

// With no panes, the title bar says what the window is called: renamed, the old name fades out and the new one in,
// never from one to the other in a frame.
func TestTheTitleFadesToTheNewName(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	state := func(name string) app.State {
		return app.State{Window: 1, WindowNames: map[int]app.WindowName{1: {Name: name, Own: true}}}
	}
	publish(state("one"))
	settle()
	if win.bar.Title != "one" || win.tabs.titleFade.Value() < 0.99 {
		t.Fatalf("the title is %q, %v of the way in", win.bar.Title, win.tabs.titleFade.Value())
	}
	publish(state("two"))
	title, fade := win.bar.Title, win.tabs.titleFade.Value()
	for range 60 {
		frames(1)
		v := win.tabs.titleFade.Value()
		if win.bar.Title != title && (fade > 0.25 || v > 0.25) {
			t.Fatalf("the title became %q with the old at %v and the new at %v", win.bar.Title, fade, v)
		}
		if v-fade > 0.4 || fade-v > 0.4 {
			t.Fatalf("the title went from %v to %v in a frame", fade, v)
		}
		title, fade = win.bar.Title, v
	}
	if title != "two" || fade < 0.99 {
		t.Fatalf("at last the title is %q, %v of the way in", title, fade)
	}
}
