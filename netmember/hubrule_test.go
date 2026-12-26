package netmember

import (
	"bytes"
	"crypto/ed25519"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// Tests of the one rule on changes of a hub (network.HubEdits), and of what
// a network that went two ways and a recovery that waits keep. The desktop
// plays a stolen computer: it has an admin key, and no more.

// byThief is the version after cur, edited, signed with the desktop's admin
// key.
func (h *hubHome) byThief(cur *network.Roster, edit func(*network.Roster)) network.SignedRoster {
	h.t.Helper()
	n := cur.Next()
	edit(&n)
	sr, _, err := network.Sign(n, h.admin2)
	if err != nil {
		h.t.Fatal(err)
	}
	return sr
}

// thiefPushes gives the hub rs after base, as the desktop.
func (h *hubHome) thiefPushes(base uint64, rs ...network.SignedRoster) error {
	h.t.Helper()
	c := h.desktop.ClientOf(roster(h.t, h.desktop).Relays[0])
	defer c.Close()
	_, err := c.PushRosters(ctxOf(h.t), relay.RosterPush{Base: base, Rosters: rs})
	return err
}

// thiefAsksYes gives the hub rs at the door where it says yes itself.
func (h *hubHome) thiefAsksYes(base uint64, rs ...network.SignedRoster) error {
	h.t.Helper()
	c := h.desktop.ClientOf(roster(h.t, h.desktop).Relays[0])
	defer c.Close()
	_, err := c.MoveHub(ctxOf(h.t), relay.RosterPush{Base: base, Rosters: rs})
	return err
}

func opened(t *testing.T, sr network.SignedRoster) *network.Roster {
	t.Helper()
	r, err := openSigned(sr)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// A stolen computer says that the hub is its own, or no hub, and keeps the
// hub's certificate. The hub refuses it. A kakel it is handed to asks, as for
// any other hub, and after a No the stolen computer can be removed, and the
// hub moved.
func TestAHubIsNotGivenAwayOrMadeARelay(t *testing.T) {
	for what, edit := range map[string]func(h *hubHome, r *network.Roster){
		"given away": func(h *hubHome, r *network.Roster) {
			r.Relays[0].Hub.Device = h.desktop.Info.Device
			r.Relays[0].Hub.Port = 9
		},
		"made a relay": func(_ *hubHome, r *network.Roster) { r.Relays[0].Hub = nil },
	} {
		for _, way := range []string{"admin key", "sheet", "move"} {
			t.Run(what+", "+way, func(t *testing.T) {
				h := newHubHome(t)
				was := roster(t, h.laptop)
				sr := h.byThief(was, func(r *network.Roster) { edit(h, r) })
				if err := h.thiefPushes(was.Version, sr); err == nil {
					t.Fatal("the hub took it on an admin key's word")
				}
				if err := h.laptop.HandRosters(ctxOf(t), []network.SignedRoster{sr}); !hubWaits(err) {
					t.Fatalf("handed over, the laptop said %v", err)
				}
				q, asks := h.laptop.HubAsks()
				if !asks || q.Replaces != (what == "given away") || q.Drops != (what == "made a relay") {
					t.Fatalf("the laptop asks %+v, %v", q, asks)
				}
				if err := h.laptop.AnswerHub(q.Hash, false); err != nil {
					t.Fatal(err)
				}
				req := RemoveRequest{Device: h.desktop.Info.Device, Admin: h.admin}
				switch way {
				case "move":
					o := hubOf(t, h.laptop)
					if err := h.laptop.MoveHub(ctxOf(t), h.admin, was.Relays[0].Address, o.entry(4000)); err != nil {
						t.Fatalf("after a No, the hub can't be moved: %v", err)
					}
					return
				case "sheet":
					req.Admin, req.Code = nil, &h.code
				}
				if _, err := h.laptop.Remove(ctxOf(t), req); err != nil {
					t.Fatalf("after a No, the stolen computer can't be removed: %v", err)
				}
				if _, in := roster(t, h.laptop).Device(h.desktop.Info.Device); in {
					t.Error("the stolen computer is in the network still")
				}
			})
		}
	}
}

// With a second hub, which takes no version that drops the first one without
// its yes. Another kakel hands that version over all the same: after a No the
// sheet removes the stolen computer.
func TestAfterANoTheSheetWinsOverTheOtherHub(t *testing.T) {
	h := newHubHome(t)
	second := twoHubs(t, h)
	was := roster(t, h.laptop)
	h.laptop.SetHubAt(was.Relays[1].Address, second.at)
	h.desktop.SetHubAt(was.Relays[1].Address, second.at)
	sr := h.byThief(was, func(r *network.Roster) { r.Relays = r.Relays[1:] })
	c := h.desktop.ClientOf(was.Relays[1])
	_, err := c.PushRosters(ctxOf(t), relay.RosterPush{Base: was.Version, Rosters: []network.SignedRoster{sr}})
	c.Close()
	if err == nil {
		t.Fatal("the second hub took the first one off on an admin key's word")
	}
	_ = h.laptop.HandRosters(ctxOf(t), []network.SignedRoster{sr})
	q, asks := h.laptop.HubAsks()
	if !asks || !q.Drops {
		t.Fatalf("the laptop asks %+v, %v", q, asks)
	}
	if err := h.laptop.AnswerHub(q.Hash, false); err != nil {
		t.Fatal(err)
	}
	if _, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code}); err != nil {
		t.Fatalf("after a No, the sheet doesn't remove the stolen computer: %v", err)
	}
	for _, rl := range roster(t, h.laptop).Relays {
		c := h.laptop.ClientOf(rl)
		if _, _, err := h.laptop.Sync(ctxOf(t), c, 0); err != nil {
			t.Errorf("the hub at %s: %v", rl.Where(), err)
		}
		p, err := c.Rosters(ctxOf(t), 0)
		c.Close()
		if err != nil || !bytes.Equal(p.Rosters[len(p.Rosters)-1].Data, newest(t, h.laptop).Data) {
			t.Errorf("the hub at %s holds another roster: %v", rl.Where(), err)
		}
	}
}

