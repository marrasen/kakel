package secrets

import (
	"errors"
	"os"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// What a vault keeps of the syncing is written in the same save as the items,
// read back after a lock, and gives the file a version an older kakel refuses.
func TestSyncStateIsKeptWithTheItems(t *testing.T) {
	v, signer, path := aVault(t)
	gh, err := v.Put(Item{Name: "GitHub", Kind: Password}, "one")
	if err != nil {
		t.Fatal(err)
	}
	view, err := v.SyncedView("net", "dev")
	if err != nil || view.Started || len(view.Items) != 1 {
		t.Fatalf("the first view: %+v, %v", view, err)
	}
	st := SyncState{Network: "net", Device: "dev", Marks: []SyncMark{{Item: gh.ID, Record: "r1", Version: "v1", Sum: "s"}}}
	came := Export{Item: Item{ID: "aaaa", Name: "Mail", Kind: Note}, Value: "two"}
	if err := v.ApplySync(view.Saves, SyncChange{State: st, Put: []Export{came}, KeepHere: []string{gh.ID}}); err != nil {
		t.Fatal(err)
	}
	if fileVersionOf(t, path) != syncedVersion {
		t.Error("a vault that syncs keeps its version")
	}
	// A view read before is stale now.
	if err := v.ApplySync(view.Saves, SyncChange{State: st}); !errors.Is(err, ErrVaultChanged) {
		t.Errorf("a change over a stale view: %v", err)
	}
	v.Lock()
	if err := v.Unlock([]ssh.Signer{signer}); err != nil {
		t.Fatal(err)
	}
	view, err = v.SyncedView("net", "dev")
	if err != nil || !view.Started || len(view.State.Marks) != 1 || view.State.Marks[0].Record != "r1" || len(view.Items) != 2 {
		t.Fatalf("after a lock: %+v, %v", view, err)
	}
	if it := itemNamed(t, v, "GitHub"); !it.KeepHere {
		t.Error("kept here is forgotten")
	}
	if other, _ := v.SyncedView("net", "other device"); other.Started {
		t.Error("another device's state is this one's")
	}
	if err := v.ApplySync(view.Saves, SyncChange{State: st, Remove: []string{"aaaa"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Secret("aaaa"); !errors.Is(err, ErrNoSuchItem) {
		t.Errorf("a removed item is there: %v", err)
	}
	// An older kakel refuses the file.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	older := strings.Replace(string(raw), `"version": 2`, `"version": 3`, 1)
	if err := os.WriteFile(path+".newer", []byte(older), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path + ".newer"); err == nil {
		t.Error("a file from a newer kakel opens")
	}
	if err := v.StopSyncing("net", "dev"); err != nil {
		t.Fatal(err)
	}
	if fileVersionOf(t, path) != fileVersion {
		t.Error("with syncing off, the file keeps the version of one that syncs")
	}
	if it := itemNamed(t, v, "GitHub"); it.Name != "GitHub" {
		t.Error("with syncing off, the items go")
	}
}

// A synced item can't be the vault key, or have no name.
func TestApplySyncRefusesWhatCantBeKept(t *testing.T) {
	v, _, _ := aVault(t)
	view, err := v.SyncedView("net", "dev")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []Export{
		{Item: Item{ID: "a", Name: "x", Kind: VaultKey}},
		{Item: Item{ID: "a", Name: " ", Kind: Password}},
		{Item: Item{Name: "x", Kind: Password}},
	} {
		if err := v.ApplySync(view.Saves, SyncChange{Put: []Export{e}}); err == nil {
			t.Errorf("%+v is kept", e.Item)
		}
	}
}

func fileVersionOf(t *testing.T, path string) int {
	t.Helper()
	f, err := readFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return f.Version
}
