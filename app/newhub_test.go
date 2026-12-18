package app

import (
	"bytes"
	"crypto/ed25519"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// quickNewHub shortens the waits of a new hub.
func quickNewHub(t *testing.T) {
	t.Helper()
	withFakeAwake(t)
	a, b, c, d := searchHubEvery, hubWatchEvery, hubMoveAgain, hubAskFirst
	searchHubEvery, hubWatchEvery, hubMoveAgain, hubAskFirst = 200*time.Millisecond, 20*time.Millisecond, 200*time.Millisecond, 2*time.Second
	t.Cleanup(func() { searchHubEvery, hubWatchEvery, hubMoveAgain, hubAskFirst = a, b, c, d })
}

// deadHub is a network whose hub is on a computer that just died, with
// two desktops in it.
func deadHub(t *testing.T) (l netLaptop, a, b *app) {
	t.Helper()
	quickNewHub(t)
	l = startHubLaptop(t)
	a, b = netApp(t), netApp(t)
	t.Cleanup(a.hubClose)
	l.joined(t, a, network.RoleAdmin)
	l.joined(t, b, network.RoleAdmin, a)
	both := func(reached bool) func() bool {
		return func() bool {
			a.showNetwork()
			b.showNetwork()
			return a.st.Network.Reached == reached && b.st.Network.Reached == reached && len(a.net.roster.Devices) == 3
		}
	}
	waitAll(t, "both to reach the hub", both(true), a, b)
	// Synced too: cut in the middle of a sync, that fails first, slowly.
	synced := func(x *app) bool { h := x.net.relays[l.addr]; return h != nil && h.synced }
	waitAll(t, "both to have synced", func() bool { return synced(a) && synced(b) }, a, b)
	_ = l.srv.Close()
	waitAll(t, "both to lose the hub", both(false), a, b)
	return l, a, b
}

func sameRoster(a, b *app) bool {
	return a.net.roster != nil && b.net.roster != nil && bytes.Equal(a.net.roster.Hash(), b.net.roster.Hash())
}

// The hub's computer dies. Another takes its place with the recovery
// sheet: the third finds it at the old address by itself, and is asked
// nothing. A new sheet is shown, and the old code is no use any more.
func TestMakeThisComputerTheHubWithTheSheet(t *testing.T) {
	l, a, b := deadHub(t)
	if e := a.st.Network.HubElse; e == nil || e.Reached || a.st.Network.Hub != nil {
		t.Fatalf("the hub elsewhere is shown as %+v", e)
	}
	before := a.net.roster.Version
	a.handle(NetworkNewHub{})
	n := a.st.Network.NewHub
	if n == nil || n.Port != a.net.roster.Relays[0].Hub.Port {
		t.Fatalf("becoming the hub is shown as %+v: %+v", n, a.st.Notices)
	}
	if a.hub.srv == nil || a.hub.srv.Owned() {
		t.Fatal("the hub here doesn't gather")
	}
	waitAll(t, "the other desktop heard from", func() bool { return len(a.st.Network.NewHub.Heard) == 1 }, a, b)
	if m := a.st.Network.NewHub.Missing; len(m) != 1 || m[0] != "laptop" {
		t.Errorf("not heard from: %v", m)
	}
	if a.net.roster.Version != before || b.net.roster.Version != before {
		t.Fatal("gathering signed a roster")
	}
	a.handle(NetworkNewHubGo{Sheet: "Recovery sheet for Home"})
	if p := a.st.Network.Problem; a.st.Network.Form != "newhub" || !strings.Contains(p, "no recovery code in that") {
		t.Fatalf("a sheet with no code said %q", p)
	}
	a.handle(NetworkNewHubGo{Sheet: "Recovery sheet for Home\nRecovery code: " + l.code.String() + "\n"})
	waitAll(t, "the new sheet", func() bool { return a.st.Network.Sheet != nil }, a, b)
	s := a.st.Network.Sheet
	if strings.Contains(s.Text, l.code.String()) || !strings.Contains(s.Text, a.st.Network.Code) || !strings.Contains(s.Text, "127.0.0.1, UDP port") {
		t.Errorf("the new sheet says %q", s.Text)
	}
	if !a.hub.srv.Owned() || a.st.Network.Hub == nil || !a.st.Network.Hub.Runs || !a.hubKept().On || a.st.Network.NewHub != nil {
		t.Fatalf("the hub here is shown as %+v", a.st.Network.Hub)
	}
	waitAll(t, "both at the new hub", func() bool {
		a.showNetwork()
		b.showNetwork()
		if len(b.st.Asks) > 0 {
			t.Fatalf("the other desktop asks %+v", b.st.Asks[0])
		}
		return sameRoster(a, b) && a.st.Network.Reached && b.st.Network.Reached
	}, a, b)
	if !slices.ContainsFunc(b.st.Notices, func(n Notice) bool { return strings.HasSuffix(n.Title, "is Home's hub now") }) {
		t.Errorf("the other desktop doesn't say who is the hub: %+v", b.st.Notices)
	}
	a.handle(NetworkCopy{What: "sheet"})
	if c := a.st.Notices[len(a.st.Notices)-1]; c.Clipboard != s.Text || !c.Forget {
		t.Errorf("Copy copied %q", c.Clipboard)
	}
	a.handle(NetworkCodeSaved{})
	if a.st.Network.Sheet != nil {
		t.Error("kept on paper, the sheet is still shown")
	}
}

// goWithoutTheSheet has a become the hub with no recovery sheet.
func goWithoutTheSheet(t *testing.T, a *app, others ...*app) {
	t.Helper()
	a.handle(NetworkNewHub{})
	a.handle(NetworkNewHubGo{Without: true})
	waitAll(t, "what it costs to be said", func() bool { return len(a.st.Asks) > 0 }, append(others, a)...)
	if q := a.st.Asks[0]; !strings.Contains(q.Text, "Yes") || !strings.Contains(q.Text, "kakel -network-accept-hub") {
		t.Fatalf("going on without the sheet asks %q", q.Text)
	}
	answer(t, a, "Go on without the recovery sheet?", true)
	waitAll(t, "the hub here", func() bool { return a.st.Network.Hub != nil && a.st.Network.Hub.Runs }, append(others, a)...)
	if a.st.Network.Code != "" {
		t.Error("the recovery code changed without the sheet")
	}
}

// Without the sheet the other desktop asks. A No keeps to the old hub,
// and can be changed on the page.
func TestANewHubWithoutTheSheetAsks(t *testing.T) {
	_, a, b := deadHub(t)
	goWithoutTheSheet(t, a, b)
	waitAll(t, "the question", func() bool { return len(b.st.Asks) > 0 }, a, b)
	q := b.st.Asks[0]
	if !strings.HasSuffix(q.Title, "says it is Home's new hub.") || q.No != "No" || !q.Careful {
		t.Fatalf("it asks %+v", q)
	}
	if strings.Contains(q.Title+q.Text+q.Facts[0].Name, ".invalid") {
		t.Errorf("the question shows the made-up name: %+v", q)
	}
	if b.st.Network.HubAsk == nil {
		t.Error("the page doesn't ask too")
	}
	b.handle(AskAnswered{ID: q.ID})
	waitAll(t, "the no taken", func() bool { return b.st.Network.HubNo != nil && b.st.Network.HubAsk == nil }, a, b)
	if sameRoster(a, b) {
		t.Fatal("a no took the new hub")
	}
	// Asked again by the calls that go on, it isn't a question again.
	b.netAskNewHubs(b.net.ctx, b.net.m)
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); {
		waitAll(t, "a moment", func() bool { return true }, a, b)
		if len(b.st.Asks) > 0 {
			t.Fatal("turned down, it asks again")
		}
		time.Sleep(10 * time.Millisecond)
	}
	b.handle(NetworkHubAnswer{Hash: b.st.Network.HubNo.Hash, Yes: true})
	waitAll(t, "the other at the new hub", func() bool { b.showNetwork(); return sameRoster(a, b) && b.st.Network.Reached }, a, b)
	if b.st.Network.HubNo != nil {
		t.Error("taken, it is still shown as turned down")
	}
}

