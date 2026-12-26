package netmember

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// The rows of review/secrets-versions.md on earlier values (#517) that need
// kakels, a hub and vault files.

// history is the earlier values of the item named name in m's vault, newest
// first, each as "value@computer".
func (p *secretsPlay) history(m *Member, name string) []string {
	p.t.Helper()
	it, ok := p.item(m, name)
	if !ok {
		p.t.Fatalf("%s has no %s", m.Info.DeviceName, name)
	}
	h, err := p.vault(m).History(it.ID)
	p.must(err)
	var out []string
	for _, e := range h {
		out = append(out, e.Value+"@"+e.From)
	}
	return out
}

// values is the earlier values of name in m's vault, sorted, as "value".
func (p *secretsPlay) values(m *Member, name string) []string {
	p.t.Helper()
	var out []string
	for _, e := range p.history(m, name) {
		out = append(out, e[:strings.LastIndex(e, "@")])
	}
	slices.Sort(out)
	return out
}

// sameHistoryOn checks that name has the earlier values want, sorted, on each
// of ms.
func (p *secretsPlay) sameHistoryOn(name string, want []string, ms ...*Member) {
	p.t.Helper()
	slices.Sort(want)
	for _, m := range ms {
		if got := p.values(m, name); !slices.Equal(got, want) {
			p.t.Errorf("%s has %s's earlier values %q, not %q", m.Info.DeviceName, name, got, want)
		}
	}
}

// computers names each computer's vault after it, as the app does.
func (p *secretsPlay) computers() {
	for _, m := range p.all() {
		p.vault(m).SetComputer(m.Info.DeviceName)
	}
}

// Row 36: the earlier values go to the others, and nothing more goes up as
// each settles again.
func TestHistoryGoesToTheOthers(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.computers()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "two")
	p.round()
	p.change(p.desktop, "GitHub", "three")
	p.round()
	p.same([]string{"GitHub=three"}, p.all()...)
	p.sameHistoryOn("GitHub", []string{"one", "two"}, p.all()...)
	if got := p.history(p.third, "GitHub"); !slices.Equal(got, []string{"two@desktop", "one@laptop"}) {
		t.Errorf("the third has %q", got)
	}
	for _, m := range p.all() {
		if rep := p.settle(m); !reflect.DeepEqual(rep, SecretsReport{Records: rep.Records}) {
			t.Errorf("%s settles again: %+v", m.Info.DeviceName, rep)
		}
	}
	// A page is a record of its own, and the item's record holds none.
	id := p.recordOf(p.laptop, "GitHub")
	if c := heldOf(t, p, p.laptop, id); len(c.ver.History) != 0 {
		t.Errorf("the item's record holds %d earlier values", len(c.ver.History))
	}
	page := heldOf(t, p, p.laptop, network.SecretPageID(id, 0))
	if !page.ver.Page() || page.ver.Of != id || len(page.ver.History) != 2 {
		t.Errorf("the page is %+v", page.ver)
	}
}

// Row 37: changes made apart, and a forgetting, settle to the same history
// on every computer, whatever order they settle and sync in.
func TestHistoryEndsTheSameInAnyOrder(t *testing.T) {
	var want []string
	for _, order := range [][]int{{0, 1, 2}, {2, 1, 0}, {1, 2, 0}} {
		p := newSecretsPlay(t)
		p.letInAll()
		p.put(p.laptop, "GitHub", "one")
		p.put(p.laptop, "Mail", "m1")
		p.round()
		p.change(p.laptop, "GitHub", "two")
		p.change(p.laptop, "Mail", "m2")
		p.round()
		// Apart: an edit on each of two, and a forgetting on the third.
		p.change(p.laptop, "GitHub", "laptop's")
		p.change(p.desktop, "Mail", "desktop's")
		it, _ := p.item(p.third, "GitHub")
		p.must(p.vault(p.third).ForgetHistory(it.ID))
		ms := p.all()
		for _, at := range order {
			p.settle(ms[at])
			syncOK(t, ms[at])
		}
		p.round()
		p.round()
		end := func(m *Member) []string {
			var out []string
			for _, name := range []string{"GitHub", "Mail"} {
				it, _ := p.item(m, name)
				out = append(out, name+"="+it.Value+" "+strings.Join(p.values(m, name), ","))
			}
			return out
		}
		got := end(p.laptop)
		for _, m := range ms[1:] {
			if e := end(m); !slices.Equal(e, got) {
				t.Errorf("in the order %v, %s ends %q, the laptop %q", order, m.Info.DeviceName, e, got)
			}
		}
		if want == nil {
			want = got
		} else if !slices.Equal(got, want) {
			t.Errorf("in the order %v they end %q, not %q", order, got, want)
		}
	}
	if w := []string{"GitHub=laptop's two", "Mail=desktop's m1,m2"}; !slices.Equal(want, w) {
		t.Errorf("they end %q, not %q", want, w)
	}
}

