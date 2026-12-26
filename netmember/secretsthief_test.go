package netmember

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// What a thief with an admin key does to the synced secrets, and what else
// leaves somebody stuck with them.

// thiefPush signs one version for each of steps, on top of each other, and
// hands them to the hub in one push, as a stolen computer m can. It returns how
// many of them the rules took before they refused one: then the hub is given all
// of them all the same, and has to refuse the push.
func (h *secretsHome) thiefPush(m *Member, steps ...func(r *network.Roster) ed25519.PrivateKey) (took int) {
	h.t.Helper()
	good := true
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
			if !errors.Is(err, network.ErrSecretsRule) {
				h.t.Fatalf("step %d: %v", i+1, err)
			}
			good = false
		}
		if good {
			took++
		}
		p.Rosters, cur = append(p.Rosters, sr), now
	}
	c := m.clientAs(cur.Relays[0], m.Keys.Device)
	defer c.Close()
	if err := paced(func() error { _, err := c.PushRosters(ctxOf(h.t), p); return err }); (err == nil) != good {
		h.t.Fatalf("the rules take %d of %d, and the hub says %v", took, len(steps), err)
	}
	return took
}

func dropAdmin(r *network.Roster, pub ed25519.PublicKey) {
	r.Admins = slices.DeleteFunc(r.Admins, func(a ed25519.PublicKey) bool { return bytes.Equal(a, pub) })
}

// A thief has a laptop with an admin key, which isn't let in to the secrets.
// They remove one that is, and leave its line for the secrets, as an older kakel
// does. They add the computer again, with an admin key of their own in its line:
// its device key is public. Were that line to count, they would be let in with
// that key, could let their own laptop in with a box of junk, and leave. The next
// honest computer would make the key that is due, and wrap it, with all before
// it, for the thief.
func TestAnAdminKeyAloneOpensNoSecrets(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	first := h.seals(h.laptop)
	thief := h.third
	if ring, _ := thief.SecretsKeys(h.u(thief)); len(ring) != 0 {
		t.Fatal("the thief opens them before")
	}
	vk, err := thief.VaultKeyOf(h.u(thief))
	h.must(err)
	desk, _ := roster(t, thief).Device(h.desktop.Info.Device)
	theirs := adminKey(t)
	if took := h.thiefPush(thief,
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
		}); took != 1 {
		t.Errorf("the rules take %d of the thief's versions, and not the removal alone", took)
	}
	// The laptop is honest: it syncs, and makes the key that is due.
	h.sync()
	_, err = h.laptop.MendSecrets(ctxOf(t), h.u(h.laptop))
	h.must(err)
	h.sync()
	if ring, err := thief.SecretsKeys(h.u(thief)); slices.Contains(ring, first) || err == nil {
		t.Errorf("with an admin key alone the thief opens %d secrets keys, the first among them: %v (%v)", len(ring), slices.Contains(ring, first), err)
	}
}

