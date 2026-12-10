package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// slowRejoins has a dropped connection tried again only after an hour, for the test, so it stays dropped.
func slowRejoins(t *testing.T) {
	was := rejoinPaces
	rejoinPaces = []time.Duration{time.Hour}
	t.Cleanup(func() { rejoinPaces = was })
}

// bound waits for b's pane to be bound to its pane on a's window, as it is a moment after it opens, and a to list it.
func bound(t *testing.T, a, b *app) {
	t.Helper()
	name := b.st.Windows[0].Name
	pumpBoth(t, a, b, "the pane bound", func() bool { return len(b.machines.Get(name).Window.Bound) == 1 })
	// What a has open, told as it is after each event
	a.publish()
}

// dropAll drops every connection to a's windows, as a network that went would.
func dropAll(a *app) {
	for _, c := range a.serving.clients {
		_ = c.Close()
	}
}

// A connection to a kakel of the user's own that drops comes back by itself, with nothing asked, and its pane shows
// the same shell there again.
func TestAnOwnWindowThatDroppedComesBackByItself(t *testing.T) {
	a, b := connectedWindows(t)
	bound(t, a, b)
	name := b.st.Windows[0].Name
	id := b.st.Panes[0].ID
	b.terminal(id).Paste("X=kept-$((6*7))\r")
	pumpBoth(t, a, b, "the variable set there", func() bool { return strings.Contains(b.terminal(id).Text(), "X=kept") })

	dropAll(a)
	sawWait := false
	pumpBoth(t, a, b, "the pane to show the same shell again", func() bool {
		if len(b.st.Asks) > 0 {
			t.Fatalf("dropped, it asks %+v", b.st.Asks)
		}
		p := b.paneNamed(id)
		sawWait = sawWait || p.Reconnecting
		return sawWait && !p.Reconnecting && b.machines.Get(name).Window != nil && !b.terminal(id).Exited()
	})
	if p := b.paneNamed(id); p.Ended || b.machines.Get(name).Dropped {
		t.Fatalf("back, the pane is %+v and the window dropped %v", p, b.machines.Get(name).Dropped)
	}
	b.terminal(id).Paste("echo again-$X\r")
	pumpBoth(t, a, b, "the same shell to answer", func() bool { return strings.Contains(b.terminal(id).Text(), "again-kept-42") })
	if len(b.st.Panes) != 1 || len(a.st.Panes) != 2 {
		t.Fatalf("back, there are %d panes here and %d there", len(b.st.Panes), len(a.st.Panes))
	}
}

// Connected to again by the user, as from the card, the panes waiting show the same panes again too.
func TestAnOwnWindowConnectedToAgainByHandComesBack(t *testing.T) {
	slowRejoins(t)
	a, b := connectedWindows(t)
	bound(t, a, b)
	name := b.st.Windows[0].Name
	id := b.st.Panes[0].ID
	dropAll(a)
	pumpBoth(t, a, b, "the pane to wait", func() bool { return b.paneNamed(id).Reconnecting })
	if err := b.reachWindow(b.rejoins[name].again, true, nil); err != nil {
		t.Fatal(err)
	}
	pumpBoth(t, a, b, "the pane to show its shell again", func() bool {
		return !b.paneNamed(id).Reconnecting && !b.terminal(id).Exited()
	})
	if b.rejoins[name] != nil {
		t.Fatal("connected again, it still tries to")
	}
}

// A pane whose pane there closed while the connection was down ends, and says so, as the connection comes back.
func TestAPaneClosedThereWhileDroppedEnds(t *testing.T) {
	slowRejoins(t)
	a, b := connectedWindows(t)
	bound(t, a, b)
	name := b.st.Windows[0].Name
	id := b.st.Panes[0].ID
	dropAll(a)
	pumpBoth(t, a, b, "the pane to wait", func() bool { return b.paneNamed(id).Reconnecting })
	a.closePane(a.st.Panes[1].ID)
	a.publish()
	b.tryRejoin(name, b.rejoins[name])
	pumpBoth(t, a, b, "the pane to end", func() bool {
		return b.machines.Get(name).Window != nil && b.paneNamed(id).Ended && b.terminal(id).Asking() != ""
	})
	if b.paneNamed(id).Reconnecting {
		t.Fatal("ended, the pane still says it reconnects")
	}
}

// Cleared from the card while it waits, a dropped window stops trying, and its panes go.
func TestClearingADroppedWindowStopsTrying(t *testing.T) {
	slowRejoins(t)
	a, b := connectedWindows(t)
	bound(t, a, b)
	name := b.st.Windows[0].Name
	dropAll(a)
	pumpBoth(t, a, b, "the pane to wait", func() bool { return len(b.st.Panes) == 1 && b.st.Panes[0].Reconnecting })
	b.handle(ClearMachine{ID: name})
	if len(b.st.Panes) != 0 || b.machines.Get(name).Dropped || b.rejoins[name] != nil {
		t.Fatalf("cleared, there are panes %+v, and it is %+v", b.st.Panes, b.machines.Get(name))
	}
}

// The box that still shows says what happened in words, and not what the connection said.
func TestALostConnectionIsSaidInWords(t *testing.T) {
	raw := errors.New("failed to get reader: failed to handle control frame opPing: write tcp: broken pipe")
	if got := lostWords(raw); got != "The connection broke." {
		t.Fatalf("said %q", got)
	}
	if got := lostWords(os.ErrDeadlineExceeded); got != "It stopped answering." {
		t.Fatalf("a timeout is said %q", got)
	}
}

// The watch for waking says so as the network's addresses change.
func TestWakingIsNoticedAsTheNetworkChanges(t *testing.T) {
	was := wakeEvery
	wakeEvery = 10 * time.Millisecond
	t.Cleanup(func() { wakeEvery = was })
	addrs := make(chan string, 1)
	addrs <- "10.0.0.2/24"
	now := "10.0.0.2/24"
	wasAddrs := netAddrs
	netAddrs = func() string {
		select {
		case now = <-addrs:
		default:
		}
		return now
	}
	t.Cleanup(func() { netAddrs = wasAddrs })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	nudged := make(chan struct{}, 1)
	// Nothing changes: nothing is said
	go watchWake(ctx, func() {
		select {
		case nudged <- struct{}{}:
		default:
		}
	})
	select {
	case <-nudged:
		t.Fatal("nudged with nothing changed")
	case <-time.After(100 * time.Millisecond):
	}
	addrs <- "192.168.1.5/24"
	select {
	case <-nudged:
	case <-time.After(5 * time.Second):
		t.Fatal("the network changed, and nothing was said")
	}
}
