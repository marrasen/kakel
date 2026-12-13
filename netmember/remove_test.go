package netmember

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// removeOK has k remove the kakel gone with the admin key.
func removeOK(t *testing.T, k *Member, gone *Member, admin ed25519.PrivateKey) Removal {
	t.Helper()
	out, err := k.Remove(ctxOf(t), RemoveRequest{Device: gone.Info.Device, Admin: admin})
	if err != nil {
		t.Fatalf("%s removing %s: %v", k.Info.DeviceName, gone.Info.DeviceName, err)
	}
	if len(out.Problems) > 0 {
		t.Fatalf("%s removing %s: %q", k.Info.DeviceName, gone.Info.DeviceName, out.Problems)
	}
	return out
}

// refused checks that the relay lets k's device key in no more: no
// roster read, no record pushed, no control socket.
func refused(t *testing.T, k *Member) {
	t.Helper()
	c, err := k.Client()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := ctxOf(t)
	if _, err := c.Rosters(ctx, 0); err == nil {
		t.Fatalf("%s still reads the roster", k.Info.DeviceName)
	}
	if err := c.PushRecords(ctx, relay.RecordPush{}); err == nil {
		t.Fatalf("%s still pushes records", k.Info.DeviceName)
	}
	if ctl, err := c.Control(ctx); err == nil {
		_ = ctl.Close()
		t.Fatalf("%s still opens its control socket", k.Info.DeviceName)
	}
	if _, err := c.Join(ctx, "anyone"); err == nil {
		t.Fatalf("%s still opens streams", k.Info.DeviceName)
	}
}

// Removing the desktop from the laptop: a new roster without it and its
// admin key, in a new epoch; the relay refuses it; its records are
// taken over; every record on the relay is sealed under the new epoch;
// the data key is wrapped for those left and the recovery code, not for
// it; and what is written after can't be opened from its copy.
func TestRemoveTakesAKakelOut(t *testing.T) {
	laptop, desktop, server, admin := threeKakels(t)
	alpha, beta := network.NewID(), network.NewID()
	share(t, desktop, alpha, "alpha")
	syncOK(t, desktop)
	share(t, laptop, beta, "beta")
	syncOK(t, laptop)
	syncOK(t, server)
	before, _ := laptop.Roster()
	gone, _ := before.Device(desktop.Info.Device)
	if len(gone.Admin) != ed25519.PublicKeySize || !before.IsAdminKey(gone.Admin) {
		t.Fatalf("the desktop's admin key is not tied to it: %x", gone.Admin)
	}

	out := removeOK(t, laptop, desktop, admin)
	if out.Device.ID != desktop.Info.Device || len(out.Missing) != 0 {
		t.Fatalf("the removal: %+v", out)
	}
	after, _ := laptop.Roster()
	if _, in := after.Device(desktop.Info.Device); in || after.IsAdminKey(gone.Admin) {
		t.Fatal("the roster still lists the desktop or its admin key")
	}
	if after.Epoch != before.Epoch+1 || bytes.Equal(after.KeyCheck, before.KeyCheck) {
		t.Fatalf("epoch %d → %d, the key check changed: %v", before.Epoch, after.Epoch, !bytes.Equal(after.KeyCheck, before.KeyCheck))
	}
	refused(t, desktop)

	// The new key is wrapped for those left and the recovery code.
	lc, _ := laptop.Client()
	defer lc.Close()
	kp, err := lc.Keys(ctxOf(t))
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(kp.Keys, func(k relay.WrappedKeys) bool { return k.Epoch == after.Epoch })
	if i < 0 {
		t.Fatal("the relay holds no key for the new epoch")
	}
	k := kp.Keys[i]
	if len(k.Devices[laptop.Info.Device]) == 0 || len(k.Devices[server.Info.Device]) == 0 || len(k.Recovery) == 0 || len(k.Devices[desktop.Info.Device]) > 0 {
		t.Fatalf("the new key is wrapped for %v, recovery %v", slices.Collect(func(yield func(string) bool) {
			for id := range k.Devices {
				if !yield(id) {
					return
				}
			}
		}), len(k.Recovery) > 0)
	}

	// Every record on the relay is sealed under the new epoch.
	for id, sl := range relayHolds(t, laptop) {
		if sl.Epoch != after.Epoch {
			t.Fatalf("record %s on the relay is sealed under epoch %d, not %d", id, sl.Epoch, after.Epoch)
		}
	}

	// The server follows: the new key, the desktop's record taken over.
	syncOK(t, server)
	if n, _ := nameOf(t, server, alpha); n != "alpha" {
		t.Fatalf("the server holds %q of the desktop's record", n)
	}
	if n, _ := nameOf(t, server, beta); n != "beta" {
		t.Fatalf("the server holds %q", n)
	}
	sr, _ := server.Roster()
	if sr.Version != after.Version {
		t.Fatalf("the server holds roster %d, not %d", sr.Version, after.Version)
	}

	// A change made after can't be opened from the desktop's copy.
	share(t, laptop, beta, "beta after")
	syncOK(t, laptop)
	late := relayHolds(t, laptop)[beta]
	ring, err := desktop.Store.Keyring(desktop.Keys.Box)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := network.Unseal(after.Network, late, ring); !errors.Is(err, network.ErrNoKey) {
		t.Fatalf("the desktop opened a change made after it was removed: %v", err)
	}
	// Nor the record sealed again.
	if _, _, err := network.Unseal(after.Network, relayHolds(t, laptop)[alpha], ring); !errors.Is(err, network.ErrNoKey) {
		t.Fatalf("the desktop opened a record sealed again after it was removed: %v", err)
	}
}

