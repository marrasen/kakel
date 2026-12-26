package app

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/ui"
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
		{serve.WindowLayout{Window: 4, Mirror: true}, ServerWindow{Window: 4, Title: "Window 2", Mirror: true}},
	} {
		if got := calledThere(c.l, 2); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v is %+v, want %+v", c.l, got, c.want)
		}
	}
}

// startedAgain has a, whose window "build" b shows in win, be as a kakel that started again after its connection
// dropped: another run, its panes numbered from one again, with a window "other" of one tab first and then one called
// second with one tab, and returns the tab of each.
func startedAgain(t *testing.T, a, b *app, win *ownWin, second string) (other, build string) {
	t.Helper()
	for len(a.st.Panes) > 0 {
		a.remove(a.st.Panes[0].ID)
	}
	a.next = 0
	a.stayEmpty = false
	for range 2 {
		if err := a.open("", Placement{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range a.st.Panes {
		a.terminal(p.ID).Layout(ui.Size{Cols: 80, Rows: 24})
	}
	other, build = a.st.Panes[0].ID, a.st.Panes[1].ID
	first := a.ownerOf(other)
	a.handle(PaneToNewWindow{Pane: build})
	waitFor(t, a, "a second window there", func() bool { return len(a.liveWins()) == 2 && a.ownerOf(build) != first })
	if err := a.renameWindow(first.id, "other"); err != nil {
		t.Fatal(err)
	}
	if err := a.renameWindow(a.ownerOf(build).id, second); err != nil {
		t.Fatal(err)
	}
	a.publish()
	win.mirror.run = "an earlier run"
	return other, build
}

// checkBuildAlone fails unless win shows build's one tab, live, and a still has its two windows with one tab each,
// also after the tabs here change.
func checkBuildAlone(t *testing.T, a, b *app, win *ownWin, other, build string) {
	t.Helper()
	pumpPublished(t, a, b, "the window there shown here", func() bool {
		ps := b.panesIn(win)
		return win.mirror != nil && win.mirror.run != "an earlier run" && win.mirror.attaching == 0 && len(ps) == 1 &&
			!b.terminal(ps[0].ID).Exited() && slices.Equal(mirrorTabs(b, win), []string{build})
	})
	// Anything said there would have come by now
	for deadline := time.Now().Add(300 * time.Millisecond); time.Now().Before(deadline); {
		pumpPublished(t, a, b, "a while", func() bool { return true })
		select {
		case f := <-a.events:
			f()
		case f := <-b.events:
			f()
		case <-time.After(10 * time.Millisecond):
		}
	}
	if x, y := a.ownerOf(other), a.ownerOf(build); len(a.liveWins()) != 2 || x == y || x.called != "other" || y.called != "build" {
		t.Fatalf("there, %d windows are left", len(a.liveWins()))
	}
}

// After the kakel there started again, the panes here take the tabs of the window they were of, however late it is
// brought back, and no tab of another window; the window there keeps what it has.
func TestAWindowHereTakesItsOwnTabsAfterARestartThere(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(map[bool]string{false: "there", true: "late"}[late], func(t *testing.T) {
			slowRejoins(t)
			a, b, win, name := mirrored(t)
			a.handle(RenameWindow{Window: a.cur.id, Name: "build"})
			pumpPublished(t, a, b, "the name here", func() bool { return win.mirror.name == "build" })
			dropAll(a)
			pumpPublished(t, a, b, "its panes to wait", func() bool { return b.rejoins[name] != nil && len(b.rejoins[name].was) == 2 })
			called := "build"
			if late {
				called = "not yet"
			}
			other, build := startedAgain(t, a, b, win, called)
			b.rejoins[name].run = "an earlier run"
			b.tryRejoin(name, b.rejoins[name])
			if late {
				pumpPublished(t, a, b, "the window there waited for", func() bool { return b.rejoins[name].on != nil })
				if len(b.panesIn(win)) != 2 || !b.panesIn(win)[0].Reconnecting {
					t.Fatalf("waiting, the panes are %+v", b.panesIn(win))
				}
				a.handle(RenameWindow{Window: a.ownerOf(build).id, Name: "build"})
			}
			checkBuildAlone(t, a, b, win, other, build)
		})
	}
}

// Connected to by hand, once the tries were given up, to a kakel that started again, the window here shows the window
// there anew, and the panes that ended leave it.
func TestAWindowHereShowsItsWindowAnewConnectedByHandAfterARestart(t *testing.T) {
	slowRejoins(t)
	a, b, win, name := mirrored(t)
	a.handle(RenameWindow{Window: a.cur.id, Name: "build"})
	pumpPublished(t, a, b, "the name here", func() bool { return win.mirror.name == "build" })
	dropAll(a)
	pumpPublished(t, a, b, "its panes to wait", func() bool { return b.rejoins[name] != nil && len(b.rejoins[name].was) == 2 })
	again := b.rejoins[name].again
	b.giveUpRejoin(name)
	other, build := startedAgain(t, a, b, win, "build")
	if err := b.reachWindow(again, false, nil); err != nil {
		t.Fatal(err)
	}
	checkBuildAlone(t, a, b, win, other, build)
}

// Two windows of a layout with a long name are still called apart.
func TestALongNameKeepsRoomForItsNumber(t *testing.T) {
	a, _ := agentApp(t)
	long := strings.Repeat("a", mostWindowName)
	a.wins = []*ownWin{{id: 1, called: long}, {id: 2}}
	got := a.freeWindowName(a.wins[1], long)
	if got != CleanWindowName(got) || got == long || !strings.HasSuffix(got, " 2") {
		t.Fatalf("the second is called %q", got)
	}
}

// While the window there is waited for after a restart, nothing asked of the window here goes to the one that has its
// number now.
func TestNothingGoesToAnotherWindowWhileItsOwnIsAwaited(t *testing.T) {
	a, b, win, name := mirrored(t)
	a.handle(RenameWindow{Window: a.cur.id, Name: "other"})
	pumpPublished(t, a, b, "the name here", func() bool { return win.mirror.name == "other" })
	win.mirror.run, win.mirror.name = "an earlier run", "build"
	if err := b.renameOwnWindow(RenameWindow{Window: win.id, Name: "mine"}); err == nil || !strings.Contains(err.Error(), "started again") {
		t.Fatalf("renaming it gives %v", err)
	}
	if err := b.openThrough(name, "", command{}, "p99", "sh", Placement{Win: win.id}, nil); err == nil || win.mirror.opening != 0 {
		t.Fatalf("a tab opened in it gives %v, with %d on their way", err, win.mirror.opening)
	}
	if b.mirrorOf(name, a.cur.id) != nil {
		t.Fatal("it is taken for a window showing the other")
	}
}

// Connected to by hand, once the tries were given up, with the kakel there the same all along, the window here shows
// the window there again, whose tabs all stay in it.
func TestConnectingAgainLeavesTheWindowThereWhole(t *testing.T) {
	slowRejoins(t)
	a, b, win, name := mirrored(t)
	there := tabsThere(a)
	dropAll(a)
	pumpPublished(t, a, b, "its panes to wait", func() bool { return b.rejoins[name] != nil && len(b.rejoins[name].was) == 2 })
	again := b.rejoins[name].again
	b.giveUpRejoin(name)
	if err := b.reachWindow(again, false, nil); err != nil {
		t.Fatal(err)
	}
	pumpPublished(t, a, b, "both tabs shown again", func() bool {
		ps := b.panesIn(win)
		return b.machines.Get(name).Window != nil && len(ps) == 2 && slices.Equal(mirrorTabs(b, win), there) && !b.terminal(ps[0].ID).Exited() && !b.terminal(ps[1].ID).Exited()
	})
	settleBoth(a, b)
	if got := tabsThere(a); !slices.Equal(got, there) || len(a.liveWins()) != 1 {
		t.Fatalf("there, %v became %v in %d windows", there, got, len(a.liveWins()))
	}
}

// The panes here that ended as the kakel there started again leave with nothing said there: its tab in front stays.
func TestThePanesThatEndedLeaveTheFrontThereAsItIs(t *testing.T) {
	slowRejoins(t)
	a, b, win, name := mirrored(t)
	a.handle(RenameWindow{Window: a.cur.id, Name: "build"})
	if err := a.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	a.terminal(a.st.Panes[2].ID).Layout(ui.Size{Cols: 80, Rows: 24})
	pumpPublished(t, a, b, "three tabs here, the third in front", func() bool {
		return win.mirror.name == "build" && len(b.panesIn(win)) == 3 && win.mirror.attaching == 0 && b.focusIn(win) == b.panesIn(win)[2].ID
	})
	dropAll(a)
	pumpPublished(t, a, b, "its panes to wait", func() bool { return b.rejoins[name] != nil && len(b.rejoins[name].was) == 3 })
	a.remove(a.st.Panes[2].ID)
	first := a.st.Panes[0].ID
	a.handle(FocusPane{Pane: first})
	a.publish()
	b.rejoins[name].run, win.mirror.run = "an earlier run", "an earlier run"
	b.tryRejoin(name, b.rejoins[name])
	pumpPublished(t, a, b, "two tabs here", func() bool {
		return b.rejoins[name] == nil && len(b.panesIn(win)) == 2 && len(mirrorTabs(b, win)) == 2 && win.mirror.attaching == 0
	})
	settleBoth(a, b)
	for range 4 {
		pumpPublished(t, a, b, "a while", func() bool { return true })
		settleBoth(a, b)
	}
	if f := frontOf(a.layout.Window(a.cur.id).Root); f != first {
		t.Fatalf("in front there is %s, not %s", f, first)
	}
}

// Reconnect in a pane that ended, pressed as the kakel is connected to again, has its new shell shown once.
func TestAPaneStartedAgainInAWindowHereIsShownOnce(t *testing.T) {
	slowRejoins(t)
	a, b, win, name := mirrored(t)
	a.handle(RenameWindow{Window: a.cur.id, Name: "build"})
	pumpPublished(t, a, b, "the name here", func() bool { return win.mirror.name == "build" })
	dropAll(a)
	pumpPublished(t, a, b, "its panes to wait", func() bool { return b.rejoins[name] != nil && len(b.rejoins[name].was) == 2 })
	again := b.rejoins[name].again
	b.giveUpRejoin(name)
	_, build := startedAgain(t, a, b, win, "build")
	if err := b.reachWindow(again, false, nil); err != nil {
		t.Fatal(err)
	}
	pumpPublished(t, a, b, "connected", func() bool { return b.machines.Get(name).Window != nil })
	id := b.panesIn(win)[0].ID
	if err := b.startAgain(id); err != nil {
		t.Fatal(err)
	}
	pumpPublished(t, a, b, "the pane's new shell, and build's tab", func() bool {
		far := mirrorTabs(b, win)
		return b.has(id) && !b.terminal(id).Exited() && win.mirror.opening == 0 && win.mirror.attaching == 0 && slices.Contains(far, build)
	})
	for range 4 {
		settleBoth(a, b)
		pumpPublished(t, a, b, "a while", func() bool { return true })
	}
	far := mirrorTabs(b, win)
	slices.Sort(far)
	if len(far) != 2 || far[0] == far[1] || slices.Contains(far, "") {
		t.Fatalf("the window here shows %q there", far)
	}
}
