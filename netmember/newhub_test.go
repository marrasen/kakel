package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/testport"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// hubHome is a network whose hub, on another computer, is about to die or
// to move: a laptop and a desktop, both with an admin key.
type hubHome struct {
	t               *testing.T
	old             *serverHub
	code            network.RecoveryCode
	laptop, desktop *Member
	admin, admin2   ed25519.PrivateKey
}

func newHubHome(t *testing.T) *hubHome {
	t.Helper()
	h := &hubHome{t: t, old: startServerHub(t), admin: adminKey(t)}
	kakel := h.old.line.Kakel()
	rl := network.Relay{Address: network.HubAddress(), Pin: h.old.line.Pin,
		Hub:       &network.Hub{Device: kakel.ID, Port: h.old.line.Port},
		WireGuard: &network.RelayWG{Key: h.old.line.WireGuard, Port: h.old.line.Port}}
	var err error
	if h.laptop, h.code, err = Create(ctxOf(t), t.TempDir(), CreateRequest{Name: "Home", DeviceName: "laptop", Relay: rl,
		Claim: h.old.line.Token, Door: h.old.line.Door, LAN: h.old.line.LAN, HubKakel: &kakel, Admin: h.admin}); err != nil {
		t.Fatal(err)
	}
	onPaper(t, h.laptop, h.code)
	h.desktop, h.admin2 = joinAdmin(t, h.laptop, h.admin, "desktop")
	// What the invite told of the LAN is where a test's hub answers.
	h.desktop.SetHubAt(h.oldAddr(), h.old.at)
	h.syncAll()
	return h
}

// onPaper says that the code of the network m made is on paper. Until then m
// keeps it, also for a kakel started again.
func onPaper(t *testing.T, m *Member, code network.RecoveryCode) {
	t.Helper()
	again, err := Find(filepath.Dir(filepath.Dir(m.Dir)))
	if err != nil || again == nil {
		t.Fatalf("started again: %v %v", again, err)
	}
	if kept, ok := again.NewCode(); !ok || kept != code {
		t.Fatal("started again before its sheet was on paper, the network made has no code to show")
	}
	if err := m.ForgetNewCode(); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.NewCode(); ok {
		t.Fatal("on paper, the code is kept all the same")
	}
}

func (h *hubHome) oldAddr() string { return roster(h.t, h.laptop).Relays[0].Address }

func (h *hubHome) syncAll() {
	h.t.Helper()
	for _, m := range []*Member{h.laptop, h.desktop, h.laptop} {
		syncOK(h.t, m)
	}
}

func roster(t *testing.T, m *Member) *network.Roster {
	t.Helper()
	r, err := m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// ownHub is a hub in a kakel of the network, not running yet.
type ownHub struct {
	t     *testing.T
	m     *Member
	srv   *relay.NetworkServer
	dir   string
	heard []string
}

// hubOf makes a hub for m, with the network's door key.
func hubOf(t *testing.T, m *Member) *ownHub {
	t.Helper()
	dir := t.TempDir()
	srv, err := relay.NewNetworkServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return &ownHub{t: t, m: m, srv: srv, dir: dir}
}

// gather starts it on the old hub's port, gathering.
func (o *ownHub) gather(port int) {
	o.t.Helper()
	if err := o.srv.Gather(relay.Gathering{Key: o.m.Keys.Device,
		After:  func(after uint64) []network.SignedRoster { rs, _ := o.m.Store.Rosters(after); return rs },
		Roster: func() *network.Roster { r, _ := o.m.Roster(); return r },
		Heard:  func(d string) { o.heard = append(o.heard, d) },
		Swap:   func(ctx context.Context, _ string, rs []network.SignedRoster) { _ = o.m.HandRosters(ctx, rs) },
	}); err != nil {
		o.t.Fatal(err)
	}
	o.start(port)
}

func (o *ownHub) start(port int) {
	o.t.Helper()
	addr := (&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}).String()
	if _, err := o.srv.StartHub(addr, roster(o.t, o.m).DoorKey); err != nil {
		o.t.Fatal(err)
	}
}

// entry is how the roster will name it.
func (o *ownHub) entry(port int) network.Relay {
	rl := network.Relay{Address: network.HubAddress(), Pin: o.srv.Pin(), Hub: &network.Hub{Device: o.m.Info.Device, Port: port}}
	if key, ok := o.srv.WireGuardKey(); ok {
		rl.WireGuard = &network.RelayWG{Key: key[:], Port: port}
	}
	return rl
}

