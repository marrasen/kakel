package app

import (
	"bytes"
	"crypto/ed25519"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
)

// Connections come back by themselves (#482): a kakel that was connected to another as either of them ended is
// connected to it again once both are there, with nothing asked and nothing said to have failed.

// endKakel ends a as quitting does: what to connect to again is kept, and its connections and the hub's are closed.
func endKakel(t *testing.T, a *app) {
	t.Helper()
	must(t, a.keepReconnect())
	a.gone = true
	a.stopRejoins()
	srv := a.serving.server
	a.serving.server = nil
	if a.net.stop != nil {
		a.net.stop()
	}
	a.net.door.Close()
	a.hangUp()
	if srv != nil {
		for _, c := range srv.Clients() {
			_ = c.Close()
		}
	}
}

// startAgain starts the kakel was again, with its folders, its settings and its server list, as after endKakel.
func startAgain(t *testing.T, was *app) *app {
	t.Helper()
	a := netApp(t)
	a.networkAt, a.settings, a.book = was.networkAt, was.settings, was.book
	a.serving.hostKey, a.serving.allowed = was.serving.hostKey, was.serving.allowed
	a.out = &bytes.Buffer{}
	t.Cleanup(func() { _ = a.stopServing() })
	a.loadNetwork()
	return a
}

// startServerAgain is startAgain for a server, which serves its network.
func startServerAgain(t *testing.T, was *app) *app {
	t.Helper()
	a := startAgain(t, was)
	must(t, a.serveNetworkOnly())
	return a
}

// deskKeeping is deskOnServer, the desktop keeping what it is connected to, as one started by a user does.
func deskKeeping(t *testing.T) (l netLaptop, srv, desk *app, id machines.ID) {
	t.Helper()
	l, srv, desk = deskOnServer(t)
	desk.settings = mustSettings(t)
	desk.reconnectAtStart()
	server, _ := device(desk, "server")
	id = machines.NetID(server.ID)
	waitAll(t, "a tab on the server", func() bool { return len(runsOn(desk, id)) == 1 }, srv, desk)
	return l, srv, desk, id
}

// moment runs what apps post for d.
func moment(t *testing.T, d time.Duration, apps ...*app) {
	t.Helper()
	end := time.Now().Add(d)
	waitAll(t, "a moment", func() bool { return time.Now().After(end) }, apps...)
}

// noFailures wants no notice of a that says something failed.
func noFailures(t *testing.T, a *app) {
	t.Helper()
	for _, n := range a.st.Notices {
		if n.Kind == NoticeFailed || strings.Contains(n.Title, "Couldn't") {
			t.Errorf("it said %q: %s", n.Title, n.Body)
		}
	}
}

// The hub's computer starts before the others are back at the hub: the first try finds nobody. It tries on, and is
// connected once the server is there, its tab open again.
func TestAKakelNotThereAtStartIsConnectedToOnceItComes(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	endKakel(t, desk)
	endKakel(t, srv)
	if got := desk.settings.Reconnect(); !slices.Equal(got, []string{string(id)}) {
		t.Fatalf("kept to connect to again %v, want %s", got, id)
	}

	desk = startAgain(t, desk)
	desk.reconnectAtStart()
	moment(t, 2*time.Second, desk)
	if desk.machines.Get(id).Window != nil {
		t.Fatal("connected to a kakel that is off, so this test shows nothing")
	}

	srv = startServerAgain(t, srv)
	waitAll(t, "the desktop connected to the server again, its tab open", func() bool {
		return desk.machines.Get(id).Window != nil && len(runsOn(desk, id)) == 1
	}, srv, desk)
	noFailures(t, desk)
}

// A kakel is tried at once as the hub says it is there, however long the wait for the next try is.
func TestAKakelSeenAtTheHubIsConnectedToAtOnce(t *testing.T) {
	slowRejoins(t)
	_, srv, desk, id := deskKeeping(t)
	endKakel(t, desk)
	endKakel(t, srv)
	desk = startAgain(t, desk)
	desk.reconnectAtStart()
	waitAll(t, "the desktop at the hub, waiting for the server", func() bool {
		r := desk.rejoins[id]
		return r != nil && !r.trying && r.tries > 0 && desk.net.roster != nil
	}, desk)
	srv = startServerAgain(t, srv)
	waitAll(t, "the desktop connected to the server again", func() bool { return len(runsOn(desk, id)) == 1 }, srv, desk)
	noFailures(t, desk)
}

