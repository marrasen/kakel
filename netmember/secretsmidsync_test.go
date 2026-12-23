package netmember

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// nowhereBut checks that no vault of ms has an item with value.
func (p *secretsPlay) nowhereBut(value string, ms ...*Member) {
	p.t.Helper()
	for _, m := range ms {
		for _, s := range p.has(m) {
			if strings.HasSuffix(s, "="+value) {
				p.t.Errorf("the value kept on one computer only is on %s, as %q", m.Info.DeviceName, s)
			}
		}
	}
}

// olderSave saves m's vault file as an older kakel that had it open does: as
// version 1, without the sync marks. It never had what is kept on this
// computer only, which isn't in the vault file.
func (p *secretsPlay) olderSave(m *Member) {
	p.t.Helper()
	p.must(p.vault(m).StopSyncing(roster(p.t, m).Network, m.Info.Device))
}

// keptHere reports whether the item named name in m's vault is kept there only.
func (p *secretsPlay) keptHere(m *Member, name string) bool {
	p.t.Helper()
	it, ok := p.item(m, name)
	return ok && it.Here
}

// inFile are the items of m's vault file, without those kept on m only.
func (p *secretsPlay) inFile(m *Member) []secrets.Export {
	p.t.Helper()
	view, err := p.vault(m).SyncedView(roster(p.t, m).Network, m.Info.Device)
	p.must(err)
	return view.Items
}

// keep keeps m's item named name on m only, which must work, and returns its
// ID from now on.
func (p *secretsPlay) keep(m *Member, name string, othersKeep bool) string {
	p.t.Helper()
	it, ok := p.item(m, name)
	if !ok {
		p.t.Fatalf("%s has no %s", m.Info.DeviceName, name)
	}
	id, _, err := m.KeepSecretHere(p.u(m), p.vault(m), it.ID, othersKeep)
	p.must(err)
	return id
}

// Row 26: an item kept on this computer only, and an older kakel that had the
// vault file open saves it once more, without the marks. It never had the kept
// item, which isn't in the vault file: the item stays here, kept here, and the
// record the others keep isn't added here as another item.
func TestAKeptItemStaysHereWhenAnOlderKakelSaves(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "here-alone-secret")
	p.round()
	p.same([]string{"GitHub=one"}, p.desktop, p.third)

	p.olderSave(p.laptop)
	p.round()
	p.round()
	p.same([]string{"GitHub=here-alone-secret"}, p.laptop)
	p.same([]string{"GitHub=one"}, p.desktop, p.third)
	if !p.keptHere(p.laptop, "GitHub") {
		t.Errorf("the item isn't kept here")
	}
	// Once more, after another edit and a rename.
	it, _ := p.item(p.laptop, "GitHub")
	it.Name = "GitHub at work"
	_, err := p.vault(p.laptop).Put(it.Item, "here-alone-again")
	p.must(err)
	p.olderSave(p.laptop)
	p.round()
	p.round()
	p.same([]string{"GitHub at work=here-alone-again"}, p.laptop)
	p.nowhereBut("here-alone-again", p.desktop, p.third)
	p.nowhereBut("here-alone-secret", p.desktop, p.third)
	if !p.keptHere(p.laptop, "GitHub at work") {
		t.Errorf("the item isn't kept here")
	}
	// The others' later edits stay theirs.
	p.change(p.desktop, "GitHub", "theirs")
	p.round()
	p.same([]string{"GitHub at work=here-alone-again"}, p.laptop)
	p.same([]string{"GitHub=theirs"}, p.desktop, p.third)
}

// Row 26, where the others were asked to remove theirs.
func TestAKeptItemTheOthersRemovedStaysHereWhenAnOlderKakelSaves(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.put(p.laptop, "Mail", "two")
	p.round()
	p.keep(p.laptop, "GitHub", false)
	p.change(p.laptop, "GitHub", "here-alone-secret")
	p.round()
	p.same([]string{"Mail=two"}, p.desktop, p.third)
	p.olderSave(p.laptop)
	p.round()
	p.round()
	p.same([]string{"GitHub=here-alone-secret", "Mail=two"}, p.laptop)
	p.same([]string{"Mail=two"}, p.desktop, p.third)
}

