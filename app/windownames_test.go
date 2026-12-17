package app

import (
	"reflect"
	"strings"
	"testing"

	"github.com/marrasen/kakel/serve"
)

// theirs is the window Window of the kakel b is connected to, as b's card has it.
func theirs(b *app, window int) ServerWindow {
	for _, rw := range b.st.Windows {
		for _, sw := range rw.Windows {
			if sw.Window == window {
				return sw
			}
		}
	}
	return ServerWindow{}
}

// A window renamed from another of the user's kakels is called that on both, and goes back to its own name for "".
func TestAWindowIsRenamedFromAnotherKakel(t *testing.T) {
	a, b, win, name := mirrored(t)
	id := a.cur.id
	was := theirs(b, id)
	if was.Title != a.cur.called || was.Title == "" || was.Named || !was.Renames {
		t.Fatalf("before, the card has %+v for the window called %q", was, a.cur.called)
	}
	b.handle(RenameServerWindow{Machine: name, Window: id, Name: "  Build\nbox "})
	pumpPublished(t, a, b, "the new name on both", func() bool {
		return a.cur.called == "Build box" && theirs(b, id).Title == "Build box" && theirs(b, id).Named
	})
	if n := b.windowNames()[win.id]; n.Name != b.machines.Name(name)+": Build box" || !n.Mirror || n.Window != id {
		t.Fatalf("the window here that shows it is called %+v", n)
	}
	// From the window here that shows it
	b.handle(RenameWindow{Window: win.id})
	pumpPublished(t, a, b, "its own name back", func() bool {
		sw := theirs(b, id)
		return sw.Title == was.Title && !sw.Named
	})
}

// A name another window there has is refused, as is renaming one that is gone, and said.
func TestANameTakenThereIsRefused(t *testing.T) {
	a, b, _, name := mirrored(t)
	a.handle(PaneToNewWindow{Pane: a.st.Panes[1].ID})
	waitFor(t, a, "a second window", func() bool { return len(a.liveWins()) == 2 })
	first, second := a.liveWins()[0], a.liveWins()[1]
	a.handle(RenameWindow{Window: second.id, Name: "logs"})
	pumpPublished(t, a, b, "the second window's name", func() bool { return theirs(b, second.id).Title == "logs" })
	if err := b.renameServerWindow(RenameServerWindow{Machine: name, Window: first.id, Name: "LOGS"}); err == nil || !strings.Contains(err.Error(), "logs") {
		t.Fatalf("a name taken there gives %v", err)
	}
	if err := a.renameWindow(first.id, "Logs"); err == nil {
		t.Fatal("the kakel there took a name twice")
	}
	if err := b.renameServerWindow(RenameServerWindow{Machine: name, Window: 99, Name: "x"}); err == nil {
		t.Fatal("a window that is gone was renamed")
	}
}

// Windows nobody named are numbered, no two the same, and two from one layout are told apart.
func TestNoTwoWindowsAreCalledTheSame(t *testing.T) {
	a, _ := agentApp(t)
	w := func(id int) *ownWin { return &ownWin{id: id} }
	a.wins = []*ownWin{w(1), w(2), w(3)}
	a.wins[0].name = "Window 2"
	a.nameWindows()
	seen := map[string]bool{}
	for _, w := range a.wins {
		k := strings.ToLower(w.called)
		if w.called == "" || seen[k] {
			t.Fatalf("window %d is called %q", w.id, w.called)
		}
		seen[k] = true
	}
	was := a.wins[2].called
	a.wins = a.wins[1:]
	a.nameWindows()
	if a.wins[1].called != was {
		t.Fatalf("with another window gone, %q became %q", was, a.wins[1].called)
	}
	if got := CleanWindowName(strings.Repeat("å", 200)); len([]rune(got)) != mostWindowName {
		t.Fatalf("a long name is cut to %d letters", len([]rune(got)))
	}
}

// What a guest hears of a window is its layout's name, and never the one its user gave it.
func TestAGuestHearsNoGivenName(t *testing.T) {
	a, _ := agentApp(t)
	a.handle(RenameWindow{Window: a.cur.id, Name: "Salaries"})
	l := a.servedLayout()[0]
	if l.Title != "Salaries" || l.Name != "Salaries" || l.GuestTitle != "" {
		t.Fatalf("the window is told as %+v", l)
	}
}

// The kakel there started again, and its windows have other numbers: the window here follows the one it showed, by
// its name, and no other.
func TestAWindowHereFindsItsWindowByNameAfterARestartThere(t *testing.T) {
	a, b, win, name := mirrored(t)
	a.handle(RenameWindow{Window: a.cur.id, Name: "build"})
	pumpPublished(t, a, b, "the name here", func() bool { return win.mirror.name == "build" })
	sw := b.machines.Get(name).Window
	if sw.Serve.Run() == "" {
		t.Fatal("that kakel does not say which run it is")
	}
	// As after a restart: another run, and the number some other window's.
	win.mirror.run, win.mirror.window = "before", 99
	b.syncMirror(win)
	if m := win.mirror; m == nil || m.window != a.cur.id || m.run != sw.Serve.Run() {
		t.Fatalf("the window here shows %+v", m)
	}
	// Not there yet, it waits.
	win.mirror.run, win.mirror.window, win.mirror.name = "before", a.cur.id, "gone"
	if _, ok, wait := b.mirrored(win, sw); ok || !wait {
		t.Fatalf("a window not brought back yet: there %v, waiting %v", ok, wait)
	}
	if len(b.panesIn(win)) != 2 {
		t.Fatal("waiting, the window here let its tabs go")
	}
}

// A kakel too old to name its windows has them called by their place, and offers no rename of them, nor does one of a
// window that shows another kakel's.
func TestWhatAWindowThereIsCalled(t *testing.T) {
	for _, c := range []struct {
		l    serve.WindowLayout
		want ServerWindow
	}{
		{serve.WindowLayout{Window: 4}, ServerWindow{Window: 4, Title: "Window 2"}},
		{serve.WindowLayout{Window: 4, Title: "ops"}, ServerWindow{Window: 4, Title: "ops", Named: true}},
		{serve.WindowLayout{Window: 4, Name: "Window 4"}, ServerWindow{Window: 4, Title: "Window 4", Renames: true}},
		{serve.WindowLayout{Window: 4, Name: "b", Title: "b"}, ServerWindow{Window: 4, Title: "b", Named: true, Renames: true}},
		{serve.WindowLayout{Window: 4, Mirror: true}, ServerWindow{Window: 4, Title: "Window 2"}},
	} {
		if got := calledThere(c.l, 2); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v is %+v, want %+v", c.l, got, c.want)
		}
	}
}
