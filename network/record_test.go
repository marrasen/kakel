package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// epochKeys makes a keyring with a fresh data key for one epoch.
func epochKeys(t testing.TB, epoch uint64) (DataKey, Keyring) {
	t.Helper()
	k, err := NewDataKey()
	if err != nil {
		t.Fatal(err)
	}
	return k, Keyring{epoch: k}
}

func write(t testing.TB, n *nw, by member, r Record, epoch uint64, key DataKey) Sealed {
	t.Helper()
	r.Writer = by.dev.ID
	sr, err := SignRecord(n.r1.Network, r, by.key)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Seal(atEpoch(n.r1, epoch, key), sr, key, by.dev.ID, by.key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func machine(id string, rev uint64, body string) Record {
	return Record{ID: id, Kind: KindMachine, Revision: rev, Time: int64(rev) * 1000, Body: json.RawMessage(body)}
}

func TestARecordOpens(t *testing.T) {
	n := newNet(t)
	key, keys := epochKeys(t, 1)
	s := write(t, n, n.laptop, machine(NewID(), 1, `{"name":"nas"}`), 1, key)
	rec, err := OpenRecord(n.r1, keys, nil, s)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Writer != n.laptop.dev.ID || string(rec.Body) != `{"name":"nas"}` {
		t.Fatalf("opened %+v", rec)
	}
	if bytes.Contains(s.Box, []byte("nas")) {
		t.Fatal("the name is in the clear in the sealed record")
	}
}

func TestARecordMovedToAnotherIDIsRefused(t *testing.T) {
	n := newNet(t)
	key, keys := epochKeys(t, 1)
	a, b := NewID(), NewID()
	s := write(t, n, n.laptop, machine(a, 1, `{"host":"10.0.0.2"}`), 1, key)

	// The relay moves it: another ID, revision, kind or epoch.
	for name, move := range map[string]func(*Sealed){
		"id":       func(s *Sealed) { s.ID = b },
		"revision": func(s *Sealed) { s.Revision = 7 },
		"kind":     func(s *Sealed) { s.Kind = KindFolder },
		"epoch":    func(s *Sealed) { s.Epoch = 2 },
	} {
		moved := s
		move(&moved)
		k := Keyring{1: key, 2: key}
		// The relay cannot sign the outside again.
		if _, err := OpenRecord(n.r1, k, nil, moved); !errors.Is(err, ErrForged) {
			t.Errorf("moved %s: %v", name, err)
		}
		// Nor does a device that can: the seal does not hold.
		signOutside(n, &moved, n.laptop)
		if _, err := OpenRecord(n.r1, k, nil, moved); !errors.Is(err, ErrNoKey) {
			t.Errorf("moved %s and signed again: %v", name, err)
		}
	}

	// Someone holding the data key seals the signed record again under
	// another ID. The signature still names the first ID.
	sr, _, err := Unseal(n.r1.Network, s, keys)
	if err != nil {
		t.Fatal(err)
	}
	moved := Sealed{ID: b, Kind: s.Kind, Revision: s.Revision, Epoch: 1}
	var mErr error
	moved.Nonce, moved.Box, mErr = sealWith(n.r1.Network, sr, moved, key)
	if mErr != nil {
		t.Fatal(mErr)
	}
	signOutside(n, &moved, n.laptop)
	if _, err := OpenRecord(n.r1, keys, nil, moved); !errors.Is(err, ErrMoved) {
		t.Fatalf("re-sealed under another ID: %v", err)
	}

	// And a record held for one ID cannot replace another's.
	prev := machine(b, 1, `{}`)
	if _, err := OpenRecord(n.r1, keys, &prev, s); !errors.Is(err, ErrMoved) {
		t.Fatalf("a record over another ID's copy: %v", err)
	}
}

func TestAnOldRecordServedAfterANewerHeadIsCaught(t *testing.T) {
	n := newNet(t)
	key, keys := epochKeys(t, 1)
	id := NewID()
	old := write(t, n, n.laptop, machine(id, 1, `{"hostKey":"old"}`), 1, key)
	write(t, n, n.laptop, machine(id, 2, `{"hostKey":"new"}`), 1, key)
	sh, err := SignHead(n.r1.Network, Head{Writer: n.laptop.dev.ID, Seq: 1,
		Revisions: map[string]uint64{id: 2}}, n.laptop.key)
	if err != nil {
		t.Fatal(err)
	}
	h, err := OpenHead(n.r1, sh)
	if err != nil {
		t.Fatal(err)
	}
	heads := Heads{}
	if err := heads.Add(h); err != nil {
		t.Fatal(err)
	}

	// The relay serves revision 1 only.
	rec, err := OpenRecord(n.r1, keys, nil, old)
	if err != nil {
		t.Fatal(err)
	}
	if err := heads.Check(n.r1, rec); !errors.Is(err, ErrStale) {
		t.Fatalf("revision 1 after a head saying 2: %v", err)
	}

	// An older head does not replace a newer one.
	sh0, _ := SignHead(n.r1.Network, Head{Writer: n.laptop.dev.ID, Seq: 1,
		Revisions: map[string]uint64{id: 1}}, n.laptop.key)
	h0, _ := OpenHead(n.r1, sh0)
	if err := heads.Add(h0); !errors.Is(err, ErrHeadOld) {
		t.Fatalf("an older head: %v", err)
	}

	// A head signed by another device than it names is refused.
	forged, _ := SignHead(n.r1.Network, Head{Writer: n.laptop.dev.ID, Seq: 9}, n.server.key)
	if _, err := OpenHead(n.r1, forged); !errors.Is(err, ErrForged) {
		t.Fatalf("a forged head: %v", err)
	}
}

func TestRecordsFromARemovedDeviceAreRefused(t *testing.T) {
	n := newNet(t)
	key, keys := epochKeys(t, 1)
	port := Record{ID: NewOwnID(n.server.dev.ID), Kind: KindPort, Revision: 1, Owner: n.server.dev.ID, Body: json.RawMessage(`{"port":3000}`)}
	s := write(t, n, n.server, port, 1, key)
	if _, err := OpenRecord(n.r1, keys, nil, s); err != nil {
		t.Fatal(err)
	}
	_, r2 := next(t, n.r1, n.adminA, func(r *Roster) {
		r.Devices = without(r.Devices, func(d Device) bool { return d.ID == n.server.dev.ID })
	})
	if _, err := OpenRecord(r2, keys, nil, s); !errors.Is(err, ErrUnknownWriter) {
		t.Fatalf("a removed device's record: %v", err)
	}
	// A new record it wrote after, with the old key, is refused the same.
	s2 := write(t, n, n.server, Record{ID: port.ID, Kind: KindPort, Revision: 2, Owner: n.server.dev.ID}, 1, key)
	if _, err := OpenRecord(r2, keys, nil, s2); !errors.Is(err, ErrUnknownWriter) {
		t.Fatalf("a removed device's new record: %v", err)
	}
	// Its head goes too.
	sh, _ := SignHead(n.r1.Network, Head{Writer: n.server.dev.ID, Seq: 1}, n.server.key)
	if _, err := OpenHead(r2, sh); !errors.Is(err, ErrUnknownWriter) {
		t.Fatalf("a removed device's head: %v", err)
	}
	hs := Heads{n.server.dev.ID: {Writer: n.server.dev.ID, Seq: 1}}
	hs.Prune(r2)
	if len(hs) != 0 {
		t.Fatal("Prune kept a removed device's head")
	}
	// An admin may delete what it left behind.
	prev := port
	prev.Writer = n.server.dev.ID
	del := write(t, n, n.laptop, Record{ID: port.ID, Kind: KindPort, Revision: 2, Owner: n.server.dev.ID, Deleted: true}, 1, key)
	if _, err := OpenRecord(r2, keys, &prev, del); err != nil {
		t.Fatalf("an admin deleting a removed device's record: %v", err)
	}
}

func TestARecordResealedUnderANewEpochStillVerifies(t *testing.T) {
	n := newNet(t)
	key1, _ := epochKeys(t, 1)
	key2, _ := epochKeys(t, 2)
	s1 := write(t, n, n.desktop, machine(NewID(), 3, `{"name":"pi"}`), 1, key1)

	// An admin seals it again with the new key; it never had the
	// desktop's device key.
	sr, _, err := Unseal(n.r1.Network, s1, Keyring{1: key1})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := Seal(atEpoch(n.r1, 2, key2), sr, key2, n.laptop.dev.ID, n.laptop.key)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := OpenRecord(n.r1, Keyring{2: key2}, nil, s2)
	if err != nil {
		t.Fatalf("re-sealed record: %v", err)
	}
	if rec.Writer != n.desktop.dev.ID || rec.Revision != 3 {
		t.Fatalf("re-sealed record is %+v", rec)
	}
	// A kakel holding only the old key cannot open the new seal.
	if _, err := OpenRecord(n.r1, Keyring{1: key1}, nil, s2); !errors.Is(err, ErrNoKey) {
		t.Fatalf("old key on the new epoch: %v", err)
	}
}

func TestAForgedRecordIsRefused(t *testing.T) {
	n := newNet(t)
	key, keys := epochKeys(t, 1)
	r := machine(NewID(), 1, `{}`)
	r.Writer = n.laptop.dev.ID
	sr, _ := SignRecord(n.r1.Network, r, n.server.key) // the server signs as the laptop
	s, _ := Seal(atEpoch(n.r1, 1, key), sr, key, n.laptop.dev.ID, n.laptop.key)
	if _, err := OpenRecord(n.r1, keys, nil, s); !errors.Is(err, ErrForged) {
		t.Fatalf("a record signed by another device: %v", err)
	}
	// A record signed for another network.
	sr2, _ := SignRecord(NewID(), r, n.laptop.key)
	s2, _ := Seal(atEpoch(n.r1, 1, key), sr2, key, n.laptop.dev.ID, n.laptop.key)
	if _, err := OpenRecord(n.r1, keys, nil, s2); !errors.Is(err, ErrForged) {
		t.Fatalf("a record signed for another network: %v", err)
	}
}

func TestWhoMayWriteWhat(t *testing.T) {
	n := newNet(t)
	key, keys := epochKeys(t, 1)
	open := func(prev *Record, s Sealed) error {
		_, err := OpenRecord(n.r1, keys, prev, s)
		return err
	}

	// A server may not write shared config.
	if err := open(nil, write(t, n, n.server, machine(NewID(), 1, `{}`), 1, key)); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("a server writing a shared machine: %v", err)
	}
	// Nor another device's own record.
	lp := Record{ID: NewOwnID(n.laptop.dev.ID), Kind: KindPort, Revision: 1, Owner: n.laptop.dev.ID}
	if err := open(nil, write(t, n, n.server, lp, 1, key)); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("a server writing the laptop's port: %v", err)
	}
	// Nor take it over by naming itself the owner of the same ID.
	prev := lp
	prev.Writer = n.laptop.dev.ID
	taken := lp
	taken.Revision, taken.Owner = 2, n.server.dev.ID
	if err := open(&prev, write(t, n, n.server, taken, 1, key)); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("a server taking over the laptop's port: %v", err)
	}
	// Nor turn a shared machine into its own.
	shared := machine(NewID(), 1, `{}`)
	shared.Writer = n.laptop.dev.ID
	mine := Record{ID: shared.ID, Kind: KindMachine, Revision: 2, Owner: n.server.dev.ID}
	if err := open(&shared, write(t, n, n.server, mine, 1, key)); err == nil {
		t.Errorf("a server claiming a shared machine was let through")
	}
	// A server writes its own records, and an admin its own.
	sp := Record{ID: NewOwnID(n.server.dev.ID), Kind: KindPort, Revision: 1, Owner: n.server.dev.ID}
	if err := open(nil, write(t, n, n.server, sp, 1, key)); err != nil {
		t.Errorf("a server writing its own port: %v", err)
	}
	if err := open(nil, write(t, n, n.desktop, machine(NewID(), 1, `{}`), 1, key)); err != nil {
		t.Errorf("an admin writing a shared machine: %v", err)
	}
	// An admin may not write a device's own record while it is there.
	if err := open(nil, write(t, n, n.desktop, sp, 1, key)); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("an admin writing a present server's port: %v", err)
	}
	// A kind this kakel does not know: owned by its writer, or written
	// by an admin.
	future := Record{ID: NewOwnID(n.server.dev.ID), Kind: "theme", Revision: 1, Owner: n.server.dev.ID, Body: json.RawMessage(`{}`)}
	if err := open(nil, write(t, n, n.server, future, 1, key)); err != nil {
		t.Errorf("a server's own record of a new kind: %v", err)
	}
	future.Owner = ""
	if err := open(nil, write(t, n, n.server, future, 1, key)); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("a server's shared record of a new kind: %v", err)
	}
}

