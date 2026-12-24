package netmember

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/secrets"
)

// Joins of SSH keys against the other rows of review/secrets-versions.md, and
// the speed of a large history.

// Row 49 with three copies: the same key with the same passphrase is kept
// three times, and the desktop joins them. The laptop had given each copy
// that goes a passphrase and put the first back, so those passphrases are in
// its History only, not sent yet. A computer that has the join from another
// gives the key that stays the earlier values its copy has only here
// (placeJoined). With three, that is never the other copy that goes in the
// same settling, which is removed with what it was given: a passphrase the
// user typed.
func TestThreeCopiesJoinedElsewhereKeepTheValuesOnlyHere(t *testing.T) {
	for try := range 6 {
		t.Run(fmt.Sprint("try ", try), func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			file := keyFile(t, "zero")
			for _, m := range p.all() {
				_, err := p.vault(m).PutSSHKey(secrets.Item{Name: "id_work"}, file, "zero")
				p.must(err)
			}
			p.round()
			got := p.has(p.laptop)
			if len(got) != 3 {
				t.Skipf("not kept three times: %q", got)
			}
			// The two that go are those of the higher records. All three are
			// named id_work, so they are told apart by ID.
			view, err := p.vault(p.laptop).SyncedView(roster(t, p.laptop).Network, p.laptop.Info.Device)
			p.must(err)
			type named struct{ item, rec string }
			var all []named
			for _, mk := range view.State.Marks {
				all = append(all, named{mk.Item, mk.Record})
			}
			if len(all) != 3 {
				t.Fatalf("marks %v", all)
			}
			slices.SortFunc(all, func(a, b named) int { return strings.Compare(a.rec, b.rec) })
			byID := func(id string) secrets.Export {
				es, err := p.vault(p.laptop).Everything()
				p.must(err)
				at := slices.IndexFunc(es, func(e secrets.Export) bool { return e.ID == id })
				if at < 0 {
					t.Fatalf("no item %s", id)
				}
				return es[at]
			}
			var typed []string
			for i, g := range all[1:] {
				pass := fmt.Sprintf("only the laptop's %d", i)
				typed = append(typed, pass)
				it := byID(g.item)
				_, err := p.vault(p.laptop).PutSSHKey(it.Item, relocked(t, it.Key, it.Value, pass), pass)
				p.must(err)
				h, err := p.vault(p.laptop).History(it.ID)
				p.must(err)
				if _, err := p.vault(p.laptop).PutBack(it.ID, h[0].ID); err != nil {
					t.Fatal(err)
				}
			}
			t.Logf("items by record: %v", all)
			if n, err := p.vault(p.desktop).JoinSameKeys(); err != nil || n != 2 {
				t.Fatalf("joined %d: %v", n, err)
			}
			p.round(p.desktop)
			p.syncPaced(p.laptop)
			p.lookRound()
			for _, m := range p.all() {
				got := p.has(m)
				if len(got) != 1 {
					t.Errorf("%s has %q", m.Info.DeviceName, got)
					continue
				}
				name, _, _ := strings.Cut(got[0], "=")
				kept, _ := p.item(m, name)
				for _, pass := range typed {
					if !slices.ContainsFunc(kept.History, func(e secrets.Earlier) bool { return e.Value == pass }) {
						t.Errorf("%s lost the passphrase %q the laptop gave", m.Info.DeviceName, pass)
					}
				}
			}
		})
	}
}

