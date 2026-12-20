//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/marrasen/kakel/network"
)

// A hub recovering shows the recovery code's key, takes copies on one door,
// and gives nobody anything, not even one of the network.
func TestAHubRecovers(t *testing.T) {
	n := newRunHub(t)
	var mu sync.Mutex
	var parts []HubCopy
	var from []ed25519.PublicKey
	have := false
	_, at := gathers(t, n, Gathering{Key: n.code.AdminKey(), Copy: func(_ context.Context, key ed25519.PublicKey, p HubCopy) (HubCopyTook, error) {
		mu.Lock()
		defer mu.Unlock()
		if key.Equal(n.server.key.Public()) {
			return HubCopyTook{}, errors.New("that copy isn't this network's")
		}
		parts, from = append(parts, p), append(from, key)
		return HubCopyTook{Have: have}, nil
	}})
	h := shown(t, at, n.door)
	if !n.r1.IsRecoveryKey(h.Key) {
		t.Fatal("recovering, the hub doesn't show the recovery key")
	}
	stranger := newNetMember(t, network.RoleAdmin)
	for who, key := range map[string]ed25519.PrivateKey{"a laptop": n.laptop.key, "a stranger": stranger.key} {
		c := h.Client(key, n.door)
		defer c.Close()
		for what, try := range map[string]func() error{
			"roster":  func() error { _, err := c.Rosters(ctx(t), 0); return err },
			"records": func() error { _, err := c.Records(ctx(t), 0); return err },
			"keys":    func() error { _, err := c.Keys(ctx(t)); return err },
			"swap":    func() error { return c.SwapRosters(ctx(t), []network.SignedRoster{n.v1}) },
			"push": func() error {
				_, err := c.PushRosters(ctx(t), RosterPush{Rosters: []network.SignedRoster{n.v1}})
				return err
			},
			"control": func() error { ctl, err := c.Control(ctx(t)); closeCtl(ctl); return err },
			"move":    func() error { _, err := c.HandedHub(ctx(t)); return err },
		} {
			if try() == nil {
				t.Errorf("recovering, the hub opened its door %s to %s", what, who)
			}
		}
	}

	whole := network.Copy{Rosters: []network.SignedRoster{n.v1}, Vouch: network.RecoveryVouch{Version: 1, Sig: []byte("v")},
		Keys: map[uint64][]byte{1: []byte("k")}}
	for i := range 5 {
		whole.Records = append(whole.Records, network.Sealed{ID: fmt.Sprintf("%032x", i), Box: bytes.Repeat([]byte{byte(i)}, copyPart/2), Sig: []byte{byte(i)}})
	}
	desktop := h.Client(n.desktop.key, n.door)
	defer desktop.Close()
	if err := desktop.HandCopy(ctx(t), whole); err != nil {
		t.Fatal(err)
	}
	var got network.Copy
	for i, p := range parts {
		if !bytes.Equal(p.Sum, whole.Sum()) || p.Last != (i == len(parts)-1) || !from[i].Equal(n.desktop.key.Public()) {
			t.Errorf("part %d of %d: last %v", i, len(parts), p.Last)
		}
		got.Rosters, got.Records = append(got.Rosters, p.Rosters...), append(got.Records, p.Records...)
	}
	if len(parts) != 4 || len(got.Rosters) != 1 || len(got.Records) != 5 {
		t.Fatalf("%d parts, with %d versions and %d records", len(parts), len(got.Rosters), len(got.Records))
	}
	parts, have = nil, true
	if err := desktop.HandCopy(ctx(t), whole); err != nil || len(parts) != 1 {
		t.Errorf("what the hub had already came again, in %d parts: %v", len(parts), err)
	}
	server := h.Client(n.server.key, n.door)
	defer server.Close()
	var ref *NetRefusedError
	if err := server.HandCopy(ctx(t), whole); !errors.As(err, &ref) {
		t.Errorf("one refused: %v", err)
	}
	if err := desktop.SayReplaced(ctx(t)); err != nil || !parts[len(parts)-1].Replaced {
		t.Errorf("a replaced sheet isn't told: %v", err)
	}
}
