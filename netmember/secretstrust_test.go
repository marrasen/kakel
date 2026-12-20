package netmember

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// What counts as the yes of this computer's user (secretstrust.go).

// The laptop's user is asked whether they know all that may open the secrets: the
// laptop and the desktop. While the question is on the screen a thief with an admin
// key alone starts the secrets anew, with themselves let in. The user says yes to
// the two computers named. That must not let the thief in.
func TestAYesIsForThoseThatWereNamed(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	first := h.seals(h.laptop)
	h.must(forget(h.laptop))
	named := h.laptop.SecretsNow()
	if !named.Unagreed || len(named.Readers) != 2 || slices.Contains(named.Readers, h.third.Info.Device) {
		t.Fatalf("the question names %+v", named)
	}
	h.cutOff([]*Member{h.laptop, h.desktop}, true)
	err := h.laptop.AgreeSecrets(ctxOf(t), h.u(h.laptop), named)
	t.Logf("the yes: %v", err)
	h.sync()
	ring, err := h.laptop.SecretsKeys(h.u(h.laptop))
	if err != nil {
		return
	}
	_, rs, err := h.third.chain()
	h.must(err)
	thiefs := network.SecretsKeysOf(rs, h.has[h.third]...)
	if slices.Contains(thiefs, ring[0]) {
		t.Errorf("the question named %d computers, and the laptop seals for %d: the thief, whom it didn't name, opens its key", len(named.Readers), len(h.laptop.SecretsNow().Readers))
	}
	if slices.Contains(thiefs, first) {
		t.Error("the thief opens all that was sealed before, too")
	}
}

// The same for the page that asks to be let in. It names the laptop, and nobody
// else. By the time the desktop's user clicks, a thief has started anew.
func TestAskingIsForThoseThatWereNamed(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	named := h.desktop.SecretsNow()
	if len(named.Readers) != 1 || named.Readers[0] != h.laptop.Info.Device {
		t.Fatalf("the page names %+v", named)
	}
	key := h.cutOff([]*Member{h.laptop}, false)
	_, err := h.desktop.AskSecrets(ctxOf(t), h.u(h.desktop), named)
	t.Logf("the desktop asks: %v", err)
	syncOK(t, h.third)
	vk, err := h.desktop.VaultKeyOf(h.u(h.desktop))
	h.must(err)
	h.thiefPush(h.third, func(r *network.Roster) ed25519.PrivateKey {
		h.must(network.LetInSecrets(r, key, h.desktop.Info.Device, vk))
		return h.admin3
	})
	h.sync()
	if ring, err := h.desktop.SecretsKeys(h.u(h.desktop)); err == nil && ring[0].Key == key {
		t.Errorf("the page named the laptop alone, and the desktop seals with the key of a thief it never named")
	}
}

// Three computers are in the network, and the laptop and the third sync. The
// desktop is removed with the recovery sheet on a server, which says: "Syncing ends
// in the whole network". Later the third is stolen, with its admin key. The thief
// turns syncing on, and lets the laptop in with the line it had. Nobody said yes to
// that on the laptop, whose user was told that syncing is off: it must ask.
func TestSyncingThatAServerEndedStaysOff(t *testing.T) {
	h := newSecretsHome(t)
	box := join(t, h.laptop, h.admin, network.RoleServer, "box")
	box.SetHubAt(h.oldAddr(), h.old.at)
	h.sync()
	h.on(h.third)
	syncOK(t, box)
	_, err := box.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: shownTo(t, box), EndSecrets: true})
	h.must(err)
	for range 2 {
		syncOK(t, h.laptop)
		syncOK(t, h.third)
	}
	if now := h.laptop.SecretsNow(); now.On || now.Here {
		t.Fatalf("after the sheet it stands %+v", now)
	}
	if did, err := h.laptop.MendSecrets(ctxOf(t), h.u(h.laptop)); did || err != nil {
		t.Fatalf("at the next unlock: %v, %v", did, err)
	}
	// The thief has the admin key alone: the lines are in the versions from before.
	_, rs, err := h.third.chain()
	h.must(err)
	var mine, lap network.SecretsReader
	for _, r := range rs {
		if rd, in := r.Secrets.Reader(h.third.Info.Device); in {
			mine = rd
		}
		if rd, in := r.Secrets.Reader(h.laptop.Info.Device); in {
			lap = rd
		}
	}
	var key network.SecretsKey
	if took := h.thiefPush(h.third, func(r *network.Roster) ed25519.PrivateKey {
		key, err = network.NewSecrets(r, []network.SecretsReader{{Device: mine.Device, Vault: mine.Vault}}, nil, 0)
		h.must(err)
		return h.admin3
	}, func(r *network.Roster) ed25519.PrivateKey {
		h.must(network.LetInSecrets(r, key, lap.Device, lap.Vault))
		return h.admin3
	}); took != 2 {
		t.Fatalf("the rules take %d", took)
	}
	syncOK(t, h.laptop)
	if ring, err := h.laptop.SecretsKeys(h.u(h.laptop)); err == nil && ring[0].Key == key {
		t.Error("syncing was ended, and the laptop seals with a key that the thief made, and asks nobody")
	}
}

