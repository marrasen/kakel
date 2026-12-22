package netmember

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"os"
	"reflect"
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
// version 1, without the sync marks, and without Keep on this computer only.
func (p *secretsPlay) olderSave(m *Member) {
	p.t.Helper()
	p.must(p.vault(m).StopSyncing(roster(p.t, m).Network, m.Info.Device))
	all, err := p.vault(m).Everything()
	p.must(err)
	for _, it := range all {
		if it.KeepHere {
			it.KeepHere = false
			_, err := p.vault(m).Put(it.Item, it.Value)
			p.must(err)
		}
	}
}

// keptHere reports whether the item named name in m's vault is kept there only.
func (p *secretsPlay) keptHere(m *Member, name string) bool {
	p.t.Helper()
	it, ok := p.item(m, name)
	return ok && it.KeepHere
}

// Row 29: an item kept on this computer only, and an older kakel that had the
// vault file open saves it once more, without the marks and without Keep on this
// computer only. The item stays here, kept here, and the record the others keep
// isn't added here as another item. Also after the older kakel renamed it and
// changed it.
func TestAKeptItemStaysHereWhenAnOlderKakelSaves(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	gh := p.put(p.laptop, "GitHub", "one")
	p.round()
	_, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
	p.must(err)
	p.change(p.laptop, "GitHub", "here-alone-secret")
	p.round()
	p.same([]string{"GitHub=one"}, p.desktop, p.third)

	p.olderSave(p.laptop)
	p.round()
	p.round()
	p.same([]string{"GitHub=here-alone-secret"}, p.laptop)
	p.same([]string{"GitHub=one"}, p.desktop, p.third)
	if !p.keptHere(p.laptop, "GitHub") {
		t.Errorf("the file doesn't say again that it is kept here")
	}

	// Once more, and the older kakel renames it and types another value.
	p.olderSave(p.laptop)
	it, _ := p.item(p.laptop, "GitHub")
	it.Name = "GitHub at work"
	_, err = p.vault(p.laptop).Put(it.Item, "here-alone-again")
	p.must(err)
	p.round()
	p.round()
	p.same([]string{"GitHub at work=here-alone-again"}, p.laptop)
	p.nowhereBut("here-alone-again", p.desktop, p.third)
	p.nowhereBut("here-alone-secret", p.desktop, p.third)
	if !p.keptHere(p.laptop, "GitHub at work") {
		t.Errorf("the file doesn't say again that it is kept here")
	}
	// The others' later edits stay theirs.
	p.change(p.desktop, "GitHub", "theirs")
	p.round()
	p.same([]string{"GitHub at work=here-alone-again"}, p.laptop)
	p.same([]string{"GitHub=theirs"}, p.desktop, p.third)
}

// Row 29, where the others were asked to remove theirs.
func TestAKeptItemTheOthersRemovedStaysHereWhenAnOlderKakelSaves(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	gh := p.put(p.laptop, "GitHub", "one")
	p.put(p.laptop, "Mail", "two")
	p.round()
	_, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, false)
	p.must(err)
	p.change(p.laptop, "GitHub", "here-alone-secret")
	p.round()
	p.same([]string{"Mail=two"}, p.desktop, p.third)
	p.olderSave(p.laptop)
	p.round()
	p.round()
	p.same([]string{"GitHub=here-alone-secret", "Mail=two"}, p.laptop)
	p.same([]string{"Mail=two"}, p.desktop, p.third)
}

// Row 29: a backup from before the item was kept here is put back. It doesn't
// say so, but the item stays here, and what is typed in it next isn't sent.
func TestABackupFromBeforeKeepHereKeepsItHere(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	gh := p.put(p.laptop, "GitHub", "one")
	p.round()
	backup, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	_, err = p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
	p.must(err)
	p.round()
	p.must(os.WriteFile(p.files[p.laptop].path, backup, 0o600))
	p.reopen(p.laptop)
	if p.keptHere(p.laptop, "GitHub") {
		t.Fatalf("the backup says it is kept here already")
	}
	p.round()
	if !p.keptHere(p.laptop, "GitHub") {
		t.Errorf("the file doesn't say again that it is kept here")
	}
	p.change(p.laptop, "GitHub", "here-alone-secret")
	p.round()
	p.round()
	p.same([]string{"GitHub=here-alone-secret"}, p.laptop)
	p.same([]string{"GitHub=one"}, p.desktop, p.third)
}

