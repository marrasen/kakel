package app

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
)

// waitAll waits for ok, running what each of apps posts meanwhile.
func waitAll(t *testing.T, what string, ok func() bool, apps ...*app) {
	t.Helper()
	waitAllFor(t, 30*time.Second, what, ok, apps...)
}

// waitAllFor is waitAll for what may take longer, or shorter.
func waitAllFor(t *testing.T, within time.Duration, what string, ok func() bool, apps ...*app) {
	t.Helper()
	defer stuckAfter(what, within+10*time.Second)()
	deadline := time.After(within)
	for !ok() {
		ran := false
		for _, a := range apps {
			select {
			case f := <-a.events:
				f()
				ran = true
			default:
			}
		}
		if ran {
			continue
		}
		select {
		case <-time.After(10 * time.Millisecond):
		case <-deadline:
			t.Fatalf("waited %.0f seconds for %s", within.Seconds(), what)
		}
	}
}

// losesHubWithin is how long a kakel may take to notice that its hub stopped.
// The hub says goodbye, but over UDP a goodbye can be lost: then the kakel
// notices once the hub has been silent for 30 seconds. All kakels of a test
// share one pool of connections, so one that looks for the hub on the LAN gives
// the others new sockets too, maybe just as the goodbye comes.
const losesHubWithin = 45 * time.Second