// found gives it the roster its kakel holds.
func (o *ownHub) found(at string) {
	o.t.Helper()
	if err := o.m.FoundHub(o.srv); err != nil {
		o.t.Fatal(err)
	}
	rl := roster(o.t, o.m).RelayByPin(o.srv.Pin())
	o.m.SetHubAt(rl.Address, []string{at})
	if err := o.m.FillHub(ctxOf(o.t), *rl); err != nil {
		o.t.Fatal(err)
	}
}

// asksNew has m call the hub's addresses, as one that lost its hub does.
func asksNew(t *testing.T, m *Member) bool {
	t.Helper()
	took, err := m.AskNewHubs(ctxOf(t))
	if err != nil && !hubWaits(err) {
		t.Fatal(err)
	}
	return took
}

// The desktop dies, and the laptop becomes the hub with the recovery
// sheet: the other kakels find it at the old address, take it with no
// question, and the code of the sheet is replaced.
func TestTheSheetMakesANewHub(t *testing.T) {
	h := newHubHome(t)
	port := h.old.line.Port
	was := roster(t, h.laptop)
	_ = h.old.srv.Close()
	o := hubOf(t, h.laptop)
	o.gather(port)
	if asksNew(t, h.desktop) {
		t.Fatal("a hub that gathers gave the desktop a newer roster")
	}
	if !slices.Contains(o.heard, h.desktop.Info.Device) {
		t.Fatalf("heard from %v, not the desktop", o.heard)
	}
	if roster(t, h.desktop).Version != was.Version {
		t.Fatal("gathering changed the roster")
	}
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: was.Relays[0].Address, Hub: o.entry(port), Code: &h.code}); err != nil {
		t.Fatal(err)
	}
	now := roster(t, h.laptop)
	if len(now.Relays) != 1 || now.Relays[0].Hub.Moves != 1 || now.Relays[0].Hub.Device != h.laptop.Info.Device {
		t.Fatalf("relays %+v", now.Relays)
	}
	if !bytes.Equal(now.DoorKey, was.DoorKey) {
		t.Fatal("the door key changed: a kakel that was away can't knock any more")
	}
	if fresh, ok := h.laptop.NewCode(); !ok || fresh == h.code {
		t.Fatal("the new recovery code isn't kept to be shown")
	}
	// Called again, as after a crash, nothing is signed anew.
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: was.Relays[0].Address, Hub: o.entry(port), Code: &h.code}); err != nil {
		t.Fatal(err)
	}
	if v := roster(t, h.laptop).Version; v != now.Version {
		t.Fatalf("called again, the roster went to version %d", v)
	}
	o.found(h.old.at[0])
	if !asksNew(t, h.desktop) {
		t.Fatal("the desktop didn't take the new hub")
	}
	if _, asks := h.desktop.HubAsks(); asks {
		t.Error("with the recovery code's word, the desktop asks")
	}
	got := roster(t, h.desktop)
	if !bytes.Equal(got.Hash(), now.Hash()) {
		t.Fatal("the desktop holds another roster")
	}
	h.desktop.SetHubAt(got.Relays[0].Address, h.old.at)
	syncOK(t, h.desktop)
	// The old code names no hub any more.
	if err := h.desktop.TakeOverHub(ctxOf(t), TakeOverHub{Old: got.Relays[0].Address, Hub: o.entry(port), Code: &h.code}); err != nil {
		t.Fatal("the hub named already isn't an error:", err)
	}
	thief := hubOf(t, h.desktop)
	if err := h.desktop.TakeOverHub(ctxOf(t), TakeOverHub{Old: got.Relays[0].Address, Hub: thief.entry(port), Code: &h.code}); err == nil {
		t.Fatal("the code used up named a hub")
	}
}

