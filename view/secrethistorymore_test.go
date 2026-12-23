package view

import (
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/secrets"
)

// More of the History page (#517): no value stays in it once it goes, the
// keyboard, what each row says, and the questions' words.

// rvPage is GitHub's History as the app publishes it.
func rvPage(earlier []app.SecretEarlier) *app.SecretHistory {
	return &app.SecretHistory{ID: "GitHub", Name: "GitHub", Kind: secrets.Password, Read: true, Earlier: earlier}
}

// A value shown, and the page left by Back: the row's value goes at once.
func TestAValueShownIsForgottenByThePageAsItGoes(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	h := hsOpen(t, win, publish, hsEarlier(3, true))
	settle()
	r := historyRows(h)[0]
	if r.value.Text != "made-up-old-password" {
		t.Fatalf("shown, it says %q", r.value.Text)
	}
	win.secrets.back(lastUI)
	// The app forgets the page, as CloseSecretHistory does.
	publish(hsState(nil))
	settle()
	if r.value.Text != "" {
		t.Errorf("the page gone, the row still holds the value %q", r.value.Text)
	}
}

// Locked with a value shown: the page goes, and the value goes with it.
func TestAValueShownIsForgottenByThePageAsTheSecretsLock(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	h := hsOpen(t, win, publish, hsEarlier(3, true))
	settle()
	r := historyRows(h)[0]
	st := hsState(nil)
	st.Secrets.Open = false
	publish(st)
	settle()
	if win.secrets.page != "" {
		t.Fatalf("locked, the page %q stays", win.secrets.page)
	}
	if r.value.Text != "" {
		t.Errorf("locked, the row still holds the value %q", r.value.Text)
	}
}

// Back with a value shown, and History of the same item opened again: the
// value isn't drawn again, the rows come anew.
func TestHistoryOpenedAgainDoesntShowTheOldValue(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	h := hsOpen(t, win, publish, hsEarlier(3, true))
	settle()
	win.secrets.back(lastUI)
	publish(hsState(nil))
	settle()
	sentIntents()
	win.secrets.openHistory(hsItem(win, "GitHub"), lastUI)
	publish(hsState(rvPage(hsEarlier(3, false))))
	seen := false
	for range 30 {
		frames(1)
		for _, r := range historyRows(h) {
			if at, ok := lastUI.Bounds(r.valueAt); ok && at.Size().H > 1 && r.value.Text != "" {
				seen = true
			}
		}
	}
	if seen {
		t.Error("opened again, the value shown before is drawn again")
	}
}

// Show by the keyboard: Show folds away as Hide comes, and the keyboard
// should be on Hide, not on a button folded to nothing.
func TestShowByTheKeyboardLeavesTheKeyboardOnHide(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	h := hsOpen(t, win, publish, hsEarlier(3, false))
	settle()
	r := historyRows(h)[0]
	show, hide := r.buttons[0], r.buttons[1]
	lastUI.Focus(show)
	frames(2)
	pressKey(gi.KeyEnter, 0)
	publish(hsState(rvPage(hsEarlier(3, true))))
	settle()
	f := lastUI.Focused()
	if f != gunim.Node(hide) && f != gunim.Node(r.hideAt) {
		at, _ := lastUI.Bounds(show)
		t.Errorf("shown by the keyboard, the keyboard is on %T (Show, %v wide), not Hide", f, at.Size().W)
	}
}

// An SSH key's earlier passphrase, from before the passphrase became the
// key (AdoptKeyFiles), can't be put back: Put Back is there, but off, and
// says why.
func TestPutBackIsntOfferedWhereItCantWork(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	publish(hsState(nil))
	settle()
	win.secrets.openHistory(hsItem(win, "GitHub"), lastUI)
	earlier := []app.SecretEarlier{{ID: "p1", At: hsAt, From: ssLaptop, Name: "GitHub", Kind: secrets.Passphrase, NoPutBack: true}}
	publish(hsState(&app.SecretHistory{ID: "GitHub", Name: "GitHub", Kind: secrets.SSHKey, Read: true, Earlier: earlier}))
	settle()
	r := historyRows(win.secrets.history)[0]
	if at, ok := lastUI.Bounds(r.put); ok && at.Size().W > 1 && !r.put.Disabled {
		t.Error("Put Back is offered on an earlier passphrase of an SSH key, which always fails")
	}
}

