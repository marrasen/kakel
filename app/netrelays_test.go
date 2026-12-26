package app

import (
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/relay"
)

// startPicard starts a second network relay, which belongs to no network
// yet: its address, its fingerprint and its claim token, as it prints
// them.
func startPicard(t *testing.T) (addr, fingerprint, claim string, srv *relay.NetworkServer) {
	t.Helper()
	dir := testhome.Dir(t)
	claim, err := relay.NewNetworkClaim(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := relay.NewNetworkServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close() })
	return ln.Addr().String(), relay.Fingerprint(s.Pin()), claim, s
}

// reachedOn reports whether a holds its control socket on the relay at
// addr, as Settings › Network shows it.
func reachedOn(a *app, addr string) bool {
	i := slices.IndexFunc(a.st.Network.Relays, func(r NetRelay) bool { return r.Address == addr })
	return i >= 0 && a.st.Network.Relays[i].Reached
}

// The acceptance line: the desktop adds picard from Settings › Network,
// with its claim token; every kakel keeps a control socket on both. The
// home relay stopped, the desktop opens a window on the server again
// within a minute, through picard. Picard comes off the roster again,
// and the kakels leave it.
func TestTheHomeRelayStoppedTheServerIsReachedThroughPicard(t *testing.T) {
	l, srv, desk := deskOnServer(t)
	home := desk.st.Network.Relay
	addr, fp, claim, _ := startPicard(t)

	// A fingerprint typed wrong is said on the form, and logged.
	desk.handle(NetworkRelayAdd{Relay: addr, Fingerprint: "SHA256:nope", Claim: claim})
	if desk.st.Network.Form != "relay" || !strings.Contains(desk.st.Network.Problem, "fingerprint") {
		t.Fatalf("the form says %q on %q", desk.st.Network.Problem, desk.st.Network.Form)
	}
	added := desk.st.Network.RelaysAdded
	desk.handle(NetworkRelayAdd{Relay: addr, Fingerprint: fp, Claim: claim})
	waitAll(t, "picard on the roster", func() bool {
		if desk.st.Network.Problem != "" && desk.st.Network.Form == "relay" {
			t.Fatalf("adding picard: %s", desk.st.Network.Problem)
		}
		return desk.st.Network.RelaysAdded > added
	}, srv, desk)
	if rs := desk.st.Network.Relays; len(rs) != 2 || rs[0].Address != home || rs[1].Address != addr || rs[1].Fingerprint != fp {
		t.Fatalf("the relays are %+v: want home, then picard", rs)
	}
	waitAll(t, "the server and the desktop on picard", func() bool {
		return reachedOn(srv, addr) && reachedOn(desk, addr) && reachedOn(srv, home) && reachedOn(desk, home)
	}, srv, desk)

	// The home relay stops, with the window closed.
	id := machines.NetID(srv.net.info.Device)
	if err := desk.disconnectWindow(id); err != nil {
		t.Fatal(err)
	}
	// Until the old window is gone, opening the kakel only shows it.
	waitAll(t, "the window to close", func() bool { return desk.machines.Get(id).Window == nil }, srv, desk)
	if err := l.srv.Close(); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the desktop to lose the home relay", func() bool { return !reachedOn(desk, home) }, srv, desk)
	if !desk.st.Network.Reached || desk.st.Network.Sync == "" {
		t.Fatalf("the desktop says reached %v, %q, with picard up", desk.st.Network.Reached, desk.st.Network.Sync)
	}
	began := time.Now()
	desk.handle(OpenKakel{Device: srv.net.info.Device})
	waitAll(t, "the window on the server through picard", func() bool { return desk.machines.Get(id).Window != nil }, srv, desk)
	if took := time.Since(began); took > time.Minute {
		t.Fatalf("the window took %v", took)
	}
	waitAll(t, "the desktop to say it went through picard", func() bool {
		d, _ := device(desk, "server")
		return d.Path == "relay" && d.Via == addr
	}, srv, desk)

	// Picard off the roster: the kakels leave it.
	if err := desk.disconnectWindow(id); err != nil {
		t.Fatal(err)
	}
	desk.handle(NetworkRelayRemove{Relay: addr})
	waitAll(t, "the question", func() bool { return len(desk.st.Asks) > 0 }, srv, desk)
	if q := desk.st.Asks[0]; !strings.Contains(q.Title, addr) {
		t.Fatalf("asked %q", q.Title)
	}
	desk.handle(AskAnswered{ID: desk.st.Asks[0].ID, Yes: true})
	waitAll(t, "picard off the roster on both", func() bool {
		return len(desk.st.Network.Relays) == 1 && len(srv.st.Network.Relays) == 1
	}, srv, desk)
	if _, ok := srv.net.stays[addr]; ok {
		t.Fatal("the server still keeps a control socket on picard")
	}
}
