package netmember

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/testport"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// dirRelay is a network relay kept in a folder of its own, which can be
// stopped, wiped and started again on the same address.
type dirRelay struct {
	testRelay
	dir string
	srv *relay.NetworkServer
	// restart starts it again after a wipe, when it is not on TCP at
	// d.rl.Address (startDirHub).
	restart func(t *testing.T)
}

func startDirRelay(t *testing.T) *dirRelay {
	t.Helper()
	dir := t.TempDir()
	claim, err := relay.NewNetworkClaim(dir)
	if err != nil {
		t.Fatal(err)
	}
	d := &dirRelay{dir: dir}
	d.claim = claim
	// Tests start it again on its address, so the port is one the system
	// hands out to nobody by itself meanwhile.
	d.start(t, testport.Local(testport.TCP(t)))
	return d
}

// start serves the relay kept in d.dir on addr.
func (d *dirRelay) start(t *testing.T, addr string) {
	t.Helper()
	s, err := relay.NewNetworkServer(d.dir)
	if err != nil {
		t.Fatal(err)
	}
	var ln net.Listener
	for range 50 {
		if ln, err = net.Listen("tcp", addr); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close() })
	d.srv = s
	d.rl = network.Relay{Address: ln.Addr().String(), Pin: s.Pin()}
	d.stop = func() { _ = s.Close() }
}

// wipe stops the relay, takes the files named away and starts it again
// on its address: the TLS key, which the roster pins, stays.
func (d *dirRelay) wipe(t *testing.T, files ...string) {
	t.Helper()
	d.stop()
	for _, f := range files {
		if err := os.Remove(filepath.Join(d.dir, f)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if d.restart != nil {
		d.restart(t)
		return
	}
	d.start(t, d.rl.Address)
}

// share writes a shared machine called name, as k.
func share(t *testing.T, k *Member, id, name string) network.Sealed {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"name": name})
	sl, err := k.Write(id, network.KindMachine, "", body, false)
	if err != nil {
		t.Fatal(err)
	}
	return sl
}

// syncOK syncs k with its relay in full, and fails on an error.
func syncOK(t *testing.T, k *Member) SyncReport {
	t.Helper()
	c, err := k.Client()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, rep, err := k.Sync(ctxOf(t), c, 0)
	if err != nil {
		t.Fatalf("%s: sync: %v (%+v)", k.Info.DeviceName, err, rep)
	}
	return rep
}

// nameOf is the name the copy k holds of the record id says, and its
// revision.
func nameOf(t *testing.T, k *Member, id string) (string, uint64) {
	t.Helper()
	sl, ok, err := k.Store.Record(id)
	if err != nil || !ok {
		t.Fatalf("%s holds no %s: %v", k.Info.DeviceName, id, err)
	}
	r, _ := k.Roster()
	ring, _ := k.Store.Keyring(k.Keys.Box)
	rec, err := network.OpenRecord(r, ring, nil, sl)
	if err != nil {
		t.Fatalf("%s: %s won't open: %v", k.Info.DeviceName, id, err)
	}
	var b struct{ Name string }
	_ = json.Unmarshal(rec.Body, &b)
	return b.Name, rec.Revision
}

