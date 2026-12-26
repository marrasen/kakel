package app

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// fakeAwake stands in for keeping the computer awake: the tests never
// hold the real computer's sleep.
type fakeAwake struct {
	mu      sync.Mutex
	started int
	stopped int
}

func (f *fakeAwake) start(func()) holder {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started++
	return &fakeHold{f: f}
}

func (f *fakeAwake) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.started, f.stopped
}

type fakeHold struct{ f *fakeAwake }

func (h *fakeHold) State() (bool, bool, error) { return true, false, nil }
func (h *fakeHold) Stop() {
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	h.f.stopped++
}

// withFakeAwake has the hub keep a fake computer awake, and look at the
// firewall at once.
func withFakeAwake(t *testing.T) *fakeAwake {
	t.Helper()
	f := &fakeAwake{}
	was, wasAfter, wasBattery, wasFirst := awakeStart, hubFirewallAfter, hasBattery, hubAskFirst
	hubAskFirst = 300 * time.Millisecond
	awakeStart, hubFirewallAfter, hasBattery = f.start, []time.Duration{time.Millisecond}, func() bool { return false }
	t.Cleanup(func() { awakeStart, hubFirewallAfter, hasBattery, hubAskFirst = was, wasAfter, wasBattery, wasFirst })
	return f
}

// hubApp is a kakel with secrets, a tray and settings, that makes the
// network Home with the hub here, and has it made.
func hubApp(t *testing.T) (*app, *fakeTray) {
	t.Helper()
	was := keyseal.Off
	keyseal.Off = true
	t.Cleanup(func() { keyseal.Off = was })
	a, _ := freshApp(t)
	a.settings = mustSettings(t)
	if err := a.settings.PutTray(false); err != nil {
		t.Fatal(err)
	}
	tray := &fakeTray{}
	a.traySet = tray.tray()
	t.Cleanup(a.hubClose)
	a.showNetwork()
	if p := a.st.Network.HubPlan; p == nil || p.Port < hubPortLow || p.Port > hubPortHigh {
		t.Fatalf("out of a network, the Create form is shown the hub's plan %+v", p)
	}
	a.handle(NetworkCreate{Name: "Home", Here: true, Host: "home.example.net", Awake: true})
	answerNewKey(t, a, "create-pass")
	waitFor(t, a, "the network made", func() bool { return a.st.Network.In })
	return a, tray
}

// The desktop makes the network as its hub: the hub runs in kakel, on
// one UDP port picked from 20000 to 32000, with no TCP, and claims
// itself with a token nobody copies, held in memory alone. The roster
// names this kakel the hub's, under a made-up address, with the hub's
// WireGuard for phones in from the start. The kakel reaches its own hub.
func TestTheDesktopMakesTheNetworkAsItsHub(t *testing.T) {
	f := withFakeAwake(t)
	a, tray := hubApp(t)
	if a.hub.srv == nil || !a.hub.srv.Owned() {
		t.Fatal("made, the network has no hub running here that it owns")
	}
	port := a.hub.port
	if port < hubPortLow || port > hubPortHigh || port != a.st.Network.Hub.Port {
		t.Fatalf("the hub's port is %d, shown %d", port, a.st.Network.Hub.Port)
	}
	dir, _ := a.hubDir()
	if _, err := os.Stat(filepath.Join(dir, relay.NetworkClaimFile)); err == nil {
		t.Error("a claim token was written to disk: it is held in memory")
	}
	r, err := a.net.m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Relays) != 1 {
		t.Fatalf("relays %+v", r.Relays)
	}
	rl := r.Relays[0]
	switch {
	case !network.MadeUp(rl.Address):
		t.Errorf("the hub goes by %s, not a made-up name", rl.Address)
	case rl.Hub == nil || rl.Hub.Device != a.net.info.Device:
		t.Errorf("the roster doesn't name this kakel the hub's: %+v", rl.Hub)
	case rl.Hub.Port != port || !slices.Equal(rl.Hub.Hosts, []string{"home.example.net"}) || rl.Hub.TCP:
		t.Errorf("the hub in the roster: %+v", rl.Hub)
	case rl.WireGuard == nil || rl.WireGuard.Port != port:
		t.Errorf("the hub's WireGuard isn't in the roster from the start: %+v", rl.WireGuard)
	case string(r.DoorKey) != string(a.hub.srv.DoorKey()):
		t.Error("the hub knocks with another door key than the network's")
	}
	if s := a.st.Network.Relays[0].Where; strings.Contains(s, ".invalid") {
		t.Errorf("the hub is shown by its made-up name: %q", s)
	}
	if !loadHubKept(dir).On {
		t.Error("the hub isn't kept on for the next start")
	}
	// Nothing listens on TCP at its port.
	if c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), time.Second); err == nil {
		_ = c.Close()
		t.Error("the hub listens on TCP, with Also listen on TCP off")
	}
	waitFor(t, a, "this kakel to reach its own hub", func() bool { a.showNetwork(); return a.st.Network.Reached })
	if h := a.st.Network.Hub; h == nil || !h.Runs || !h.Awake || !h.Held || h.TCP || !h.Named {
		t.Fatalf("the hub shown: %+v", h)
	}
	if started, _ := f.counts(); started != 1 {
		t.Errorf("the computer was kept awake %d times", started)
	}
	// The tray goes on, and says so: a kakel that ends with its window
	// would end the hub with it.
	if !a.settings.Tray() || len(tray.shown) == 0 {
		t.Error("the hub didn't turn the tray on")
	}
	if !slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Title == "kakel stays in the tray" }) {
		t.Errorf("turning the tray on wasn't said: %+v", a.st.Notices)
	}
}

