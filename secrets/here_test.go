package secrets

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/newfile"
)

// aVaultHere is aVault keeping items on this computer only, in a folder of its
// own, as the private folder is: it returns that file's path too.
func aVaultHere(t *testing.T) (*Vault, ssh.Signer, string, string) {
	t.Helper()
	v, key, path := aVault(t)
	here := filepath.Join(t.TempDir(), HereName)
	v.KeepHereAt(here)
	return v, key, path, here
}

// keep moves the item id out of the vault file, as netmember does, and
// returns its ID from now on.
func keep(t *testing.T, v *Vault, id string, was Kept) string {
	t.Helper()
	view, err := v.SyncedView("net", "dev")
	if err != nil {
		t.Fatal(err)
	}
	to := "k" + id
	if err := v.ApplySync(view.Saves, SyncChange{State: view.State, KeepHere: []Keep{{Item: id, To: to, Was: was}}}); err != nil {
		t.Fatalf("keep %s here: %v", id, err)
	}
	return to
}

// inVaultFile reports whether the vault file at path, opened by key alone, as
// an older kakel or another computer that shares it opens it, has an item
// with the value.
func inVaultFile(t *testing.T, path string, key ssh.Signer, value string) bool {
	t.Helper()
	other, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Unlock([]ssh.Signer{key}); err != nil {
		t.Fatal(err)
	}
	all, err := other.Everything()
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(all, func(e Export) bool { return e.Value == value })
}

// An item kept on this computer only is out of the vault file, and in the file
// of this computer's own. Every way into the vault has it, as kept here: the
// list, a secret, a password to sign in with, a passphrase, the export. A change
// of it, and a lock and an unlock, keep it out of the vault file.
func TestAKeptItemIsOutOfTheVaultFile(t *testing.T) {
	v, key, path, here := aVaultHere(t)
	gh, err := v.Put(Item{Name: "GitHub", Kind: Password, Logins: []string{"robin@github"}}, "one")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Put(Item{Name: "Mail", Kind: Note}, "m"); err != nil {
		t.Fatal(err)
	}
	id := keep(t, v, gh.ID, Kept{Network: "net", Record: "r1", Version: "v1"})
	if inVaultFile(t, path, key, "one") {
		t.Error("a kept value is in the vault file")
	}
	if _, err := os.Stat(here); err != nil {
		t.Fatalf("no file of the items kept here: %v", err)
	}
	if it := itemNamed(t, v, "GitHub"); !it.Here || it.ID != id {
		t.Errorf("the list has %+v", it)
	}
	if s, err := v.Secret(id); err != nil || s != "one" {
		t.Errorf("its secret: %q, %v", s, err)
	}
	if s, err := v.PasswordFor("robin@github"); err != nil || s != "one" {
		t.Errorf("its password to sign in with: %q, %v", s, err)
	}
	all, err := v.Everything()
	if err != nil || len(all) != 2 || !slices.ContainsFunc(all, func(e Export) bool { return e.Here && e.Value == "one" }) {
		t.Errorf("everything: %+v, %v", all, err)
	}
	view, err := v.SyncedView("net", "dev")
	if err != nil || len(view.Items) != 1 || len(view.Kept) != 1 || view.Kept[0].Item != id || view.Kept[0].Record != "r1" {
		t.Errorf("the sync sees %+v, %v", view, err)
	}
	// Changed, it stays out.
	it := itemNamed(t, v, "GitHub")
	if _, err := v.Put(it, "two"); err != nil {
		t.Fatal(err)
	}
	it.Name = "GitHub 2"
	if _, err := v.PutDetails(it); err != nil {
		t.Fatal(err)
	}
	if inVaultFile(t, path, key, "two") {
		t.Error("a kept value changed is in the vault file")
	}
	v.Lock()
	if _, err := v.Secret(id); !errors.Is(err, ErrLocked) {
		t.Errorf("locked, its secret: %v", err)
	}
	if err := v.Unlock([]ssh.Signer{key}); err != nil {
		t.Fatal(err)
	}
	if s, err := v.Secret(id); err != nil || s != "two" {
		t.Errorf("after a lock: %q, %v", s, err)
	}
	if it := itemNamed(t, v, "GitHub 2"); !it.Here {
		t.Error("after a lock it isn't kept here")
	}
	// Another window of this computer sees it.
	w, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	w.KeepHereAt(here)
	if err := w.Unlock([]ssh.Signer{key}); err != nil {
		t.Fatal(err)
	}
	if s, err := w.Secret(id); err != nil || s != "two" {
		t.Errorf("another window: %q, %v", s, err)
	}
}

