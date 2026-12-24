package network

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// The list of what removed computers could read (#474, #577). When a computer
// that could open the synced secrets is removed, each that syncs them keeps the
// same list of the items it could read, for the user to change and tick off.
// It is one record of kind secret, at the ID SecretChangeID makes of the
// network, sealed with the secrets key like the items: a computer removed since
// can't open what is written after its key was replaced. It holds the IDs of
// the records alone, the removed computers, and the ticks: never a secret's
// name nor its value.
//
// Copies made apart are joined (JoinChange), never chosen between: a tick made
// on one computer is never lost to a copy of another, and a list that ended
// never comes back with an old copy.

// MostChangeItems is the most items a list holds.
const MostChangeItems = MostSecrets

// SecretChangeID is the ID of the record of the list, in network.
func SecretChangeID(network string) string { return madeID("change-list", network) }

// SecretChange is what the record holds: the list open now, and the lists that
// ended, by ID, which no copy brings back. Past are the computers removed that
// were on a list that ended (ChangeRemoved.Key): a list begun of one of them on
// a computer that was away, as it hears of the removal only now, isn't one.
type SecretChange struct {
	Ended []string    `json:"ended,omitempty"`
	Past  []string    `json:"past,omitempty"`
	List  *ChangeList `json:"list,omitempty"`
}

// End ends the list: no copy of it comes back, nor a list of the computers on
// it.
func (c *SecretChange) End() {
	if c.List == nil {
		return
	}
	for _, r := range c.List.Removed {
		c.Past = append(c.Past, r.Key())
	}
	c.Ended = append(c.Ended, c.List.ID)
	c.List = nil
	*c = c.Tidy()
}

// ChangeList is the list: of the removals Removed, the records Items, by ID,
// and the ticks on them.
type ChangeList struct {
	ID      string          `json:"id"`
	Removed []ChangeRemoved `json:"removed"`
	Items   []string        `json:"items,omitempty"`
	Ticks   []ChangeTick    `json:"ticks,omitempty"`
}

// ChangeRemoved is a computer removed: its device ID, its name, and when, in
// Unix milliseconds. A list kept on one computer before lists were synced
// names its computers by name alone, and has no Device. Filled says the items
// it could read are on the list.
type ChangeRemoved struct {
	Device string `json:"device,omitempty"`
	Name   string `json:"name"`
	At     int64  `json:"at"`
	Filled bool   `json:"filled,omitempty"`
}

// Key tells removals apart.
func (r ChangeRemoved) Key() string {
	if r.Device != "" {
		return r.Device
	}
	return "name:" + r.Name
}

// ChangeTick is the tick on the item Item: N counts its changes, and the one
// with the highest N stands. Ticked says it is ticked off, Edit that a change
// with Edit did it, rather than the user's hand, At when, in Unix milliseconds,
// and Round how many removals the list had then: a tick by Edit counts only
// while no computer was removed since, as one removed later could read the new
// value too.
type ChangeTick struct {
	Item   string `json:"i"`
	N      int    `json:"n"`
	Ticked bool   `json:"t,omitempty"`
	Edit   bool   `json:"e,omitempty"`
	At     int64  `json:"at,omitzero"`
	Round  int    `json:"r,omitempty"`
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
	if len(c.Ended) > MostChangeItems {
		return bad("lists ended")
	}
	for _, id := range c.Ended {
		if !ValidID(id) {
			return bad("list ended")
		}
	}
	if len(c.Past) > MostChangeItems {
		return bad("computers removed before")
	}
	for _, k := range c.Past {
		if k == "" || len(k) > mostSecretFrom+8 || !utf8.ValidString(k) {
			return bad("computer removed before")
		}
	}
	l := c.List
	if l == nil {
		return nil
	}
	switch {
	case !ValidID(l.ID):
		return bad("list ID")
	case len(l.Removed) == 0 || len(l.Removed) > MostChangeItems:
		return bad("computers removed")
	case len(l.Items) > MostChangeItems || len(l.Ticks) > MostChangeItems:
		return bad("items")
	}
	for _, r := range l.Removed {
		if r.Device != "" && !ValidID(r.Device) || r.Name == "" && r.Device == "" || len(r.Name) > mostSecretFrom || !utf8.ValidString(r.Name) || r.At < 0 {
			return bad("computer removed")
		}
	}
	for _, id := range l.Items {
		if !ValidID(id) {
			return bad("item")
		}
	}
	for _, t := range l.Ticks {
		if !ValidID(t.Item) || t.N < 0 || t.At < 0 || t.Round < 0 {
			return bad("tick")
		}
	}
	return nil
}

// NewChangeVersion is the version of the list c, made by the kakel by, called
// from, at at: its ID is made of what it holds, so two kakels that come to the
// same list make one version.
func NewChangeVersion(c SecretChange, by, from string, at int64) SecretVersion {
	c = c.Tidy()
	return SecretVersion{V: madeID("change-list-version", changeBytes(c)), By: by, From: from, At: max(at, 1), Change: &c}
}

// SameChange reports whether two versions hold the same list.
func SameChange(a, b SecretVersion) bool {
	if a.Change == nil || b.Change == nil {
		return a.Change == b.Change
	}
	return changeBytes(a.Change.Tidy()) == changeBytes(b.Change.Tidy())
}

// changeBytes are c's bytes, to compare.
func changeBytes(c SecretChange) string {
	var b strings.Builder
	for _, id := range c.Ended {
		b.WriteString("e" + id)
	}
	for _, k := range c.Past {
		fmt.Fprintf(&b, "p%q", k)
	}
	if l := c.List; l != nil {
		b.WriteString("l" + l.ID)
		for _, r := range l.Removed {
			fmt.Fprintf(&b, "r%q,%q,%d,%v", r.Device, r.Name, r.At, r.Filled)
		}
		for _, id := range l.Items {
			b.WriteString("i" + id)
		}
		for _, t := range l.Ticks {
			fmt.Fprintf(&b, "t%s,%d,%v,%v,%d,%d", t.Item, t.N, t.Ticked, t.Edit, t.At, t.Round)
		}
	}
	return b.String()
}

