package app

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"log"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// sameAll reports whether all hold one roster.
func sameAll(all ...*app) bool {
	return !slices.ContainsFunc(all[1:], func(a *app) bool { return !sameRoster(all[0], a) })
}

// An old laptop let in the office computer and the server long ago. Removed
// from a laptop that joined after them, where all came at once, they are
// offered with no date, unticked, and a plain Remove takes the old one alone.
func TestANewLaptopRemovesTheOldOneAlone(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	old := netLaptop{of: lap, m: lap.net.m, admin: adminOf(t, lap)}
	office, box, fresh := netApp(t), netApp(t), netApp(t)
	t.Cleanup(office.hubClose)
	t.Cleanup(fresh.hubClose)
	old.joined(t, office, network.RoleAdmin, desk, lap)
	old.joined(t, box, network.RoleServer, desk, lap, office)
	all := []*app{desk, lap, office, box}
	waitAll(t, "all", func() bool { return sameAll(all...) }, all...)
	netLaptop{of: desk, m: desk.net.m, admin: adminOf(t, desk)}.joined(t, fresh, network.RoleAdmin, all...)
	all = append(all, fresh)
	waitAll(t, "all five", func() bool { return sameAll(all...) && len(fresh.net.names) >= 5 }, all...)
	dev := lap.net.info.Device
	q := removeClick(t, fresh, dev)
	if !q.List.Open || len(q.List.Rows) != 2 {
		t.Fatalf("it offers %+v", q.List)
	}
	for _, r := range q.List.Rows {
		if r.Ticked || r.Detail != "" {
			t.Errorf("a row says %+v", r)
		}
	}
	fresh.handle(asIs(q, "", nil, nil))
	waitAll(t, "it to be gone", func() bool { _, in := fresh.net.roster.Device(dev); return !in && fresh.net.busy == "" }, all...)
	for _, a := range []*app{desk, office, box} {
		if _, in := fresh.net.roster.Device(a.net.info.Device); !in {
			t.Errorf("%s went with it", fresh.kakelCalled(a.net.info.Device))
		}
	}
}

// A lost laptop let in a server that runs a hub. Ticked, the server's hub
// wants the sheet, and the list for it opens. Ticked to stay again, the demand
// is taken back, and the admin key removes the laptop alone.
func TestKeepingAServerTakesBackTheDemandForTheSheet(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	s, out := serveHubApp(t)
	lap.handle(NetworkRelayAdd{Relay: hubLineIn.FindString(out.String())})
	waitAll(t, "the hub's question", func() bool { return len(lap.st.Asks) > 0 }, desk, lap, s)
	answerHubLine(t, lap, s, out, true)
	waitAll(t, "the server in", func() bool {
		return s.net.m != nil && s.net.info.Joining == nil && desk.net.roster != nil && len(desk.net.roster.Relays) == 2 && sameRoster(desk, lap) && lap.net.busy == ""
	}, desk, lap, s)
	dev, server := lap.net.info.Device, s.net.m.Info.Device
	lap.net.stop()
	q := removeClick(t, desk, dev)
	if r := q.row(server); r.ID == "" || r.Ticked || q.Later.Open {
		t.Fatalf("it opens with %+v", q)
	}
	desk.handle(AskAnswered{ID: q.ID, Ticking: true, Rows: []string{server}})
	q = sheetListed(t, desk, s)
	if q.List.Open || q.row(server).Ticked || q.row(dev).Ticked || !q.row(desk.net.info.Device).Fixed {
		t.Fatalf("the list for the sheet is %+v", q.Later)
	}
	keeps := append(asIs(q, "", nil, nil).Rows, server)
	for _, r := range q.Later.Rows {
		if r.With == server {
			keeps = append(keeps, r.ID)
		}
	}
	desk.handle(AskAnswered{ID: q.ID, Ticking: true, Rows: keeps})
	q = removing(desk)
	if q.Later.Open || !q.List.Open || q.row(server).Ticked {
		t.Fatalf("kept again, it asks %+v", q)
	}
	desk.handle(asIs(q, "", nil, nil))
	isOut(t, dev, desk)
	if _, in := desk.net.roster.Device(server); !in || len(desk.net.roster.Relays) != 2 {
		t.Error("the server, or its hub, went too")
	}
}

