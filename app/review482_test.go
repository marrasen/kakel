package app

import (
	"crypto/ed25519"
	"encoding/pem"
	"io"
	"log"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
)

// Found in the review of t3/connect-again (#482, #483). Each fails there.

// logged has the Window Log written to what it returns until t ends.
func logged(t *testing.T) *syncBuffer482 {
	t.Helper()
	out := &syncBuffer482{}
	log.SetOutput(io.MultiWriter(out, os.Stderr))
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return out
}

type syncBuffer482 struct{ s atomic.Value }

func (b *syncBuffer482) Write(p []byte) (int, error) {
	b.s.Store(b.String() + string(p))
	return len(p), nil
}

func (b *syncBuffer482) String() string { s, _ := b.s.Load().(string); return s }

// letInWithNoName has desk hear that another computer was let in, by another of the user's, with no name known yet.
func letInWithNoName(t *testing.T, l netLaptop, srv, desk *app) (said *syncBuffer482) {
	t.Helper()
	was, third := desk.net.roster, netApp(t)
	l.joined(t, third, network.RoleServer, srv, desk)
	device := third.net.info.Device
	waitAll(t, "the desktop to know it", func() bool { _, in := desk.net.roster.Device(device); return in }, srv, desk, third)
	forgetName(desk, device)
	desk.net.unnamed = nil
	said = logged(t)
	desk.netChanged(was, desk.net.roster)
	if len(desk.net.unnamed) != 1 && !strings.Contains(said.String(), "was let into") {
		t.Fatal("there is no news of it, so this shows nothing")
	}
	return said
}

// Who was let in is in the Window Log at once, with the name or without: kakel may be killed, or lose its power, in
// the 15 seconds that the notice waits.
func TestReviewWhoWasLetInIsLoggedAtOnce(t *testing.T) {
	l, srv, desk := deskOnServer(t)
	said := letInWithNoName(t, l, srv, desk)
	if !strings.Contains(said.String(), "was let into") {
		t.Errorf("let in, the Window Log says nothing of it; %d notices wait for a name", len(desk.net.unnamed))
	}
}

// Stopped from outside, as by SIGTERM when the user logs out, kakel loses what waited for a name: that way out
// doesn't go through leave.
func TestReviewWhoWasLetInIsNotLostAtSIGTERM(t *testing.T) {
	l, srv, desk := deskOnServer(t)
	said := letInWithNoName(t, l, srv, desk)
	_ = desk.stoppedFromOutside()
	if !strings.Contains(said.String(), "was let into") {
		t.Error("stopped, the Window Log never said who was let in")
	}
}

// A kakel with no name that connects and is gone before nameWait is over was here, and the user is told: it only has
// to give no name and be quick to go unseen.
func TestReviewAQuickVisitWithNoNameIsTold(t *testing.T) {
	was := nameWait
	nameWait = time.Second
	t.Cleanup(func() { nameWait = was })
	_, srv, desk, id := deskKeeping(t)
	must(t, desk.disconnect(id))
	waitAll(t, "the connection gone", func() bool { return len(srv.serving.clients) == 0 }, srv, desk)
	srv.st.Notices = nil
	forgetName(srv, desk.net.info.Device)
	desk.handle(OpenKakel{Device: srv.net.info.Device})
	waitAll(t, "the desktop in again", func() bool { return len(srv.serving.clients) == 1 && desk.machines.Get(id).Window != nil }, srv, desk)
	must(t, desk.disconnect(id))
	waitAll(t, "the connection gone", func() bool { return len(srv.serving.clients) == 0 }, srv, desk)
	moment(t, 2*time.Second, srv, desk)
	if !slices.ContainsFunc(srv.st.Notices, func(n Notice) bool { return strings.HasSuffix(n.Title, " connected") }) {
		t.Errorf("a kakel connected and went, and the notices are %+v", srv.st.Notices)
	}
}

