package network

import (
	"cmp"
	"encoding/hex"
	jsonv2 "encoding/json/v2"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The earlier values of a synced item (#517, review/secret-history.md). The
// item's own record never holds them, so an edit never grows it. They are in
// records of their own, pages: kind secret, sealed as an item is, each a
// version whose Of names the item's record and Page its number, holding a set
// of earlier values and tombstones. A join of two copies is the union, a
// tombstone over the value of its ID, and one set always fills the same pages
// (HistoryPages): so every kakel that has the same copies writes the same.

// Limits of the history.
const (
	// MostHistoryPages is how many pages a network's history may have, and
	// MostHistoryBytes how much they may come to, padded. A value past them
	// stays on its computer.
	MostHistoryPages = 5000
	MostHistoryBytes = 32 << 20
	// mostPageBytes is how much of a page its values may take, as JSON: the
	// rest of the 192 KiB is the version's own fields and the padding.
	mostPageBytes = 176 << 10
	// earlierIDLen is the length of an earlier value's ID, in hex.
	earlierIDLen = 16
)

// SecretEarlier is an earlier value of a synced item, or a tombstone: Gone,
// with the ID of the one forgotten and nothing else of it. One that is Here
// stays on the computer it was replaced on, past the limits of the history:
// its ID, when and where go, and no value, so that Forget History on any
// computer reaches it.
type SecretEarlier struct {
	// ID is its own: random where it was made, or made from what it came
	// of (EarlierID).
	ID string `json:"id"`
	// At is when it was replaced, in Unix milliseconds; By the kakel it was
	// replaced on, where known, and From its name then.
	At   int64  `json:"at,omitzero"`
	By   string `json:"by,omitempty"`
	From string `json:"from,omitempty"`
	// Gone says that it is a tombstone, and Here that the value stays on its
	// computer.
	Gone bool `json:"gone,omitzero"`
	Here bool `json:"here,omitzero"`
	// Item is the item as it was, whole. A tombstone has none.
	Item *SecretItem `json:"item,omitempty"`
	// Changed are the fields the change that replaced it changed, as the
	// kakel that made the change noted them (secrets.Field): none where
	// that isn't known.
	Changed []string `json:"changed,omitempty"`
}

// mostChanged is the most fields an earlier value says changed, and
// mostField the longest name of one.
const mostChanged, mostField = 16, 16

// ValidEarlierID reports whether s is an earlier value's ID: 16 hex digits.
func ValidEarlierID(s string) bool {
	if len(s) != earlierIDLen || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// EarlierID is an earlier value's ID made from parts, the same on every kakel.
func EarlierID(what string, parts ...string) string {
	return madeID("earlier-"+what, parts...)[:earlierIDLen]
}

// SecretPageID is the ID of page n of the history of the record id.
func SecretPageID(id string, n int) string {
	return madeID("history-page", id, strconv.Itoa(n))
}

// Page reports whether v is a page of a history, not a version of an item.
func (v SecretVersion) Page() bool { return v.Of != "" }

// checkPage reports whether v, a page, is well formed: its values and
// tombstones each once, and checked.
func (v SecretVersion) checkPage() error {
	bad := func(why string) error { return fmt.Errorf("%w: %s", ErrMalformed, why) }
	switch {
	case !ValidID(v.Of):
		return bad("page of")
	case v.N < 0 || v.N >= MostHistoryPages:
		return bad("page number")
	case v.Item != nil || v.Gone || v.GoneAt != 0 || len(v.Line) > 0:
		return bad("page")
	}
	seen := map[string]bool{}
	for _, e := range v.History {
		if err := e.Check(); err != nil {
			return err
		}
		if seen[e.ID] {
			return bad("earlier value twice")
		}
		seen[e.ID] = true
	}
	return nil
}

// Check reports whether e is well formed.
func (e SecretEarlier) Check() error {
	bad := func(why string) error { return fmt.Errorf("%w: %s", ErrMalformed, why) }
	switch {
	case !ValidEarlierID(e.ID):
		return bad("earlier value's ID")
	case e.At < 0:
		return bad("earlier value's time")
	case e.By != "" && !ValidID(e.By):
		return bad("earlier value's maker")
	case len(e.From) > mostSecretFrom || !utf8.ValidString(e.From):
		return bad("earlier value's computer")
	case e.Gone && (e.Item != nil || e.By != "" || e.From != "" || e.Here):
		return bad("tombstone")
	case e.Here && e.Item != nil:
		return bad("earlier value both here and sent")
	case !e.Gone && !e.Here && e.Item == nil:
		return bad("earlier value with no item")
	case len(e.Changed) > 0 && e.Item == nil, len(e.Changed) > mostChanged:
		return bad("earlier value's changed fields")
	}
	for _, f := range e.Changed {
		if f == "" || len(f) > mostField || !utf8.ValidString(f) {
			return bad("earlier value's changed field")
		}
	}
	if e.Item != nil {
		return e.Item.Check()
	}
	return nil
}

// Tombstone is the tombstone of the earlier value e: its ID, and when.
func Tombstone(id string, at int64) SecretEarlier {
	return SecretEarlier{ID: id, At: max(at, 0), Gone: true}
}

// StaysHere is e as it goes while its value stays on its computer: its ID,
// when and where, and nothing of the item.
func StaysHere(e SecretEarlier) SecretEarlier {
	return SecretEarlier{ID: e.ID, At: e.At, By: e.By, From: e.From, Here: true}
}

// JoinHistory is the union of sets: every value and tombstone of any, each ID
// once, sorted by time and then ID. A tombstone goes over the value of its ID,
// and of two tombstones the earlier stays; a value goes over one that stays
// on its computer (Here). Of two values with one ID and other content the one
// first by its bytes stays, so every kakel keeps the same (JoinHistoryClashes).
func JoinHistory(sets ...[]SecretEarlier) []SecretEarlier {
	out, _ := JoinHistoryClashes(sets...)
	return out
}

// JoinHistoryClashes is JoinHistory, and how many values it dropped for
// another with the same ID and other content. Values made apart never share
// an ID: one made by an edit has a random one, and one kept of a change made
// apart one made from the record, the version and all it said. So only a
// fault, or a member of the network that forges, makes a clash; such a member
// could as well forget the value. The caller says it, by record.
func JoinHistoryClashes(sets ...[]SecretEarlier) ([]SecretEarlier, int) {
	by := map[string]SecretEarlier{}
	clashes := 0
	rank := func(e SecretEarlier) int {
		switch {
		case e.Gone:
			return 2
		case e.Here:
			return 0
		}
		return 1
	}
	for _, set := range sets {
		for _, e := range set {
			was, ok := by[e.ID]
			if ok {
				rw, re := rank(was), rank(e)
				switch {
				case rw != re:
					if rw > re {
						continue
					}
				case e.Gone:
					if e.At >= was.At {
						continue
					}
				default:
					bw, be := earlierBytes(was), earlierBytes(e)
					if bw == be {
						continue
					}
					if !e.Here {
						clashes++
					}
					if be >= bw {
						continue
					}
				}
			}
			by[e.ID] = e
		}
	}
	out := make([]SecretEarlier, 0, len(by))
	for _, e := range by {
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b SecretEarlier) int { return cmp.Or(cmp.Compare(a.At, b.At), strings.Compare(a.ID, b.ID)) })
	return out, clashes
}

// earlierBytes is e as JSON, the same on every kakel.
func earlierBytes(e SecretEarlier) string {
	raw, err := jsonv2.Marshal(e, jsonv2.Deterministic(true))
	if err != nil {
		return ""
	}
	return string(raw)
}

// earlierSize is how much of a page e takes.
func earlierSize(e SecretEarlier) int { return len(earlierBytes(e)) + 1 }

// EarlierSize is how much of a page e takes, as the limits count it.
func EarlierSize(e SecretEarlier) int { return earlierSize(e) }

// HistoryPages fills pages with set, as JoinHistory sorts it: page 0 first,
// up to its room, then 1 and on. So one set always fills the same pages. A
// value too large for a page by itself (EarlierFits) is left out: the caller
// keeps it out of the set.
func HistoryPages(set []SecretEarlier) [][]SecretEarlier {
	var pages [][]SecretEarlier
	var cur []SecretEarlier
	size := 0
	for _, e := range set {
		n := earlierSize(e)
		if n > mostPageBytes {
			continue
		}
		if size+n > mostPageBytes && len(cur) > 0 {
			pages = append(pages, cur)
			cur, size = nil, 0
		}
		cur = append(cur, e)
		size += n
	}
	if len(cur) > 0 {
		pages = append(pages, cur)
	}
	return pages
}

// EarlierFits reports whether e is well formed and fits in a page by itself.
func EarlierFits(e SecretEarlier) error {
	if err := e.Check(); err != nil {
		return err
	}
	if earlierSize(e) > mostPageBytes {
		return ErrSecretTooLarge
	}
	return nil
}

// NewSecretPage is page n of the history of the record of, holding set, made
// by the kakel by, named from, at. Its ID is made from what it holds, so two
// kakels that make the same page make one version of it.
func NewSecretPage(of string, n int, set []SecretEarlier, by, from string, at int64) SecretVersion {
	parts := []string{of, strconv.Itoa(n)}
	for _, e := range set {
		parts = append(parts, earlierBytes(e))
	}
	return SecretVersion{V: madeID("page", parts...), By: by, From: from, At: max(at, 1), Of: of, N: n,
		History: slices.Clone(set)}
}

// SamePage reports whether two pages hold the same: the same record, number
// and set.
func SamePage(a, b SecretVersion) bool {
	if a.Of != b.Of || a.N != b.N || len(a.History) != len(b.History) {
		return false
	}
	return len(a.History) == 0 || sameJSON(a.History, b.History)
}

// PageSize is the size v is padded to as it is sealed.
func PageSize(v SecretVersion) int {
	raw, err := jsonv2.Marshal(v)
	if err != nil {
		return mostSecretPlain
	}
	n := len(raw)
	clear(raw)
	return secretPad(n)
}