// Without the sheet, each other kakel asks before it takes the new hub:
// a no keeps the roster and isn't asked again, and a change of mind
// takes it.
func TestWithoutTheSheetEachKakelAsks(t *testing.T) {
	h := newHubHome(t)
	port := h.old.line.Port
	was := roster(t, h.laptop)
	_ = h.old.srv.Close()
	o := hubOf(t, h.laptop)
	o.gather(port)
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: was.Relays[0].Address, Hub: o.entry(port), Admin: h.admin}); err != nil {
		t.Fatal(err)
	}
	o.found(h.old.at[0])
	if asksNew(t, h.desktop) {
		t.Fatal("the desktop took a hub that an admin key alone names")
	}
	q, asks := h.desktop.HubAsks()
	if !asks || !q.Replaces || q.Device != h.laptop.Info.Device {
		t.Fatalf("the desktop asks %+v, %v", q, asks)
	}
	if got := q.Question("Home"); got != "laptop says it is Home's new hub. Did you do this?" {
		t.Errorf("it asks %q", got)
	}
	if strings.Contains(q.Where+q.Question("Home"), ".invalid") {
		t.Errorf("the question shows the made-up name: %q", q.Where)
	}
	// Handed over by the kakel itself, as two meet, it is no different.
	hello, ok := h.laptop.Hello()
	if !ok {
		t.Fatal("the laptop says nothing as it meets another")
	}
	if took, _, _ := h.desktop.Heard(ctxOf(t), hello); took {
		t.Fatal("met, the desktop took the hub with no yes")
	}
	if err := h.desktop.AnswerHub(q.Hash, false); err != nil {
		t.Fatal(err)
	}
	asksNew(t, h.desktop)
	if _, asks := h.desktop.HubAsks(); asks {
		t.Error("turned down, it asks again")
	}
	if roster(t, h.desktop).Version != was.Version {
		t.Fatal("a no changed the roster")
	}
	no, ok := h.desktop.HubTurnedDown()
	if !ok {
		t.Fatal("a no can't be changed")
	}
	if err := h.desktop.AnswerHub(no.Hash, true); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(roster(t, h.desktop).Hash(), roster(t, h.laptop).Hash()) {
		t.Fatal("a yes didn't take the new hub")
	}
	if _, ok := h.desktop.HubTurnedDown(); ok {
		t.Error("taken, it is still shown as turned down")
	}
	if err := h.desktop.AnswerHub(no.Hash, true); !errors.Is(err, ErrNoHubAsk) {
		t.Errorf("answered again: %v", err)
	}
}

// An address where nothing answers, as the old hub's at home, doesn't hold
// up the new hub next to it: a hub that wakes up has seconds to ask.
func TestANewHubBesideADeadAddressIsFoundAtOnce(t *testing.T) {
	h := newHubHome(t)
	port := h.old.line.Port
	was := roster(t, h.laptop)
	_ = h.old.srv.Close()
	o := hubOf(t, h.laptop)
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: was.Relays[0].Address, Hub: o.entry(port), Code: &h.code}); err != nil {
		t.Fatal(err)
	}
	o.start(port)
	o.found(h.old.at[0])
	dead, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dead.Close() }()
	h.desktop.SetHubAt(was.Relays[0].Address, append([]string{dead.LocalAddr().String()}, h.old.at...))
	began := time.Now()
	if !asksNew(t, h.desktop) {
		t.Fatal("the new hub wasn't found")
	}
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("the dead address held the new hub up for %v", took)
	}
}

