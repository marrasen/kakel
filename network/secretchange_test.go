package network

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func ids(n int) []string {
	var out []string
	for i := range n {
		out = append(out, fmt.Sprintf("%032x", i+1))
	}
	return out
}

func idsOf(prefix string, n int) []string {
	var out []string
	for i := range n {
		out = append(out, fmt.Sprintf("%s%0*x", prefix, 32-len(prefix), i+1))
	}
	return out
}

// changeOf is a list of the removal of dev, which held the key epoch, and of
// items each first sealed with key 1.
func changeOf(dev string, epoch uint64, items ...string) SecretChange {
	c := SecretChange{Removed: []ChangeRemoved{{Device: dev, Name: "robin-" + dev[:4], Epoch: epoch, At: 1}}}
	for _, id := range items {
		c.Items = append(c.Items, ChangeItem{ID: id, Epoch: 1})
	}
	return c.Tidy()
}

func covered(c SecretChange, id, removal string) bool {
	it, ok := c.Item(id)
	r, _ := c.Removal(removal)
	return ok && it.Covered(r)
}

func none(string) bool { return false }

// Two computers tick at once, each its own item: both ticks stand on both,
// whichever copy comes first.
func TestTicksMadeApartBothStand(t *testing.T) {
	it := ids(4)
	base := changeOf(it[0], 2, it[1], it[2])
	a, b := base, base
	a.SetTick(it[1], true, false, 10, []string{it[0]})
	b.SetTick(it[2], true, true, 11, []string{it[0]})
	ab, ba := JoinChange(a, b), JoinChange(b, a)
	for _, j := range []SecretChange{ab, ba} {
		if !covered(j, it[1], it[0]) || !covered(j, it[2], it[0]) {
			t.Errorf("joined, the items are %+v", j.Items)
		}
	}
	if !ab.Same(ba) {
		t.Error("joined in two orders, the lists differ")
	}
	if len(ab.Undone(none)) != 0 {
		t.Errorf("all ticked, yet %+v isn't done", ab.Undone(none))
	}
}

// A tick, and on top of it an untick, as when the old value is put back:
// the untick stands, whichever copy comes first. An old copy from before the
// tick changes nothing.
func TestAnUntickWinsOverTheTickItAnswers(t *testing.T) {
	it := ids(3)
	base := changeOf(it[0], 2, it[1])
	ticked := base
	ticked.SetTick(it[1], true, true, 5, []string{it[0]})
	if j := JoinChange(base, ticked); !covered(j, it[1], it[0]) {
		t.Error("an old copy took the tick away")
	}
	back := ticked
	back.SetTick(it[1], false, false, 6, nil)
	for _, j := range []SecretChange{JoinChange(ticked, back), JoinChange(back, ticked)} {
		if covered(j, it[1], it[0]) {
			t.Errorf("the untick lost to the tick it answers: %+v", j.Items)
		}
	}
	// Made apart on the same count, the untick stands too: the safe side.
	other := ticked
	other.SetTick(it[1], true, false, 7, []string{it[0]})
	if j := JoinChange(other, back); covered(j, it[1], it[0]) {
		t.Errorf("a tick and an untick made apart: ticked %+v", j.Items)
	}
}

// Copies joined in any order, and again, are one.
func TestJoinedInAnyOrderCopiesAreOne(t *testing.T) {
	it := ids(12)
	devs := it[:3]
	r := rand.New(rand.NewPCG(3, 4))
	for try := range 300 {
		var copies []SecretChange
		for range 5 {
			c := SecretChange{}
			for i, d := range devs {
				if r.IntN(2) == 0 {
					c.Removed = append(c.Removed, ChangeRemoved{Device: d, Name: "robin-" + d[:3], Epoch: uint64(2 + i + r.IntN(2)), At: int64(r.IntN(9))})
				}
			}
			for _, id := range it[3:] {
				if r.IntN(2) == 0 {
					c.Items = append(c.Items, ChangeItem{ID: id, Epoch: uint64(1 + r.IntN(4))})
				}
			}
			c = c.Tidy()
			for range r.IntN(6) {
				id := it[3+r.IntN(9)]
				var cov []string
				for _, rm := range c.Removed {
					if r.IntN(2) == 0 {
						cov = append(cov, rm.Key())
					}
				}
				c.SetTick(id, r.IntN(3) > 0, r.IntN(2) == 0, int64(r.IntN(99)), cov)
			}
			if r.IntN(2) == 0 {
				c = c.Stamped(uint64(4 + r.IntN(3)))
			}
			copies = append(copies, c)
		}
		first := SecretChange{}
		for _, c := range copies {
			first = JoinChange(first, c)
		}
		second := SecretChange{}
		for _, i := range r.Perm(len(copies)) {
			second = JoinChange(copies[i], second)
		}
		second = JoinChange(second, copies[r.IntN(len(copies))])
		if !first.Same(second) {
			t.Fatalf("try %d: %+v and %+v", try, first, second)
		}
	}
}

