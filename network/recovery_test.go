package network

import (
	"crypto/ed25519"
	"errors"
	"testing"
)

func TestAThiefAdminCannotDropTheRecoveryKey(t *testing.T) {
	n := newNet(t)
	// adminB is stolen, with the vault open.
	own := newAdminKey(t)
	drop, _ := next(t, n.r1, n.adminB, func(r *Roster) { r.RecoveryKey = pubOf(own) })
	if _, err := Verify(n.r1, drop); !errors.Is(err, ErrNoRecovery) {
		t.Fatalf("a thief replacing the recovery key: %v", err)
	}
	box, _ := NewBoxKey()
	swap, _ := next(t, n.r1, n.adminB, func(r *Roster) { r.RecoveryBoxKey = box.PublicKey().Bytes() })
	if _, err := Verify(n.r1, swap); !errors.Is(err, ErrNoRecovery) {
		t.Fatalf("a thief replacing the recovery box key: %v", err)
	}

	// The recovery key replaces itself, and removes the thief.
	fresh, _ := NewRecoveryCode()
	v2, err := signNext(n.r1, n.code.AdminKey(), func(r *Roster) {
		r.RecoveryKey = pubOf(fresh.AdminKey())
		r.RecoveryBoxKey = fresh.BoxKey().PublicKey().Bytes()
		r.Admins = without(r.Admins, func(a ed25519.PublicKey) bool { return a.Equal(pubOf(n.adminB)) })
	})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := Verify(n.r1, v2)
	if err != nil {
		t.Fatalf("the recovery key replacing itself: %v", err)
	}
	if r2.IsAdminKey(pubOf(n.adminB)) || r2.IsAdminKey(pubOf(n.code.AdminKey())) {
		t.Fatal("the thief or the old code can still sign")
	}
}

func TestARecoverySignedVersionWinsAFork(t *testing.T) {
	n := newNet(t)
	gone := pubOf(n.adminB)
	removeB := func(r *Roster) {
		r.Admins = without(r.Admins, func(a ed25519.PublicKey) bool { return a.Equal(gone) })
	}
	// adminA removes adminB. At the same time adminB, being removed,
	// signs a version 2 of its own, adding a device it controls, and a
	// version 3 on top.
	v2a, _ := next(t, n.r1, n.adminA, removeB)
	v2b, r2b := next(t, n.r1, n.adminB, func(r *Roster) { r.Devices = append(r.Devices, newMember(t, RoleAdmin).dev) })
	v3b, _ := next(t, r2b, n.adminB, nil)

	// A kakel that took the removed admin's fork first.
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartRoster(n.v1, n.r1); err != nil {
		t.Fatal(err)
	}
	for _, v := range []SignedRoster{v2b, v3b} {
		if err := s.PutRoster(v); err != nil {
			t.Fatal(err)
		}
	}
	// adminA's version does not win there: neither is the recovery
	// key's, and the first held stays.
	if err := s.PutRoster(v2a); !errors.Is(err, ErrRosterFork) {
		t.Fatalf("one admin's version over another's: %v", err)
	}

	// The owner takes the network back with the recovery code: a version
	// 2 signed by the recovery key, removing adminB.
	v2r, err := signNext(n.r1, n.code.AdminKey(), removeB)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutRoster(v2r); err != nil {
		t.Fatalf("the recovery version over the removed admin's fork: %v", err)
	}
	r, held, err := s.Roster()
	if err != nil || r.Version != 2 || string(held.Data) != string(v2r.Data) {
		t.Fatalf("the store holds version %v (%v), not the recovery version", r, err)
	}
	if more, _ := s.Rosters(2); len(more) != 0 {
		t.Fatal("the fork's version 3 stayed")
	}
	// The fork loses from now on, here and on a kakel that had the
	// recovery version first.
	if err := s.PutRoster(v2b); !errors.Is(err, ErrRosterFork) {
		t.Fatalf("the removed admin's version 2 again: %v", err)
	}
	if err := s.PutRoster(v3b); !errors.Is(err, ErrRosterFork) {
		t.Fatalf("the removed admin's version 3: %v", err)
	}
	if _, err := Fork(n.r1, v2r, v2b); !errors.Is(err, ErrRosterFork) {
		t.Fatalf("the fork over the recovery version: %v", err)
	}
	if _, err := Fork(n.r1, v2b, v2r); err != nil {
		t.Fatalf("the recovery version over the fork: %v", err)
	}
	// Two versions the recovery key signed: the first held stays.
	other, _ := signNext(n.r1, n.code.AdminKey(), func(r *Roster) { r.Relays = nil })
	if _, err := Fork(n.r1, v2r, other); !errors.Is(err, ErrRosterFork) {
		t.Fatalf("a second recovery version: %v", err)
	}
}