// relayHolds is the relay's copy of each record, by ID.
func relayHolds(t *testing.T, k *Member) map[string]network.Sealed {
	t.Helper()
	c, err := k.Client()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	p, err := c.Records(ctxOf(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]network.Sealed{}
	for _, sl := range p.Records {
		out[sl.ID] = sl
	}
	return out
}

// The acceptance line: the desktop unplugged renames a shared machine,
// the laptop changes another; plugged back in, both stay, on both.
func TestSyncOfflineEditsOnTwoKakelsBothStay(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	a, b := network.NewID(), network.NewID()
	share(t, laptop, a, "alpha")
	share(t, laptop, b, "beta")
	syncOK(t, laptop)
	syncOK(t, desktop)
	if n, _ := nameOf(t, desktop, a); n != "alpha" {
		t.Fatalf("the desktop has %q", n)
	}

	// Unplugged: the edit waits, and says so.
	share(t, desktop, a, "alpha renamed")
	share(t, desktop, a, "alpha renamed again")
	dead := &relay.NetworkClient{Addr: "127.0.0.1:1", Pin: tr.rl.Pin, Key: desktop.Keys.Device}
	if _, rep, err := desktop.Sync(ctxOf(t), dead, 0); err == nil || rep.Waiting != 1 {
		t.Fatalf("unplugged: %v, %d waiting, want an error and 1", err, rep.Waiting)
	}
	share(t, laptop, b, "beta changed")
	syncOK(t, laptop)

	// Plugged back in: two edits of one record went up as one push.
	rep := syncOK(t, desktop)
	if rep.Sent != 1 || rep.Waiting != 0 || len(rep.Lost) != 0 {
		t.Fatalf("plugged in: %+v", rep)
	}
	syncOK(t, laptop)
	for _, k := range []*Member{laptop, desktop} {
		if n, _ := nameOf(t, k, a); n != "alpha renamed again" {
			t.Errorf("%s: alpha is %q", k.Info.DeviceName, n)
		}
		if n, _ := nameOf(t, k, b); n != "beta changed" {
			t.Errorf("%s: beta is %q", k.Info.DeviceName, n)
		}
	}
}

// Two kakels change one record while apart: the later edit wins on
// both, and the one that lost is said, for the Window Log.
func TestSyncLaterEditWinsAndTheOtherIsSaid(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	a := network.NewID()
	share(t, laptop, a, "alpha")
	syncOK(t, laptop)
	syncOK(t, desktop)

	share(t, laptop, a, "the laptop's")
	time.Sleep(5 * time.Millisecond)
	share(t, desktop, a, "the desktop's")
	syncOK(t, laptop)
	rep := syncOK(t, desktop)
	if len(rep.Lost) != 1 || !strings.Contains(rep.Lost[0], "laptop's edit") || !strings.Contains(rep.Lost[0], "the shared machine "+a) || strings.Contains(rep.Lost[0], "the laptop's") {
		t.Fatalf("the desktop says %q", rep.Lost)
	}
	syncOK(t, laptop)
	for _, k := range []*Member{laptop, desktop} {
		if n, _ := nameOf(t, k, a); n != "the desktop's" {
			t.Errorf("%s: %q", k.Info.DeviceName, n)
		}
	}

	// The other way: the laptop's later edit beats one the desktop has
	// waiting, which leaves the outbox.
	share(t, desktop, a, "the desktop's again")
	time.Sleep(5 * time.Millisecond)
	share(t, laptop, a, "the laptop's again")
	syncOK(t, laptop)
	rep = syncOK(t, desktop)
	if len(rep.Lost) != 1 || !strings.Contains(rep.Lost[0], "This kakel's edit") || rep.Waiting != 0 {
		t.Fatalf("the desktop says %+v", rep)
	}
	if n, _ := nameOf(t, desktop, a); n != "the laptop's again" {
		t.Errorf("the desktop: %q", n)
	}
}

// The acceptance line: the relay's roster and records wiped and the
// relay started again; the server, which joined late, gives it its copy
// back with no click, and the laptop finds it all there.
func TestSyncFillsAWipedRelayAgain(t *testing.T) {
	dr := startDirRelay(t)
	laptop, _, admin := create(t, dr.testRelay)
	server := join(t, laptop, admin, network.RoleServer, "server")
	a := network.NewID()
	share(t, laptop, a, "picard")
	syncOK(t, laptop)
	syncOK(t, server)
	if held, _ := server.Store.Rosters(0); len(held) < 2 {
		t.Fatalf("the server holds %d roster versions: the ones before its invite were not filled in", len(held))
	}
	r, _ := laptop.Roster()

	dr.wipe(t, relay.RosterFile, relay.RecordsFile)
	rep := syncOK(t, server)
	if !rep.RosterRefilled || rep.Refilled < 3 {
		t.Fatalf("the server gave back %+v", rep)
	}
	holds := relayHolds(t, laptop)
	if _, ok := holds[a]; !ok || len(holds) < 3 {
		t.Fatalf("the relay holds %d records, picard among them: %v", len(holds), ok)
	}
	syncOK(t, laptop)
	if now, _ := laptop.Roster(); now.Version != r.Version {
		t.Fatalf("the laptop holds version %d, was %d", now.Version, r.Version)
	}
	if n, _ := nameOf(t, laptop, a); n != "picard" {
		t.Fatalf("the laptop has %q", n)
	}
	names := laptop.Names()
	found := false
	for _, n := range names {
		found = found || n == "server"
	}
	if !found {
		t.Fatalf("the laptop names %v", names)
	}
}

// The acceptance line: a relay offering a record older than a head says
// is refused and named, and the copy held goes back over it.
func TestSyncRefusesAndNamesARelayOfferingAnOldRecord(t *testing.T) {
	dr := startDirRelay(t)
	laptop, _, admin := create(t, dr.testRelay)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	a := network.NewID()
	old := share(t, laptop, a, "old host")
	syncOK(t, laptop)
	share(t, laptop, a, "new host")
	syncOK(t, laptop)
	syncOK(t, desktop)

	// The relay forgets its records, and somebody hands it the old copy.
	dr.wipe(t, relay.RecordsFile)
	c, _ := laptop.Client()
	defer c.Close()
	if err := c.PushRecords(ctxOf(t), relay.RecordPush{Records: []relay.PushedRecord{{Sealed: old}}}); err != nil {
		t.Fatal(err)
	}
	rep := syncOK(t, desktop)
	if len(rep.Stale) != 1 || !strings.Contains(rep.Stale[0], dr.rl.Address) || !strings.Contains(rep.Stale[0], "the shared machine "+a) || strings.Contains(rep.Stale[0], "old host") {
		t.Fatalf("stale %q", rep.Stale)
	}
	if n, rev := nameOf(t, desktop, a); n != "new host" || rev != 2 {
		t.Fatalf("the desktop took %q at %d", n, rev)
	}
	if got := relayHolds(t, desktop)[a]; got.Revision != 2 {
		t.Fatalf("the relay holds revision %d, after the desktop gave it its copy", got.Revision)
	}
}

// The acceptance line: a copy on the relay that won't open is written
// over, on top of its revision.
func TestSyncWritesOverAJunkCopy(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	a := network.NewID()
	share(t, laptop, a, "picard")
	syncOK(t, laptop)
	syncOK(t, desktop)

	// The laptop (a bug, or a thief) seals revision 5 with a key that is
	// not the network's: the relay can't tell, the kakels can't open it.
	r, _ := laptop.Roster()
	wrong, err := network.NewDataKey()
	if err != nil {
		t.Fatal(err)
	}
	fake := *r
	fake.KeyCheck = wrong.Check()
	body, _ := json.Marshal(map[string]string{"name": "junk"})
	sr, err := network.SignRecord(r.Network, network.Record{ID: a, Kind: network.KindMachine, Revision: 5, Writer: laptop.Info.Device,
		Time: time.Now().UnixMilli(), Body: body}, laptop.Keys.Device)
	if err != nil {
		t.Fatal(err)
	}
	junk, err := network.Seal(&fake, sr, wrong, laptop.Info.Device, laptop.Keys.Device)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := laptop.Client()
	defer c.Close()
	if err := c.PushRecords(ctxOf(t), relay.RecordPush{Records: []relay.PushedRecord{{Base: 1, Sealed: junk}}}); err != nil {
		t.Fatal(err)
	}

	rep := syncOK(t, desktop)
	if len(rep.Mended) != 1 || !strings.Contains(rep.Mended[0], "went over it") {
		t.Fatalf("mended %q", rep.Mended)
	}
	got := relayHolds(t, desktop)[a]
	if got.Revision != 6 {
		t.Fatalf("the relay holds revision %d", got.Revision)
	}
	syncOK(t, laptop)
	if n, rev := nameOf(t, laptop, a); n != "picard" || rev != 6 {
		t.Fatalf("the laptop has %q at %d", n, rev)
	}
}

// Before a kakel takes a fork the recovery key signed, it reads every
// relay in the roster: one relay hiding the version that replaced the
// code can't roll the network back with the old code.
func TestSyncChecksAForkAgainstEveryRelay(t *testing.T) {
	for _, hidden := range []bool{true, false} {
		name := "a second relay holds the code's replacement"
		if !hidden {
			name = "no relay holds more"
		}
		t.Run(name, func(t *testing.T) {
			ra, rb := startRelay(t), startRelay(t)
			laptop, code, admin := create(t, ra)
			ctx := ctxOf(t)
			v1, _ := laptop.Roster()

			// v2 adds the second relay; the laptop holds v1 and v2.
			next := v1.Next()
			next.Relays = []network.Relay{ra.rl, rb.rl}
			s2, v2, err := network.Sign(next, admin)
			if err != nil {
				t.Fatal(err)
			}
			ca := clientFor(ra.rl, laptop.Keys.Device)
			defer ca.Close()
			if _, err := ca.PushRosters(ctx, relay.RosterPush{Base: 1, Rosters: []network.SignedRoster{s2}}); err != nil {
				t.Fatal(err)
			}
			if err := laptop.Store.PutRoster(s2); err != nil {
				t.Fatal(err)
			}
			s1, _ := laptop.Store.Rosters(0)
			chain := []network.SignedRoster{s1[0], s2}
			if hidden {
				// v3, which the laptop never saw, replaces the code; only
				// the second relay holds it.
				code2, _ := network.NewRecoveryCode()
				n3 := v2.Next()
				n3.RecoveryKey = code2.AdminKey().Public().(ed25519.PublicKey)
				n3.RecoveryBoxKey = code2.BoxKey().PublicKey().Bytes()
				s3, _, err := network.Sign(n3, code.AdminKey())
				if err != nil {
					t.Fatal(err)
				}
				chain = append(chain, s3)
			}
			cb := clientFor(rb.rl, laptop.Keys.Device)
			defer cb.Close()
			if _, err := cb.PushRosters(ctx, relay.RosterPush{Rosters: chain, Claim: rb.claim}); err != nil {
				t.Fatal(err)
			}
			// The old code signs another v2, and the first relay takes it.
			fork := v1.Next()
			fork.Relays = []network.Relay{ra.rl}
			f2, _, err := network.Sign(fork, code.AdminKey())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ca.PushRosters(ctx, relay.RosterPush{Base: 1, Rosters: []network.SignedRoster{f2}}); err != nil {
				t.Fatal(err)
			}

			_, _, err = laptop.Sync(ctx, ca, 0)
			now, _ := laptop.Roster()
			if hidden {
				if !errors.Is(err, network.ErrDropsCode) || now.Version != 3 {
					t.Fatalf("sync = %v, the laptop holds version %d: want the fork refused, on version 3", err, now.Version)
				}
				return
			}
			if err != nil || now.Version != 2 || len(now.Relays) != 1 {
				t.Fatalf("sync = %v, the laptop holds version %d with %d relays: want the fork taken", err, now.Version, len(now.Relays))
			}
		})
	}
}

// A take-over goes ahead without the records the removed kakel's head
// names that nobody holds, and says them as a warning.
func TestTakeOverWarnsOfWhatNobodyHolds(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	a := network.NewID()
	share(t, desktop, a, "the desktop's machine")
	syncOK(t, desktop)
	syncOK(t, laptop)
	// The desktop's head names a record nobody holds.
	r, _ := desktop.Roster()
	ghost := network.NewID()
	sh, err := network.SignHead(r.Network, network.Head{Writer: desktop.Info.Device, Seq: network.MaxRevision,
		Revisions: map[string]uint64{a: 1, ghost: 3}}, desktop.Keys.Device)
	if err != nil {
		t.Fatal(err)
	}
	if err := laptop.Store.PutHead(sh); err != nil {
		t.Fatal(err)
	}
	before, _ := laptop.Roster()
	next := before.Next()
	next.Devices = nil
	for _, d := range before.Devices {
		if d.ID != desktop.Info.Device {
			next.Devices = append(next.Devices, d)
		}
	}
	srAfter, after, err := network.Sign(next, admin)
	if err != nil {
		t.Fatal(err)
	}
	if err := laptop.Store.PutRoster(srAfter); err != nil {
		t.Fatal(err)
	}
	missing, err := laptop.TakeOver(before, after, desktop.Info.Device)
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 1 || missing[0] != ghost {
		t.Fatalf("missing %v", missing)
	}
	if w := TakeOverWarning("desktop", missing); !strings.Contains(w, "desktop's last head names a record this kakel doesn't hold") || !strings.Contains(w, ghost[:8]) {
		t.Fatalf("warning %q", w)
	}
	if laptop.Waiting() != 2 {
		t.Fatalf("%d waiting, want the machine and the desktop's name taken over", laptop.Waiting())
	}
	if _, rev := nameOf(t, laptop, a); rev != 2 {
		t.Fatalf("taken over at revision %d", rev)
	}
}

// offline has k make its edits with no relay answering: they wait.
func offline(t *testing.T, k *Member, tr testRelay, id string, names ...string) {
	t.Helper()
	for _, n := range names {
		share(t, k, id, n)
		time.Sleep(2 * time.Millisecond)
	}
	dead := &relay.NetworkClient{Addr: "127.0.0.1:1", Pin: tr.rl.Pin, Key: k.Keys.Device}
	if _, _, err := k.Sync(ctxOf(t), dead, 0); err == nil {
		t.Fatal("a sync with no relay went through")
	}
}

// The edit made later in time wins a clash, however many edits the
// other kakel made before it: quick edits made offline on the desktop
// lose to one the laptop made after them, and the desktop says so.
func TestSyncQuickOfflineEditsLoseToOneMadeLater(t *testing.T) {
	for _, quick := range []int{2, 3} {
		t.Run(fmt.Sprintf("%d edits", quick), func(t *testing.T) {
			tr := startRelay(t)
			laptop, _, admin := create(t, tr)
			desktop, _ := joinAdmin(t, laptop, admin, "desktop")
			a := network.NewID()
			share(t, laptop, a, "alpha")
			syncOK(t, laptop)
			syncOK(t, desktop)

			var names []string
			for i := range quick {
				names = append(names, fmt.Sprintf("the desktop's %d", i+1))
			}
			offline(t, desktop, tr, a, names...)
			share(t, laptop, a, "the laptop's")
			syncOK(t, laptop)

			rep := syncOK(t, desktop)
			if rep.Sent != 0 || rep.Waiting != 0 || len(rep.Lost) != 1 ||
				!strings.Contains(rep.Lost[0], "This kakel's edit") || !strings.Contains(rep.Lost[0], "laptop's later edit") {
				t.Fatalf("the desktop says %+v", rep)
			}
			// Settled: the next sync has nothing to say.
			if again := syncOK(t, desktop); len(again.Lost) != 0 || again.Sent != 0 {
				t.Fatalf("the next sync says %+v", again)
			}
			syncOK(t, laptop)
			for _, k := range []*Member{laptop, desktop} {
				if n, _ := nameOf(t, k, a); n != "the laptop's" {
					t.Errorf("%s: %q", k.Info.DeviceName, n)
				}
			}
			if got := relayHolds(t, laptop)[a]; got.Revision != 2 {
				t.Errorf("the relay holds revision %d", got.Revision)
			}

			// The desktop edits again, on the laptop's copy: no clash.
			share(t, desktop, a, "the desktop's after")
			if rep := syncOK(t, desktop); rep.Sent != 1 || len(rep.Lost) != 0 {
				t.Fatalf("the desktop's next edit: %+v", rep)
			}
		})
	}
}

// The other way round: the laptop's edit is the earlier one, and the
// desktop's offline edits, all made after it, win on both kakels.
func TestSyncOfflineEditsMadeLaterWin(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	a := network.NewID()
	share(t, laptop, a, "alpha")
	syncOK(t, laptop)
	syncOK(t, desktop)

	share(t, laptop, a, "the laptop's")
	syncOK(t, laptop)
	time.Sleep(5 * time.Millisecond)
	offline(t, desktop, tr, a, "the desktop's 1", "the desktop's 2", "the desktop's 3")

	rep := syncOK(t, desktop)
	if rep.Sent != 1 || rep.Waiting != 0 || len(rep.Lost) != 1 || !strings.Contains(rep.Lost[0], "laptop's edit") {
		t.Fatalf("the desktop says %+v", rep)
	}
	if again := syncOK(t, desktop); len(again.Lost) != 0 || again.Sent != 0 {
		t.Fatalf("the next sync says %+v", again)
	}
	syncOK(t, laptop)
	for _, k := range []*Member{laptop, desktop} {
		if n, _ := nameOf(t, k, a); n != "the desktop's 3" {
			t.Errorf("%s: %q", k.Info.DeviceName, n)
		}
	}
}

// A relay copy that is one of the edits waiting, not the newest, was
// taken already and its answer lost: not a clash, nothing is lost.
func TestSyncAnEditTheRelayTookAlreadyIsNoClash(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	a := network.NewID()
	share(t, laptop, a, "alpha")
	syncOK(t, laptop)
	syncOK(t, desktop)

	first := share(t, desktop, a, "the desktop's 1")
	share(t, desktop, a, "the desktop's 2")
	c, _ := desktop.Client()
	defer c.Close()
	if err := c.PushRecords(ctxOf(t), relay.RecordPush{Records: []relay.PushedRecord{{Base: 1, Sealed: first}}}); err != nil {
		t.Fatal(err)
	}
	rep := syncOK(t, desktop)
	if rep.Sent != 1 || rep.Waiting != 0 || len(rep.Lost) != 0 {
		t.Fatalf("the desktop says %+v", rep)
	}
	syncOK(t, laptop)
	if n, rev := nameOf(t, laptop, a); n != "the desktop's 2" || rev != 3 {
		t.Fatalf("the laptop has %q at %d", n, rev)
	}
}

// A head from the laptop names a revision the relay doesn't serve: the
// desktop says the relay is behind, naming it, whether the relay leaves
// the record out or serves the old copy the desktop holds already.
func TestSyncNamesARelayBehindAHead(t *testing.T) {
	for _, served := range []bool{false, true} {
		name := "the relay leaves it out"
		if served {
			name = "the relay serves the copy held"
		}
		t.Run(name, func(t *testing.T) {
			dr := startDirRelay(t)
			laptop, _, admin := create(t, dr.testRelay)
			desktop, _ := joinAdmin(t, laptop, admin, "desktop")
			a := network.NewID()
			old := share(t, laptop, a, "old host")
			syncOK(t, laptop)
			syncOK(t, desktop)

			// The laptop writes revision 2; the relay forgets it, and the
			// laptop's head reaches the desktop as they meet.
			share(t, laptop, a, "new host")
			syncOK(t, laptop)
			dr.wipe(t, relay.RecordsFile)
			if served {
				c, _ := laptop.Client()
				defer c.Close()
				if err := c.PushRecords(ctxOf(t), relay.RecordPush{Records: []relay.PushedRecord{{Sealed: old}}}); err != nil {
					t.Fatal(err)
				}
			}
			hello, _ := laptop.Hello()
			_, behind, err := desktop.Heard(t.Context(), hello)
			if err != nil || len(behind) != 1 || behind[0] != a {
				t.Fatalf("heard: %v, behind %v", err, behind)
			}

			rep := syncOK(t, desktop)
			if len(rep.Stale) != 1 || !strings.Contains(rep.Stale[0], dr.rl.Address) || !strings.Contains(rep.Stale[0], "the shared machine "+a) || strings.Contains(rep.Stale[0], "old host") {
				t.Fatalf("stale %q", rep.Stale)
			}
			want := "holds back"
			if served {
				want = "offered revision 1"
			}
			if !strings.Contains(rep.Stale[0], want) {
				t.Fatalf("stale %q, want %q", rep.Stale[0], want)
			}
		})
	}
}

// forkOnRelay has the laptop's roster list relays ra and rb at version
// 2, both holding it, and puts a version 2 the recovery key signed on
// ra, listing ra only: a fork. It returns a client for ra.
func forkOnRelay(t *testing.T, laptop *Member, code network.RecoveryCode, admin ed25519.PrivateKey, ra testRelay, rb *dirRelay) *relay.NetworkClient {
	t.Helper()
	ctx := ctxOf(t)
	v1, _ := laptop.Roster()
	next := v1.Next()
	next.Relays = []network.Relay{ra.rl, rb.rl}
	s2, _, err := network.Sign(next, admin)
	if err != nil {
		t.Fatal(err)
	}
	ca := clientFor(ra.rl, laptop.Keys.Device)
	t.Cleanup(ca.Close)
	if _, err := ca.PushRosters(ctx, relay.RosterPush{Base: 1, Rosters: []network.SignedRoster{s2}}); err != nil {
		t.Fatal(err)
	}
	if err := laptop.Store.PutRoster(s2); err != nil {
		t.Fatal(err)
	}
	s1, _ := laptop.Store.Rosters(0)
	cb := clientFor(rb.rl, laptop.Keys.Device)
	if _, err := cb.PushRosters(ctx, relay.RosterPush{Rosters: []network.SignedRoster{s1[0], s2}, Claim: rb.claim}); err != nil {
		t.Fatal(err)
	}
	cb.Close()
	fork := v1.Next()
	fork.Relays = []network.Relay{ra.rl}
	f2, _, err := network.Sign(fork, code.AdminKey())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ca.PushRosters(ctx, relay.RosterPush{Base: 1, Rosters: []network.SignedRoster{f2}}); err != nil {
		t.Fatal(err)
	}
	return ca
}

// A fork the recovery key signed waits while a relay in the roster
// can't be read: it may hold the versions that rule the fork out. The
// sync says so, syncs the records all the same, and takes the fork once
// every relay answers.
func TestSyncAForkWaitsWhileARelayCantBeRead(t *testing.T) {
	ra, rb := startRelay(t), startDirRelay(t)
	laptop, code, admin := create(t, ra)
	ctx := ctxOf(t)
	ca := forkOnRelay(t, laptop, code, admin, ra, rb)

	rb.stop()
	a := network.NewID()
	share(t, laptop, a, "picard")
	_, rep, err := laptop.Sync(ctx, ca, 0)
	now, _ := laptop.Roster()
	if err != nil || now.Version != 2 || len(now.Relays) != 2 {
		t.Fatalf("sync = %v, the laptop holds version %d with %d relays: want the fork left", err, now.Version, len(now.Relays))
	}
	if len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0], "Can't check this roster against the hub at "+rb.rl.Address) ||
		!strings.Contains(rep.Problems[0], "trying again later") {
		t.Fatalf("problems %q", rep.Problems)
	}
	if rep.Sent != 1 {
		t.Fatalf("the records waited too: %+v", rep)
	}
	if !laptop.ForkWaits() {
		t.Fatal("no fork waits")
	}

	rb.start(t, rb.rl.Address)
	_, rep, err = laptop.Sync(ctx, ca, 0)
	now, _ = laptop.Roster()
	if err != nil || len(rep.Problems) != 0 || now.Version != 2 || len(now.Relays) != 1 {
		t.Fatalf("sync = %v (%q), the laptop holds version %d with %d relays: want the fork taken", err, rep.Problems, now.Version, len(now.Relays))
	}
	if laptop.ForkWaits() {
		t.Fatal("the fork taken still waits")
	}
}

