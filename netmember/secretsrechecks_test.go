package netmember

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// The re-checks of #524 (secrets records, #473), as they stand with the items
// kept on this computer only in a file of their own: those of their tests that
// still say something.

// inFileHas reports whether m's vault file, without what m keeps on itself
// only, has an item with value.
func (p *secretsPlay) inFileHas(m *Member, value string) bool {
	p.t.Helper()
	return slices.ContainsFunc(p.inFile(m), func(e secrets.Export) bool { return e.Value == value })
}

// noLeak checks that value, typed in an item kept on one computer only, is on
// none of ms, in a vault, a vault file or Recently deleted.
func (p *secretsPlay) noLeak(value string, ms ...*Member) {
	p.t.Helper()
	if l := p.leakedTo(value, ms...); len(l) > 0 {
		p.t.Errorf("the value %q kept on one computer only is on %q", value, l)
	}
	for _, m := range ms {
		if p.inFileHas(m, value) {
			p.t.Errorf("the value %q kept on one computer only is in %s's vault file", value, m.Info.DeviceName)
		}
	}
}

// A kept item is removed after an older kakel saved the vault file, and a copy
// of the file from right after that save is put back: nothing kept goes
// anywhere (re-check 2, A2).
func TestABackupFromAnOlderSavePutBackAfterRemoveOfAKeptItemSendsNothing(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	id := p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "rc-secret-a2")
	p.round()
	p.olderSave(p.laptop)
	backup, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	p.round()
	if !p.keptHere(p.laptop, "GitHub") {
		t.Fatalf("not kept here after the older save: %q", p.has(p.laptop))
	}
	_, err = p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), id)
	p.must(err)
	p.round()
	p.must(os.WriteFile(p.files[p.laptop].path, backup, 0o600))
	p.reopen(p.laptop)
	p.round()
	p.round()
	p.noLeak("rc-secret-a2", p.laptop, p.desktop, p.third)
}

// A kept item is removed, a copy of the vault file from while it was kept is
// put back, and an older kakel saves it: the copy never had the kept item, so
// nothing comes back, nothing is kept here, and nothing goes (re-check 2, A2b).
func TestABackupFromWhileKeptThenAnOlderSaveBringsNothingBack(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	id := p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "rc-secret-a2b")
	p.round()
	backup, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	_, err = p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), id)
	p.must(err)
	p.round()
	p.must(os.WriteFile(p.files[p.laptop].path, backup, 0o600))
	p.reopen(p.laptop)
	p.round()
	p.olderSave(p.laptop)
	p.round()
	p.round()
	if got := p.has(p.laptop); len(got) != 0 {
		t.Errorf("the laptop has %q", got)
	}
	p.noLeak("rc-secret-a2b", p.laptop, p.desktop, p.third)
	p.same([]string{"GitHub=one"}, p.desktop, p.third)
}

// A kept item and a synced one with the same value, and another program writes
// the vault file anew, with new IDs and no marks: the kept one stays kept, the
// synced one stays synced (re-check 2, A3).
func TestAKeptItemAndASyncedOneWithItsValueStayAsTheyAreThroughARewrite(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "rc-shared-a3")
	p.put(p.laptop, "Aaa mail", "rc-shared-a3")
	p.round()
	p.writtenAnew(p.laptop, func(all []secrets.Export) {
		slices.SortFunc(all, func(a, b secrets.Export) int { return strings.Compare(a.Name, b.Name) })
	})
	p.round()
	p.round()
	for _, s := range p.has(p.desktop) {
		if s == "GitHub=rc-shared-a3" {
			t.Errorf("the kept item GitHub reached the desktop")
		}
	}
	if !p.keptHere(p.laptop, "GitHub") {
		t.Errorf("GitHub isn't kept here: %q", p.has(p.laptop))
	}
	if p.keptHere(p.laptop, "Aaa mail") {
		t.Errorf("Aaa mail, synced, is kept here")
	}
	p.same([]string{"Aaa mail=rc-shared-a3", "GitHub=one"}, p.desktop, p.third)
}

