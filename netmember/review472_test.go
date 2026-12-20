package netmember

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"errors"
	"slices"
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// Tests of the review of who may open the synced secrets (#472). Those that
// fail show a problem.

// thiefPush signs one version for each of steps, on top of each other, and
// hands them to the hub in one push, as a stolen computer m can.
func (h *secretsHome) thiefPush(m *Member, steps ...func(r *network.Roster) ed25519.PrivateKey) {
	h.t.Helper()
	cur := roster(h.t, m)
	p := relay.RosterPush{Base: cur.Version}
	for i, step := range steps {
		n := cur.Next()
		key := step(&n)
		sr, now, err := network.Sign(n, key)
		if err != nil {
			h.t.Fatalf("step %d: %v", i+1, err)
		}
		if err := network.CheckOwn(cur, now, sr); err != nil {
			h.t.Skipf("the rules refuse step %d, as they should: %v", i+1, err)
		}
		p.Rosters, cur = append(p.Rosters, sr), now
	}
	c := m.clientAs(cur.Relays[0], m.Keys.Device)
	defer c.Close()
	if _, err := c.PushRosters(ctxOf(h.t), p); err != nil {
		h.t.Skipf("the hub refuses it, as it should: %v", err)
	}
}

func dropAdmin(r *network.Roster, pub ed25519.PublicKey) {
	r.Admins = slices.DeleteFunc(r.Admins, func(a ed25519.PublicKey) bool { return bytes.Equal(a, pub) })
}

// A thief has a laptop with an admin key, which isn't let in to the secrets.
// They remove one that is, and leave its line for the secrets, as an older kakel
// does. They add the computer again, with an admin key of their own in its line:
// its device key is public. With that key they count as let in, let their own
// laptop in with a box of junk, and leave. The next honest computer makes the
// key that is due, and wraps it, with all before it, for the thief. Nobody said
// yes.
func TestReview472AnAdminKeyAloneOpensTheSecrets(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	first := h.seals(h.laptop)
	thief, vault := h.third, h.has[h.third][0]
	if ring, _ := thief.SecretsKeys(h.u(thief)); len(ring) != 0 {
		t.Fatal("the thief opens them before")
	}
	vk, err := thief.VaultKeyOf(vault)
	h.must(err)
	desk, _ := roster(t, thief).Device(h.desktop.Info.Device)
	theirs := adminKey(t)
	h.thiefPush(thief,
		func(r *network.Roster) ed25519.PrivateKey {
			r.Drop(desk.ID)
			dropAdmin(r, desk.Admin)
			return h.admin3
		},
		func(r *network.Roster) ed25519.PrivateKey {
			d := desk
			d.Admin = theirs.Public().(ed25519.PublicKey)
			r.Devices, r.Admins = append(r.Devices, d), append(r.Admins, d.Admin)
			return h.admin3
		},
		func(r *network.Roster) ed25519.PrivateKey {
			r.Secrets.Readers = append(r.Secrets.Readers, network.SecretsReader{Device: thief.Info.Device, Vault: vk, Box: []byte("junk")})
			return theirs
		},
		func(r *network.Roster) ed25519.PrivateKey {
			r.DropSecretsReaders(desk.ID)
			return theirs
		})
	// The laptop is honest: it syncs, and makes the key that is due.
	h.sync()
	did, err := h.laptop.MendSecrets(ctxOf(t), h.u(h.laptop))
	t.Logf("the laptop made a new key: %v, %v", did, err)
	h.sync()
	if ring, err := thief.SecretsKeys(h.u(thief)); slices.Contains(ring, first) || err == nil {
		t.Errorf("with an admin key alone the thief opens %d secrets keys, the first among them: %v (%v)", len(ring), slices.Contains(ring, first), err)
	}
}

// The same thief, where the only computer let in is the laptop. They remove it,
// turn syncing on anew with a key of their own, and put the laptop back as it
// was, let in with its own vault key, which the roster has. The laptop then
// seals what it has with the thief's key.
func TestReview472TheOthersSealWithTheThiefsKey(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	first := h.seals(h.laptop)
	thief := h.third
	vk, err := thief.VaultKeyOf(h.has[thief][0])
	h.must(err)
	was := roster(t, thief)
	lap, _ := was.Device(h.laptop.Info.Device)
	line, _ := was.Secrets.Reader(lap.ID)
	var key network.SecretsKey
	h.thiefPush(thief,
		func(r *network.Roster) ed25519.PrivateKey {
			r.Drop(lap.ID)
			dropAdmin(r, lap.Admin)
			r.DropSecretsReaders()
			return h.admin3
		},
		func(r *network.Roster) ed25519.PrivateKey {
			key, err = network.NewSecrets(r, []network.SecretsReader{{Device: thief.Info.Device, Vault: vk}}, nil, 0)
			h.must(err)
			return h.admin3
		},
		func(r *network.Roster) ed25519.PrivateKey {
			r.Devices, r.Admins = append(r.Devices, lap), append(r.Admins, lap.Admin)
			h.must(network.LetInSecrets(r, key, lap.ID, line.Vault))
			return h.admin3
		})
	h.sync()
	now := roster(t, h.laptop)
	t.Logf("the laptop stands %+v, key %d after %d", h.laptop.SecretsNow(), now.Secrets.Epoch, first.Epoch)
	ring, err := h.laptop.SecretsKeys(h.u(h.laptop))
	if err == nil && ring[0].Key == key {
		t.Error("the laptop is told to seal its secrets with a key that the thief made")
	}
}