// A stranger with the door key alone, whose hub answers at the old one's
// address, is told nothing and gives nothing.
func TestAStrangersHubIsHungUpOn(t *testing.T) {
	h := newHubHome(t)
	port := h.old.line.Port
	_ = h.old.srv.Close()
	was := roster(t, h.desktop)
	dir := t.TempDir()
	claim, err := relay.NewNetworkClaim(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := relay.NewNetworkServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.StartHub(h.old.at[0], was.DoorKey); err != nil {
		t.Fatal(err)
	}
	if took, err := h.desktop.AskNewHubs(ctxOf(t)); took || err == nil {
		t.Fatalf("an empty hub: %v, %v", took, err)
	}
	// One that has a network of its own, with the desktop's key in it.
	me, _ := was.Device(h.desktop.Info.Device)
	fake := network.Roster{Network: was.Network, Version: 1, Devices: []network.Device{me}, Admins: []ed25519.PublicKey{h.admin2.Public().(ed25519.PublicKey)},
		RecoveryKey: was.RecoveryKey, RecoveryBoxKey: was.RecoveryBoxKey, Epoch: 1, KeyCheck: was.KeyCheck, DoorKey: was.DoorKey,
		Relays: []network.Relay{{Address: network.HubAddress(), Pin: s.Pin(), Hub: &network.Hub{Device: me.ID, Port: port}}}}
	sr, _, err := network.Sign(fake, adminKeyOf(h))
	if err != nil {
		t.Fatal(err)
	}
	c := (relay.HubShown{At: h.old.at[0], Pin: s.Pin()}).Client(h.desktop.Keys.Device, was.DoorKey)
	defer c.Close()
	if _, err := c.PushRosters(ctxOf(t), relay.RosterPush{Rosters: []network.SignedRoster{sr}, Claim: claim}); err != nil {
		t.Fatal(err)
	}
	if took, _ := h.desktop.AskNewHubs(ctxOf(t)); took {
		t.Fatal("a hub with a chain of its own was taken")
	}
	if _, asks := h.desktop.HubAsks(); asks {
		t.Error("a chain of its own is asked about")
	}
	if !bytes.Equal(roster(t, h.desktop).Hash(), was.Hash()) {
		t.Fatal("the roster changed")
	}
}

func adminKeyOf(h *hubHome) ed25519.PrivateKey { return h.admin2 }

// A kakel removed can't name a hub: not to one that knows of the removal,
// and to one that was away throughout only after a yes.
func TestARemovedKakelNamesNoHub(t *testing.T) {
	h := newHubHome(t)
	server := join(t, h.laptop, h.admin, network.RoleServer, "server")
	server.SetHubAt(h.oldAddr(), h.old.at)
	h.syncAll()
	syncOK(t, server)
	away := roster(t, server)
	thief := hubOf(t, h.desktop)
	if _, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Admin: h.admin}); err != nil {
		t.Fatal(err)
	}
	// Signed on the roster from before the removal, on its own store.
	if err := h.desktop.TakeOverHub(ctxOf(t), TakeOverHub{Old: away.Relays[0].Address, Hub: thief.entry(h.old.line.Port), Admin: h.admin2}); err != nil {
		t.Fatal(err)
	}
	theirs, err := h.desktop.Store.Rosters(away.Version)
	if err != nil || len(theirs) != 1 {
		t.Fatalf("%d versions, %v", len(theirs), err)
	}
	if err := h.laptop.HandRosters(ctxOf(t), theirs); err == nil {
		t.Error("the laptop, which removed it, took its hub")
	}
	if _, asks := h.laptop.HubAsks(); asks {
		t.Error("the laptop asks about a removed kakel's hub")
	}
	if err := server.HandRosters(ctxOf(t), theirs); !hubWaits(err) {
		t.Errorf("the server, which was away, said %v", err)
	}
	if r := roster(t, server); r.Version != away.Version {
		t.Fatalf("the server, which was away, took it: version %d", r.Version)
	}
	// Once it hears of the removal, the question is gone.
	if _, asks := server.HubAsks(); !asks {
		t.Fatal("the server doesn't ask")
	}
	syncOK(t, server)
	if _, in := roster(t, server).Device(h.desktop.Info.Device); in {
		t.Fatal("the server didn't hear of the removal")
	}
	if _, asks := server.HubAsks(); asks {
		t.Error("the server still asks about a removed kakel's hub")
	}
}

// Both alive, the hub moves with the old one's yes: nobody is asked, the
// phones' key stays, and what the old hub took last is there.
func TestMoveTheHubHere(t *testing.T) {
	h := newHubHome(t)
	port := freeUDP(t)
	was := roster(t, h.laptop)
	o := hubOf(t, h.laptop)
	rl := o.entry(port)
	rl.WireGuard = nil
	if err := h.laptop.MoveHub(ctxOf(t), h.admin, was.Relays[0].Address, rl); err != nil {
		t.Fatal(err)
	}
	if !h.laptop.MovingHub() || !h.old.srv.HandedOver() {
		t.Fatal("the old hub doesn't hold its place open for the new one")
	}
	got, err := h.laptop.GoOnMoving(ctxOf(t))
	if err != nil || got.Gone {
		t.Fatalf("%+v, %v", got, err)
	}
	if err := relay.KeepWireGuardKey(o.dir, got.WireGuard); err != nil {
		t.Fatal(err)
	}
	o.start(port)
	at := (&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}).String()
	o.found(at)
	if key, ok := o.srv.WireGuardKey(); !ok || !bytes.Equal(key[:], was.Relays[0].WireGuard.Key) {
		t.Error("the phones' key changed: their codes are dead")
	}
	now := roster(t, h.laptop)
	if w := now.Relays[0].WireGuard; w == nil || !bytes.Equal(w.Key, was.Relays[0].WireGuard.Key) || w.Port != port {
		t.Errorf("the roster's WireGuard: %+v", w)
	}
	if err := h.laptop.MoveDone(ctxOf(t)); err != nil {
		t.Fatal(err)
	}
	if h.laptop.MovingHub() {
		t.Error("done, the move is still under way")
	}
	// The desktop hears of it from the old hub, and asks nothing.
	_, err = h.desktop.Pull(ctxOf(t))
	if r := roster(t, h.desktop); !bytes.Equal(r.Hash(), now.Hash()) {
		t.Fatalf("the desktop holds version %d, not %d: %v", r.Version, now.Version, err)
	}
	if _, asks := h.desktop.HubAsks(); asks {
		t.Error("a planned move asks")
	}
}

