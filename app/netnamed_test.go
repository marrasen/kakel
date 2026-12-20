package app

import (
	"io"
	"log"
	"maps"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// A kakel is called by the name on its card everywhere (#483): a name that comes late is waited for or taken up, and
// no ID is shown in its place.

// shownTexts are the texts a shows that name kakels: its notices, pane titles, cards, rows, questions and lists of
// who is in.
func shownTexts(a *app) (out []string) {
	for _, n := range a.st.Notices {
		out = append(out, n.Title, n.Body)
	}
	for _, p := range a.st.Panes {
		out = append(out, p.Title)
	}
	for _, q := range a.st.Asks {
		out = append(out, q.Title, q.Text)
	}
	for _, w := range a.st.Windows {
		out = append(out, a.machines.Name(w.Name))
	}
	for _, c := range a.st.Serving.Clients {
		out = append(out, c.Name, c.From)
	}
	for _, sh := range a.st.Sharing.Shares {
		for _, g := range sh.In {
			out = append(out, g.Name, g.From)
		}
	}
	for _, d := range a.st.Network.Devices {
		out = append(out, d.Name)
	}
	return out
}

// noIDs wants no ID of a kakel of the network, nor the start of one, in what a shows.
func noIDs(t *testing.T, a *app) {
	t.Helper()
	for _, s := range shownTexts(a) {
		if strings.Contains(s, "net:") {
			t.Errorf("it shows %q", s)
		}
		for _, d := range a.net.roster.Devices {
			if strings.Contains(s, d.ID[:8]) {
				t.Errorf("it shows %q, with the ID of %s", s, a.kakelCalled(d.ID))
			}
		}
	}
}

// titled reports whether a has a notice with that title.
func titled(a *app, title string) bool {
	return slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Title == title })
}

// forgetName has a not know what the kakel device is called, as before its record came, and returns the names it
// had. It stays unknown, also as a hears from the network again, until nameComes.
func forgetName(a *app, device string) (names map[string]string) {
	names = maps.Clone(a.net.names)
	a.net.heard = func(names map[string]string) map[string]string {
		names = maps.Clone(names)
		delete(names, device)
		return names
	}
	delete(a.net.gone, device)
	a.netKnows(a.net.roster, names)
	delete(a.net.gone, device)
	return names
}

// nameComes has a hear names, with the one that forgetName kept from it.
func nameComes(a *app, names map[string]string) {
	a.net.heard = nil
	a.netKnows(a.net.roster, names)
}

// Kakels that join, connect and let go of each other show names and no IDs, the one connected to and the one that
// connects.
func TestNoIDIsShownForAKakel(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	server, _ := device(desk, "server")
	admin := NetDevice{ID: desk.net.info.Device, Name: srv.kakelCalled(desk.net.info.Device)}
	id := machines.NetID(server.ID)
	waitAll(t, "the desktop let in, by name", func() bool { return titled(srv, admin.Name+" connected") }, srv, desk)
	noIDs(t, srv)
	noIDs(t, desk)
	for _, c := range srv.st.Serving.Clients {
		if c.Name != admin.Name || c.From != "your network" {
			t.Errorf("who is connected is shown as %+v", c)
		}
	}
	must(t, desk.disconnect(id))
	waitAll(t, "the connection gone", func() bool {
		return desk.machines.Get(id).Window == nil && len(srv.serving.clients) == 0
	}, srv, desk)
	if want := "Disconnected from the kakel at " + server.Name; !titled(desk, want) {
		t.Errorf("no notice %q: %+v", want, desk.st.Notices)
	}
	noIDs(t, srv)
	noIDs(t, desk)
}

