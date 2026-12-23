package secrets

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/filelock"
	"github.com/marrasen/kakel/internal/newfile"
)

// openAgain opens the vault at path a second time, as another kakel on the
// same computer does (the desktop app and kakel -serve), keeping items here
// at here.
func openAgain(t *testing.T, path, here string, key ssh.Signer) *Vault {
	t.Helper()
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b.KeepHereAt(here)
	if err := b.Unlock([]ssh.Signer{key}); err != nil {
		t.Fatal(err)
	}
	return b
}

// valueAnywhere reports whether the two files, opened anew, hold value.
func valueAnywhere(t *testing.T, path, here string, key ssh.Signer, value string) bool {
	t.Helper()
	all, err := openAgain(t, path, here, key).Everything()
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(all, func(e Export) bool { return e.Value == value })
}

// exportRead is the export of v, written and read back as a file is.
func exportRead(t *testing.T, v *Vault) []Export {
	t.Helper()
	all, err := v.Everything()
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := WriteCSV(&buf, all); err != nil {
		t.Fatal(err)
	}
	read, err := ReadCSV(&buf)
	if err != nil {
		t.Fatal(err)
	}
	return read
}

// The export says which are kept on this computer only, and the file of
// those then doesn't read (cut short, a disk error). Reading the export back
// in, with either answer, leaves the kept ones out, and says how many: never
// in the vault file, which syncs. The others go in.
func TestAnImportWhileTheKeptFileDoesntReadLeavesTheKeptOnesOut(t *testing.T) {
	for _, dup := range []Duplicates{KeepBoth, ReplaceThem} {
		t.Run(fmt.Sprint("answer ", dup), func(t *testing.T) {
			a, key, path, here := aVaultHere(t)
			gh, err := a.Put(Item{Name: "GitHub", Kind: Password}, "kept-value")
			if err != nil {
				t.Fatal(err)
			}
			keep(t, a, gh.ID, Kept{})
			rows := exportRead(t, a)
			rows = append(rows, Export{Item: Item{Name: "Mail", Kind: Password}, Value: "mail-value"})
			a.Lock()
			if err := os.WriteFile(here, []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			b := openAgain(t, path, here, key)
			r, err := b.ImportSecrets(rows, dup)
			if err != nil {
				t.Fatal(err)
			}
			if r.NotKept != 1 || !errors.Is(r.NotKeptWhy, ErrHereUnread) || r.Added != 1 {
				t.Errorf("imported %+v", r)
			}
			if inVaultFile(t, path, key, "kept-value") {
				t.Error("a value the export says is kept on this computer only is in the vault file")
			}
			if !inVaultFile(t, path, key, "mail-value") {
				t.Error("the rest of the file wasn't read in")
			}
			if raw, _ := os.ReadFile(here); string(raw) != "{" {
				t.Errorf("the file that doesn't read was written over: %q", raw)
			}
		})
	}
}

// After the kept item is removed, a synced item has its name (the others'
// copy came back). Reading the export back with Replace makes the kept value
// a new item kept here: it never goes over the synced item's.
func TestAReplaceImportNeverPutsAKeptValueOverASyncedOne(t *testing.T) {
	a, key, path, _ := aVaultHere(t)
	gh, err := a.Put(Item{Name: "GitHub", Kind: Password, User: "robin"}, "kept-value")
	if err != nil {
		t.Fatal(err)
	}
	kept := keep(t, a, gh.ID, Kept{})
	rows := exportRead(t, a)
	if _, err := a.Put(Item{Name: "GitHub", Kind: Password, User: "robin"}, "synced-value"); err != nil {
		t.Fatal(err)
	}
	if err := a.Remove(kept); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Import(rows, ReplaceThem); err != nil {
		t.Fatal(err)
	}
	if inVaultFile(t, path, key, "kept-value") {
		t.Error("a kept value replaced a synced item's: it is in the vault file")
	}
	if !inVaultFile(t, path, key, "synced-value") {
		t.Error("the synced item lost its value")
	}
	all, _ := a.Everything()
	if !slices.ContainsFunc(all, func(e Export) bool { return e.Here && e.Value == "kept-value" }) {
		t.Errorf("the kept value isn't kept here: %+v", all)
	}
}

// A kept item and the others' copy of it, by one name, both shown (a shared
// vault file, or a backup put back). Their export read back with Replace
// keeps both values where they were: the synced row goes over the synced item
// alone.
func TestAReplaceImportOfAKeptAndASyncedItemKeepsBothValues(t *testing.T) {
	a, key, path, _ := aVaultHere(t)
	gh, err := a.Put(Item{Name: "GitHub", Kind: Password, User: "robin"}, "kept-value")
	if err != nil {
		t.Fatal(err)
	}
	keep(t, a, gh.ID, Kept{})
	if _, err := a.Put(Item{Name: "GitHub", Kind: Password, User: "robin"}, "synced-value"); err != nil {
		t.Fatal(err)
	}
	rows := exportRead(t, a)
	if _, _, err := a.Import(rows, ReplaceThem); err != nil {
		t.Fatal(err)
	}
	all, _ := a.Everything()
	if !slices.ContainsFunc(all, func(e Export) bool { return e.Here && e.Value == "kept-value" }) ||
		!slices.ContainsFunc(all, func(e Export) bool { return !e.Here && e.Value == "synced-value" }) || len(all) != 2 {
		t.Errorf("after reading its own export back with Replace: %+v", all)
	}
	if inVaultFile(t, path, key, "kept-value") {
		t.Error("the kept value is in the vault file")
	}
}

// A second kakel on the same files that only looks at the secrets while the
// first moves an item out of the vault file, between its writes, waits for
// the move: it never takes it for one a stop cut. Its next write of the kept
// file keeps the moved item.
func TestALookDuringAMoveByAnotherKakelLosesNothing(t *testing.T) {
	a, key, path, here := aVaultHere(t)
	old, err := a.Put(Item{Name: "Old", Kind: Password}, "old-value")
	if err != nil {
		t.Fatal(err)
	}
	gh, err := a.Put(Item{Name: "GitHub", Kind: Password}, "moved-value")
	if err != nil {
		t.Fatal(err)
	}
	oldK := keep(t, a, old.ID, Kept{})
	b := openAgain(t, path, here, key)
	// The look runs while the vault file is being written: in another
	// goroutine, as another kakel would, and it waits for the lock.
	var looked sync.WaitGroup
	started := false
	newfile.Step = func(p string) error {
		if p == path && !started {
			started = true
			looked.Go(func() {
				if _, err := b.Items(); err != nil {
					t.Error(err)
				}
			})
			// Long enough for a look that doesn't wait to have read both.
			time.Sleep(50 * time.Millisecond)
		}
		return nil
	}
	t.Cleanup(func() { newfile.Step = func(string) error { return nil } })
	keep(t, a, gh.ID, Kept{})
	newfile.Step = func(string) error { return nil }
	looked.Wait()
	if !started {
		t.Fatal("the second kakel never looked")
	}
	if _, err := b.Put(Item{ID: oldK, Name: "Old", Kind: Password}, "old-value-2"); err != nil {
		t.Fatal(err)
	}
	if !valueAnywhere(t, path, here, key, "moved-value") {
		t.Error("the moved item is in neither file after the second kakel wrote the kept file")
	}
	if items, _ := a.Items(); len(items) != 2 {
		t.Errorf("the first kakel lists %d items", len(items))
	}
}

// Two kakels on one vault file each add items at the same moment, each
// reading the file and writing it: every item is in it at the end, and in
// both.
func TestTwoKakelsThatSaveTheSecretsAtOnceLoseNothing(t *testing.T) {
	a, key, path, here := aVaultHere(t)
	b := openAgain(t, path, here, key)
	const each = 30
	var wg sync.WaitGroup
	for n, v := range []*Vault{a, b} {
		wg.Go(func() {
			for i := range each {
				if _, err := v.Put(Item{Name: fmt.Sprintf("k%d-%d", n, i), Kind: Password}, fmt.Sprintf("v%d-%d", n, i)); err != nil {
					t.Error(err)
				}
				if i%3 == 0 {
					it, err := v.Put(Item{Name: fmt.Sprintf("kept%d-%d", n, i), Kind: Password, Here: true}, fmt.Sprintf("h%d-%d", n, i))
					if err != nil {
						t.Error(err)
						continue
					}
					_ = it
				}
			}
		})
	}
	wg.Wait()
	for _, v := range []*Vault{a, b, openAgain(t, path, here, key)} {
		items, err := v.Items()
		if err != nil {
			t.Fatal(err)
		}
		if want := 2*each + 2*((each+2)/3); len(items) != want {
			t.Errorf("%d items, not %d", len(items), want)
		}
	}
	if inVaultFile(t, path, key, "h0-0") || inVaultFile(t, path, key, "h1-0") {
		t.Error("a kept value is in the vault file")
	}
}

// Two kakels save the secrets at once while something else, as a virus
// scanner does, opens both files for moments: on Windows a file open
// elsewhere can't be replaced, nor opened as it is, and each refusal passes.
// Every save goes through, and every item is in both at the end.
func TestSecretsSavedWhileTheirFilesAreHeldOpenForMomentsLoseNothing(t *testing.T) {
	a, key, path, here := aVaultHere(t)
	b := openAgain(t, path, here, key)
	stop := make(chan struct{})
	var holder sync.WaitGroup
	holder.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if f, err := os.Open([]string{path, here}[i%2]); err == nil {
				time.Sleep(time.Millisecond)
				_ = f.Close()
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	const each = 20
	var wg sync.WaitGroup
	for n, v := range []*Vault{a, b} {
		wg.Go(func() {
			for i := range each {
				if _, err := v.Put(Item{Name: fmt.Sprintf("k%d-%d", n, i), Kind: Password, Here: i%4 == 0}, fmt.Sprintf("v%d-%d", n, i)); err != nil {
					t.Error(err)
				}
				if _, err := v.Items(); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	close(stop)
	holder.Wait()
	for _, v := range []*Vault{a, b, openAgain(t, path, here, key)} {
		items, err := v.Items()
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 2*each {
			t.Errorf("%d items, not %d", len(items), 2*each)
		}
	}
}

// A list given while another kakel holds the files too long is what was read
// before, and says so; the next look, once they are free, reads them.
func TestAListGivenFromMemoryAsTheFilesWereBusySaysSo(t *testing.T) {
	a, key, path, here := aVaultHere(t)
	b := openAgain(t, path, here, key)
	if _, err := b.Put(Item{Name: "Pool", Kind: Password}, "p"); err != nil {
		t.Fatal(err)
	}
	was := LockWait
	LockWait = 50 * time.Millisecond
	t.Cleanup(func() { LockWait = was })
	f, err := os.OpenFile(lockName(path), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if ok, err := filelock.Try(f); !ok || err != nil {
		t.Skipf("no locks on this disk: %v", err)
	}
	items, err := a.Items()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 || !a.Unread() {
		t.Errorf("with the files held, the list is %v, unread %v", items, a.Unread())
	}
	_ = filelock.Unlock(f)
	items, err = a.Items()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || a.Unread() {
		t.Errorf("with the files free, the list is %v, unread %v", items, a.Unread())
	}
}

// A kakel that holds the lock on the secrets longer than LockWait: what the
// other tries fails, and says so, and nothing is written. Once the one that
// held it dies, however it dies, the secrets are free again.
func TestALockHeldTooLongIsAnErrorAndADeadKakelHoldsNone(t *testing.T) {
	if os.Getenv("KAKEL_SECRETS_HOLD_LOCK") != "" {
		holdLock(os.Getenv("KAKEL_SECRETS_HOLD_LOCK"))
		return
	}
	v, _, path, here := aVaultHere(t)
	if _, err := v.Put(Item{Name: "Mail", Kind: Password}, "m"); err != nil {
		t.Fatal(err)
	}
	was := LockWait
	LockWait = 200 * time.Millisecond
	t.Cleanup(func() { LockWait = was })
	cmd := exec.Command(os.Args[0], "-test.run=^TestALockHeldTooLongIsAnErrorAndADeadKakelHoldsNone$")
	cmd.Env = append(os.Environ(), "KAKEL_SECRETS_HOLD_LOCK="+lockName(path))
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || strings.TrimSpace(line) != "locked" {
		t.Fatalf("the other kakel said %q, %v", line, err)
	}
	before, _ := os.ReadFile(path)
	beforeHere, _ := os.ReadFile(here)
	if _, err := v.Put(Item{Name: "GitHub", Kind: Password}, "g"); !errors.Is(err, ErrBusy) {
		t.Errorf("a change while another held the lock: %v", err)
	}
	if _, err := v.Put(Item{Name: "Kept", Kind: Password, Here: true}, "k"); !errors.Is(err, ErrBusy) {
		t.Errorf("a kept item while another held the lock: %v", err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Error("the vault file was written without the lock")
	}
	if after, _ := os.ReadFile(here); !bytes.Equal(beforeHere, after) {
		t.Error("the kept file was written without the lock")
	}
	// Killed: the system lets go of its lock.
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	LockWait = 5 * time.Second
	if _, err := v.Put(Item{Name: "GitHub", Kind: Password}, "g"); err != nil {
		t.Errorf("after the other kakel died: %v", err)
	}
}

// holdLock takes the lock at path, says so, and holds it until killed.
func holdLock(path string) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	if ok, err := filelock.Try(f); !ok || err != nil {
		fmt.Println("not locked", err)
		os.Exit(1)
	}
	fmt.Println("locked")
	time.Sleep(time.Hour)
}

// The kept file deleted while kakel is closed: the next unlock says that the
// secrets kept on this computer only are missing, and how many, until the
// user says to stop. Then the next unlock says nothing.
func TestAKeptFileDeletedWhileClosedIsSaid(t *testing.T) {
	a, key, path, here := aVaultHere(t)
	for _, name := range []string{"GitHub", "Bank"} {
		it, err := a.Put(Item{Name: name, Kind: Password}, name+"-value")
		if err != nil {
			t.Fatal(err)
		}
		keep(t, a, it.ID, Kept{Network: "net", Record: "r-" + name, Version: "v1"})
	}
	if _, err := a.Put(Item{Name: "Mail", Kind: Password}, "m"); err != nil {
		t.Fatal(err)
	}
	a.Lock()
	backup, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(here); err != nil {
		t.Fatal(err)
	}
	b := openAgain(t, path, here, key)
	line, dismiss := b.HereNotice()
	if line != "2 secrets kept on this computer only are missing: their file, secrets-here.json, was not found" || !dismiss {
		t.Errorf("said %q, %v", line, dismiss)
	}
	// Said again at each unlock, also after the vault file is written.
	if _, err := b.Put(Item{Name: "Bank 2", Kind: Password}, "b2"); err != nil {
		t.Fatal(err)
	}
	b.Lock()
	if err := b.Unlock([]ssh.Signer{key}); err != nil {
		t.Fatal(err)
	}
	if line, _ := b.HereNotice(); !strings.Contains(line, "missing") {
		t.Errorf("at the next unlock: %q", line)
	}
	if err := b.DismissHereNotice(); err != nil {
		t.Fatal(err)
	}
	if line, _ := b.HereNotice(); line != "" {
		t.Errorf("dismissed: %q", line)
	}
	if line, _ := openAgain(t, path, here, key).HereNotice(); line != "" {
		t.Errorf("at the next unlock after it was dismissed: %q", line)
	}
	// Nor after a backup of the vault file from before is put back, with
	// its note of the items kept here.
	b.Lock()
	if err := os.WriteFile(path, backup, 0o600); err != nil {
		t.Fatal(err)
	}
	if line, _ := openAgain(t, path, here, key).HereNotice(); line != "" {
		t.Errorf("after a backup was put back: %q", line)
	}
}

// Never said falsely: not once the last kept item was removed, or let sync,
// and not on another computer that shares the vault file.
func TestAMissingKeptFileIsNeverSaidFalsely(t *testing.T) {
	t.Run("removed", func(t *testing.T) {
		a, key, path, here := aVaultHere(t)
		it, _ := a.Put(Item{Name: "GitHub", Kind: Password}, "g")
		id := keep(t, a, it.ID, Kept{})
		if err := a.Remove(id); err != nil {
			t.Fatal(err)
		}
		a.Lock()
		if err := os.Remove(here); err != nil {
			t.Fatal(err)
		}
		if line, _ := openAgain(t, path, here, key).HereNotice(); line != "" {
			t.Errorf("said %q", line)
		}
	})
	t.Run("let sync", func(t *testing.T) {
		a, key, path, here := aVaultHere(t)
		it, _ := a.Put(Item{Name: "GitHub", Kind: Password}, "g")
		id := keep(t, a, it.ID, Kept{})
		view, err := a.SyncedView("net", "dev")
		if err != nil {
			t.Fatal(err)
		}
		if err := a.ApplySync(view.Saves, SyncChange{State: view.State, LetGo: []string{id}}); err != nil {
			t.Fatal(err)
		}
		a.Lock()
		if err := os.Remove(here); err != nil {
			t.Fatal(err)
		}
		if line, _ := openAgain(t, path, here, key).HereNotice(); line != "" {
			t.Errorf("said %q", line)
		}
	})
	t.Run("another computer", func(t *testing.T) {
		a, key, path, here := aVaultHere(t)
		it, _ := a.Put(Item{Name: "GitHub", Kind: Password}, "g")
		keep(t, a, it.ID, Kept{})
		// The other computer has its own private folder, and has never kept
		// anything there.
		other := openAgain(t, path, t.TempDir()+"/"+HereName, key)
		if line, _ := other.HereNotice(); line != "" {
			t.Errorf("said %q", line)
		}
		// Nor with the same path, on a computer of the same name with
		// another machine ID, as two that share one home folder and vault
		// file, where the other has no file of its own (#557).
		was := machineName
		machineName = func() string { return "machine the-other-one" }
		t.Cleanup(func() { machineName = was })
		gone := here + ".elsewhere"
		if err := os.Rename(here, gone); err != nil {
			t.Fatal(err)
		}
		same := openAgain(t, path, here, key)
		if line, _ := same.HereNotice(); line != "" {
			t.Errorf("said %q", line)
		}
	})
	t.Run("a note from before the machine ID", func(t *testing.T) {
		// A note named by the computer's name, from an older kakel, says
		// nothing, and goes as this computer saves the vault file.
		a, key, path, here := aVaultHere(t)
		it, _ := a.Put(Item{Name: "GitHub", Kind: Password}, "g")
		keep(t, a, it.ID, Kept{})
		a.mu.Lock()
		before := a.hereWhereBefore()
		a.notes = append(a.notes, hereNote{Where: before, Count: 3})
		a.mu.Unlock()
		if _, err := a.Put(Item{Name: "Bank", Kind: Password}, "b"); err != nil {
			t.Fatal(err)
		}
		again := openAgain(t, path, here, key)
		again.mu.Lock()
		notes := slices.Clone(again.notes)
		again.mu.Unlock()
		if slices.ContainsFunc(notes, func(n hereNote) bool { return n.Where == before }) {
			t.Errorf("the note from before stays: %+v", notes)
		}
	})
}

// A move whose last write fails stands, and ApplySync says so
// (ErrMoveStands): the item is kept here, and out of the vault file.
func TestAMoveWhoseLastWriteFailsSaysItStands(t *testing.T) {
	v, key, path, here := aVaultHere(t)
	it, _ := v.Put(Item{Name: "GitHub", Kind: Password}, "g")
	view, err := v.SyncedView("net", "dev")
	if err != nil {
		t.Fatal(err)
	}
	writes := 0
	newfile.Step = func(p string) error {
		if p == here {
			writes++
			if writes == 2 {
				return errors.New("disk full")
			}
		}
		return nil
	}
	t.Cleanup(func() { newfile.Step = func(string) error { return nil } })
	err = v.ApplySync(view.Saves, SyncChange{State: view.State, KeepHere: []Keep{{Item: it.ID, To: "k1"}}})
	newfile.Step = func(string) error { return nil }
	if !errors.Is(err, ErrMoveStands) {
		t.Fatalf("ApplySync: %v", err)
	}
	if inVaultFile(t, path, key, "g") {
		t.Error("the value is in the vault file")
	}
	if got := itemNamed(t, v, "GitHub"); !got.Here {
		t.Errorf("not kept here: %+v", got)
	}
	if !valueAnywhere(t, path, here, key, "g") {
		t.Error("the value is lost")
	}
}

// A synced item and a kept one of one name, exported, and the synced one
// removed since. Reading the export back with Replace leaves the kept value as
// it was: the synced row is a new item of the vault file, and never goes over
// the kept one (#557).
func TestAReplaceImportAfterTheSyncedOneWentKeepsTheKeptValue(t *testing.T) {
	a, key, path, _ := aVaultHere(t)
	gh, err := a.Put(Item{Name: "GitHub", Kind: Password, User: "robin"}, "kept-value")
	if err != nil {
		t.Fatal(err)
	}
	keep(t, a, gh.ID, Kept{})
	synced, err := a.Put(Item{Name: "GitHub", Kind: Password, User: "robin"}, "synced-value")
	if err != nil {
		t.Fatal(err)
	}
	rows := exportRead(t, a)
	if err := a.Remove(synced.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Import(rows, ReplaceThem); err != nil {
		t.Fatal(err)
	}
	all, _ := a.Everything()
	if !slices.ContainsFunc(all, func(e Export) bool { return e.Here && e.Value == "kept-value" }) {
		t.Errorf("the kept value is lost: %+v", all)
	}
	if inVaultFile(t, path, key, "kept-value") {
		t.Error("the kept value is in the vault file")
	}
	if !inVaultFile(t, path, key, "synced-value") {
		t.Error("the synced row wasn't read back in")
	}
}

// While a goroutine waits for another kakel's lock, as the settling of the
// synced secrets may, what the program's own goroutine asks of the vault is
// answered at once: whether it is locked, and the items as read last. Locked
// meanwhile, the one that waited gets ErrLocked, and writes nothing (#557).
func TestAWaitForAnotherKakelHoldsNothingElseUp(t *testing.T) {
	if os.Getenv("KAKEL_SECRETS_HOLD_LOCK") != "" {
		holdLock(os.Getenv("KAKEL_SECRETS_HOLD_LOCK"))
		return
	}
	v, _, path, _ := aVaultHere(t)
	if _, err := v.Put(Item{Name: "Mail", Kind: Password}, "m"); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestAWaitForAnotherKakelHoldsNothingElseUp$")
	cmd.Env = append(os.Environ(), "KAKEL_SECRETS_HOLD_LOCK="+lockName(path))
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || strings.TrimSpace(line) != "locked" {
		t.Fatalf("the other kakel said %q, %v", line, err)
	}
	waits := make(chan error, 1)
	go func() {
		_, err := v.Items()
		waits <- err
	}()
	// The goroutine is in its wait by now, or soon: each look is answered
	// well before the wait ends.
	time.Sleep(50 * time.Millisecond)
	for range 5 {
		start := time.Now()
		if v.Locked() {
			t.Fatal("locked")
		}
		items, err := v.ItemsRead()
		if err != nil || len(items) != 1 || items[0].Name != "Mail" {
			t.Fatalf("read %+v, %v", items, err)
		}
		if took := time.Since(start); took > time.Second {
			t.Fatalf("a look took %v while another waited", took)
		}
		time.Sleep(20 * time.Millisecond)
	}
	v.Lock()
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if err := <-waits; !errors.Is(err, ErrLocked) {
		t.Errorf("the one that waited, locked meanwhile: %v", err)
	}
}
