package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// loseReplies has every roster push for Remove and ReplaceKeys reach
// the relay and its answer get lost, and the relay can't be asked after
// whether it took it, until the test ends or the returned func is
// called.
func loseReplies(t *testing.T) (restore func()) {
	t.Helper()
	wasPush, wasAsk := pushRoster, askHolds
	restore = func() { pushRoster, askHolds = wasPush, wasAsk }
	t.Cleanup(restore)
	pushRoster = func(c *relay.NetworkClient, ctx context.Context, p relay.RosterPush) error {
		if err := wasPush(c, ctx, p); err != nil {
			return err
		}
		return errors.New("connection reset by peer")
	}
	askHolds = func(context.Context, *relay.NetworkClient, network.SignedRoster) (bool, bool) { return false, false }
	return restore
}

// epochKeyOnRelay is the relay's wrapped keys for epoch, asked as k.
func epochKeyOnRelay(t *testing.T, k *Member, epoch uint64) (relay.WrappedKeys, bool) {
	t.Helper()
	c, err := k.Client()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	kp, err := c.Keys(ctxOf(t))
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(kp.Keys, func(w relay.WrappedKeys) bool { return w.Epoch == epoch })
	if i < 0 {
		return relay.WrappedKeys{}, false
	}
	return kp.Keys[i], true
}

// A removal whose answer is lost after the relay took the roster keeps
// the new data key, and the next refresh hands it on.
func TestARemovalWhoseAnswerIsLostIsFinishedLater(t *testing.T) {
	laptop, desktop, server, admin := threeKakels(t)
	alpha := network.NewID()
	share(t, desktop, alpha, "alpha")
	syncOK(t, desktop)
	syncOK(t, laptop)
	restore := loseReplies(t)
	if _, err := laptop.Remove(ctxOf(t), RemoveRequest{Device: desktop.Info.Device, Admin: admin}); !errors.Is(err, ErrUnsure) {
		t.Fatalf("the removal with its answer lost: %v", err)
	}
	if _, ok := laptop.readRotation(); !ok {
		t.Fatal("the new data key was thrown away")
	}
	restore()
	refused(t, desktop)
	syncOK(t, laptop)
	if _, err := laptop.MendKeys(ctxOf(t)); err != nil {
		t.Fatal(err)
	}
	r, _ := laptop.Roster()
	if _, in := r.Device(desktop.Info.Device); in {
		t.Fatal("the laptop's copy still lists the desktop")
	}
	if _, ok := laptop.readRotation(); ok {
		t.Fatal("the rotation is still waiting after the refresh")
	}
	w, ok := epochKeyOnRelay(t, laptop, r.Epoch)
	if !ok || len(w.Devices[server.Info.Device]) == 0 || len(w.Recovery) == 0 {
		t.Fatalf("the relay holds the new key: %v", ok)
	}
	// The desktop's record is taken over, and every record sealed
	// again, as the refresh finished the removal; the next sync sends
	// them.
	syncOK(t, laptop)
	for id, sl := range relayHolds(t, laptop) {
		if sl.Epoch != r.Epoch {
			t.Fatalf("record %s on the relay is sealed under epoch %d, not %d", id, sl.Epoch, r.Epoch)
		}
	}
	syncOK(t, server)
	ring, _ := server.Store.Keyring(server.Keys.Box)
	if _, ok := ring[r.Epoch]; !ok {
		t.Fatal("the server didn't get the new data key")
	}
	if n, _ := nameOf(t, server, alpha); n != "alpha" {
		t.Fatalf("the server holds %q of the desktop's record", n)
	}
}