// The other kakel starts again while this one runs on: the pane here waits, and shows a tab there again, with no new
// connection made by hand and no notice for each try.
func TestAKakelThatStartsAgainIsConnectedToAgain(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	pane := runsOn(desk, id)[0]
	waitAll(t, "the pane bound", func() bool { return len(desk.machines.Get(id).Window.Bound) == 1 }, srv, desk)
	srv.publish()
	endKakel(t, srv)
	waitAll(t, "the pane to wait", func() bool { return desk.paneNamed(pane).Reconnecting }, srv, desk)
	moment(t, 2*time.Second, desk)
	srv = startServerAgain(t, srv)
	must(t, srv.open("", Placement{}))
	srv.publish()
	waitAll(t, "the pane to show a tab there again", func() bool {
		p := desk.paneNamed(pane)
		return desk.machines.Get(id).Window != nil && !p.Reconnecting && !p.Ended && desk.rejoins[id] == nil
	}, srv, desk)
	if got := runsOn(desk, id); !slices.Equal(got, []string{pane}) {
		t.Errorf("back, the panes on it are %v, want %s alone", got, pane)
	}
	lost := 0
	for _, n := range desk.st.Notices {
		if strings.HasPrefix(n.Title, "Couldn't") {
			t.Errorf("it said %q: %s", n.Title, n.Body)
		}
		if strings.Contains(n.Title+n.Body, "onnection") {
			lost++
		}
	}
	if lost > 1 {
		t.Errorf("it said %d times that the connection went: %+v", lost, desk.st.Notices)
	}
}

// A connection that the user turned off stays off as kakel starts again: one disconnected while it was up, and one
// disconnected or cleared while it was still waited for.
func TestAConnectionTurnedOffStaysOff(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	endKakel(t, desk)
	endKakel(t, srv)
	off := map[string]func(a *app){
		"Disconnect": func(a *app) { must(t, a.disconnect(id)) },
		"Clear":      func(a *app) { a.clearMachine(id) },
	}
	for name, turnOff := range off {
		must(t, desk.settings.PutReconnect([]string{string(id)}))
		desk = startAgain(t, desk)
		desk.reconnectAtStart()
		waitAll(t, "the desktop to wait for the server", func() bool { return desk.rejoins[id] != nil }, desk)
		turnOff(desk)
		if desk.rejoins[id] != nil || desk.machines.Get(id).Dropped {
			t.Errorf("after %s it is still waited for", name)
		}
		endKakel(t, desk)
		if got := desk.settings.Reconnect(); len(got) != 0 {
			t.Errorf("after %s, kept to connect to again: %v", name, got)
		}
	}
	// Turned off while up
	must(t, desk.settings.PutReconnect([]string{string(id)}))
	srv, desk = startServerAgain(t, srv), startAgain(t, desk)
	desk.reconnectAtStart()
	waitAll(t, "the desktop connected", func() bool { return len(runsOn(desk, id)) == 1 }, srv, desk)
	must(t, desk.disconnect(id))
	waitAll(t, "the connection gone", func() bool { return desk.machines.Get(id).Window == nil }, srv, desk)
	endKakel(t, desk)
	desk = startAgain(t, desk)
	desk.reconnectAtStart()
	moment(t, time.Second, srv, desk)
	if desk.rejoins[id] != nil || desk.machines.Get(id).Window != nil || desk.machines.Get(id).Dialing != nil {
		t.Error("turned off, it is connected to as kakel starts again")
	}
}