// The removed kakel is told on its control socket, with roster versions
// it checks itself, and believes nothing it can't check.
func TestARemovedKakelIsToldWithProof(t *testing.T) {
	laptop, desktop, _, admin := threeKakels(t)
	dc, _ := desktop.Client()
	defer dc.Close()
	ctx := ctxOf(t)
	ctl, err := dc.Control(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ctl.Close() }()
	// What the relay says as it opens.
	for range 3 {
		if _, err := ctl.Next(ctx); err != nil {
			t.Fatal(err)
		}
	}
	got := make(chan relay.NetEvent, 1)
	go func() {
		for {
			e, err := ctl.Next(ctx)
			if err != nil {
				close(got)
				return
			}
			if e.Event == relay.EventRemoved {
				got <- e
				return
			}
		}
	}()
	removeOK(t, laptop, desktop, admin)
	var e relay.NetEvent
	select {
	case e = <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("the desktop was not told it was removed within 5 seconds")
	}
	if len(e.Rosters) == 0 {
		t.Fatal("the removal came with no proof")
	}

	// A made-up proof, signed by a key that is no admin's, is refused.
	r, _ := desktop.Roster()
	fake := r.Next()
	fake.Drop(desktop.Info.Device)
	forged, _, err := network.Sign(fake, adminKey(t))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := desktop.TakeRemoval(ctx, []network.SignedRoster{forged}); out || err == nil {
		t.Fatalf("a forged removal was believed: %v, %v", out, err)
	}
	if desktop.Removed() {
		t.Fatal("the desktop takes itself as removed on a forged word")
	}
	if out, err := desktop.TakeRemoval(ctx, e.Rosters); !out || err != nil {
		t.Fatalf("the relay's proof: %v, %v", out, err)
	}
}

// A kakel can't remove itself; a server, holding no admin key, needs the
// recovery code; the last laptop or desktop goes only with the code,
// which is then replaced.
func TestRemovingTheLastAdminNeedsTheCode(t *testing.T) {
	tr := startRelay(t)
	laptop, code, admin := create(t, tr)
	server := join(t, laptop, admin, network.RoleServer, "server")
	ctx := ctxOf(t)
	if _, err := laptop.Remove(ctx, RemoveRequest{Device: laptop.Info.Device, Admin: admin}); !errors.Is(err, ErrRemoveSelf) {
		t.Fatalf("the laptop removing itself: %v", err)
	}
	if _, err := server.Remove(ctx, RemoveRequest{Device: laptop.Info.Device}); !errors.Is(err, ErrNoSigner) {
		t.Fatalf("the server removing with nothing to sign: %v", err)
	}
	wrong, err := network.NewRecoveryCode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.Remove(ctx, RemoveRequest{Device: laptop.Info.Device, Code: &wrong}); err == nil {
		t.Fatal("a code not the network's removed the laptop")
	}
	out, err := server.Remove(ctx, RemoveRequest{Device: laptop.Info.Device, Code: &code})
	if err != nil {
		t.Fatal(err)
	}
	if out.Code == (network.RecoveryCode{}) || out.Code == code {
		t.Fatal("the recovery code was not replaced")
	}
	r, _ := server.Roster()
	if _, in := r.Device(laptop.Info.Device); in || len(r.Admins) != 0 || r.AdminDevices() != 0 {
		t.Fatalf("the roster still has an admin: %+v", r.Admins)
	}
	if !r.IsRecoveryKey(out.Code.AdminKey().Public().(ed25519.PublicKey)) {
		t.Fatal("the new code is not the roster's")
	}
	refused(t, laptop)
	// The server holds the new epoch's key, and so does the new code.
	ring, err := server.Store.Keyring(server.Keys.Box)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ring[r.Epoch]; !ok {
		t.Fatal("the server holds no key for the new epoch")
	}
	sc, _ := server.Client()
	defer sc.Close()
	kp, err := sc.Keys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(kp.Keys, func(k relay.WrappedKeys) bool { return k.Epoch == r.Epoch })
	if i < 0 || len(kp.Keys[i].Recovery) == 0 {
		t.Fatal("the relay holds no key for the new code")
	}
	if _, err := network.UnwrapDataKey(r, kp.Keys[i].Recovery, out.Code.BoxKey()); err != nil {
		t.Fatalf("the new code doesn't open the new key: %v", err)
	}
}

