package app

import (
	"crypto/ed25519"
	"encoding/pem"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"
)

// The re-check of connecting again (#482, PR #506). A test that fails says what is left.

// The laptop starts as its Wi-Fi comes up, and the user clicks Open Window on a card while the first try of it is on
// its way. The network changing gives that try up, and the click with it: nothing opens, and nothing says why.
func TestRecheckAClickAsTheNetworkChangesIsAnswered(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	device, _ := id.NetDevice()
	endKakel(t, desk)
	endKakel(t, srv)
	desk = startAgain(t, desk)
	desk.reconnectAtStart()
	waitAll(t, "the first try", func() bool { return desk.rejoins[id] != nil && desk.machines.Get(id).Dialing != nil }, desk)
	desk.handle(OpenKakel{Device: device})
	if desk.kakelAsked[id] == nil {
		t.Fatal("the click asked for nothing, so this shows nothing")
	}
	desk.wokeFor(id, desk.rejoins[id])
	moment(t, 5*time.Second, desk)
	if desk.kakelAsked[id] == nil && len(desk.st.Notices) == 0 {
		t.Error("the user clicked Open Window on a kakel that is off, the network changed, and nothing ever said that it couldn't be opened")
	}
}

// A kakel kept from the last run comes back while the user clicks Open Window on its card: what they asked for comes to
// the front.
func TestRecheckAWindowAskedForComesToTheFront(t *testing.T) {
	slowRejoins(t)
	_, srv, desk, id := deskKeeping(t)
	device, _ := id.NetDevice()
	endKakel(t, desk)
	endKakel(t, srv)
	desk = startAgain(t, desk)
	desk.reconnectAtStart()
	must(t, desk.open("", Placement{}))
	waitAll(t, "the first try to fail", func() bool { r := desk.rejoins[id]; return r != nil && !r.trying && r.tries > 0 }, desk)
	srv = startServerAgain(t, srv)
	waitAll(t, "a try on its way", func() bool { r := desk.rejoins[id]; return r != nil && r.trying }, srv, desk)
	desk.handle(OpenKakel{Device: device})
	waitAll(t, "its tab", func() bool { return len(runsOn(desk, id)) == 1 && desk.kakelAsked[id] == nil }, srv, desk)
	moment(t, time.Second, srv, desk)
	if got, want := desk.st.Focus, runsOn(desk, id)[0]; got != want {
		t.Errorf("Open Window opened %s behind %s, where the user still is", want, got)
	}
}

// lockedKey gives keyFile a passphrase.
func lockedKey(t *testing.T, keyFile, pass string) {
	t.Helper()
	raw, err := os.ReadFile(keyFile)
	must(t, err)
	key, err := ssh.ParseRawPrivateKey(raw)
	must(t, err)
	block, err := ssh.MarshalPrivateKeyWithPassphrase(*key.(*ed25519.PrivateKey), "", []byte(pass))
	must(t, err)
	must(t, os.WriteFile(keyFile, pem.EncodeToMemory(block), 0o600))
}

// lockedAndOff is b, whose key for a has a passphrase, after it started while a was off: the first try used up the one
// time that may ask. It returns the port a had.
func lockedAndOff(t *testing.T) (a, b *app, id machines.ID, port string) {
	t.Helper()
	a, b, keyFile := ownApps(t)
	connectOwn(t, a, b, keyFile, 1)
	id = b.st.Panes[0].Machine
	_, port, err := net.SplitHostPort(a.st.Serving.Addr)
	must(t, err)
	must(t, b.disconnectWindow(id))
	pumpBoth(t, a, b, "the connection to go", func() bool { return b.machines.Get(id).Window == nil })
	b.remove(b.st.Panes[0].ID)
	lockedKey(t, keyFile, "open sesame")
	_ = a.stopServing()
	must(t, b.settings.PutReconnect([]string{string(id)}))
	b.st.Asks, b.st.Notices = nil, nil
	b.reconnectAtStart()
	must(t, b.open("", Placement{}))
	pumpBoth(t, a, b, "the first try to fail", func() bool { r := b.rejoins[id]; return r != nil && r.tries > 0 && !r.trying })
	return a, b, id, port
}

