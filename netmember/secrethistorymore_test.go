package netmember

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// More of the history in the sync and the files (#517): what a removed
// computer may do, what stays here past the limits, joined SSH keys, an item
// that comes back after its marker, and a record at a page's ID.

// A computer removed from the network (copyLeft: its key, stolen, still
// signs) may add earlier values, but never forget one (row 48). Nor may it
// change one: a page it writes with the ID of an earlier value the others
// hold, and other content, must not replace the value the user typed.
// Of two values with one ID, the one first by its bytes would stay, so a
// forger would pick content that sorts first: a removed computer's values are
// taken only by IDs not known.
func TestARemovedComputerCantChangeAnEarlierValue(t *testing.T) {
	of := network.NewID()
	pid := network.SecretPageID(of, 0)
	dev := network.NewID()
	id := network.EarlierID("t", "kept")
	true_ := network.SecretEarlier{ID: id, At: 1, Item: &network.SecretItem{Kind: "password", Name: "GitHub", Value: "the real one"}}
	forged := network.SecretEarlier{ID: id, At: 1, Item: &network.SecretItem{Kind: "password", Name: "GitHub", Value: "AAA attacker's"}}
	held := network.NewSecretPage(of, 0, []network.SecretEarlier{true_}, dev, "laptop", 5)
	left := network.NewSecretPage(of, 0, []network.SecretEarlier{forged}, dev, "stolen", 6)
	st := &settling{recs: map[string]*secretRec{pid: {
		held: &secretCopy{is: copyOpen, ver: held},
		came: []*secretCopy{{is: copyLeft, ver: left}},
	}}}
	hist, _ := st.takePages()
	if hist[of] == nil || len(hist[of].set) != 1 {
		t.Fatalf("the history is %+v", hist[of])
	}
	if got := hist[of].set[0].Item.Value; got != "the real one" {
		t.Errorf("a removed computer changed the earlier value the user typed to %q", got)
	}
}

// Rows 41 and 44: the history stays while the item is in Recently deleted,
// and comes back with Restore. An earlier value that stayed in this
// computer's vault file, past the limits of the network's history, isn't in
// a page: it waits in the vault's sync state while the item is in Recently
// deleted, and comes back with Restore.
func TestRestoreBringsBackHistoryThatStayedHere(t *testing.T) {
	was := historyBytes
	defer func() { historyBytes = was }()
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	historyBytes = 1
	p.change(p.laptop, "GitHub", "two")
	p.round()
	p.sameHistoryOn("GitHub", []string{"one"}, p.laptop)
	id := p.recordOf(p.laptop, "GitHub")
	it, _ := p.item(p.laptop, "GitHub")
	if _, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), it.ID); err != nil {
		t.Fatal(err)
	}
	p.round()
	historyBytes = was
	if _, err := p.laptop.RestoreSecret(p.u(p.laptop), p.vault(p.laptop), id); err != nil {
		t.Fatal(err)
	}
	p.round()
	p.same([]string{"GitHub=two"}, p.all()...)
	p.sameHistoryOn("GitHub", []string{"one"}, p.laptop)
}

// Settling with 1,000 items of 50 earlier values each.
// It measures the first settling, one with nothing to do, and the vault file's
// size; and checks that nothing more is written once settled. Run with
// KAKEL_REVIEW_SPEED=1, as it takes a while.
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
	fi, err := os.Stat(p.files[p.laptop].path)
	p.must(err)
	t.Logf("the vault file with %d earlier values: %.1f MiB", items*earlier, float64(fi.Size())/(1<<20))

	start := time.Now()
	rep := p.settle(p.laptop)
	first := time.Since(start)
	start = time.Now()
	syncOK(t, p.laptop)
	up := time.Since(start)
	start = time.Now()
	again := p.settle(p.laptop)
	idle := time.Since(start)
	start = time.Now()
	syncOK(t, p.desktop)
	p.settle(p.desktop)
	other := time.Since(start)
	fi, _ = os.Stat(p.files[p.laptop].path)
	t.Logf("first settling %v (sent %d), its sync %v, a settling with nothing to do %v (sent %d), the desktop's first %v; the file %.1f MiB",
		first, rep.Sent, up, idle, again.Sent, other, float64(fi.Size())/(1<<20))
	if again.Sent != 0 {
		t.Errorf("settled, the laptop writes %d more", again.Sent)
	}
	if n := len(p.historyValues(p.desktop)); n < 2*items*earlier {
		t.Errorf("the desktop has %d earlier values, in pages and file, not %d", n, 2*items*earlier)
	}
	p.round()
	for _, m := range p.all() {
		if rep := p.settle(m); rep.Sent != 0 {
			t.Errorf("after a round, %s writes %d more", m.Info.DeviceName, rep.Sent)
		}
	}
	start = time.Now()
	p.change(p.laptop, "item 0001", "an edit")
	t.Logf("one edit, as the file is written whole: %v", time.Since(start))
	if idle > 5*time.Second {
		t.Errorf("a settling with nothing to do takes %v", idle)
	}
}

