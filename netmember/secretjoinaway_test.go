package netmember

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// A join while a computer is away, and what the key that stays becomes
// meanwhile (row 49).

// The desktop is away while the laptop joins the two copies of the key, and
// while the user then locks the key that stays with a new passphrase on the
// laptop (say, as the old one leaked). The desktop comes back and has both
// at once: the copy that went is joined, and the key that stays has another
// passphrase by now. Nothing of the copy is only on the desktop: all its
// earlier values went out before. So the copy should go, as it did before
// placeJoined; it is the key that stays, now with its new passphrase.
//
// What happens: no key with the copy's passphrase is left, so placeJoined
// takes it for "not here yet" and keeps it as an item of its own, with no
// mark. The next settling sends it as a new record, and every computer has
// the key twice again: once with the new passphrase, once with the old one
// the user replaced, which no one joins, as the passphrases differ.
func TestAJoinedCopyComesBackWhereTheKeyThatStaysHasANewPassphrase(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	_, stays := twiceOn(p)
	if n, err := p.vault(p.laptop).JoinSameKeys(); err != nil || n != 1 {
		t.Fatalf("joined %d: %v", n, err)
	}
	p.round(p.laptop, p.third)
	p.changeKey(p.laptop, stays, "after the leak")
	p.round(p.laptop, p.third)
	for _, m := range []*Member{p.laptop, p.third} {
		if got := p.has(m); len(got) != 1 {
			t.Fatalf("before the desktop is back, %s has %q", m.Info.DeviceName, got)
		}
	}
	p.round(p.desktop)
	p.lookRound()
	p.round()
	for _, m := range p.all() {
		got := p.has(m)
		if len(got) != 1 {
			t.Errorf("%s has the key %d times: %q", m.Info.DeviceName, len(got), got)
		}
		for _, s := range got {
			if _, v, _ := strings.Cut(s, "="); v != "after the leak" {
				t.Errorf("%s has a key with the passphrase the user replaced: %q", m.Info.DeviceName, s)
			}
		}
	}
}

// The desktop keeps the copy that stays on this computer only, and locks it
// there with a new passphrase. The laptop joins the two copies. The desktop's
// copy that went is the key it keeps, by record (its Kept.Record is the
// record that stays), but placeJoined matches by key and passphrase only, so
// it finds the record, not the item kept here, and keeps the copy on this
// computer only too: a second item "kept on this computer only", which the
// user never asked to keep, the key twice on the desktop, one with the
// passphrase the user replaced.
func TestAJoinWhereTheKeptKeyHasANewPassphraseKeepsASecondOne(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	_, stays := twiceOn(p)
	kept := p.keep(p.desktop, stays, true)
	p.round()
	es, err := p.vault(p.desktop).Everything()
	p.must(err)
	k := es[slices.IndexFunc(es, func(e secrets.Export) bool { return e.ID == kept })]
	_, err = p.vault(p.desktop).PutSSHKey(k.Item, relocked(t, k.Key, k.Value, "the desktop's new"), "the desktop's new")
	p.must(err)
	if n, err := p.vault(p.laptop).JoinSameKeys(); err != nil || n != 1 {
		t.Fatalf("joined %d: %v", n, err)
	}
	p.round(p.laptop)
	p.round(p.desktop)
	p.lookRound()
	es, err = p.vault(p.desktop).Everything()
	p.must(err)
	var here []string
	for _, e := range es {
		if e.Here {
			here = append(here, e.Name+"="+e.Value)
		}
	}
	if len(here) != 1 {
		t.Errorf("the desktop keeps %d items on this computer only, and the user kept one: %q", len(here), here)
	}
}

// The desktop is away while the laptop joins the two copies of the key, and
// while the user then removes the key on the laptop: the one copy the laptop
// shows. The desktop comes back and has both at once: its copy that went is
// joined, and the key that stays is removed. Nothing of the copy is only on
// the desktop. The key should stay removed, in Recently deleted, on every
// computer. What happens: placeJoined finds no key that stays, takes it for
// "not here yet", keeps the copy as an item of its own with no mark, and the
// next settling sends it as a new record: the key the user removed is back
// on every computer.
func TestAKeyRemovedAfterAJoinComesBackFromAComputerAway(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	_, stays := twiceOn(p)
	if n, err := p.vault(p.laptop).JoinSameKeys(); err != nil || n != 1 {
		t.Fatalf("joined %d: %v", n, err)
	}
	p.round(p.laptop, p.third)
	it, _ := p.item(p.laptop, stays)
	if _, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), it.ID); err != nil {
		t.Fatal(err)
	}
	p.round(p.laptop, p.third)
	for _, m := range []*Member{p.laptop, p.third} {
		if got := p.has(m); len(got) != 0 {
			t.Fatalf("before the desktop is back, %s has %q", m.Info.DeviceName, got)
		}
	}
	p.round(p.desktop)
	p.lookRound()
	p.round()
	for _, m := range p.all() {
		if got := p.has(m); len(got) != 0 {
			t.Errorf("the user removed the key, and %s has %q", m.Info.DeviceName, got)
		}
	}
}

