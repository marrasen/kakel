package app

import (
	"testing"
	"time"

	"github.com/marrasen/kakel/secrets"
)

// The key is kept twice with two passphrases (row 32
// of review/secrets-versions.md: where the passphrases differ, both stay).
// History is open on one copy, and that copy is removed, as on another
// computer. It isn't joined with the other: it went to Recently deleted. The
// page should close and say "id_goes was removed". It follows the other copy
// instead, by its fingerprint alone, which doesn't tell the passphrase: the
// page now shows another item's earlier values, and its Put Back acts on
// that item, with no word of the removal.
func TestHistoryOfARemovedCopyDoesntFollowAnotherPassphrase(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	_, raw, _ := keyAt(t, "ed25519", false, "")
	v := a.secrets
	if _, err := v.PutSSHKey(secrets.Item{Name: "id_stays"}, raw, ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, err := v.ImportSecrets([]secrets.Export{{Item: secrets.Item{Name: "id_goes", Kind: secrets.SSHKey}, Key: raw}}, secrets.KeepBoth); err != nil {
		t.Fatal(err)
	}
	a.showVault()
	waitFor(t, a, "both keys", func() bool { return hasItem(a, "id_stays") && hasItem(a, "id_goes") })
	changeKey(t, a, "id_goes", "other words")
	goes := itemOf(t, a, "id_goes")
	a.handle(ShowSecretHistory{ID: goes.ID})
	historyOf(t, a, 1)
	if err := v.Remove(goes.ID); err != nil {
		t.Fatal(err)
	}
	a.showVault()
	a.historyAgain()
	waitFor(t, a, "History closed, or following", func() bool {
		h := shownHistory(a)
		return h == nil || h.ID != goes.ID
	})
	if h := shownHistory(a); h != nil {
		t.Errorf("id_goes removed, History shows %s (%q), another item with another passphrase", h.ID, h.Name)
	}
	if n := lastSaid(a, "was removed"); n.Title == "" {
		t.Errorf("id_goes removed, nothing says so")
	}
}
