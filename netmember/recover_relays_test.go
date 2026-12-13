package netmember

import (
	"errors"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// recoverScene is the network goal's last morning: home and picard
// carry the network; home went away, and the laptop removed the desktop
// through picard, so the data key was replaced on picard only; then the
// laptop was lost too. The server, no admin, is the only kakel left.
func recoverScene(t *testing.T) (home, picard *dirRelay, server *Member, code network.RecoveryCode, shared string) {
	t.Helper()
	home, picard = startDirRelay(t), startDirRelay(t)
	laptop, code, admin := create(t, home.testRelay)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	server = join(t, laptop, admin, network.RoleServer, "server")
	ctx := ctxOf(t)
	if err := laptop.AddRelay(ctx, picard.rl, picard.claim, admin); err != nil {
		t.Fatal(err)
	}
	for _, k := range []*Member{desktop, server} {
		syncWith(t, k, home)
	}
	shared = network.NewID()
	share(t, laptop, shared, "picard")
	if err := laptop.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	home.stop()
	removeOK(t, laptop, desktop, admin)
	if err := laptop.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	syncWith(t, server, picard)
	return home, picard, server, code, shared
}

// recovered checks a kakel recovered with the code: an admin in the
// roster, in the newest epoch, the network's name learnt, and the
// machine the laptop shared read from the config.
func recovered(t *testing.T, fresh, server *Member, shared string) {
	t.Helper()
	r, err := fresh.Roster()
	if err != nil {
		t.Fatal(err)
	}
	if d, ok := r.Device(fresh.Info.Device); !ok || d.Role != network.RoleAdmin {
		t.Fatalf("the roster after recovery: %+v", r.Devices)
	}
	sr, _ := server.Roster()
	if r.Epoch != sr.Epoch {
		t.Fatalf("recovered in epoch %d, the server is in %d", r.Epoch, sr.Epoch)
	}
	if fresh.Info.Name != "Home" {
		t.Fatalf("recovered, the network is called %q", fresh.Info.Name)
	}
	if n, _ := nameOf(t, fresh, shared); n != "picard" {
		t.Fatalf("the shared machine read back is called %q", n)
	}
}

// The home relay lost its roster, and the code is typed with home's
// address before the server gives it back: the recovery waits for the
// server's copy, and though home holds only the data key from before
// the desktop went, it fetches the newest epoch's key from picard, which
// the roster lists. Both relays hold the new roster and its keys after.
func TestRecoverWithTheCodeFindsTheKeyOnPicard(t *testing.T) {
	home, picard, server, code, shared := recoverScene(t)
	home.wipe(t, relay.RosterFile, relay.RecordsFile)
	ctx := ctxOf(t)
	mended := make(chan error, 1)
	go func() {
		time.Sleep(3 * emptyAgain / 2)
		hc := server.ClientOf(home.rl)
		defer hc.Close()
		gave, err := server.MendOn(ctx, hc)
		if err == nil && !gave {
			err = errors.New("gave home nothing")
		}
		mended <- err
	}()
	fresh, _, err := Recover(ctx, t.TempDir(), RecoverRequest{Relay: home.rl, Code: code, DeviceName: "fresh", Admin: adminKey(t)})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-mended; err != nil {
		t.Fatalf("the server gave home its roster back: %v", err)
	}
	recovered(t, fresh, server, shared)
	r, _ := fresh.Roster()
	for _, tr := range []*dirRelay{home, picard} {
		syncWith(t, fresh, tr)
		if !keysOn(t, fresh, tr, r.Epoch) {
			t.Fatalf("%s lacks the data key", tr.rl.Address)
		}
	}
}

// A relay that stays empty is waited for only so long.
func TestRecoverGivesUpOnAnEmptyRelay(t *testing.T) {
	home, _, _, code, _ := recoverScene(t)
	home.wipe(t, relay.RosterFile, relay.RecordsFile)
	was := emptyWithin
	emptyWithin = 3 * emptyAgain / 2
	t.Cleanup(func() { emptyWithin = was })
	_, _, err := Recover(ctxOf(t), t.TempDir(), RecoverRequest{Relay: home.rl, Code: code, DeviceName: "fresh", Admin: adminKey(t)})
	if !errors.Is(err, ErrEmptyRelay) {
		t.Fatalf("an empty relay: %v", err)
	}
}

// With the home relay down for good, the code typed with picard's
// address recovers: nothing after the first pull needs home.
func TestRecoverWithTheCodeWhileHomeIsDown(t *testing.T) {
	_, picard, server, code, shared := recoverScene(t)
	fresh, _, err := Recover(ctxOf(t), t.TempDir(), RecoverRequest{Relay: picard.rl, Code: code, DeviceName: "fresh", Admin: adminKey(t)})
	if err != nil {
		t.Fatal(err)
	}
	recovered(t, fresh, server, shared)
}
