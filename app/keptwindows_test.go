package app

import (
	"bufio"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/ui"
)

// keepingApps is a served window, a, with one terminal, its window called "build", and b, which has a saved as desk,
// connected to it and then disconnected, having heard what its window is called.
func keepingApps(t *testing.T) (a, b *app) {
	t.Helper()
	a, b, _ = windowLayoutApps(t)
	opensWindows(t, a)
	if len(a.st.Panes) == 0 {
		if err := a.open("", Placement{}); err != nil {
			t.Fatal(err)
		}
	}
	// Laid out, as a window lays its terminals out, it keeps a size when nobody holds it
	a.terminal(a.st.Panes[0].ID).Layout(ui.Size{Cols: 80, Rows: 24})
	a.handle(RenameWindow{Window: a.cur.id, Name: "build"})
	b.handle(OpenKeptWindow{Machine: "desk", Name: "build"})
	pumpKept(t, a, b, "build shown", func() bool { return shownHere(b, "build") != nil })
	closeWindowHere(b, shownHere(b, "build"))
	if err := b.disconnectWindow("desk"); err != nil {
		t.Fatal(err)
	}
	pumpKept(t, a, b, "desk gone, and desk to know", func() bool { return b.machines.Get("desk").Window == nil && len(a.serving.clients) == 0 })
	return a, b
}

// pumpKept is pumpPublished, saying yes to the host key.
func pumpKept(t *testing.T, a, b *app, what string, ok func() bool) {
	t.Helper()
	pumpPublished(t, a, b, what, func() bool {
		if len(b.st.Asks) > 0 {
			b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true})
		}
		return ok()
	})
}

// shownHere is b's window that shows desk's window called name with its panes in, nil for none.
func shownHere(b *app, name string) *ownWin {
	w := b.mirrorNamed("desk", name)
	if w == nil || w.mirror.cover != "" || w.mirror.attaching > 0 || len(b.panesIn(w)) == 0 {
		return nil
	}
	return w
}

// waitHere is b's one waiting window, nil for none.
func waitHere(b *app) *windowWait {
	for _, k := range b.kept.waits {
		return k
	}
	return nil
}

// closeWindowHere closes b's window w, which leaves the one it shows.
func closeWindowHere(b *app, w *ownWin) {
	for _, p := range b.panesIn(w) {
		b.remove(p.ID)
	}
	w.mirror = nil
	b.letWindowGo(w)
}

func keptNames(b *app) []string { return b.settings.MachineWindows()["desk"] }

// A window of a saved kakel not connected is in the launcher, by the name last heard, and opens: it connects, finds
// the window there and shows it, in a window whose waiting pane makes way for the first terminal.
func TestAWindowOfAKakelNotConnectedOpens(t *testing.T) {
	a, b := keepingApps(t)
	if got := keptNames(b); !slices.Equal(got, []string{"build"}) {
		t.Fatalf("kept are %q", got)
	}
	b.publish()
	want := KeptWindow{Machine: "desk", On: "desk", Name: "build"}
	if got := b.keptWindowList(); !slices.Equal(got, []KeptWindow{want}) {
		t.Fatalf("listed are %+v", got)
	}
	things := b.launchThings(b.launchMachines())
	i := slices.IndexFunc(things, func(x LaunchThing) bool { return x.Kind == "keptwindow" })
	if i < 0 || things[i].Title != "build" || things[i].Note != "desk · not connected" {
		t.Fatalf("the launcher has %+v", things)
	}

	before := len(b.liveWins())
	b.handleLaunch(Launch{Machine: things[i].Machine, Action: things[i].Action})
	waitFor(t, b, "the waiting window", func() bool { return waitHere(b) != nil })
	k := waitHere(b)
	if n := b.windowNames()[k.win.id]; n.Name != "desk: build" || b.keepsAny(k.win) {
		t.Fatalf("waiting, the window is %+v, kept by a layout: %v", n, b.keepsAny(k.win))
	}
	pumpKept(t, a, b, "the window there shown", func() bool { return shownHere(b, "build") != nil })
	w := shownHere(b, "build")
	if w != k.win || w.gone || len(b.liveWins()) != before+1 || len(b.kept.waits) != 0 {
		t.Fatalf("it shows in window %d of %d, waiting on %d", w.id, len(b.liveWins()), len(b.kept.waits))
	}
	if ps := b.panesIn(w); len(ps) != 1 || ps[0].Kind != KindTerminal {
		t.Fatalf("its panes are %+v", ps)
	}
	if got := b.keptWindowList(); len(got) != 1 || !got[0].Here || !got[0].Connected {
		t.Fatalf("shown, listed are %+v", got)
	}
	// Asked for again, the same window comes forward
	b.handle(OpenKeptWindow{Machine: "desk", Name: "BUILD"})
	if len(b.kept.waits) != 0 || len(b.liveWins()) != before+1 {
		t.Fatal("it opened twice")
	}
}

