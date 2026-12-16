package netmember

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
)

// threeKakels is a laptop that made a network, a desktop and a server
// that joined it, each holding the newest roster.
func threeKakels(t *testing.T) (laptop, desktop, server *Member, admin ed25519.PrivateKey) {
	t.Helper()
	tr := startRelay(t)
	laptop, _, admin = create(t, tr)
	desktop, _ = joinAdmin(t, laptop, admin, "desktop")
	server = join(t, laptop, admin, network.RoleServer, "server")
	for _, k := range []*Member{laptop, desktop, server} {
		if _, err := k.Pull(ctxOf(t)); err != nil {
			t.Fatal(err)
		}
	}
	return laptop, desktop, server, admin
}

// serving serves k to the kakels its roster lets in, on its network host
// key, as the relay's streams are: on a listener of its own.
func serving(t *testing.T, k *Member) (*serve.Server, string) {
	t.Helper()
	r, err := k.Roster()
	if err != nil {
		t.Fatal(err)
	}
	host, err := k.HostSigner()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s, err := serve.Listen(serve.Config{Listeners: []net.Listener{serve.WithHostKey(ln, host)},
		HostKey: host, Allowed: Allowed(r, k.Info.Device, k.Names()), OnError: func(error) {}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, ln.Addr().String()
}

// reach has from reach the kakel at addr as device to, checking the host
// key the roster pins for pinned.
func reach(t *testing.T, from *Member, addr, pinned string) (*serve.Window, error) {
	t.Helper()
	r, err := from.Roster()
	if err != nil {
		t.Fatal(err)
	}
	key, err := from.DeviceSigner()
	if err != nil {
		t.Fatal(err)
	}
	host, err := HostKeyOf(r, pinned)
	if err != nil {
		t.Fatal(err)
	}
	known := filepath.Join(t.TempDir(), "known")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	win, err := remote.ReachWindow(ctx, remote.Reach{Addr: addr, Known: func() (string, error) { return known, nil },
		Device: &remote.DeviceSignIn{Key: key, HostKey: host}})
	if err == nil {
		t.Cleanup(func() { _ = win.Close() })
	}
	return win, err
}

// The roster lets in its admin kakels, laptops and desktops, and never a
// server kakel; a kakel showing another host key than the roster pins
// for it is not signed in to.
func TestTheRosterLetsInByRole(t *testing.T) {
	laptop, desktop, server, _ := threeKakels(t)
	r, err := server.Roster()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, d := range LetIn(r, server.Info.Device) {
		ids = append(ids, d.ID)
	}
	slices.Sort(ids)
	want := []string{laptop.Info.Device, desktop.Info.Device}
	slices.Sort(want)
	if !slices.Equal(ids, want) {
		t.Fatalf("the server lets in %v, want the laptop and the desktop %v", ids, want)
	}

	_, onServer := serving(t, server)
	if _, err := reach(t, desktop, onServer, server.Info.Device); err != nil {
		t.Fatalf("the desktop, an admin kakel, was not let in to the server: %v", err)
	}
	// The server, a server kakel, is not let in to the laptop.
	_, onLaptop := serving(t, laptop)
	if _, err := reach(t, server, onLaptop, laptop.Info.Device); !remote.Refused(err) {
		t.Fatalf("the server kakel reached the laptop: %v", err)
	}
	// The server shows its own host key, which is not the laptop's.
	if _, err := reach(t, desktop, onServer, laptop.Info.Device); !errors.Is(err, remote.ErrWrongHostKey) {
		t.Fatalf("a wrong host key was signed in to: %v", err)
	}
}

// A newer roster without a kakel, handed over as two kakels meet, takes
// it off those let in, and the server hangs up on it at once.
func TestARemovedKakelIsRefusedAtOnce(t *testing.T) {
	laptop, desktop, server, admin := threeKakels(t)
	srv, onServer := serving(t, server)
	win, err := reach(t, desktop, onServer, server.Info.Device)
	if err != nil {
		t.Fatal(err)
	}
	// The laptop removes the desktop: a roster without it.
	cur, err := laptop.Roster()
	if err != nil {
		t.Fatal(err)
	}
	next := cur.Next()
	next.Devices = slices.DeleteFunc(next.Devices, func(d network.Device) bool { return d.ID == desktop.Info.Device })
	sr, _, err := network.Sign(next, admin)
	if err != nil {
		t.Fatal(err)
	}
	if err := laptop.Store.PutRoster(sr); err != nil {
		t.Fatal(err)
	}
	// The laptop meets the server, which is behind, and hands it over.
	had, _ := server.Hello()
	said, _ := laptop.Hello()
	said.Rosters = laptop.After(had.Roster)
	took, _, err := server.Heard(t.Context(), said)
	if err != nil || !took {
		t.Fatalf("the server took the newer roster: %v, %v", took, err)
	}
	r, err := server.Roster()
	if err != nil || r.Version != next.Version {
		t.Fatalf("the server holds version %v, want %d: %v", r, next.Version, err)
	}
	gone := srv.SetAllowed(Allowed(r, server.Info.Device, server.Names()))
	if len(gone) != 1 {
		t.Fatalf("%d kakels were hung up on, want the desktop alone", len(gone))
	}
	done := make(chan error, 1)
	go func() { done <- win.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the desktop was still connected 5 seconds after its removal")
	}
	if _, err := reach(t, desktop, onServer, server.Info.Device); !remote.Refused(err) {
		t.Fatalf("the removed desktop was let in again: %v", err)
	}
	// A roster from another network, or an older one, is not taken.
	if took, _, _ := server.Heard(t.Context(), serve.NetHello{Network: "other", Roster: 99}); took {
		t.Fatal("a roster of another network was taken")
	}
	if took, _, err := server.Heard(t.Context(), said); took || err != nil {
		t.Fatalf("the same roster again was taken anew: %v, %v", took, err)
	}
}

// Only a kakel the roster lets in may meet this one over serve: the
// server's own device key, a server kakel's, and a stranger's do not.
func TestOnlyKakelsLetInMeet(t *testing.T) {
	laptop, desktop, server, _ := threeKakels(t)
	wire := func(k *Member) []byte {
		s, err := k.DeviceSigner()
		if err != nil {
			t.Fatal(err)
		}
		return s.PublicKey().Marshal()
	}
	if !server.LetsIn(wire(desktop)) || !server.LetsIn(wire(laptop)) {
		t.Fatal("the server does not meet the desktop or the laptop")
	}
	if laptop.LetsIn(wire(server)) || server.LetsIn(wire(server)) {
		t.Fatal("a server kakel meets the laptop, or itself")
	}
	stranger, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := ssh.NewPublicKey(stranger)
	if err != nil {
		t.Fatal(err)
	}
	if server.LetsIn(pub.Marshal()) {
		t.Fatal("the server meets a key not on the roster")
	}
}
