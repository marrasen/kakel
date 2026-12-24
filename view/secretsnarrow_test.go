package view

import (
	"slices"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"

	"github.com/marrasen/kakel/app"
)

// Narrow, an item kept on this computer only changes no column: all four
// stay, with their titles and widths, in the frame it moves and after.
func TestNarrowAnItemKeptHereChangesNoColumn(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(520, 760))
	publish(ssSecrets(ssOn(), ssItems(true, nil))())
	settle()
	p := win.secrets
	before := slices.Clone(p.table.Columns)
	if len(before) != 4 || before[3].Title != "Where" || before[1].Title != "User or key" {
		t.Fatalf("narrow, the columns are %+v", before)
	}
	publish(ssSecrets(ssOn(), ssItems(true, []string{ssNames[0][0]}))())
	for i := range 30 {
		frames(1)
		if !sameColumns(p.table.Columns, before) {
			t.Fatalf("frame %d: the columns became %+v from %+v", i, p.table.Columns, before)
		}
	}
}

// Recently deleted takes the keyboard to its list as it opens, by a click or
// by Enter on its button. Escape goes back, and so does Alt+Left, each with
// the keyboard on Recently deleted again.
func TestThePanesPagesTakeTheKeyboardAndEscapeGoesBack(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	sy := ssOn()
	sy.Listed = 1
	sy.Deleted = []app.DeletedItem{{Record: "r1", Name: "Old router", From: ssLaptop}}
	publish(ssSecrets(sy, ssItems(true, nil))())
	settle()
	p := win.secrets
	for _, back := range []struct {
		what string
		key  gi.Key
		mods gi.Mods
	}{{"Escape", gi.KeyEscape, 0}, {"Alt+Left", gi.KeyLeft, gi.ModAlt}} {
		ssClick(p.recent)
		settle()
		if p.page != "deleted" || lastUI.Focused() != gunim.Node(p.deleted.table) {
			t.Fatalf("opened, the keyboard is on %q", focusedName())
		}
		pressKey(back.key, back.mods)
		settle()
		if p.page != "" || p.pages.Page() != gunim.Node(p.col) {
			t.Fatalf("%s doesn't go back", back.what)
		}
		if lastUI.Focused() != gunim.Node(p.recent) {
			t.Fatalf("back with %s, the keyboard is on %q", back.what, focusedName())
		}
	}
}

// Show in the question after a removal opens the list also where the pane only
// opens now, and where the list is made after it did (#475).
func TestShowOpensTheListInAPaneThatOpensNow(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	sentIntents()
	sy := ssOn()
	sy.ShowChange = true
	publish(ssSecrets(sy, ssItems(true, nil))())
	settle()
	if win.secrets.page != "" || len(sentOf[app.SecretsNewsSeen]()) != 0 {
		t.Fatal("it opens a list that isn't there")
	}
	sy.Change = &app.SecretsChange{Device: ssLaptop, Total: 1, Items: []app.ChangeItem{{ID: "Bank", Name: "Bank"}}}
	publish(ssSecrets(sy, ssItems(true, nil))())
	settle()
	if win.secrets.page != "change" {
		t.Fatal("the list isn't shown")
	}
	if got := sentOf[app.SecretsNewsSeen](); len(got) != 1 || got[0].Kind != app.NewsChange {
		t.Errorf("it said %+v", got)
	}
	// Left, it stays away: the program was told.
	win.secrets.back(lastUI)
	sy.ShowChange = false
	publish(ssSecrets(sy, ssItems(true, nil))())
	settle()
	if win.secrets.page != "" {
		t.Error("it opens again by itself")
	}
}

// The list of what a removed computer could read slides in with the
// keyboard on it. A tick of its own ticks them all off, where a button would
// need a verb kakel doesn't have, and an item under Recently deleted has no
// Edit.
func TestTheListAfterARemovalTicksAllOffWithATick(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	sy := ssOn()
	sy.Change = &app.SecretsChange{Device: ssLaptop, Ticked: 1, Total: 3, Items: []app.ChangeItem{
		{ID: "Router at home", Name: "Router at home", Server: true},
		{ID: "Bank", Name: "Bank", Ticked: true},
		{ID: "gone:r1", Name: "Old router", About: "Recently deleted", Gone: true},
	}}
	sy.News = []app.SecretsNews{{Kind: app.NewsChange, Text: "robin-laptop was removed", Button: "Show"}}
	publish(ssSecrets(sy, ssItems(true, nil))())
	settle()
	p := win.secrets
	p.openChange(lastUI)
	settle()
	if p.page != "change" || p.pages.Page() != p.change.node {
		t.Fatal("the list isn't shown")
	}
	if f := lastUI.Focused(); f == nil || !inside(p.change.node, f) {
		t.Errorf("opened, the keyboard is on %q", focusedName())
	}
	if p.change.title.Text != "robin-laptop could read these" || p.change.all.Checked() {
		t.Errorf("the page is %q, all ticked %v", p.change.title.Text, p.change.all.Checked())
	}
	walkNodes(p.change.node, func(n gunim.Node) {
		if row, ok := n.(*changeRow); ok && row.Label == "Old router" && row.edit.Open() {
			t.Error("an item under Recently deleted has Edit")
		}
	})
	sentIntents()
	p.change.all.SetChecked(true, lastUI)
	lastUI.Send(p.change.all, p.change.all.OnChange(true, lastUI))
	frames(2)
	if len(sentOf[app.TickAllSecretChanges]()) != 1 {
		t.Error("the tick doesn't tick them all off")
	}
}

// inside reports whether n is under root.
func inside(root, n gunim.Node) (in bool) {
	walkNodes(root, func(x gunim.Node) {
		if x == n {
			in = true
		}
	})
	return in
}

// Narrow, Type into a terminal with a long title gives up the end of its
// label before the count under the list goes, and its tooltip has all of it.
func TestNarrowTheCountKeepsItsRoomBesideTypeIntoALongTitle(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(420, 760))
	st := ssSecrets(ssOn(), ssItems(true, nil))()
	st.Secrets.TypeInto, st.Secrets.TypeIntoTitle = "p9", "robin@cabin: ~/src/kakel/view"
	publish(st)
	settle()
	p := win.secrets
	count, _ := lastUI.Bounds(p.act.label)
	typ, _ := lastUI.Bounds(p.typ)
	if typ.Min.X-count.Min.X < secretsCountKeeps-1 || count.Max.X > typ.Min.X {
		t.Errorf("the count has %v, beside Type at %v", count, typ)
	}
	if p.typ.Tooltip != "Type into robin@cabin: ~/src/kakel/view" || p.typ.LabelFolded() {
		t.Errorf("Type's tooltip is %q, folded %v", p.typ.Tooltip, p.typ.LabelFolded())
	}
}