// savedOff is b with a kakel in Machines, at an address, that was connected as kakel last ended.
func savedOff(t *testing.T, b *app, addr, keyFile string) machines.ID {
	t.Helper()
	host, _, err := net.SplitHostPort(addr)
	must(t, err)
	must(t, b.book.Put(remote.Host{Name: "tower", Address: host, Port: portOf482(t, addr), Window: true, Identities: []string{keyFile}}, ""))
	b.st.Saved = b.book.Hosts()
	h, _ := b.book.Lookup("tower")
	must(t, b.settings.PutReconnect([]string{h.ID}))
	return machines.ID(h.ID)
}

func portOf482(t *testing.T, addr string) int {
	t.Helper()
	a, err := net.ResolveTCPAddr("tcp", addr)
	must(t, err)
	return a.Port
}

// As kakel starts with the computer, its question for the key's passphrase is up as Wi-Fi or a VPN comes up. The user
// goes on typing: the question stays.
func TestReviewTheQuestionAtStartOutlivesTheNetworkChanging(t *testing.T) {
	a, b, keyFile := ownApps(t)
	connectOwn(t, a, b, keyFile, 1)
	id := b.st.Panes[0].Machine
	must(t, b.disconnectWindow(id))
	pumpBoth(t, a, b, "the connection to go", func() bool { return b.machines.Get(id).Window == nil })
	b.remove(b.st.Panes[0].ID)
	// The key has a passphrase
	raw, err := os.ReadFile(keyFile)
	must(t, err)
	key, err := ssh.ParseRawPrivateKey(raw)
	must(t, err)
	block, err := ssh.MarshalPrivateKeyWithPassphrase(*key.(*ed25519.PrivateKey), "", []byte("open sesame"))
	must(t, err)
	must(t, os.WriteFile(keyFile, pem.EncodeToMemory(block), 0o600))

	must(t, b.settings.PutReconnect([]string{string(id)}))
	b.st.Asks, b.st.Notices = nil, nil
	b.reconnectAtStart()
	pumpBoth(t, a, b, "the question for the passphrase", func() bool { return len(b.st.Asks) > 0 })
	ask := b.st.Asks[0].ID
	// As watchWake says that the addresses changed
	b.wokeFor(id, b.rejoins[id])
	end := time.Now().Add(2 * time.Second)
	pumpBoth(t, a, b, "a moment", func() bool { return time.Now().After(end) })
	if !slices.ContainsFunc(b.st.Asks, func(q Ask) bool { return q.ID == ask }) {
		t.Errorf("the network changed, and the question the user was answering is gone; the questions are %+v and the notices %+v", b.st.Asks, b.st.Notices)
	}
}

// The other kakel comes back an hour later with no tabs. A shell opens there, and the keyboard stays where the user
// types.
func TestReviewAServerBackWithNoTabsDoesNotTakeTheKeyboard(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	endKakel(t, desk)
	endKakel(t, srv)
	desk = startAgain(t, desk)
	desk.reconnectAtStart()
	must(t, desk.open("", Placement{}))
	mine := desk.st.Focus
	moment(t, 2*time.Second, desk)
	if desk.st.Focus != mine || desk.machines.Get(id).Window != nil {
		t.Fatal("nothing to show: connected already")
	}
	srv = startServerAgain(t, srv)
	waitAll(t, "a tab on the server", func() bool { return len(runsOn(desk, id)) == 1 }, srv, desk)
	if desk.st.Focus != mine {
		t.Errorf("the user typed in %s, and the keyboard went to %s, a shell on the server", mine, desk.st.Focus)
	}
}