// joined has a, a kakel of role, join l's network and l approve it.
func (l netLaptop) joined(t *testing.T, a *app, role network.Role, others ...*app) {
	t.Helper()
	inv := l.invite(t, role)
	a.handle(NetworkJoin{Invite: inv.Link})
	if role == network.RoleAdmin {
		answer(t, a, "No secrets yet", true)
	}
	waitAll(t, "the join", func() bool { return a.st.Network.Joining }, append(others, a)...)
	e, ok, err := l.enrolment(t.Context(), inv.Invite.ID())
	if err != nil || !ok {
		t.Fatalf("no enrolment: %v, %v", ok, err)
	}
	if err := l.approve(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the approval", func() bool { return a.st.Network.In }, append(others, a)...)
}

// device is the device in a's network called name.
func device(a *app, role string) (NetDevice, bool) {
	i := slices.IndexFunc(a.st.Network.Devices, func(d NetDevice) bool { return d.Role == role && !d.This })
	if i < 0 {
		return NetDevice{}, false
	}
	return a.st.Network.Devices[i], true
}

// A server kakel serves Everything to its network with no key added
// first, and a desktop of the network opens a window on it by its
// device ID: nothing is asked, no code, no fingerprint. The server lists
// the desktop as one of its kakels, let in.
func TestAKakelOpensAWindowOnAnotherByRoster(t *testing.T) {
	deskOnServer(t)
}

// deskOnServer is a server kakel and a desktop of l's network, with a
// window open from the desktop on the server, by roster.
func deskOnServer(t *testing.T) (l netLaptop, srv, desk *app) {
	t.Helper()
	l = startNetLaptop(t)
	srv, desk = netApp(t), netApp(t)
	book, err := remote.LoadBook(filepath.Join(testhome.Dir(t), "servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	desk.book = book
	dir := testhome.Dir(t)
	srv.serving.hostKey, srv.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	var out bytes.Buffer
	srv.out = &out
	t.Cleanup(func() { _ = srv.stopServing() })
	l.joined(t, srv, network.RoleServer)
	l.joined(t, desk, network.RoleAdmin, srv)
	// The server serves its network alone: no relay, no port, no key.
	if err := srv.serveNetworkOnly(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Network:") {
		t.Fatalf("kakel -serve does not say it serves the network:\n%s", out.String())
	}
	var server NetDevice
	waitAll(t, "the desktop to see the server online", func() bool {
		d, ok := device(desk, "server")
		server = d
		return ok && d.Online
	}, srv, desk)
	waitAll(t, "the server to let the desktop in", func() bool {
		d, ok := device(srv, "admin")
		return ok && d.LetIn && srv.netAllowed().Len() >= 2
	}, srv, desk)
	desk.handle(OpenKakel{Device: server.ID})
	id := machines.NetID(server.ID)
	waitAll(t, "the window on the server", func() bool {
		if len(desk.st.Asks) > 0 {
			t.Fatalf("opening the server asked %+v", desk.st.Asks)
		}
		return desk.machines.Get(id).Window != nil
	}, srv, desk)
	if desk.machines.Name(id) != server.Name {
		t.Fatalf("the window on the server is called %q, not %q", desk.machines.Name(id), server.Name)
	}
	if hosts := desk.book.Hosts(); len(hosts) > 0 {
		t.Fatalf("the server was saved in the server list: %+v", hosts)
	}
	waitAll(t, "the desktop's path to say relay", func() bool {
		d, _ := device(desk, "server")
		return d.Path == "relay"
	}, srv, desk)
	waitAll(t, "the server to have the desktop connected", func() bool { return len(srv.serving.clients) == 1 }, srv, desk)
	return l, srv, desk
}

// Open Window on a kakel goes to the tab that still runs there, not to one
// left here from a connection that ended.
func TestOpenWindowPassesATabThatEnded(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	server, _ := device(desk, "server")
	id := machines.NetID(server.ID)
	runs := func() []string { return runsOn(desk, id) }
	waitAll(t, "a tab on the server", func() bool { return len(runs()) == 1 }, srv, desk)
	first := runs()[0]
	if err := desk.disconnect(id); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the tab to end", func() bool { return len(runs()) == 0 }, srv, desk)
	if !slices.ContainsFunc(desk.st.Panes, func(p Pane) bool { return p.ID == first }) {
		t.Fatal("the tab that ended went away, so this test shows nothing")
	}
	desk.handle(OpenKakel{Device: server.ID})
	waitAll(t, "a new tab on the server", func() bool { return len(runs()) == 1 }, srv, desk)
	second := runs()[0]
	desk.handle(FocusPane{first})
	if desk.st.Focus != first {
		t.Fatalf("the focus is on %q, not on the tab that ended", desk.st.Focus)
	}
	desk.handle(OpenKakel{Device: server.ID})
	if desk.st.Focus != second {
		t.Errorf("Open Window went to %q, not to %q, which runs", desk.st.Focus, second)
	}
}

// A click on Open Window while the connection let go of is still closing
// opens a window, once that one is gone (#481).
func TestOpenWindowRightAfterDisconnect(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	server, _ := device(desk, "server")
	id := machines.NetID(server.ID)
	was := desk.machines.Get(id).Window
	if err := desk.disconnect(id); err != nil {
		t.Fatal(err)
	}
	if desk.machines.Get(id).Window != was {
		t.Fatal("the window let go of is gone already, so this test shows nothing")
	}
	desk.handle(OpenKakel{Device: server.ID})
	waitAll(t, "a tab over a new connection", func() bool {
		w := desk.machines.Get(id).Window
		return w != nil && w != was && slices.ContainsFunc(desk.st.Panes, func(p Pane) bool {
			return p.Machine == id && p.Kind == "" && !p.Ended
		})
	}, srv, desk)
}

// runsOn are the tabs here that run on machine id.
func runsOn(a *app, id machines.ID) (ids []string) {
	for _, p := range a.st.Panes {
		if p.Machine == id && p.Kind == "" && !p.Ended {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

// Open Window clicked while a connection without a tab is being made, as
// Reconnect makes one, opens a tab once it is there (#481). Clicked twice,
// it opens one.
func TestOpenWindowWhileConnecting(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	server, _ := device(desk, "server")
	id := machines.NetID(server.ID)
	waitAll(t, "a tab on the server", func() bool { return len(runsOn(desk, id)) == 1 }, srv, desk)
	if err := desk.disconnect(id); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the connection gone", func() bool { return desk.machines.Get(id).Window == nil }, srv, desk)
	if err := desk.reachWindow(ConnectWindow{Addr: string(id), ID: id, Only: true}, false, nil); err != nil {
		t.Fatal(err)
	}
	desk.handle(OpenKakel{Device: server.ID})
	desk.handle(OpenKakel{Device: server.ID})
	settledOn(t, srv, desk, id)
}

// Two clicks on Open Window while connected, with only a tab that ended
// here, open what is there once.
func TestOpenWindowTwiceOverATabThatEnded(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	server, _ := device(desk, "server")
	id := machines.NetID(server.ID)
	waitAll(t, "a tab on the server", func() bool { return len(runsOn(desk, id)) == 1 }, srv, desk)
	if err := desk.disconnect(id); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the connection gone", func() bool { return desk.machines.Get(id).Window == nil }, srv, desk)
	if err := desk.reachWindow(ConnectWindow{Addr: string(id), ID: id, Only: true}, false, nil); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "connected with no tab", func() bool { return desk.machines.Get(id).Window != nil }, srv, desk)
	desk.handle(OpenKakel{Device: server.ID})
	desk.handle(OpenKakel{Device: server.ID})
	settledOn(t, srv, desk, id)
}

// A connection that dropped by itself, with no tab here waiting for it:
// Open Window clicked at any moment of it opens one.
func TestOpenWindowAfterADrop(t *testing.T) {
	for _, when := range []string{"before it is heard", "after"} {
		t.Run(when, func(t *testing.T) {
			_, srv, desk := deskOnServer(t)
			server, _ := device(desk, "server")
			id := machines.NetID(server.ID)
			waitAll(t, "a tab on the server", func() bool { return len(runsOn(desk, id)) == 1 }, srv, desk)
			desk.handle(ClosePane{runsOn(desk, id)[0]})
			waitAll(t, "no tab on the server", func() bool { return len(runsOn(desk, id)) == 0 }, srv, desk)
			w := desk.machines.Get(id).Window
			for _, c := range slices.Clone(srv.serving.clients) {
				_ = c.Close()
			}
			if when == "after" {
				waitAll(t, "the drop heard", func() bool { return desk.machines.Get(id).Window != w }, srv, desk)
			} else {
				waitAll(t, "the connection gone", func() bool { return closed(w.Gone) }, srv, desk)
			}
			desk.handle(OpenKakel{Device: server.ID})
			settledOn(t, srv, desk, id)
		})
	}
}

// Disconnect takes back an Open Window still on its way.
func TestDisconnectTakesBackOpenWindow(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	server, _ := device(desk, "server")
	id := machines.NetID(server.ID)
	waitAll(t, "a tab on the server", func() bool { return len(runsOn(desk, id)) == 1 }, srv, desk)
	if err := desk.disconnect(id); err != nil {
		t.Fatal(err)
	}
	desk.handle(OpenKakel{Device: server.ID})
	if err := desk.disconnect(id); err != nil {
		t.Fatal(err)
	}
	quiet := time.Now().Add(time.Second)
	waitAll(t, "a second with nothing connected", func() bool {
		m := desk.machines.Get(id)
		if time.Now().Before(quiet) {
			return false
		}
		if m.Window != nil || m.Dialing != nil {
			t.Fatal("Disconnect didn't take back the window asked for")
		}
		return true
	}, srv, desk)
	if desk.starting != 0 {
		t.Errorf("%d panes are still counted as on their way", desk.starting)
	}
}

// settledOn waits for one tab to run on machine id over a connection that
// is up, and a second more for another that should not come, with nothing
// said to have failed.
func settledOn(t *testing.T, srv, desk *app, id machines.ID) {
	t.Helper()
	waitAll(t, "a tab on the server", func() bool {
		w := desk.machines.Get(id).Window
		return w != nil && !closed(w.Gone) && len(runsOn(desk, id)) > 0 && desk.starting == 0
	}, srv, desk)
	end := time.Now().Add(time.Second)
	waitAll(t, "a second more", func() bool { return time.Now().After(end) && desk.starting == 0 }, srv, desk)
	if got := runsOn(desk, id); len(got) != 1 {
		t.Errorf("the tabs %v run on the server, not one", got)
	}
	for _, n := range desk.st.Notices {
		if n.Kind == NoticeFailed {
			t.Errorf("it said %q: %s", n.Title, n.Body)
		}
	}
	if desk.kakelAsked[id] != nil || desk.tabsComing[id] != nil {
		t.Error("the window asked for is still on its way")
	}
}

// A version that replaces the roster at the same height, as one signed
// with the recovery code after a laptop was stolen, is taken as a change:
// a kakel it drops is hung up on at once.
func TestARosterForkAtTheTopHangsUpOnTheKakelItDrops(t *testing.T) {
	l, srv, desk := deskOnServer(t)
	held := *srv.net.roster
	before := srv.netAllowed().Len()
	fork := held
	fork.Devices = slices.DeleteFunc(slices.Clone(held.Devices), func(d network.Device) bool { return d.ID == desk.net.info.Device })
	_, r, err := network.Sign(fork, l.admin)
	if err != nil {
		t.Fatal(err)
	}
	if r.Version != held.Version || slices.Equal(r.Hash(), held.Hash()) {
		t.Fatalf("the fork is version %d, the roster held %d", r.Version, held.Version)
	}
	// The fork is only on the server, not on the relay: a sync still
	// running from before (the server telling how it was reached) may
	// bring the relay's roster back, so the fork is told again if so.
	waitAll(t, "the server to hang up on the dropped desktop and let in one kakel fewer", func() bool {
		if !slices.Equal(srv.net.roster.Hash(), r.Hash()) {
			srv.netKnows(r, srv.net.names)
		}
		return len(srv.serving.clients) == 0 && srv.netAllowed().Len() == before-1
	}, srv, desk)
}

// A kakel in a network connecting to a window that is no kakel of its
// network, as by quick connect, says nothing of its network there, even
// to a server that says it is in the same one, behind.
func TestAWindowNotOfTheNetworkHearsNothingOfIt(t *testing.T) {
	l := startNetLaptop(t)
	desk := netApp(t)
	l.joined(t, desk, network.RoleAdmin)
	said, ok := desk.net.cur.Load().Hello()
	if !ok {
		t.Fatal("the desktop holds no roster")
	}
	keyFile := filepath.Join(testhome.Dir(t), "id_ed25519")
	writeKey(t, keyFile)
	pub, err := os.ReadFile(keyFile + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	keys, err := serve.ParseAllowed(pub, "the test")
	if err != nil {
		t.Fatal(err)
	}
	host, err := serve.HostKey(filepath.Join(testhome.Dir(t), "host_key"))
	if err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	s, err := serve.Listen(serve.Config{Addr: "127.0.0.1:0", HostKey: host, Allowed: keys, OnError: func(error) {},
		Net: &serve.NetPeer{
			Of: func([]byte) bool { return true },
			Hello: func() (serve.NetHello, bool) {
				asked.Add(1)
				return serve.NetHello{Network: said.Network}, true
			},
			Heard: func(serve.NetHello) error { asked.Add(1); return nil },
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	t.Cleanup(func() {
		for _, name := range desk.machines.Windows() {
			_ = desk.disconnectWindow(name)
		}
	})
	desk.handle(ConnectWindow{Addr: s.Addr(), KeyFile: keyFile})
	waitAll(t, "the question about the host key", func() bool { return len(desk.st.Asks) > 0 }, desk)
	desk.handle(AskAnswered{ID: desk.st.Asks[0].ID, Yes: true})
	waitAll(t, "the window", func() bool { return len(desk.machines.Windows()) == 1 }, desk)
	// Some time for a meeting that would happen to happen.
	waitAll(t, "a moment", func() bool { time.Sleep(200 * time.Millisecond); return true }, desk)
	if n := asked.Load(); n != 0 {
		t.Fatalf("the desktop spoke of its network to a window not of it, %d times", n)
	}
}