func newest(t *testing.T, m *Member) network.SignedRoster {
	t.Helper()
	rs, err := m.Store.Rosters(0)
	if err != nil {
		t.Fatal(err)
	}
	return rs[len(rs)-1]
}

// A hub added in two steps, first as a plain relay, is told all the same, and
// so is another way to reach a hub, which that hub says yes to. One that names
// its kakel only in the second step is refused: the plain relay would become
// that computer's.
func TestAHubAddedInTwoStepsIsTold(t *testing.T) {
	h := newHubHome(t)
	was := roster(t, h.laptop)
	hub := hubOf(t, h.desktop).entry(4242)
	one := h.byThief(was, func(r *network.Roster) {
		r.Relays = append(r.Relays, network.Relay{Address: "relay.example.net:443", Pin: hub.Pin, WireGuard: hub.WireGuard})
	})
	named := h.byThief(opened(t, one), func(r *network.Roster) { r.Relays[1].Hub = hub.Hub })
	if err := h.thiefPushes(was.Version, one, named); err == nil {
		t.Fatal("a plain relay became a computer's hub on an admin key's word")
	}
	two := h.byThief(opened(t, one), func(r *network.Roster) { r.Relays[1].Hub = &network.Hub{Port: 4242} })
	three := h.byThief(opened(t, two), func(r *network.Roster) { r.Relays[0].Hub.Hosts = []string{"elsewhere.example.net"} })
	if err := h.thiefPushes(was.Version, one, two); err != nil {
		t.Fatal(err)
	}
	if err := h.thiefAsksYes(opened(t, two).Version, three); err != nil {
		t.Fatal(err)
	}
	syncOK(t, h.laptop)
	if v := roster(t, h.laptop).Version; v != was.Version+3 {
		t.Fatalf("the laptop holds version %d", v)
	}
	news := h.laptop.News(was, nil)
	if len(news) != 3 || news[0].Kind != NewsRelay || news[1].Kind != NewsHub || news[1].Edit != network.HubAdded || news[2].Edit != network.HubElsewhere {
		t.Fatalf("it tells %+v", news)
	}
	for _, n := range news {
		if n.By != h.desktop.Info.Device {
			t.Errorf("signed by %q, not the desktop", n.By)
		}
	}
}