// Nobody syncs secrets. A thief with an admin key turns it on, for themselves.
// The recovery sheet on a server is refused then, at any try, though the list
// that was shown has no secrets: promise B.
func TestReview472TheSheetOnAServerWins(t *testing.T) {
	for _, shown := range []bool{false, true} {
		h := newSecretsHome(t)
		box := join(t, h.laptop, h.admin, network.RoleServer, "box")
		box.SetHubAt(h.oldAddr(), h.old.at)
		h.sync()
		syncOK(t, box)
		look := shownTo(t, box)
		h.must(h.third.TurnOnSecrets(ctxOf(t), h.u(h.third)))
		if shown {
			look = shownTo(t, box)
		}
		_, err := box.Remove(ctxOf(t), RemoveRequest{Device: h.third.Info.Device, Code: &h.code, Look: look})
		if err != nil {
			t.Errorf("list made after the thief: %v: the sheet doesn't remove the thief: %v", shown, err)
		}
	}
}

// A stolen laptop that was let in makes a new key, with junk for the others, and
// is removed with the admin key. The others go on, or have a way to.
func TestReview472JunkForTheOthers(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop, h.third)
	first := h.seals(h.laptop)
	h.thiefPush(h.third, func(r *network.Roster) ed25519.PrivateKey {
		_, err := network.NewSecrets(r, r.SecretsReaders(), nil, 0)
		h.must(err)
		for i := range r.Secrets.Readers {
			r.Secrets.Readers[i].Box = []byte("junk")
		}
		return h.admin3
	})
	h.sync()
	_, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.third.Info.Device, Admin: h.admin, Vault: h.has[h.laptop][0]})
	h.must(err)
	h.sync()
	for _, m := range []*Member{h.laptop, h.desktop} {
		_, err := m.MendSecrets(ctxOf(t), h.u(m))
		t.Logf("%s makes the key that is due: %v", m.Info.DeviceName, err)
		err = m.TurnOnSecrets(ctxOf(t), h.u(m))
		t.Logf("%s turns it on again: %v", m.Info.DeviceName, err)
		h.sync()
	}
	ring, err := h.laptop.SecretsKeys(h.u(h.laptop))
	if err != nil {
		t.Errorf("with the thief gone nobody can seal any more: %v (opens the first: %v)", err, slices.Contains(ring, first))
	}
}

// The only computer let in has another vault key, as its store was put back from
// a backup. Turning syncing on says that all is well.
func TestReview472TurnedOnButClosed(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	h.has[h.laptop] = []*ecdh.PrivateKey{newVault(t)}
	h.must(h.laptop.TurnOnSecrets(ctxOf(t), h.u(h.laptop)))
	if _, err := h.laptop.SecretsKeys(h.u(h.laptop)); errors.Is(err, ErrSecretsClosed) {
		t.Errorf("turned on with no error, and: %v", err)
	}
}

// Syncing is off, after the laptop had it on once. A thief with an admin key
// turns it on and lets the laptop in: its signed vault key is in the versions
// from before. Nobody asked at the laptop, and nothing is said yes to there. It
// counts as let in, and seals with the thief's key.
func TestReview472LetInByAThiefWithSyncingOff(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	line, _ := roster(t, h.third).Secrets.Reader(h.laptop.Info.Device)
	h.must(h.laptop.TurnOffSecrets(ctxOf(t), h.u(h.laptop)))
	h.sync()
	thief := h.third
	h.must(thief.TurnOnSecrets(ctxOf(t), h.u(thief)))
	h.must(thief.GiveSecrets(ctxOf(t), h.u(thief), h.laptop.Info.Device, line.Vault))
	h.sync()
	ring, err := h.laptop.SecretsKeys(h.u(h.laptop))
	if err == nil && ring[0] == h.seals(thief) {
		t.Errorf("turned off at the laptop, it stands %+v, and seals with the thief's key", h.laptop.SecretsNow())
	}
}

