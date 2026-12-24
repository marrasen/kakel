package view

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/app"
)

// The list on the second computer, as a tick comes from the first: the words
// under the row's name, which gain "ticked by you", fade to the new ones as
// the tick moves, and don't pop. Run on a private X server, as TestShots is;
// with KAKEL_SHOTS set, the frames are written there too.
func TestATickFromAfarFadesTheRowsWords(t *testing.T) {
	size := geom.Sz(1000, 760)
	win, _, publish := windowStageOf(t, size)
	sy := ssOn()
	items := func(ticked bool) *app.SecretsChange {
		bank := app.ChangeItem{ID: "Bank", Name: "Bank", About: "robin"}
		n := 0
		if ticked {
			bank.Ticked, bank.About, n = true, "robin · ticked by you", 1
		}
		return &app.SecretsChange{Device: ssLaptop, Ticked: n, Total: 3, Items: []app.ChangeItem{
			bank, {ID: "Mail", Name: "Mail", About: "robin@example.com"}, {ID: "Gym", Name: "Gym", About: "robin"}}}
	}
	sy.Change = items(false)
	publish(ssSecrets(sy, ssItems(true, nil))())
	settle()
	p := win.secrets
	p.openChange(lastUI)
	settle()
	settle()
	var row *changeRow
	walkNodes(p.change.node, func(n gunim.Node) {
		if r, ok := n.(*changeRow); ok && r.Label == "Bank" {
			row = r
		}
	})
	if row == nil {
		t.Fatal("no row for Bank")
	}
	at, ok := lastUI.Bounds(row)
	if !ok {
		t.Fatal("the row isn't shown")
	}
	// The words under the name, past the box, left of where Edit was.
	words := image.Rect(int(at.Min.X)+40, int(at.Min.Y+at.Size().H/2), int(at.Min.X+at.Size().W/2), int(at.Max.Y))
	grab := func(name string) *image.RGBA {
		img := gunimtest.Pixels(t, lastWindow)
		if dir := os.Getenv("KAKEL_SHOTS"); dir != "" {
			if err := os.MkdirAll(filepath.Join(dir, "tick-from-afar"), 0o755); err != nil {
				t.Fatal(err)
			}
			gunimtest.WritePNG(t, filepath.Join(dir, "tick-from-afar", name+".png"), img.SubImage(image.Rect(0, 0, int(size.W), int(size.H))))
		}
		return img
	}
	before := grab("0-before")
	sy.Change = items(true)
	// publish runs three frames: 50 ms of the move.
	publish(ssSecrets(sy, ssItems(true, nil))())
	first := grab("1-three-frames")
	for i := range 3 {
		frames(3)
		grab(fmt.Sprintf("%d-frames", 6+3*i))
	}
	settle()
	settle()
	end := grab("9-at-rest")
	differs := func(a, b *image.RGBA) int {
		n := 0
		for y := words.Min.Y; y < words.Max.Y; y++ {
			for x := words.Min.X; x < words.Max.X; x++ {
				if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
					n++
				}
			}
		}
		return n
	}
	if differs(before, end) == 0 {
		t.Fatalf("the words under Bank don't change at all in %v", words)
	}
	if differs(first, end) == 0 {
		t.Errorf("50 ms after the tick came, the words under Bank are already as they end (%d pixels changed from before): they pop", differs(before, first))
	}
}