// A version of the list seals and opens as one, and one malformed doesn't
// check.
func TestAListSealsAndChecks(t *testing.T) {
	it := ids(5)
	c := changeOf(it[0], 3, it[1], it[2])
	c.Removed = append(c.Removed, ChangeRemoved{Name: "robin-old", At: 1})
	c.Items = append(c.Items, ChangeItem{ID: it[3], Also: []string{"name:robin-old"}})
	c = c.Tidy()
	c.SetTick(it[1], true, false, 3, []string{it[0], "name:robin-old"})
	c = c.Stamped(4)
	v := NewChangeVersion(c, it[0], "robin-laptop", 9)
	key, err := newSecretsKey()
	if err != nil {
		t.Fatal(err)
	}
	ring := SecretsRing{{Epoch: 4, Key: key}}
	id := SecretChangeID("net")
	body, err := SealSecret("net", id, v, ring[0])
	if err != nil {
		t.Fatal(err)
	}
	got, epoch, err := OpenSecret("net", id, body, ring)
	if err != nil || !got.IsChange() || !SameChange(got, v) || got.V != v.V || epoch != 4 {
		t.Fatalf("opened %+v: %v", got, err)
	}
	if !covered(*got.Change, it[1], it[0]) || len(got.Change.Items) != 3 {
		t.Errorf("opened, the list is %+v", got.Change)
	}
	// An empty one, all its removals taken away, is still a list.
	empty := NewChangeVersion(SecretChange{}, it[0], "robin-laptop", 9)
	body, err = SealSecret("net", id, empty, ring[0])
	if err != nil {
		t.Fatal(err)
	}
	if got, _, err := OpenSecret("net", id, body, ring); err != nil || !got.IsChange() {
		t.Errorf("an empty list opened as %+v: %v", got, err)
	}
	bad := v
	bad.Item = &SecretItem{Kind: "password", Name: "x"}
	if bad.Check() == nil {
		t.Error("a list with an item checks")
	}
	bad = v
	bad.Change = &SecretChange{Removed: []ChangeRemoved{{Device: "nope"}}}
	if bad.Check() == nil {
		t.Error("a list of a computer with a bad ID checks")
	}
	bad = v
	bad.Change = &SecretChange{Removed: c.Removed, Items: []ChangeItem{{ID: "0123456789abcdef", Also: []string{"name:robin-old"}}}}
	if bad.Check() == nil {
		t.Error("a list with an item kept on one computer alone checks")
	}
}