// Removing the last admin with the code, the answer lost: the new code
// is kept, sealed, and shown once the relay is known to hold the roster
// naming it; the relay gets the new key under the new code.
func TestARemovalWithTheCodeWhoseAnswerIsLostShowsTheNewCode(t *testing.T) {
	tr := startRelay(t)
	laptop, code, admin := create(t, tr)
	server := join(t, laptop, admin, network.RoleServer, "server")
	restore := loseReplies(t)
	if _, err := server.Remove(ctxOf(t), RemoveRequest{Device: laptop.Info.Device, Code: &code}); !errors.Is(err, ErrUnsure) {
		t.Fatalf("the removal with its answer lost: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(server.Dir, rotationFile))
	if err != nil {
		t.Fatal(err)
	}
	if left := server.TakeLeftovers(); left.HasCode {
		t.Fatal("a code was shown before the relay was known to hold it")
	}
	restore()
	syncOK(t, server)
	if _, err := server.MendKeys(ctxOf(t)); err != nil {
		t.Fatal(err)
	}
	left := server.TakeLeftovers()
	if !left.HasCode || left.Code == code {
		t.Fatalf("the new code: %v", left.HasCode)
	}
	if bytes.Contains(raw, []byte(left.Code.String())) && server.KeysHow != "plain" {
		t.Fatal("the new code was kept in the open")
	}
	r, _ := server.Roster()
	if !r.IsRecoveryKey(left.Code.AdminKey().Public().(ed25519.PublicKey)) {
		t.Fatal("the code shown is not the roster's")
	}
	// Until the user saved it, the code is handed out again, after a
	// restart too: the old one no longer works.
	if again := server.TakeLeftovers(); !again.HasCode || again.Code != left.Code {
		t.Fatal("the new code was lost before the user saved it")
	}
	if err := server.ForgetNewCode(); err != nil {
		t.Fatal(err)
	}
	if again := server.TakeLeftovers(); again.HasCode {
		t.Fatal("the code was shown again after it was saved")
	}
	w, ok := epochKeyOnRelay(t, server, r.Epoch)
	if !ok || len(w.Recovery) == 0 {
		t.Fatal("the relay holds no key of the new epoch for the new code")
	}
	if _, err := network.UnwrapDataKey(r, w.Recovery, left.Code.BoxKey()); err != nil {
		t.Fatalf("the new code doesn't open the new key: %v", err)
	}
	if _, ok := server.readRotation(); ok {
		t.Fatal("the rotation is still waiting")
	}
}

// Replacing keys, the answer lost after the relay took the roster: the
// new keys and the new admin key's item are kept, and the next refresh
// moves the kakel to them.
func TestAKeyReplacementWhoseAnswerIsLostIsFinishedLater(t *testing.T) {
	laptop, desktop, _, admin := threeKakels(t)
	laptop.Info.AdminItem = "old item"
	oldID := laptop.Info.Device
	newAdmin := adminKey(t)
	restore := loseReplies(t)
	took, err := laptop.ReplaceKeys(ctxOf(t), admin, newAdmin, "new item")
	if took || !errors.Is(err, ErrUnsure) {
		t.Fatalf("the replacement with its answer lost: %v, %v", took, err)
	}
	if _, ok := laptop.readNextKeys(); !ok || laptop.Info.NextAdminItem != "new item" {
		t.Fatalf("the new keys or the item were thrown away: next item %q", laptop.Info.NextAdminItem)
	}
	restore()
	if laptop.Removed() {
		t.Fatal("the laptop takes itself for removed")
	}
	laptop.FinishKeys(ctxOf(t))
	if laptop.Info.Device == oldID || laptop.Info.AdminItem != "new item" {
		t.Fatalf("not moved to the new keys: device changed %v, item %q", laptop.Info.Device != oldID, laptop.Info.AdminItem)
	}
	left := laptop.TakeLeftovers()
	if !left.KeysReplaced || !slices.Equal(left.DropAdminItems, []string{"old item"}) {
		t.Fatalf("leftovers %+v", left)
	}
	syncOK(t, laptop)
	r, _ := laptop.Roster()
	d, in := r.Device(laptop.Info.Device)
	if !in || !bytes.Equal(d.Admin, newAdmin.Public().(ed25519.PublicKey)) {
		t.Fatal("the roster doesn't name the new keys")
	}
	syncOK(t, desktop)
	share(t, laptop, network.NewID(), "after")
	syncOK(t, laptop)
}

// A key replacement whose push the relay refuses lets the new keys go,
// and their admin key's item, for the program to remove.
func TestARefusedKeyReplacementLetsTheNewKeysGo(t *testing.T) {
	laptop, _, _, admin := threeKakels(t)
	laptop.Info.AdminItem = "old item"
	was := pushRoster
	t.Cleanup(func() { pushRoster = was })
	pushRoster = func(*relay.NetworkClient, context.Context, relay.RosterPush) error {
		return &relay.NetRefusedError{Status: 403, NetRefused: relay.NetRefused{Why: "no"}}
	}
	took, err := laptop.ReplaceKeys(ctxOf(t), admin, adminKey(t), "new item")
	if took || err == nil || errors.Is(err, ErrUnsure) {
		t.Fatalf("a refused replacement: %v, %v", took, err)
	}
	if _, ok := laptop.readNextKeys(); ok || laptop.Info.NextAdminItem != "" {
		t.Fatal("the new keys stayed")
	}
	if _, ok := laptop.readRotation(); ok {
		t.Fatal("the new data key stayed")
	}
	if left := laptop.TakeLeftovers(); !slices.Equal(left.DropAdminItems, []string{"new item"}) || left.KeysReplaced {
		t.Fatalf("leftovers %+v", left)
	}
}

// A kakel that quits after keeping the roster naming its new keys and
// before using them is still in when it opens again, on its new keys.
func TestQuitMidKeyReplacementStaysIn(t *testing.T) {
	laptop, _, _, admin := threeKakels(t)
	ctx := ctxOf(t)
	syncOK(t, laptop)
	before, _ := laptop.Roster()
	keys, err := NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	next := before.Next()
	next.Drop(laptop.Info.Device)
	line := keys.Line(network.RoleAdmin)
	newAdmin := adminKey(t)
	line.Admin = newAdmin.Public().(ed25519.PublicKey)
	next.Admins = append(slices.DeleteFunc(slices.Clone(next.Admins), func(a ed25519.PublicKey) bool {
		return bytes.Equal(a, admin.Public().(ed25519.PublicKey))
	}), line.Admin)
	next.Devices = append(next.Devices, line)
	sr, _, err := network.Sign(next, admin)
	if err != nil {
		t.Fatal(err)
	}
	if err := laptop.saveNextKeys(keys); err != nil {
		t.Fatal(err)
	}
	c, _ := laptop.Client()
	defer c.Close()
	// The relay may cut the old key before it answers.
	_, _ = c.PushRosters(ctx, relay.RosterPush{Base: before.Version, Rosters: []network.SignedRoster{sr}})
	nc := clientFor(before.Relays[0], keys.Device)
	defer nc.Close()
	if !holds(ctx, nc, sr) {
		t.Fatal("the relay didn't take the roster naming the new keys")
	}
	// What useNewKeys does first; then it stops.
	if err := laptop.Store.PutRoster(sr); err != nil {
		t.Fatal(err)
	}
	if laptop.Removed() {
		t.Fatal("mid replacement the laptop takes itself for removed")
	}
	// The relay's removal word, on the old keys' socket, wipes nothing.
	if out, err := laptop.TakeRemoval(ctx, []network.SignedRoster{sr}); out || err != nil {
		t.Fatalf("the removal word mid replacement: %v, %v", out, err)
	}
	again, err := Open(laptop.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if again.Info.Device != line.ID || again.Removed() {
		t.Fatalf("opened again: device %s, want %s; removed %v", again.Info.Device, line.ID, again.Removed())
	}
	if _, ok := again.readNextKeys(); ok {
		t.Fatal("the new keys are still waiting")
	}
	if _, err := again.Pull(ctx); err != nil {
		t.Fatalf("the relay refuses the new keys: %v", err)
	}
}

// Removing a server from a network made before admin keys were tied to
// devices keeps every admin key: the desktop is still an admin.
func TestRemovingKeepsAdminKeysTiedToNoDevice(t *testing.T) {
	laptop, code, admin := create(t, startRelay(t))
	joinAdmin(t, laptop, admin, "desktop")
	server := join(t, laptop, admin, network.RoleServer, "server")
	if _, err := laptop.Pull(ctxOf(t)); err != nil {
		t.Fatal(err)
	}
	// Untie every admin key, as a roster from before. Only the recovery sheet
	// can: an admin key that did would leave one that belongs to nobody.
	before, _ := laptop.Roster()
	untie := func(key ed25519.PrivateKey) error {
		next := before.Next()
		for i := range next.Devices {
			next.Devices[i].Admin = nil
		}
		sr, _, err := network.Sign(next, key)
		if err != nil {
			t.Fatal(err)
		}
		c, _ := laptop.Client()
		defer c.Close()
		_, err = c.PushRosters(ctxOf(t), relay.RosterPush{Base: before.Version, Rosters: []network.SignedRoster{sr}})
		return err
	}
	if err := untie(admin); err == nil {
		t.Fatal("the relay took a version with an admin key that belongs to no computer")
	}
	if err := untie(code.AdminKey()); err != nil {
		t.Fatal(err)
	}
	syncOK(t, laptop)
	untied, _ := laptop.Roster()
	n := len(untied.Admins)
	if n < 2 {
		t.Fatalf("the roster has %d admin keys, want the laptop's and the desktop's", n)
	}
	removeOK(t, laptop, server, admin)
	after, _ := laptop.Roster()
	for _, a := range untied.Admins {
		if !after.IsAdminKey(a) {
			t.Fatalf("an admin key tied to no device was dropped: %d of %d left", len(after.Admins), n)
		}
	}
}

// A kakel off while it was removed asks the relay, which refuses it,
// and takes the proof it is sent: it knows it was removed.
func TestAKakelOffDuringItsRemovalLearnsIt(t *testing.T) {
	laptop, desktop, _, admin := threeKakels(t)
	removeOK(t, laptop, desktop, admin)
	ctx := ctxOf(t)
	if desktop.Removed() {
		t.Fatal("the desktop knew before it asked")
	}
	proof, err := desktop.RemovalProof(ctx)
	if err != nil || len(proof) == 0 {
		t.Fatalf("the relay's proof: %d versions, %v", len(proof), err)
	}
	if out, err := desktop.TakeRemoval(ctx, proof); !out || err != nil {
		t.Fatalf("taking the proof: %v, %v", out, err)
	}
	// The laptop, still in, is told nothing.
	if p, err := laptop.RemovalProof(ctx); err == nil || len(p) > 0 {
		t.Fatalf("a kakel still in was answered: %d, %v", len(p), err)
	}
}