// A kakel that connects before its name is known is said to have connected once it is, and its row takes the name.
func TestANoticeWaitsForTheName(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	admin := NetDevice{ID: desk.net.info.Device, Name: srv.kakelCalled(desk.net.info.Device)}
	must(t, desk.disconnect(id))
	waitAll(t, "the connection gone", func() bool { return len(srv.serving.clients) == 0 }, srv, desk)
	srv.st.Notices = nil
	names := forgetName(srv, admin.ID)
	desk.handle(OpenKakel{Device: srv.net.info.Device})
	waitAll(t, "the desktop in again", func() bool { return len(srv.st.Serving.Clients) == 1 }, srv, desk)
	was := srv.st.Serving.Clients[0]
	if was.Name != capital(netmember.Nameless(admin.ID)) {
		t.Errorf("nameless, its row says %q", was.Name)
	}
	for _, n := range srv.st.Notices {
		if strings.Contains(n.Title, "connected") {
			t.Errorf("it said %q before the name came", n.Title)
		}
	}
	names[admin.ID] = "robin-desktop"
	nameComes(srv, names)
	if !titled(srv, "robin-desktop connected") {
		t.Errorf("the name came, and the notices are %+v", srv.st.Notices)
	}
	if now := srv.st.Serving.Clients[0]; now.Name != "robin-desktop" || now.ID != was.ID {
		t.Errorf("the name came, and the row %+v is %+v", was, now)
	}
	noIDs(t, srv)
	// Called something else from here on: the rows and no notice follow
	said := len(srv.st.Notices)
	names = maps.Clone(names)
	names[admin.ID] = "robin-tower"
	nameComes(srv, names)
	if now := srv.st.Serving.Clients[0]; now.Name != "robin-tower" || len(srv.st.Notices) != said {
		t.Errorf("renamed, the row is %+v with %d notices more", now, len(srv.st.Notices)-said)
	}
	// Disconnected by its row
	must(t, srv.disconnectClient(DisconnectClient{ID: was.ID}))
	waitAll(t, "the desktop hung up on", func() bool { return len(srv.serving.clients) == 0 }, srv, desk)
}

// A name that never comes is waited for nameWait and no longer.
func TestANoticeWaitsForANameOnlySoLong(t *testing.T) {
	was := nameWait
	nameWait = 50 * time.Millisecond
	t.Cleanup(func() { nameWait = was })
	a := netApp(t)
	nobody := strings.Repeat("5a3ff085", 4)
	a.onceNamed([]string{nobody}, func() { a.notify(a.kakelListed(nobody)+" is here", "", "") })
	if len(a.st.Notices) != 0 {
		t.Fatalf("it didn't wait: %+v", a.st.Notices)
	}
	waitFor(t, a, "the notice", func() bool { return titled(a, "Kakel 5a3ff085 is here") })
	// None is lost as kakel leaves
	nameWait = time.Hour
	said := false
	a.onceNamed([]string{nobody}, func() { said = true })
	a.saysWaiting()
	if !said || len(a.net.unnamed) != 0 {
		t.Error("leaving, what waited was not said")
	}
}

// The news that a kakel was let in comes with the roster, before its name, and waits for that.
func TestTheNewsOfAKakelLetInWaitsForItsName(t *testing.T) {
	l, srv, desk := deskOnServer(t)
	third := netApp(t)
	desk.st.Notices = nil
	l.joined(t, third, network.RoleServer, srv, desk)
	in := " was let into " + netName(desk.net.info)
	waitAll(t, "the news of it", func() bool {
		return slices.ContainsFunc(desk.st.Notices, func(n Notice) bool { return strings.HasSuffix(n.Title, in) })
	}, srv, desk, third)
	// The server has the same name, this computer's, so it is told apart
	if want := desk.kakelTold(third.net.info.Device); desk.net.names[third.net.info.Device] == "" || !titled(desk, want+in) {
		t.Errorf("no notice that %q%s: %+v", want, in, desk.st.Notices)
	}
	noIDs(t, desk)

	// As long as its name isn't here, nothing is said
	d, _ := desk.net.roster.Device(third.net.info.Device)
	names := forgetName(desk, d.ID)
	desk.st.Notices = nil
	desk.sayNews(netmember.News{Kind: netmember.NewsLetIn, Device: d, By: srv.net.info.Device}, func(title, body string) { desk.notify(title, body, "") })
	if len(desk.st.Notices) != 0 {
		t.Fatalf("it didn't wait for the name: %+v", desk.st.Notices)
	}
	names[d.ID] = "robin-server"
	nameComes(desk, names)
	if !titled(desk, "robin-server"+in) {
		t.Errorf("the name came, and the notices are %+v", desk.st.Notices)
	}
}

// The name the user gave a kakel here, as its card has it, goes before the one it gave itself.
func TestTheNameOnTheCardIsTheOneSaid(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	admin := NetDevice{ID: desk.net.info.Device, Name: srv.kakelCalled(desk.net.info.Device)}
	srv.netsh.here.Kakels = map[string]hereKakel{admin.ID: {Name: "The big one"}}
	// Kept, as what is read again from disk replaces what is here
	must(t, srv.saveHere())
	srv.netKakels()
	if len(srv.st.Serving.Clients) != 1 || srv.st.Serving.Clients[0].Name != "The big one" {
		t.Errorf("who is connected is shown as %+v", srv.st.Serving.Clients)
	}
	must(t, desk.disconnect(machines.NetID(srv.net.info.Device)))
	waitAll(t, "the connection gone", func() bool { return len(srv.serving.clients) == 0 }, srv, desk)
	if who := srv.netAllowed().Names(); !slices.ContainsFunc(who, func(s string) bool { return strings.Contains(s, "The big one") }) {
		t.Errorf("who may come in is %v", who)
	}
}