// Another computer changes the network just as this one replaces its keys. It
// signs again, and its keys are replaced. The items of its new admin key and
// vault key are then among those that the app takes out of the secrets.
func TestReview472KeysReplacedAtTheSecondTry(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	h.must(h.laptop.SetVaultItem("old vault"))
	was, first := pushRoster, true
	defer func() { pushRoster = was }()
	pushRoster = func(c *relay.NetworkClient, ctx context.Context, p relay.RosterPush) error {
		if first {
			first = false
			pushRoster = was
			// The third asks nobody: it is let in by the desktop meanwhile.
			vk, err := h.third.VaultKeyOf(h.has[h.third][0])
			h.must(err)
			h.must(h.desktop.GiveSecrets(ctxOf(t), h.u(h.desktop), h.third.Info.Device, vk))
		}
		return was(c, ctx, p)
	}
	vault := newVault(t)
	took, err := h.laptop.ReplaceKeysWith(ctxOf(t), KeyReplacement{Unlocked: h.u(h.laptop), Admin: adminKey(t), AdminItem: "new admin", Vault: vault, VaultItem: "new vault"})
	if !took || err != nil {
		t.Fatal(took, err)
	}
	if h.laptop.Info.VaultItem != "new vault" || h.laptop.Info.AdminItem != "new admin" {
		t.Fatalf("its items are %q and %q", h.laptop.Info.VaultItem, h.laptop.Info.AdminItem)
	}
	left := h.laptop.TakeLeftovers().DropAdminItems
	for _, item := range []string{"new vault", "new admin"} {
		if slices.Contains(left, item) {
			t.Errorf("the app is told to delete the item %q, which is in use: %q", item, left)
		}
	}
}

// What a user can do in TestReview472JunkForTheOthers: all turn syncing off, and
// one turns it on.
func TestReview472OffAndOnAfterJunk(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop, h.third)
	first := h.seals(h.laptop)
	h.thiefPush(h.third, func(r *network.Roster) ed25519.PrivateKey {
		_, err := network.NewSecrets(r, r.SecretsReaders(), nil, 0)
		h.must(err)
		for i := range r.Secrets.Readers {
			r.Secrets.Readers[i].Box = []byte("junk")
		}
		return h.admin3
	})
	h.sync()
	_, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.third.Info.Device, Admin: h.admin, Vault: h.has[h.laptop][0]})
	h.must(err)
	h.sync()
	h.must(h.desktop.TurnOffSecrets(ctxOf(t), h.u(h.desktop)))
	h.sync()
	h.must(h.laptop.TurnOffSecrets(ctxOf(t), h.u(h.laptop)))
	h.must(h.laptop.TurnOnSecrets(ctxOf(t), h.u(h.laptop)))
	ring, err := h.laptop.SecretsKeys(h.u(h.laptop))
	if err != nil || !slices.Contains(ring, first) {
		t.Errorf("it opens %d keys: %v", len(ring), err)
	}
}

// A thief turns syncing on with the highest number that the rules take. The
// sheet wins at the first try, and once more after a new key.
func TestReview472TheHighestNumber(t *testing.T) {
	h := newSecretsHome(t)
	vk, err := h.third.VaultKeyOf(h.has[h.third][0])
	h.must(err)
	h.thiefPush(h.third, func(r *network.Roster) ed25519.PrivateKey {
		_, err := network.NewSecrets(r, []network.SecretsReader{{Device: h.third.Info.Device, Vault: vk}}, nil, network.MaxRevision/2-1)
		h.must(err)
		return h.admin3
	})
	h.sync()
	code := h.code
	for i := range 3 {
		look := shownTo(t, h.laptop)
		if i == 0 {
			look.Drop(h.third.Info.Device)
		}
		mine, err := h.laptop.VaultKeyOf(h.has[h.laptop][0])
		h.must(err)
		out, err := h.laptop.UseSheet(ctxOf(t), SheetUse{Look: *look, Code: code, LetIn: &mine})
		if err != nil {
			t.Fatalf("use %d of the sheet: %v", i+1, err)
		}
		code = out.Code
		h.sync()
		if _, err := h.laptop.SecretsKeys(h.u(h.laptop)); err != nil {
			t.Errorf("after use %d: %v", i+1, err)
		}
		// A key is due, and made, in between.
		vk, err := h.desktop.VaultKeyOf(h.has[h.desktop][0])
		h.must(err)
		h.must(h.laptop.GiveSecrets(ctxOf(t), h.u(h.laptop), h.desktop.Info.Device, vk))
		h.sync()
		h.must(h.desktop.TurnOffSecrets(ctxOf(t), h.u(h.desktop)))
		h.sync()
		if _, err := h.laptop.MendSecrets(ctxOf(t), h.u(h.laptop)); err != nil {
			t.Errorf("a new key after use %d: %v", i+1, err)
		}
	}
}