// freeUDP is a port for a hub to start on later: one the system hands
// out to nobody by itself meanwhile.
func freeUDP(t *testing.T) int {
	t.Helper()
	return testport.UDP(t)
}

// cutMove has the move cut as the version goes to the old hub: after it
// took it, or before.
func cutMove(t *testing.T, took bool) {
	t.Helper()
	was := pushMove
	t.Cleanup(func() { pushMove = was })
	pushMove = func(c *relay.NetworkClient, ctx context.Context, p relay.RosterPush) (*network.HubYes, error) {
		if took {
			if _, err := was(c, ctx, p); err != nil {
				return nil, err
			}
		}
		return nil, errors.New("cut off")
	}
}

// The move is cut as the old hub takes the version: it took it, or never
// did. Either way one kakel is the hub, and going on finds out which.
func TestAMoveCutAtTheOldHub(t *testing.T) {
	for _, took := range []bool{true, false} {
		h := newHubHome(t)
		was := roster(t, h.laptop)
		o := hubOf(t, h.laptop)
		cutMove(t, took)
		err := h.laptop.MoveHub(ctxOf(t), h.admin, was.Relays[0].Address, o.entry(freeUDP(t)))
		if took != (err == nil) {
			t.Fatalf("took %v: %v", took, err)
		}
		if took != h.old.srv.HandedOver() || took != h.laptop.MovingHub() {
			t.Fatalf("took %v: the old hub gave its place up %v, and the move is under way %v", took, h.old.srv.HandedOver(), h.laptop.MovingHub())
		}
		if took {
			if _, err := h.laptop.GoOnMoving(ctxOf(t)); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if _, err := h.laptop.GoOnMoving(ctxOf(t)); !errors.Is(err, ErrNotMoved) {
			t.Fatalf("never taken, going on said %v", err)
		}
		if roster(t, h.laptop).Version != was.Version {
			t.Fatal("never taken, the laptop's roster changed")
		}
		// Tried again, it goes through.
		pushMove = (*relay.NetworkClient).MoveHub
		if err := h.laptop.MoveHub(ctxOf(t), h.admin, was.Relays[0].Address, o.entry(freeUDP(t))); err != nil {
			t.Fatal(err)
		}
	}
}

// The kakel stops after it kept the move and before it knows whether the
// old hub took it: started again, it asks the old hub, and an old hub
// that doesn't answer leaves it open.
func TestAMoveGoesOnAfterAStop(t *testing.T) {
	h := newHubHome(t)
	was := roster(t, h.laptop)
	o := hubOf(t, h.laptop)
	if err := h.laptop.MoveHub(ctxOf(t), h.admin, was.Relays[0].Address, o.entry(freeUDP(t))); err != nil {
		t.Fatal(err)
	}
	// As if this kakel had stopped before it kept the version.
	var newest string
	if err := filepath.WalkDir(h.laptop.Dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Base(filepath.Dir(p)) == "roster" {
			newest = p
		}
		return err
	}); err != nil || newest == "" {
		t.Fatalf("no roster is kept: %v", err)
	}
	if err := os.Remove(newest); err != nil {
		t.Fatal(err)
	}
	if roster(t, h.laptop).Version != was.Version {
		t.Fatal("the test didn't take the version back")
	}
	got, err := h.laptop.GoOnMoving(ctxOf(t))
	if err != nil || got.Gone || len(got.WireGuard) == 0 {
		t.Fatalf("%+v, %v", got, err)
	}
	if roster(t, h.laptop).RelayByPin(o.srv.Pin()) == nil {
		t.Fatal("going on, the laptop isn't the hub")
	}
}

