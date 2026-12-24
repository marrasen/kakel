package view

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/app"
)

// The list open on the second computer: an item another computer has comes,
// so "1 more is on your other computers" is said, then the last item here is
// ticked off from afar, then the other computer ticks its own and the list is
// done there: the page goes back to Secrets. Each step moves; frames go to
// KAKEL_SHOTS. Run on a private X server.
func TestTheListFromAfarMovesAtEachStep(t *testing.T) {
	size := geom.Sz(1000, 760)
	win, _, publish := windowStageOf(t, size)
	sy := ssOn()
	n := 0
	grab := func(name string) *image.RGBA {
		img := gunimtest.Pixels(t, lastWindow)
		if dir := os.Getenv("KAKEL_SHOTS"); dir != "" {
			_ = os.MkdirAll(filepath.Join(dir, "list-from-afar"), 0o755)
			n++
			gunimtest.WritePNG(t, filepath.Join(dir, "list-from-afar", fmt.Sprintf("%02d-%s.png", n, name)), img.SubImage(image.Rect(0, 0, int(size.W), int(size.H))))
		}
		return img
	}
	same := func(a, b *image.RGBA) bool {
		for i := range a.Pix {
			if a.Pix[i] != b.Pix[i] {
				return false
			}
		}
		return true
	}
	step := func(name string, ch *app.SecretsChange) {
		sy.Change = ch
		publish(ssSecrets(sy, ssItems(true, nil))())
		first := grab(name + "-3frames")
		frames(6)
		grab(name + "-9frames")
		settle()
		settle()
		end := grab(name + "-rest")
		if same(first, end) {
			t.Errorf("%s: three frames in, the window is already as it ends", name)
		}
	}
	bank := app.ChangeItem{ID: "Bank", Name: "Bank", About: "robin"}
	sy.Change = &app.SecretsChange{Device: ssLaptop, Total: 1, Items: []app.ChangeItem{bank}}
	publish(ssSecrets(sy, ssItems(true, nil))())
	settle()
	win.secrets.openChange(lastUI)
	settle()
	settle()
	grab("open")
	step("elsewhere", &app.SecretsChange{Device: ssLaptop, Total: 1, Elsewhere: 1, Items: []app.ChangeItem{bank}})
	ticked := bank
	ticked.Ticked, ticked.About = true, "robin · ticked by you"
	step("ticked", &app.SecretsChange{Device: ssLaptop, Total: 1, Ticked: 1, Elsewhere: 1, Items: []app.ChangeItem{ticked}})
	step("done", nil)
}

// All of them are changed can't be clicked where a click would change
// nothing, and its tick spring back: every one here ticked by Edit, which it
// doesn't untick, and every one here ticked while the rest are on other
// computers. It says why, and comes back once a click would do something.
func TestAllOfThemIsOffWhereAClickWouldChangeNothing(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	sy := ssOn()
	bank := app.ChangeItem{ID: "Bank", Name: "Bank", About: "robin"}
	show := func(ch *app.SecretsChange) *changePage {
		t.Helper()
		sy.Change = ch
		publish(ssSecrets(sy, ssItems(true, nil))())
		settle()
		return win.secrets.change
	}
	show(&app.SecretsChange{Device: ssLaptop, Total: 1, Items: []app.ChangeItem{bank}})
	win.secrets.openChange(lastUI)
	settle()
	if c := win.secrets.change; c.all.Disabled || c.all.Checked() || c.all.Detail != "" {
		t.Errorf("with one to tick, All of them is disabled %v, ticked %v, saying %q", c.all.Disabled, c.all.Checked(), c.all.Detail)
	}
	edited := bank
	edited.Ticked, edited.About = true, "robin · changed today"
	c := show(&app.SecretsChange{Device: ssLaptop, Total: 1, Ticked: 1, Items: []app.ChangeItem{edited}})
	if !c.all.Disabled || !c.all.Checked() || c.all.Detail == "" {
		t.Errorf("all ticked by Edit, All of them is disabled %v, ticked %v, saying %q", c.all.Disabled, c.all.Checked(), c.all.Detail)
	}
	c = show(&app.SecretsChange{Device: ssLaptop, Total: 1, Ticked: 1, ByHand: 1, Elsewhere: 2, Items: []app.ChangeItem{edited}})
	if !c.all.Disabled || c.all.Checked() || c.all.Detail == "" {
		t.Errorf("all here ticked, 2 on other computers: All of them is disabled %v, ticked %v, saying %q", c.all.Disabled, c.all.Checked(), c.all.Detail)
	}
	c = show(&app.SecretsChange{Device: ssLaptop, Total: 1, Ticked: 1, ByHand: 1, Items: []app.ChangeItem{edited}})
	if c.all.Disabled || !c.all.Checked() || c.all.Detail != "" {
		t.Errorf("one ticked by hand: All of them is disabled %v, ticked %v, saying %q", c.all.Disabled, c.all.Checked(), c.all.Detail)
	}
}