// The way out that the notice names works: Open a window on it from Machines asks for the passphrase, and opens it in
// front.
func TestRecheckTheWayOutOfASignInThatStoppedWorks(t *testing.T) {
	a, b, id, port := lockedAndOff(t)
	must(t, a.startServing(StartServing{Port: port}))
	pumpBoth(t, a, b, "the tries to stop on the passphrase", func() bool { r := b.rejoins[id]; return r != nil && r.stuck })
	told := false
	for _, n := range b.st.Notices {
		told = told || strings.Contains(n.Body, "Open a window on it from Machines to sign in.")
	}
	if !told {
		t.Errorf("it stopped, and the notices are %+v", b.st.Notices)
	}
	b.handle(OpenOn{Machine: id})
	pumpBoth(t, a, b, "the question for the passphrase", func() bool { return len(b.st.Asks) > 0 })
	b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true, Answers: []string{"open sesame"}})
	pumpBoth(t, a, b, "a tab on it", func() bool { return b.machines.Get(id).Window != nil && len(runsOn(b, id)) > 0 })
	end := time.Now().Add(2 * time.Second)
	pumpBoth(t, a, b, "a moment", func() bool { return time.Now().After(end) })
	if b.machineOf(b.st.Focus) != id {
		t.Errorf("signed in by the user's own click, the keyboard is in %q, and its tabs %v lie behind", b.st.Focus, runsOn(b, id))
	}
}

// The computer starts before its Wi-Fi is up, so the first try fails at once. The network comes, and the kakel needs
// the key's passphrase: it is asked for, as it is with Wi-Fi up from the start, and no notice says that it failed.
func TestRecheckThePassphraseIsAskedForOnceTheNetworkComes(t *testing.T) {
	a, b, id, port := lockedAndOff(t)
	must(t, a.startServing(StartServing{Port: port}))
	b.wokeFor(id, b.rejoins[id])
	pumpBoth(t, a, b, "a question, or the tries to stop", func() bool { return len(b.st.Asks) > 0 || b.rejoins[id].stuck })
	if len(b.st.Asks) == 0 {
		t.Errorf("nothing was asked, and it said %+v", b.st.Notices)
	}
}

// The laptop moves to another network, and the user clicks Open Window on a kakel of the network while kakel tries it
// quietly. The network goes on changing, each change giving up a quiet try on its way for a new one, and each try fails
// as quietly as the one before. The click is answered all the same, within the time a try takes, by a notice that says
// why (#509).
func TestAClickOnQuietTriesThatFailOnAndOnIsAnswered(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	device, _ := id.NetDevice()
	endKakel(t, desk)
	endKakel(t, srv)
	desk = startAgain(t, desk)
	desk.reconnectAtStart()
	r := desk.rejoins[id]
	waitAll(t, "a quiet try", func() bool { return r.trying && desk.machines.Get(id).Dialing != nil }, desk)
	desk.handle(OpenKakel{Device: device})
	if desk.kakelAsked[id] == nil {
		t.Fatal("the click asked for nothing, so this shows nothing")
	}
	clicked := time.Now()
	// The network changes every half second, for as long as the test runs
	next := time.Now()
	waitAllFor(t, 40*time.Second, "the click to be answered", func() bool {
		if time.Now().After(next) {
			next = time.Now().Add(500 * time.Millisecond)
			desk.wokeFor(id, r)
		}
		return desk.kakelAsked[id] == nil
	}, desk)
	told := false
	for _, n := range desk.st.Notices {
		told = told || strings.HasPrefix(n.Title, "Couldn't connect to the kakel at ")
	}
	if !told && len(runsOn(desk, id)) == 0 {
		t.Errorf("Open Window on a kakel that is off ended after %v with no tab, and nothing said why: notices %+v",
			time.Since(clicked).Round(time.Millisecond), desk.st.Notices)
	}
}

