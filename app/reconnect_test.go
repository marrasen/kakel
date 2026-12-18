package app

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/remote"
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
	b.terminal(id).Paste(setVar("X", "kept-42") + "\r" + echoVar("was-", "X") + "\r")
	pumpBoth(t, a, b, "the variable set there", func() bool { return strings.Contains(b.terminal(id).Text(), "was-kept-42") })

	dropAll(a)
	sawWait := false
	pumpBoth(t, a, b, "the pane to show the same shell again", func() bool {
		if len(b.st.Asks) > 0 {
			t.Fatalf("dropped, it asks %+v", b.st.Asks)
		}
		if q := b.terminal(id).Asking(); q != "" {
			t.Fatalf("dropped, the pane asks %q", q)
		}
		p := b.paneNamed(id)
		sawWait = sawWait || p.Reconnecting
		return sawWait && !p.Reconnecting && b.machines.Get(name).Window != nil && !b.terminal(id).Exited()
	})
	if p := b.paneNamed(id); p.Ended || b.machines.Get(name).Dropped {
		t.Fatalf("back, the pane is %+v and the window dropped %v", p, b.machines.Get(name).Dropped)
	}
	b.terminal(id).Paste(echoVar("again-", "X") + "\r")
	pumpBoth(t, a, b, "the same shell to answer", func() bool { return strings.Contains(b.terminal(id).Text(), "again-kept-42") })
	if len(b.st.Panes) != 1 || len(a.st.Panes) != 1 {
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
	pumpBoth(t, a, b, "the pane to wait, its shell cut off", func() bool { return b.paneNamed(id).Reconnecting && b.terminal(id).Exited() })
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

// Connected to again by hand from Connect to Another kakel while its panes wait, they show its tabs again, and no tab
// opens twice.
func TestConnectingByHandWhileReconnectingOpensNoTabTwice(t *testing.T) {
	slowRejoins(t)
	a, b := connectedWindows(t)
	bound(t, a, b)
	name := b.st.Windows[0].Name
	id := b.st.Panes[0].ID
	dropAll(a)
	pumpBoth(t, a, b, "the pane to wait, its shell cut off", func() bool { return b.paneNamed(id).Reconnecting && b.terminal(id).Exited() })
	in := b.rejoins[name].again
	in.Only, in.NoAsk = false, false
	if err := b.reachWindow(in, true, nil); err != nil {
		t.Fatal(err)
	}
	pumpBoth(t, a, b, "the pane to show its shell again", func() bool {
		return !b.paneNamed(id).Reconnecting && !b.terminal(id).Exited() && b.rejoins[name] == nil
	})
	settleBoth(a, b)
	if len(b.st.Panes) != 1 || len(a.st.Panes) != 1 {
		t.Fatalf("connected by hand, there are %d panes here and %d there", len(b.st.Panes), len(a.st.Panes))
	}
}

// Connected to by hand after its waiting panes were closed here, its tabs open again.
func TestConnectingByHandAfterClosingTheWaitingPanesOpensTheTabs(t *testing.T) {
	slowRejoins(t)
	a, b := connectedWindows(t)
	bound(t, a, b)
	name := b.st.Windows[0].Name
	id := b.st.Panes[0].ID
	dropAll(a)
	pumpBoth(t, a, b, "the pane to wait, its shell cut off", func() bool { return b.paneNamed(id).Reconnecting && b.terminal(id).Exited() })
	in := b.rejoins[name].again
	in.Only, in.NoAsk = false, false
	b.closePane(id)
	if err := b.reachWindow(in, true, nil); err != nil {
		t.Fatal(err)
	}
	pumpBoth(t, a, b, "the tab there open here", func() bool {
		return len(b.st.Panes) == 1 && b.st.Panes[0].ID != id && b.terminal(b.st.Panes[0].ID) != nil && !b.terminal(b.st.Panes[0].ID).Exited()
	})
	if len(a.st.Panes) != 1 {
		t.Fatalf("connected by hand, there are %d panes there", len(a.st.Panes))
	}
}

// Tabs still to open as the connection drops open once it is made again.
func TestTabsLeftAsTheConnectionDropsOpenOnceBack(t *testing.T) {
	slowRejoins(t)
	a, b := connectedWindows(t)
	bound(t, a, b)
	name := b.st.Windows[0].Name
	id := b.st.Panes[0].ID
	for range 2 {
		if err := a.open("", Placement{}); err != nil {
			t.Fatal(err)
		}
	}
	a.publish()
	dropAll(a)
	pumpBoth(t, a, b, "the pane to wait, its shell cut off", func() bool { return b.paneNamed(id).Reconnecting && b.terminal(id).Exited() })
	opened := false
	b.starting++
	b.attachInTurn(name, []string{a.st.Panes[1].ID}, 0, false, func() { b.starting--; opened = true })
	b.tryRejoin(name, b.rejoins[name])
	pumpBoth(t, a, b, "the pane and the tabs left shown", func() bool {
		return opened && len(b.st.Panes) == 3 && !b.paneNamed(id).Reconnecting && !b.terminal(id).Exited()
	})
	if b.starting != 0 || len(a.st.Panes) != 3 {
		t.Fatalf("back, %d still opening here, and %d panes there", b.starting, len(a.st.Panes))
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
	pumpBoth(t, a, b, "the pane to wait, its shell cut off", func() bool { return b.paneNamed(id).Reconnecting && b.terminal(id).Exited() })
	a.closePane(a.st.Panes[0].ID)
	a.publish()
	b.tryRejoin(name, b.rejoins[name])
	pumpBoth(t, a, b, "the pane to end", func() bool {
		return b.machines.Get(name).Window != nil && b.paneNamed(id).Ended && b.terminal(id).Asking() != ""
	})
	if b.paneNamed(id).Reconnecting {
		t.Fatal("ended, the pane still says it reconnects")
	}
}

// With kakel there started again while the connection was down, a pane that waited shows the tab now in its place.
func TestAPaneShowsTheTabThereAfterARestart(t *testing.T) {
	slowRejoins(t)
	a, b := connectedWindows(t)
	bound(t, a, b)
	name := b.st.Windows[0].Name
	id := b.st.Panes[0].ID
	dropAll(a)
	pumpBoth(t, a, b, "the pane to wait, its shell cut off", func() bool { return b.paneNamed(id).Reconnecting && b.terminal(id).Exited() })
	// Started again there: the tab has a new ID, and the run another
	a.closePane(a.st.Panes[0].ID)
	if err := a.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	a.terminal(a.st.Panes[0].ID).Paste(setVar("X", "new-7") + "\r")
	a.publish()
	b.rejoins[name].run = "an earlier run"
	b.tryRejoin(name, b.rejoins[name])
	pumpBoth(t, a, b, "the pane to show the tab there", func() bool {
		return !b.paneNamed(id).Reconnecting && !b.terminal(id).Exited()
	})
	if p := b.paneNamed(id); p.Ended || len(b.st.Panes) != 1 {
		t.Fatalf("back, the pane is %+v, of %d here", p, len(b.st.Panes))
	}
	b.terminal(id).Paste(echoVar("got-", "X") + "\r")
	pumpBoth(t, a, b, "the new shell there to answer", func() bool { return strings.Contains(b.terminal(id).Text(), "got-new-7") })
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

// Disconnected by the user while it waits, a dropped window stops trying, and its panes end, saying so.
func TestDisconnectingWhileReconnectingStopsTrying(t *testing.T) {
	slowRejoins(t)
	a, b := connectedWindows(t)
	bound(t, a, b)
	name := b.st.Windows[0].Name
	id := b.st.Panes[0].ID
	dropAll(a)
	pumpBoth(t, a, b, "the pane to wait, its shell cut off", func() bool { return b.paneNamed(id).Reconnecting && b.terminal(id).Exited() })
	if err := b.disconnect(name); err != nil {
		t.Fatal(err)
	}
	if b.rejoins[name] != nil || b.paneNamed(id).Reconnecting || !b.paneNamed(id).Ended {
		t.Fatalf("disconnected, it tries %v and the pane is %+v", b.rejoins[name] != nil, b.paneNamed(id))
	}
}

// Dropped again as it comes back, a window still brings its pane back, the same shell, with nothing asked.
func TestDroppingAgainAsItComesBackStillBringsThePaneBack(t *testing.T) {
	a, b := connectedWindows(t)
	bound(t, a, b)
	name := b.st.Windows[0].Name
	id := b.st.Panes[0].ID
	b.terminal(id).Paste(setVar("X", "kept-42") + "\r" + echoVar("was-", "X") + "\r")
	pumpBoth(t, a, b, "the variable set there", func() bool { return strings.Contains(b.terminal(id).Text(), "was-kept-42") })
	dropAll(a)
	pumpBoth(t, a, b, "the pane to wait, its shell cut off", func() bool { return b.paneNamed(id).Reconnecting && b.terminal(id).Exited() })
	pumpBoth(t, a, b, "the window back", func() bool { return b.machines.Get(name).Window != nil })
	dropAll(a)
	pumpBoth(t, a, b, "the pane to show the same shell again", func() bool {
		if q := b.terminal(id).Asking(); q != "" || len(b.st.Asks) > 0 {
			t.Fatalf("dropped twice, it asks %q %+v", q, b.st.Asks)
		}
		return b.rejoins[name] == nil && b.machines.Get(name).Window != nil && !b.terminal(id).Exited()
	})
	b.terminal(id).Paste(echoVar("again-", "X") + "\r")
	pumpBoth(t, a, b, "the same shell to answer", func() bool { return strings.Contains(b.terminal(id).Text(), "again-kept-42") })
}

// A sign-in that trying again will not mend stops the tries, and the panes end, to be reconnected by hand, which
// shows them the same shells again.
func TestARefusedSignInStopsTryingUntilReconnectedByHand(t *testing.T) {
	slowRejoins(t)
	a, b := connectedWindows(t)
	bound(t, a, b)
	name := b.st.Windows[0].Name
	id := b.st.Panes[0].ID
	dropAll(a)
	pumpBoth(t, a, b, "the pane to wait, its shell cut off", func() bool { return b.paneNamed(id).Reconnecting && b.terminal(id).Exited() })
	for _, err := range []error{errNoAsking, remote.ErrHostKeyRefused, errors.New("ssh: handshake failed: ssh: unable to authenticate")} {
		if !signInRefused(err) {
			t.Fatalf("%v is tried again", err)
		}
	}
	if signInRefused(errors.New("dial tcp: connection refused")) {
		t.Fatal("a kakel not answering is not tried again")
	}
	r := b.rejoins[name]
	b.rejoinStuck(name, r, errNoAsking)
	if !b.paneNamed(id).Ended || b.paneNamed(id).Reconnecting || b.terminal(id).Asking() == "" || len(b.st.Notices) == 0 || !strings.HasPrefix(b.st.Notices[len(b.st.Notices)-1].Title, "Couldn't reconnect") {
		t.Fatalf("stuck, the pane is %+v asking %q", b.paneNamed(id), b.terminal(id).Asking())
	}
	if err := b.startAgain(id); err != nil {
		t.Fatal(err)
	}
	pumpBoth(t, a, b, "the pane to show its shell again", func() bool {
		return b.rejoins[name] == nil && !b.terminal(id).Exited() && !b.paneNamed(id).Ended
	})
	if len(a.st.Panes) != 1 {
		t.Fatalf("reconnected by hand, there are %d panes there", len(a.st.Panes))
	}
}

// Leaving, kakel stops trying to connect again.
func TestLeavingStopsTheTries(t *testing.T) {
	slowRejoins(t)
	a, b := connectedWindows(t)
	bound(t, a, b)
	name := b.st.Windows[0].Name
	dropAll(a)
	pumpBoth(t, a, b, "the pane to wait", func() bool { return b.rejoins[name] != nil })
	b.leave()
	if b.rejoins[name] != nil {
		t.Fatal("leaving, it still tries")
	}
}

// Giving up a dial some other way, as by closing its log, leaves the tries going, and the panes waiting.
func TestGivingUpADialKeepsTheTries(t *testing.T) {
	slowRejoins(t)
	a, b := connectedWindows(t)
	bound(t, a, b)
	name := b.st.Windows[0].Name
	id := b.st.Panes[0].ID
	dropAll(a)
	pumpBoth(t, a, b, "the pane to wait, its shell cut off", func() bool { return b.paneNamed(id).Reconnecting && b.terminal(id).Exited() })
	b.giveUp(name)
	if b.rejoins[name] == nil || !b.paneNamed(id).Reconnecting {
		t.Fatalf("a dial given up, it tries %v and the pane is %+v", b.rejoins[name] != nil, b.paneNamed(id))
	}
}

// A pane whose shell there ended before the drop stays ended, and does not wait.
func TestAPaneEndedBeforeTheDropStaysEnded(t *testing.T) {
	slowRejoins(t)
	a, b := connectedWindows(t)
	bound(t, a, b)
	name := b.st.Windows[0].Name
	id := b.st.Panes[0].ID
	b.terminal(id).Paste("exit\r")
	pumpBoth(t, a, b, "the pane to end", func() bool { return b.paneNamed(id).Ended && b.terminal(id).Asking() != "" })
	dropAll(a)
	pumpBoth(t, a, b, "the drop", func() bool { return b.rejoins[name] != nil })
	if p := b.paneNamed(id); p.Reconnecting || !p.Ended || b.terminal(id).Asking() == "" {
		t.Fatalf("dropped, the ended pane is %+v asking %q", p, b.terminal(id).Asking())
	}
}

// A connection of the user's own answers when asked, as it is after the computer wakes.
func TestAConnectionAnswersAPing(t *testing.T) {
	a, b := connectedWindows(t)
	bound(t, a, b)
	if err := b.machines.Get(b.st.Windows[0].Name).Window.Serve.Ping(5 * time.Second); err != nil {
		t.Fatal(err)
	}
}

// setVar is a line the local shell runs to set the variable called name to value.
func setVar(name, value string) string {
	if runtime.GOOS == "windows" {
		return "set " + name + "=" + value
	}
	return name + "=" + value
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
	nudged, ended := make(chan struct{}, 1), make(chan struct{})
	// Nothing changes: nothing is said
	go func() {
		defer close(ended)
		watchWake(ctx, func() {
			select {
			case nudged <- struct{}{}:
			default:
			}
		})
	}()
	// Before wakeEvery and netAddrs are put back, as it reads them
	defer func() { cancel(); <-ended }()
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