func TestUnknownKindsAndFieldsAreKept(t *testing.T) {
	n := newNet(t)
	key1, _ := epochKeys(t, 1)
	key2, _ := epochKeys(t, 2)
	// What a newer kakel writes: a new kind, a new field in the body,
	// and a new field on the record itself.
	data := []byte(`{"id":"` + NewID() + `","kind":"theme","revision":4,"writer":"` +
		n.laptop.dev.ID + `","time":5,"body":{"name":"dusk","glow":0.3},"colourDepth":10}`)
	sig, err := sign(n.laptop.key, domainRecord, n.r1.Network, data)
	if err != nil {
		t.Fatal(err)
	}
	s1, err := Seal(atEpoch(n.r1, 1, key1), SignedRecord{Data: data, Sig: sig}, key1, n.laptop.dev.ID, n.laptop.key)
	if err != nil {
		t.Fatal(err)
	}
	// An older kakel seals it again and passes it on.
	sr, _, err := Unseal(n.r1.Network, s1, Keyring{1: key1})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := Seal(atEpoch(n.r1, 2, key2), sr, key2, n.laptop.dev.ID, n.laptop.key)
	if err != nil {
		t.Fatal(err)
	}
	back, rec, err := Unseal(n.r1.Network, s2, Keyring{2: key2})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(back.Data, data) {
		t.Fatalf("the record changed on the way:\n%s\n%s", back.Data, data)
	}
	if _, err := OpenRecord(n.r1, Keyring{2: key2}, nil, s2); err != nil {
		t.Fatalf("the passed-on record: %v", err)
	}
	if rec.Kind != "theme" || !bytes.Contains(rec.Body, []byte("glow")) {
		t.Fatalf("lost the kind or the body: %+v", rec)
	}
}

