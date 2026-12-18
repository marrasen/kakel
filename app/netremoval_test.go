package app

import (
	"crypto/ed25519"
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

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
	waitFor(t, d, "the field for the sheet", func() bool { return removing(d).Later.Open && removing(d).Busy == "" })
	now := removing(d)
	if now.ID != q.ID || now.Problem == "" || !strings.Contains(now.Later.Text, "Somebody may be working against this") {
		t.Errorf("it asks %+v", now)
	}
	// Something else pasted is said to be no sheet, and may be corrected.
	d.handle(AskAnswered{ID: q.ID, Yes: true, Later: "not a sheet"})
	if p := removing(d).Problem; !strings.Contains(p, "no recovery code") {
		t.Errorf("of no sheet it says %q", p)
	}
	d.handle(AskAnswered{ID: q.ID, Yes: true, Later: "Recovery code: " + d.st.Network.Code})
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
	waitFor(t, d, "the question again", func() bool { return removing(d).Later.Open })
	d.handle(AskAnswered{ID: removing(d).ID, Yes: true, Later: d.st.Network.Code})
	isOut(t, dev, d)
}

// A stolen laptop let in a laptop of its own. Removing it offers that one
// too, ticked, and both go with the admin key.
func TestWhatAStolenLaptopLetInGoesWithIt(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	thief := lap.net.info.Device
	var own network.Device
	thiefPushes(t, lap, adminOf(t, lap), func(r *network.Roster) { own = letsIn(t, r) })
	waitAll(t, "the desktop to hear", func() bool { _, in := desk.net.roster.Device(own.ID); return in }, desk, lap)
	q := removeClick(t, desk, thief)
	if len(q.Ticks) != 1 || !q.Ticked[0] || !strings.Contains(q.Ticks[0], "here since") {
		t.Fatalf("it offers %q, ticked %v", q.Ticks, q.Ticked)
	}
	desk.handle(AskAnswered{ID: q.ID, Yes: true, Answers: []string{"yes"}})
	isOut(t, thief, desk)
	if _, in := desk.net.roster.Device(own.ID); in {
		t.Error("the laptop it let in is still there")
	}
}

// What came long ago is offered, and not ticked: a laptop given away may have
// let all the others in.
func TestWhatCameLongAgoIsNotTicked(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	var own network.Device
	thiefPushes(t, lap, adminOf(t, lap), func(r *network.Roster) { own = letsIn(t, r) })
	waitAll(t, "the desktop to hear", func() bool { _, in := desk.net.roster.Device(own.ID); return in }, desk, lap)
	t.Cleanup(netmember.SetNow(func() time.Time { return time.Now().Add(2 * cameLately) }))
	q := removeClick(t, desk, lap.net.info.Device)
	if len(q.Ticks) != 1 || q.Ticked[0] {
		t.Errorf("it offers %q, ticked %v", q.Ticks, q.Ticked)
	}
	desk.handle(AskAnswered{ID: q.ID})
}

// What a stolen laptop did since the question opened is said before the sheet
// signs, and undone by it, and a side that can't be asked is named.
func TestTheQuestionSaysWhatTheSheetUndoes(t *testing.T) {
	d, _ := hubApp(t)
	r := d.net.roster
	rm := &removal{m: d.net.m, d: network.Device{ID: network.NewID()}, name: "Server", opened: r, since: r.Hash()}
	said := d.sheetUndoes(rm, netmember.SheetLook{Removed: []string{"mini"}, Added: []string{"stranger"}, Parted: true,
		Split: netmember.SplitSide{Removed: []string{"nas"}, OursAdded: []string{"pad"}, Unread: true}, Silent: r.Relays[:1]})
	for _, want := range []string{"removed mini, and let in stranger. The sheet undoes", "somebody removed nas", "your computers let in pad",
		"can't be read in full", "can't be asked now"} {
		if !strings.Contains(said, want) {
			t.Errorf("it doesn't say %q: %s", want, said)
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

// However much a thief changes, only so many notices come, and then one that
// says so. All of it is in the log.
func TestAFloodOfChangesIsOneNotice(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	desk.notify("The last before", "", "")
	last := func() Notice { return desk.st.Notices[len(desk.st.Notices)-1] }
	from, logged, dev := last().ID, logInto(t), lap.net.info.Device
	desk.net.newsSaid = 0
	for range 40 {
		desk.tellNews("Phone was taken off", "Its tunnels stopped.", netmember.News{Kind: netmember.NewsPhonesOff, By: dev})
	}
	if n := last().ID - from; n != newsMost+1 || !strings.Contains(last().Title, "keeps changing") {
		t.Errorf("%d notices, the last %+v", n, last())
	}
	if c := strings.Count(logged.String(), "Phone was taken off"); c != 40 {
		t.Errorf("%d of 40 are in the log", c)
	}
}

// The computer that runs the hub replaces its keys. The others say so, by its
// name, and not that an unknown key did something to the hub.
func TestNewKeysOfTheHubsComputerAreToldByItsName(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	waitAll(t, "names", func() bool { return len(lap.net.names) >= 2 }, desk, lap)
	name, old, n := lap.net.names[desk.net.info.Device], desk.net.info.Device, len(lap.st.Notices)
	desk.handle(NetworkReplaceKeys{})
	waitAll(t, "a question", func() bool { return len(desk.st.Asks) > 0 }, desk, lap)
	desk.handle(AskAnswered{ID: desk.st.Asks[0].ID, Yes: true})
	waitAll(t, "the keys replaced", func() bool {
		return desk.net.busy == "" && desk.net.info.Device != old && reaches(desk, lap) && len(lap.st.Notices) > n
	}, desk, lap)
	got := lap.st.Notices[n:]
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