// A kakel removed from the network is never connected to again: not where it was waited for as the news came, and
// not where it was removed while this kakel was closed.
func TestARemovedKakelIsNotConnectedToAgain(t *testing.T) {
	for name, closed := range map[string]bool{"while waited for": false, "while closed": true} {
		t.Run(name, func(t *testing.T) {
			l, srv, desk, id := deskKeeping(t)
			device, _ := id.NetDevice()
			endKakel(t, desk)
			endKakel(t, srv)
			remove := func() {
				_, err := l.m.Remove(t.Context(), netmember.RemoveRequest{Device: device, Admin: l.admin})
				must(t, err)
			}
			if closed {
				remove()
			}
			desk = startAgain(t, desk)
			desk.reconnectAtStart()
			if !closed {
				waitAll(t, "the desktop to wait for the server", func() bool { return desk.rejoins[id] != nil && desk.net.roster != nil }, desk)
				remove()
			}
			waitAll(t, "the desktop to know it was removed", func() bool {
				if desk.net.roster == nil {
					return false
				}
				_, in := desk.net.roster.Device(device)
				return !in
			}, desk)
			moment(t, time.Second, desk)
			if desk.rejoins[id] != nil || desk.startReconnect[id] || desk.machines.Get(id).Dropped {
				t.Error("removed, it is still waited for")
			}
			endKakel(t, desk)
			if got := desk.settings.Reconnect(); len(got) != 0 {
				t.Errorf("removed, it is kept to connect to again: %v", got)
			}
		})
	}
}

// Open Window on a kakel that is waited for and off says once why it can't, and goes on waiting. Once the kakel is
// there, its tab opens, once.
func TestOpenWindowOnAKakelWaitedForSaysSoOnce(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	device, _ := id.NetDevice()
	endKakel(t, desk)
	endKakel(t, srv)
	desk = startAgain(t, desk)
	desk.reconnectAtStart()
	waitAll(t, "the desktop to wait for the server", func() bool { return desk.rejoins[id] != nil && desk.net.roster != nil }, desk)
	desk.handle(OpenKakel{Device: device})
	failed := func() (n int) {
		for _, no := range desk.st.Notices {
			if strings.HasPrefix(no.Title, "Couldn't") {
				n++
			}
		}
		return n
	}
	waitAll(t, "it to say why", func() bool { return failed() > 0 }, desk)
	moment(t, 2*time.Second, desk)
	if n := failed(); n != 1 {
		t.Errorf("it said %d times that it couldn't: %+v", n, desk.st.Notices)
	}
	if desk.rejoins[id] == nil {
		t.Fatal("it waits no more")
	}
	srv = startServerAgain(t, srv)
	waitAll(t, "a tab on the server", func() bool { return len(runsOn(desk, id)) > 0 }, srv, desk)
	moment(t, time.Second, srv, desk)
	if n := len(runsOn(desk, id)); n != 1 {
		t.Errorf("%d tabs opened, want one", n)
	}
}

// Two kakels each with a window on the other, both started again at once: each is connected to the other once, and
// stays so.
func TestBothEndsComingBackMakeOneConnectionEach(t *testing.T) {
	l := startNetLaptop(t)
	one, two := netApp(t), netApp(t)
	for _, a := range []*app{one, two} {
		book, err := remote.LoadBook(filepath.Join(testhome.Dir(t), "servers.json"))
		must(t, err)
		dir := testhome.Dir(t)
		a.book, a.settings = book, mustSettings(t)
		a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
		a.out = &bytes.Buffer{}
	}
	t.Cleanup(func() { _ = one.stopServing(); _ = two.stopServing() })
	l.joined(t, one, network.RoleAdmin)
	l.joined(t, two, network.RoleAdmin, one)
	must(t, one.serveNetworkOnly())
	must(t, two.serveNetworkOnly())
	toTwo, toOne := machines.NetID(two.net.info.Device), machines.NetID(one.net.info.Device)
	waitAll(t, "both to know and see each other", func() bool {
		return one.machines.IsKakel(toTwo) && two.machines.IsKakel(toOne) && one.net.online[two.net.info.Device] && two.net.online[one.net.info.Device]
	}, one, two)
	one.reconnectAtStart()
	two.reconnectAtStart()
	up := func() bool {
		return one.machines.Get(toTwo).Window != nil && two.machines.Get(toOne).Window != nil && len(runsOn(one, toTwo)) > 0 && len(runsOn(two, toOne)) > 0
	}
	must(t, one.reachWindow(ConnectWindow{Addr: string(toTwo), ID: toTwo}, false, nil))
	must(t, two.reachWindow(ConnectWindow{Addr: string(toOne), ID: toOne}, false, nil))
	waitAll(t, "each connected to the other", up, one, two)
	endKakel(t, one)
	endKakel(t, two)

	one, two = startServerAgain(t, one), startServerAgain(t, two)
	one.reconnectAtStart()
	two.reconnectAtStart()
	waitAll(t, "each connected to the other again", up, one, two)
	first, second := one.machines.Get(toTwo).Window, two.machines.Get(toOne).Window
	moment(t, 2*time.Second, one, two)
	if one.machines.Get(toTwo).Window != first || two.machines.Get(toOne).Window != second {
		t.Error("a connection that was made was replaced")
	}
	for _, a := range []*app{one, two} {
		if n := len(a.serving.clients); n != 1 {
			t.Errorf("%d connections came in from the other, want one", n)
		}
		noFailures(t, a)
	}
}