// A thief puts the laptop out of the network and back, not let in, and then the user
// ends syncing with the sheet on a server. The thief turns it on again, lets the laptop
// in and leaves. The laptop is the only one let in, and still it has to ask: syncing
// was ended for it too.
func TestSyncingThatAServerEndedStaysOffForOneThatWasOut(t *testing.T) {
	h := newSecretsHome(t)
	box := join(t, h.laptop, h.admin, network.RoleServer, "box")
	box.SetHubAt(h.oldAddr(), h.old.at)
	h.sync()
	h.on()
	lap, _ := roster(t, h.laptop).Secrets.Reader(h.laptop.Info.Device)
	line, _ := roster(t, h.laptop).Device(h.laptop.Info.Device)
	h.sync()
	h.thiefPush(h.third, func(r *network.Roster) ed25519.PrivateKey {
		r.Drop(line.ID)
		dropAdmin(r, line.Admin)
		r.DropSecretsReaders()
		return h.admin3
	}, func(r *network.Roster) ed25519.PrivateKey {
		r.Devices, r.Admins = append(r.Devices, line), append(r.Admins, line.Admin)
		return h.admin3
	})
	h.sync()
	syncOK(t, box)
	_, err := box.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: shownTo(t, box), EndSecrets: true})
	h.must(err)
	h.sync()
	vk, err := h.third.VaultKeyOf(h.u(h.third))
	h.must(err)
	var key network.SecretsKey
	h.thiefPush(h.third, func(r *network.Roster) ed25519.PrivateKey {
		key, err = network.NewSecrets(r, []network.SecretsReader{{Device: h.third.Info.Device, Vault: vk}}, nil, 0)
		h.must(err)
		return h.admin3
	}, func(r *network.Roster) ed25519.PrivateKey {
		h.must(network.LetInSecrets(r, key, lap.Device, lap.Vault))
		return h.admin3
	}, func(r *network.Roster) ed25519.PrivateKey {
		r.DropSecretsReaders(h.third.Info.Device)
		return h.admin3
	})
	h.sync()
	if did, err := h.laptop.MendSecrets(ctxOf(t), h.u(h.laptop)); did || !errors.Is(err, ErrSecretsNew) {
		t.Errorf("at the next unlock it makes a key: %v, %v", did, err)
	}
	if _, err := h.laptop.SecretsKeys(h.u(h.laptop)); !errors.Is(err, ErrSecretsNew) {
		t.Errorf("syncing was ended, and the laptop seals again: %v", err)
	}
}

// Two kakels share one folder. The one turns syncing off. The other, which read
// the folder before, then writes something of its own. The yes stays taken back.
func TestAnotherKakelOnTheFolderBringsNoYesBack(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.third)
	line, _ := roster(t, h.laptop).Secrets.Reader(h.laptop.Info.Device)
	other, err := Open(h.laptop.Dir)
	h.must(err)
	h.must(h.laptop.TurnOffSecrets(ctxOf(t), h.u(h.laptop)))
	h.must(other.Save())
	h.reopen()
	h.sync()
	h.must(h.third.GiveSecrets(ctxOf(t), h.u(h.third), line.Device, line.Vault))
	h.sync()
	if _, err := h.laptop.SecretsKeys(h.u(h.laptop)); err == nil {
		t.Error("the yes that was taken back is there again")
	}
}

