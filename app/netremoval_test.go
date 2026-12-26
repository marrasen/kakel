package app

import (
	"crypto/ed25519"
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/serve"
)

// removing is the question a has open about removing a kakel, zero for none.
func removing(a *app) Ask {
	for _, q := range a.st.Asks {
		if q.Stays {
			return q
		}
	}
	return Ask{}
}

// removeClick clicks Remove from network… on device and waits for the
// question.
func removeClick(t *testing.T, a *app, device string) Ask {
	t.Helper()
	a.handle(NetworkRemove{Device: device})
	waitFor(t, a, "the question", func() bool { return removing(a).ID != 0 })
	return removing(a)
}

// part is the part of q that is open.
func (q Ask) part() AskPart {
	if q.Later.Open {
		return q.Later
	}
	return q.List
}

// asIs is a yes to q as it stands, the sheet's code in typed, with the rows
// off unticked and the rows on ticked.
func asIs(q Ask, typed string, off, on []string) AskAnswered {
	out := AskAnswered{ID: q.ID, Yes: true, Later: typed, Rows: on}
	for _, r := range q.part().Rows {
		if r.Ticked && !slices.Contains(off, r.ID) {
			out.Rows = append(out.Rows, r.ID)
		}
	}
	for _, on := range q.Ticked {
		out.Answers = append(out.Answers, map[bool]string{true: "yes"}[on])
	}
	return out
}

// row is the row id of the part of q that is open, zero for none.
func (q Ask) row(id string) AskRow {
	for _, r := range q.part().Rows {
		if r.ID == id {
			return r
		}
	}
	return AskRow{}
}

// sheetListed waits for the list the sheet signs in a's question.
func sheetListed(t *testing.T, a *app, all ...*app) Ask {
	t.Helper()
	waitAll(t, "the list for the sheet", func() bool {
		q := removing(a)
		return q.Later.Open && !q.Later.Wait && len(q.Later.Rows) > 0 && q.Busy == ""
	}, append(all, a)...)
	return removing(a)
}

// isOut waits until device is out of the rosters of all, and the question is
// gone.
func isOut(t *testing.T, device string, all ...*app) {
	t.Helper()
	waitAll(t, "the computer to be gone", func() bool {
		for _, a := range all {
			if a.net.roster == nil {
				return false
			}
			if _, in := a.net.roster.Device(device); in || a.net.busy != "" || removing(a).ID != 0 {
				return false
			}
		}
		return true
	}, all...)
}

// thiefPushes has the hub of a's network take the version edit makes of a's
// roster, signed with key, as whoever has a stolen computer can.
func thiefPushes(t *testing.T, a *app, key ed25519.PrivateKey, edit func(*network.Roster)) {
	t.Helper()
	was := a.net.roster
	n := was.Next()
	edit(&n)
	sr, _, err := network.Sign(n, key)
	if err != nil {
		t.Fatal(err)
	}
	c := a.net.m.ClientOf(was.Relays[0])
	defer c.Close()
	if _, err := c.PushRosters(t.Context(), relay.RosterPush{Base: was.Version, Rosters: []network.SignedRoster{sr}}); err != nil {
		t.Fatal(err)
	}
}

// letsIn adds a laptop of the thief's own to r, and is its line.
func letsIn(t *testing.T, r *network.Roster) network.Device {
	t.Helper()
	k, err := netmember.NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	d := k.Line(network.RoleAdmin)
	d.Admin = pub
	r.Devices, r.Admins = append(r.Devices, d), append(r.Admins, pub)
	return d
}

// deadServerHub is a desktop whose network has a second hub on a server that
// died.
func deadServerHub(t *testing.T) (d *app, dev string) {
	t.Helper()
	d, _ = hubApp(t)
	s, out := serveHubApp(t)
	d.handle(NetworkRelayAdd{Relay: hubLineIn.FindString(out.String())})
	answerHubLine(t, d, s, out, true)
	waitFor(t, d, "the hub added", func() bool { return d.net.relaysAdded == 1 })
	waitFor(t, s, "the server in the network", func() bool { return s.net.m != nil && s.net.m.Joined() })
	dev = s.net.m.Info.Device
	s.hubClose()
	s.net.stop()
	waitFor(t, d, "the server known", func() bool {
		_, in := d.net.roster.Device(dev)
		return in && d.net.busy == "" && len(d.net.roster.Relays) == 2
	})
	return d, dev
}

