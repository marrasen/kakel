package network

import (
	"cmp"
	"encoding/binary"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode/utf8"
)

// The list of what removed computers could read (#474, #577). When a computer
// that could open the synced secrets is removed, each computer that syncs them
// keeps the same list of what it could read, for the user to change and tick
// off. It is one record of kind secret, at the ID SecretChangeID makes of the
// network, sealed with the secrets key like the items: a computer removed can't
// open what is written after its key was replaced. It holds the IDs of the
// records alone, the computers removed, and the ticks: never a secret's name
// nor its value.
//
// The record is a set that only grows, and copies are joined by putting them
// together (JoinChange): there is no list that begins or ends, so no copy can
// end another's work.
//
//   - A removal is known by the removed computer's device ID, which the signed
//     roster gives every computer alike, and holds Epoch, the newest secrets key
//     it held.
//   - An item holds Epoch, the oldest secrets key its record was seen sealed
//     with. The removed computer could read it when that is a key it held:
//     no clock decides it.
//   - A tick is kept for each item and removal. Of two, the one written with
//     the later secrets key stands, then the one changed more often (N): so an
//     untick, or a value put back, wins over the tick it answers, and whatever
//     a computer wrote before it was removed loses to the first tick after.
//   - Whether a removal is done is worked out, never stored: each item it
//     could read is ticked for it, or gone for good. So an item that comes
//     late, or a second removal, shows as not done.
//   - A tick counts for a removal only when it was written with a key made
//     after that removal (the stamp K): the removed computer can't say its own
//     removal is done.
//   - Nothing ends: a list that is done isn't shown, and a late item or an
//     untick shows it again. Each computer takes a removal, and the key the
//     removed one held, from its own signed roster versions, never from a copy
//     (netmember), so no copy adds a removal.

const (
	// MostChangeItems is the most items the record holds.
	MostChangeItems = MostSecrets
	// MostChangeRemoved is the most removals it holds.
	MostChangeRemoved = 1024
	// MostMarkN is the most changes a tick counts: a count there stays, and
	// never wraps to 0. One past it isn't taken.
	MostMarkN = 1 << 16
)

// SecretChangeID is the ID of the record of the list, in network.
func SecretChangeID(network string) string { return madeID("change-list", network) }

// SecretChange is what the record holds: the computers removed, and the items
// any of them could read, by ID, each in its one order.
//
// It is read and written packed (MarshalJSON), not by these fields.
type SecretChange struct {
	Removed []ChangeRemoved `json:"-"`
	Items   []ChangeItem    `json:"-"`
}

// ChangeRemoved is a computer removed. Device is its device ID, "" on a list
// kept on one computer before lists were synced, which named it by Name alone:
// such a one stays on that computer (Synced). Epoch is the newest secrets key
// it held, 0 where that isn't known yet. At is when it was removed, in Unix
// milliseconds, to say so.
type ChangeRemoved struct {
	Device string `json:"d,omitempty"`
	Name   string `json:"n,omitempty"`
	Epoch  uint64 `json:"e,omitzero"`
	At     int64  `json:"at,omitzero"`
}

// Key tells removals apart.
func (r ChangeRemoved) Key() string {
	if r.Device != "" {
		return r.Device
	}
	return "name:" + r.Name
}

// ChangeItem is an item that a computer removed could read. ID is its
// record's, or its own in the vault on a list kept on one computer alone.
// Epoch is the oldest secrets key its record was seen sealed with, 0 where
// that isn't known. Also are the removals it is on by name, as a list kept
// before said it. At is when it was last ticked off, in Unix seconds, and
// Marks are its ticks, one for each removal.
type ChangeItem struct {
	ID    string
	Epoch uint64
	Also  []string
	At    int64
	Marks []ChangeMark
}

// ChangeMark is the tick of an item for the removal of the Key Removal.
// Ticked says it is ticked off, and Edit that a change with Edit did it,
// rather than the user's hand. K is the secrets key it was written with: 0
// for one made on this computer and not written yet, which a write stamps
// with the newest (Stamped). N counts its changes, up to MostMarkN. Of two
// marks, the one of the later K stands, then the one of the higher N (later).
// It counts when K is 0 or a key made after the removal: the removed computer
// can't write one.
type ChangeMark struct {
	Removal string
	N       uint64
	Ticked  bool
	Edit    bool
	K       uint64
	// from is, for a mark not written yet, the key of the mark it answers:
	// written with a later one, it counts from 1 again, so a count at the
	// top never ties the mark it answers. It isn't written.
	from uint64
}