// Row 27: a backup of the vault file from before the item was kept here is
// put back. It has the synced item, as it was then, with this computer's mark:
// that comes back as the synced item it is, beside the kept one, which stays
// here. What is typed in the kept one isn't sent.
func TestABackupFromBeforeKeepHereBringsTheSyncedOneBackBeside(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	backup, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	id := p.keep(p.laptop, "GitHub", true)
	p.round()
	p.must(os.WriteFile(p.files[p.laptop].path, backup, 0o600))
	p.reopen(p.laptop)
	p.round()
	p.same([]string{"GitHub=one", "GitHub=one"}, p.laptop)
	if s, err := p.vault(p.laptop).Secret(id); err != nil || s != "one" {
		t.Fatalf("the kept one: %q, %v", s, err)
	}
	it, _ := p.item(p.laptop, "GitHub")
	if it.ID != id || !it.Here {
		t.Fatalf("the first GitHub isn't the kept one: %+v", it.Item)
	}
	_, err = p.vault(p.laptop).Put(it.Item, "here-alone-secret")
	p.must(err)
	p.round()
	p.round()
	p.same([]string{"GitHub=here-alone-secret", "GitHub=one"}, p.laptop)
	p.same([]string{"GitHub=one"}, p.desktop, p.third)
}

// Row 26: another program writes the vault file anew, without the marks, and
// gives the items new IDs. The kept item isn't in the vault file, so it stays
// here, and nothing of it is sent.
func TestAKeptItemWrittenAnewByAnotherProgramStaysHere(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.put(p.laptop, "Mail", "m")
	p.round()
	p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "here-alone-secret")
	p.round()
	p.writtenAnew(p.laptop, func([]secrets.Export) {})
	p.round()
	p.round()
	p.same([]string{"GitHub=here-alone-secret", "Mail=m"}, p.laptop)
	p.same([]string{"GitHub=one", "Mail=m"}, p.desktop, p.third)
	if !p.keptHere(p.laptop, "GitHub") {
		t.Errorf("the item isn't kept here")
	}
}

// Syncing turned off and on again keeps an item kept here, here.
func TestAKeptItemStaysHereWhenSyncingStopsAndStartsAgain(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "here-alone-secret")
	p.round()
	p.must(p.vault(p.laptop).StopSyncing(roster(t, p.laptop).Network, p.laptop.Info.Device))
	p.round()
	p.round()
	p.same([]string{"GitHub=here-alone-secret"}, p.laptop)
	p.same([]string{"GitHub=one"}, p.desktop, p.third)
}

// An item kept here is let go only by LetSecretSync: an edit that says it
// isn't kept here keeps it here still. Let go, it is the record it was again,
// and what it holds goes to the others as an edit of theirs.
func TestAKeptItemIsLetGoOnlyByLetSecretSync(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	id := p.keep(p.laptop, "GitHub", true)
	p.round()
	it, _ := p.item(p.laptop, "GitHub")
	it.Here = false
	_, err := p.vault(p.laptop).Put(it.Item, "here-alone-secret")
	p.must(err)
	p.round()
	if !p.keptHere(p.laptop, "GitHub") {
		t.Errorf("an edit let the item go")
	}
	p.same([]string{"GitHub=one"}, p.desktop, p.third)

	_, err = p.laptop.LetSecretSync(p.u(p.laptop), p.vault(p.laptop), id)
	p.must(err)
	p.round()
	p.same([]string{"GitHub=here-alone-secret"}, p.all()...)
	p.change(p.laptop, "GitHub", "for-all-now")
	p.round()
	p.round()
	if p.keptHere(p.laptop, "GitHub") {
		t.Errorf("an item let go is kept here again")
	}
	p.same([]string{"GitHub=for-all-now"}, p.all()...)
}

