package network

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestARemovedDevicesRecordsSurviveOnAnotherKakel(t *testing.T) {
	n := newNet(t)
	keys1 := Keyring{1: n.key}
	desk := n.desktop.dev.ID
	// The desktop added a shared machine and has a machine of its own;
	// the laptop added another shared machine.
	nas := write(t, n, n.desktop, machine(NewID(), 4, `{"name":"nas"}`), 1, n.key)
	pi := write(t, n, n.desktop, Record{ID: NewOwnID(desk), Kind: KindDeviceMachine, Revision: 2,
		Owner: desk, Body: json.RawMessage(`{"name":"pi"}`)}, 1, n.key)
	box := write(t, n, n.laptop, machine(NewID(), 1, `{"name":"box"}`), 1, n.key)
	var held []Record
	for _, s := range []Sealed{nas, pi, box} {
		rec, err := OpenRecord(n.r1, keys1, nil, s)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, rec)
	}

	// The laptop removes the desktop, starts a new epoch, and in the
	// same step takes over the desktop's records.
	k2, _ := NewDataKey()
	v2, r2 := next(t, n.r1, n.adminA, func(r *Roster) {
		r.Devices = without(r.Devices, func(d Device) bool { return d.ID == desk })
		r.Epoch, r.KeyCheck = 2, k2.Check()
	})
	signed, err := TakeOver(r2, desk, held, nil, n.laptop.dev.ID, n.laptop.key, time.Unix(1_800_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(signed) != 2 {
		t.Fatalf("took over %d records, not the desktop's 2", len(signed))
	}

	// The server, another kakel, follows the roster and opens them.
	sr2, err := Verify(n.r1, v2)
	if err != nil {
		t.Fatal(err)
	}
	for i, sr := range signed {
		sealed, err := Seal(r2, sr, k2, n.laptop.dev.ID, n.laptop.key)
		if err != nil {
			t.Fatal(err)
		}
		old := held[i]
		rec, err := OpenRecord(sr2, Keyring{2: k2}, &old, sealed)
		if err != nil {
			t.Fatalf("record %d after the removal: %v", i, err)
		}
		if rec.Revision != old.Revision+1 || rec.Writer != n.laptop.dev.ID ||
			rec.Owner != old.Owner || string(rec.Body) != string(old.Body) || !Newer(rec, old) {
			t.Fatalf("taken over as %+v from %+v", rec, old)
		}
	}
	// What the desktop wrote no longer opens on its own.
	if _, err := OpenRecord(sr2, keys1, nil, nas); !errors.Is(err, ErrUnknownWriter) {
		t.Fatalf("the desktop's own copy: %v", err)
	}

	// Only an admin in the roster takes over, and only from a device
	// that has left it.
	if _, err := TakeOver(n.r1, desk, held, nil, n.laptop.dev.ID, n.laptop.key, time.Now()); err == nil {
		t.Fatal("took over from a device still in the roster")
	}
	if _, err := TakeOver(r2, desk, held, nil, n.server.dev.ID, n.server.key, time.Now()); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("a server taking over: %v", err)
	}
	if _, err := TakeOver(r2, desk, held, nil, n.laptop.dev.ID, n.server.key, time.Now()); err == nil {
		t.Fatal("took over with another device's key")
	}
}

func TestATakeOverKeepsFieldsItDoesNotKnow(t *testing.T) {
	n := newNet(t)
	data := []byte(`{"id":"` + NewID() + `","kind":"theme","revision":4,"writer":"` +
		n.desktop.dev.ID + `","time":5,"body":{"glow":0.3},"colourDepth":10}`)
	rec, err := decodeRecord(data)
	if err != nil {
		t.Fatal(err)
	}
	_, r2 := next(t, n.r1, n.adminA, func(r *Roster) {
		r.Devices = without(r.Devices, func(d Device) bool { return d.ID == n.desktop.dev.ID })
	})
	signed, err := TakeOver(r2, n.desktop.dev.ID, []Record{rec}, nil, n.laptop.dev.ID, n.laptop.key, time.Now())
	if err != nil || len(signed) != 1 {
		t.Fatalf("take over: %v", err)
	}
	back, err := decodeRecord(signed[0].Data)
	if err != nil {
		t.Fatal(err)
	}
	if string(back.Unknown) != `{"colourDepth":10}` || back.Revision != 5 {
		t.Fatalf("taken over as %s", signed[0].Data)
	}
}

func TestATakeOverFromAStaleCopyIsRefused(t *testing.T) {
	n := newNet(t)
	desk := n.desktop.dev.ID
	// The laptop holds revision 4 of a machine the desktop wrote; the
	// desktop has since written revision 5, which the relay has.
	old := machine(NewID(), 4, `{"name":"nas"}`)
	old.Writer = desk
	_, r2 := next(t, n.r1, n.adminA, func(r *Roster) {
		r.Devices = without(r.Devices, func(d Device) bool { return d.ID == desk })
	})
	heads := Heads{desk: {Writer: desk, Seq: 2, Revisions: map[string]uint64{old.ID: 5}}}
	now := time.Now()
	if _, err := TakeOver(r2, desk, []Record{old}, heads, n.laptop.dev.ID, n.laptop.key, now); !errors.Is(err, ErrSyncFirst) {
		t.Fatalf("a take over from revision 4 with 5 on the relay: %v", err)
	}
	// Or the laptop edited it to revision 5 elsewhere, and holds 4 here.
	heads = Heads{n.laptop.dev.ID: {Writer: n.laptop.dev.ID, Seq: 1, Revisions: map[string]uint64{old.ID: 5}}}
	if _, err := TakeOver(r2, desk, []Record{old}, heads, n.laptop.dev.ID, n.laptop.key, now); !errors.Is(err, ErrSyncFirst) {
		t.Fatalf("a take over behind another admin's head: %v", err)
	}
	// A record the desktop's head names that nobody holds does not stop
	// the take-over: a stolen desktop could name one that never existed,
	// at the highest revision, to keep its records from ever being taken
	// over. TakeOverMissing names it, to say so.
	madeUp := NewID()
	heads = Heads{desk: {Writer: desk, Seq: 2, Revisions: map[string]uint64{old.ID: 4, madeUp: MaxRevision}}}
	got, err := TakeOver(r2, desk, []Record{old}, heads, n.laptop.dev.ID, n.laptop.key, now)
	if err != nil || len(got) != 1 {
		t.Fatalf("a made-up record in the removed device's head stopped the take over: %d records, %v", len(got), err)
	}
	if miss := TakeOverMissing(desk, []Record{old}, heads); len(miss) != 1 || miss[0] != madeUp {
		t.Fatalf("TakeOverMissing = %v, want [%s]", miss, madeUp)
	}
	// A server's head naming the shared machine says nothing: it may
	// not write it.
	heads = Heads{
		desk:            {Writer: desk, Seq: 2, Revisions: map[string]uint64{old.ID: 4}},
		n.server.dev.ID: {Writer: n.server.dev.ID, Seq: 1, Revisions: map[string]uint64{old.ID: 99}},
	}
	if got, err := TakeOver(r2, desk, []Record{old}, heads, n.laptop.dev.ID, n.laptop.key, now); err != nil || len(got) != 1 {
		t.Fatalf("a take over with everything held: %v", err)
	}
}
