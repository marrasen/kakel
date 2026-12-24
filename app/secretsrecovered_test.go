package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// A new computer that recovers the network with the sheet gets the secrets from
// the server that is left, a moment after the question: the list of what the
// lost desktop could read names them all the same, and asks once (#475).
func TestARecoveryListsWhatTheLostDesktopCouldRead(t *testing.T) {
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
	deskName := w.box.kakelCalled(w.desk.net.info.Device)
	w.die(t)
	a := w.fresh(t)
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitAll(t, "the copy", func() bool { r := a.st.Network.Recover; return r.Ready || r.On && len(r.From) > 0 && r.From[0].Done }, a, w.box)
	w.signs(t, a, w.box)
	w.isBack(t, a)

	var q Ask
	waitAll(t, "the question about the desktop", func() bool {
		for _, x := range a.st.Asks {
			if strings.HasSuffix(x.Title, " is removed from Home") {
				q = x
				return true
			}
		}
		return false
	}, a, w.box)
	if !strings.Contains(q.Title, deskName) && !strings.Contains(q.Title, "desk") {
		t.Errorf("the question is about %q, not the desktop %q", q.Title, deskName)
	}
	a.handle(AskAnswered{ID: q.ID, Yes: false})
	a.showVault()
	waitAllOr := func(what string, ok func() bool) {
		deadline := time.Now().Add(30 * time.Second)
		for !ok() {
			ran := false
			for _, x := range []*app{a, w.box} {
				select {
				case f := <-x.events:
					f()
					ran = true
				default:
				}
			}
			if !ran {
				if time.Now().After(deadline) {
					t.Errorf("waited 30 seconds for %s", what)
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
	}
	waitAllOr("the list with Bank", func() bool {
		if !a.sync.looking {
			a.secretsLook()
		}
		c := a.secretsChangeState()
		return c != nil && slices.ContainsFunc(c.Items, func(it ChangeItem) bool { return it.Name == "Bank" })
	})
	asked := 0
	for _, x := range a.st.Asks {
		if strings.HasSuffix(x.Title, " is removed from Home") {
			asked++
		}
	}
	if asked != 0 {
		t.Errorf("asked again: %d more", asked)
	}
}

// As the end-to-end test does it: the new computer recovers the network with
// the sheet, with Settings open and Secrets not, and Show on the question
// opens the list, which has the password the lost desktop wrote (#577).
func TestShowAfterARecoveryOpensTheList(t *testing.T) {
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
	// A list from before, written by the desktop, as after an earlier
	// removal: on the new computer it is a copy written by one removed since.
	fakeRemoval(w.desk, "robin-office")
	listID := network.SecretChangeID(w.desk.net.info.Network)
	waitAll(t, "the list written", func() bool {
		if !w.desk.sync.looking {
			w.desk.secretsLook()
		}
		_, ok, _ := w.desk.net.m.Store.Record(listID)
		return ok && w.desk.net.waiting == 0
	}, w.desk, w.box)
	w.die(t)
	a := w.fresh(t)
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitAll(t, "the copy", func() bool { r := a.st.Network.Recover; return r.Ready || r.On && len(r.From) > 0 && r.From[0].Done }, a, w.box)
	w.signs(t, a, w.box)
	w.isBack(t, a)
	var q Ask
	waitAll(t, "the question about the desktop", func() bool {
		for _, x := range a.st.Asks {
			if strings.HasSuffix(x.Title, " is removed from Home") {
				q = x
				return true
			}
		}
		return false
	}, a, w.box)
	a.handle(AskAnswered{ID: q.ID, Yes: true})
	waitAll(t, "the list with Bank shown", func() bool {
		c := a.st.Secrets.Sync.Change
		return a.st.Secrets.Sync.ShowChange && c != nil && slices.ContainsFunc(c.Items, func(it ChangeItem) bool { return it.Name == "Bank" })
	}, a, w.box)
}