// counts reports whether a mark of stamp k counts for r.
func (r ChangeRemoved) counts(k uint64) bool { return k == 0 || k > r.Epoch }

// marks reports whether r may hold marks: one of a device whose key isn't
// known yet can't tell which would count.
func (r ChangeRemoved) marks() bool { return r.Device == "" || r.Epoch > 0 }

// In reports whether the item it is one that r could read.
func (r ChangeRemoved) In(it ChangeItem) bool {
	return r.Epoch > 0 && it.Epoch > 0 && it.Epoch <= r.Epoch || slices.Contains(it.Also, r.Key())
}

// Mark is the mark of it for the removal key, and whether there is one.
func (it ChangeItem) Mark(key string) (ChangeMark, bool) {
	i := slices.IndexFunc(it.Marks, func(m ChangeMark) bool { return m.Removal == key })
	if i < 0 {
		return ChangeMark{}, false
	}
	return it.Marks[i], true
}

// Covered reports whether it is ticked off for r.
func (it ChangeItem) Covered(r ChangeRemoved) bool {
	m, ok := it.Mark(r.Key())
	return ok && m.Ticked && r.marks() && r.counts(m.K)
}

// Done reports whether it is ticked off for each removal of rs that could
// read it.
func (it ChangeItem) Done(rs []ChangeRemoved) bool {
	for _, r := range rs {
		if r.In(it) && !it.Covered(r) {
			return false
		}
	}
	return true
}

// ByEdit reports whether each removal of rs that it is ticked off for was
// ticked by Edit.
func (it ChangeItem) ByEdit(rs []ChangeRemoved) bool {
	any := false
	for _, r := range rs {
		if it.Covered(r) {
			m, _ := it.Mark(r.Key())
			if !m.Edit {
				return false
			}
			any = true
		}
	}
	return any
}

// itemAt is where the item id is in c.Items, and whether it is there.
func (c SecretChange) itemAt(id string) (int, bool) {
	return slices.BinarySearchFunc(c.Items, id, func(it ChangeItem, id string) int { return strings.Compare(it.ID, id) })
}

// Item is the item id, and whether there is one.
func (c SecretChange) Item(id string) (ChangeItem, bool) {
	i, ok := c.itemAt(id)
	if !ok {
		return ChangeItem{}, false
	}
	return c.Items[i], true
}

// Removal is the removal of the key, and whether there is one.
func (c SecretChange) Removal(key string) (ChangeRemoved, bool) {
	i := slices.IndexFunc(c.Removed, func(r ChangeRemoved) bool { return r.Key() == key })
	if i < 0 {
		return ChangeRemoved{}, false
	}
	return c.Removed[i], true
}

// Open are the removals: none ends, and one that is done isn't shown.
func (c SecretChange) Open() []ChangeRemoved { return slices.Clone(c.Removed) }

// later reports whether the mark m was written after o: by a later key, a
// mark not written yet being the latest, then by more changes.
func (m ChangeMark) later(o ChangeMark) int {
	k := func(x ChangeMark) uint64 {
		if x.K == 0 {
			return math.MaxUint64
		}
		return x.K
	}
	return cmp.Or(cmp.Compare(k(m), k(o)), cmp.Compare(m.N, o.N))
}

// Undone are the removals not done: those with an item that they could read,
// not ticked off for them, and not gone for good nor unknown, as gone says.
func (c SecretChange) Undone(gone func(id string) bool) []ChangeRemoved {
	var out []ChangeRemoved
	for _, r := range c.Open() {
		if slices.ContainsFunc(c.Items, func(it ChangeItem) bool { return r.In(it) && !it.Covered(r) && !gone(it.ID) }) {
			out = append(out, r)
		}
	}
	return out
}

// SetTick ticks the item id off for each removal of keys, by Edit where edit
// says so, at at, in Unix seconds; or, where on is false, on again for each of
// keys and each it was ticked for. Each mark changed is a change past the one
// that stands.
func (c *SecretChange) SetTick(id string, on, edit bool, at int64, keys []string) {
	c.SetTicks([]string{id}, on, edit, at, keys)
}

