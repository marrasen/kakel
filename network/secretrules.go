package network

import (
	"cmp"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"slices"
	"strings"
	"time"
)

// The rules of review/secrets-versions.md, rows 1 to 18: what a kakel that
// holds one version of a synced item does with another that comes. Every kakel
// that has the same versions decides the same, and nothing is ever dropped: two
// that differ are both kept.

// SecretsKeptGone is how long a removed item stays in Recently deleted before
// only a marker is left.
const SecretsKeptGone = 30 * 24 * time.Hour

// SplitSecret is an item of its own that settling made: of two versions made
// apart, the one that didn't stay. ID is its record's, made from what it says
// (ownItem).
type SplitSecret struct {
	ID      string
	Version SecretVersion
	// Was is the version as it was, before it was named after its computer:
	// the record it was split from keeps its item as an earlier value (#517).
	Was SecretVersion
}

// SplitEarlier is the earlier value that the record a split was made of
// keeps of it: the other's item, as made on its computer, so that its History
// holds both changes made apart. Its ID is made from the record's, the
// version's and what its item says, so every kakel makes the same, and two
// with one version ID and other content (row 17) make two.
func SplitEarlier(record string, sp SplitSecret) (SecretEarlier, bool) {
	if sp.Was.Item == nil || !ValidID(sp.Was.V) {
		return SecretEarlier{}, false
	}
	it := *sp.Was.Item
	it.Logins = slices.Clone(it.Logins)
	return SecretEarlier{ID: EarlierID("apart", record, sp.Was.V, contentOf(sp.Was)), At: sp.Was.At, By: sp.Was.By, From: sp.Was.From, Item: &it}, true
}

// SettleSecret settles the record id: held is the version held, nil for none,
// and came those that came, also one made here from an edit in the vault file.
// It returns the version the record ends at, and the items of their own that
// were made of the others. With nothing held and nothing come it returns nil.
//
// The held one is settled with the others, all in one order: the earliest
// first, by when each was made, then by ID, then by all it says. So the same
// versions give the same, whichever of them a kakel holds and in whatever
// order they came.
func SettleSecret(id string, held *SecretVersion, came []SecretVersion) (*SecretVersion, []SplitSecret) {
	all := slices.Clone(came)
	if held != nil {
		all = append(all, *held)
	}
	slices.SortFunc(all, func(a, b SecretVersion) int {
		return cmp.Or(cmp.Compare(a.At, b.At), strings.Compare(a.V, b.V), strings.Compare(hashOf(a), hashOf(b)))
	})
	var cur *SecretVersion
	var splits []SplitSecret
	for _, v := range all {
		if cur == nil {
			c := v
			cur = &c
			continue
		}
		next, split := settleTwo(id, *cur, v)
		cur = &next
		if split != nil {
			splits = append(splits, *split)
		}
	}
	return cur, splits
}

// settleTwo settles two versions of the record id. It gives the same for a and
// b as for b and a.
func settleTwo(id string, a, b SecretVersion) (SecretVersion, *SplitSecret) {
	if a.V > b.V || a.V == b.V && hashOf(a) > hashOf(b) {
		a, b = b, a
	}
	same := SameSecret(a, b)
	switch {
	case a.V == b.V && same:
		// One version. A line that differs is somebody's doing: both are kept,
		// and so are the fields this kakel doesn't know of both.
		v := later(a, b)
		v.Line = joinLines(nil, a.Line, b.Line)
		v.Unknown = joinUnknown(a, b)
		return v, nil
	case a.V == b.V:
		// Two with one ID and other content: one is forged. Both are kept.
		return apartTwo(id, a, b, hashOf(a), hashOf(b))
	case b.On(a.V) && !a.On(b.V):
		return b, nil
	case a.On(b.V) && !b.On(a.V):
		return a, nil
	case same:
		v := later(a, b)
		v.V = madeID("same", a.V, b.V)
		v.Line = joinLines([]string{a.V, b.V}, a.Line, b.Line)
		v.Unknown = joinUnknown(a, b)
		v.GoneAt = max(a.GoneAt, b.GoneAt)
		if !v.Gone {
			v.GoneAt = 0
		}
		return v, nil
	}
	return apartTwo(id, a, b, a.V, b.V)
}