// A settling with 1,000 items of 50 earlier values each. One settling sends
// 2 MiB of new values at most (row 44), so this settles and syncs until
// nothing more goes, and measures each step, the files and the hub's store.
// Run with KAKEL_REVIEW_SPEED=1, as it takes a while.
func TestSpeedOf1000ItemsWith50EarlierValues(t *testing.T) {
	if os.Getenv("KAKEL_REVIEW_SPEED") == "" {
		t.Skip("KAKEL_REVIEW_SPEED isn't set")
	}
	const items, earlier = 1000, 50
	p := newSecretsPlay(t)
	p.letInAll()
	v := p.vault(p.laptop)
	var in []secrets.Export
	for i := range items {
		in = append(in, secrets.Export{Item: secrets.Item{Name: fmt.Sprintf("item %04d", i), Kind: secrets.Password, User: "robin"},
			Value: fmt.Sprintf("value of %04d, now", i)})
	}
	if _, err := v.ImportSecrets(in, secrets.KeepBoth); err != nil {
		t.Fatal(err)
	}
	all, err := v.Everything()
	p.must(err)
	at := time.Now().Add(-time.Hour)
	for k := range all {
		for j := range earlier {
			all[k].History = append(all[k].History, secrets.Earlier{ID: fmt.Sprintf("%08x%08x", k, j), At: at.Add(time.Duration(j) * time.Second).UTC().Round(time.Millisecond),
				From: "laptop", Kind: secrets.Password, Name: all[k].Name, User: "robin", Value: fmt.Sprintf("value %d of %04d, some 30 bytes long", j, k)})
		}
	}
	view, err := v.SyncedView(roster(t, p.laptop).Network, p.laptop.Info.Device)
	p.must(err)
	p.must(v.ApplySync(view.Saves, secrets.SyncChange{State: view.State, Put: all}))
	size := func(path string) float64 {
		fi, err := os.Stat(path)
		p.must(err)
		return float64(fi.Size()) / (1 << 20)
	}
	dirSize := func(dir string) float64 {
		var n int64
		_ = filepath.Walk(dir, func(_ string, fi os.FileInfo, err error) error {
			if err == nil && !fi.IsDir() {
				n += fi.Size()
			}
			return nil
		})
		return float64(n) / (1 << 20)
	}
	t.Logf("the vault file with %d earlier values: %.1f MiB", items*earlier, size(p.files[p.laptop].path))

	start := time.Now()
	steps, sent := 0, 0
	for ; steps < 40; steps++ {
		s := time.Now()
		rep := p.settle(p.laptop)
		st := time.Since(s)
		s = time.Now()
		p.syncPaced(p.laptop)
		t.Logf("laptop settling %d: %v, sent %d; its sync %v", steps+1, st, rep.Sent, time.Since(s))
		sent += rep.Sent
		if rep.Sent == 0 {
			break
		}
	}
	t.Logf("the laptop settled in %d settlings and syncs, %v in all, %d records sent", steps+1, time.Since(start), sent)
	s := time.Now()
	idle := p.settle(p.laptop)
	t.Logf("a settling with nothing to do: %v, sent %d", time.Since(s), idle.Sent)
	start = time.Now()
	p.syncPaced(p.desktop)
	first := time.Since(start)
	s = time.Now()
	p.settle(p.desktop)
	t.Logf("the desktop's first sync %v, its first settling %v", first, time.Since(s))
	p.round()
	for _, m := range p.all() {
		if rep := p.settle(m); rep.Sent != 0 {
			t.Errorf("after a round, %s writes %d more", m.Info.DeviceName, rep.Sent)
		}
	}
	n := 0
	for _, it := range p.inFile(p.desktop) {
		n += len(it.History)
	}
	if n != items*earlier {
		t.Errorf("the desktop's file has %d earlier values, not %d", n, items*earlier)
	}
	t.Logf("files: laptop %.1f MiB, desktop %.1f MiB; the laptop's store %.1f MiB, the desktop's %.1f MiB",
		size(p.files[p.laptop].path), size(p.files[p.desktop].path), dirSize(p.laptop.Dir), dirSize(p.desktop.Dir))
	s = time.Now()
	p.change(p.laptop, "item 0001", "an edit")
	t.Logf("one edit, as the file is written whole: %v", time.Since(s))
	s = time.Now()
	rep := p.settle(p.laptop)
	t.Logf("the settling of that edit: %v, sent %d", time.Since(s), rep.Sent)
}

// Row 49 against row 45: a stop at any write of the settling that sends a
// join loses nothing. The key ends once on every computer, with both
// histories, nothing in Recently deleted, and nothing more to write.
func TestAStopAtAnyWriteOfAJoinLosesNothing(t *testing.T) {
	for n := 0; n < 40; n++ {
		p := newSecretsPlay(t)
		p.letInAll()
		twiceOn(p)
		var want []string
		for _, it := range p.inFile(p.laptop) {
			for _, h := range it.History {
				want = append(want, h.Value)
			}
		}
		if k, err := p.vault(p.laptop).JoinSameKeys(); err != nil || k != 1 {
			t.Fatalf("joined %d: %v", k, err)
		}
		stopped := false
		for _, dir := range []string{filepath.Dir(p.laptop.Dir), filepath.Dir(p.files[p.laptop].path)} {
			s, _ := stopAfter(dir, n, nil, func() error {
				_, err := p.laptop.SettleSecrets(p.u(p.laptop), p.vault(p.laptop))
				return err
			})
			stopped = stopped || s
		}
		p.reopen(p.laptop)
		p.lookRound()
		for _, m := range p.all() {
			got := p.inFile(m)
			if len(got) != 1 {
				t.Errorf("stopped at %d, %s has the key %d times", n, m.Info.DeviceName, len(got))
				continue
			}
			for _, w := range want {
				if !slices.ContainsFunc(got[0].History, func(e secrets.Earlier) bool { return e.Value == w }) {
					t.Errorf("stopped at %d, %s lost the earlier value %q", n, m.Info.DeviceName, w)
				}
			}
			if gone, err := m.RecentlyDeleted(p.u(m), p.vault(m)); err != nil || len(gone) != 0 {
				t.Errorf("stopped at %d, %s has %d in Recently deleted: %v", n, m.Info.DeviceName, len(gone), err)
			}
			if rep := p.settle(m); rep.Sent != 0 {
				t.Errorf("stopped at %d, settled, %s writes %d more", n, m.Info.DeviceName, rep.Sent)
			}
		}
		if !stopped {
			break
		}
	}
}

