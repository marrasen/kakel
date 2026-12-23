package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	json "encoding/json/v2"
	"errors"
	"fmt"
	mrand "math/rand"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// What a stolen laptop, not removed yet, can do with its admin key alone:
// the desktop of hubHome plays it. These must hold whatever it signs:
//
//	A. It cuts nobody off from a hub that is alive, nor the hub's own
//	   kakel, and turns no phone of the hub away.
//	B. The user removes it with the recovery sheet, knowing no address, as
//	   long as one hub that is alive is reached. An admin key does it in the
//	   ordinary case.
//	C. The network is the list its user was shown, with what they ticked,
//	   once the sheet signed. Whom any side took off lately or let in is in
//	   that list, or it says why that can't be known.

// gates are the two doors of a hub a version goes in by.
var gates = map[string]func(c *relay.NetworkClient, t *testing.T, base uint64, rs []network.SignedRoster) error{
	"a push": func(c *relay.NetworkClient, t *testing.T, base uint64, rs []network.SignedRoster) error {
		_, err := c.PushRosters(ctxOf(t), relay.RosterPush{Base: base, Rosters: rs})
		return err
	},
	"asked for its yes": func(c *relay.NetworkClient, t *testing.T, base uint64, rs []network.SignedRoster) error {
		_, err := c.MoveHub(ctxOf(t), relay.RosterPush{Base: base, Rosters: rs})
		return err
	},
}

// A stolen laptop can't say that the hub is reached elsewhere, by another
// port, name or key for phones: the hub knows better. So the laptop goes on
// syncing, and removes the stolen one.
func TestAHubIsNotPutElsewhere(t *testing.T) {
	h := newHubHome(t)
	was := roster(t, h.laptop)
	evil := hubOf(t, h.desktop).entry(4242)
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for what, edit := range map[string]func(*network.Relay){
		"on another port":               func(rl *network.Relay) { rl.Hub.Port = 4242 },
		"by another name in the roster": func(rl *network.Relay) { rl.Address = network.HubAddress() },
		"with another key for phones":   func(rl *network.Relay) { rl.WireGuard.Key = key.Public().(ed25519.PublicKey) },
		"with another port for phones":  func(rl *network.Relay) { rl.WireGuard.Port = 4242 },
		"with no phones":                func(rl *network.Relay) { rl.WireGuard = nil },
		"all of it": func(rl *network.Relay) {
			rl.Address, rl.Hub.Port, rl.Hub.Hosts, rl.WireGuard = network.HubAddress(), 4242, []string{"127.0.0.1"}, evil.WireGuard
		},
	} {
		sr := h.byThief(was, func(r *network.Roster) { edit(&r.Relays[0]) })
		for door, push := range gates {
			c := h.desktop.ClientOf(was.Relays[0])
			err := push(c, t, was.Version, []network.SignedRoster{sr})
			c.Close()
			var ref *relay.NetRefusedError
			if !errors.As(err, &ref) {
				t.Errorf("%s: the hub took that it is %s: %v", door, what, err)
			}
		}
	}
	syncOK(t, h.laptop)
	if _, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Admin: h.admin}); err != nil {
		t.Errorf("the stolen laptop isn't removed: %v", err)
	}
}

// What the app offers from any laptop goes on by the hub's own yes: a new
// public name, its key for phones as it gives it, the host phones use, and
// TCP. No kakel asks about it.
func TestAHubSaysYesToWhatIsTrue(t *testing.T) {
	h := newHubHome(t)
	rl := roster(t, h.laptop).Relays[0]
	wg := *rl.WireGuard
	wg.Host = "phones.example.net"
	for what, do := range map[string]func() error{
		"a new name": func() error { return h.laptop.SetHubHostFirst(ctxOf(t), h.admin, rl.Address, "home.example.net") },
		"TCP":        func() error { return h.laptop.SetRelayHubTCP(ctxOf(t), h.admin, rl.Address, true) },
		"the host for phones": func() error {
			return h.laptop.SetRelayWireGuard(ctxOf(t), h.admin, rl.Address, wg)
		},
	} {
		was := roster(t, h.desktop)
		// The names the other round of the map put there.
		if err := do(); err != nil && !strings.Contains(err.Error(), "no public name") {
			t.Errorf("%s: %v", what, err)
		}
		if err := handOver(t, h.laptop, h.desktop, was.Version); err != nil {
			t.Errorf("%s, handed over by the laptop: %v", what, err)
		}
	}
	// A stolen laptop takes none of the names away.
	if err := h.laptop.SetHubHostFirst(ctxOf(t), h.admin, rl.Address, "home.example.net"); err != nil {
		t.Fatal(err)
	}
	now := roster(t, h.laptop)
	sr := h.byThief(now, func(r *network.Roster) { r.Relays[0].Hub.Hosts = []string{"thief.example.net"} })
	if err := h.thiefAsksYes(now.Version, sr); err == nil || !strings.Contains(err.Error(), "takes the name home.example.net off") {
		t.Errorf("a name taken off the hub: %v", err)
	}
}

// plainHome is hubHome with a plain relay alone, and no hub.
func plainHome(t *testing.T) *hubHome {
	t.Helper()
	h := &hubHome{t: t, admin: adminKey(t)}
	tr := startRelay(t)
	var err error
	if h.laptop, h.code, err = Create(ctxOf(t), t.TempDir(), CreateRequest{Name: "Home", DeviceName: "laptop", Relay: tr.rl,
		Claim: tr.claim, Admin: h.admin}); err != nil {
		t.Fatal(err)
	}
	h.desktop, h.admin2 = joinAdmin(t, h.laptop, h.admin, "desktop")
	h.syncAll()
	return h
}

// A plain relay isn't made the stolen laptop's hub: then removing that
// laptop would take the network's only relay off, and be refused, with the
// sheet too.
func TestAPlainRelayIsNotMadeAComputersHub(t *testing.T) {
	for _, way := range []string{"admin key", "sheet"} {
		t.Run(way, func(t *testing.T) {
			h := plainHome(t)
			was := roster(t, h.laptop)
			sr := h.byThief(was, func(r *network.Roster) {
				r.Relays[0].Hub = &network.Hub{Device: h.desktop.Info.Device, Port: 4242, TCP: true}
				r.DoorKey = bytes.Repeat([]byte{3}, network.DoorKeySize)
			})
			if err := h.thiefPushes(was.Version, sr); err == nil {
				t.Error("the relay took that it is the stolen laptop's hub")
			}
			syncOK(t, h.laptop)
			req := RemoveRequest{Device: h.desktop.Info.Device, Admin: h.admin}
			if way == "sheet" {
				req.Admin, req.Code = nil, &h.code
			}
			if _, err := h.laptop.Remove(ctxOf(t), req); err != nil {
				t.Errorf("the stolen laptop isn't removed: %v", err)
			}
		})
	}
}