// Exit asks first on the hub, and says what closing kakel means for the
// network. No keeps it, and the hub with it.
func TestExitAsksOnTheHub(t *testing.T) {
	withFakeAwake(t)
	a, _ := hubApp(t)
	a.handle(Exit{})
	waitFor(t, a, "the question", func() bool { return len(a.st.Asks) > 0 })
	if q := a.st.Asks[0]; !strings.HasPrefix(q.Text, "This computer is Home's hub. While kakel is closed, your computers can't reach each other") {
		t.Fatalf("Exit asks %q: %q", q.Title, q.Text)
	}
	answer(t, a, "Exit kakel?", false)
	waitFor(t, a, "the question answered", func() bool { return len(a.st.Asks) == 0 && !a.leaving })
	if a.gone || a.hub.srv == nil {
		t.Fatal("a No to Exit ended the hub")
	}
	a.handle(Exit{})
	answer(t, a, "Exit kakel?", true)
	waitFor(t, a, "kakel to leave", func() bool { return a.gone })
	if a.hub.srv != nil {
		t.Fatal("Exit left the hub running")
	}
}

// Stopped after a yes, the hub lets go of its port, the computer may
// sleep again, and it stays off at the next start; on again, it runs on
// the same port, with the same certificate.
func TestTheHubStopsAndStartsAgain(t *testing.T) {
	f := withFakeAwake(t)
	a, _ := hubApp(t)
	port, pin := a.hub.port, a.hub.srv.Pin()
	a.handle(NetworkHub{On: false})
	answer(t, a, "Stop the hub?", true)
	waitFor(t, a, "the hub stopped", func() bool { return a.hub.srv == nil })
	if _, stopped := f.counts(); stopped != 1 {
		t.Errorf("the computer was let sleep %d times", stopped)
	}
	dir, _ := a.hubDir()
	if loadHubKept(dir).On {
		t.Error("stopped, the hub is kept on for the next start")
	}
	if h := a.st.Network.Hub; h == nil || h.Runs {
		t.Fatalf("stopped, the hub shows %+v", h)
	}
	c, err := net.ListenPacket("udp", ":"+strconv.Itoa(port))
	if err != nil {
		t.Fatalf("stopped, the hub still holds its port: %v", err)
	}
	_ = c.Close()
	a.handle(NetworkHub{On: true})
	waitFor(t, a, "the hub on again", func() bool { return a.hub.srv != nil })
	if a.hub.srv == nil || a.hub.port != port || string(a.hub.srv.Pin()) != string(pin) {
		t.Fatalf("on again, the hub runs %v on port %d", a.hub.srv != nil, a.hub.port)
	}
	if !loadHubKept(dir).On {
		t.Error("on again, the hub isn't kept on")
	}
}

