package network

import (
	"testing"
)

// The most earlier keys and the most computers let in still fit in a version
// that an admin key signs.
func TestReview472TheLargestStillFits(t *testing.T) {
	n := newVaulted(t)
	key := n.on(t)
	var before SecretsRing
	for i := range 5000 {
		k, err := newSecretsKey()
		if err != nil {
			t.Fatal(err)
		}
		before = append(before, NumberedKey{uint64(i + 1), k})
	}
	_ = key
	var sr SignedRoster
	for _, readers := range []int{2, mostReaders} {
		sr, _ = next(t, n.r, n.adminA, func(r *Roster) {
			lines := r.SecretsReaders()
			for len(lines) < readers {
				m, admin := newMember(t, RoleAdmin), newAdminKey(t)
				v, err := NewVaultKey()
				if err != nil {
					t.Fatal(err)
				}
				m.dev.Admin = pubOf(admin)
				r.Devices, r.Admins = append(r.Devices, m.dev), append(r.Admins, pubOf(admin))
				lines = append(lines, n.line(t, m, v))
			}
			if _, err := NewSecrets(r, lines, before, 0); err != nil {
				t.Fatal(err)
			}
		})
		t.Logf("%d let in and %d earlier keys of 5000: %d of %d bytes", readers, mostPastKeys, len(sr.Data), MostRoster)
		if len(sr.Data) > MostRoster {
			t.Errorf("a version with %d let in is too large: %d bytes", readers, len(sr.Data))
		}
	}
}
