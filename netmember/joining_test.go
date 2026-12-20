package netmember

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// asks has a kakel called name ask to join as a server, and the laptop fetch
// what it sent.
func asks(t *testing.T, laptop *Member, name string) (*Member, Invited, Asking) {
	t.Helper()
	inv, err := laptop.Invite(ctxOf(t), network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	k, _ := enrol(t, inv, name)
	a, ok, err := laptop.Asked(ctxOf(t), inv.Invite, time.Now())
	if err != nil || !ok {
		t.Fatalf("the laptop was asked nothing: %v, %v", ok, err)
	}
	return k, inv, a
}

func standOf(t *testing.T, k *Member, now time.Time) JoinStand {
	t.Helper()
	st, err := k.StandOfJoin(ctxOf(t), now)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// isRefused asks until the join has been refused for sure.
func isRefused(t *testing.T, k *Member) bool {
	t.Helper()
	for range refusedAfter {
		if standOf(t, k, time.Now()) == JoinRefused {
			return true
		}
	}
	return false
}

// rootOf is the folder a member's network is under.
func rootOf(m *Member) string { return filepath.Dir(filepath.Dir(m.Dir)) }

// Both sides show the same four words, and a kakel started again shows the same
// ones. Let in, it is in.
func TestAJoinShowsTheSameWordsOnBothSides(t *testing.T) {
	laptop, _, admin := create(t, startRelay(t))
	k, _, a := asks(t, laptop, "cabin")
	if a.Words == "" || k.Joining().Words != a.Words {
		t.Fatalf("%q where it is let in, %q on the one that joins", a.Words, k.Joining().Words)
	}
	again, err := Find(rootOf(k))
	if err != nil || again == nil || again.Joining().Words != a.Words || again.Joining().Sealed != nil {
		t.Fatalf("started again: %+v, %v", again, err)
	}
	if st := standOf(t, again, time.Now()); st != JoinWaits {
		t.Fatalf("nobody has answered, and it stands as %v", st)
	}
	if err := laptop.Approve(ctxOf(t), a.Enrolment, admin); err != nil {
		t.Fatal(err)
	}
	if st := standOf(t, again, time.Now()); st != JoinIn || !again.Joined() {
		t.Fatalf("let in, and it stands as %v", st)
	}
}

// A no reaches the kakel that joins, which then says refused and not that it
// still waits.
func TestARefusedJoinSaysSo(t *testing.T) {
	laptop, _, _ := create(t, startRelay(t))
	k, inv, _ := asks(t, laptop, "cabin")
	if err := laptop.CloseInvite(ctxOf(t), inv.Invite.ID()); err != nil {
		t.Fatal(err)
	}
	if st := standOf(t, k, time.Now()); st != JoinWaits {
		t.Fatalf("refused at the first answer: %v. The one that lets in closes the invite too", st)
	}
	if !isRefused(t, k) {
		t.Fatal("it doesn't say that it was refused")
	}
}

// With nobody's answer it ends a little after the invite. One let in by an
// older kakel, which answers later, waits for an hour.
func TestAJoinRunsOut(t *testing.T) {
	laptop, _, _ := create(t, startRelay(t))
	k, inv, _ := asks(t, laptop, "cabin")
	end := time.Unix(inv.Invite.Expires, 0)
	if st := standOf(t, k, end.Add(ApproveLate)); st != JoinWaits {
		t.Errorf("a yes may still come, and it stands as %v", st)
	}
	if st := standOf(t, k, end.Add(waitsAfter+time.Second)); st != JoinRanOut {
		t.Errorf("a while after the invite: %v", st)
	}
	k.Change(func(i *Info) { i.Joining.Words = "" })
	if st := standOf(t, k, end.Add(waitsAfter+time.Second)); st != JoinWaits {
		t.Errorf("with an older kakel: %v", st)
	}
	if st := standOf(t, k, end.Add(oldWaitsAfter+time.Second)); st != JoinRanOut {
		t.Errorf("an hour after, with an older kakel: %v", st)
	}
}

// With the relay away as the invite runs out, somebody may have said yes
// unheard: the join is kept for a day.
func TestAJoinThatCantHearIsKeptForADay(t *testing.T) {
	tr := startRelay(t)
	laptop, _, _ := create(t, tr)
	k, inv, _ := asks(t, laptop, "cabin")
	end := time.Unix(inv.Invite.Expires, 0)
	tr.stop()
	if st := standOf(t, k, end.Add(waitsAfter+time.Second)); st != JoinWaits {
		t.Errorf("a yes may have come unheard, and it stands as %v", st)
	}
	if st := standOf(t, k, end.Add(deafFor+time.Second)); st != JoinRanOut {
		t.Errorf("a day after: %v", st)
	}
}

// Cancelled on the computer that joins, it is asked about no more, and can't be
// let in.
func TestACancelledJoinIsTakenBack(t *testing.T) {
	laptop, _, _ := create(t, startRelay(t))
	k, inv, _ := asks(t, laptop, "cabin")
	if laptop.TakenBack(ctxOf(t), inv.Invite.ID()) {
		t.Fatal("taken back before it was")
	}
	if err := k.Withdraw(ctxOf(t)); err != nil {
		t.Fatal(err)
	}
	if !laptop.TakenBack(ctxOf(t), inv.Invite.ID()) {
		t.Fatal("the one that was asked doesn't hear of it")
	}
	// Before it was fetched, too.
	inv2, err := laptop.Invite(ctxOf(t), network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	k2, _ := enrol(t, inv2, "nas")
	if err := k2.Withdraw(ctxOf(t)); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := laptop.Asked(ctxOf(t), inv2.Invite, time.Now()); ok || !errors.Is(err, ErrWithdrawn) {
		t.Fatalf("asked after it was cancelled: %v, %v", ok, err)
	}
}

// With the relay away, a cancel says that nobody was told.
func TestACancelThatReachesNobodySaysSo(t *testing.T) {
	tr := startRelay(t)
	laptop, _, _ := create(t, tr)
	k, _, _ := asks(t, laptop, "cabin")
	tr.stop()
	if err := k.Withdraw(ctxOf(t)); !errors.Is(err, ErrStaysAsked) {
		t.Fatalf("%v", err)
	}
}

// A kakel that ended after its network was in place, and before the other one
// was asked, asks at its next start. One that ended between the two sends it
// again, and that is no error.
func TestAJoinCutShortIsSentAtTheNextStart(t *testing.T) {
	laptop, _, admin := create(t, startRelay(t))
	inv, err := laptop.Invite(ctxOf(t), network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	k, _ := enrol(t, inv, "cabin")
	sealed, err := laptop.sealedFor(ctxOf(t), inv.Invite.ID())
	if err != nil || sealed == nil {
		t.Fatal(err)
	}
	k.Change(func(i *Info) { i.Joining.Sealed = sealed })
	if err := k.Save(); err != nil {
		t.Fatal(err)
	}
	again, err := Find(rootOf(k))
	if err != nil {
		t.Fatal(err)
	}
	if st := standOf(t, again, time.Now()); st != JoinWaits || again.Joining().Sealed != nil {
		t.Fatalf("sent already: %v, %d bytes to send", st, len(again.Joining().Sealed))
	}

	// One that was never sent.
	inv2, err := laptop.Invite(ctxOf(t), network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cut := cutJoin(t, inv2)
	if st := standOf(t, cut, time.Now()); st != JoinWaits || cut.Joining().Sealed != nil {
		t.Fatalf("not sent: %v", st)
	}
	a, ok, err := laptop.Asked(ctxOf(t), inv2.Invite, time.Now())
	if err != nil || !ok || a.Words != cut.Joining().Words {
		t.Fatalf("the laptop wasn't asked: %v, %v", ok, err)
	}
	if err := laptop.Approve(ctxOf(t), a.Enrolment, admin); err != nil {
		t.Fatal(err)
	}
	if st := standOf(t, cut, time.Now()); st != JoinIn {
		t.Fatalf("let in: %v", st)
	}
}

// cutJoin is a join whose kakel ended before it sent anything.
func cutJoin(t *testing.T, inv Invited) *Member {
	t.Helper()
	keys, err := NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	dev := keys.Line(inv.Invite.Role)
	sealed, err := inv.Invite.Enrol("cut", dev, keys.Device, nil)
	if err != nil {
		t.Fatal(err)
	}
	words, err := inv.Invite.JoinWords(inv.Invite.String(), sealed)
	if err != nil {
		t.Fatal(err)
	}
	k := enrolNot(t, inv)
	m, err := start(t.TempDir(), Info{Network: inv.Invite.Network, Device: dev.ID, DeviceName: "cut", Role: inv.Invite.Role,
		Joining: &Joining{Invite: inv.Invite.String(), Expires: inv.Invite.Expires, Words: words, Sealed: sealed}}, keys)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Store.StartRoster(k, mustTrust(t, k, inv)); err != nil {
		t.Fatal(err)
	}
	if err := m.settle(); err != nil {
		t.Fatal(err)
	}
	return m
}

// enrolNot fetches the roster the invite names and sends nothing.
func enrolNot(t *testing.T, inv Invited) network.SignedRoster {
	t.Helper()
	c := inviteClient(inv.Invite.Relays[0], inv.Invite)
	defer c.Close()
	p, err := c.Rosters(ctxOf(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, sr := range p.Rosters {
		if _, err := network.Trust(sr, inv.Invite.RosterHash); err == nil {
			return sr
		}
	}
	t.Fatal("the relay doesn't hold the invite's roster")
	return network.SignedRoster{}
}

func mustTrust(t *testing.T, sr network.SignedRoster, inv Invited) *network.Roster {
	t.Helper()
	r, err := network.Trust(sr, inv.Invite.RosterHash)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// A join that nothing answers keeps nothing on disk, and says what it asked. An
// invite the relay doesn't know is told apart from that.
func TestAJoinNothingAnswers(t *testing.T) {
	tr := startRelay(t)
	laptop, _, _ := create(t, tr)
	inv, err := laptop.Invite(ctxOf(t), network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	unknown, err := network.NewInvite(roster(t, laptop), network.RoleServer, InviteLasts, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	tries := func(line string) error {
		t.Helper()
		_, err := Join(ctxOf(t), root, JoinRequest{Link: line, DeviceName: "cabin"}, time.Now())
		if err == nil {
			t.Fatal("it joined")
		}
		if left, _ := os.ReadDir(Base(root)); len(left) != 0 {
			t.Fatalf("it left %v", left)
		}
		return err
	}
	var none *NoAnswerError
	if err := tries(unknown.String()); errors.As(err, &none) || !errors.Is(err, ErrInviteGone) {
		t.Errorf("an invite the relay doesn't know: %v", err)
	}
	tr.stop()
	if err := tries(inv.Link); !errors.As(err, &none) || len(none.Invite.Relays) != 1 {
		t.Errorf("with the relay away: %v", err)
	}
}

// A relay that ends as the join is sent leaves nothing half joined.
func TestAJoinWhoseAnswerIsLostLeavesNothing(t *testing.T) {
	tr := startRelay(t)
	laptop, _, _ := create(t, tr)
	inv, err := laptop.Invite(ctxOf(t), network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	moves(t, func(from, to string) error { tr.stop(); return os.Rename(from, to) })
	_, err = Join(ctxOf(t), root, JoinRequest{Link: inv.Link, DeviceName: "cabin"}, time.Now())
	var none *NoAnswerError
	if !errors.As(err, &none) {
		t.Errorf("%v", err)
	}
	if left, _ := os.ReadDir(Base(root)); len(left) != 0 {
		t.Errorf("it left %v", left)
	}
}

// A network that goes quiet as the join is sent, and drops nothing, ends the join
// too: it doesn't wait for ever.
func TestAJoinOnANetworkThatGoesQuietEnds(t *testing.T) {
	was := sendWithin
	sendWithin = 200 * time.Millisecond
	t.Cleanup(func() { sendWithin = was })
	tr := startRelay(t)
	var quiet atomic.Bool
	tr.rl.Address = passesOn(t, tr.rl.Address, &quiet)
	laptop, _, _ := create(t, tr)
	inv, err := laptop.Invite(ctxOf(t), network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	moves(t, func(from, to string) error { quiet.Store(true); return os.Rename(from, to) })
	ctx := ctxOf(t)
	_, err = Join(ctx, root, JoinRequest{Link: inv.Link, DeviceName: "cabin"}, time.Now())
	var none *NoAnswerError
	if !errors.As(err, &none) || ctx.Err() != nil {
		t.Errorf("%v, its context %v", err, ctx.Err())
	}
	if left, _ := os.ReadDir(Base(root)); len(left) != 0 {
		t.Errorf("it left %v", left)
	}
}

// passesOn is an address that passes on what it gets to the relay at to, and back,
// until quiet: then it takes all and passes on nothing.
func passesOn(t *testing.T, to string, quiet *atomic.Bool) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	pass := func(from, to net.Conn) {
		defer func() { _, _ = from.Close(), to.Close() }()
		b := make([]byte, 32<<10)
		for {
			n, err := from.Read(b)
			if err != nil {
				return
			}
			if quiet.Load() {
				continue
			}
			if _, err := to.Write(b[:n]); err != nil {
				return
			}
		}
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			r, err := net.Dial("tcp", to)
			if err != nil {
				_ = c.Close()
				continue
			}
			go pass(c, r)
			go pass(r, c)
		}
	}()
	return ln.Addr().String()
}

// What a kakel that ended in the middle left goes. A network, a recovery and
// what another kakel is making now stay.
func TestHalfJoinedFoldersGo(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	old := now.Add(-time.Hour)
	folder := func(name, member string, at time.Time) string {
		dir := filepath.Join(Base(root), name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		writesAt(t, filepath.Join(dir, keysFile), "keys")
		if member != "" {
			writesAt(t, filepath.Join(dir, memberFile), member)
		}
		if err := os.Chtimes(dir, at, at); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	gone := []string{
		folder("."+network.NewID()+".new", "", old),
		folder("."+network.NewID()+".new", `{"joining":{"invite":"x"}}`, old),
	}
	inPlace := network.NewID()
	gone = append(gone, folder("."+inPlace+".new", "", old))
	stay := []string{
		folder("."+network.NewID()+".new", "", now),
		folder("."+network.NewID()+".new", `{"recovering":true}`, old),
		folder("."+network.NewID()+".new", `{half`, old),
		folder(inPlace, `{"network":"x"}`, old),
	}
	if err := DropHalfJoined(root, now); err != nil {
		t.Fatal(err)
	}
	for _, d := range gone {
		if there(d) {
			t.Errorf("%s is still there", d)
		}
	}
	for _, d := range stay {
		if !there(filepath.Join(d, keysFile)) {
			t.Errorf("%s went", d)
		}
	}
	if err := DropHalfJoined(t.TempDir(), now); err != nil {
		t.Error(err)
	}
}