// One that has gone says so and offers those there are: the one taken opens in its place.
func TestAKeptWindowGoneOffersTheOthers(t *testing.T) {
	a, b := keepingApps(t)
	a.handle(RenameWindow{Window: a.cur.id, Name: "logs"})
	b.handle(OpenKeptWindow{Machine: "desk", Name: "build"})
	pumpKept(t, a, b, "it said to be gone", func() bool { k := waitHere(b); return k != nil && k.failed })
	k := waitHere(b)
	st := b.st.Waits[k.pane]
	if !strings.Contains(st.Failed, "build is gone") || !slices.Equal(st.Offers, []string{"logs"}) {
		t.Fatalf("it says %+v", st)
	}
	if got := keptNames(b); !slices.Equal(got, []string{"logs"}) {
		t.Fatalf("kept after are %q", got)
	}
	b.handle(TakeOffered{Pane: k.pane, Name: "logs"})
	pumpKept(t, a, b, "logs shown", func() bool { return shownHere(b, "logs") != nil })
	if shownHere(b, "logs") != k.win {
		t.Fatal("the one taken opened in another window")
	}
}

// A kakel that cannot be reached says why, and Retry tries again.
func TestAKeptWindowOfAKakelNotReachedIsTriedAgain(t *testing.T) {
	a, b := keepingApps(t)
	h, _ := b.machines.Saved("desk")
	good := h
	h.Port = 1
	if err := b.book.Put(h, h.Name); err != nil {
		t.Fatal(err)
	}
	b.st.Saved = b.book.Hosts()
	b.handle(OpenKeptWindow{Machine: "desk", Name: "build"})
	pumpKept(t, a, b, "it to fail", func() bool { k := waitHere(b); return k != nil && k.failed })
	k := waitHere(b)
	if st := b.st.Waits[k.pane]; st.Failed != "Couldn't connect to desk" || st.Why == "" || len(st.Offers) != 0 {
		t.Fatalf("it says %+v", st)
	}
	if err := b.book.Put(good, good.Name); err != nil {
		t.Fatal(err)
	}
	b.st.Saved = b.book.Hosts()
	b.handle(RetryWaiting{Pane: k.pane})
	pumpKept(t, a, b, "build shown", func() bool { return shownHere(b, "build") != nil })
}

// Closing the waiting pane gives up the connection made for it.
func TestClosingAWaitingWindowGivesUpItsConnection(t *testing.T) {
	a, b := keepingApps(t)
	b.handle(OpenKeptWindow{Machine: "desk", Name: "build"})
	waitFor(t, b, "the waiting window", func() bool { return waitHere(b) != nil })
	if b.machines.Get("desk").Dialing == nil {
		t.Fatal("it does not connect")
	}
	b.handle(ClosePane{Pane: waitHere(b).pane})
	pumpKept(t, a, b, "the connecting to end", func() bool { return b.machines.Get("desk").Dialing == nil })
	if b.machines.Get("desk").Window != nil || len(b.kept.waits) != 0 || len(b.layoutDials) != 0 {
		t.Fatalf("closed, desk is connected %v, waits %v, dials %v", b.machines.Get("desk").Window != nil, b.kept.waits, b.layoutDials)
	}
}