// SetTicks is SetTick of each of ids, in one pass over the list.
func (c *SecretChange) SetTicks(ids []string, on, edit bool, at int64, keys []string) {
	rm := map[string]ChangeRemoved{}
	for _, r := range c.Removed {
		rm[r.Key()] = r
	}
	keys = slices.Compact(slices.Sorted(slices.Values(keys)))
	items := slices.Clone(c.Items)
	for _, id := range ids {
		i, ok := c.itemAt(id)
		if !ok {
			continue
		}
		it := items[i]
		marks := slices.Clone(it.Marks)
		ks := keys
		if !on {
			ks = slices.Clone(keys)
			for _, m := range marks {
				ks = append(ks, m.Removal)
			}
			ks = slices.Compact(slices.Sorted(slices.Values(ks)))
		}
		for _, k := range ks {
			j := slices.IndexFunc(marks, func(m ChangeMark) bool { return m.Removal == k })
			if j < 0 {
				marks = append(marks, ChangeMark{Removal: k})
				j = len(marks) - 1
			}
			from := marks[j].K
			if from == 0 {
				from = marks[j].from
			}
			marks[j] = ChangeMark{Removal: k, N: min(marks[j].N+1, MostMarkN), Ticked: on, Edit: on && edit, from: from}
		}
		it.Marks = marks
		if on && edit {
			// When Edit changed it, which its row says: to the quarter
			// hour, as it is written. A tick by hand says no day.
			it.At = at - at%atStep
		}
		items[i] = tidyItem(it, rm)
	}
	c.Items = items
}

// Rekey gives the item old the ID new, as a list kept on one computer alone
// learns its records: what it holds joins what new holds.
func (c *SecretChange) Rekey(old, new string) {
	it, ok := c.Item(old)
	if !ok || old == new {
		return
	}
	it.ID = new
	rest := SecretChange{Removed: c.Removed, Items: slices.DeleteFunc(slices.Clone(c.Items), func(it ChangeItem) bool { return it.ID == old })}
	*c = JoinChange(rest, SecretChange{Removed: c.Removed, Items: []ChangeItem{it}})
}

// Stamped is c with each mark made here and not written yet stamped k, the
// key it is written with now.
func (c SecretChange) Stamped(k uint64) SecretChange {
	out := SecretChange{Removed: c.Removed, Items: slices.Clone(c.Items)}
	for i := range out.Items {
		ms := slices.Clone(out.Items[i].Marks)
		for j := range ms {
			if ms[j].K == 0 {
				if k > ms[j].from {
					ms[j].N = 1
				}
				ms[j].K, ms[j].from = k, 0
			}
		}
		out.Items[i].Marks = ms
	}
	return out.Tidy()
}

// Sent is c once handed, a copy of it handed in to be written, came back as
// back: each mark not written yet that handed held as it is goes, for the
// mark back holds, written. So a mark not written yet, which stands over any
// other, stands no longer than until it is written; one made since stays.
func (c SecretChange) Sent(handed, back SecretChange) SecretChange {
	out := SecretChange{Removed: c.Removed, Items: slices.Clone(c.Items)}
	for i, it := range out.Items {
		was, ok := handed.Item(it.ID)
		if !ok {
			continue
		}
		now, _ := back.Item(it.ID)
		var ms []ChangeMark
		for j, m := range it.Marks {
			h, ok := was.Mark(m.Removal)
			if m.K != 0 || !ok || h != m {
				continue
			}
			if b, ok := now.Mark(m.Removal); ok && b.K != 0 {
				if ms == nil {
					ms = slices.Clone(it.Marks)
				}
				ms[j] = b
			}
		}
		if ms != nil {
			out.Items[i].Marks = ms
		}
	}
	return out
}

// Taken is what counts of c, a copy written with the key seal: a mark of a key
// after it, or of none, or counted past MostMarkN, can't be true, and counts
// for nothing; nor does a removal by name alone, which stays where it was
// kept.
func (c SecretChange) Taken(seal uint64) SecretChange {
	out := c.Synced()
	for i := range out.Items {
		out.Items[i].Marks = slices.DeleteFunc(slices.Clone(out.Items[i].Marks), func(m ChangeMark) bool {
			return m.K == 0 || m.K > seal || m.N == 0 || m.N > MostMarkN
		})
	}
	return out.Tidy()
}

