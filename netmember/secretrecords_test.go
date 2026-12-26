package netmember

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// The rows of review/secrets-versions.md that need kakels, a hub and vault
// files, each as a test, and the play of three kakels that do all of it at
// random.

// vaultFile is a computer's vault file, the key that opens it, and the file of
// the items it keeps on that computer only, in its private folder.
type vaultFile struct {
	path   string
	signer ssh.Signer
	here   string
	v      *secrets.Vault
}

// secretsPlay is a secretsHome where each computer has a vault file.
type secretsPlay struct {
	*secretsHome
	files map[*Member]*vaultFile
}

// newSecretsPlay is a secretsHome with syncing on at the laptop, and those of
// who let in, each with a vault file.
func newSecretsPlay(t *testing.T, who ...*Member) *secretsPlay {
	t.Helper()
	p := &secretsPlay{secretsHome: newSecretsHome(t), files: map[*Member]*vaultFile{}}
	for _, m := range p.all() {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		p.must(err)
		signer, err := ssh.NewSignerFromKey(priv)
		p.must(err)
		path := filepath.Join(t.TempDir(), secrets.Name)
		v, err := secrets.Create(path, signer, "")
		p.must(err)
		// The file of the items kept here beside the vault file: a stop of
		// the vault file's folder stops both.
		here := filepath.Join(filepath.Dir(path), secrets.HereName)
		v.KeepHereAt(here)
		p.files[m] = &vaultFile{path: path, signer: signer, here: here, v: v}
	}
	return p
}

// letInAll turns syncing on at the laptop and lets the others in.
func (p *secretsPlay) letInAll() {
	p.t.Helper()
	p.on(p.desktop, p.third)
}

func (p *secretsPlay) vault(m *Member) *secrets.Vault { return p.files[m].v }

// reopen opens m's vault file again, as a kakel started again does.
func (p *secretsPlay) reopen(m *Member) {
	p.t.Helper()
	f := p.files[m]
	v, err := secrets.Open(f.path)
	p.must(err)
	v.KeepHereAt(f.here)
	p.must(v.Unlock([]ssh.Signer{f.signer}))
	f.v = v
}

// settle settles m's synced secrets, which must work.
func (p *secretsPlay) settle(m *Member) SecretsReport {
	p.t.Helper()
	rep, err := m.SettleSecrets(p.u(m), p.vault(m))
	if err != nil {
		p.t.Fatalf("%s settles: %v", m.Info.DeviceName, err)
	}
	return rep
}

// round has each of ms, or all, settle and sync, until nothing more comes or
// goes, and settle once more.
func (p *secretsPlay) round(ms ...*Member) {
	p.t.Helper()
	if len(ms) == 0 {
		ms = p.all()
	}
	settle := func(m *Member) int {
		rep, err := m.SettleSecrets(p.u(m), p.vault(m))
		if err != nil && !errors.Is(err, ErrNotReader) && !errors.Is(err, ErrSecretsOff) {
			p.t.Fatalf("%s settles: %v", m.Info.DeviceName, err)
		}
		return rep.Sent
	}
	for range 8 {
		moved := 0
		for _, m := range ms {
			moved += settle(m)
			rep := p.syncPaced(m)
			moved += rep.Took + rep.Sent
		}
		if moved == 0 {
			break
		}
	}
	for _, m := range ms {
		settle(m)
	}
}

// syncPaced syncs m, which must work, waiting where the hub has too much asked
// of it.
func (p *secretsPlay) syncPaced(m *Member) SyncReport {
	p.t.Helper()
	var rep SyncReport
	p.must(paced(func() error {
		c, err := m.Client()
		if err != nil {
			return err
		}
		defer c.Close()
		_, rep, err = m.Sync(ctxOf(p.t), c, 0)
		return err
	}))
	return rep
}

