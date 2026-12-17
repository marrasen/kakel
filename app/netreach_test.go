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
	defer stuckAfter(what, 40*time.Second)()
	deadline := time.After(30 * time.Second)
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
			t.Fatalf("waited thirty seconds for %s", what)
		}
	}
}

// joined has a, a kakel of role, join l's network and l approve it.
func (l netLaptop) joined(t *testing.T, a *app, role network.Role, others ...*app) {
	t.Helper()
	inv := l.invite(t, role)
	a.handle(NetworkJoin{Invite: inv.Link})
	if role == network.RoleAdmin {
		answer(t, a, "No secrets yet", true)
	}
	waitAll(t, "the join", func() bool { return a.st.Network.Joining }, append(others, a)...)
	e, ok, err := l.m.Enrolment(t.Context(), inv.Invite.ID(), time.Now())
	if err != nil || !ok {
		t.Fatalf("no enrolment: %v, %v", ok, err)
	}
	if err := l.m.Approve(t.Context(), e, l.admin); err != nil {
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