// Synced is c without what is kept on this computer alone: the items that
// name no record, and the removals by name alone. What goes to the others.
func (c SecretChange) Synced() SecretChange {
	return SecretChange{
		Removed: slices.DeleteFunc(slices.Clone(c.Removed), func(r ChangeRemoved) bool { return r.Device == "" }),
		Items:   slices.DeleteFunc(slices.Clone(c.Items), func(it ChangeItem) bool { return !ValidID(it.ID) }),
	}
}

// Empty reports whether c holds nothing.
func (c SecretChange) Empty() bool { return len(c.Removed) == 0 && len(c.Items) == 0 }

// Tidy is c in its one order: the removals by Key and the items by ID, each
// once, the marks and Also of each item once and in order, of removals c
// holds. An item that no open removal could read is dropped: unlike a join,
// that loses what the item held, so it is done to a copy about to be kept,
// not between copies being put together.
func (c SecretChange) Tidy() SecretChange {
	c = JoinChange(c, SecretChange{})
	open := c.Open()
	c.Items = slices.DeleteFunc(c.Items, func(it ChangeItem) bool {
		return !slices.ContainsFunc(open, func(r ChangeRemoved) bool { return r.In(it) })
	})
	if len(c.Items) == 0 {
		c.Items = nil
	}
	return c
}

// JoinChange is a and b put together: every removal and every item of either,
// each item with the tick that stands. It drops nothing a later copy could
// change the meaning of, so copies put together in any order and any grouping
// come to one. Of two ticks the one changed more often
// stands; of two changed as often, the one that takes it back, as that is the
// safe side; of two ticks alike, both together.
func JoinChange(a, b SecretChange) SecretChange {
	rm := map[string]ChangeRemoved{}
	for _, r := range slices.Concat(a.Removed, b.Removed) {
		if was, ok := rm[r.Key()]; ok {
			r = joinRemoved(was, r)
		}
		rm[r.Key()] = r
	}
	var out SecretChange
	for _, k := range slices.Sorted(maps.Keys(rm)) {
		out.Removed = append(out.Removed, rm[k])
	}
	items := map[string]ChangeItem{}
	for _, it := range slices.Concat(a.Items, b.Items) {
		if was, ok := items[it.ID]; ok {
			it = joinItem(was, it)
		}
		items[it.ID] = it
	}
	for _, id := range slices.Sorted(maps.Keys(items)) {
		out.Items = append(out.Items, tidyItem(items[id], rm))
	}
	return out
}

// joinRemoved is two copies of one removal together: the newest key either
// says it held, the first time, and the name first in order.
func joinRemoved(a, b ChangeRemoved) ChangeRemoved {
	out := a
	out.Epoch = max(a.Epoch, b.Epoch)
	if a.At == 0 || b.At != 0 && b.At < a.At {
		out.At = b.At
	}
	if a.Name == "" || b.Name != "" && b.Name < a.Name {
		out.Name = b.Name
	}
	return out
}

// joinItem is two copies of one item together: of two marks for one removal,
// the later stands (ChangeMark.later); of two as late, the one that takes it
// back, as that is the safe side; of two ticks alike, both together.
func joinItem(a, b ChangeItem) ChangeItem {
	out := ChangeItem{ID: a.ID, Epoch: a.Epoch, Also: slices.Concat(a.Also, b.Also), At: max(a.At, b.At)}
	if out.Epoch == 0 || b.Epoch != 0 && b.Epoch < out.Epoch {
		out.Epoch = b.Epoch
	}
	out.Marks = slices.Clone(a.Marks)
	for _, m := range b.Marks {
		j := slices.IndexFunc(out.Marks, func(o ChangeMark) bool { return o.Removal == m.Removal })
		if j < 0 {
			out.Marks = append(out.Marks, m)
			continue
		}
		o := out.Marks[j]
		switch d := m.later(o); {
		case d != 0:
			if d > 0 {
				out.Marks[j] = m
			}
		case o.Ticked && m.Ticked:
			out.Marks[j] = ChangeMark{Removal: o.Removal, N: o.N, Ticked: true, Edit: o.Edit && m.Edit, K: max(o.K, m.K)}
		case o.Ticked != m.Ticked:
			out.Marks[j] = ChangeMark{Removal: o.Removal, N: o.N, K: max(o.K, m.K)}
		default:
			out.Marks[j].K = max(o.K, m.K)
		}
	}
	return out
}