// A server that ran a hub and is dead goes from the one question: the admin
// key can't do it, so the field for the recovery sheet opens, and with it the
// server goes, and its hub too.
func TestADeadServerThatRanAHubIsRemovedWithTheSheet(t *testing.T) {
	d, dev := deadServerHub(t)
	q := removeClick(t, d, dev)
	if q.Later.Open {
		t.Errorf("the sheet is asked for before the admin key was tried: %+v", q)
	}
	d.handle(AskAnswered{ID: q.ID, Yes: true})
	if removing(d).Busy == "" {
		t.Error("it doesn't say that it removes")
	}
	now := sheetListed(t, d)
	// Nobody has to work against the user for a dead server to say no yes.
	if now.ID != q.ID || now.Problem == "" || strings.Contains(now.Later.Text, "Somebody may be working") {
		t.Errorf("it asks %+v", now)
	}
	if r := now.row(dev); !r.Fixed || r.Ticked || !strings.Contains(r.Detail, "Removed") {
		t.Errorf("the server's row is %+v", r)
	}
	// Something else pasted is said to be no sheet, and may be corrected.
	d.handle(asIs(now, "not a sheet", nil, nil))
	if p := removing(d).Problem; !strings.Contains(p, "no recovery code") {
		t.Errorf("of no sheet it says %q", p)
	}
	d.handle(asIs(removing(d), "Recovery code: "+d.st.Network.Code, nil, nil))
	isOut(t, dev, d)
	if n := len(d.net.roster.Relays); n != 1 {
		t.Errorf("%d hubs are left", n)
	}
	if d.st.Network.Sheet == nil {
		t.Error("the new sheet isn't shown")
	}
}

// A question closed while the removal runs comes back when the admin key
// didn't do it: no removal ends with nothing to do.
func TestAClosedQuestionComesBackWithTheSheet(t *testing.T) {
	d, dev := deadServerHub(t)
	q := removeClick(t, d, dev)
	d.handle(AskAnswered{ID: q.ID, Yes: true})
	d.handle(AskAnswered{ID: q.ID})
	if removing(d).ID != 0 {
		t.Fatal("Cancel left it open")
	}
	d.handle(asIs(sheetListed(t, d), d.st.Network.Code, nil, nil))
	isOut(t, dev, d)
}

// A stolen laptop let in a laptop of its own. Removing it offers that one
// too, with when it came, unticked, at the top of the question. Ticked, both go
// with the admin key, and the notice names both.
func TestWhatAStolenLaptopLetInIsOffered(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	thief := lap.net.info.Device
	var own network.Device
	thiefPushes(t, lap, adminOf(t, lap), func(r *network.Roster) { own = letsIn(t, r) })
	waitAll(t, "the desktop to hear", func() bool { _, in := desk.net.roster.Device(own.ID); return in }, desk, lap)
	q := removeClick(t, desk, thief)
	if r := q.row(own.ID); !q.List.Open || len(q.List.Rows) != 1 || r.Ticked || !strings.Contains(r.Detail, "Let in at ") {
		t.Fatalf("it offers %+v", q.List)
	}
	desk.handle(asIs(q, "", nil, []string{own.ID}))
	isOut(t, thief, desk)
	if _, in := desk.net.roster.Device(own.ID); in {
		t.Error("the laptop it let in is still there")
	}
	n := saidAs(desk, "Removed ")
	for _, id := range []string{thief, own.ID} {
		if name := desk.kakelCalled(id); !strings.Contains(n.Title, name) || !strings.Contains(n.Body, name) {
			t.Errorf("the notice doesn't name %s: %+v", name, n)
		}
	}
}

// What somebody with the admin key of a stolen laptop does is told on the
// other computers, each with who signed it: a phone taken off, and another
// laptop let in.
func TestWhatAThiefDoesIsTold(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	phone := network.Phone{ID: network.NewID(), WireGuard: slices.Repeat([]byte{9}, 32), Addr: netip.MustParseAddr("10.98.98.9")}
	told := func(what, title string) {
		t.Helper()
		waitAll(t, what, func() bool {
			return slices.ContainsFunc(desk.st.Notices, func(n Notice) bool {
				return strings.Contains(n.Title, title) && strings.Contains(n.Body, "If that wasn't you, somebody has")
			}) && sameRoster(desk, lap)
		}, desk, lap)
	}
	n := len(desk.st.Notices)
	thiefPushes(t, lap, adminOf(t, desk), func(r *network.Roster) { r.Phones = append(r.Phones, phone) })
	waitAll(t, "the phone", func() bool { return len(desk.net.roster.Phones) == 1 && sameRoster(desk, lap) }, desk, lap)
	if len(desk.st.Notices) != n {
		t.Errorf("it tells the user of their own doing: %+v", desk.st.Notices[n:])
	}
	key := adminOf(t, lap)
	thiefPushes(t, lap, key, func(r *network.Roster) { r.Phones[0].WireGuard = slices.Repeat([]byte{8}, 32) })
	told("new codes", "New codes for")
	thiefPushes(t, lap, key, func(r *network.Roster) { r.Phones = nil })
	told("the phone off", "is no longer in")
	thiefPushes(t, lap, key, func(r *network.Roster) { letsIn(t, r) })
	told("a laptop let in", "was let into")
}