// The connection ended while it waits for the window is said, and one dropped is made again.
func TestAConnectionThatGoesWhileAKeptWindowWaits(t *testing.T) {
	a, b := keepingApps(t)
	b.handle(OpenKeptWindow{Machine: "desk", Name: "nowhere"})
	pumpKept(t, a, b, "it looked for", func() bool { k := waitHere(b); return k != nil && k.finding })
	k := waitHere(b)
	// desk hears of the connection on its own loop, maybe after b found it open: dropped before that, none is
	pumpKept(t, a, b, "desk to know of the connection", func() bool { return len(a.serving.clients) == 1 })
	gen := k.gen
	dropAll(a)
	pumpKept(t, a, b, "it looked for again", func() bool { return k.gen > gen && k.finding })
	if err := b.disconnectWindow("desk"); err != nil {
		t.Fatal(err)
	}
	pumpKept(t, a, b, "it to say so", func() bool { return k.failed })
	if st := b.st.Waits[k.pane]; !strings.Contains(st.Why, "was ended") {
		t.Fatalf("it says %+v", st)
	}
}

// A connection that drops before the kakel said anything of itself, not even that it is the user's own, is made again
// all the same: the window waits on, and nothing is asked.
func TestAConnectionThatDropsBeforeItSaidAnything(t *testing.T) {
	a, b := keepingApps(t)
	b.handle(OpenKeptWindow{Machine: "desk", Name: "nowhere"})
	pumpKept(t, a, b, "it looked for", func() bool { k := waitHere(b); return k != nil && k.finding })
	k := waitHere(b)
	heard := b.machines.Get("desk").Window
	silent := *heard
	silent.Serve = &serve.Window{}
	b.machines.At("desk").Window = &silent
	b.windowGone("desk", &silent, io.EOF)
	_ = heard.Serve.Close()
	if k.failed || !k.rejoining || b.rejoins["desk"] == nil || len(b.st.Asks) != 0 {
		t.Fatalf("it says %+v, and asks %+v", b.st.Waits[k.pane], b.st.Asks)
	}
	pumpKept(t, a, b, "it looked for again", func() bool { return k.finding })
}

// What is kept follows what the kakel says: another name at once beside the old, the old only until it has been gone
// a while, and all of it until the kakel is removed. One with nothing open, as it starts, changes nothing.
func TestWhatIsKeptFollowsTheKakel(t *testing.T) {
	a, b := keepingApps(t)
	if err := b.dialInPlace("desk", func(error) {}); err != nil {
		t.Fatal(err)
	}
	pumpKept(t, a, b, "connected", func() bool { return len(b.st.Windows) == 1 && len(b.st.Windows[0].Windows) == 1 })
	w := b.machines.Get("desk").Window
	say := func(names ...string) {
		var wins []ServerWindow
		for i, n := range names {
			wins = append(wins, ServerWindow{Window: i, Title: n, Mirror: strings.HasPrefix(n, "mirror")})
		}
		b.windowsHeard("desk", w, wins)
	}
	check := func(what string, want ...string) {
		t.Helper()
		if got := keptNames(b); !slices.Equal(got, want) {
			t.Fatalf("%s: kept are %q, not %q", what, got, want)
		}
	}
	say("logs", "mirror of home")
	check("another name", "logs", "build")
	say()
	check("nothing heard", "logs", "build")
	b.kept.missing["desk"] = time.Now().Add(-2 * broughtBackWait)
	say("logs")
	check("gone a while", "logs")
	b.handle(RemoveServer{ID: "desk"})
	for len(b.st.Asks) > 0 {
		b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true})
	}
	pumpKept(t, a, b, "desk removed", func() bool { _, ok := b.machines.Saved("desk"); return !ok })
	check("removed")
}

