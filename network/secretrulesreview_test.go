package network

import (
	"encoding/json/jsontext"
	"slices"
	"strings"
	"testing"
)

// Row 18: the same three copies, with another one held, settle to the same
// records: two kakels that settle one conflict make one set of records.
func TestThreeApartSettleTheSameWithAnyHeld(t *testing.T) {
	o := first()
	a := edit(o, laptopID, "laptop", 2000, "a")
	b := edit(o, desktopID, "desktop", 3000, "b")
	c := edit(o, laptopID, "third", 4000, "c")
	e1, s1 := SettleSecret(recordID, &a, []SecretVersion{b, c})
	e2, s2 := SettleSecret(recordID, &c, []SecretVersion{a, b})
	t.Logf("held a: %s %v; held c: %s %v", e1.V, s1, e2.V, s2)
	ids := map[string]bool{}
	for _, s := range append(s1, s2...) {
		ids[s.ID] = true
	}
	if e1.V != e2.V || len(ids) != len(s1) {
		t.Errorf("one conflict, settled with another held, makes %d records for %d items kept", len(ids), len(s1))
	}
}

// Fields a kakel doesn't know: a newer kakel's field on the version, as the
// history of #517, is kept from both sides when two with the same item are
// joined.
func TestUnknownVersionFieldsOfBothAreKept(t *testing.T) {
	o := first()
	a := edit(o, laptopID, "laptop", 2000, "same")
	b := edit(o, desktopID, "desktop", 3000, "same")
	a.Unknown = jsontext.Value(`{"history":["from-a"]}`)
	b.Unknown = jsontext.Value(`{"history":["from-b"]}`)
	end, _ := SettleSecret(recordID, &a, []SecretVersion{b})
	if !strings.Contains(string(end.Unknown), "from-a") || !strings.Contains(string(end.Unknown), "from-b") {
		t.Errorf("joined, the history is %s", end.Unknown)
	}
}

// Every choice of the copy held, and every order the others come in, settles to
// the same version and the same items of their own.
func TestEveryHeldAndOrderSettleTheSame(t *testing.T) {
	o := first()
	a := edit(o, laptopID, "laptop", 2000, "a")
	b := edit(o, desktopID, "desktop", 3000, "b")
	c := edit(o, strings.Repeat("d", 32), "third", 4000, "c")
	d := removed(o, desktopID, 2500)
	e := edit(a, desktopID, "desktop", 3500, "e on a")
	all := []SecretVersion{o, a, b, c, d, e}
	var want *SecretVersion
	var wantSplits []SplitSecret
	for _, order := range orders(len(all)) {
		vs := make([]SecretVersion, len(all))
		for i, at := range order {
			vs[i] = all[at]
		}
		for h := -1; h < len(vs); h++ {
			var held *SecretVersion
			came := slices.Clone(vs)
			if h >= 0 {
				held = &vs[h]
				came = slices.Delete(came, h, h+1)
			}
			end, splits := SettleSecret(recordID, held, came)
			if want == nil {
				want, wantSplits = end, splits
				continue
			}
			if !SameSecretVersion(*end, *want) || len(splits) != len(wantSplits) {
				t.Fatalf("held %d of order %v settles to %s, not %s", h, order, end.V, want.V)
			}
			for i := range splits {
				if splits[i].ID != wantSplits[i].ID || !SameSecretVersion(splits[i].Version, wantSplits[i].Version) {
					t.Fatalf("held %d of order %v keeps other items", h, order)
				}
			}
		}
	}
}

// orders are the orders of n things.
func orders(n int) [][]int {
	if n == 0 {
		return [][]int{nil}
	}
	var out [][]int
	for _, rest := range orders(n - 1) {
		for at := 0; at <= len(rest); at++ {
			o := slices.Concat(rest[:at], []int{n - 1}, rest[at:])
			out = append(out, o)
		}
	}
	return out
}

// Three kakels that each settle the same versions one at a time, in another
// order, and then give each other what they hold until nothing changes, hold the
// same, and keep each value once.
func TestSettledOneAtATimeTheyMeet(t *testing.T) {
	o := first()
	vs := []SecretVersion{
		edit(o, laptopID, "laptop", 2000, "a"),
		edit(o, desktopID, "desktop", 3000, "b"),
		edit(o, strings.Repeat("d", 32), "third", 4000, "c"),
		removed(o, desktopID, 2500),
	}
	for _, order := range orders(len(vs)) {
		kakels := make([]map[string]SecretVersion, 3)
		for k := range kakels {
			kakels[k] = map[string]SecretVersion{recordID: o}
			for i := range vs {
				// Each kakel takes them in its own turn of the order.
				v := vs[order[(i+k)%len(order)]]
				take(kakels[k], recordID, v)
			}
		}
		for range 10 {
			moved := false
			for _, from := range kakels {
				for _, to := range kakels {
					for id, v := range from {
						if was, ok := to[id]; ok && SameSecretVersion(was, v) {
							continue
						}
						take(to, id, v)
						moved = true
					}
				}
			}
			if !moved {
				break
			}
		}
		for k := range kakels[1:] {
			if len(kakels[k+1]) != len(kakels[0]) {
				t.Fatalf("order %v: kakel %d holds %d records, the first %d", order, k+1, len(kakels[k+1]), len(kakels[0]))
			}
			for id, v := range kakels[0] {
				if w, ok := kakels[k+1][id]; !ok || !SameSecretVersion(v, w) {
					t.Fatalf("order %v: kakel %d holds another %s", order, k+1, id)
				}
			}
		}
		seen := map[string]int{}
		for _, v := range kakels[0] {
			if v.Item != nil && !v.Gone {
				seen[v.Item.Value]++
			}
		}
		for _, want := range []string{"a", "b", "c"} {
			if seen[want] != 1 {
				t.Errorf("order %v: %s is kept %d times", order, want, seen[want])
			}
		}
	}
}

// take settles v into the record id of recs, and each item of its own made into
// its record.
func take(recs map[string]SecretVersion, id string, v SecretVersion) {
	var held *SecretVersion
	if h, ok := recs[id]; ok {
		held = &h
	}
	end, splits := SettleSecret(id, held, []SecretVersion{v})
	recs[id] = *end
	for _, s := range splits {
		take(recs, s.ID, s.Version)
	}
}