// lookRound is a round as the app looks: each computer settles, then joins
// the SSH keys that are the same (app.secretsLookOff), then syncs.
func (p *secretsPlay) lookRound() {
	p.t.Helper()
	for range 6 {
		for _, m := range p.all() {
			p.settle(m)
			_, err := p.vault(m).JoinSameKeys()
			p.must(err)
			p.syncPaced(m)
		}
	}
}

// Row 49: a forgotten value never comes back, also from "kept twice". Two
// passphrases set apart keep the key twice (row 32); the user sets one
// passphrase on both, and JoinSameKeys keeps one, with both histories. The
// other's record ends as joined, its pages with tombstones alone, so Forget
// History on the key kept holds on every computer.
func TestAForgottenValueOfAJoinedKeyNeverComesBack(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.computers()
	p.putKey(p.laptop, "id_work", "zero")
	p.round()
	p.changeKey(p.laptop, "id_work", "laptop's")
	p.settle(p.laptop)
	p.changeKey(p.desktop, "id_work", "desktop's")
	p.settle(p.desktop)
	p.round()
	var own string
	for _, s := range p.has(p.laptop) {
		if name, _, _ := strings.Cut(s, "="); name != "id_work" {
			own = name
		}
	}
	if own == "" {
		t.Fatalf("not kept twice: %q", p.has(p.laptop))
	}
	stays, _ := p.item(p.laptop, "id_work")
	p.changeKey(p.laptop, own, "secret only I had")
	p.round()
	p.changeKey(p.laptop, own, stays.Value)
	p.lookRound()
	keys := func(m *Member) []string {
		var out []string
		for _, it := range p.inFile(m) {
			out = append(out, it.Name)
		}
		return out
	}
	t.Logf("after the looks, the laptop has %q, the desktop %q", keys(p.laptop), keys(p.desktop))
	var kept secrets.Export
	for _, it := range p.inFile(p.laptop) {
		if slices.ContainsFunc(it.History, func(h secrets.Earlier) bool { return h.Value == "secret only I had" }) {
			kept = it
		}
	}
	if kept.ID == "" {
		t.Fatalf("no key holds the history of both")
	}
	p.must(p.vault(p.laptop).ForgetHistory(kept.ID))
	p.lookRound()
	for _, m := range p.all() {
		for _, it := range p.inFile(m) {
			for _, h := range it.History {
				if h.Value == "secret only I had" || h.Value == "laptop's" || h.Value == "zero" {
					t.Errorf("forgotten, %q is back in History of %s on %s", h.Value, it.Name, m.Info.DeviceName)
				}
			}
		}
	}
	t.Logf("at the end, the laptop has %q, the desktop %q", keys(p.laptop), keys(p.desktop))
	for _, m := range p.all() {
		if rep := p.settle(m); rep.Sent != 0 {
			t.Errorf("settled, %s writes %d more", m.Info.DeviceName, rep.Sent)
		}
	}
}

