package netmember

import (
	"crypto/ed25519"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// What a third check found (PR #503 at 598e53a0). Each of these fails there.

// cutOff has the thief, who has the third laptop's admin key and isn't let in,
// take off all of who, start the synced secrets anew, and put them back, let in
// with lets. It returns the thief's key.
func (h *secretsHome) cutOff(who []*Member, lets bool) (key network.SecretsKey) {
	h.t.Helper()
	thief := h.third
	syncOK(h.t, thief)
	was := roster(h.t, thief)
	vk, err := thief.VaultKeyOf(h.u(thief))
	h.must(err)
	steps := []func(r *network.Roster) ed25519.PrivateKey{func(r *network.Roster) ed25519.PrivateKey {
		for _, m := range who {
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
	}}
	for _, m := range who {
		steps = append(steps, func(r *network.Roster) ed25519.PrivateKey {
			d, _ := was.Device(m.Info.Device)
			r.Devices, r.Admins = append(r.Devices, d), append(r.Admins, d.Admin)
			if line, in := was.Secrets.Reader(d.ID); in && lets {
				h.must(network.LetInSecrets(r, key, d.ID, line.Vault))
			}
			return h.admin3
		})
	}
	if took := h.thiefPush(thief, steps...); took != len(steps) {
		h.t.Fatalf("the rules take %d of the thief's %d versions", took, len(steps))
	}
	return key
}

// The laptop's user is asked whether they know all that may open the secrets: the
// laptop and the desktop. While the question is on the screen a thief with an admin
// key alone starts the secrets anew, with themselves let in. The user says yes to
// the two computers named. That must not let the thief in.
func TestAYesIsForThoseThatWereNamed(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	first := h.seals(h.laptop)
	h.laptop.Change(func(i *Info) { i.SecretsAgreed = nil })
	h.must(h.laptop.Save())
	named := h.laptop.SecretsNow()
	if !named.Unagreed || len(named.Readers) != 2 || slices.Contains(named.Readers, h.third.Info.Device) {
		t.Fatalf("the question names %+v", named)
	}
	h.cutOff([]*Member{h.laptop, h.desktop}, true)
	err := h.laptop.AgreeSecrets(ctxOf(t), h.u(h.laptop))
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
	_, err := h.desktop.AskSecrets(ctxOf(t), h.u(h.desktop))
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

// A thief had a computer that was let in. Before it was removed they made one key,
// with made-up keys from before in it, half of them with the lowest number and half
// with high ones. The next honest key has to have all that the user's computers
// sealed with: who is let in later, and the new recovery sheet, have nothing else.
func TestMadeUpKeysPushOutNoRealOnes(t *testing.T) {
	h := newSecretsHome(t)
	h.must(h.laptop.TurnOnSecrets(ctxOf(t), h.u(h.laptop)))
	h.must(h.laptop.TurnOffSecrets(ctxOf(t), h.u(h.laptop)))
	h.on(h.third)
	first := h.seals(h.laptop)
	fake := func(n int) (out network.SecretsRing) {
		for i := range n {
			var k network.SecretsKey
			binary.BigEndian.PutUint64(k[8:], uint64(i+1))
			epoch := uint64(1)
			if i%2 == 0 {
				epoch = 1 << 30
			}
			out = append(out, network.NumberedKey{Epoch: epoch, Key: k})
		}
		return out
	}
	if took := h.thiefPush(h.third, func(r *network.Roster) ed25519.PrivateKey {
		_, err := network.NewSecrets(r, r.SecretsReaders(), fake(2048), 0)
		h.must(err)
		return h.admin3
	}); took != 1 {
		t.Fatal("the rules refuse it")
	}
	h.sync()
	h.removedByKey(h.third)
	_, err := h.laptop.MendSecrets(ctxOf(t), h.u(h.laptop))
	h.must(err)
	if ring, err := h.laptop.SecretsKeys(h.u(h.laptop)); err != nil || !slices.Contains(ring, first) {
		t.Fatalf("the laptop itself: %v", err)
	}
	// The desktop is let in now, and has nothing but the newest version.
	h.letIn(h.laptop, h.desktop)
	if ring, err := h.desktop.SecretsKeys(h.u(h.desktop)); err != nil || !slices.Contains(ring, first) {
		t.Errorf("with the thief gone, who is let in opens %d keys, and not the key %d that the laptop sealed with: %v", len(ring), first.Epoch, err)
	}
	// The sheet, and then the next sheet on a computer that has no vault key.
	look := shownTo(t, h.laptop)
	u := h.u(h.laptop)
	out, err := h.laptop.UseSheet(ctxOf(t), SheetUse{Look: *look, Code: h.code, Vaults: u.vaults(), Admin: h.laptop.ownAdmin(u.Admin)})
	h.must(err)
	if ring := network.SecretsKeysOf([]*network.Roster{roster(t, h.laptop)}, out.Code.BoxKey()); !slices.Contains(ring, first) {
		t.Errorf("the new sheet opens %d keys, and not the key %d", len(ring), first.Epoch)
	}
}

// The list that the sheet signs says of this computer what becomes of it too
// (promise C). Where none of those let in stays, the sheet lets this one in.
func TestTheListSaysThatThisComputerIsLetIn(t *testing.T) {
	for _, what := range []string{"never let in", "cut off by a thief"} {
		t.Run(what, func(t *testing.T) {
			h := newSecretsHome(t)
			m := h.desktop
			if what == "never let in" {
				h.on()
			} else {
				m = h.laptop
				h.on()
				h.cutOff([]*Member{h.laptop}, true)
				h.sync()
				h.laptop.Change(func(i *Info) { i.SecretsAgreed = i.SecretsAgreed[:min(1, len(i.SecretsAgreed))] })
			}
			gone := h.laptop
			if m == h.laptop {
				gone = h.third
			}
			look := shownTo(t, m)
			look.Drop(gone.Info.Device)
			u := h.u(m)
			_, err := m.UseSheet(ctxOf(t), SheetUse{Look: *look, Code: h.code, Admin: m.ownAdmin(u.Admin), Vaults: u.vaults(), IfNobody: m.ownVault(u)})
			h.must(err)
			w, reads := look.Row(m.Info.Device), m.readsIn(roster(t, m))
			if w.Secrets != reads {
				t.Errorf("the row of this computer says that it may open the secrets: %v, and that it loses them: %v. After the sheet it may: %v", w.Secrets, w.SecretsEnd, reads)
			}
		})
	}
}

// The hub's computer, the only one let in, is dead. Another takes the hub over with
// the sheet, with its secrets open, and leaves the dead one out of the list. As in
// a removal with the sheet, either somebody is let in after it, or it is said.
func TestAHubTakenOverLeavesSomebodyLetIn(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	look := shownTo(t, h.desktop)
	look.Drop(h.laptop.Info.Device)
	old, port := h.oldAddr(), h.old.line.Port
	_ = h.old.srv.Close()
	o := hubOf(t, h.desktop)
	o.gather(port)
	err := h.desktop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: o.entry(port), Code: &h.code, Look: look, Admin: h.admin2})
	if err != nil {
		t.Logf("it says: %v", err)
		return
	}
	if now := h.desktop.SecretsNow(); now.Orphaned {
		t.Errorf("nobody is let in any more, and nobody was told: %+v", now)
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
				h.must(lap.TurnOnSecrets(ctxOf(t), h.u(lap)))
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
				h.must(lap.agree(sealOf(&next), false))
				_, lost, err = network.Sign(next, h.admin)
				h.must(err)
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
				t.Logf("the laptop turns syncing on, at the next try: %v", lap.TurnOnSecrets(ctxOf(t), h.u(lap)))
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