// The same thief, where the only computer let in is the laptop. They remove it,
// turn syncing on anew with a key of their own, and put the laptop back as it
// was, let in with its own vault key, which the roster has. The rules can't tell
// that from a user who does so. The laptop can: it seals nothing, says why, and
// goes on once the thief is removed.
func TestNobodySealsWithTheKeyOfAThiefWhoPutThemBack(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	first := h.seals(h.laptop)
	thief := h.third
	vk, err := thief.VaultKeyOf(h.u(thief))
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
	ring, err := h.laptop.SecretsKeys(h.u(h.laptop))
	if !errors.Is(err, ErrSecretsNew) || slices.ContainsFunc(ring, func(k network.NumberedKey) bool { return k.Key == key }) || !slices.Contains(ring, first) {
		t.Errorf("the laptop has %d keys, the first %v: %v", len(ring), slices.Contains(ring, first), err)
	}
	if now := h.laptop.SecretsNow(); !now.Here || !now.Unagreed {
		t.Errorf("it stands %+v", now)
	}
	if did, err := h.laptop.MendSecrets(ctxOf(t), h.u(h.laptop)); did || !errors.Is(err, ErrSecretsNew) {
		t.Errorf("it makes a new key for the thief too: %v, %v", did, err)
	}
	deskVK, err := h.desktop.VaultKeyOf(h.u(h.desktop))
	h.must(err)
	if err := h.laptop.GiveSecrets(ctxOf(t), h.u(h.laptop), h.desktop.Info.Device, deskVK); !errors.Is(err, ErrSecretsNew) {
		t.Errorf("it lets another in to the thief's key: %v", err)
	}
	if err := h.laptop.TurnOnSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow()); !errors.Is(err, ErrSecretsNew) {
		t.Errorf("turned on again it says %v", err)
	}
	// With the thief gone the laptop goes on by itself.
	_, err = h.laptop.Remove(ctxOf(t), RemoveRequest{Device: thief.Info.Device, Admin: h.admin})
	h.must(err)
	_, err = h.laptop.MendSecrets(ctxOf(t), h.u(h.laptop))
	h.must(err)
	ring, err = h.laptop.SecretsKeys(h.u(h.laptop))
	if err != nil || !slices.Contains(ring, first) || ring[0].Key == key || ring[0] == first {
		t.Errorf("with the thief gone it has %d keys: %v", len(ring), err)
	}
}

// Nobody syncs secrets. A thief with an admin key turns it on, for themselves.
// The recovery sheet on a server wins all the same: at once where the list that
// was shown has no secrets, and else once its user says that syncing ends.
func TestTheSheetOnAServerWinsOverAThiefWhoTurnsSyncingOn(t *testing.T) {
	for _, shown := range []bool{false, true} {
		h := newSecretsHome(t)
		box := join(t, h.laptop, h.admin, network.RoleServer, "box")
		box.SetHubAt(h.oldAddr(), h.old.at)
		h.sync()
		syncOK(t, box)
		look := shownTo(t, box)
		h.must(h.third.TurnOnSecrets(ctxOf(t), h.u(h.third), h.third.SecretsNow()))
		if shown {
			look = shownTo(t, box)
		}
		req := RemoveRequest{Device: h.third.Info.Device, Code: &h.code, Look: look}
		if shown {
			if _, err := box.Remove(ctxOf(t), req); !errors.Is(err, ErrSecretsServer) {
				t.Errorf("a list with synced secrets is signed with no question: %v", err)
			}
			req.EndSecrets = true
		}
		if _, err := box.Remove(ctxOf(t), req); err != nil {
			t.Errorf("list made after the thief: %v: the sheet doesn't remove the thief: %v", shown, err)
		}
		if r := roster(t, box); r.Secrets != nil || r.IsAdminKey(h.admin3.Public().(ed25519.PublicKey)) {
			t.Errorf("list made after the thief: %v: the thief's secrets or key stay", shown)
		}
	}
}