// A laptop that runs the hub replaces its keys: the hub goes on as that
// laptop's, with its new ID, and nobody is asked.
func TestTheHubsKakelReplacesItsKeys(t *testing.T) {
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
	if !asksNew(t, h.desktop) {
		t.Fatal("the desktop didn't take the new hub")
	}
	before := roster(t, h.desktop)
	fresh := adminKey(t)
	if done, err := h.laptop.ReplaceKeys(ctxOf(t), h.admin, fresh, "new"); !done || err != nil {
		t.Fatalf("replacing the keys: %v, %v", done, err)
	}
	now := roster(t, h.laptop)
	if got := now.Relays[0]; got.Hub.Device != h.laptop.Info.Device || !bytes.Equal(got.Pin, o.srv.Pin()) {
		t.Fatalf("the hub is %+v, and the laptop %s", got.Hub, h.laptop.Info.Device)
	}
	if mine, _ := h.laptop.HubNames(o.srv.Pin()); !mine {
		t.Error("the hub isn't the laptop's any more")
	}
	// Handed by the laptop: the hub's yes alone speaks for it.
	if err := handOver(t, h.laptop, h.desktop, before.Version); err != nil {
		t.Fatalf("the desktop said %v", err)
	}
	if n := h.desktop.News(before, nil); len(n) != 1 || n[0].Kind != NewsKeys || n[0].By != h.laptop.Info.Device || n[0].Device.ID != h.laptop.Info.Device {
		t.Errorf("the desktop tells %+v", n)
	}
}

// partedAfterRemoval is a split whose other side, the desktop's, removed a
// server after the two parted. It returns all the desktop's versions.
func partedAfterRemoval(t *testing.T) (h *hubHome, server string, all []network.SignedRoster) {
	t.Helper()
	h = newHubHome(t)
	gone := join(t, h.laptop, h.admin, network.RoleServer, "server")
	h.syncAll()
	port, old := h.old.line.Port, h.oldAddr()
	_ = h.old.srv.Close()
	a, b := hubOf(t, h.laptop), hubOf(t, h.desktop)
	if err := h.laptop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: a.entry(port), Admin: h.admin}); err != nil {
		t.Fatal(err)
	}
	if err := h.desktop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: b.entry(port), Admin: h.admin2}); err != nil {
		t.Fatal(err)
	}
	if err := h.desktop.Store.PutRoster(h.byThief(roster(t, h.desktop), func(r *network.Roster) {
		r.Drop(gone.Info.Device)
		r.Epoch++
		r.KeyCheck = bytes.Repeat([]byte{7}, len(r.KeyCheck))
	})); err != nil {
		t.Fatal(err)
	}
	all, err := h.desktop.Store.Rosters(0)
	if err != nil {
		t.Fatal(err)
	}
	return h, gone.Info.Device, all
}

// A kakel of the other side that is a version behind hands over a shorter
// list. The longer one is kept, so a computer removed there isn't brought
// back unseen.
func TestAShorterSideOfASplitIsNotTaken(t *testing.T) {
	h, _, all := partedAfterRemoval(t)
	_ = h.laptop.HandRosters(ctxOf(t), all)
	full, ok := h.laptop.Split()
	if !ok || !slices.Equal(full.Removed, []string{"server"}) {
		t.Fatalf("the other side is shown as %+v, %v", full, ok)
	}
	_ = h.laptop.HandRosters(ctxOf(t), all[:len(all)-1])
	if sp, ok := h.laptop.Split(); !ok || !slices.Equal(sp.Removed, []string{"server"}) || fmt.Sprint(sp) != fmt.Sprint(full) {
		t.Fatalf("after one that is behind, the other side is shown as %+v, %v", sp, ok)
	}
}