// plantKey has the network of a hold an admin key that belongs to no
// computer, as one made before keys were tied may. No hub takes one from an
// admin key any more, so the recovery sheet's key signs it.
func plantKey(t *testing.T, a *app, all ...*app) ed25519.PrivateKey {
	t.Helper()
	pub, bare, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	code, err := network.ParseRecoveryCode(a.st.Network.Code)
	if err != nil {
		t.Fatal(err)
	}
	thiefPushes(t, a, code.AdminKey(), func(r *network.Roster) { r.Admins = append(r.Admins, pub) })
	waitAll(t, "the key in", func() bool { return a.net.roster.IsAdminKey(pub) }, append(all, a)...)
	return bare
}

// A thief with a bare admin key lets a computer in without pause. The
// question asks for the sheet, whose list has the key in a row, unticked, and
// what the key let in. The sheet removes the laptop at the first try, though
// the thief went on while the user read, and the network is the list.
func TestOneUseOfTheSheetBeatsABareAdminKey(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	logged := logInto(t)
	bare := plantKey(t, desk, lap)
	pub := bare.Public().(ed25519.PublicKey)
	waitAll(t, "the key to be told", func() bool {
		return strings.Contains(logged.String(), "an admin key that belongs to none of your computers")
	}, desk, lap)
	thief, m := lap.net.info.Device, lap.net.m
	lap.net.stop()
	ctx, cancel := context.WithCancel(t.Context())
	var took atomic.Int64
	done := make(chan struct{})
	go func() {
		defer close(done)
		c := m.ClientOf(desk.net.roster.Relays[0])
		defer c.Close()
		for ctx.Err() == nil {
			time.Sleep(50 * time.Millisecond)
			p, err := c.Rosters(ctx, 0)
			if err != nil || len(p.Rosters) == 0 {
				continue
			}
			raw := p.Rosters[len(p.Rosters)-1]
			sum := sha256.Sum256(raw.Data)
			cur, err := network.Trust(raw, sum[:])
			if err != nil {
				return
			}
			n := cur.Next()
			if k, err := netmember.NewKeys(); err == nil {
				n.Devices = append(n.Devices, k.Line(network.RoleServer))
			}
			if sr, _, err := network.Sign(n, bare); err == nil {
				if _, err := c.PushRosters(ctx, relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{sr}}); err == nil {
					took.Add(1)
				}
			}
		}
	}()
	defer func() { cancel(); <-done }()
	waitFor(t, desk, "the thief at work", func() bool { return took.Load() > 3 })
	removeClick(t, desk, thief)
	q := sheetListed(t, desk)
	at := slices.IndexFunc(q.Later.Rows, func(r AskRow) bool { return r.Label == "An unknown admin key" })
	if at < 0 || q.Later.Rows[at].Ticked || q.Later.Rows[0].ID != thief {
		t.Fatalf("the list is %+v", q.Later.Rows)
	}
	var strangers, want []string
	for _, r := range q.Later.Rows {
		switch {
		case strings.Contains(r.Detail, "Let in by an admin key that belongs to none of your computers"):
			strangers = append(strangers, r.ID)
		case r.Ticked && r.With == "":
			want = append(want, r.ID)
		}
	}
	if len(strangers) == 0 {
		t.Fatalf("none is marked: %+v", q.Later.Rows)
	}
	was := took.Load()
	waitFor(t, desk, "the thief to go on", func() bool { return took.Load() > was+3 })
	desk.handle(asIs(q, desk.st.Network.Code, strangers, nil))
	isOut(t, thief, desk)
	r := desk.net.roster
	for _, d := range r.Devices {
		if !slices.Contains(want, d.ID) {
			t.Errorf("%s is in, and wasn't kept", desk.kakelCalled(d.ID))
		}
	}
	if len(r.Devices) != 1 || r.IsAdminKey(pub) || len(r.Admins) != 1 {
		t.Errorf("after it: %d computers, %d admin keys, the bare one in: %v", len(r.Devices), len(r.Admins), r.IsAdminKey(pub))
	}
	if n := saidAs(desk, "Removed "); !strings.Contains(n.Body, "is undone") {
		t.Errorf("the notice says nothing of what the thief did meanwhile: %+v", n)
	}
}