// A thief with an admin key takes the laptop off, and puts it back with that key
// in its line too. The
// sheet removes the thief all the same. With the laptop's secrets open its line
// gets its own key back, and else it has none, which is said.
func TestTheSheetWinsOverAThiefsAdminKeyInItsLine(t *testing.T) {
	for _, open := range []bool{true, false} {
		h := newSecretsHome(t)
		h.on()
		line, _ := roster(t, h.third).Device(h.laptop.Info.Device)
		h.thiefPush(h.third, func(r *network.Roster) ed25519.PrivateKey {
			r.Drop(h.laptop.Info.Device)
			r.DropSecretsReaders()
			return h.admin3
		}, func(r *network.Roster) ed25519.PrivateKey {
			line.Admin = pubOfKey(h.admin3)
			r.Devices = append(r.Devices, line)
			return h.admin3
		})
		h.sync()
		req := RemoveRequest{Device: h.third.Info.Device, Code: &h.code, Look: shownTo(t, h.laptop)}
		if open {
			req.Admin, req.Vault = h.admin, h.has[h.laptop][0]
		} else {
			if _, err := h.laptop.Remove(ctxOf(t), req); !errors.Is(err, ErrSecretsNobody) {
				t.Fatalf("with nobody who opens the synced secrets left the sheet says %v", err)
			}
			req.Nobody = true
		}
		out, err := h.laptop.Remove(ctxOf(t), req)
		if err != nil {
			t.Fatalf("with its secrets open %v the sheet doesn't win: %v", open, err)
		}
		r := roster(t, h.laptop)
		d, _ := r.Device(h.laptop.Info.Device)
		if r.IsAdminKey(pubOfKey(h.admin3)) || open != bytes.Equal(d.Admin, pubOfKey(h.admin)) || !open && len(d.Admin) > 0 || open == (len(out.Problems) > 0) {
			t.Errorf("with its secrets open %v: its line is %+v, and it says %q", open, d, out.Problems)
		}
		if open {
			h.seals(h.laptop)
		}
	}
}

// A stolen laptop that was let in makes a new key, with junk for the others, and
// is removed with the admin key. The others go on, or have a way to.
func TestJunkForTheOthersStopsNobody(t *testing.T) {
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
	seal := h.seals(h.laptop)
	if seal == first || h.seals(h.desktop) != seal {
		t.Error("with the thief gone the two don't seal with one new key")
	}
	for _, m := range []*Member{h.laptop, h.desktop} {
		if ring, err := m.SecretsKeys(h.u(m)); err != nil || !slices.Contains(ring, first) {
			t.Errorf("%s has %d keys, the first %v: %v", m.Info.DeviceName, len(ring), slices.Contains(ring, first), err)
		}
	}
}

// The only computer let in has another vault key, as its store was put back from
// a backup. Turning syncing on starts a new key for it, and doesn't just say that
// all is well.
func TestTurningItOnAgainMakesAKeyThatOpens(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	h.has[h.laptop] = []*ecdh.PrivateKey{newVault(t)}
	h.must(h.laptop.TurnOnSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow()))
	if _, err := h.laptop.SecretsKeys(h.u(h.laptop)); err != nil {
		t.Errorf("turned on with no error, and: %v", err)
	}
	// With another one let in, that one has to let it in again.
	h = newSecretsHome(t)
	h.on(h.desktop)
	h.has[h.laptop] = []*ecdh.PrivateKey{newVault(t)}
	if err := h.laptop.TurnOnSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow()); !errors.Is(err, ErrSecretsClosed) {
		t.Errorf("turned on where another is let in: %v", err)
	}
	_, err := h.laptop.AskSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow())
	h.must(err)
	h.sync()
	asks := h.desktop.SecretsAsks()
	if len(asks) != 1 {
		t.Fatalf("the desktop is asked %+v", asks)
	}
	h.must(h.desktop.GiveSecrets(ctxOf(t), h.u(h.desktop), asks[0].Device, asks[0].Vault))
	h.sync()
	if h.seals(h.laptop) != h.seals(h.desktop) {
		t.Error("let in again it seals with another key")
	}
}

