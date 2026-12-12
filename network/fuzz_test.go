package network

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"testing"
)

// FuzzVerify hands Verify signed rosters of any bytes. It must never
// panic, and whatever it takes must keep the rules: one version up,
// following the roster held, signed by one of its admin keys.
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
		}
		if r, err := Verify(nil, s); err == nil {
			if r.Version != 1 || !r.IsAdminKey(s.Signer) {
				t.Fatal("took a first version that breaks the rules")
			}
			for _, a := range r.Admins {
				if len(a) != ed25519.PublicKeySize {
					t.Fatal("took a short admin key")
				}
			}
		}
	})
}
