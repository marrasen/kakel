//go:build !js

package relay

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/marrasen/kakel/network"
)

// A hub that claims itself holds its claim token in memory alone: the
// token lets the first roster in, a wrong one doesn't, nothing is
// written to disk, and a hub started again has forgotten it. Owned, it
// makes no more.
func TestAClaimHeldInMemory(t *testing.T) {
	n := newTestNet(t)
	if err := os.Remove(filepath.Join(n.dir, NetworkClaimFile)); err != nil {
		t.Fatal(err)
	}
	n.restart()
	s, _ := n.running()
	push := func(claim string) error {
		_, err := n.client(n.laptop.key).PushRosters(ctx(t), RosterPush{Rosters: []network.SignedRoster{n.v1}, Claim: claim})
		return err
	}
	if err := push("abcd-efgh"); err == nil {
		t.Fatal("a relay with no claim open took a roster")
	}
	token, err := s.ClaimHere()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(n.dir, NetworkClaimFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the claim held in memory was written: %v", err)
	}
	// Started again, the hub has forgotten it.
	n.restart()
	if err := push(token); err == nil {
		t.Fatal("a hub started again took the claim it held before")
	}
	s, _ = n.running()
	if token, err = s.ClaimHere(); err != nil {
		t.Fatal(err)
	}
	if err := push("abcd-efgh-jkmn-pqrs"); err == nil {
		t.Fatal("a wrong claim token was taken")
	}
	if err := push(token); err != nil {
		t.Fatalf("the claim held in memory: %v", err)
	}
	if !s.Owned() {
		t.Fatal("claimed, the hub belongs to no network")
	}
	if _, err := s.ClaimHere(); err == nil {
		t.Fatal("an owned hub made another claim token")
	}
}
