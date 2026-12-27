package app

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
)

// onNets has this computer seem to be on nets alone, for the test.
func onNets(t *testing.T, nets ...lanNet) {
	t.Helper()
	f := func() []lanNet { return slices.Clone(nets) }
	was := lanNetsFor.Swap(&f)
	t.Cleanup(func() { lanNetsFor.Store(was) })
}

// A network is home where the relay was reached at a LAN address of it,
// in the prefix the connection went out from; not where the relay is
// public, or private on some other network.
func TestTheRelayOnTheLANMakesItHome(t *testing.T) {
	home := lanNet{Addr: netip.MustParseAddr("192.168.1.20"), Prefix: netip.MustParsePrefix("192.168.1.0/24"), Key: "home", Known: true}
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
		got, ok := lanSeesRelay(nets, &lanRoute{local: netip.MustParseAddr(c.local), remote: netip.MustParseAddr(c.remote), key: "home"})
		if ok != c.home || ok && got.Key != "home" {
			t.Errorf("from %s to the relay at %s: home %v, want %v", c.local, c.remote, ok, c.home)
		}
	}
	if _, ok := lanSeesRelay(nets, nil); ok {
		t.Error("no relay reached made a network home")
	}
	// A network with no gateway known isn't home, even with the relay
	// on it: it can't be told apart from a café's with that prefix.
	home.Known = false
	if _, ok := lanSeesRelay([]lanNet{home}, &lanRoute{local: home.Addr, remote: netip.MustParseAddr("192.168.1.5"), key: "home"}); ok {
		t.Error("the relay seen on a network with no gateway known made it home")
	}
}

// The relay reached at home says nothing of a café with the same
// prefix that hands this computer the same address: the route is of
// the network it was seen on.
func TestAHomeRouteMakesNoCaféHome(t *testing.T) {
	addr, prefix := netip.MustParseAddr("192.168.1.23"), netip.MustParsePrefix("192.168.1.0/24")
	home := lanNet{Addr: addr, Prefix: prefix, Key: "192.168.1.0/24 192.168.1.1 aa:aa:aa:aa:aa:aa", Known: true}
	café := lanNet{Addr: addr, Prefix: prefix, Key: "192.168.1.0/24 192.168.1.1 bb:bb:bb:bb:bb:bb", Known: true}
	onNets(t, home)
	a := &app{}
	a.netRouteTo("")(&net.TCPAddr{IP: addr.AsSlice(), Port: 40000}, &net.TCPAddr{IP: net.ParseIP("192.168.1.50"), Port: 7443})
	route := a.net.lan.routes.of("")
	if _, ok := lanSeesRelay([]lanNet{home}, route); !ok {
		t.Fatal("the relay on the home LAN didn't make it home")
	}
	if n, ok := lanSeesRelay([]lanNet{café}, route); ok {
		t.Fatalf("the route seen at home made the café %q home", n.Key)
	}
	// Over QUIC the two ends are UDP's, and say as much.
	b := &app{}
	b.netRouteTo("")(&net.UDPAddr{IP: addr.AsSlice(), Port: 40000}, &net.UDPAddr{IP: net.ParseIP("192.168.1.50"), Port: 51820})
	if _, ok := lanSeesRelay([]lanNet{home}, b.net.lan.routes.of("")); !ok {
		t.Fatal("the hub on the home LAN didn't make it home")
	}
}

// Something on a private address answering where the relay should be,
// a café's captive portal or a spoofed name, with a certificate that
// isn't the pinned one, notes no route: no network becomes home.
func TestAWrongCertificateMakesNothingHome(t *testing.T) {
	impostor := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	impostor.EnableHTTP2 = false
	impostor.StartTLS()
	t.Cleanup(impostor.Close)
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a := &app{}
	c := &relay.NetworkClient{Addr: impostor.Listener.Addr().String(), Pin: bytes.Repeat([]byte{7}, 32), Key: key, Verified: a.netRouteTo("")}
	defer c.Close()
	if _, err := c.Rosters(t.Context(), 0); err == nil {
		t.Fatal("a client talked to a relay showing another certificate")
	}
	route := a.net.lan.routes.of("")
	if route != nil {
		t.Fatalf("a relay showing another certificate noted the route %+v", route)
	}
	n := lanNet{Addr: netip.MustParseAddr("192.168.1.20"), Prefix: netip.MustParsePrefix("192.168.1.0/24"), Key: "home", Known: true}
	if _, ok := lanSeesRelay([]lanNet{n}, route); ok {
		t.Fatal("a relay showing another certificate made the network home")
	}
}

