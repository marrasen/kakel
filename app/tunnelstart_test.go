package app

import (
	"net"
	"testing"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// tunnelAtStart is dialApp with a tunnel saved to connect automatically over the server host, as kakel starts.
func tunnelAtStart(t *testing.T, host machines.ID) (a *app, answering func()) {
	t.Helper()
	a, answering = dialApp(t)
	set, err := settingsIn(t)
	if err != nil {
		t.Fatal(err)
	}
	a.settings = set
	t.Cleanup(a.stopRejoins)
	saved := settings.SavedTunnel{Host: string(host), HostID: string(host), Kind: remote.LocalForward.String(),
		Listen: "127.0.0.1:0", Target: echoServer(t), Auto: true}
	if err := a.saveTunnel(saved); err != nil {
		t.Fatal(err)
	}
	return a, answering
}

// offServer saves a server called "off" that takes no connections.
func offServer(t *testing.T, a *app) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if err := a.book.Put(remote.Host{Name: "off", Address: "127.0.0.1", Port: port, User: "tester"}, ""); err != nil {
		t.Fatal(err)
	}
	idsAsNames(t, a.book)
}

// A server with a tunnel that connects automatically is connected to as kakel starts, asking what signing in needs,
// and the tunnel opens.
func TestAServerWithAnAutomaticTunnelIsConnectedToAtStart(t *testing.T) {
	a, answering := tunnelAtStart(t, "srv")
	a.connectTunnelServers()
	waitFor(t, a, "the tunnel", func() bool {
		answering()
		return len(a.st.Tunnels) == 1 && a.st.Tunnels[0].Live
	})
	if a.rejoins["srv"] != nil || a.machines.Get("srv").Dropped {
		t.Fatal("connected, it is still tried")
	}
}

// A server that isn't there as kakel starts is tried again, until its tunnel no longer connects automatically.
func TestAServerNotThereAtStartIsTriedUntilItsTunnelGoes(t *testing.T) {
	slowRejoins(t)
	a, _ := tunnelAtStart(t, "off")
	offServer(t, a)
	a.connectTunnelServers()
	waitFor(t, a, "the first try to fail", func() bool { r := a.rejoins["off"]; return r != nil && !r.trying })
	if len(a.st.Notices) > 0 {
		t.Fatalf("not there yet, it says %+v", a.st.Notices)
	}
	saved := a.st.SavedTunnels[0]
	was := saved
	saved.Auto = false
	a.handle(EditTunnel{Was: was, Machine: "off", Auto: false, Tunnel: remote.Tunnel{Kind: remote.LocalForward, Listen: saved.Listen, Target: saved.Target}})
	if a.rejoins["off"] != nil || a.machines.Get("off").Dropped {
		t.Fatal("with nothing to open, it is still tried")
	}
}

// A server whose host key the user turns down as kakel starts is not tried again, and kakel says why.
func TestAServerTurnedDownAtStartIsNotTriedAgain(t *testing.T) {
	slowRejoins(t)
	a, _ := tunnelAtStart(t, "srv")
	a.connectTunnelServers()
	waitFor(t, a, "the host key question", func() bool { return len(a.st.Asks) > 0 })
	a.handle(AskAnswered{ID: a.st.Asks[0].ID})
	waitFor(t, a, "the tries to stop", func() bool { return a.rejoins["srv"] == nil })
	if len(a.st.Notices) != 1 || a.st.Notices[0].Title != "Couldn't connect to srv" || len(a.st.Tunnels) != 0 {
		t.Fatalf("turned down, it shows %+v and %+v", a.st.Tunnels, a.st.Notices)
	}
}

// Only saved servers that aren't kakels are connected to for their tunnels.
func TestOnlySavedServersAreConnectedToForTunnels(t *testing.T) {
	a, _ := tunnelAtStart(t, "srv")
	quiet := settings.SavedTunnel{Host: "gone", HostID: "gone", Kind: remote.LocalForward.String(), Listen: "127.0.0.1:0", Target: "127.0.0.1:1", Auto: true}
	if err := a.saveTunnel(quiet); err != nil {
		t.Fatal(err)
	}
	if got := a.tunnelServers(); len(got) != 1 || got[0] != "srv" {
		t.Fatalf("the servers to connect to are %v", got)
	}
}
