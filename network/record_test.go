package network

import (
	"bytes"
	"encoding/json"
	"errors"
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
	s, err := Seal(n.r1.Network, sr, epoch, key)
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
		if _, err := OpenRecord(n.r1, k, nil, moved); !errors.Is(err, ErrNoKey) {
			t.Errorf("moved %s: %v", name, err)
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
	if err := heads.Check(rec); !errors.Is(err, ErrStale) {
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
	port := Record{ID: NewID(), Kind: KindPort, Revision: 1, Owner: n.server.dev.ID, Body: json.RawMessage(`{"port":3000}`)}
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
	s2, err := Seal(n.r1.Network, sr, 2, key2)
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
	s, _ := Seal(n.r1.Network, sr, 1, key)
	if _, err := OpenRecord(n.r1, keys, nil, s); !errors.Is(err, ErrForged) {
		t.Fatalf("a record signed by another device: %v", err)
	}
	// A record signed for another network.
	sr2, _ := SignRecord(NewID(), r, n.laptop.key)
	s2, _ := Seal(n.r1.Network, sr2, 1, key)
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
	lp := Record{ID: NewID(), Kind: KindPort, Revision: 1, Owner: n.laptop.dev.ID}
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
	sp := Record{ID: NewID(), Kind: KindPort, Revision: 1, Owner: n.server.dev.ID}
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
	future := Record{ID: NewID(), Kind: "theme", Revision: 1, Owner: n.server.dev.ID, Body: json.RawMessage(`{}`)}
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
	s1, err := Seal(n.r1.Network, SignedRecord{Data: data, Sig: sig}, 1, key1)
	if err != nil {
		t.Fatal(err)
	}
	// An older kakel seals it again and passes it on.
	sr, _, err := Unseal(n.r1.Network, s1, Keyring{1: key1})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := Seal(n.r1.Network, sr, 2, key2)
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

// sealWith seals a signed record into a chosen envelope, as only
// someone holding the data key could.
func sealWith(network string, sr SignedRecord, s Sealed, key DataKey) ([]byte, []byte, error) {
	plain, err := json.Marshal(sr)
	if err != nil {
		return nil, nil, err
	}
	return sealboxSeal(key[:], plain, sealExtra(network, s))
}
