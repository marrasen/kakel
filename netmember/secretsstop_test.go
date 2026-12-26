package netmember

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"fmt"
	"log"
	"testing"

	"github.com/marrasen/kakel/network"
)

// The laptop stops before each of its writes and sends, in everything that
// changes who opens the secrets. Never is there a version, with anybody, that
// names a code or a key that opens nothing. Started again, the same click goes
// on from there, and at the end everybody let in seals with one key, and the
// code opens all that was ever sealed.
//
// It takes minutes, so three tests share the clicks, for processes of their own.
func TestStoppedAtEveryStep(t *testing.T)      { stoppedAtEveryStep(t, 0) }
func TestStoppedAtEveryStepToo(t *testing.T)   { stoppedAtEveryStep(t, 1) }
func TestStoppedAtEveryStepThree(t *testing.T) { stoppedAtEveryStep(t, 2) }

// stoppedAtEveryStep plays every third click, from the one at from.
func stoppedAtEveryStep(t *testing.T, from int) {
	vaultOf := func(h *secretsHome, m *Member) network.VaultKey {
		vk, err := m.VaultKeyOf(h.u(m))
		if err != nil {
			h.t.Fatal(err)
		}
		return vk
	}
	for i, op := range []struct {
		name string
		// before sets the network up, do is the click, and again the same one
		// after a start, when done says that it is called for.
		before func(h *secretsHome)
		do     func(h *secretsHome) error
		done   func(h *secretsHome) bool
		// reads are how many open the secrets in the end.
		reads int
	}{
		{"turn on", func(*secretsHome) {},
			func(h *secretsHome) error {
				return h.laptop.TurnOnSecrets(ctxOf(h.t), h.u(h.laptop), h.laptop.SecretsNow())
			},
			func(h *secretsHome) bool { return h.laptop.SecretsNow().Here }, 1},
		{"let in", func(h *secretsHome) {
			h.on()
			_, err := h.desktop.AskSecrets(ctxOf(h.t), h.u(h.desktop), h.desktop.SecretsNow())
			h.must(err)
			h.sync()
		},
			func(h *secretsHome) error {
				return h.laptop.GiveSecrets(ctxOf(h.t), h.u(h.laptop), h.desktop.Info.Device, vaultOf(h, h.desktop))
			},
			func(h *secretsHome) bool { return len(h.laptop.SecretsNow().Readers) == 2 }, 2},
		{"turn off", func(h *secretsHome) { h.on(h.desktop) },
			func(h *secretsHome) error { return h.laptop.TurnOffSecrets(ctxOf(h.t), h.u(h.laptop)) },
			func(h *secretsHome) bool { return !h.laptop.SecretsNow().Here }, 1},
		{"make the key that is due", func(h *secretsHome) {
			h.on(h.desktop, h.third)
			if err := h.third.TurnOffSecrets(ctxOf(h.t), h.u(h.third)); err != nil {
				h.t.Fatal(err)
			}
			h.sync()
		},
			func(h *secretsHome) error { _, err := h.laptop.MendSecrets(ctxOf(h.t), h.u(h.laptop)); return err },
			func(h *secretsHome) bool { return !h.laptop.SecretsNow().Due }, 2},
		{"remove one, as one let in", func(h *secretsHome) { h.on(h.desktop, h.third) },
			func(h *secretsHome) error {
				u := h.u(h.laptop)
				_, err := h.laptop.Remove(ctxOf(h.t), RemoveRequest{Device: h.third.Info.Device, Admin: u.Admin, Vault: u.Vault})
				return err
			},
			func(h *secretsHome) bool { return len(h.laptop.SecretsNow().Readers) == 2 }, 2},
		{"remove one with the sheet", func(h *secretsHome) { h.on(h.desktop, h.third) },
			func(h *secretsHome) error {
				out, err := h.laptop.Remove(ctxOf(h.t), RemoveRequest{Device: h.third.Info.Device, Code: &h.code, Look: shownTo(h.t, h.laptop)})
				if err == nil {
					h.codes = append(h.codes, out.Code)
				}
				return err
			},
			func(h *secretsHome) bool { return len(h.laptop.SecretsNow().Readers) == 2 }, 2},
		{"the sheet from a laptop not let in", func(h *secretsHome) {
			h.on(h.desktop)
			if err := h.laptop.TurnOffSecrets(ctxOf(h.t), h.u(h.laptop)); err != nil {
				h.t.Fatal(err)
			}
			h.sync()
			if _, err := h.desktop.MendSecrets(ctxOf(h.t), h.u(h.desktop)); err != nil {
				h.t.Fatal(err)
			}
			h.sync()
			h.use()
		},
			func(h *secretsHome) error {
				out, err := h.laptop.Remove(ctxOf(h.t), RemoveRequest{Device: h.third.Info.Device, Code: &h.code, Look: shownTo(h.t, h.laptop)})
				if err == nil {
					h.codes = append(h.codes, out.Code)
				}
				return err
			},
			func(h *secretsHome) bool { _, in := roster(h.t, h.laptop).Device(h.third.Info.Device); return !in }, 1},
		{"new keys", func(h *secretsHome) { h.on(h.desktop) },
			func(h *secretsHome) error {
				u := h.u(h.laptop)
				admin, vault := adminKey(h.t), newVault(h.t)
				// In the store first, as the app puts them.
				h.admins = append(h.admins, admin)
				h.has[h.laptop] = append([]*ecdh.PrivateKey{vault}, h.has[h.laptop]...)
				_, err := h.laptop.ReplaceKeysWith(ctxOf(h.t), KeyReplacement{Unlocked: u, Admin: admin, AdminItem: "admin 2", Vault: vault,
					VaultItem: fmt.Sprintf("vault %d", len(h.has[h.laptop]))})
				return err
			},
			func(h *secretsHome) bool { return h.laptop.Info.Device != h.was }, 2},
	} {
		if i%3 != from {
			continue
		}
		t.Run(op.name, func(t *testing.T) {
			n := 0
			for ; ; n++ {
				h := newSecretsHome(t)
				op.before(h)
				h.noLockout("before")
				h.was = h.laptop.Info.Device
				stop, err := stopAfter(h.laptop.Dir, n, []ed25519.PrivateKey{h.desktop.Keys.Device, h.third.Keys.Device},
					func() error { return op.do(h) })
				when := fmt.Sprintf("stopped after %d steps", n)
				if !stop && err != nil {
					t.Fatalf("with nothing in its way: %v", err)
				}
				h.use()
				h.noLockout(when)
				if stop {
					h.reopen()
					h.noLockout(when + ", started again")
					h.sync()
					h.laptop.FinishKeys(ctxOf(t))
					h.sync()
					h.keysNow()
					if !op.done(h) {
						if err := op.do(h); err != nil {
							t.Fatalf("%s, the same click fails: %v", when, err)
						}
						h.keysNow()
					}
				}
				h.sync()
				for _, m := range []*Member{h.laptop, h.desktop} {
					if _, err := m.MendSecrets(ctxOf(t), h.u(m)); err != nil {
						t.Fatalf("%s: %v", when, err)
					}
				}
				h.sync()
				h.use()
				h.noLockout(when + ", at the end")
				h.allRead(when, op.reads)
				if t.Failed() || !stop {
					break
				}
			}
			log.Printf("%s: %d steps", op.name, n)
			if n < 3 {
				t.Errorf("only %d steps were seen", n)
			}
		})
	}
}