// Row 29: another program writes the file anew, without the marks, and gives
// the items new IDs. The one with the value and notes of an item kept here is
// taken for it, and stays here.
func TestAKeptItemWrittenAnewByAnotherProgramStaysHere(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	gh := p.put(p.laptop, "GitHub", "one")
	p.round()
	_, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
	p.must(err)
	p.change(p.laptop, "GitHub", "here-alone-secret")
	p.round()
	p.must(p.vault(p.laptop).StopSyncing(roster(t, p.laptop).Network, p.laptop.Info.Device))
	it, _ := p.item(p.laptop, "GitHub")
	p.must(p.vault(p.laptop).Remove(it.ID))
	_, err = p.vault(p.laptop).Put(secrets.Item{Name: "GitHub", Kind: secrets.Password}, "here-alone-secret")
	p.must(err)
	p.round()
	p.round()
	p.same([]string{"GitHub=here-alone-secret"}, p.laptop)
	p.same([]string{"GitHub=one"}, p.desktop, p.third)
}

// Syncing turned off and on again keeps an item kept here, here.
func TestAKeptItemStaysHereWhenSyncingStopsAndStartsAgain(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	gh := p.put(p.laptop, "GitHub", "one")
	p.round()
	_, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
	p.must(err)
	p.change(p.laptop, "GitHub", "here-alone-secret")
	p.round()
	p.must(p.vault(p.laptop).StopSyncing(roster(t, p.laptop).Network, p.laptop.Info.Device))
	p.round()
	p.round()
	p.same([]string{"GitHub=here-alone-secret"}, p.laptop)
	p.same([]string{"GitHub=one"}, p.desktop, p.third)
}

// An item kept here is let go only by LetSecretSync: a file that says it isn't
// kept here, as it was written so, keeps it here still.
func TestAKeptItemIsLetGoOnlyByLetSecretSync(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	gh := p.put(p.laptop, "GitHub", "one")
	p.round()
	_, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
	p.must(err)
	p.round()
	it, _ := p.item(p.laptop, "GitHub")
	it.KeepHere = false
	_, err = p.vault(p.laptop).Put(it.Item, "here-alone-secret")
	p.must(err)
	p.round()
	if !p.keptHere(p.laptop, "GitHub") {
		t.Errorf("the file doesn't say again that it is kept here")
	}
	p.same([]string{"GitHub=one"}, p.desktop, p.third)

	_, err = p.laptop.LetSecretSync(p.u(p.laptop), p.vault(p.laptop), gh.ID)
	p.must(err)
	p.change(p.laptop, "GitHub", "for-all-now")
	p.round()
	p.round()
	if p.keptHere(p.laptop, "GitHub") {
		t.Errorf("an item let go is kept here again")
	}
	p.same([]string{"GitHub=for-all-now"}, p.all()...)
}

// Row 29: a backup from before an item kept here was made is put back, so the
// others' copy of its record comes back as an item, kept here, as the record
// the kept one was. Then a backup that has the kept item, saved by an older
// kakel without its marks and its flag, is put back: the kept item is still
// known by its ID and stays here. Its note stayed with its own ID, and the
// item that came as the record it was got a note of its own.
func TestAKeptItemsNoteStaysWhenTheOthersCopyComesBack(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "Mail", "m")
	p.round()
	before, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	gh := p.put(p.laptop, "GitHub", "one")
	p.round()
	_, err = p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
	p.must(err)
	p.change(p.laptop, "GitHub", "kept-here-secret")
	p.round()
	p.olderSave(p.laptop)
	older, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	p.round()
	p.must(os.WriteFile(p.files[p.laptop].path, before, 0o600))
	p.reopen(p.laptop)
	p.settle(p.laptop)
	if !p.keptHere(p.laptop, "GitHub") {
		// Kept here as it comes, so the user never types in it as a synced one.
		t.Errorf("the others' copy that came back isn't kept here from the start, as the record the kept one was")
	}
	p.round()
	p.must(os.WriteFile(p.files[p.laptop].path, older, 0o600))
	p.reopen(p.laptop)
	p.round()
	p.round()
	p.nowhereBut("kept-here-secret", p.desktop, p.third)
	if !slices.Contains(p.has(p.laptop), "GitHub=kept-here-secret") || !p.keptHere(p.laptop, "GitHub") {
		t.Errorf("the kept item isn't here, kept here: %q", p.has(p.laptop))
	}
	p.same([]string{"GitHub=one", "Mail=m"}, p.desktop, p.third)
}