// olderFirst puts a plain relay before h's hubs, which holds a version of
// the stolen laptop's that no relay of now takes: the first hub gone. An
// older kakel-relay takes such a one, and so does one claimed with it. The
// laptop's user said No to it.
func olderFirst(t *testing.T, h *hubHome) (stop func()) {
	t.Helper()
	tr := startRelay(t)
	hub := roster(t, h.laptop).Relays[0]
	first := func() {
		if err := h.laptop.changeRelays(ctxOf(t), h.admin, []network.Relay{hub}, func(next *network.Roster) bool {
			next.Relays = append([]network.Relay{tr.rl}, next.Relays...)
			return true
		}); err != nil {
			t.Fatal(err)
		}
	}
	first()
	now := roster(t, h.laptop)
	chain, err := h.laptop.Store.Rosters(0)
	if err != nil {
		t.Fatal(err)
	}
	bad := h.byThief(now, func(r *network.Roster) { r.Relays = slices.Delete(r.Relays, 1, 2) })
	c := h.desktop.ClientOf(tr.rl)
	_, err = c.PushRosters(ctxOf(t), relay.RosterPush{Rosters: append(chain, bad), Claim: tr.claim})
	c.Close()
	if err != nil {
		t.Fatal(err)
	}
	c = h.laptop.ClientOf(tr.rl)
	_, _, _ = h.laptop.Sync(ctxOf(t), c, 0)
	c.Close()
	q, asks := h.laptop.HubAsks()
	if !asks || !q.Drops {
		t.Fatalf("the laptop asks %+v, %v", q, asks)
	}
	if err := h.laptop.AnswerHub(q.Hash, false); err != nil {
		t.Fatal(err)
	}
	return tr.stop
}

// After a No, a relay that holds the version turned down comes first, and
// bars nothing: the stolen laptop is removed through the next one, and it is
// said what to do about the first. With that one alone, the words say that
// the sheet does it, and it does.
func TestAVersionTurnedDownBarsNoRemoval(t *testing.T) {
	// The hub that is gone is asked many times over, and says nothing.
	was, silent := answerWithin, readSilent
	t.Cleanup(func() { answerWithin, readSilent = was, silent })
	answerWithin, readSilent = 3*time.Second, 3*time.Second
	t.Run("a hub beside it", func(t *testing.T) {
		h := newHubHome(t)
		olderFirst(t, h)
		out, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Admin: h.admin})
		if err != nil {
			t.Fatalf("the stolen laptop isn't removed: %v", err)
		}
		if !slices.ContainsFunc(out.Problems, func(p string) bool { return strings.Contains(p, "Take that hub off") }) {
			t.Errorf("nothing says what to do about the first relay: %q", out.Problems)
		}
		rl := roster(t, h.laptop).Relays[1]
		c := h.desktop.ClientOf(rl)
		defer c.Close()
		if _, err := c.Rosters(ctxOf(t), 0); err == nil {
			t.Error("the hub lets the stolen laptop in")
		}
		// And that works.
		if err := h.laptop.RemoveRelay(ctxOf(t), roster(t, h.laptop).Relays[0].Address, h.admin); err != nil {
			t.Errorf("taking that relay off: %v", err)
		}
	})
	t.Run("alone", func(t *testing.T) {
		h := newHubHome(t)
		olderFirst(t, h)
		_ = h.old.srv.Close()
		_, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Admin: h.admin})
		if err == nil || !strings.Contains(err.Error(), "The recovery sheet does") {
			t.Fatalf("with no hub reached, it says %v", err)
		}
		if _, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code}); err != nil {
			t.Errorf("with the sheet: %v", err)
		}
	})
}

// partedThree is a split the stolen laptop took part in: the laptop and the
// desktop each became the hub while the old one was dead, and the desktop's
// side then removed the stolen one. It returns the parent too.
func partedThree(t *testing.T) (h *hubHome, stolen *Member, key ed25519.PrivateKey, parent *network.Roster) {
	t.Helper()
	h = newHubHome(t)
	stolen, key = joinAdmin(t, h.laptop, h.admin, "stolen")
	h.syncAll()
	parent = roster(t, h.laptop)
	port, old := h.old.line.Port, h.oldAddr()
	_ = h.old.srv.Close()
	a, b := hubOf(t, h.laptop), hubOf(t, h.desktop)
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: a.entry(port), Admin: h.admin}); err != nil {
		t.Fatal(err)
	}
	if err := h.desktop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: b.entry(port), Admin: h.admin2}); err != nil {
		t.Fatal(err)
	}
	if err := h.desktop.Store.PutRoster(h.byThief(roster(t, h.desktop), func(r *network.Roster) { r.Drop(stolen.Info.Device) })); err != nil {
		t.Fatal(err)
	}
	return h, stolen, key, parent
}

// signedBy is the version after cur, edited, signed with key.
func signedBy(t *testing.T, cur *network.Roster, key ed25519.PrivateKey, edit func(*network.Roster)) network.SignedRoster {
	t.Helper()
	n := cur.Next()
	edit(&n)
	sr, _, err := network.Sign(n, key)
	if err != nil {
		t.Fatal(err)
	}
	return sr
}

