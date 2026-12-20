package netmember

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/marrasen/kakel/network"
)

// What a fourth check of PR #503 found, at ccc8986c.

// The laptop let the desktop in, and the desktop is stolen. The thief adds two
// laptops of their own with its admin key, and then has the desktop leave with a new
// key that a computer from before comes back with. So what there is doesn't count on
// the laptop, rightly. Then its user removes the desktop, and one of the thief's two,
// on the third, with the admin key. The laptop holds that removal. The thief, with
// nothing in the network but the other laptop, which nobody ever let in to the
// secrets, has the laptop off and on again beside the desktop. The laptop must ask
// its user before it makes a key for the computer that they removed.
//
// With jump false the thief leaves out the key that doesn't count: then the laptop
// asks. That shows that the removal is meant to take the desktop's access.
func TestCheck4ARemovedComputerIsNotMendedFor(t *testing.T) {
	for _, jump := range []bool{false, true} {
		t.Run(map[bool]string{false: "all counts", true: "after a key that doesn't count"}[jump], func(t *testing.T) {
			h := newSecretsHome(t)
			h.on(h.desktop)
			first := h.seals(h.laptop)
			thief := h.desktop
			x, adminX := joinAdmin(t, thief, h.admin2, "x")
			z, adminZ := joinAdmin(t, thief, h.admin2, "z")
			x.SetHubAt(h.oldAddr(), h.old.at)
			h.sync()
			syncOK(t, x)
			vaultZ := newVault(t)
			vkZ, err := z.VaultKeyOf(Unlocked{Admin: adminZ, Vault: vaultZ})
			h.must(err)
			_, rs, err := thief.chain()
			h.must(err)
			old := network.SecretsKeysOf(rs, h.has[thief]...)
			was := roster(t, thief)
			desk, _ := was.Device(thief.Info.Device)
			lineD, _ := was.Secrets.Reader(desk.ID)
			lap, _ := was.Device(h.laptop.Info.Device)
			lineL, _ := was.Secrets.Reader(lap.ID)
			devZ, _ := was.Device(z.Info.Device)
			put := func(r *network.Roster, d network.Device) {
				r.Devices, r.Admins = append(r.Devices, d), append(r.Admins, d.Admin)
			}
			off := func(r *network.Roster, d network.Device) {
				r.Drop(d.ID)
				dropAdmin(r, d.Admin)
			}
			var key network.SecretsKey
			if jump {
				if took := h.thiefPush(x, func(r *network.Roster) ed25519.PrivateKey {
					off(r, devZ)
					return h.admin2
				}, func(r *network.Roster) ed25519.PrivateKey {
					// The desktop goes, with a key that it makes, for the laptop and for
					// one that comes back.
					off(r, desk)
					put(r, devZ)
					key, err = network.NewSecrets(r, append(r.SecretsReaders(), network.SecretsReader{Device: devZ.ID, Vault: vkZ}), old, 0)
					h.must(err)
					return h.admin2
				}, func(r *network.Roster) ed25519.PrivateKey {
					put(r, desk)
					h.must(network.LetInSecrets(r, key, desk.ID, lineD.Vault))
					return adminZ
				}); took != 3 {
					t.Fatalf("the rules take %d", took)
				}
				h.sync()
				if !h.laptop.SecretsNow().Unagreed {
					t.Fatal("that key counts on the laptop")
				}
			}
			// The user removes both on the third, which isn't let in to the secrets.
			syncOK(t, h.third)
			_, err = h.third.Remove(ctxOf(t), RemoveRequest{Device: desk.ID, Also: []string{devZ.ID}, Admin: h.admin3})
			h.must(err)
			syncOK(t, h.laptop)
			if now := h.laptop.SecretsNow(); len(now.Readers) != 1 || !now.Here {
				t.Fatalf("after the removal it stands %+v", now)
			}
			syncOK(t, x)
			// All that the thief has in the network now is x.
			if took := h.thiefPush(x, func(r *network.Roster) ed25519.PrivateKey {
				off(r, lap)
				r.DropSecretsReaders()
				return adminX
			}, func(r *network.Roster) ed25519.PrivateKey {
				put(r, desk)
				return adminX
			}, func(r *network.Roster) ed25519.PrivateKey {
				key, err = network.NewSecrets(r, []network.SecretsReader{{Device: desk.ID, Vault: lineD.Vault}}, old, 0)
				h.must(err)
				return h.admin2
			}, func(r *network.Roster) ed25519.PrivateKey {
				put(r, lap)
				h.must(network.LetInSecrets(r, key, lap.ID, lineL.Vault))
				return h.admin2
			}); took != 4 {
				t.Fatalf("the rules take %d", took)
			}
			syncOK(t, h.laptop)
			did, err := h.laptop.MendSecrets(ctxOf(t), h.u(h.laptop))
			t.Logf("at the next unlock: %v, %v", did, err)
			ring, err := h.laptop.SecretsKeys(h.u(h.laptop))
			if err != nil {
				return
			}
			_, rs, err = h.laptop.chain()
			h.must(err)
			if ring[0] != first && slices.Contains(network.SecretsKeysOf(rs, h.has[thief]...), ring[0]) {
				t.Error("the user removed the desktop, the laptop knows it, and it made a new key for it and seals with that, with nobody asked")
			}
		})
	}
}