// A key that the laptop made and its user agreed to never stood, or stands no more,
// while a thief saw the version with it: it says the key's check value, and has the
// key wrapped for the laptop. The thief, who has an admin key alone, starts the
// secrets with that check value, with themselves let in, and puts the laptop's own
// line beside. Nobody agreed to that: the key is the laptop's, and who may open what
// comes next isn't. The laptop must not make the next key for the thief.
func TestAnAgreedKeyThatNeverStoodLetsNobodyIn(t *testing.T) {
	for _, how := range []string{"the sheet was used on another side", "the thief has the hub, and says no to it"} {
		t.Run(how, func(t *testing.T) {
			h := newSecretsHome(t)
			lap, thief := h.laptop, h.third
			was := roster(t, lap)
			var lost *network.Roster
			if how == "the sheet was used on another side" {
				h.must(lap.TurnOnSecrets(ctxOf(t), h.u(lap), lap.SecretsNow()))
				lost = roster(t, lap)
				// The desktop hasn't heard of it, and its user uses the sheet.
				fresh, err := network.NewRecoveryCode()
				h.must(err)
				sr := signedBy(t, was, h.code.AdminKey(), func(r *network.Roster) {
					r.RecoveryKey, r.RecoveryBoxKey = pubOfKey(fresh.AdminKey()), fresh.BoxKey().PublicKey().Bytes()
				})
				sig, err := fresh.Vouch(opened(t, sr))
				h.must(err)
				c := h.desktop.clientAs(was.Relays[0], h.desktop.Keys.Device)
				_, err = c.PushRosters(ctxOf(t), relay.RosterPush{Base: was.Version, Rosters: []network.SignedRoster{sr},
					Vouch: &network.RecoveryVouch{Version: was.Version + 1, Sig: sig}})
				c.Close()
				h.must(err)
				h.sync()
				if r := roster(t, lap); r.Secrets != nil {
					t.Fatal("the sheet's side doesn't win")
				}
			} else {
				// The first try of TurnOnSecrets, as far as the hub's no: the version is
				// signed, the key agreed to, and the hub has seen it.
				next := was.Next()
				vk, err := lap.VaultKeyOf(h.u(lap))
				h.must(err)
				_, err = network.NewSecrets(&next, []network.SecretsReader{{Device: lap.Info.Device, Vault: vk}}, nil, 0)
				h.must(err)
				_, lost, err = network.Sign(next, h.admin)
				h.must(err)
				h.must(lap.agree(lost))
			}
			line, _ := lost.Secrets.Reader(lap.Info.Device)
			vk, err := thief.VaultKeyOf(h.u(thief))
			h.must(err)
			if took := h.thiefPush(thief, func(r *network.Roster) ed25519.PrivateKey {
				r.Secrets = &network.Secrets{Epoch: lost.Secrets.Epoch, KeyCheck: lost.Secrets.KeyCheck,
					Readers:  []network.SecretsReader{{Device: thief.Info.Device, Vault: vk, Box: []byte("junk")}},
					Recovery: []byte("junk"), RecoveryFor: r.RecoveryBoxKey}
				return h.admin3
			}, func(r *network.Roster) ed25519.PrivateKey {
				// Due, so that the laptop makes the next key.
				r.Secrets.Readers, r.Secrets.Due = append(r.Secrets.Readers, line), true
				return h.admin3
			}); took != 2 {
				t.Fatalf("the rules take %d", took)
			}
			h.sync()
			if how != "the sheet was used on another side" {
				t.Logf("the laptop turns syncing on, at the next try: %v", lap.TurnOnSecrets(ctxOf(t), h.u(lap), lap.SecretsNow()))
			}
			did, err := lap.MendSecrets(ctxOf(t), h.u(lap))
			t.Logf("at the next unlock: %v, %v", did, err)
			ring, err := lap.SecretsKeys(h.u(lap))
			if err != nil {
				return
			}
			_, rs, err := lap.chain()
			h.must(err)
			if slices.Contains(network.SecretsKeysOf(rs, h.has[thief]...), ring[0]) {
				t.Error("the laptop seals with a key that the thief opens, and nobody was asked")
			}
		})
	}
}