// Turned off while it still asks for a newer roster, the hub does not
// start, and stays off.
func TestAHubTurnedOffAsItStartsStaysOff(t *testing.T) {
	a, _ := hubApp(t)
	dir, _ := a.hubDir()
	a.handle(NetworkHub{On: false})
	answer(t, a, "Stop the hub?", true)
	waitFor(t, a, "the hub stopped", func() bool { return a.hub.srv == nil })
	a.handle(NetworkHub{On: true})
	if !a.hub.starting {
		t.Fatal("the hub doesn't ask first")
	}
	a.handle(NetworkHub{On: false})
	waitFor(t, a, "the asking over", func() bool { return !a.hub.starting })
	if a.hub.srv != nil || loadHubKept(dir).On {
		t.Fatal("turned off as it asked, the hub started anyway")
	}
}

// kakel started again starts the hub with the network, as it ran; a
// second kakel on the same folder, as kakel -serve beside the desktop's,
// can't run it at once, and says so.
func TestTheHubStartsWithKakelAndIsLocked(t *testing.T) {
	withFakeAwake(t)
	a, _ := hubApp(t)
	port := a.hub.port
	b, _ := freshApp(t)
	b.networkAt, b.secretsAt = a.networkAt, a.secretsAt
	if err := b.hubOpen(); err == nil || !strings.Contains(err.Error(), "another kakel on this computer runs this hub already") {
		t.Fatalf("a second kakel opened the hub: %v", err)
	}
	b.hub.problem = ""
	a.hubClose()
	b.loadNetwork()
	waitFor(t, b, "the hub started with kakel", func() bool { return b.hub.srv != nil })
	t.Cleanup(b.hubClose)
	if b.hub.port != port {
		t.Fatalf("started again, the hub runs on port %d, not %d", b.hub.port, port)
	}
	waitFor(t, b, "the kakel to reach its hub again", func() bool { b.showNetwork(); return b.st.Network.Reached })
}

// A port in use, by another program or another user's kakel, is said on
// the Network page in a sentence, and logged.
func TestAHubPortInUseIsSaid(t *testing.T) {
	withFakeAwake(t)
	a, _ := hubApp(t)
	port := a.hub.port
	a.handle(NetworkHub{On: false})
	answer(t, a, "Stop the hub?", true)
	waitFor(t, a, "the hub stopped", func() bool { return a.hub.srv == nil })
	taken, err := net.ListenPacket("udp", ":"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	a.handle(NetworkHub{On: true})
	waitFor(t, a, "the hub's start tried", func() bool { return a.hub.problem != "" && !a.hub.starting })
	if a.hub.srv != nil {
		t.Fatal("the hub started on a port in use")
	}
	want := "UDP port " + strconv.Itoa(port) + " is in use by another program"
	if h := a.st.Network.Hub; h == nil || !strings.HasPrefix(h.Problem, want) {
		t.Fatalf("the page says %+v", h)
	}
	if !slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return strings.HasPrefix(n.Body, want) }) {
		t.Errorf("no notice said it: %+v", a.st.Notices)
	}
}

// Keep this computer awake, off, lets it sleep, and is kept.
func TestTheHubLetsTheComputerSleepWhenAsked(t *testing.T) {
	f := withFakeAwake(t)
	a, _ := hubApp(t)
	a.handle(NetworkHubAwake{On: false})
	if _, stopped := f.counts(); stopped != 1 || a.hub.hold != nil {
		t.Fatalf("let go %d times", stopped)
	}
	dir, _ := a.hubDir()
	if !loadHubKept(dir).Asleep || a.st.Network.Hub.Awake {
		t.Fatal("off, staying awake is still kept or shown")
	}
	a.handle(NetworkHubAwake{On: true})
	if started, _ := f.counts(); started != 2 {
		t.Fatalf("held %d times", started)
	}
}