// Row 38: Forget History clears it here and on the others.
func TestForgetHistoryClearsItEverywhere(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "two")
	p.change(p.laptop, "GitHub", "three")
	p.round()
	p.sameHistoryOn("GitHub", []string{"one", "two"}, p.all()...)
	it, _ := p.item(p.desktop, "GitHub")
	p.must(p.vault(p.desktop).ForgetHistory(it.ID))
	p.round()
	p.sameHistoryOn("GitHub", nil, p.all()...)
	p.same([]string{"GitHub=three"}, p.all()...)
	// None of the pages holds a value any more.
	id := p.recordOf(p.third, "GitHub")
	page := heldOf(t, p, p.third, network.SecretPageID(id, 0))
	for _, e := range page.ver.History {
		if !e.Gone {
			t.Errorf("a page still holds an earlier value: %+v", e)
		}
	}
}

// Row 34 with syncing: an edit that changes nothing makes no earlier value,
// here or on the others.
func TestASyncedEditThatChangesNothingKeepsNoEarlierValue(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "one")
	p.round()
	p.sameHistoryOn("GitHub", nil, p.all()...)
}

// pageValues are the values of the earlier values in m's pages of every
// history, and in its vault file's histories.
func (p *secretsPlay) historyValues(m *Member) []string {
	p.t.Helper()
	var out []string
	held, err := m.Store.RecordsOf(network.KindSecret)
	p.must(err)
	for _, sl := range held {
		c := heldOf(p.t, p, m, sl.ID)
		for _, e := range c.ver.History {
			if e.Item != nil {
				out = append(out, e.Item.Value)
			}
		}
	}
	all, err := p.vault(m).Everything()
	p.must(err)
	for _, it := range all {
		if it.Here {
			continue
		}
		for _, e := range it.History {
			out = append(out, e.Value)
		}
	}
	return out
}

// Row 38: a computer off as History is forgotten, and one locked, forget it
// as they come back.
func TestForgetHistoryReachesAComputerThatWasOff(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "two")
	p.round()
	p.sameHistoryOn("GitHub", []string{"one"}, p.all()...)
	// The third is off, and the desktop locked: it syncs, and settles
	// nothing.
	it, _ := p.item(p.laptop, "GitHub")
	p.must(p.vault(p.laptop).ForgetHistory(it.ID))
	p.round(p.laptop)
	syncOK(t, p.desktop)
	p.sameHistoryOn("GitHub", []string{"one"}, p.desktop, p.third)
	// Unlocked, and on again.
	p.round()
	p.sameHistoryOn("GitHub", nil, p.all()...)
	for _, m := range p.all() {
		if slices.Contains(p.historyValues(m), "one") {
			t.Errorf("%s still holds the forgotten value", m.Info.DeviceName)
		}
	}
}