// On a server, kakel -network-accept-hub asks, in a process of its own,
// and the kakel that runs there follows.
func TestAServerAcceptsANewHubByTheCommand(t *testing.T) {
	_, a, b := deadHub(t)
	b.opts.serve.on = true
	root, err := b.networkRoot()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := acceptHubAt(strings.NewReader(""), &out, root); err != nil || !strings.Contains(out.String(), "No new hub waits") {
		t.Fatalf("with none waiting: %v, %q", err, out.String())
	}
	goWithoutTheSheet(t, a, b)
	waitAll(t, "the question", func() bool { return b.net.hubAsk != nil }, a, b)
	if len(b.st.Asks) > 0 {
		t.Fatal("a server asks in a dialog")
	}
	for _, c := range []struct{ typed, says string }{{"", "no answer"}, {"maybe\n", "type yes or no"}} {
		if err := acceptHubAt(strings.NewReader(c.typed), &out, root); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("typed %q: %v", c.typed, err)
		}
	}
	out.Reset()
	if err := acceptHubAt(strings.NewReader("no\n"), &out, root); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "says it is Home's new hub. Did you do this?") || strings.Contains(out.String(), ".invalid") {
		t.Errorf("it asked %q", out.String())
	}
	waitAll(t, "the no seen", func() bool { return b.net.hubAsk == nil && b.net.hubNo != nil }, a, b)
	if sameRoster(a, b) {
		t.Fatal("a no took the new hub")
	}
	if err := acceptHubAt(strings.NewReader("yes\n"), &out, root); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the server at the new hub", func() bool { b.showNetwork(); return sameRoster(a, b) && b.st.Network.Reached }, a, b)
}

