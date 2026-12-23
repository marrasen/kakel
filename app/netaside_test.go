package app

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// atHome is a kakel with a network of its own, made step by step, whose hub runs
// here, and its recovery sheet, which is on paper.
func atHome(t *testing.T) (a *app, sheet string, pin []byte) {
	t.Helper()
	a = stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	sheet, pin = a.st.Network.Sheet.Text, a.hub.srv.Pin()
	onPaperNow(t, a)
	a.handle(NetworkStepsClose{})
	return a, sheet, pin
}

// asidesOf are the folders that networks were set aside in under root.
func asidesOf(root string) []string {
	in, _ := filepath.Glob(filepath.Join(root, "network-aside-*"))
	return in
}

// asksAside has Set aside… be clicked, and returns its question.
func asksAside(t *testing.T, a *app) Ask {
	t.Helper()
	a.handle(NetworkSetAside{})
	waitFor(t, a, "the question", func() bool { return len(a.st.Asks) > 0 })
	return a.st.Asks[0]
}

// setsAside answers Set aside… with yes, and waits for its end.
func setsAside(t *testing.T, a *app) {
	t.Helper()
	q := asksAside(t, a)
	a.handle(AskAnswered{ID: q.ID, Yes: true})
	waitFor(t, a, "the end", func() bool { return a.net.busy == "" })
}

// saidOf is the newest notice with the title, "" when there is none.
func saidOf(a *app, title string) string {
	for _, n := range slices.Backward(a.st.Notices) {
		if n.Title == title {
			return n.Body
		}
	}
	return ""
}

// The keys of a network are gone for good, as with a keyring made anew, or its
// member.json is damaged. Try again can't ever open it. Set aside… asks, moves the
// network and its hub, and then there is no network here: the sheet recovers it.
// With the folders put back, and the keys there again, it opens as it was.
func TestANetworkThatCanNeverBeReadIsSetAside(t *testing.T) {
	for _, what := range []string{"keys lost", "member.json damaged"} {
		t.Run(what, func(t *testing.T) {
			a, sheet, pin := atHome(t)
			root, dir := a.networkAt, a.net.m.Dir
			var mend func()
			if what == "keys lost" {
				mend = locksKeys(t, a)
			} else {
				at := filepath.Join(dir, "member.json")
				// Ended first, as it may write the file: on Windows one being
				// replaced can't be read meanwhile either.
				netEnds(a)
				good, err := readAgain(at)
				must(t, err)
				must(t, writeAgain(at, []byte("{")))
				mend = func() { must(t, writeAgain(at, good)) }
			}
			b := stepsAgain(t, a)
			was := b.st.Network.Problems
			b.handle(NetworkOpenAgain{})
			waitFor(t, b, "that it can't be opened still", func() bool { return b.net.busy == "" && b.st.Network.Problems > was })
			before := filesIn(t, root)

			q := asksAside(t, b)
			first := "unlock the system keyring"
			if what != "keys lost" {
				first = "Choose Try again first"
			}
			for _, want := range []string{first, "Try again", "Lost here:", "this computer's place", "was the network's hub",
				"Not lost:", "any other computers in the network keep it", "recovery sheet", "only computer", "Nothing is deleted"} {
				if !strings.Contains(q.Text, want) {
					t.Errorf("the question doesn't say %q:\n%s", want, q.Text)
				}
			}
			if q.Yes != "Set aside" || len(q.Facts) == 0 || filepath.Dir(q.Facts[0].Name) != root {
				t.Errorf("the question is %+v", q)
			}
			b.handle(AskAnswered{ID: q.ID})
			waitFor(t, b, "Cancel", func() bool { return b.net.busy == "" })
			if got := filesIn(t, root); !slices.Equal(got, before) || b.st.Network.Unread == "" {
				t.Fatalf("Cancel changed something:\n%v\n%v", before, got)
			}

			setsAside(t, b)
			in := asidesOf(root)
			if len(in) != 1 || b.st.Network.Unread != "" || b.st.Network.Problem != "" {
				t.Fatalf("set aside in %v, and the page says %q, %q", in, b.st.Network.Unread, b.st.Network.Problem)
			}
			for _, old := range []string{dir, filepath.Join(root, "hub")} {
				name, _ := filepath.Rel(root, old)
				if fileThere(old) || !fileThere(filepath.Join(in[0], name)) {
					t.Errorf("%s isn't moved", name)
				}
			}
			if said := saidOf(b, asideDone); !strings.Contains(said, in[0]) || !strings.Contains(said, "USAGE.md") {
				t.Errorf("it says %q", said)
			}
			// Each way to a network is open.
			b.handle(NetworkStepsOpen{})
			if b.st.Network.Steps == nil {
				t.Error("Create a network doesn't open")
			}
			b.handle(NetworkStepsClose{})
			b.handle(NetworkRecover{Passphrase: recoverPass, Code: sheet})
			waitFor(t, b, "the recovery to begin", func() bool { return b.net.busy == "" && (b.st.Network.Recover.On || b.st.Network.Problem != "") })
			if b.st.Network.Problem != "" {
				t.Fatalf("with its sheet it can't be recovered: %s", b.st.Network.Problem)
			}
			b.handle(NetworkRecoverStop{})
			waitFor(t, b, "the recovery to stop", func() bool { return b.net.busy == "" && !b.st.Network.Recover.On && b.hub.srv == nil })

			// The keys come back, and the folders, as USAGE.md says.
			b.hubClose()
			for _, name := range []string{"network", "hub"} {
				must(t, os.RemoveAll(filepath.Join(root, name)))
				must(t, renameOver(filepath.Join(in[0], name), filepath.Join(root, name)))
			}
			mend()
			c := stepsAgain(t, b)
			if !c.st.Network.In {
				t.Fatalf("put back, it isn't open: %q", c.st.Network.Unread)
			}
			hubLives(t, c, pin)
		})
	}
}