// Row 49: two passphrases set apart keep an SSH key twice (row 32); the user
// then sets one passphrase on both, and the app joins them after each
// settling (JoinSameKeys). The join is sent as such: each computer ends with
// the key once, and the one that went is in nobody's Recently deleted.
func TestJoinedSSHKeysEndAsOne(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.putKey(p.laptop, "id_work", "zero")
	p.round()
	p.changeKey(p.laptop, "id_work", "laptop's")
	p.settle(p.laptop)
	p.changeKey(p.desktop, "id_work", "desktop's")
	p.settle(p.desktop)
	p.round()
	var own string
	for _, s := range p.has(p.laptop) {
		if name, _, _ := strings.Cut(s, "="); name != "id_work" {
			own = name
		}
	}
	stays, _ := p.item(p.laptop, "id_work")
	p.changeKey(p.laptop, own, stays.Value)
	for range 3 {
		p.lookRound()
		// A settling with no joining after it: the app's syncer settles
		// too, as a sync brings what others wrote.
		for _, m := range p.all() {
			p.settle(m)
		}
	}
	for _, m := range p.all() {
		if got := p.has(m); len(got) != 1 {
			t.Errorf("%s has the key %d times: %q", m.Info.DeviceName, len(got), got)
		}
		if gone, err := m.RecentlyDeleted(p.u(m), p.vault(m)); err != nil || len(gone) != 0 {
			t.Errorf("%s has %d in Recently deleted: %v", m.Info.DeviceName, len(gone), err)
		}
	}
}

// twiceOn keeps the SSH key id_work twice on every computer, the same key with
// the same passphrase: two passphrases set apart (row 32), and then the
// laptop gives its copy the other's. It says the names of the two: the one
// the join takes away, of the higher record, and the one that stays.
func twiceOn(p *secretsPlay) (goes, stays string) {
	p.t.Helper()
	p.putKey(p.laptop, "id_work", "zero")
	p.round()
	p.changeKey(p.laptop, "id_work", "laptop's")
	p.settle(p.laptop)
	p.changeKey(p.desktop, "id_work", "desktop's")
	p.settle(p.desktop)
	p.round()
	var own string
	for _, s := range p.has(p.laptop) {
		if name, _, _ := strings.Cut(s, "="); name != "id_work" {
			own = name
		}
	}
	first, _ := p.item(p.laptop, "id_work")
	p.changeKey(p.laptop, own, first.Value)
	p.round()
	for _, m := range p.all() {
		if got := p.has(m); len(got) != 2 {
			p.t.Fatalf("%s has %q", m.Info.DeviceName, got)
		}
	}
	goes, stays = own, "id_work"
	if p.recordOf(p.laptop, own) < p.recordOf(p.laptop, "id_work") {
		goes, stays = stays, goes
	}
	return goes, stays
}

// Row 49 against rows 8 and 9: an edit made apart on the key that went in a
// join isn't lost. It comes back, as from a removal, and is joined again,
// its notes with the other's.
func TestAnEditApartOnAJoinedKeyIsKept(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	goes, _ := twiceOn(p)
	// The desktop, away, writes a note on the copy that goes; the laptop
	// joins.
	copyOn, _ := p.item(p.desktop, goes)
	copyOn.Notes = "the desktop's note"
	_, err := p.vault(p.desktop).PutSSHKey(copyOn.Item, copyOn.Key, copyOn.Value)
	p.must(err)
	p.settle(p.desktop)
	if n, err := p.vault(p.laptop).JoinSameKeys(); err != nil || n != 1 {
		t.Fatalf("joined %d: %v", n, err)
	}
	p.round(p.laptop, p.third)
	p.lookRound()
	// One key is left, with the note. Its name is either's: where the
	// desktop joined too, with the note, before it had the laptop's join,
	// the two joins are row 6, and joined again.
	for _, m := range p.all() {
		got := p.has(m)
		name, _, _ := strings.Cut(strings.Join(got, ""), "=")
		it, ok := p.item(m, name)
		if len(got) != 1 || !ok || !strings.Contains(it.Notes, "the desktop's note") {
			t.Errorf("%s has %q, the key's notes %q", m.Info.DeviceName, got, it.Notes)
		}
	}
}