// Cancelled, nothing was signed, and the port is free again.
func TestBecomingTheHubIsCancelled(t *testing.T) {
	_, a, b := deadHub(t)
	before := a.net.roster.Version
	a.handle(NetworkNewHub{})
	port := a.hub.port
	a.handle(NetworkNewHubStop{})
	if a.st.Network.NewHub != nil || a.hub.srv != nil || a.hubKept().On || a.net.roster.Version != before {
		t.Fatalf("cancelled, it shows %+v", a.st.Network.NewHub)
	}
	c, err := net.ListenPacket("udp", ":"+strconv.Itoa(port))
	if err != nil {
		t.Fatalf("cancelled, the hub holds its port: %v", err)
	}
	_ = c.Close()
	a.handle(NetworkNewHub{})
	if a.st.Network.NewHub == nil {
		t.Fatalf("tried again: %+v", a.st.Notices)
	}
	_ = b
}

// While the hub answers, nobody takes its place with the sheet.
func TestALiveHubIsNotTakenOver(t *testing.T) {
	quickNewHub(t)
	l := startHubLaptop(t)
	a := netApp(t)
	l.joined(t, a, network.RoleAdmin)
	waitFor(t, a, "the hub", func() bool { a.showNetwork(); return a.st.Network.Reached })
	a.handle(NetworkNewHub{})
	if a.st.Network.NewHub != nil || !slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return strings.Contains(n.Body, "use Move the hub here…") }) {
		t.Fatalf("a hub that answers was to be taken over: %+v", a.st.Notices)
	}
}

// wokenUp is a kakel started again on a's network.
func wokenUp(t *testing.T, a *app) *app {
	t.Helper()
	b, _ := freshApp(t)
	b.networkAt, b.secretsAt = a.networkAt, a.secretsAt
	t.Cleanup(b.hubClose)
	b.loadNetwork()
	return b
}

// hubAndLaptop is a desktop that runs the hub, and a laptop in its
// network.
func hubAndLaptop(t *testing.T) (desk, lap *app, port int) {
	t.Helper()
	quickNewHub(t)
	was := hubPortOf
	t.Cleanup(func() { hubPortOf = was })
	// Both run on this computer.
	hubPortOf = func(int) int {
		p, err := pickHubPort()
		if err != nil {
			t.Error(err)
		}
		return p
	}
	desk, _ = hubApp(t)
	v, err := desk.vault()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := v.Secret(desk.net.info.AdminItem)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := decodeAdmin(raw)
	if err != nil {
		t.Fatal(err)
	}
	lap = netApp(t)
	t.Cleanup(lap.hubClose)
	l := netLaptop{m: desk.net.m, admin: admin}
	l.joined(t, lap, network.RoleAdmin, desk)
	waitAll(t, "both to reach the hub", func() bool {
		desk.showNetwork()
		lap.showNetwork()
		return desk.st.Network.Reached && lap.st.Network.Reached && sameRoster(desk, lap)
	}, desk, lap)
	return desk, lap, desk.hub.port
}