// Row 26: backups of the vault file put back, from before the item kept here
// was made and from after it was kept, never bring the record it was into the
// file here, and never the kept value anywhere.
func TestABackupPutBackDoesntBringTheKeptRecordIn(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "Mail", "m")
	p.round()
	before, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "kept-here-secret")
	p.round()
	p.olderSave(p.laptop)
	older, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	p.round()
	for _, b := range [][]byte{before, older} {
		p.must(os.WriteFile(p.files[p.laptop].path, b, 0o600))
		p.reopen(p.laptop)
		p.round()
		p.round()
		p.nowhereBut("kept-here-secret", p.desktop, p.third)
		p.same([]string{"GitHub=kept-here-secret", "Mail=m"}, p.laptop)
		if !p.keptHere(p.laptop, "GitHub") {
			t.Errorf("the kept item isn't kept here: %q", p.has(p.laptop))
		}
		p.same([]string{"GitHub=one", "Mail=m"}, p.desktop, p.third)
	}
}

// An item kept here while the others removed theirs, then removed here: it is
// gone, and nothing is sent. A new item with its value then syncs, as any new
// item does.
func TestRemovingAKeptItemTheOthersRemovedForgetsIt(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	id := p.keep(p.laptop, "GitHub", false)
	p.change(p.laptop, "GitHub", "same-value")
	p.round()
	_, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), id)
	p.must(err)
	if _, ok := p.item(p.laptop, "GitHub"); ok {
		t.Fatalf("the kept item is still here")
	}
	p.put(p.laptop, "Bank", "same-value")
	p.round()
	p.olderSave(p.laptop)
	p.round()
	p.round()
	if p.keptHere(p.laptop, "Bank") {
		t.Errorf("a new item is kept here, as a removed one had its value")
	}
	p.same([]string{"Bank=same-value"}, p.all()...)
	// One never synced, and not kept here, isn't for RemoveSecret.
	if _, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), "no-such-item"); !errors.Is(err, errNotSynced) {
		t.Errorf("RemoveSecret of no item: %v", err)
	}
}

// A backup of the vault file taken while an item was kept here, and the user
// removes the kept item and then puts the backup back: nothing comes back,
// and the kept value is nowhere.
func TestABackupAfterAKeptItemWasRemovedBringsNothingBack(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	id := p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "kept-here-secret")
	p.round()
	p.olderSave(p.laptop)
	backup, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	p.round()
	_, err = p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), id)
	p.must(err)
	p.round()
	p.must(os.WriteFile(p.files[p.laptop].path, backup, 0o600))
	p.reopen(p.laptop)
	p.round()
	p.round()
	p.nowhereBut("kept-here-secret", p.all()...)
	p.same(nil, p.laptop)
	p.same([]string{"GitHub=one"}, p.desktop, p.third)
}

// Two items with one value, one kept here and one synced, and another program
// writes the vault file anew with new IDs and no marks: the synced one syncs
// on, and the kept one stays here.
func TestOfTwoItemsWithOneValueTheKeptOneStaysHere(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "shared-value")
	p.put(p.laptop, "Aaa mail", "shared-value")
	p.round()
	p.writtenAnew(p.laptop, func(all []secrets.Export) {
		slices.SortFunc(all, func(a, b secrets.Export) int { return strings.Compare(a.Name, b.Name) })
	})
	p.round()
	p.round()
	if !p.keptHere(p.laptop, "GitHub") {
		t.Errorf("GitHub isn't kept here")
	}
	if p.keptHere(p.laptop, "Aaa mail") {
		t.Errorf("Aaa mail, synced, is kept here")
	}
	p.same([]string{"Aaa mail=shared-value", "GitHub=one"}, p.desktop, p.third)
}