func TestTheLaterEditWinsAndADeleteStays(t *testing.T) {
	id, w1, w2 := NewID(), NewID(), NewID()
	a := Record{ID: id, Revision: 3, Time: 100, Writer: w1}
	b := Record{ID: id, Revision: 3, Time: 200, Writer: w2}
	if !Newer(b, a) || Newer(a, b) {
		t.Error("the later of two revision 3 edits did not win")
	}
	c := Record{ID: id, Revision: 3, Time: 200, Writer: w1}
	if Newer(b, c) == Newer(c, b) {
		t.Error("a tie in time is not broken one way")
	}
	del := Record{ID: id, Revision: 4, Time: 50, Writer: w1, Deleted: true}
	if !Newer(del, b) {
		t.Error("a delete at a higher revision lost to an older edit")
	}
	if Newer(b, del) {
		t.Error("an older edit brought a deleted record back")
	}
	if err := (Record{ID: id, Kind: KindMachine, Revision: 1, Writer: w1, Deleted: true,
		Body: json.RawMessage(`{"x":1}`)}).check(); err == nil {
		t.Error("a delete marker with a body was let through")
	}
}

// signOutside signs a sealed record as the device by, as Seal does.
func signOutside(n *nw, s *Sealed, by member) {
	s.Sealer = by.dev.ID
	s.Sig, _ = sign(by.key, domainSealed, n.r1.Network, sealedSigned(*s))
}