// Another kakel runs the hub, so its folder can't go: the network's stays too, and
// both the page and a notice say why.
func TestASetAsideThatFailsChangesNothing(t *testing.T) {
	a, _, _ := atHome(t)
	_ = locksKeys(t, a)
	b := stepsAgain(t, a)
	before := filesIn(t, b.networkAt)
	lock, err := lockHub(filepath.Join(b.networkAt, "hub"))
	must(t, err)
	setsAside(t, b)
	n := b.st.Network
	if n.Unread == "" || n.Form != "open" || !strings.Contains(n.Problem, "another kakel") && !strings.Contains(n.Problem, "Another kakel") {
		t.Errorf("the page says %q, %q of %q", n.Unread, n.Problem, n.Form)
	}
	if saidOf(b, asideFailed) == "" {
		t.Errorf("no notice says so: %+v", b.st.Notices)
	}
	unlockHub(lock)
	// The lock's own file says who had it.
	noLock := func(in []string) []string {
		return slices.DeleteFunc(in, func(s string) bool { return strings.Contains(s, hubLockFile) })
	}
	if got := filesIn(t, b.networkAt); !slices.Equal(noLock(got), noLock(before)) {
		t.Errorf("something changed:\n%v\n%v", before, got)
	}
	// And again, now that nothing is in the way.
	setsAside(t, b)
	if b.st.Network.Unread != "" || b.st.Network.Problem != "" || len(asidesOf(b.networkAt)) != 1 {
		t.Errorf("the page says %q, %q", b.st.Network.Unread, b.st.Network.Problem)
	}
}

// The keyring is unlocked while the question is open: the network isn't set aside,
// but opened.
func TestANetworkThatOpensAfterAllIsNotSetAside(t *testing.T) {
	a, _, pin := atHome(t)
	unlock := locksKeys(t, a)
	b := stepsAgain(t, a)
	q := asksAside(t, b)
	unlock()
	b.handle(AskAnswered{ID: q.ID, Yes: true})
	waitFor(t, b, "the network", func() bool { return b.st.Network.In })
	if in := asidesOf(b.networkAt); len(in) != 0 {
		t.Errorf("it is set aside in %v", in)
	}
	hubLives(t, b, pin)
}