// A fork that has waited an hour on a relay that can't be read is
// offered to the user, naming the relay. Syncs still take nothing; the
// user's TakeFork takes it, checked against the relays that answer.
func TestAForkThatWaitedAnHourIsTakenOnlyWhenAsked(t *testing.T) {
	ra, rb := startRelay(t), startDirRelay(t)
	laptop, code, admin := create(t, ra)
	ctx := ctxOf(t)
	ca := forkOnRelay(t, laptop, code, admin, ra, rb)
	rb.stop()
	if _, _, err := laptop.Sync(ctx, ca, 0); err != nil {
		t.Fatal(err)
	}
	if _, ok := laptop.WaitingFork(); ok {
		t.Fatal("offered before it waited an hour")
	}

	t.Cleanup(SetNow(func() time.Time { return time.Now().Add(ForkWaitLong + time.Minute) }))
	w, ok := laptop.WaitingFork()
	if !ok || len(w.Relays) != 1 || w.Relays[0] != rb.rl.Address {
		t.Fatalf("WaitingFork = %+v, %v", w, ok)
	}
	// No click: the syncs go on taking nothing.
	for range 2 {
		if _, _, err := laptop.Sync(ctx, ca, 0); err != nil {
			t.Fatal(err)
		}
	}
	if now, _ := laptop.Roster(); len(now.Relays) != 2 {
		t.Fatalf("the fork was taken with no click: %d relays", len(now.Relays))
	}
	if w2, ok := laptop.WaitingFork(); !ok || !w2.Since.Equal(w.Since) {
		t.Fatalf("waiting since %v, then %v (%v)", w.Since, w2.Since, ok)
	}

	without, err := laptop.TakeFork(ctx)
	if err != nil || len(without) != 1 || without[0] != rb.rl.Address {
		t.Fatalf("TakeFork = %v, %v", without, err)
	}
	if now, _ := laptop.Roster(); now.Version != 2 || len(now.Relays) != 1 {
		t.Fatalf("after TakeFork the laptop holds version %d with %d relays", now.Version, len(now.Relays))
	}
	if _, ok := laptop.WaitingFork(); ok || laptop.ForkWaits() {
		t.Fatal("the fork taken still waits")
	}
}

