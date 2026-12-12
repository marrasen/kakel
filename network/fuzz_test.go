package network

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// FuzzVerify hands Verify signed rosters of any bytes. It must never
// panic, and whatever it takes must keep the rules: one version up,
// following the roster held, signed by one of its admin keys, with the
// same recovery keys unless the recovery key signed it.
func FuzzVerify(f *testing.F) {
	n := newNet(f)
	v2, _ := next(f, n.r1, n.adminA, nil)
	f.Add(v2.Data, false)
	f.Add(n.v1.Data, false)
	f.Add([]byte(`{"format":1}`), false)
	f.Add([]byte(`{"format":1,"version":2,"admins":[null],"devices":[{}]}`), true)
	enc, _ := json.Marshal(v2)
	f.Add(enc, true)

	f.Fuzz(func(t *testing.T, data []byte, whole bool) {
		var s SignedRoster
		if whole {
			// The bytes are a whole signed roster as it travels.
			if json.Unmarshal(data, &s) != nil {
				return
			}
		} else {
			// The bytes are the roster, signed by a real admin, so
			// the fuzzer reaches the parser and the rules.
			sig, err := sign(n.adminA, domainRoster, "", data)
			if err != nil {
				t.Fatal(err)
			}
			s = SignedRoster{Data: data, Signer: pubOf(n.adminA), Sig: sig}
		}
		r, err := Verify(n.r1, s)
		if err == nil {
			if r.Version != 2 || !bytes.Equal(r.Prev, n.r1.Hash()) || r.Network != n.r1.Network {
				t.Fatalf("took version %d, prev %x", r.Version, r.Prev)
			}
			if !n.r1.IsAdminKey(s.Signer) {
				t.Fatal("took a version not signed by an admin")
			}
			if len(r.Admins) == 0 {
				t.Fatal("took a version with no admin key")
			}
			if !bytes.Equal(r.RecoveryKey, n.r1.RecoveryKey) || !bytes.Equal(r.RecoveryBoxKey, n.r1.RecoveryBoxKey) {
				t.Fatal("an admin key changed the recovery keys")
			}
			if r.Epoch < n.r1.Epoch || r.Epoch == n.r1.Epoch && !bytes.Equal(r.KeyCheck, n.r1.KeyCheck) {
				t.Fatal("took a data key change without a new epoch")
			}
		}
		if _, err := Verify(nil, s); err == nil {
			t.Fatal("took a version with no roster held")
		}
	})
}

// FuzzOpenRecord hands OpenRecord sealed records of any bytes. It must
// never panic, and whatever it takes must be a record its writer may
// write, at the place its envelope names.
func FuzzOpenRecord(f *testing.F) {
	n := newNet(f)
	keys := Keyring{1: n.key}
	good := write(f, n, n.laptop, machine(NewID(), 2, `{"name":"nas"}`), 1, n.key)
	sr, _, _ := Unseal(n.r1.Network, good, keys)
	f.Add(sr.Data, false)
	f.Add([]byte(`{"id":"`+NewOwnID(n.server.dev.ID)+`","kind":"port","revision":1,"writer":"`+
		n.server.dev.ID+`","owner":"`+n.server.dev.ID+`","time":1}`), false)
	enc, _ := json.Marshal(good)
	f.Add(enc, true)

	f.Fuzz(func(t *testing.T, data []byte, whole bool) {
		var s Sealed
		if whole {
			// The bytes are a sealed record as the relay stores it.
			if json.Unmarshal(data, &s) != nil {
				return
			}
		} else {
			// The bytes are the record, signed by the laptop and sealed
			// with the real key, so the fuzzer reaches the rules.
			sig, err := sign(n.laptop.key, domainRecord, n.r1.Network, data)
			if err != nil {
				t.Fatal(err)
			}
			rec, err := decodeRecord(data)
			if err != nil {
				return
			}
			plain, _ := json.Marshal(SignedRecord{Data: data, Sig: sig})
			s = Sealed{ID: rec.ID, Kind: rec.Kind, Revision: rec.Revision, Epoch: 1}
			s.Nonce, s.Box, _ = sealboxSeal(n.key[:], plain, sealExtra(n.r1.Network, s))
			signOutside(n, &s, n.laptop)
		}
		rec, err := OpenRecord(n.r1, keys, nil, s)
		if err != nil {
			return
		}
		if rec.ID != s.ID || rec.Kind != s.Kind || rec.Revision != s.Revision {
			t.Fatalf("took a record moved from %s to %s", rec.ID, s.ID)
		}
		if rec.Revision == 0 || rec.Revision > MaxRevision {
			t.Fatalf("took revision %d", rec.Revision)
		}
		if err := Allowed(n.r1, nil, rec); err != nil {
			t.Fatalf("took a record its writer may not write: %v", err)
		}
		if rec.Owner != "" && !strings.HasPrefix(rec.ID, IDPrefix(rec.Owner)) {
			t.Fatal("took an owned record under another's ID")
		}
	})
}