// An item kept here where the others removed theirs is removed, by Remove or
// by the vault alone (the page with syncing off): a new item with its value
// then syncs, also after an older kakel saves, and is never kept here
// (re-check 2, A4, and re-check 3, R5).
func TestANewItemWithTheValueOfARemovedKeptOneSyncs(t *testing.T) {
	for _, how := range []string{"Remove", "the vault alone"} {
		t.Run(how, func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			p.put(p.laptop, "GitHub", "one")
			p.round()
			id := p.keep(p.laptop, "GitHub", false)
			p.change(p.laptop, "GitHub", "rc-a4")
			p.round()
			if how == "Remove" {
				_, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), id)
				p.must(err)
			} else {
				p.must(p.vault(p.laptop).Remove(id))
			}
			p.round()
			p.put(p.laptop, "Bank", "rc-a4")
			p.round()
			p.olderSave(p.laptop)
			p.round()
			p.round()
			if p.keptHere(p.laptop, "Bank") {
				t.Errorf("a new item, Bank, is kept here as a removed one had its value")
			}
			p.same([]string{"Bank=rc-a4"}, p.laptop, p.desktop, p.third)
		})
	}
}

// Syncing turned off at a computer that keeps an item here, an older kakel
// saving its vault file meanwhile, and the computer let in again: the kept
// item stays here, and its value goes nowhere (re-check 2, A6).
func TestAKeptItemStaysHereWhenSecretsAreTurnedOffAndOnAgain(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "rc-a6")
	p.round()
	p.must(p.laptop.TurnOffSecrets(ctxOf(t), p.u(p.laptop)))
	p.sync()
	_, err := p.desktop.MendSecrets(ctxOf(t), p.u(p.desktop))
	p.must(err)
	p.sync()
	p.olderSave(p.laptop)
	p.round()
	p.letIn(p.desktop, p.laptop)
	p.round()
	p.round()
	p.noLeak("rc-a6", p.desktop, p.third)
	if p.inFileHas(p.laptop, "rc-a6") {
		t.Errorf("the kept value is in the laptop's vault file")
	}
	if !p.keptHere(p.laptop, "GitHub") || !p.hasValue(p.laptop, "rc-a6") {
		t.Errorf("the laptop lost what it kept: %q", p.has(p.laptop))
	}
}

// syncGapBroken is syncGap with the mending given a context already ended, so
// the roster can't be taken again before it.
func syncGapBroken(t *testing.T, m *Member, gap func()) SyncReport {
	t.Helper()
	c, err := m.Client()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := ctxOf(t)
	rep := SyncReport{Relay: c.Addr}
	full := true
	if err := m.syncRoster(ctx, c, full, &rep); err != nil {
		t.Fatal(err)
	}
	_ = m.fetchKeys(ctx, c)
	gap()
	s := &syncer{m: m, c: c, where: "hub", rep: &rep, relayHas: map[string]network.Sealed{}, relayHeads: map[string]uint64{},
		relayOwn: map[string]uint64{}, left: map[string]uint64{}, junk: map[string]network.Sealed{}, stale: map[string]bool{}}
	if err := s.load(); err != nil {
		t.Fatal(err)
	}
	s.dropAboveRoster()
	if _, err := s.pull(ctx, 0, &full); err != nil {
		t.Fatal(err)
	}
	s.full = full
	_ = s.pushOutbox(ctx)
	dead, cancel := context.WithCancel(ctx)
	cancel()
	_ = s.mend(dead)
	return rep
}

// The laptop removes the third, makes the secrets key new and edits and adds,
// while the desktop syncs and can't take the roster again before mending: the
// copies wait, nothing false is said, and the next sync takes them, with the
// desktop's own edit kept (re-check 2, B1).
func TestCopiesSealedWithANewKeyWaitWhereTheRosterCantBeTakenAgain(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	u := p.u(p.laptop)
	if _, err := p.laptop.Remove(ctxOf(t), RemoveRequest{Device: p.third.Info.Device, Admin: u.Admin}); err != nil {
		t.Fatal(err)
	}
	syncOK(t, p.desktop)
	rep := syncGapBroken(t, p.desktop, func() {
		_ = paced(func() error { _, err := p.laptop.MendSecrets(ctxOf(t), p.u(p.laptop)); return err })
		p.change(p.laptop, "GitHub", "two")
		p.put(p.laptop, "Bank", "new-item")
		p.round(p.laptop)
	})
	noneWontOpen(t, rep)
	_, _ = p.desktop.SettleSecrets(p.u(p.desktop), p.vault(p.desktop))
	p.change(p.desktop, "GitHub", "desk")
	_, _ = p.desktop.SettleSecrets(p.u(p.desktop), p.vault(p.desktop))
	noneWontOpen(t, syncOK(t, p.desktop))
	p.round(p.laptop, p.desktop)
	p.round(p.laptop, p.desktop)
	got := p.has(p.desktop)
	// "two" may be gone, typed over on the desktop where it came first.
	for _, v := range []string{"desk", "new-item"} {
		if !slices.ContainsFunc(got, func(s string) bool { return strings.HasSuffix(s, "="+v) }) {
			t.Errorf("value %s lost: %q", v, got)
		}
	}
	p.same(got, p.laptop)
}

