package network

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"testing"
)

func TestARosterChainVerifies(t *testing.T) {
	n := newNet(t)
	r1, err := Verify(nil, n.v1)
	if err != nil {
		t.Fatal(err)
	}
	extra := newMember(t, RoleServer)
	v2, _ := next(t, r1, n.adminB, func(r *Roster) { r.Devices = append(r.Devices, extra.dev) })
	r2, err := Verify(r1, v2)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r2.Device(extra.dev.ID); !ok || r2.Version != 2 {
		t.Fatalf("version 2 is %d and has the new device: %v", r2.Version, ok)
	}
	v3, _ := next(t, r2, n.adminA, nil)
	if _, err := Advance(r1, []SignedRoster{v2, v3}); err != nil {
		t.Fatal(err)
	}
}

func TestAForgedVersionIsRefused(t *testing.T) {
	n := newNet(t)
	stranger := newAdminKey(t)

	// Signed by a key that is no admin.
	v2, _ := next(t, n.r1, stranger, func(r *Roster) { r.Devices = append(r.Devices, newMember(t, RoleAdmin).dev) })
	if _, err := Verify(n.r1, v2); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("a stranger's version: %v", err)
	}

	// Claims an admin signed it, but the signature is the stranger's.
	claimed := v2
	claimed.Signer = pubOf(n.adminA)
	if _, err := Verify(n.r1, claimed); !errors.Is(err, ErrForged) {
		t.Fatalf("a version claiming an admin signed it: %v", err)
	}

	// A real admin's version with one byte changed after signing.
	good, _ := next(t, n.r1, n.adminA, nil)
	bent := good
	bent.Data = bytes.Replace(bytes.Clone(good.Data), []byte(`"version":2`), []byte(`"version":3`), 1)
	if bytes.Equal(bent.Data, good.Data) {
		t.Fatal("the test did not change the version")
	}
	if _, err := Verify(n.r1, bent); !errors.Is(err, ErrForged) {
		t.Fatalf("a changed version: %v", err)
	}

	// A signature lifted from a record does not stand for a roster.
	sig, _ := sign(n.adminA, domainRecord, "", good.Data)
	lifted := good
	lifted.Sig = sig
	if _, err := Verify(n.r1, lifted); !errors.Is(err, ErrForged) {
		t.Fatalf("a signature from another domain: %v", err)
	}
}

func TestARemovedAdminCannotSign(t *testing.T) {
	n := newNet(t)
	gone := pubOf(n.adminB)
	v2, r2 := next(t, n.r1, n.adminA, func(r *Roster) {
		r.Admins = without(r.Admins, func(a ed25519.PublicKey) bool { return a.Equal(gone) })
	})
	if _, err := Verify(n.r1, v2); err != nil {
		t.Fatal(err)
	}
	// The removed admin puts itself back.
	v3, _ := next(t, r2, n.adminB, func(r *Roster) { r.Admins = append(r.Admins, gone) })
	if _, err := Verify(r2, v3); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("a version signed by a removed admin: %v", err)
	}
}

func TestARosterCannotGoBack(t *testing.T) {
	n := newNet(t)
	v2, r2 := next(t, n.r1, n.adminA, nil)
	if _, err := Verify(r2, n.v1); !errors.Is(err, ErrRosterOld) {
		t.Fatalf("version 1 after version 2: %v", err)
	}
	if _, err := Verify(r2, v2); !errors.Is(err, ErrRosterOld) {
		t.Fatalf("version 2 again: %v", err)
	}
	// A version 1 is never taken over a roster held.
	other := newNet(t)
	if _, err := Verify(r2, other.v1); err == nil {
		t.Fatal("another network's version 1 was taken")
	}

	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutRoster(n.v1); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRoster(v2); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRoster(n.v1); !errors.Is(err, ErrOlder) {
		t.Fatalf("the store took version 1 after 2: %v", err)
	}
	if err := s.PutRoster(v2); err != nil {
		t.Fatalf("the same version again: %v", err)
	}
	held, ok, err := s.Roster()
	if err != nil || !ok || !bytes.Equal(held.Data, v2.Data) {
		t.Fatalf("the store holds %v %v, not version 2", ok, err)
	}
}