// The old hub dies right after it gave its place up: the new one goes on
// without its WireGuard key, and says so.
func TestAMoveWhoseOldHubDies(t *testing.T) {
	h := newHubHome(t)
	waits := handTries
	t.Cleanup(func() { handTries = waits })
	handTries = []time.Duration{0}
	o := hubOf(t, h.laptop)
	if err := h.laptop.MoveHub(ctxOf(t), h.admin, h.oldAddr(), o.entry(freeUDP(t))); err != nil {
		t.Fatal(err)
	}
	_ = h.old.srv.Close()
	got, err := h.laptop.GoOnMoving(ctxOf(t))
	if err != nil || !got.Gone {
		t.Fatalf("%+v, %v", got, err)
	}
}

// Another kakel changes the roster as the hub moves: the move is made
// again on the newer one, and the change isn't lost.
func TestAMoveKeepsAChangeMadeMeanwhile(t *testing.T) {
	h := newHubHome(t)
	server := join(t, h.laptop, h.admin, network.RoleServer, "server")
	h.syncAll()
	was := pushMove
	t.Cleanup(func() { pushMove = was })
	once := false
	pushMove = func(c *relay.NetworkClient, ctx context.Context, p relay.RosterPush) (*network.HubYes, error) {
		if !once {
			once = true
			if _, err := h.desktop.Remove(ctx, RemoveRequest{Device: server.Info.Device, Admin: h.admin2}); err != nil {
				t.Error(err)
			}
		}
		return was(c, ctx, p)
	}
	o := hubOf(t, h.laptop)
	if err := h.laptop.MoveHub(ctxOf(t), h.admin, h.oldAddr(), o.entry(freeUDP(t))); err != nil {
		t.Fatal(err)
	}
	r := roster(t, h.laptop)
	if _, in := r.Device(server.Info.Device); in || r.RelayByPin(o.srv.Pin()) == nil {
		t.Fatalf("the removal was lost (%v), or the hub didn't move", in)
	}
}

// Two kakels move the hub at once: one does, and the other is told.
func TestTwoKakelsMoveTheHubAtOnce(t *testing.T) {
	h := newHubHome(t)
	a, b := hubOf(t, h.laptop), hubOf(t, h.desktop)
	old := h.oldAddr()
	errs := make(chan error, 2)
	pa, pb := freeUDP(t), freeUDP(t)
	go func() { errs <- h.laptop.MoveHub(ctxOf(t), h.admin, old, a.entry(pa)) }()
	go func() { errs <- h.desktop.MoveHub(ctxOf(t), h.admin2, old, b.entry(pb)) }()
	one, two := <-errs, <-errs
	if (one == nil) == (two == nil) {
		t.Fatalf("both or neither moved the hub: %v, %v", one, two)
	}
}

// An old hub that wakes up is told, and stands down when its kakel holds
// the roster that names it no more. Then it is called no more.
func TestAnOldHubThatWakesUpIsTold(t *testing.T) {
	h := newHubHome(t)
	nas := h.old.joinOwn(t, t.TempDir())
	port := h.old.line.Port
	was := roster(t, h.laptop)
	o := hubOf(t, h.laptop)
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: was.Relays[0].Address, Hub: o.entry(port), Code: &h.code}); err != nil {
		t.Fatal(err)
	}
	// It still runs, and its kakel holds the old roster.
	stood := func() bool { return roster(t, nas).RelayByPin(h.old.srv.Pin()) == nil }
	h.old.srv.SetHubHooks(relay.HubHooks{Told: func(ctx context.Context, rs []network.SignedRoster) bool {
		_ = nas.HandRosters(ctx, rs)
		return stood()
	}})
	if stood() {
		t.Fatal("the old hub knows already")
	}
	left, err := h.laptop.TellOldHubs(ctxOf(t))
	if left != 0 || !stood() {
		t.Fatalf("%d old hubs left, stands down %v: %v", left, stood(), err)
	}
	_ = h.old.srv.Close()
	if left, err := h.laptop.TellOldHubs(ctxOf(t)); left != 0 || err != nil {
		t.Errorf("one that stands down is called again: %d, %v", left, err)
	}
}