// A relay the roster names by a public name says on its control socket
// where it listens on its LANs. kakel tries it there: reached with the
// pin checked, the way is noted beside the public one, and makes the
// network home. An address in no known network this computer is on,
// or one that shows another certificate, notes nothing.
func TestTheRelaysOwnLANAddressMakesItHome(t *testing.T) {
	l := startNetLaptop(t)
	// Loopback stands in for the LAN: the test relay listens there.
	onNets(t, lanNet{Addr: netip.MustParseAddr("127.0.0.1"), Prefix: netip.MustParsePrefix("127.0.0.0/8"), Key: "home", Known: true})
	was := lanDialable
	lanDialable = func(s string) bool {
		ap, err := netip.ParseAddrPort(s)
		return dialableLAN(s) || err == nil && ap.Addr().IsLoopback()
	}
	t.Cleanup(func() { lanDialable = was })
	public := network.Relay{Address: "relay.example.net:7443", Pin: l.srv.Pin()}
	key := public.Address + lanRouteSuffix

	a := &app{}
	a.netRelayLAN(t.Context(), l.m, public, []string{"192.168.77.5:7443"}, nil)
	if rt := a.net.lan.routes.of(key); rt != nil {
		t.Fatalf("an address in no network this computer is on was tried: %+v", rt)
	}
	a.netRelayLAN(t.Context(), l.m, network.Relay{Address: public.Address, Pin: bytes.Repeat([]byte{7}, 32)}, []string{l.addr}, nil)
	if rt := a.net.lan.routes.of(key); rt != nil {
		t.Fatalf("a relay showing another certificate noted the way %+v", rt)
	}
	a.netRelayLAN(t.Context(), l.m, public, []string{l.addr}, nil)
	rt := a.net.lan.routes.of(key)
	if rt == nil || rt.remote.String() != "127.0.0.1" || rt.key != "home" {
		t.Fatalf("the relay reached at its LAN address noted %+v", rt)
	}
	if a.net.lan.routes.of(public.Address) != nil {
		t.Fatal("the way at the LAN address was noted as the public one's")
	}
}

// kakel -serve -home marks each known network it is on home, as
// Settings › Network › Direct at home does, for a headless kakel that
// has no Settings; never one with no gateway known.
func TestServeHomeMarksItsNetworksHome(t *testing.T) {
	l := startNetLaptop(t)
	srv := netApp(t)
	l.joined(t, srv, network.RoleServer)
	home := lanNet{Addr: netip.MustParseAddr("192.168.1.20"), Prefix: netip.MustParsePrefix("192.168.1.0/24"), Key: "192.168.1.0/24 192.168.1.1 aa", Known: true}
	vpn := lanNet{Addr: netip.MustParseAddr("10.8.0.2"), Prefix: netip.MustParsePrefix("10.8.0.0/24"), Key: "10.8.0.0/24"}
	srv.netLANSee(srv.net.m, []lanNet{home, vpn}, nil)
	if w := srv.net.lan.kept.why(home.Key); w != "" {
		t.Fatalf("with no -home, the network is marked %q", w)
	}
	srv.opts.serve.on, srv.opts.serve.home = true, true
	srv.netLANSee(srv.net.m, []lanNet{home, vpn}, nil)
	if w := srv.net.lan.kept.why(home.Key); w != lanWhyFlag || !srv.st.Network.LAN.Home {
		t.Fatalf("with -home, the network is marked %q", w)
	}
	if w := srv.net.lan.kept.why(vpn.Key); w != "" {
		t.Fatalf("with -home, a network with no gateway known is marked %q", w)
	}
	if k := lanLoad(srv.net.m.Dir); k.why(home.Key) != lanWhyFlag {
		t.Fatalf("-home's mark wasn't kept: %+v", k)
	}
}