// put saves an item in m's vault, as the page does, and returns it.
func (p *secretsPlay) put(m *Member, name, value string) secrets.Item {
	p.t.Helper()
	it, err := p.vault(m).Put(secrets.Item{Name: name, Kind: secrets.Password, User: "robin"}, value)
	p.must(err)
	return it
}

// change saves a new value of the item named name in m's vault.
func (p *secretsPlay) change(m *Member, name, value string) {
	p.t.Helper()
	it, ok := p.item(m, name)
	if !ok {
		p.t.Fatalf("%s has no %s", m.Info.DeviceName, name)
	}
	_, err := p.vault(m).Put(it.Item, value)
	p.must(err)
}

// item is the item named name in m's vault.
func (p *secretsPlay) item(m *Member, name string) (secrets.Export, bool) {
	p.t.Helper()
	all, err := p.vault(m).Everything()
	p.must(err)
	at := slices.IndexFunc(all, func(e secrets.Export) bool { return e.Name == name })
	if at < 0 {
		return secrets.Export{}, false
	}
	return all[at], true
}

// has is what m's vault has, "name=value" each, sorted.
func (p *secretsPlay) has(m *Member) []string {
	p.t.Helper()
	all, err := p.vault(m).Everything()
	p.must(err)
	var out []string
	for _, e := range all {
		out = append(out, e.Name+"="+e.Value)
	}
	slices.Sort(out)
	return out
}

// same checks that each of ms has want.
func (p *secretsPlay) same(want []string, ms ...*Member) {
	p.t.Helper()
	slices.Sort(want)
	for _, m := range ms {
		if got := p.has(m); !slices.Equal(got, want) {
			p.t.Errorf("%s has %q, not %q", m.Info.DeviceName, got, want)
		}
	}
}

// heldOf opens m's copy held of the record id.
func heldOf(t *testing.T, p *secretsPlay, m *Member, id string) secretCopy {
	t.Helper()
	sl, ok, err := m.Store.Record(id)
	if err != nil || !ok {
		t.Fatalf("%s holds no %s: %v", m.Info.DeviceName, id, err)
	}
	ring, _ := m.SecretsKeys(p.u(m))
	dring, err := m.Store.Keyring(m.Keys.Box)
	p.must(err)
	st := &settling{m: m, r: roster(t, m), dring: dring, ring: ring}
	return st.open(sl, nil, false)
}

// recordOf is the record of the item named name in m's vault.
func (p *secretsPlay) recordOf(m *Member, name string) string {
	p.t.Helper()
	it, ok := p.item(m, name)
	if !ok {
		p.t.Fatalf("%s has no %s", m.Info.DeviceName, name)
	}
	view, err := p.vault(m).SyncedView(roster(p.t, m).Network, m.Info.Device)
	p.must(err)
	for _, mk := range view.State.Marks {
		if mk.Item == it.ID {
			return mk.Record
		}
	}
	p.t.Fatalf("%s's %s isn't synced", m.Info.DeviceName, name)
	return ""
}

// Rows 20 and 21: an edit goes up, and comes to the others.
func TestSecretsEditGoesUp(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	if rep := p.settle(p.laptop); rep.Sent != 1 {
		t.Errorf("a new item sends %d", rep.Sent)
	}
	p.round()
	p.same([]string{"GitHub=one"}, p.all()...)
	p.change(p.desktop, "GitHub", "two")
	p.settle(p.desktop)
	syncOK(t, p.desktop)
	syncOK(t, p.laptop)
	if rep := p.settle(p.laptop); rep.Changed != 1 || rep.Sent != 0 {
		t.Errorf("an edit that came is said as %+v", rep)
	}
	p.round()
	p.same([]string{"GitHub=two"}, p.all()...)
	// Settled again, nothing changes and nothing goes up.
	for _, m := range p.all() {
		if rep := p.settle(m); !reflect.DeepEqual(rep, SecretsReport{Records: rep.Records}) {
			t.Errorf("%s settles again: %+v", m.Info.DeviceName, rep)
		}
	}
}