// A forged copy sealed one key above, and the real key of that number made in
// the same gap of the desktop's sync: the real edits win, and nothing is lost
// (re-check 2, B2).
func TestAForgedNextKeyAndTheRealOneInOneSyncLoseNothing(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.put(p.laptop, "Mail", "m1")
	p.round()
	id := p.recordOf(p.laptop, "Mail")
	u := p.u(p.laptop)
	if _, err := p.laptop.Remove(ctxOf(t), RemoveRequest{Device: p.third.Info.Device, Admin: u.Admin}); err != nil {
		t.Fatal(err)
	}
	syncOK(t, p.desktop)
	before := roster(t, p.desktop).Secrets.Epoch
	syncGap(t, p.desktop, func() {
		p.writeRaw(p.laptop, id, func() (json.RawMessage, error) {
			return json.Marshal(network.SecretBody{Epoch: before + 1, Box: bytes.Repeat([]byte{1}, 300)})
		}, false)
		syncOK(t, p.laptop)
		_ = paced(func() error { _, err := p.laptop.MendSecrets(ctxOf(t), p.u(p.laptop)); return err })
		p.change(p.laptop, "GitHub", "two")
		p.round(p.laptop)
	})
	p.round(p.laptop, p.desktop)
	p.round(p.laptop, p.desktop)
	p.same([]string{"GitHub=two", "Mail=m1"}, p.laptop, p.desktop)
}

// The desktop types over an item while the laptop's edit of it, sealed with a
// new key or not, comes in a sync broken, gapped or whole: what the desktop
// typed last is on both, and both have the same. The re-check wanted the
// laptop's "two" kept too, but where the desktop had it first, the desktop
// typed over it (re-check 2, B1 controls; re-check 5, F6).
func TestAnEditTypedOverOneThatCameWithANewKeyIsOnBoth(t *testing.T) {
	for _, how := range []string{"broken", "gap", "no gap", "no gap, no new key"} {
		t.Run(how, func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			p.put(p.laptop, "GitHub", "one")
			p.round()
			u := p.u(p.laptop)
			newKey := how != "no gap, no new key"
			if newKey {
				if _, err := p.laptop.Remove(ctxOf(t), RemoveRequest{Device: p.third.Info.Device, Admin: u.Admin}); err != nil {
					t.Fatal(err)
				}
			}
			syncOK(t, p.desktop)
			gap := func() {
				if newKey {
					_ = paced(func() error { _, err := p.laptop.MendSecrets(ctxOf(t), p.u(p.laptop)); return err })
				}
				p.change(p.laptop, "GitHub", "two")
				p.round(p.laptop)
			}
			switch how {
			case "broken":
				syncGapBroken(t, p.desktop, gap)
			case "gap":
				syncGap(t, p.desktop, gap)
			default:
				gap()
				syncOK(t, p.desktop)
			}
			_, _ = p.desktop.SettleSecrets(p.u(p.desktop), p.vault(p.desktop))
			p.change(p.desktop, "GitHub", "desk")
			_, _ = p.desktop.SettleSecrets(p.u(p.desktop), p.vault(p.desktop))
			// Where the mending broke, the settling waits for the new key,
			// which the next sync brings.
			p.syncPaced(p.desktop)
			p.round(p.laptop, p.desktop)
			p.round(p.laptop, p.desktop)
			got := p.has(p.desktop)
			if !slices.Contains(got, "GitHub=desk") {
				t.Errorf("the desktop's edit is lost: %q", got)
			}
			p.same(got, p.laptop)
		})
	}
}

