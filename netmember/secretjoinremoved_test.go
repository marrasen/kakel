package netmember

import (
	"slices"
	"testing"

	"github.com/marrasen/kakel/secrets"
)

// Row 49 (a join that names the record it went into) with a computer away, and
// a removal elsewhere.

// onlyHere gives m's copy named name an earlier value that m alone has, not
// sent: a new passphrase, and the one before put back.
func (p *secretsPlay) onlyHere(m *Member, name, value string) {
	p.t.Helper()
	it, ok := p.item(m, name)
	if !ok {
		p.t.Fatalf("%s has no %s", m.Info.DeviceName, name)
	}
	_, err := p.vault(m).PutSSHKey(it.Item, relocked(p.t, it.Key, it.Value, value), value)
	p.must(err)
	h, err := p.vault(m).History(it.ID)
	p.must(err)
	_, err = p.vault(m).PutBack(it.ID, h[0].ID)
	p.must(err)
}

// The desktop is away, with an earlier value of its copy that it alone has.
// The laptop joins the two copies and then the user removes the key there.
// Back, the desktop's copy goes with the key, to Recently deleted, and Restore
// on the desktop brings the key back with that earlier value, to every
// computer.
func TestARemovalAfterAJoinWhileAwayAndRestoreKeepsTheValueOnlyHere(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	goes, stays := twiceOn(p)
	p.onlyHere(p.desktop, goes, "only the desktop's")
	if n, err := p.vault(p.laptop).JoinSameKeys(); err != nil || n != 1 {
		t.Fatalf("joined %d: %v", n, err)
	}
	p.round(p.laptop, p.third)
	id := p.recordOf(p.laptop, stays)
	it, _ := p.item(p.laptop, stays)
	if _, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), it.ID); err != nil {
		t.Fatal(err)
	}
	p.round(p.laptop, p.third)
	p.round(p.desktop)
	p.lookRound()
	if got := p.has(p.desktop); len(got) != 0 {
		t.Fatalf("the user removed the key, and the desktop has %q", got)
	}
	gone, err := p.desktop.RecentlyDeleted(p.u(p.desktop), p.vault(p.desktop))
	p.must(err)
	if len(gone) != 1 {
		t.Fatalf("the desktop has %d in Recently deleted", len(gone))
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
		if !slices.ContainsFunc(got[0].History, func(e secrets.Earlier) bool { return e.Value == "only the desktop's" }) {
			t.Errorf("%s lost the earlier value only the desktop had", m.Info.DeviceName)
		}
	}
}

// The desktop keeps the key that stays on this computer only (the others keep
// theirs), and has an earlier value of its other copy that it alone has. The
// laptop joins the two copies, and then the user removes the key there: the
// desktop's kept key stays, as the user kept it. Back, the desktop's copy is
// joined into the key it keeps, and that earlier value with it, where the user
// sees it: under the kept key's History (row 49: "the item kept here that was
// it, where they stay"), not in a Recently deleted entry of a record the
// desktop keeps on this computer only.
func TestAJoinIntoAKeptKeyRemovedElsewhereKeepsTheValueOnlyHere(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	goes, stays := twiceOn(p)
	kept := p.keep(p.desktop, stays, true)
	p.round()
	p.onlyHere(p.desktop, goes, "only the desktop's")
	if n, err := p.vault(p.laptop).JoinSameKeys(); err != nil || n != 1 {
		t.Fatalf("joined %d: %v", n, err)
	}
	p.round(p.laptop, p.third)
	it, _ := p.item(p.laptop, stays)
	if _, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), it.ID); err != nil {
		t.Fatal(err)
	}
	p.round(p.laptop, p.third)
	p.round(p.desktop)
	p.lookRound()
	es, err := p.vault(p.desktop).Everything()
	p.must(err)
	var here []secrets.Export
	for _, e := range es {
		if e.Here {
			here = append(here, e)
		}
	}
	gone, err := p.desktop.RecentlyDeleted(p.u(p.desktop), p.vault(p.desktop))
	p.must(err)
	t.Logf("the desktop: %d kept here, %d in its file, %d in Recently deleted", len(here), len(p.inFile(p.desktop)), len(gone))
	if len(here) != 1 || here[0].ID != kept {
		t.Fatalf("the desktop keeps %d items on this computer only", len(here))
	}
	if len(p.inFile(p.desktop)) != 0 {
		t.Errorf("the desktop's file has the copy still")
	}
	if !slices.ContainsFunc(here[0].History, func(e secrets.Earlier) bool { return e.Value == "only the desktop's" }) {
		t.Errorf("the desktop's earlier value of its copy isn't under the kept key's History")
	}
	// Where it went instead: Restore of the entry the desktop shows.
	where := func(when string) {
		for _, m := range p.all() {
			view, err := p.vault(m).SyncedView(roster(t, m).Network, m.Info.Device)
			p.must(err)
			inRemoved := slices.ContainsFunc(view.State.Removed, func(r secrets.RemovedHistory) bool {
				return slices.ContainsFunc(r.History, func(e secrets.Earlier) bool { return e.Value == "only the desktop's" })
			})
			es, err := p.vault(m).Everything()
			p.must(err)
			inItems := slices.ContainsFunc(es, func(e secrets.Export) bool {
				return slices.ContainsFunc(e.History, func(h secrets.Earlier) bool { return h.Value == "only the desktop's" })
			})
			t.Logf("%s, %s: in an item's History %v, in its pages %v, kept for a removed item %v", when, m.Info.DeviceName,
				inItems, slices.Contains(p.historyValues(m), "only the desktop's"), inRemoved)
		}
	}
	where("before Restore")
	if len(gone) == 1 {
		if _, err := p.desktop.RestoreSecret(p.u(p.desktop), p.vault(p.desktop), gone[0].Record); err != nil {
			t.Logf("Restore: %v", err)
		}
		p.lookRound()
		where("after Restore")
	}
}
