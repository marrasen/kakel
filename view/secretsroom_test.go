package view

import (
	"slices"
	"strconv"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/access"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/widget"
)

// inSight is what the window shows a screen reader now: each node shown, by
// role and name.
func inSight(t *testing.T) []access.Node {
	t.Helper()
	tree := lastWindow.Access()
	var out []access.Node
	var walk func(n *access.Node)
	walk = func(n *access.Node) {
		if n == nil {
			return
		}
		if b := n.Bounds; b.Max.X > b.Min.X && b.Max.Y > b.Min.Y {
			out = append(out, *n)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(tree.Root)
	return out
}

// seen reports whether a node of role called name is in sight.
func seen(nodes []access.Node, role access.Role, name string) bool {
	return slices.ContainsFunc(nodes, func(n access.Node) bool { return n.Info.Role == role && n.Info.Name == name })
}

// cutTexts are the texts the list draws cut short, faded where they end,
// but for Name's, which a long name may be: at name, where Name's text
// starts.
func cutTexts(t *testing.T, p *secretsPane) []*paint.TextOp {
	t.Helper()
	r, ok := lastUI.Bounds(p.table)
	if !ok {
		t.Fatal("the list is not drawn")
	}
	th := lastUI.Theme()
	name := r.Min.X + widget.RowInset.Get(th) + widget.TableCellPadding.Get(th)
	var out []*paint.TextOp
	for _, op := range lastWindow.Offscreen().Ops() {
		o, ok := op.(*paint.TextOp)
		if !ok || len(o.Glyphs) == 0 || o.Transform.F < r.Min.Y || o.Transform.F > r.Max.Y {
			continue
		}
		if x := o.Transform.C + o.Glyphs[0].At.X; x >= r.Min.X && x < r.Max.X && (x < name-1 || x > name+1) && o.FadeTo > o.FadeFrom {
			out = append(out, o)
		}
	}
	return out
}

// At each width the pane shows what fits there, as the drawings have it:
// at 1000 px everything, with every label; at 732, an ordinary window, every
// column and Show, Edit and Remove, the labels folded; at 560, Name and
// Where, with the three still in the bar; at 420, the narrow drawing's,
// Name and Where, Type, Copy and More, the three in More. No column's words
// are cut short at any of them.
func TestWhatThePaneShowsAtEachWidth(t *testing.T) {
	for _, c := range []struct {
		width          float32
		labels, column bool
		acts           bool
	}{
		{1000, true, true, true},
		{732, false, true, true},
		{560, false, false, true},
		{420, false, false, false},
	} {
		t.Run(strconv.Itoa(int(c.width))+"px", func(t *testing.T) {
			win, _, publish := windowStageOf(t, geom.Sz(c.width, 760))
			publish(ssSecrets(ssOn(), ssItems(true, nil))())
			settle()
			p := win.secrets
			nodes := inSight(t)
			for _, col := range []string{"Name", "Where"} {
				if !seen(nodes, access.RoleColumnHeader, col) {
					t.Errorf("%q is not in sight", col)
				}
			}
			for _, col := range []string{"User or key", "Kind"} {
				if got := seen(nodes, access.RoleColumnHeader, col); got != c.column {
					t.Errorf("%q in sight: %v, want %v", col, got, c.column)
				}
			}
			for _, b := range []string{"Show", "Edit"} {
				if got := seen(nodes, access.RoleButton, b); got != c.acts {
					t.Errorf("%s in the bar: %v, want %v", b, got, c.acts)
				}
			}
			// Remove is the keys' too, under the list.
			removes := 0
			for _, n := range nodes {
				if n.Info.Role == access.RoleButton && n.Info.Name == "Remove" {
					removes++
				}
			}
			if want := map[bool]int{true: 2, false: 1}[c.acts]; removes != want {
				t.Errorf("%d Remove buttons in sight, want %d", removes, want)
			}
			for _, b := range []string{"Type", "Copy", "More", "Lock", "Add Secret"} {
				if !seen(nodes, access.RoleButton, b) {
					t.Errorf("%s is not in sight", b)
				}
			}
			if p.lock.LabelFolded() == c.labels || p.reveal.LabelFolded() == c.labels {
				t.Errorf("Lock folded %v, Show folded %v, want labels shown %v", p.lock.LabelFolded(), p.reveal.LabelFolded(), c.labels)
			}
			if p.typ.LabelFolded() || p.cp.LabelFolded() {
				t.Error("Type or Copy folded its label")
			}
			if cut := cutTexts(t, p); len(cut) > 0 {
				t.Errorf("%d of the list's words are cut short", len(cut))
			}
			if want := map[bool]string{true: "26 secrets · Enter copies the one selected", false: "26 secrets"}[c.labels]; p.act.label.Text != want {
				t.Errorf("the bar says %q, want %q", p.act.label.Text, want)
			}
		})
	}
}

// As the pane narrows, frame by frame, from 1000 px to 420, it takes its
// steps in order: the labels fold before a column goes, and User or key and
// Kind go before Show, Edit and Remove leave the bar. Each moves over
// frames: Lock narrows, the columns fade, the three fold away; and no frame
// shows a column's words cut short. Widened again, all comes back the same
// way.
func TestNarrowingTakesItsStepsInOrderAndMovesThem(t *testing.T) {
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
	check := func(w float32, i int) {
		folded, columns, acts := p.lock.LabelFolded(), p.table.ColumnShown(2), p.rowActs.Open()
		if !columns && !folded {
			t.Fatalf("at %v px, frame %d: Kind goes while the labels are shown", w, i)
		}
		if !acts && columns {
			t.Fatalf("at %v px, frame %d: Show, Edit and Remove leave the bar while Kind shows", w, i)
		}
		if p.table.ColumnShown(1) != columns {
			t.Fatalf("at %v px, frame %d: User or key shown %v, Kind %v", w, i, p.table.ColumnShown(1), columns)
		}
		if cut := cutTexts(t, p); len(cut) > 0 {
			t.Fatalf("at %v px, frame %d: %d of the list's words are cut short", w, i, len(cut))
		}
	}
	var lock, acts []float32
	for w := float32(1000); w >= 420; w -= 6 {
		lastWindow.Offscreen().Resize(geom.Sz(w, 760))
		frames(1)
		check(w, 0)
		lock, acts = append(lock, wide(p.lock)), append(acts, p.rowActs.Shown())
	}
	for i := range 40 {
		frames(1)
		check(420, i)
	}
	folded := wide(p.lock)
	if !slices.ContainsFunc(lock, func(v float32) bool { return v > folded+1 && v < full-1 }) {
		t.Errorf("Lock doesn't narrow over frames from %v to %v: %v", full, folded, lock)
	}
	if !slices.ContainsFunc(acts, func(v float32) bool { return v > 0.05 && v < 0.95 }) || p.rowActs.Open() {
		t.Errorf("Show, Edit and Remove don't fold away over frames: %v", acts)
	}
	if p.table.ColumnShown(1) || p.table.ColumnShown(2) || p.deleted.table.ColumnShown(1) || p.keys.ColumnShown(1) {
		t.Error("narrow, User or key, Kind, Deleted or the keys' note still shows")
	}
	for _, b := range p.backs {
		if !b.LabelFolded() || b.Tooltip == "" {
			t.Errorf("narrow, Back folded %v, its tooltip %q", b.LabelFolded(), b.Tooltip)
		}
	}
	if p.keys.Columns[0].Width < 180 || p.keys.Columns[2].Width != 470 {
		t.Errorf("narrow, the keys' columns are %+v: the name has no room, or the fingerprint is cut", p.keys.Columns)
	}
	if p.lock.Tooltip != p.lock.Label || p.lock.Access().Name != p.lock.Label {
		t.Errorf("folded, Lock's tooltip is %q, and it is called %q", p.lock.Tooltip, p.lock.Access().Name)
	}
	lastWindow.Offscreen().Resize(geom.Sz(1000, 760))
	lock, acts = lock[:0], acts[:0]
	for i := range 60 {
		frames(1)
		check(1000, i)
		lock, acts = append(lock, wide(p.lock)), append(acts, p.rowActs.Shown())
	}
	if !slices.ContainsFunc(lock, func(v float32) bool { return v > folded+1 && v < full-1 }) || lock[len(lock)-1] != full {
		t.Errorf("Lock doesn't widen over frames from %v to %v: %v", folded, full, lock)
	}
	if !slices.ContainsFunc(acts, func(v float32) bool { return v > 0.05 && v < 0.95 }) || !p.rowActs.Open() {
		t.Errorf("Show, Edit and Remove don't fold back over frames: %v", acts)
	}
	if !p.table.ColumnShown(1) || !p.table.ColumnShown(2) || p.lock.Tooltip != "" {
		t.Errorf("wide again, User or key shown %v, Kind %v, Lock's tooltip %q", p.table.ColumnShown(1), p.table.ColumnShown(2), p.lock.Tooltip)
	}
}

// Kind and User or key fade out at their full width before they narrow: in
// the frames they go, their words grow fainter where they stand, and none
// shows cut short.
func TestTheColumnsThatGoFadeWhole(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(732, 760))
	publish(ssSecrets(ssOn(), ssItems(true, nil))())
	settle()
	p := win.secrets
	kindAt := func() []uint8 {
		r, _ := lastUI.Bounds(p.table)
		var out []uint8
		for _, op := range lastWindow.Offscreen().Ops() {
			o, ok := op.(*paint.TextOp)
			if !ok || len(o.Glyphs) == 0 || o.Transform.F < r.Min.Y || o.Transform.F > r.Max.Y {
				continue
			}
			// Kind starts 200 px after where User or key does, 110 before Where.
			if x := o.Transform.C + o.Glyphs[0].At.X; x > r.Max.X-widget.RowInset.Get(lastUI.Theme())-170-110-1 && x < r.Max.X-170-widget.RowInset.Get(lastUI.Theme())-1 {
				out = append(out, o.Color.A)
			}
		}
		return out
	}
	before := kindAt()
	if len(before) == 0 {
		t.Fatal("Kind shows nothing at 732 px")
	}
	lastWindow.Offscreen().Resize(geom.Sz(560, 760))
	faint := 0
	for i := range 60 {
		frames(1)
		if cut := cutTexts(t, p); len(cut) > 0 {
			t.Fatalf("frame %d: %d words cut short as the columns go", i, len(cut))
		}
		for _, a := range kindAt() {
			if a > 0 && a < before[len(before)-1] {
				faint++
				break
			}
		}
	}
	if faint < 3 {
		t.Errorf("Kind's words grew fainter over %d frames, want a fade", faint)
	}
}
