package netmember

import (
	"errors"
	"fmt"
	mrand "math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/secrets"
)

// Two computers that share one vault file, a computer let in again, and the
// items kept here through both (review/secrets-versions.md, "The vault file"
// and row 29). Found by the fourth re-check of #524.

// shareFile has the desktop open the laptop's vault file, as a roaming profile
// on Windows does: the file is in the profile that moves, the network's folder
// in the one that stays.
func shareFile(p *secretsPlay, with, by *Member) {
	p.t.Helper()
	f := p.files[with]
	v, err := secrets.Open(f.path)
	p.must(err)
	// Each keeps what it keeps on itself only in its own private folder.
	here := filepath.Join(p.t.TempDir(), secrets.HereName)
	v.KeepHereAt(here)
	p.must(v.Unlock([]ssh.Signer{f.signer}))
	p.files[by] = &vaultFile{path: f.path, signer: f.signer, here: here, v: v}
}

// turns has the laptop and the desktop, which share a file, each open it,
// settle and sync in turn, n times.
func (p *secretsPlay) turns(n int, syncFirst bool) {
	p.t.Helper()
	for range n {
		for _, m := range []*Member{p.laptop, p.desktop} {
			p.reopen(m)
			if syncFirst {
				p.syncPaced(m)
			}
			p.round(m)
		}
	}
	p.reopen(p.laptop)
}

// dropMarks has an older kakel save m's vault file: without the marks of any
// device.
func (p *secretsPlay) dropMarks(m *Member, devices ...string) {
	p.t.Helper()
	network := roster(p.t, m).Network
	for _, d := range append(devices, p.laptop.Info.Device, p.desktop.Info.Device, p.third.Info.Device) {
		p.must(p.vault(m).StopSyncing(network, d))
	}
	p.olderSave(m)
}

// letInAgain has the third removed by the desktop, leave, and join again under
// the same folder with the same vault file, as a new device. It returns the
// device ID it had.
func (p *secretsPlay) letInAgain() string {
	t := p.t
	t.Helper()
	u := p.u(p.desktop)
	p.must(paced(func() error {
		_, err := p.desktop.Remove(ctxOf(t), RemoveRequest{Device: p.third.Info.Device, Admin: u.Admin, Vault: u.Vault})
		return err
	}))
	p.syncPaced(p.laptop)
	p.syncPaced(p.desktop)
	_ = paced(func() error { _, err := p.laptop.MendSecrets(ctxOf(t), p.u(p.laptop)); return err })
	old := p.third
	root := filepath.Dir(filepath.Dir(old.Dir))
	p.must(old.Leave())
	// The hub answers so many joins and syncs at once: a pause, as a person
	// takes between the clicks.
	time.Sleep(3 * time.Second)
	n3, a3 := joinAdminAt(t, p.laptop, p.admin, root, "third")
	n3.SetHubAt(p.oldAddr(), p.old.at)
	p.secretsHome.has[n3] = p.secretsHome.has[old]
	p.files[n3] = p.files[old]
	delete(p.files, old)
	time.Sleep(2 * time.Second)
	p.third, p.admin3 = n3, a3
	p.sync()
	p.letIn(p.laptop, n3)
	return old.Info.Device
}

// Two computers share one vault file and take turns: each opens it, settles
// and syncs. An item added once is one item, on every computer, turn after
// turn: an item the other computer synced is that record here too, never a
// new one that the other's comes back beside.
func TestTwoComputersSharingAFileKeepOneItemPerRecord(t *testing.T) {
	for _, syncFirst := range []bool{false, true} {
		t.Run(fmt.Sprint("sync first ", syncFirst), func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			shareFile(p, p.laptop, p.desktop)
			p.put(p.laptop, "GitHub", "one")
			p.turns(2, syncFirst)
			p.round(p.third)
			p.same([]string{"GitHub=one"}, p.laptop, p.third)
			p.put(p.laptop, "Mail", "m")
			p.turns(3, syncFirst)
			p.round(p.third)
			p.same([]string{"GitHub=one", "Mail=m"}, p.laptop, p.third)
			// An edit on either is one edit.
			p.change(p.laptop, "GitHub", "two")
			p.turns(2, syncFirst)
			p.reopen(p.desktop)
			p.change(p.desktop, "Mail", "m2")
			p.turns(2, syncFirst)
			p.round(p.third)
			p.same([]string{"GitHub=two", "Mail=m2"}, p.laptop, p.third)
			// And Remove on one removes it.
			it, _ := p.item(p.laptop, "Mail")
			_, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), it.ID)
			p.must(err)
			p.turns(3, syncFirst)
			p.round(p.third)
			p.same([]string{"GitHub=two"}, p.laptop, p.third)
		})
	}
}