// Row 49 against row 39: the third is away while the laptop joins the two
// copies and then forgets the history of the key that stays, which holds both
// histories now. The third comes back with its copy of the key that went, with
// the history it had: a forgotten value must not come back to it, not even
// for one settling.
func TestAComputerAwayDuringAJoinAndAForgetGetsNothingBack(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	twiceOn(p)
	var forgotten []string
	for _, it := range p.inFile(p.laptop) {
		for _, h := range it.History {
			forgotten = append(forgotten, h.Value)
		}
	}
	if len(forgotten) == 0 {
		t.Fatal("no history")
	}
	// The third goes away.
	if k, err := p.vault(p.laptop).JoinSameKeys(); err != nil || k != 1 {
		t.Fatalf("joined %d: %v", k, err)
	}
	p.round(p.laptop, p.desktop)
	kept := p.inFile(p.laptop)
	if len(kept) != 1 {
		t.Fatalf("the laptop has %d", len(kept))
	}
	p.must(p.vault(p.laptop).ForgetHistory(kept[0].ID))
	p.round(p.laptop, p.desktop)
	// Weeks later, the third is back.
	check := func(when string) {
		for _, m := range p.all() {
			for _, it := range p.inFile(m) {
				for _, h := range it.History {
					if slices.Contains(forgotten, h.Value) {
						t.Errorf("%s: forgotten, %q is in History on %s", when, h.Value, m.Info.DeviceName)
					}
				}
			}
		}
	}
	p.syncPaced(p.third)
	p.settle(p.third)
	check("the third's first settling")
	_, err := p.vault(p.third).JoinSameKeys()
	p.must(err)
	p.lookRound()
	check("at the end")
	for _, m := range p.all() {
		if got := p.inFile(m); len(got) != 1 {
			t.Errorf("%s has the key %d times", m.Info.DeviceName, len(got))
		}
	}
}

// Row 49 against row 38: the desktop forgets the history of the copy that
// goes while the laptop joins the two, each before it has the other's. What
// the desktop forgot must not be in the History of the key that stays.
func TestAForgetOnTheKeyThatGoesWhileAnotherJoins(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	goes, _ := twiceOn(p)
	var gone secrets.Export
	for _, it := range p.inFile(p.desktop) {
		if p.recordOf(p.desktop, it.Name) != "" && it.Name == goes {
			gone = it
		}
	}
	// twiceOn's names may be one: tell by record.
	view, err := p.vault(p.desktop).SyncedView(roster(t, p.desktop).Network, p.desktop.Info.Device)
	p.must(err)
	top := ""
	for _, mk := range view.State.Marks {
		if mk.Record > top {
			top = mk.Record
			for _, it := range p.inFile(p.desktop) {
				if it.ID == mk.Item {
					gone = it
				}
			}
		}
	}
	var forgotten []string
	for _, h := range gone.History {
		forgotten = append(forgotten, h.Value)
	}
	if len(forgotten) == 0 {
		t.Fatal("the copy that goes has no history")
	}
	p.must(p.vault(p.desktop).ForgetHistory(gone.ID))
	p.settle(p.desktop)
	if k, err := p.vault(p.laptop).JoinSameKeys(); err != nil || k != 1 {
		t.Fatalf("joined %d: %v", k, err)
	}
	p.settle(p.laptop)
	p.lookRound()
	for _, m := range p.all() {
		for _, it := range p.inFile(m) {
			for _, h := range it.History {
				// The other copy may hold the same earlier value under its
				// own ID (both were "zero" once): only the IDs forgotten
				// count.
				if slices.ContainsFunc(gone.History, func(g secrets.Earlier) bool { return g.ID == h.ID }) {
					t.Errorf("forgotten, %q (%s) is in History on %s", h.Value, h.ID, m.Info.DeviceName)
				}
			}
		}
		if got := p.inFile(m); len(got) != 1 {
			t.Errorf("%s has the key %d times", m.Info.DeviceName, len(got))
		}
	}
}

