package look

import (
	"encoding/json"
	"image/color"
	"testing"

	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/themes"
)

// legibleThemes are kakel's own themes, and two of the user's that
// write down the least a frame block may: its fg and its bg, one dark
// and one light, which leaves every button colour to kakel.
func legibleThemes(t *testing.T) []Themed {
	t.Helper()
	src := themes.Built()
	dark, _ := themes.Named(src, "Dark")
	paper, _ := themes.Named(src, "Paper")
	least := dark
	least.Name, least.Frame = "Least dark", &themes.Frame{FG: "#d8d8d8", BG: "#202124"}
	light := paper
	light.Name, light.Frame = "Least light", &themes.Frame{FG: "#202124", BG: "#f4f4f4"}
	var out []Themed
	for _, s := range append(src, least, light) {
		th, err := Of(s)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, th)
	}
	return out
}

// on is c laid over ground, where c lets some of it through.
func on(ground, c color.NRGBA) color.NRGBA { return over(ground, c) }

// badge is the fill of a badge in ink on ground.
func badge(ground, ink color.NRGBA) color.NRGBA {
	ink.A = uint8(255 * widget.BadgeTint.Default())
	return over(ground, ink)
}

// Every word kakel colours reads at 4.5:1 on every ground it is set on,
// in every theme: the window's own parts, and what the panes wear.
func TestEveryWordReadsInEveryTheme(t *testing.T) {
	for _, th := range legibleThemes(t) {
		w, c := theme.NewLive(th.Theme), theme.NewLive(th.Content)
		get := func(l *theme.Live, tok theme.Token[color.NRGBA]) color.NRGBA { return tok.Get(l) }
		bg, card, dialog, menu, field := get(w, widget.Background), get(w, widget.CardFill), get(w, widget.DialogFill), get(w, widget.MenuFill), get(w, widget.FieldFill)
		side, bar := get(w, SidebarFill), get(w, dock.BarFill)
		pairs := []struct {
			what string
			ink  color.NRGBA
			on   []color.NRGBA
		}{
			{"the window's words", get(w, widget.Ink), []color.NRGBA{bg, card, dialog, menu, field, get(w, widget.MenubarFill)}},
			{"a button's words", get(w, widget.ButtonInk), []color.NRGBA{get(w, widget.ButtonFill), get(w, widget.ButtonHover)}},
			{"the default button's words", get(w, widget.ButtonPrimaryInk), []color.NRGBA{get(w, widget.ButtonPrimaryFill), get(w, widget.ButtonPrimaryHover)}},
			{"a tooltip's words", get(w, widget.TooltipInk), []color.NRGBA{on(bg, get(w, widget.TooltipFill))}},
			{"a menu's hint", get(w, widget.MenuHint), []color.NRGBA{menu}},
			{"the palette's hint", get(w, widget.PaletteHint), []color.NRGBA{menu}},
			{"the palette's keys", get(w, widget.PaletteKeyInk), []color.NRGBA{menu}},
			{"the palette's matched letters", get(w, widget.PaletteMarkInk), []color.NRGBA{menu}},
			{"the lit line's words", widget.MenuHotInk.GetOr(w, get(w, widget.Ink)), []color.NRGBA{on(menu, get(w, widget.MenuHot))}},
			{"the lit line's hint", get(w, widget.PaletteHint), []color.NRGBA{on(menu, get(w, widget.MenuHot))}},
			{"the lit line's keys", get(w, widget.PaletteKeyInk), []color.NRGBA{on(menu, get(w, widget.MenuHot))}},
			{"the lit line's matched letters", get(w, widget.PaletteMarkInk), []color.NRGBA{on(menu, get(w, widget.MenuHot))}},
			{"the chip lit", get(w, widget.PaletteChipInk), []color.NRGBA{widget.PaletteChipFill.GetOr(w, get(w, widget.Accent))}},
			{"a field's placeholder", get(w, widget.Placeholder), []color.NRGBA{field}},
			{"a segmented option", get(w, widget.SegmentedInk), []color.NRGBA{get(w, widget.SegmentedTrack)}},
			{"the chosen segmented option", get(w, widget.SegmentedSelectedInk), []color.NRGBA{get(w, widget.SegmentedPill)}},
			{"the faint words", get(w, Faint), []color.NRGBA{bg, card, dialog, side, on(side, get(w, widget.RowHover)), on(side, get(w, widget.RowSelect))}},
			{"the sidebar's faint words", get(w, widget.SideFaint), []color.NRGBA{side, card}},
			{"a warning", get(w, widget.ToastWarningInk), []color.NRGBA{bg, card, dialog, side, on(side, get(w, widget.RowHover))}},
			{"a warning on a badge of its colour", get(w, widget.ToastWarningInk), []color.NRGBA{badge(bg, get(w, widget.ToastWarningInk)), badge(card, get(w, widget.ToastWarningInk)), badge(side, get(w, widget.ToastWarningInk))}},
			{"a caption", get(w, widget.CaptionInk), []color.NRGBA{bg, card, dialog}},
			{"the sidebar's row in front", get(w, RowActiveInk), []color.NRGBA{on(side, get(w, widget.RowSelect))}},
			{"a tab's title", get(w, dock.TabInk), []color.NRGBA{bar, on(bar, get(w, dock.TabFront)), on(bar, get(w, dock.TabHover))}},
			{"a tab's faint title", get(w, dock.TabFaint), []color.NRGBA{bar}},
			{"the panes' words", get(c, widget.Ink), []color.NRGBA{get(c, widget.Background), get(c, widget.MenuFill), get(c, widget.FieldFill)}},
			{"the panes' faint words", get(c, Faint), []color.NRGBA{get(c, widget.Background), get(c, widget.MenuFill)}},
			{"the panes' warnings", get(c, widget.ToastWarningInk), []color.NRGBA{get(c, widget.Background), get(c, widget.MenuFill), card, badge(card, get(c, widget.ToastWarningInk))}},
			{"the panes' captions", get(c, widget.CaptionInk), []color.NRGBA{get(c, widget.Background), get(c, widget.MenuFill)}},
			{"the panes' placeholder", get(c, widget.Placeholder), []color.NRGBA{get(c, widget.FieldFill)}},
		}
		// The palette's icons, which are not words, at 3:1.
		for i, g := range []color.NRGBA{menu, on(menu, get(w, widget.MenuHot))} {
			if got := contrast(get(w, widget.PaletteIconInk), g); got < SelectContrast {
				t.Errorf("%s: the palette's icons stand %.2f:1 apart on ground %d", th.Name, got, i)
			}
		}
		for _, p := range pairs {
			for i, g := range p.on {
				if got := contrast(p.ink, g); got < TextContrast {
					t.Errorf("%s: %s %v read at %.2f:1 on ground %d %v", th.Name, p.what, p.ink, got, i, g)
				}
			}
		}
	}
}