// Two computers share one vault file, and the laptop keeps an item on itself
// only, the others keeping theirs. The item leaves the vault file, into the
// laptop's own: the desktop, one of the others, keeps its copy, synced, and
// the laptop shows both. What is typed in the kept one never reaches the third.
// Let sync puts it back in the vault file as an item of its own, as the record
// it was is the desktop's item; Keep here again keeps it again. Remove on the
// desktop of its synced copy removes that everywhere, and the kept one stays.
// Keep here on the desktop of the item the laptop let sync, after Let sync on
// the laptop, keeps it on the desktop alone (re-check 5, B2).
func TestKeepOnOneComputerOfASharedFile(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	shareFile(p, p.laptop, p.desktop)
	p.put(p.laptop, "GitHub", "one")
	p.put(p.laptop, "Mail", "m")
	p.turns(2, false)
	id := p.keep(p.laptop, "GitHub", true)
	_, err := p.vault(p.laptop).Put(secrets.Item{ID: id, Name: "GitHub", Kind: secrets.Password, User: "robin"}, "kept-shared")
	p.must(err)
	p.turns(3, false)
	p.round(p.third)
	p.nowhereBut("kept-shared", p.third)
	p.same([]string{"GitHub=kept-shared", "GitHub=one", "Mail=m"}, p.laptop)
	p.same([]string{"GitHub=one", "Mail=m"}, p.desktop, p.third)
	if l := p.leakedTo("kept-shared", p.desktop, p.third); len(l) > 0 || slices.ContainsFunc(p.inFile(p.laptop), func(e secrets.Export) bool { return e.Value == "kept-shared" }) {
		t.Fatalf("the kept value is in the vault file, or on %q", l)
	}

	_, err = p.laptop.LetSecretSync(p.u(p.laptop), p.vault(p.laptop), id)
	p.must(err)
	p.turns(3, false)
	p.round(p.third)
	p.same([]string{"GitHub=kept-shared", "GitHub=one", "Mail=m"}, p.laptop, p.desktop, p.third)
	if p.keptHere(p.laptop, "GitHub") {
		t.Errorf("an item let sync is still kept here")
	}

	// Keep here again, on the desktop this time, after Let sync on the
	// laptop, and type.
	p.reopen(p.desktop)
	var let secrets.Export
	for _, e := range p.inFile(p.desktop) {
		if e.Value == "kept-shared" {
			let = e
		}
	}
	did, _, err := p.desktop.KeepSecretHere(p.u(p.desktop), p.vault(p.desktop), let.ID, true)
	p.must(err)
	_, err = p.vault(p.desktop).Put(secrets.Item{ID: did, Name: "GitHub", Kind: secrets.Password, User: "robin"}, "desktop-secret")
	p.must(err)
	p.turns(3, false)
	p.round(p.third)
	if l := p.leakedTo("desktop-secret", p.laptop, p.third); len(l) > 0 {
		t.Errorf("the value kept on the desktop reached %q", l)
	}
	if !p.keptHere(p.desktop, "GitHub") || !p.hasValue(p.desktop, "desktop-secret") {
		t.Errorf("the desktop doesn't keep it: %q", p.has(p.desktop))
	}

	// Remove on the desktop of the synced copy the laptop kept away from.
	p.reopen(p.desktop)
	for _, e := range p.inFile(p.desktop) {
		if e.Value == "one" {
			_, err := p.desktop.RemoveSecret(p.u(p.desktop), p.vault(p.desktop), e.ID)
			p.must(err)
		}
	}
	p.turns(3, false)
	p.round(p.third)
	p.nowhereBut("one", p.laptop, p.desktop, p.third)
	p.nowhereBut("desktop-secret", p.laptop, p.third)
	if p.hasValue(p.laptop, "kept-shared") != true {
		t.Errorf("the laptop lost the item it let sync: %q", p.has(p.laptop))
	}
}