// Row 49: two computers that join the same keys at once, each before it has
// the other's join, make one version of it: nothing is kept twice, and the
// record of the one that went ends the same on both.
func TestTwoThatJoinAtOnceMakeOneVersion(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	goes, stays := twiceOn(p)
	gone := p.recordOf(p.laptop, goes)
	for _, m := range []*Member{p.laptop, p.desktop} {
		if n, err := p.vault(m).JoinSameKeys(); err != nil || n != 1 {
			t.Fatalf("%s joined %d: %v", m.Info.DeviceName, n, err)
		}
		p.settle(m)
	}
	a, b := heldOf(t, p, p.laptop, gone).ver, heldOf(t, p, p.desktop, gone).ver
	if a.V != b.V || !a.Joined || a.Item != nil || p.recordOf(p.laptop, stays) == gone {
		t.Fatalf("the laptop's join is %s (joined %v), the desktop's %s", a.V, a.Joined, b.V)
	}
	p.round()
	for _, m := range p.all() {
		if got := p.has(m); len(got) != 1 || !strings.HasPrefix(got[0], stays+"=") {
			t.Errorf("%s has %q", m.Info.DeviceName, got)
		}
		if v := heldOf(t, p, m, gone).ver; v.V != a.V {
			t.Errorf("%s ends the joined record at %s, not %s", m.Info.DeviceName, v.V, a.V)
		}
	}
}

// Rows 42 and 38: Forget History on an item kept on this computer only clears
// what it had from before it was kept on the others too, by ID, as the
// question says; those made while it was kept never left.
func TestAForgettingOnAKeptItemReachesTheOthers(t *testing.T) {
	for _, removed := range []bool{false, true} {
		t.Run(fmt.Sprint("then removed ", removed), func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			gh := p.put(p.laptop, "GitHub", "one")
			p.round()
			p.change(p.laptop, "GitHub", "two")
			p.round()
			p.sameHistoryOn("GitHub", []string{"one"}, p.desktop, p.third)
			to, _, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
			p.must(err)
			p.change(p.laptop, "GitHub", "kept")
			p.must(p.vault(p.laptop).ForgetHistory(to))
			if removed {
				// Removed before any settling: what it forgot still goes.
				if _, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), to); err != nil {
					t.Fatal(err)
				}
			}
			p.round()
			p.sameHistoryOn("GitHub", nil, p.desktop, p.third)
			for _, m := range p.all() {
				if slices.Contains(p.historyValues(m), "one") {
					t.Errorf("%s still has the forgotten value", m.Info.DeviceName)
				}
			}
		})
	}
}

// Row 36: a record whose pages wait for a key waits with them, so it never
// goes out ahead of the values it replaced: a page held only as a copy that
// waits, at one of its pages' IDs, or a page taken with a copy that waits.
func TestARecordWaitsWithItsPages(t *testing.T) {
	r, other := network.NewID(), network.NewID()
	st := &settling{recs: map[string]*secretRec{
		network.SecretPageID(r, 0): {held: &secretCopy{is: copyWaits}},
	}}
	if w := st.pagesWait(map[string]*histOf{}, []string{r, other}); !w[r] || w[other] {
		t.Errorf("a page that waits at the ID of the first page: %v", w)
	}
	hist := map[string]*histOf{other: {pages: map[int]*pageRec{}, waits: true}}
	if w := st.pagesWait(hist, []string{other}); !w[other] {
		t.Errorf("a page taken with a copy that waits: %v", w)
	}
}

// earlierN is n earlier values of about size bytes each, at times from 1.
func earlierN(n, size int) []secrets.Earlier {
	var out []secrets.Earlier
	for i := range n {
		out = append(out, secrets.Earlier{ID: fmt.Sprintf("%016x", i+1), At: time.UnixMilli(int64(i + 1)).UTC(), Kind: secrets.Password,
			Name: "GitHub", Value: strings.Repeat("v", size)})
	}
	return out
}

// Row 44: the limits count what the pages hold, as a settling adds to them:
// pages that one settling fills count against the most pages, and pages
// written empty, of items gone for good, count for nothing.
func TestTheLimitsCountWhatThePagesHold(t *testing.T) {
	wasPages, wasStep := historyPages, historyStep
	defer func() { historyPages, historyStep = wasPages, wasStep }()
	historyPages, historyStep = 1, 64<<20
	id := network.NewID()
	st := &settling{final: map[string]network.SecretVersion{id: {V: network.NewID()}}, now: 5}
	// Three pages' worth, of which one may go.
	items := map[string]secrets.Export{id: {History: earlierN(3000, 100)}}
	// Emptied pages of items gone for good, which hold nothing.
	hist := map[string]*histOf{}
	for range 4 {
		gone := network.NewID()
		hist[gone] = &histOf{pages: map[int]*pageRec{0: {}}}
	}
	plan := st.planHistory(hist, items, nil, nil, nil, func(string) bool { return false })
	values := slices.DeleteFunc(slices.Clone(plan.sets[id]), func(e network.SecretEarlier) bool { return e.Here || e.Gone })
	if n := len(network.HistoryPages(values)); n != 1 || !plan.here[id] {
		t.Errorf("the values fill %d pages, past the most of 1 (said here: %v)", n, plan.here[id])
	}
	if len(values) == 0 {
		t.Error("pages written empty counted against the limits")
	}
}