// Two changes made apart are both kept, whichever clock is later.
func TestTwoChangesApartAreBothKept(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "laptop's")
	p.settle(p.laptop)
	p.change(p.desktop, "GitHub", "desktop's")
	p.settle(p.desktop)
	p.round()
	got := p.has(p.laptop)
	p.same(got, p.all()...)
	if len(got) != 2 || !slices.ContainsFunc(got, func(s string) bool { return strings.HasSuffix(s, "=laptop's") }) ||
		!slices.ContainsFunc(got, func(s string) bool { return strings.HasSuffix(s, "=desktop's") }) {
		t.Errorf("two changes apart leave %q", got)
	}
	if !slices.Contains(got, "GitHub (laptop)=laptop's") && !slices.Contains(got, "GitHub (desktop)=desktop's") {
		t.Errorf("the second isn't named after its computer: %q", got)
	}
}

// Row 22: an item missing from the file is put back.
func TestAMissingItemIsPutBack(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	it := p.put(p.laptop, "GitHub", "one")
	p.round()
	p.must(p.vault(p.laptop).Remove(it.ID))
	if rep := p.settle(p.laptop); rep.PutBack != 1 || rep.Sent != 0 {
		t.Errorf("a missing item is said as %+v", rep)
	}
	p.round()
	p.same([]string{"GitHub=one"}, p.all()...)
}

// Row 23: Remove deletes on all, and Recently deleted puts it back.
func TestSecretsRemoveAndRestore(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	it := p.put(p.laptop, "GitHub", "one")
	p.put(p.laptop, "Mail", "two")
	p.round()
	if _, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), it.ID); err != nil {
		t.Fatal(err)
	}
	p.same([]string{"Mail=two"}, p.laptop)
	p.round()
	p.same([]string{"Mail=two"}, p.all()...)
	gone, err := p.desktop.RecentlyDeleted(p.u(p.desktop), p.vault(p.desktop))
	p.must(err)
	if len(gone) != 1 || gone[0].Name != "GitHub" || gone[0].From != "laptop" {
		t.Fatalf("Recently deleted has %+v", gone)
	}
	if _, err := p.desktop.RestoreSecret(p.u(p.desktop), p.vault(p.desktop), gone[0].Record); err != nil {
		t.Fatal(err)
	}
	p.round()
	p.same([]string{"GitHub=one", "Mail=two"}, p.all()...)
	if gone, _ := p.third.RecentlyDeleted(p.u(p.third), p.vault(p.third)); len(gone) != 0 {
		t.Errorf("put back, it is in Recently deleted still: %+v", gone)
	}
	// A plain item isn't synced, so Remove of the page goes to the file.
	if _, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), "0000000000000000"); !errors.Is(err, errNotSynced) {
		t.Errorf("an item that isn't synced is removed: %v", err)
	}
}

// Row 11: 30 days on, a marker is all that is left, on every kakel the same.
func TestAfterThirtyDaysAMarker(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	it := p.put(p.laptop, "GitHub", "one")
	p.round()
	id := p.recordOf(p.laptop, "GitHub")
	_, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), it.ID)
	p.must(err)
	p.round()
	// One jump of 30 days counts as a week: the clock may have been set right.
	undo := SetNow(func() time.Time { return time.Now().Add(network.SecretsKeptGone + time.Hour) })
	p.round()
	undo()
	if c := heldOf(t, p, p.laptop, id); c.ver.Marker() {
		t.Error("one jump of the clock makes a marker")
	}
	// Each week counted, as a kakel that runs does.
	for week := 1; week <= 4; week++ {
		ahead := network.SecretsKeptGone + time.Hour + time.Duration(week)*7*24*time.Hour
		undo := SetNow(func() time.Time { return time.Now().Add(ahead) })
		p.round()
		undo()
	}
	for _, m := range p.all() {
		if c := heldOf(t, p, m, id); c.is != copyOpen || !c.ver.Marker() {
			t.Errorf("%s holds %+v", m.Info.DeviceName, c.ver)
		}
		if gone, _ := m.RecentlyDeleted(p.u(m), p.vault(m)); len(gone) != 0 {
			t.Errorf("after 30 days, Recently deleted has %d", len(gone))
		}
	}
}

