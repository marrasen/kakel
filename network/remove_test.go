package network

import (
	"bytes"
	"errors"
	"testing"
)

// tied is n with each admin device tied to an admin key: the laptop to
// adminA, the desktop to adminB, at version 2.
func tied(t *testing.T, n *nw) *Roster {
	t.Helper()
	_, r2 := next(t, n.r1, n.adminA, func(r *Roster) {
		for i := range r.Devices {
			switch r.Devices[i].ID {
			case n.laptop.dev.ID:
				r.Devices[i].Admin = pubOf(n.adminA)
			case n.desktop.dev.ID:
				r.Devices[i].Admin = pubOf(n.adminB)
			}
		}
	})
	return r2
}

// Drop takes a device off, and the admin key tied to it with it.
func TestDropTakesTheAdminKeyToo(t *testing.T) {
	n := newNet(t)
	r2 := tied(t, n)
	r := r2.Next()
	d, ok := r.Drop(n.desktop.dev.ID)
	if !ok || d.ID != n.desktop.dev.ID {
		t.Fatalf("dropped %v %+v", ok, d)
	}
	if _, in := r.Device(n.desktop.dev.ID); in || r.IsAdminKey(pubOf(n.adminB)) {
		t.Fatal("the desktop or its admin key stayed")
	}
	if !r.IsAdminKey(pubOf(n.adminA)) {
		t.Fatal("the laptop's admin key went too")
	}
	if _, ok := r.Drop("nobody"); ok {
		t.Fatal("dropped a device not listed")
	}
	// The version held is untouched.
	if _, in := r2.Device(n.desktop.dev.ID); !in || len(r2.Admins) != 2 {
		t.Fatal("Drop changed the version it was taken from")
	}
	s, _, err := Sign(r, n.adminA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(r2, s); err != nil {
		t.Fatal(err)
	}
	// The dropped key signs no more.
	r3, _ := Verify(r2, s)
	late := r3.Next()
	sl, _, err := Sign(late, n.adminB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(r3, sl); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("the removed desktop's admin key signed the next version: %v", err)
	}
}

// A device's admin key must be one of the admins, an admin's own, and
// shaped as a key.
func TestADevicesAdminKeyChecks(t *testing.T) {
	n := newNet(t)
	bad := func(edit func(*Roster)) {
		t.Helper()
		r := n.r1.Next()
		edit(&r)
		if _, _, err := Sign(r, n.adminA); !errors.Is(err, ErrMalformed) {
			t.Fatalf("signed: %v", err)
		}
	}
	bad(func(r *Roster) { r.Devices[0].Admin = pubOf(newAdminKey(t)) })
	bad(func(r *Roster) { r.Devices[0].Admin = []byte{1, 2, 3} })
	bad(func(r *Roster) { r.Devices[2].Admin = pubOf(n.adminA) })
}

// Version 1 needs an admin key; a later one may have none once the last
// admin was removed with the recovery code, which alone signs on.
func TestOnlyTheRecoveryKeySignsARosterWithNoAdmin(t *testing.T) {
	n := newNet(t)
	r := n.r1.Next()
	r.Version, r.Prev = 1, nil
	r.Admins = nil
	if _, _, err := Sign(r, n.adminA); !errors.Is(err, ErrMalformed) {
		t.Fatalf("a first version with no admin: %v", err)
	}
	s, r2 := next(t, n.r1, n.code.AdminKey(), func(r *Roster) {
		r.Admins = nil
		r.Drop(n.laptop.dev.ID)
		r.Drop(n.desktop.dev.ID)
	})
	if _, err := Verify(n.r1, s); err != nil {
		t.Fatal(err)
	}
	s3, _, err := Sign(r2.Next(), n.adminA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(r2, s3); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("an old admin key signed after: %v", err)
	}
	s3, _, err = Sign(r2.Next(), n.code.AdminKey())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(r2, s3); err != nil {
		t.Fatalf("the recovery key: %v", err)
	}
}

// NewEpoch moves the epoch up with a fresh key, which every device and
// the recovery code unwrap, and the key before does not open what is
// sealed with it.
func TestNewEpoch(t *testing.T) {
	n := newNet(t)
	r := n.r1.Next()
	r.Drop(n.desktop.dev.ID)
	key, err := NewEpoch(&r)
	if err != nil {
		t.Fatal(err)
	}
	if r.Epoch != 2 || key == n.key || bytes.Equal(r.KeyCheck, n.r1.KeyCheck) {
		t.Fatalf("epoch %d", r.Epoch)
	}
	s, r2, err := Sign(r, n.adminA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(n.r1, s); err != nil {
		t.Fatal(err)
	}
	w, err := WrapForAll(r2, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := w.Devices[n.desktop.dev.ID]; ok {
		t.Fatal("the new key is wrapped for the removed desktop")
	}
	if k, err := UnwrapDataKey(r2, w.Recovery, n.code.BoxKey()); err != nil || k != key {
		t.Fatalf("the recovery code: %v", err)
	}
	if k, err := UnwrapDataKey(r2, w.Devices[n.server.dev.ID], n.server.box); err != nil || k != key {
		t.Fatalf("the server: %v", err)
	}
}

// RosterOf finds the newest version held of an epoch.
func TestStoreRosterOf(t *testing.T) {
	n := newNet(t)
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartRoster(n.v1, n.r1); err != nil {
		t.Fatal(err)
	}
	r := n.r1.Next()
	if _, err := NewEpoch(&r); err != nil {
		t.Fatal(err)
	}
	s2, r2, err := Sign(r, n.adminA)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutRoster(s2); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := s.RosterOf(1); err != nil || !ok || got.Version != 1 {
		t.Fatalf("epoch 1: %v %v", ok, err)
	}
	if got, ok, err := s.RosterOf(2); err != nil || !ok || got.Version != r2.Version {
		t.Fatalf("epoch 2: %v %v", ok, err)
	}
	if _, ok, _ := s.RosterOf(3); ok {
		t.Fatal("found an epoch not reached")
	}
}