// A kakel in Machines, reached by its address, that isn't there as kakel starts is connected to once it is.
func TestASavedKakelNotThereAtStartIsConnectedToOnceItIs(t *testing.T) {
	a, b, keyFile := ownApps(t)
	connectOwn(t, a, b, keyFile, 1)
	id := b.st.Panes[0].Machine
	addr := a.st.Serving.Addr
	must(t, b.disconnectWindow(id))
	pumpBoth(t, a, b, "the connection to go", func() bool { return b.machines.Get(id).Window == nil })
	b.remove(b.st.Panes[0].ID)
	// The connection may be closed already: only that it no longer serves matters
	_ = a.stopServing()
	must(t, b.settings.PutReconnect([]string{string(id)}))
	b.reconnectAtStart()
	pumpBoth(t, a, b, "the first try to fail", func() bool { r := b.rejoins[id]; return r != nil && r.tries > 0 })
	noFailures(t, b)
	_, port, err := net.SplitHostPort(addr)
	must(t, err)
	must(t, a.startServing(StartServing{Port: port}))
	pumpBoth(t, a, b, "its tab open again", func() bool { return len(b.st.Panes) == 1 && b.machines.Get(id).Window != nil })
	noFailures(t, b)
}

// What to connect to again is written down as it changes, for a computer that loses its power.
func TestWhatToConnectToAgainIsKeptAsItChanges(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	desk.publish()
	if got := desk.settings.Reconnect(); !slices.Equal(got, []string{string(id)}) {
		t.Errorf("connected, kept %v", got)
	}
	for _, c := range srv.serving.clients {
		_ = c.Close()
	}
	waitAll(t, "the connection to drop", func() bool { return desk.rejoins[id] != nil }, desk)
	desk.publish()
	if got := desk.settings.Reconnect(); !slices.Equal(got, []string{string(id)}) {
		t.Errorf("dropped, kept %v", got)
	}
	must(t, desk.disconnect(id))
	waitAll(t, "the connection gone", func() bool { return desk.machines.Get(id).Window == nil }, srv, desk)
	desk.publish()
	if got := desk.settings.Reconnect(); len(got) != 0 {
		t.Errorf("disconnected, kept %v", got)
	}
}

// savedOff is b with a kakel in Machines, at an address, that was connected as kakel last ended.
func savedOff(t *testing.T, b *app, addr, keyFile string) machines.ID {
	t.Helper()
	host, _, err := net.SplitHostPort(addr)
	must(t, err)
	must(t, b.book.Put(remote.Host{Name: "tower", Address: host, Port: portAt(t, addr), Window: true, Identities: []string{keyFile}}, ""))
	b.st.Saved = b.book.Hosts()
	h, _ := b.book.Lookup("tower")
	must(t, b.settings.PutReconnect([]string{h.ID}))
	return machines.ID(h.ID)
}

func portAt(t *testing.T, addr string) int {
	t.Helper()
	a, err := net.ResolveTCPAddr("tcp", addr)
	must(t, err)
	return a.Port
}