// apartTwo settles a and b, made apart with other content: one stays, and the
// other becomes an item of its own, unless there is nothing in it to keep. ka
// and kb name them in the ID of the one that stays.
func apartTwo(id string, a, b SecretVersion, ka, kb string) (SecretVersion, *SplitSecret) {
	var stay, other SecretVersion
	switch {
	case a.Gone != b.Gone:
		// A removal made apart from an edit: the item stays, or comes back.
		stay, other = a, b
		if a.Gone {
			stay, other = b, a
		}
	case a.Marker() != b.Marker():
		// Of two removals, the one with the item in it.
		stay, other = a, b
		if a.Marker() {
			stay, other = b, a
		}
	case laterOf(a, b):
		stay, other = a, b
	default:
		stay, other = b, a
	}
	out := stay
	out.V = madeID("stay", ka, kb)
	out.Line = joinLines([]string{a.V, b.V}, a.Line, b.Line)
	out.Unknown = joinUnknown(a, b)
	if other.Item == nil || stay.Item != nil && sameItem(*stay.Item, *other.Item) {
		// Nothing in the other that the one that stays doesn't have.
		return out, nil
	}
	split := ownItem(id, other, other.From)
	return out, &split
}

// ownItem is v, a version of the record id, kept as an item of its own and
// named after the computer called from: of two made apart, the one that didn't
// stay. The record's ID is made from id and what the item says, so two kakels
// that keep the same come to one record, whichever way they settled. Its
// version's ID is made from that and v's, so an old copy of it is known as old.
func ownItem(id string, v SecretVersion, from string) SplitSecret {
	it := *v.Item
	it.Logins = slices.Clone(it.Logins)
	if from == "" {
		from = "kakel " + v.By[:min(len(v.By), 8)]
	}
	it.Name = SecretNamedAfter(it.Name, from)
	split := v
	split.Item = &it
	sid := madeID("split", id, contentOf(split))
	split.V = madeID("split-version", sid, v.V)
	split.Line = joinLines([]string{v.V}, v.Line)
	return SplitSecret{ID: sid, Version: split, Was: v}
}

// LeftSecret is v, a version of the record id, kept as an item of its own: one
// that a kakel removed from the network wrote, and that nothing here shows it
// wrote while it was still in (review/secrets-versions.md, row 28). from is
// what that kakel was called. false says that there is nothing in it to keep:
// it is a marker.
func LeftSecret(id string, v SecretVersion, from string) (SplitSecret, bool) {
	if v.Item == nil {
		return SplitSecret{}, false
	}
	return ownItem(id, v, from), true
}

// contentOf is what v says, as SameSecret compares it, in bytes.
func contentOf(v SecretVersion) string {
	c := struct {
		Gone bool        `json:"gone"`
		Item *SecretItem `json:"item"`
	}{Gone: v.Gone}
	if v.Item != nil {
		it := *v.Item
		it.Made, it.Changed = 0, 0
		c.Item = &it
	}
	raw, err := jsonv2.Marshal(c, jsonv2.Deterministic(true))
	if err != nil {
		return ""
	}
	return string(raw)
}

// joinUnknown is the fields this kakel doesn't know of a and b, as one: those
// of either. Where both have a field, with two values, it is the later one's,
// but for two lists: then it is every member of either, each once, in the order
// of their bytes. A newer kakel keeps what must be joined, as the earlier values
// of #517, in such a list, and no kakel needs to know the field to join it
// (review/secrets-versions.md, "Fields a kakel doesn't know").
func joinUnknown(a, b SecretVersion) jsontext.Value {
	if !laterOf(a, b) {
		a, b = b, a
	}
	fa, fb := fieldsOf(a.Unknown), fieldsOf(b.Unknown)
	switch {
	case fb == nil:
		return slices.Clone(a.Unknown)
	case fa == nil && len(a.Unknown) > 0:
		// The later one's can't be read as fields: it is kept as it is.
		return slices.Clone(a.Unknown)
	}
	out := map[string]jsontext.Value{}
	for k, v := range fb {
		out[k] = v
	}
	for k, v := range fa {
		if w, ok := out[k]; ok && v.Kind() == '[' && w.Kind() == '[' {
			out[k] = unionOf(v, w)
			continue
		}
		out[k] = v
	}
	raw, err := jsonv2.Marshal(out, jsonv2.Deterministic(true))
	if err != nil {
		return slices.Clone(a.Unknown)
	}
	return raw
}

