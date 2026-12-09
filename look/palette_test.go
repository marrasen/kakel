package look

import (
	"testing"

	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/themes"
)

// The letters a search matched in the palette read at 4.5:1 or more in
// every theme kakel brings, on a plain row and on the lit one, where
// they take the lit line's ink as gunim draws them.
func TestThePalettesMatchedLettersReadInEveryTheme(t *testing.T) {
	for _, src := range themes.Built() {
		th, err := Of(src)
		if err != nil {
			t.Fatal(err)
		}
		live := theme.NewLive(th.Theme)
		ink, ground := widget.PaletteMarkInk.Get(live), widget.MenuFill.Get(live)
		lit := over(ground, widget.MenuHot.Get(live))
		if c := contrast(ink, ground); c < 4.5 {
			t.Errorf("%s: the matched letters read at %.2f:1 on a plain row", src.Name, c)
		}
		if c := contrast(widget.MenuHotInk.GetOr(live, ink), lit); c < 4.5 {
			t.Errorf("%s: the matched letters read at %.2f:1 on the lit row", src.Name, c)
		}
	}
}
