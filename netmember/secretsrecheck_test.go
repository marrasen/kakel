package netmember

import (
	"crypto/ed25519"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// removedByKey has the laptop remove m with its admin key alone.
func (h *secretsHome) removedByKey(m *Member) {
	h.t.Helper()
	_, err := h.laptop.Remove(ctxOf(h.t), RemoveRequest{Device: m.Info.Device, Admin: h.admin, Vault: h.has[h.laptop][0]})
	h.must(err)
	h.sync()
}

// The user had syncing on twice, and turned it off. A thief with an admin key
// alone turns it on, with a lower number than before, as the rules take any where
// syncing is off. The user removes the thief, and turns syncing on again. That
// has to work without the recovery sheet, on either computer, and no number is
// used for two keys of theirs.
func TestSyncingIsTurnedOnAgainAfterAThiefsLowNumber(t *testing.T) {
	for _, on := range []string{"laptop", "desktop"} {
		h := newSecretsHome(t)
		for range 2 {
			h.must(h.laptop.TurnOnSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow()))
			h.use()
			h.must(h.laptop.TurnOffSecrets(ctxOf(t), h.u(h.laptop)))
		}
		h.sync()
		vk, err := h.third.VaultKeyOf(h.u(h.third))
		h.must(err)
		if took := h.thiefPush(h.third, func(r *network.Roster) ed25519.PrivateKey {
			_, err := network.NewSecrets(r, []network.SecretsReader{{Device: h.third.Info.Device, Vault: vk}}, nil, 0)
			h.must(err)
			return h.admin3
		}); took != 1 {
			t.Fatal("the rules refuse the thief's version")
		}
		h.sync()
		h.removedByKey(h.third)
		m, other := h.laptop, h.desktop
		if on == "desktop" {
			m, other = other, m
		}
		if err := m.TurnOnSecrets(ctxOf(t), h.u(m), m.SecretsNow()); err != nil {
			t.Fatalf("with the thief gone, %s can't turn syncing on: %v (it stands %+v)", on, err, m.SecretsNow())
		}
		h.sync()
		h.letIn(m, other)
		now := h.seals(m)
		if h.seals(other) != now {
			t.Error("the two seal with two keys")
		}
		for _, k := range h.used {
			if ring, _ := h.ringOf(h.laptop); now.Epoch <= k.Epoch || !slices.Contains(ring, k) {
				t.Errorf("turned on by the %s, the key is %d after %d, and the laptop opens %d", on, now.Epoch, k.Epoch, len(ring))
			}
		}
	}
}

// The user turns syncing off on the third laptop, which is stolen before another
// computer that is let in was unlocked, and so made the key that is due. The
// thief takes the laptop off, starts anew with the key from before sealed in
// theirs, puts the laptop back, and makes one key more. Nobody let the third in
// again, so the laptop must not seal for it.
func TestNobodySealsForAComputerThatTurnedSyncingOff(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.third)
	thief := h.third
	h.must(thief.TurnOffSecrets(ctxOf(t), h.u(thief)))
	was := roster(t, thief)
	lap, _ := was.Device(h.laptop.Info.Device)
	line, _ := was.Secrets.Reader(lap.ID)
	_, rs, err := thief.chain()
	h.must(err)
	old := network.SecretsKeysOf(rs, h.has[thief]...)
	vk, err := thief.VaultKeyOf(h.u(thief))
	h.must(err)
	var key network.SecretsKey
	if took := h.thiefPush(thief, func(r *network.Roster) ed25519.PrivateKey {
		r.Drop(lap.ID)
		dropAdmin(r, lap.Admin)
		r.DropSecretsReaders()
		return h.admin3
	}, func(r *network.Roster) ed25519.PrivateKey {
		key, err = network.NewSecrets(r, []network.SecretsReader{{Device: thief.Info.Device, Vault: vk}}, old, 0)
		h.must(err)
		return h.admin3
	}, func(r *network.Roster) ed25519.PrivateKey {
		r.Devices, r.Admins = append(r.Devices, lap), append(r.Admins, lap.Admin)
		h.must(network.LetInSecrets(r, key, lap.ID, line.Vault))
		return h.admin3
	}, func(r *network.Roster) ed25519.PrivateKey {
		key, err = network.NewSecrets(r, r.SecretsReaders(), old, 0)
		h.must(err)
		return h.admin3
	}); took != 4 {
		t.Fatalf("the rules take %d", took)
	}
	h.sync()
	_, err = h.laptop.MendSecrets(ctxOf(t), h.u(h.laptop))
	t.Logf("mend: %v", err)
	ring, err := h.laptop.SecretsKeys(h.u(h.laptop))
	if !errors.Is(err, ErrSecretsNew) || slices.ContainsFunc(ring, func(k network.NumberedKey) bool { return k.Key == key }) {
		t.Errorf("the laptop seals with a key that the thief made, and nobody is asked: %v", err)
	}
}