// The address of a kakel that is waited for is changed in Machines, as it has a new one: it is connected to there.
func TestReviewANewAddressInMachinesIsTried(t *testing.T) {
	a, b, keyFile := ownApps(t)
	connectOwn(t, a, b, keyFile, 1)
	id := b.st.Panes[0].Machine
	good := a.st.Serving.Addr
	must(t, b.disconnectWindow(id))
	pumpBoth(t, a, b, "the connection to go", func() bool { return b.machines.Get(id).Window == nil })
	b.remove(b.st.Panes[0].ID)
	// Where it was before: nobody is there
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	old := portOf482(t, l.Addr().String())
	must(t, l.Close())
	h, _ := b.machines.Saved(id)
	h.Port = old
	must(t, b.book.Put(h, h.Name))
	must(t, b.settings.PutReconnect([]string{string(id)}))
	b.reconnectAtStart()
	pumpBoth(t, a, b, "the first try to fail", func() bool { r := b.rejoins[id]; return r != nil && r.tries > 0 && !r.trying })
	h.Port = portOf482(t, good)
	must(t, b.saveServer(SaveServer{Host: h, Under: h.Name}))
	end := time.Now().Add(8 * time.Second)
	pumpBoth(t, a, b, "a connection to the new address, or 8 seconds", func() bool {
		return b.machines.Get(id).Window != nil || time.Now().After(end)
	})
	if b.machines.Get(id).Window == nil {
		t.Errorf("its address is %s now, and after 8 seconds kakel still tries %s", good, b.rejoins[id].again.Addr)
	}
}

// The user clicks a kakel that is off while a quiet try of it is under way, which at a computer that is switched off
// is most of the time. It fails, and they are told.
func TestReviewAClickDuringAQuietTrySaysWhyItFailed(t *testing.T) {
	_, b, keyFile := ownApps(t)
	// Takes connections, and says nothing, until it is closed
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	var held []net.Conn
	came := make(chan net.Conn, 16)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			came <- c
		}
	}()
	id := savedOff(t, b, l.Addr().String(), keyFile)
	b.reconnectAtStart()
	held = append(held, <-came)
	must(t, l.Close())
	b.handle(OpenOn{Machine: id})
	for _, c := range held {
		_ = c.Close()
	}
	waitFor(t, b, "the try to fail", func() bool { r := b.rejoins[id]; return r != nil && r.tries > 0 })
	moment(t, 5*time.Second, b)
	if len(b.st.Notices) == 0 {
		t.Errorf("the user clicked + on its card, it failed, and nothing says so; its panes are %+v", b.st.Panes)
	}
}

// A disconnect as a try succeeds: the connection the user turned off doesn't come up.
func TestReviewADisconnectAsATrySucceedsCounts(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	for _, c := range srv.serving.clients {
		_ = c.Close()
	}
	waitAll(t, "the desktop to try again", func() bool { return desk.rejoins[id] != nil && desk.rejoins[id].trying }, srv, desk)
	// It gets through, and the program's goroutine is busy meanwhile
	waitAll(t, "the desktop in at the server", func() bool { return len(srv.serving.clients) == 1 }, srv)
	time.Sleep(500 * time.Millisecond)
	if desk.machines.Get(id).Window != nil {
		t.Fatal("connected already, so this shows nothing")
	}
	must(t, desk.disconnect(id))
	moment(t, 2*time.Second, srv, desk)
	if desk.machines.Get(id).Window != nil {
		t.Error("disconnected by the user, it is connected")
	}
}

// The other kakel starts again, lending keys to servers, and asks its user whether to turn Everything on. Until they
// answer it turns this one away. It is connected to once they said yes, and nothing says that it no longer lets this
// one in.
func TestReviewAKakelThatOnlyLendsKeysYetIsTriedOn(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	desk.st.Notices = nil
	endKakel(t, srv)
	waitAll(t, "the desktop to wait", func() bool { return desk.rejoins[id] != nil }, desk)
	srv = startAgain(t, srv)
	// As it does while it lends a key to a server kakel, and Everything is off
	waitAll(t, "the server to know its network", func() bool { return srv.net.roster != nil && srv.net.reached }, srv)
	srv.netLendServe(true)
	if srv.net.lend.server == nil {
		t.Fatal("it lends nothing, so this shows nothing")
	}
	moment(t, 6*time.Second, srv, desk)
	for _, n := range desk.st.Notices {
		if strings.HasPrefix(n.Title, "Couldn't") {
			t.Errorf("it said %q: %s", n.Title, n.Body)
		}
	}
	// Turn On
	must(t, srv.serveNetworkOnly())
	end := time.Now().Add(15 * time.Second)
	waitAll(t, "a connection, or 15 seconds", func() bool { return desk.machines.Get(id).Window != nil || time.Now().After(end) }, srv, desk)
	if desk.machines.Get(id).Window == nil {
		t.Error("Everything is on there again, and this kakel never connects")
	}
}