// Picked while a window here still shows it with its panes ended, as after the connection was ended, that window comes
// forward and shows it again, and the window there keeps all it has.
func TestAKeptWindowStillHereShowsAgain(t *testing.T) {
	a, b := keepingApps(t)
	b.handle(OpenKeptWindow{Machine: "desk", Name: "build"})
	pumpKept(t, a, b, "build shown", func() bool { return shownHere(b, "build") != nil })
	w := shownHere(b, "build")
	there := tabsThere(a)
	if err := b.disconnectWindow("desk"); err != nil {
		t.Fatal(err)
	}
	pumpKept(t, a, b, "its pane ended", func() bool {
		return b.machines.Get("desk").Window == nil && b.terminal(b.panesIn(w)[0].ID).Exited()
	})
	b.handle(OpenKeptWindow{Machine: "desk", Name: "build"})
	pumpKept(t, a, b, "it shown again", func() bool {
		ps := b.panesIn(w)
		return b.machines.Get("desk").Window != nil && len(ps) == 1 && !b.terminal(ps[0].ID).Exited() && slices.Equal(mirrorTabs(b, w), there)
	})
	settleBoth(a, b)
	a.publish()
	if got := tabsThere(a); !slices.Equal(got, there) || len(a.liveWins()) != 1 {
		t.Fatalf("there, %v became %v in %d windows", there, got, len(a.liveWins()))
	}
}

// Its pane moved to another window while it waits, the window shows there: in place where the pane is alone, and in a
// window of its own where others are in it, which stay.
func TestAWaitingPaneMovedIsFollowed(t *testing.T) {
	for _, shared := range []bool{false, true} {
		a, b := keepingApps(t)
		if err := b.open("", Placement{}); err != nil {
			t.Fatal(err)
		}
		home := b.ownerOf(b.st.Panes[0].ID)
		b.handle(OpenKeptWindow{Machine: "desk", Name: "build"})
		waitFor(t, b, "the waiting window", func() bool { return waitHere(b) != nil })
		k := waitHere(b)
		was, to := k.win, home
		if shared {
			b.moveToWindow(k.pane, home)
		} else {
			b.openWindowOr(nil, geom.Pt(0, 0), geom.Sz(400, 300), nil, func(w *ownWin) bool {
				b.moveToWindow(k.pane, w)
				to = w
				return true
			}, nil)
			waitFor(t, b, "it moved", func() bool { return to != home })
		}
		b.focus(k.pane)
		b.leaveEmpty()
		b.publish()
		if !was.gone || k.win != to {
			t.Fatalf("moved, the window left is gone %v, and it waits in window %d, not %d", was.gone, k.win.id, to.id)
		}
		if n := b.windowNames()[to.id].Name; (n == "desk: build") == shared {
			t.Fatalf("with others in it %v, its window is called %q", shared, n)
		}
		pumpKept(t, a, b, "build shown", func() bool { return shownHere(b, "build") != nil })
		w := shownHere(b, "build")
		if shared == (w == to) || len(b.kept.waits) != 0 || home.mirror != nil || len(b.panesIn(home)) != 1 || len(b.panesIn(w)) != 1 {
			t.Fatalf("shared %v: it shows in window %d, moved to %d", shared, w.id, to.id)
		}
	}
}

