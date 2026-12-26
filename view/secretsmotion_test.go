package view

import (
	"slices"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
)

// Each of these fails when the motion it names is taken out: they look at
// the frames between, not only where things end.

// fadesAfter reports whether l is still fading a frame after change: a label
// whose text pops in place has no fade to step.
func fadesAfter(l *widget.Label, change func()) bool {
	change()
	frames(1)
	return l.Step(0)
}

// Recently deleted comes in from the right, frame by frame, to rest at the
// list's place; Back brings the list in from the left the same way. A fade
// in place would leave both where they rest on every frame.
func TestThePanesPagesSlideInFromTheSideTheyComeFrom(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	sy := ssOn()
	sy.Listed = 1
	sy.Deleted = []app.DeletedItem{{Record: "r1", Name: "Old router", From: ssLaptop}}
	publish(ssSecrets(sy, ssItems(true, nil))())
	settle()
	p := win.secrets
	rest, _ := lastUI.Bounds(p.col)
	track := func(n gunim.Node) (xs []float32) {
		for range 30 {
			frames(1)
			if at, ok := lastUI.Bounds(n); ok {
				xs = append(xs, at.Min.X-rest.Min.X)
			}
		}
		return xs
	}
	ssClick(p.recent)
	in := track(p.deleted.node)
	if len(in) < 3 || in[0] < 20 || !slices.IsSortedFunc(in, func(a, b float32) int { return cmpDown(a, b) }) ||
		in[len(in)-1] > 0.5 {
		t.Errorf("Recently deleted doesn't slide in from the right: %v", in)
	}
	p.back(lastUI)
	back := track(p.col)
	if len(back) < 3 || back[0] > -20 || !slices.IsSorted(back) || back[len(back)-1] < -0.5 {
		t.Errorf("Back doesn't bring the list in from the left: %v", back)
	}
}

// cmpDown orders a before b when a is the larger: for a list that only falls.
func cmpDown(a, b float32) int {
	switch {
	case a > b:
		return -1
	case a < b:
		return 1
	}
	return 0
}

// The line of how syncing stands, a line asking for a look, the words to pick
// and the keep-here question's line of the copies each fade from their words
// before to the new ones.
func TestTheWordsThatChangeInPlaceFade(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	sy := ssOn()
	sy.News = []app.SecretsNews{{Kind: app.NewsTwice, Text: "31 added here, 2 kept twice", Button: "Show"}}
	sy.Words = "anchor lemon quiet stone"
	items := ssItems(true, nil)
	publish(ssSecrets(sy, items)())
	settle()
	s := win.secrets.strip
	if !fadesAfter(s.sw.line.says, func() {
		sy2 := sy
		sy2.Line, sy2.Tone = "Syncing…", "busy"
		publish(ssSecrets(sy2, items)())
	}) {
		t.Error("the line of how it stands doesn't fade")
	}
	settle()
	if !fadesAfter(s.news[1].says, func() {
		sy2 := sy
		sy2.Line, sy2.Tone = "Syncing…", "busy"
		sy2.News = []app.SecretsNews{{Kind: app.NewsTwice, Text: "40 added here, 3 kept twice", Button: "Show"}}
		publish(ssSecrets(sy2, items)())
	}) {
		t.Error("the line asking for a look doesn't fade")
	}
	settle()
	if !fadesAfter(s.sw.words, func() {
		sy2 := sy
		sy2.Line, sy2.Tone = "Syncing…", "busy"
		sy2.News = []app.SecretsNews{{Kind: app.NewsTwice, Text: "40 added here, 3 kept twice", Button: "Show"}}
		sy2.Words = "river candle maple frost"
		publish(ssSecrets(sy2, items)())
	}) {
		t.Error("the words to pick don't fade")
	}
	settle()
	it := items[slices.IndexFunc(items, func(it app.SecretItem) bool { return it.ID == "GitHub" })]
	win.keepHereDialog(it, []string{ssLaptop}, lastUI)
	settle()
	d := win.dialog
	col := d.Body.(*widget.Flex)
	copies := col.Children()[1].(*widget.Label)
	var tick *widget.Checkbox
	walkNodes(d.Body, func(n gunim.Node) {
		if c, ok := n.(*widget.Checkbox); ok {
			tick = c
		}
	})
	if tick == nil {
		t.Fatal("the question has no tick")
	}
	if !fadesAfter(copies, func() { ssClick(tick) }) {
		t.Error("the line of the copies doesn't fade as the tick changes it")
	}
}

// A secret that comes grows its row in, and one that goes shrinks its row
// out: the row under it glides down and back up, never jumping its whole
// height in one frame.
func TestARowGrowsInAndShrinksOut(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	items := ssItems(true, nil)
	publish(ssSecrets(ssOn(), items)())
	settle()
	more := ssItems(true, nil, "Bakery")
	i := slices.IndexFunc(more, func(it app.SecretItem) bool { return it.ID == "Bakery" })
	under := secretKey(more[i+1])
	tops := func() (ys []float32) {
		for range 30 {
			frames(1)
			if r, ok := win.secrets.table.RowRect(under); ok {
				ys = append(ys, r.Min.Y)
			}
		}
		return ys
	}
	was, _ := win.secrets.table.RowRect(under)
	publish(ssSecrets(ssOn(), more)())
	in := tops()
	if len(in) == 0 {
		t.Fatal("the row under it isn't drawn")
	}
	end := in[len(in)-1]
	between := func(y float32) bool { return y > was.Min.Y+1 && y < end-1 }
	if end-was.Min.Y < 10 || !slices.ContainsFunc(in, between) {
		t.Errorf("the new row doesn't grow in from %v: %v", was.Min.Y, in)
	}
	publish(ssSecrets(ssOn(), items)())
	if out := tops(); !slices.ContainsFunc(out, between) {
		t.Errorf("the row doesn't shrink out: %v", out)
	}
}
