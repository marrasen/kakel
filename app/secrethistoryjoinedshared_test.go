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
	a, stays, goes := historyOnAJoinedCopy(t, func(a *app) {
		a.showVault()
		a.historyAgain()
	})
	historyFollowsTheJoin(t, a, stays, goes)
}

// The vault was read again elsewhere first (by a look at its SSH keys, say)
// and the list published, before the pane's own read came back: that read
// finds the list as it was, and History was read again by no one. It stayed
// on id_goes, gone from the list.
func TestHistoryOfAKeyJoinedFollowsItWhereTheListWasPublishedFirst(t *testing.T) {
	a, stays, goes := historyOnAJoinedCopy(t, func(a *app) {
		if _, err := a.secrets.Items(); err != nil {
			t.Fatal(err)
		}
		a.publishVault()
		a.showVault()
	})
	historyFollowsTheJoin(t, a, stays, goes)
}

// historyOnAJoinedCopy opens History on id_goes, a second copy of the key
// id_stays, has another kakel on the vault file join the two, and then runs
// then: how this kakel comes to see it.
func historyOnAJoinedCopy(t *testing.T, then func(a *app)) (a *app, stays string, goes secrets.Item) {
	t.Helper()
	a, keyFile := secretsApp(t)
	startVault(t, a)
	_, raw, _ := keyAt(t, "ed25519", false, "")
	v := a.secrets
	kept, err := v.PutSSHKey(secrets.Item{Name: "id_stays"}, raw, "")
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
	then(a)
	return a, kept.ID, goes
}

// historyFollowsTheJoin waits for History to leave goes, and checks it went
// to stays, saying nothing of a removal.
func historyFollowsTheJoin(t *testing.T, a *app, stays string, goes secrets.Item) {
	t.Helper()
	waitFor(t, a, "History closed, or following", func() bool {
		h := shownHistory(a)
		return h == nil || h.ID != goes.ID
	})
	if h := shownHistory(a); h == nil || h.ID != stays {
		t.Errorf("id_goes joined into id_stays by the other kakel, History doesn't follow it: %+v", h)
	}
	if n := lastSaid(a, "was removed"); n.Title != "" {
		t.Errorf("id_goes joined, not removed, and it says %q", n.Title)
	}
}