// Row 24: the first time, equal ones become one, others are kept twice.
func TestTheFirstTimeBothHaveSome(t *testing.T) {
	p := newSecretsPlay(t)
	p.on()
	gh, err := p.vault(p.laptop).Put(secrets.Item{Name: "GitHub", Kind: secrets.Password, User: "robin", Logins: []string{"robin@a"}}, "same")
	p.must(err)
	_ = gh
	p.put(p.laptop, "Mail", "laptop's")
	p.settle(p.laptop)
	syncOK(t, p.laptop)
	_, err = p.vault(p.desktop).Put(secrets.Item{Name: "GitHub", Kind: secrets.Password, User: "robin", Logins: []string{"robin@b"}}, "same")
	p.must(err)
	p.put(p.desktop, "Mail", "desktop's")
	p.put(p.desktop, "Bank", "only here")
	_, err = p.vault(p.desktop).Put(secrets.Item{Name: "id_ed25519", Kind: secrets.Passphrase, File: "/home/robin/.ssh/id_ed25519"}, "never synced")
	p.must(err)
	p.letIn(p.laptop, p.desktop)
	rep := p.settle(p.desktop)
	if rep.Joined != 1 || rep.KeptTwice != 1 || rep.Added != 1 {
		t.Errorf("the first time is said as %+v: %s", rep, rep.Words())
	}
	p.round(p.laptop, p.desktop)
	want := []string{"Bank=only here", "GitHub=same", "Mail=laptop's", "Mail (desktop)=desktop's"}
	p.same(want, p.laptop)
	p.same(append(want, "id_ed25519=never synced"), p.desktop)
	got, _ := p.item(p.laptop, "GitHub")
	if !slices.Equal(got.Logins, []string{"robin@a", "robin@b"}) {
		t.Errorf("the places to sign in are %q", got.Logins)
	}
}

// Row 26: Keep on this computer only.
func TestKeptHere(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	gh := p.put(p.laptop, "GitHub", "one")
	mail := p.put(p.laptop, "Mail", "two")
	p.round()
	// The others keep theirs.
	_, _, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
	p.must(err)
	p.change(p.laptop, "GitHub", "here alone")
	// The others don't.
	_, _, err = p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), mail.ID, false)
	p.must(err)
	p.round()
	p.same([]string{"GitHub=here alone", "Mail=two"}, p.laptop)
	p.same([]string{"GitHub=one"}, p.desktop, p.third)
	p.change(p.desktop, "GitHub", "theirs")
	p.round()
	p.same([]string{"GitHub=here alone", "Mail=two"}, p.laptop)
	p.same([]string{"GitHub=theirs"}, p.desktop, p.third)
}

// Row 27: a backup put back. What it has that was sent is older; what it has
// that wasn't is kept beside.
func TestABackupIsPutBack(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	backup, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	p.change(p.desktop, "GitHub", "two")
	p.round()
	p.must(os.WriteFile(p.files[p.laptop].path, backup, 0o600))
	p.reopen(p.laptop)
	p.same([]string{"GitHub=one"}, p.laptop)
	p.round()
	p.same([]string{"GitHub=two"}, p.all()...)

	// An edit in the backup that never went up.
	p.change(p.laptop, "GitHub", "three")
	backup, err = os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	p.round()
	p.change(p.desktop, "GitHub", "four")
	p.round()
	p.must(os.WriteFile(p.files[p.laptop].path, backup, 0o600))
	p.reopen(p.laptop)
	p.round()
	got := p.has(p.desktop)
	p.same(got, p.all()...)
	if len(got) != 2 || !slices.ContainsFunc(got, func(s string) bool { return strings.HasSuffix(s, "=three") }) ||
		!slices.ContainsFunc(got, func(s string) bool { return strings.HasSuffix(s, "=four") }) {
		t.Errorf("after the backup there are %q", got)
	}
}

