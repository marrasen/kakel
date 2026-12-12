package netmember

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// dirRelay is a network relay kept in a folder of its own, which can be
// stopped, wiped and started again on the same address.
type dirRelay struct {
	testRelay
	dir string
	srv *relay.NetworkServer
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
	d.start(t, "127.0.0.1:0")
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
	if len(rep.Lost) != 1 || !strings.Contains(rep.Lost[0], "laptop's edit") || !strings.Contains(rep.Lost[0], `"the laptop's"`) {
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
	if len(rep.Stale) != 1 || !strings.Contains(rep.Stale[0], dr.rl.Address) || !strings.Contains(rep.Stale[0], `"old host"`) {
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
	sh, err := network.SignHead(r.Network, network.Head{Writer: desktop.Info.Device, Seq: 99,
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
	if w := TakeOverWarning("desktop", missing); !strings.Contains(w, "desktop wrote one record") || !strings.Contains(w, ghost[:8]) {
		t.Fatalf("warning %q", w)
	}
	if laptop.Waiting() != 2 {
		t.Fatalf("%d waiting, want the machine and the desktop's name taken over", laptop.Waiting())
	}
	if _, rev := nameOf(t, laptop, a); rev != 2 {
		t.Fatalf("taken over at revision %d", rev)
	}
}