// Keep here and Remove of the kept item on one computer of a shared file: the
// kept item is gone, nothing is sent, and the other computer keeps its synced
// copy, which is one of the others' (re-check 5, B3). Remove of that copy then
// removes it everywhere, for good.
func TestKeepThenRemoveOnOneComputerOfASharedFile(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	shareFile(p, p.laptop, p.desktop)
	p.put(p.laptop, "GitHub", "one")
	p.put(p.laptop, "Mail", "m")
	p.turns(2, false)
	id := p.keep(p.laptop, "GitHub", true)
	p.turns(1, false)
	_, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), id)
	p.must(err)
	p.turns(3, false)
	p.round(p.third)
	p.same([]string{"GitHub=one", "Mail=m"}, p.laptop, p.desktop, p.third)
	if p.keptHere(p.laptop, "GitHub") {
		t.Errorf("the kept item is still here")
	}
	gh, _ := p.item(p.laptop, "GitHub")
	_, err = p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), gh.ID)
	p.must(err)
	for range 3 {
		p.turns(2, false)
		p.round(p.third)
		p.same([]string{"Mail=m"}, p.laptop, p.desktop, p.third)
	}
}

// A computer is removed and let in again, three times, with nothing else done,
// also with an older kakel saving the file after each. Its items stay one each,
// on every computer: the hub's copies are sealed with a data key it hasn't got
// at first, and its items are the records the file marked under the device ID
// it had.
func TestAComputerLetInAgainAndAgainKeepsOneOfEachItem(t *testing.T) {
	for _, older := range []bool{false, true} {
		t.Run(fmt.Sprint("older save ", older), func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			p.put(p.third, "GitHub", "g")
			p.put(p.third, "Mail", "m")
			p.round()
			for i := range 3 {
				p.letInAgain()
				if older {
					p.olderSave(p.third)
				}
				p.round()
				p.round()
				p.same([]string{"GitHub=g", "Mail=m"}, p.laptop, p.desktop, p.third)
				if t.Failed() {
					t.Fatalf("after joining again %d times", i+1)
				}
			}
		})
	}
}

// A computer is removed and let in again, and an older kakel saves its file
// without the marks of any device before it settles: it is the first time
// again (row 24). The hub's copies are sealed with a data key it hasn't got
// yet, so its items wait for them, and then become one with them: never a new
// record each.
func TestAComputerLetInAgainWithNoMarksWaitsForWhatItCantReadYet(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.third, "GitHub", "g")
	p.put(p.third, "Mail", "m")
	p.round()
	var was []string
	for range 2 {
		was = append(was, p.letInAgain())
		p.dropMarks(p.third, was...)
		p.round()
		p.round()
		p.same([]string{"GitHub=g", "Mail=m"}, p.laptop, p.desktop, p.third)
	}
}

