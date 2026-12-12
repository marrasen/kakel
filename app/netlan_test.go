package app

import (
	"bytes"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
)

// onNets has this computer seem to be on nets alone, for the test.
func onNets(t *testing.T, nets ...lanNet) {
	t.Helper()
	was := lanNets
	lanNets = func() []lanNet { return slices.Clone(nets) }
	t.Cleanup(func() { lanNets = was })
}

// A network is home where the relay was reached at a LAN address of it,
// in the prefix the connection went out from; not where the relay is
// public, or private on some other network.
func TestTheRelayOnTheLANMakesItHome(t *testing.T) {
	home := lanNet{Addr: netip.MustParseAddr("192.168.1.20"), Prefix: netip.MustParsePrefix("192.168.1.0/24"), Key: "home"}
	nets := []lanNet{home}
	for _, c := range []struct {
		local, remote string
		home          bool
	}{
		{"192.168.1.20", "192.168.1.5", true},
		{"192.168.1.20", "192.168.1.20", true},
		{"192.168.1.20", "203.0.113.7", false},
		{"192.168.1.20", "10.0.0.5", false},
		{"10.0.0.20", "10.0.0.5", false},
	} {
		got, ok := lanSeesRelay(nets, &lanRoute{local: netip.MustParseAddr(c.local), remote: netip.MustParseAddr(c.remote)})
		if ok != c.home || ok && got.Key != "home" {
			t.Errorf("from %s to the relay at %s: home %v, want %v", c.local, c.remote, ok, c.home)
		}
	}
	if _, ok := lanSeesRelay(nets, nil); ok {
		t.Error("no relay reached made a network home")
	}
}

// Only networks marked home are listened on: one the user said is not
// home stays shut, even where the relay was seen.
func TestOnlyHomeIsListenedOn(t *testing.T) {
	a := lanNet{Addr: netip.MustParseAddr("192.168.1.20"), Key: "home"}
	b := lanNet{Addr: netip.MustParseAddr("10.1.2.3"), Key: "café"}
	c := lanNet{Addr: netip.MustParseAddr("172.16.0.9"), Key: "office"}
	var k lanKept
	now := time.Now()
	k.mark("home", lanWhyRelay, now)
	k.mark("office", lanWhyNot, now)
	got := lanWanted([]lanNet{a, b, c}, k)
	if len(got) != 1 || got[0] != a.Addr {
		t.Fatalf("listens on %v, want %v alone", got, a.Addr)
	}
	if lanPrivate(netip.MustParseAddr("100.64.1.2")) || lanPrivate(netip.MustParseAddr("127.0.0.1")) ||
		lanPrivate(netip.MustParseAddr("fe80::1")) || !lanPrivate(netip.MustParseAddr("fd00::1")) {
		t.Fatal("private means RFC 1918 and ULA, not shared, loopback or link-local addresses")
	}
}