// sealWith seals a signed record into a chosen envelope, as only
// someone holding the data key could.
func sealWith(network string, sr SignedRecord, s Sealed, key DataKey) ([]byte, []byte, error) {
	plain, err := json.Marshal(sr)
	if err != nil {
		return nil, nil, err
	}
	return sealboxSeal(key[:], plain, sealExtra(network, s))
}

func TestAHeadCountsOnlyForRecordsItsWriterMayWrite(t *testing.T) {
	n := newNet(t)
	keys := Keyring{1: n.key}
	shared := write(t, n, n.laptop, machine(NewID(), 1, `{}`), 1, n.key)
	laptopPort := write(t, n, n.laptop, Record{ID: NewOwnID(n.laptop.dev.ID), Kind: KindPort, Revision: 1,
		Owner: n.laptop.dev.ID}, 1, n.key)
	serverPort := write(t, n, n.server, Record{ID: NewOwnID(n.server.dev.ID), Kind: KindPort, Revision: 3,
		Owner: n.server.dev.ID}, 1, n.key)

	// A stolen server signs a head naming a shared record and the
	// laptop's port at the top, to freeze them.
	sh, err := SignHead(n.r1.Network, Head{Writer: n.server.dev.ID, Seq: 1, Revisions: map[string]uint64{
		shared.ID: MaxRevision, laptopPort.ID: MaxRevision, serverPort.ID: 5,
	}}, n.server.key)
	if err != nil {
		t.Fatal(err)
	}
	h, err := OpenHead(n.r1, sh)
	if err != nil {
		t.Fatal(err)
	}
	heads := Heads{}
	if err := heads.Add(h); err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]Sealed{"shared machine": shared, "laptop's port": laptopPort} {
		rec, err := OpenRecord(n.r1, keys, nil, s)
		if err != nil {
			t.Fatal(err)
		}
		if err := heads.Check(n.r1, rec); err != nil {
			t.Errorf("the server's head froze the %s: %v", name, err)
		}
	}
	// Its head still counts for its own records.
	rec, _ := OpenRecord(n.r1, keys, nil, serverPort)
	if err := heads.Check(n.r1, rec); !errors.Is(err, ErrStale) {
		t.Fatalf("the server's own port, older than its head: %v", err)
	}
}

