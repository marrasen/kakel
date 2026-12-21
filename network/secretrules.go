package network

import (
	"cmp"
	jsonv2 "encoding/json/v2"
	"slices"
	"strings"
	"time"
)

// The rules of review/secrets-versions.md, rows 1 to 18: what a kakel that
// holds one version of a synced item does with another that comes. Every kakel
// that has the same two decides the same, and nothing is ever dropped: two that
// differ are both kept.

// SecretsKeptGone is how long a removed item stays in Recently deleted before
// only a marker is left.
const SecretsKeptGone = 30 * 24 * time.Hour

// SplitSecret is an item of its own that settling made: of two versions made
// apart, the one that didn't stay. ID is its record's, made from the two.
type SplitSecret struct {
	ID      string
	Version SecretVersion
}

// SettleSecret settles the record id: held is the version held, nil for none,
// and came those that came, also one made here from an edit in the vault file.
// It returns the version the record ends at, and the items of their own that
// were made of the others. With nothing held and nothing come it returns nil.
//
// held goes first, and then the others, the earliest first, so the same come
// in any order give the same.
func SettleSecret(id string, held *SecretVersion, came []SecretVersion) (*SecretVersion, []SplitSecret) {
	came = slices.Clone(came)
	slices.SortFunc(came, func(a, b SecretVersion) int {
		return cmp.Or(cmp.Compare(a.At, b.At), strings.Compare(a.V, b.V))
	})
	var cur *SecretVersion
	if held != nil {
		c := *held
		cur = &c
	}
	var splits []SplitSecret
	for _, v := range came {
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
		// One version. A line that differs is somebody's doing: both are kept.
		if slices.Equal(a.Line, b.Line) {
			return later(a, b), nil
		}
		v := later(a, b)
		v.Line = joinLines(nil, a.Line, b.Line)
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
// and kb name them in the IDs made.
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
	if other.Item == nil || stay.Item != nil && sameItem(*stay.Item, *other.Item) {
		// Nothing in the other that the one that stays doesn't have.
		return out, nil
	}
	it := *other.Item
	it.Logins = slices.Clone(it.Logins)
	it.Name = namedAfter(it.Name, other)
	split := other
	split.Item = &it
	split.V = madeID("split-version", ka, kb)
	split.Line = joinLines([]string{other.V}, other.Line)
	return out, &SplitSecret{ID: madeID("split", id, ka, kb), Version: split}
}

// namedAfter is name, named after the computer that made v: "GitHub
// (robin-laptop)".
func namedAfter(name string, v SecretVersion) string {
	from := v.From
	if from == "" {
		from = "kakel " + v.By[:min(len(v.By), 8)]
	}
	if strings.HasSuffix(name, " ("+from+")") {
		return name
	}
	return name + " (" + from + ")"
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
