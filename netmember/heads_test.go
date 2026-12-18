package netmember

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// refusing has the relay at addr refuse every push with one of ids in it, as
// long as *on is true.
func refusing(t *testing.T, addr string, on *bool, ids ...string) {
	t.Helper()
	onPushTo(t, func(to string, p relay.RecordPush, send func() error) error {
		if to == addr && *on {
			for _, id := range ids {
				if has(p, id) {
					return refusesNow(http.StatusBadRequest, "not a record the relay keeps", 0)
				}
			}
		}
		return send()
	})
}

// homeAndPicard is a laptop's network with two relays, and a desktop in it.
func homeAndPicard(t *testing.T) (laptop, desktop *Member, admin ed25519.PrivateKey, home, picard *dirRelay) {
	t.Helper()
	home, picard = startDirRelay(t), startDirRelay(t)
	laptop, _, admin = create(t, home.testRelay)
	if err := laptop.AddRelay(ctxOf(t), picard.rl, picard.claim, admin); err != nil {
		t.Fatal(err)
	}
	desktop, _ = joinAdmin(t, laptop, admin, "desktop")
	for range 2 {
		for _, k := range []*Member{laptop, desktop} {
			for _, d := range []*dirRelay{home, picard} {
				syncWith(t, k, d)
			}
		}
	}
	return laptop, desktop, admin, home, picard
}