// Also listen on TCP has the hub listen on TCP at its one port, and the
// roster say so: a kakel on a network that blocks UDP reaches it over
// TCP at its public name. Off, it listens no more.
func TestTheHubAlsoListensOnTCP(t *testing.T) {
	withFakeAwake(t)
	a, _ := hubApp(t)
	port := a.hub.port
	a.handle(NetworkHubTCP{On: true})
	waitFor(t, a, "the roster to say TCP", func() bool {
		r, err := a.net.m.Roster()
		return err == nil && r.Relays[0].Hub.TCP && a.net.busy == ""
	})
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), time.Second)
	if err != nil {
		t.Fatalf("the hub doesn't listen on TCP: %v", err)
	}
	_ = c.Close()
	r, _ := a.net.m.Roster()
	if got := r.Relays[0].HubTCPAt(); !slices.Equal(got, []string{"home.example.net:" + strconv.Itoa(port)}) {
		t.Fatalf("kakels try TCP at %q", got)
	}
	// A kakel of the network, where UDP gets nowhere, comes in over TCP:
	// home.example.net is this computer, for the test.
	cl, err := a.net.m.Client()
	if err != nil {
		t.Fatal(err)
	}
	cl.Hub.Addr, cl.Hub.Addrs = "127.0.0.1:1", nil
	cl.Hub.TCPAt = []string{"127.0.0.1:" + strconv.Itoa(port)}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if _, err := cl.Rosters(ctx, 0); err != nil {
		t.Fatalf("over TCP alone: %v", err)
	}
	cl.Close()
	a.handle(NetworkHubTCP{On: false})
	waitFor(t, a, "the roster to say UDP alone", func() bool {
		r, err := a.net.m.Roster()
		return err == nil && !r.Relays[0].Hub.TCP && a.net.busy == ""
	})
	if c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), time.Second); err == nil {
		_ = c.Close()
		t.Fatal("off, the hub still listens on TCP")
	}
}

// Also listen on TCP with its TCP port taken says so, in a notice and
// logged, and leaves the roster and the switch as they were. Started
// with TCP on and its port taken, the hub runs on UDP, and the page
// keeps saying why TCP doesn't listen.
func TestATakenTCPPortIsSaid(t *testing.T) {
	withFakeAwake(t)
	a, _ := hubApp(t)
	port := a.hub.port
	taken, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	a.handle(NetworkHubTCP{On: true})
	want := "TCP port " + strconv.Itoa(port) + " is in use by another program"
	if !slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return strings.HasPrefix(n.Body, want) }) {
		t.Fatalf("no notice said it: %+v", a.st.Notices)
	}
	if slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Title == "The hub listens on TCP too" }) {
		t.Fatal("it says the hub listens on TCP")
	}
	if a.net.busy != "" {
		t.Fatal("it went on to write the roster")
	}
	r, _ := a.net.m.Roster()
	dir, _ := a.hubDir()
	if r.Relays[0].Hub.TCP || loadHubKept(dir).TCP || a.st.Network.Hub.TCP {
		t.Fatal("the roster, the hub or the switch says TCP")
	}

	// Kept on, with its port taken as the hub starts.
	a.hubKeep(func(k *hubKept) { k.TCP = true })
	a.handle(NetworkHub{On: false})
	answer(t, a, "Stop the hub?", true)
	waitFor(t, a, "the hub stopped", func() bool { return a.hub.srv == nil })
	a.handle(NetworkHub{On: true})
	waitFor(t, a, "the hub on UDP", func() bool { return a.hub.srv != nil && !a.hub.starting })
	if h := a.st.Network.Hub; h == nil || !strings.HasPrefix(h.Problem, want) {
		t.Fatalf("the page says %+v", h)
	}
}

// Turning TCP off ends the connections the hub took over TCP, not only
// its listening.
func TestTCPOffEndsItsConnections(t *testing.T) {
	withFakeAwake(t)
	a, _ := hubApp(t)
	a.hub.srv.SetLog(func(string, ...any) {})
	if err := a.hubListenTCP(); err != nil {
		t.Fatal(err)
	}
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(a.hub.port), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	waitFor(t, a, "the connection taken", func() bool {
		a.hub.tcp.mu.Lock()
		defer a.hub.tcp.mu.Unlock()
		return len(a.hub.tcp.conns) == 1
	})
	a.hubStopTCP()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("the connection stays open: %v", err)
	}
}