// kakel stopped with the network's folder moved and the hub's not: the next start
// moves the hub's too, says where they are, and any network can be made.
func TestASetAsideIsFinishedAtTheNextStart(t *testing.T) {
	a, _, _ := atHome(t)
	_ = locksKeys(t, a)
	netEnds(a)
	root, id := a.networkAt, a.net.m.Info.Network
	to := filepath.Join(root, "network-aside-20260102-030405")
	must(t, os.MkdirAll(filepath.Join(to, "network"), 0o700))
	must(t, renameOver(a.net.m.Dir, filepath.Join(to, "network", id)))
	must(t, os.WriteFile(filepath.Join(root, "network-aside.json"), []byte(`{"to":"network-aside-20260102-030405","moves":[`+
		`{"from":"network/`+id+`","to":"network-aside-20260102-030405/network/`+id+`"},`+
		`{"from":"hub","to":"network-aside-20260102-030405/hub"}]}`), 0o600))
	b := stepsAgain(t, a)
	if b.st.Network.Unread != "" || fileThere(filepath.Join(root, "hub")) || !fileThere(filepath.Join(to, "hub")) {
		t.Errorf("the hub's folder stays, and the page says %q", b.st.Network.Unread)
	}
	if said := saidOf(b, asideDone); !strings.Contains(said, to) {
		t.Errorf("it says %q", said)
	}
}

// waitingRecovery is a computer that signed a recovery, with itself the hub, and
// whose network couldn't be put in its place. Its keys are locked then, until
// unlock. w's server has the network still.
func waitingRecovery(t *testing.T) (w *lostAll, a *app, unlock func()) {
	t.Helper()
	w = loseAll(t)
	w.die(t)
	a = w.fresh(t)
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitAll(t, "the server's copy", func() bool { r := a.st.Network.Recover; return len(r.From) == 1 && r.From[0].Done }, a, w.box)
	re := &a.net.recover
	old, _ := re.r.Old(re.sheet.SheetFacts)
	look, err := re.r.Look(a.ctx, old.Address)
	must(t, err)
	admin, err := netmember.NewAdminKey()
	must(t, err)
	a.recoverHubOn(true)
	me := re.r.Member()
	// Something that isn't only left over is where its folder goes.
	inWay := filepath.Join(netmember.Base(a.networkAt), me.Info.Network)
	must(t, os.MkdirAll(filepath.Join(inWay, "member.json"), 0o700))
	_, _, err = re.r.Sign(a.ctx, netmember.RescueSign{Look: look, Admin: admin, Old: old.Address, Door: re.sheet.Door,
		Hub: network.Relay{Address: network.HubAddress(), Pin: a.hub.srv.Pin(),
			Hub: &network.Hub{Device: me.Info.Device, Port: a.hub.port, Hosts: old.Hub.Hosts}}})
	if err == nil {
		t.Fatal("the folder is in its place")
	}
	must(t, os.RemoveAll(inWay))
	re.stop()
	a.hubClose()
	if s := netmember.HowRescue(a.networkAt); s <= netmember.RescueUnsigned {
		t.Fatalf("it isn't signed: %v", s)
	}
	keys := filepath.Join(me.Dir, "device_key")
	good, err := os.ReadFile(keys)
	must(t, err)
	must(t, os.WriteFile(keys, []byte(`{"seal":"keyring","nonce":"AAAA","data":"AAAA"}`), 0o600))
	return w, a, func() { must(t, os.WriteFile(keys, good, 0o600)) }
}

// wakes is a, ended, started again with a recovery that can't go on.
func wakes(t *testing.T, a *app) *app {
	t.Helper()
	b := wokenUp(t, a)
	waitFor(t, b, "the page to say what waits", func() bool { return b.net.busy == "" && b.st.Network.Kept != "" })
	return b
}