// While a fork waits, a meeting that hands over a fork reads no relay:
// one that can't be read would hold the meeting up each time.
func TestAMeetingDoesntReadTheRelaysWhileAForkWaits(t *testing.T) {
	ra, rb := startRelay(t), startDirRelay(t)
	laptop, code, admin := create(t, ra)
	ctx := ctxOf(t)
	ca := forkOnRelay(t, laptop, code, admin, ra, rb)
	rb.stop()
	if _, _, err := laptop.Sync(ctx, ca, 0); err != nil {
		t.Fatal(err)
	}
	p, err := ca.Rosters(ctx, 1)
	if err != nil || len(p.Rosters) != 1 {
		t.Fatalf("the fork on the relay: %v, %v", p, err)
	}
	// The relay at rb's address now takes the connection and says
	// nothing: reading it would hold the meeting up for widenEach.
	ln, err := net.Listen("tcp", rb.rl.Address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = conn.Close() })
		}
	}()
	start := time.Now()
	_, err = laptop.takeRun(ctx, p.Rosters[:1], nil, true)
	var wait *forkWaitsError
	if !errors.As(err, &wait) || time.Since(start) > time.Second {
		t.Fatalf("takeRoster in a meeting = %v after %v", err, time.Since(start))
	}
}

// loseOutboxPushes has the outbox's pushes fail, with no answer, until
// the test ends or the func returned is called.
func loseOutboxPushes(t *testing.T) func() {
	t.Helper()
	was := pushRecords
	t.Cleanup(func() { pushRecords = was })
	pushRecords = func(*relay.NetworkClient, context.Context, relay.RecordPush) error {
		return errors.New("connection reset by peer")
	}
	return func() { pushRecords = was }
}