func TestMissingFindsWhatTheRelayHoldsBack(t *testing.T) {
	a, b, c := NewID(), NewID(), NewID()
	heads := Heads{
		"w1": {Writer: "w1", Seq: 1, Revisions: map[string]uint64{a: 3, b: 1}},
		"w2": {Writer: "w2", Seq: 1, Revisions: map[string]uint64{c: 2}},
	}
	got := heads.Missing(map[string]uint64{a: 2, b: 1})
	if len(got) != 2 || got[0] > got[1] || !((got[0] == a && got[1] == c) || (got[0] == c && got[1] == a)) {
		t.Fatalf("missing %v, want %s and %s", got, a, c)
	}
	if got := heads.Missing(map[string]uint64{a: 3, b: 1, c: 2}); len(got) != 0 {
		t.Fatalf("missing %v with everything held", got)
	}
}

func TestADeviceCannotTakeAnotherDevicesRecordID(t *testing.T) {
	n := newNet(t)
	keys := Keyring{1: n.key}
	// The server writes a port under the ID of the laptop's port, to a
	// kakel that does not hold the laptop's yet.
	id := NewOwnID(n.laptop.dev.ID)
	evil := Record{ID: id, Kind: KindPort, Revision: 9, Owner: n.server.dev.ID}
	if _, err := OpenRecord(n.r1, keys, nil, write(t, n, n.server, evil, 1, n.key)); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("a server's port under the laptop's ID: %v", err)
	}
	// Or under a random ID that is no device's.
	evil.ID = NewID()
	if _, err := OpenRecord(n.r1, keys, nil, write(t, n, n.server, evil, 1, n.key)); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("a server's port under a random ID: %v", err)
	}
	// Two devices may not share an ID prefix.
	twin := newMember(t, RoleServer)
	twin.dev.ID = IDPrefix(n.server.dev.ID) + NewID()[:idLen]
	if _, _, err := Sign(withDevice(n.r1, twin.dev), n.adminA); !errors.Is(err, ErrMalformed) {
		t.Fatalf("two devices with one prefix: %v", err)
	}

	// The store refuses a record that changes kind.
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := write(t, n, n.laptop, machine(NewID(), 1, `{}`), 1, n.key)
	if err := s.PutRecord(m); err != nil {
		t.Fatal(err)
	}
	moved := m
	moved.Kind, moved.Revision = KindFolder, 2
	if err := s.PutRecord(moved); !errors.Is(err, ErrMoved) {
		t.Fatalf("the store took a kind change: %v", err)
	}
}