// tidyItem is it in its one order, with the removals of rm alone. A mark that
// can't count stays: dropped, it would let an older mark of another copy stand
// in its place on some computers and not on others.
func tidyItem(it ChangeItem, rm map[string]ChangeRemoved) ChangeItem {
	also := slices.Compact(slices.Sorted(slices.Values(it.Also)))
	it.Also = slices.DeleteFunc(also, func(k string) bool { _, ok := rm[k]; return !ok })
	if len(it.Also) == 0 {
		it.Also = nil
	}
	it.Marks = slices.DeleteFunc(slices.Clone(it.Marks), func(m ChangeMark) bool {
		_, ok := rm[m.Removal]
		return !ok || m.N > MostMarkN
	})
	for i := range it.Marks {
		if !it.Marks[i].Ticked {
			it.Marks[i].Edit = false
		}
	}
	slices.SortFunc(it.Marks, func(x, y ChangeMark) int { return strings.Compare(x.Removal, y.Removal) })
	if len(it.Marks) == 0 {
		it.Marks = nil
	}
	return it
}

// IsChange reports whether v is a version of the list.
func (v SecretVersion) IsChange() bool { return v.Change != nil }

// checkChange reports whether v, a version of the list, is well formed.
func (v SecretVersion) checkChange() error {
	bad := func(why string) error { return fmt.Errorf("%w: %s", ErrMalformed, why) }
	if v.Item != nil || v.Gone || v.GoneAt != 0 || v.Joined || v.Into != "" || v.N != 0 || len(v.History) > 0 || len(v.Line) > 0 {
		return bad("list")
	}
	c := v.Change
	if len(c.Removed) > MostChangeRemoved || len(c.Items) > MostChangeItems {
		return bad("too many")
	}
	for _, r := range c.Removed {
		if !ValidID(r.Device) || len(r.Name) > mostSecretFrom ||
			!utf8.ValidString(r.Name) || r.At < 0 {
			return bad("computer removed")
		}
	}
	for _, it := range c.Items {
		if !ValidID(it.ID) || it.At < 0 {
			return bad("item")
		}
		for _, m := range it.Marks {
			if m.N == 0 || m.N > MostMarkN {
				return bad("tick")
			}
		}
	}
	return nil
}

// NewChangeVersion is the version of the list c, made by the kakel by, called
// from, at at: its ID is made of what it holds, so two kakels that come to the
// same list make one version.
func NewChangeVersion(c SecretChange, by, from string, at int64) SecretVersion {
	c = c.Synced().Tidy()
	return SecretVersion{V: madeID("change-list-version", changeBytes(c)), By: by, From: from, At: max(at, 1), Change: &c}
}

// SameChange reports whether two versions hold the same list.
func SameChange(a, b SecretVersion) bool {
	if a.Change == nil || b.Change == nil {
		return a.Change == b.Change
	}
	return a.Change.Same(*b.Change)
}

// Same reports whether c and d hold the same.
func (c SecretChange) Same(d SecretChange) bool { return changeBytes(c) == changeBytes(d) }

// changeBytes are c's bytes, to compare.
func changeBytes(c SecretChange) string {
	b, err := c.MarshalJSON()
	if err != nil {
		return fmt.Sprintf("bad %v", err)
	}
	return string(b)
}

// changeWire is the record as JSON: the removals, the sets that the items
// name, and the items, both packed, so the most items fit one record with
// their ticks, and that record a hub. A set is its length and its numbers,
// each a uvarint: for marks, for each, the removal's index, N, its bits and K
// in turn; for Also, the removals' indexes. Items alike in their ticks name
// one set.
//
// The items are their count, the quarter hour the earliest was ticked off
// in, then the parts items share: their kinds, each its bits, Epoch and the
// sets it names. Then each item's kind, the IDs' bytes, and last, for the
// items of a kind that has one, when each was ticked off, in quarter hours
// after the earliest. So an item costs its ID and a byte, and two or three
// more where Edit ticked it.
type changeWire struct {
	Removed []ChangeRemoved `json:"removed,omitempty"`
	Sets    []byte          `json:"sets,omitempty"`
	Items   []byte          `json:"items,omitempty"`
}

// The bits of an item, packed, and of a mark.
const (
	itemShort = 1 << iota
	itemMarks
	itemAlso
	itemAt
	itemBits = itemShort | itemMarks | itemAlso | itemAt

	markTicked = 1
	markEdit   = 2
)

// atStep is how finely when an item was ticked off is kept, in seconds: a
// quarter hour, which every time zone is a whole number of, so the day it
// says is right.
const atStep = 15 * 60