// A computer stolen is in until it is removed, and holds the secrets key: it
// writes, while still in, that its own removal is done, closed, and every item
// ticked for it. None of it counts: it can't write with a key made after its
// removal.
func TestAStolenComputerCantSayItsRemovalIsDone(t *testing.T) {
	it := ids(4)
	stolen := it[0]
	// The stolen computer held key 3, and writes with it.
	forged := changeOf(stolen, 3, it[1], it[2])
	forged.SetTick(it[1], true, false, 1, []string{stolen})
	forged.SetTick(it[2], true, false, 1, []string{stolen})
	forged.Close(stolen, 3)
	forged = forged.Stamped(3)
	// It can't stamp a later key either: a copy sealed with 3 says 9.
	later := changeOf(stolen, 1, it[1])
	later.SetTick(it[1], true, false, 1, []string{stolen})
	later = later.Stamped(9)
	took := JoinChange(forged.Taken(3), later.Taken(3))
	// Removed, with key 4 made: every computer knows it held 3.
	begun := changeOf(stolen, 3, it[1], it[2])
	j := JoinChange(begun, took)
	if u := j.Undone(none); len(u) != 1 {
		t.Errorf("what the stolen computer wrote took its removal off the list: %+v", j)
	}
	// A copy that says it held only 1 doesn't lower that.
	low := changeOf(stolen, 1, it[1])
	low.SetTick(it[1], true, false, 1, []string{stolen})
	if j := JoinChange(begun, low.Stamped(2).Taken(2)); covered(j, it[1], stolen) {
		t.Errorf("a tick written with key 2 counts for a computer that held 3: %+v", j)
	}
	// The user's own tick, written with key 4, counts.
	mine := begun
	mine.SetTick(it[1], true, false, 1, []string{stolen})
	mine.SetTick(it[2], true, false, 1, []string{stolen})
	if j := JoinChange(j, mine.Stamped(4).Taken(4)); len(j.Undone(none)) != 0 {
		t.Errorf("ticked by the user, not done: %+v", j)
	}
}

// What the removed computer could read is told by the key each item was
// first sealed with, not by any clock: one made while it held key 3 is on it,
// one made after with key 4 isn't.
func TestWhatItCouldReadGoesByTheKey(t *testing.T) {
	it := ids(4)
	c := SecretChange{Removed: []ChangeRemoved{{Device: it[0], Name: "robin-laptop", Epoch: 3, At: 1}},
		Items: []ChangeItem{{ID: it[1], Epoch: 3}, {ID: it[2], Epoch: 4}, {ID: it[3], Epoch: 1}}}.Tidy()
	var got []string
	for _, i := range c.Items {
		got = append(got, i.ID)
	}
	if !slices.Equal(got, []string{it[1], it[3]}) {
		t.Errorf("on the list: %q", got)
	}
}

// Every item ticked, the list is done; an item that comes late, or a second
// removal, shows it isn't. An item gone for good holds nothing up.
func TestALateItemOrASecondRemovalIsNotDone(t *testing.T) {
	it := ids(6)
	c := changeOf(it[0], 2, it[2])
	c.SetTick(it[2], true, false, 1, []string{it[0]})
	if len(c.Undone(none)) != 0 {
		t.Fatalf("ticked: %+v", c)
	}
	late := JoinChange(c, SecretChange{Removed: c.Removed, Items: []ChangeItem{{ID: it[3], Epoch: 2}}})
	if u := late.Undone(none); len(u) != 1 {
		t.Errorf("an item come late: %+v", u)
	}
	if u := late.Undone(func(id string) bool { return id == it[3] }); len(u) != 0 {
		t.Errorf("an item gone for good holds it up: %+v", u)
	}
	second := JoinChange(c, SecretChange{Removed: []ChangeRemoved{{Device: it[1], Name: "robin-old", Epoch: 3, At: 2}}})
	if u := second.Undone(none); len(u) != 1 || u[0].Device != it[1] {
		t.Errorf("a second removal: %+v", u)
	}
	// The tick for the first counts for the first alone.
	second.SetTick(it[2], true, false, 1, []string{it[1]})
	if len(second.Undone(none)) != 0 || !covered(second, it[2], it[0]) {
		t.Errorf("ticked again for the second: %+v", second)
	}
}

// A removal closed drops the items that no open one could read, and an old
// copy joined and kept doesn't bring them back.
func TestAClosedRemovalDropsItsItems(t *testing.T) {
	it := ids(4)
	c := changeOf(it[0], 2, it[1], it[2])
	old := c
	c.Close(it[0], 3)
	if len(c.Items) != 0 || len(c.Removed) != 1 {
		t.Errorf("closed: %+v", c)
	}
	if j := JoinChange(old, c); len(j.Undone(none)) != 0 {
		t.Errorf("an old copy opened it again: %+v", j)
	}
	if j := JoinChange(old, c).Tidy(); len(j.Items) != 0 || len(j.Undone(none)) != 0 {
		t.Errorf("an old copy brought it back: %+v", j)
	}
}