// The desktop asks to be let in. Before the laptop's user says yes there, they
// turn syncing off and on again. The desktop's user agreed, and no other computer
// had a part in it, so it isn't told that somebody started the secrets anew.
func TestAskedBeforeSyncingWasTurnedOffAndOn(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	_, err := h.desktop.AskSecrets(ctxOf(t), h.u(h.desktop), h.desktop.SecretsNow())
	h.must(err)
	h.sync()
	h.must(h.laptop.TurnOffSecrets(ctxOf(t), h.u(h.laptop)))
	h.must(h.laptop.TurnOnSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow()))
	h.sync()
	asks := h.laptop.SecretsAsks()
	if len(asks) != 1 {
		t.Fatalf("the laptop is asked %+v", asks)
	}
	h.must(h.laptop.GiveSecrets(ctxOf(t), h.u(h.laptop), asks[0].Device, asks[0].Vault))
	h.sync()
	if _, err := h.desktop.SecretsKeys(h.u(h.desktop)); err != nil {
		t.Errorf("the desktop, which asked: %v", err)
	}
	h.must(h.desktop.AgreeSecrets(ctxOf(t), h.u(h.desktop), h.desktop.SecretsNow()))
	h.sync()
	if h.seals(h.desktop) != h.seals(h.laptop) {
		t.Error("after a yes the two seal with two keys")
	}
}

// What the laptop remembers of the keys it trusts is gone, as its folder was put
// back from before. One yes there gets it going, and nothing is lost.
func TestTheKeysAgreedToAreForgotten(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	first := h.seals(h.laptop)
	h.must(forget(h.laptop))
	_, err := h.laptop.SecretsKeys(h.u(h.laptop))
	if !errors.Is(err, ErrSecretsNew) || !strings.Contains(err.Error(), "put back from an older copy") {
		t.Errorf("it says: %v", err)
	}
	h.must(h.laptop.AgreeSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow()))
	h.sync()
	if h.seals(h.laptop) != h.seals(h.desktop) {
		t.Error("the two seal with two keys")
	}
	if ring, _ := h.laptop.SecretsKeys(h.u(h.laptop)); !slices.Contains(ring, first) {
		t.Error("what was sealed before is lost")
	}
}

// The user turned syncing off and on again once, and the laptop and the desktop
// sync since. They use the recovery sheet on the third laptop, which doesn't, or
// in a recovery, and keep all. Both may open the secrets still, or the list says
// that they won't: here it says nothing of it, and neither may after.
func TestTheSheetAfterSyncingWasTurnedOffAndOnKeepsWhoReads(t *testing.T) {
	for _, again := range []bool{false, true} {
		h := newSecretsHome(t)
		if again {
			h.must(h.laptop.TurnOnSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow()))
			h.must(h.laptop.TurnOffSecrets(ctxOf(t), h.u(h.laptop)))
		}
		h.on(h.desktop)
		look := shownTo(t, h.third)
		for _, m := range []*Member{h.laptop, h.desktop} {
			t.Logf("off and on %v: the list says that %s may open them: %v", again, m.Info.DeviceName, look.Row(m.Info.Device).Secrets)
		}
		_, err := h.third.UseSheet(ctxOf(t), SheetUse{Look: *look, Code: h.code})
		h.must(err)
		h.sync()
		for _, m := range []*Member{h.laptop, h.desktop} {
			if now := m.SecretsNow(); !now.Here {
				t.Errorf("off and on %v: after the sheet %s isn't let in: %+v", again, m.Info.DeviceName, now)
			}
		}
		if err := h.laptop.TurnOnSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow()); err != nil {
			t.Errorf("off and on %v: turned on again: %v", again, err)
		}
	}
}