// Row 49 against row 42: the desktop keeps the copy that stays on this
// computer only (the others keep theirs), and writes a note in it; the laptop
// then joins the two. The desktop gave its copy of the other a passphrase and
// put the first back, not sent yet. It has the join, and no key in its vault
// file to carry that copy's earlier values to, as the one that stays is kept
// here: they go to the item kept here (placeJoined). The network settles
// after the one join, with nothing more written; the desktop loses no
// earlier value, and nothing of the item kept here leaves it.
func TestAJoinWhereTheKeyThatStaysIsKeptHereSettles(t *testing.T) {
	// Whether it goes round again turns on the random ID of each record
	// made, so a few tries.
	for try := range 6 {
		t.Run(fmt.Sprint("try ", try), func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			twiceOn(p)
			view, err := p.vault(p.desktop).SyncedView(roster(t, p.desktop).Network, p.desktop.Info.Device)
			p.must(err)
			low := ""
			var stays string
			for _, mk := range view.State.Marks {
				if low == "" || mk.Record < low {
					low, stays = mk.Record, mk.Item
				}
			}
			var goes string
			for _, mk := range view.State.Marks {
				if mk.Item != stays {
					goes = mk.Item
				}
			}
			kept, _, err := p.desktop.KeepSecretHere(p.u(p.desktop), p.vault(p.desktop), stays, true)
			p.must(err)
			p.round()
			byID := func(id string) secrets.Export {
				es, err := p.vault(p.desktop).Everything()
				p.must(err)
				at := slices.IndexFunc(es, func(e secrets.Export) bool { return e.ID == id })
				if at < 0 {
					t.Fatalf("no item %s", id)
				}
				return es[at]
			}
			k := byID(kept)
			k.Notes = "kept only here"
			_, err = p.vault(p.desktop).PutSSHKey(k.Item, k.Key, k.Value)
			p.must(err)
			g := byID(goes)
			_, err = p.vault(p.desktop).PutSSHKey(g.Item, relocked(t, g.Key, g.Value, "the desktop's own"), "the desktop's own")
			p.must(err)
			h, err := p.vault(p.desktop).History(goes)
			p.must(err)
			_, err = p.vault(p.desktop).PutBack(goes, h[0].ID)
			p.must(err)
			if k, err := p.vault(p.laptop).JoinSameKeys(); err != nil || k != 1 {
				t.Fatalf("joined %d: %v", k, err)
			}
			p.round(p.laptop)
			p.syncPaced(p.desktop)
			records := func(m *Member) int {
				held, err := m.Store.RecordsOf("secret")
				p.must(err)
				n := 0
				for _, sl := range held {
					if v := heldOf(t, p, m, sl.ID).ver; !v.Gone && !v.Page() {
						n++
					}
				}
				return n
			}
			for r := range 4 {
				p.lookRound()
				t.Logf("after look round %d: laptop %q, desktop %q (in its file %d), third %q; live records on the laptop %d",
					r, p.has(p.laptop), p.has(p.desktop), len(p.inFile(p.desktop)), p.has(p.third), records(p.laptop))
			}
			for _, m := range p.all() {
				rep := p.settle(m)
				_, err := p.vault(m).JoinSameKeys()
				p.must(err)
				if rep.Sent != 0 {
					t.Errorf("settled, %s writes %d more", m.Info.DeviceName, rep.Sent)
				}
			}
			if n := records(p.laptop); n != 1 {
				t.Errorf("the laptop holds %d live records of the one key", n)
			}
			k = byID(kept)
			if !slices.ContainsFunc(k.History, func(e secrets.Earlier) bool { return e.Value == "the desktop's own" }) {
				t.Errorf("the desktop lost the passphrase it gave its copy: the item kept here has %d earlier values", len(k.History))
			}
			if got := p.inFile(p.desktop); len(got) != 0 {
				t.Errorf("the desktop's vault file has %d items, beside the one kept here", len(got))
			}
			for _, m := range []*Member{p.laptop, p.third} {
				es, err := p.vault(m).Everything()
				p.must(err)
				for _, e := range es {
					if e.Notes == "kept only here" || slices.ContainsFunc(e.History, func(h secrets.Earlier) bool {
						return h.Notes == "kept only here" || h.Value == "the desktop's own"
					}) {
						t.Errorf("what the desktop keeps only here is on %s", m.Info.DeviceName)
					}
				}
			}
		})
	}
}