// Row 39: a copy of a page from before the forgetting, put back on the hub,
// doesn't bring the value back, and is written over.
func TestAForgottenValueNeverComesBack(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "two")
	p.round()
	id := p.recordOf(p.laptop, "GitHub")
	page := network.SecretPageID(id, 0)
	old := heldOf(t, p, p.third, page).ver
	it, _ := p.item(p.desktop, "GitHub")
	p.must(p.vault(p.desktop).ForgetHistory(it.ID))
	p.round()
	p.sameHistoryOn("GitHub", nil, p.all()...)
	// The third's kakel puts the page as it was back, at a revision above
	// the hub's: as a hub put back from a backup, or a laptop away for
	// months that wrote it again.
	ring, err := p.third.SecretsKeys(p.u(p.third))
	p.must(err)
	p.writeRaw(p.third, page, func() (json.RawMessage, error) {
		return network.SealSecret(roster(t, p.third).Network, page, old, ring[0])
	}, false)
	p.round()
	p.sameHistoryOn("GitHub", nil, p.all()...)
	for _, m := range p.all() {
		if slices.Contains(p.historyValues(m), "one") {
			t.Errorf("%s holds the forgotten value again", m.Info.DeviceName)
		}
	}
}

// Row 39: a value replaced on a computer away, apart from the forgetting, is
// kept.
func TestAValueReplacedApartFromTheForgettingIsKept(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "two")
	p.round()
	// The third, away, replaces two.
	p.change(p.third, "GitHub", "three")
	p.settle(p.third)
	// Meanwhile the desktop forgets what it has seen: one.
	it, _ := p.item(p.desktop, "GitHub")
	p.must(p.vault(p.desktop).ForgetHistory(it.ID))
	p.round(p.laptop, p.desktop)
	p.sameHistoryOn("GitHub", nil, p.laptop, p.desktop)
	p.round()
	p.same([]string{"GitHub=three"}, p.all()...)
	p.sameHistoryOn("GitHub", []string{"two"}, p.all()...)
}

// Row 40: two changes made apart are both in History, on every computer. The
// item of its own starts with none.
func TestTwoChangesApartAreBothInHistory(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.computers()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "laptop's")
	p.settle(p.laptop)
	p.change(p.desktop, "GitHub", "desktop's")
	p.settle(p.desktop)
	p.round()
	got := p.has(p.laptop)
	p.same(got, p.all()...)
	if len(got) != 2 {
		t.Fatalf("two changes apart leave %q", got)
	}
	var stays, own string
	for _, s := range got {
		name, value, _ := strings.Cut(s, "=")
		if strings.Contains(name, "(") {
			own = name
		} else {
			stays = value
		}
	}
	other := "laptop's"
	if stays == "laptop's" {
		other = "desktop's"
	}
	p.sameHistoryOn("GitHub", []string{"one", "one", other}, p.all()...)
	p.sameHistoryOn(own, nil, p.all()...)
	for _, m := range p.all() {
		if rep := p.settle(m); rep.Sent != 0 {
			t.Errorf("%s settles again and sends %d", m.Info.DeviceName, rep.Sent)
		}
	}
}

// Row 40, as row 5: the same change made apart is one version, with both
// histories.
func TestTheSameChangeApartJoinsTheHistories(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "two")
	p.settle(p.laptop)
	p.change(p.desktop, "GitHub", "two")
	p.settle(p.desktop)
	p.round()
	p.same([]string{"GitHub=two"}, p.all()...)
	p.sameHistoryOn("GitHub", []string{"one", "one"}, p.all()...)
}

// Row 41: the history stays while the item is in Recently deleted, comes back
// with Restore, and goes with the item when it is gone for good.
func TestHistoryStaysWhileRemovedAndGoesWithTheItem(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "two")
	p.round()
	id := p.recordOf(p.laptop, "GitHub")
	it, _ := p.item(p.laptop, "GitHub")
	_, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), it.ID)
	p.must(err)
	p.round()
	if _, err := p.desktop.RestoreSecret(p.u(p.desktop), p.vault(p.desktop), id); err != nil {
		t.Fatal(err)
	}
	p.round()
	p.same([]string{"GitHub=two"}, p.all()...)
	p.sameHistoryOn("GitHub", []string{"one"}, p.all()...)
	it, _ = p.item(p.third, "GitHub")
	_, err = p.third.RemoveSecret(p.u(p.third), p.vault(p.third), it.ID)
	p.must(err)
	p.round()
	for week := 0; week <= 5; week++ {
		ahead := time.Duration(week) * 7 * 24 * time.Hour
		undo := SetNow(func() time.Time { return time.Now().Add(ahead) })
		p.round()
		undo()
	}
	for _, m := range p.all() {
		if c := heldOf(t, p, m, id); !c.ver.Marker() {
			t.Errorf("%s holds no marker", m.Info.DeviceName)
		}
		if slices.Contains(p.historyValues(m), "one") {
			t.Errorf("%s holds an earlier value of an item gone for good", m.Info.DeviceName)
		}
	}
}

