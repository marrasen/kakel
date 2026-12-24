package network

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

func changeOf(id string, removed []string, items ...string) SecretChange {
	l := &ChangeList{ID: id, Items: items}
	for i, d := range removed {
		l.Removed = append(l.Removed, ChangeRemoved{Device: d, Name: "robin-" + d[:4], At: int64(i + 1)})
	}
	return SecretChange{List: l}
}

func ids(n int) []string {
	var out []string
	for i := range n {
		out = append(out, fmt.Sprintf("%032x", i+1))
	}
	return out
}

// Two computers tick at once, each its own item: both ticks stand on both,
// whichever copy comes first.
func TestTicksMadeApartBothStand(t *testing.T) {
	it := ids(4)
	base := changeOf(it[3], it[:1], it[1], it[2])
	a, b := base, base
	la, lb := *a.List, *b.List
	la.SetTick(it[1], true, false, 10)
	lb.SetTick(it[2], true, true, 11)
	a.List, b.List = &la, &lb
	for _, j := range []SecretChange{JoinChange(a, b), JoinChange(b, a)} {
		if !j.List.Ticked(it[1]) || !j.List.Ticked(it[2]) {
			t.Errorf("joined, the ticks are %+v", j.List.Ticks)
		}
	}
	if SameChange(NewChangeVersion(JoinChange(a, b), it[0], "", 1), NewChangeVersion(JoinChange(b, a), it[0], "", 2)) == false {
		t.Error("joined in two orders, the lists differ")
	}
}

// A tick and an untick of one item made apart, each once over what both saw:
// the tick stands. One made on top of what the other saw stands over it.
func TestATickIsNeverLostToAnOldCopy(t *testing.T) {
	it := ids(3)
	base := changeOf(it[2], it[:1], it[1])
	l := *base.List
	l.SetTick(it[1], true, false, 5)
	ticked := SecretChange{List: &l}
	// An old copy, from before the tick, changes nothing.
	if j := JoinChange(ticked, base); !j.List.Ticked(it[1]) {
		t.Error("an old copy took the tick away")
	}
	// Unticked on top of the tick: that stands.
	l2 := *JoinChange(ticked, base).List
	l2.Ticks = slices.Clone(l2.Ticks)
	l2.SetTick(it[1], false, false, 6)
	if j := JoinChange(ticked, SecretChange{List: &l2}); j.List.Ticked(it[1]) {
		t.Error("unticked after the tick was seen, it is still ticked")
	}
	// Unticked apart from the tick, on the old copy: the tick stands.
	l3 := *base.List
	l3.SetTick(it[1], false, false, 7)
	if j := JoinChange(ticked, SecretChange{List: &l3}); !j.List.Ticked(it[1]) {
		t.Error("an untick made apart took the tick away")
	}
}

// A list that ended doesn't come back with a copy of it from before; a new
// list begun after it stays.
func TestAnEndedListStaysEnded(t *testing.T) {
	it := ids(5)
	old := changeOf(it[3], it[:1], it[1])
	ended := SecretChange{Ended: []string{it[3]}}
	if j := JoinChange(old, ended); j.List != nil || !slices.Contains(j.Ended, it[3]) {
		t.Errorf("an old copy brought the list back: %+v", j)
	}
	next := changeOf(it[4], it[2:3], it[1])
	next.Ended = []string{it[3]}
	if j := JoinChange(JoinChange(old, next), old); j.List == nil || j.List.ID != it[4] {
		t.Errorf("the new list is %+v", j.List)
	}
}

// Two lists begun apart, of two computers removed on two computers, are one:
// both computers on it, and the items of both. A tick by Edit made before the
// second computer was removed counts no more; one by hand stays.
func TestListsBegunApartAreOne(t *testing.T) {
	it := ids(8)
	a := changeOf(it[6], it[:1], it[2], it[3])
	b := changeOf(it[7], it[1:2], it[3], it[4])
	la := *a.List
	la.SetTick(it[2], true, true, 1)
	la.SetTick(it[3], true, false, 2)
	a.List = &la
	j := JoinChange(a, b)
	if j.List.ID != it[6] || !slices.Contains(j.Ended, it[7]) {
		t.Fatalf("joined as %+v", j)
	}
	if len(j.List.Removed) != 2 || !slices.Equal(j.List.Items, []string{it[2], it[3], it[4]}) {
		t.Errorf("joined list %+v", j.List)
	}
	if j.List.Ticked(it[2]) || !j.List.Ticked(it[3]) {
		t.Errorf("the ticks %+v: by Edit stays %v, by hand %v", j.List.Ticks, j.List.Ticked(it[2]), j.List.Ticked(it[3]))
	}
	// The same computer, removed on both: one removal, and the ticks by Edit
	// stay.
	c := changeOf(it[7], it[:1], it[2])
	if j := JoinChange(a, c); len(j.List.Removed) != 1 || !j.List.Ticked(it[2]) {
		t.Errorf("one computer removed on two: %+v", j.List)
	}
}