// Taken out of the unit, -home takes its marks with it at the next
// start: the flags given are the whole list. Marks made in Settings, or
// by seeing the relay at its LAN address, stay; and -home never undoes
// "not home" said in Settings.
func TestServeHomeMarksGoWithTheFlag(t *testing.T) {
	l := startNetLaptop(t)
	srv := netApp(t)
	l.joined(t, srv, network.RoleServer)
	flagged := lanNet{Addr: netip.MustParseAddr("192.168.1.20"), Prefix: netip.MustParsePrefix("192.168.1.0/24"), Key: "192.168.1.0/24 192.168.1.1 aa", Known: true}
	you := lanNet{Addr: netip.MustParseAddr("192.168.2.20"), Prefix: netip.MustParsePrefix("192.168.2.0/24"), Key: "192.168.2.0/24 192.168.2.1 bb", Known: true}
	relay := lanNet{Addr: netip.MustParseAddr("192.168.3.20"), Prefix: netip.MustParsePrefix("192.168.3.0/24"), Key: "192.168.3.0/24 192.168.3.1 cc", Known: true}
	not := lanNet{Addr: netip.MustParseAddr("192.168.4.20"), Prefix: netip.MustParsePrefix("192.168.4.0/24"), Key: "192.168.4.0/24 192.168.4.1 dd", Known: true}
	now := time.Now()
	srv.net.lan.kept.mark(you.Key, lanWhyYou, now)
	srv.net.lan.kept.mark(relay.Key, lanWhyRelay, now)
	srv.net.lan.kept.mark(not.Key, lanWhyNot, now)
	srv.opts.serve.on, srv.opts.serve.home = true, true
	srv.netLANSee(srv.net.m, []lanNet{flagged, you, relay, not}, nil)
	want := map[string]string{flagged.Key: lanWhyFlag, you.Key: lanWhyYou, relay.Key: lanWhyRelay, not.Key: lanWhyNot}
	for key, w := range want {
		if got := srv.net.lan.kept.why(key); got != w {
			t.Errorf("with -home, %s is marked %q, want %q", key, got, w)
		}
	}
	// Started again, with -home gone from the unit.
	srv.opts.serve.home = false
	srv.netTake(srv.net.m)
	want[flagged.Key] = ""
	for _, k := range []lanKept{srv.net.lan.kept, lanLoad(srv.net.m.Dir)} {
		for key, w := range want {
			if got := k.why(key); got != w {
				t.Errorf("started without -home, %s is marked %q, want %q", key, got, w)
			}
		}
	}
}

// Networks with no gateway known, a VPN's, Docker's, WSL's, Tailscale's
// ULA, are never home: not by the relay, and not when the user says
// "This network is home", which marks the known ones alone.
func TestOnlyKnownNetworksAreHome(t *testing.T) {
	home := lanNet{Addr: netip.MustParseAddr("192.168.1.20"), Prefix: netip.MustParsePrefix("192.168.1.0/24"), Key: "192.168.1.0/24 192.168.1.1 aa:bb:cc:dd:ee:ff", Known: true}
	vpn := lanNet{Addr: netip.MustParseAddr("10.8.0.2"), Prefix: netip.MustParsePrefix("10.8.0.0/24"), Key: "10.8.0.0/24"}
	docker := lanNet{Addr: netip.MustParseAddr("172.17.0.1"), Prefix: netip.MustParsePrefix("172.17.0.0/16"), Key: "172.17.0.0/16"}
	ula := lanNet{Addr: netip.MustParseAddr("fd7a:115c:a1e0::1"), Prefix: netip.MustParsePrefix("fd7a:115c:a1e0::/48"), Key: "fd7a:115c:a1e0::/48"}
	noMAC := lanNet{Addr: netip.MustParseAddr("192.168.2.20"), Prefix: netip.MustParsePrefix("192.168.2.0/24"), Key: "192.168.2.0/24 192.168.2.1"}
	nets := []lanNet{home, vpn, docker, ula, noMAC}
	onNets(t, nets...)
	l := startNetLaptop(t)
	a := netApp(t)
	l.joined(t, a, network.RoleAdmin)
	waitAll(t, "the kakel to see the networks it is on", func() bool { return len(a.net.lan.nets) == len(nets) }, a)
	a.handle(NetworkHome{On: true})
	k := a.net.lan.kept
	k.Homes = slices.Clone(k.Homes)
	for _, n := range nets[1:] {
		if k.why(n.Key) != "" {
			t.Errorf("%s, with no gateway known, was marked %q", n.Prefix, k.why(n.Key))
		}
	}
	if k.why(home.Key) != lanWhyYou || !a.st.Network.LAN.Home {
		t.Errorf("the home network was marked %q, not %q", k.why(home.Key), lanWhyYou)
	}
	// Even marked by hand in the file, they aren't home.
	for _, n := range nets[1:] {
		k.mark(n.Key, lanWhyYou, time.Now())
	}
	if got := lanWanted(nets, k); !slices.Equal(got, []netip.Addr{home.Addr}) {
		t.Errorf("listens on %v, want %v alone", got, home.Addr)
	}
	// On those alone, it says none can be home.
	a.net.lan.nets = nets[1:]
	a.showNetwork()
	if st := a.st.Network.LAN; !st.Unknown || st.Home {
		t.Errorf("on networks with no gateway known it shows %+v", st)
	}
}