// Removed by another kakel, this one sets its hub's folder aside, and says
// where: a new network made with this computer as its hub, at once, gets a hub
// of its own.
func TestLeftTheNetworkMakesAnotherAsItsHub(t *testing.T) {
	withFakeAwake(t)
	a, _ := hubApp(t)
	old := a.net.info.Network
	oldPin := a.hub.srv.Pin()
	dir, _ := a.hubDir()
	a.netRemoved(a.net.m)
	if a.hub.srv != nil {
		t.Fatal("out of the network, its hub runs on")
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("the hub's folder stayed")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "hub-left-"+old, hubLockFile)); err != nil {
		t.Fatalf("the hub's folder isn't set aside: %v", err)
	}
	if a.st.Network.In || a.st.Network.HubPlan == nil {
		t.Fatalf("out of the network, the page says %+v", a.st.Network)
	}
	a.handle(NetworkCreate{Name: "Cabin", Here: true, Awake: true})
	waitFor(t, a, "the new network made", func() bool { return a.st.Network.In || a.st.Network.Problem != "" })
	if p := a.st.Network.Problem; p != "" {
		t.Fatalf("making it again: %s", p)
	}
	if a.hub.srv == nil || !a.hub.srv.Owned() || string(a.hub.srv.Pin()) == string(oldPin) {
		t.Fatal("the new network has no hub of its own")
	}
	if n := lastSaid(a, "This kakel was removed from Home"); !strings.Contains(n.Body, "hub-left-"+old) {
		t.Errorf("the notice doesn't name the hub's folder: %+v", n)
	}
}

// Out of a network, the Create form's plan writes nothing: the port is
// kept when the hub starts here, the one the form showed.
func TestThePlanWritesNothing(t *testing.T) {
	withFakeAwake(t)
	a, _ := freshApp(t)
	a.showNetwork()
	p := a.st.Network.HubPlan
	if p == nil || p.Port == 0 {
		t.Fatalf("plan %+v", p)
	}
	dir, _ := a.hubDir()
	if _, err := os.Stat(filepath.Join(dir, hubFile)); err == nil {
		t.Fatal("the plan wrote the hub's settings")
	}
	got, err := hubPort(dir, a.hub.planPort)
	if err != nil || got != p.Port {
		t.Fatalf("the hub starts on %d, %v; the form showed %d", got, err, p.Port)
	}
}

// The firewall is looked at a few times as the hub starts, and again as
// the Network page is shown, though not more often than every
// hubFirewallEvery.
func TestTheFirewallIsLookedAtAgain(t *testing.T) {
	withFakeAwake(t)
	var mu sync.Mutex
	looks := 0
	was, wasAfter := firewallCheck, hubFirewallAfter
	firewallCheck = func(context.Context, int, bool) []string {
		mu.Lock()
		defer mu.Unlock()
		looks++
		if looks < 3 {
			return nil
		}
		return []string{"Windows said No"}
	}
	hubFirewallAfter = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	t.Cleanup(func() { firewallCheck, hubFirewallAfter = was, wasAfter })
	count := func() int { mu.Lock(); defer mu.Unlock(); return looks }
	a, _ := hubApp(t)
	waitFor(t, a, "three looks", func() bool { return count() == 3 && !a.hub.looking })
	if h := a.st.Network.Hub; h == nil || !slices.Equal(h.Firewall, []string{"Windows said No"}) {
		t.Fatalf("a late answer isn't shown: %+v", h)
	}
	a.hub.looked = time.Time{}
	a.handle(NetworkShown{})
	waitFor(t, a, "a look as the page shows", func() bool { return count() == 4 && !a.hub.looking })
	a.handle(NetworkShown{})
	a.handle(ShowSettings{Tab: SettingsTabNetwork})
	time.Sleep(50 * time.Millisecond)
	if n := count(); n != 4 {
		t.Fatalf("looked %d times, shown again at once", n)
	}
}