// Tidy is c in its one order: each list ended once, sorted, the removals by
// when, the items and the ticks by ID, one tick an item. A list that ended is
// none.
func (c SecretChange) Tidy() SecretChange {
	out := SecretChange{Ended: slices.Compact(slices.Sorted(slices.Values(c.Ended))),
		Past: slices.Compact(slices.Sorted(slices.Values(c.Past)))}
	if c.List != nil && !slices.Contains(out.Ended, c.List.ID) {
		l := joinList(*c.List, ChangeList{ID: c.List.ID})
		// A computer on a list that ended isn't on another.
		l.Removed = slices.DeleteFunc(l.Removed, func(r ChangeRemoved) bool { return slices.Contains(out.Past, r.Key()) })
		if len(l.Removed) == 0 {
			out.Ended = slices.Compact(slices.Sorted(slices.Values(append(out.Ended, l.ID))))
		} else {
			out.List = &l
		}
	}
	return out
}

// JoinChange is a and b joined: every list that ended in either, and the list
// open in both, as one. Two lists begun apart, as two computers each removed
// one, become one, of the lower ID; the other is noted as ended. The tick of
// an item that stands is the one changed most often, and of two changed as
// often, the one ticked off: no tick is lost to a copy that hadn't seen it.
func JoinChange(a, b SecretChange) SecretChange {
	out := SecretChange{Ended: slices.Concat(a.Ended, b.Ended), Past: slices.Concat(a.Past, b.Past)}
	var open []ChangeList
	for _, l := range []*ChangeList{a.List, b.List} {
		if l != nil && !slices.Contains(out.Ended, l.ID) {
			open = append(open, *l)
		}
	}
	switch len(open) {
	case 1:
		out.List = &open[0]
	case 2:
		if open[0].ID != open[1].ID {
			// The higher ends as it is joined into the lower.
			lo, hi := open[0].ID, open[1].ID
			if hi < lo {
				lo, hi = hi, lo
			}
			out.Ended = append(out.Ended, hi)
			open[0].ID = lo
		}
		l := joinList(open[0], open[1])
		out.List = &l
	}
	return out.Tidy()
}

// joinList is a and b as one list, of a's ID.
func joinList(a, b ChangeList) ChangeList {
	out := ChangeList{ID: a.ID}
	byKey := map[string]int{}
	for _, r := range slices.Concat(a.Removed, b.Removed) {
		if i, ok := byKey[r.Key()]; ok {
			was := &out.Removed[i]
			was.At = min(was.At, r.At)
			was.Filled = was.Filled || r.Filled
			was.Name = cmp.Or(was.Name, r.Name)
			continue
		}
		byKey[r.Key()] = len(out.Removed)
		out.Removed = append(out.Removed, r)
	}
	slices.SortStableFunc(out.Removed, func(x, y ChangeRemoved) int {
		return cmp.Or(cmp.Compare(x.At, y.At), strings.Compare(x.Key(), y.Key()))
	})
	out.Items = slices.Compact(slices.Sorted(slices.Values(slices.Concat(a.Items, b.Items))))
	ticks := map[string]ChangeTick{}
	for _, t := range slices.Concat(a.Ticks, b.Ticks) {
		if was, ok := ticks[t.Item]; !ok || tickOver(t, was) {
			ticks[t.Item] = t
		}
	}
	for _, id := range slices.Sorted(maps.Keys(ticks)) {
		out.Ticks = append(out.Ticks, ticks[id])
	}
	return out
}

// tickOver reports whether the tick t stands over was: changed more often,
// then ticked off over not, by hand over by Edit, then later, then in a later
// round.
func tickOver(t, was ChangeTick) bool {
	if t.N != was.N {
		return t.N > was.N
	}
	if t.Ticked != was.Ticked {
		return t.Ticked
	}
	if t.Edit != was.Edit {
		return !t.Edit
	}
	if t.At != was.At {
		return t.At > was.At
	}
	return t.Round > was.Round
}

// Tick is the tick on the item id that stands, and whether there is one.
func (l *ChangeList) Tick(id string) (ChangeTick, bool) {
	i := slices.IndexFunc(l.Ticks, func(t ChangeTick) bool { return t.Item == id })
	if i < 0 {
		return ChangeTick{}, false
	}
	return l.Ticks[i], true
}

// Ticked reports whether the item id is ticked off now: by hand, or by Edit
// since the last computer was removed.
func (l *ChangeList) Ticked(id string) bool {
	t, ok := l.Tick(id)
	return ok && t.Ticked && (!t.Edit || t.Round >= len(l.Removed))
}

// SetTick ticks the item id off, or on again where on is false, by Edit where
// edit says so, at at: one change of it past every one this list knows.
func (l *ChangeList) SetTick(id string, on, edit bool, at int64) {
	t, _ := l.Tick(id)
	next := ChangeTick{Item: id, N: t.N + 1, Ticked: on, Edit: edit && on, Round: len(l.Removed)}
	if on {
		next.At = at
	}
	l.Ticks = slices.DeleteFunc(slices.Clone(l.Ticks), func(t ChangeTick) bool { return t.Item == id })
	l.Ticks = append(l.Ticks, next)
	slices.SortFunc(l.Ticks, func(x, y ChangeTick) int { return strings.Compare(x.Item, y.Item) })
}