// As kakel starts with the computer, its question for the key's passphrase is up as Wi-Fi or a VPN comes up. The user
// goes on typing: the question stays.
func TestTheQuestionAtStartOutlivesTheNetworkChanging(t *testing.T) {
	a, b, keyFile := ownApps(t)
	connectOwn(t, a, b, keyFile, 1)
	id := b.st.Panes[0].Machine
	must(t, b.disconnectWindow(id))
	pumpBoth(t, a, b, "the connection to go", func() bool { return b.machines.Get(id).Window == nil })
	b.remove(b.st.Panes[0].ID)
	// The key has a passphrase
	raw, err := os.ReadFile(keyFile)
	must(t, err)
	key, err := ssh.ParseRawPrivateKey(raw)
	must(t, err)
	block, err := ssh.MarshalPrivateKeyWithPassphrase(*key.(*ed25519.PrivateKey), "", []byte("open sesame"))
	must(t, err)
	must(t, os.WriteFile(keyFile, pem.EncodeToMemory(block), 0o600))

	must(t, b.settings.PutReconnect([]string{string(id)}))
	b.st.Asks, b.st.Notices = nil, nil
	b.reconnectAtStart()
	pumpBoth(t, a, b, "the question for the passphrase", func() bool { return len(b.st.Asks) > 0 })
	ask := b.st.Asks[0].ID
	// As watchWake says that the addresses changed
	b.wokeFor(id, b.rejoins[id])
	end := time.Now().Add(2 * time.Second)
	pumpBoth(t, a, b, "a moment", func() bool { return time.Now().After(end) })
	if !slices.ContainsFunc(b.st.Asks, func(q Ask) bool { return q.ID == ask }) {
		t.Fatalf("the network changed, and the question the user was answering is gone; the questions are %+v and the notices %+v", b.st.Asks, b.st.Notices)
	}
	b.handle(AskAnswered{ID: ask, Yes: true, Answers: []string{"open sesame"}})
	pumpBoth(t, a, b, "it connected, once the question was answered", func() bool { return b.machines.Get(id).Window != nil })
	noFailures(t, b)
}