// The stolen laptop hides that the other side removed it, by handing over a
// side of its own, as many times as it likes: the removal is shown still.
func TestAStolenLaptopHidesNoRemoval(t *testing.T) {
	h, stolen, key, parent := partedThree(t)
	if err := handOver(t, h.desktop, h.laptop, 0); err == nil {
		t.Fatal("no split")
	}
	first, ok := h.laptop.Split()
	if !ok || !slices.Equal(first.Removed, []string{"stolen"}) {
		t.Fatalf("the split is shown as %+v, %v", first, ok)
	}
	held, err := h.laptop.Store.Rosters(0)
	if err != nil {
		t.Fatal(err)
	}
	base := held[:len(held)-1]
	for i := range 3 * mostSides {
		own := signedBy(t, parent, key, func(r *network.Roster) {
			r.PhoneNames = true
			r.Relays[0].Hub.Port = 5000 + i
		})
		_ = h.laptop.HandRosters(ctxOf(t), append(slices.Clone(base), own))
	}
	sp, ok := h.laptop.Split()
	if !ok || !slices.Equal(sp.Removed, []string{"stolen"}) || sp.By != first.By || !sp.More {
		t.Fatalf("after the stolen one's own sides, the split is shown as %+v, %v", sp, ok)
	}
	// The side that removed is among those kept, and no more than the limit.
	kept := h.laptop.readHubs().Split
	if len(kept.Sides) != mostSides || !slices.ContainsFunc(kept.Sides, func(sd splitSide) bool { return sd.removes(held) }) {
		t.Errorf("%d sides kept, and the one that removed isn't one of them", len(kept.Sides))
	}
	// Settled, every side but this one is undone, also the desktop's.
	if _, err := h.laptop.HealSplit(ctxOf(t), h.code, nil, Unlocked{}, false); err != nil {
		t.Fatal(err)
	}
	if sp, ok := h.laptop.Split(); ok {
		t.Errorf("settled, it still shows %+v", sp)
	}
	_ = stolen
}

// A side that let somebody in, and hid that after, is shown with them. So is
// a kakel taken off and let in again.
func TestAStolenLaptopHidesNobodyLetIn(t *testing.T) {
	h, _, key, parent := partedThree(t)
	held, err := h.laptop.Store.Rosters(0)
	if err != nil {
		t.Fatal(err)
	}
	base := held[:len(held)-1]
	k, err := NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	guest := k.Line(network.RoleServer)
	in := signedBy(t, parent, key, func(r *network.Roster) { r.Devices = append(r.Devices, guest) })
	out := signedBy(t, opened(t, in), key, func(r *network.Roster) { r.Drop(guest.ID) })
	_ = h.laptop.HandRosters(ctxOf(t), append(slices.Clone(base), in, out))
	want := []string{"kakel " + shortID(guest.ID)}
	if sp, ok := h.laptop.Split(); !ok || !slices.Equal(sp.Added, want) {
		t.Fatalf("shown as %+v, %v", sp, ok)
	}
	plain := signedBy(t, parent, key, func(r *network.Roster) { r.PhoneNames = true })
	_ = h.laptop.HandRosters(ctxOf(t), append(slices.Clone(base), plain))
	if sp, ok := h.laptop.Split(); !ok || !slices.Equal(sp.Added, want) {
		t.Fatalf("after another side, shown as %+v, %v", sp, ok)
	}
}

// Two sides handed over in turn don't have the split change each time: what
// was shown once stands, and settles it.
func TestASplitHandedOverInTurnIsSettled(t *testing.T) {
	h, _, key, parent := partedThree(t)
	held, err := h.laptop.Store.Rosters(0)
	if err != nil {
		t.Fatal(err)
	}
	base := held[:len(held)-1]
	var sides [][]network.SignedRoster
	for i := range 2 {
		sides = append(sides, append(slices.Clone(base), signedBy(t, parent, key, func(r *network.Roster) { r.Relays[0].Hub.Port = 6000 + i })))
	}
	for _, rs := range sides {
		_ = h.laptop.HandRosters(ctxOf(t), rs)
	}
	_ = handOver(t, h.desktop, h.laptop, 0)
	seen := shownOf(h.laptop)
	for range 5 {
		for _, rs := range sides {
			_ = h.laptop.HandRosters(ctxOf(t), rs)
			if now := shownOf(h.laptop); now != seen {
				t.Fatal("the same two sides are shown as another split")
			}
		}
	}
	if _, err := h.laptop.HealSplit(ctxOf(t), h.code, nil, Unlocked{}, false); err != nil {
		t.Fatal(err)
	}
}

// A side that parted before the sheet was used here has lost, so it is no
// split, and keeps no other from being settled.
func TestAnOldSideKeepsNoOtherFromBeingSettled(t *testing.T) {
	h := newHubHome(t)
	parent := roster(t, h.laptop)
	held, err := h.laptop.Store.Rosters(0)
	if err != nil {
		t.Fatal(err)
	}
	// This side goes on, and the sheet removes a server.
	gone := join(t, h.laptop, h.admin, network.RoleServer, "server")
	out, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: gone.Info.Device, Code: &h.code})
	if err != nil {
		t.Fatal(err)
	}
	old := signedBy(t, parent, h.admin2, func(r *network.Roster) { r.PhoneNames = true })
	_ = h.laptop.HandRosters(ctxOf(t), append(slices.Clone(held), old))
	if sp, ok := h.laptop.Split(); ok {
		t.Fatalf("a side from before the sheet is shown as %+v", sp)
	}
	// And then parts again.
	now := roster(t, h.laptop)
	mine := signedBy(t, now, h.admin, func(r *network.Roster) { r.PhoneNames = true })
	if held, err = h.laptop.Store.Rosters(0); err != nil {
		t.Fatal(err)
	}
	if err := h.laptop.Store.PutRoster(mine); err != nil {
		t.Fatal(err)
	}
	theirs := signedBy(t, now, h.admin2, func(r *network.Roster) {
		r.Devices = r.Devices[:len(r.Devices):len(r.Devices)]
		r.Relays[0].Hub.Port = 7
	})
	_ = h.laptop.HandRosters(ctxOf(t), append(slices.Clone(held), theirs))
	sp, ok := h.laptop.Split()
	if !ok || !sp.Heals {
		t.Fatalf("the new side can't be settled: %+v, %v", sp, ok)
	}
	if _, err := h.laptop.HealSplit(ctxOf(t), out.Code, nil, Unlocked{}, false); err != nil {
		t.Fatal(err)
	}
}

