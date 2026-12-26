package network

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"
)

func TestARosterChainVerifies(t *testing.T) {
	n := newNet(t)
	r1 := n.r1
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
	if err := s.StartRoster(n.v1, n.r1); err != nil {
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
	r, held, err := s.Roster()
	if err != nil || r == nil || !bytes.Equal(held.Data, v2.Data) || r.Version != 2 {
		t.Fatalf("the store holds %v %v, not version 2", r, err)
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
	if err := s.StartRoster(n.v1, n.r1); err != nil {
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

func TestARosterForAnotherNetworkIsRefused(t *testing.T) {
	n := newNet(t)
	v2, _ := next(t, n.r1, n.adminA, func(r *Roster) { r.Network = NewID() })
	if _, err := Verify(n.r1, v2); !errors.Is(err, ErrOtherNetwork) {
		t.Fatalf("another network: %v", err)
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
	// A first version that signs itself proves nothing: Verify needs a
	// roster held, and so does Advance.
	if _, err := Verify(nil, n.v1); !errors.Is(err, ErrUntrusted) {
		t.Fatalf("a self-signed version 1 with nothing held: %v", err)
	}
	if _, err := Advance(nil, []SignedRoster{n.v1}); !errors.Is(err, ErrUntrusted) {
		t.Fatalf("Advance from nothing: %v", err)
	}
	// Nor does an unsigned roster stand in for one held.
	if _, err := Verify(&Roster{Network: n.r1.Network}, n.v1); !errors.Is(err, ErrUntrusted) {
		t.Fatalf("a roster that was never verified: %v", err)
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
		Admins:      []ed25519.PublicKey{pubOf(thief)},
		RecoveryKey: pubOf(n.code.AdminKey()), RecoveryBoxKey: n.r1.RecoveryBoxKey,
		Epoch: 1, KeyCheck: n.key.Check(),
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

func TestTheStoreChecksEveryRosterItIsGiven(t *testing.T) {
	n := newNet(t)
	dir := t.TempDir()
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	// The first roster comes in only as one already trusted.
	if err := s.PutRoster(n.v1); !errors.Is(err, ErrNoRoster) {
		t.Fatalf("a first roster through PutRoster: %v", err)
	}
	other := newNet(t)
	if err := s.StartRoster(other.v1, n.r1); !errors.Is(err, ErrUntrusted) {
		t.Fatalf("a first roster that is not the trusted one: %v", err)
	}
	if err := s.StartRoster(n.v1, n.r1); err != nil {
		t.Fatal(err)
	}
	// Every version after is verified, and none is skipped.
	stranger := newAdminKey(t)
	forged, _ := next(t, n.r1, stranger, nil)
	if err := s.PutRoster(forged); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("a version no admin signed: %v", err)
	}
	v2, r2 := next(t, n.r1, n.adminA, nil)
	v3, r3 := next(t, r2, n.adminA, nil)
	if err := s.PutRoster(v3); !errors.Is(err, ErrRosterGap) {
		t.Fatalf("version 3 straight after 1: %v", err)
	}
	for _, v := range []SignedRoster{v2, v3} {
		if err := s.PutRoster(v); err != nil {
			t.Fatal(err)
		}
	}
	// After a restart the chain is checked again: a version 4 put on
	// disk by something else is caught, not handed out.
	bad, _ := next(t, r3, stranger, nil)
	if err := s.write(dirRoster, rosterName(4), bad); err != nil {
		t.Fatal(err)
	}
	if s, err = OpenStore(dir); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Roster(); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("a forged version on disk: %v", err)
	}
}

func TestUnknownRosterFieldsAreCarried(t *testing.T) {
	n := newNet(t)
	// What a newer kakel signs: a higher format, and fields this kakel
	// does not know on the roster, a device and a relay.
	data := strings.Replace(string(unchangedNext(t, n.r1, n.adminA).Data), `"format":1`, `"format":3,"quorum":2`, 1)
	data = strings.Replace(data, `"role":"admin"`, `"role":"admin","colour":"teal"`, 1)
	data = strings.Replace(data, `"address":"home.example:7443"`, `"address":"home.example:7443","region":"eu"`, 1)
	sig, _ := sign(n.adminA, domainRoster, "", []byte(data))
	v2 := SignedRoster{Data: []byte(data), Signer: pubOf(n.adminA), Sig: sig}
	r2, err := Verify(n.r1, v2)
	if err != nil {
		t.Fatalf("a newer kakel's roster: %v", err)
	}
	// This kakel adds a device, and signs the newer fields on.
	v3, _ := next(t, r2, n.adminB, func(r *Roster) { r.Devices = append(r.Devices, newMember(t, RoleServer).dev) })
	for _, want := range []string{`"format":3`, `"quorum":2`, `"colour":"teal"`, `"region":"eu"`} {
		if !strings.Contains(string(v3.Data), want) {
			t.Errorf("version 3 lost %s:\n%s", want, v3.Data)
		}
	}
	if _, err := Verify(r2, v3); err != nil {
		t.Fatal(err)
	}
}

// unchangedNext signs the version after r, unchanged, with key.
func unchangedNext(t testing.TB, r *Roster, key ed25519.PrivateKey) SignedRoster {
	t.Helper()
	s, _ := next(t, r, key, nil)
	return s
}

func TestADevicesIDIsItsKeys(t *testing.T) {
	n := newNet(t)
	// A new device under an ID that is not its key's: a removed
	// device's, or one chosen at random.
	d := newMember(t, RoleServer).dev
	for name, id := range map[string]string{"another's": n.desktop.dev.ID, "random": NewID()} {
		e := d
		e.ID = id
		r := n.r1.Next()
		r.Devices = append(without(r.Devices, func(x Device) bool { return x.ID == n.desktop.dev.ID }), e)
		if _, _, err := Sign(r, n.adminA); !errors.Is(err, ErrMalformed) {
			t.Errorf("a device under a %s ID: %v", name, err)
		}
	}
	// A device that changes its key under its ID.
	r := n.r1.Next()
	r.Devices[2].DeviceKey = d.DeviceKey
	if _, _, err := Sign(r, n.adminA); !errors.Is(err, ErrMalformed) {
		t.Errorf("a new key under the server's ID: %v", err)
	}
}

func TestADevicesRoleDoesNotChange(t *testing.T) {
	n := newNet(t)
	for name, i := range map[string]int{"server made admin": 2, "admin made server": 1} {
		v2, _ := next(t, n.r1, n.adminA, func(r *Roster) {
			if r.Devices[i].Role == RoleAdmin {
				r.Devices[i].Role = RoleServer
			} else {
				r.Devices[i].Role = RoleAdmin
			}
		})
		if _, err := Verify(n.r1, v2); !errors.Is(err, ErrRoleChanged) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A demotion is a removal and a new device.
	server := newMember(t, RoleServer)
	v2, _ := next(t, n.r1, n.adminA, func(r *Roster) {
		r.Devices = append(without(r.Devices, func(d Device) bool { return d.ID == n.desktop.dev.ID }), server.dev)
	})
	if _, err := Verify(n.r1, v2); err != nil {
		t.Fatalf("a removal and a new server: %v", err)
	}
}