// Notes that don't read in part are read as far as they do, and what doesn't
// read is logged, with no secret. Notes that don't read at all are logged, and
// started anew.
func TestNotesThatPartlyDontReadKeepTheRest(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.put(p.laptop, "Mail", "m")
	p.round()
	p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "kept-here-secret")
	p.round()
	raw, err := p.laptop.Store.SecretsNotes()
	p.must(err)
	var parts map[string]json.RawMessage
	p.must(json.Unmarshal(raw, &parts))
	parts["gone"] = json.RawMessage(`"not a map"`)
	parts["tick"] = json.RawMessage(`{}`)
	raw, err = json.Marshal(parts)
	p.must(err)
	p.must(p.laptop.Store.PutSecretsNotes(raw))
	said := &logged{}
	log.SetOutput(said)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	p.olderSave(p.laptop)
	p.round()
	p.round()
	log.SetOutput(os.Stderr)
	p.nowhereBut("kept-here-secret", p.desktop, p.third)
	if !p.keptHere(p.laptop, "GitHub") {
		t.Errorf("the kept item isn't kept here")
	}
	out := said.String()
	for _, want := range []string{"(gone)", "(tick)"} {
		if !strings.Contains(out, want) {
			t.Errorf("the log doesn't say %q: %s", want, out)
		}
	}
	for _, secret := range []string{"kept-here-secret", "GitHub"} {
		if strings.Contains(out, secret) {
			t.Errorf("the log says %q", secret)
		}
	}
	said = &logged{}
	log.SetOutput(said)
	p.must(p.laptop.Store.PutSecretsNotes([]byte("{not json")))
	p.round()
	log.SetOutput(os.Stderr)
	if !strings.Contains(said.String(), "the notes of the synced passwords, notes and SSH keys don't read, and are started anew") {
		t.Errorf("notes that don't read aren't logged: %s", said.String())
	}
	p.nowhereBut("kept-here-secret", p.desktop, p.third)
}

// A file of the items kept here that doesn't read is logged, kept as it is,
// and said: the rest syncs on, and nothing kept here goes anywhere.
func TestAKeptFileThatDoesntReadIsSaidAndKept(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.put(p.laptop, "Mail", "m")
	p.round()
	p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "kept-here-secret")
	p.round()
	here := p.files[p.laptop].here
	p.must(os.WriteFile(here, []byte("{not json"), 0o600))
	said := &logged{}
	log.SetOutput(said)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	p.reopen(p.laptop)
	p.change(p.laptop, "Mail", "m2")
	p.round()
	log.SetOutput(os.Stderr)
	if p.vault(p.laptop).HereTrouble() == "" {
		t.Errorf("nothing says the items kept here can't be read")
	}
	if !strings.Contains(said.String(), "can't be read, and are left as they are") {
		t.Errorf("not logged: %s", said.String())
	}
	if raw, _ := os.ReadFile(here); string(raw) != "{not json" {
		t.Errorf("the file is written over: %q", raw)
	}
	p.same([]string{"GitHub=one", "Mail=m2"}, p.desktop, p.third)
	p.nowhereBut("kept-here-secret", p.all()...)
}

// An item that stays here as it was made too long here, and that the others
// change since, is said to be behind (SecretOut.Behind).
func TestAnItemThatStaysHereSaysTheOthersChangedIt(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	it, _ := p.item(p.laptop, "GitHub")
	it.Logins = []string{strings.Repeat("l", network.MostSecretLogin+1)}
	_, err := p.vault(p.laptop).Put(it.Item, "one")
	p.must(err)
	rep := p.settle(p.laptop)
	if len(rep.Out) != 1 || rep.Out[0].Why != NotSyncedLogin || rep.Out[0].Behind {
		t.Fatalf("before the others changed it, Out is %+v", rep.Out)
	}
	p.change(p.desktop, "GitHub", "theirs")
	p.round(p.desktop)
	syncOK(t, p.laptop)
	rep = p.settle(p.laptop)
	if len(rep.Out) != 1 || rep.Out[0].Item != it.ID || !rep.Out[0].Behind {
		t.Errorf("after the others changed it, Out is %+v", rep.Out)
	}
}

// syncGap is Sync, step by step as it is, with gap run between the roster and
// the records: as another kakel acts while this one syncs.
func syncGap(t *testing.T, m *Member, gap func()) SyncReport {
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
	if err := s.mend(ctx); err != nil {
		t.Fatal(err)
	}
	return rep
}