// A recovery was signed here, and the keyring is locked as kakel starts again. The
// page says that it waits, and neither Create nor Join begins another network, nor
// takes the recovered one's hub. Once the keyring is open, Try again ends it.
func TestNoNetworkIsMadeWhileASignedRecoveryWaits(t *testing.T) {
	w, a, unlock := waitingRecovery(t)
	hub := filepath.Join(a.networkAt, "hub")
	b := wakes(t, a)
	if n := b.st.Network; !n.KeptKeyring || n.Unread != "" {
		t.Errorf("the page says %+v", n)
	}
	if said := saidOf(b, "Couldn't go on with the recovery"); !strings.Contains(said, "Try again") || !strings.Contains(said, "Set aside…") {
		t.Errorf("the notice says %q", said)
	}
	before := filesIn(t, a.networkAt)
	for form, in := range map[string]func(){
		"create": func() { b.handle(NetworkCreate{Name: "Other", Here: true, Passphrase: "four small boats"}) },
		"join":   func() { b.handle(NetworkJoin{Invite: "kakel://network?invite=x"}) },
	} {
		in()
		waitFor(t, b, form+" to end", func() bool { return b.net.busy == "" })
		if n := b.st.Network; n.Form != form || !strings.Contains(n.Problem, "recovery") || len(b.st.Asks) > 0 {
			t.Errorf("%s: the page says %q of %q, and asks %v", form, n.Problem, n.Form, b.st.Asks)
		}
	}
	b.handle(NetworkStepsOpen{})
	fills := b.st.Network.Join.Fills
	b.handle(NetworkJoinOpen{Invite: "kakel://network?invite=x"})
	if b.st.Network.Steps != nil || b.st.Network.Join.Fills != fills {
		t.Error("the steps or Join open")
	}
	if _, _, _, _, _, err := b.hubForCreate(""); err == nil {
		t.Error("the hub is taken for a new network")
	}
	if got := filesIn(t, a.networkAt); !slices.Equal(got, before) {
		t.Errorf("the files changed:\n%v\n%v", before, got)
	}
	// Still locked, Try again says so each time.
	said := len(b.st.Notices)
	b.handle(NetworkOpenAgain{})
	waitFor(t, b, "an answer", func() bool { return b.net.busy == "" && len(b.st.Notices) > said })

	unlock()
	b.handle(NetworkOpenAgain{})
	waitAll(t, "the network", func() bool { return b.net.m != nil && b.net.busy == "" }, b, w.box)
	if n := b.st.Network; n.Name != "Home" || n.Kept != "" || netmember.Rescuing(b.networkAt) {
		t.Errorf("it is in %q, and the page says %q", n.Name, n.Kept)
	}
	if left, _ := filepath.Glob(hub + "-left-*"); len(left) != 0 {
		t.Errorf("a hub's folder is set aside: %v", left)
	}
}

// A signed recovery whose keys are gone can be set aside, with its hub, and
// nothing of it is lost: put back, with its keys, it ends as it would have.
func TestASignedRecoveryThatWaitsCanBeSetAside(t *testing.T) {
	w, a, unlock := waitingRecovery(t)
	root := a.networkAt
	b := wakes(t, a)
	before := filesIn(t, root)
	q := asksAside(t, b)
	if !strings.Contains(q.Title, "recovery") || !strings.Contains(q.Text, "new recovery sheet") {
		t.Errorf("the question is %q: %q", q.Title, q.Text)
	}
	b.handle(AskAnswered{ID: q.ID})
	waitFor(t, b, "Cancel", func() bool { return b.net.busy == "" })
	if b.st.Network.Kept == "" {
		t.Error("after Cancel the page doesn't say what waits")
	}
	if got := filesIn(t, root); !slices.Equal(got, before) {
		t.Fatal("Cancel changed something")
	}
	setsAside(t, b)
	in := asidesOf(root)
	if len(in) != 1 || b.st.Network.Kept != "" || netmember.Rescuing(root) || fileThere(filepath.Join(root, "hub")) {
		t.Fatalf("set aside in %v, and the page says %q", in, b.st.Network.Kept)
	}
	b.handle(NetworkStepsOpen{})
	if b.st.Network.Steps == nil {
		t.Error("Create a network doesn't open")
	}
	b.handle(NetworkStepsClose{})
	netEnds(b)

	for _, name := range []string{"network", "hub"} {
		must(t, os.RemoveAll(filepath.Join(root, name)))
		must(t, renameOver(filepath.Join(in[0], name), filepath.Join(root, name)))
	}
	unlock()
	c := wokenUp(t, b)
	waitAll(t, "the network", func() bool { return c.net.m != nil && c.net.busy == "" }, c, w.box)
	if n := c.st.Network; n.Name != "Home" || n.Sheet == nil {
		t.Errorf("put back, it is in %q, with the sheet %v", n.Name, n.Sheet)
	}
}

