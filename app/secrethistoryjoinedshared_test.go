package app

import (
	"os"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/secrets"
)

// Two kakels on one vault file (row 45 of review/secrets-versions.md). History
// is open on one copy of a key kept twice with one passphrase, and the other
// kakel joins the two (JoinSameKeys, as its settling does). The copy isn't
// removed: it went into the other. History should follow it there, as it does
// when this kakel joins, and say nothing of a removal. JoinedInto knows only
// the joins made by this process, so the page closes saying "id_goes was
// removed. Maybe on another computer": a removal the user never made.
func TestHistoryOfAKeyJoinedByAnotherKakelOnTheFileFollowsIt(t *testing.T) {
	a, keyFile := secretsApp(t)
	startVault(t, a)
	_, raw, _ := keyAt(t, "ed25519", false, "")
	v := a.secrets
	stays, err := v.PutSSHKey(secrets.Item{Name: "id_stays"}, raw, "")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, err := v.ImportSecrets([]secrets.Export{{Item: secrets.Item{Name: "id_goes", Kind: secrets.SSHKey}, Key: raw}}, secrets.KeepBoth); err != nil {
		t.Fatal(err)
	}
	all, err := v.Everything()
	if err != nil {
		t.Fatal(err)
	}
	var goes secrets.Item
	for _, e := range all {
		if e.Name == "id_goes" {
			goes = e.Item
		}
	}
	goes.Notes = "a note"
	if _, err := v.PutSSHKey(goes, raw, ""); err != nil {
		t.Fatal(err)
	}
	a.showVault()
	waitFor(t, a, "both keys", func() bool { return hasItem(a, "id_stays") && hasItem(a, "id_goes") })
	a.handle(ShowSecretHistory{ID: goes.ID})
	historyOf(t, a, 1)
	// The other kakel on the same file.
	kraw, err := os.ReadFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.ParsePrivateKey(kraw)
	if err != nil {
		t.Fatal(err)
	}
	other, err := secrets.Open(a.secretsAt)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Unlock([]ssh.Signer{key}); err != nil {
		t.Fatal(err)
	}
	if n, err := other.JoinSameKeys(); err != nil || n != 1 {
		t.Fatalf("the other kakel joined %d: %v", n, err)
	}
	a.showVault()
	a.historyAgain()
	waitFor(t, a, "History closed, or following", func() bool {
		h := shownHistory(a)
		return h == nil || h.ID != goes.ID
	})
	if h := shownHistory(a); h == nil || h.ID != stays.ID {
		t.Errorf("id_goes joined into id_stays by the other kakel, History doesn't follow it: %+v", h)
	}
	if n := lastSaid(a, "was removed"); n.Title != "" {
		t.Errorf("id_goes joined, not removed, and it says %q", n.Title)
	}
}