// Removing the kakel that runs the only hub is refused; with another hub
// there, its hub goes off the roster with it.
func TestRemoveAKakelThatIsTheHub(t *testing.T) {
	h := newHubHome(t)
	nas := h.old.line.Kakel().ID
	if _, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: nas, Admin: h.admin}); !errors.Is(err, ErrIsHub) {
		t.Fatalf("removing the only hub said %v", err)
	}
	if _, in := roster(t, h.laptop).Device(nas); !in {
		t.Fatal("refused, the kakel is gone all the same")
	}
	second := startServerHub(t)
	if err := h.laptop.AddHub(ctxOf(t), second.line, h.admin); err != nil {
		t.Fatal(err)
	}
	if _, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: nas, Admin: h.admin}); err != nil {
		t.Fatal(err)
	}
	r := roster(t, h.laptop)
	if _, in := r.Device(nas); in || len(r.Relays) != 1 || !bytes.Equal(r.Relays[0].Pin, second.line.Pin) {
		t.Fatalf("a kakel removed goes on as a hub: %+v", r.Relays)
	}
}

// Two kakels become the hub at once, one with the sheet and one without:
// the sheet's wins on both, with no relay to ask, once the dead hub was
// waited for.
func TestTheSheetWinsOverAnAdminKey(t *testing.T) {
	h := newHubHome(t)
	port := h.old.line.Port
	old := h.oldAddr()
	_ = h.old.srv.Close()
	a, b := hubOf(t, h.laptop), hubOf(t, h.desktop)
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: a.entry(port), Code: &h.code}); err != nil {
		t.Fatal(err)
	}
	if err := h.desktop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: b.entry(port), Admin: h.admin2}); err != nil {
		t.Fatal(err)
	}
	rs, err := h.laptop.Store.Rosters(0)
	if err != nil {
		t.Fatal(err)
	}
	_ = h.desktop.HandRosters(ctxOf(t), rs)
	if took, _ := h.desktop.SettleFork(ctxOf(t)); took {
		t.Fatal("the fork was taken at once, with relays unread")
	}
	if roster(t, h.desktop).RelayByPin(a.srv.Pin()) != nil {
		t.Fatal("handed over, the fork was taken at once, with relays unread")
	}
	t.Cleanup(SetNow(func() time.Time { return time.Now().Add(ForkWaitLong + time.Minute) }))
	if took, err := h.desktop.SettleFork(ctxOf(t)); !took {
		t.Fatalf("a dead hub holds the fork up for ever: %v", err)
	}
	if !bytes.Equal(roster(t, h.desktop).Hash(), roster(t, h.laptop).Hash()) {
		t.Fatal("the two don't agree")
	}
}

// The hub's computer is lost, and the desktop takes its place in another place,
// which the home's name doesn't lead to. A server elsewhere doesn't find it at
// the old addresses; given the new one, as kakel -serve -hub-at does, it does
// (#475).
func TestAServerFindsAHubElsewhereByHubAt(t *testing.T) {
	h := newHubHome(t)
	server := join(t, h.laptop, h.admin, network.RoleServer, "server")
	server.SetHubAt(h.oldAddr(), h.old.at)
	h.syncAll()
	syncOK(t, server)
	old := h.oldAddr()
	_ = h.old.srv.Close()
	// Another place: another address, here another port.
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := pc.LocalAddr().(*net.UDPAddr).Port
	_ = pc.Close()
	o := hubOf(t, h.desktop)
	o.gather(port)
	if err := h.desktop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: o.entry(port), Code: &h.code, Admin: h.admin2}); err != nil {
		t.Fatal(err)
	}
	if err := h.desktop.FoundHub(o.srv); err != nil {
		t.Fatal(err)
	}
	if asksNew(t, server) {
		t.Fatal("the server found the hub at the old addresses: the test is no other place")
	}
	server.SetHubAt(old, []string{(&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}).String()})
	if !asksNew(t, server) {
		t.Fatal("given the new address, the server doesn't find the hub")
	}
	if roster(t, server).RelayByPin(o.srv.Pin()) == nil {
		t.Error("the server's roster doesn't name the new hub")
	}
}