// The desktop and the third each keep GitHub here, the others keeping theirs,
// and remove it. On the laptop, another program writes the file anew (backup
// A is from before), and the laptop keeps it here (backup B) and removes it.
// A goes back, and the user types a value in GitHub, synced again; then B goes
// back. The value typed is in the laptop's file, as a synced item: a value
// typed here is never hidden behind a record kept out of the file here, also
// where every other computer removed its own (TestSecretsPlay seed 963).
func TestAValueTypedHereIsNeverHiddenBehindAKeptItem(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.put(p.laptop, "Mail", "m")
	p.round()
	for _, m := range []*Member{p.desktop, p.third} {
		id := p.keep(m, "GitHub", true)
		p.round()
		_, err := m.RemoveSecret(p.u(m), p.vault(m), id)
		p.must(err)
		p.round()
	}
	a, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	p.writtenAnew(p.laptop, func([]secrets.Export) {})
	p.round()
	id := p.keep(p.laptop, "GitHub", true)
	p.round()
	b, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	_, err = p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), id)
	p.must(err)
	p.round()
	p.must(os.WriteFile(p.files[p.laptop].path, a, 0o600))
	p.reopen(p.laptop)
	p.round()
	p.change(p.laptop, "GitHub", "typed-here")
	p.round()
	p.must(os.WriteFile(p.files[p.laptop].path, b, 0o600))
	p.reopen(p.laptop)
	p.round()
	p.round()
	if got := p.has(p.laptop); !slices.Equal(got, []string{"GitHub=typed-here", "Mail=m"}) {
		t.Errorf("the laptop has %q", got)
	}
	if kept := p.keptValues(p.laptop); len(kept) != 0 {
		t.Errorf("the laptop keeps %q here", kept)
	}
	// Nothing about the kept item says the others changed it: the value
	// typed here is beside it.
	for _, o := range p.settle(p.laptop).Out {
		if o.Behind {
			t.Errorf("an item is Behind: %+v", o)
		}
	}
	p.round()
	if got := p.has(p.laptop); !slices.Equal(got, []string{"GitHub=typed-here", "Mail=m"}) {
		t.Errorf("the laptop has %q a settling later", got)
	}
}

// Remove on an item kept here, the others keeping theirs, takes it from this
// computer alone. The others' copy is in Recently deleted here, and
// RestoreSecret puts it in the file, synced: a later edit of theirs comes too.
func TestTheOthersCopyOfARemovedKeptItemCanBeRestored(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "theirs")
	p.round()
	rec := p.recordOf(p.laptop, "GitHub")
	id := p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "mine")
	p.round()
	_, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), id)
	p.must(err)
	p.round()
	if got := p.has(p.laptop); len(got) != 0 {
		t.Fatalf("the laptop has %q after Remove", got)
	}
	del, err := p.laptop.RecentlyDeleted(p.u(p.laptop), p.vault(p.laptop))
	p.must(err)
	if len(del) != 1 || del[0].Record != rec || del[0].Name != "GitHub" {
		t.Fatalf("Recently deleted has %+v", del)
	}
	// The others don't list it: theirs is there.
	if d, err := p.desktop.RecentlyDeleted(p.u(p.desktop), p.vault(p.desktop)); err != nil || len(d) != 0 {
		t.Errorf("the desktop's Recently deleted has %+v: %v", d, err)
	}
	_, err = p.laptop.RestoreSecret(p.u(p.laptop), p.vault(p.laptop), rec)
	p.must(err)
	p.round()
	p.same([]string{"GitHub=theirs"}, p.laptop, p.desktop, p.third)
	if p.keptHere(p.laptop, "GitHub") {
		t.Errorf("restored as kept here")
	}
	p.change(p.desktop, "GitHub", "theirs-2")
	p.round()
	p.same([]string{"GitHub=theirs-2"}, p.laptop, p.desktop, p.third)
	p.nowhereBut("mine", p.desktop, p.third)
	if del, _ := p.laptop.RecentlyDeleted(p.u(p.laptop), p.vault(p.laptop)); len(del) != 0 {
		t.Errorf("Recently deleted still has %+v", del)
	}
}

// Another program writes the vault file anew again and again, with one item
// kept here: nothing piles up, and a copy of the file from before any of them
// brings nothing of the kept item back.
func TestAKeptItemWrittenAnewAgainAndAgainPilesNothingUp(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "kept")
	p.round()
	first, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	for range 20 {
		p.writtenAnew(p.laptop, func([]secrets.Export) {})
		p.settle(p.laptop)
	}
	p.round()
	p.same([]string{"GitHub=kept"}, p.laptop)
	p.must(os.WriteFile(p.files[p.laptop].path, first, 0o600))
	p.reopen(p.laptop)
	p.olderSave(p.laptop)
	p.round()
	p.same([]string{"GitHub=kept"}, p.laptop)
	if !p.keptHere(p.laptop, "GitHub") {
		t.Errorf("the item isn't kept here: %q", p.has(p.laptop))
	}
	p.same([]string{"GitHub=one"}, p.desktop, p.third)
}

