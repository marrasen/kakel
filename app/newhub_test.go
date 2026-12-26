package app

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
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
	a, b, c, d, e, f := searchHubEvery, hubWatchEvery, hubMoveAgain, hubAskFirst, hubAskWait, hubStartedEvery
	searchHubEvery, hubWatchEvery, hubMoveAgain, hubAskFirst, hubAskWait, hubStartedEvery = 200*time.Millisecond, 20*time.Millisecond, 200*time.Millisecond, 2*time.Second, 0, 100*time.Millisecond
	t.Cleanup(func() {
		searchHubEvery, hubWatchEvery, hubMoveAgain, hubAskFirst, hubAskWait, hubStartedEvery = a, b, c, d, e, f
	})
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
	waitAllFor(t, losesHubWithin, "both to lose the hub", both(false), a, b)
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
	if strings.Contains(s.Text, l.code.String()) || !strings.Contains(s.Text, a.st.Network.Code) || !strings.Contains(s.Text, "Hub address: 127.0.0.1\nUDP port: ") {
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
	if n := lastSaid(b, "is Home's hub now"); !strings.Contains(n.Body, "Signed with the recovery sheet.") {
		t.Errorf("the other desktop doesn't say who is the hub, and how: %+v", b.st.Notices)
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

// lastSaid is the last notice a shows whose title ends with end.
func lastSaid(a *app, end string) Notice {
	for _, n := range slices.Backward(a.st.Notices) {
		if strings.HasSuffix(n.Title, end) {
			return n
		}
	}
	return Notice{}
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
	if q.Title != "A new hub for Home?" || !strings.Contains(q.Text, "says it is Home's new hub. Did you do this?") || q.No != "No" || !q.Careful {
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
	end := time.Now().Add(300 * time.Millisecond)
	waitAll(t, "a moment", func() bool {
		if len(b.st.Asks) > 0 {
			t.Fatal("turned down, it asks again")
		}
		return time.Now().After(end)
	}, a, b)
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
	desk, laps, port := hubAndKakels(t, 1)
	return desk, laps[0], port
}

// hubAndKakels is hubAndLaptop with n laptops and desktops beside the hub.
func hubAndKakels(t *testing.T, n int) (desk *app, laps []*app, port int) {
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
	l := netLaptop{of: desk, m: desk.net.m, admin: admin}
	all := []*app{desk}
	for range max(n, 1) {
		k := netApp(t)
		t.Cleanup(k.hubClose)
		l.joined(t, k, network.RoleAdmin, all...)
		all = append(all, k)
	}
	waitAll(t, "all to reach the hub", func() bool {
		for _, k := range all {
			k.showNetwork()
			if !k.st.Network.Reached || !sameRoster(desk, k) {
				return false
			}
		}
		return true
	}, all...)
	return desk, all[1:], desk.hub.port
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
	by := desk.net.names[lap.net.info.Device]
	if n := lastSaid(desk, "is Home's hub now"); by == "" || n.Title != by+" is Home's hub now" || !strings.Contains(n.Body, "Signed by "+desk.kakelTold(lap.net.info.Device)+".") {
		t.Errorf("the desktop doesn't say who moved the hub: %+v", desk.st.Notices)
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
	waitAllFor(t, losesHubWithin, "the laptop to lose the hub", func() bool { lap.showNetwork(); return !lap.st.Network.Reached }, lap)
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
	// Its folder opens as a hub that stopped leaves it.
	again.hubClose()
	dir, err := again.hubDir()
	if err != nil {
		t.Fatal(err)
	}
	srv, err := relay.NewNetworkServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Close(); err != nil {
		t.Error(err)
	}
}

// An old hub that serves, and that nobody tells, asks again by itself, and
// stands down: also when the new hub didn't run yet the first time, as here.
func TestAnOldHubThatServesAsksAgain(t *testing.T) {
	was := hubAskSoon
	hubAskSoon = time.Second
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
	asked := time.Now().Add(hubAskSoon + 500*time.Millisecond)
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
	waitAll(t, "the old hub to have asked once", func() bool { return time.Now().After(asked) }, desk)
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

// A hub added, one reached another way, and one dropped, in steps that each
// look harmless, are each said on the other computers, with who signed them.
func TestEachChangeOfTheHubsIsSaid(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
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
	name, by := lap.net.names[desk.net.info.Device], lap.kakelTold(desk.net.info.Device)
	step := func(edit func(*network.Roster)) {
		t.Helper()
		// Each on its own here, not as a flood of them (tellNews).
		lap.net.news = newsCount{}
		next := lap.net.roster.Next()
		edit(&next)
		sr, r, err := network.Sign(next, admin)
		if err != nil {
			t.Fatal(err)
		}
		if err := lap.net.m.Store.PutRoster(sr); err != nil {
			t.Fatal(err)
		}
		lap.netKnows(r, lap.net.names)
	}
	lap.net.stop()
	pin := bytes.Repeat([]byte{7}, 32)
	step(func(r *network.Roster) {
		r.Relays = append(r.Relays, network.Relay{Address: network.HubAddress(), Pin: pin, Hub: &network.Hub{Port: 24001, Hosts: []string{"hub.example"}}})
	})
	if n := lastSaid(lap, "is a hub of Home too now"); n.Title != "The hub at hub.example, UDP port 24001 is a hub of Home too now" || !strings.Contains(n.Body, "Signed by "+by+".") {
		t.Errorf("a hub added is said as %+v", n)
	}
	for what, c := range map[string]struct {
		edit func(*network.Relay)
		says string
	}{
		"its port":    {func(r *network.Relay) { r.Hub.Port = 24002 }, "It is at hub.example, UDP port 24002 now, and was at hub.example, UDP port 24001. Signed by " + by + "."},
		"TCP":         {func(r *network.Relay) { r.Hub.TCP = true }, "It is reached over TCP too now. Signed by " + by + "."},
		"for phones":  {func(r *network.Relay) { r.WireGuard = &network.RelayWG{Key: pin, Port: 24003} }, "Phones reach it another way now. Signed by " + by + "."},
		"its address": {func(r *network.Relay) { r.Hub.Hosts = []string{"other.example"} }, "It is at other.example, "},
	} {
		before := lap.net.roster.Relays[1]
		had := lap.st.Notices[len(lap.st.Notices)-1].ID
		step(func(r *network.Roster) { c.edit(&r.Relays[1]) })
		if n := lastSaid(lap, "is reached another way as Home's hub"); n.ID != had+1 || !strings.HasPrefix(n.Body, c.says) {
			t.Errorf("%s changed is said as %+v", what, n)
		}
		step(func(r *network.Roster) { r.Relays[1] = before })
	}
	step(func(r *network.Roster) { r.Relays = r.Relays[1:] })
	if n := lastSaid(lap, "is no longer a hub of Home"); n.Title != name+" is no longer a hub of Home" || !strings.Contains(n.Body, "Signed by "+by+".") {
		t.Errorf("a hub dropped is said as %+v", n)
	}
	// Two versions are held before the first is taken in: each is said once.
	hub := lap.net.roster.Relays[0].Address
	lap.net.news = newsCount{}
	var took []*network.Roster
	for i, edit := range []func(*network.Hub){func(h *network.Hub) { h.Port = 24010 }, func(h *network.Hub) { h.TCP = !h.TCP }} {
		next := lap.net.roster.Next()
		if i > 0 {
			next = took[0].Next()
		}
		edit(next.Relays[slices.IndexFunc(next.Relays, func(x network.Relay) bool { return x.Address == hub })].Hub)
		sr, r, err := network.Sign(next, admin)
		if err != nil {
			t.Fatal(err)
		}
		if err := lap.net.m.Store.PutRoster(sr); err != nil {
			t.Fatal(err)
		}
		took = append(took, r)
	}
	last := lap.st.Notices[len(lap.st.Notices)-1].ID
	for _, r := range took {
		lap.netKnows(r, lap.net.names)
	}
	i := slices.IndexFunc(lap.st.Notices, func(n Notice) bool { return n.ID > last })
	if said := lap.st.Notices[max(i, 0):]; len(said) != 2 || said[0].Body == said[1].Body {
		t.Errorf("two changes are said as %+v", said)
	}
	for _, n := range lap.st.Notices {
		if strings.Contains(n.Title+n.Body, ".invalid") {
			t.Errorf("a notice shows the made-up name: %+v", n)
		}
	}
}

// Two computers became the hub on their own. Both say that the network went
// two ways, and the recovery sheet, on one, settles it for that side.
func TestASplitIsSaidAndHealed(t *testing.T) {
	l, a, b := deadHub(t)
	for i, x := range []*app{a, b} {
		v, err := x.vault()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := v.Secret(x.net.info.AdminItem)
		if err != nil {
			t.Fatal(err)
		}
		admin, err := decodeAdmin(raw)
		if err != nil {
			t.Fatal(err)
		}
		rl := network.Relay{Address: network.HubAddress(), Pin: bytes.Repeat([]byte{byte(i + 1)}, 32),
			Hub: &network.Hub{Device: x.net.info.Device, Port: 24001 + i}}
		if err := x.net.m.TakeOverHub(t.Context(), netmember.TakeOverHub{Old: l.addr, Hub: rl, Admin: admin}); err != nil {
			t.Fatal(err)
		}
	}
	give := func(from, to *app) {
		rs, err := from.net.m.Store.Rosters(0)
		if err != nil {
			t.Fatal(err)
		}
		to.netHanded(t.Context(), to.net.m, rs)
	}
	give(a, b)
	give(b, a)
	waitAll(t, "both to say so", func() bool { return a.st.Network.Split != nil && b.st.Network.Split != nil }, a, b)
	for _, x := range []*app{a, b} {
		if n := lastSaid(x, "went two ways"); !strings.Contains(n.Body, "recovery sheet settles it") || !x.st.Network.Split.Heals {
			t.Errorf("a split is said as %+v", n)
		}
	}
	a.handle(NetworkHeal{Sheet: "nothing"})
	if a.st.Network.Form != "split" || !strings.Contains(a.st.Network.Problem, "no recovery code") {
		t.Fatalf("a sheet with no code said %q", a.st.Network.Problem)
	}
	a.handle(NetworkHeal{Sheet: "Recovery code: " + l.code.String()})
	a.handle(asIs(sheetListed(t, a, b), "", nil, nil))
	waitAll(t, "the new sheet", func() bool { return a.st.Network.Sheet != nil }, a, b)
	if a.st.Network.Split != nil || strings.Contains(a.st.Network.Sheet.Text, l.code.String()) {
		t.Errorf("settled, it shows %+v", a.st.Network.Split)
	}
	give(a, b)
	t.Cleanup(netmember.SetNow(func() time.Time { return time.Now().Add(netmember.ForkWaitLong + time.Minute) }))
	// The dead hub is waited for on the other side, an hour in all.
	waitAll(t, "the other side to follow", func() bool {
		give(a, b)
		_, _ = b.net.m.SettleFork(t.Context())
		return sameRoster(a, b) && b.st.Network.Split == nil
	}, a, b)
}

// A move whose old hub died before it answered is tried on, and no more
// once this computer is the hub with the sheet: nothing is said of it, and
// the hub here is left alone.
func TestADeadMoveIsDropped(t *testing.T) {
	l, a, b := deadHub(t)
	m, old := a.net.m, a.net.roster.Relays[0]
	next := a.net.roster.Next()
	next.Relays = []network.Relay{{Address: network.HubAddress(), Pin: bytes.Repeat([]byte{5}, 32),
		Hub: &network.Hub{Device: a.net.info.Device, Port: old.Hub.Port}}}
	sr, _, err := network.Sign(next, l.admin)
	if err != nil {
		t.Fatal(err)
	}
	// As MoveHub leaves it (moving.json), the answer not heard.
	raw, err := json.Marshal(map[string]any{"roster": sr, "old": old})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.Dir, "moving.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if !m.MovingHub() {
		t.Fatal("the test has no move under way")
	}
	a.handle(NetworkNewHub{})
	a.handle(NetworkNewHubGo{Sheet: l.code.String()})
	waitAll(t, "the hub here", func() bool { return a.st.Network.Hub != nil && a.st.Network.Hub.Runs }, a, b)
	port := a.hub.port
	is := func() (n int) {
		for _, x := range a.st.Notices {
			if x.Title == "This computer is Home's hub now" {
				n++
			}
		}
		return n
	}
	before := is()
	// The next try comes.
	a.hubMoveOn(m, old, "laptop", 0)
	end := time.Now().Add(time.Second)
	waitAll(t, "a moment", func() bool { return time.Now().After(end) }, a, b)
	if m.MovingHub() {
		t.Error("the dead move is still under way")
	}
	if n := lastSaid(a, "Couldn't move the hub here"); n.Title != "" || a.hub.port != port || is() != before {
		t.Errorf("the dead move says %+v, the hub's port went from %d to %d, and it is the hub %d times", n, port, a.hub.port, is()-before+1)
	}
}

// Looking at the hub in a folder another kakel may run changes nothing in
// it: not the record being written.
func TestLookingAtAHubLeavesItsRecords(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	dir, err := desk.hubDir()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, relay.RecordsFile)
	f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"half":`); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	was, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := freshApp(t)
	other.networkAt = desk.networkAt
	if !other.hubOwned() {
		t.Error("the hub in the folder isn't seen")
	}
	// As a kakel whose roster names another hub looks.
	r := *lap.net.roster
	r.Relays = []network.Relay{{Address: network.HubAddress(), Pin: bytes.Repeat([]byte{9}, 32), Hub: &network.Hub{Port: 24001}}}
	other.net.roster, other.net.info = &r, desk.net.info
	other.hubWas(desk.net.m)
	now, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(now, was) {
		t.Errorf("looking took %d bytes off the records of a hub that runs", len(was)-len(now))
	}
}

// A dead hub goes off the network from its row, with the code of the sheet.
func TestADeadHubIsTakenOffWithTheCode(t *testing.T) {
	l, a, b := deadHub(t)
	// A second hub is named, that doesn't answer either.
	next := a.net.roster.Next()
	next.Relays = append(next.Relays, network.Relay{Address: network.HubAddress(), Pin: bytes.Repeat([]byte{7}, 32),
		Hub: &network.Hub{Port: 24001, Hosts: []string{"127.0.0.1"}}})
	sr, r, err := network.Sign(next, l.admin)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []*app{a, b} {
		if err := x.net.m.Store.PutRoster(sr); err != nil {
			t.Fatal(err)
		}
		x.netKnows(r, x.net.names)
	}
	a.handle(NetworkRelayRemove{Relay: l.addr})
	waitAll(t, "the question", func() bool { return len(a.st.Asks) > 0 }, a, b)
	q := a.st.Asks[0]
	if !q.Later.Open || !strings.Contains(q.Later.Text, "recovery sheet") || strings.Contains(q.Text, "kakel -network-accept-hub") || strings.Contains(q.Title+q.Text, ".invalid") {
		t.Fatalf("it asks %+v", q)
	}
	waitAll(t, "the list", func() bool { return !removing(a).Later.Wait }, a, b)
	a.handle(asIs(removing(a), " ", nil, nil))
	if p := removing(a).Problem; !strings.Contains(p, "Only your recovery sheet does that") {
		t.Errorf("with nothing typed it says %q", p)
	}
	a.handle(asIs(removing(a), l.code.String(), nil, nil))
	waitAll(t, "the new sheet", func() bool { return a.st.Network.Sheet != nil }, a, b)
	if rs := a.net.roster.Relays; len(rs) != 1 || rs[0].Hub.Port != 24001 {
		t.Fatalf("the hubs are %+v", rs)
	}
	waitAll(t, "the question to go", func() bool { return len(a.st.Asks) == 0 }, a, b)
}

// A computer's name keeps its own letters, also first in a sentence.
func TestAHubsNameKeepsItsLetters(t *testing.T) {
	for name, want := range map[string]string{"robin-desktop": "robin-desktop", "nas": "nas",
		"the hub at home.example, UDP port 24001": "The hub at home.example, UDP port 24001", "another computer": "Another computer"} {
		if got := startSentence(name); got != want {
			t.Errorf("%q starts a sentence as %q", name, got)
		}
	}
	_, a, b := deadHub(t)
	if got := a.st.Network.HubElse.Name; got != a.hubCalledFirst(a.net.roster.Relays[0]) {
		t.Errorf("the hub elsewhere is called %q", got)
	}
	_ = b
}

// A hub that gathers reads this kakel's key while Replace Keys swaps it: under
// -race, the read doesn't race the swap.
func TestAGatheringReadsTheKeyAsItIsReplaced(t *testing.T) {
	l := startNetLaptop(t)
	a := netApp(t)
	k, err := netmember.NewAdminKey()
	must(t, err)
	read := make(chan int)
	go func() {
		n := 0
		for range 200 {
			n += len(a.gathering(l.m, nil).Key)
		}
		read <- n
	}()
	_, err = l.m.ReplaceKeys(t.Context(), l.admin, k, "item 2")
	if n := <-read; n != 200*ed25519.PrivateKeySize {
		t.Errorf("it read %d bytes of keys", n)
	}
	must(t, err)
}