// Let sync puts a kept item back in the vault file, as it is, and Remove takes
// one from this computer's file alone, noting the record it was.
func TestLetGoAndRemoveOfAKeptItem(t *testing.T) {
	v, key, path, _ := aVaultHere(t)
	gh, _ := v.Put(Item{Name: "GitHub", Kind: Password}, "one")
	mail, _ := v.Put(Item{Name: "Mail", Kind: Password}, "m")
	g := keep(t, v, gh.ID, Kept{Network: "net", Record: "r1", Version: "v1"})
	m := keep(t, v, mail.ID, Kept{Network: "net", Record: "r2", Version: "v2"})
	view, _ := v.SyncedView("net", "dev")
	if err := v.ApplySync(view.Saves, SyncChange{State: view.State, LetGo: []string{g}}); err != nil {
		t.Fatal(err)
	}
	if !inVaultFile(t, path, key, "one") || itemNamed(t, v, "GitHub").Here {
		t.Error("let go, it isn't in the vault file")
	}
	if err := v.Remove(m); err != nil {
		t.Fatal(err)
	}
	view, _ = v.SyncedView("net", "dev")
	if len(view.Kept) != 0 || len(view.Gone) != 1 || view.Gone[0].Record != "r2" || view.Gone[0].At == 0 {
		t.Errorf("after Remove: %+v", view)
	}
	if err := v.ApplySync(view.Saves, SyncChange{State: view.State, Unhide: []string{"r2"}}); err != nil {
		t.Fatal(err)
	}
	if view, _ = v.SyncedView("net", "dev"); len(view.Gone) != 0 {
		t.Errorf("unhidden: %+v", view.Gone)
	}
}

// A stop at any write of a move leaves the item in one file, never neither,
// and its value never in the vault file once it was kept.
func TestAStopAtAnyWriteOfAMoveLosesNothing(t *testing.T) {
	for _, letGo := range []bool{false, true} {
		for stop := 1; stop <= 3; stop++ {
			v, key, path, here := aVaultHere(t)
			gh, _ := v.Put(Item{Name: "GitHub", Kind: Password}, "one")
			id := gh.ID
			if letGo {
				id = keep(t, v, gh.ID, Kept{})
			}
			n := 0
			newfile.Step = func(string) error {
				n++
				if n == stop {
					return errors.New("stopped")
				}
				return nil
			}
			view, _ := v.SyncedView("net", "dev")
			c := SyncChange{State: view.State}
			if letGo {
				c.LetGo = []string{id}
			} else {
				c.KeepHere = []Keep{{Item: id, To: "kept", Was: Kept{}}}
			}
			err := v.ApplySync(view.Saves, c)
			newfile.Step = func(string) error { return nil }
			// Started again.
			w, oerr := Open(path)
			if oerr != nil {
				t.Fatal(oerr)
			}
			w.KeepHereAt(here)
			if err := w.Unlock([]ssh.Signer{key}); err != nil {
				t.Fatal(err)
			}
			all, _ := w.Everything()
			if len(all) != 1 || all[0].Value != "one" {
				t.Errorf("let go %v, stopped at write %d (%v): %+v", letGo, stop, err, all)
				continue
			}
			if all[0].Here && inVaultFile(t, path, key, "one") {
				t.Errorf("let go %v, stopped at write %d: kept, and in the vault file", letGo, stop)
			}
			raw, _ := os.ReadFile(here)
			if bytes.Contains(raw, []byte(`"moving"`)) {
				t.Errorf("a move is left half done")
			}
		}
	}
}

