package app

import (
	"log"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/ui"
)

// opensWindows has a open its windows as test windows.
func opensWindows(t *testing.T, a *app) {
	a.openWindow = func(_ *gunim.Window, _ geom.Point, s geom.Size, _ *driver.Placement) (gunim.Client, *gunim.Window, error) {
		w := gunimtest.New(t, s, nil)
		return w.Client(), w, nil
	}
}

// pumpPublished runs a's and b's events, each publishing after, as the program does, until ok.
func pumpPublished(t *testing.T, a, b *app, what string, ok func() bool) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		a.publish()
		b.publish()
		if ok() {
			return
		}
		select {
		case f := <-a.events:
			f()
		case f := <-b.events:
			f()
		case <-time.After(10 * time.Millisecond):
		case <-deadline:
			t.Fatalf("waited ten seconds for %s", what)
		}
	}
}

// mirrored is a served window, a, with two terminals as tabs of its window, and b, connected to it, showing that
// window in a window of its own. It returns b's window and the machine a is to b.
func mirrored(t *testing.T) (a, b *app, win *ownWin, name machines.ID) {
	t.Helper()
	a, b = connectedWindows(t)
	opensWindows(t, a)
	opensWindows(t, b)
	if err := a.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	// Laid out, as a window lays its terminals out, they keep a size when nobody holds it
	for _, p := range a.st.Panes {
		a.terminal(p.ID).Layout(ui.Size{Cols: 80, Rows: 24})
	}
	name = b.st.Windows[0].Name
	// The window's layout comes apart from the list of what is open, and the card offers its windows from it.
	pumpPublished(t, a, b, "both of a's tabs listed, and its window", func() bool {
		return len(b.machines.Get(name).Window.Serve.Opens()) == 2 && len(b.st.Windows[0].Windows) > 0
	})
	wins := b.st.Windows[0].Windows
	if len(wins) != 1 || wins[0].Window != a.cur.id {
		t.Fatalf("the card offers the windows %+v", wins)
	}
	b.handle(OpenServerWindow{Machine: name, Window: wins[0].Window})
	pumpPublished(t, a, b, "the window shown here", func() bool {
		win = b.mirrorOf(name, a.cur.id)
		return win != nil && len(b.panesIn(win)) == 2 && win.mirror.attaching == 0
	})
	return a, b, win, name
}

// mirrorTabs are the panes there that the window here shows, by their IDs there, in its first group's order.
func mirrorTabs(b *app, win *ownWin) []string {
	sw := b.machines.Get(win.mirror.machine).Window
	theirs := b.boundOf(sw)
	var out []string
	walkItems(b.layout.Window(win.id).Root, func(id string) { out = append(out, theirs[id]) })
	return out
}

// tabsThere are the panes in a's first window, in order.
func tabsThere(a *app) []string {
	var out []string
	walkItems(a.layout.Window(a.wins[0].id).Root, func(id string) { out = append(out, id) })
	return out
}