// Only private addresses with a port are reached directly: a device
// record naming a public address, a host name or no port is skipped, so
// no member can have every kakel open connections anywhere.
func TestOnlyPrivateAddressesAreDialled(t *testing.T) {
	for s, want := range map[string]bool{
		"192.168.1.20:41234":  true,
		"[fd00::1]:41234":     true,
		"10.0.0.5:22":         true,
		"203.0.113.7:443":     false,
		"127.0.0.1:22":        false,
		"[fe80::1]:22":        false,
		"nas.example.com:22":  false,
		"192.168.1.20":        false,
		"192.168.1.20:0":      false,
		"100.64.1.2:22":       false,
		"[::ffff:8.8.8.8]:53": false,
	} {
		if got := dialableLAN(s); got != want {
			t.Errorf("%q dialable %v, want %v", s, got, want)
		}
	}
}

// Only networks marked home are listened on: one the user said is not
// home stays shut, even where the relay was seen.
func TestOnlyHomeIsListenedOn(t *testing.T) {
	a := lanNet{Addr: netip.MustParseAddr("192.168.1.20"), Key: "home", Known: true}
	b := lanNet{Addr: netip.MustParseAddr("10.1.2.3"), Key: "café", Known: true}
	c := lanNet{Addr: netip.MustParseAddr("172.16.0.9"), Key: "office", Known: true}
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
	onNets(t, lanNet{Addr: netip.MustParseAddr("127.0.0.1"), Prefix: netip.MustParsePrefix("127.0.0.0/8"), Key: "a café", Known: true})
	was := lanDialable
	lanDialable = func(s string) bool {
		ap, err := netip.ParseAddrPort(s)
		return dialableLAN(s) || err == nil && ap.Addr().IsLoopback()
	}
	t.Cleanup(func() { lanDialable = was })
	l := startNetLaptop(t)
	srv, desk := netApp(t), netApp(t)
	book, err := remote.LoadBook(filepath.Join(testhome.Dir(t), "servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	desk.book = book
	dir := testhome.Dir(t)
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
	if runtime.GOOS == "windows" {
		// Before the first listen, kakel explains the firewall's
		// question.
		answer(t, srv, "Let your computers at home reach this one directly?", true)
	}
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

	// With the relay gone, it is there all the same, and says so as long as
	// the connection holds. What it was last seen is when that went.
	for addr, st := range desk.net.stays {
		st.cancel()
		desk.netReached(desk.net.m, addr, false, nil)
	}
	waitAll(t, "the desktop to know that the relay is out of reach", func() bool { return desk.st.Network.Away == "the hub" }, desk)
	if d, _ := device(desk, "server"); !d.Online {
		t.Error("connected to on the LAN, it isn't online")
	}
	gone := time.Now()
	if err := desk.disconnect(id); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the connection to go", func() bool { return desk.machines.Get(id).Window == nil }, desk)
	if d, _ := device(desk, "server"); d.Online || d.Seen.Before(gone) {
		t.Errorf("gone, with no relay in reach, it is online: %v, last seen %v, before it went at %v", d.Online, d.Seen, gone)
	}
	clear(desk.net.stays)
	desk.netStays(desk.net.m)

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

// The networks that are home are written whole: whoever reads them as they
// are written has the old ones or the new, never half a file, as a crash
// just then would leave.
func TestTheHomesAreWrittenWhole(t *testing.T) {
	dir := t.TempDir()
	k := lanKept{Homes: make([]lanHome, 200)}
	for i := range k.Homes {
		k.Homes[i] = lanHome{Key: strings.Repeat("k", 100), Why: lanWhyFlag}
	}
	if err := lanSave(dir, k); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			if err := lanSave(dir, k); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	for {
		if n := len(lanLoad(dir).Homes); n != len(k.Homes) {
			t.Errorf("read %d networks of %d", n, len(k.Homes))
			<-done
			return
		}
		select {
		case <-done:
			return
		default:
		}
	}
}
