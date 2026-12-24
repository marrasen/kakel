package app

import (
	"slices"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/secrets"
)

// A new passphrase on an SSH key: the key is the same key, and servers that
// take it still do. The row says the passphrase changed, not the key and
// passphrase, which would tell the user the key itself changed.
func TestANewPassphraseIsntANewKey(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	at, _, _ := keyAt(t, "ed25519", false, "")
	a.handle(AddSSHKey{Path: at})
	it := keyItem(t, a, "id_ed25519")
	changeKey(t, a, "id_ed25519", "new words")
	a.handle(ShowSecretHistory{ID: it.ID})
	h := historyOf(t, a, 1)
	if !slices.Equal(h.Earlier[0].Changed, []secrets.Field{secrets.FieldPassphrase}) {
		t.Errorf("only the passphrase changed, and the row says %v changed", h.Earlier[0].Changed)
	}
}

// History open on an item that is then kept on this computer only: the item
// gets a new ID, and History follows it there, not saying "Bank was removed.
// Maybe on another computer.", as it was kept here, not removed.
func TestHistoryFollowsKeepHere(t *testing.T) {
	desk, lap := syncedPair(t)
	desk.handle(ShowSecrets{})
	waitFor(t, desk, "the secrets pane", func() bool { return desk.kindOfPane(desk.st.Focus) == KindSecrets })
	id := itemOf(t, desk, "Bank").ID
	putNow(t, desk, PutSecret{ID: id, Name: "Bank", Kind: itemOf(t, desk, "Bank").Kind, Value: "a new one"})
	desk.handle(ShowSecretHistory{ID: id})
	historyOf(t, desk, 1)
	desk.handle(KeepSecretHere{ID: id, OthersKeep: true})
	waitAll(t, "it kept here", func() bool {
		return hasItem(desk, "Bank") && itemOf(t, desk, "Bank").Here && lastSaid(desk, "on this computer only").Title != ""
	}, desk, lap)
	waitAll(t, "the page says so", func() bool { h := shownHistory(desk); return h == nil || h.Here }, desk, lap)
	if h := shownHistory(desk); h == nil || len(h.Earlier) != 1 {
		t.Fatalf("kept here, History is %+v, and it says %q: %q", h, lastSaid(desk, "was removed").Title, lastSaid(desk, "was removed").Body)
	}
	if n := lastSaid(desk, "was removed"); n.Title != "" {
		t.Errorf("kept here, it says %q", n.Title)
	}
}

// A value shown on History, and the Secrets tab moved to another window: the
// window it left has no Secrets tab, and the program keeps nothing of its
// page, nor the value shown, nor draws it again if the tab comes back.
func TestATabMovedAwayTakesItsHistoryWithIt(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	putNow(t, a, PutSecret{Name: "db", Kind: secrets.Password, Value: "old-one"})
	id := itemOf(t, a, "db").ID
	putNow(t, a, PutSecret{ID: id, Name: "db", Kind: secrets.Password, Value: "new-one"})
	one := a.cur
	pane := a.st.Focus
	a.handle(ShowSecretHistory{ID: id})
	h := historyOf(t, a, 1)
	a.handle(ShowEarlierValue{ID: id, Earlier: h.Earlier[0].ID})
	waitFor(t, a, "the value shown", func() bool {
		h := shownHistory(a)
		return h != nil && len(h.Earlier) == 1 && h.Earlier[0].Shown
	})
	two := a.addWindow(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), nil)
	a.front(two)
	a.handle(PaneToWindow{Pane: pane})
	if a.ownerOf(pane) != two {
		t.Fatal("the Secrets tab didn't move")
	}
	if p := a.history[one.id]; p != nil {
		t.Errorf("the Secrets tab moved away, the window it left still holds its History, with %d values", len(p.values))
	}
	a.front(one)
	a.handle(PaneToWindow{Pane: pane})
	if h := shownHistory(a); h != nil {
		t.Errorf("the Secrets tab back, History is drawn open again: %+v", h)
	}
}

// History open on a copy of an SSH key that is joined with another copy of it
// (JoinSameKeys): the copy goes, and History shows the key that stays, which
// has its earlier values, without saying it was removed.
func TestHistoryOfAJoinedKeyFollowsTheKeyThatStays(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	_, raw, _ := keyAt(t, "ed25519", false, "")
	v := a.secrets
	stays, err := v.PutSSHKey(secrets.Item{Name: "id_stays"}, raw, "")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	// A second copy, as one made on another computer comes: the vault
	// refuses a key it has from the user, not from a file brought in.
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
	if n, err := v.JoinSameKeys(); err != nil || n != 1 {
		t.Fatalf("joined %d: %v", n, err)
	}
	a.showVault()
	a.historyAgain()
	waitFor(t, a, "History of the key that stays", func() bool {
		h := shownHistory(a)
		return h != nil && h.ID == stays.ID && h.Read && len(h.Earlier) == 1
	})
	if n := lastSaid(a, "was removed"); n.Title != "" {
		t.Errorf("joined, it says %q", n.Title)
	}
}