// Row 49 against rows 42 and 43: the desktop keeps the copy that stays on
// this computer only and then removes it there; the others keep theirs. The
// desktop gave its copy of the other a passphrase and put the first back, not
// sent yet, and the laptop joins the two. The copy goes with the key the user
// removed here, and its earlier values go where that key's do: in the record
// the others keep, so none is lost, and Restore on the desktop brings the key
// back with them. Nothing goes round as a record made again and joined again,
// and the desktop keeps nothing on this computer only that the user didn't
// keep.
func TestAJoinWhereTheKeyThatStaysWasRemovedHereSettles(t *testing.T) {
	for try := range 4 {
		t.Run(fmt.Sprint("try ", try), func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			twiceOn(p)
			view, err := p.vault(p.desktop).SyncedView(roster(t, p.desktop).Network, p.desktop.Info.Device)
			p.must(err)
			low := ""
			var stays, goes string
			for _, mk := range view.State.Marks {
				if low == "" || mk.Record < low {
					low, stays = mk.Record, mk.Item
				}
			}
			for _, mk := range view.State.Marks {
				if mk.Item != stays {
					goes = mk.Item
				}
			}
			kept, _, err := p.desktop.KeepSecretHere(p.u(p.desktop), p.vault(p.desktop), stays, true)
			p.must(err)
			_, err = p.desktop.RemoveSecret(p.u(p.desktop), p.vault(p.desktop), kept)
			p.must(err)
			p.round()
			es, err := p.vault(p.desktop).Everything()
			p.must(err)
			g := es[slices.IndexFunc(es, func(e secrets.Export) bool { return e.ID == goes })]
			_, err = p.vault(p.desktop).PutSSHKey(g.Item, relocked(t, g.Key, g.Value, "the desktop's own"), "the desktop's own")
			p.must(err)
			h, err := p.vault(p.desktop).History(goes)
			p.must(err)
			_, err = p.vault(p.desktop).PutBack(goes, h[0].ID)
			p.must(err)
			if k, err := p.vault(p.laptop).JoinSameKeys(); err != nil || k != 1 {
				t.Fatalf("joined %d: %v", k, err)
			}
			p.round(p.laptop)
			p.syncPaced(p.desktop)
			for range 4 {
				p.lookRound()
			}
			for _, m := range p.all() {
				rep := p.settle(m)
				_, err := p.vault(m).JoinSameKeys()
				p.must(err)
				if rep.Sent != 0 {
					t.Errorf("settled, %s writes %d more", m.Info.DeviceName, rep.Sent)
				}
			}
			own := func(e secrets.Export) bool {
				return slices.ContainsFunc(e.History, func(h secrets.Earlier) bool { return h.Value == "the desktop's own" })
			}
			for _, m := range []*Member{p.laptop, p.third} {
				got := p.inFile(m)
				if len(got) != 1 {
					t.Errorf("%s has the key %d times", m.Info.DeviceName, len(got))
				} else if !own(got[0]) {
					t.Errorf("the passphrase the desktop gave its copy isn't in the History of the key %s keeps", m.Info.DeviceName)
				}
			}
			es, err = p.vault(p.desktop).Everything()
			p.must(err)
			if len(es) != 0 {
				t.Errorf("the desktop removed the key here, and has %d items", len(es))
			}
			gone, err := p.desktop.RecentlyDeleted(p.u(p.desktop), p.vault(p.desktop))
			p.must(err)
			if len(gone) != 1 {
				t.Fatalf("the desktop has %d in Recently deleted", len(gone))
			}
			if _, err := p.desktop.RestoreSecret(p.u(p.desktop), p.vault(p.desktop), gone[0].Record); err != nil {
				t.Fatal(err)
			}
			p.lookRound()
			if got := p.inFile(p.desktop); len(got) != 1 || !own(got[0]) {
				t.Errorf("restored, the desktop has %d keys, without the passphrase it gave its copy", len(got))
			}
		})
	}
}

