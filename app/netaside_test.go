package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
				good, err := os.ReadFile(at)
				must(t, err)
				// Ended first, as it may write the file.
				_ = a.stopServing()
				a.hubClose()
				a.net.stop()
				a.net.mu.Lock()
				a.net.mu.Unlock() //nolint:staticcheck // only waited for
				must(t, os.WriteFile(at, []byte("{"), 0o600))
				mend = func() { must(t, os.WriteFile(at, good, 0o600)) }
			}
			b := stepsAgain(t, a)
			was := b.st.Network.Problems
			b.handle(NetworkOpenAgain{})
			waitFor(t, b, "that it can't be opened still", func() bool { return b.net.busy == "" && b.st.Network.Problems > was })
			before := filesIn(t, root)

			q := asksAside(t, b)
			for _, want := range []string{"unlock the system keyring", "Try again", "Lost here:", "this computer's place", "was the network's hub",
				"Not lost:", "your other computers keep the network", "recovery sheet", "another computer", "Nothing is deleted"} {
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
			b.handle(NetworkRecover{Code: sheet})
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
				must(t, os.Rename(filepath.Join(in[0], name), filepath.Join(root, name)))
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
	_ = a.stopServing()
	a.hubClose()
	a.net.stop()
	root, id := a.networkAt, a.net.m.Info.Network
	to := filepath.Join(root, "network-aside-20260102-030405")
	must(t, os.MkdirAll(filepath.Join(to, "network"), 0o700))
	must(t, os.Rename(a.net.m.Dir, filepath.Join(to, "network", id)))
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
	a.handle(NetworkRecover{Code: w.sheet})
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
	fills := b.st.Network.JoinFills
	b.handle(NetworkJoinAsk{Invite: "kakel://network?invite=x"})
	if b.st.Network.Steps != nil || b.st.Network.JoinFills != fills {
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
	if b.net.stop != nil {
		b.net.stop()
	}
	b.hubClose()

	for _, name := range []string{"network", "hub"} {
		must(t, os.RemoveAll(filepath.Join(root, name)))
		must(t, os.Rename(filepath.Join(in[0], name), filepath.Join(root, name)))
	}
	unlock()
	c := wokenUp(t, b)
	waitAll(t, "the network", func() bool { return c.net.m != nil && c.net.busy == "" }, c, w.box)
	if n := c.st.Network; n.Name != "Home" || n.Sheet == nil {
		t.Errorf("put back, it is in %q, with the sheet %v", n.Name, n.Sheet)
	}
}
