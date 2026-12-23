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

// As the pane narrows past where its bars fold their labels, the columns
// shrink a little with each step, never at once, and the buttons fold over
// frames, never in one. Type and Copy keep their labels, and the auto-lock
// button shows its time while wide.
func TestNarrowingFoldsTheLabelsAndShrinksTheColumnsAsItGoes(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	publish(ssSecrets(ssOn(), ssItems(true, nil))())
	settle()
	p := win.secrets
	if p.autoLock.Label != "15 minutes" || p.autoLock.LabelFolded() {
		t.Errorf("wide, the auto-lock button says %q, folded %v", p.autoLock.Label, p.autoLock.LabelFolded())
	}
	wide := func(n gunim.Node) float32 {
		r, _ := lastUI.Bounds(n)
		return r.Size().W
	}
	full := wide(p.lock)
	last, lastKeys := slices.Clone(p.table.Columns), slices.Clone(p.keys.Columns)
	var seen, acts []float32
	for w := float32(1000); w >= 420; w -= 20 {
		lastWindow.Offscreen().Resize(geom.Sz(w, 760))
		frames(1)
		seen = append(seen, wide(p.lock))
		acts = append(acts, p.rowActs.Shown())
		for i, c := range p.table.Columns {
			if d := c.Width - last[i].Width; d < -15 || d > 15 {
				t.Fatalf("at %v px the column %q jumped from %v to %v", w, c.Title, last[i].Width, c.Width)
			}
		}
		for i, c := range p.keys.Columns {
			was := lastKeys[i].Width
			if was == 0 || c.Width == 0 {
				// Shared: the table gives it what the others leave.
				continue
			}
			if d := c.Width - was; d < -15 || d > 15 {
				t.Fatalf("at %v px the key column %q jumped from %v to %v", w, c.Title, was, c.Width)
			}
		}
		last, lastKeys = slices.Clone(p.table.Columns), slices.Clone(p.keys.Columns)
	}
	frames(30)
	if c := p.deleted.table.Columns; c[1].Width > 1 || c[2].Width < 130 {
		t.Errorf("narrow, Recently deleted's columns are %+v", c)
	}
	for _, b := range p.backs {
		if !b.LabelFolded() || b.Tooltip == "" {
			t.Errorf("narrow, Back folded %v, its tooltip %q", b.LabelFolded(), b.Tooltip)
		}
	}
	if p.keys.Columns[0].Width < 180 || p.keys.Columns[2].Width != 470 {
		t.Errorf("narrow, the keys' columns are %+v: the name has no room, or the fingerprint is cut", p.keys.Columns)
	}
	// Narrow, as the drawing: Name and Where, the others shrunk away.
	if len(p.table.Columns) != 4 || p.table.Columns[1].Width > 1 || p.table.Columns[2].Width > 1 || p.table.Columns[3].Width < 150 {
		t.Fatalf("narrow, the columns are %+v", p.table.Columns)
	}
	folded := wide(p.lock)
	if !slices.ContainsFunc(seen, func(v float32) bool { return v > folded+1 && v < full-1 }) {
		t.Errorf("Lock doesn't narrow over frames from %v to %v: %v", full, folded, seen)
	}
	if !slices.ContainsFunc(acts, func(v float32) bool { return v > 0.05 && v < 0.95 }) || p.rowActs.Open() {
		t.Errorf("Show, Edit and Remove don't fold away over frames: %v", acts)
	}
	if !p.lock.LabelFolded() || p.typ.LabelFolded() || p.cp.LabelFolded() || p.autoLock.Label == "" {
		t.Errorf("narrow, Lock folded %v, Type %v, Copy %v", p.lock.LabelFolded(), p.typ.LabelFolded(), p.cp.LabelFolded())
	}
	if p.lock.Tooltip != p.lock.Label || p.lock.Access().Name != p.lock.Label {
		t.Errorf("folded, Lock's tooltip is %q, and it is called %q", p.lock.Tooltip, p.lock.Access().Name)
	}
	if got := p.act.label.Text; got != "26 secrets" {
		t.Errorf("narrow, the bar says %q", got)
	}
	if folded >= full {
		t.Fatalf("folded, Lock is %v wide, as wide as with its label, %v", folded, full)
	}
	// Back past it: Lock widens frame by frame, and the three come back.
	lastWindow.Offscreen().Resize(geom.Sz(1000, 760))
	seen, acts = seen[:0], acts[:0]
	for range 40 {
		frames(1)
		seen = append(seen, wide(p.lock))
		acts = append(acts, p.rowActs.Shown())
	}
	if !slices.ContainsFunc(seen, func(v float32) bool { return v > folded+1 && v < full-1 }) || seen[len(seen)-1] != full {
		t.Errorf("Lock doesn't widen over frames from %v to %v: %v", folded, full, seen)
	}
	if !slices.ContainsFunc(acts, func(v float32) bool { return v > 0.05 && v < 0.95 }) || !p.rowActs.Open() {
		t.Errorf("Show, Edit and Remove don't fold back over frames: %v", acts)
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