// Each row says what changed (review/secret-history.md: "Password", "Name
// and notes", "Key and passphrase"), and the user only where it changed.
func TestEachRowSaysWhatChanged(t *testing.T) {
	st := app.SecretHistory{ID: "GitHub", Name: "GitHub", Kind: secrets.Password}
	valueOnly := app.SecretEarlier{ID: "a", Name: "GitHub", User: "robin", Kind: secrets.Password, Changed: []secrets.Field{secrets.FieldValue}}
	if d := earlierDetail(st, valueOnly); !strings.Contains(strings.ToLower(d), "password") {
		t.Errorf("a password changed alone, the row says %q", d)
	}
	if d := earlierDetail(st, app.SecretEarlier{ID: "c", Name: "GitHub", Kind: secrets.Password}); d != "" {
		t.Errorf("what changed isn't known, and the row says %q", d)
	}
	pass := app.SecretEarlier{ID: "d", Name: "GitHub", Kind: secrets.SSHKey, Changed: []secrets.Field{secrets.FieldPassphrase}}
	if d := earlierDetail(st, pass); d != "Passphrase changed" {
		t.Errorf("an SSH key locked anew, the row says %q", d)
	}
	sameUser := app.SecretEarlier{ID: "b", Name: "GitHub", User: "robin", Kind: secrets.Password, Changed: []secrets.Field{secrets.FieldValue}}
	if d := earlierDetail(st, sameUser); strings.Contains(d, "robin") && !strings.Contains(strings.ToLower(d), "user") {
		t.Errorf("the user unchanged, the row says %q, as though it changed", d)
	}
}

// The question of Sync with my laptops and desktops says which goes: its
// earlier values, not "it", which reads as the item under "Sync GitHub
// again?".
func TestTheSyncQuestionSaysWhichGoes(t *testing.T) {
	for _, s := range []string{letSyncThen(1, false), letSyncThen(1, true)} {
		if strings.HasPrefix(s, "It ") {
			t.Errorf("with one earlier value it says %q: \"it\" is the item, after its title", s)
		}
	}
}

// Forget History's question for one earlier value: "Its earlier value goes".
func TestForgetsQuestionForOneEarlierValue(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	h := hsOpen(t, win, publish, hsEarlier(1, false))
	settle()
	ssClick(h.forget)
	settle()
	body := win.dialog.Body.(*widget.Label).Text
	if strings.Contains(body, "1 earlier value go ") {
		t.Errorf("it asks %q", body)
	}
}

// History of another item, as this window's state may carry for a moment as
// it opens another: this window's page stays.
func TestAnotherWindowsHistoryLeavesThisOne(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	hsOpen(t, win, publish, hsEarlier(3, false))
	settle()
	publish(hsState(&app.SecretHistory{ID: "Office door", Name: "Office door", Kind: secrets.Password, Read: true}))
	settle()
	if win.secrets.page != "history" {
		t.Error("another window's History of another item takes this window's away")
	}
}

// 500 earlier values: scrolling stays smooth, as only the rows in view are
// built, and a frame costs what a few rows do.
func TestFiveHundredEarlierValuesScrollSmoothly(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	start := time.Now()
	h := hsOpen(t, win, publish, hsEarlier(500, false))
	settle()
	t.Logf("500 rows in and settled in %v", time.Since(start))
	at, _ := lastUI.Bounds(h.list)
	var worst time.Duration
	for range 30 {
		lastWindow.Input(gi.Scroll{Pos: geom.Pt(at.Center().X, 300), Delta: geom.Pt(0, -120), Time: time.Now()})
		t0 := time.Now()
		frames(1)
		worst = max(worst, time.Since(t0))
	}
	// The time a frame takes depends on the machine and what else runs on
	// it; what makes it as quick for 500 as for 5 doesn't: only the rows in
	// view are built and laid out.
	t.Logf("worst frame scrolling 500 rows: %v, %d rows built", worst, h.list.Built())
	if h.list.Built() > 40 {
		t.Errorf("scrolling 500 earlier values, %d rows are built", h.list.Built())
	}
}

// Forget History… by the keyboard, through its question: the rows shrink
// out, Forget History… leaves the bar, and the keyboard should be on Back,
// not on the button that went.
func TestForgetByTheKeyboardLeavesTheKeyboardOnBack(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	h := hsOpen(t, win, publish, hsEarlier(3, false))
	settle()
	lastUI.Focus(h.forget)
	frames(2)
	pressKey(gi.KeyEnter, 0)
	settle()
	d := win.dialog
	if d == nil {
		t.Fatal("no question")
	}
	ssClick(d.OK())
	settle()
	publish(hsState(rvPage(nil)))
	settle()
	settle()
	if f := lastUI.Focused(); f != gunim.Node(h.back) {
		t.Errorf("forgotten through the question, the keyboard is on %T (%v), not Back", f, f == gunim.Node(h.forget))
	}
}

// Escape on History goes back to the list, as on Recently deleted.
func TestEscapeLeavesHistory(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	hsOpen(t, win, publish, hsEarlier(3, false))
	settle()
	pressKey(gi.KeyEscape, 0)
	settle()
	if win.secrets.page != "" {
		t.Errorf("Escape leaves the page %q open", win.secrets.page)
	}
}