// keysNow finds which admin and vault key of the laptop's the roster names, as
// the app does by the items in Info.
func (h *secretsHome) keysNow() {
	h.t.Helper()
	d, _ := roster(h.t, h.laptop).Device(h.laptop.Info.Device)
	for _, k := range h.admins {
		if k.Public().(ed25519.PublicKey).Equal(d.Admin) {
			h.admin = k
		}
	}
	if rd, in := roster(h.t, h.laptop).Secrets.Reader(h.laptop.Info.Device); in {
		ks := h.has[h.laptop]
		for i, k := range ks {
			if string(k.PublicKey().Bytes()) == string(rd.Vault.Key) {
				ks[0], ks[i] = ks[i], ks[0]
			}
		}
	}
}

// allRead checks that want computers seal with one key now.
func (h *secretsHome) allRead(when string, want int) {
	h.t.Helper()
	var first network.NumberedKey
	n, now := 0, roster(h.t, h.laptop)
	for _, m := range h.all() {
		if _, in := now.Device(m.Info.Device); !in || !m.SecretsNow().Here {
			continue
		}
		ring, err := m.SecretsKeys(h.u(m))
		if err != nil {
			h.t.Errorf("%s: %s can't seal: %v", when, m.Info.DeviceName, err)
			continue
		}
		if n++; n == 1 {
			first = ring[0]
		} else if ring[0] != first {
			h.t.Errorf("%s: %s seals with another key", when, m.Info.DeviceName)
		}
	}
	if n != want {
		h.t.Errorf("%s: %d computers open the secrets, want %d", when, n, want)
	}
}