func TestARosterThatSkipsOrForksIsRefused(t *testing.T) {
	n := newNet(t)
	_, r2 := next(t, n.r1, n.adminA, nil)
	v3, _ := next(t, r2, n.adminA, nil)
	if _, err := Verify(n.r1, v3); !errors.Is(err, ErrRosterGap) {
		t.Fatalf("version 3 straight after 1: %v", err)
	}

	// Two different version 2s: one on the path, one beside it.
	v2b, r2b := next(t, n.r1, n.adminB, func(r *Roster) { r.Relays = nil })
	v3b, _ := next(t, r2b, n.adminB, nil)
	if _, err := Verify(r2, v3b); !errors.Is(err, ErrRosterFork) {
		t.Fatalf("a version 3 from another version 2: %v", err)
	}

	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	v2, _ := next(t, n.r1, n.adminA, nil)
	if err := s.PutRoster(v2); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRoster(v2b); !errors.Is(err, ErrRosterFork) {
		t.Fatalf("the store took a second version 2: %v", err)
	}
}

func TestARosterForAnotherNetworkOrFormatIsRefused(t *testing.T) {
	n := newNet(t)
	v2, _ := next(t, n.r1, n.adminA, func(r *Roster) { r.Network = NewID() })
	if _, err := Verify(n.r1, v2); !errors.Is(err, ErrOtherNetwork) {
		t.Fatalf("another network: %v", err)
	}

	var raw map[string]any
	good, _ := next(t, n.r1, n.adminA, nil)
	if err := json.Unmarshal(good.Data, &raw); err != nil {
		t.Fatal(err)
	}
	raw["format"] = Format + 1
	data, _ := json.Marshal(raw)
	sig, _ := sign(n.adminA, domainRoster, "", data)
	newer := SignedRoster{Data: data, Signer: pubOf(n.adminA), Sig: sig}
	if _, err := Verify(n.r1, newer); !errors.Is(err, ErrNewerFormat) {
		t.Fatalf("a newer format: %v", err)
	}
}

func TestTheFirstRosterIsTrustedOnlyAsNamed(t *testing.T) {
	n := newNet(t)
	if _, err := Trust(n.v1, n.r1.Hash()); err != nil {
		t.Fatal(err)
	}
	other := newNet(t)
	if _, err := Trust(other.v1, n.r1.Hash()); !errors.Is(err, ErrUntrusted) {
		t.Fatalf("a roster the invite does not name: %v", err)
	}
	// A first version signed by a key it does not list.
	r := Roster{Network: NewID(), Version: 1, Admins: []ed25519.PublicKey{pubOf(n.adminA)}}
	s, _, err := Sign(r, n.adminB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(nil, s); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("a version 1 signed by a key it does not list: %v", err)
	}
}

func TestRecoveryTakesOnlyTheVouchedRoster(t *testing.T) {
	n := newNet(t)
	vouch, err := n.code.Vouch(n.r1)
	if err != nil {
		t.Fatal(err)
	}
	v2, _ := next(t, n.r1, n.adminA, nil)
	r, err := Recover([]SignedRoster{n.v1, v2}, vouch, n.code)
	if err != nil || r.Version != 2 {
		t.Fatalf("recover: %v", err)
	}

	// A relay makes up a roster listing the recovery code's public
	// admin key beside its own, and signs it itself.
	thief := newAdminKey(t)
	fake := Roster{Network: n.r1.Network, Version: 1,
		Admins:  []ed25519.PublicKey{pubOf(thief), pubOf(n.code.AdminKey())},
		Devices: []Device{newMember(t, RoleAdmin).dev}}
	fv1, _, err := Sign(fake, thief)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Recover([]SignedRoster{fv1}, vouch, n.code); !errors.Is(err, ErrUntrusted) {
		t.Fatalf("a made-up roster with the real vouch: %v", err)
	}
	other, _ := NewRecoveryCode()
	if _, err := Recover([]SignedRoster{n.v1}, vouch, other); !errors.Is(err, ErrUntrusted) {
		t.Fatalf("another code: %v", err)
	}
}