// The desktop's offline edits win a clash, and the newest is above the
// relay's copy already; the push of it fails. The tablet then makes a
// later edit on the relay's copy. The desktop's next sync must see that
// as a clash too, and give way, saying so: never push over it.
func TestSyncAWinThatDidntGoUpStillClashes(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	tablet, _ := joinAdmin(t, laptop, admin, "tablet")
	a := network.NewID()
	share(t, laptop, a, "alpha")
	syncOK(t, laptop)
	syncOK(t, desktop)
	syncOK(t, tablet)

	share(t, laptop, a, "the laptop's")
	syncOK(t, laptop)
	time.Sleep(5 * time.Millisecond)
	offline(t, desktop, tr, a, "the desktop's 1", "the desktop's 2", "the desktop's 3")

	restore := loseOutboxPushes(t)
	c, err := desktop.Client()
	if err != nil {
		t.Fatal(err)
	}
	_, rep, err := desktop.Sync(ctxOf(t), c, 0)
	c.Close()
	if err == nil || len(rep.Lost) != 1 || !strings.Contains(rep.Lost[0], "laptop's edit") || rep.Waiting != 1 {
		t.Fatalf("the desktop's first sync: %v, %+v", err, rep)
	}
	restore()

	syncOK(t, tablet)
	time.Sleep(5 * time.Millisecond)
	share(t, tablet, a, "the tablet's")
	syncOK(t, tablet)

	rep = syncOK(t, desktop)
	if rep.Sent != 0 || rep.Waiting != 0 || len(rep.Lost) != 1 ||
		!strings.Contains(rep.Lost[0], "This kakel's edit") || !strings.Contains(rep.Lost[0], "tablet's later edit") {
		t.Fatalf("the desktop's next sync: %+v", rep)
	}
	syncOK(t, laptop)
	for _, k := range []*Member{laptop, desktop, tablet} {
		if n, _ := nameOf(t, k, a); n != "the tablet's" {
			t.Errorf("%s: %q", k.Info.DeviceName, n)
		}
	}
}