// The third edits an item while the desktop's edit of it apart is on the hub,
// a settling at the third stops at each write, and the third settles again:
// both values stay, on every computer (re-check 2, TestSecretsPlay seed 305).
func TestAStopMidSettlingKeepsBothEditsApart(t *testing.T) {
	for n := range 5 {
		t.Run(fmt.Sprint("stop at write ", n), func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			p.put(p.desktop, "X", "four")
			p.round()
			p.change(p.desktop, "X", "fourteen")
			p.round(p.laptop, p.desktop)
			p.change(p.third, "X", "sixteen")
			syncOK(t, p.third)
			stopped, _ := stopAfter(p.third.Dir, n, nil, func() error {
				_, err := p.third.SettleSecrets(p.u(p.third), p.vault(p.third))
				return err
			})
			if stopped {
				p.reopen(p.third)
			}
			p.round(p.third)
			p.round()
			p.round(p.third)
			p.round()
			for _, m := range p.all() {
				got := p.has(m)
				for _, v := range []string{"fourteen", "sixteen"} {
					if !slices.ContainsFunc(got, func(s string) bool { return strings.HasSuffix(s, "="+v) }) {
						t.Errorf("%s lost %s: %q", m.Info.DeviceName, v, got)
					}
				}
			}
		})
	}
}

// A kept item taken out by the vault alone, not Remove (the page with syncing
// off): what it held goes nowhere, and the others keep theirs (re-check 3, R2,
// where another program took it out of the vault file, which it isn't in now).
func TestAKeptItemTakenOutByTheVaultAloneSendsNothing(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "theirs-one")
	p.round()
	id := p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "mine-only")
	p.round()
	p.must(p.vault(p.laptop).Remove(id))
	p.settle(p.laptop)
	p.round()
	p.round()
	p.noLeak("mine-only", p.laptop, p.desktop, p.third)
	p.same([]string{"GitHub=theirs-one"}, p.desktop, p.third)
}

// The third keeps an item, is removed from the network, and is let in again
// from a new folder of its own, with no settling state at all, also where an
// older kakel saves the vault file before or after the first settling: the
// kept item stays here and goes nowhere (re-check 3, R3; re-check 5, R1).
func TestAKeptItemStaysHereWhenLetInAgainFromANewFolder(t *testing.T) {
	for _, how := range []string{"no older save", "an older save before the first settling", "an older save after it"} {
		t.Run(how, func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			p.put(p.third, "GitHub", "one")
			p.round()
			p.keep(p.third, "GitHub", true)
			p.change(p.third, "GitHub", "rc3-kept-third")
			p.round()
			u := p.u(p.desktop)
			p.must(paced(func() error {
				_, err := p.desktop.Remove(ctxOf(t), RemoveRequest{Device: p.third.Info.Device, Admin: u.Admin, Vault: u.Vault})
				return err
			}))
			p.syncPaced(p.laptop)
			p.syncPaced(p.desktop)
			_ = paced(func() error { _, err := p.laptop.MendSecrets(ctxOf(t), p.u(p.laptop)); return err })
			old := p.third
			n3, a3 := joinAdmin(t, p.laptop, p.admin, "third")
			n3.SetHubAt(p.oldAddr(), p.old.at)
			p.secretsHome.has[n3] = p.secretsHome.has[old]
			p.files[n3] = p.files[old]
			p.third, p.admin3 = n3, a3
			p.sync()
			p.letIn(p.laptop, n3)
			if how == "an older save after it" {
				p.settle(n3)
			}
			if how != "no older save" {
				p.olderSave(n3)
			}
			p.round()
			p.round()
			p.noLeak("rc3-kept-third", p.laptop, p.desktop)
			if p.inFileHas(n3, "rc3-kept-third") {
				t.Errorf("the kept value is in the third's vault file")
			}
			if !p.keptHere(n3, "GitHub") {
				t.Errorf("the item isn't kept here: %q", p.has(n3))
			}
		})
	}
}