// The page says that the laptop syncs, or that nobody does. By the click that isn't
// so any more. Turning it on lets this computer in alone, or does nothing.
func TestTurningOnIsForThisComputerAlone(t *testing.T) {
	h := newSecretsHome(t)
	nobody := h.desktop.SecretsNow()
	h.on()
	laptops := h.desktop.SecretsNow()
	if err := h.desktop.TurnOnSecrets(ctxOf(t), h.u(h.desktop), nobody); !errors.Is(err, ErrSecretsOn) {
		t.Errorf("another turned it on first, and it says %v", err)
	}
	h.must(h.laptop.TurnOffSecrets(ctxOf(t), h.u(h.laptop)))
	h.sync()
	for what, shown := range map[string]SecretsStand{"the laptop, which is gone": laptops, "nothing at all": {}} {
		if err := h.desktop.TurnOnSecrets(ctxOf(t), h.u(h.desktop), shown); !errors.Is(err, ErrSecretsLook) {
			t.Errorf("shown %s it says %v", what, err)
		}
	}
	h.must(h.desktop.TurnOnSecrets(ctxOf(t), h.u(h.desktop), h.desktop.SecretsNow()))
	if now := h.desktop.SecretsNow(); len(now.Readers) != 1 || !now.Here || now.Unagreed {
		t.Errorf("turned on it stands %+v", now)
	}
}

// The laptop's user compared the words of the desktop's vault key. By the click a
// thief has put an admin key of their own in the desktop's line: with the key to the
// secrets there they could sign as one that is let in.
func TestAYesToOneIsForItsVaultKey(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	_, err := h.desktop.AskSecrets(ctxOf(t), h.u(h.desktop), h.desktop.SecretsNow())
	h.must(err)
	h.sync()
	asks := h.laptop.SecretsAsks()
	if len(asks) != 1 {
		t.Fatalf("the laptop is asked %+v", asks)
	}
	d, _ := roster(t, h.third).Device(h.desktop.Info.Device)
	h.thiefPush(h.third, func(r *network.Roster) ed25519.PrivateKey {
		r.Drop(d.ID)
		dropAdmin(r, d.Admin)
		return h.admin3
	}, func(r *network.Roster) ed25519.PrivateKey {
		d.Admin = pubOfKey(h.admin3)
		r.Devices = append(r.Devices, d)
		return h.admin3
	})
	if err := h.laptop.GiveSecrets(ctxOf(t), h.u(h.laptop), asks[0].Device, asks[0].Vault); !errors.Is(err, network.ErrVaultKey) {
		t.Errorf("with a thief's admin key in its line the desktop is let in: %v", err)
	}
	if now := h.laptop.SecretsNow(); len(now.Readers) != 1 || !now.Here {
		t.Errorf("it stands %+v", now)
	}
}

// A computer joins, and is let in to the secrets in the same version. Its user's yes
// counts where that goes on from the invite. Where a thief started the secrets anew
// between the invite and the yes, and said the yes themselves, it is asked.
func TestAJoinCountsFromItsInviteOn(t *testing.T) {
	for _, stolen := range []bool{false, true} {
		h := newSecretsHome(t)
		h.on()
		inv, err := h.laptop.Invite(ctxOf(t), network.RoleAdmin, time.Now())
		h.must(err)
		admin, vault := adminKey(t), newVault(t)
		m, err := Join(ctxOf(t), t.TempDir(), JoinRequest{Link: inv.Link, DeviceName: "new", Admin: pubOfKey(admin), AdminItem: "a",
			Vault: vault.PublicKey(), VaultItem: "v"}, time.Now())
		h.must(err)
		m.SetHubAt(h.oldAddr(), h.old.at)
		e, ok, err := h.laptop.Enrolment(ctxOf(t), inv.Invite.ID(), time.Now())
		if !ok || err != nil {
			t.Fatal(ok, err)
		}
		if stolen {
			key := h.cutOff([]*Member{h.laptop}, true)
			syncOK(t, h.third)
			h.must(h.third.approve(ctxOf(t), e, h.admin3, func(next *network.Roster) error {
				return network.LetInSecrets(next, key, e.Device.ID, *e.Vault)
			}))
		} else {
			h.must(h.laptop.ApproveWithSecrets(ctxOf(t), e, h.u(h.laptop)))
		}
		if ok, err := m.Approved(ctxOf(t)); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if !m.SecretsNow().Here {
			t.Fatal("it isn't let in")
		}
		if _, err := m.SecretsKeys(Unlocked{Admin: admin, Vault: vault}); stolen != errors.Is(err, ErrSecretsNew) || !stolen && err != nil {
			t.Errorf("started anew by a thief %v: the one that joined says %v", stolen, err)
		}
	}
}