// Move the hub here…: the laptop becomes the hub with the desktop's yes,
// and its key for phones. The desktop's hub stops, its folder is gone,
// and its port free; both go on at the new hub, and nobody is asked.
func TestMoveTheHubHereInTheApp(t *testing.T) {
	desk, lap, port := hubAndLaptop(t)
	wg := lap.net.roster.Relays[0].WireGuard.Key
	if e := lap.st.Network.HubElse; e == nil || !e.Reached {
		t.Fatalf("the hub elsewhere: %+v", e)
	}
	lap.handle(NetworkMoveHub{})
	answer(t, lap, "Move the hub here?", true)
	waitAll(t, "the hub on the laptop", func() bool { return lap.st.Network.Hub != nil && lap.st.Network.Hub.Runs }, desk, lap)
	waitAll(t, "the desktop to stand down", func() bool { return desk.hub.srv == nil }, desk, lap)
	waitAll(t, "both at the new hub", func() bool {
		desk.showNetwork()
		lap.showNetwork()
		return desk.st.Network.Reached && lap.st.Network.Reached && sameRoster(desk, lap)
	}, desk, lap)
	if len(desk.st.Asks) > 0 {
		t.Errorf("a planned move asks %+v", desk.st.Asks[0])
	}
	if got := lap.net.roster.Relays[0]; !bytes.Equal(got.WireGuard.Key, wg) || got.Hub.Moves != 1 {
		t.Errorf("the new hub in the roster: %+v", got)
	}
	if key, _ := lap.hub.srv.WireGuardKey(); !bytes.Equal(key[:], wg) {
		t.Error("the new hub has another key for phones: their codes are dead")
	}
	if dir, _ := desk.hubDir(); func() bool { _, err := os.Stat(dir); return err == nil }() {
		t.Error("the old hub's folder is still there")
	}
	c, err := net.ListenPacket("udp", ":"+strconv.Itoa(port))
	if err != nil {
		t.Fatalf("the old hub holds its port: %v", err)
	}
	_ = c.Close()
	if !slices.ContainsFunc(desk.st.Notices, func(n Notice) bool { return n.Title == "This computer is no longer Home's hub" }) {
		t.Errorf("standing down wasn't said: %+v", desk.st.Notices)
	}
	if lap.net.m.MovingHub() {
		t.Error("the move is still under way")
	}
}

// The laptop's kakel stops right after the old hub gave its place up:
// started again, it goes on, and is the hub.
func TestAMoveGoesOnWhenKakelStarts(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	old := lap.net.roster.Relays[0]
	pin, err := lap.hubFolderFor(old)
	if err != nil {
		t.Fatal(err)
	}
	var admin ed25519.PrivateKey
	v, err := lap.vault()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := v.Secret(lap.net.info.AdminItem)
	if err != nil {
		t.Fatal(err)
	}
	if admin, err = decodeAdmin(raw); err != nil {
		t.Fatal(err)
	}
	if err := lap.net.m.MoveHub(t.Context(), admin, old.Address, network.Relay{Address: network.HubAddress(), Pin: pin,
		Hub: &network.Hub{Device: lap.net.info.Device, Port: lap.hubKept().Port, Hosts: old.Hub.Hosts}}); err != nil {
		t.Fatal(err)
	}
	lap.net.stop()
	again := wokenUp(t, lap)
	waitAll(t, "the hub on the laptop", func() bool { return again.hub.srv != nil && again.hub.srv.Owned() }, desk, again)
	waitAll(t, "the desktop to stand down", func() bool { return desk.hub.srv == nil }, desk, again)
	waitAll(t, "the move over", func() bool { return !again.net.m.MovingHub() }, desk, again)
}

// The old hub wakes up after another computer took its place: it asks
// where the home's name leads, finds the new one, and never serves.
func TestAnOldHubWakesUpAndStandsDown(t *testing.T) {
	desk, lap, port := hubAndLaptop(t)
	hubPortOf = func(old int) int { return old }
	desk.hubClose()
	desk.net.stop()
	waitAll(t, "the laptop to lose the hub", func() bool { lap.showNetwork(); return !lap.st.Network.Reached }, lap)
	lap.handle(NetworkNewHub{})
	lap.handle(NetworkNewHubGo{Sheet: desk.st.Network.Code})
	if desk.st.Network.Code == "" {
		t.Fatal("the test has no recovery code")
	}
	waitAll(t, "the hub on the laptop", func() bool { return lap.st.Network.Hub != nil && lap.st.Network.Hub.Runs }, lap)
	if lap.hub.port != port {
		t.Fatalf("the new hub has port %d, and the others know %d", lap.hub.port, port)
	}
	woke := wokenUp(t, desk)
	waitAll(t, "the old hub to hold the new roster", func() bool { return sameRoster(lap, woke) }, lap, woke)
	waitAll(t, "the old hub to say it stands down", func() bool {
		return slices.ContainsFunc(woke.st.Notices, func(n Notice) bool { return n.Title == "This computer is no longer Home's hub" })
	}, lap, woke)
	if woke.hub.srv != nil || woke.hubKept().On || woke.st.Network.Hub != nil {
		t.Fatalf("the old hub runs: %+v", woke.st.Network.Hub)
	}
	waitAll(t, "the old hub's kakel at the new hub", func() bool { woke.showNetwork(); return woke.st.Network.Reached }, lap, woke)
}