// The sheet settles a split as it was shown, at the first try, also when the
// other side goes on meanwhile. What that did is said after.
func TestASplitIsSettledAsShown(t *testing.T) {
	h, server, all := partedAfterRemoval(t)
	_ = h.laptop.HandRosters(ctxOf(t), all[:len(all)-1])
	look := shownTo(t, h.laptop)
	if w := look.Row(server); !look.Parted || w == nil || !w.Keep || w.Off.Known {
		t.Fatalf("the list says %+v of the server", w)
	}
	_ = h.laptop.HandRosters(ctxOf(t), all)
	if w := shownTo(t, h.laptop).Row(server); w == nil || !w.Keep || !w.Off.Known || !w.Off.Through(h.desktop.Info.Device) {
		t.Fatalf("looked at again, the list says %+v of the server", w)
	}
	if _, err := h.laptop.HealSplit(ctxOf(t), h.code, look, Unlocked{}, false); err != nil {
		t.Fatal(err)
	}
	if _, in := roster(t, h.laptop).Device(server); !in {
		t.Error("the laptop's side, with the server, doesn't count")
	}
	if _, parted := h.laptop.Split(); parted {
		t.Error("it is parted still")
	}
}

// The other side goes on: more than is kept of it is said, and more than one
// kakel hands over at once is added to what is known.
func TestALongOtherSideOfASplit(t *testing.T) {
	h, a, b := parted(t)
	_, _ = a, b
	var all []network.SignedRoster
	grow := func(n int) {
		for range n {
			if err := h.desktop.Store.PutRoster(h.byThief(roster(t, h.desktop), func(r *network.Roster) { r.PhoneNames = !r.PhoneNames })); err != nil {
				t.Fatal(err)
			}
		}
		var err error
		if all, err = h.desktop.Store.Rosters(0); err != nil {
			t.Fatal(err)
		}
	}
	theirs := func() int { return len(h.laptop.readHubs().Split.Sides[0].Theirs) }
	grow(100)
	_ = h.laptop.HandRosters(ctxOf(t), all)
	if n := theirs(); n != 101 {
		t.Fatalf("%d versions kept", n)
	}
	// The last of them alone, which nothing this kakel holds is in.
	grow(60)
	_ = h.laptop.HandRosters(ctxOf(t), all[len(all)-70:])
	if sp, ok := h.laptop.Split(); theirs() != 161 || !ok || sp.More {
		t.Fatalf("%d versions kept, %+v", theirs(), sp)
	}
	h.laptop.sawOther(slices.Concat(all, func() []network.SignedRoster { grow(mostSplit - 150); return all[len(all)-mostSplit+150:] }()), network.ErrRosterFork)
	if sp, ok := h.laptop.Split(); theirs() != mostSplit || !ok || !sp.More {
		t.Fatalf("%d versions kept, and the rest isn't said: %+v", theirs(), sp.More)
	}
}