// Open Window lists the kakel's windows, and opens the one picked here, arranged as it is there.
func TestAWindowThereOpensHereAsItIs(t *testing.T) {
	a, b, win, name := mirrored(t)
	if got, want := mirrorTabs(b, win), tabsThere(a); !slices.Equal(got, want) {
		t.Fatalf("the window here shows %v, there %v", got, want)
	}
	if st := b.stateFor(win, b.st); st.MirrorOf != b.machines.Name(name) {
		t.Fatalf("the window says it shows %q", st.MirrorOf)
	}
	// Asked again, the same window comes forward
	b.handle(OpenServerWindow{Machine: name, Window: a.wins[0].id})
	pumpPublished(t, a, b, "nothing more", func() bool { return true })
	n := 0
	for _, w := range b.wins {
		if w.mirror != nil {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d windows here show it", n)
	}
}

// A tab moved there moves here, and one moved here moves there.
func TestAChangeOnEitherSideShowsOnTheOther(t *testing.T) {
	a, b, win, _ := mirrored(t)
	there := tabsThere(a)
	a.moveTab(there[1], dock.Target{At: there[0], Side: dock.Into, Index: 0})
	want := []string{there[1], there[0]}
	pumpPublished(t, a, b, "the move shown here", func() bool {
		return slices.Equal(mirrorTabs(b, win), want)
	})

	here := b.panesOf(win)
	b.moveTab(here[1], dock.Target{At: here[0], Side: dock.Right})
	pumpPublished(t, a, b, "the split made there", func() bool {
		root := a.layout.Window(a.cur.id).Root
		return root != nil && root.Kind == dock.Row
	})
	if got := mirrorTabs(b, win); !slices.Equal(got, tabsThere(a)) {
		t.Fatalf("here %v, there %v", got, tabsThere(a))
	}
}

// A new tab in the window here opens a terminal in the window there.
func TestANewTabHereOpensThere(t *testing.T) {
	a, b, win, _ := mirrored(t)
	g := firstGroup(b.layout.Window(win.id).Root)
	b.front(win)
	b.handle(NewTab{Group: g.ID})
	pumpPublished(t, a, b, "the tab there and here, in the same order", func() bool {
		return len(tabsThere(a)) == 3 && slices.Equal(mirrorTabs(b, win), tabsThere(a))
	})
}

// Closing the window here leaves the window there as it is.
func TestClosingTheWindowHereLeavesItThere(t *testing.T) {
	a, b, win, _ := mirrored(t)
	there := tabsThere(a)
	for _, p := range b.panesIn(win) {
		b.remove(p.ID)
	}
	win.mirror = nil
	b.letWindowGo(win)
	pumpPublished(t, a, b, "a while", func() bool { return true })
	settleBoth(a, b)
	a.publish()
	if got := tabsThere(a); !slices.Equal(got, there) {
		t.Fatalf("there, %v became %v", there, got)
	}
}

// A pane of the kakel's dragged out of the window here leaves the window there for one of its own, its shell
// running; one of this computer's dragged in stays here only.
func TestDraggingAcrossTheEdge(t *testing.T) {
	a, b, win, name := mirrored(t)
	main := b.wins[0]
	if main == win {
		t.Fatal("the window shown is the first")
	}
	out := b.panesOf(win)[1]
	far := b.boundOf(b.machines.Get(name).Window)[out]
	if err := b.open("", Placement{Win: main.id}); err != nil {
		t.Fatal(err)
	}
	b.moveToWindow(out, main)
	pumpPublished(t, a, b, "the pane in a window of its own there", func() bool {
		w := a.ownerOf(far)
		return w != nil && w != a.wins[0] && len(tabsThere(a)) == 1
	})
	if !a.has(far) || b.ownerOf(out) != main {
		t.Fatalf("dragged out, it is open there %v, and here in %v", a.has(far), b.ownerOf(out))
	}

	local := ""
	for _, p := range b.panesIn(main) {
		if p.Machine == "" {
			local = p.ID
		}
	}
	b.moveToWindow(local, win)
	pumpPublished(t, a, b, "the local pane in the window here", func() bool { return b.ownerOf(local) == win })
	settleBoth(a, b)
	pumpPublished(t, a, b, "it stays here only", func() bool { return true })
	if len(tabsThere(a)) != 1 || b.ownerOf(local) != win {
		t.Fatalf("there %v, and the pane here in %v", tabsThere(a), b.ownerOf(local))
	}
}

// A second computer that opens the window sees the same tabs.
func TestASecondComputerSeesTheSameTabs(t *testing.T) {
	a, b, win, name := mirrored(t)
	c, cw, _ := secondComputer(t, a, b.machines.Get(name).Window.KeyFile)
	if got, want := mirrorTabs(c, cw), mirrorTabs(b, win); !slices.Equal(got, want) {
		t.Fatalf("the second shows %v, the first %v", got, want)
	}
}

// secondComputer is c, another kakel connected to a with the key in keyFile, showing a's first window in cw, and a's
// machine name to c.
func secondComputer(t *testing.T, a *app, keyFile string) (c *app, cw *ownWin, name machines.ID) {
	t.Helper()
	c = newApp(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), screen.NewShells())
	c.ctx = t.Context()
	t.Cleanup(func() {
		for _, name := range c.machines.Windows() {
			_ = c.disconnectWindow(name)
		}
		for len(c.st.Panes) > 0 {
			c.remove(c.st.Panes[0].ID)
		}
	})
	opensWindows(t, c)
	c.handle(ConnectWindow{Addr: a.st.Serving.Addr, KeyFile: keyFile})
	// Its host key is asked about unless the first kakel's trust is shared
	pumpPublished(t, a, c, "connected", func() bool {
		if len(c.st.Asks) > 0 {
			c.handle(AskAnswered{ID: c.st.Asks[0].ID, Yes: true})
		}
		return len(c.st.Windows) == 1 && len(c.st.Windows[0].Windows) == 1
	})
	name = c.st.Windows[0].Name
	c.handle(OpenServerWindow{Machine: name, Window: a.wins[0].id})
	pumpPublished(t, a, c, "the window shown on the second", func() bool {
		cw = c.mirrorOf(name, a.wins[0].id)
		return cw != nil && len(c.panesIn(cw)) == 2 && cw.mirror.attaching == 0
	})
	return c, cw, name
}