// apart is how far what marks a choice stands from what is round it: the
// fill laid over its ground, or, where it is stronger, a second mark on
// that fill, as a bar or a ring.
func apart(ground, fill color.NRGBA, marks ...color.NRGBA) float64 {
	lit := on(ground, fill)
	best := contrast(lit, ground)
	for _, m := range marks {
		best = max(best, contrast(m, lit))
	}
	return best
}

// Every choice the window marks stands 3:1 apart from what is round it,
// by its fill or by a second mark, in every theme; and Contrast, the
// stark one, marks each by its fill alone, more strongly than Dark, and
// by its strongest cue at 4.5:1, as gunim asks of its contrast themes.
func TestEveryChoiceStandsApartInEveryTheme(t *testing.T) {
	fills := map[string]map[string]float64{}
	strongest := map[string]float64{}
	for _, th := range legibleThemes(t) {
		w := theme.NewLive(th.Theme)
		get := func(tok theme.Token[color.NRGBA]) color.NRGBA { return tok.Get(w) }
		// gunim's mark beside a chosen row and a lit line.
		mark, sel := widget.RowInk(widget.RowMarkInk, w), get(widget.RowSelect)
		c := theme.NewLive(th.Content)
		track := get(widget.SegmentedTrack)
		chip := widget.PaletteChipFill.GetOr(w, get(widget.Accent))
		cues := []struct {
			what   string
			ground color.NRGBA
			fill   color.NRGBA
			marks  []color.NRGBA
		}{
			// The sidebar's row in front and the launcher's lit line, on
			// the sidebar's fill, each with gunim's mark.
			{"the sidebar's row in front", get(SidebarFill), sel, []color.NRGBA{mark}},
			// The shortcut list's chosen row and the Shortcuts page's
			// group, with the mark.
			{"the shortcut chosen", get(widget.Background), sel, []color.NRGBA{mark}},
			{"the lit line of a menu or the palette", get(widget.MenuFill), get(widget.MenuHot), []color.NRGBA{mark}},
			// The chip lit on the palette's lit line and the launcher's.
			// The split chooser's pane picture lit, on the window's ground,
			// with the mark.
			{"the chooser's pane picture lit", get(widget.Background), get(widget.MenuHot), []color.NRGBA{mark}},
			{"the chip lit on the palette's line", on(get(widget.MenuFill), get(widget.MenuHot)), chip, nil},
			{"the chip lit on the launcher's line", on(get(SidebarFill), sel), chip, nil},
			// A row chosen in a file manager's table, on the panes' ground.
			{"a row chosen in a pane's table", widget.Background.Get(c), widget.RowSelect.Get(c), []color.NRGBA{widget.RowInk(widget.RowMarkInk, c)}},
			{"the segmented option chosen", track, get(widget.SegmentedPill), []color.NRGBA{on(track, get(widget.SegmentedPillEdge))}},
			// The tab in front of the pane the keys are in, underlined.
			{"the tab in front", get(dock.BarFill), get(dock.TabFront), []color.NRGBA{get(dock.TabMark)}},
		}
		fills[th.Name] = map[string]float64{}
		for _, c := range cues {
			if got := apart(c.ground, c.fill, c.marks...); got < SelectContrast {
				t.Errorf("%s: %s stands %.2f:1 apart", th.Name, c.what, got)
			}
			fills[th.Name][c.what] = apart(c.ground, c.fill)
			if th.Name == "Contrast" {
				strongest[c.what] = apart(c.ground, c.fill, c.marks...)
			}
		}
		// The pill's ring is its mark, and in its own right.
		fills[th.Name]["the pill's ring"] = contrast(on(track, get(widget.SegmentedPillEdge)), track)
	}
	stark, dark := fills["Contrast"], fills["Dark"]
	for _, what := range []string{"the sidebar's row in front", "the lit line of a menu or the palette", "the tab in front", "the pill's ring"} {
		if stark[what] < SelectContrast || stark[what] < 1.5*dark[what] {
			t.Errorf("in Contrast %s stands %.2f:1 apart by its fill, against %.2f:1 in Dark", what, stark[what], dark[what])
		}
	}
	for what, got := range strongest {
		if got < TextContrast {
			t.Errorf("in Contrast the strongest cue of %s stands %.2f:1 apart", what, got)
		}
	}
	if stark["the pill's ring"] < HighSelectContrast {
		t.Errorf("in Contrast the pill's ring stands %.2f:1 apart", stark["the pill's ring"])
	}
	// And a line round a row chosen, as gunim's contrast themes draw.
	for _, th := range legibleThemes(t) {
		if th.Name != "Contrast" {
			continue
		}
		for name, l := range map[string]*theme.Live{"window": theme.NewLive(th.Theme), "panes": theme.NewLive(th.Content)} {
			if widget.RowSelectEdge.Get(l).A == 0 || widget.ToolbarActiveEdge.Get(l).A == 0 {
				t.Errorf("in Contrast the %s draw no line round a row chosen or a toolbar button on", name)
			}
			lit := on(widget.Background.Get(l), widget.RowSelect.Get(l))
			if got := contrast(widget.RowSelectEdge.Get(l), lit); got < TextContrast {
				t.Errorf("in Contrast the %s' line round a row chosen stands %.2f:1 apart", name, got)
			}
		}
	}
}

// The chip lit on a lit line follows an edit of the accent, and its words
// still read on it.
func TestTheLitChipFollowsTheAccentEdited(t *testing.T) {
	for _, name := range []string{"Dark", "Paper"} {
		src, _ := themes.Named(themes.Built(), name)
		src.Edits = json.RawMessage(`{"accent": "#ffcc00"}`)
		th, err := Of(src)
		if err != nil {
			t.Fatal(err)
		}
		w := theme.NewLive(th.Theme)
		fill := widget.PaletteChipFill.GetOr(w, widget.Accent.Get(w))
		if fill != (color.NRGBA{R: 0xff, G: 0xcc, A: 0xff}) {
			t.Fatalf("%s: with the accent edited, the chip lit is %v", name, fill)
		}
		if got := contrast(widget.PaletteChipInk.Get(w), fill); got < TextContrast {
			t.Fatalf("%s: the chip's words read at %.2f:1 on the accent edited", name, got)
		}
	}
}