// putBackAsWritten does steps 2 and 3 of USAGE.md's "To put it back", word for
// word, and fails where they don't say what to do.
func putBackAsWritten(t *testing.T, root, aside string) {
	t.Helper()
	// "Delete the folder network beside network-aside-… if it is empty": os.Remove
	// fails when it isn't.
	must(t, os.Remove(filepath.Join(root, "network")))
	if fileThere(filepath.Join(root, "hub")) {
		t.Error("a hub is in the way still")
		must(t, renameOver(filepath.Join(root, "hub"), filepath.Join(root, "hub-away")))
	}
	in, err := os.ReadDir(aside)
	must(t, err)
	for _, e := range in {
		must(t, renameOver(filepath.Join(aside, e.Name()), filepath.Join(root, e.Name())))
	}
}

// Another network is created after the set-aside, with its hub here, and left. Then
// the old one is put back as USAGE.md says, word for word. Its vault key and the keys
// of the synced secrets are there as before.
func TestANetworkIsPutBackAfterAnother(t *testing.T) {
	a, _, pin := atHome(t)
	port := a.hub.port
	u := testUnlocked(t, a, true)
	must(t, a.net.m.TurnOnSecrets(t.Context(), u, a.net.m.SecretsNow()))
	ring, err := a.net.m.SecretsKeys(u)
	must(t, err)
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
	netEnds(b)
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
	// Its vault key stayed in the secrets store, and it still opens the synced
	// secrets.
	v, err := b.vaultOpen()
	must(t, err)
	now, err := c.netUnlocked(v, false)
	must(t, err)
	if now.Vault == nil || !now.Vault.Equal(u.Vault) {
		t.Fatal("put back, this computer's vault key is gone")
	}
	if got, err := c.net.m.SecretsKeys(now); err != nil || !slices.Equal(got, ring) {
		t.Errorf("put back, it opens %d of the %d secrets keys: %v", len(got), len(ring), err)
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
	b.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitFor(t, b, "the question", func() bool { return len(b.st.Asks) > 0 })
	q := b.st.Asks[0]
	if strings.Contains(q.Text, "by itself") || !strings.Contains(q.Text, "keyring") {
		t.Errorf("with the keyring locked the question is %q:\n%s", q.Title, q.Text)
	}
}

// The network has this one computer alone. Then no other computer keeps it, and
// its sheet alone can't bring it back, as Leave says too. The question may not say
// that they do.
func TestTheOnlyComputerSetAsideIsPromisedNothing(t *testing.T) {
	a, _, _ := atHome(t)
	_ = locksKeys(t, a)
	b := stepsAgain(t, a)
	q := asksAside(t, b)
	for _, no := range []string{"your other computers keep the network", "With your recovery sheet you can recover it here"} {
		if strings.Contains(q.Text, no) {
			t.Errorf("the network has no other computer, and the question says %q", no)
		}
	}
}

// The hub that was given the recovery doesn't answer, and the keyring is open. To
// unlock it is no help, so the question may not say that it is.
func TestSetAsideWithASilentHubSaysNothingOfTheKeyring(t *testing.T) {
	_, a, _ := waitingRecovery(t)
	b := wakes(t, a)
	// As recoverGoOn leaves it for netmember.ErrRescueWaits.
	b.net.kept, b.net.keptKeyring = "The recovery was signed, and it isn't known whether it was taken: the hub doesn't answer.", false
	if q := asksAside(t, b); strings.Contains(q.Text, "Try this first: unlock the system keyring") {
		t.Errorf("the hub is silent, and the question says:\n%s", q.Text)
	}
}

// writeAgain writes the file, and on Windows tries again for up to ten seconds
// while another program has it open: Windows Defender may scan a file kakel
// just wrote for seconds on a busy computer.
func writeAgain(at string, b []byte) error {
	start := time.Now()
	err := os.WriteFile(at, b, 0o600)
	for err != nil && runtime.GOOS == "windows" && time.Since(start) < 10*time.Second {
		time.Sleep(50 * time.Millisecond)
		if err = os.WriteFile(at, b, 0o600); err == nil {
			log.Printf("test: %s could be written only after %v", at, time.Since(start).Round(time.Millisecond))
		}
	}
	return err
}

// readAgain reads the file, and on Windows tries again for up to ten seconds
// while another program has it open.
func readAgain(at string) ([]byte, error) {
	start := time.Now()
	b, err := os.ReadFile(at)
	for err != nil && runtime.GOOS == "windows" && time.Since(start) < 10*time.Second {
		time.Sleep(50 * time.Millisecond)
		b, err = os.ReadFile(at)
	}
	return b, err
}