// logged has the Window Log written to what it returns until t ends.
func logged(t *testing.T) *logHeard {
	t.Helper()
	out := &logHeard{}
	log.SetOutput(io.MultiWriter(out, os.Stderr))
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return out
}

type logHeard struct{ s atomic.Value }

func (b *logHeard) Write(p []byte) (int, error) {
	b.s.Store(b.String() + string(p))
	return len(p), nil
}

func (b *logHeard) String() string { s, _ := b.s.Load().(string); return s }

// letInWithNoName has desk hear that another computer was let in, by another of the user's, with no name known yet.
func letInWithNoName(t *testing.T, l netLaptop, srv, desk *app) (said *logHeard) {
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
func TestWhoWasLetInIsLoggedAtOnce(t *testing.T) {
	l, srv, desk := deskOnServer(t)
	said := letInWithNoName(t, l, srv, desk)
	if !strings.Contains(said.String(), "was let into") {
		t.Errorf("let in, the Window Log says nothing of it; %d notices wait for a name", len(desk.net.unnamed))
	}
}

// Stopped from outside, as by SIGTERM when the user logs out, kakel loses what waited for a name: that way out
// doesn't go through leave.
func TestWhoWasLetInIsNotLostAtSIGTERM(t *testing.T) {
	l, srv, desk := deskOnServer(t)
	said := letInWithNoName(t, l, srv, desk)
	_ = desk.stoppedFromOutside()
	if !strings.Contains(said.String(), "was let into") {
		t.Error("stopped, the Window Log never said who was let in")
	}
	if len(desk.net.unnamed) != 0 {
		t.Errorf("stopped, %d still wait", len(desk.net.unnamed))
	}
}

// Kakel ends before its user was told who was let in, by a crash or by being stopped: they are told as it starts
// again, with the name, and no more after that.
func TestNewsNotToldYetIsToldAsKakelStartsAgain(t *testing.T) {
	for how, end := range map[string]func(desk *app){
		"a crash": func(*app) {},
		"SIGTERM": func(desk *app) { _ = desk.stoppedFromOutside() },
		"Exit":    func(desk *app) { desk.saysWaiting() },
	} {
		t.Run(how, func(t *testing.T) {
			was := nameWait
			nameWait = time.Hour
			t.Cleanup(func() { nameWait = was })
			l, srv, desk := deskOnServer(t)
			third := netApp(t)
			l.joined(t, third, network.RoleServer, srv)
			device := third.net.info.Device
			in := func(a *app) (n int) {
				for _, no := range a.st.Notices {
					if strings.Contains(no.Title, "was let into") {
						n++
					}
				}
				return n
			}
			// The roster comes here, and the name doesn't yet
			before := desk.net.roster
			var now *network.Roster
			var names map[string]string
			waitAll(t, "the roster with it in the copy here", func() bool {
				r, err := desk.net.m.Roster()
				must(t, err)
				now, names = r, desk.net.m.Names()
				_, in := r.Device(device)
				return in && names[device] != ""
			}, srv, third)
			if desk.net.roster != before {
				t.Fatal("it was told already, so this shows nothing")
			}
			delete(names, device)
			desk.netKnows(now, names)
			if in(desk) != 0 || len(desk.net.unnamed) == 0 {
				t.Fatalf("it didn't wait for the name: %+v", desk.st.Notices)
			}
			end(desk)
			endKakel(t, desk)

			desk = startAgain(t, desk)
			waitAll(t, "the news of it", func() bool { return in(desk) > 0 }, srv, desk)
			moment(t, time.Second, srv, desk)
			if in(desk) != 1 {
				t.Errorf("it said %+v", desk.st.Notices)
			}
			noIDs(t, desk)
			endKakel(t, desk)
			desk = startAgain(t, desk)
			moment(t, time.Second, srv, desk)
			if in(desk) != 0 {
				t.Errorf("told already, it said again %+v", desk.st.Notices)
			}
		})
	}
}

// A kakel with no name that connects and is gone before nameWait is over was here, and the user is told: it only has
// to give no name and be quick to go unseen.
func TestAQuickVisitWithNoNameIsTold(t *testing.T) {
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

// News of the network comes in the order it happened, whoever has a name.
func TestNewsComesInOrder(t *testing.T) {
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

// A computer let in that calls itself what one of the user's is called is told apart in the notice.
func TestALookalikeLetInIsToldApart(t *testing.T) {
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