// headAt is the head of writer's the relay d holds.
func headAt(t *testing.T, k *Member, d *dirRelay, writer string) network.Head {
	t.Helper()
	c := k.ClientOf(d.rl)
	defer c.Close()
	r, _ := k.Roster()
	p, err := c.Records(ctxOf(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, sh := range p.Heads {
		if h, err := network.OpenHead(r, sh); err == nil && h.Writer == writer {
			return h
		}
	}
	return network.Head{}
}

// One of two relays refuses a record: whoever reads that relay isn't told
// that it hides it, is still told when it rolls another one back, and the
// laptop's head gets there once the relay takes the record.
func TestNoRelayGetsAHeadOfWhatItRefused(t *testing.T) {
	for _, kind := range []string{"a new record", "an edit", "a deletion"} {
		t.Run(kind, func(t *testing.T) {
			logTo(t)
			laptop, desktop, _, home, picard := homeAndPicard(t)
			bad, good, gone := network.NewID(), network.NewID(), network.NewID()
			share(t, laptop, good, "good")
			share(t, laptop, gone, "gone")
			if kind != "a new record" {
				share(t, laptop, bad, "first")
			}
			all := func(k *Member, what string) {
				t.Helper()
				for _, d := range []*dirRelay{home, picard} {
					if rep := syncWith(t, k, d); len(rep.Stale) > 0 || len(rep.Mended) > 0 && (what == "refused 1" || what == "refused 2") {
						t.Errorf("%s: %s of %s says %q, %q", what, k.Info.DeviceName, d.rl.Address, rep.Stale, rep.Mended)
					}
				}
			}
			for range 2 {
				all(laptop, "before")
				all(desktop, "before")
			}

			on := true
			refusing(t, picard.rl.Address, &on, bad)
			if kind == "a deletion" {
				if err := laptop.DeleteShared(bad, network.KindMachine); err != nil {
					t.Fatal(err)
				}
			} else {
				share(t, laptop, bad, "second")
			}
			share(t, laptop, good, "better")
			if err := laptop.DeleteShared(gone, network.KindMachine); err != nil {
				t.Fatal(err)
			}
			for i := range 3 {
				all(laptop, fmt.Sprint("refused ", i))
				all(desktop, fmt.Sprint("refused ", i))
			}
			me := laptop.Info.Device
			revs := holdsOn(t, laptop, picard)
			h := headAt(t, laptop, picard, me)
			for id, rev := range h.Revisions {
				if revs[id].Revision < rev {
					t.Errorf("picard's head names revision %d of %s, and it holds %d", rev, id, revs[id].Revision)
				}
			}
			if h.Revisions[good] != 2 || h.Revisions[gone] != 2 {
				t.Errorf("picard's head names good at %d and the deleted one at %d: nobody finds out if it rolls them back", h.Revisions[good], h.Revisions[gone])
			}
			if n, _ := nameOf(t, desktop, good); n != "better" {
				t.Errorf("the desktop has %q", n)
			}
			if full := headAt(t, laptop, home, me); full.Revisions[bad] == 0 || full.Seq <= h.Seq {
				t.Errorf("home's head names %d of it, at %d against picard's %d", full.Revisions[bad], full.Seq, h.Seq)
			}
			// No head more while nothing changes.
			syncWith(t, laptop, picard)
			if again := headAt(t, laptop, picard, me); again.Seq != h.Seq {
				t.Error("a sync of nothing sent another head")
			}

			// Picard brings the deleted one back: found out.
			fresh, err := Open(desktop.Dir)
			if err != nil {
				t.Fatal(err)
			}
			r, _ := fresh.Roster()
			s := &syncer{m: fresh, r: r, heads: network.Heads{}}
			if err := s.heads.Add(h); err != nil {
				t.Fatal(err)
			}
			if err := s.heads.Check(r, network.Record{ID: gone, Kind: network.KindMachine, Writer: me, Revision: 1}); err == nil {
				t.Error("a rollback of the deletion goes by picard's head")
			}

			// It takes it in the end, and gets the whole head.
			on = false
			laptop.aside = nil
			for range 2 {
				all(laptop, "taken")
				all(desktop, "taken")
			}
			if p, h := headAt(t, laptop, picard, me), headAt(t, laptop, home, me); p.Seq != h.Seq || p.Revisions[bad] == 0 {
				t.Errorf("picard holds head %d, naming %d of it; home %d", p.Seq, p.Revisions[bad], h.Seq)
			}
		})
	}
}

// A record that clashed, or was left over, isn't named to the relay either.
func TestNoHeadOfWhatWasLeft(t *testing.T) {
	logTo(t)
	laptop, _, _, home, picard := homeAndPicard(t)
	ids := shareMany(t, laptop, 4)
	on := true
	onPushTo(t, func(to string, p relay.RecordPush, send func() error) error {
		if to == picard.rl.Address && on && has(p, ids[2]) {
			return &relay.NetStatusError{Status: http.StatusRequestEntityTooLarge}
		}
		return send()
	})
	syncWith(t, laptop, home)
	c := laptop.ClientOf(picard.rl)
	defer c.Close()
	if _, _, err := laptop.Sync(ctxOf(t), c, 0); err == nil {
		t.Fatal("a sync that left one says it did all")
	}
	if h := headAt(t, laptop, picard, laptop.Info.Device); h.Revisions[ids[2]] != 0 || h.Revisions[ids[3]] != 1 {
		t.Errorf("picard's head names the one left at %d, and one it took at %d", h.Revisions[ids[2]], h.Revisions[ids[3]])
	}
	on = false
	syncWith(t, laptop, picard)
	if h := headAt(t, laptop, picard, laptop.Info.Device); h.Revisions[ids[2]] != 1 {
		t.Error("the head never got there")
	}
}

// Another kakel's head waits too: the desktop gives picard back what it
// lacks, and not the laptop's head while picard refuses a record it names.
func TestAnothersHeadWaitsForItsRecords(t *testing.T) {
	logTo(t)
	laptop, desktop, _, home, picard := homeAndPicard(t)
	ids := shareMany(t, laptop, 3)
	syncWith(t, laptop, home)
	syncWith(t, desktop, home)
	on := true
	refusing(t, picard.rl.Address, &on, ids[1])
	syncWith(t, desktop, picard)
	held, h := holdsOn(t, laptop, picard), headAt(t, laptop, picard, laptop.Info.Device)
	if held[ids[0]].Revision != 1 || held[ids[2]].Revision != 1 || h.Revisions[ids[1]] != 0 {
		t.Fatalf("picard holds %d records, and its head names the one it refused at %d", len(held), h.Revisions[ids[1]])
	}
	on = false
	desktop.aside = nil
	syncWith(t, desktop, picard)
	if h := headAt(t, laptop, picard, laptop.Info.Device); h.Revisions[ids[1]] != 1 {
		t.Error("the laptop's head never got there")
	}
}

// A push with a head goes up and its answer is lost: the next head, to the
// other relay, has another Seq, also after a restart. Two heads with one Seq
// would leave whoever holds the one without what the other names.
func TestNoTwoHeadsHaveOneSeq(t *testing.T) {
	logTo(t)
	laptop, desktop, _, home, picard := homeAndPicard(t)
	first, second := network.NewID(), network.NewID()
	share(t, laptop, first, "first")
	lose := true
	onPushTo(t, func(to string, p relay.RecordPush, send func() error) error {
		err := send()
		if lose && to == picard.rl.Address {
			return errors.New("connection reset by peer")
		}
		return err
	})
	c := laptop.ClientOf(picard.rl)
	defer c.Close()
	if _, _, err := laptop.Sync(ctxOf(t), c, 0); err == nil {
		t.Fatal("the answer wasn't lost")
	}
	lose = false
	laptop, err := Open(laptop.Dir)
	if err != nil {
		t.Fatal(err)
	}
	share(t, laptop, first, "first again")
	share(t, laptop, second, "second")
	syncWith(t, laptop, home)
	if h, p := headAt(t, laptop, home, laptop.Info.Device), headAt(t, laptop, picard, laptop.Info.Device); h.Seq <= p.Seq {
		t.Errorf("home's head is %d, after picard's %d", h.Seq, p.Seq)
	}
	for _, d := range []*dirRelay{home, picard} {
		if rep := syncWith(t, desktop, d); len(rep.Stale) > 0 {
			t.Errorf("%s: %q", d.rl.Address, rep.Stale)
		}
	}
}

// Three edits that went to home lose to one made later that went to picard:
// the laptop, which took that one, isn't told that picard is behind for it,
// though its head said revision 3 before.
func TestACopyThatWonIsNoOldCopy(t *testing.T) {
	logTo(t)
	laptop, desktop, _, home, picard := homeAndPicard(t)
	id := network.NewID()
	for i := range 3 {
		share(t, laptop, id, fmt.Sprint("edit ", i))
	}
	syncWith(t, laptop, home)
	time.Sleep(2 * time.Millisecond)
	share(t, desktop, id, "later")
	syncWith(t, desktop, picard)
	was := pushRecords
	onPush(t, func(relay.RecordPush, func() error) error { return errors.New("connection reset by peer") })
	c := laptop.ClientOf(picard.rl)
	defer c.Close()
	share(t, laptop, network.NewID(), "another")
	if _, _, err := laptop.Sync(ctxOf(t), c, 0); err == nil {
		t.Fatal("the push wasn't lost")
	}
	if n, rev := nameOf(t, laptop, id); n != "later" || rev != 1 {
		t.Fatalf("the laptop holds %q at %d", n, rev)
	}
	pushRecords = was
	for range 2 {
		for _, d := range []*dirRelay{picard, home} {
			for _, k := range []*Member{laptop, desktop} {
				if rep := syncWith(t, k, d); len(rep.Stale) > 0 {
					t.Errorf("%s: %q", k.Info.DeviceName, rep.Stale)
				}
			}
		}
	}
	if n, _ := nameOf(t, laptop, id); n != "later" {
		t.Errorf("the laptop holds %q", n)
	}
}

// Three edits are on home at revision 4, and win over one on picard at 2:
// they go there as they are, and not signed again at 3, which would be older
// than what home holds.
func TestAnEditThatWonKeepsItsRevision(t *testing.T) {
	logTo(t)
	laptop, desktop, _, home, picard := homeAndPicard(t)
	id := network.NewID()
	share(t, laptop, id, "first")
	for _, k := range []*Member{laptop, desktop} {
		syncWith(t, k, home)
		syncWith(t, k, picard)
	}
	share(t, desktop, id, "the desktop's")
	syncWith(t, desktop, picard)
	time.Sleep(2 * time.Millisecond)
	for i := range 3 {
		share(t, laptop, id, fmt.Sprint("edit ", i))
	}
	syncWith(t, laptop, home)
	rep := syncWith(t, laptop, picard)
	if n, rev := nameOf(t, laptop, id); n != "edit 2" || rev != 4 || len(rep.Lost) != 1 {
		t.Errorf("the laptop holds %q at %d, and says %q", n, rev, rep.Lost)
	}
	h, p := holdsOn(t, laptop, home)[id], holdsOn(t, laptop, picard)[id]
	if h.Revision != 4 || !sameSealed(h, p) {
		t.Errorf("home holds revision %d, picard %d", h.Revision, p.Revision)
	}
	if rep := syncWith(t, laptop, picard); len(rep.Stale) > 0 {
		t.Errorf("%q", rep.Stale)
	}
}

// The tablet's edit waits for picard, and the laptop edited on top of it at
// home. On picard is a later one of the desktop's, at a lower revision: the
// tablet leaves the two to the desktop, and blames no relay meanwhile.
func TestAnEditPassedByOthersIsLeftToThem(t *testing.T) {
	logTo(t)
	laptop, desktop, admin, home, picard := homeAndPicard(t)
	tablet, _ := joinAdmin(t, laptop, admin, "tablet")
	all := []*Member{laptop, desktop, tablet}
	id := network.NewID()
	share(t, laptop, id, "first")
	for range 2 {
		for _, k := range all {
			syncWith(t, k, home)
			syncWith(t, k, picard)
		}
	}
	share(t, tablet, id, "the tablet's")
	syncWith(t, tablet, home)
	syncWith(t, laptop, home)
	share(t, laptop, id, "the laptop's")
	syncWith(t, laptop, home)
	syncWith(t, tablet, home)
	time.Sleep(2 * time.Millisecond)
	share(t, desktop, id, "the desktop's")
	syncWith(t, desktop, picard)
	for range 2 {
		if rep := syncWith(t, tablet, picard); len(rep.Stale) > 0 {
			t.Errorf("the tablet: %q", rep.Stale)
		}
	}
	for range 2 {
		for _, d := range []*dirRelay{picard, home} {
			for _, k := range []*Member{tablet, desktop, laptop} {
				if rep := syncWith(t, k, d); len(rep.Stale) > 0 {
					t.Errorf("%s: %q", k.Info.DeviceName, rep.Stale)
				}
			}
		}
	}
	for _, k := range all {
		if n, rev := nameOf(t, k, id); n != "the desktop's" || rev != 4 {
			t.Errorf("%s holds %q at %d", k.Info.DeviceName, n, rev)
		}
	}
}

// The laptop's edit is on picard at revision 3, and the tablet's, made later,
// on home at 2. The desktop takes the tablet's and holds the laptop's head too:
// it waits for the tablet to sign its edit again above 3, and says meanwhile
// that neither relay hides anything.
func TestALaterEditBelowAHeadIsNoOldCopy(t *testing.T) {
	logTo(t)
	laptop, desktop, admin, home, picard := homeAndPicard(t)
	tablet, _ := joinAdmin(t, laptop, admin, "tablet")
	id := network.NewID()
	share(t, laptop, id, "first")
	for range 2 {
		for _, k := range []*Member{laptop, desktop, tablet} {
			syncWith(t, k, home)
			syncWith(t, k, picard)
		}
	}
	share(t, laptop, id, "the laptop's")
	share(t, laptop, id, "the laptop's again")
	syncWith(t, laptop, picard)
	time.Sleep(2 * time.Millisecond)
	share(t, tablet, id, "the tablet's")
	syncWith(t, tablet, home)
	for range 2 {
		for _, d := range []*dirRelay{home, picard} {
			if rep := syncWith(t, desktop, d); len(rep.Stale) > 0 {
				t.Errorf("%q", rep.Stale)
			}
		}
	}
	if n, rev := nameOf(t, desktop, id); n != "the tablet's" || rev != 2 {
		t.Errorf("the desktop holds %q at %d", n, rev)
	}
}

// A relay that says one record twice in a page, the older copy last: the
// newest is kept.
func TestTheNewestInAPageIsKept(t *testing.T) {
	logTo(t)
	for _, order := range [][]uint64{{3, 2}, {2, 3}, {3, 1, 2}, {2, 3, 1}} {
		tr := startRelay(t)
		laptop, _, admin := create(t, tr)
		desktop, _ := joinAdmin(t, laptop, admin, "desktop")
		id := network.NewID()
		copies := map[uint64]network.Sealed{}
		for rev := uint64(1); rev <= 3; rev++ {
			copies[rev] = share(t, laptop, id, fmt.Sprint("edit ", rev))
		}
		s := &syncer{m: desktop, c: &relay.NetworkClient{Addr: "relay"}, rep: &SyncReport{}, relayHas: map[string]network.Sealed{},
			relayHeads: map[string]uint64{}, junk: map[string]network.Sealed{}, stale: map[string]bool{}}
		if err := s.load(); err != nil {
			t.Fatal(err)
		}
		var page []network.Sealed
		for _, rev := range order {
			page = append(page, copies[rev])
		}
		s.takePage(page)
		if n, rev := nameOf(t, desktop, id); rev != 3 || n != "edit 3" {
			t.Errorf("%v: the desktop keeps %q, revision %d", order, n, rev)
		}
		if got := s.relayHas[id].Revision; got != 3 {
			t.Errorf("%v: the relay is taken to hold revision %d", order, got)
		}
	}
}

// A relay on another roster refuses every record: a few pushes tell, not one
// a record, and those it would take go.
func TestARelayOnAnotherRosterIsAskedFewTimes(t *testing.T) {
	logTo(t)
	laptop, _, _ := create(t, startRelay(t))
	syncOK(t, laptop)
	ids := shareMany(t, laptop, 300)
	pushes, was := 0, pushRecords
	onPush(t, func(p relay.RecordPush, send func() error) error {
		pushes++
		return refusesNow(http.StatusForbidden, "a record's sealer", 7)
	})
	for range 2 {
		pushes = 0
		rep, err := trySync(t, laptop)
		if err == nil || rep.Waiting != 300 || rep.Aside != 0 || !strings.Contains(err.Error(), "300 of this kakel's edits") {
			t.Fatalf("%v, %+v", err, rep)
		}
		if pushes > 25 {
			t.Errorf("%d pushes", pushes)
		}
	}
	bad := ids[40]
	pushRecords = was
	onPush(t, func(p relay.RecordPush, send func() error) error {
		if has(p, bad) {
			return refusesNow(http.StatusForbidden, "a record's sealer", 7)
		}
		return send()
	})
	if rep, err := trySync(t, laptop); err == nil || rep.Sent != 299 || rep.Waiting != 1 {
		t.Errorf("one refused: %v, %+v", err, rep)
	}
}

// A copy that can't be kept fails the sync, so it is asked for again.
func TestWhatCantBeKeptIsAskedForAgain(t *testing.T) {
	logTo(t)
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	syncOK(t, desktop)
	id := network.NewID()
	share(t, laptop, id, "secret name")
	syncOK(t, laptop)

	s := &syncer{m: desktop, c: &relay.NetworkClient{Addr: "relay"}, rep: &SyncReport{}}
	s.cantKeep(whatRecord(network.Record{ID: id, Kind: network.KindMachine, Body: []byte(`{"name":"secret name"}`)}), errors.New("the disk is full"))
	if s.unkept == nil || len(s.rep.Problems) != 1 || !strings.Contains(s.rep.Problems[0], "the shared machine "+id) || strings.Contains(s.rep.Problems[0], "secret name") {
		t.Errorf("it says %q, %v", s.rep.Problems, s.unkept)
	}
	if words := s.lostWords(network.Record{ID: id, Kind: network.KindMachine, Body: []byte(`{"name":"secret name"}`)}, network.Record{}); strings.Contains(words, "secret name") || !strings.Contains(words, id) {
		t.Errorf("an edit that lost: %q", words)
	}
	if got := recordWords("pin", "x"); got != `the "pin" record x` {
		t.Error(got)
	}
}