// Two laptops are stolen, and go in one use of the sheet. A good computer let
// one in while the question was open: the notice says to invite it again.
func TestTwoStolenLaptopsGoInOneUseOfTheSheet(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	other, good := netApp(t), netApp(t)
	t.Cleanup(other.hubClose)
	t.Cleanup(good.hubClose)
	l := netLaptop{of: desk, m: desk.net.m, admin: adminOf(t, desk)}
	l.joined(t, other, network.RoleAdmin, desk, lap)
	l.joined(t, good, network.RoleAdmin, desk, lap, other)
	all := []*app{desk, lap, other, good}
	waitAll(t, "all", func() bool { return sameAll(all...) && len(desk.net.names) >= 4 }, all...)
	d, _ := desk.net.roster.Device(lap.net.info.Device)
	rm := &removal{m: desk.net.m, d: d, name: desk.netKakelName(d), opened: desk.net.roster}
	desk.removalAsk(rm)
	desk.removalSheet(rm, "Why.")
	q := sheetListed(t, desk, lap, other, good)
	var late network.Device
	thiefPushes(t, good, adminOf(t, good), func(r *network.Roster) { late = letsIn(t, r) })
	second := other.net.info.Device
	desk.handle(asIs(q, desk.st.Network.Code, []string{second}, nil))
	isOut(t, d.ID, desk)
	if _, in := desk.net.roster.Device(second); in || len(desk.net.roster.Devices) != 2 {
		t.Errorf("%d computers are left", len(desk.net.roster.Devices))
	}
	n := saidAs(desk, "Removed ")
	if !strings.Contains(n.Title, desk.netKakelName(d)) || !strings.Contains(n.Body, "was let in while you were looking. Invite it again.") ||
		!strings.Contains(strings.ToLower(n.Body), strings.ToLower(desk.kakelCalled(late.ID))) {
		t.Errorf("the notice says %+v", n)
	}
}

// A stolen laptop put settings in the network that no kakel knows. The list for
// the sheet says that they are left out, and the notice and the log say so too.
func TestTheSheetSaysThatItLeavesOutWhatItDoesNotKnow(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	d, _ := desk.net.roster.Device(lap.net.info.Device)
	thiefPushes(t, lap, adminOf(t, lap), func(r *network.Roster) { r.Unknown = []byte(`{"speed":1,"colour":2,"c":3,"d":4,"e":5}`) })
	waitAll(t, "the desktop to hear", func() bool { return len(desk.net.roster.Unknown) > 0 }, desk, lap)
	rm := &removal{m: desk.net.m, d: d, name: desk.netKakelName(d), opened: desk.net.roster}
	desk.removalAsk(rm)
	desk.removalSheet(rm, "Why.")
	q := sheetListed(t, desk, lap)
	const names = `: "c", "colour", "d", "e" and 1 more.`
	if want := "holds settings this version of kakel doesn't know. They are left out" + names; !strings.Contains(q.Later.Text, want) {
		t.Errorf("the list says %q, not %q", q.Later.Text, want)
	}
	logged, wasLog := &lockedBuf{}, log.Writer()
	log.SetOutput(logged)
	t.Cleanup(func() { log.SetOutput(wasLog) })
	desk.handle(asIs(q, desk.st.Network.Code, nil, nil))
	isOut(t, d.ID, desk)
	if len(desk.net.roster.Unknown) > 0 {
		t.Errorf("the roster has %s", desk.net.roster.Unknown)
	}
	want := "held settings this version of kakel doesn't know. They were left out" + names
	if n := saidAs(desk, "Removed "); !strings.Contains(n.Body, want) {
		t.Errorf("the notice says %+v", n)
	}
	if !strings.Contains(logged.String(), want) {
		t.Errorf("the log says %s", logged)
	}
}

