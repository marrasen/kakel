package view

import (
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
)

// On a computer with no secrets, Recover asks for their passphrase on the form,
// as Create and Join do: Next waits for it, typed twice the same, and sends it.
// Where there are secrets, the part is folded away and nothing waits for it.
func TestRecoverAsksForThePassphraseWhereThereAreNoSecrets(t *testing.T) {
	win, st, publish := networkStage(t, geom.Sz(1000, 900))
	tab := win.settings.network
	st.Network.Recover = app.NetRecover{Pass: true}
	publish(st)
	settle()
	tab.pick(ntRecover, lastUI)
	settle()
	const part = "Passphrase for your secrets"
	if !foldOver(tab.pages, part) {
		t.Fatalf("the form doesn't ask for the passphrase:\n%s", openTexts(tab.pages))
	}
	sheet := recoverSheet(t, tab)
	sheet.SetText(testCode, lastUI)
	sheet.OnChange(testCode, lastUI)
	next := findButton(t, tab.pages, "Next")
	if !next.Disabled || next.Why != "Type a passphrase first." {
		t.Errorf("with no passphrase Next is %v, %q", next.Disabled, next.Why)
	}
	typeJoin(t, tab, "Passphrase", "four small boats")
	typeJoin(t, tab, "Passphrase again", "four small goats")
	if !next.Disabled {
		t.Error("two passphrases that differ go")
	}
	typeJoin(t, tab, "Passphrase again", "four small boats")
	if next.Disabled {
		t.Fatalf("typed twice, Next waits: %q", next.Why)
	}
	drainIntents()
	next.OnClick(lastUI)
	var sent []app.NetworkRecover
	for _, in := range stepIntents() {
		if r, ok := in.(app.NetworkRecover); ok {
			sent = append(sent, r)
		}
	}
	if len(sent) != 1 || sent[0].Passphrase != "four small boats" || sent[0].Code != testCode {
		t.Errorf("Next sends %+v", sent)
	}

	// The secrets made, the part says so, and nothing waits for it.
	st.Network.Recover = app.NetRecover{Pass: true, Locked: true}
	publish(st)
	settle()
	if said := openTexts(tab.pages); !strings.Contains(said, "Your secrets are created") {
		t.Errorf("made, the part says:\n%s", said)
	}
	if next.Disabled {
		t.Errorf("made, Next waits: %q", next.Why)
	}
}

// With secrets there, the part folds away as the state says so, over frames,
// and Next doesn't wait for it.
func TestThePassphraseFoldsAwayWhereThereAreSecrets(t *testing.T) {
	win, st, publish := networkStage(t, geom.Sz(1000, 900))
	tab := win.settings.network
	st.Network.Recover = app.NetRecover{Pass: true}
	publish(st)
	settle()
	tab.pick(ntRecover, lastUI)
	settle()
	var fold *widget.Fold
	walkNodes(tab.pages, func(n gunim.Node) {
		if f, ok := n.(*widget.Fold); ok && fold == nil && strings.Contains(textsIn(f), "Passphrase for your secrets") {
			fold = f
		}
	})
	if fold == nil {
		t.Fatal("no fold holds the passphrase")
	}
	high := func() float64 {
		r, _ := lastUI.Bounds(fold)
		return float64(r.Size().H)
	}
	full := high()
	st.Network.Recover = app.NetRecover{}
	publish(st)
	var seen []float64
	for range 40 {
		lastWindow.Frame(time.Second / 60)
		seen = append(seen, high())
	}
	between := false
	for _, h := range seen {
		if h > 0.5 && h < full-0.5 {
			between = true
		}
	}
	if !between || seen[len(seen)-1] > 0.5 {
		t.Errorf("the part doesn't fold away over frames: %v of %v", seen, full)
	}
	sheet := recoverSheet(t, tab)
	sheet.SetText(testCode, lastUI)
	sheet.OnChange(testCode, lastUI)
	if next := findButton(t, tab.pages, "Next"); next.Disabled {
		t.Errorf("with secrets Next waits: %q", next.Why)
	}
}

// recoverSheet is the Recover form's field for the sheet.
func recoverSheet(t *testing.T, tab *networkTab) *widget.TextArea {
	t.Helper()
	var found *widget.TextArea
	walkNodes(tab.pages, func(n gunim.Node) {
		if a, ok := n.(*widget.TextArea); ok && found == nil {
			found = a
		}
	})
	if found == nil {
		t.Fatal("the form has no field for the sheet")
	}
	return found
}
