//go:build unix

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/hold"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/vt"
)

// holderFor runs a shell holder for the test, and returns a client of it.
func holderFor(t *testing.T) *hold.Client {
	t.Helper()
	t.Setenv("SHELL", "/bin/sh")
	testhome.New(t)
	// Short, for the socket's path
	dir, err := os.MkdirTemp("", "hold")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- hold.Serve(ctx, dir) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("the holder: %v", err)
		}
	})
	c := &hold.Client{Dir: dir}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := c.List(); err == nil {
			return c
		}
		if time.Now().After(end) {
			t.Fatal("the holder does not answer")
		}
	}
}

// heldApp starts a kakel whose shells start through the holder c, as kakel -serve's do: it brings back the shells c
// keeps, or opens one.
func heldApp(t *testing.T, c *hold.Client) *app {
	t.Helper()
	a := unopenedHeldApp(t, c)
	a.openHeldOrFirst()
	if a.stopWith != nil {
		t.Fatal(a.stopWith)
	}
	return a
}

// unopenedHeldApp is a kakel whose shells start through the holder c, which has opened nothing yet. It opens windows of
// gunimtest.
func unopenedHeldApp(t *testing.T, c *hold.Client) *app {
	t.Helper()
	w := gunimtest.New(t, geom.Sz(400, 300), nil)
	a := newApp(w.Client(), screen.NewShells())
	a.ctx = t.Context()
	a.palette = vt.DefaultPalette()
	a.hold = c
	a.openWindow = func(_ *gunim.Window, _ geom.Point, s geom.Size, _ *driver.Placement) (gunim.Client, *gunim.Window, error) {
		return gunimtest.New(t, s, nil).Client(), nil, nil
	}
	t.Cleanup(a.closeAll)
	return a
}