// Whom a stolen laptop removed is in the list, not ticked, with who did it,
// and ticked it comes back with the sheet.
func TestWhomAThiefRemovedCanBePutBack(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	box := netApp(t)
	netLaptop{of: desk, m: desk.net.m, admin: adminOf(t, desk)}.joined(t, box, network.RoleServer, desk, lap)
	all := []*app{desk, lap, box}
	dev, server := lap.net.info.Device, box.net.info.Device
	// Online too, so that it is seen to go off.
	waitAll(t, "all", func() bool { return sameAll(all...) && len(desk.net.names) >= 3 && desk.net.online[server] }, all...)
	// It is off, so it hears nothing: one that does drops its keys.
	box.net.stop()
	waitAll(t, "it to be off", func() bool { return !desk.net.online[server] }, desk, lap)
	thiefPushes(t, lap, adminOf(t, lap), func(r *network.Roster) { r.Drop(server) })
	waitAll(t, "the desktop to hear", func() bool { _, in := desk.net.roster.Device(server); return !in }, desk, lap)
	d, _ := desk.net.roster.Device(dev)
	rm := &removal{m: desk.net.m, d: d, name: desk.netKakelName(d), opened: desk.net.roster}
	desk.removalAsk(rm)
	desk.removalSheet(rm, "Why.")
	q := sheetListed(t, desk, lap)
	if r := q.row(server); r.Ticked || r.Fixed || r.Head == "" || !strings.Contains(r.Detail, "Removed by "+desk.netKakelName(d)) ||
		!strings.Contains(r.Detail, "Leave it unticked if it was lost or stolen.") {
		t.Fatalf("its row is %+v", r)
	}
	desk.handle(asIs(q, desk.st.Network.Code, nil, []string{server}))
	isOut(t, dev, desk)
	if _, in := desk.net.roster.Device(server); !in {
		t.Error("it isn't back")
	}
	if n := saidAs(desk, "Removed "); !strings.Contains(n.Body, "Put back: ") {
		t.Errorf("the notice says %+v", n)
	}
}

// A laptop stolen, removed and joined again under its name has two rows: the
// one in the network now, and the one removed, and each says which it is.
func TestRowsOfTheSameNameAreToldApart(t *testing.T) {
	rows := []AskRow{{ID: "d2", Label: "robin-laptop, laptop or desktop"}, {ID: "d3", Label: "robin-desktop, laptop or desktop"},
		{ID: "d1", Label: "robin-laptop, laptop or desktop", Detail: "Removed by robin-desktop at 05:12."}, {ID: "d4", Label: "robin-cabin, server"}}
	tellApart(rows, 2, "")
	want := []string{"The robin-laptop in the network now.", "",
		"Not the robin-laptop in the network now. Removed by robin-desktop at 05:12.", ""}
	for i, r := range rows {
		if r.Detail != want[i] {
			t.Errorf("row %d says %q, want %q", i, r.Detail, want[i])
		}
	}
}

// As the stolen laptop is removed with the sheet, it is still in the network
// while the list is made: its row isn't called the one in the network now.
func TestTheRowOfTheOneBeingRemovedIsNotTheOneInTheNetwork(t *testing.T) {
	rows := []AskRow{{ID: "old", Label: "robin-laptop, laptop or desktop", Detail: "Removed from the network."},
		{ID: "new", Label: "robin-laptop, laptop or desktop"}}
	tellApart(rows, 2, "old")
	if rows[0].Detail != "Not the robin-laptop in the network now. Removed from the network." || rows[1].Detail != "The robin-laptop in the network now." {
		t.Errorf("the rows say %q and %q", rows[0].Detail, rows[1].Detail)
	}
	two := []AskRow{{ID: "a", Label: "robin-laptop, laptop or desktop"}, {ID: "b", Label: "robin-laptop, laptop or desktop"}}
	tellApart(two, 2, "")
	if two[0].Detail != "In the network now." || two[1].Detail != "In the network now." {
		t.Errorf("two in the network say %q and %q", two[0].Detail, two[1].Detail)
	}
}

