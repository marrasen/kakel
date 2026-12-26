package app

import (
	"bytes"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
)

// What the recovery sheet signs while others change the network: what the
// user's other computers do then, and the one that came in meanwhile.

// sheetFor opens a's question that removes the kakel dev, with the sheet's
// list in it.
func sheetFor(t *testing.T, a *app, dev string, all ...*app) Ask {
	t.Helper()
	d, _ := a.net.roster.Device(dev)
	rm := &removal{m: a.net.m, d: d, name: a.netKakelName(d), opened: a.net.roster}
	a.removalAsk(rm)
	a.removalSheet(rm, "Why.")
	return sheetListed(t, a, all...)
}

// bodySays reports whether a notice of a's has s in its text.
func bodySays(a *app, s string) bool {
	return slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return strings.Contains(n.Body, s) })
}

// turnsNames turns the phones' names on or off: a small change of anybody's.
func turnsNames(r *network.Roster) { r.PhoneNames = !r.PhoneNames }

// A thief's computer has a window on the server, and changes the network while
// the user reads the list. The server follows the sheet at once all the same,
// closes the window, and opens no other.
func TestAServerFollowsTheSheetPastAChangeMeanwhile(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	srv := netApp(t)
	dir := testhome.Dir(t)
	book, err := remote.LoadBook(filepath.Join(dir, "servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	lap.book = book
	srv.serving.hostKey, srv.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	srv.out = &bytes.Buffer{}
	t.Cleanup(func() { _ = srv.stopServing() })
	l := netLaptop{of: desk, m: desk.net.m, admin: adminOf(t, desk)}
	l.joined(t, srv, network.RoleServer, desk, lap)
	if err := srv.serveNetworkOnly(); err != nil {
		t.Fatal(err)
	}
	all := []*app{desk, lap, srv}
	sid := srv.net.info.Device
	id := machines.NetID(sid)
	waitAll(t, "all in", func() bool {
		d, ok := device(lap, "server")
		return sameAll(all...) && ok && d.Online && srv.netAllowed().Len() >= 2
	}, all...)
	lap.handle(OpenKakel{Device: sid})
	waitAll(t, "the window", func() bool { return lap.machines.Get(id).Window != nil && len(srv.serving.clients) > 0 }, all...)
	thief := lap.net.info.Device
	q := sheetFor(t, desk, thief, lap, srv)
	for range 3 {
		thiefPushes(t, lap, adminOf(t, lap), turnsNames)
		waitAll(t, "the change", func() bool { return sameAll(all...) }, all...)
	}
	desk.handle(asIs(q, desk.st.Network.Code, nil, nil))
	isOut(t, thief, desk)
	waitAll(t, "the server to follow", func() bool {
		return sameRoster(desk, srv) && srv.netAllowed().Len() == 1 && len(srv.serving.clients) == 0 && lap.machines.Get(id).Window == nil
	}, all...)
	var done bool
	if err := lap.openThen(id, Placement{}, func(string, error) { done = true }); err == nil {
		waitAll(t, "the answer", func() bool { return done }, all...)
	}
	if len(srv.serving.clients) > 0 {
		t.Error("the server has a window of a computer that was removed")
	}
	// The user's next change is an ordinary one.
	thiefPushes(t, desk, adminOf(t, desk), turnsNames)
	waitAll(t, "the next change", func() bool { return sameRoster(desk, srv) }, desk, srv)
	if srv.net.split != nil || desk.net.split != nil {
		t.Error("the network is said to have gone two ways")
	}
}

// A computer let in while the list was read isn't in it, so the sheet takes it
// out. It is told, with its thief's kakel on or off, and comes back with a new
// invite.
func TestOneLetInWhileTheListWasReadIsToldAndComesBack(t *testing.T) {
	for _, role := range []network.Role{network.RoleAdmin, network.RoleServer} {
		t.Run(string(role), func(t *testing.T) {
			desk, lap, _ := hubAndLaptop(t)
			late := netApp(t)
			t.Cleanup(late.hubClose)
			l := netLaptop{of: desk, m: desk.net.m, admin: adminOf(t, desk)}
			thief := lap.net.info.Device
			q := sheetFor(t, desk, thief, lap)
			l.joined(t, late, role, desk, lap)
			waitAll(t, "its name", func() bool { return desk.net.names[late.net.info.Device] != "" }, desk, lap, late)
			if role == network.RoleServer {
				lap.net.stop()
			}
			desk.handle(asIs(q, desk.st.Network.Code, nil, nil))
			isOut(t, thief, desk)
			waitAll(t, "the dropped one to hear", func() bool { return late.net.m == nil && !late.net.leaving }, desk, late)
			if n := lastSaid(late, "was removed from Home"); !strings.Contains(n.Body, "join with a new invite") {
				t.Errorf("it is told %+v", n)
			}
			if s := "was let in while you were looking. Invite it again."; !bodySays(desk, s) {
				t.Errorf("the desktop doesn't say that one %s: %+v", s, desk.st.Notices)
			}
			inv := l.invite(t, role)
			late.handle(NetworkJoin{Invite: inv.Link})
			waitAll(t, "the join", func() bool { return late.st.Network.Joining }, desk, late)
			e, ok, err := l.enrolment(t.Context(), inv.Invite.ID())
			if err != nil || !ok {
				t.Fatal(ok, err)
			}
			if err := l.approve(t.Context(), e); err != nil {
				t.Fatal(err)
			}
			waitAll(t, "it back in", func() bool { return late.st.Network.In && sameAll(desk, late) }, desk, late)
		})
	}
}

// A thief points the address that the user's phones open at its own computer.
// That is told and logged with who did it, and the list has a row for it as it
// is, and one to put it back. Ticked, it is back. An address that a good laptop
// adds meanwhile is said to be gone.
func TestAnAddressForPhonesIsShownAndTold(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	good, box := netApp(t), netApp(t)
	t.Cleanup(good.hubClose)
	l := netLaptop{of: desk, m: desk.net.m, admin: adminOf(t, desk)}
	l.joined(t, good, network.RoleAdmin, desk, lap)
	l.joined(t, box, network.RoleServer, desk, lap, good)
	all := []*app{desk, lap, good, box}
	waitAll(t, "all", func() bool { return sameAll(all...) && len(desk.net.names) >= 4 && len(good.net.names) >= 4 }, all...)
	via, server, thief := desk.net.roster.Relays[0].WireGuard.Key, box.net.info.Device, lap.net.info.Device
	addr := func(dev, at string) network.PhoneAddr {
		return network.PhoneAddr{Addr: netip.MustParseAddrPort(at), Device: dev, Port: "T3 Code", Via: [][]byte{via}}
	}
	logged := logInto(t)
	said := func(a *app, title, body string) {
		t.Helper()
		var n Notice
		waitAll(t, title, func() bool { n = lastSaid(a, title); return n.ID != 0 }, all...)
		if !strings.Contains(n.Body, body) {
			t.Errorf("%q says %q, without %q", n.Title, n.Body, body)
		}
		if !strings.Contains(logged.String(), n.Title) {
			t.Errorf("%q isn't in the log", n.Title)
		}
	}
	thiefPushes(t, desk, adminOf(t, desk), func(r *network.Roster) { r.PhoneAddrs = []network.PhoneAddr{addr(server, "10.98.99.2:3773")} })
	said(good, "Phones reach T3 Code of "+good.kakelCalled(server)+" at 10.98.99.2:3773 now", "Signed by "+good.kakelCalled(desk.net.info.Device))
	waitAll(t, "all", func() bool { return sameAll(all...) }, all...)
	thiefPushes(t, lap, adminOf(t, lap), func(r *network.Roster) {
		r.PhoneAddrs, r.PhoneNames = []network.PhoneAddr{addr(thief, "10.98.99.2:3773")}, true
	})
	said(desk, "A phone address changed", "10.98.99.2:3773 goes to T3 Code of "+desk.kakelCalled(thief)+", and went to T3 Code of "+desk.kakelCalled(server)+". Signed by "+desk.kakelCalled(thief))
	said(desk, "by name now", "Signed by "+desk.kakelCalled(thief))
	q := sheetFor(t, desk, thief, all...)
	var is, was, names AskRow
	for _, r := range q.Later.Rows {
		switch {
		case strings.HasPrefix(r.Label, "T3 Code of") && r.Ticked:
			is = r
		case strings.HasPrefix(r.Label, "T3 Code of"):
			was = r
		case strings.HasPrefix(r.Label, "Names for"):
			names = r
		}
	}
	if is.With != thief || !strings.Contains(is.Detail, "Changed by") {
		t.Errorf("the address, as it is, has the row %+v", is)
	}
	if was.ID == "" || !strings.Contains(was.Label, desk.kakelCalled(server)) || !strings.Contains(was.Detail, "Tick to put it back") {
		t.Errorf("the address, as it was, has the row %+v", was)
	}
	if !names.Ticked || !strings.Contains(names.Detail, "Turned on by") {
		t.Errorf("the names have the row %+v", names)
	}
	waitAll(t, "the good one to hear of the thief's", func() bool { return sameAll(all...) }, all...)
	thiefPushes(t, good, adminOf(t, good), func(r *network.Roster) { r.PhoneAddrs = append(r.PhoneAddrs, addr(server, "10.98.99.3:22")) })
	waitAll(t, "the good one's", func() bool { return sameAll(all...) }, all...)
	desk.handle(asIs(q, desk.st.Network.Code, []string{is.ID, names.ID}, []string{was.ID}))
	isOut(t, thief, desk)
	waitAll(t, "the others to follow", func() bool { return sameAll(desk, good, box) }, desk, good, box)
	r := desk.net.roster
	if len(r.PhoneAddrs) != 1 || r.PhoneAddrs[0].Device != server || r.PhoneNames {
		t.Errorf("the phones have %+v, by name %v", r.PhoneAddrs, r.PhoneNames)
	}
	if s := "10.98.99.3:22, for phones, was added while you were looking. Add it again in Settings › Network."; !bodySays(desk, s) || !strings.Contains(logged.String(), s) {
		t.Errorf("the desktop doesn't say %q: %+v", s, desk.st.Notices)
	}
}

// A thief takes off a server that is on, which hears so and drops its keys. It
// can't be put back then, only invited, so the list offers no tick that would
// leave a line of nobody's. One that was off is put back.
func TestOneThatHeardItsRemovalIsNotPutBack(t *testing.T) {
	for _, on := range []bool{true, false} {
		desk, lap, _ := hubAndLaptop(t)
		box := netApp(t)
		l := netLaptop{of: desk, m: desk.net.m, admin: adminOf(t, desk)}
		l.joined(t, box, network.RoleServer, desk, lap)
		all := []*app{desk, lap, box}
		server, thief := box.net.info.Device, lap.net.info.Device
		waitAll(t, "all", func() bool { return sameAll(all...) && len(desk.net.names) >= 3 && desk.net.online[server] }, all...)
		if !on {
			box.net.stop()
			waitAll(t, "it to be off", func() bool { return !desk.net.online[server] }, desk, lap)
		}
		thiefPushes(t, lap, adminOf(t, lap), func(r *network.Roster) { r.Drop(server) })
		waitAll(t, "the desktop to hear", func() bool { _, in := desk.net.roster.Device(server); return !in && (!on || box.net.m == nil) }, all...)
		q := sheetFor(t, desk, thief, lap)
		if r := q.row(server); r.ID == "" || r.Fixed != on || r.Ticked || strings.Contains(r.Detail, "It needs a new invite to come back") != on {
			t.Fatalf("on %v: its row is %+v", on, r)
		}
		desk.handle(asIs(q, desk.st.Network.Code, nil, []string{server}))
		isOut(t, thief, desk)
		if _, in := desk.net.roster.Device(server); in == on {
			t.Errorf("on %v: it is in the network: %v", on, in)
		}
		if !on {
			woke := wokenUp(t, box)
			waitAll(t, "it in again", func() bool { return woke.net.m != nil && sameAll(desk, woke) }, desk, woke)
		}
	}
}

// With every hub gone, and nobody to tell it anything, a computer can still
// leave its network, and is free to join again.
func TestAComputerLeavesItsNetworkWithNobodyThere(t *testing.T) {
	l := startNetLaptop(t)
	a := netApp(t)
	l.joined(t, a, network.RoleAdmin)
	item := a.net.info.AdminItem
	_ = l.srv.Close()
	a.handle(NetworkLeave{})
	if len(a.st.Asks) != 1 {
		t.Fatalf("it asks %+v", a.st.Asks)
	}
	q := a.st.Asks[0]
	if q.Title != "Leave Home?" || q.Yes != "Leave" || !q.Danger || !strings.Contains(q.Text, "copy of Home and its keys") || !strings.Contains(q.Text, "remove it there too") {
		t.Errorf("it asks %+v", q)
	}
	a.handle(AskAnswered{ID: q.ID})
	if a.net.m == nil {
		t.Fatal("it left after Cancel")
	}
	a.handle(NetworkLeave{})
	m := a.net.m
	a.handle(AskAnswered{ID: a.st.Asks[0].ID, Yes: true})
	waitFor(t, a, "it out", func() bool { return a.net.m == nil && !a.st.Network.In && !a.st.Network.Joining })
	// The notice comes last, once the copy is gone and the keys after it.
	waitFor(t, a, "it to say so", func() bool { return lastSaid(a, "Left Home").Title != "" })
	if _, err := m.Roster(); err == nil {
		t.Error("its copy of the network is still there")
	}
	if v, err := a.vault(); err != nil {
		t.Error(err)
	} else if _, err := v.Secret(item); err == nil {
		t.Error("its admin key is still in the secrets")
	}
	if n := lastSaid(a, "Left Home"); n.Kind != NoticeWorked {
		t.Errorf("it says %+v", n)
	}
	// In another network now.
	other := startNetLaptop(t)
	inv := other.invite(t, network.RoleServer)
	a.handle(NetworkJoin{Invite: inv.Link})
	waitFor(t, a, "the join", func() bool { return a.st.Network.Joining })
}

// A relay that turns this computer away has nothing to show for it, as one of
// an older release: the words say what to do.
func TestARelayThatRefusesSaysToLeave(t *testing.T) {
	a := netApp(t)
	a.net.relays = map[string]*netRelayHere{"x": {refused: true}}
	if s, tone := a.netSyncWords(); tone != "problem" || !strings.Contains(s, "leave the network") {
		t.Errorf("it says %q, %s", s, tone)
	}
	a.net.relays["y"] = &netRelayHere{reached: true, synced: true}
	if s, _ := a.netSyncWords(); s != "Synced" {
		t.Errorf("with another reached it says %q", s)
	}
}

// Every kind of news has words, in a notice and once the sheet undid it.
func TestEveryKindOfNewsHasWords(t *testing.T) {
	a := netApp(t)
	a.net.info.Name = "Home"
	addr := []network.PhoneAddr{{Addr: netip.MustParseAddrPort("10.98.99.2:80"), Port: "Web", Device: "dev"}}
	titles := map[string]netmember.NewsKind{}
	for kind := netmember.NewsHub; kind <= netmember.NewsKakelHubOff; kind++ {
		n := netmember.News{Kind: kind, Device: network.Device{ID: "dev", Role: network.RoleServer}, Was: "old", Phones: []string{"phone"}, Addrs: addr, AddrsWas: addr,
			Hub: network.Relay{Address: "relay.example:1"}, Old: network.Relay{Address: "relay.example:2"}}
		title, body := a.newsWords(n)
		if title == "" || !strings.HasSuffix(body, ".") {
			t.Errorf("kind %d is told as %q, %q", kind, title, body)
		}
		if was, twice := titles[title]; twice {
			t.Errorf("kinds %d and %d are both told as %q", was, kind, title)
		}
		titles[title] = kind
		lost, before := a.lostWord(n), n
		before.Before = true
		if !strings.Contains(lost, "while you were looking") {
			t.Errorf("kind %d is undone as %q", kind, lost)
		}
		if s := a.lostWord(before); strings.Contains(s, "while you were looking") || s == "" {
			t.Errorf("kind %d, done before the list was shown, is undone as %q", kind, s)
		}
	}
	if !slices.Contains([]int{int(netmember.NewsKakelHubOff) + 1}, len(titles)) {
		t.Errorf("%d kinds are told", len(titles))
	}
}