// tabsOf is the server's windows as a kept them, as JSON.
func tabsOf(t *testing.T, a *app) string {
	t.Helper()
	raw, err := json.Marshal(a.serverTabsNow())
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// kakel -serve started again finds its tabs as they were: split as they were, in front as they were, and named as the
// user named them.
func TestTheServersTabsComeBackAsTheyWere(t *testing.T) {
	c := holderFor(t)
	a := heldApp(t, c)
	first := a.st.Panes[0].ID
	if err := a.openTerminal(Placement{Beside: first}); err != nil {
		t.Fatal(err)
	}
	if err := a.openTerminal(Placement{Group: a.layout.GroupOf(first).ID}); err != nil {
		t.Fatal(err)
	}
	a.setPane(first, func(p *Pane) { p.Title, p.Named = "build", true })
	a.layout.Show(first)
	a.publish()
	want := tabsOf(t, a)
	if !strings.Contains(want, `"row"`) || !strings.Contains(want, `"build"`) {
		t.Fatalf("the tabs kept are %s", want)
	}
	a.closeAll()

	b := heldApp(t, c)
	if len(b.st.Panes) != 3 {
		t.Fatalf("started again, kakel has %d panes", len(b.st.Panes))
	}
	if got := tabsOf(t, b); got != want {
		t.Fatalf("started again, the tabs are\n%s\nnot\n%s", got, want)
	}
	if i := slices.IndexFunc(b.st.Panes, func(p Pane) bool { return p.Title == "build" && p.Named }); i < 0 {
		t.Fatalf("started again, no pane is called build: %+v", b.st.Panes)
	}
}

// kakel -serve started again opens each of its windows again.
func TestTheServersWindowsComeBack(t *testing.T) {
	c := holderFor(t)
	a := heldApp(t, c)
	if err := a.openTerminal(Placement{}); err != nil {
		t.Fatal(err)
	}
	a.handle(PaneToNewWindow{Pane: a.st.Panes[1].ID})
	waitFor(t, a, "the pane's window", func() bool { return len(a.liveWins()) == 2 })
	a.handle(RenameWindow{Window: a.liveWins()[1].id, Name: "logs"})
	a.publish()
	want, first := tabsOf(t, a), a.liveWins()[0].called
	a.closeAll()

	b := heldApp(t, c)
	waitFor(t, b, "the second window", func() bool { return len(b.liveWins()) == 2 && len(b.st.Panes) == 2 })
	if got := tabsOf(t, b); got != want {
		t.Fatalf("started again, the tabs are\n%s\nnot\n%s", got, want)
	}
	// Called as they were, so another kakel finds them.
	b.publish()
	if w := b.liveWins(); w[0].called != first || w[1].called != "logs" || w[1].name != "logs" || w[0].name != "" {
		t.Fatalf("started again, the windows are called %q and %q, not %q and logs", w[0].called, w[1].called, first)
	}
}

// A tab whose shell the holder no longer keeps is left out, and the split it was in closes up.
func TestATabWhoseShellWentIsLeftOut(t *testing.T) {
	c := holderFor(t)
	a := heldApp(t, c)
	if err := a.openTerminal(Placement{Beside: a.st.Panes[0].ID}); err != nil {
		t.Fatal(err)
	}
	a.publish()
	gone := a.heldIn[a.st.Panes[1].ID]
	a.closeAll()
	if err := c.End(gone); err != nil {
		t.Fatal(err)
	}
	var said bytes.Buffer
	log.SetOutput(&said)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	b := heldApp(t, c)
	if !strings.Contains(said.String(), "the holder no longer keeps its shell "+gone) {
		t.Fatalf("the Window Log does not say the tab was left out: %s", said.String())
	}
	if len(b.st.Panes) != 1 {
		t.Fatalf("started again, kakel has %d panes", len(b.st.Panes))
	}
	if got := tabsOf(t, b); strings.Contains(got, `"row"`) || strings.Contains(got, gone) {
		t.Fatalf("started again, the tabs are %s", got)
	}
}

// A shell the tabs kept do not name, as one opened after they were last written, comes back as a tab.
func TestAShellTheTabsDoNotNameComesBackAsATab(t *testing.T) {
	c := holderFor(t)
	a := heldApp(t, c)
	if err := a.openTerminal(Placement{Beside: a.st.Panes[0].ID}); err != nil {
		t.Fatal(err)
	}
	a.publish()
	a.tabs.stopped = true
	if err := a.openTerminal(Placement{}); err != nil {
		t.Fatal(err)
	}
	a.closeAll()

	b := heldApp(t, c)
	if len(b.st.Panes) != 3 {
		t.Fatalf("started again, kakel has %d panes, not 3", len(b.st.Panes))
	}
	if got := tabsOf(t, b); !strings.Contains(got, `"row"`) {
		t.Fatalf("started again, the split is gone: %s", got)
	}
}

// A window kept that cannot open again brings its shells back as tabs of the window in front.
func TestAWindowThatCannotOpenBringsItsShellsBackAsTabs(t *testing.T) {
	c := holderFor(t)
	a := heldApp(t, c)
	if err := a.openTerminal(Placement{}); err != nil {
		t.Fatal(err)
	}
	a.handle(PaneToNewWindow{Pane: a.st.Panes[1].ID})
	waitFor(t, a, "the pane's window", func() bool { return len(a.liveWins()) == 2 })
	a.publish()
	a.closeAll()

	b := unopenedHeldApp(t, c)
	b.openWindow = func(*gunim.Window, geom.Point, geom.Size, *driver.Placement) (gunim.Client, *gunim.Window, error) {
		return gunim.Client{}, nil, errors.New("no more windows")
	}
	b.openHeldOrFirst()
	waitFor(t, b, "both shells", func() bool { return len(b.st.Panes) == 2 && b.opening == 0 })
	if len(b.liveWins()) != 1 || len(b.tabs.pending) != 0 {
		t.Fatalf("%d windows, %d pending", len(b.liveWins()), len(b.tabs.pending))
	}
}

// kakel leaving, as Exit or an update has it, leaves the holder's shells running as its windows close.
func TestLeavingKeepsTheShells(t *testing.T) {
	c := holderFor(t)
	a := heldApp(t, c)
	a.leave()
	a.windowClosed(a.cur)
	if shells := heldBy(t, c); len(shells) != 1 || shells[0].Ended {
		t.Fatalf("kakel gone, the holder keeps %+v", shells)
	}
}

// A shell attached once kakel has let its shells go, as one of a window that opens late, is let go too.
func TestAShellAttachedWhileLeavingIsLetGo(t *testing.T) {
	c := holderFor(t)
	a := heldApp(t, c)
	a.leave()
	p, ok := a.attachHeld(heldBy(t, c)[0], "")
	if !ok {
		t.Fatal("the shell could not be attached")
	}
	a.putHeld(p)
	a.remove(p.pane.ID)
	if shells := heldBy(t, c); len(shells) != 1 || shells[0].Ended {
		t.Fatalf("kakel gone, the holder keeps %+v", shells)
	}
}

// The tabs kept that cannot be read end kakel -serve, rather than being written over.
func TestTabsThatCannotBeReadEndKakel(t *testing.T) {
	c := holderFor(t)
	if err := os.WriteFile(filepath.Join(c.Dir, "tabs.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := unopenedHeldApp(t, c)
	a.openHeldOrFirst()
	if a.stopWith == nil || !strings.Contains(a.stopWith.Error(), "tabs.json") {
		t.Fatalf("kakel goes on, or stops with %v", a.stopWith)
	}
	if len(a.st.Panes) != 0 {
		t.Fatalf("kakel opened %d panes", len(a.st.Panes))
	}
}

// Tabs that cannot be written are said, and not tried again.
func TestTabsThatCannotBeWrittenAreSaid(t *testing.T) {
	c := holderFor(t)
	a := heldApp(t, c)
	// A folder in its place, which a file cannot replace
	if err := os.MkdirAll(filepath.Join(c.Dir, "tabs.json", "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := a.openTerminal(Placement{}); err != nil {
		t.Fatal(err)
	}
	a.publish()
	if !a.tabs.stopped {
		t.Fatal("kakel goes on keeping its tabs")
	}
	if !slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Title == "Couldn't keep the server's tabs for next time" }) {
		t.Fatalf("nothing is said: %+v", a.st.Notices)
	}
}

// heldBy lists the shells c keeps.
func heldBy(t *testing.T, c *hold.Client) []hold.Shell {
	t.Helper()
	shells, err := c.List()
	if err != nil {
		t.Fatal(err)
	}
	return shells
}

// kakel ends and starts again, and finds the same shell, with its screen and its variables.
func TestKakelStartedAgainFindsItsShells(t *testing.T) {
	c := holderFor(t)
	a := heldApp(t, c)
	id := a.st.Panes[0].ID
	a.terminal(id).Paste("X=kept-$$\r")
	line, want := saysAnswer("first")
	a.terminal(id).Paste(line + "\r")
	waitFor(t, a, "the shell to answer", func() bool { return strings.Contains(a.terminal(id).Text(), want) })
	a.closeAll()
	if shells := heldBy(t, c); len(shells) != 1 || shells[0].Ended {
		t.Fatalf("kakel gone, the holder keeps %+v", shells)
	}

	b := heldApp(t, c)
	if len(b.st.Panes) != 1 {
		t.Fatalf("started again, kakel has %d panes", len(b.st.Panes))
	}
	id = b.st.Panes[0].ID
	waitFor(t, b, "the screen it had", func() bool { return strings.Contains(b.terminal(id).Text(), want) })
	b.terminal(id).Paste("echo again-$X\r")
	waitFor(t, b, "the same shell to answer", func() bool {
		return regexp.MustCompile(`again-kept-\d+`).MatchString(b.terminal(id).Text())
	})
}

// A shell that ends while kakel is gone shows as ended when kakel starts again.
func TestAShellThatEndedWhileKakelWasGoneShowsEnded(t *testing.T) {
	c := holderFor(t)
	a := heldApp(t, c)
	id := a.st.Panes[0].ID
	a.terminal(id).Paste("sleep 0.5; exit 4\r")
	waitFor(t, a, "the line to reach the shell", func() bool { return strings.Contains(a.terminal(id).Text(), "exit 4") })
	a.closeAll()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if shells := heldBy(t, c); len(shells) == 1 && shells[0].Ended {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the shell did not end: %+v", heldBy(t, c))
		}
	}
	b := heldApp(t, c)
	waitFor(t, b, "the pane to say its shell ended, and how", func() bool {
		return len(b.st.Panes) == 1 && b.st.Panes[0].Ended && b.terminal(b.st.Panes[0].ID).Asking() == "The shell has finished. Exit 4."
	})
}

// Closing a pane ends its shell at the holder.
func TestClosingAHeldPaneEndsItsShell(t *testing.T) {
	c := holderFor(t)
	a := heldApp(t, c)
	a.remove(a.st.Panes[0].ID)
	for end := time.Now().Add(10 * time.Second); len(heldBy(t, c)) > 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("closed, the shell is kept: %+v", heldBy(t, c))
		}
	}
}