// Moved as the panes of the window there are on their way in, they come in where the waiting pane is.
func TestAWaitingPaneMovedAsItsTabsComeIsFollowed(t *testing.T) {
	a, b := keepingApps(t)
	b.handle(OpenKeptWindow{Machine: "desk", Name: "build"})
	pumpKept(t, a, b, "its tabs coming", func() bool { k := waitHere(b); return k != nil && k.win.mirror != nil && k.win.mirror.attaching > 0 })
	k := waitHere(b)
	was := k.win
	// With no event between, so its tabs are still to come
	w := b.addWindow(b.cur.c, b.cur.gw)
	b.moveToWindow(k.pane, w)
	b.focus(k.pane)
	b.leaveEmpty()
	pumpKept(t, a, b, "build shown", func() bool { return shownHere(b, "build") != nil })
	if shownHere(b, "build") != w || !was.gone || len(b.panesIn(w)) != 1 {
		t.Fatalf("it shows in window %d, moved to %d", shownHere(b, "build").id, w.id)
	}
}

// Closed as the panes of the window there are on their way in, none of them opens here.
func TestClosingAWaitingWindowAsItsTabsCome(t *testing.T) {
	a, b := keepingApps(t)
	b.handle(OpenKeptWindow{Machine: "desk", Name: "build"})
	pumpKept(t, a, b, "its tabs coming", func() bool { k := waitHere(b); return k != nil && k.win.mirror != nil && k.win.mirror.attaching > 0 })
	before := len(b.st.Panes)
	b.handle(ClosePane{Pane: waitHere(b).pane})
	pumpKept(t, a, b, "what came let go of", func() bool { return b.starting == 0 })
	if len(b.st.Panes) != before-1 || len(b.machines.Get("desk").Window.Bound) != 0 || len(tabsThere(a)) != 1 {
		t.Fatalf("closed, the panes here are %+v", b.st.Panes)
	}
}

// A connection that drops while a window waits is made again once, by the reconnecting: a try refused leaves the
// window waiting, and one that only the user can sign in to has it say so.
func TestAWaitingWindowWaitsForTheReconnecting(t *testing.T) {
	a, b := keepingApps(t)
	b.handle(OpenKeptWindow{Machine: "desk", Name: "later"})
	pumpKept(t, a, b, "it looked for", func() bool { k := waitHere(b); return k != nil && k.finding })
	k := waitHere(b)
	// desk hears of the connection on its own loop, maybe after b found it open: dropped before that, none is
	pumpKept(t, a, b, "desk to know of the connection", func() bool { return len(a.serving.clients) == 1 })
	slowRejoins(t)
	dropAll(a)
	pumpKept(t, a, b, "it waiting for the connection", func() bool { return k.rejoining })
	if b.machines.Get("desk").Dialing != nil {
		t.Fatal("it connects beside the reconnecting")
	}
	r := b.rejoins["desk"]
	good := r.again
	r.again.Addr = "127.0.0.1:1"
	b.tryRejoin("desk", r)
	pumpKept(t, a, b, "the try refused", func() bool { return !r.trying })
	if k.failed || !k.rejoining || !strings.Contains(b.st.Waits[k.pane].Doing, "Connecting to desk") {
		t.Fatalf("a try refused, it says %+v", b.st.Waits[k.pane])
	}
	// Picked again meanwhile, it tries at once, and waits for that
	r.again = good
	a.handle(RenameWindow{Window: a.cur.id, Name: "later"})
	b.handle(OpenKeptWindow{Machine: "desk", Name: "later"})
	if !r.trying {
		t.Fatal("picked while reconnecting, it is not tried at once")
	}
	// Woken meanwhile, the try is made again, and the window still waits
	b.wokeFor("desk", r)
	pumpKept(t, a, b, "that try ended", func() bool { return !r.trying || k.failed })
	if k.failed {
		t.Fatalf("woken, it says %+v", b.st.Waits[k.pane])
	}
	pumpKept(t, a, b, "later shown", func() bool { return shownHere(b, "later") != nil })

	b.handle(OpenKeptWindow{Machine: "desk", Name: "nowhere"})
	pumpKept(t, a, b, "another looked for", func() bool { k := waitHere(b); return k != nil && k.finding })
	k = waitHere(b)
	dropAll(a)
	pumpKept(t, a, b, "it waiting for the connection", func() bool { return k.rejoining })
	b.rejoinStuck("desk", b.rejoins["desk"], errNoAsking)
	if st := b.st.Waits[k.pane]; !k.failed || !strings.Contains(st.Why, "answer a question") {
		t.Fatalf("stuck, it says %+v", st)
	}
}

