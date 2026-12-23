package app

import (
	"strings"
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/secrets"
)

// Every laptop and desktop lost, a new computer with no secrets recovers with
// the sheet and the passphrase typed on the Recover form. Nothing else asks for
// one, and it ends with the password synced before, opened by the sheet.
func TestANewComputerRecoversWithTheSheetAndEndsWithTheSyncedPassword(t *testing.T) {
	w := loseAll(t)
	w.desk.showVault()
	waitAll(t, "the desktop's secrets open", func() bool { return w.desk.st.Secrets.Open }, w.desk, w.box)
	putNow(t, w.desk, PutSecret{Name: "Bank", User: "robin", Kind: secrets.Password, Value: "correct horse"})
	turnOn(t, w.desk, w.box)
	waitAll(t, "the password synced to the hub", func() bool {
		if !w.desk.sync.looking {
			w.desk.secretsLook()
		}
		return w.desk.net.waiting == 0 && w.desk.sync.stand.Here && w.desk.st.Secrets.Sync.Count == 1
	}, w.desk, w.box)
	waitAll(t, "the server to hold a copy", func() bool {
		w.box.net.mu.Lock()
		defer w.box.net.mu.Unlock()
		held, _ := w.box.net.m.Store.RecordsOf(network.KindSecret)
		beside, _ := w.box.net.m.Store.Beside()
		return len(held)+len(beside) > 0
	}, w.desk, w.box)
	w.die(t)
	a := w.fresh(t)
	a.showNetwork()
	if !a.st.Network.Recover.Pass {
		t.Fatalf("the form asks for no passphrase on a computer with no secrets: %+v", a.st.Network.Recover)
	}
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitAll(t, "the server's copy", func() bool { r := a.st.Network.Recover; return r.Kakels == 1 && r.From[0].Done }, a, w.box)
	if a.secrets == nil || !a.secrets.Exists() || a.secrets.Locked() {
		t.Fatal("the secrets weren't made with the passphrase typed")
	}
	if r := a.st.Network.Recover; !r.Locked {
		t.Errorf("the form doesn't say that it made the secrets: %+v", r)
	}
	w.signs(t, a, w.box)
	w.isBack(t, a)
	a.showVault()
	waitAll(t, "the synced password on the new computer", func() bool {
		if !a.sync.looking {
			a.secretsLook()
		}
		return hasItem(a, "Bank")
	}, a, w.box)
	v, err := a.secrets.Secret(itemOf(t, a, "Bank").ID)
	if err != nil || v != "correct horse" {
		t.Errorf("the new computer has %q, %v", v, err)
	}
}

// With no secrets and no passphrase, Recover asks nothing of its own: it says
// what is missing on the form, and looks for nothing.
func TestRecoverWithNoSecretsAndNoPassphraseSaysSoOnTheForm(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	a := w.fresh(t)
	a.handle(NetworkRecover{Code: w.sheet})
	if p := a.st.Network.Problem; !strings.Contains(p, "passphrase") {
		t.Errorf("the form says %q", p)
	}
	if len(a.st.Asks) > 0 || a.st.Network.Busy != "" || a.hub.srv != nil {
		t.Errorf("it went on: asks %+v, busy %q", a.st.Asks, a.st.Network.Busy)
	}
}

// Where the secrets are there and locked as Recover signs, it waits for them
// to be unlocked. The unlock cancelled, nothing is signed and the form says
// so; Next again asks again, and with the passphrase it recovers.
func TestRecoverWithTheUnlockCancelledSignsNothingAndNextTriesAgain(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	a := w.fresh(t)
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitAll(t, "the server's copy", func() bool { r := a.st.Network.Recover; return r.Kakels == 1 && r.From[0].Done }, a, w.box)
	// With no key in hand, the secrets don't open by themselves.
	a.ring = remote.NewRing()
	a.secrets.Lock()
	// The list, answered as it is, then the question that unlocks.
	unlockAsk := func() Ask {
		t.Helper()
		a.handle(NetworkRecoverGo{})
		waitAll(t, "the list", func() bool { return len(a.st.Asks) > 0 }, a, w.box)
		a.handle(asIs(a.st.Asks[0], "", []string{w.l.m.Info.Device, w.desk.net.info.Device}, nil))
		var q Ask
		t.Cleanup(func() {
			if t.Failed() {
				t.Logf("asks %+v; locked %v; busy %q; problem %q", a.st.Asks, a.secrets.Locked(), a.st.Network.Busy, a.st.Network.Problem)
			}
		})
		waitAll(t, "the question that unlocks the secrets", func() bool {
			for _, x := range a.st.Asks {
				if len(x.Prompts) > 0 {
					q = x
					return true
				}
			}
			return false
		}, a, w.box)
		if busy := a.st.Network.Busy; busy != "Waiting for you to unlock your secrets…" {
			t.Errorf("as it waits, the page says %q", busy)
		}
		return q
	}
	q := unlockAsk()
	a.handle(AskAnswered{ID: q.ID})
	waitAll(t, "the form says so", func() bool { return strings.Contains(a.st.Network.Problem, "stayed locked") }, a, w.box)
	if a.st.Network.Sheet != nil || a.st.Network.Busy != "" || !a.secrets.Locked() {
		t.Fatalf("cancelled, it signed or still waits: busy %q, sheet %v", a.st.Network.Busy, a.st.Network.Sheet != nil)
	}
	q = unlockAsk()
	a.handle(AskAnswered{ID: q.ID, Yes: true, Answers: []string{recoverPass}})
	waitAll(t, "the network back", func() bool { return a.st.Network.Sheet != nil || strings.Contains(a.st.Network.Problem, "wasn't") }, a, w.box)
	w.isBack(t, a)
}