// Row 44: a settling adds at most historyStep of new values; the rest wait in
// the file for the next one, and aren't said to stay here.
func TestOneSettlingAddsAStepOfNewValues(t *testing.T) {
	was := historyStep
	defer func() { historyStep = was }()
	historyStep = 1000
	id := network.NewID()
	st := &settling{final: map[string]network.SecretVersion{id: {V: network.NewID()}}, now: 5}
	items := map[string]secrets.Export{id: {History: earlierN(30, 100)}}
	plan := st.planHistory(map[string]*histOf{}, items, nil, nil, nil, func(string) bool { return false })
	if n := len(plan.sets[id]); n == 0 || n >= 30 || plan.here[id] {
		t.Errorf("one settling took %d of 30 (said here: %v)", n, plan.here[id])
	}
	got, _ := historyFor(plan, id, items[id], true)
	if len(got) != 30 {
		t.Errorf("the file keeps %d of 30", len(got))
	}
}

// Rows 44 and 38: Forget History clears the history on every computer, also
// an earlier value that stayed in another computer's vault file, past the
// limits: its ID went alone (network.StaysHere), so the tombstone reaches it,
// and it doesn't go once there is room.
func TestForgetReachesAValueThatStayedHere(t *testing.T) {
	was := historyBytes
	defer func() { historyBytes = was }()
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	historyBytes = 1
	p.change(p.laptop, "GitHub", "two")
	p.round()
	p.sameHistoryOn("GitHub", []string{"one"}, p.laptop)
	it, _ := p.item(p.desktop, "GitHub")
	p.must(p.vault(p.desktop).ForgetHistory(it.ID))
	p.round()
	historyBytes = was
	p.round()
	p.sameHistoryOn("GitHub", nil, p.all()...)
}

// Row 48: a record at the ID of page 0 of R that isn't a page, as an item a
// member wrote there, doesn't keep R's history from being written: only one
// whose copies all wait for a key holds it, until the key comes.
func TestARecordAtAPageIDDoesntStopTheHistory(t *testing.T) {
	of := network.NewID()
	pid := network.SecretPageID(of, 0)
	item := network.SecretVersion{V: network.NewSecretID(), By: network.NewID(), At: 5,
		Item: &network.SecretItem{Kind: "password", Name: "planted", Value: "x"}}
	st := &settling{recs: map[string]*secretRec{pid: {held: &secretCopy{is: copyOpen, ver: item}}}}
	hist, wait := st.takePages()
	if wait || len(hist) != 0 {
		t.Fatalf("taken: %v %v", hist, wait)
	}
	if st.unopened(of, 1) {
		t.Errorf("an item at the ID of page 0 of a record keeps that record's history from being written, for good")
	}
}

