//go:build !js

package relay

import (
	"bytes"
	"crypto/ed25519"
	"fmt"
	"testing"

	"github.com/marrasen/kakel/network"
)

// A relay takes no version of an admin key that is far larger than a network
// needs. Filled up with many, it still takes one that the recovery code
// signed, and then has room again.
func TestAFullRelayTakesWhatTheRecoveryCodeSigned(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	c := n.client(n.laptop.key)
	junk := func(size int) func(*network.Roster) {
		return func(r *network.Roster) { r.Unknown = []byte(fmt.Sprintf(`{"zz":%q}`, bytes.Repeat([]byte("x"), size))) }
	}
	cur := n.r1
	push := func(key ed25519.PrivateKey, edit func(*network.Roster)) error {
		sr, r := n.next(cur, key, edit)
		_, err := c.PushRosters(longCtx(t), RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{sr}})
		if err == nil {
			cur = r
		}
		return err
	}
	if err := push(n.admin, junk(network.MostRoster)); err == nil {
		t.Error("it took a version as large as that")
	}
	// The first is vouched for, so none may go to make room.
	vouch, err := n.code.Vouch(n.r1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.PushRosters(longCtx(t), RosterPush{Base: 1, Vouch: &network.RecoveryVouch{Version: 1, Sig: vouch}}); err != nil {
		t.Fatal(err)
	}
	// Several in each push, until no more than a small one fits.
	for size, many := network.MostRoster-8<<10, 8; size > 64; {
		at, p := cur, RosterPush{Base: cur.Version}
		for range many {
			sr, r := n.next(at, n.admin, junk(size))
			p.Rosters, at = append(p.Rosters, sr), r
		}
		_, err := c.PushRosters(longCtx(t), p)
		switch {
		case err == nil:
			cur = at
		case many > 1:
			many = 1
		default:
			size /= 4
		}
	}
	if err := push(n.admin, nil); err == nil {
		t.Fatal("the relay isn't full")
	}
	code2, err := network.NewRecoveryCode()
	if err != nil {
		t.Fatal(err)
	}
	sr, r := n.next(cur, n.code.AdminKey(), func(r *network.Roster) {
		r.Unknown = nil
		r.RecoveryKey = code2.AdminKey().Public().(ed25519.PublicKey)
		r.RecoveryBoxKey = code2.BoxKey().PublicKey().Bytes()
	})
	fresh, err := code2.Vouch(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.PushRosters(longCtx(t), RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{sr},
		Vouch: &network.RecoveryVouch{Version: r.Version, Sig: fresh}}); err != nil {
		t.Fatalf("the code's version is refused: %v", err)
	}
	cur = r
	if err := push(n.admin, nil); err != nil {
		t.Errorf("after it, the relay takes nothing: %v", err)
	}
}

// A version of the recovery code may have another data key with the number
// that one of the side it undoes had. What was sealed with the other goes
// then: no key opens it, and one sealed anew couldn't take its place.
func TestRecordsOfALostKeyWithTheSameNumberGo(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	c := n.client(n.laptop.key)
	var key network.DataKey
	rekey := func(r *network.Roster) {
		var err error
		if key, err = network.NewEpoch(r); err != nil {
			t.Fatal(err)
		}
	}
	id := network.NewID()
	push := func(ro *network.Roster) error {
		sr, err := network.SignRecord(ro.Network, network.Record{ID: id, Kind: network.KindMachine, Revision: 1, Time: 1, Writer: n.laptop.dev.ID}, n.laptop.key)
		if err != nil {
			t.Fatal(err)
		}
		s, err := network.Seal(ro, sr, key, n.laptop.dev.ID, n.laptop.key)
		if err != nil {
			t.Fatal(err)
		}
		return c.PushRecords(ctx(t), RecordPush{Records: []PushedRecord{{Sealed: s}}})
	}
	for _, signer := range []ed25519.PrivateKey{n.admin, n.code.AdminKey()} {
		sr, r := n.next(n.r1, signer, rekey)
		if _, err := c.PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{sr}}); err != nil {
			t.Fatal(err)
		}
		if r.Epoch != 2 {
			t.Fatalf("epoch %d", r.Epoch)
		}
		if err := push(r); err != nil {
			t.Errorf("a first record sealed with the key of version %d by the code %t: %v", r.Version, signer.Equal(n.code.AdminKey()), err)
		}
	}
}
