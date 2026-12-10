package app

import (
	"slices"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/machines"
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
	pumpPublished(t, a, b, "both of a's tabs listed", func() bool { return len(b.machines.Get(name).Window.Serve.Opens()) == 2 })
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
	a, b, win, _ := mirrored(t)
	c, keyFile := clientOf(t, a)
	opensWindows(t, c)
	c.handle(ConnectWindow{Addr: a.st.Serving.Addr, KeyFile: keyFile})
	pumpBoth(t, a, c, "the question about the host key", func() bool { return len(c.st.Asks) > 0 })
	c.handle(AskAnswered{ID: c.st.Asks[0].ID, Yes: true})
	pumpPublished(t, a, c, "connected", func() bool { return len(c.st.Windows) == 1 && len(c.st.Windows[0].Windows) == 1 })
	name := c.st.Windows[0].Name
	c.handle(OpenServerWindow{Machine: name, Window: a.wins[0].id})
	var cw *ownWin
	pumpPublished(t, a, c, "the window shown on the second", func() bool {
		cw = c.mirrorOf(name, a.wins[0].id)
		return cw != nil && len(c.panesIn(cw)) == 2 && cw.mirror.attaching == 0
	})
	if got, want := mirrorTabs(c, cw), mirrorTabs(b, win); !slices.Equal(got, want) {
		t.Fatalf("the second shows %v, the first %v", got, want)
	}
}

// Close Tab in a window showing one there takes the tab out of the window there, its shell running on.
func TestClosingATabHereLeavesItsShellThere(t *testing.T) {
	a, b, win, name := mirrored(t)
	gone := b.panesOf(win)[1]
	far := b.boundOf(b.machines.Get(name).Window)[gone]
	b.handle(ClosePane{Pane: gone})
	pumpPublished(t, a, b, "the tab out of the window there", func() bool { return len(tabsThere(a)) == 1 })
	settleBoth(a, b)
	if !a.has(far) {
		t.Fatal("its shell ended there")
	}
	if got := mirrorTabs(b, win); len(got) != 1 || got[0] != tabsThere(a)[0] {
		t.Fatalf("here %v, there %v", got, tabsThere(a))
	}
}
