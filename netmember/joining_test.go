package netmember

import (
	"crypto/ed25519"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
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
	if err != nil || again == nil || again.Joining().Words != a.Words || !again.Joining().Sent {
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
	k.Change(func(i *Info) { i.Joining.Sent = false })
	if err := k.Save(); err != nil {
		t.Fatal(err)
	}
	again, err := Find(rootOf(k))
	if err != nil {
		t.Fatal(err)
	}
	if st := standOf(t, again, time.Now()); st != JoinWaits || !again.Joining().Sent {
		t.Fatalf("sent already: %v, noted %v", st, again.Joining().Sent)
	}

	// One that was never sent.
	inv2, err := laptop.Invite(ctxOf(t), network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cut := cutJoin(t, inv2)
	if st := standOf(t, cut, time.Now()); st != JoinWaits || !cut.Joining().Sent {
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
	sealed, err := inv.Invite.Enrol("cut", dev, keys.Device, nil, nil)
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

// The invite's one line, broken over two as mail breaks it, is
// taken, and both show the same words.
func TestAnInviteOverTwoLinesGivesTheSameWords(t *testing.T) {
	laptop, _, _ := create(t, startRelay(t))
	inv, err := laptop.Invite(ctxOf(t), network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	line := inv.Invite.String()
	k, err := Join(ctxOf(t), t.TempDir(), JoinRequest{Link: line[:76] + "\n" + line[76:], DeviceName: "cabin"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	a, ok, err := laptop.Asked(ctxOf(t), inv.Invite, time.Now())
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if k.Joining().Words != a.Words {
		t.Errorf("%q on the one that joins, %q on the one that lets it in", k.Joining().Words, a.Words)
	}
}

// With a disk that is full just after the join is sent, the join stands: the network
// did answer.
func TestAFullDiskAfterTheJoinIsSentEndsNothing(t *testing.T) {
	laptop, _, admin := create(t, startRelay(t))
	inv, err := laptop.Invite(ctxOf(t), network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// A folder in its place is as good as a full disk: the file can't be written.
	aside := ""
	afterSent = func(m *Member) {
		at := filepath.Join(m.Dir, memberFile)
		aside = at + ".aside"
		if err := errors.Join(os.Rename(at, aside), os.MkdirAll(filepath.Join(at, "full"), 0o700)); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { afterSent = nil })
	k, err := Join(ctxOf(t), t.TempDir(), JoinRequest{Link: inv.Link, DeviceName: "cabin"}, time.Now())
	if err != nil {
		t.Fatalf("it says %v", err)
	}
	if err := k.Save(); err == nil {
		t.Fatal("the disk isn't full")
	}
	at := filepath.Join(k.Dir, memberFile)
	if err := errors.Join(os.RemoveAll(at), os.Rename(aside, at)); err != nil {
		t.Fatal(err)
	}
	a, ok, err := laptop.Asked(ctxOf(t), inv.Invite, time.Now())
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := laptop.Approve(ctxOf(t), a.Enrolment, admin); err != nil {
		t.Fatal(err)
	}
	if st := standOf(t, k, time.Now()); st != JoinIn {
		t.Errorf("let in, it stands as %v", st)
	}
}

// A relay keeps open invites and what came for them in memory alone. Started anew
// before the laptop asked, it is told of the invite by the laptop, and sent the join
// once more by the kakel that joins.
func TestAJoinOutlivesARelayThatStartsAnew(t *testing.T) {
	r := startRelay(t)
	laptop, _, admin := create(t, r)
	inv, err := laptop.Invite(ctxOf(t), network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	k, _ := enrol(t, inv, "cabin")
	if st := standOf(t, k, time.Now()); st != JoinWaits {
		t.Fatal(st)
	}
	r.again(t)
	var a Asking
	for end := time.Now().Add(20 * time.Second); ; {
		if st := standOf(t, k, time.Now()); st != JoinWaits {
			t.Fatalf("it stands as %v", st)
		}
		got, ok, err := laptop.Asked(ctxOf(t), inv.Invite, time.Now())
		if ok {
			a = got
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the laptop is never asked: %v", err)
		}
	}
	if a.Words != k.Joining().Words {
		t.Errorf("%q, and %q on the one that joins", a.Words, k.Joining().Words)
	}
	if err := laptop.Approve(ctxOf(t), a.Enrolment, admin); err != nil {
		t.Fatal(err)
	}
	if st := standOf(t, k, time.Now()); st != JoinIn {
		t.Errorf("let in, it stands as %v", st)
	}
}

// The question comes again with the same enrolment until it is answered, and with no
// other. Answered, nothing is left of the invite.
func TestAnInviteIsKeptUntilItIsAnswered(t *testing.T) {
	laptop, _, _ := create(t, startRelay(t))
	k, inv, a := asks(t, laptop, "cabin")
	open, asked, err := laptop.OpenInvites(time.Now())
	if err != nil || len(open) != 1 || open[0].Link != inv.Link || !asked[inv.Invite.ID()] {
		t.Fatalf("open: %+v, %v, %v", open, asked, err)
	}
	again, ok, err := laptop.Asked(ctxOf(t), open[0].Invite, time.Now())
	if err != nil || !ok || again.Words != a.Words || again.Device.ID != k.Info.Device {
		t.Fatalf("asked again: %+v, %v, %v", again, ok, err)
	}
	if err := laptop.CloseInvite(ctxOf(t), inv.Invite.ID()); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := laptop.Asked(ctxOf(t), inv.Invite, time.Now()); ok {
		t.Error("answered, it asks still")
	}
	if open, _, err := laptop.OpenInvites(time.Now()); err != nil || len(open) != 0 {
		t.Errorf("answered, it is open: %+v, %v", open, err)
	}
	// One that ran out goes as kakel starts.
	if _, err := laptop.Invite(ctxOf(t), network.RoleServer, time.Now()); err != nil {
		t.Fatal(err)
	}
	if open, _, err := laptop.OpenInvites(time.Now().Add(InviteLasts + time.Second)); err != nil || len(open) != 0 {
		t.Errorf("run out, it is open: %+v, %v", open, err)
	}
	if open, _, err := laptop.OpenInvites(time.Now()); err != nil || len(open) != 0 {
		t.Errorf("run out, it is on disk: %+v, %v", open, err)
	}
}

// After a restart, the question waits until a relay knows the invite again. Asked
// before, a cancel on the other computer reached nobody, and the question stayed.
func TestTheQuestionWaitsForARelayThatKnowsTheInvite(t *testing.T) {
	r := startRelay(t)
	laptop, _, _ := create(t, r)
	k, inv, _ := asks(t, laptop, "cabin")
	r.stop()
	if _, ok, _ := laptop.Asked(ctxOf(t), inv.Invite, time.Now()); ok {
		t.Error("it asks while no relay could say that the join was cancelled")
	}
	r.again(t)
	if _, ok, err := laptop.Asked(ctxOf(t), inv.Invite, time.Now()); err != nil || !ok {
		t.Fatalf("the relay is back, and it asks nothing: %v, %v", ok, err)
	}
	if err := k.Withdraw(ctxOf(t)); err != nil {
		t.Fatalf("the cancel isn't taken: %v", err)
	}
	if !laptop.TakenBack(ctxOf(t), inv.Invite.ID()) {
		t.Error("cancelled, and the question stays")
	}
}

// An invite that was used before a relay started anew is used there afterwards too: it
// takes no other join, whose words nobody would be asked about.
func TestAUsedInviteIsUsedAfterARestartToo(t *testing.T) {
	r := startRelay(t)
	laptop, _, _ := create(t, r)
	_, inv, _ := asks(t, laptop, "cabin")
	r.stop()
	r.again(t)
	if _, ok, err := laptop.Asked(ctxOf(t), inv.Invite, time.Now()); err != nil || !ok {
		t.Fatalf("it asks nothing: %v, %v", ok, err)
	}
	if _, err := Join(ctxOf(t), t.TempDir(), JoinRequest{Link: inv.Link, DeviceName: "other"}, time.Now()); !errors.Is(err, network.ErrInviteUsed) && (err == nil || !strings.Contains(err.Error(), "used")) {
		t.Errorf("another join with it: %v", err)
	}
}

// A join may only be given up by who made it: another that took its place, in the same
// folder, stays.
func TestAJoinLeavesTheNextOneAlone(t *testing.T) {
	laptop, _, _ := create(t, startRelay(t))
	first, _, _ := asks(t, laptop, "cabin")
	if st := standOf(t, first, time.Now()); st != JoinWaits || !first.Here() {
		t.Fatalf("it stands as %v", st)
	}
	root := filepath.Dir(filepath.Dir(first.Dir))
	if err := first.Leave(); err != nil {
		t.Fatal(err)
	}
	inv, err := laptop.Invite(ctxOf(t), network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	next, err := Join(ctxOf(t), root, JoinRequest{Link: inv.Link, DeviceName: "cabin"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if next.Dir != first.Dir {
		t.Fatalf("not in the same folder: %s, %s", next.Dir, first.Dir)
	}
	if st := standOf(t, first, time.Now().Add(100*time.Hour)); st != JoinReplaced {
		t.Errorf("the first stands as %v", st)
	}
	if err := first.Leave(); !errors.Is(err, ErrNotOurs) {
		t.Errorf("the first takes the next away: %v", err)
	}
	first.sent()
	if m, err := Find(root); m == nil || m.Told().Folder != next.Told().Folder {
		t.Errorf("the next one is gone or changed: %v", err)
	}
}

// One let in and taken out again before it heard that it was let in says that
// it was removed, and not that nobody let it in: by an admin key, and by the
// recovery sheet.
func TestAJoinLetInAndRemovedUnheardSaysRemoved(t *testing.T) {
	for _, sheet := range []bool{false, true} {
		t.Run(map[bool]string{false: "admin", true: "sheet"}[sheet], func(t *testing.T) {
			laptop, code, admin := create(t, startRelay(t))
			k, _, a := asks(t, laptop, "cabin")
			if err := laptop.Approve(ctxOf(t), a.Enrolment, admin); err != nil {
				t.Fatal(err)
			}
			rq := RemoveRequest{Device: k.Info.Device, Admin: admin}
			if sheet {
				rq = RemoveRequest{Device: k.Info.Device, Code: &code}
			}
			if _, err := laptop.Remove(ctxOf(t), rq); err != nil {
				t.Fatal(err)
			}
			var st JoinStand
			for range refusedAfter {
				if st = standOf(t, k, time.Now()); st != JoinWaits {
					break
				}
			}
			if st != JoinRemoved {
				t.Fatalf("let in and removed unheard, it stands as %v", st)
			}
		})
	}
}

// One that holds the version that let it in, and is removed before its key
// comes, says that it was removed, and does not wait for ever: by an admin key,
// and by the recovery sheet, which it says too.
func TestAJoinRemovedBeforeItsKeyCameSaysRemoved(t *testing.T) {
	for _, sheet := range []bool{false, true} {
		t.Run(map[bool]string{false: "admin", true: "sheet"}[sheet], func(t *testing.T) {
			laptop, code, admin := create(t, startRelay(t))
			k, _, a := asks(t, laptop, "cabin")
			if err := laptop.Approve(ctxOf(t), a.Enrolment, admin); err != nil {
				t.Fatal(err)
			}
			if _, err := k.Pull(ctxOf(t)); err != nil {
				t.Fatal(err)
			}
			if _, in := k.Device(); !in {
				t.Fatal("it doesn't hold the version that lets it in")
			}
			rq := RemoveRequest{Device: k.Info.Device, Admin: admin}
			if sheet {
				rq = RemoveRequest{Device: k.Info.Device, Code: &code}
			}
			if _, err := laptop.Remove(ctxOf(t), rq); err != nil {
				t.Fatal(err)
			}
			var st JoinStand
			for range 2 * refusedAfter {
				if st = standOf(t, k, time.Now()); st != JoinWaits {
					break
				}
			}
			if st != JoinRemoved {
				t.Fatalf("removed before its key came, it stands as %v", st)
			}
			if k.RemovedByCode() != sheet {
				t.Errorf("removed by the sheet: %v; it says by the sheet: %v", sheet, k.RemovedByCode())
			}
		})
	}
}

// A join that waits while the network changes many times, and is let in and
// removed before it heard, says that it was removed.
func TestAJoinRemovedAfterManyChangesSaysRemoved(t *testing.T) {
	laptop, _, admin := create(t, startRelay(t))
	k, _, a := asks(t, laptop, "cabin")
	cur := roster(t, laptop)
	c := laptop.ClientOf(cur.Relays[0])
	defer c.Close()
	p := relay.RosterPush{Base: cur.Version}
	for range 40 {
		next := cur.Next()
		next.PhoneNames = !next.PhoneNames
		sr, after, err := network.Sign(next, admin)
		if err != nil {
			t.Fatal(err)
		}
		p.Rosters, cur = append(p.Rosters, sr), after
	}
	if _, err := c.PushRosters(ctxOf(t), p); err != nil {
		t.Fatal(err)
	}
	if err := laptop.Approve(ctxOf(t), a.Enrolment, admin); err != nil {
		t.Fatal(err)
	}
	if _, err := laptop.Remove(ctxOf(t), RemoveRequest{Device: k.Info.Device, Admin: admin}); err != nil {
		t.Fatal(err)
	}
	var st JoinStand
	for range refusedAfter {
		if st = standOf(t, k, time.Now()); st != JoinWaits {
			break
		}
	}
	if st != JoinRemoved {
		t.Fatalf("let in and removed after 40 changes, it stands as %v", st)
	}
}

// A hub can't turn a join that nobody let in into one that was removed: a
// version the recovery sheet signed that leaves it out proves nothing alone, nor
// with one after it that lets it in. With a version that let it in and that the
// sheet's dropped, it was removed.
func TestASheetsVersionAloneProvesNoRemoval(t *testing.T) {
	laptop, code, admin := create(t, startRelay(t))
	k, _, a := asks(t, laptop, "cabin")
	signed, rs, err := k.chain()
	if err != nil {
		t.Fatal(err)
	}
	held := rs[len(rs)-1]
	sign := func(on *network.Roster, key ed25519.PrivateKey, change func(r *network.Roster)) (network.SignedRoster, *network.Roster) {
		t.Helper()
		next := on.Next()
		change(&next)
		sr, r, err := network.Sign(next, key)
		if err != nil {
			t.Fatal(err)
		}
		return sr, r
	}
	letIn := func(r *network.Roster) { r.Devices = append(slices.Clone(r.Devices), a.Enrolment.Device) }
	sheets, sheetsR := sign(held, code.AdminKey(), func(r *network.Roster) { r.PhoneNames = !r.PhoneNames })
	if removed, _ := provesRemoved(signed, rs, []network.SignedRoster{sheets}, k.Info.Device); removed {
		t.Error("the sheet's version alone proves that it was removed")
	}
	after, _ := sign(sheetsR, admin, letIn)
	if removed, _ := provesRemoved(signed, rs, []network.SignedRoster{sheets, after}, k.Info.Device); removed {
		t.Error("the sheet's version, and one after it that lets it in, prove that it was removed")
	}
	dropped, _ := sign(held, admin, letIn)
	if removed, byCode := provesRemoved(signed, rs, []network.SignedRoster{sheets, dropped}, k.Info.Device); !removed || !byCode {
		t.Errorf("with the version the sheet dropped, removed: %v, by the sheet: %v", removed, byCode)
	}
}

// A join that ends as refused logs why no hub proved that it was removed.
func TestARefusedJoinLogsWhyItWasNotRemoved(t *testing.T) {
	laptop, _, _ := create(t, startRelay(t))
	k, inv, _ := asks(t, laptop, "cabin")
	if err := laptop.CloseInvite(ctxOf(t), inv.Invite.ID()); err != nil {
		t.Fatal(err)
	}
	said := logTo(t)
	if !isRefused(t, k) {
		t.Fatal("it doesn't say that it was refused")
	}
	if !strings.Contains(said.String(), "whether this kakel was removed") {
		t.Errorf("the log says %q", said.String())
	}
}