// A server kakel on a network that isn't home opens no port there, and
// its device record names none. Marked home, it listens, says where in
// its device record, and a desktop of the network reaches it directly:
// its chip says direct. A key that isn't the network's gets nothing
// there. Marked not home again, the port shuts.
func TestDirectOnlyAtHome(t *testing.T) {
	// Loopback stands in for the LAN: the test can listen there.
	onNets(t, lanNet{Addr: netip.MustParseAddr("127.0.0.1"), Prefix: netip.MustParsePrefix("127.0.0.0/8"), Key: "a café"})
	l := startNetLaptop(t)
	srv, desk := netApp(t), netApp(t)
	book, err := remote.LoadBook(filepath.Join(t.TempDir(), "servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	desk.book = book
	dir := t.TempDir()
	srv.serving.hostKey, srv.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	srv.out = &bytes.Buffer{}
	t.Cleanup(func() { _ = srv.stopServing() })
	l.joined(t, srv, network.RoleServer)
	l.joined(t, desk, network.RoleAdmin, srv)
	if err := srv.serveNetworkOnly(); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the server to see the network it is on", func() bool { return srv.st.Network.LAN.Private }, srv, desk)
	// Not home: nothing listens, and the record names nothing.
	srv.netLANNudge()
	waitAll(t, "the server to look at its networks again", func() bool { return len(srv.net.lan.nets) == 1 }, srv, desk)
	if srv.net.lan.way != nil || len(srv.st.Network.LAN.Listening) > 0 || srv.st.Network.LAN.Home {
		t.Fatalf("the server listens on a network that isn't home: %+v", srv.st.Network.LAN)
	}
	srv.net.mu.Lock()
	lan := slices.Clone(srv.net.m.Info.LAN)
	srv.net.mu.Unlock()
	if len(lan) > 0 {
		t.Fatalf("the server's device record names %v on a network that isn't home", lan)
	}

	srv.handle(NetworkHome{On: true})
	waitAll(t, "the server to listen at home", func() bool { return len(srv.st.Network.LAN.Listening) == 1 }, srv, desk)
	at := srv.st.Network.LAN.Listening[0]
	server, _ := device(desk, "server")
	waitAll(t, "the desktop to hear where the server listens", func() bool {
		return slices.Equal(desk.netDirects(server.ID), []string{at})
	}, srv, desk)

	// A key that isn't the network's gets nothing on the LAN way in.
	stranger := newSigner(t)
	host, err := srv.net.m.HostSigner()
	if err != nil {
		t.Fatal(err)
	}
	if w, err := serve.Dial(t.Context(), serve.DialConfig{Addr: at, Keys: []ssh.Signer{stranger},
		HostKey: ssh.FixedHostKey(host.PublicKey())}); err == nil {
		_ = w.Close()
		t.Fatal("a key that isn't the network's got in on the LAN")
	}

	desk.handle(OpenKakel{Device: server.ID})
	id := machines.NetID(server.ID)
	waitAll(t, "the window on the server", func() bool { return desk.machines.Get(id).Window != nil }, srv, desk)
	waitAll(t, "the desktop's path to say direct", func() bool {
		d, _ := device(desk, "server")
		return d.Path == "direct" && d.Via == at
	}, srv, desk)

	srv.handle(NetworkHome{On: false})
	waitAll(t, "the server to stop listening", func() bool { return srv.net.lan.way == nil }, srv, desk)
	if c, err := net.DialTimeout("tcp", at, 2*time.Second); err == nil {
		_ = c.Close()
		t.Fatalf("%s still takes connections on a network marked not home", at)
	}
	waitAll(t, "the record to name nothing", func() bool { return len(desk.netDirects(server.ID)) == 0 }, srv, desk)
}

// Through the relay, a kakel's files get a connection of their own, so a
// copy doesn't queue behind typing; closing the files closes it.
func TestFilesThroughTheRelayGetTheirOwnStream(t *testing.T) {
	onNets(t)
	_, srv, desk := deskOnServer(t)
	server, _ := device(desk, "server")
	id := machines.NetID(server.ID)
	open := desk.filesOpener(id)
	if open == nil {
		t.Fatal("no way to open the server's files")
	}
	type got struct {
		fs  interface{ Close() error }
		err error
	}
	back := make(chan got, 1)
	go func() {
		fs, err := open()
		back <- got{fs, err}
	}()
	var g got
	waitAll(t, "the files", func() bool {
		select {
		case g = <-back:
			return true
		default:
			return false
		}
	}, srv, desk)
	if g.err != nil {
		t.Fatal(g.err)
	}
	waitAll(t, "the server to have the files' own connection", func() bool { return len(srv.serving.clients) == 2 }, srv, desk)
	// Closing the SFTP client closes its channel, so closing the channel
	// after says EOF, as it does for the files over the window's own
	// connection: only that the connection goes counts here.
	_ = g.fs.Close()
	waitAll(t, "the files' connection to go", func() bool { return len(srv.serving.clients) == 1 }, srv, desk)
}