// Row 42: an item kept on this computer only keeps its history there, and
// none of it leaves: not what it had, nor what it gets while kept.
func TestAKeptItemsHistoryNeverLeaves(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	gh := p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "two")
	p.round()
	to, _, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
	p.must(err)
	p.change(p.laptop, "GitHub", "kept-three")
	p.change(p.laptop, "GitHub", "kept-four")
	p.round()
	h, err := p.vault(p.laptop).History(to)
	p.must(err)
	var vals []string
	for _, e := range h {
		vals = append(vals, e.Value)
	}
	slices.Sort(vals)
	if want := []string{"kept-three", "one", "two"}; !slices.Equal(vals, want) {
		t.Errorf("the kept item's history is %q, not %q", vals, want)
	}
	for _, m := range p.all() {
		for _, v := range p.historyValues(m) {
			if strings.HasPrefix(v, "kept-") {
				t.Errorf("%s holds %q, typed in an item kept on the laptop", m.Info.DeviceName, v)
			}
		}
		for _, s := range p.has(m) {
			if m != p.laptop && strings.Contains(s, "kept-") {
				t.Errorf("%s has %q", m.Info.DeviceName, s)
			}
		}
	}
	raw, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	if bytes.Contains(raw, []byte("kept-")) {
		t.Error("a kept value is in the vault file as it is on disk")
	}
	p.same([]string{"GitHub=two"}, p.desktop, p.third)
	p.sameHistoryOn("GitHub", []string{"one"}, p.desktop, p.third)
}

// Row 43: Sync with my laptops and desktops sends the earlier values only
// where the user ticks it; unticked they are forgotten, as the question says:
// those of while it was kept never go, and those from before it was kept are
// forgotten on the others too, by their IDs.
func TestLetSyncSendsTheHistoryOnlyWhenTicked(t *testing.T) {
	for _, send := range []bool{false, true} {
		t.Run(fmt.Sprint("send ", send), func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			gh := p.put(p.laptop, "GitHub", "one")
			p.round()
			p.change(p.laptop, "GitHub", "two")
			p.round()
			to, _, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
			p.must(err)
			p.change(p.laptop, "GitHub", "kept")
			p.change(p.laptop, "GitHub", "three")
			if _, err := p.laptop.LetSecretSyncWith(p.u(p.laptop), p.vault(p.laptop), to, send); err != nil {
				t.Fatal(err)
			}
			p.round()
			p.same([]string{"GitHub=three"}, p.all()...)
			var want []string
			if send {
				want = []string{"kept", "one", "two"}
			}
			p.sameHistoryOn("GitHub", want, p.all()...)
			for _, m := range p.all() {
				if !send && slices.Contains(p.historyValues(m), "kept") {
					t.Errorf("%s holds a value of while it was kept, unticked", m.Info.DeviceName)
				}
			}
		})
	}
}

// Row 43: what was forgotten while the item was kept here stays forgotten as
// it syncs again, ticked or not: the record's pages of before don't bring it
// back.
func TestForgottenWhileKeptStaysForgotten(t *testing.T) {
	for _, send := range []bool{false, true} {
		t.Run(fmt.Sprint("send ", send), func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			gh := p.put(p.laptop, "GitHub", "one")
			p.round()
			p.change(p.laptop, "GitHub", "two")
			p.round()
			to, _, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
			p.must(err)
			p.must(p.vault(p.laptop).ForgetHistory(to))
			if _, err := p.laptop.LetSecretSyncWith(p.u(p.laptop), p.vault(p.laptop), to, send); err != nil {
				t.Fatal(err)
			}
			p.round()
			p.round()
			p.sameHistoryOn("GitHub", nil, p.all()...)
			for _, m := range p.all() {
				if slices.Contains(p.historyValues(m), "one") {
					t.Errorf("%s holds the value forgotten while it was kept", m.Info.DeviceName)
				}
			}
		})
	}
}