// The old hub never stopped: it was only out of reach. Told by the new
// hub's kakel, it stands down though it asked nobody.
func TestAnOldHubThatRunsIsTold(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	old := lap.net.roster.Relays[0]
	pin, err := lap.hubFolderFor(old)
	if err != nil {
		t.Fatal(err)
	}
	code, err := network.ParseRecoveryCode(desk.st.Network.Code)
	if err != nil {
		t.Fatal(err)
	}
	rl := network.Relay{Address: network.HubAddress(), Pin: pin, Hub: &network.Hub{Device: lap.net.info.Device, Port: lap.hubKept().Port}}
	if err := lap.net.m.TakeOverHub(t.Context(), netmember.TakeOverHub{Old: old.Address, Hub: rl, Code: &code}); err != nil {
		t.Fatal(err)
	}
	// It stopped before its hub was given the roster, too: started again,
	// the hub is.
	lap.hubKeepQuietly(func(k *hubKept) { k.On = true })
	lap.net.stop()
	again := wokenUp(t, lap)
	waitAll(t, "the hub on the laptop", func() bool { return again.hub.srv != nil && again.hub.srv.Owned() }, desk, again)
	waitAll(t, "the old hub to stand down", func() bool { return desk.hub.srv == nil && sameRoster(desk, again) }, desk, again)
	if _, err := relay.NewNetworkServer(again.networkAt + "/hub"); err != nil {
		t.Error(err)
	}
}

// An old hub that serves, and that nobody tells, asks again by itself, and
// stands down.
func TestAnOldHubThatServesAsksAgain(t *testing.T) {
	was := hubAskSoon
	hubAskSoon = 4 * time.Second
	t.Cleanup(func() { hubAskSoon = was })
	desk, lap, _ := hubAndLaptop(t)
	old := lap.net.roster.Relays[0]
	pin, err := lap.hubFolderFor(old)
	if err != nil {
		t.Fatal(err)
	}
	code, err := network.ParseRecoveryCode(desk.st.Network.Code)
	if err != nil {
		t.Fatal(err)
	}
	// The laptop's kakel ends, and only its hub runs: it tells nobody.
	m, port := lap.net.m, lap.hubKept().Port
	lap.net.stop()
	rl := network.Relay{Address: network.HubAddress(), Pin: pin, Hub: &network.Hub{Device: lap.net.info.Device, Port: port}}
	if err := m.TakeOverHub(t.Context(), netmember.TakeOverHub{Old: old.Address, Hub: rl, Code: &code}); err != nil {
		t.Fatal(err)
	}
	dir, err := lap.hubDir()
	if err != nil {
		t.Fatal(err)
	}
	srv, err := relay.NewNetworkServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	if err := m.FoundHub(srv); err != nil {
		t.Fatal(err)
	}
	at := "127.0.0.1:" + strconv.Itoa(port)
	if _, err := srv.StartHub(at, desk.net.roster.DoorKey); err != nil {
		t.Fatal(err)
	}
	desk.net.m.SetHubAt(old.Address, append(desk.net.m.HubAt(old.Address), at))
	if desk.hub.srv == nil {
		t.Fatal("the old hub doesn't serve")
	}
	waitAll(t, "the old hub to stand down", func() bool { return desk.hub.srv == nil && desk.net.roster.RelayByPin(pin) != nil }, desk)
}

// Remove from network… on the kakel that runs the only hub says to give
// the network another first, and offers it.
func TestRemovingTheHubsKakelOffersAnotherHub(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	lap.handle(NetworkRemove{Device: desk.net.info.Device})
	waitAll(t, "the question", func() bool { return len(lap.st.Asks) > 0 }, desk, lap)
	q := lap.st.Asks[0]
	if !strings.HasSuffix(q.Title, "is Home's hub") || q.Yes != "Move the hub here…" {
		t.Fatalf("removing the hub's kakel asks %+v", q)
	}
	lap.handle(AskAnswered{ID: q.ID, Yes: true})
	answer(t, lap, "Move the hub here?", false)
	if _, in := lap.net.roster.Device(desk.net.info.Device); !in {
		t.Fatal("the hub's kakel was removed")
	}
}
