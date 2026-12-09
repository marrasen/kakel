//go:build unix

package app

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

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
	w := gunimtest.New(t, geom.Sz(400, 300), nil)
	a := newApp(w.Client(), screen.NewShells())
	a.ctx = t.Context()
	a.palette = vt.DefaultPalette()
	a.hold = c
	t.Cleanup(a.closeAll)
	a.openHeldOrFirst()
	if a.stopWith != nil {
		t.Fatal(a.stopWith)
	}
	return a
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