// Row 42: a forgetting whose tombstones hadn't gone yet as the item was kept
// on this computer only, as the settling before left the pages waiting,
// reaches the others all the same; one on the kept copy after is its own, and
// the others keep their copies' history.
func TestAForgettingBeforeKeepHereReachesTheOthers(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	gh := p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "two")
	p.round()
	p.sameHistoryOn("GitHub", []string{"one"}, p.all()...)
	p.must(p.vault(p.laptop).ForgetHistory(gh.ID))
	// Kept with no settling between, as one whose pages wait leaves it.
	r := roster(t, p.laptop)
	view, err := p.vault(p.laptop).SyncedView(r.Network, p.laptop.Info.Device)
	p.must(err)
	at := slices.IndexFunc(view.State.Marks, func(mk secrets.SyncMark) bool { return mk.Item == gh.ID })
	if at < 0 {
		t.Fatal("no mark")
	}
	mk := view.State.Marks[at]
	state := view.State.Clone()
	state.Marks = slices.Delete(state.Marks, at, at+1)
	was := secrets.Kept{Network: r.Network, Record: mk.Record, Version: mk.Version, From: mk.From}
	p.must(p.vault(p.laptop).ApplySync(view.Saves, secrets.SyncChange{State: state,
		KeepHere: []secrets.Keep{{Item: gh.ID, To: newItemID(), Was: was}}}))
	p.round()
	p.round()
	p.sameHistoryOn("GitHub", nil, p.desktop, p.third)
	// Edited and forgotten on the kept copy: the others' copies keep
	// theirs.
	p.change(p.desktop, "GitHub", "three")
	p.round()
	kept, _ := p.item(p.laptop, "GitHub")
	p.change(p.laptop, "GitHub", "kept-four")
	p.must(p.vault(p.laptop).ForgetHistory(kept.ID))
	p.round()
	p.round()
	p.sameHistoryOn("GitHub", []string{"two"}, p.desktop, p.third)
}

// Row 44: past the limits of the network's history, an earlier value stays in
// this computer's vault file and is said; the edit syncs as ever.
func TestHistoryPastTheLimitsStaysHereAndTheEditSyncs(t *testing.T) {
	was := historyBytes
	historyBytes = 1
	defer func() { historyBytes = was }()
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "two")
	rep := p.settle(p.laptop)
	it, _ := p.item(p.laptop, "GitHub")
	if !slices.Contains(rep.HistoryHere, it.ID) {
		t.Errorf("an earlier value past the limits isn't said: %+v", rep)
	}
	p.round()
	p.same([]string{"GitHub=two"}, p.all()...)
	p.sameHistoryOn("GitHub", []string{"one"}, p.laptop)
	p.sameHistoryOn("GitHub", nil, p.desktop, p.third)
	// With room again, it goes.
	historyBytes = was
	p.round()
	p.sameHistoryOn("GitHub", []string{"one"}, p.all()...)
}

// Row 45: a backup of the vault file put back loses no earlier value, and
// brings none forgotten since back.
func TestHistorySurvivesABackupOfTheVaultFile(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "two")
	p.round()
	backup, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	p.change(p.desktop, "GitHub", "three")
	p.round()
	it, _ := p.item(p.desktop, "GitHub")
	p.must(p.vault(p.desktop).ForgetHistory(it.ID))
	p.change(p.desktop, "GitHub", "four")
	p.round()
	p.must(os.WriteFile(p.files[p.laptop].path, backup, 0o600))
	p.reopen(p.laptop)
	p.round()
	p.same([]string{"GitHub=four"}, p.all()...)
	p.sameHistoryOn("GitHub", []string{"three"}, p.all()...)
}