// The most items a network holds fit the record with their ticks, each
// ticked by hand at another time for two removals.
func TestTheMostItemsFitWithTheirTicks(t *testing.T) {
	devs := idsOf("ddd", 3)
	c := SecretChange{}
	for i, d := range devs {
		c.Removed = append(c.Removed, ChangeRemoved{Device: d, Name: strings.Repeat("x", mostSecretFrom), Epoch: uint64(3 + i), At: 1798120481566})
	}
	for _, id := range idsOf("aaa", MostChangeItems) {
		c.Items = append(c.Items, ChangeItem{ID: id, Epoch: 1})
	}
	c = c.Tidy()
	for i, id := range idsOf("aaa", MostChangeItems) {
		c.SetTick(id, true, i%2 == 0, 1798120481+int64(i), devs[:2])
		c.SetTick(id, false, false, 0, nil)
		c.SetTick(id, true, false, 1798120481+int64(i), devs[1:])
	}
	c = c.Stamped(1 << 20)
	v := NewChangeVersion(c, devs[0], strings.Repeat("x", mostSecretFrom), 1798120481566)
	if err := v.Fits(); err != nil {
		t.Errorf("%d items ticked don't fit: %v", len(c.Items), err)
	}
}

// The property: four computers, three removals heard in any order, items
// some computers lack, long times away, ticks by hand, by Edit and by All of
// them are changed, unticks and values put back, in thousands of orders. In
// the end all are alike, no removal is lost, no tick made is lost unless taken
// back, and nothing is done that nobody ticked.
func TestTheListMergedInRandomOrders(t *testing.T) {
	const seeds = 3000
	failures := map[string]int{}
	example := map[string]string{}
	for seed := range seeds {
		if what, how := mergeOnce(uint64(seed)); what != "" {
			failures[what]++
			if _, ok := example[what]; !ok {
				example[what] = fmt.Sprintf("seed %d: %s", seed, how)
			}
		}
	}
	for what, n := range failures {
		t.Errorf("%s in %d of %d seeds; first %s", what, n, seeds, example[what])
	}
}

type simPC struct {
	local, handed SecretChange
	// knows are the items this computer has, by the key each was first
	// sealed with: one lacks some.
	knows map[string]uint64
	heard map[string]bool
	away  bool
}

type tickMade struct {
	item, removal string
	n             uint64
}

