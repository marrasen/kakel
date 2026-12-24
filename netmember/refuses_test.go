package netmember

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// refuseMove has the old hub turn every move down, as a hub whose program
// was changed does, while it answers all else.
func refuseMove(t *testing.T) {
	t.Helper()
	was := pushMove
	t.Cleanup(func() { pushMove = was })
	pushMove = func(*relay.NetworkClient, context.Context, relay.RosterPush) (*network.HubYes, error) {
		return nil, &relay.NetRefusedError{Status: 403, NetRefused: relay.NetRefused{Why: "no"}}
	}
}

// A stolen hub answers and won't give its place up (#577, 18). The move says
// that it was turned down, not that it is unsure. The recovery sheet takes its
// place all the same, while it still answers, and with its kakel unticked it
// is out of the network. The desktop, which the old hub never tells, takes the
// new hub where it finds it, and keeps to it after: the old one answers it
// still, and wins nothing back.
func TestTheSheetTakesTheHubFromOneThatRefuses(t *testing.T) {
	h := newHubHome(t)
	was := roster(t, h.laptop)
	old := was.Relays[0]
	refuseMove(t)
	o := hubOf(t, h.laptop)
	port := freeUDP(t)
	err := h.laptop.MoveHub(ctxOf(t), h.admin, old.Address, o.entry(port))
	var no *MoveRefusedError
	if !errors.As(err, &no) {
		t.Fatalf("a hub that said no to the move: %v", err)
	}
	if h.laptop.MovingHub() {
		t.Fatal("turned down, the move is kept as under way")
	}

	o.gather(port)
	look, err := h.laptop.Look(ctxOf(t), old.Address)
	if err != nil {
		t.Fatal(err)
	}
	thief := old.Hub.Device
	if row := look.Row(thief); row == nil {
		t.Fatal("the old hub's kakel isn't on the list")
	} else {
		row.Keep = false
	}
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old.Address, Hub: o.entry(port), Code: &h.code, Look: &look, Admin: h.admin}); err != nil {
		t.Fatal("the sheet, while the old hub answers:", err)
	}
	now := roster(t, h.laptop)
	if now.RelayByPin(old.Pin) != nil || now.RelayByPin(o.srv.Pin()) == nil {
		t.Fatalf("relays %+v", now.Relays)
	}
	if _, in := now.Device(thief); in {
		t.Fatal("unticked, the old hub's kakel is in the network still")
	}
	at := (&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}).String()
	o.found(at)

	// The old hub answers the desktop as before, and tells it nothing new.
	syncOK(t, h.desktop)
	if roster(t, h.desktop).RelayByPin(old.Pin) == nil {
		t.Fatal("the test's old hub told the desktop")
	}
	// Where the hub's name leads to the new hub, or on its LAN, the desktop
	// finds it, although the old one answers too.
	h.desktop.SetHubAt(old.Address, append([]string{at}, h.old.at...))
	if !asksNew(t, h.desktop) {
		t.Fatal("the desktop didn't take the new hub")
	}
	if _, asks := h.desktop.HubAsks(); asks {
		t.Error("with the sheet's word, the desktop asks")
	}
	got := roster(t, h.desktop)
	if got.RelayByPin(old.Pin) != nil || got.Version != now.Version {
		t.Fatalf("the desktop holds version %d, relays %+v", got.Version, got.Relays)
	}
	// The old hub, asked again, gives nothing that takes it back.
	if asksNew(t, h.desktop) {
		t.Fatal("asked again, the desktop took another roster")
	}
	if got := roster(t, h.desktop); got.RelayByPin(old.Pin) != nil {
		t.Fatal("the old hub won its place back")
	}
}

// takeOverAnyway has m take the old hub's place with the recovery sheet, as
// Take over anyway does, while the old hub answers: the old hub's kakel is
// left unticked. It returns where its hub answers.
func (h *hubHome) takeOverAnyway(m *Member, o *ownHub, port int) (string, error) {
	h.t.Helper()
	old := roster(h.t, m).Relays[0]
	o.gather(port)
	look, err := m.Look(ctxOf(h.t), old.Address)
	if err != nil {
		return "", err
	}
	if row := look.Row(old.Hub.Device); row != nil {
		row.Keep = false
	}
	admin := h.admin
	if m == h.desktop {
		admin = h.admin2
	}
	code := h.code
	err = m.TakeOverHub(ctxOf(h.t), TakeOverHub{Old: old.Address, Hub: o.entry(port), Code: &code, Look: &look, Admin: admin})
	return (&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}).String(), err
}