// The network changes while the first try is on its way, as Wi-Fi comes up, before it got to ask: the next one asks.
func TestWhatTheFirstTryWouldHaveAskedIsAskedByTheNext(t *testing.T) {
	_, b, keyFile := ownApps(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	t.Cleanup(func() { _ = l.Close() })
	id := savedOff(t, b, l.Addr().String(), keyFile)
	b.reconnectAtStart()
	b.wokeFor(id, b.rejoins[id])
	r := b.rejoins[id]
	waitFor(t, b, "the next try", func() bool { return !r.soon && r.trying })
	if !r.asks || len(b.st.Notices) > 0 {
		t.Errorf("the next try may ask: %v, and it said %+v", r.asks, b.st.Notices)
	}
}

// The other kakel turned the key away, and the tries stopped. Another key file is typed in Machines: it is tried.
func TestANewKeyFileInMachinesIsTriedThoughTheTriesStopped(t *testing.T) {
	a, b, good := ownApps(t)
	connectOwn(t, a, b, good, 1)
	id := b.st.Panes[0].Machine
	must(t, b.disconnectWindow(id))
	pumpBoth(t, a, b, "the connection to go", func() bool { return b.machines.Get(id).Window == nil })
	b.remove(b.st.Panes[0].ID)
	_, other, err := ed25519.GenerateKey(nil)
	must(t, err)
	block, err := ssh.MarshalPrivateKey(other, "")
	must(t, err)
	wrong := filepath.Join(testhome.Dir(t), "wrong_key")
	must(t, os.WriteFile(wrong, pem.EncodeToMemory(block), 0o600))
	h, _ := b.machines.Saved(id)
	h.Identities = []string{wrong}
	must(t, b.book.Put(h, h.Name))
	must(t, b.settings.PutReconnect([]string{string(id)}))
	b.reconnectAtStart()
	pumpBoth(t, a, b, "the tries to stop", func() bool { r := b.rejoins[id]; return r != nil && r.stuck })
	h.Identities = []string{good}
	must(t, b.saveServer(SaveServer{Host: h, Under: h.Name}))
	pumpBoth(t, a, b, "it connected with the new key", func() bool { return b.machines.Get(id).Window != nil && len(b.st.Panes) == 1 })
}

// The other kakel comes back an hour later with no tabs. A shell opens there, and the keyboard stays where the user
// types.
func TestAServerBackWithNoTabsDoesNotTakeTheKeyboard(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	endKakel(t, desk)
	endKakel(t, srv)
	desk = startAgain(t, desk)
	desk.reconnectAtStart()
	must(t, desk.open("", Placement{}))
	mine := desk.st.Focus
	moment(t, 2*time.Second, desk)
	if desk.st.Focus != mine || desk.machines.Get(id).Window != nil {
		t.Fatal("nothing to show: connected already")
	}
	srv = startServerAgain(t, srv)
	waitAll(t, "a tab on the server", func() bool { return len(runsOn(desk, id)) == 1 }, srv, desk)
	if desk.st.Focus != mine {
		t.Errorf("the user typed in %s, and the keyboard went to %s, a shell on the server", mine, desk.st.Focus)
	}
}

// The address of a kakel that is waited for is changed in Machines, as it has a new one: it is connected to there.
func TestANewAddressInMachinesIsTried(t *testing.T) {
	a, b, keyFile := ownApps(t)
	connectOwn(t, a, b, keyFile, 1)
	id := b.st.Panes[0].Machine
	good := a.st.Serving.Addr
	must(t, b.disconnectWindow(id))
	pumpBoth(t, a, b, "the connection to go", func() bool { return b.machines.Get(id).Window == nil })
	b.remove(b.st.Panes[0].ID)
	// Where it was before: nobody is there
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	old := portAt(t, l.Addr().String())
	must(t, l.Close())
	h, _ := b.machines.Saved(id)
	h.Port = old
	must(t, b.book.Put(h, h.Name))
	must(t, b.settings.PutReconnect([]string{string(id)}))
	b.reconnectAtStart()
	pumpBoth(t, a, b, "the first try to fail", func() bool { r := b.rejoins[id]; return r != nil && r.tries > 0 && !r.trying })
	h.Port = portAt(t, good)
	must(t, b.saveServer(SaveServer{Host: h, Under: h.Name}))
	end := time.Now().Add(8 * time.Second)
	pumpBoth(t, a, b, "a connection to the new address, or 8 seconds", func() bool {
		return b.machines.Get(id).Window != nil || time.Now().After(end)
	})
	if b.machines.Get(id).Window == nil {
		t.Errorf("its address is %s now, and after 8 seconds kakel still tries %s", good, b.rejoins[id].again.Addr)
	}
}

// The user clicks a kakel that is off while a quiet try of it is under way, which at a computer that is switched off
// is most of the time. It fails, and they are told.
func TestAClickDuringAQuietTrySaysWhyItFailed(t *testing.T) {
	_, b, keyFile := ownApps(t)
	// Takes connections, and says nothing, until it is closed
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	var held []net.Conn
	came := make(chan net.Conn, 16)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			came <- c
		}
	}()
	id := savedOff(t, b, l.Addr().String(), keyFile)
	b.reconnectAtStart()
	held = append(held, <-came)
	must(t, l.Close())
	b.handle(OpenOn{Machine: id})
	for _, c := range held {
		_ = c.Close()
	}
	waitFor(t, b, "the try to fail", func() bool { r := b.rejoins[id]; return r != nil && r.tries > 0 })
	moment(t, 5*time.Second, b)
	if len(b.st.Notices) == 0 {
		t.Errorf("the user clicked + on its card, it failed, and nothing says so; its panes are %+v", b.st.Panes)
	}
}

// A disconnect as a try succeeds: the connection the user turned off doesn't come up.
func TestADisconnectAsATrySucceedsCounts(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	for _, c := range srv.serving.clients {
		_ = c.Close()
	}
	waitAll(t, "the desktop to try again", func() bool { return desk.rejoins[id] != nil && desk.rejoins[id].trying }, srv, desk)
	// It gets through, and the program's goroutine is busy meanwhile
	waitAll(t, "the desktop in at the server", func() bool { return len(srv.serving.clients) == 1 }, srv)
	time.Sleep(500 * time.Millisecond)
	if desk.machines.Get(id).Window != nil {
		t.Fatal("connected already, so this shows nothing")
	}
	must(t, desk.disconnect(id))
	moment(t, 2*time.Second, srv, desk)
	if desk.machines.Get(id).Window != nil {
		t.Error("disconnected by the user, it is connected")
	}
}