// The network is recovered on a new computer, after syncing was off and on again.
// The laptop and the desktop, which stay, may open the secrets still, and so does
// the new one.
func TestARecoveryKeepsWhoReads(t *testing.T) {
	h := newLostHome(t)
	lap, desk := Unlocked{Admin: h.admin, Vault: newVault(t)}, Unlocked{Admin: h.admin2, Vault: newVault(t)}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(h.laptop.TurnOnSecrets(ctxOf(t), lap, h.laptop.SecretsNow()))
	must(h.laptop.TurnOffSecrets(ctxOf(t), lap))
	must(h.laptop.TurnOnSecrets(ctxOf(t), lap, h.laptop.SecretsNow()))
	syncOK(t, h.desktop)
	_, err := h.desktop.AskSecrets(ctxOf(t), desk, h.desktop.SecretsNow())
	must(err)
	vk, err := h.desktop.VaultKeyOf(desk)
	must(err)
	must(h.laptop.GiveSecrets(ctxOf(t), lap, h.desktop.Info.Device, vk))
	was, err := h.laptop.SecretsKeys(lap)
	must(err)
	syncOK(t, h.box)
	r := rescue(t, h.sheet.Code)
	o := h.rescueHub(r)
	asksNew(t, h.box)
	old, _ := r.Old(h.sheet.SheetFacts)
	look, err := r.Look(ctxOf(t), old.Address)
	must(err)
	o.m = &Member{Info: Info{Device: r.Member().Info.Device}}
	fresh := newVault(t)
	m, _, err := r.Sign(ctxOf(t), RescueSign{Look: look, Admin: adminKey(t), Old: old.Address, Hub: o.entry(h.sheet.Port), Door: h.sheet.Door,
		Vault: fresh.PublicKey(), VaultItem: "vault"})
	must(err)
	for _, x := range []*Member{h.laptop, h.desktop} {
		if w := look.Row(x.Info.Device); !w.Secrets || w.SecretsEnd {
			t.Errorf("the list says of %s: %+v", x.Info.DeviceName, w)
		}
		if _, in := roster(t, m).Secrets.Reader(x.Info.Device); !in {
			t.Errorf("after the recovery %s isn't let in", x.Info.DeviceName)
		}
	}
	if ring, err := m.SecretsKeys(Unlocked{Vault: fresh}); err != nil || !slices.Contains(ring, was[0]) {
		t.Errorf("the new computer opens %d keys: %v", len(ring), err)
	}
}

// The sheet is used on an older kakel, which leaves the secrets out, or carries
// them on. Where they are carried on, neither computer is asked anything. Where they
// are left out, syncing ended. The laptop turns it on again, and lets the desktop in
// as it was: that could be a thief's doing too, so the desktop asks its user, once.
// The sheet used after that on a computer that doesn't sync keeps both.
func TestAnOlderSheetAndOnAgain(t *testing.T) {
	for _, carries := range []bool{false, true} {
		h := newSecretsHome(t)
		h.on(h.desktop)
		first := h.seals(h.laptop)
		h.oldSheet(carries)
		h.sync()
		if !carries {
			h.must(h.laptop.TurnOnSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow()))
			vk, err := h.desktop.VaultKeyOf(h.u(h.desktop))
			h.must(err)
			h.must(h.laptop.GiveSecrets(ctxOf(t), h.u(h.laptop), h.desktop.Info.Device, vk))
			h.sync()
			if _, err := h.desktop.MendSecrets(ctxOf(t), h.u(h.desktop)); !errors.Is(err, ErrSecretsNew) {
				t.Errorf("the desktop, where syncing had ended, says %v", err)
			}
			h.must(h.desktop.AgreeSecrets(ctxOf(t), h.u(h.desktop), h.desktop.SecretsNow()))
			h.sync()
		}
		both := func(when string) {
			t.Helper()
			for _, m := range []*Member{h.laptop, h.desktop} {
				_, err := m.MendSecrets(ctxOf(t), h.u(m))
				h.must(err)
				h.sync()
			}
			ring, err := h.ringOf(h.desktop)
			if err != nil || ring[0] != h.seals(h.laptop) || !slices.Contains(ring, first) {
				t.Errorf("carried on %v, %s, the desktop opens %d keys: %v", carries, when, len(ring), err)
			}
		}
		both("on again")
		look := shownTo(t, h.third)
		_, err := h.third.UseSheet(ctxOf(t), SheetUse{Look: *look, Code: h.code})
		h.must(err)
		h.sync()
		both("after another sheet")
	}
}

// Where kakel can't tell who started the secrets anew, the sheet ends the access of
// those let in since, and the list says it of each, and of no other.
func TestTheListSaysWhoLosesTheSecrets(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	h.must(h.laptop.TurnOffSecrets(ctxOf(t), h.u(h.laptop)))
	h.sync()
	h.must(h.desktop.TurnOnSecrets(ctxOf(t), h.u(h.desktop), h.desktop.SecretsNow()))
	h.sync()
	look := shownTo(t, h.third)
	for _, w := range look.Rows {
		// The third itself is let in, as nobody else stays so.
		if own := w.ID == h.third.Info.Device; w.Secrets != own || w.SecretsCome != own || w.SecretsEnd != (w.ID == h.desktop.Info.Device) {
			t.Errorf("the row of %s says that it may open them %v, and loses them %v", w.ID, w.Secrets, w.SecretsEnd)
		}
	}
	// The desktop's own list knows that its user did it.
	if w := shownTo(t, h.desktop).Row(h.desktop.Info.Device); !w.Secrets || w.SecretsEnd {
		t.Errorf("on the desktop itself its row is %+v", w)
	}
	_, err := h.third.UseSheet(ctxOf(t), SheetUse{Look: *look, Code: h.code, IfNobody: h.third.ownVault(h.u(h.third))})
	h.must(err)
	h.sync()
	if now := h.desktop.SecretsNow(); now.Here {
		t.Errorf("the list said that it loses them, and it stands %+v", now)
	}
}

