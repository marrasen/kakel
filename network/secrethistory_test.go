package network

import (
	"slices"
	"strings"
	"testing"
)

func earlier(id string, at int64, value string) SecretEarlier {
	return SecretEarlier{ID: EarlierID("test", id), At: at, By: laptopID, From: "robin-laptop",
		Item: &SecretItem{Kind: "password", Name: "GitHub", Value: value}}
}

// historyValues is the values of set, in its order, with "-" for a tombstone.
func historyValues(set []SecretEarlier) []string {
	var out []string
	for _, e := range set {
		if e.Gone {
			out = append(out, "-")
			continue
		}
		out = append(out, e.Item.Value)
	}
	return out
}

// Row 37: pages join as a union: each value once, a tombstone over its value
// whichever came first, the earlier of two tombstones, and of two values with
// one ID the same one whichever is held.
func TestPagesJoinAsAUnion(t *testing.T) {
	one, two, three := earlier("1", 1000, "one"), earlier("2", 2000, "two"), earlier("3", 3000, "three")
	gone := Tombstone(two.ID, 5000)
	got := JoinHistory([]SecretEarlier{one, two}, []SecretEarlier{two, three})
	if !slices.Equal(historyValues(got), []string{"one", "two", "three"}) {
		t.Errorf("the union is %q", historyValues(got))
	}
	for _, sets := range [][][]SecretEarlier{{{one, two}, {gone}}, {{gone}, {one, two}}} {
		got := JoinHistory(sets...)
		if len(got) != 2 || got[0].ID != one.ID || !got[1].Gone || got[1].ID != two.ID {
			t.Errorf("with a tombstone, the union is %+v", got)
		}
	}
	early := Tombstone(two.ID, 4000)
	if got := JoinHistory([]SecretEarlier{gone}, []SecretEarlier{early}); got[0].At != 4000 {
		t.Errorf("of two tombstones, the one at %d stays", got[0].At)
	}
	forged := two
	forged.Item = &SecretItem{Kind: "password", Name: "GitHub", Value: "forged"}
	a, b := JoinHistory([]SecretEarlier{two}, []SecretEarlier{forged}), JoinHistory([]SecretEarlier{forged}, []SecretEarlier{two})
	if len(a) != 1 || a[0].Item.Value != b[0].Item.Value {
		t.Errorf("two values with one ID join as %q and %q", historyValues(a), historyValues(b))
	}
}

// Row 37: one set fills the same pages whatever order its parts came in, with
// the same version IDs, each page within its room, and a value too large for
// a page by itself left out.
func TestPagesAreTheSameWhateverTheOrder(t *testing.T) {
	var parts [][]SecretEarlier
	big := strings.Repeat("x", 40<<10)
	for i := range 12 {
		e := earlier(string(rune('a'+i)), int64(1000+i), big)
		parts = append(parts, []SecretEarlier{e, Tombstone(EarlierID("test", "gone", string(rune('a'+i))), int64(i))})
	}
	want := HistoryPages(JoinHistory(parts...))
	if len(want) < 3 {
		t.Fatalf("twelve values of 40 KiB fill %d pages", len(want))
	}
	for _, order := range [][]int{{11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1, 0}, {5, 0, 11, 3, 8, 1, 10, 2, 7, 4, 9, 6}} {
		var sets [][]SecretEarlier
		for _, at := range order {
			sets = append(sets, parts[at])
		}
		got := HistoryPages(JoinHistory(sets...))
		if len(got) != len(want) {
			t.Fatalf("%d pages, then %d", len(want), len(got))
		}
		for n := range got {
			p, q := NewSecretPage(recordID, n, want[n], laptopID, "robin-laptop", 1), NewSecretPage(recordID, n, got[n], desktopID, "robin-desktop", 2)
			if p.V != q.V || !SamePage(p, q) {
				t.Errorf("page %d differs by the order", n)
			}
			if err := p.Check(); err != nil {
				t.Errorf("page %d: %v", n, err)
			}
			if PageSize(p) > mostSecretPlain {
				t.Errorf("page %d is %d bytes", n, PageSize(p))
			}
		}
	}
	huge := earlier("huge", 1, strings.Repeat("y", 200<<10))
	if EarlierFits(huge) == nil {
		t.Error("a value larger than a page fits one")
	}
	if pages := HistoryPages([]SecretEarlier{huge}); len(pages) != 0 {
		t.Errorf("a value larger than a page is on %d", len(pages))
	}
}

// A page is no item, and an item has no history: each is refused otherwise.
func TestAPageIsNoItem(t *testing.T) {
	p := NewSecretPage(recordID, 0, []SecretEarlier{earlier("1", 1, "one")}, laptopID, "robin-laptop", 1)
	if err := p.Check(); err != nil {
		t.Fatal(err)
	}
	withItem := p
	withItem.Item = first().Item
	if withItem.Check() == nil {
		t.Error("a page with an item is taken")
	}
	item := first()
	item.History = p.History
	if item.Check() == nil {
		t.Error("an item with a history is taken")
	}
}