func mergeOnce(seed uint64) (what, how string) {
	r := rand.New(rand.NewPCG(seed, 77))
	items := idsOf("aaa", 6)
	devs := idsOf("ddd", 3)
	// The key goes up at each removal: what each removed computer held.
	epoch := uint64(1)
	held := map[string]uint64{}
	// When each item was made: some before, some between, some after the
	// removals.
	madeAt := map[string]uint64{}
	var pcs []*simPC
	for range 4 {
		pcs = append(pcs, &simPC{knows: map[string]uint64{}, heard: map[string]bool{}})
	}
	var hub SecretChange
	var ticks []tickMade
	untickedAfter := map[string]uint64{}
	var removed []string
	made := 0
	fill := func(p *simPC) {
		add := SecretChange{Removed: p.local.Removed}
		for id, e := range p.knows {
			add.Items = append(add.Items, ChangeItem{ID: id, Epoch: e})
		}
		p.local = JoinChange(p.local, add)
	}
	shown := func(p *simPC) []ChangeRemoved {
		var out []ChangeRemoved
		for _, rm := range p.local.Open() {
			if p.heard[rm.Key()] {
				out = append(out, rm)
			}
		}
		return out
	}
	tick := func(p *simPC, id string, on, edit bool) {
		it, ok := p.local.Item(id)
		if _, has := p.knows[id]; !ok || !has {
			return
		}
		var cov []string
		for _, rm := range shown(p) {
			if rm.In(it) {
				cov = append(cov, rm.Key())
			}
		}
		if on && len(cov) == 0 {
			return
		}
		p.local.SetTick(id, on, edit, int64(r.IntN(1<<30)), cov)
		now, _ := p.local.Item(id)
		for _, m := range now.Marks {
			switch {
			case on && slices.Contains(cov, m.Removal):
				ticks = append(ticks, tickMade{id, m.Removal, m.N})
			case !on:
				k := id + m.Removal
				untickedAfter[k] = max(untickedAfter[k], m.N)
			}
		}
	}
	settle := func(p *simPC) {
		if p.away {
			return
		}
		fill(p)
		p.handed = JoinChange(p.handed, p.local)
		mine := p.handed.Stamped(epoch)
		hub = JoinChange(hub, mine.Taken(epoch))
		p.handed = JoinChange(p.handed, hub)
		p.local = JoinChange(p.local, hub)
	}
	for range 80 {
		p := pcs[r.IntN(len(pcs))]
		switch k := r.IntN(14); {
		case k == 0 && len(removed) < len(devs):
			d := devs[len(removed)]
			removed = append(removed, d)
			held[d] = epoch
			epoch++
			p.heard[d] = true
			p.local = JoinChange(p.local, SecretChange{Removed: []ChangeRemoved{{Device: d, Name: "robin-" + d[29:], Epoch: held[d], At: int64(r.IntN(1 << 40))}}})
		case k <= 2:
			for _, d := range removed {
				if !p.heard[d] {
					p.heard[d] = true
					p.local = JoinChange(p.local, SecretChange{Removed: []ChangeRemoved{{Device: d, Name: "robin-" + d[29:], Epoch: held[d]}}})
					break
				}
			}
		case k == 3 && made < len(items):
			// A new item, made on this computer with the key now; the
			// others get it as they sync, but the last lacks the first.
			id := items[made]
			made++
			madeAt[id] = epoch
			for i, q := range pcs {
				if q == p || r.IntN(3) > 0 && !(i == 3 && made == 1) {
					q.knows[id] = epoch
				}
			}
		case k <= 6:
			tick(p, items[r.IntN(len(items))], r.IntN(5) > 0, r.IntN(3) == 0)
		case k == 7:
			// All of them are changed: what this one shows.
			for id := range p.knows {
				if it, ok := p.local.Item(id); ok && !it.Done(shown(p)) {
					tick(p, id, true, false)
				}
			}
		case k == 8:
			p.away = !p.away
		default:
			settle(p)
		}
	}
	// Back, everyone hears of every removal and has every item someone
	// has, but the last computer still lacks the first item; all sync.
	for i, p := range pcs {
		p.away = false
		for _, d := range removed {
			if !p.heard[d] {
				p.heard[d] = true
				p.local = JoinChange(p.local, SecretChange{Removed: []ChangeRemoved{{Device: d, Epoch: held[d]}}})
			}
		}
		for id, e := range madeAt {
			if i != 3 || id != items[0] {
				p.knows[id] = e
			}
		}
	}
	for range 3 {
		for _, p := range pcs {
			settle(p)
		}
	}
	fin := pcs[0].local
	for i, p := range pcs[1:] {
		if !p.local.Same(fin) {
			return "not alike", fmt.Sprintf("computer %d has %+v, the first %+v", i+1, p.local, fin)
		}
	}
	for _, d := range removed {
		if _, ok := fin.Removal(d); !ok {
			return "removal lost", fmt.Sprintf("%s is not on %+v", d, fin)
		}
	}
	for id, e := range madeAt {
		for _, d := range removed {
			rm, _ := fin.Removal(d)
			if _, ok := fin.Item(id); e <= held[d] && !ok {
				return "item lost", fmt.Sprintf("%s, made with key %d, which %s held as %d, is not on %+v", id, e, d, rm.Epoch, fin)
			}
		}
	}
	for _, tk := range ticks {
		if untickedAfter[tk.item+tk.removal] >= tk.n {
			continue
		}
		rm, _ := fin.Removal(tk.removal)
		if it, ok := fin.Item(tk.item); ok && !it.Covered(rm) {
			return "tick lost", fmt.Sprintf("%s ticked for %s at %d, not in %+v", tk.item, tk.removal, tk.n, it)
		}
	}
	for _, it := range fin.Items {
		for _, rm := range fin.Removed {
			if it.Covered(rm) && !slices.ContainsFunc(ticks, func(tk tickMade) bool { return tk.item == it.ID && tk.removal == rm.Key() }) {
				return "done untold", fmt.Sprintf("%s is ticked for %s, which nobody did", it.ID, rm.Key())
			}
		}
	}
	return "", ""
}