// The other kakel starts again, lending keys to servers, and asks its user whether to turn Everything on. Until they
// answer it turns this one away. It is connected to once they said yes, and nothing says that it no longer lets this
// one in.
func TestAKakelThatOnlyLendsKeysYetIsTriedOn(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	desk.st.Notices = nil
	endKakel(t, srv)
	waitAll(t, "the desktop to wait", func() bool { return desk.rejoins[id] != nil }, desk)
	srv = startAgain(t, srv)
	// As it does while it lends a key to a server kakel, and Everything is off
	waitAll(t, "the server to know its network", func() bool { return srv.net.roster != nil && srv.net.reached }, srv)
	srv.netLendServe(true)
	if srv.net.lend.server == nil {
		t.Fatal("it lends nothing, so this shows nothing")
	}
	moment(t, 6*time.Second, srv, desk)
	for _, n := range desk.st.Notices {
		if strings.HasPrefix(n.Title, "Couldn't") {
			t.Errorf("it said %q: %s", n.Title, n.Body)
		}
	}
	// Turn On
	must(t, srv.serveNetworkOnly())
	end := time.Now().Add(15 * time.Second)
	waitAll(t, "a connection, or 15 seconds", func() bool { return desk.machines.Get(id).Window != nil || time.Now().After(end) }, srv, desk)
	if desk.machines.Get(id).Window == nil {
		t.Error("Everything is on there again, and this kakel never connects")
	}
}

// A list that can't be written, as on a full or read-only disk, is said once as it changes, and written once it can be.
func TestAListThatCantBeWrittenIsTriedAgain(t *testing.T) {
	was := keepAgainAfter
	keepAgainAfter = 200 * time.Millisecond
	t.Cleanup(func() { keepAgainAfter = was })
	_, b, keyFile := ownApps(t)
	id := savedOff(t, b, "127.0.0.1:1", keyFile)
	b.reconnectAtStart()
	b.publish()
	// A folder in its place can't be written over, on any system
	at := b.settings.Path()
	must(t, os.Rename(at, at+".aside"))
	must(t, os.MkdirAll(filepath.Join(at, "in it"), 0o700))
	b.st.Notices = nil
	must(t, b.disconnect(id))
	for range 5 {
		b.publish()
	}
	if n := len(b.st.Notices); n != 1 {
		t.Errorf("it said %d times that the list can't be kept: %+v", n, b.st.Notices)
	}
	must(t, os.RemoveAll(at))
	must(t, os.Rename(at+".aside", at))
	b.publish()
	waitFor(t, b, "the list to be right, with nothing changed", func() bool { return len(b.settings.Reconnect()) == 0 })
	if n := len(b.st.Notices); n != 1 {
		t.Errorf("it said %d times that the list can't be kept: %+v", n, b.st.Notices)
	}
}

// The other kakel is back and its connection drops again at once, as while it starts. Its tab opens once it is back
// for good, and no notice says that it couldn't.
func TestADropAsTheFirstShellOpensIsTriedAgain(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	endKakel(t, desk)
	endKakel(t, srv)
	desk = startAgain(t, desk)
	desk.reconnectAtStart()
	srv = startServerAgain(t, srv)
	// It has no tab, so a shell is asked for
	waitAll(t, "a shell on its way", func() bool {
		w := desk.machines.Get(id).Window
		return w != nil && desk.tabsComing[id] != nil && closed(w.Serve.Listed())
	}, srv, desk)
	dropAll(srv)
	waitAll(t, "the desktop to see it drop", func() bool { return desk.rejoins[id] != nil && desk.machines.Get(id).Window == nil }, srv, desk)
	waitAll(t, "the desktop connected again", func() bool { return desk.machines.Get(id).Window != nil }, srv, desk)
	moment(t, 3*time.Second, srv, desk)
	if n := len(runsOn(desk, id)); n != 1 {
		t.Errorf("connected again, it shows %d tabs there, want one", n)
	}
	noFailures(t, desk)
}