// Two versions signed with one sheet, on two computers, are heard in turn.
// Each waits its own hour: the first is taken once it is over, and no sooner.
func TestTwoRecoveriesThatTakeTurnsEnd(t *testing.T) {
	h := newHubHome(t)
	port, old := h.old.line.Port, h.oldAddr()
	was := roster(t, h.laptop)
	_ = h.old.srv.Close()
	recovery := func(port int) network.SignedRoster {
		n := was.Next()
		n.Relays = []network.Relay{hubOf(t, h.laptop).entry(port)}
		fresh, err := network.NewRecoveryCode()
		if err != nil {
			t.Fatal(err)
		}
		n.RecoveryKey = fresh.AdminKey().Public().(ed25519.PublicKey)
		n.RecoveryBoxKey = fresh.BoxKey().PublicKey().Bytes()
		sr, _, err := network.Sign(n, h.code.AdminKey())
		if err != nil {
			t.Fatal(err)
		}
		return sr
	}
	if err := h.desktop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: hubOf(t, h.desktop).entry(port), Admin: h.admin2}); err != nil {
		t.Fatal(err)
	}
	x, y := recovery(1), recovery(2)
	at := time.Now()
	t.Cleanup(SetNow(func() time.Time { return at }))
	m := h.desktop
	for min := 0; ; min += 20 {
		// The second comes 20 minutes after the first.
		for i, sr := range []network.SignedRoster{x, y} {
			if min >= 20*i {
				_ = m.HandRosters(ctxOf(t), []network.SignedRoster{sr})
			}
		}
		took, err := m.SettleFork(ctxOf(t))
		if now := bytes.Equal(newest(t, m).Data, x.Data); now != (min >= 60) || took && !now {
			t.Fatalf("after %d minutes: taken %v, %v, %v", min, now, took, err)
		}
		if min == 60 {
			break
		}
		if min == 20 {
			// Started again, both go on from where they were.
			if m, err = Open(m.Dir); err != nil {
				t.Fatal(err)
			}
			m.SetHubAt(old, h.old.at)
			if !m.ForkWaits() {
				t.Fatal("started again, nothing waits")
			}
		}
		at = at.Add(20 * time.Minute)
	}
	// One of them counts now, for good: the other is ruled out at once, and
	// not waited for when it is heard again.
	for range 2 {
		at = at.Add(2 * time.Hour)
		_ = m.HandRosters(ctxOf(t), []network.SignedRoster{y})
		if _, waits := m.WaitingFork(); waits || m.ForkWaits() || !bytes.Equal(newest(t, m).Data, x.Data) {
			t.Fatal("the other one, ruled out, waits still or was taken")
		}
	}
}

// Full, the list of what waits lets nobody's hour start over.
func TestMoreRecoveriesForgetNoHour(t *testing.T) {
	m := newHubHome(t).laptop
	at := time.Now()
	t.Cleanup(SetNow(func() time.Time { return at }))
	sr := func(i int) network.SignedRoster { return network.SignedRoster{Data: []byte{byte(i)}} }
	m.waitsRead = true
	for i := range mostWaits {
		m.waits = append(m.waits, &forkWait{run: []network.SignedRoster{sr(i)}, since: at.Add(-time.Duration(mostWaits-i) * time.Minute)})
	}
	first := m.waitOf(sr(0)).since
	m.noteWait([]network.SignedRoster{sr(0)}, 1, map[string]error{"a:1": nil})
	if w := m.waitOf(sr(0)); w == nil || !w.since.Equal(first) || len(m.waitingAll()) != mostWaits {
		t.Errorf("the oldest waits since %v, not %v", w, first)
	}
}

// Read every few seconds, and changed meanwhile by this kakel and by another
// process: nothing is lost, and nobody reads half a file.
func TestTheHubsFileIsReadAndReplacedTogether(t *testing.T) {
	m := &Member{Dir: t.TempDir()}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 25 {
				if err := m.changeHubs(func(k *hubsKept) bool { k.Told = append(k.Told, []byte("x")); return true }); err != nil {
					t.Error(err)
				}
			}
		})
		wg.Go(func() {
			seen := 0
			for range 200 {
				n := len(m.readHubs().Told)
				if n < seen {
					t.Errorf("read %d after %d", n, seen)
				}
				seen = n
			}
		})
	}
	wg.Wait()
	if n := len(m.readHubs().Told); n != 100 {
		t.Errorf("%d changes kept of 100", n)
	}
}