// Row 45: a stop at any write of a settling loses no earlier value.
func TestAStopAtAnyWriteLosesNoHistory(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "start")
	p.round()
	dirs := filepath.Dir(p.files[p.laptop].path)
	want := []string{"start"}
	for n := 0; ; n++ {
		value := fmt.Sprintf("value %d", n)
		p.change(p.laptop, "GitHub", value)
		stopped := false
		for _, dir := range []string{filepath.Dir(p.laptop.Dir), dirs} {
			s, _ := stopAfter(dir, n, nil, func() error {
				_, err := p.laptop.SettleSecrets(p.u(p.laptop), p.vault(p.laptop))
				return err
			})
			stopped = stopped || s
		}
		p.reopen(p.laptop)
		p.round()
		p.same([]string{"GitHub=" + value}, p.all()...)
		p.sameHistoryOn("GitHub", want, p.all()...)
		want = append(want, value)
		if !stopped || n > 40 {
			break
		}
	}
}

// Row 45, with row 37: pages a stop kept out of the outbox go to the others,
// also where the hub holds, at a lower revision, a page another computer
// wrote later that holds nothing they don't. The hub's copy was settled here
// with the secrets open, and the pages held are what came of it: the clock
// doesn't say which goes, as it does of two edits of a record made apart.
func TestPagesAStopKeptBackGoOverALaterPageTheyHold(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	var ahead time.Duration
	t.Cleanup(SetNow(func() time.Time { return time.Now().Add(ahead) }))
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "two")
	p.round()
	p.sameHistoryOn("GitHub", []string{"one"}, p.all()...)
	pid := network.SecretPageID(p.recordOf(p.desktop, "GitHub"), 0)
	// The desktop forgets "one", and then replaces "two": a stop keeps each
	// page it writes out of its outbox.
	it, _ := p.item(p.desktop, "GitHub")
	p.must(p.vault(p.desktop).ForgetHistory(it.ID))
	p.stopBeforeOutbox(p.desktop, pid)
	p.change(p.desktop, "GitHub", "three")
	p.stopBeforeOutbox(p.desktop, pid)
	// The laptop forgets "one" too, later, and its page, which holds nothing
	// the desktop's don't, reaches the hub first.
	ahead = time.Minute
	it, _ = p.item(p.laptop, "GitHub")
	p.must(p.vault(p.laptop).ForgetHistory(it.ID))
	p.settle(p.laptop)
	syncOK(t, p.laptop)
	p.round()
	p.round()
	p.same([]string{"GitHub=three"}, p.all()...)
	p.sameHistoryOn("GitHub", []string{"two"}, p.all()...)
}

// stopBeforeOutbox settles m's synced secrets, and stops it as the page pid
// is written, before it goes in the outbox: kakel ended there.
func (p *secretsPlay) stopBeforeOutbox(m *Member, pid string) {
	p.t.Helper()
	var was uint64
	if sl, ok, _ := m.Store.Record(pid); ok {
		was = sl.Revision
	}
	for n := range 64 {
		stopped, _ := stopAfter(filepath.Dir(m.Dir), n, nil, func() error {
			_, err := m.SettleSecrets(p.u(m), p.vault(m))
			return err
		})
		p.reopen(m)
		sl, ok, _ := m.Store.Record(pid)
		if !ok || sl.Revision <= was {
			if !stopped {
				p.t.Fatalf("%s wrote no page", m.Info.DeviceName)
			}
			continue
		}
		out, err := m.Store.Outbox()
		p.must(err)
		if !stopped || slices.ContainsFunc(out, func(o network.Sealed) bool { return o.ID == pid }) {
			p.t.Fatalf("%s's page went in the outbox before a stop", m.Info.DeviceName)
		}
		return
	}
	p.t.Fatalf("%s's settling never stopped as the page was written", m.Info.DeviceName)
}