// A new computer recovers the network, and stops before each of its writes and
// sends. Started again, either the recovery stands, and the new code and its
// vault key open all there was, or nothing was signed, and the old code does.
func TestARecoveryStoppedAtEveryStep(t *testing.T) {
	stood, n := 0, 0
	for ; ; n++ {
		h := newLostHome(t)
		vault, fresh := newVault(t), newVault(t)
		u := Unlocked{Admin: h.admin, Vault: vault}
		if err := h.laptop.TurnOnSecrets(ctxOf(t), u, h.laptop.SecretsNow()); err != nil {
			t.Fatal(err)
		}
		was, err := h.laptop.SecretsKeys(u)
		if err != nil {
			t.Fatal(err)
		}
		syncOK(t, h.box)
		r := rescue(t, h.sheet.Code)
		o := h.rescueHub(r)
		asksNew(t, h.box)
		old, _ := r.Old(h.sheet.SheetFacts)
		look, err := r.Look(ctxOf(t), old.Address)
		if err != nil {
			t.Fatal(err)
		}
		look.Drop(h.laptop.Info.Device, h.desktop.Info.Device)
		o.m = &Member{Info: Info{Device: r.Member().Info.Device}}
		req := RescueSign{Look: look, Admin: adminKey(t), Old: old.Address, Hub: o.entry(h.sheet.Port), Door: h.sheet.Door,
			Vault: fresh.PublicKey(), VaultItem: "vault"}
		var m *Member
		var out Removal
		stop, err := stopAfter(r.root, n, []ed25519.PrivateKey{h.box.Keys.Device}, func() (err error) {
			m, out, err = r.Sign(ctxOf(t), req)
			return err
		})
		if !stop && err != nil {
			t.Fatalf("with nothing in its way: %v", err)
		}
		if stop {
			if m, _, err = ResumeRescue(ctxOf(t), r.root); err != nil {
				t.Fatalf("stopped after %d steps, it doesn't go on: %v", n, err)
			}
		}
		if m == nil {
			// The box, which is left, holds nothing that the old code doesn't open.
			if ring := network.SecretsKeysOf([]*network.Roster{roster(t, h.box)}, h.sheet.Code.BoxKey()); len(ring) != 1 || ring[0] != was[0] {
				t.Errorf("stopped after %d steps, nothing was signed, and the old code opens %d keys", n, len(ring))
			}
			continue
		}
		stood++
		ring, err := m.SecretsKeys(Unlocked{Vault: fresh})
		if err != nil || len(ring) != 2 || ring[1] != was[0] || m.Info.VaultItem != "vault" {
			t.Errorf("stopped after %d steps, the new computer opens %d keys: %v", n, len(ring), err)
		}
		if got := network.SecretsKeysOf([]*network.Roster{roster(t, m)}, codeOf(t, m, out).BoxKey()); len(got) != 2 {
			t.Errorf("stopped after %d steps, the new code opens %d keys", n, len(got))
		}
		if !stop || t.Failed() {
			break
		}
	}
	log.Printf("a recovery: %d steps, and it stood after %d of them", n, stood)
	if n < 5 || stood < 2 || stood > n {
		t.Errorf("of %d steps it stood after %d", n, stood)
	}
}

// The laptop's user turns syncing off there, and the laptop stops, or loses its
// line, at any moment of it. Where the network took it, the yes from before is
// taken back too, at the latest as the laptop is unlocked again. Else another that
// is let in, stolen say, puts the laptop's line back, and it seals again with
// nobody asked.
func TestTurnedOffAndStoppedItIsOff(t *testing.T) {
	for n := 0; ; n++ {
		h := newSecretsHome(t)
		h.on(h.third)
		line, _ := roster(t, h.laptop).Secrets.Reader(h.laptop.Info.Device)
		dead, err := stopAfter(h.laptop.Dir, n, []ed25519.PrivateKey{h.desktop.Keys.Device, h.third.Keys.Device}, func() error {
			return h.laptop.TurnOffSecrets(ctxOf(t), h.u(h.laptop))
		})
		h.reopen()
		h.sync()
		if h.laptop.SecretsNow().Here {
			// The network didn't take it: the user sees that it is on still.
			continue
		}
		_, merr := h.laptop.MendSecrets(ctxOf(t), h.u(h.laptop))
		h.must(merr)
		syncOK(t, h.third)
		h.must(h.third.GiveSecrets(ctxOf(t), h.u(h.third), line.Device, line.Vault))
		h.sync()
		if _, err2 := h.laptop.SecretsKeys(h.u(h.laptop)); err2 == nil {
			t.Errorf("stopped after %d steps (%v), syncing is off here, and as the third puts the laptop back it seals again, with nobody asked", n, err)
		}
		if !dead {
			return
		}
	}
}