// A connection that drops as the tabs come, which often fail before the drop is heard of, is waited for too, and
// nothing is said to have failed.
func TestAConnectionThatDropsAsTheTabsCome(t *testing.T) {
	for range 5 {
		a, b := keepingApps(t)
		b.handle(OpenKeptWindow{Machine: "desk", Name: "build"})
		pumpKept(t, a, b, "its tabs coming", func() bool { k := waitHere(b); return k != nil && k.win.mirror != nil && k.win.mirror.attaching > 0 })
		k := waitHere(b)
		dropAll(a)
		pumpKept(t, a, b, "build shown", func() bool {
			if k.failed {
				t.Fatalf("it says %+v", b.st.Waits[k.pane])
			}
			return shownHere(b, "build") != nil
		})
		if b.starting != 0 {
			t.Fatalf("%d are still starting", b.starting)
		}
	}
}

// A kakel connected with no window for a while has none listed, and its are kept for when it is not connected.
func TestAKakelWithNoWindowListsNone(t *testing.T) {
	a, b := keepingApps(t)
	if err := b.dialInPlace("desk", func(error) {}); err != nil {
		t.Fatal(err)
	}
	pumpKept(t, a, b, "connected", func() bool { return len(b.st.Windows) == 1 && len(b.st.Windows[0].Windows) == 1 })
	w := b.machines.Get("desk").Window
	b.st.Windows[0].Windows = nil
	b.windowsHeard("desk", w, nil)
	if len(b.keptWindowList()) != 1 {
		t.Fatal("gone at once, though it may have just started again")
	}
	b.kept.missing["desk"] = time.Now().Add(-2 * broughtBackWait)
	b.windowsHeard("desk", w, nil)
	b.windowsHeard("desk", w, nil)
	if _, ok := b.kept.missing["desk"]; ok || len(b.keptWindowList()) != 0 {
		t.Fatalf("with none for a while, listed are %+v, looked at again %v", b.keptWindowList(), ok)
	}
	if err := b.disconnectWindow("desk"); err != nil {
		t.Fatal(err)
	}
	pumpKept(t, a, b, "desk gone", func() bool { return b.machines.Get("desk").Window == nil })
	if got := b.keptWindowList(); len(got) != 1 || got[0].Name != "build" {
		t.Fatalf("not connected, listed are %+v", got)
	}
}

// dropsFirst stands for the kakel served at to: each connection it takes before release is a kakel that ends the
// control channel before it says anything of itself, with the connection held until release, which ends it. From
// release on it carries each connection to to. With whole set, each connection is dropped a moment after its control
// channel ends, rather than held. conns counts the connections it took.
type dropsFirst struct {
	addr    string
	whole   atomic.Bool
	conns   atomic.Int32
	mu      sync.Mutex
	freed   bool
	held    []net.Conn
	release func()
}