// A computer that is let in makes a new key for the others alone, so that nobody
// makes another when it is removed: it knows that one. The rules take none that its
// maker isn't let in with. One way is left: it says that its keys are replaced, and
// puts back a computer that was removed, in place of its new self. That one asks.
func TestWhoMakesAKeyIsLetInWithIt(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.third)
	thief := h.third
	was := roster(t, thief)
	lap, _ := was.Device(h.laptop.Info.Device)
	line, _ := was.Secrets.Reader(lap.ID)
	mine, _ := was.Device(thief.Info.Device)
	old, err := thief.SecretsKeys(h.u(thief))
	h.must(err)
	if took := h.thiefPush(thief, func(r *network.Roster) ed25519.PrivateKey {
		_, err := network.NewSecrets(r, []network.SecretsReader{line}, old, 0)
		h.must(err)
		return h.admin3
	}); took != 0 {
		t.Error("the rules take a key whose maker isn't let in")
	}
	h.thiefPush(thief, func(r *network.Roster) ed25519.PrivateKey {
		r.Drop(lap.ID)
		dropAdmin(r, lap.Admin)
		r.DropSecretsReaders()
		return h.admin3
	})
	syncOK(t, h.desktop)
	cur := roster(t, h.desktop)
	sr := signedBy(t, cur, h.admin3, func(r *network.Roster) {
		r.Drop(mine.ID)
		dropAdmin(r, mine.Admin)
		r.Devices, r.Admins = append(r.Devices, lap), append(r.Admins, lap.Admin)
		_, err := network.NewSecrets(r, []network.SecretsReader{line}, old, 0)
		h.must(err)
	})
	c := thief.clientAs(cur.Relays[0], thief.Keys.Device)
	defer c.Close()
	// The hub lets go of who takes itself off, and may not answer it.
	_, _ = c.PushRosters(ctxOf(t), relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{sr}})
	h.sync()
	if !h.laptop.SecretsNow().Here {
		t.Fatal("the laptop isn't let in again")
	}
	if _, err := h.ringOf(h.laptop); !errors.Is(err, ErrSecretsNew) {
		t.Errorf("the laptop seals with a key that the thief made: %v", err)
	}
}

// The laptop, the only one let in, turned syncing off, and turns it on again. The
// desktop, which asked to be let in before that, goes on with it by itself. Where the laptop was removed and put back in
// between, or another computer turns it on, the desktop's user is asked first.
func TestOnAgainCountsByOneThatWasThereAllTheTime(t *testing.T) {
	for _, between := range []string{"nothing", "the laptop is removed and put back", "the third turns it on"} {
		h := newSecretsHome(t)
		h.on()
		_, err := h.desktop.AskSecrets(ctxOf(t), h.u(h.desktop), h.desktop.SecretsNow())
		h.must(err)
		vk, err := h.desktop.VaultKeyOf(h.u(h.desktop))
		h.must(err)
		h.sync()
		h.must(h.laptop.TurnOffSecrets(ctxOf(t), h.u(h.laptop)))
		h.sync()
		on := h.laptop
		switch between {
		case "the laptop is removed and put back":
			lap, _ := roster(t, h.third).Device(h.laptop.Info.Device)
			h.thiefPush(h.third, func(r *network.Roster) ed25519.PrivateKey {
				r.Drop(lap.ID)
				dropAdmin(r, lap.Admin)
				return h.admin3
			}, func(r *network.Roster) ed25519.PrivateKey {
				r.Devices, r.Admins = append(r.Devices, lap), append(r.Admins, lap.Admin)
				return h.admin3
			})
			h.sync()
		case "the third turns it on":
			on = h.third
		}
		h.must(on.TurnOnSecrets(ctxOf(t), h.u(on), on.SecretsNow()))
		h.sync()
		h.must(on.GiveSecrets(ctxOf(t), h.u(on), h.desktop.Info.Device, vk))
		h.sync()
		_, err = h.ringOf(h.desktop)
		if honest := between == "nothing"; honest != (err == nil) || !honest && !errors.Is(err, ErrSecretsNew) {
			t.Errorf("%s between: the desktop says %v", between, err)
		}
	}
}