// A first try that takes a while, as with a server far away, comes through while the user types in a shell here: the
// keyboard stays there.
func TestRecheckASlowFirstTryDoesNotTakeTheKeyboard(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	endKakel(t, desk)
	desk = startAgain(t, desk)
	desk.reconnectAtStart()
	must(t, desk.open("", Placement{}))
	mine := desk.st.Focus
	// The server answers only after a while
	moment(t, 2*time.Second, desk)
	if desk.machines.Get(id).Window != nil {
		t.Fatal("connected already, so this shows nothing")
	}
	waitAll(t, "its tab", func() bool { return len(runsOn(desk, id)) > 0 }, srv, desk)
	moment(t, time.Second, srv, desk)
	if desk.st.Focus != mine {
		t.Errorf("2 seconds into typing in %s the keyboard went to %s, on the server", mine, desk.st.Focus)
	}
}

// Through, changed in Machines while the kakel is waited for, is used by the next try.
func TestRecheckANewThroughInMachinesIsTried(t *testing.T) {
	_, b, keyFile := ownApps(t)
	gate, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	t.Cleanup(func() { _ = gate.Close() })
	came := make(chan struct{}, 16)
	go func() {
		for {
			c, err := gate.Accept()
			if err != nil {
				return
			}
			came <- struct{}{}
			_ = c.Close()
		}
	}()
	dead, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	at := dead.Addr().String()
	must(t, dead.Close())
	must(t, b.book.Put(remote.Host{Name: "gate", Address: "127.0.0.1", User: "robin", Port: portAt(t, gate.Addr().String()), Identities: []string{keyFile}}, ""))
	g, _ := b.book.Lookup("gate")
	id := savedOff(t, b, at, keyFile)
	b.reconnectAtStart()
	waitFor(t, b, "the first try to fail", func() bool { r := b.rejoins[id]; return r != nil && r.tries > 0 && !r.trying })
	if len(came) != 0 {
		t.Fatal("the gate was asked already")
	}
	h, _ := b.machines.Saved(id)
	h.Via = g.ID
	must(t, b.saveServer(SaveServer{Host: h, Under: h.Name}))
	waitFor(t, b, "a try through the gate", func() bool { return len(came) > 0 })
}

// A saved kakel that is removed from Machines while it is waited for, or tried, is gone: nothing tries it on, and
// nothing keeps it for the next start.
func TestRecheckASavedKakelRemovedWhileWaitedForIsGone(t *testing.T) {
	_, b, keyFile := ownApps(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	t.Cleanup(func() { _ = l.Close() })
	id := savedOff(t, b, l.Addr().String(), keyFile)
	b.reconnectAtStart()
	if !b.rejoins[id].trying {
		t.Fatal("nothing is tried")
	}
	must(t, b.removeServer(id))
	moment(t, 2*time.Second, b)
	b.publish()
	if b.rejoins[id] != nil || b.machines.Get(id).Dialing != nil || len(b.settings.Reconnect()) != 0 || b.machines.IsQuick(id) {
		t.Errorf("removed, it is still there: waited for %v, kept %v", b.rejoins[id] != nil, b.settings.Reconnect())
	}
	noFailures(t, b)
}

// Disconnect while the question for the passphrase is up takes the question away, and nothing asks again.
func TestRecheckDisconnectWithTheQuestionUp(t *testing.T) {
	a, b, keyFile := ownApps(t)
	connectOwn(t, a, b, keyFile, 1)
	id := b.st.Panes[0].Machine
	must(t, b.disconnectWindow(id))
	pumpBoth(t, a, b, "the connection to go", func() bool { return b.machines.Get(id).Window == nil })
	b.remove(b.st.Panes[0].ID)
	lockedKey(t, keyFile, "open sesame")
	must(t, b.settings.PutReconnect([]string{string(id)}))
	b.st.Asks, b.st.Notices = nil, nil
	b.reconnectAtStart()
	pumpBoth(t, a, b, "the question", func() bool { return len(b.st.Asks) > 0 })
	must(t, b.disconnect(id))
	end := time.Now().Add(2 * time.Second)
	pumpBoth(t, a, b, "a moment", func() bool { return time.Now().After(end) })
	b.publish()
	if len(b.st.Asks) != 0 || b.rejoins[id] != nil || len(b.settings.Reconnect()) != 0 || b.machines.Get(id).Dropped {
		t.Errorf("disconnected: questions %+v, kept %v", b.st.Asks, b.settings.Reconnect())
	}
	noFailures(t, b)
}
