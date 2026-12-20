package network

import (
	"bytes"
	"testing"
	"time"
)

// Review of #467. Somebody who sees the invite on its way to the new computer
// hands on one of their own: their relay and their roster, the same secret, and
// without the word that its maker knows the four words. The new computer, though it
// knows the words, then shows its fingerprint and says that it knows no words. They
// pass its enrolment on untouched. The computer that made the invite asks about the
// very same fingerprint, and the new computer trusts their roster.
func TestReview467AnInviteWithoutItsWordsIsToldApart(t *testing.T) {
	home := newNet(t)
	inv, err := NewInvite(home.r1, RoleServer, time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// A network of theirs, with the same ID.
	theirs := newNet(t)
	r := *theirs.r1
	r.Network = inv.Network
	sr, evil, err := Sign(r, theirs.adminA)
	if err != nil {
		t.Fatal(err)
	}
	swapped := inv
	swapped.Relays = []Relay{{Address: "elsewhere.example:4433", Pin: bytes.Repeat([]byte{7}, 32)}}
	swapped.RosterHash, swapped.Words = evil.Hash(), false

	got, err := ParseInvite(swapped.String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Trust(sr, got.RosterHash); err != nil {
		t.Fatalf("the new computer doesn't take their roster: %v", err)
	}
	k := newMember(t, got.Role)
	sealed, err := got.Enrol("cabin", k.dev, k.key, nil)
	if err != nil {
		t.Fatal(err)
	}
	shown := wordsOf(t, got, swapped.String(), sealed)
	asked := wordsOf(t, inv, inv.String(), sealed)
	e, err := inv.OpenEnrolment(sealed, time.Now())
	if err != nil {
		t.Fatalf("the computer that made the invite doesn't take it: %v", err)
	}
	if shown == "" && asked == "" && e.Device.Fingerprint() == k.dev.Fingerprint() {
		t.Errorf("two kakels that know the words both show %s, though the invite was swapped for one to another relay and roster", e.Device.Fingerprint())
	}
}