// A file of the items kept here that doesn't read is said, kept as it is, and
// never written over: nothing is kept here meanwhile. One sealed by another
// vault, made anew since, is set aside, and said, before another item is kept.
func TestAKeptFileThatDoesntReadIsNeverEmptied(t *testing.T) {
	v, key, path, here := aVaultHere(t)
	gh, _ := v.Put(Item{Name: "GitHub", Kind: Password}, "one")
	keep(t, v, gh.ID, Kept{})
	mail, _ := v.Put(Item{Name: "Mail", Kind: Password}, "m")
	v.Lock()
	if err := os.WriteFile(here, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := v.Unlock([]ssh.Signer{key}); err != nil {
		t.Fatal(err)
	}
	if v.HereTrouble() == "" {
		t.Error("nothing says the kept items can't be read")
	}
	view, _ := v.SyncedView("net", "dev")
	if err := v.ApplySync(view.Saves, SyncChange{State: view.State, KeepHere: []Keep{{Item: mail.ID, To: "k", Was: Kept{}}}}); err == nil {
		t.Error("an item is kept here over a file that doesn't read")
	}
	if raw, _ := os.ReadFile(here); string(raw) != "{not json" {
		t.Errorf("the file that doesn't read is written over: %q", raw)
	}
	if !inVaultFile(t, path, key, "m") {
		t.Error("Mail left the vault file")
	}

	// A vault made anew at the same place.
	v2, key2, _, _ := aVaultHere(t)
	v2.KeepHereAt("")
	sealed, _ := v2.Put(Item{Name: "Bank", Kind: Password}, "b")
	v2.KeepHereAt(filepath.Join(t.TempDir(), HereName))
	other := v2.HerePath()
	keep(t, v2, sealed.ID, Kept{})
	_ = key2
	v.Lock()
	raw, _ := os.ReadFile(other)
	if err := os.WriteFile(here, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := v.Unlock([]ssh.Signer{key}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v.HereTrouble(), "saved with other secrets") {
		t.Errorf("trouble: %q", v.HereTrouble())
	}
	view, _ = v.SyncedView("net", "dev")
	if err := v.ApplySync(view.Saves, SyncChange{State: view.State, KeepHere: []Keep{{Item: mail.ID, To: "k", Was: Kept{}}}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v.HereTrouble(), "were moved to "+filepath.Base(matchesOf(t, here))) {
		t.Errorf("trouble after: %q", v.HereTrouble())
	}
	matches, _ := filepath.Glob(here + ".unreadable-*")
	if len(matches) != 1 {
		t.Fatalf("set aside: %q", matches)
	}
	if kept, _ := os.ReadFile(matches[0]); !bytes.Equal(kept, raw) {
		t.Error("what was set aside isn't the file as it was")
	}
}

// kakel's own export says which are kept here, and reading it back in keeps
// them here: never in the vault file.
func TestAnExportReadBackKeepsTheKeptOnesHere(t *testing.T) {
	v, key, path, _ := aVaultHere(t)
	gh, _ := v.Put(Item{Name: "GitHub", Kind: Password}, "one")
	keep(t, v, gh.ID, Kept{})
	all, _ := v.Everything()
	var b bytes.Buffer
	if err := WriteCSV(&b, all); err != nil {
		t.Fatal(err)
	}
	read, err := ReadCSV(&b)
	if err != nil || len(read) != 1 || !read[0].Here {
		t.Fatalf("read back: %+v, %v", read, err)
	}
	if err := v.Remove(itemNamed(t, v, "GitHub").ID); err != nil {
		t.Fatal(err)
	}
	if added, _, err := v.Import(read, KeepBoth); err != nil || added != 1 {
		t.Fatalf("import: %d, %v", added, err)
	}
	if !itemNamed(t, v, "GitHub").Here || inVaultFile(t, path, key, "one") {
		t.Error("a kept item read back went in the vault file")
	}
	read[0].Value = "two"
	if _, _, err := v.Import(read, ReplaceThem); err != nil {
		t.Fatal(err)
	}
	if !itemNamed(t, v, "GitHub").Here || inVaultFile(t, path, key, "two") {
		t.Error("a kept item replaced went in the vault file")
	}
}

// An item put in the vault file with the ID of one kept here gets one of its
// own, and its mark goes with it.
func TestAnItemPutWithAKeptOnesIDGetsItsOwn(t *testing.T) {
	v, _, _, _ := aVaultHere(t)
	gh, _ := v.Put(Item{Name: "GitHub", Kind: Password}, "one")
	id := keep(t, v, gh.ID, Kept{})
	view, _ := v.SyncedView("net", "dev")
	st := view.State
	st.Marks = []SyncMark{{Item: id, Record: "r"}}
	if err := v.ApplySync(view.Saves, SyncChange{State: st, Put: []Export{{Item: Item{ID: id, Name: "Other", Kind: Password}, Value: "x"}}}); err != nil {
		t.Fatal(err)
	}
	view, _ = v.SyncedView("net", "dev")
	if len(view.Items) != 1 || view.Items[0].ID == id || view.State.Marks[0].Item != view.Items[0].ID {
		t.Errorf("%+v", view)
	}
	if s, _ := v.Secret(id); s != "one" {
		t.Errorf("the kept one: %q", s)
	}
}

// The file of the kept items deleted while the vault is open is written again
// from what is open, and said: the kept items don't go.
func TestAKeptFileDeletedWhileOpenIsWrittenAgain(t *testing.T) {
	v, key, _, here := aVaultHere(t)
	gh, _ := v.Put(Item{Name: "GitHub", Kind: Password}, "one")
	id := keep(t, v, gh.ID, Kept{})
	if err := os.Remove(here); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Items(); err != nil {
		t.Fatal(err)
	}
	if got, err := v.Secret(id); err != nil || got != "one" {
		t.Fatalf("the kept item after its file went: %q, %v", got, err)
	}
	if !strings.Contains(v.HereTrouble(), "was deleted") {
		t.Errorf("trouble: %q", v.HereTrouble())
	}
	v.Lock()
	if err := v.Unlock([]ssh.Signer{key}); err != nil {
		t.Fatal(err)
	}
	if got, err := v.Secret(id); err != nil || got != "one" {
		t.Errorf("the kept item after unlocking again: %q, %v", got, err)
	}
}

// matchesOf is the one file a kept file that didn't open was set aside as.
func matchesOf(t *testing.T, here string) string {
	t.Helper()
	m, _ := filepath.Glob(here + ".unreadable-*")
	if len(m) != 1 {
		t.Fatalf("set aside: %q", m)
	}
	return m[0]
}