// Syncing is off, after the laptop had it on once. A thief with an admin key
// turns it on and lets the laptop in: its signed vault key is in the versions
// from before. Nobody asked at the laptop, and nothing is said yes to there. So
// nothing is sealed with the thief's key, until the laptop's user says yes.
func TestNobodySealsForAThiefWhoTurnsSyncingOn(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	line, _ := roster(t, h.third).Secrets.Reader(h.laptop.Info.Device)
	h.must(h.laptop.TurnOffSecrets(ctxOf(t), h.u(h.laptop)))
	h.sync()
	thief := h.third
	h.must(thief.TurnOnSecrets(ctxOf(t), h.u(thief), thief.SecretsNow()))
	h.must(thief.GiveSecrets(ctxOf(t), h.u(thief), h.laptop.Info.Device, line.Vault))
	h.sync()
	ring, err := h.laptop.SecretsKeys(h.u(h.laptop))
	if theirs := h.seals(thief); !errors.Is(err, ErrSecretsNew) || slices.Contains(ring, theirs) {
		t.Errorf("turned off at the laptop, it stands %+v, and is given %d keys: %v", h.laptop.SecretsNow(), len(ring), err)
	}
	theirs := h.seals(thief)
	h.must(h.laptop.AgreeSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow()))
	h.sync()
	if now := h.seals(h.laptop); now != h.seals(thief) || now == theirs {
		t.Error("its user said yes, and the two don't seal with one new key")
	}
}

// The thief puts back both that were let in, and is removed. Neither computer can
// tell whether the other should be there, as its user may have removed it, nor
// whether a yes there is the user's: who was removed has the key from before too.
// So each asks its user once, and then both go on with one key that the thief
// doesn't have.
func TestOneYesOnEachGetsAllGoingAfterAThief(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	first, thief := h.seals(h.laptop), h.third
	vk, err := thief.VaultKeyOf(h.u(thief))
	h.must(err)
	was := roster(t, thief)
	var key network.SecretsKey
	h.thiefPush(thief, func(r *network.Roster) ed25519.PrivateKey {
		for _, m := range []*Member{h.laptop, h.desktop} {
			d, _ := was.Device(m.Info.Device)
			r.Drop(d.ID)
			dropAdmin(r, d.Admin)
		}
		r.DropSecretsReaders()
		return h.admin3
	}, func(r *network.Roster) ed25519.PrivateKey {
		key, err = network.NewSecrets(r, []network.SecretsReader{{Device: thief.Info.Device, Vault: vk}}, nil, 0)
		h.must(err)
		return h.admin3
	}, func(r *network.Roster) ed25519.PrivateKey {
		for _, m := range []*Member{h.laptop, h.desktop} {
			d, _ := was.Device(m.Info.Device)
			line, _ := was.Secrets.Reader(d.ID)
			r.Devices, r.Admins = append(r.Devices, d), append(r.Admins, d.Admin)
			h.must(network.LetInSecrets(r, key, d.ID, line.Vault))
		}
		return h.admin3
	})
	h.sync()
	_, err = h.laptop.Remove(ctxOf(t), RemoveRequest{Device: thief.Info.Device, Admin: h.admin, Vault: h.has[h.laptop][0]})
	h.must(err)
	h.sync()
	for _, m := range []*Member{h.laptop, h.desktop} {
		if _, err := m.MendSecrets(ctxOf(t), h.u(m)); !errors.Is(err, ErrSecretsNew) {
			t.Errorf("%s goes on with nobody asked: %v", m.Info.DeviceName, err)
		}
	}
	h.must(h.desktop.AgreeSecrets(ctxOf(t), h.u(h.desktop), h.desktop.SecretsNow()))
	h.sync()
	if ring, err := h.laptop.SecretsKeys(h.u(h.laptop)); !errors.Is(err, ErrSecretsNew) || !slices.Contains(ring, first) {
		t.Errorf("after a yes on the desktop alone the laptop has %d keys: %v", len(ring), err)
	}
	h.must(h.laptop.AgreeSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow()))
	h.sync()
	if seal := h.seals(h.desktop); seal != h.seals(h.laptop) || seal.Key == key || seal == first {
		t.Error("after a yes on both the two don't seal with one new key")
	}
	if ring, err := h.laptop.SecretsKeys(h.u(h.laptop)); err != nil || !slices.Contains(ring, first) {
		t.Errorf("the laptop lost what was sealed before: %v", err)
	}
}