func TestARosterRefusesRepeatedKeys(t *testing.T) {
	n := newNet(t)
	for name, edit := range map[string]func(*Device){
		"host key":          func(d *Device) { d.HostKey = n.laptop.dev.HostKey },
		"box key":           func(d *Device) { d.BoxKey = n.laptop.dev.BoxKey },
		"recovery box key":  func(d *Device) { d.BoxKey = n.r1.RecoveryBoxKey },
		"device key":        func(d *Device) { d.DeviceKey = n.laptop.dev.DeviceKey },
		"device ID":         func(d *Device) { d.ID = n.laptop.dev.ID },
		"role left out":     func(d *Device) { d.Role = "" },
		"short host key":    func(d *Device) { d.HostKey = d.HostKey[:5] },
		"ID that is no hex": func(d *Device) { d.ID = "../../" + d.ID[6:] },
	} {
		d := newMember(t, RoleServer).dev
		edit(&d)
		if _, _, err := Sign(withDevice(n.r1, d), n.adminA); !errors.Is(err, ErrMalformed) {
			t.Errorf("a device with a repeated or bad %s: %v", name, err)
		}
	}
	// The recovery key is not an admin key too.
	r := n.r1.Next()
	r.Admins = append(r.Admins, r.RecoveryKey)
	if _, _, err := Sign(r, n.adminA); !errors.Is(err, ErrMalformed) {
		t.Errorf("the recovery key as an admin key: %v", err)
	}
}

func TestRevisionsAreCapped(t *testing.T) {
	n := newNet(t)
	r := machine(NewID(), MaxRevision+1, `{}`)
	r.Writer = n.laptop.dev.ID
	if _, err := SignRecord(n.r1.Network, r, n.laptop.key); !errors.Is(err, ErrMalformed) {
		t.Fatalf("a revision past the cap: %v", err)
	}
	r.Revision = MaxRevision
	if _, err := SignRecord(n.r1.Network, r, n.laptop.key); err != nil {
		t.Fatalf("the top revision: %v", err)
	}
	if _, err := SignHead(n.r1.Network, Head{Writer: n.laptop.dev.ID, Seq: 1,
		Revisions: map[string]uint64{r.ID: MaxRevision + 1}}, n.laptop.key); !errors.Is(err, ErrMalformed) {
		t.Fatalf("a head past the cap: %v", err)
	}
	ro := n.r1.Next()
	ro.Version = MaxRevision + 1
	if _, _, err := Sign(ro, n.adminA); !errors.Is(err, ErrMalformed) {
		t.Fatalf("a roster version past the cap: %v", err)
	}
}

func TestSignedJSONIsReadOneWayOnly(t *testing.T) {
	n := newNet(t)
	id := NewID()
	base := `"id":"` + id + `","kind":"machine","revision":2,"writer":"` + n.laptop.dev.ID + `","time":5`
	for name, data := range map[string]string{
		"a name twice":           `{` + base + `,"revision":9}`,
		"a name in another case": `{` + base + `,"Revision":9}`,
		"a name twice in a body": `{` + base + `,"body":{"host":"a","host":"b"}}`,
	} {
		if _, err := decodeRecord([]byte(data)); !errors.Is(err, ErrMalformed) {
			t.Errorf("a record with %s: %v", name, err)
		}
	}
	if _, err := decodeRecord([]byte(`{` + base + `}`)); err != nil {
		t.Fatalf("a plain record: %v", err)
	}
	// The same holds inside a roster, down to its devices.
	good, _ := next(t, n.r1, n.adminA, nil)
	bent := []byte(string(good.Data[:len(good.Data)-1]) + `,"devices":[]}`)
	sig, _ := sign(n.adminA, domainRoster, "", bent)
	if _, err := Verify(n.r1, SignedRoster{Data: bent, Signer: pubOf(n.adminA), Sig: sig}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("a roster with its devices twice: %v", err)
	}
	folded := []byte(strings.Replace(string(good.Data), `"hostKey"`, `"HostKey"`, 1))
	sig, _ = sign(n.adminA, domainRoster, "", folded)
	if _, err := Verify(n.r1, SignedRoster{Data: folded, Signer: pubOf(n.adminA), Sig: sig}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("a device's host key named in another case: %v", err)
	}
}

// withDevice is the version after r with one more device, unsigned.
func withDevice(r *Roster, d Device) Roster {
	n := r.Next()
	n.Devices = append(n.Devices, d)
	return n
}