// kakel -serve stopped by SIGINT or SIGTERM, as the network test's step 8 stops it, leaves every shell to the holder,
// though its windows close before kakel hears the signal: the headless driver hears it too, and closes them (#381). It
// stops as it does when it hears the signal first, its panes left as they are, so a kakel watching them does not hear
// them end. Started again, it finds the same shells, in the windows they were in.
func TestAWindowTheDriverClosesStopsKakelAndKeepsTheShells(t *testing.T) {
	c := holderFor(t)
	a := heldApp(t, c)
	first := a.st.Panes[0].ID
	a.terminal(first).Paste("X=kept-$$\r")
	line, want := saysAnswer("first")
	a.terminal(first).Paste(line + "\r")
	waitFor(t, a, "the shell to answer", func() bool { return strings.Contains(a.terminal(first).Text(), want) })
	// A second window, as the desktop opened one on the server
	if err := a.openTerminal(Placement{}); err != nil {
		t.Fatal(err)
	}
	a.handle(PaneToNewWindow{Pane: a.st.Panes[1].ID})
	waitFor(t, a, "the pane's window", func() bool { return len(a.liveWins()) == 2 })
	a.publish()
	tabs := tabsOf(t, a)

	// The driver closes the first window, the signal not heard yet: as the run does
	if !a.closedByDriver(a.cur) {
		t.Fatal("a window closed by the driver is taken for one closed in kakel")
	}
	if err := a.stoppedFromOutside(); err != nil {
		t.Fatal(err)
	}
	if len(a.st.Panes) != 2 || slices.ContainsFunc(a.st.Panes, func(p Pane) bool { return p.Ended }) {
		t.Fatalf("stopped, kakel's panes are %+v", a.st.Panes)
	}
	// The process ends, its connections to the holder with it
	a.letHeldGo()
	if shells := heldBy(t, c); len(shells) != 2 || shells[0].Ended || shells[1].Ended {
		t.Fatalf("stopped, the holder keeps %+v", shells)
	}

	var said bytes.Buffer
	log.SetOutput(&said)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	b := heldApp(t, c)
	waitFor(t, b, "both windows", func() bool { return len(b.liveWins()) == 2 && len(b.st.Panes) == 2 })
	if got := tabsOf(t, b); got != tabs {
		t.Fatalf("started again, the tabs are\n%s\nnot\n%s", got, tabs)
	}
	if strings.Contains(said.String(), "no longer keeps") {
		t.Fatalf("started again, a tab was left out: %s", said.String())
	}
	// The holder sends the screen again after the pane is there
	i := -1
	waitFor(t, b, "a pane with the screen it had", func() bool {
		i = slices.IndexFunc(b.st.Panes, func(p Pane) bool { return strings.Contains(b.terminal(p.ID).Text(), want) })
		return i >= 0
	})
	id := b.st.Panes[i].ID
	b.terminal(id).Paste("echo again-$X\r")
	waitFor(t, b, "the same shell to answer", func() bool {
		return regexp.MustCompile(`again-kept-\d+`).MatchString(b.terminal(id).Text())
	})
}

