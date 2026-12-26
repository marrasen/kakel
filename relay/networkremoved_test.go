//go:build !js

package relay

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"slices"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// withoutDesktop pushes, from the laptop, roster version 2 without the
// desktop, and returns it.
func (n *testNet) withoutDesktop() network.SignedRoster {
	n.t.Helper()
	v2, r2 := n.next(n.r1, n.admin, func(r *network.Roster) {
		r.Devices = []network.Device{n.laptop.dev, n.server.dev}
	})
	if _, err := n.client(n.laptop.key).PushRosters(ctx(n.t), RosterPush{Base: 1, Rosters: []network.SignedRoster{v2}}); err != nil {
		n.t.Fatal(err)
	}
	n.r2 = r2
	return v2
}

// A kakel removed while it was off comes back and learns it was removed,
// with the versions that prove it, on one door; every other door stays
// shut to it. A key the relay never knew learns nothing.
func TestARemovedKeyLearnsWhyOnOneDoor(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	v2 := n.withoutDesktop()

	// The network goes on after it: the proof shows none of that.
	v3, _ := n.next(n.r2, n.admin, func(r *network.Roster) { r.Devices = []network.Device{n.laptop.dev} })
	if _, err := n.client(n.laptop.key).PushRosters(ctx(t), RosterPush{Base: 2, Rosters: []network.SignedRoster{v3}}); err != nil {
		t.Fatal(err)
	}

	desk := n.client(n.desktop.key)
	proof, err := desk.Removal(ctx(t))
	if err != nil {
		t.Fatalf("the removed desktop couldn't ask why: %v", err)
	}
	if len(proof) == 0 || !bytes.Equal(proof[len(proof)-1].Data, v2.Data) {
		t.Fatalf("the proof has %d versions and doesn't end with the one without the desktop", len(proof))
	}
	if !slices.ContainsFunc(proof, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, n.v1.Data) }) {
		t.Fatal("the proof doesn't start from the last version that listed the desktop")
	}
	if _, err := desk.Rosters(ctx(t), 0); err == nil {
		t.Error("the removed desktop read the roster")
	}
	if _, err := desk.Records(ctx(t), 0); err == nil {
		t.Error("the removed desktop read the records")
	}
	if _, err := desk.Keys(ctx(t)); err == nil {
		t.Error("the removed desktop read the keys")
	}
	if ctl, err := desk.Control(ctx(t)); err == nil {
		_ = ctl.Close()
		t.Error("the removed desktop reached control")
	}
	if _, err := desk.Join(ctx(t), n.laptop.dev.ID); err == nil {
		t.Error("the removed desktop opened a stream")
	}

	_, stranger, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := n.client(stranger).Removal(ctx(t)); err == nil {
		t.Error("a key the relay never knew was answered")
	}
	if _, err := n.client(n.laptop.key).Removal(ctx(t)); err == nil {
		t.Error("a kakel still in was told it was removed")
	}
}

