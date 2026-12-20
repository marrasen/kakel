package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
)

// putBackAsWritten does steps 2 and 3 of USAGE.md's "To put it back", word for
// word, and fails where they don't say what to do.
func putBackAsWritten(t *testing.T, root, aside string) {
	t.Helper()
	// "Delete the folder network beside network-aside-… if it is empty": os.Remove
	// fails when it isn't.
	must(t, os.Remove(filepath.Join(root, "network")))
	if fileThere(filepath.Join(root, "hub")) {
		t.Error("a hub is in the way still")
		must(t, os.Rename(filepath.Join(root, "hub"), filepath.Join(root, "hub-away")))
	}
	in, err := os.ReadDir(aside)
	must(t, err)
	for _, e := range in {
		must(t, os.Rename(filepath.Join(aside, e.Name()), filepath.Join(root, e.Name())))
	}
}

// Another network is created after the set-aside, with its hub here, and left. Then
// the old one is put back as USAGE.md says, word for word.
func TestPutBackAsWrittenAfterAnotherNetwork(t *testing.T) {
	a, _, pin := atHome(t)
	port := a.hub.port
	unlock := locksKeys(t, a)
	b := stepsAgain(t, a)
	setsAside(t, b)
	in := asidesOf(b.networkAt)
	if len(in) != 1 {
		t.Fatal(in)
	}

	b.handle(NetworkStepsOpen{})
	next(b, same)
	next(b, same)
	next(b, func(d *NetDraft) { d.WAN = "8.8.4.4" })
	next(b, func(d *NetDraft) { d.Host = "home.example.com" })
	if s := b.st.Network.Steps; s.At == StepPassphrase {
		next(b, same)
	}
	wantStep(t, b, StepShare)
	b.handle(NetworkStepsCreate{Draft: b.st.Network.Steps.Draft, Passphrase: "four small boats"})
	waitFor(t, b, "the sheet", func() bool {
		if len(b.st.Asks) > 0 {
			// The secrets are there already, and locked.
			b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true, Answers: []string{"four small boats"}})
		}
		return b.st.Network.Sheet != nil
	})
	if b.hub.port != port {
		t.Errorf("the new hub has port %d, and the router leads %d here", b.hub.port, port)
	}
	onPaperNow(t, b)
	b.handle(NetworkStepsClose{})
	leaveNow(t, b)
	waitFor(t, b, "to be out", func() bool { return b.net.m == nil && b.net.busy == "" && !b.net.leaving })
	_ = b.stopServing()
	b.hubClose()
	putBackAsWritten(t, b.networkAt, in[0])
	unlock()
	c := stepsAgain(t, b)
	if !c.st.Network.In {
		t.Fatalf("put back, it isn't open: %q", c.st.Network.Unread)
	}
	waitFor(t, c, "the hub", func() bool { return c.hub.srv != nil })
	if string(c.hub.srv.Pin()) != string(pin) {
		t.Error("another hub")
	}
}

// Nobody has the recovery sheet on paper yet as the keyring is locked. Opened again
// without a set-aside, kakel shows the sheet once more. Set aside and put back as
// USAGE.md says, it must too: the question says that the only sheet is in there.
func TestTheSheetNobodyHasIsShownAfterPutBack(t *testing.T) {
	for _, aside := range []bool{false, true} {
		t.Run(map[bool]string{false: "only locked", true: "set aside and put back"}[aside], func(t *testing.T) {
			a := stepsApp(t)
			toShare(t, a)
			madeBySteps(t, a)
			unlock := locksKeys(t, a)
			b := stepsAgain(t, a)
			if b.st.Network.Unread == "" {
				t.Fatal("it is read")
			}
			if aside {
				setsAside(t, b)
				putBackAsWritten(t, b.networkAt, asidesOf(b.networkAt)[0])
			}
			unlock()
			c := stepsAgain(t, b)
			waitFor(t, c, "the network", func() bool { return c.st.Network.In && c.net.busy == "" })
			if !netmember.LookAside(c.networkAt).Sheet {
				t.Fatal("the only sheet is gone from the folder")
			}
			end := time.Now().Add(3 * time.Second)
			waitFor(t, c, "the sheet, or some time", func() bool { return c.st.Network.Sheet != nil || time.Now().After(end) })
			for _, n := range c.st.Notices {
				if strings.Contains(n.Body, "the old recovery code no longer works") {
					t.Errorf("it is the first sheet, and nothing replaced it, but kakel says %q", n.Body)
				}
			}
			if n := c.st.Network; n.Sheet == nil {
				t.Errorf("the only recovery sheet is in the folder, and kakel neither shows it nor says so: notices %+v", c.st.Notices)
			}
		})
	}
}