// itemKind is the part of an item that items alike share.
type itemKind struct {
	flags       byte
	epoch       uint64
	marks, also uint64
}

// MarshalJSON writes c in its one order, packed (changeWire).
func (c SecretChange) MarshalJSON() ([]byte, error) {
	c = c.Tidy()
	w := changeWire{Removed: c.Removed}
	index := map[string]uint64{}
	for i, r := range c.Removed {
		index[r.Key()] = uint64(i)
	}
	sets := map[string]uint64{}
	set := func(s []uint64) uint64 {
		var b []byte
		b = binary.AppendUvarint(b, uint64(len(s)))
		for _, v := range s {
			b = binary.AppendUvarint(b, v)
		}
		if i, ok := sets[string(b)]; ok {
			return i
		}
		i := uint64(len(sets))
		sets[string(b)] = i
		w.Sets = append(w.Sets, b...)
		return i
	}
	if len(c.Items) == 0 {
		return jsonv2.Marshal(w)
	}
	base := int64(0)
	for _, it := range c.Items {
		if q := max(it.At, 0) / atStep; q > 0 && (base == 0 || q < base) {
			base = q
		}
	}
	var kindsOut, which, ids, ats []byte
	kinds := map[itemKind]uint64{}
	for _, it := range c.Items {
		id, err := hexBytes(it.ID)
		if err != nil {
			return nil, err
		}
		k := itemKind{epoch: it.Epoch}
		if len(id) < idLen {
			k.flags |= itemShort
		}
		if len(it.Marks) > 0 {
			k.flags |= itemMarks
			var s []uint64
			for _, m := range it.Marks {
				bits := uint64(0)
				if m.Ticked {
					bits |= markTicked
				}
				if m.Edit {
					bits |= markEdit
				}
				s = append(s, index[m.Removal], m.N, bits, m.K)
			}
			k.marks = set(s)
		}
		if len(it.Also) > 0 {
			k.flags |= itemAlso
			var s []uint64
			for _, r := range it.Also {
				s = append(s, index[r])
			}
			k.also = set(s)
		}
		q := max(it.At, 0) / atStep
		if q > 0 {
			k.flags |= itemAt
			ats = binary.AppendUvarint(ats, uint64(q-base))
		}
		i, ok := kinds[k]
		if !ok {
			i = uint64(len(kinds))
			kinds[k] = i
			kindsOut = append(kindsOut, k.flags)
			kindsOut = binary.AppendUvarint(kindsOut, k.epoch)
			if k.flags&itemMarks != 0 {
				kindsOut = binary.AppendUvarint(kindsOut, k.marks)
			}
			if k.flags&itemAlso != 0 {
				kindsOut = binary.AppendUvarint(kindsOut, k.also)
			}
		}
		which = binary.AppendUvarint(which, i)
		ids = append(ids, id...)
	}
	w.Items = binary.AppendUvarint(w.Items, uint64(len(c.Items)))
	w.Items = binary.AppendUvarint(w.Items, uint64(base))
	w.Items = binary.AppendUvarint(w.Items, uint64(len(kinds)))
	w.Items = slices.Concat(w.Items, kindsOut, which, ids, ats)
	return jsonv2.Marshal(w)
}