// A head goes up with a push. A record still waiting and not in that
// push is named as the head held names it, not at the copy held: that
// copy may yet lose a clash, and a head naming it would name more than
// any relay holds.
func TestTheNextHeadNamesOnlyWhatGoesUp(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	a, b, fresh := network.NewID(), network.NewID(), network.NewID()
	share(t, desktop, a, "alpha")
	share(t, desktop, b, "bravo")
	syncOK(t, desktop)

	share(t, desktop, a, "alpha 2")
	share(t, desktop, b, "bravo 2")
	share(t, desktop, fresh, "charlie")
	s := &syncer{m: desktop, c: &relay.NetworkClient{Addr: tr.rl.Address}, rep: &SyncReport{}, relayHeads: map[string]uint64{}}
	if err := s.load(); err != nil {
		t.Fatal(err)
	}
	sh, err := s.nextHead(map[string]uint64{b: 2})
	if err != nil {
		t.Fatal(err)
	}
	h, err := network.OpenHead(s.r, sh.signed)
	if err != nil {
		t.Fatal(err)
	}
	if h.Revisions[a] != 1 || h.Revisions[b] != 2 {
		t.Fatalf("the head names alpha at %d and bravo at %d, want 1 and 2", h.Revisions[a], h.Revisions[b])
	}
	if rev, ok := h.Revisions[fresh]; ok {
		t.Fatalf("the head names charlie, never sent, at %d", rev)
	}
}