func newDropsFirst(t *testing.T, to, hostKey string) *dropsFirst {
	t.Helper()
	key, err := serve.HostKey(hostKey)
	if err != nil {
		t.Fatal(err)
	}
	// The version line of the kakel stood for, read off it
	nc, err := net.Dial("tcp", to)
	if err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(nc).ReadString('\n')
	_ = nc.Close()
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{NoClientAuth: true, ServerVersion: strings.TrimRight(line, "\r\n")}
	cfg.AddHostKey(key)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	d := &dropsFirst{addr: ln.Addr().String()}
	d.release = func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.freed = true
		for _, c := range d.held {
			_ = c.Close()
		}
		d.held = nil
	}
	t.Cleanup(func() { _ = ln.Close(); d.release() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			d.conns.Add(1)
			d.mu.Lock()
			freed := d.freed
			if !freed {
				d.held = append(d.held, c)
			}
			d.mu.Unlock()
			if freed {
				go carry(c, to)
				continue
			}
			go func() {
				sc, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for nch := range chans {
					if nch.ChannelType() != "control@gridterm" {
						_ = nch.Reject(ssh.Prohibited, "no")
						continue
					}
					if ch, creqs, err := nch.Accept(); err == nil {
						go ssh.DiscardRequests(creqs)
						_ = ch.Close()
						if d.whole.Load() {
							time.Sleep(20 * time.Millisecond)
							_ = sc.Close()
						}
					}
				}
			}()
		}
	}()
	return d
}

// carry joins c to a connection to to, both ways, until either ends.
func carry(c net.Conn, to string) {
	defer func() { _ = c.Close() }()
	far, err := net.Dial("tcp", to)
	if err != nil {
		return
	}
	defer func() { _ = far.Close() }()
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(far, c); done <- struct{}{} }()
	go func() { _, _ = io.Copy(c, far); done <- struct{}{} }()
	<-done
}

// A kakel of the user's own whose connection ends before it said anything of itself, not even that it is the user's
// own, is not said to be someone else's however late it is looked at: the window waits for the connection to be made
// again, and opens on it.
func TestAKakelThatDropsBeforeItSaysIsNotCalledAnothers(t *testing.T) {
	a, b := keepingApps(t)
	d := newDropsFirst(t, a.st.Serving.Addr, a.serving.hostKey)
	h, _ := b.machines.Saved("desk")
	host, port, err := net.SplitHostPort(d.addr)
	if err != nil {
		t.Fatal(err)
	}
	h.Address, h.Port = host, atoi(t, port)
	if err := b.book.Put(h, h.Name); err != nil {
		t.Fatal(err)
	}
	b.st.Saved = b.book.Hosts()
	b.handle(OpenKeptWindow{Machine: "desk", Name: "build"})
	pumpKept(t, a, b, "it connected", func() bool { k := waitHere(b); return k != nil && (k.finding || k.failed) })
	k := waitHere(b)
	w := b.machines.Get("desk").Window
	if w == nil {
		t.Fatalf("not connected, it says %+v", b.st.Waits[k.pane])
	}
	select {
	case <-w.Serve.Listed():
	case <-time.After(10 * time.Second):
		t.Fatal("the control channel's end was not heard")
	}
	// Looked at again now, as anything heard meanwhile has it, before the drop is heard
	b.keptHeard("desk")
	if k.failed {
		t.Fatalf("its control channel ended, it says %+v", b.st.Waits[k.pane])
	}
	d.release()
	pumpKept(t, a, b, "build shown", func() bool { return k.failed || shownHere(b, "build") != nil })
	if k.failed {
		t.Fatalf("dropped, it says %+v", b.st.Waits[k.pane])
	}
}

