//go:build !js

package relay

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// junk is a record a device seals over another's: the last revision,
// so nobody could write the record again if the relay took it. It is a
// real seal, by a device that may not seal it.
func (n *testNet) junk(id, kind string, by netMember) network.Sealed {
	r := network.Record{ID: id, Kind: kind, Revision: network.MaxRevision}
	if kind == network.KindPort {
		r.Owner = n.laptop.dev.ID
	}
	return n.seal(by, r)
}

func refusedWith(t *testing.T, err error, status int, what string) {
	t.Helper()
	var refused *NetRefusedError
	if !errors.As(err, &refused) || refused.Status != status {
		t.Errorf("%s: %v, not status %d", what, err, status)
	}
}

func TestNoDeviceJamsAnotherDevicesRecord(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	laptop, server := n.client(n.laptop.key), n.client(n.server.key)
	machine := network.NewID()
	port := network.NewOwnID(n.laptop.dev.ID)
	if err := laptop.PushRecords(ctx(t), RecordPush{Records: []PushedRecord{
		{Sealed: n.seal(n.laptop, network.Record{ID: machine, Kind: network.KindMachine, Revision: 1})},
		{Sealed: n.seal(n.laptop, network.Record{ID: port, Kind: network.KindPort, Revision: 1, Owner: n.laptop.dev.ID})},
	}}); err != nil {
		t.Fatal(err)
	}
	// The server pushes junk at the last revision over the laptop's
	// shared machine and its port; the desktop over the laptop's port.
	// Before the outer signature the relay took each, and nobody could
	// write those records again.
	refusedWith(t, server.PushRecords(ctx(t), RecordPush{Records: []PushedRecord{{Base: 1, Sealed: n.junk(machine, network.KindMachine, n.server)}}}),
		http.StatusForbidden, "a server's junk over a shared machine")
	refusedWith(t, server.PushRecords(ctx(t), RecordPush{Records: []PushedRecord{{Base: 1, Sealed: n.junk(port, network.KindPort, n.server)}}}),
		http.StatusForbidden, "a server's junk over the laptop's port")
	// An admin may seal the laptop's port (it seals every record again
	// under a new epoch), but not past one revision up: no jam.
	refusedWith(t, n.client(n.desktop.key).PushRecords(ctx(t), RecordPush{Records: []PushedRecord{{Base: 1, Sealed: n.junk(port, network.KindPort, n.desktop)}}}),
		http.StatusBadRequest, "an admin's junk at the last revision over the laptop's port")
	// Unsigned junk, as before.
	bare := network.Sealed{ID: machine, Kind: network.KindMachine, Revision: network.MaxRevision, Epoch: 1,
		Nonce: bytes.Repeat([]byte{1}, 24), Box: []byte("junk")}
	refusedWith(t, server.PushRecords(ctx(t), RecordPush{Records: []PushedRecord{{Base: 1, Sealed: bare}}}),
		http.StatusForbidden, "junk with no sealer")
	all, err := laptop.Records(ctx(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range all.Records {
		if r.Revision != 1 {
			t.Errorf("record %s is at revision %d", r.ID, r.Revision)
		}
	}
	// One push carries up to mostPushed records.
	many := make([]PushedRecord, mostPushed+1)
	for i := range many {
		many[i] = PushedRecord{Sealed: bare}
	}
	refusedWith(t, laptop.PushRecords(ctx(t), RecordPush{Records: many}), http.StatusRequestEntityTooLarge, "a push too large")
}

func TestOnlyTheInvitesKeySendsItsEnrolment(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	inv, err := network.NewInvite(n.r1, network.RoleServer, 15*time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	pub := inv.EnrolKey().Public().(ed25519.PublicKey)
	if err := n.client(n.laptop.key).OpenInvite(ctx(t), pub, time.Now().Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	// The server, a device, sends junk for the laptop's invite: before,
	// that used the invite up.
	if err := n.client(n.server.key).SendEnrolment(ctx(t), inv.ID(), []byte("junk")); err == nil {
		t.Fatal("a device sent the enrolment for another's invite")
	}
	joiner := newNetMember(t, network.RoleServer)
	sealed, err := inv.Enrol("nas", joiner.dev, joiner.key, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.client(inv.EnrolKey()).SendEnrolment(ctx(t), inv.ID(), sealed); err != nil {
		t.Fatalf("the invite's own key, after the server tried: %v", err)
	}
	// An invite run out is not open: 404, not "nothing sent yet".
	n.relay.mu.Lock()
	n.relay.invites[inv.ID()].expires = time.Now().Add(-time.Second)
	n.relay.mu.Unlock()
	_, err = n.client(n.laptop.key).Enrolment(ctx(t), inv.ID())
	if err == nil || !strings.Contains(err.Error(), "not open") {
		t.Errorf("reading a run-out invite: %v", err)
	}
	n.relay.mu.Lock()
	_, kept := n.relay.invites[inv.ID()]
	n.relay.mu.Unlock()
	if kept {
		t.Error("a run-out invite was kept")
	}
}

func TestTheOldestRosterVersionsGoOnlyWhenTheyDoNotFit(t *testing.T) {
	n := newTestNet(t)
	signed := []network.SignedRoster{n.v1}
	opened := []*network.Roster{n.r1}
	for range 5 {
		s, r := n.next(opened[len(opened)-1], n.admin, nil)
		signed, opened = append(signed, s), append(opened, r)
	}
	vouch, err := n.code.Vouch(opened[2])
	if err != nil {
		t.Fatal(err)
	}
	rs := func() *rosters {
		return &rosters{signed: signedCopy(signed), opened: append([]*network.Roster(nil), opened...),
			vouch: &network.RecoveryVouch{Version: 3, Sig: vouch}}
	}
	whole, _ := rs().encode()
	// All fit: all kept.
	r := rs()
	if _, err := r.fit(len(whole)); err != nil || len(r.signed) != 6 {
		t.Fatalf("all fit: %d kept, %v", len(r.signed), err)
	}
	// One too few bytes: version 1 goes.
	r = rs()
	if _, err := r.fit(len(whole) - 1); err != nil || r.opened[0].Version != 2 {
		t.Fatalf("one byte over: from version %d, %v", r.opened[0].Version, err)
	}
	// Never past the vouched version 3.
	r = rs()
	if _, err := r.fit(len(whole) / 3); !errors.Is(err, errFull) {
		t.Fatalf("too small for the vouched version on: %v", err)
	}
}

func signedCopy(s []network.SignedRoster) []network.SignedRoster {
	return append([]network.SignedRoster(nil), s...)
}

func TestAnEmptyRelayLetsNoStrangerInWithoutAClaim(t *testing.T) {
	n := newTestNet(t)
	// No claim waiting and no owner: not even the handshake.
	if err := os.Remove(filepath.Join(n.dir, NetworkClaimFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := n.client(n.laptop.key).Rosters(ctx(t), 0); err == nil {
		t.Fatal("an empty relay with no claim let a stranger in")
	}
	// A new token from kakel -relay -network-claim lets one in, with it.
	token, err := NewNetworkClaim(n.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.client(n.laptop.key).PushRosters(ctx(t), RosterPush{Rosters: []network.SignedRoster{n.v1}, Claim: n.claim}); err == nil {
		t.Fatal("the token printed before still claimed the relay")
	}
	if _, err := n.client(n.laptop.key).PushRosters(ctx(t), RosterPush{Rosters: []network.SignedRoster{n.v1}, Claim: token}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(n.dir, NetworkOwnerFile)); err != nil {
		t.Fatalf("no owner file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(n.dir, NetworkClaimFile)); err == nil {
		t.Fatal("the claim token was not used up")
	}
	if _, err := NewNetworkClaim(n.dir); err == nil {
		t.Error("a relay that belongs to a network made a claim token")
	}
}

func TestAWipedRelayTakesBackOnlyItsOwnNetwork(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	v2, r2 := n.next(n.r1, n.admin, nil)
	if _, err := n.client(n.laptop.key).PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{v2}}); err != nil {
		t.Fatal(err)
	}
	wipe := func() {
		t.Helper()
		_ = n.relay.Close()
		for _, f := range []string{RosterFile, RecordsFile} {
			if err := os.Remove(filepath.Join(n.dir, f)); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
		}
		n.start()
		if !n.relay.Owned() {
			t.Fatal("the wipe lost the owner")
		}
	}
	wipe()
	// A stranger's own network, its key listed in it: refused.
	other := newTestNet(t)
	if _, err := n.client(other.laptop.key).PushRosters(ctx(t), RosterPush{Rosters: []network.SignedRoster{other.v1}}); err == nil {
		t.Fatal("a wiped relay took another network")
	}
	// This network from version 2, with no vouch: refused, it could be
	// made up from there.
	_, err := n.client(n.laptop.key).PushRosters(ctx(t), RosterPush{Rosters: []network.SignedRoster{v2}})
	refusedWith(t, err, http.StatusForbidden, "a chain from version 2 without a vouch")
	// With the recovery code's vouch for version 2: taken.
	vouch, err := n.code.Vouch(r2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.client(n.laptop.key).PushRosters(ctx(t), RosterPush{Rosters: []network.SignedRoster{v2},
		Vouch: &network.RecoveryVouch{Version: 2, Sig: vouch}}); err != nil {
		t.Fatalf("a vouched chain: %v", err)
	}
	// Version 1 alone, as a device removed in version 2 would push to
	// get back in: refused, the relay held version 2.
	wipe()
	_, err = n.client(n.laptop.key).PushRosters(ctx(t), RosterPush{Rosters: []network.SignedRoster{n.v1}})
	refusedWith(t, err, http.StatusForbidden, "a chain that stops before the newest version held")
	// From version 1: taken, with no token.
	if _, err := n.client(n.laptop.key).PushRosters(ctx(t), RosterPush{Rosters: []network.SignedRoster{n.v1, v2}}); err != nil {
		t.Fatalf("the chain from the first version: %v", err)
	}
}

// failingLog writes half of what it is given once, then fails, as a
// full disk does.
type failingLog struct {
	logFile
	failed     bool
	noTruncate bool
}

func (f *failingLog) Write(p []byte) (int, error) {
	if !f.failed {
		f.failed = true
		n, _ := f.logFile.Write(p[:len(p)/2])
		return n, errors.New("disk full")
	}
	return f.logFile.Write(p)
}

func (f *failingLog) Truncate(size int64) error {
	if f.noTruncate {
		return errors.New("cannot truncate")
	}
	return f.logFile.Truncate(size)
}

func TestAHalfWrittenRecordsLineIsCutOff(t *testing.T) {
	for _, noTruncate := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), RecordsFile)
		rs, err := readRecords(path)
		if err != nil {
			t.Fatal(err)
		}
		line := func(id string) []logLine {
			return []logLine{{Record: &network.Sealed{ID: id, Kind: network.KindMachine, Revision: 1, Epoch: 1,
				Nonce: bytes.Repeat([]byte{1}, 24), Box: bytes.Repeat([]byte{2}, 300)}}}
		}
		a, b, c := network.NewID(), network.NewID(), network.NewID()
		if err := rs.add(line(a)); err != nil {
			t.Fatal(err)
		}
		rs.file = &failingLog{logFile: rs.file, noTruncate: noTruncate}
		if err := rs.add(line(b)); err == nil {
			t.Fatal("a failed write was taken")
		}
		if err := rs.add(line(c)); err != nil {
			t.Fatalf("the add after a failed write: %v", err)
		}
		rs.close()
		back, err := readRecords(path)
		if err != nil {
			t.Fatal(err)
		}
		back.close()
		_, hasA := back.held[a]
		_, hasB := back.held[b]
		_, hasC := back.held[c]
		if !hasA || hasB || !hasC {
			t.Errorf("truncate fails %v: read back a %v, b %v, c %v", noTruncate, hasA, hasB, hasC)
		}
	}
}

func TestARecordsPullComesInPages(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	c := n.client(n.laptop.key)
	var push []PushedRecord
	for range 6 {
		push = append(push, PushedRecord{Sealed: n.seal(n.laptop, network.Record{ID: network.NewID(), Kind: network.KindMachine,
			Revision: 1, Body: []byte(`"` + strings.Repeat("x", 3000) + `"`)})})
	}
	if err := c.PushRecords(ctx(t), RecordPush{Records: push}); err != nil {
		t.Fatal(err)
	}
	n.relay.mu.Lock()
	n.relay.pullBytes = 7000
	n.relay.mu.Unlock()
	var got int
	since, pages := uint64(0), 0
	for {
		p, err := c.Records(ctx(t), since)
		if err != nil {
			t.Fatal(err)
		}
		got += len(p.Records)
		pages++
		since = p.Revision
		if !p.More {
			break
		}
	}
	if got != 6 || pages < 2 || since != 6 {
		t.Errorf("%d records in %d pages, to revision %d", got, pages, since)
	}
}

func TestAForkToAnOlderEpochDropsTheRecordsOfTheNewer(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	c := n.client(n.laptop.key)
	k2, _ := network.NewDataKey()
	v2, r2 := n.next(n.r1, n.admin, func(r *network.Roster) { r.Epoch, r.KeyCheck = 2, k2.Check() })
	if _, err := c.PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{v2}}); err != nil {
		t.Fatal(err)
	}
	r := network.Record{ID: network.NewID(), Kind: network.KindMachine, Revision: 1, Writer: n.laptop.dev.ID}
	sr, _ := network.SignRecord(n.r1.Network, r, n.laptop.key)
	at2, err := network.Seal(r2, sr, k2, n.laptop.dev.ID, n.laptop.key)
	if err != nil {
		t.Fatal(err)
	}
	at1 := n.seal(n.laptop, network.Record{ID: network.NewID(), Kind: network.KindMachine, Revision: 1})
	if err := c.PushRecords(ctx(t), RecordPush{Records: []PushedRecord{{Sealed: at2}, {Sealed: at1}}}); err != nil {
		t.Fatal(err)
	}
	// The recovery code's v2 stays at epoch 1 and beats the admin's.
	took, _ := n.next(n.r1, n.code.AdminKey(), nil)
	if _, err := c.PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{took}}); err != nil {
		t.Fatal(err)
	}
	all, err := c.Records(ctx(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Records) != 1 || all.Records[0].ID != at1.ID {
		t.Errorf("after the fork the relay serves %d records", len(all.Records))
	}
}

func TestACloseBeforeServeStopsServe(t *testing.T) {
	s, err := NewNetworkServer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(ln) }()
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("Serve after Close: %v", err)
		}
	case <-time.After(5 * time.Second):
		_ = ln.Close()
		t.Fatal("Serve after Close kept serving")
	}
}