// pumpAll is pumpPublished for any number of kakels.
func pumpAll(t *testing.T, what string, ok func() bool, apps ...*app) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		for _, x := range apps {
			x.publish()
		}
		if ok() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("waited ten seconds for %s", what)
		}
		ran := false
		for _, x := range apps {
			select {
			case f := <-x.events:
				f()
				ran = true
			default:
			}
		}
		if !ran {
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// Close Tab in a window showing one there closes the tab there too, ending its shell.
func TestClosingATabHereEndsItsShellThere(t *testing.T) {
	a, b, win, name := mirrored(t)
	gone := b.panesOf(win)[1]
	far := b.boundOf(b.machines.Get(name).Window)[gone]
	b.handle(ClosePane{Pane: gone})
	pumpPublished(t, a, b, "the tab closed on both", func() bool { return !a.has(far) && !b.has(gone) })
	if got, there := mirrorTabs(b, win), tabsThere(a); len(got) != 1 || !slices.Equal(got, there) {
		t.Fatalf("here %v, there %v", got, there)
	}
}

// A tab closed in one window showing one there closes in every other showing it.
func TestATabClosedClosesOnEveryComputer(t *testing.T) {
	a, b, win, name := mirrored(t)
	c, cw, _ := secondComputer(t, a, b.machines.Get(name).Window.KeyFile)
	gone := b.panesOf(win)[1]
	far := b.boundOf(b.machines.Get(name).Window)[gone]
	b.handle(ClosePane{Pane: gone})
	pumpAll(t, "the tab closed everywhere", func() bool {
		return !a.has(far) && !b.has(gone) && len(c.panesIn(cw)) == 1
	}, a, b, c)
}

// Close Tab on a tab running a program asks first, and leaves it on a no.
func TestClosingATabRunningAProgramAsksFirst(t *testing.T) {
	a, b, win, name := mirrored(t)
	id := b.panesOf(win)[1]
	far := b.boundOf(b.machines.Get(name).Window)[id]
	a.terminal(far).Paste(`printf '\033[?1049h'; sleep 60` + "\n")
	pumpPublished(t, a, b, "the program running here", func() bool { return b.terminal(id).RunningAProgram() })
	b.handle(ClosePane{Pane: id})
	pumpPublished(t, a, b, "the question", func() bool { return len(b.st.Asks) == 1 })
	b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: false})
	pumpPublished(t, a, b, "a while", func() bool { return len(b.st.Asks) == 0 })
	settleBoth(a, b)
	if !a.has(far) || !b.has(id) {
		t.Fatalf("said no, the tab is there %v and here %v", a.has(far), b.has(id))
	}
	b.handle(ClosePane{Pane: id})
	pumpPublished(t, a, b, "the question again", func() bool { return len(b.st.Asks) == 1 })
	b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true})
	pumpPublished(t, a, b, "the tab closed on both", func() bool { return !a.has(far) && !b.has(id) })
}