// On Windows a file another process reads can't be replaced, nor one it
// replaces be read, for a moment: both are tried again.
func TestABusyHubsFileIsTriedAgain(t *testing.T) {
	wasRename, wasRead := rename, readFile
	t.Cleanup(func() { rename, readFile = wasRename, wasRead })
	busy := 0
	fails := func() error {
		if busy++; busy%3 != 0 {
			return fs.ErrPermission
		}
		return nil
	}
	rename = func(from, to string) error {
		if err := fails(); err != nil {
			return err
		}
		return wasRename(from, to)
	}
	readFile = func(path string) ([]byte, error) {
		if _, err := os.Stat(path); err == nil {
			if err := fails(); err != nil {
				return nil, err
			}
		}
		return wasRead(path)
	}
	m := &Member{Dir: t.TempDir()}
	for range 2 {
		if err := m.changeHubs(func(k *hubsKept) bool { k.Told = append(k.Told, []byte("x")); return true }); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(m.readHubs().Told); n != 2 {
		t.Errorf("%d changes kept of 2", n)
	}
	// Never to be read, it isn't written over.
	readFile = func(string) ([]byte, error) { return nil, fs.ErrPermission }
	if err := m.changeHubs(func(k *hubsKept) bool { k.Told = nil; return true }); err == nil {
		t.Error("a file that can't be read was written over")
	}
	readFile = wasRead
	if b, err := os.ReadFile(filepath.Join(m.Dir, hubsFile)); err != nil || !bytes.Contains(b, []byte("told")) {
		t.Errorf("%s, %v", b, err)
	}
}

// So is member.json, which a kakel beside this one writes often: a network isn't
// said to be one that can't be read for that moment.
func TestANetworkIsOpenedWhileItsFileIsBusy(t *testing.T) {
	h := newHubHome(t)
	root := t.TempDir()
	if err := os.CopyFS(filepath.Join(Base(root), h.laptop.Info.Network), os.DirFS(h.laptop.Dir)); err != nil {
		t.Fatal(err)
	}
	wasRead := readFile
	t.Cleanup(func() { readFile = wasRead })
	busy := 0
	readFile = func(path string) ([]byte, error) {
		if strings.HasPrefix(path, root) && filepath.Base(path) == memberFile {
			if busy++; busy <= 2 {
				return nil, fs.ErrPermission
			}
		}
		return wasRead(path)
	}
	if m, err := Find(root); err != nil || m == nil || m.Info.Network != h.laptop.Info.Network {
		t.Errorf("it finds %v, %v", m, err)
	}
	if busy != 3 {
		t.Errorf("read %d times", busy)
	}
}

// The network's name stays as the user wrote it, also first in a sentence.
func TestAQuestionKeepsTheNetworksName(t *testing.T) {
	for name, want := range map[string]string{"Örebro": "Örebro has another", "örebro": "örebro has another", "home": "home has another", "": "The network has another"} {
		if q := (HubAsk{Where: "relay.example.net"}).Question(name); !strings.HasPrefix(q, want) {
			t.Errorf("for %q it asks %q", name, q)
		}
	}
}

// Both sides of a split have a hub that runs. The sheet settles it for one:
// the other side's kakel follows at once, as every hub answers, and knows
// that the hub it runs is the hub no more.
func TestTheSheetHealsASplitWithBothHubsRunning(t *testing.T) {
	h, _, b := parted(t)
	p := freeUDP(t)
	b.start(p)
	b.found("127.0.0.1:" + strconv.Itoa(p))
	_ = handOver(t, h.desktop, h.laptop, 0)
	if _, err := h.laptop.HealSplit(ctxOf(t), h.code, nil, Unlocked{}, false); err != nil {
		t.Fatal(err)
	}
	if err := handOver(t, h.laptop, h.desktop, 0); err != nil {
		t.Fatalf("the other side said %v", err)
	}
	now := roster(t, h.laptop).Hash()
	if !bytes.Equal(roster(t, h.desktop).Hash(), now) {
		t.Fatal("the other side doesn't follow")
	}
	// Its own kakel, which runs it, stands it down by these.
	if named, _ := h.desktop.HubNames(b.srv.Pin()); named || b.srv.Look().Holds(now) {
		t.Error("the other side's hub still counts as the hub")
	}
}