// An item kept here in one network stays here when the computer leaves it and
// joins another with the same vault file, also where an older kakel saves the
// file before the first settling. Its other items sync to the new network once,
// and Let sync works there.
func TestAKeptItemStaysHereInTheNextNetwork(t *testing.T) {
	for _, older := range []bool{false, true} {
		t.Run(fmt.Sprint("older save ", older), func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			gh := p.put(p.third, "GitHub", "a-one")
			p.put(p.third, "Mail", "a-mail")
			p.round()
			_, _, err := p.third.KeepSecretHere(p.u(p.third), p.vault(p.third), gh.ID, true)
			p.must(err)
			p.change(p.third, "GitHub", "kept-a")
			p.round()

			q := newSecretsPlay(t)
			q.letInAll()
			q.put(q.laptop, "Bank", "b-bank")
			q.round()
			old := p.third
			root := filepath.Dir(filepath.Dir(old.Dir))
			p.must(old.Leave())
			n3, a3 := joinAdminAt(t, q.laptop, q.admin, root, "third")
			n3.SetHubAt(q.oldAddr(), q.old.at)
			q.secretsHome.has[n3] = p.secretsHome.has[old]
			q.files[n3] = p.files[old]
			q.third, q.admin3 = n3, a3
			q.sync()
			q.letIn(q.laptop, n3)
			if older {
				q.olderSave(n3)
			}
			q.round()
			q.round()
			if l := q.leakedTo("kept-a", q.laptop, q.desktop); len(l) > 0 {
				t.Fatalf("the value kept here reached the next network: %q", l)
			}
			if got := q.has(n3); !slices.Equal(got, []string{"Bank=b-bank", "GitHub=kept-a", "Mail=a-mail"}) {
				t.Errorf("the third has %q", got)
			}
			q.same([]string{"Bank=b-bank", "Mail=a-mail"}, q.laptop, q.desktop)
			it, _ := q.item(n3, "GitHub")
			_, err = n3.LetSecretSync(q.u(n3), q.vault(n3), it.ID)
			q.must(err)
			q.round()
			q.round()
			q.same([]string{"Bank=b-bank", "GitHub=kept-a", "Mail=a-mail"}, q.laptop, q.desktop, n3)
		})
	}
}

// Remove on an item kept here right after an older kakel saved the vault file:
// it goes from this computer alone.
func TestRemoveRightAfterAnOlderSaveLeavesTheOthersTheirs(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "theirs")
	p.round()
	id := p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "mine")
	p.round()
	p.olderSave(p.laptop)
	_, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), id)
	p.must(err)
	p.round()
	p.round()
	for _, m := range []*Member{p.desktop, p.third} {
		if !p.hasValue(m, "theirs") {
			t.Errorf("%s lost theirs: %q, deleted %q", m.Info.DeviceName, p.has(m), removedValues(t, p, m))
		}
	}
	p.nowhereBut("mine", p.desktop, p.third)
}

// keptStop is a click or a settling on an item kept here, stopped at each
// write: want stays on every computer, kept never reaches another, and theirs
// stays with the others.
type keptStop struct {
	name  string
	setup func(p *secretsPlay) (do func() error, want []string, kept string, theirs []string)
}

