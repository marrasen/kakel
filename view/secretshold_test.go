package view

import (
	"math"
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
)

// trackRow is where the row k is on screen over n frames.
func trackRow(t *testing.T, tb *widget.Table, k widget.Key, n int) (ys []float32) {
	for range n {
		frames(1)
		if r, ok := tb.RowRect(k); ok {
			ys = append(ys, r.Min.Y)
		} else {
			ys = append(ys, float32(math.NaN()))
		}
	}
	return ys
}

// biggestStep is the largest move of y from one frame to the next.
func biggestStep(from float32, ys []float32) float32 {
	big, last := float32(0), from
	for _, y := range ys {
		if d := float32(math.Abs(float64(y - last))); d > big {
			big = d
		}
		last = y
	}
	return big
}

func TestTheRowSelectedGlidesAsSearchFiltersAboveIt(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	items := ssItems(true, nil)
	publish(ssSecrets(ssOn(), items)())
	settle()
	p := win.secrets
	k := widget.Key("Choir")
	p.table.SetCursor(k, lastUI)
	settle()
	was, _ := p.table.RowRect(k)
	p.find.SetText("choir", lastUI)
	p.show(p.st, lastUI)
	ys := trackRow(t, p.table, k, 40)
	t.Logf("search: from %v: %v", was.Min.Y, ys)
	if s := biggestStep(was.Min.Y, ys); s > 26 {
		t.Errorf("the row selected jumps %.0f px in one frame as Search filters: %v", s, ys)
	}
	rest := ys[len(ys)-1]
	p.find.SetText("", lastUI)
	p.show(p.st, lastUI)
	ys = trackRow(t, p.table, k, 40)
	t.Logf("search cleared: from %v: %v", rest, ys)
	if s := biggestStep(rest, ys); s > 26 {
		t.Errorf("the row selected jumps %.0f px in one frame as Search is cleared: %v", s, ys)
	}
}

func TestTheRowSelectedGlidesAsRowsAboveAreRemovedElsewhere(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	items := ssItems(true, nil)
	publish(ssSecrets(ssOn(), items)())
	settle()
	p := win.secrets
	k := widget.Key("Choir")
	p.table.SetCursor(k, lastUI)
	settle()
	was, _ := p.table.RowRect(k)
	var fewer []app.SecretItem
	for _, it := range items {
		if it.Name >= "C" || it.Name == "build" || it.Name == "cabin" {
			fewer = append(fewer, it)
		}
	}
	publish(ssSecrets(ssOn(), fewer)())
	ys := trackRow(t, p.table, k, 40)
	t.Logf("removed above: from %v: %v", was.Min.Y, ys)
	if s := biggestStep(was.Min.Y, ys); s > 26 {
		t.Errorf("the row selected jumps %.0f px in one frame as rows above it go: %v", s, ys)
	}
}