// A kakel that takes every connection and drops it before it says what windows it has is connected to a few times, each
// wait longer than the one before, and then the window says the connection was lost. Retry connects again, and once
// the kakel says, its window opens.
func TestAKakelThatAlwaysDropsBeforeItSaysIsTriedAFewTimes(t *testing.T) {
	was := rejoinPaces
	rejoinPaces = []time.Duration{50 * time.Millisecond, 150 * time.Millisecond, 300 * time.Millisecond, 600 * time.Millisecond}
	t.Cleanup(func() { rejoinPaces = was })
	a, b := keepingApps(t)
	d := newDropsFirst(t, a.st.Serving.Addr, a.serving.hostKey)
	d.whole.Store(true)
	h, _ := b.machines.Saved("desk")
	host, port, err := net.SplitHostPort(d.addr)
	if err != nil {
		t.Fatal(err)
	}
	h.Address, h.Port = host, atoi(t, port)
	if err := b.book.Put(h, h.Name); err != nil {
		t.Fatal(err)
	}
	b.st.Saved = b.book.Hosts()
	start := time.Now()
	b.handle(OpenKeptWindow{Machine: "desk", Name: "build"})
	pumpKept(t, a, b, "it to say the connection was lost", func() bool { k := waitHere(b); return k != nil && k.failed })
	k := waitHere(b)
	took := time.Since(start)
	if st := b.st.Waits[k.pane]; st.Failed != "Couldn't open build" || st.Why != "The connection to desk was lost." {
		t.Fatalf("it says %+v", st)
	}
	if n := d.conns.Load(); n != int32(unheardMost) {
		t.Fatalf("connected %d times, not %d", n, unheardMost)
	}
	// The waits between grew, rather than each being the first
	if least := rejoinPaces[0] + rejoinPaces[1] + rejoinPaces[2]; took < least {
		t.Fatalf("it said so after %v, sooner than %v", took, least)
	}
	if b.rejoins["desk"] != nil {
		t.Fatal("it is still tried")
	}
	n := d.conns.Load()
	pumpFor(a, b, 2*time.Second)
	if got := d.conns.Load(); got != n {
		t.Fatalf("connected %d more times after it said so", got-n)
	}
	d.release()
	b.handle(RetryWaiting{Pane: k.pane})
	pumpKept(t, a, b, "build shown", func() bool { return k.failed || shownHere(b, "build") != nil })
	if k.failed {
		t.Fatalf("after Retry, it says %+v", b.st.Waits[k.pane])
	}
}

// pumpFor runs a's and b's events for d.
func pumpFor(a, b *app, d time.Duration) {
	end := time.After(d)
	for {
		a.publish()
		b.publish()
		select {
		case f := <-a.events:
			f()
		case f := <-b.events:
			f()
		case <-end:
			return
		}
	}
}

// A kakel that said what it has open before its connection dropped starts the count of drops anew: however many
// dropped unsaid before, it is connected to again by itself.
func TestAKakelThatSaidBeforeItDroppedIsConnectedToAgain(t *testing.T) {
	a, b := keepingApps(t)
	if err := b.dialInPlace("desk", func(error) {}); err != nil {
		t.Fatal(err)
	}
	pumpKept(t, a, b, "connected, and heard", func() bool {
		w := b.machines.Get("desk").Window
		return w != nil && w.Serve.Heard() && len(a.serving.clients) == 1
	})
	b.unheard["desk"] = unheardMost - 1
	w := b.machines.Get("desk").Window
	dropAll(a)
	pumpKept(t, a, b, "connected again, and heard", func() bool {
		now := b.machines.Get("desk").Window
		return now != nil && now != w && now.Serve.Heard()
	})
	if n := b.unheard["desk"]; n != 0 {
		t.Fatalf("%d drops still counted", n)
	}
}

// The drops counted before are forgotten too when a connection that was heard is let go of rather than drops: the
// next to drop is the first of its row.
func TestAHeardConnectionLetGoOfStartsTheCountOfDropsAnew(t *testing.T) {
	a, b := keepingApps(t)
	if err := b.dialInPlace("desk", func(error) {}); err != nil {
		t.Fatal(err)
	}
	pumpKept(t, a, b, "connected, and heard", func() bool {
		w := b.machines.Get("desk").Window
		return w != nil && w.Serve.Heard() && len(a.serving.clients) == 1
	})
	b.unheard["desk"] = unheardMost - 1
	if err := b.disconnectWindow("desk"); err != nil {
		t.Fatal(err)
	}
	pumpKept(t, a, b, "let go of", func() bool { return b.machines.Get("desk").Window == nil })
	if n := b.unheard["desk"]; n != 0 {
		t.Fatalf("%d drops still counted", n)
	}
}