// The same, and the user lets the item that came back as the record sync
// again: it syncs, isn't kept here again for the note of the kept one, and the
// kept one, when a backup brings it back, stays here.
func TestLettingGoTheOthersCopyKeepsTheKeptOneHere(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "Mail", "m")
	p.round()
	before, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	gh := p.put(p.laptop, "GitHub", "one")
	p.round()
	_, err = p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
	p.must(err)
	p.change(p.laptop, "GitHub", "kept-here-secret")
	p.round()
	p.olderSave(p.laptop)
	older, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	p.round()
	p.must(os.WriteFile(p.files[p.laptop].path, before, 0o600))
	p.reopen(p.laptop)
	p.round()
	came, _ := p.item(p.laptop, "GitHub")
	_, err = p.laptop.LetSecretSync(p.u(p.laptop), p.vault(p.laptop), came.ID)
	p.must(err)
	p.change(p.laptop, "GitHub", "for-all-now")
	p.round()
	p.round()
	if p.keptHere(p.laptop, "GitHub") {
		t.Errorf("the item let go is kept here again")
	}
	p.same([]string{"GitHub=for-all-now", "Mail=m"}, p.all()...)
	p.must(os.WriteFile(p.files[p.laptop].path, older, 0o600))
	p.reopen(p.laptop)
	p.round()
	p.round()
	p.nowhereBut("kept-here-secret", p.desktop, p.third)
	if !slices.Contains(p.has(p.laptop), "GitHub=kept-here-secret") || !p.keptHere(p.laptop, "GitHub") {
		t.Errorf("the kept item isn't here, kept here: %q", p.has(p.laptop))
	}
}

// An item kept here while the others removed theirs has no mark: RemoveSecret
// takes it out of the file all the same, and forgets it. A new item with its
// value and notes then syncs, and isn't kept here for it.
func TestRemovingAKeptItemTheOthersRemovedForgetsIt(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	gh := p.put(p.laptop, "GitHub", "one")
	p.round()
	_, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, false)
	p.must(err)
	p.change(p.laptop, "GitHub", "same-value")
	p.round()
	_, err = p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), gh.ID)
	p.must(err)
	if _, ok := p.item(p.laptop, "GitHub"); ok {
		t.Fatalf("the kept item is still in the file")
	}
	n, err := p.laptop.secretsNotes()
	p.must(err)
	if note := n.Here[gh.ID]; len(n.Here) != 1 || !reflect.DeepEqual(note, keptNote{}) {
		t.Errorf("the removed item isn't noted by its ID alone: %+v", n.Here)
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

// A backup taken after an older kakel saved the file, without the marks and
// Keep on this computer only, and the user removes the kept item and then puts
// the backup back: the item, known by its ID, stays here.
func TestABackupOfAKeptItemRemovedSinceKeepsItHere(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	gh := p.put(p.laptop, "GitHub", "one")
	p.round()
	_, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
	p.must(err)
	p.change(p.laptop, "GitHub", "kept-here-secret")
	p.round()
	p.olderSave(p.laptop)
	backup, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	p.round()
	if !p.keptHere(p.laptop, "GitHub") {
		t.Fatalf("not kept here after the older save")
	}
	_, err = p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), gh.ID)
	p.must(err)
	p.round()
	p.must(os.WriteFile(p.files[p.laptop].path, backup, 0o600))
	p.reopen(p.laptop)
	p.round()
	p.round()
	p.nowhereBut("kept-here-secret", p.desktop, p.third)
	if !p.keptHere(p.laptop, "GitHub") {
		t.Errorf("the item put back isn't kept here")
	}
}