// A window kakel lets go, or one closing as kakel leaves, or in a kakel with no holder, is not taken for the driver
// stopping kakel.
func TestOnlyAWindowKakelDidNotCloseIsTheDrivers(t *testing.T) {
	c := holderFor(t)
	a := heldApp(t, c)
	if err := a.openTerminal(Placement{}); err != nil {
		t.Fatal(err)
	}
	a.handle(PaneToNewWindow{Pane: a.st.Panes[1].ID})
	waitFor(t, a, "the pane's window", func() bool { return len(a.liveWins()) == 2 })
	second := a.liveWins()[1]
	a.letWindowGo(second)
	if a.closedByDriver(second) {
		t.Fatal("a window kakel let go is taken for the driver's")
	}
	a.leave()
	if a.closedByDriver(a.cur) {
		t.Fatal("a window closing as kakel leaves is taken for the driver's")
	}
	if b := newApp(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), screen.NewShells()); b.closedByDriver(b.cur) {
		t.Fatal("a window of a kakel with no holder is taken for the driver's")
	}
}

// kakel -serve started again finds the phone's own window, hidden, with its terminal and called as it was: the same
// phone's, so what the phone opens next goes in it too, and the window that opened first stays the one in front.
func TestKakelStartedAgainFindsThePhonesWindow(t *testing.T) {
	c := holderFor(t)
	a := heldApp(t, c)
	countWindows(t, a)
	if err := a.openThen("", a.phonePlace(pixel), nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "the phone's window", func() bool { a.settle(); return a.phoneWin(pixel.ID) != nil })
	if w := a.phoneWin(pixel.ID); !w.hidden || len(a.panesIn(w)) != 1 {
		t.Fatalf("the phone's window is hidden %v, with %d panes", w.hidden, len(a.panesIn(w)))
	}
	a.publish()
	want := tabsOf(t, a)
	if !strings.Contains(want, `"phone":"`+pixel.ID+`"`) {
		t.Fatalf("the tabs kept are %s", want)
	}
	a.closeAll()

	b := unopenedHeldApp(t, c)
	shown, hidden := countWindows(t, b)
	front := b.cur
	b.openHeldOrFirst()
	waitFor(t, b, "the phone's window back", func() bool { b.settle(); return b.phoneWin(pixel.ID) != nil && len(b.st.Panes) == 2 })
	w := b.phoneWin(pixel.ID)
	switch {
	case !w.hidden || *hidden != 1 || *shown != 0:
		t.Fatalf("back, the phone's window is hidden %v, after %d opened hidden and %d shown", w.hidden, *hidden, *shown)
	case w.called != "pixel" || w.phone != pixel:
		t.Fatalf("back, the phone's window is called %q, for %+v", w.called, w.phone)
	case b.cur != front || len(b.panesIn(front)) != 1:
		t.Fatalf("back, the window in front is %d with %d panes", b.cur.id, len(b.panesIn(front)))
	}
	if got := tabsOf(t, b); got != want {
		t.Fatalf("started again, the tabs are\n%s\nnot\n%s", got, want)
	}
	if err := b.openThen("", b.phonePlace(pixel), nil); err != nil {
		t.Fatal(err)
	}
	b.settle()
	if len(b.panesIn(w)) != 2 || *hidden != 1 {
		t.Fatalf("the phone's next terminal: its window has %d panes, %d opened hidden", len(b.panesIn(w)), *hidden)
	}
}
