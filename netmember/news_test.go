package netmember

import (
	"bytes"
	"crypto/ed25519"
	"testing"

	"github.com/marrasen/kakel/network"
)

// A kakel that held a version which lost hears of two at once: another one
// replaced its keys, and then signed a change with the new ones. The change
// is said to be that kakel's, not an unknown key's.
func TestNewsNamesWhoSignedWithNewKeys(t *testing.T) {
	h := newHubHome(t)
	start := roster(t, h.laptop)
	_, lost := mustSign(t, start, h.admin, flip)
	k, err := NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	fresh := k.Line(network.RoleAdmin)
	fresh.Admin = pub
	old := h.desktop.Info.Device
	goOn(t, h.laptop, func(cur *network.Roster) network.SignedRoster {
		sr, _ := mustSign(t, cur, h.admin2, func(r *network.Roster) {
			for i, d := range r.Devices {
				if d.ID == old {
					r.Devices[i] = fresh
				}
			}
			for i, a := range r.Admins {
				if bytes.Equal(a, h.admin2.Public().(ed25519.PublicKey)) {
					r.Admins[i] = pub
				}
			}
		})
		return sr
	}, 1)
	goOn(t, h.laptop, func(cur *network.Roster) network.SignedRoster {
		sr, _ := mustSign(t, cur, key, func(r *network.Roster) { r.Phones = append(r.Phones, somePhone(9)) })
		return sr
	}, 1)
	out := h.laptop.News(lost, nil)
	if len(out) == 0 {
		t.Fatal("no news")
	}
	for _, n := range out {
		if n.By != fresh.ID {
			t.Errorf("%v is by %q, and it was %q", n.Kind, n.By, fresh.ID)
		}
	}
}

// mustSign is the version after cur that edit makes, signed with key.
func mustSign(t *testing.T, cur *network.Roster, key ed25519.PrivateKey, edit func(*network.Roster)) (network.SignedRoster, *network.Roster) {
	t.Helper()
	n := cur.Next()
	edit(&n)
	sr, r, err := network.Sign(n, key)
	if err != nil {
		t.Fatal(err)
	}
	return sr, r
}