// Row 42: a stop at any write of a settling of a kept item, or of a Let sync
// that doesn't send its earlier values, leaks none of them: they are never in
// the vault file, a page, or on another computer.
func TestAStopAtAnyWriteOfAKeptItemsHistoryLeaksNothing(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "start")
	p.round()
	dirs := []string{filepath.Dir(p.laptop.Dir), filepath.Dir(p.files[p.laptop].path)}
	leaks := func(n int) {
		t.Helper()
		for _, m := range p.all() {
			for _, v := range p.historyValues(m) {
				if strings.HasPrefix(v, "kept-") {
					t.Fatalf("stopped at %d, %s holds %q, typed in an item kept on the laptop", n, m.Info.DeviceName, v)
				}
			}
			for _, s := range p.has(m) {
				if m != p.laptop && strings.Contains(s, "kept-") {
					t.Fatalf("stopped at %d, %s has %q", n, m.Info.DeviceName, s)
				}
			}
			for _, e := range p.inFile(m) {
				for _, h := range append([]string{e.Value}, earlierOf(e)...) {
					if strings.HasPrefix(h, "kept-") {
						t.Fatalf("stopped at %d, %s's vault file holds %q", n, m.Info.DeviceName, h)
					}
				}
			}
		}
		raw, err := os.ReadFile(p.files[p.laptop].path)
		p.must(err)
		if bytes.Contains(raw, []byte("kept-")) {
			t.Fatalf("stopped at %d, a kept value is in the vault file as it is on disk", n)
		}
	}
	for n := 0; ; n++ {
		if !p.keptHere(p.laptop, "GitHub") {
			p.keep(p.laptop, "GitHub", true)
		}
		p.change(p.laptop, "GitHub", fmt.Sprintf("kept-%d", n))
		stopped := false
		for _, dir := range dirs {
			s, _ := stopAfter(dir, n, nil, func() error {
				_, err := p.laptop.SettleSecrets(p.u(p.laptop), p.vault(p.laptop))
				return err
			})
			stopped = stopped || s
			p.reopen(p.laptop)
		}
		p.round()
		leaks(n)
		// Its value now may go; the one before, typed while it was kept,
		// never.
		p.change(p.laptop, "GitHub", fmt.Sprintf("free-%d", n))
		it, _ := p.item(p.laptop, "GitHub")
		for _, dir := range dirs {
			s, _ := stopAfter(dir, n, nil, func() error {
				_, err := p.laptop.LetSecretSyncWith(p.u(p.laptop), p.vault(p.laptop), it.ID, false)
				return err
			})
			stopped = stopped || s
			p.reopen(p.laptop)
			if it, _ = p.item(p.laptop, "GitHub"); !it.Here {
				break
			}
		}
		p.round()
		p.round()
		leaks(n)
		if !stopped || n > 40 {
			break
		}
	}
}

// earlierOf is the values of e's earlier values.
func earlierOf(e secrets.Export) []string {
	var out []string
	for _, h := range e.History {
		out = append(out, h.Value)
	}
	return out
}

// Row 45: two computers that share one vault file keep one history: the same
// earlier values, each once, on every computer, and one forgetting forgets
// them for both.
func TestTwoComputersSharingAFileKeepOneHistory(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	shareFile(p, p.laptop, p.desktop)
	p.put(p.laptop, "GitHub", "one")
	p.turns(2, true)
	p.change(p.laptop, "GitHub", "two")
	p.turns(2, true)
	p.reopen(p.desktop)
	p.change(p.desktop, "GitHub", "three")
	p.turns(2, true)
	p.round(p.third)
	p.same([]string{"GitHub=three"}, p.laptop, p.third)
	p.sameHistoryOn("GitHub", []string{"one", "two"}, p.laptop, p.third)
	ids := func(m *Member) []string {
		it, _ := p.item(m, "GitHub")
		var out []string
		for _, h := range it.History {
			out = append(out, h.ID)
		}
		slices.Sort(out)
		return out
	}
	if a, b := ids(p.laptop), ids(p.third); !slices.Equal(a, b) {
		t.Errorf("the laptop's earlier values are %q, the third's %q", a, b)
	}
	p.reopen(p.desktop)
	it, _ := p.item(p.desktop, "GitHub")
	p.must(p.vault(p.desktop).ForgetHistory(it.ID))
	p.turns(2, true)
	p.round(p.third)
	p.sameHistoryOn("GitHub", nil, p.laptop, p.third)
	p.same([]string{"GitHub=three"}, p.laptop, p.third)
}