// Row 29: two items with one value, one kept here and one synced, and another
// program writes the file anew with new IDs and no marks. The one with the
// kept one's name is taken for it: it stays here, and the other syncs.
func TestOfTwoItemsWithOneValueTheOneWithTheKeptOnesNameStaysHere(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	gh := p.put(p.laptop, "GitHub", "one")
	p.round()
	_, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
	p.must(err)
	p.change(p.laptop, "GitHub", "shared-value")
	p.put(p.laptop, "Aaa mail", "shared-value")
	p.round()
	p.must(p.vault(p.laptop).StopSyncing(roster(t, p.laptop).Network, p.laptop.Info.Device))
	all, err := p.vault(p.laptop).Everything()
	p.must(err)
	for _, it := range all {
		p.must(p.vault(p.laptop).Remove(it.ID))
	}
	slices.SortFunc(all, func(a, b secrets.Export) int { return strings.Compare(a.Name, b.Name) })
	for _, it := range all {
		_, err := p.vault(p.laptop).Put(secrets.Item{Name: it.Name, Kind: it.Kind, User: it.User}, it.Value)
		p.must(err)
	}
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

// Notes that don't read in part are read as far as they do: an item kept here
// whose note reads stays here when an older kakel saves the file, and what
// doesn't read is logged, with no secret.
func TestNotesThatPartlyDontReadKeepTheRest(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	gh := p.put(p.laptop, "GitHub", "one")
	p.put(p.laptop, "Mail", "m")
	p.round()
	_, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), gh.ID, true)
	p.must(err)
	p.change(p.laptop, "GitHub", "kept-here-secret")
	p.round()
	// The store's notes, and those of the items kept here, which are beside
	// the network's folder.
	raw, err := p.laptop.Store.SecretsNotes()
	p.must(err)
	var parts map[string]json.RawMessage
	p.must(json.Unmarshal(raw, &parts))
	parts["gone"] = json.RawMessage(`"not a map"`)
	parts["tick"] = json.RawMessage(`{}`)
	raw, err = json.Marshal(parts)
	p.must(err)
	p.must(p.laptop.Store.PutSecretsNotes(raw))
	kept, err := os.ReadFile(p.laptop.keptPath())
	p.must(err)
	parts = nil
	p.must(json.Unmarshal(kept, &parts))
	var here map[string]json.RawMessage
	p.must(json.Unmarshal(parts["here"], &here))
	here["0123456789abcdef"] = json.RawMessage(`["not a note"]`)
	parts["here"], err = json.Marshal(here)
	p.must(err)
	kept, err = json.Marshal(parts)
	p.must(err)
	p.must(os.WriteFile(p.laptop.keptPath(), kept, 0o600))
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
	for _, want := range []string{"(gone)", "(tick)", "the item 0123456789abcdef"} {
		if !strings.Contains(out, want) {
			t.Errorf("the log doesn't say %q: %s", want, out)
		}
	}
	for _, secret := range []string{"kept-here-secret", "GitHub"} {
		if strings.Contains(out, secret) {
			t.Errorf("the log says %q", secret)
		}
	}
	// Notes that don't read at all are logged too.
	said = &logged{}
	log.SetOutput(said)
	p.must(p.laptop.Store.PutSecretsNotes([]byte("{not json")))
	p.round()
	log.SetOutput(os.Stderr)
	if !strings.Contains(said.String(), "the notes of the synced passwords and notes don't read, and are started anew") {
		t.Errorf("notes that don't read aren't logged: %s", said.String())
	}
	said = &logged{}
	log.SetOutput(said)
	p.must(os.WriteFile(p.laptop.keptPath(), []byte("{not json"), 0o600))
	p.round()
	log.SetOutput(os.Stderr)
	if !strings.Contains(said.String(), "the notes of the items kept on this computer only don't read, and are started anew") {
		t.Errorf("notes of the items kept here that don't read aren't logged: %s", said.String())
	}
	if !p.keptHere(p.laptop, "GitHub") {
		t.Errorf("the kept item, which the file says is kept here, isn't")
	}
	p.nowhereBut("kept-here-secret", p.desktop, p.third)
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