// noneWontOpen checks that rep says of no copy that it won't open.
func noneWontOpen(t *testing.T, rep SyncReport) {
	t.Helper()
	for _, s := range slices.Concat(rep.Mended, rep.Problems) {
		if strings.Contains(s, "won't open") {
			t.Errorf("a false message: %s", s)
		}
	}
}

// The laptop removes the third, which gives the secrets a new key, and edits and
// adds an item, while the desktop is between taking the roster and the records.
// The copies sealed with the new key aren't junk: nothing is written over, and
// nothing false is said.
func TestANewKeyAndRemovalWhileSyncingIsNotJunk(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	rep := syncGap(t, p.desktop, func() {
		u := p.u(p.laptop)
		if _, err := p.laptop.Remove(ctxOf(t), RemoveRequest{Device: p.third.Info.Device, Admin: u.Admin, Vault: u.Vault}); err != nil {
			t.Fatal(err)
		}
		_ = paced(func() error { _, err := p.laptop.MendSecrets(ctxOf(t), p.u(p.laptop)); return err })
		p.change(p.laptop, "GitHub", "two")
		p.put(p.laptop, "Bank", "new-item")
		p.round(p.laptop)
	})
	noneWontOpen(t, rep)
	p.settle(p.desktop)
	p.round(p.desktop)
	p.round(p.laptop, p.desktop)
	p.same([]string{"Bank=new-item", "GitHub=two"}, p.laptop, p.desktop)
}

// As above, but only the secrets key is made new in the gap: the removal came
// first, where the secrets were locked, and said a new key is due. The desktop
// takes the laptop's edits in the same sync, and doesn't write its old copy over
// them on the hub.
func TestANewSecretsKeyWhileSyncingIsNotJunk(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	u := p.u(p.laptop)
	if _, err := p.laptop.Remove(ctxOf(t), RemoveRequest{Device: p.third.Info.Device, Admin: u.Admin}); err != nil {
		t.Fatal(err)
	}
	syncOK(t, p.desktop)
	before := roster(t, p.desktop).Secrets.Epoch
	rep := syncGap(t, p.desktop, func() {
		_ = paced(func() error { _, err := p.laptop.MendSecrets(ctxOf(t), p.u(p.laptop)); return err })
		p.change(p.laptop, "GitHub", "two")
		p.put(p.laptop, "Bank", "new-item")
		p.round(p.laptop)
		if roster(t, p.laptop).Secrets.Epoch <= before {
			t.Fatalf("the secrets have no new key")
		}
	})
	noneWontOpen(t, rep)
	if _, err := p.desktop.SettleSecrets(p.u(p.desktop), p.vault(p.desktop)); err != nil {
		t.Fatal(err)
	}
	p.same([]string{"Bank=new-item", "GitHub=two"}, p.desktop)
	p.round(p.laptop, p.desktop)
	p.same([]string{"Bank=new-item", "GitHub=two"}, p.laptop, p.desktop)
}

// A copy sealed with a key above every one the roster has, that comes while the
// desktop is between the roster and the records, is still junk once the roster
// is taken again: it is written over, and the item goes on.
func TestAFakeEpochWhileSyncingIsStillJunk(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	id := p.recordOf(p.laptop, "GitHub")
	rep := syncGap(t, p.desktop, func() {
		p.writeRaw(p.third, id, func() (json.RawMessage, error) {
			return json.Marshal(network.SecretBody{Epoch: 1 << 60, Box: bytes.Repeat([]byte{1}, 300)})
		}, false)
		syncOK(t, p.third)
	})
	if !slices.ContainsFunc(rep.Mended, func(s string) bool { return strings.Contains(s, "went over it") }) {
		t.Errorf("the junk isn't written over: %q", rep.Mended)
	}
	p.change(p.laptop, "GitHub", "two")
	p.round(p.laptop, p.desktop)
	p.round(p.laptop, p.desktop)
	p.same([]string{"GitHub=two"}, p.laptop, p.desktop)
}