// Row 41: a forgotten value never comes back, also from a laptop away for
// months. Forget History, then Remove: after 30 days the marker empties the
// pages of their values, but its tombstones stay. The laptop, away, had
// edited the item: row 13 brings it back, with what its vault file holds of
// the history but what was forgotten.
func TestAForgottenValueDoesntComeBackWithAnItemBroughtBack(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "two")
	p.round()
	p.change(p.laptop, "GitHub", "three")
	p.round()
	p.sameHistoryOn("GitHub", []string{"one", "two"}, p.all()...)
	// The laptop goes away, and edits it there.
	p.change(p.laptop, "GitHub", "laptop's")
	it, _ := p.item(p.desktop, "GitHub")
	p.must(p.vault(p.desktop).ForgetHistory(it.ID))
	p.round(p.desktop, p.third)
	if _, err := p.desktop.RemoveSecret(p.u(p.desktop), p.vault(p.desktop), it.ID); err != nil {
		t.Fatal(err)
	}
	p.round(p.desktop, p.third)
	for week := 0; week <= 6; week++ {
		ahead := time.Duration(week) * 7 * 24 * time.Hour
		undo := SetNow(func() time.Time { return time.Now().Add(ahead) })
		p.round(p.desktop, p.third)
		undo()
	}
	undo := SetNow(func() time.Time { return time.Now().Add(7 * 7 * 24 * time.Hour) })
	defer undo()
	p.round()
	p.round()
	p.same([]string{"GitHub=laptop's"}, p.all()...)
	for _, m := range p.all() {
		for _, v := range p.values(m, "GitHub") {
			if v == "one" || v == "two" {
				t.Errorf("%s has %q back, forgotten before the item was removed", m.Info.DeviceName, v)
			}
		}
	}
}

// Row 49: a key joined on another computer brings the earlier values it has
// only here to the key that stays. The laptop gives its copy a passphrase
// and puts the first back, so the copy is as it was synced, before any of it
// goes out; the desktop joins the two meanwhile. The passphrase the laptop
// gave isn't lost: it is in the History of the key that stays, everywhere.
func TestAJoinElsewhereKeepsTheEarlierValuesOnlyHere(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	file := keyFile(t, "zero")
	for _, m := range []*Member{p.laptop, p.desktop} {
		_, err := p.vault(m).PutSSHKey(secrets.Item{Name: "id_work"}, file, "zero")
		p.must(err)
	}
	p.round()
	if got := p.has(p.laptop); len(got) != 2 {
		t.Fatalf("the laptop has %q", got)
	}
	// The copy that goes is the one of the higher record.
	var goes string
	var top string
	for _, s := range p.has(p.laptop) {
		name, _, _ := strings.Cut(s, "=")
		if r := p.recordOf(p.laptop, name); r > top {
			goes, top = name, r
		}
	}
	p.changeKey(p.laptop, goes, "only the laptop's")
	it, _ := p.item(p.laptop, goes)
	h, err := p.vault(p.laptop).History(it.ID)
	p.must(err)
	if _, err := p.vault(p.laptop).PutBack(it.ID, h[0].ID); err != nil {
		t.Fatal(err)
	}
	if n, err := p.vault(p.desktop).JoinSameKeys(); err != nil || n != 1 {
		t.Fatalf("joined %d: %v", n, err)
	}
	p.round(p.desktop)
	// The laptop has the join before it settles again, as where its
	// settlings stopped since: none of its copy's earlier values is out.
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
		if !slices.ContainsFunc(kept.History, func(e secrets.Earlier) bool { return e.Value == "only the laptop's" }) {
			t.Errorf("%s lost the passphrase the laptop gave: %d earlier values", m.Info.DeviceName, len(kept.History))
		}
	}
}

// Row 38: a stop in an item's first settling, after its pages and before its
// record, leaves pages of a record nobody has; the item becomes a record
// anew. Forget History reaches the values in those pages too, on every
// computer.
func TestForgetReachesPagesAStopLeftWithNoRecord(t *testing.T) {
	dirs := func(p *secretsPlay) []string {
		return []string{filepath.Dir(p.laptop.Dir), filepath.Dir(p.files[p.laptop].path)}
	}
	for n := 0; n < 40; n++ {
		p := newSecretsPlay(t)
		p.letInAll()
		gh := p.put(p.laptop, "GitHub", "one")
		p.change(p.laptop, "GitHub", "two")
		stopped := false
		for _, dir := range dirs(p) {
			s, _ := stopAfter(dir, n, nil, func() error {
				_, err := p.laptop.SettleSecrets(p.u(p.laptop), p.vault(p.laptop))
				return err
			})
			stopped = stopped || s
		}
		p.reopen(p.laptop)
		p.round()
		p.must(p.vault(p.laptop).ForgetHistory(gh.ID))
		p.round()
		p.round()
		for _, m := range p.all() {
			if slices.Contains(p.historyValues(m), "one") {
				t.Errorf("stopped at write %d, %s still holds the forgotten value", n, m.Info.DeviceName)
			}
		}
		if !stopped {
			break
		}
	}
}