// The sheet used on two computers at once (#577, 18): the laptop and the
// desktop both take over from a hub that refuses; then they meet, as on one
// LAN. Each must hold that the network went two ways, or one side must win
// on both: neither may go on alone as if all was well.
func TestTheSheetOnTwoComputersAtOnce(t *testing.T) {
	h := newHubHome(t)
	refuseMove(t)
	lo, do := hubOf(t, h.laptop), hubOf(t, h.desktop)
	lport, dport := freeUDP(t), freeUDP(t)
	var wg sync.WaitGroup
	var lat, dat string
	var lerr, derr error
	wg.Go(func() { lat, lerr = h.takeOverAnyway(h.laptop, lo, lport) })
	wg.Go(func() { dat, derr = h.takeOverAnyway(h.desktop, do, dport) })
	wg.Wait()
	if lerr != nil || derr != nil {
		t.Logf("taking over at once: laptop %v, desktop %v", lerr, derr)
	}
	if lerr != nil && derr != nil {
		t.Fatal("neither could take over")
	}
	if lerr == nil {
		lo.found(lat)
	}
	if derr == nil {
		do.found(dat)
	}
	// They meet: each finds the other's hub where the old hub's name leads.
	hubOfRoster := func(m *Member) string {
		for _, rl := range roster(t, m).Relays {
			if rl.Hub != nil {
				return rl.Address
			}
		}
		return ""
	}
	h.desktop.SetHubAt(hubOfRoster(h.desktop), []string{lat, dat})
	h.laptop.SetHubAt(hubOfRoster(h.laptop), []string{dat, lat})
	for range 2 {
		_, _ = h.desktop.AskNewHubs(ctxOf(t))
		_, _ = h.laptop.AskNewHubs(ctxOf(t))
	}
	lr, dr := roster(t, h.laptop), roster(t, h.desktop)
	_, lsplit := h.laptop.Split()
	_, dsplit := h.desktop.Split()
	same := string(lr.Hash()) == string(dr.Hash())
	t.Logf("after they met: laptop v%d split=%v, desktop v%d split=%v, same roster=%v", lr.Version, lsplit, dr.Version, dsplit, same)
	if !same && (!lsplit || !dsplit) {
		t.Fatalf("the sheet used on two computers: they hold two networks, and the laptop says it went two ways: %v, the desktop: %v", lsplit, dsplit)
	}
}