func TestARelayThatMissedRevisionsTakesTheNewest(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	laptop := n.client(n.laptop.key)
	id := network.NewID()
	rec := network.Record{ID: id, Kind: network.KindMachine, Revision: 1}
	if err := laptop.PushRecords(ctx(t), RecordPush{Records: []PushedRecord{{Sealed: n.seal(n.laptop, rec)}}}); err != nil {
		t.Fatal(err)
	}
	// Revisions 2 and 3 went to another relay; the kakels hold only 4.
	rec.Revision = 4
	if err := laptop.PushRecords(ctx(t), RecordPush{Records: []PushedRecord{{Base: 1, Sealed: n.seal(n.laptop, rec)}}}); err != nil {
		t.Fatalf("revision 4 over revision 1: %v", err)
	}
	// No further than mostJump, over a copy held or not.
	rec.Revision = 4 + mostJump + 1
	refusedWith(t, laptop.PushRecords(ctx(t), RecordPush{Records: []PushedRecord{{Base: 4, Sealed: n.seal(n.laptop, rec)}}}),
		http.StatusBadRequest, "a record past mostJump over its base")
	far := network.Record{ID: network.NewID(), Kind: network.KindMachine, Revision: mostJump + 1}
	refusedWith(t, laptop.PushRecords(ctx(t), RecordPush{Records: []PushedRecord{{Sealed: n.seal(n.laptop, far)}}}),
		http.StatusBadRequest, "a record not held, past mostJump")
}

func TestOneKakelHoldsFewPushesAtOnce(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	s := n.relay
	who := "a key"
	for range mostHeavyPer {
		if !s.heavyStart(httptestRecorder(), who) {
			t.Fatal("a key's first pushes were refused")
		}
	}
	w := httptestRecorder()
	if s.heavyStart(w, who) || w.Code != http.StatusTooManyRequests {
		t.Fatalf("a key took more than %d places: %d", mostHeavyPer, w.Code)
	}
	if !s.heavyStart(httptestRecorder(), "another key") {
		t.Fatal("another key was refused while the first held its share")
	}
	s.heavyDone("another key")
	for range mostHeavyPer {
		s.heavyDone(who)
	}
	if len(s.heavy) != 0 || len(s.heavyBy) != 0 {
		t.Fatalf("places left held: %d, %v", len(s.heavy), s.heavyBy)
	}
}

func httptestRecorder() *httptest.ResponseRecorder { return httptest.NewRecorder() }