// A look at the firewall that is slow, as PowerShell is, holds the next one
// back rather than having it skipped: each of the looks after the hub
// starts is made, one after the other.
func TestASlowLookAtTheFirewallHoldsTheNextBack(t *testing.T) {
	withFakeAwake(t)
	var mu sync.Mutex
	looks, running, overlapped := 0, 0, false
	was, wasAfter := firewallCheck, hubFirewallAfter
	firewallCheck = func(context.Context, int, bool) []string {
		mu.Lock()
		looks++
		running++
		overlapped = overlapped || running > 1
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
		return nil
	}
	hubFirewallAfter = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	t.Cleanup(func() { firewallCheck, hubFirewallAfter = was, wasAfter })
	count := func() int { mu.Lock(); defer mu.Unlock(); return looks }
	a, _ := hubApp(t)
	waitFor(t, a, "three looks", func() bool { return count() == 3 && !a.hub.looking })
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if looks != 3 || overlapped {
		t.Fatalf("looked %d times, two at once %v", looks, overlapped)
	}
}

// With no tray to stay in, the hub keeps kakel when its last window
// goes, and asks Exit's question: No opens a window again, Yes ends
// kakel and the hub. The Hub section says closing asks.
func TestTheLastWindowAsksOnTheHubWithNoTray(t *testing.T) {
	withFakeAwake(t)
	a, _ := hubApp(t)
	a.traySet = Tray{}
	a.showNetwork()
	if h := a.st.Network.Hub; h == nil || !h.NoTray {
		t.Fatalf("with no tray, the page doesn't say so: %+v", h)
	}
	if len(a.liveWins()) == 0 && a.nothingLeft() {
		t.Fatal("with the hub running, kakel is done with no window")
	}
	var opened atomic.Int32
	a.openWindow = func(_ *gunim.Window, _ geom.Point, s geom.Size, _ *driver.Placement) (gunim.Client, *gunim.Window, error) {
		opened.Add(1)
		return gunimtest.New(t, s, nil).Client(), nil, nil
	}
	// Its last window gone.
	a.wins = nil
	a.hubLastWindowGone()
	waitFor(t, a, "the question", func() bool { return len(a.st.Asks) > 0 })
	if q := a.st.Asks[0]; q.Title != "Exit kakel?" || !strings.HasPrefix(q.Text, "This computer is Home's hub.") {
		t.Fatalf("it asks %q: %q", q.Title, q.Text)
	}
	answer(t, a, "Exit kakel?", false)
	waitFor(t, a, "a window again", func() bool { return opened.Load() == 1 && !a.leaving })
	if a.gone || a.hub.srv == nil {
		t.Fatal("a No ended kakel or the hub")
	}
	a.hubLastWindowGone()
	answer(t, a, "Exit kakel?", true)
	waitFor(t, a, "kakel to leave", func() bool { return a.gone })
	if a.hub.srv != nil {
		t.Fatal("Yes left the hub running")
	}
}

// The hub runs with no tray; ☰ › Exit asks in a window of its own; the
// last window closes; the question is answered Cancel. The run loop asks
// Exit's question again, once, rather than leave kakel running unseen
// with the hub.
func TestTheHubAsksAgainWhenAQuestionLeavesNoWindow(t *testing.T) {
	withFakeAwake(t)
	a, _ := hubApp(t)
	// A desktop with no tray.
	a.traySet = Tray{}
	a.tray.on = false
	var opened atomic.Int32
	a.openWindow = func(_ *gunim.Window, _ geom.Point, s geom.Size, _ *driver.Placement) (gunim.Client, *gunim.Window, error) {
		opened.Add(1)
		return gunimtest.New(t, s, nil).Client(), nil, nil
	}
	var prompts atomic.Int32
	a.openPrompt = func(Ask, string, *gunim.Window) (gunim.Client, error) {
		prompts.Add(1)
		return gunimtest.New(t, geom.Sz(420, 200), nil).Client(), nil
	}
	a.askToQuit()
	waitFor(t, a, "Exit's question in a window of its own", func() bool { return a.prompted() })
	a.settle()
	waitFor(t, a, "the question's window", func() bool { return a.prompt.c != nil })
	// The last window closes while the question is open.
	for len(a.wins) > 0 {
		a.windowClosed(a.wins[0])
	}
	if a.settle() {
		t.Fatal("kakel ended with the question open")
	}
	if len(a.st.Asks) != 1 || opened.Load() != 0 {
		t.Fatalf("%d questions, %d windows opened, with the question open", len(a.st.Asks), opened.Load())
	}
	answer(t, a, "Exit kakel?", false)
	waitFor(t, a, "the Cancel heard", func() bool { return !a.leaving })
	if opened.Load() != 0 {
		t.Fatal("☰ › Exit's Cancel opened a window")
	}
	// Alone with the hub: the run loop asks again, once.
	if a.settle() {
		t.Fatal("kakel ended with the hub running")
	}
	waitFor(t, a, "Exit's question again", func() bool { return len(a.st.Asks) == 1 })
	if n := prompts.Load(); n != 1 {
		t.Fatalf("%d question windows before the question again", n)
	}
	for range 3 {
		a.settle()
	}
	time.Sleep(50 * time.Millisecond)
	waitFor(t, a, "one question only", func() bool { return len(a.st.Asks) == 1 })
	if a.gone || a.hub.srv == nil {
		t.Fatal("kakel or the hub ended")
	}
	answer(t, a, "Exit kakel?", false)
	waitFor(t, a, "a window again", func() bool { return opened.Load() == 1 && !a.leaving })
}