// Nobody is asked as a key is made that is due, or in place of one that a thief
// started: so it is for nobody whom this computer's user didn't let in. And where its
// user was told that syncing ended, it makes none at all.
func TestMendingLetsNobodyNewIn(t *testing.T) {
	for _, ended := range []bool{false, true} {
		h := newSecretsHome(t)
		h.on()
		if ended {
			h.oldSheet(false)
			h.sync()
			if h.laptop.SecretsNow().On {
				t.Fatal("the older sheet left syncing on")
			}
			line, _ := roster(t, h.third).Device(h.laptop.Info.Device)
			_, rs, err := h.third.chain()
			h.must(err)
			i := slices.IndexFunc(rs, func(r *network.Roster) bool { _, in := r.Secrets.Reader(line.ID); return in })
			was, _ := rs[i].Secrets.Reader(line.ID)
			vk, err := h.third.VaultKeyOf(h.u(h.third))
			h.must(err)
			var key network.SecretsKey
			h.thiefPush(h.third, func(r *network.Roster) ed25519.PrivateKey {
				key, err = network.NewSecrets(r, []network.SecretsReader{{Device: h.third.Info.Device, Vault: vk}}, nil, 0)
				h.must(err)
				return h.admin3
			}, func(r *network.Roster) ed25519.PrivateKey {
				h.must(network.LetInSecrets(r, key, line.ID, was.Vault))
				return h.admin3
			})
		} else {
			h.cutOff([]*Member{h.laptop}, true)
		}
		h.sync()
		if did, err := h.laptop.MendSecrets(ctxOf(t), h.u(h.laptop)); did || !errors.Is(err, ErrSecretsNew) {
			t.Errorf("ended %v: with the thief let in it makes a key: %v, %v", ended, did, err)
		}
		h.removedByKey(h.third)
		_, err := h.laptop.MendSecrets(ctxOf(t), h.u(h.laptop))
		if now := h.laptop.SecretsNow(); ended != errors.Is(err, ErrSecretsNew) || len(now.Readers) != 1 || now.Unagreed != ended {
			t.Errorf("ended %v: with the thief gone it says %v, and stands %+v", ended, err, now)
		}
	}
}

// The laptop, cut off by a thief and put back beside them, removes the desktop, and
// replaces its own keys. Each makes a new key to the secrets where what there is
// counts. Here the thief would open it, so none is made, and nothing is sealed.
func TestARemovalMakesNoKeyForAThief(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	h.cutOff([]*Member{h.laptop, h.desktop}, true)
	h.sync()
	was := roster(t, h.laptop).Secrets
	_, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Admin: h.admin, Vault: h.has[h.laptop][0]})
	h.must(err)
	now := roster(t, h.laptop)
	if !bytes.Equal(now.Secrets.KeyCheck, was.KeyCheck) || !now.SecretsDue() {
		t.Error("the removal made a key that the thief opens")
	}
	if _, err := h.laptop.SecretsKeys(h.u(h.laptop)); !errors.Is(err, ErrSecretsNew) {
		t.Errorf("after it the laptop says %v", err)
	}
}

func TestNewKeysMakeNoKeyForAThief(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	h.cutOff([]*Member{h.laptop}, true)
	h.sync()
	was := roster(t, h.laptop).Secrets
	admin, vault := adminKey(t), newVault(t)
	_, err := h.laptop.ReplaceKeysWith(ctxOf(t), KeyReplacement{Unlocked: h.u(h.laptop), Admin: admin, AdminItem: "a", Vault: vault, VaultItem: "v"})
	h.must(err)
	if now := roster(t, h.laptop); !bytes.Equal(now.Secrets.KeyCheck, was.KeyCheck) || h.laptop.readsIn(now) {
		t.Error("the laptop's new keys came with a key to the secrets that the thief opens")
	}
}