// Row 47: a settling, kakel's rename of one kept twice, and a move to this
// computer only and back keep no earlier value.
func TestBookkeepingKeepsNoEarlierValue(t *testing.T) {
	p := newSecretsPlay(t)
	p.put(p.laptop, "GitHub", "laptop's")
	p.put(p.desktop, "GitHub", "desktop's")
	p.letInAll()
	p.round()
	for _, m := range p.all() {
		for _, it := range p.inFile(m) {
			if len(it.History) > 0 {
				t.Errorf("%s's %s has an earlier value: %d", m.Info.DeviceName, it.Name, len(it.History))
			}
		}
	}
	gh, _ := p.item(p.laptop, "GitHub")
	to, _, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
	p.must(err)
	if _, err := p.laptop.LetSecretSyncWith(p.u(p.laptop), p.vault(p.laptop), to, true); err != nil {
		t.Fatal(err)
	}
	p.round()
	for _, m := range p.all() {
		for _, it := range p.inFile(m) {
			if len(it.History) > 0 {
				t.Errorf("after a move, %s's %s has an earlier value", m.Info.DeviceName, it.Name)
			}
		}
	}
}

// Row 48: after a new secrets key, the pages are sealed again with it, once.
func TestPagesAreSealedAgainWithANewKey(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "two")
	p.round()
	page := network.SecretPageID(p.recordOf(p.desktop, "GitHub"), 0)
	was := heldOf(t, p, p.desktop, page).epoch
	p.must(p.third.TurnOffSecrets(ctxOf(t), p.u(p.third)))
	p.sync()
	did, err := p.desktop.MendSecrets(ctxOf(t), p.u(p.desktop))
	if !did || err != nil {
		t.Fatalf("the new key: %v, %v", did, err)
	}
	if rep := p.settle(p.desktop); rep.Sent != 2 {
		t.Errorf("with a new key it sends %d", rep.Sent)
	}
	syncOK(t, p.desktop)
	syncOK(t, p.laptop)
	if rep := p.settle(p.laptop); rep.Sent != 0 {
		t.Errorf("sealed again, it is sent again: %+v", rep)
	}
	for _, m := range []*Member{p.laptop, p.desktop} {
		if c := heldOf(t, p, m, page); c.is != copyOpen || c.epoch <= was {
			t.Errorf("%s holds a page sealed with %d, after %d", m.Info.DeviceName, c.epoch, was)
		}
	}
	p.round(p.laptop, p.desktop)
	p.sameHistoryOn("GitHub", []string{"one"}, p.laptop, p.desktop)
}

// Row 48: a copy of a page that a computer removed since wrote, which
// nothing here shows it wrote while it was in (copyLeft), adds the values it
// holds, and forgets nothing.
func TestARemovedComputerCantForget(t *testing.T) {
	of := network.NewID()
	pid := network.SecretPageID(of, 0)
	dev := network.NewID()
	kept := network.SecretEarlier{ID: network.EarlierID("t", "kept"), At: 1, Item: &network.SecretItem{Kind: "password", Name: "GitHub", Value: "one"}}
	added := network.SecretEarlier{ID: network.EarlierID("t", "added"), At: 2, Item: &network.SecretItem{Kind: "password", Name: "GitHub", Value: "theirs"}}
	held := network.NewSecretPage(of, 0, []network.SecretEarlier{kept}, dev, "laptop", 5)
	left := network.NewSecretPage(of, 0, []network.SecretEarlier{network.Tombstone(kept.ID, 1), added}, dev, "third", 6)
	st := &settling{recs: map[string]*secretRec{pid: {
		held: &secretCopy{is: copyOpen, ver: held},
		came: []*secretCopy{{is: copyLeft, ver: left}},
	}}}
	hist, wait := st.takePages()
	if wait || hist[of] == nil {
		t.Fatalf("the page isn't taken: %v", hist)
	}
	var got []string
	for _, e := range hist[of].set {
		if e.Gone {
			t.Errorf("a tombstone of a removed computer's is taken: %s", e.ID)
			continue
		}
		got = append(got, e.Item.Value)
	}
	slices.Sort(got)
	if want := []string{"one", "theirs"}; !slices.Equal(got, want) {
		t.Errorf("the history is %q, not %q", got, want)
	}
}