// However much is done for the phones, only so many notices come, and then one
// that says there is more. That is an ordinary evening of setting phones up, so
// nobody is accused of anything. All of it is in the log, and somebody let in
// meanwhile is still said.
func TestAnEveningOfPhonesAccusesNobody(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	desk.notify("The last before", "", "")
	last := func() Notice { return desk.st.Notices[len(desk.st.Notices)-1] }
	from, logged, dev := last().ID, logInto(t), lap.net.info.Device
	desk.net.news = newsCount{}
	for range 40 {
		desk.tellNews("Phone was taken off", "Its tunnels stopped.", netmember.News{Kind: netmember.NewsPhonesOff, By: dev}, true)
	}
	if n := last().ID - from; n != newsMost+1 || last().Title != "More changes for phones" || last().Kind == NoticeFailed {
		t.Errorf("%d notices, the last %+v", n, last())
	}
	if c := strings.Count(logged.String(), "Phone was taken off"); c != 40 {
		t.Errorf("%d of 40 are in the log", c)
	}
	desk.tellNews("Somebody was let in", "", netmember.News{Kind: netmember.NewsLetIn, By: dev}, true)
	if last().Title != "Somebody was let in" {
		t.Errorf("the phones hid who was let in: %+v", last())
	}
}

// A computer that changes the network without end is said to, once. One that
// was away and hears of as many at once is told of no such thing.
func TestChangesWithoutEndAreSaid(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	n := netmember.News{Kind: netmember.NewsLetIn, By: lap.net.info.Device}
	alarms := func() (c int) {
		for _, x := range desk.st.Notices {
			if strings.Contains(x.Title, "keeps changing") {
				c++
			}
		}
		return c
	}
	desk.net.news = newsCount{}
	for i := range 3 * newsFlood {
		desk.tellNews("Somebody was let in", "", n, i == 0)
	}
	if alarms() != 0 {
		t.Error("hearing of many at once is called a flood")
	}
	for range 2 * newsFlood {
		desk.tellNews("Somebody was let in", "", n, true)
		if alarms() > 0 && desk.net.news.by[n.By] < newsFlood {
			t.Fatal("said too soon")
		}
	}
	if desk.net.news.by[n.By] < newsFlood {
		t.Fatal("not counted")
	}
}

// The computer that runs the hub replaces its keys. The others say so, by its
// name, and not that an unknown key did something to the hub.
func TestNewKeysOfTheHubsComputerAreToldByItsName(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	waitAll(t, "names", func() bool { return len(lap.net.names) >= 2 }, desk, lap)
	old, n := desk.net.info.Device, len(lap.st.Notices)
	desk.handle(NetworkReplaceKeys{})
	waitAll(t, "a question", func() bool { return len(desk.st.Asks) > 0 }, desk, lap)
	desk.handle(AskAnswered{ID: desk.st.Asks[0].ID, Yes: true})
	waitAll(t, "the keys replaced", func() bool {
		return desk.net.busy == "" && desk.net.info.Device != old && reaches(desk, lap) && len(lap.st.Notices) > n
	}, desk, lap)
	// Both run on this computer, and so have one name: the key is said too.
	name, got := lap.kakelTold(desk.net.info.Device), lap.st.Notices[n:]
	if len(got) != 1 || got[0].Title != name+" has new keys" || !strings.Contains(got[0].Body, "Signed by "+name) {
		t.Errorf("the laptop says %+v", got)
	}
}

// The parts of a side of a fork are taken in the order another kakel handed
// them over, though each behind its request: one that came before the one it
// follows would be dropped.
func TestWhatIsHandedOverInPartsIsTakenInOrder(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	waitAll(t, "the same roster", func() bool { return sameRoster(desk, lap) }, desk, lap)
	key, p := adminOf(t, desk), desk.netPeer()
	r, parts := desk.net.roster, []json.RawMessage{}
	for range 12 {
		sr, next, err := network.Sign(r.Next(), key)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal([]network.SignedRoster{sr})
		if err != nil {
			t.Fatal(err)
		}
		r, parts = next, append(parts, raw)
	}
	for _, raw := range parts {
		if err := p.Heard(serve.NetHello{Network: r.Network, Roster: r.Version, Rosters: raw}); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, desk, "the last part", func() bool { return desk.net.roster.Version == r.Version })
}