// A yes stands for one version of the roster alone, and the check before a key is
// wrapped knows whom that let in, and whom the question named.
func TestAKeyIsWrappedForThoseLetInOrNamed(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	lines := map[*Member]network.SecretsReader{}
	for _, m := range h.all() {
		vk, err := m.VaultKeyOf(h.u(m))
		h.must(err)
		lines[m] = network.SecretsReader{Device: m.Info.Device, Vault: vk}
	}
	lap, desk, third := lines[h.laptop], lines[h.desktop], lines[h.third]
	trust, err := h.laptop.trusts()
	h.must(err)
	for _, c := range []struct {
		readers, named []network.SecretsReader
		want           bool
	}{
		{[]network.SecretsReader{lap}, nil, true},
		{[]network.SecretsReader{lap, desk}, nil, false},
		{[]network.SecretsReader{lap, desk}, []network.SecretsReader{desk}, true},
		{[]network.SecretsReader{lap, desk, third}, []network.SecretsReader{desk}, false},
		{[]network.SecretsReader{{Device: lap.Device, Vault: third.Vault}}, []network.SecretsReader{third}, false},
	} {
		next := roster(t, h.laptop).Next()
		err := trust.makeKey(&next, keyMade{readers: c.readers, named: c.named})
		if c.want != (err == nil) || !c.want && !errors.Is(err, errSecretsUnnamed) {
			t.Errorf("a key for %d computers, %d of them named: %v", len(c.readers), len(c.named), err)
		}
	}
	trust.ok = false
	next := roster(t, h.laptop).Next()
	if err := trust.handKey(&next, h.u(h.laptop), desk.Device, desk.Vault); !errors.Is(err, ErrSecretsNew) {
		t.Errorf("a key that doesn't count is handed on: %v", err)
	}
}

// All keys to the synced secrets are wrapped by makeKey and handKey, which check for
// whom: nothing else of the program does it.
func TestKeysAreWrappedInOnePlace(t *testing.T) {
	wraps := regexp.MustCompile(`\b(NewSecrets|LetInSecrets)\(`)
	var found []string
	for _, dir := range []string{"../netmember", "../app", "../view", "../relay", "../serve", ".."} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for line := range strings.SplitSeq(string(b), "\n") {
				if wraps.MatchString(line) && !strings.HasPrefix(strings.TrimSpace(line), "//") {
					found = append(found, filepath.Base(f)+": "+strings.TrimSpace(line))
				}
			}
		}
	}
	want := []string{"secretstrust.go: _, err := network.NewSecrets(next, k.readers, k.before, k.above)",
		"secretstrust.go: return network.LetInSecrets(next, key, device, vault)"}
	if !slices.Equal(found, want) {
		t.Errorf("a key is wrapped here:\n%s", strings.Join(found, "\n"))
	}
}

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
func TestARemovedComputerIsNotMendedFor(t *testing.T) {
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
func TestTheSheetWorksWithAYesThatCantBeRead(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	h.sync()
	p := filepath.Join(h.laptop.Dir, secretsYesFile)
	h.must(os.Remove(p))
	h.must(os.Mkdir(p, 0o700))
	if _, err := h.laptop.Look(ctxOf(t), ""); err != nil {
		t.Fatalf("the list of the recovery sheet can't be made: %v", err)
	}
	u := h.u(h.laptop)
	_, err := h.laptop.UseSheet(ctxOf(t), SheetUse{Look: *shownTo(t, h.laptop), Code: h.code, Admin: h.laptop.ownAdmin(u.Admin), Vaults: u.vaults(), IfNobody: h.laptop.ownVault(u)})
	h.must(err)
}

// Three computers, no thief: the second and the third are let in, the third is
// removed, the first replaces nothing but uses the sheet, and the second, away for all
// of it, comes back. Nobody is asked, and nothing is lost.
func TestAnOrdinaryLifeWithSecrets(t *testing.T) {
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
func TestTheSheetLetsInWithTheVaultKeyThereIs(t *testing.T) {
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
}
