package serve

import "testing"

// A scoped client is told each of its windows' titles, with only its
// panes in them, and a title alone changes the layout.
func TestAWindowsTitleReachesAScopedClient(t *testing.T) {
	layout := []WindowLayout{
		{Window: 4, Title: "work", Root: &Node{ID: "#1", Kind: "group", Kids: []*Node{{ID: "p1", Kind: "item"}, {ID: "p2", Kind: "item"}}}},
		{Window: 7, Title: "other", Root: &Node{ID: "p9", Kind: "item"}},
		{Window: 9, Title: "logs", Root: &Node{ID: "p3", Kind: "item"}},
	}
	sc := &Scope{Panes: []string{"p1", "p3"}}
	got := layoutFor(sc, layout)
	if len(got) != 2 || got[0].Title != "work" || got[1].Title != "logs" || got[0].Window != 0 || got[1].Window != 1 {
		t.Fatalf("the client is told %+v", got)
	}
	renamed := cloneLayout(layout)
	renamed[0].Title = "play"
	if sameLayout(layout, renamed) {
		t.Error("a window renamed is the same layout")
	}
}
