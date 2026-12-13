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