// Close Pane on a pane there shown in another window here leaves its shell running.
func TestClosingAPaneElsewhereLeavesItsShell(t *testing.T) {
	a, b, win, name := mirrored(t)
	main := b.wins[0]
	out := b.panesOf(win)[1]
	far := b.boundOf(b.machines.Get(name).Window)[out]
	b.moveToWindow(out, main)
	pumpPublished(t, a, b, "the pane out of the window there", func() bool { return len(tabsThere(a)) == 1 })
	b.handle(ClosePane{Pane: out})
	pumpPublished(t, a, b, "the pane closed here", func() bool { return !b.has(out) })
	settleBoth(a, b)
	if !a.has(far) {
		t.Fatal("its shell ended there")
	}
}

// A tab that could not be closed there says why, in the Window Log too.
func TestATabThatCouldNotCloseSaysSo(t *testing.T) {
	a, b, win, name := mirrored(t)
	id := b.panesOf(win)[1]
	far := b.boundOf(b.machines.Get(name).Window)[id]
	var said syncBuffer
	log.SetOutput(&said)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	// Gone there, and not heard of here yet
	a.remove(far)
	b.handle(ClosePane{Pane: id})
	pumpPublished(t, a, b, "the failure said", func() bool {
		return slices.ContainsFunc(b.st.Notices, func(n Notice) bool { return strings.HasPrefix(n.Title, "Couldn't close the tab on ") })
	})
	if !strings.Contains(said.String(), "Couldn't close the tab on ") {
		t.Fatalf("the Window Log does not say so: %s", said.String())
	}
}

// A tab moved to a window of this computer's while the question was open closes here only on Yes, its shell running
// on there.
func TestATabMovedOutWhileAskedLeavesItsShell(t *testing.T) {
	a, b, win, name := mirrored(t)
	id := b.panesOf(win)[1]
	far := b.boundOf(b.machines.Get(name).Window)[id]
	a.terminal(far).Paste(`printf '\033[?1049h'; sleep 60` + "\n")
	pumpPublished(t, a, b, "the program running here", func() bool { return b.terminal(id).RunningAProgram() })
	b.handle(ClosePane{Pane: id})
	pumpPublished(t, a, b, "the question", func() bool { return len(b.st.Asks) == 1 })
	b.moveToWindow(id, b.wins[0])
	pumpPublished(t, a, b, "the pane out of the window there", func() bool { return len(tabsThere(a)) == 1 })
	b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true})
	pumpPublished(t, a, b, "the pane closed here", func() bool { return !b.has(id) })
	settleBoth(a, b)
	if !a.has(far) {
		t.Fatal("its shell ended there")
	}
}

// Closing a tab twice before the first close is done closes it once, and says nothing went wrong.
func TestATabClosedTwiceClosesOnce(t *testing.T) {
	a, b, win, name := mirrored(t)
	id := b.panesOf(win)[1]
	far := b.boundOf(b.machines.Get(name).Window)[id]
	b.handle(ClosePane{Pane: id})
	b.handle(ClosePane{Pane: id})
	pumpPublished(t, a, b, "the tab closed on both", func() bool { return !a.has(far) && !b.has(id) })
	settleBoth(a, b)
	if len(b.st.Notices) != 0 {
		t.Fatalf("closing twice says %+v", b.st.Notices)
	}
}

// Closing a tab while the connection is being made again keeps the tab, and says to try again.
func TestATabClosedWhileReconnectingStays(t *testing.T) {
	a, b, win, name := mirrored(t)
	id := b.panesOf(win)[1]
	far := b.boundOf(b.machines.Get(name).Window)[id]
	b.rejoins[name] = &rejoin{}
	b.handle(ClosePane{Pane: id})
	delete(b.rejoins, name)
	if !slices.ContainsFunc(b.st.Notices, func(n Notice) bool { return strings.HasPrefix(n.Title, "Couldn't close the tab on ") }) {
		t.Fatalf("nothing said: %+v", b.st.Notices)
	}
	settleBoth(a, b)
	if !b.has(id) || !a.has(far) {
		t.Fatalf("the tab is here %v and there %v", b.has(id), a.has(far))
	}
}