// News of the network comes in the order it happened, whoever has a name.
func TestReviewNewsComesInOrder(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	nobody := strings.Repeat("5a3ff085", 4)
	var said []string
	desk.sayNews(netmember.News{Kind: netmember.NewsLetIn, Device: network.Device{ID: nobody}, By: srv.net.info.Device}, func(title, _ string) { said = append(said, title) })
	desk.sayNews(netmember.News{Kind: netmember.NewsRemoved, Device: network.Device{ID: srv.net.info.Device}, By: desk.net.info.Device}, func(title, _ string) { said = append(said, title) })
	desk.saysWaiting()
	if len(said) != 2 || !strings.Contains(said[0], "was let into") {
		t.Errorf("one was let in and then one removed, and it was said as %q", said)
	}
}

// A list that can't be written, as on a full or read-only disk, is said once as it changes, and written once it can be.
func TestReviewAListThatCantBeWrittenIsTriedAgain(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	_, b, keyFile := ownApps(t)
	dir := filepath.Dir(b.settings.Path())
	id := savedOff(t, b, "127.0.0.1:1", keyFile)
	b.reconnectAtStart()
	b.publish()
	must(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	b.st.Notices = nil
	must(t, b.disconnect(id))
	for range 5 {
		b.publish()
	}
	if n := len(b.st.Notices); n != 1 {
		t.Errorf("it said %d times that the list can't be kept: %+v", n, b.st.Notices)
	}
	must(t, os.Chmod(dir, 0o700))
	b.publish()
	if got := b.settings.Reconnect(); len(got) != 0 {
		t.Logf("the disk is fine again, and the one the user disconnected is still kept until something changes or kakel quits: %v", got)
	}
	must(t, b.keepReconnect())
	if got := b.settings.Reconnect(); len(got) != 0 {
		t.Errorf("quit, it keeps %v", got)
	}
}

// The other kakel is back and its connection drops again at once, as while it starts. Its tab opens once it is back
// for good, and no notice says that it couldn't.
func TestReviewADropAsTheFirstShellOpensIsTriedAgain(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	endKakel(t, desk)
	endKakel(t, srv)
	desk = startAgain(t, desk)
	desk.reconnectAtStart()
	srv = startServerAgain(t, srv)
	// It has no tab, so a shell is asked for
	waitAll(t, "a shell on its way", func() bool {
		w := desk.machines.Get(id).Window
		return w != nil && desk.tabsComing[id] != nil && closed(w.Serve.Listed())
	}, srv, desk)
	dropAll(srv)
	waitAll(t, "the desktop to see it drop", func() bool { return desk.rejoins[id] != nil && desk.machines.Get(id).Window == nil }, srv, desk)
	waitAll(t, "the desktop connected again", func() bool { return desk.machines.Get(id).Window != nil }, srv, desk)
	moment(t, 3*time.Second, srv, desk)
	if n := len(runsOn(desk, id)); n != 1 {
		t.Errorf("connected again, it shows %d tabs there, want one", n)
	}
	noFailures(t, desk)
}

// A computer let in that calls itself what one of the user's is called is told apart in the notice.
func TestReviewALookalikeLetInIsToldApart(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	other, mine := strings.Repeat("5a3ff085", 4), srv.net.info.Device
	names := maps.Clone(desk.net.names)
	names[other] = names[mine]
	desk.net.names = names
	said := func(device string) (title string) {
		desk.sayNews(netmember.News{Kind: netmember.NewsLetIn, Device: network.Device{ID: device}, By: mine}, func(s, _ string) { title = s })
		return title
	}
	if a, b := said(other), said(mine); a == b {
		t.Errorf("two computers are both told of as %q", a)
	}
}