// Copies made of any edits, joined in any order and any number of times, come
// to one list.
func TestJoinedInAnyOrderCopiesAreOne(t *testing.T) {
	it := ids(12)
	r := rand.New(rand.NewPCG(1, 2))
	for try := range 200 {
		base := changeOf(it[10], it[:1], it[1:8]...)
		var copies []SecretChange
		for k := range 4 {
			c := base
			l := *c.List
			l.Ticks = slices.Clone(l.Ticks)
			for range r.IntN(6) {
				l.SetTick(it[1+r.IntN(7)], r.IntN(3) > 0, r.IntN(2) == 0, int64(r.IntN(100)))
			}
			if r.IntN(5) == 0 {
				l.Removed = append(slices.Clone(l.Removed), ChangeRemoved{Device: it[8+k%2], Name: "x", At: 50})
			}
			c.List = &l
			if r.IntN(8) == 0 {
				c = SecretChange{Ended: []string{it[10]}}
			}
			copies = append(copies, c)
		}
		var first SecretChange
		for _, c := range copies {
			first = JoinChange(first, c)
		}
		var second SecretChange
		for _, i := range r.Perm(len(copies)) {
			second = JoinChange(JoinChange(second, copies[i]), copies[i])
		}
		if !SameChange(NewChangeVersion(first, it[0], "", 1), NewChangeVersion(second, it[0], "", 1)) {
			t.Fatalf("try %d: %+v and %+v", try, first, second)
		}
	}
}

// A version of the list seals and opens as one, and a list malformed doesn't
// check.
func TestAListSealsAndChecks(t *testing.T) {
	it := ids(4)
	c := changeOf(it[3], it[:1], it[1], it[2])
	c.List.SetTick(it[1], true, false, 3)
	v := NewChangeVersion(c, it[0], "robin-laptop", 9)
	key, err := newSecretsKey()
	if err != nil {
		t.Fatal(err)
	}
	ring := SecretsRing{{Epoch: 1, Key: key}}
	id := SecretChangeID("net")
	body, err := SealSecret("net", id, v, ring[0])
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := OpenSecret("net", id, body, ring)
	if err != nil || !got.IsChange() || !SameChange(got, v) || got.V != v.V {
		t.Fatalf("opened %+v: %v", got, err)
	}
	bad := v
	bad.Item = &SecretItem{Kind: "password", Name: "x"}
	if bad.Check() == nil {
		t.Error("a list with an item checks")
	}
	bad = v
	bad.Change = &SecretChange{List: &ChangeList{ID: it[3]}}
	if bad.Check() == nil {
		t.Error("a list of no computer checks")
	}
}

// A computer away hears of a removal only after the list of it ended
// elsewhere: the list it begins of it isn't one, and doesn't come back.
func TestAListOfAComputerOnAnEndedListIsNone(t *testing.T) {
	it := ids(6)
	done := changeOf(it[3], it[:1], it[1])
	done.End()
	if done.List != nil || !slices.Contains(done.Past, it[0]) {
		t.Fatalf("ended: %+v", done)
	}
	late := changeOf(it[4], it[:1], it[1], it[2])
	if j := JoinChange(late, done); j.List != nil {
		t.Errorf("the list of a computer on a list that ended came back: %+v", j.List)
	}
	both := changeOf(it[4], it[:2], it[1])
	if j := JoinChange(both, done); j.List == nil || len(j.List.Removed) != 1 || j.List.Removed[0].Device != it[1] {
		t.Errorf("of two, one on a list that ended: %+v", j.List)
	}
}