func keptStops() []keptStop {
	keptGH := func(p *secretsPlay, others bool) string {
		p.put(p.laptop, "GitHub", "theirs")
		p.put(p.laptop, "Mail", "m")
		p.round()
		id := p.keep(p.laptop, "GitHub", others)
		p.change(p.laptop, "GitHub", "mine")
		p.round()
		return id
	}
	remove := func(p *secretsPlay, id string) func() error {
		return func() error { _, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), id); return err }
	}
	settle := func(p *secretsPlay) func() error {
		return func() error { _, err := p.laptop.SettleSecrets(p.u(p.laptop), p.vault(p.laptop)); return err }
	}
	return []keptStop{
		{"remove, the others keep theirs", func(p *secretsPlay) (func() error, []string, string, []string) {
			return remove(p, keptGH(p, true)), []string{"m"}, "mine", []string{"theirs"}
		}},
		{"remove, the others removed theirs", func(p *secretsPlay) (func() error, []string, string, []string) {
			return remove(p, keptGH(p, false)), []string{"m"}, "mine", nil
		}},
		{"settle after a rewrite", func(p *secretsPlay) (func() error, []string, string, []string) {
			keptGH(p, true)
			p.writtenAnew(p.laptop, func([]secrets.Export) {})
			return settle(p), []string{"m"}, "mine", []string{"theirs"}
		}},
		{"settle after an older save", func(p *secretsPlay) (func() error, []string, string, []string) {
			keptGH(p, true)
			p.olderSave(p.laptop)
			return settle(p), []string{"m"}, "mine", []string{"theirs"}
		}},
		{"keep here then an edit", func(p *secretsPlay) (func() error, []string, string, []string) {
			gh := p.put(p.laptop, "GitHub", "theirs")
			p.put(p.laptop, "Mail", "m")
			p.round()
			return func() error {
				if _, _, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true); err != nil {
					return err
				}
				it, _ := p.item(p.laptop, "GitHub")
				if _, err := p.vault(p.laptop).Put(it.Item, "mine"); err != nil {
					return err
				}
				_, err := p.laptop.SettleSecrets(p.u(p.laptop), p.vault(p.laptop))
				return err
			}, []string{"m"}, "mine", []string{"theirs"}
		}},
		{"let sync then keep here again and an edit", func(p *secretsPlay) (func() error, []string, string, []string) {
			id := keptGH(p, true)
			return func() error {
				if _, err := p.laptop.LetSecretSync(p.u(p.laptop), p.vault(p.laptop), id); err != nil {
					return err
				}
				again, _, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), id, true)
				if err != nil {
					return err
				}
				if _, err := p.vault(p.laptop).Put(secrets.Item{ID: again, Name: "GitHub", Kind: secrets.Password}, "mine-again"); err != nil {
					return err
				}
				_, err = p.laptop.SettleSecrets(p.u(p.laptop), p.vault(p.laptop))
				return err
			}, []string{"m"}, "mine-again", nil
		}},
	}
}

// A click or a settling on an item kept here stops at each write, in the
// network's folder or in the vault file's (with the file of the items kept
// here beside it): no value is lost, the others keep theirs, nothing kept here
// reaches them, and the others' copy of an item removed here is never put
// back.
func TestAStopAtAnyWriteOfAKeptItemLosesNothing(t *testing.T) {
	for _, c := range keptStops() {
		for _, where := range []string{"network", "vault"} {
			t.Run(c.name+", "+where, func(t *testing.T) {
				t.Parallel()
				for n := 0; n < 200; n++ {
					p := newSecretsPlay(t)
					p.letInAll()
					do, want, kept, theirs := c.setup(p)
					dir := filepath.Dir(p.laptop.Dir)
					if where == "vault" {
						dir = filepath.Dir(p.files[p.laptop].path)
					}
					stopped, _ := stopAtWrite(p.laptop, dir, n, do)
					p.reopen(p.laptop)
					p.round()
					p.round()
					for _, m := range p.all() {
						for _, v := range want {
							if !p.anywhere(m, v) {
								t.Errorf("stop after %d: %s lost %s: has %q", n, m.Info.DeviceName, v, p.has(m))
							}
						}
					}
					for _, m := range []*Member{p.desktop, p.third} {
						for _, v := range theirs {
							if !p.hasValue(m, v) {
								t.Errorf("stop after %d: %s lost its own %s: has %q, deleted %q", n, m.Info.DeviceName, v, p.has(m), removedValues(t, p, m))
							}
						}
					}
					remove := strings.HasPrefix(c.name, "remove")
					typed := strings.HasPrefix(c.name, "keep") || strings.HasPrefix(c.name, "let")
					if !remove && !p.hasValue(p.laptop, kept) && !(stopped && typed) {
						t.Errorf("stop after %d: the laptop lost its kept %s: has %q", n, kept, p.has(p.laptop))
					}
					if remove && p.hasValue(p.laptop, "theirs") {
						t.Errorf("stop after %d: the others' copy is in the laptop's file: %q, kept %q", n, p.has(p.laptop), p.keptValues(p.laptop))
					}
					if l := p.leakedTo(kept, p.desktop, p.third); len(l) > 0 {
						t.Errorf("stop after %d: %s reached %q", n, kept, l)
					}
					if t.Failed() || !stopped {
						return
					}
				}
			})
		}
	}
}