// A flood of versions about the hub is one question, as old as the first of
// them, and pushes no other kakel's question out. A No to the words read
// counts for the newest, and a yes doesn't.
func TestAFloodIsOneQuestion(t *testing.T) {
	h := newHubHome(t)
	was := roster(t, h.laptop)
	at := time.Now()
	t.Cleanup(SetNow(func() time.Time { return at }))
	legit := signedBy(t, was, h.admin, func(r *network.Roster) { r.Relays = []network.Relay{hubOf(t, h.laptop).entry(5000)} })
	_ = h.laptop.HandRosters(ctxOf(t), []network.SignedRoster{legit})
	var read []byte
	for i := range 5 * mostHubAsks {
		at = at.Add(14 * time.Second)
		sr := h.byThief(was, func(r *network.Roster) {
			r.Relays[0].Hub.Device = h.desktop.Info.Device
			r.Relays[0].Hub.Port = 1000 + i
		})
		_ = h.laptop.HandRosters(ctxOf(t), []network.SignedRoster{sr})
		if i == mostHubAsks {
			read = opened(t, sr).Hash()
		}
	}
	asks := h.laptop.readHubs().Asks
	if len(asks) != 2 || !bytes.Equal(asks[0].Roster.Data, legit.Data) {
		t.Fatalf("%d questions wait, or the laptop's own isn't the first", len(asks))
	}
	if age := at.Sub(asks[1].Since); age < time.Duration(5*mostHubAsks-1)*14*time.Second {
		t.Errorf("the question is %v old, as each version began it anew", age)
	}
	if err := h.laptop.AnswerHub(read, true); !errors.Is(err, ErrNoHubAsk) {
		t.Errorf("a yes to other words than the newest: %v", err)
	}
	if err := h.laptop.AnswerHub(read, false); err != nil {
		t.Errorf("a No to words since changed: %v", err)
	}
	if asks := h.laptop.readHubs().Asks; len(asks) != 1 || !bytes.Equal(asks[0].Roster.Data, legit.Data) {
		t.Errorf("after the No %d questions wait", len(asks))
	}
	newest := h.byThief(was, func(r *network.Roster) {
		r.Relays[0].Hub.Device = h.desktop.Info.Device
		r.Relays[0].Hub.Port = 1000 + 5*mostHubAsks - 1
	})
	_ = h.laptop.HandRosters(ctxOf(t), []network.SignedRoster{newest})
	if n := len(h.laptop.readHubs().Asks); n != 1 {
		t.Errorf("the newest, turned down, asks again: %d questions", n)
	}
}

// Past the limit of questions, one of the signer with the most goes, and
// never another's only one.
func TestTooManyQuestionsDropTheFloodsOwn(t *testing.T) {
	h := newHubHome(t)
	cur := roster(t, h.laptop)
	ask := func(key ed25519.PrivateKey, hub int) hubAsking {
		sr := signedBy(t, cur, key, func(r *network.Roster) { r.PhoneNames = hub%2 == 0 })
		return hubAsking{Roster: sr, Since: Now(), Hub: []byte{byte(hub)}}
	}
	var k hubsKept
	k.ask(cur, ask(h.admin, 1))
	for i := range 3 * mostHubAsks {
		k.ask(cur, ask(h.admin2, i))
	}
	if len(k.Asks) != mostHubAsks || !bytes.Equal(k.Asks[0].Roster.Signer, h.admin.Public().(ed25519.PublicKey)) {
		t.Errorf("%d questions, and the only one of the other key is gone", len(k.Asks))
	}
}

// hubsDirEnv has TestTwoProcessesChangeTheHubsFile be the other process.
const hubsDirEnv = "KAKEL_TEST_HUBS_DIR"

// Two processes change hubs.json: the kakel that runs, and kakel
// -network-accept-hub. No change is lost. One killed in the middle of a
// change holds nobody up, and what it left is cleaned away.
func TestTwoProcessesChangeTheHubsFile(t *testing.T) {
	const n = 40
	if dir := os.Getenv(hubsDirEnv); dir != "" {
		m := &Member{Dir: dir}
		for i := range n {
			if err := m.changeHubs(func(k *hubsKept) bool {
				k.Told = append(k.Told, []byte(fmt.Sprint(os.Getpid(), " ", i)))
				return true
			}); err != nil {
				t.Error(err)
			}
		}
		return
	}
	dir := t.TempDir()
	other := func() *exec.Cmd {
		c := exec.Command(os.Args[0], "-test.run", "^TestTwoProcessesChangeTheHubsFile$")
		c.Env = append(os.Environ(), hubsDirEnv+"="+dir)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		return c
	}
	a, b := other(), other()
	if err := errors.Join(a.Wait(), b.Wait()); err != nil {
		t.Fatal(err)
	}
	m := &Member{Dir: dir}
	if got := len(m.readHubs().Told); got != 2*n {
		t.Fatalf("%d of %d changes kept", got, 2*n)
	}
	for i := range 4 {
		c := other()
		time.Sleep(time.Duration(40+30*i) * time.Millisecond)
		_ = c.Process.Kill()
		_ = c.Wait()
	}
	// As one killed between the two steps of a write leaves.
	if err := os.WriteFile(filepath.Join(dir, "."+hubsFile+".123"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	if err := m.changeHubs(func(k *hubsKept) bool { k.Told = nil; return true }); err != nil {
		t.Fatalf("after the kills: %v", err)
	}
	if d := time.Since(at); d > hubsLockWait/2 {
		t.Errorf("after the kills a change took %v", d)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "."+hubsFile+".*")); len(left) > 0 {
		t.Errorf("left over: %q", left)
	}
}

// ---- Whatever it pushes.

// The seed of TestWhateverAStolenLaptopPushes, and how many networks it
// tries: to play one again, or to run it for long.
const (
	thiefSeedEnv = "KAKEL_THIEF_SEED"
	thiefRunsEnv = "KAKEL_THIEF_RUNS"
)

// A stolen laptop pushes version after version, each changing anything at
// all. After each, the laptop and the hub's own kakel sync with every hub,
// every hub is in the roster as it runs, and at the end the stolen laptop,
// which never stops pushing, and may have taken the laptop itself off, is
// removed with the sheet, at the first try: the promises A and B above. A
// second stolen laptop may do all that beside it, and either may sign with
// admin keys that belong to no computer. One use of the sheet, the first,
// gives exactly the list the user was shown.
//
// Its versions carry yeses that no hub gave, are as big as a hub takes, and
// name relays of its own: one that never answers, and one that works.
//
// It leaves three things out. Two are what an admin key may do, and the
// user's own does. One is to remove the laptop: who comes first wins, and the
// sheet settles it. The other is a planned move of a hub that is alive, which
// that hub says yes to. The third is to give two hubs a version each before
// they hear of each other: see TestTwoHubsGivenAVersionEach.
//
// Beside each such network it plays one about the synced secrets alone, where the
// thief takes computers off too, and puts them back: playSecretsThief.
func TestWhateverAStolenLaptopPushes(t *testing.T) {
	seed, runs := time.Now().UnixNano(), 4
	if s := os.Getenv(thiefSeedEnv); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		seed = n
	}
	if s := os.Getenv(thiefRunsEnv); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil {
			t.Fatal(err)
		}
		runs = n
	}
	for i := range runs {
		seed := seed + int64(i)
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) {
			defer func() {
				if t.Failed() {
					t.Logf("play it again with %s=%d %s=1", thiefSeedEnv, seed, thiefRunsEnv)
				}
			}()
			playThief(t, mrand.New(mrand.NewSource(seed)), int(uint64(seed)%4))
		})
		t.Run(fmt.Sprint("secrets, seed ", seed), func(t *testing.T) {
			defer func() {
				if t.Failed() {
					t.Logf("play it again with %s=%d %s=1", thiefSeedEnv, seed, thiefRunsEnv)
				}
			}()
			rnd := mrand.New(mrand.NewSource(seed))
			for kind := range secretsKinds {
				playSecretsThief(t, rnd, kind)
			}
		})
	}
}

