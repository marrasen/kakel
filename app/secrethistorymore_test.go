package app

import (
	"bytes"
	"log"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/secrets"
)

// More of History in the app (#517): the lock, the Window Log, and each
// window's page of its own.

// Copy of an earlier value of an SSH key that had no passphrase says so, and
// the Window Log names no secret, though the notice does.
func TestCopyOfAnEarlierKeyWithNoPassphraseLogsNoName(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	at, _, _ := keyAt(t, "ed25519", false, "")
	a.handle(AddSSHKey{Path: at})
	it := keyItem(t, a, "id_ed25519")
	changeKey(t, a, "id_ed25519", "new words")
	a.handle(ShowSecretHistory{ID: it.ID})
	h := historyOf(t, a, 1)
	logged := &bytes.Buffer{}
	was := log.Writer()
	log.SetOutput(logged)
	t.Cleanup(func() { log.SetOutput(was) })
	n := len(a.st.Notices)
	a.handle(CopyEarlierValue{ID: it.ID, Earlier: h.Earlier[0].ID})
	waitFor(t, a, "it said", func() bool { return len(a.st.Notices) > n })
	if strings.Contains(logged.String(), "id_ed25519") {
		t.Errorf("the Window Log names the key: %q", logged.String())
	}
}

// A Copy asked for just before the secrets lock puts nothing on the clipboard
// once they are locked: the earlier value is read off the loop, and the
// answer that comes after the lock is dropped.
func TestACopyAnsweredAfterTheLockCopiesNothing(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	putNow(t, a, PutSecret{Name: "db", Kind: secrets.Password, Value: "old-one"})
	id := itemOf(t, a, "db").ID
	putNow(t, a, PutSecret{ID: id, Name: "db", Kind: secrets.Password, Value: "new-one"})
	a.handle(ShowSecretHistory{ID: id})
	h := historyOf(t, a, 1)
	a.handle(CopyEarlierValue{ID: id, Earlier: h.Earlier[0].ID})
	// The read is done, and its answer waits for the loop, as the user
	// locks.
	time.Sleep(200 * time.Millisecond)
	a.handle(LockSecrets{})
	waitFor(t, a, "the answer", func() bool { return len(a.events) == 0 })
	time.Sleep(50 * time.Millisecond)
	for len(a.events) > 0 {
		(<-a.events)()
	}
	if slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Clipboard == "old-one" }) || a.copied == "old-one" {
		t.Error("locked, the earlier value is put on the clipboard")
	}
}

// Each window has its History page: one window's value shown isn't sent to
// another that opens History of the same item, another's Back leaves this
// one's page as it is, and opening History again starts with every value
// hidden.
func TestEachWindowHasItsOwnHistory(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	putNow(t, a, PutSecret{Name: "db", Kind: secrets.Password, Value: "old-one"})
	id := itemOf(t, a, "db").ID
	putNow(t, a, PutSecret{ID: id, Name: "db", Kind: secrets.Password, Value: "new-one"})
	one := a.cur
	a.handle(ShowSecretHistory{ID: id})
	h := historyOf(t, a, 1)
	a.handle(ShowEarlierValue{ID: id, Earlier: h.Earlier[0].ID})
	waitFor(t, a, "the value shown", func() bool {
		h := shownHistory(a)
		return h != nil && len(h.Earlier) == 1 && h.Earlier[0].Shown
	})
	// Another window opens History of the same item.
	two := &ownWin{id: one.id + 100}
	a.cur = two
	a.handle(ShowSecretHistory{ID: id})
	h = historyOf(t, a, 1)
	if h.Earlier[0].Shown || h.Earlier[0].Value != "" {
		t.Error("the second window's History opens with the first's value shown")
	}
	a.handle(CloseSecretHistory{})
	a.cur = one
	if h := shownHistory(a); h == nil || !h.Earlier[0].Shown || h.Earlier[0].Value != "old-one" {
		t.Errorf("the other window's Back took this one's page: %+v", h)
	}
	// Opened again, it starts hidden.
	a.handle(ShowSecretHistory{ID: id})
	if h := historyOf(t, a, 1); h.Earlier[0].Shown {
		t.Error("opened again, History shows the value shown before")
	}
}

// A Secrets tab closed with History open and a value shown takes the page
// with it, and the value: nothing of it stays in the program's state.
func TestAWindowClosedWithAValueShownForgetsIt(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	putNow(t, a, PutSecret{Name: "db", Kind: secrets.Password, Value: "old-one"})
	id := itemOf(t, a, "db").ID
	putNow(t, a, PutSecret{ID: id, Name: "db", Kind: secrets.Password, Value: "new-one"})
	a.handle(ShowSecretHistory{ID: id})
	h := historyOf(t, a, 1)
	a.handle(ShowEarlierValue{ID: id, Earlier: h.Earlier[0].ID})
	waitFor(t, a, "the value shown", func() bool {
		h := shownHistory(a)
		return h != nil && len(h.Earlier) == 1 && h.Earlier[0].Shown
	})
	// The Secrets pane is closed, as its tab's close does.
	a.handle(ClosePane{Pane: a.st.Focus})
	waitFor(t, a, "the pane gone", func() bool { return a.kindOfPane(a.st.Focus) != KindSecrets })
	if h := shownHistory(a); h != nil && slices.ContainsFunc(h.Earlier, func(e SecretEarlier) bool { return e.Value != "" }) || len(a.history) != 0 {
		t.Error("the Secrets pane closed, the earlier value is still in the state")
	}
}