// An invite an admin opened closes when that admin is taken off the
// roster: its key is let in no more.
func TestARemovedAdminsInvitesClose(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	inv, err := network.NewInvite(n.r1, network.RoleServer, 15*time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	enrolKey := inv.EnrolKey()
	pub := enrolKey.Public().(ed25519.PublicKey)
	if err := n.client(n.desktop.key).OpenInvite(ctx(t), pub, time.Now().Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := n.client(enrolKey).Rosters(ctx(t), 0); err != nil {
		t.Fatalf("the open invite's key: %v", err)
	}
	n.withoutDesktop()
	if _, err := n.client(enrolKey).Rosters(ctx(t), 0); err == nil {
		t.Error("the invite of the removed desktop still lets its key in")
	}
	s, _ := n.running()
	s.mu.Lock()
	left := len(s.invites)
	s.mu.Unlock()
	if left != 0 {
		t.Errorf("the relay keeps %d invites of the removed desktop", left)
	}
}

// A removed kakel that says which version it holds, as one that waits to join
// holds its invite's, is sent the versions from after it however many came
// between, and still none after the one that removed it. Without that it is
// sent a few before the last that listed it, as before.
func TestARemovedKeyIsSentTheProofFromTheVersionItHolds(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	cur, top := n.r1, n.v1
	var pushed []network.SignedRoster
	for range 3 * proofBefore {
		var sr network.SignedRoster
		sr, cur = n.next(cur, n.admin, func(r *network.Roster) { r.PhoneNames = !r.PhoneNames })
		pushed = append(pushed, sr)
	}
	gone, cur := n.next(cur, n.admin, func(r *network.Roster) { r.Devices = []network.Device{n.laptop.dev, n.server.dev} })
	later, _ := n.next(cur, n.admin, func(r *network.Roster) { r.PhoneNames = !r.PhoneNames })
	pushed = append(pushed, gone, later)
	if _, err := n.client(n.laptop.key).PushRosters(ctx(t), RosterPush{Base: 1, Rosters: pushed}); err != nil {
		t.Fatal(err)
	}
	desk := n.client(n.desktop.key)
	proof, err := desk.RemovalAfter(ctx(t), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(proof) != len(pushed)-1 || !bytes.Equal(proof[0].Data, pushed[0].Data) || !bytes.Equal(proof[len(proof)-1].Data, gone.Data) {
		t.Errorf("holding version 1, it is sent %d versions; want the %d from version 2 to the one without it", len(proof), len(pushed)-1)
	}
	if bytes.Equal(proof[0].Data, top.Data) {
		t.Error("it is sent the version it holds")
	}
	proof, err = desk.Removal(ctx(t))
	if err != nil || len(proof) != proofBefore+2 || !bytes.Equal(proof[len(proof)-1].Data, gone.Data) {
		t.Errorf("saying nothing, it is sent %d versions, %v; want %d", len(proof), err, proofBefore+2)
	}
	_, stranger, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := n.client(stranger).RemovalAfter(ctx(t), 1); err == nil {
		t.Error("a key the relay never knew was answered")
	}
	if _, err := n.client(n.laptop.key).RemovalAfter(ctx(t), 1); err == nil {
		t.Error("a kakel still in was told it was removed")
	}
}

// One that only a version the sheet dropped let in, and that says which version
// it holds, is sent the version that let it in too, and those up to the
// sheet's, also once the relay started again: with them it checks that it was
// let in. One that says nothing is sent the sheet's version alone, as before.
func TestADroppedKakelIsSentTheVersionThatLetItIn(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	late := newNetMember(t, network.RoleServer)
	lets, _ := n.next(n.r1, n.admin, func(r *network.Roster) { r.Devices = append(slices.Clone(r.Devices), late.dev) })
	if _, err := n.client(n.laptop.key).PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{lets}}); err != nil {
		t.Fatal(err)
	}
	fresh, err := network.NewRecoveryCode()
	if err != nil {
		t.Fatal(err)
	}
	sheets, _ := n.next(n.r1, n.code.AdminKey(), func(r *network.Roster) { newCode(r, fresh) })
	if _, err := n.client(n.code.AdminKey()).PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{sheets}}); err != nil {
		t.Fatal(err)
	}
	n.restart()
	proof, err := n.client(late.key).RemovalAfter(ctx(t), 1)
	if err != nil || len(proof) != 2 || !bytes.Equal(proof[0].Data, sheets.Data) || !bytes.Equal(proof[1].Data, lets.Data) {
		t.Fatalf("holding version 1, it is told %d versions, %v; want the sheet's and the one that let it in", len(proof), err)
	}
	proof, err = n.client(late.key).Removal(ctx(t))
	if err != nil || len(proof) != 1 || !bytes.Equal(proof[0].Data, sheets.Data) {
		t.Fatalf("saying nothing, it is told %d versions, %v", len(proof), err)
	}
}