// cutsOff has the stolen laptop take the laptop off, at the hub rl, for as
// long as somebody else is first, and ten seconds at most. It reads only the
// newest version after the first time: another thief has the hub hold many.
func (h *hubHome) cutsOff(t *testing.T, rl network.Relay) {
	t.Helper()
	c := h.desktop.ClientOf(rl)
	defer c.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var err error
	for since := uint64(0); ctx.Err() == nil; {
		var p relay.RosterPull
		if p, err = c.Rosters(ctx, since); err != nil || len(p.Rosters) == 0 {
			// The hub has had enough of it for now.
			break
		}
		cur := opened(t, p.Rosters[len(p.Rosters)-1])
		since = cur.Version - 1
		sr := h.byThief(cur, func(r *network.Roster) { r.Drop(h.laptop.Info.Device) })
		if _, err = c.PushRosters(ctx, relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{sr}}); err == nil {
			return
		}
	}
	t.Logf("the laptop wasn't taken off: %v", err)
}

// playThief plays one network. which, from 0 to 3, is its kind, so that a few
// seeds in a row have each.
func playThief(t *testing.T, rnd *mrand.Rand, which int) {
	h := newHubHome(t)
	two, older := which%2 == 1, which%4 >= 2
	own := map[string]*Member{}
	hubs := []*serverHub{h.old}
	if two {
		hubs = append(hubs, twoHubs(t, h))
	}
	for _, s := range hubs {
		own[string(s.line.Pin)] = s.joinOwn(t, t.TempDir())
	}
	// Half of them have a second stolen laptop, and admin keys that belong to
	// no computer.
	thieves, keys := []*Member{h.desktop}, []ed25519.PrivateKey{h.admin2}
	if rnd.Intn(2) == 0 {
		third, key := joinAdmin(t, h.laptop, h.admin, "third")
		thieves, keys = append(thieves, third), append(keys, key)
	}
	var bare []ed25519.PrivateKey
	if rnd.Intn(2) == 0 {
		bare = plantKeys(t, h, 1+rnd.Intn(3))
		keys = append(keys, bare...)
	}
	h.syncAll()
	// In some the laptop syncs its secrets. The thieves' are locked, and they
	// aren't let in.
	mine := Unlocked{Admin: h.admin, Vault: newVault(t)}
	syncs := rnd.Intn(3) > 0
	if syncs {
		if err := h.laptop.TurnOnSecrets(ctxOf(t), mine, h.laptop.SecretsNow()); err != nil {
			t.Fatal(err)
		}
		h.syncAll()
	}
	var first network.NumberedKey
	// reads says that the laptop is let in, and seals with no key of a thief's.
	reads := func(when string) {
		t.Helper()
		if !syncs {
			return
		}
		ring, err := h.laptop.SecretsKeys(mine)
		if err != nil && !errors.Is(err, ErrSecretsDue) || !h.laptop.SecretsNow().Here {
			t.Fatalf("%s the laptop doesn't open its secrets: %v", when, err)
		}
		if first.Epoch == 0 {
			first = ring[0]
		}
		if len(ring) != 1 || ring[0] != first {
			t.Fatalf("%s the laptop opens %d keys, the first %d", when, len(ring), ring[0].Epoch)
		}
	}
	reads("at first")
	for _, s := range hubs {
		rl := *roster(t, h.laptop).RelayByPin(s.line.Pin)
		h.laptop.SetHubAt(rl.Address, s.at)
		h.desktop.SetHubAt(rl.Address, s.at)
	}
	if two {
		// Both hubs hold the newest version before the thief starts. One that is
		// behind could be given another: see TestTwoHubsGivenAVersionEach.
		for _, s := range hubs {
			c := h.laptop.ClientOf(h.laptop.Current(*roster(t, h.laptop).RelayByPin(s.line.Pin)))
			_, _, err := h.laptop.Sync(ctxOf(t), c, 0)
			c.Close()
			if err != nil {
				t.Fatalf("the laptop doesn't sync with a hub before anything: %v", err)
			}
		}
	}
	if older {
		olderFirst(t, h)
	}
	start := roster(t, h.laptop)
	entry := func(s *serverHub) network.Relay { return *start.RelayByPin(s.line.Pin) }
	took, refused, noes := 0, 0, 0
	silent, working := swallows(t, 9), startRelay(t)
	for step := 0; step < 14; step++ {
		// The laptop and the hub's kakel sync four times a step or more, so
		// this keeps them under what a hub takes from one key.
		time.Sleep(400 * time.Millisecond)
		s := hubs[rnd.Intn(len(hubs))]
		c := h.desktop.ClientOf(entry(s))
		held, err := c.Rosters(ctxOf(t), 0)
		if err != nil {
			// It may have removed itself.
			if _, in := roster(t, h.laptop).Device(h.desktop.Info.Device); !in {
				c.Close()
				return
			}
			t.Fatalf("the stolen laptop can't read the hub: %v", err)
		}
		at := opened(t, held.Rosters[len(held.Rosters)-1])
		base := at.Version
		var rs []network.SignedRoster
		var did []string
		for range 1 + rnd.Intn(4) {
			nx, what := thiefsEdit(rnd, h, at)
			did = append(did, what)
			if nx == nil {
				continue
			}
			if _, in := nx.Device(h.laptop.Info.Device); !in {
				continue
			}
			switch rnd.Intn(12) {
			case 0, 1:
				for _, rl := range []network.Relay{silent, working.rl} {
					if nx.RelayByPin(rl.Pin) == nil {
						nx.Relays = slices.Insert(nx.Relays, 0, rl)
						did = append(did, "a relay of its own")
					}
				}
			case 2:
				nx.Unknown = []byte(fmt.Sprintf(`{"zz":%q}`, bytes.Repeat([]byte("x"), network.MostRoster-20<<10)))
				did = append(did, "a big one")
			}
			with := rnd.Intn(len(keys))
			sr, r, err := network.Sign(*nx, keys[with])
			if err != nil {
				continue
			}
			did = append(did, fmt.Sprint("signed with key ", with))
			if rnd.Intn(3) == 0 {
				sr.Yes = &network.HubYes{Cert: []byte{1}, Sig: []byte{1}}
				did = append(did, "with a junk yes")
			}
			rs, at = append(rs, sr), r
		}
		if len(rs) == 0 {
			c.Close()
			continue
		}
		door := "a push"
		if rnd.Intn(2) == 0 && !slices.ContainsFunc(hubs, func(s *serverHub) bool { return at.RelayByPin(s.line.Pin) == nil }) {
			door = "asked for its yes"
		}
		err = gates[door](c, t, base, rs)
		c.Close()
		if err != nil {
			refused++
		} else {
			took++
		}
		if rnd.Intn(3) == 0 {
			// Handed over at home too, whatever the hub said.
			_ = h.laptop.HandRosters(ctxOf(t), rs[:1])
		}
		if !two && rnd.Intn(3) == 0 {
			// Or another version of the same number, for the laptop alone.
			if nx, _ := thiefsEdit(rnd, h, roster(t, h.laptop)); nx != nil {
				if _, in := nx.Device(h.laptop.Info.Device); in {
					if sr, _, err := network.Sign(*nx, h.admin2); err == nil {
						_ = h.laptop.HandRosters(ctxOf(t), []network.SignedRoster{sr})
					}
				}
			}
		}
		said := func() string {
			return fmt.Sprintf("step %d, %s by %s: %v (%v)", step, door, strings.Join(did, "; "), err, len(rs))
		}
		if q, asks := h.laptop.HubAsks(); asks {
			noes++
			if err := h.laptop.AnswerHub(q.Hash, false); err != nil {
				t.Fatalf("%s: the No: %v", said(), err)
			}
		}
		// The second round brings what one hub took to the other, as the
		// app's syncs do.
		for _, s := range append(slices.Clone(hubs), hubs...) {
			rl := entry(s)
			for who, m := range map[string]*Member{"the laptop": h.laptop, "the hub's own kakel": own[string(s.line.Pin)]} {
				c := m.ClientOf(m.Current(rl))
				_, rep, err := m.Sync(ctxOf(t), c, 0)
				c.Close()
				if err != nil {
					t.Fatalf("%s: %s doesn't sync with its hub: %v (%+v)", said(), who, err, rep)
				}
			}
			now := roster(t, h.laptop).RelayByPin(s.line.Pin)
			if now == nil || now.Hub == nil || now.Hub.Port != s.line.Port || now.Hub.Device != rl.Hub.Device || now.Address != rl.Address ||
				now.WireGuard == nil || !bytes.Equal(now.WireGuard.Key, s.line.WireGuard) && rl.WireGuard.Port == now.WireGuard.Port {
				t.Fatalf("%s: the hub is in the roster as %+v", said(), now)
			}
		}
		reads(said())
	}
	r := roster(t, h.laptop)
	if _, in := r.Device(h.desktop.Info.Device); !in {
		return
	}
	// The user looks, and it goes on without pause.
	at := entry(hubs[rnd.Intn(len(hubs))])
	var stops []func() int
	for i, m := range thieves {
		stops = append(stops, busyWith(t, m, at, append(slices.Clone(bare), keys[i])...))
	}
	stop := func() {
		for _, s := range stops {
			s()
		}
	}
	defer stop()
	if rnd.Intn(2) == 0 {
		h.cutsOff(t, entry(hubs[0]))
	}
	// The race detector is slow with a hub that was filled.
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	look, err := h.laptop.Look(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range thieves {
		look.Drop(m.Info.Device)
	}
	if rnd.Intn(2) == 0 {
		for _, w := range look.Rows {
			if w.LetIn.Known && (w.LetIn.Stranger || w.LetIn.Through(h.desktop.Info.Device)) {
				look.Drop(w.ID)
			}
		}
	}
	if len(slices.DeleteFunc(slices.Clone(look.Rows), func(w SheetRow) bool { return w.Kind != SheetHub || !w.Keep })) == 0 {
		t.Fatal("the list keeps no hub")
	}
	// Its secrets are locked, and a thief may have had all let in go: its user goes on.
	req := RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: &look, Nobody: true}
	if _, err := h.laptop.Remove(ctx, req); err != nil {
		t.Fatalf("the sheet doesn't remove the stolen laptop: %v", err)
	}
	stop()
	now := roster(t, h.laptop)
	isList(t, look, now)
	if syncs {
		ring, err := h.laptop.SecretsKeys(mine)
		if err != nil || !slices.Contains(ring, first) || ring[0] == first || len(now.SecretsReaders()) != 1 {
			t.Errorf("after the sheet the laptop opens %d keys of %d let in: %v", len(ring), len(now.SecretsReaders()), err)
		}
	} else if now.Secrets != nil && len(now.Secrets.Readers) > 0 {
		// A thief may turn it on where nobody has. The sheet drops their line.
		for _, m := range thieves {
			if _, in := now.Secrets.Reader(m.Info.Device); in {
				t.Error("after the sheet a thief is let in to the secrets")
			}
		}
	}
	if slices.ContainsFunc(r.Phones, func(p network.Phone) bool {
		q, in := now.Phone(p.ID)
		return in && !bytes.Equal(p.WireGuard, q.WireGuard)
	}) {
		t.Errorf("the phones were %+v, and are %+v", r.Phones, now.Phones)
	}
	for _, s := range hubs {
		c := h.desktop.ClientOf(entry(s))
		if _, err := c.Rosters(ctxOf(t), 0); err == nil {
			t.Error("removed, the stolen laptop is let in")
		}
		c.Close()
		// The relay listed first may be a dead one.
		m := own[string(s.line.Pin)]
		c = m.ClientOf(m.Current(entry(s)))
		if _, _, err := m.Sync(ctxOf(t), c, 0); err != nil {
			t.Errorf("the hub's own kakel doesn't sync after the removal: %v", err)
		}
		c.Close()
	}
	t.Logf("%d hubs, an older relay first %v: %d pushes taken, %d refused, %d noes, %d versions", len(hubs), older, took, refused, noes, r.Version)
}