// Row 25: a stop at any write of a settling loses nothing.
func TestAStopMidSaveLosesNothing(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	dirs := filepath.Dir(p.files[p.laptop].path)
	for n := 0; ; n++ {
		value := fmt.Sprintf("value %d", n)
		p.change(p.laptop, "GitHub", value)
		p.put(p.laptop, fmt.Sprint("New ", n), value)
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
		for _, m := range p.all() {
			if got, _ := p.item(m, "GitHub"); got.Value != value {
				t.Fatalf("stopped after %d writes, %s has %q", n, m.Info.DeviceName, got.Value)
			}
			if got, _ := p.item(m, fmt.Sprint("New ", n)); got.Value != value {
				t.Fatalf("stopped after %d writes, %s lacks the new one", n, m.Info.DeviceName)
			}
		}
		p.same(p.has(p.laptop), p.all()...)
		if !stopped {
			if n < 3 {
				t.Fatalf("a settling is only %d writes", n)
			}
			return
		}
	}
}

// Row 6, and a stop anywhere in the settling: the desktop changes X and syncs,
// the third changes it apart and syncs without settling, so the desktop's copy
// waits beside, and a settling at the third stops after n writes. Both values
// stay on every computer: the item of its own goes in before the record whose
// line names the version it keeps. Which of the two records is written first
// went by their random IDs, so each n is played a few times.
func TestAStopWhileTwoMadeApartAreSettledLosesNothing(t *testing.T) {
	for n := 0; ; n++ {
		stopped := false
		for try := range 3 {
			p := newSecretsPlay(t)
			p.letInAll()
			p.put(p.desktop, "X", "four")
			p.round()
			p.change(p.desktop, "X", "fourteen")
			p.round(p.laptop, p.desktop)
			p.change(p.third, "X", "sixteen")
			syncOK(t, p.third)
			s, _ := stopAfter(p.third.Dir, n, nil, func() error {
				_, err := p.third.SettleSecrets(p.u(p.third), p.vault(p.third))
				return err
			})
			stopped = stopped || s
			if s {
				p.reopen(p.third)
			}
			p.round()
			p.round()
			for _, m := range p.all() {
				got := p.has(m)
				for _, v := range []string{"fourteen", "sixteen"} {
					if !slices.ContainsFunc(got, func(s string) bool { return strings.HasSuffix(s, "="+v) }) {
						t.Fatalf("stopped after %d writes (try %d), %s lost %s: %q", n, try, m.Info.DeviceName, v, got)
					}
				}
			}
			p.same(p.has(p.third), p.all()...)
		}
		if !stopped {
			if n < 3 {
				t.Fatalf("a settling is only %d writes", n)
			}
			return
		}
	}
}

// Row 21: a stop anywhere in a settling, then another edit on the same
// computer: one item, of the last value, and nothing kept twice.
func TestAStopBetweenTheStoreAndTheFileThenAnEdit(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	dirs := filepath.Dir(p.files[p.laptop].path)
	for n := 0; ; n++ {
		stopped := false
		for _, dir := range []string{filepath.Dir(p.laptop.Dir), dirs} {
			p.change(p.laptop, "GitHub", fmt.Sprintf("first %d %s", n, filepath.Base(dir)))
			s, _ := stopAfter(dir, n, nil, func() error {
				_, err := p.laptop.SettleSecrets(p.u(p.laptop), p.vault(p.laptop))
				return err
			})
			stopped = stopped || s
			p.reopen(p.laptop)
			value := fmt.Sprintf("second %d %s", n, filepath.Base(dir))
			p.change(p.laptop, "GitHub", value)
			p.round()
			p.same([]string{"GitHub=" + value}, p.all()...)
		}
		if !stopped {
			return
		}
	}
}