// Replacing this kakel's keys: a new device in the roster in place of
// the old, with a new admin key; the old keys are refused; its records
// stay readable everywhere, now written by its new device; and it can
// still write.
func TestReplaceKeys(t *testing.T) {
	laptop, desktop, _, admin := threeKakels(t)
	alpha := network.NewID()
	share(t, laptop, alpha, "alpha")
	syncOK(t, laptop)
	syncOK(t, desktop)
	oldID, oldName := laptop.Info.Device, laptop.Info.DeviceName
	oldKeys := laptop.Keys
	newAdmin := adminKey(t)
	if took, err := laptop.ReplaceKeys(ctxOf(t), admin, newAdmin, ""); !took || err != nil {
		t.Fatal(err)
	}
	if laptop.Info.Device == oldID {
		t.Fatal("the device ID stayed")
	}
	r, _ := laptop.Roster()
	if _, in := r.Device(oldID); in || r.IsAdminKey(admin.Public().(ed25519.PublicKey)) {
		t.Fatal("the old device or the old admin key is still in the roster")
	}
	d, in := r.Device(laptop.Info.Device)
	if !in || !bytes.Equal(d.Admin, newAdmin.Public().(ed25519.PublicKey)) {
		t.Fatalf("the new line: %v %+v", in, d)
	}
	old := &Member{Dir: laptop.Dir, Info: laptop.Info, Keys: oldKeys, Store: laptop.Store}
	old.Info.Device = oldID
	refused(t, old)

	syncOK(t, desktop)
	if n, _ := nameOf(t, desktop, alpha); n != "alpha" {
		t.Fatalf("the desktop holds %q", n)
	}
	if got := desktop.Names()[laptop.Info.Device]; got != oldName {
		t.Fatalf("the desktop calls the laptop %q", got)
	}
	share(t, laptop, alpha, "alpha 2")
	syncOK(t, laptop)
	syncOK(t, desktop)
	if n, _ := nameOf(t, desktop, alpha); n != "alpha 2" {
		t.Fatalf("the desktop holds %q after the laptop wrote with its new keys", n)
	}
	// The laptop opens its own copy as it was.
	if n, _ := nameOf(t, laptop, alpha); n != "alpha 2" {
		t.Fatalf("the laptop holds %q", n)
	}
}

// A server kakel can't replace its own keys.
func TestAServerCantReplaceItsKeys(t *testing.T) {
	_, _, server, admin := threeKakels(t)
	if _, err := server.ReplaceKeys(ctxOf(t), admin, adminKey(t), ""); !errors.Is(err, ErrServerKeys) {
		t.Fatalf("the server replaced its keys: %v", err)
	}
}

// Replacing the relay's certificate: the roster pins the new one; a
// kakel holding the roster before follows with no question; the old one
// answers no more once every kakel has come in on the new.
func TestReplaceRelayCert(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	ctx := ctxOf(t)
	pin, err := laptop.ReplaceRelayCert(ctx, tr.rl.Address, admin)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(pin, tr.rl.Pin) {
		t.Fatal("the pin stayed")
	}
	r, _ := laptop.Roster()
	if !bytes.Equal(r.Relays[0].Pin, pin) {
		t.Fatal("the roster doesn't pin the new certificate")
	}
	// The desktop, on the old pin, takes the roster and so the new pin.
	syncOK(t, desktop)
	dr, _ := desktop.Roster()
	if !bytes.Equal(dr.Relays[0].Pin, pin) {
		t.Fatal("the desktop didn't follow")
	}
	// Both come in on the new pin; then the old one is refused.
	syncOK(t, desktop)
	syncOK(t, laptop)
	syncOK(t, laptop)
	oc := clientFor(tr.rl, laptop.Keys.Device)
	defer oc.Close()
	if _, err := oc.Rosters(ctx, 0); err == nil {
		t.Fatal("the old certificate still answers")
	}
}

// What the removed kakel copied before stays readable to it: Remove
// says so, it can't take that back. The test pins that it is the only
// thing it keeps: its device record goes with the take-over.
func TestTheRemovedKakelsDeviceRecordIsTakenOver(t *testing.T) {
	laptop, desktop, server, admin := threeKakels(t)
	syncOK(t, laptop)
	removeOK(t, laptop, desktop, admin)
	syncOK(t, server)
	if _, ok := server.Names()[desktop.Info.Device]; ok {
		// The record stays its own, written now by the laptop: names
		// are of devices in the roster only.
		r, _ := server.Roster()
		if _, in := r.Device(desktop.Info.Device); in {
			t.Fatal("the server still lists the desktop")
		}
	}
	var body DeviceBody
	sl, ok, err := server.Store.Record(desktop.Info.DeviceRecord)
	if err != nil || !ok {
		t.Fatalf("the server holds no device record of the desktop: %v", err)
	}
	r, _ := server.Roster()
	ring, _ := server.Store.Keyring(server.Keys.Box)
	rec, err := network.OpenRecord(r, ring, nil, sl)
	if err != nil {
		t.Fatalf("the desktop's device record won't open after the take-over: %v", err)
	}
	_ = json.Unmarshal(rec.Body, &body)
	if rec.Writer != laptop.Info.Device || body.Name != "desktop" {
		t.Fatalf("the record: writer %s, name %q", rec.Writer, body.Name)
	}
}