func TestRecoverSaysWhenTheCodeWasReplaced(t *testing.T) {
	n := newNet(t)
	vouch, _ := n.code.Vouch(n.r1)
	fresh, _ := NewRecoveryCode()
	v2, err := signNext(n.r1, n.code.AdminKey(), func(r *Roster) {
		r.RecoveryKey = pubOf(fresh.AdminKey())
		r.RecoveryBoxKey = fresh.BoxKey().PublicKey().Bytes()
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Recover([]SignedRoster{n.v1, v2}, vouch, n.code); !errors.Is(err, ErrCodeReplaced) {
		t.Fatalf("the old code: %v", err)
	}
	r2, _ := Verify(n.r1, v2)
	vouch2, _ := fresh.Vouch(r2)
	if r, err := Recover([]SignedRoster{v2}, vouch2, fresh); err != nil || r.Version != 2 {
		t.Fatalf("the new code: %v", err)
	}
	// The new code's vouch does not make the old code a way in.
	if _, err := Recover([]SignedRoster{v2}, vouch2, n.code); !errors.Is(err, ErrUntrusted) {
		t.Fatalf("the old code with the new vouch: %v", err)
	}
}

func TestTheStoreKeepsTheRecoveryVouch(t *testing.T) {
	n := newNet(t)
	dir := t.TempDir()
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.Vouch(); ok || err != nil {
		t.Fatalf("a vouch in an empty store: %v %v", ok, err)
	}
	vouch, _ := n.code.Vouch(n.r1)
	if err := s.PutVouch(n.r1, vouch); err != nil {
		t.Fatal(err)
	}
	other, _ := NewRecoveryCode()
	bad, _ := other.Vouch(n.r1)
	if err := s.PutVouch(n.r1, bad); !errors.Is(err, ErrForged) {
		t.Fatalf("a vouch by another code: %v", err)
	}
	if s, err = OpenStore(dir); err != nil {
		t.Fatal(err)
	}
	v, ok, err := s.Vouch()
	if err != nil || !ok || v.Version != 1 || string(v.Sig) != string(vouch) {
		t.Fatalf("the vouch after reopening: %+v %v %v", v, ok, err)
	}
	if _, err := Recover([]SignedRoster{n.v1}, v.Sig, n.code); err != nil {
		t.Fatalf("recover from the vouch held: %v", err)
	}
	// A newer version's vouch replaces it, and an older one does not.
	_, r2 := next(t, n.r1, n.adminA, nil)
	vouch2, _ := n.code.Vouch(r2)
	if err := s.PutVouch(r2, vouch2); err != nil {
		t.Fatal(err)
	}
	if err := s.PutVouch(n.r1, vouch); !errors.Is(err, ErrOlder) {
		t.Fatalf("an older vouch: %v", err)
	}
	if v, _, _ := s.Vouch(); v.Version != 2 {
		t.Fatalf("the vouch held is for version %d", v.Version)
	}
}

// signNext signs the version after cur, edited by edit, with key, and
// says what Sign said.
func signNext(cur *Roster, key ed25519.PrivateKey, edit func(*Roster)) (SignedRoster, error) {
	r := cur.Next()
	edit(&r)
	s, _, err := Sign(r, key)
	return s, err
}