// Nothing but the note of a yes can't be read. The recovery sheet has to win all the
// same: promise B.
func TestCheck4TheSheetWorksWithAYesThatCantBeRead(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	h.sync()
	p := filepath.Join(h.laptop.Dir, secretsYesFile)
	h.must(os.Remove(p))
	h.must(os.Mkdir(p, 0o700))
	if _, err := h.laptop.Look(ctxOf(t), ""); err != nil {
		t.Errorf("the list of the recovery sheet can't be made: %v", err)
	}
}

// Three computers, no thief: the second and the third are let in, the third is
// removed, the first replaces nothing but uses the sheet, and the second, away for all
// of it, comes back. Nobody is asked, and nothing is lost.
func TestCheck4AnOrdinaryLife(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop, h.third)
	first := h.seals(h.laptop)
	for range 12 {
		// Weeks of other changes while the desktop is away.
		h.must(paced(func() error {
			_, err := h.laptop.changeRoster(ctxOf(t), h.admin, nil, func(next *network.Roster) (bool, error) {
				next.PhoneNames = !next.PhoneNames
				return true, nil
			})
			return err
		}))
	}
	_, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.third.Info.Device, Admin: h.admin, Vault: h.has[h.laptop][0]})
	h.must(err)
	look := shownTo(t, h.laptop)
	u := h.u(h.laptop)
	out, err := h.laptop.UseSheet(ctxOf(t), SheetUse{Look: *look, Code: h.code, Admin: h.laptop.ownAdmin(u.Admin), Vaults: u.vaults(), IfNobody: h.laptop.ownVault(u)})
	h.must(err)
	h.must(h.laptop.TurnOffSecrets(ctxOf(t), u))
	syncOK(t, h.desktop)
	if _, err := h.desktop.MendSecrets(ctxOf(t), h.u(h.desktop)); err != nil {
		t.Fatalf("the desktop, back after weeks: %v", err)
	}
	ring, err := h.desktop.SecretsKeys(h.u(h.desktop))
	if err != nil || !slices.Contains(ring, first) {
		t.Errorf("the desktop opens %d keys: %v", len(ring), err)
	}
	h.sync()
	h.letIn(h.desktop, h.laptop)
	if h.seals(h.laptop) != h.seals(h.desktop) {
		t.Error("the two seal with two keys")
	}
	if ring := network.SecretsKeysOf([]*network.Roster{roster(t, h.laptop)}, out.Code.BoxKey()); !slices.Contains(ring, first) {
		t.Error("the new sheet lacks the first key")
	}
}

// The laptop and the desktop both have a store that was put back from before their
// vault keys. The user uses the recovery sheet on the laptop, with its secrets open.
// The list says that the laptop may open the synced secrets, and so it has to.
func TestCheck4TheSheetLetsInWithTheVaultKeyThereIs(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	for _, m := range []*Member{h.laptop, h.desktop} {
		h.has[m] = h.has[m][:0]
		h.has[m] = append(h.has[m], newVault(t))
	}
	look := shownTo(t, h.laptop)
	u := h.u(h.laptop)
	_, err := h.laptop.UseSheet(ctxOf(t), SheetUse{Look: *look, Code: h.code, Admin: h.laptop.ownAdmin(u.Admin), Vaults: u.vaults(), IfNobody: h.laptop.ownVault(u)})
	h.must(err)
	if _, err := h.laptop.SecretsKeys(u); err != nil {
		t.Errorf("the list says that it may open them: %v, and after the sheet: %v", look.Row(h.laptop.Info.Device).Secrets, err)
	}
	t.Logf("turned on again: %v", h.laptop.TurnOnSecrets(ctxOf(t), u, h.laptop.SecretsNow()))
	_, err = h.laptop.AskSecrets(ctxOf(t), u, h.laptop.SecretsNow())
	t.Logf("asks: %v", err)
	h.sync()
	for _, a := range h.desktop.SecretsAsks() {
		t.Logf("the desktop says yes: %v", h.desktop.GiveSecrets(ctxOf(t), h.u(h.desktop), a.Device, a.Vault))
	}
	// The way out there is.
	h.must(h.desktop.TurnOffSecrets(ctxOf(t), h.u(h.desktop)))
	h.sync()
	t.Logf("with the desktop's syncing off, turned on again: %v", h.laptop.TurnOnSecrets(ctxOf(t), u, h.laptop.SecretsNow()))
	_, err = h.laptop.SecretsKeys(u)
	t.Logf("then: %v", err)
}