// Row 49 against row 7: the key is kept twice. On the desktop, the user
// removes one copy, the one of the lower record, to keep the other; the
// laptop joins the two at the same time, each before it has the other's. The
// user removed one of two: the key must still be in the vault, not only in
// Recently deleted.
func TestRemovingOneCopyWhileAnotherJoinsKeepsTheKey(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	twiceOn(p)
	view, err := p.vault(p.desktop).SyncedView(roster(t, p.desktop).Network, p.desktop.Info.Device)
	p.must(err)
	low := ""
	var stays string
	for _, mk := range view.State.Marks {
		if low == "" || mk.Record < low {
			low, stays = mk.Record, mk.Item
		}
	}
	if _, err := p.desktop.RemoveSecret(p.u(p.desktop), p.vault(p.desktop), stays); err != nil {
		t.Fatal(err)
	}
	p.settle(p.desktop)
	if k, err := p.vault(p.laptop).JoinSameKeys(); err != nil || k != 1 {
		t.Fatalf("joined %d: %v", k, err)
	}
	p.settle(p.laptop)
	p.lookRound()
	for _, m := range p.all() {
		gone, err := m.RecentlyDeleted(p.u(m), p.vault(m))
		p.must(err)
		if got := p.inFile(m); len(got) != 1 {
			t.Errorf("%s has the key %d times in its vault, %d in Recently deleted", m.Info.DeviceName, len(got), len(gone))
		}
	}
}

// Row 49 against row 41: a join, then Remove of the key that stays, then
// Restore: the key is back once, with the earlier values of both copies.
func TestAJoinThenRemoveAndRestoreKeepsBothHistories(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	twiceOn(p)
	var want []string
	for _, it := range p.inFile(p.laptop) {
		for _, h := range it.History {
			want = append(want, h.Value)
		}
	}
	p.lookRound()
	kept := p.inFile(p.laptop)
	if len(kept) != 1 {
		t.Fatalf("the laptop has %d", len(kept))
	}
	id := p.recordOf(p.laptop, kept[0].Name)
	if _, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), kept[0].ID); err != nil {
		t.Fatal(err)
	}
	p.lookRound()
	gone, err := p.desktop.RecentlyDeleted(p.u(p.desktop), p.vault(p.desktop))
	p.must(err)
	if len(gone) != 1 {
		t.Errorf("the desktop has %d in Recently deleted", len(gone))
	}
	if _, err := p.desktop.RestoreSecret(p.u(p.desktop), p.vault(p.desktop), id); err != nil {
		t.Fatal(err)
	}
	p.lookRound()
	for _, m := range p.all() {
		got := p.inFile(m)
		if len(got) != 1 {
			t.Errorf("%s has the key %d times", m.Info.DeviceName, len(got))
			continue
		}
		for _, w := range want {
			if !slices.ContainsFunc(got[0].History, func(e secrets.Earlier) bool { return e.Value == w }) {
				t.Errorf("%s lost the earlier value %q", m.Info.DeviceName, w)
			}
		}
	}
}

// Row 49 with two computers that share one vault file: the key is kept twice,
// and each of the two joins in turn. One key is left on every computer,
// nothing in Recently deleted, and nothing more is written.
func TestAJoinOnASharedFileSettles(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	shareFile(p, p.laptop, p.desktop)
	file := keyFile(t, "zero")
	for _, m := range []*Member{p.laptop, p.third} {
		_, err := p.vault(m).PutSSHKey(secrets.Item{Name: "id_work"}, file, "zero")
		p.must(err)
	}
	p.turns(1, true)
	p.round(p.third)
	p.turns(1, true)
	if got := p.inFile(p.third); len(got) != 2 {
		t.Fatalf("the third has %d", len(got))
	}
	for range 3 {
		for _, m := range []*Member{p.laptop, p.desktop, p.third} {
			p.reopen(m)
			p.syncPaced(m)
			p.settle(m)
			_, err := p.vault(m).JoinSameKeys()
			p.must(err)
			p.round(m)
		}
	}
	for _, m := range p.all() {
		p.reopen(m)
		if got := p.inFile(m); len(got) != 1 {
			t.Errorf("%s has the key %d times", m.Info.DeviceName, len(got))
		}
		if gone, err := m.RecentlyDeleted(p.u(m), p.vault(m)); err != nil || len(gone) != 0 {
			t.Errorf("%s has %d in Recently deleted: %v", m.Info.DeviceName, len(gone), err)
		}
		if rep := p.settle(m); rep.Sent != 0 {
			t.Errorf("settled, %s writes %d more", m.Info.DeviceName, rep.Sent)
		}
	}
}