// The last window closed, with no tray, while the hub runs: what the run
// loop does next asks Exit's question, and doesn't end kakel and the hub
// unasked as an empty kakel ends.
func TestTheLastWindowClosedAsksThroughTheRunLoop(t *testing.T) {
	withFakeAwake(t)
	a, _ := hubApp(t)
	a.traySet = Tray{}
	a.tray.on = false
	for len(a.wins) > 0 {
		a.windowClosed(a.wins[0])
	}
	if a.settle() || a.gone {
		t.Fatal("kakel ended with the hub, unasked")
	}
	waitFor(t, a, "Exit's question", func() bool { return len(a.st.Asks) == 1 })
	if q := a.st.Asks[0]; q.Title != "Exit kakel?" {
		t.Fatalf("it asks %q", q.Title)
	}
	answer(t, a, "Exit kakel?", true)
	waitFor(t, a, "kakel to leave", func() bool { return a.gone })
}

// One look at the firewall runs at a time, though the hub stops and
// starts again during it: the old look's answer says nothing, and the
// hub running now is looked at once it ends.
func TestTheFirewallLooksDontOverlap(t *testing.T) {
	withFakeAwake(t)
	var mu sync.Mutex
	running, most, looks := 0, 0, 0
	release := make(chan struct{})
	was, wasAfter := firewallCheck, hubFirewallAfter
	firewallCheck = func(context.Context, int, bool) []string {
		mu.Lock()
		running++
		looks++
		first := looks == 1
		most = max(most, running)
		mu.Unlock()
		if first {
			<-release
		}
		mu.Lock()
		running--
		mu.Unlock()
		if first {
			return []string{"the stopped hub's answer"}
		}
		return []string{"the running hub's answer"}
	}
	hubFirewallAfter = []time.Duration{time.Hour}
	t.Cleanup(func() { firewallCheck, hubFirewallAfter = was, wasAfter })
	count := func() (int, int) { mu.Lock(); defer mu.Unlock(); return looks, most }
	a, _ := hubApp(t)
	a.hub.looked = time.Time{}
	a.hubLookAtFirewall(false)
	waitFor(t, a, "the first look", func() bool { n, _ := count(); return n == 1 })
	// The hub stops and starts again quickly, and the page is shown.
	a.hubClose()
	if err := a.hubOpen(); err != nil {
		t.Fatal(err)
	}
	a.hub.looked = time.Time{}
	a.hubLookAtFirewall(false)
	a.handle(NetworkShown{})
	time.Sleep(50 * time.Millisecond)
	if n, _ := count(); n != 1 {
		t.Fatalf("%d looks while the first runs", n)
	}
	close(release)
	waitFor(t, a, "the running hub's answer", func() bool {
		h := a.st.Network.Hub
		return !a.hub.looking && h != nil && slices.Equal(h.Firewall, []string{"the running hub's answer"})
	})
	if n, m := count(); n != 2 || m != 1 {
		t.Fatalf("%d looks, %d at once", n, m)
	}
}

// A port that a program has on this computer's own address alone isn't
// free. On Windows, listening on every address doesn't show that.
func TestAPortOnThisComputersOwnAddressIsntFree(t *testing.T) {
	c, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if p := c.LocalAddr().(*net.UDPAddr).Port; udpPortFree(p) {
		t.Errorf("UDP port %d is called free while it is in use", p)
	}
}