// A stolen laptop signs two versions with one number, hands one to the laptop
// at home, and gives the hub the other, before or after. The laptop holds what
// the hub does, and goes on with it.
func TestTheHubSettlesWhatIsHandedOverAtHome(t *testing.T) {
	for _, first := range []string{"home", "hub"} {
		t.Run(first+" first", func(t *testing.T) {
			h := newHubHome(t)
			was := roster(t, h.laptop)
			dead := func(n byte) func(*network.Roster) {
				return func(r *network.Roster) {
					r.Phones = append(r.Phones, network.Phone{ID: network.NewID(), WireGuard: bytes.Repeat([]byte{n}, 32), Addr: netip.MustParseAddr("10.98.98.2")})
				}
			}
			a, b := h.byThief(was, dead(1)), h.byThief(was, dead(2))
			home := func() { _ = h.laptop.HandRosters(ctxOf(t), []network.SignedRoster{a}) }
			if first == "home" {
				home()
				if err := h.thiefPushes(was.Version, b); err == nil {
					t.Error("the hub took the second version")
				}
			} else {
				if err := h.thiefPushes(was.Version, b); err != nil {
					t.Fatal(err)
				}
				home()
			}
			syncOK(t, h.laptop)
			if _, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Admin: h.admin}); err != nil {
				t.Errorf("the stolen laptop isn't removed: %v", err)
			}
		})
	}
}