// Take over anyway from a hub that was healthy after all (#577, 18): its
// program only said no, as an old one or a bug may. Its kakel is unticked,
// so out of the network; it is told all the same, and stands down, and the
// desktop it serves learns of the new hub there. It may be a thief's, so it
// is given no version after the one the sheet signed: a change made later,
// here a name for the new hub, doesn't reach it.
func TestAHealthyHubTakenOverAnywayStandsDown(t *testing.T) {
	h := newHubHome(t)
	refuseMove(t)
	o := hubOf(t, h.laptop)
	port := freeUDP(t)
	at, err := h.takeOverAnyway(h.laptop, o, port)
	if err != nil {
		t.Fatal(err)
	}
	o.found(at)
	signed := roster(t, h.laptop)
	own := signed.RelayByPin(o.srv.Pin())
	if err := h.laptop.SetHubHostFirst(ctxOf(t), h.admin, own.Address, "robin-office.example.net"); err != nil {
		t.Fatal(err)
	}
	if roster(t, h.laptop).Version <= signed.Version {
		t.Fatal("no later version")
	}
	olds, _, err := h.laptop.oldHubs()
	if err != nil {
		t.Fatal(err)
	}
	if len(olds) != 1 || olds[0].upto != signed.Version {
		t.Fatalf("old hubs to tell: %+v, want one, up to version %d", olds, signed.Version)
	}
	if left, err := h.laptop.TellOldHubs(ctxOf(t)); left != 0 || err != nil {
		t.Fatalf("telling the old hub: %d left, %v", left, err)
	}
	c := h.desktop.ClientOf(roster(t, h.desktop).Relays[0])
	defer c.Close()
	p, err := c.Rosters(ctxOf(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	if p.Top == nil || p.Top.Version != signed.Version {
		t.Fatalf("the old hub serves version %v, want the sheet's, %d", p.Top, signed.Version)
	}
}

// A hub that answers "try again in a moment" (#577, 18), as it holds pushes
// while the recovery sheet is read elsewhere (relay/nethold.go), or fails as
// with a disk it can't read, is busy, not one that says no: it is asked
// again, and else said to be slow, not to turn the move down.
func TestABusyHubIsNotSaidToTurnTheMoveDown(t *testing.T) {
	wait := moveBusyWait
	moveBusyWait = 10 * time.Millisecond
	t.Cleanup(func() { moveBusyWait = wait })
	for _, no := range []relay.NetRefusedError{
		{Status: http.StatusServiceUnavailable, NetRefused: relay.NetRefused{Why: "the recovery sheet is being used; try again in a moment"}},
		{Status: http.StatusInternalServerError, NetRefused: relay.NetRefused{Why: "the old hub couldn't read its WireGuard key"}},
	} {
		t.Run(strconv.Itoa(no.Status), func(t *testing.T) {
			h := newHubHome(t)
			was := pushMove
			t.Cleanup(func() { pushMove = was })
			tries := 0
			pushMove = func(*relay.NetworkClient, context.Context, relay.RosterPush) (*network.HubYes, error) {
				tries++
				e := no
				return nil, &e
			}
			old := roster(t, h.laptop).Relays[0]
			o := hubOf(t, h.laptop)
			err := h.laptop.MoveHub(ctxOf(t), h.admin, old.Address, o.entry(freeUDP(t)))
			var refused *MoveRefusedError
			if err == nil || errors.As(err, &refused) {
				t.Fatalf("a hub that said %q is taken for one that turned the move down: %v", no.Why, err)
			}
			if tries < 2 {
				t.Errorf("asked %d times", tries)
			}
		})
	}
}

// A hub taken over anyway that is a thief's (#577, 18): only the computer that
// used the sheet tells it, and only until it answers with anything but that it
// stands down. Then it is called no more, also after a restart: each call
// shows the thief where that computer is. The desktop, which only took the
// new version, never calls it. Nor does the laptop once its while is up.
func TestOnlyTheSheetsComputerTellsAHubTakenOutAndStopsAtANo(t *testing.T) {
	h := newHubHome(t)
	refuseMove(t)
	tells := 0
	h.old.srv.SetHubHooks(relay.HubHooks{Told: func(context.Context, []network.SignedRoster) bool { tells++; return false }})
	oldAt := h.oldAddr()
	o := hubOf(t, h.laptop)
	port := freeUDP(t)
	at, err := h.takeOverAnyway(h.laptop, o, port)
	if err != nil {
		t.Fatal(err)
	}
	o.found(at)
	// The desktop takes the new version where the old hub's name leads.
	h.desktop.SetHubAt(oldAt, append([]string{at}, h.old.at...))
	if !asksNew(t, h.desktop) {
		t.Fatal("the desktop didn't take the new hub")
	}
	if olds, _, err := h.desktop.oldHubs(); err != nil || len(olds) != 0 {
		t.Fatalf("the desktop, which didn't sign it, has old hubs to tell: %+v, %v", olds, err)
	}
	if left, err := h.desktop.TellOldHubs(ctxOf(t)); left != 0 || err != nil || tells != 0 {
		t.Fatalf("the desktop told the old hub: %d left, %v, told %d times", left, err, tells)
	}
	// The laptop tells it once: it answers, and goes on.
	if left, err := h.laptop.TellOldHubs(ctxOf(t)); left != 0 || err != nil || tells != 1 {
		t.Fatalf("the laptop: %d left, %v, told %d times", left, err, tells)
	}
	if left, _ := h.laptop.TellOldHubs(ctxOf(t)); left != 0 || tells != 1 {
		t.Fatalf("after its answer the thief is called again: told %d times", tells)
	}
	// Kept over a restart: the laptop's folder says so.
	again, err := Open(h.laptop.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if olds, _, _ := again.oldHubs(); len(olds) != 0 {
		t.Fatalf("started again, the laptop has old hubs to tell: %+v", olds)
	}
}

// A hub taken out that doesn't answer is told for tellRemovedFor, and then no
// more.
func TestAHubTakenOutIsToldForAWhile(t *testing.T) {
	h := newHubHome(t)
	refuseMove(t)
	o := hubOf(t, h.laptop)
	port := freeUDP(t)
	at, err := h.takeOverAnyway(h.laptop, o, port)
	if err != nil {
		t.Fatal(err)
	}
	o.found(at)
	if olds, _, _ := h.laptop.oldHubs(); len(olds) != 1 {
		t.Fatalf("old hubs to tell: %+v", olds)
	}
	was := removedNow
	t.Cleanup(func() { removedNow = was })
	removedNow = func() time.Time { return time.Now().Add(tellRemovedFor + time.Minute) }
	if olds, _, _ := h.laptop.oldHubs(); len(olds) != 0 {
		t.Fatalf("after %v the old hub is still to be told: %+v", tellRemovedFor, olds)
	}
}

// Only a true no is a refusal (#577, 18): what kakel's own hub answers when it
// turns a move down, and a 4xx that no kakel hub answers. A 400 from a healthy
// hub out of step, a 409, a 429 and a 5xx are not.
func TestOnlyATrueNoIsARefusal(t *testing.T) {
	for status, want := range map[int]bool{
		http.StatusForbidden: true, http.StatusTeapot: true, http.StatusUnauthorized: true,
		http.StatusBadRequest: false, http.StatusConflict: false, http.StatusTooManyRequests: false,
		http.StatusNotFound: false, http.StatusInternalServerError: false, http.StatusServiceUnavailable: false,
	} {
		err := &relay.NetRefusedError{Status: status, NetRefused: relay.NetRefused{Why: "no"}}
		if got := refusedMove(err); got != want {
			t.Errorf("%d: refused %v, want %v", status, got, want)
		}
	}
}