// The mending fails in a sync where the laptop made a new key and edited, and
// later syncs come before the desktop's settlings: the laptop's "two" and the
// desktop's "desk", typed on "one", both stay (re-check 4).
func TestABrokenMendingThenSyncsLosesNoEdit(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	u := p.u(p.laptop)
	if _, err := p.laptop.Remove(ctxOf(t), RemoveRequest{Device: p.third.Info.Device, Admin: u.Admin}); err != nil {
		t.Fatal(err)
	}
	syncOK(t, p.desktop)
	syncGapBroken(t, p.desktop, func() {
		_ = paced(func() error { _, err := p.laptop.MendSecrets(ctxOf(t), p.u(p.laptop)); return err })
		p.change(p.laptop, "GitHub", "two")
		p.round(p.laptop)
	})
	_, _ = p.desktop.SettleSecrets(p.u(p.desktop), p.vault(p.desktop))
	p.change(p.desktop, "GitHub", "desk")
	for range 3 {
		p.syncPaced(p.desktop)
		_, _ = p.desktop.SettleSecrets(p.u(p.desktop), p.vault(p.desktop))
	}
	p.round(p.laptop, p.desktop)
	p.round(p.laptop, p.desktop)
	for _, v := range []string{"two", "desk"} {
		if !p.anywhere(p.desktop, v) {
			t.Errorf("value %s lost: %q", v, p.has(p.desktop))
		}
	}
}

// Two computers share a vault file. The laptop keeps an item here and types,
// and before the desktop settles once, an older kakel saves the file without
// any marks, or another program writes it anew: the kept value isn't in the
// file, so nothing sends it (re-check 5, R1).
func TestAKeptValueStaysHereWhenTheSharedFileIsRewrittenBeforeTheOtherSettles(t *testing.T) {
	for _, how := range []string{"older save", "written anew"} {
		t.Run(how, func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			shareFile(p, p.laptop, p.desktop)
			p.put(p.laptop, "GitHub", "one")
			p.turns(2, false)
			p.keep(p.laptop, "GitHub", true)
			p.change(p.laptop, "GitHub", "laptop-secret")
			p.round(p.laptop)
			p.reopen(p.desktop)
			if how == "older save" {
				p.dropMarks(p.desktop)
			} else {
				p.writtenAnew(p.desktop, func([]secrets.Export) {})
			}
			p.round(p.desktop)
			p.turns(2, false)
			p.round(p.third)
			p.noLeak("laptop-secret", p.desktop, p.third)
			if !p.keptHere(p.laptop, "GitHub") || !p.hasValue(p.laptop, "laptop-secret") {
				t.Errorf("the laptop lost what it kept: %q", p.has(p.laptop))
			}
		})
	}
}

// Two computers share a vault file. Keep here on the laptop, and Remove on the
// desktop of its synced copy, put back in the file: that copy is removed
// everywhere, and the kept one stays on the laptop alone; Remove of the kept
// one on the laptop then takes it too. Re-check 5 (B3) wanted the shared file
// to hold nothing of GitHub after the desktop's Remove: the laptop's kept one
// isn't in the file, and is the laptop's own.
func TestKeepOnOneAndRemoveOnTheOtherOfASharedFile(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	shareFile(p, p.laptop, p.desktop)
	p.put(p.laptop, "GitHub", "one")
	p.put(p.laptop, "Mail", "m")
	p.turns(2, false)
	id := p.keep(p.laptop, "GitHub", true)
	_, err := p.vault(p.laptop).Put(secrets.Item{ID: id, Name: "GitHub", Kind: secrets.Password, User: "robin"}, "kept-l")
	p.must(err)
	p.turns(2, false)
	p.reopen(p.desktop)
	removed := false
	for _, e := range p.inFile(p.desktop) {
		if e.Name == "GitHub" {
			_, err := p.desktop.RemoveSecret(p.u(p.desktop), p.vault(p.desktop), e.ID)
			p.must(err)
			removed = true
		}
	}
	if !removed {
		t.Fatalf("the desktop has no GitHub in the shared file: %q", p.has(p.desktop))
	}
	p.turns(3, false)
	p.round(p.third)
	p.noLeak("kept-l", p.desktop, p.third)
	p.same([]string{"GitHub=kept-l", "Mail=m"}, p.laptop)
	p.same([]string{"Mail=m"}, p.desktop, p.third)
	_, err = p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), id)
	p.must(err)
	for range 2 {
		p.turns(2, false)
		p.round(p.third)
		p.same([]string{"Mail=m"}, p.laptop, p.desktop, p.third)
	}
}