// No value typed in an item kept on this computer only may ever be on another,
// also where the computer is removed and let in again, at random, with an older
// kakel saving its file right after or not: the third edits, keeps, lets go and
// removes items, puts backups back, has the file written anew, and the desktop
// edits. No item piles up either. Set KAKEL_REJOIN_SEEDS for more seeds
// ("0-199"), each of 30 steps.
func TestNoValueKeptHereLeavesWhenTheComputerJoinsAgain(t *testing.T) {
	seeds, steps := []int64{0}, 10
	if s := os.Getenv("KAKEL_REJOIN_SEEDS"); s != "" {
		seeds, steps = nil, 30
		var a, b int64
		if _, err := fmt.Sscanf(s, "%d-%d", &a, &b); err != nil {
			t.Fatalf("KAKEL_REJOIN_SEEDS: %v", err)
		}
		for n := a; n <= b; n++ {
			seeds = append(seeds, n)
		}
	}
	for _, seed := range seeds {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) { playRejoin(t, seed, steps) })
	}
}

// playRejoin is one seed of TestNoValueKeptHereLeavesWhenTheComputerJoinsAgain.
func playRejoin(t *testing.T, seed int64, steps int) {
	rnd := mrand.New(mrand.NewSource(seed))
	p := newSecretsPlay(t)
	p.letInAll()
	forbid, open := map[string]bool{}, map[string]bool{}
	var backups [][]byte
	n := 0
	fresh := func() string { n++; return fmt.Sprintf("v%d-%d-%x", seed, n, rnd.Uint32()) }
	names := []string{"GitHub", "Mail", "Bank"}
	var log []string
	say := func(f string, a ...any) { log = append(log, fmt.Sprintf(f, a...)) }
	for i := range 3 {
		v := fresh()
		p.put(p.third, names[i]+"0", v)
		open[v] = true
	}
	p.round()
	for step := range steps {
		me := p.third
		all, _ := p.vault(me).Everything()
		pick := func() (secrets.Export, bool) {
			if len(all) == 0 {
				return secrets.Export{}, false
			}
			return all[rnd.Intn(len(all))], true
		}
		switch r := rnd.Intn(22); {
		case r < 2:
			v, name := fresh(), names[rnd.Intn(3)]+fmt.Sprint(rnd.Intn(2))
			if it, ok := pick(); ok && rnd.Intn(2) == 0 {
				name = it.Name
			}
			if it, ok := pick(); ok && rnd.Intn(3) == 0 {
				v = it.Value
			}
			_, err := p.vault(me).Put(secrets.Item{Name: name, Kind: secrets.Password, User: "robin"}, v)
			p.must(err)
			open[v] = true
			say("step %d: new %s=%s", step, name, v)
		case r < 6:
			if it, ok := pick(); ok {
				v := fresh()
				_, err := p.vault(me).Put(it.Item, v)
				p.must(err)
				if it.Here {
					forbid[v] = true
				} else {
					open[v] = true
				}
				say("step %d: edit %s %s kept=%v -> %s", step, it.ID[:6], it.Name, it.Here, v)
			}
		case r < 9:
			if it, ok := pick(); ok {
				others := rnd.Intn(2) == 0
				_, _, err := me.KeepSecretHere(p.u(me), p.vault(me), it.ID, others)
				say("step %d: keep %s %s others=%v: %v", step, it.ID[:6], it.Name, others, err)
			}
		case r < 11:
			b, err := os.ReadFile(p.files[me].path)
			p.must(err)
			backups = append(backups, b)
			say("step %d: backup %d", step, len(backups)-1)
		case r < 13:
			if len(backups) > 0 {
				i := rnd.Intn(len(backups))
				p.must(os.WriteFile(p.files[me].path, backups[i], 0o600))
				p.reopen(me)
				say("step %d: backup %d put back", step, i)
			}
		case r < 14:
			p.olderSave(me)
			say("step %d: older save", step)
		case r < 15:
			p.writtenAnew(me, func(all []secrets.Export) {
				rnd.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
			})
			say("step %d: written anew", step)
		case r < 17:
			if it, ok := pick(); ok {
				_, err := me.RemoveSecret(p.u(me), p.vault(me), it.ID)
				if errors.Is(err, errNotSynced) {
					err = p.vault(me).Remove(it.ID)
				}
				say("step %d: remove %s %s kept=%v: %v", step, it.ID[:6], it.Name, it.Here, err)
			}
		case r < 18:
			if it, ok := pick(); ok && it.Here {
				_, err := me.LetSecretSync(p.u(me), p.vault(me), it.ID)
				if err == nil {
					// What it holds now may go anywhere: what it held
					// before, while kept, never.
					open[it.Value] = true
				}
				say("step %d: let go %s %s: %v", step, it.ID[:6], it.Name, err)
				if err == nil && rnd.Intn(2) == 0 {
					// Let sync, then Keep here again, and type.
					again, _, err := me.KeepSecretHere(p.u(me), p.vault(me), it.ID, rnd.Intn(2) == 0)
					say("step %d: keep %s again: %v", step, it.ID[:6], err)
					if err == nil {
						v := fresh()
						_, err := p.vault(me).Put(it.Item, v)
						if err == nil {
							t.Fatalf("seed %d step %d: the item let go and kept again is under its old ID still", seed, step)
						}
						kept, _ := p.vault(me).Everything()
						for _, e := range kept {
							if e.ID == again {
								_, err = p.vault(me).Put(e.Item, v)
							}
						}
						p.must(err)
						forbid[v] = true
						say("step %d: edit %s kept -> %s", step, again[:6], v)
					}
				}
			}
		case r < 19:
			dall, _ := p.vault(p.desktop).Everything()
			if len(dall) > 0 {
				it := dall[rnd.Intn(len(dall))]
				v := fresh()
				_, err := p.vault(p.desktop).Put(it.Item, v)
				p.must(err)
				open[v] = true
				say("step %d: desktop edits %s -> %s", step, it.Name, v)
			}
		case r < 21:
			older := rnd.Intn(2) == 0
			p.letInAgain()
			if older {
				p.olderSave(p.third)
			}
			say("step %d: let in again, older save %v", step, older)
		default:
			say("step %d: round", step)
		}
		p.round()
		now, _ := p.vault(p.third).Everything()
		var st []string
		for _, e := range now {
			st = append(st, fmt.Sprintf("%s %s=%s kept=%v", e.ID[:6], e.Name, e.Value, e.Here))
		}
		say("   third: %s", strings.Join(st, "; "))
		// A kept value is in no vault file, the third's own too, and in no
		// store's Recently deleted.
		for _, m := range p.all() {
			vals := removedValues(t, p, m)
			for _, e := range p.inFile(m) {
				vals = append(vals, e.Value)
			}
			for _, v := range vals {
				if forbid[v] && !open[v] {
					t.Fatalf("seed %d step %d: %s, kept here, is on %s\n%s", seed, step, v, m.Info.DeviceName, strings.Join(log, "\n"))
				}
			}
		}
		// Items don't pile up: each step adds one at most, and a split.
		if c := len(p.has(p.laptop)); c > 30 {
			t.Fatalf("seed %d step %d: the laptop has %d items\n%s", seed, step, c, strings.Join(log, "\n"))
		}
	}
}
