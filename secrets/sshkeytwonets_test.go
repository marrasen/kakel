package secrets

import (
	"crypto/ed25519"
	"crypto/rand"
	"slices"
	"testing"
	"time"
)

// Two copies of one SSH key with one passphrase, each synced in two networks
// (#575, point 3). Where the records of the two networks are in the same order,
// the copy of the higher records goes into the other, and its marks in both
// networks say into which record. Where they are in other orders, no join names
// a record lower in both: both copies stay, and nothing is lost.
func TestACopySyncedInTwoNetworksIsJoinedOnlyWhereBothAgree(t *testing.T) {
	for _, tc := range []struct {
		name   string
		recs   [2][2]string // by network, the records of the first copy and the second
		joined bool
	}{
		{"the same order", [2][2]string{{"a1", "a2"}, {"b1", "b2"}}, true},
		{"other orders", [2][2]string{{"a1", "a2"}, {"b2", "b1"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, _, _ := aVault(t)
			_, priv, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			arrived(t, v, "id_work", lockedFile(t, priv, "s3cret"), "s3cret", time.Now().Add(-time.Hour))
			arrived(t, v, "id_work (desk)", lockedFile(t, priv, "s3cret"), "s3cret", time.Now())
			v.mu.Lock()
			first, second := v.items[len(v.items)-2].ID, v.items[len(v.items)-1].ID
			for n, net := range []string{"home", "work"} {
				v.synced = append(v.synced, SyncState{Network: net, Device: "dev", Marks: []SyncMark{
					{Item: first, Record: tc.recs[n][0], Version: "v1"},
					{Item: second, Record: tc.recs[n][1], Version: "v2"},
				}})
			}
			if err := v.save(); err != nil {
				t.Fatal(err)
			}
			v.mu.Unlock()
			n, err := v.JoinSameKeys()
			if err != nil {
				t.Fatal(err)
			}
			keys, err := v.SSHKeys()
			if err != nil {
				t.Fatal(err)
			}
			if !tc.joined {
				if n != 0 || len(keys) != 2 {
					t.Fatalf("joined %d, and %d copies are left", n, len(keys))
				}
				view, err := v.SyncedView("work", "dev")
				if err != nil {
					t.Fatal(err)
				}
				if slices.ContainsFunc(view.State.Marks, func(mk SyncMark) bool { return mk.Gone() }) {
					t.Errorf("a mark says the copy went: %+v", view.State.Marks)
				}
				return
			}
			if n != 1 || len(keys) != 1 || keys[0].ID != first {
				t.Fatalf("joined %d, and left %+v", n, keys)
			}
			if got := v.JoinedInto(second); got != first {
				t.Errorf("the second went into %q", got)
			}
			for i, net := range []string{"home", "work"} {
				view, err := v.SyncedView(net, "dev")
				if err != nil {
					t.Fatal(err)
				}
				at := slices.IndexFunc(view.State.Marks, func(mk SyncMark) bool { return mk.Item == second })
				if at < 0 || !view.State.Marks[at].Joined || view.State.Marks[at].Into != tc.recs[i][0] {
					t.Errorf("in %s the mark of the copy that went is %+v", net, view.State.Marks)
				}
			}
		})
	}
}
