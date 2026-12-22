package netmember

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/secrets"
)

// When the file of the items kept on this computer only doesn't read
// (cut short, a disk error), and the user reads the export back in, as the
// docs say a backup of the kept items is: the kept value is left out, and
// goes to no other computer.
func TestAnImportWhileTheKeptFileDoesntReadSendsNoKeptValue(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "kept-here-secret")
	p.round()
	all, err := p.vault(p.laptop).Everything()
	p.must(err)
	var buf bytes.Buffer
	p.must(secrets.WriteCSV(&buf, all))
	rows, err := secrets.ReadCSV(&buf)
	p.must(err)
	p.must(os.WriteFile(p.files[p.laptop].here, []byte("{"), 0o600))
	p.reopen(p.laptop)
	for _, dup := range []secrets.Duplicates{secrets.KeepBoth, secrets.ReplaceThem} {
		r, err := p.vault(p.laptop).ImportSecrets(rows, dup)
		p.must(err)
		if r.NotKept != 1 {
			t.Errorf("imported %+v", r)
		}
	}
	p.round()
	p.round()
	p.nowhereBut("kept-here-secret", p.desktop, p.third)
	if p.inFileHas(p.laptop, "kept-here-secret") {
		t.Error("the kept value is in the laptop's vault file")
	}
}

// The file of the items kept on this computer only deleted while kakel is
// closed: the kept value is gone, and the laptop says so, and how many. The
// others, and the third that shares the laptop's vault file, say nothing.
func TestAKeptFileDeletedWhileClosedIsSaidOnThatComputerOnly(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	shareFile(p, p.laptop, p.third)
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "kept-here-secret")
	p.round()
	p.must(os.Remove(p.files[p.laptop].here))
	p.reopen(p.laptop)
	p.reopen(p.third)
	p.round()
	line, dismiss := p.vault(p.laptop).HereNotice()
	if !strings.HasPrefix(line, "1 secret kept on this computer only is missing") || !dismiss {
		t.Errorf("the laptop says %q", line)
	}
	for _, m := range []*Member{p.desktop, p.third} {
		if line := p.vault(m).HereTrouble(); line != "" {
			t.Errorf("%s says %q", m.Info.DeviceName, line)
		}
	}
	p.nowhereBut("kept-here-secret", p.desktop, p.third)
}

// While the file of the items kept here doesn't read, the record kept here
// isn't put back in the vault file, and the settling says that it waits. Once
// the file reads, there is one item, kept here.
func TestWhileTheKeptFileDoesntReadNoKeptRecordComesBack(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.keep(p.laptop, "GitHub", true)
	p.change(p.laptop, "GitHub", "kept-here-secret")
	p.round()
	here := p.files[p.laptop].here
	whole, err := os.ReadFile(here)
	p.must(err)
	p.must(os.WriteFile(here, whole[:len(whole)/2], 0o600))
	p.reopen(p.laptop)
	rep := p.settle(p.laptop)
	if rep.WaitHere != 1 || !strings.Contains(rep.Words(), "1 waits until the secrets kept on this computer only can be read") {
		t.Errorf("the settling says %+v: %q", rep, rep.Words())
	}
	p.round()
	if got := p.has(p.laptop); len(got) != 0 {
		t.Errorf("while the kept file doesn't read, the laptop has %q", got)
	}
	p.must(os.WriteFile(here, whole, 0o600))
	p.reopen(p.laptop)
	p.round()
	if got := p.has(p.laptop); !slices.Equal(got, []string{"GitHub=kept-here-secret"}) || !p.keptHere(p.laptop, "GitHub") {
		t.Errorf("after, the laptop has %q", got)
	}
}

// failAfterKeep is a vault file whose reads fail once an item moved out of
// it: the settling after the move fails.
type failAfterKeep struct {
	*secrets.Vault
	moved bool
}

func (f *failAfterKeep) SyncedView(network, device string) (secrets.SyncView, error) {
	if f.moved {
		return secrets.SyncView{}, errors.New("disk gone")
	}
	return f.Vault.SyncedView(network, device)
}

func (f *failAfterKeep) ApplySync(saves uint64, c secrets.SyncChange) error {
	err := f.Vault.ApplySync(saves, c)
	if err == nil && (len(c.KeepHere) > 0 || len(c.LetGo) > 0) {
		f.moved = true
	}
	return err
}

// Keep on this computer only, and Let sync, whose settling after the move
// fails, say that the item moved (ErrSyncAfter): the page can tell that from
// a move that didn't happen.
func TestAMoveWhoseSyncAfterFailsSaysItMoved(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	gh := p.put(p.laptop, "GitHub", "one")
	p.round()
	f := &failAfterKeep{Vault: p.vault(p.laptop)}
	id, _, err := p.laptop.KeepSecretHere(p.u(p.laptop), f, gh.ID, true)
	if !errors.Is(err, ErrSyncAfter) || id == "" {
		t.Fatalf("keep: %q, %v", id, err)
	}
	if !p.keptHere(p.laptop, "GitHub") {
		t.Error("it didn't move")
	}
	f.moved = false
	if _, err := p.laptop.LetSecretSync(p.u(p.laptop), f, id); !errors.Is(err, ErrSyncAfter) {
		t.Fatalf("let sync: %v", err)
	}
	if p.keptHere(p.laptop, "GitHub") {
		t.Error("it didn't move back")
	}
	// One that doesn't move says so with another error.
	f.moved = false
	if _, _, err := p.laptop.KeepSecretHere(p.u(p.laptop), f, "no-such-item", true); err == nil || errors.Is(err, ErrSyncAfter) {
		t.Errorf("keep of no item: %v", err)
	}
}
