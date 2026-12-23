package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/settings"
)

// locksKeys has the keys of a's network be sealed with a key that the system
// keyring doesn't give, as while it is locked, and returns what unlocks it.
func locksKeys(t *testing.T, a *app) (unlock func()) {
	t.Helper()
	at := filepath.Join(a.net.m.Dir, "device_key")
	good, err := os.ReadFile(at)
	must(t, err)
	must(t, os.WriteFile(at, []byte(`{"seal":"keyring","nonce":"AAAA","data":"AAAA"}`), 0o600))
	return func() { must(t, os.WriteFile(at, good, 0o600)) }
}

// hubLives fails unless a runs the hub with the certificate pin.
func hubLives(t *testing.T, a *app, pin []byte) {
	t.Helper()
	waitFor(t, a, "the hub to run", func() bool { return a.hub.srv != nil })
	if !slices.Equal(a.hub.srv.Pin(), pin) {
		t.Error("the hub is another one: the others can't reach it")
	}
	dir, _ := a.hubDir()
	if left, _ := filepath.Glob(dir + "-left-*"); len(left) != 0 {
		t.Errorf("a hub's folder is set aside: %v", left)
	}
}

// onPaperNow ends the steps as a user does, up to the last page.
func onPaperNow(t *testing.T, a *app) {
	t.Helper()
	a.handle(NetworkCodeSaved{})
	waitFor(t, a, "the last page", func() bool { s := a.st.Network.Steps; return s != nil && s.At == StepReady })
	waitFor(t, a, "nothing going on", func() bool { return a.net.busy == "" && !a.steps.Use })
}

// With the system keyring locked as kakel starts, the Network page says that it
// can't read the network, and offers no other one: to create, join or recover one
// changes nothing on disk, not even the hub. Try again opens the network, and
// turns Everything on as it was, without a restart.
func TestANetworkThatCantBeReadIsLeftAlone(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	onPaperNow(t, a)
	a.handle(NetworkStepsClose{})
	id, pin, root := a.net.m.Info.Network, a.hub.srv.Pin(), a.networkAt
	unlock := locksKeys(t, a)

	b := stepsAgain(t, a)
	// As it was while kakel ran: stepsAgain stops Everything as its user does.
	must(t, b.settings.EditShare(settings.EverythingID, func(sh *settings.Share) {
		sh.On, sh.Where.OnPort, sh.Where.OnRelay = true, false, false
	}))
	b.showServing()
	b.serveAgain()
	n := b.st.Network
	if n.Unread == "" || !n.UnreadKeyring || n.In {
		t.Fatalf("the page says %+v", n)
	}
	if len(b.st.Asks) != 0 || b.serving.server != nil {
		t.Errorf("Everything doesn't wait for its network: %+v", b.st.Asks)
	}
	before := filesIn(t, root)
	b.handle(NetworkStepsOpen{})
	if b.st.Network.Steps != nil {
		t.Error("Create a network opens")
	}
	fills := b.st.Network.Join.Fills
	b.handle(NetworkCreate{Name: "Other", Here: true, Passphrase: "four small boats"})
	b.handle(NetworkJoin{Invite: "kakel://network?invite=x"})
	b.handle(NetworkJoinOpen{Invite: "kakel://network?invite=x"})
	b.handle(NetworkRecover{Passphrase: recoverPass, Code: "x"})
	if b.net.busy != "" || b.hub.srv != nil || len(b.st.Asks) != 0 || b.st.Network.Join.Fills != fills {
		t.Errorf("something starts: %q, %+v", b.net.busy, b.st.Asks)
	}
	if !slices.ContainsFunc(b.st.Notices, func(n Notice) bool { return strings.Contains(n.Body, "Try again") }) {
		t.Errorf("no notice says what to do: %+v", b.st.Notices)
	}
	b.handle(NetworkOpenAgain{})
	waitFor(t, b, "that it can't be opened still", func() bool { return b.st.Network.Form == "open" && b.st.Network.Problem != "" })
	if got := filesIn(t, root); !slices.Equal(got, before) {
		t.Errorf("the files changed:\n%v\n%v", before, got)
	}

	unlock()
	b.handle(NetworkOpenAgain{})
	waitFor(t, b, "the network", func() bool { return b.st.Network.In })
	if b.st.Network.Unread != "" || b.net.m.Info.Network != id {
		t.Errorf("the network is %s, and the page says %q", b.net.m.Info.Network, b.st.Network.Unread)
	}
	hubLives(t, b, pin)
	waitFor(t, b, "the others to be let in", func() bool { return b.net.way != nil })
}

// filesIn are the files under root, by name, with what is in them, but the lock and
// what a running kakel writes of who it saw.
func filesIn(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	must(t, filepath.Walk(root, func(p string, i os.FileInfo, err error) error {
		if err == nil && !i.IsDir() {
			b, _ := os.ReadFile(p)
			out = append(out, p+" "+string(b))
		}
		return err
	}))
	return out
}

// A network that can't be read any more when Create is clicked keeps its hub:
// only where there is no network is a hub's folder set aside.
func TestCreateLooksForANetworkBeforeItTakesTheHub(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	onPaperNow(t, a)
	a.handle(NetworkStepsClose{})
	pin := a.hub.srv.Pin()
	for _, locked := range []bool{true, false} {
		// A kakel that doesn't know of the network: it started before another made it.
		b, _ := freshApp(t)
		a.hubClose()
		_ = a.stopServing()
		b.networkAt, b.secretsAt, b.settings = a.networkAt, a.secretsAt, a.settings
		unlock := func() {}
		if locked {
			unlock = locksKeys(t, a)
		}
		b.handle(NetworkCreate{Name: "Other", Here: true, Passphrase: "four small boats"})
		if b.net.busy != "" || b.st.Network.Problem == "" {
			t.Errorf("locked %v: Create goes on: %q", locked, b.net.busy)
		}
		if got := b.st.Network.Unread != ""; got != locked {
			t.Errorf("locked %v: the page says %q", locked, b.st.Network.Unread)
		}
		if _, _, _, _, _, err := b.hubForCreate(""); err == nil {
			t.Error("the hub is taken for a new network")
		}
		unlock()
	}
	c := stepsAgain(t, a)
	hubLives(t, c, pin)
}

// A folder of a network whose member.json can't be looked at is no proof that
// there is none.
func TestAFolderThatCantBeLookedAtIsAnError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root looks everywhere")
	}
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	dir := a.net.m.Dir
	_ = a.stopServing()
	a.hubClose()
	if err := os.Chmod(dir, 0); err != nil {
		t.Skip(err)
	}
	defer func() { _ = os.Chmod(dir, 0o700) }()
	if m, err := netmember.Find(a.networkAt); err == nil && m == nil {
		t.Error("there is said to be no network")
	}
}