// fieldsOf is the object raw by its fields: nil for none, or for one that
// isn't an object.
func fieldsOf(raw jsontext.Value) map[string]jsontext.Value {
	if len(raw) == 0 {
		return nil
	}
	var out map[string]jsontext.Value
	if jsonv2.Unmarshal(raw, &out) != nil || len(out) == 0 {
		return nil
	}
	return out
}

// unionOf is every member of the lists a and b, each once, in the order of
// their bytes.
func unionOf(a, b jsontext.Value) jsontext.Value {
	var la, lb []jsontext.Value
	if jsonv2.Unmarshal(a, &la) != nil || jsonv2.Unmarshal(b, &lb) != nil {
		return a
	}
	seen := map[string]bool{}
	out := []jsontext.Value{}
	for _, v := range slices.Concat(la, lb) {
		c := slices.Clone(v)
		if c.Canonicalize() != nil {
			return a
		}
		if !seen[string(c)] {
			seen[string(c)] = true
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(x, y jsontext.Value) int { return strings.Compare(string(x), string(y)) })
	raw, err := jsonv2.Marshal(out)
	if err != nil {
		return a
	}
	return raw
}

// later is the one of a and b made later, by its time, then by its ID, then
// by all it says.
func later(a, b SecretVersion) SecretVersion {
	if laterOf(a, b) {
		return a
	}
	return b
}

// laterOf reports whether a is the later of a and b, as later says.
func laterOf(a, b SecretVersion) bool {
	if a.At != b.At {
		return a.At > b.At
	}
	if a.V != b.V {
		return a.V > b.V
	}
	return hashOf(a) > hashOf(b)
}

// hashOf names v by all it says, for two with one ID.
func hashOf(v SecretVersion) string {
	raw, err := jsonv2.Marshal(v)
	if err != nil {
		return ""
	}
	return madeID("hash", string(raw))
}

// joinLines is first, then the lines interleaved, each ID once, the first
// MostSecretLine.
func joinLines(first []string, lines ...[]string) []string {
	out := make([]string, 0, MostSecretLine)
	seen := map[string]bool{}
	add := func(id string) {
		if !seen[id] && len(out) < MostSecretLine {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, id := range first {
		add(id)
	}
	for i := range MostSecretLine {
		for _, l := range lines {
			if i < len(l) {
				add(l[i])
			}
		}
	}
	return out
}

// SecretOn is a new version on v, made by the kakel by, named from, at: its
// line has v and v's line.
func SecretOn(v SecretVersion, by, from string, at int64) SecretVersion {
	next := v
	next.V = NewSecretID()
	next.Line = joinLines([]string{v.V}, v.Line)
	next.By, next.From, next.At = by, from, max(at, v.At+1)
	return next
}

// SecretJoined is the version on v that says its item was joined with another
// the same, of the record into: two copies of one SSH key with one
// passphrase, made one (secrets.Vault.JoinSameKeys). It is gone with nothing
// of the item, as a marker, and isn't in Recently deleted: what it held lives
// on in into. Its ID is made from v's and into, so two kakels that join on the
// same version make one, as each keeps the lowest record, and a change made
// apart from it is kept, as from a removal (rows 8, 9).
func SecretJoined(v SecretVersion, into, by, from string, at int64) SecretVersion {
	j := SecretOn(v, by, from, at)
	j.V = madeID("joined", v.V, into)
	j.Gone, j.GoneAt, j.Joined, j.Into, j.Item = true, 0, true, into, nil
	return j
}

// SecretMarker is the marker that a removal turns into after SecretsKeptGone:
// gone, with nothing of the item. Its ID is made from the removal's, so two
// kakels that make it make one.
func SecretMarker(gone SecretVersion) SecretVersion {
	m := gone
	m.Item = nil
	m.V = madeID("marker", gone.V)
	m.Line = joinLines([]string{gone.V}, gone.Line)
	return m
}