func TestOnlyADeviceThatMaySealARecordSignsItsOutside(t *testing.T) {
	n := newNet(t)
	key, _ := epochKeys(t, 1)
	// junk is a record as anyone could make it: a high revision and a
	// box nobody can open.
	junk := func(id, kind string, by member) Sealed {
		s := Sealed{ID: id, Kind: kind, Revision: MaxRevision, Epoch: 1,
			Nonce: bytes.Repeat([]byte{1}, 24), Box: []byte("junk")}
		signOutside(n, &s, by)
		return s
	}
	shared := NewID()
	laptopPort := NewOwnID(n.laptop.dev.ID)
	serverPort := NewOwnID(n.server.dev.ID)
	for name, c := range map[string]struct {
		s    Sealed
		want error
	}{
		"a server over a shared machine":    {junk(shared, KindMachine, n.server), ErrSealer},
		"a server over the laptop's port":   {junk(laptopPort, KindPort, n.server), ErrSealer},
		"an admin over a present's port":    {junk(serverPort, KindPort, n.desktop), nil},
		"a server over a new kind's record": {junk(laptopPort, "theme", n.server), ErrSealer},
		"a server over its own port":        {junk(serverPort, KindPort, n.server), nil},
		"an admin over a shared machine":    {junk(shared, KindMachine, n.desktop), nil},
		"an admin over a new kind's record": {junk(laptopPort, "theme", n.desktop), nil},
	} {
		if err := CheckSealed(n.r1, c.s); !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
			t.Errorf("%s: %v, not %v", name, err, c.want)
		}
	}
	// A sealer not in the roster, or a signature that does not hold.
	stranger := newMember(t, RoleAdmin)
	if err := CheckSealed(n.r1, junk(shared, KindMachine, stranger)); !errors.Is(err, ErrUnknownWriter) {
		t.Errorf("a stranger's seal: %v", err)
	}
	forged := junk(shared, KindMachine, n.laptop)
	forged.Revision--
	if err := CheckSealed(n.r1, forged); !errors.Is(err, ErrForged) {
		t.Errorf("a seal changed after signing: %v", err)
	}
	// Once the server has left, an admin seals its port: to take it
	// over or delete it.
	_, r2 := next(t, n.r1, n.adminA, func(r *Roster) {
		r.Devices = without(r.Devices, func(d Device) bool { return d.ID == n.server.dev.ID })
	})
	if err := CheckSealed(r2, junk(serverPort, KindPort, n.desktop)); err != nil {
		t.Errorf("an admin sealing a removed server's port: %v", err)
	}
	// An admin seals a present server's record again, as after a
	// removal: the record inside is still the server's, so it opens.
	sp := Record{ID: serverPort, Kind: KindPort, Revision: 1, Writer: n.server.dev.ID, Owner: n.server.dev.ID}
	sr, err := SignRecord(n.r1.Network, sp, n.server.key)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Seal(atEpoch(n.r1, 1, key), sr, key, n.desktop.dev.ID, n.desktop.key)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := OpenRecord(n.r1, Keyring{1: key}, nil, s); err != nil || got.Writer != n.server.dev.ID {
		t.Errorf("a present server's port sealed again by an admin: %v", err)
	}
	// Seal refuses a key that is not the sealer's.
	if _, err := Seal(atEpoch(n.r1, 1, key), sr, key, n.desktop.dev.ID, n.server.key); err == nil {
		t.Error("Seal signed with another device's key")
	}
}

// A clash goes to the edit made later in time, whatever its revision;
// the revision only breaks a tie in time.
func TestAClashGoesToTheLaterEditInTime(t *testing.T) {
	id, w1, w2 := NewID(), NewID(), NewID()
	quick := Record{ID: id, Revision: 4, Time: 100, Writer: w1}
	later := Record{ID: id, Revision: 2, Time: 200, Writer: w2}
	if !LaterEdit(later, quick) || LaterEdit(quick, later) {
		t.Error("three quick edits beat one made after them")
	}
	same := Record{ID: id, Revision: 3, Time: 200, Writer: w1}
	if !LaterEdit(same, later) || LaterEdit(later, same) {
		t.Error("a tie in time did not go to the higher revision")
	}
	twin := Record{ID: id, Revision: 2, Time: 200, Writer: w1}
	if LaterEdit(twin, later) == LaterEdit(later, twin) {
		t.Error("a full tie is not broken one way")
	}
}
