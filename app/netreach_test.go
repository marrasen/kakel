package app

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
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
	l := startNetLaptop(t)
	srv, desk := netApp(t), netApp(t)
	book, err := remote.LoadBook(filepath.Join(t.TempDir(), "servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	desk.book = book
	dir := t.TempDir()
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
}