// Closing a tab once the connection has gone for good closes it here only.
func TestATabClosedOnceDisconnectedClosesHere(t *testing.T) {
	a, b, win, name := mirrored(t)
	id := b.panesOf(win)[1]
	sw := b.machines.Get(name).Window
	far := b.boundOf(sw)[id]
	sw.Leaving = true
	b.windowGone(name, sw, nil)
	if !b.has(id) {
		t.Skip("the window's panes went with the connection")
	}
	b.handle(ClosePane{Pane: id})
	if b.has(id) {
		t.Fatalf("the tab stays, and says %+v", b.st.Notices)
	}
	if !a.has(far) {
		t.Fatal("its shell ended there")
	}
}

// A tab there whose shell runs on a third computer is not closed, and says so.
func TestATabOfAThirdComputerIsNotEnded(t *testing.T) {
	a, b, win, name := mirrored(t)
	id := b.panesOf(win)[1]
	far := b.boundOf(b.machines.Get(name).Window)[id]
	for i := range a.st.Panes {
		if a.st.Panes[i].ID == far {
			a.st.Panes[i].Joined = "a share"
		}
	}
	b.handle(ClosePane{Pane: id})
	pumpPublished(t, a, b, "the failure said", func() bool {
		return slices.ContainsFunc(b.st.Notices, func(n Notice) bool { return strings.HasPrefix(n.Title, "Couldn't close the tab on ") })
	})
	if !a.has(far) || !b.has(id) {
		t.Fatalf("the tab is there %v and here %v", a.has(far), b.has(id))
	}
}

// A window that stops showing the one there while a new tab opens in it does not fall over when the tab arrives.
func TestAWindowNoLongerShownWhileATabOpens(t *testing.T) {
	a, b, win, _ := mirrored(t)
	g := firstGroup(b.layout.Window(win.id).Root)
	b.front(win)
	b.handle(NewTab{Group: g.ID})
	b.unmirror(win, "the test says so")
	pumpPublished(t, a, b, "the tab open there", func() bool { return len(tabsThere(a)) == 3 })
	pumpPublished(t, a, b, "the tab open here", func() bool { return len(b.panesIn(win)) == 3 })
}

// A change heard from there keeps the groups here as they were, so the dock moves their tabs rather than making
// them again.
func TestAChangeThereKeepsTheGroupsHere(t *testing.T) {
	a, b, win, _ := mirrored(t)
	was := firstGroup(b.layout.Window(win.id).Root).ID
	there := tabsThere(a)
	a.moveTab(there[1], dock.Target{At: there[0], Side: dock.Into, Index: 0})
	want := []string{there[1], there[0]}
	pumpPublished(t, a, b, "the move shown here", func() bool { return slices.Equal(mirrorTabs(b, win), want) })
	if now := firstGroup(b.layout.Window(win.id).Root).ID; now != was {
		t.Fatalf("the group was %s, and is %s", was, now)
	}
}

// A tab opened there that the other kakel did not know of yet stays as that kakel arranges the window.
func TestATabTheOtherDidNotKnowStays(t *testing.T) {
	a, _, _, _ := mirrored(t)
	there := tabsThere(a)
	if err := a.open("", Placement{Win: a.wins[0].id}); err != nil {
		t.Fatal(err)
	}
	root := &serve.Node{Kind: serve.NodeGroup, Front: there[1], Kids: []*serve.Node{{ID: there[1], Kind: serve.NodeItem}, {ID: there[0], Kind: serve.NodeItem}}}
	if err := a.arrangeWindow(a.wins[0].id, root, there, "t1"); err != nil {
		t.Fatal(err)
	}
	// It stays beside the tab it followed
	if got := tabsThere(a); len(got) != 3 || got[0] != there[1] || got[2] != there[0] {
		t.Fatalf("arranged, the window has %v", got)
	}
}