// A recovery that was signed waits, as the keyring is locked. Its user clicks
// Recover a network once more. kakel asks nobody by itself then, so the question
// may not say so: who waits as it says waits for ever, and who gives up loses the
// only new sheet, which Try again would have saved.
func TestGiveUpSaysTheKeyringIsLocked(t *testing.T) {
	w, a, _ := waitingRecovery(t)
	b := wakes(t, a)
	if !b.st.Network.KeptKeyring {
		t.Fatal("it isn't the keyring")
	}
	b.handle(NetworkRecover{Code: w.sheet})
	waitFor(t, b, "the question", func() bool { return len(b.st.Asks) > 0 })
	q := b.st.Asks[0]
	if strings.Contains(q.Text, "by itself") || !strings.Contains(q.Text, "keyring") {
		t.Errorf("with the keyring locked the question is %q:\n%s", q.Title, q.Text)
	}
	b.handle(AskAnswered{ID: q.ID, Yes: true})
	waitFor(t, b, "the end", func() bool { return !netmember.Rescuing(b.networkAt) })
	if len(asidesOf(b.networkAt)) == 0 {
		t.Log("and the signed recovery is deleted for good")
	}
}

// The network has this one computer alone. Then no other computer keeps it, and
// its sheet alone can't bring it back, as Leave says too. The question may not say
// that they do.
func TestSetAsideOfTheOnlyComputerPromisesNothing(t *testing.T) {
	a, sheet, _ := atHome(t)
	_ = locksKeys(t, a)
	b := stepsAgain(t, a)
	q := asksAside(t, b)
	for _, no := range []string{"your other computers keep the network", "With your recovery sheet you can recover it here"} {
		if strings.Contains(q.Text, no) {
			t.Errorf("the network has no other computer, and the question says %q", no)
		}
	}
	b.handle(AskAnswered{ID: q.ID, Yes: true})
	waitFor(t, b, "the end", func() bool { return b.net.busy == "" })
	b.handle(NetworkRecover{Code: sheet})
	waitFor(t, b, "the recovery to begin", func() bool { return b.net.busy == "" && b.st.Network.Recover.On })
	end := time.Now().Add(5 * time.Second)
	waitFor(t, b, "some time", func() bool { return time.Now().After(end) })
	t.Logf("with its sheet, 5 seconds on: ready %v, from %v", b.st.Network.Recover.Ready, b.st.Network.Recover.From)
}

// The hub that was given the recovery doesn't answer, and the keyring is open. To
// unlock it is no help, so the question may not say that it is.
func TestAsideQuestionForASilentHub(t *testing.T) {
	_, a, _ := waitingRecovery(t)
	b := wakes(t, a)
	// As recoverGoOn leaves it for netmember.ErrRescueWaits.
	b.net.kept, b.net.keptKeyring = "The recovery was signed, and it isn't known whether it was taken: the hub doesn't answer.", false
	if q := asksAside(t, b); strings.Contains(q.Text, "Try this first: unlock the system keyring") {
		t.Errorf("the hub is silent, and the question says:\n%s", q.Text)
	}
}

// The member.json of a recovery that was signed is damaged. What can't be read
// counts as signed (netmember.HowRescue), so it waits still, and is said: Create
// may not go on as if there were none.
func TestASignedRecoveryWithADamagedFileIsNotForgotten(t *testing.T) {
	_, a, _ := waitingRecovery(t)
	in, _ := filepath.Glob(filepath.Join(netmember.Base(a.networkAt), ".*.new"))
	if len(in) != 1 {
		t.Fatal(in)
	}
	must(t, os.WriteFile(filepath.Join(in[0], "member.json"), []byte("{"), 0o600))
	b := wokenUp(t, a)
	waitFor(t, b, "the start", func() bool { return b.net.busy == "" })
	if err := b.netNone(); err == nil || b.st.Network.Kept == "" {
		t.Errorf("another network may be made (%v), and the page says %q of the recovery; notices %+v", err, b.st.Network.Kept, b.st.Notices)
	}
}