// A record the desktop pulled but couldn't open yet, as the key it is
// sealed with hasn't reached it, is not the relay's fault: the full
// sync that pulled it says nothing, and neither does the next sync,
// which reads only what changed. Once the key is there, a full sync
// takes it.
func TestSyncDoesntBlameTheRelayForARecordNotOpenedYet(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	desktop, _ := joinAdmin(t, laptop, admin, "desktop")
	a := network.NewID()
	share(t, laptop, a, "alpha")
	syncOK(t, laptop)
	syncOK(t, desktop)

	// The laptop writes revision 2, and its head names it. The desktop's
	// key goes, as if it were one of an epoch not handed to it yet.
	share(t, laptop, a, "alpha 2")
	syncOK(t, laptop)
	keys := filepath.Join(desktop.Dir, storeDir, "keys")
	aside := keys + ".aside"
	if err := os.Rename(keys, aside); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(keys, 0o700); err != nil {
		t.Fatal(err)
	}
	// Nor has the relay one for it yet.
	keysFrom = func(*relay.NetworkClient, context.Context) (relay.KeysPull, error) { return relay.KeysPull{}, nil }
	defer func() { keysFrom = (*relay.NetworkClient).Keys }()

	dc, _ := desktop.Client()
	defer dc.Close()
	since, rep, err := desktop.Sync(ctxOf(t), dc, 0)
	if err != nil || len(rep.Stale) != 0 || rep.Took != 0 {
		t.Fatalf("the full sync: %v, %+v", err, rep)
	}
	_, rep, err = desktop.Sync(ctxOf(t), dc, since)
	if err != nil || len(rep.Stale) != 0 {
		t.Fatalf("the next sync: %v, stale %q", err, rep.Stale)
	}

	if err := os.RemoveAll(keys); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(aside, keys); err != nil {
		t.Fatal(err)
	}
	keysFrom = (*relay.NetworkClient).Keys
	if rep := syncOK(t, desktop); rep.Took != 1 || len(rep.Stale) != 0 {
		t.Fatalf("with the key: %+v", rep)
	}
	if n, _ := nameOf(t, desktop, a); n != "alpha 2" {
		t.Fatalf("the desktop holds %q", n)
	}
}

