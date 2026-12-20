package app

import (
	"maps"
	"slices"
	"strings"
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
// had.
func forgetName(a *app, device string) (names map[string]string) {
	names = maps.Clone(a.net.names)
	without := maps.Clone(names)
	delete(without, device)
	delete(a.net.gone, device)
	a.netKnows(a.net.roster, without)
	delete(a.net.gone, device)
	return names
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
	srv.netKnows(srv.net.roster, names)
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
	srv.netKnows(srv.net.roster, names)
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
	if want := desk.net.names[third.net.info.Device]; want == "" || !titled(desk, want+in) {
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
	desk.netKnows(desk.net.roster, names)
	if !titled(desk, "robin-server"+in) {
		t.Errorf("the name came, and the notices are %+v", desk.st.Notices)
	}
}

// The name the user gave a kakel here, as its card has it, goes before the one it gave itself.
func TestTheNameOnTheCardIsTheOneSaid(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	admin := NetDevice{ID: desk.net.info.Device, Name: srv.kakelCalled(desk.net.info.Device)}
	srv.netsh.here.Kakels = map[string]hereKakel{admin.ID: {Name: "The big one"}}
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
