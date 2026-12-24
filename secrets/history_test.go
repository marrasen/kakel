package secrets

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"slices"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/sshtest"
)

// earlierValues is the values of the item id's earlier values, the newest
// first.
func earlierValues(t *testing.T, v *Vault, id string) []string {
	t.Helper()
	h, err := v.History(id)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, e := range h {
		out = append(out, e.Value)
	}
	return out
}

// Row 34: each change the user makes keeps what it replaced, whole, with when
// and on which computer, the newest first; and it is there after the vault
// is opened again.
func TestEveryChangeKeepsTheEarlierValue(t *testing.T) {
	v, key, path := aVault(t)
	v.SetComputer("laptop")
	it, err := v.Put(Item{Name: "GitHub", Kind: Password, User: "robin"}, "one")
	if err != nil {
		t.Fatal(err)
	}
	if got := earlierValues(t, v, it.ID); len(got) != 0 {
		t.Fatalf("a new item has earlier values %q", got)
	}
	if it, err = v.Put(it, "two"); err != nil {
		t.Fatal(err)
	}
	it.User = "robin2"
	if it, err = v.PutDetails(it); err != nil {
		t.Fatal(err)
	}
	h, err := v.History(it.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(h) != 2 || h[0].Value != "two" || h[0].User != "robin" || h[1].Value != "one" {
		t.Fatalf("the history is %+v", h)
	}
	if h[0].From != "laptop" || h[0].At.IsZero() || h[0].ID == h[1].ID {
		t.Errorf("an earlier value says %+v", h[0])
	}
	if it := itemNamed(t, v, "GitHub"); it.Earlier != 2 {
		t.Errorf("the list says %d earlier values", it.Earlier)
	}

	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Unlock([]ssh.Signer{key}); err != nil {
		t.Fatal(err)
	}
	if got := earlierValues(t, again, it.ID); !slices.Equal(got, []string{"two", "one"}) {
		t.Errorf("opened again, the history is %q", got)
	}
}

// Row 34: a change that changes nothing keeps no earlier value.
func TestAnEditThatChangesNothingKeepsNoEarlierValue(t *testing.T) {
	v, _, _ := aVault(t)
	it, err := v.Put(Item{Name: "GitHub", Kind: Password, Logins: []string{}}, "one")
	if err != nil {
		t.Fatal(err)
	}
	if it, err = v.Put(it, "one"); err != nil {
		t.Fatal(err)
	}
	it.Logins = nil
	if _, err := v.PutDetails(it); err != nil {
		t.Fatal(err)
	}
	if got := earlierValues(t, v, it.ID); len(got) != 0 {
		t.Errorf("changing nothing kept %q", got)
	}
}

// Row 35: putting an earlier value back is a change too, so what it replaced
// is kept. Forgotten, nothing is there to put back, and the forgetting is
// kept in the file.
func TestPutBackKeepsWhatItReplaced(t *testing.T) {
	v, key, path := aVault(t)
	it, err := v.Put(Item{Name: "GitHub", Kind: Password, Notes: "first"}, "one")
	if err != nil {
		t.Fatal(err)
	}
	it.Notes = "second"
	if it, err = v.Put(it, "two"); err != nil {
		t.Fatal(err)
	}
	h, _ := v.History(it.ID)
	back, err := v.PutBack(it.ID, h[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := v.Secret(it.ID); s != "one" || back.Notes != "first" || back.ID != it.ID {
		t.Fatalf("put back %q, %+v", s, back)
	}
	if got := earlierValues(t, v, it.ID); !slices.Equal(got, []string{"two", "one"}) {
		t.Errorf("after putting back, the history is %q", got)
	}
	if _, err := v.PutBack(it.ID, "0123456789abcdef"); !errors.Is(err, ErrNoSuchEarlier) {
		t.Errorf("put back what isn't there: %v", err)
	}

	h, _ = v.History(it.ID)
	if err := v.ForgetHistory(it.ID); err != nil {
		t.Fatal(err)
	}
	if got := earlierValues(t, v, it.ID); len(got) != 0 {
		t.Errorf("forgotten, the history is %q", got)
	}
	if _, err := v.PutBack(it.ID, h[0].ID); !errors.Is(err, ErrNoSuchEarlier) {
		t.Errorf("put back a forgotten value: %v", err)
	}
	other, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Unlock([]ssh.Signer{key}); err != nil {
		t.Fatal(err)
	}
	all, _ := other.Everything()
	if len(all) != 1 || len(all[0].History) != 0 || len(all[0].Forgot) != len(h) {
		t.Errorf("the file holds %d earlier values and %d forgotten", len(all[0].History), len(all[0].Forgot))
	}
}

// Row 35: an SSH key's earlier value is its key and passphrase together, and
// is put back so. A passphrase made an SSH key keeps nothing, and neither is
// put back on the other.
func TestAnSSHKeyIsPutBackWithItsPassphrase(t *testing.T) {
	raw, _ := sshtest.KeyFile{Kind: "ed25519", Pass: "old"}.Make(t)
	v, _, _ := aVault(t)
	it, err := v.PutSSHKey(Item{Name: "id_ed25519"}, raw, "old")
	if err != nil {
		t.Fatal(err)
	}
	sum, _ := v.SSHKeySum(it.ID)
	if _, err := v.ChangeKeyPassphrase(it.ID, sum, "new"); err != nil {
		t.Fatal(err)
	}
	h, _ := v.History(it.ID)
	if len(h) != 1 || h[0].Value != "old" || string(h[0].Key) != string(raw) {
		t.Fatalf("the history is %+v", h)
	}
	if _, err := v.PutBack(it.ID, h[0].ID); err != nil {
		t.Fatal(err)
	}
	key, pass, _ := v.SSHKeyOf(it.ID)
	if pass != "old" || string(key) != string(raw) {
		t.Errorf("put back %q and another key", pass)
	}
	if _, err := OpenKey(key, "old"); err != nil {
		t.Errorf("the key put back doesn't open with its passphrase: %v", err)
	}
	if got := earlierValues(t, v, it.ID); !slices.Equal(got, []string{"new", "old"}) {
		t.Errorf("the history is %q", got)
	}

	// An earlier SSH key on a password: refused.
	pw, err := v.Put(Item{Name: "pw", Kind: Password}, "x")
	if err != nil {
		t.Fatal(err)
	}
	v.mu.Lock()
	for i := range v.items {
		if v.items[i].ID == pw.ID {
			v.items[i].History = append(v.items[i].History, h[0])
		}
	}
	v.mu.Unlock()
	if _, err := v.PutBack(pw.ID, h[0].ID); !errors.Is(err, ErrPutBackKind) {
		t.Errorf("an SSH key put back on a password: %v", err)
	}
}

// Row 46: a vault file with earlier values, or forgotten ones, is written at
// version 2, which a released kakel refuses rather than drop them.
func TestAFileWithHistoryIsRefusedByAnOlderKakel(t *testing.T) {
	v, _, path := aVault(t)
	it, err := v.Put(Item{Name: "a", Kind: Password}, "x")
	if err != nil {
		t.Fatal(err)
	}
	if versionOf(t, path) != fileVersion {
		t.Fatal("a file without history isn't version 1")
	}
	if _, err := v.Put(it, "y"); err != nil {
		t.Fatal(err)
	}
	if versionOf(t, path) <= 1 {
		t.Fatal("a file with history is version 1, which a released kakel reads and drops it from")
	}
	// Synced, the IDs forgotten stay, and so does version 2.
	if err := v.ApplySync(v.saves, SyncChange{State: SyncState{Network: "n", Device: "d",
		Marks: []SyncMark{{Item: it.ID, Record: "r"}}}}); err != nil {
		t.Fatal(err)
	}
	if err := v.ForgetHistory(it.ID); err != nil {
		t.Fatal(err)
	}
	if versionOf(t, path) <= 1 {
		t.Fatal("a file with forgotten values is version 1, so a released kakel could bring them back")
	}
}

// Row 46: a file whose history is forgotten, never synced, holds no earlier
// value, only their IDs, which matter to no older kakel: it is version 1
// again, which an older kakel reads.
func TestAFileWithItsHistoryForgottenAndNeverSyncedIsVersionOne(t *testing.T) {
	v, _, path := aVault(t)
	it, err := v.Put(Item{Name: "a", Kind: Password}, "x")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Put(it, "y"); err != nil {
		t.Fatal(err)
	}
	if err := v.ForgetHistory(it.ID); err != nil {
		t.Fatal(err)
	}
	if versionOf(t, path) != fileVersion {
		t.Errorf("the file is version %d, with no earlier value and no sync", versionOf(t, path))
	}
}

// Row 46: the file of the items kept here is version 2 once one has earlier
// values, and those are never in the vault file.
func TestAKeptFileWithHistoryIsVersionTwo(t *testing.T) {
	v, key, path, here := aVaultHere(t)
	gh, err := v.Put(Item{Name: "GitHub", Kind: Password}, "one")
	if err != nil {
		t.Fatal(err)
	}
	id := keep(t, v, gh.ID, Kept{Network: "net", Record: "r1", Version: "v1"})
	if versionOf(t, here) != hereVersion {
		t.Fatal("a kept file without history isn't version 1")
	}
	if _, err := v.Put(itemNamed(t, v, "GitHub"), "two"); err != nil {
		t.Fatal(err)
	}
	if versionOf(t, here) != hereHistoryVersion {
		t.Fatal("a kept file with history isn't version 2")
	}
	if got := earlierValues(t, v, id); !slices.Equal(got, []string{"one"}) {
		t.Errorf("the kept item's history is %q", got)
	}
	other, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Unlock([]ssh.Signer{key}); err != nil {
		t.Fatal(err)
	}
	all, _ := other.Everything()
	for _, e := range all {
		for _, h := range e.History {
			if h.Value == "one" {
				t.Error("a kept item's earlier value is in the vault file")
			}
		}
	}
}

// Row 47: two copies of one SSH key joined keep both histories, and what each
// forgot; joining keeps no earlier value of its own.
func TestJoinedKeysKeepBothHistories(t *testing.T) {
	v, _, _ := aVault(t)
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	first := time.Now().Add(-time.Hour)
	arrived(t, v, "id_work", lockedFile(t, priv, "s3cret"), "s3cret", first)
	arrived(t, v, "id_work (desk)", lockedFile(t, priv, "s3cret"), "s3cret", time.Now())
	v.mu.Lock()
	v.items[0].History = []Earlier{{ID: "0000000000000001", At: first, Kind: SSHKey, Name: "id_work", Value: "a"}}
	v.items[1].History = []Earlier{{ID: "0000000000000002", At: first.Add(time.Minute), Kind: SSHKey, Name: "id_work", Value: "b"}}
	v.items[1].Forgot = []string{"0000000000000003"}
	if err := v.save(); err != nil {
		t.Fatal(err)
	}
	v.mu.Unlock()
	if n, err := v.JoinSameKeys(); err != nil || n != 1 {
		t.Fatalf("joined %d: %v", n, err)
	}
	keys, _ := v.SSHKeys()
	if len(keys) != 1 {
		t.Fatalf("left %d keys", len(keys))
	}
	if got := earlierValues(t, v, keys[0].ID); !slices.Equal(got, []string{"b", "a"}) {
		t.Errorf("the history kept is %q", got)
	}
	v.mu.Lock()
	forgot := v.items[0].Forgot
	v.mu.Unlock()
	if !slices.Equal(forgot, []string{"0000000000000003"}) {
		t.Errorf("forgotten kept: %q", forgot)
	}
}
