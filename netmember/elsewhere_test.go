package netmember

import (
	"bytes"
	"crypto/ed25519"
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// What the recovery sheet signed is beside the versions a computer holds, at
// the same number or a lower one, as an older kakel signs it. The hub has
// nothing after those to give then. The computer's next sync, which only asks
// for what is new, finds it all the same.
func TestASyncForWhatIsNewFindsAnotherHistory(t *testing.T) {
	for _, many := range []int{1, 3} {
		h := newHubHome(t)
		own := h.old.joinOwn(t, t.TempDir())
		h.syncAll()
		syncOK(t, own)
		rl := roster(t, own).Relays[0]
		c := own.ClientOf(own.Current(rl))
		defer c.Close()
		_, _, err := own.Sync(ctxOf(t), c, 0)
		if err != nil {
			t.Fatal(err)
		}
		parent := roster(t, h.desktop)
		thief := h.desktop.ClientOf(h.desktop.Current(rl))
		defer thief.Close()
		for at := parent; many > 0; many-- {
			sr := signedBy(t, at, h.admin2, func(r *network.Roster) { r.PhoneNames = !r.PhoneNames })
			if _, err := thief.PushRosters(ctxOf(t), relay.RosterPush{Base: at.Version, Rosters: []network.SignedRoster{sr}}); err != nil {
				t.Fatal(err)
			}
			if at, err = network.Verify(at, sr); err != nil {
				t.Fatal(err)
			}
		}
		next, _, err := own.Sync(ctxOf(t), c, 0)
		if err != nil || next == 0 {
			t.Fatal(next, err)
		}
		was := roster(t, own)
		fresh, err := network.NewRecoveryCode()
		if err != nil {
			t.Fatal(err)
		}
		sr := signedBy(t, parent, h.code.AdminKey(), func(r *network.Roster) {
			r.RecoveryKey, r.RecoveryBoxKey = fresh.AdminKey().Public().(ed25519.PublicKey), fresh.BoxKey().PublicKey().Bytes()
		})
		after, err := network.Verify(parent, sr)
		if err != nil {
			t.Fatal(err)
		}
		code := h.laptop.clientAs(h.laptop.Current(rl), h.code.AdminKey())
		defer code.Close()
		if _, err := code.PushRosters(ctxOf(t), relay.RosterPush{Base: parent.Version, Rosters: []network.SignedRoster{sr}}); err != nil {
			t.Fatal(err)
		}
		if _, rep, err := own.Sync(ctxOf(t), c, next); err != nil || !bytes.Equal(roster(t, own).Hash(), after.Hash()) {
			t.Errorf("the hub went from version %d to another %d, and the sync leaves it with %d: %+v, %v", was.Version, after.Version, roster(t, own).Version, rep, err)
		}
	}
}