// Three copies joined in two steps: the laptop joins the copy of the highest
// record into the middle one, and later the middle one into the lowest, as
// the passphrases became the same one after the other. The desktop is away
// for both, with an earlier value of its copy of the highest that it hadn't
// sent. Back, it follows the joins to the lowest, which has a passphrase its
// copy never had: one key on every computer, with that earlier value.
func TestThreeCopiesJoinedInTwoStepsWhileOneIsAway(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	file := keyFile(t, "zero")
	for i, m := range p.all() {
		pass := fmt.Sprint("pass ", i)
		_, err := p.vault(m).PutSSHKey(secrets.Item{Name: "id_work"}, relocked(t, file, "zero", pass), pass)
		p.must(err)
	}
	p.round()
	p.round()
	recs := func(m *Member) []secrets.SyncMark {
		view, err := p.vault(m).SyncedView(roster(t, m).Network, m.Info.Device)
		p.must(err)
		marks := slices.Clone(view.State.Marks)
		slices.SortFunc(marks, func(a, b secrets.SyncMark) int { return strings.Compare(a.Record, b.Record) })
		return marks
	}
	byID := func(m *Member, id string) secrets.Export {
		es, err := p.vault(m).Everything()
		p.must(err)
		at := slices.IndexFunc(es, func(e secrets.Export) bool { return e.ID == id })
		if at < 0 {
			t.Fatalf("no item %s on %s", id, m.Info.DeviceName)
		}
		return es[at]
	}
	lap := recs(p.laptop)
	if len(lap) != 3 {
		t.Fatalf("the laptop has %d copies", len(lap))
	}
	// The desktop's earlier value of its copy of the highest, not sent.
	for _, mk := range recs(p.desktop) {
		if mk.Record != lap[2].Record {
			continue
		}
		it := byID(p.desktop, mk.Item)
		_, err := p.vault(p.desktop).PutSSHKey(it.Item, relocked(t, it.Key, it.Value, "only the desktop's"), "only the desktop's")
		p.must(err)
		h, err := p.vault(p.desktop).History(it.ID)
		p.must(err)
		_, err = p.vault(p.desktop).PutBack(it.ID, h[0].ID)
		p.must(err)
	}
	// The highest made the same as the middle, and joined into it.
	mid, high := byID(p.laptop, lap[1].Item), byID(p.laptop, lap[2].Item)
	_, err := p.vault(p.laptop).PutSSHKey(high.Item, relocked(t, high.Key, high.Value, mid.Value), mid.Value)
	p.must(err)
	if n, err := p.vault(p.laptop).JoinSameKeys(); err != nil || n != 1 {
		t.Fatalf("joined %d: %v", n, err)
	}
	p.round(p.laptop, p.third)
	// Then the lowest made the same as the middle, and the middle joined.
	low := byID(p.laptop, lap[0].Item)
	_, err = p.vault(p.laptop).PutSSHKey(low.Item, relocked(t, low.Key, low.Value, mid.Value), mid.Value)
	p.must(err)
	if n, err := p.vault(p.laptop).JoinSameKeys(); err != nil || n != 1 {
		t.Fatalf("joined %d: %v", n, err)
	}
	p.round(p.laptop, p.third)
	// The desktop is back.
	p.round(p.desktop)
	p.lookRound()
	p.round()
	for _, m := range p.all() {
		got := p.inFile(m)
		if len(got) != 1 {
			t.Errorf("%s has the key %d times", m.Info.DeviceName, len(got))
			continue
		}
		if got[0].Value != mid.Value {
			t.Errorf("%s has the key with %q, not %q", m.Info.DeviceName, got[0].Value, mid.Value)
		}
		if !slices.ContainsFunc(got[0].History, func(e secrets.Earlier) bool { return e.Value == "only the desktop's" }) {
			t.Errorf("%s lost the earlier value only the desktop had", m.Info.DeviceName)
		}
	}
}

// A chain of joins is followed to its end, and only downwards: a join into a
// record not lower than its own, as a hostile kakel could write, or into
// one not here yet, waits, and a chain can't go round.
func TestJoinedIntoFollowsOnlyDownwards(t *testing.T) {
	id := func(c byte) string { return strings.Repeat(string(c), 32) }
	live := network.SecretVersion{V: id('9'), Item: &network.SecretItem{Kind: "ssh-key", Name: "k"}}
	joined := func(into string) network.SecretVersion {
		return network.SecretVersion{V: id('8'), Gone: true, Joined: true, Into: into}
	}
	removed := network.SecretVersion{V: id('7'), Gone: true, Item: live.Item}
	final := map[string]network.SecretVersion{
		id('1'): live, id('2'): joined(id('1')), id('3'): joined(id('2')),
		id('4'): removed, id('5'): joined(id('4')),
		id('6'): joined(id('7')), id('7'): joined(id('6')),
	}
	for _, c := range []struct {
		from  byte
		to    string
		where joinedWhere
	}{
		{'3', id('1'), joinedLive},
		{'5', id('4'), joinedRemoved},
		{'6', "", joinedWaits},
		{'7', id('6'), joinedWaits}, // 6 is lower, and is joined into 7, higher
	} {
		to, where := joinedInto(id(c.from), final[id(c.from)], final, nil)
		if where != c.where || (c.where != joinedWaits && to != c.to) {
			t.Errorf("from %c: got %s %d, want %s %d", c.from, to, where, c.to, c.where)
		}
	}
	if _, where := joinedInto(id('3'), joined(id('a')), final, nil); where != joinedWaits {
		t.Error("joined into a record not held here, it doesn't wait")
	}
	if err := (network.SecretVersion{V: id('8'), Gone: true, Joined: true, By: id('b'), At: 1}).Check(); err == nil {
		t.Error("a join that names no record is taken")
	}
}