// A tab taken out of a window and named in it again before its own window opens stays in it.
func TestATabNamedAgainStays(t *testing.T) {
	a, b, _, _ := mirrored(t)
	there := tabsThere(a)
	win := a.wins[0]
	one := &serve.Node{Kind: serve.NodeGroup, Front: there[0], Kids: []*serve.Node{{ID: there[0], Kind: serve.NodeItem}}}
	if err := a.arrangeWindow(win.id, one, there, "t1"); err != nil {
		t.Fatal(err)
	}
	both := &serve.Node{Kind: serve.NodeGroup, Front: there[0], Kids: []*serve.Node{{ID: there[0], Kind: serve.NodeItem}, {ID: there[1], Kind: serve.NodeItem}}}
	if err := a.arrangeWindow(win.id, both, there, "t2"); err != nil {
		t.Fatal(err)
	}
	pumpPublished(t, a, b, "the window opened for it, and let go", func() bool { return a.opening == 0 })
	settleBoth(a, b)
	if got := tabsThere(a); !slices.Equal(got, there) || a.ownerOf(there[1]) != win {
		t.Fatalf("the window has %v", got)
	}
}

// A tab picked here is the one in front there.
func TestATabPickedHereIsPickedThere(t *testing.T) {
	a, b, win, name := mirrored(t)
	theirs := b.boundOf(b.machines.Get(name).Window)
	for _, id := range b.panesOf(win) {
		b.front(win)
		b.handle(FocusPane{Pane: id})
		pumpPublished(t, a, b, "the tab picked in front there", func() bool {
			return frontOf(a.layout.Window(a.wins[0].id).Root) == theirs[id]
		})
	}
}

// A pane of this computer's in a split of its own in the window stays there as the window there changes.
func TestALocalSplitStaysAsTheWindowThereChanges(t *testing.T) {
	a, b, win, _ := mirrored(t)
	here := b.panesOf(win)
	if err := b.open("", Placement{Win: win.id}); err != nil {
		t.Fatal(err)
	}
	local := ""
	for _, p := range b.panesIn(win) {
		if p.Machine == "" {
			local = p.ID
		}
	}
	b.moveTab(local, dock.Target{At: here[0], Side: dock.Right})
	split := func() bool {
		g := groupHolding(b.layout.Window(win.id).Root, local)
		return g != nil && len(g.Kids) == 1 && b.layout.Window(win.id).Root.Kind == dock.Row
	}
	pumpPublished(t, a, b, "the pane split beside the tabs", split)
	there := tabsThere(a)
	a.moveTab(there[1], dock.Target{At: there[0], Side: dock.Into, Index: 0})
	pumpPublished(t, a, b, "the move shown here", func() bool {
		got := mirrorTabs(b, win)
		return len(got) == 3 && got[0] == there[1]
	})
	if !split() {
		t.Fatalf("the pane here is no longer in a split of its own: %+v", b.layout.Window(win.id).Root)
	}
}

// A pane of this computer's split below one of the window's tabs stays below that tab as the window there changes.
func TestALocalSplitStaysBesideItsTab(t *testing.T) {
	a, b, win, _ := mirrored(t)
	here := b.panesOf(win)
	b.moveTab(here[1], dock.Target{At: here[0], Side: dock.Right})
	pumpPublished(t, a, b, "the split made there", func() bool { return a.layout.Window(a.wins[0].id).Root.Kind == dock.Row })
	if err := b.open("", Placement{Win: win.id}); err != nil {
		t.Fatal(err)
	}
	local := ""
	for _, p := range b.panesIn(win) {
		if p.Machine == "" {
			local = p.ID
		}
	}
	b.moveTab(local, dock.Target{At: here[1], Side: dock.Bottom})
	below := func() bool {
		root := b.layout.Window(win.id).Root
		for _, k := range root.Kids {
			if k.Kind == dock.Column && holdsPane(k, local) && holdsPane(k, here[1]) && !holdsPane(k, here[0]) {
				return true
			}
		}
		return false
	}
	pumpPublished(t, a, b, "the pane below the tab", below)
	g := a.layout.GroupOf(tabsThere(a)[0])
	if err := a.open("", Placement{Win: a.wins[0].id, Group: g.ID}); err != nil {
		t.Fatal(err)
	}
	pumpPublished(t, a, b, "the new tab shown here", func() bool { return len(mirrorTabs(b, win)) == 4 })
	if !below() {
		t.Fatalf("the pane here moved: %s", dumpDock(b.layout.Window(win.id).Root))
	}
}

