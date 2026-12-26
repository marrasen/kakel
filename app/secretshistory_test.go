package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/secrets"
)

// historyOf is the History page as the app last published it, once it has
// read n earlier values.
func historyOf(t *testing.T, a *app, n int) *SecretHistory {
	t.Helper()
	waitFor(t, a, "the history read", func() bool {
		h := shownHistory(a)
		own := a.history[a.frontID()]
		return h != nil && h.Read && len(h.Earlier) == n && own != nil && !own.reading
	})
	return shownHistory(a)
}

// History lists an item's earlier values, the newest first, without their
// values; Show sends one, Hide takes it away, Copy puts it on the clipboard as
// Copy does, Put Back makes it the value and keeps what it replaced, and
// Forget History takes them all.
func TestHistoryShowsCopiesPutsBackAndForgets(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	putNow(t, a, PutSecret{Name: "db", Kind: secrets.Password, Value: "hunter2"})
	id := itemOf(t, a, "db").ID
	putNow(t, a, PutSecret{ID: id, Name: "db", Kind: secrets.Password, Value: "swordfish"})
	putNow(t, a, PutSecret{ID: id, Name: "db", Kind: secrets.Password, Value: "letmein"})
	waitFor(t, a, "the count", func() bool { return itemOf(t, a, "db").Earlier == 2 })

	a.handle(ShowSecretHistory{ID: id})
	h := historyOf(t, a, 2)
	if h.ID != id || h.Name != "db" {
		t.Fatalf("the page is %+v", h)
	}
	for _, e := range h.Earlier {
		if e.Shown || e.Value != "" || e.From == "" || e.At.IsZero() {
			t.Fatalf("an earlier value is sent as %+v", e)
		}
	}
	newest := h.Earlier[0]
	if !newest.At.After(h.Earlier[1].At) && !newest.At.Equal(h.Earlier[1].At) {
		t.Errorf("not the newest first: %+v", h.Earlier)
	}

	a.handle(ShowEarlierValue{ID: id, Earlier: newest.ID})
	waitFor(t, a, "the value shown", func() bool {
		h := shownHistory(a)
		return h != nil && len(h.Earlier) == 2 && h.Earlier[0].Shown
	})
	if got := shownHistory(a).Earlier; got[0].Value != "swordfish" || got[1].Value != "" {
		t.Fatalf("shown, they are %+v", got)
	}
	a.handle(ShowEarlierValue{ID: id, Earlier: newest.ID, Hide: true})
	if got := shownHistory(a).Earlier; got[0].Shown || got[0].Value != "" {
		t.Fatalf("hidden, it is %+v", got[0])
	}

	a.handle(CopyEarlierValue{ID: id, Earlier: newest.ID})
	waitFor(t, a, "the copy", func() bool {
		return slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Clipboard == "swordfish" })
	})
	n := a.st.Notices[len(a.st.Notices)-1]
	if !n.Forget || strings.Contains(n.Title+n.Body, "swordfish") || n.logged == "" || strings.Contains(n.logged, "db") {
		t.Fatalf("copying said %+v", n)
	}

	a.handle(PutEarlierBack{ID: id, Earlier: newest.ID})
	historyOf(t, a, 3)
	if v, _ := a.secrets.Secret(id); v != "swordfish" {
		t.Fatalf("put back, the value is %q", v)
	}

	a.handle(ForgetSecretHistory{ID: id})
	historyOf(t, a, 0)
	if v, _ := a.secrets.Secret(id); v != "swordfish" {
		t.Fatalf("forgotten, the value is %q", v)
	}
	waitFor(t, a, "the count", func() bool { return itemOf(t, a, "db").Earlier == 0 })

	a.handle(CloseSecretHistory{})
	if shownHistory(a) != nil {
		t.Fatal("closed, the page is still published")
	}
}

// Locked, the History page and the values it showed are forgotten.
func TestHistoryGoesAsTheSecretsLock(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	putNow(t, a, PutSecret{Name: "db", Kind: secrets.Password, Value: "one"})
	id := itemOf(t, a, "db").ID
	putNow(t, a, PutSecret{ID: id, Name: "db", Kind: secrets.Password, Value: "two"})
	a.handle(ShowSecretHistory{ID: id})
	h := historyOf(t, a, 1)
	a.handle(ShowEarlierValue{ID: id, Earlier: h.Earlier[0].ID})
	waitFor(t, a, "the value shown", func() bool {
		h := shownHistory(a)
		return h != nil && len(h.Earlier) == 1 && h.Earlier[0].Shown
	})
	a.handle(LockSecrets{})
	if shownHistory(a) != nil || len(a.history) != 0 {
		t.Fatalf("locked, the history is %+v", shownHistory(a))
	}
}

// An earlier value forgotten meanwhile, on another computer, can't be put
// back: that is said, and logged without the item's name.
func TestAnEarlierValueForgottenMeanwhileIsSaid(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	putNow(t, a, PutSecret{Name: "db", Kind: secrets.Password, Value: "one"})
	id := itemOf(t, a, "db").ID
	putNow(t, a, PutSecret{ID: id, Name: "db", Kind: secrets.Password, Value: "two"})
	a.handle(ShowSecretHistory{ID: id})
	h := historyOf(t, a, 1)
	if err := a.secrets.ForgetHistory(id); err != nil {
		t.Fatal(err)
	}
	a.handle(PutEarlierBack{ID: id, Earlier: h.Earlier[0].ID})
	waitFor(t, a, "the failure said", func() bool {
		return slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Title == "Couldn't put the earlier value back" })
	})
	n := a.st.Notices[len(a.st.Notices)-1]
	if !strings.Contains(n.Body, "isn't there any more") || strings.Contains(n.logged, "db") {
		t.Fatalf("said %+v", n)
	}
	if v, _ := a.secrets.Secret(id); v != "two" {
		t.Fatalf("the value is %q", v)
	}
}

// shownHistory is the History page of the window in front, as the state has
// it.
func shownHistory(a *app) *SecretHistory { return a.st.Secrets.histories[a.frontID()] }