// Row 19: a locked kakel keeps what comes beside, settles nothing, and its
// own edit waiting doesn't go over another's by the clock.
func TestALockedKakelSettlesNothing(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	id := p.recordOf(p.laptop, "GitHub")
	// The laptop's edit waits in its outbox, made first; the desktop's, made
	// later, goes up first. Then the laptop is locked.
	p.change(p.laptop, "GitHub", "laptop's")
	p.settle(p.laptop)
	p.change(p.desktop, "GitHub", "desktop's")
	p.settle(p.desktop)
	syncOK(t, p.desktop)
	syncOK(t, p.laptop)
	syncOK(t, p.laptop)
	if c := heldOf(t, p, p.laptop, id); c.ver.Item.Value != "laptop's" {
		t.Errorf("locked, the laptop holds %q", c.ver.Item.Value)
	}
	beside, err := p.laptop.Store.Beside()
	p.must(err)
	if len(beside[id]) == 0 {
		t.Error("locked, the laptop keeps nothing beside")
	}
	// The edit waits, and the page of the earlier value it made (#517).
	if p.laptop.Waiting() != 2 {
		t.Errorf("locked, the laptop's edit and its page don't wait: %d", p.laptop.Waiting())
	}
	syncOK(t, p.third)
	if c := heldOf(t, p, p.third, id); c.is != copyWaits && c.ver.Item != nil && c.ver.Item.Value == "laptop's" {
		t.Error("the laptop's edit went over the desktop's on the hub")
	}
	// Unlocked, both are kept.
	p.round()
	got := p.has(p.laptop)
	p.same(got, p.all()...)
	if len(got) != 2 {
		t.Errorf("after the unlock there are %q", got)
	}
}

// Row 14: a copy sealed with a key this kakel hasn't got waits, and nothing is
// written. One above every key the roster has waits only until a sync finds the
// roster current: then it is junk, and holds nothing back.
func TestSecretsWaitForTheKey(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	ring, err := p.desktop.SecretsKeys(p.u(p.desktop))
	p.must(err)
	future := network.NumberedKey{Epoch: ring[0].Epoch + 1000, Key: network.SecretsKey{7}}
	id := network.NewSecretID()
	v := network.SecretVersion{V: network.NewSecretID(), By: p.desktop.Info.Device, At: 1,
		Item: &network.SecretItem{Kind: "password", Name: "Later", Value: "x"}}
	p.writeRaw(p.desktop, id, func() (json.RawMessage, error) {
		return network.SealSecret(roster(t, p.desktop).Network, id, v, future)
	}, false)
	// As a sync keeps it whose roster isn't current yet.
	sl, ok, err := p.desktop.Store.Record(id)
	if err != nil || !ok {
		t.Fatalf("the desktop holds no copy: %v", err)
	}
	if _, err := p.laptop.Store.PutBeside(sl); err != nil {
		t.Fatal(err)
	}
	rep := p.settle(p.laptop)
	if rep.Waiting != 1 || rep.Sent != 0 {
		t.Errorf("a copy sealed with a later key is said as %+v", rep)
	}
	if beside, _ := p.laptop.Store.Beside(); len(beside[id]) != 1 {
		t.Error("it doesn't wait beside")
	}
	p.same(nil, p.laptop)
	// A sync with the roster current: no such key is, and it waits no more.
	syncOK(t, p.desktop)
	syncOK(t, p.laptop)
	if beside, _ := p.laptop.Store.Beside(); len(beside[id]) != 0 {
		t.Error("with the roster current, it still waits")
	}
	if rep := p.settle(p.laptop); rep.Waiting != 0 {
		t.Errorf("with the roster current it is said as %+v", rep)
	}
	p.same(nil, p.laptop)
}