// Another computer changes the network just as this one replaces its keys. It
// signs again, and its keys are replaced. The items of its new admin key and
// vault key are in use then, so the app isn't told to take them out of the
// secrets. Given up at the last try, they aren't, and it is.
func TestKeysReplacedAtTheSecondTryStayInTheStore(t *testing.T) {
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
			vk, err := h.third.VaultKeyOf(h.u(h.third))
			h.must(err)
			h.must(h.desktop.GiveSecrets(ctxOf(t), h.u(h.desktop), h.third.Info.Device, vk))
		}
		return was(c, ctx, p)
	}
	admin, vault := adminKey(t), newVault(t)
	took, err := h.laptop.ReplaceKeysWith(ctxOf(t), KeyReplacement{Unlocked: h.u(h.laptop), Admin: admin, AdminItem: "new admin", Vault: vault, VaultItem: "new vault"})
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

	tries := 0
	pushRoster = func(*relay.NetworkClient, context.Context, relay.RosterPush) error {
		tries++
		return &relay.NetRefusedError{Status: http.StatusConflict}
	}
	took, err = h.laptop.ReplaceKeysWith(ctxOf(t), KeyReplacement{Unlocked: Unlocked{Admin: admin, Vault: vault},
		Admin: adminKey(t), AdminItem: "lost admin", Vault: newVault(t), VaultItem: "lost vault"})
	if took || err == nil || tries < 2 {
		t.Fatalf("refused %d times: %v, %v", tries, took, err)
	}
	left = h.laptop.TakeLeftovers().DropAdminItems
	if !slices.Contains(left, "lost admin") || !slices.Contains(left, "lost vault") || slices.Contains(left, "new admin") || slices.Contains(left, "new vault") {
		t.Errorf("given up, the app is told to delete %q", left)
	}
	if _, ok := h.laptop.readNextKeys(); ok || h.laptop.Info.NextAdminItem != "" || h.laptop.Info.NextVaultItem != "" {
		t.Error("given up, the new keys stay")
	}
}

// The same junk, and all turn syncing off, and one turns it on.
func TestTurnedOffAndOnAfterJunk(t *testing.T) {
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
	h.must(h.laptop.TurnOnSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow()))
	ring, err := h.laptop.SecretsKeys(h.u(h.laptop))
	if err != nil || !slices.Contains(ring, first) {
		t.Errorf("it opens %d keys: %v", len(ring), err)
	}
}