// UnmarshalJSON reads what MarshalJSON writes.
func (c *SecretChange) UnmarshalJSON(b []byte) error {
	var w changeWire
	if err := jsonv2.Unmarshal(b, &w, jsonv2.RejectUnknownMembers(true)); err != nil {
		return err
	}
	bad := func(why string) error {
		return fmt.Errorf("%w: the list of what removed computers could read: %s", ErrMalformed, why)
	}
	if len(w.Removed) > MostChangeRemoved {
		return bad("too many")
	}
	var sets [][]uint64
	for q := w.Sets; len(q) > 0; {
		if len(sets) >= 2*MostChangeItems {
			return bad("too many sets")
		}
		n, k := binary.Uvarint(q)
		if k <= 0 || n > 4*MostChangeRemoved {
			return bad("set")
		}
		q = q[k:]
		set := make([]uint64, 0, n)
		for range n {
			v, k := binary.Uvarint(q)
			if k <= 0 {
				return bad("set")
			}
			q = q[k:]
			set = append(set, v)
		}
		sets = append(sets, set)
	}
	key := func(i uint64) (string, bool) {
		if i >= uint64(len(w.Removed)) {
			return "", false
		}
		return w.Removed[i].Key(), true
	}
	out := SecretChange{Removed: w.Removed}
	p := w.Items
	if len(p) == 0 {
		*c = out
		return nil
	}
	errShort := errors.New("short")
	uv := func() (uint64, error) {
		v, n := binary.Uvarint(p)
		if n <= 0 {
			return 0, errShort
		}
		p = p[n:]
		return v, nil
	}
	n, err := uv()
	if err != nil || n == 0 || n > MostChangeItems {
		return bad("too many items")
	}
	base, err := uv()
	if err != nil || base > 1<<62/atStep {
		return bad("items")
	}
	nk, err := uv()
	if err != nil || nk == 0 || nk > n {
		return bad("items")
	}
	kinds := make([]itemKind, 0, nk)
	for range nk {
		if len(p) == 0 {
			return bad("item")
		}
		k := itemKind{flags: p[0]}
		p = p[1:]
		if k.flags&^itemBits != 0 {
			return bad("item")
		}
		if k.epoch, err = uv(); err != nil {
			return bad("item")
		}
		if k.flags&itemMarks != 0 {
			if k.marks, err = uv(); err != nil || k.marks >= uint64(len(sets)) || len(sets[k.marks])%4 != 0 {
				return bad("marks")
			}
		}
		if k.flags&itemAlso != 0 {
			if k.also, err = uv(); err != nil || k.also >= uint64(len(sets)) {
				return bad("also")
			}
		}
		kinds = append(kinds, k)
	}
	shared := make([]itemKind, 0, n)
	for range n {
		i, err := uv()
		if err != nil || i >= nk {
			return bad("item")
		}
		shared = append(shared, kinds[i])
	}
	for _, r := range shared {
		size := idLen
		if r.flags&itemShort != 0 {
			size = idLen / 2
		}
		if len(p) < size {
			return bad("item")
		}
		it := ChangeItem{ID: fmt.Sprintf("%x", p[:size]), Epoch: r.epoch}
		p = p[size:]
		if r.flags&itemMarks != 0 {
			s := sets[r.marks]
			for j := 0; j < len(s); j += 4 {
				k, ok := key(s[j])
				if !ok {
					return bad("marks")
				}
				it.Marks = append(it.Marks, ChangeMark{Removal: k, N: s[j+1], Ticked: s[j+2]&markTicked != 0, Edit: s[j+2]&markEdit != 0, K: s[j+3]})
			}
		}
		if r.flags&itemAlso != 0 {
			for _, j := range sets[r.also] {
				k, ok := key(j)
				if !ok {
					return bad("also")
				}
				it.Also = append(it.Also, k)
			}
		}
		out.Items = append(out.Items, it)
	}
	for i, r := range shared {
		if r.flags&itemAt == 0 {
			continue
		}
		at, err := uv()
		if err != nil || at > 1<<62/atStep-base-1 {
			return bad("item")
		}
		out.Items[i].At = int64(base+at) * atStep
	}
	if len(p) > 0 {
		return bad("more than its items")
	}
	*c = out
	return nil
}

// hexBytes are the bytes of the ID id: a record's, or an item's in the vault.
func hexBytes(id string) ([]byte, error) {
	if len(id) != 2*idLen && len(id) != idLen {
		return nil, fmt.Errorf("%w: item %q", ErrMalformed, id)
	}
	out := make([]byte, len(id)/2)
	for i := range out {
		hi, lo := unhex(id[2*i]), unhex(id[2*i+1])
		if hi < 0 || lo < 0 {
			return nil, fmt.Errorf("%w: item %q", ErrMalformed, id)
		}
		out[i] = byte(hi<<4 | lo)
	}
	return out, nil
}

func unhex(c byte) int {
	switch {
	case '0' <= c && c <= '9':
		return int(c - '0')
	case 'a' <= c && c <= 'f':
		return int(c-'a') + 10
	}
	return -1
}

// ByWhen are rs in the order they were removed, those removed at once, as by
// a recovery, by name.
func ByWhen(rs []ChangeRemoved) []ChangeRemoved {
	return slices.SortedStableFunc(slices.Values(rs), func(x, y ChangeRemoved) int {
		return cmp.Or(cmp.Compare(x.At, y.At), strings.Compare(x.Name, y.Name), strings.Compare(x.Key(), y.Key()))
	})
}