// writeRaw writes body as m's record id of kind secret, over the copy held,
// into the outbox. deleted makes it a network deletion.
func (p *secretsPlay) writeRaw(m *Member, id string, body func() (json.RawMessage, error), deleted bool) {
	p.t.Helper()
	var raw json.RawMessage
	if body != nil {
		var err error
		raw, err = body()
		p.must(err)
	}
	r := roster(p.t, m)
	dring, err := m.Store.Keyring(m.Keys.Box)
	p.must(err)
	held, ok, err := m.Store.Record(id)
	p.must(err)
	rec := network.Record{ID: id, Kind: network.KindSecret, Revision: 1, Writer: m.Info.Device, Time: 1, Body: raw, Deleted: deleted}
	if deleted {
		rec.Body = nil
	}
	var over []byte
	if ok {
		rec.Revision, over = held.Revision+1, held.Sig
	}
	sl, err := m.sealWith(r, dring, rec)
	p.must(err)
	p.must(m.Store.Settle(sl, over))
}

// Row 15: after a new key, each is sealed again, once.
func TestSecretsSealedAgain(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.put(p.laptop, "Mail", "two")
	p.round()
	id := p.recordOf(p.desktop, "GitHub")
	was := heldOf(t, p, p.desktop, id).epoch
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
		if c := heldOf(t, p, m, id); c.is != copyOpen || c.epoch <= was {
			t.Errorf("%s holds one sealed with %d, after %d", m.Info.DeviceName, c.epoch, was)
		}
	}
	p.round(p.laptop, p.desktop)
	p.same([]string{"GitHub=one", "Mail=two"}, p.laptop, p.desktop)
}

// Row 16: junk, and a network deletion of a secret, are written over.
func TestSecretsJunkIsWrittenOver(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.put(p.laptop, "Mail", "two")
	p.round()
	gh, mail := p.recordOf(p.laptop, "GitHub"), p.recordOf(p.laptop, "Mail")
	ring, err := p.desktop.SecretsKeys(p.u(p.desktop))
	p.must(err)
	p.writeRaw(p.desktop, gh, func() (json.RawMessage, error) {
		return json.Marshal(network.SecretBody{Epoch: ring[0].Epoch, Box: bytes.Repeat([]byte{1}, 300)})
	}, false)
	p.writeRaw(p.desktop, mail, nil, true)
	syncOK(t, p.desktop)
	syncOK(t, p.laptop)
	rep := p.settle(p.laptop)
	if rep.Junk != 2 || rep.Sent != 2 {
		t.Errorf("junk is said as %+v", rep)
	}
	p.round()
	p.same([]string{"GitHub=one", "Mail=two"}, p.all()...)
}

// The play: three kakels edit, remove, lock, go away, change keys, put a backup
// back, stop in the middle of a save, keep items on one computer only, have an
// older kakel save the file without the marks, have their clocks moved by up to 40 days either way, and one is removed
// from the network, at random. No value ever typed may be missing from the
// items of the vault files and Recently deleted together, but one typed over on
// the same computer, or one that never left a computer removed or a backup put
// back. No value typed in an item kept on one computer may ever be on another.
// Set KAKEL_SECRETS_SEEDS for more seeds, and KAKEL_SECRETS_TRACE to a file
// to follow each item (with KAKEL_SECRETS_TRACE_MORE, the marks too).
func TestSecretsPlay(t *testing.T) {
	seeds := []int64{1, 2, 3}
	if s := os.Getenv("KAKEL_SECRETS_SEEDS"); s != "" {
		seeds = nil
		for _, f := range strings.Fields(s) {
			var n int64
			if _, err := fmt.Sscan(f, &n); err != nil {
				t.Fatalf("KAKEL_SECRETS_SEEDS: %v", err)
			}
			seeds = append(seeds, n)
		}
	}
	for _, seed := range seeds {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) { playSecrets(t, seed, 200) })
	}
}