// A hub that is only behind, as a version didn't reach it yet, says no No to
// what is handed over next: it gets both.
func TestAHubThatIsBehindIsNoNo(t *testing.T) {
	h := newHubHome(t)
	was := roster(t, h.laptop)
	one, next := mustSign(t, was, h.admin, flip)
	if err := h.laptop.Store.PutRoster(one); err != nil {
		t.Fatal(err)
	}
	two, _ := mustSign(t, next, h.admin2, flip)
	if err := h.laptop.HandRosters(ctxOf(t), []network.SignedRoster{two}); err != nil {
		t.Fatal(err)
	}
	if v := roster(t, h.laptop).Version; v != was.Version+2 {
		t.Errorf("the laptop holds v%d, after v%d", v, was.Version)
	}
	syncOK(t, h.desktop)
	if v := roster(t, h.desktop).Version; v != was.Version+2 {
		t.Errorf("the hub gives v%d, after v%d", v, was.Version)
	}
}

// With no hub that answers, kakels at home hand versions on as before.
func TestHandedOverWithNoHub(t *testing.T) {
	h := newHubHome(t)
	was := roster(t, h.laptop)
	_ = h.old.srv.Close()
	sr := h.byThief(was, func(r *network.Roster) { r.Devices = append(r.Devices, newDevice(t)) })
	if err := h.laptop.HandRosters(ctxOf(t), []network.SignedRoster{sr}); err != nil {
		t.Fatal(err)
	}
	if v := roster(t, h.laptop).Version; v != was.Version+1 {
		t.Errorf("the laptop holds v%d, after v%d", v, was.Version)
	}
}

// Two hubs are given a version each, before one hears of the other. No rule
// settles that but the sheet. The laptop goes on with the hub whose version it
// holds, has it remove the stolen one, and hears that the other hub still lets
// that in, and that the sheet settles it there.
func TestTwoHubsGivenAVersionEach(t *testing.T) {
	h := newHubHome(t)
	second := twoHubs(t, h)
	h.syncAll()
	was := roster(t, h.laptop)
	h.laptop.SetHubAt(was.RelayByPin(second.line.Pin).Address, second.at)
	h.desktop.SetHubAt(was.RelayByPin(second.line.Pin).Address, second.at)
	for i, s := range []*serverHub{h.old, second} {
		sr := h.byThief(was, func(r *network.Roster) { r.Devices = append(r.Devices, newDevice(t)) })
		c := h.desktop.ClientOf(*was.RelayByPin(s.line.Pin))
		_, err := c.PushRosters(ctxOf(t), relay.RosterPush{Base: was.Version, Rosters: []network.SignedRoster{sr}})
		c.Close()
		if err != nil {
			t.Fatalf("hub %d: %v", i, err)
		}
	}
	out, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Admin: h.admin})
	if err != nil {
		t.Fatalf("the stolen laptop isn't removed: %v", err)
	}
	if !slices.ContainsFunc(out.Problems, func(p string) bool { return strings.Contains(p, "use the recovery sheet") }) {
		t.Errorf("nothing says that the other hub lets it in still: %q", out.Problems)
	}
}

// newDevice is a server the roster doesn't have.
func newDevice(t *testing.T) network.Device {
	t.Helper()
	k, err := NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	return k.Line(network.RoleServer)
}