// Two computers share a vault file, and the laptop removes an item while off
// the hub; the desktop opens the file and settles first: the removal goes to
// the third (re-check 5).
func TestRemoveOnOneComputerOfASharedFileOffTheHubReachesTheOthers(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	shareFile(p, p.laptop, p.desktop)
	p.put(p.laptop, "GitHub", "one")
	mail := p.put(p.laptop, "Mail", "m")
	p.turns(2, false)
	_, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), mail.ID)
	p.must(err)
	p.settle(p.laptop)
	p.reopen(p.desktop)
	p.round(p.desktop)
	p.turns(3, false)
	p.round(p.third)
	p.same([]string{"GitHub=one"}, p.laptop, p.third)
}

// A computer let in again, and a new item typed there right after it joins:
// it syncs, and the items it had stay one each (re-check 5).
func TestANewItemTypedRightAfterJoiningAgainSyncs(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.third, "GitHub", "g")
	p.round()
	p.letInAgain()
	p.put(p.third, "New", "n")
	p.settle(p.third)
	p.syncPaced(p.third)
	p.round()
	p.round()
	p.same([]string{"GitHub=g", "New=n"}, p.laptop, p.desktop, p.third)
}

// Three computers on one vault file, taking turns, the third often off the hub:
// one item per record. Then the third keeps an item here and types: the value
// is in no vault file and no Recently deleted of the others (re-check 5, F5).
func TestThreeComputersOnOneFile(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	shareFile(p, p.laptop, p.desktop)
	shareFile(p, p.laptop, p.third)
	turn := func(m *Member, sync bool) {
		p.reopen(m)
		if sync {
			p.round(m)
		} else {
			p.settle(m)
		}
	}
	all := func(n int) {
		for range n {
			turn(p.laptop, true)
			turn(p.desktop, true)
			turn(p.third, false)
		}
		p.reopen(p.laptop)
	}
	p.put(p.laptop, "GitHub", "one")
	all(2)
	p.reopen(p.third)
	p.put(p.third, "Mail", "m")
	all(2)
	p.reopen(p.desktop)
	p.change(p.desktop, "GitHub", "two")
	all(2)
	p.reopen(p.third)
	p.change(p.third, "Mail", "m2")
	all(2)
	for range 2 {
		turn(p.third, true)
		all(1)
	}
	if got := p.has(p.laptop); !slices.Equal(got, []string{"GitHub=two", "Mail=m2"}) {
		t.Errorf("three on one file: %q", got)
	}
	p.reopen(p.third)
	id := p.keep(p.third, "GitHub", true)
	_, err := p.vault(p.third).Put(secrets.Item{ID: id, Name: "GitHub", Kind: secrets.Password, User: "robin"}, "third-secret")
	p.must(err)
	all(2)
	turn(p.third, true)
	all(1)
	p.noLeak("third-secret", p.laptop, p.desktop)
	if p.inFileHas(p.third, "third-secret") {
		t.Errorf("the kept value is in the shared file")
	}
	if !p.keptHere(p.third, "GitHub") || !p.hasValue(p.third, "third-secret") {
		t.Errorf("the third lost what it kept: %q", p.has(p.third))
	}
}

// One computer, no shared file: the third keeps an item here and lets it sync
// again, is removed and let in again (a new device ID; the old device's marks
// stay in the file), and keeps it here again and types: the value goes nowhere
// (re-check 5, B1).
func TestLetSyncThenJoinAgainThenKeepHereSendsNothing(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.third, "GitHub", "one")
	p.round()
	id := p.keep(p.third, "GitHub", true)
	p.round()
	_, err := p.third.LetSecretSync(p.u(p.third), p.vault(p.third), id)
	p.must(err)
	p.round()
	p.letInAgain()
	p.round()
	id = p.keep(p.third, "GitHub", true)
	_, err = p.vault(p.third).Put(secrets.Item{ID: id, Name: "GitHub", Kind: secrets.Password, User: "robin"}, "rejoined-secret")
	p.must(err)
	p.round()
	p.round()
	p.noLeak("rejoined-secret", p.laptop, p.desktop)
	if p.inFileHas(p.third, "rejoined-secret") {
		t.Errorf("the kept value is in the third's vault file")
	}
	if !p.keptHere(p.third, "GitHub") {
		t.Errorf("GitHub isn't kept here: %q", p.has(p.third))
	}
	p.same([]string{"GitHub=one"}, p.laptop, p.desktop)
}
