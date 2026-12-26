package serve

import "testing"

// A scoped client is told each of its windows' titles as guests may hear
// them, with only its panes in them, and nothing of what the user named
// them. A title or a name alone changes the layout.
func TestAWindowsTitleReachesAScopedClient(t *testing.T) {
	layout := []WindowLayout{
		{Window: 4, Title: "Salaries", GuestTitle: "work", Name: "Salaries", Mirror: true, Root: &Node{ID: "#1", Kind: "group", Kids: []*Node{{ID: "p1", Kind: "item"}, {ID: "p2", Kind: "item"}}}},
		{Window: 7, Title: "other", Root: &Node{ID: "p9", Kind: "item"}},
		{Window: 9, Title: "logs", GuestTitle: "logs", Name: "logs", Root: &Node{ID: "p3", Kind: "item"}},
	}
	sc := &Scope{Panes: []string{"p1", "p3"}}
	got := layoutFor(sc, false, layout)
	if len(got) != 2 || got[0].Title != "work" || got[1].Title != "logs" || got[0].Window != 0 || got[1].Window != 1 {
		t.Fatalf("the client is told %+v", got)
	}
	for _, l := range got {
		if l.Name != "" || l.Mirror {
			t.Errorf("a guest is told of %+v", l)
		}
	}
	for what, change := range map[string]func(*WindowLayout){
		"title":       func(l *WindowLayout) { l.Title = "play" },
		"guest title": func(l *WindowLayout) { l.GuestTitle = "play" },
		"name":        func(l *WindowLayout) { l.Name = "play" },
	} {
		renamed := cloneLayout(layout)
		change(&renamed[0])
		if sameLayout(layout, renamed) {
			t.Errorf("a window with another %s is the same layout", what)
		}
	}
}

// A guest let in to everything is told the same, with every pane: only the
// user's own kakels, let in by their keys, hear what the user calls the
// windows.
func TestAGuestOfEverythingHearsNoGivenName(t *testing.T) {
	layout := []WindowLayout{{Window: 4, Title: "Salaries", GuestTitle: "work", Name: "Salaries", Mirror: true, Root: &Node{ID: "p1", Kind: "item"}}}
	if got := layoutFor(nil, false, layout)[0]; got.Title != "work" || got.Name != "" || got.Mirror || got.Window != 4 || got.Root == nil {
		t.Fatalf("a guest is told %+v", got)
	}
	if got := layoutFor(nil, true, layout)[0]; got.Title != "Salaries" || got.Name != "Salaries" || !got.Mirror {
		t.Fatalf("the user's own kakel is told %+v", got)
	}
}