// FuzzOpenHead hands OpenHead heads of any bytes, signed by the laptop.
// It must never panic, and a head it takes is the laptop's, within the
// caps.
func FuzzOpenHead(f *testing.F) {
	n := newNet(f)
	sh, _ := SignHead(n.r1.Network, Head{Writer: n.laptop.dev.ID, Seq: 3,
		Revisions: map[string]uint64{NewID(): 2}}, n.laptop.key)
	f.Add(sh.Data)
	f.Add([]byte(`{"writer":"` + n.laptop.dev.ID + `","seq":1,"revisions":{"x":1}}`))

	f.Fuzz(func(t *testing.T, data []byte) {
		sig, err := sign(n.laptop.key, domainHead, n.r1.Network, data)
		if err != nil {
			t.Fatal(err)
		}
		h, err := OpenHead(n.r1, SignedHead{Data: data, Sig: sig})
		if err != nil {
			return
		}
		if h.Writer != n.laptop.dev.ID || h.Seq == 0 || h.Seq > MaxRevision {
			t.Fatalf("took a head by %s at %d", h.Writer, h.Seq)
		}
		for id, rev := range h.Revisions {
			if !ValidID(id) || rev > MaxRevision {
				t.Fatalf("took %s at %d", id, rev)
			}
		}
	})
}

// FuzzOpenEnrolment hands OpenEnrolment enrolments of any bytes. It
// must never panic, and one it takes has the invite's role and a
// device a roster would take.
func FuzzOpenEnrolment(f *testing.F) {
	n := newNet(f)
	now := time.Unix(1_800_000_000, 0)
	inv, _ := NewInvite(n.r1, RoleServer, time.Hour, now)
	joiner := newMember(f, RoleAdmin)
	good, _ := inv.Enrol("nas", joiner.dev, joiner.key, nil)
	f.Add(good, false)
	f.Add([]byte(`{"data":"e30=","sig":""}`), true)

	f.Fuzz(func(t *testing.T, data []byte, sealIt bool) {
		sealed := data
		if sealIt {
			// The bytes are what is sealed, so the fuzzer reaches the
			// parser behind the seal.
			nonce, box, err := sealboxSeal(inv.derive("kakel network enrolment box v1"), data, inv.enrolExtra())
			if err != nil {
				t.Fatal(err)
			}
			sealed = append(nonce, box...)
		}
		e, err := inv.OpenEnrolment(sealed, now)
		if err != nil {
			return
		}
		if e.Device.Role != RoleServer || e.Device.check() != nil || e.Network != inv.Network {
			t.Fatalf("took %+v", e)
		}
	})
}

// FuzzParseInvite hands ParseInvite text of any kind. It must never
// panic, and an invite it takes is whole.
func FuzzParseInvite(f *testing.F) {
	n := newNet(f)
	inv, _ := NewInvite(n.r1, RoleAdmin, time.Hour, time.Unix(1_800_000_000, 0))
	f.Add(inv.String())
	f.Add("kakelnet1.e30")
	f.Add("kakelnet2.abc")

	f.Fuzz(func(t *testing.T, s string) {
		i, err := ParseInvite(s)
		if err != nil {
			return
		}
		if !ValidID(i.Network) || len(i.Secret) != 32 || len(i.RosterHash) != 32 || !joinRole(i.Role) {
			t.Fatalf("took %+v", i)
		}
		back, err := ParseInvite(i.String())
		if err != nil || back.ID() != i.ID() {
			t.Fatalf("a taken invite does not read back: %v", err)
		}
	})
}