// thiefsEdit is a version after at with something changed: something a
// stolen laptop would like, or any field of it, by its JSON, so that a field
// added later is changed as well. Nil when it isn't a roster any more.
func thiefsEdit(rnd *mrand.Rand, h *hubHome, at *network.Roster) (*network.Roster, string) {
	nx := at.Next()
	dead := network.Relay{Address: "127.0.0.1:1", Pin: bytes.Repeat([]byte{byte(1 + rnd.Intn(3))}, 32)}
	lap := slices.IndexFunc(nx.Devices, func(d network.Device) bool { return d.ID == h.laptop.Info.Device })
	if len(nx.Relays) == 0 {
		return &nx, "nothing"
	}
	k := rnd.Intn(len(nx.Relays))
	rl := &nx.Relays[k]
	switch op := rnd.Intn(20); op {
	case 16, 17, 18, 19:
		return &nx, thiefsSecrets(rnd, h, &nx, op)
	case 0:
		if len(nx.Relays) > 4 {
			return nil, "enough relays"
		}
		nx.Relays = append([]network.Relay{dead}, nx.Relays...)
		return &nx, "a dead relay first"
	case 1:
		nx.Relays = slices.Delete(nx.Relays, k, k+1)
		return &nx, "a relay off"
	case 2:
		rl.Hub = &network.Hub{Device: h.desktop.Info.Device, Port: 9}
		return &nx, "a hub made the thief's"
	case 3:
		x := *rl
		x.Address, x.Hub = network.HubAddress(), nil
		nx.Relays = append(nx.Relays, x)
		return &nx, "a hub twice, once as a plain relay"
	case 4:
		if rl.Hub != nil {
			nx.Drop(rl.Hub.Device)
		}
		return &nx, "a hub's kakel off"
	case 5:
		nx.Admins = slices.DeleteFunc(nx.Admins, func(a ed25519.PublicKey) bool { return bytes.Equal(a, nx.Devices[lap].Admin) })
		nx.Devices[lap].Admin = nil
		return &nx, "the laptop's admin key off"
	case 6:
		nx.Epoch += uint64(1 + rnd.Intn(2))
		nx.KeyCheck = bytes.Repeat([]byte{byte(rnd.Intn(9))}, len(nx.KeyCheck))
		return &nx, "another data key"
	case 7:
		nx.Epoch, nx.KeyCheck = network.MaxRevision, bytes.Repeat([]byte{1}, len(nx.KeyCheck))
		return &nx, "the last data key"
	case 8:
		nx.Devices[lap].BoxKey = bytes.Repeat([]byte{byte(rnd.Intn(200))}, 32)
		return &nx, "the laptop's box key"
	case 9:
		rl.Pin = bytes.Repeat([]byte{byte(rnd.Intn(8))}, 32)
		return &nx, "another certificate"
	}
	raw, err := json.Marshal(nx)
	if err != nil {
		return nil, err.Error()
	}
	var tree map[string]any
	if err := json.Unmarshal(raw, &tree); err != nil {
		return nil, err.Error()
	}
	for _, f := range []string{"version", "prev", "network"} {
		delete(tree, f)
	}
	where := mutate(rnd, tree)
	if raw, err = json.Marshal(tree); err != nil {
		return nil, err.Error()
	}
	var out network.Roster
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, where + ", no roster"
	}
	out.Network, out.Version, out.Prev = nx.Network, nx.Version, nx.Prev
	return &out, where
}

// thiefsSecrets changes who opens the synced secrets in nx, as well as a thief
// without a key to them can.
func thiefsSecrets(rnd *mrand.Rand, h *hubHome, nx *network.Roster, op int) string {
	vault, err := network.NewVaultKey()
	if err != nil {
		return err.Error()
	}
	vk, err := h.desktop.VaultKeyOf(Unlocked{Admin: h.admin2, Vault: vault})
	if err != nil {
		return err.Error()
	}
	me := network.SecretsReader{Device: h.desktop.Info.Device, Vault: vk}
	s := nx.Secrets
	if s == nil || op == 16 {
		readers := []network.SecretsReader{me}
		if rnd.Intn(2) == 0 {
			readers = append(nx.SecretsReaders(), me)
		}
		if _, err := network.NewSecrets(nx, readers, nil, 0); err != nil {
			return err.Error()
		}
		return "a secrets key of its own"
	}
	switch op {
	case 17:
		me.Box = s.Recovery
		s.Readers = append(s.Readers, me)
		return "itself let in to the secrets"
	case 18:
		s.Due = rnd.Intn(3) > 0
		nx.DropSecretsReaders(h.laptop.Info.Device)
		return "the laptop let in no more"
	}
	if rnd.Intn(2) == 0 {
		nx.Secrets = nil
		return "no secrets"
	}
	for i := range s.Readers {
		s.Readers[i].Vault = vk
	}
	return "the laptop's vault key its own"
}

// mutate changes something in v, and says where.
func mutate(rnd *mrand.Rand, v any) string {
	switch v := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		if len(keys) == 0 {
			return ""
		}
		slices.Sort(keys)
		k := keys[rnd.Intn(len(keys))]
		if rnd.Intn(8) == 0 {
			delete(v, k)
			return k + " gone"
		}
		if nv, is := leaf(rnd, v[k]); is {
			v[k] = nv
			return k
		}
		if l, is := v[k].([]any); is && len(l) > 0 && rnd.Intn(3) == 0 {
			i := rnd.Intn(len(l))
			if rnd.Intn(2) == 0 {
				v[k] = slices.Delete(slices.Clone(l), i, i+1)
				return fmt.Sprint(k, " without its ", i)
			}
			j := rnd.Intn(len(l))
			l[i], l[j] = l[j], l[i]
			return k + " in another order"
		}
		return k + "." + mutate(rnd, v[k])
	case []any:
		if len(v) == 0 {
			return "nothing"
		}
		i := rnd.Intn(len(v))
		if nv, is := leaf(rnd, v[i]); is {
			v[i] = nv
			return strconv.Itoa(i)
		}
		return strconv.Itoa(i) + "." + mutate(rnd, v[i])
	}
	return "nothing"
}

// leaf is another value than v, when v has no parts.
func leaf(rnd *mrand.Rand, v any) (any, bool) {
	switch v := v.(type) {
	case float64:
		return []any{v + 1, 1.0, 4242.0, float64(network.MaxRevision)}[rnd.Intn(4)], true
	case bool:
		return !v, true
	case string:
		if b, err := base64.StdEncoding.DecodeString(v); err == nil && len(b) >= 32 {
			b[rnd.Intn(len(b))] ^= 1
			return base64.StdEncoding.EncodeToString(b), true
		}
		return []any{"", v + "1", "127.0.0.1", "thief.invalid"}[rnd.Intn(4)], true
	}
	return nil, false
}