// A fork that waits on a relay which then comes back holding a version
// that rules it out waits no more: it isn't offered, and the syncs stop
// trying it.
func TestAForkRuledOutWhenTheRelayComesBackWaitsNoMore(t *testing.T) {
	ra, rb := startRelay(t), startDirRelay(t)
	laptop, code, admin := create(t, ra)
	ctx := ctxOf(t)
	ca := forkOnRelay(t, laptop, code, admin, ra, rb)
	rb.stop()
	if _, _, err := laptop.Sync(ctx, ca, 0); err != nil {
		t.Fatal(err)
	}
	if !laptop.ForkWaits() {
		t.Fatal("no fork waits")
	}

	// Back, the second relay holds a v3 the code signed, which the
	// laptop never saw: the fork at v2 would drop it.
	rb.start(t, rb.rl.Address)
	v2, _ := laptop.Roster()
	code2, _ := network.NewRecoveryCode()
	n3 := v2.Next()
	n3.RecoveryKey = code2.AdminKey().Public().(ed25519.PublicKey)
	n3.RecoveryBoxKey = code2.BoxKey().PublicKey().Bytes()
	s3, _, err := network.Sign(n3, code.AdminKey())
	if err != nil {
		t.Fatal(err)
	}
	cb := clientFor(rb.rl, laptop.Keys.Device)
	defer cb.Close()
	if _, err := cb.PushRosters(ctx, relay.RosterPush{Base: 2, Rosters: []network.SignedRoster{s3}}); err != nil {
		t.Fatal(err)
	}

	_, _, err = laptop.Sync(ctx, ca, 0)
	if !errors.Is(err, network.ErrDropsCode) {
		t.Fatalf("sync = %v, want the fork refused", err)
	}
	if laptop.ForkWaits() {
		t.Fatal("the fork ruled out still waits")
	}
	t.Cleanup(SetNow(func() time.Time { return time.Now().Add(ForkWaitLong + time.Minute) }))
	if w, ok := laptop.WaitingFork(); ok {
		t.Fatalf("a fork ruled out is offered: %+v", w)
	}
}