// A thief turns syncing on with the highest number that the rules take. The
// sheet wins at the first try, and once more after a new key.
func TestTheSheetWinsOverTheHighestNumber(t *testing.T) {
	h := newSecretsHome(t)
	vk, err := h.third.VaultKeyOf(h.u(h.third))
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
		mine, err := h.laptop.VaultKeyOf(h.u(h.laptop))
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
		vk, err := h.desktop.VaultKeyOf(h.u(h.desktop))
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

// The desktop is away while a thief takes it off, and the laptop turns syncing
// off. The thief then turns it on with the key check from before, which the
// desktop's user agreed to, and puts the desktop back. It doesn't take that for
// the key it knows: it would make a new one, and wrap it for the thief.
func TestAKeyFromBeforePutBackDoesNotCount(t *testing.T) {
	// The desktop's line has junk in it, or is the one from before, which opens.
	for _, opens := range []bool{false, true} {
		t.Run(fmt.Sprintf("opens %v", opens), func(t *testing.T) {
			h := newSecretsHome(t)
			h.on(h.desktop)
			first, thief := h.seals(h.laptop), h.third
			was := roster(t, thief)
			desk, _ := was.Device(h.desktop.Info.Device)
			line, _ := was.Secrets.Reader(desk.ID)
			vk, err := thief.VaultKeyOf(h.u(thief))
			h.must(err)
			h.thiefPush(thief, func(r *network.Roster) ed25519.PrivateKey {
				r.Drop(desk.ID)
				r.DropSecretsReaders()
				return h.admin3
			})
			syncOK(t, h.laptop)
			h.must(h.laptop.TurnOffSecrets(ctxOf(t), h.u(h.laptop)))
			syncOK(t, thief)
			junk := []byte("junk")
			box := junk
			if opens {
				box = line.Box
			}
			if took := h.thiefPush(thief, func(r *network.Roster) ed25519.PrivateKey {
				s := *was.Secrets
				s.Readers = []network.SecretsReader{{Device: thief.Info.Device, Vault: vk, Box: junk}}
				r.Secrets = &s
				return h.admin3
			}, func(r *network.Roster) ed25519.PrivateKey {
				r.Devices, r.Admins = append(r.Devices, desk), append(r.Admins, desk.Admin)
				r.Secrets.Readers = append(r.Secrets.Readers, network.SecretsReader{Device: desk.ID, Vault: line.Vault, Box: box})
				return h.admin3
			}); took != 2 {
				t.Fatalf("the rules take %d", took)
			}
			h.sync()
			if did, err := h.desktop.MendSecrets(ctxOf(t), h.u(h.desktop)); did || !errors.Is(err, ErrSecretsNew) {
				t.Errorf("the desktop takes it for the key it knows: %v, %v", did, err)
			}
			h.sync()
			if ring, _ := thief.SecretsKeys(h.u(thief)); slices.Contains(ring, first) {
				t.Error("the thief opens what was sealed before")
			}
		})
	}
}

// The only computer let in is taken off by a thief, who starts anew with two
// laptops of their own. The user removes one of them with the sheet, on a
// computer that isn't let in, and doesn't know the other. The sheet opens all
// there ever was, and gives none of it to that one.
func TestTheSheetGivesNothingToWhoStartedAnew(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	first, thief := h.seals(h.laptop), h.third
	own, err := NewKeys()
	h.must(err)
	ownAdmin, ownVault := adminKey(t), newVault(t)
	vk, err := thief.VaultKeyOf(h.u(thief))
	h.must(err)
	ownVK, err := network.SignVaultKey(thief.Info.Network, ownVault.PublicKey(), pubOfKey(ownAdmin), own.Device)
	h.must(err)
	d := own.Line(network.RoleAdmin)
	d.Admin = pubOfKey(ownAdmin)
	var key network.SecretsKey
	h.thiefPush(thief, func(r *network.Roster) ed25519.PrivateKey {
		r.Drop(h.laptop.Info.Device)
		r.DropSecretsReaders()
		r.Devices, r.Admins = append(r.Devices, d), append(r.Admins, d.Admin)
		return h.admin3
	}, func(r *network.Roster) ed25519.PrivateKey {
		key, err = network.NewSecrets(r, []network.SecretsReader{{Device: thief.Info.Device, Vault: vk}}, nil, 0)
		h.must(err)
		return h.admin3
	}, func(r *network.Roster) ed25519.PrivateKey {
		h.must(network.LetInSecrets(r, key, d.ID, ownVK))
		return h.admin3
	})
	h.sync()
	look := shownTo(t, h.desktop)
	if w := look.Row(d.ID); w == nil || w.Secrets {
		t.Errorf("the list has %+v", w)
	}
	_, err = h.desktop.Remove(ctxOf(t), RemoveRequest{Device: thief.Info.Device, Code: &h.code, Look: look, Admin: h.admin2, Vault: h.has[h.desktop][0]})
	h.must(err)
	_, rs, err := h.desktop.chain()
	h.must(err)
	if slices.Contains(network.SecretsKeysOf(rs, ownVault), first) {
		t.Error("the thief's other laptop opens what was sealed before")
	}
	// Nobody else is left who may open them, so the desktop is let in.
	if ring, err := h.desktop.SecretsKeys(h.u(h.desktop)); err != nil || !slices.Contains(ring, first) {
		t.Errorf("the desktop, where the sheet was used, has %d keys: %v", len(ring), err)
	}
}