// saidAs is a's newest notice whose title starts with start.
func saidAs(a *app, start string) Notice {
	for _, n := range slices.Backward(a.st.Notices) {
		if strings.HasPrefix(n.Title, start) {
			return n
		}
	}
	return Notice{}
}

// A day of another year is said with its year.
func TestADayOfAnotherYearHasItsYear(t *testing.T) {
	now := time.Date(2026, 1, 3, 12, 0, 0, 0, time.Local)
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{now.Add(-time.Hour), "11:00"},
		{now.AddDate(0, 0, -1), "2 January 12:00"},
		{now.AddDate(0, 0, -5), "29 December 2025"},
		{now.AddDate(-1, 0, 0), "3 January 2025"},
	} {
		if got := hubSinceWords(c.at, now); got != c.want {
			t.Errorf("%v is said as %q, not %q", c.at, got, c.want)
		}
	}
}

// A kakel whose name nobody knows is called the same in the list of
// computers, in the question that removes it, and in the news.
func TestANamelessKakelHasOneName(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	id := lap.net.info.Device
	delete(desk.net.names, id)
	delete(desk.net.gone, id)
	want := netmember.Nameless(id)
	desk.showNetwork()
	i := slices.IndexFunc(desk.st.Network.Devices, func(d NetDevice) bool { return d.ID == id })
	if i < 0 || desk.st.Network.Devices[i].Name != capital(want) {
		t.Errorf("the list has %+v, not %q", desk.st.Network.Devices, capital(want))
	}
	desk.handle(NetworkRemove{Device: id})
	if q := removing(desk); !strings.HasPrefix(q.Title, "Remove "+want+" from ") {
		t.Errorf("the question is %q", q.Title)
	}
}

// The laptop stolen and joined again under its name is the computer the sheet
// is used on (#577, 16). As sheetRows labels them, its row is its name and
// "(this computer)", with no role, and the removed one's its name and role:
// they are still told apart.
func TestARemovedTwinOfThisComputerIsToldApart(t *testing.T) {
	rows := []AskRow{{ID: "new", Label: "robin-laptop" + thisOne},
		{ID: "old", Label: "robin-laptop, " + roleWords(network.RoleAdmin), Detail: "Removed by robin-desktop at 05:12."},
		{ID: "cabin", Label: "robin-cabin, " + roleWords(network.RoleServer)}}
	tellApart(rows, 1, "")
	if rows[0].Detail != "The robin-laptop in the network now." ||
		rows[1].Detail != "Not the robin-laptop in the network now. Removed by robin-desktop at 05:12." || rows[2].Detail != "" {
		t.Errorf("the rows say %q, %q and %q", rows[0].Detail, rows[1].Detail, rows[2].Detail)
	}
}

// The same, through sheetRows: this computer, and a removed computer of its
// name, each say which it is.
func TestARemovedTwinOfThisComputerIsToldApartInTheList(t *testing.T) {
	a := netApp(t)
	me := a.net.info.Device
	name := a.kakelCalled(me)
	a.net.gone = map[string]string{"old": name}
	look := netmember.SheetLook{Top: &network.Roster{}, Rows: []netmember.SheetRow{
		{ID: me, Kind: netmember.SheetKakel, In: true, Keep: true, Fixed: true, Device: network.Device{ID: me, Role: network.RoleAdmin}},
		{ID: "old", Kind: netmember.SheetKakel, Device: network.Device{ID: "old", Role: network.RoleAdmin}}}}
	rows := a.sheetRows(look, "", time.Now())
	var this, old AskRow
	for _, r := range rows {
		switch r.ID {
		case me:
			this = r
		case "old":
			old = r
		}
	}
	if !strings.HasPrefix(this.Detail, "The "+name+" in the network now.") || !strings.HasPrefix(old.Detail, "Not the "+name+" in the network now.") {
		t.Errorf("this computer, %q, says %q; the removed one, %q, says %q", this.Label, this.Detail, old.Label, old.Detail)
	}
}