// dumpDock is n as text, for a failure to say.
func dumpDock(n *dock.Node) string {
	if n == nil {
		return "nil"
	}
	if n.Kind == dock.Item {
		return n.ID
	}
	out := string(n.Kind) + "["
	for i, k := range n.Kids {
		if i > 0 {
			out += " "
		}
		out += dumpDock(k)
	}
	return out + "]"
}

// A tab dragged out while a new one opens in the window leaves the window there, and stays where it was dragged.
func TestDraggingOutWhileATabOpens(t *testing.T) {
	a, b, win, name := mirrored(t)
	main := b.wins[0]
	out := b.panesOf(win)[1]
	far := b.boundOf(b.machines.Get(name).Window)[out]
	if err := b.open("", Placement{Win: main.id}); err != nil {
		t.Fatal(err)
	}
	g := firstGroup(b.layout.Window(win.id).Root)
	b.front(win)
	b.handle(NewTab{Group: g.ID})
	if win.mirror.opening == 0 {
		t.Fatal("the new tab is not opening")
	}
	b.moveToWindow(out, main)
	b.publish()
	pumpPublished(t, a, b, "the new tab here, and the one dragged out gone there", func() bool {
		return len(b.panesIn(win)) == 2 && win.mirror.opening == 0 && len(tabsThere(a)) == 2 && !slices.Contains(tabsThere(a), far)
	})
	settleBoth(a, b)
	pumpPublished(t, a, b, "a while", func() bool { return true })
	if b.ownerOf(out) != main || slices.Contains(tabsThere(a), far) || !a.has(far) {
		t.Fatalf("dragged out, it is here in %v, and there %v", b.ownerOf(out), tabsThere(a))
	}
}

// A tab of this computer's among the window's tabs, in a split, stays a tab there as the window there changes.
func TestALocalTabInASplitStaysATab(t *testing.T) {
	a, b, win, _ := mirrored(t)
	here := b.panesOf(win)
	b.moveTab(here[1], dock.Target{At: here[0], Side: dock.Right})
	pumpPublished(t, a, b, "the split made there", func() bool { return a.layout.Window(a.wins[0].id).Root.Kind == dock.Row })
	g := b.layout.GroupOf(here[0])
	if err := b.open("", Placement{Win: win.id, Group: g.ID}); err != nil {
		t.Fatal(err)
	}
	local := ""
	for _, p := range b.panesIn(win) {
		if p.Machine == "" {
			local = p.ID
		}
	}
	together := func() bool {
		g := groupHolding(b.layout.Window(win.id).Root, local)
		return g != nil && slices.ContainsFunc(g.Kids, func(k *dock.Node) bool { return k.ID == here[0] })
	}
	pumpPublished(t, a, b, "the tab among the window's", together)
	there := a.layout.GroupOf(tabsThere(a)[1])
	if err := a.open("", Placement{Win: a.wins[0].id, Group: there.ID}); err != nil {
		t.Fatal(err)
	}
	pumpPublished(t, a, b, "the new tab shown here", func() bool { return len(mirrorTabs(b, win)) == 4 })
	settleBoth(a, b)
	if !together() {
		t.Fatalf("the tab here moved: %s", dumpDock(b.layout.Window(win.id).Root))
	}
}

// The card lists the tabs of each window kept there, and the panes here that show them.
func TestTheCardListsWhatEachWindowThereHolds(t *testing.T) {
	a, b, win, name := mirrored(t)
	var sw ServerWindow
	pumpPublished(t, a, b, "both tabs shown here listed", func() bool {
		rw := b.st.Windows[0]
		if rw.Name != name || len(rw.Windows) != 1 {
			return false
		}
		sw = rw.Windows[0]
		return len(sw.Panes) == 2
	})
	if want := tabsThere(a); !slices.Equal(sw.Tabs, want) {
		t.Fatalf("the window lists the tabs %v, there it holds %v", sw.Tabs, want)
	}
	here := b.panesIn(win)
	for _, p := range sw.Panes {
		if !slices.ContainsFunc(here, func(h Pane) bool { return h.ID == p }) {
			t.Fatalf("the window lists %s as shown here, and the window here holds %v", p, here)
		}
	}
	if sw.Title != "Window 1" || !sw.Here {
		t.Fatalf("the window is called %q, shown here %v", sw.Title, sw.Here)
	}
}
