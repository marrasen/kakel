// Package look is how kakel looks: its themes, made from terminal
// themes, and the colours of the window's own parts that a theme sets.
package look

import (
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"log"
	"math"
	"slices"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/grid"
	"github.com/marrasen/kakel/settings"
	"github.com/marrasen/kakel/themes"
	"github.com/marrasen/kakel/vt"
)

// kakel's themes, turned into gunim's. A theme is a terminal palette
// with a ground and a text colour at its two ends; the window's own
// surfaces are worked out from those, the ground a step towards the
// text, or taken from the frame a theme writes down. Switching themes
// fades every colour across, the terminals' included.

// TermBackground is a terminal's ground, where its cells leave it clear.
// The window's own colours, which a theme sets.
var (
	SidebarFill = theme.Color("kakel.sidebar", color.NRGBA{R: 0x1b, G: 0x1e, B: 0x26, A: 0xff})
	Faint       = theme.Color("kakel.faint", color.NRGBA{R: 0x8a, G: 0x93, B: 0xa6, A: 0xff})
	// RowActiveInk is the words of the sidebar's row for whatever is in
	// front: the theme's currentFG, where it wrote a frame down.
	RowActiveInk = theme.Foreground("kakel.row.active.ink", color.NRGBA{R: 0xe6, G: 0xe9, B: 0xef, A: 0xff})
	// Guest is the guest of a window shared with a link: the rings round
	// the panes it sees, its name, and the chip that says it is there.
	Guest = theme.Color("kakel.guest", color.NRGBA{R: 0xe6, G: 0xb8, B: 0x55, A: 0xff})
	// GuestName is that colour where the name is written on a tab, on
	// which it can be read.
	GuestName = theme.Color("kakel.guest.name", color.NRGBA{R: 0xe6, G: 0xb8, B: 0x55, A: 0xff})
)

var TermBackground = theme.Color("kakel.background", color.NRGBA{R: 0x14, G: 0x17, B: 0x1c, A: 0xff})

// Themed is a kakel theme ready for the window: gunim's theme, and
// the palette the terminals draw with.
type Themed struct {
	Name  string
	Theme theme.Theme
	// Content is what the panes on stage wear: the terminal's own text
	// and ground, which a theme's frame may not share, as Turbo's grey
	// frame round its blue ground does not.
	Content theme.Theme
	Palette vt.Palette
	// Source is the kakel theme it came from, for writing a copy.
	Source themes.Theme
	// Edits are the theme editor's changes, laid over Theme and Content
	// already. Plain and PlainContent are Theme and Content without
	// them: what the editor starts from.
	Edits, Plain, PlainContent theme.Theme
}

// luminance is how bright c looks, from 0 to 1.
func luminance(c color.NRGBA) float64 {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

// contrast is how far apart two colours read, from 1 to 21.
func contrast(a, b color.NRGBA) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// standout returns the one of cs that stands out most on bg.
func standout(bg color.NRGBA, cs ...color.NRGBA) color.NRGBA {
	best := cs[0]
	for _, c := range cs[1:] {
		if contrast(c, bg) > contrast(best, bg) {
			best = c
		}
	}
	return best
}

// Load returns the themes on offer, ready: kakel's own and the
// user's, from the themes file kakel reads, or kakel's own alone
// when there is no file to read.
func Load() []Themed {
	all, _ := LoadSaying()
	return all
}

// LoadSaying is Load, with what went wrong on the way: a
// themes file that could not be found or read, which leaves the ones
// built in, and each theme in it that would not draw, which is left
// out. Said rather than dropped: the reason is what tells the user to
// go and fix the file.
func LoadSaying() ([]Themed, error) {
	all := themes.Built()
	var trouble []error
	dir, err := settings.Dir()
	if err != nil {
		trouble = append(trouble, fmt.Errorf("could not find the themes: %w", err))
	} else {
		read, err := themes.Load(themes.Path(dir))
		switch {
		case err != nil:
			trouble = append(trouble, fmt.Errorf("could not read the themes: %w", err))
		case len(read) > 0:
			all = read
		}
	}
	var out []Themed
	for _, t := range all {
		th, err := Of(t)
		if err != nil {
			trouble = append(trouble, fmt.Errorf("the theme %q: %w", t.Name, err))
			continue
		}
		out = append(out, th)
	}
	if len(out) == 0 {
		// Nothing drew: the built-in ones, which always do.
		for _, t := range themes.Built() {
			if th, err := Of(t); err == nil {
				out = append(out, th)
			}
		}
	}
	return out, errors.Join(trouble...)
}

func nrgba(c color.RGBA) color.NRGBA { return color.NRGBA{R: c.R, G: c.G, B: c.B, A: 0xff} }

// mix goes from a towards b by pct percent.
func mix(a, b color.NRGBA, pct int) color.NRGBA {
	m := func(x, y uint8) uint8 { return uint8((int(x)*(100-pct) + int(y)*pct) / 100) }
	return color.NRGBA{R: m(a.R, b.R), G: m(a.G, b.G), B: m(a.B, b.B), A: 0xff}
}

func alpha(c color.NRGBA, a uint8) color.NRGBA { c.A = a; return c }

// deeper is a well's fill on bg, with ink fg: a quarter of the way to
// black on a dark ground, and a shade toward the ink on a light one,
// where black would be a grey box.
func deeper(bg, fg color.NRGBA) color.NRGBA {
	black := color.NRGBA{A: 0xff}
	if contrast(bg, black) < contrast(bg, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}) {
		return mix(bg, black, 25)
	}
	return mix(bg, fg, 4)
}

// over is c laid over the solid bg, by c's own alpha.
func over(bg, c color.NRGBA) color.NRGBA {
	m := func(x, y uint8) uint8 { return uint8((int(x)*(255-int(c.A)) + int(y)*int(c.A)) / 255) }
	return color.NRGBA{R: m(bg.R, c.R), G: m(bg.G, c.G), B: m(bg.B, c.B), A: 0xff}
}

// rgba is c for grid's colour sums.
func rgba(c color.NRGBA) color.RGBA { return color.RGBA{R: c.R, G: c.G, B: c.B, A: 0xff} }

// Least contrasts: words read at TextContrast against what they sit on,
// and what marks a choice, as the sidebar's row in front or the palette's
// lit line, stands SelectContrast apart from what is round it, as WCAG
// asks of text and of what is not text. A theme as stark as Contrast
// asks SelectContrast of a choice's fill alone, and HighSelectContrast of
// the ring round the segmented option chosen.
const (
	TextContrast       = 4.5
	SelectContrast     = 3.0
	HighSelectContrast = 7.0
)

// firm is c moved toward black or white as little as it takes to stand
// need apart from every one of grounds.
func firm(c color.NRGBA, need float64, grounds ...color.NRGBA) color.NRGBA {
	for range 4 {
		moved := false
		for _, g := range grounds {
			if contrast(c, g) < need {
				c, moved = nrgba(grid.Readable(rgba(c), rgba(g), need)), true
			}
		}
		if !moved {
			break
		}
	}
	return c
}

// legible is the quiet ink pct of the way from ink toward away, brought
// back toward ink as little as it takes to read on every one of grounds;
// and, where even ink does not, ink moved toward black or white until it
// does.
func legible(ink, away color.NRGBA, pct int, grounds ...color.NRGBA) color.NRGBA {
	return quiet(ink, away, pct, TextContrast, grounds...)
}

// quiet is legible for a need of its own, as an icon's 3:1.
func quiet(ink, away color.NRGBA, pct int, need float64, grounds ...color.NRGBA) color.NRGBA {
	reads := func(c color.NRGBA) bool {
		for _, g := range grounds {
			if contrast(c, g) < need {
				return false
			}
		}
		return true
	}
	for ; pct > 0; pct-- {
		if c := mix(ink, away, pct); reads(c) {
			return c
		}
	}
	return firm(ink, need, grounds...)
}

// washOf is fill laid over ground at alpha from, and where need asks for
// more, the least more alpha that stands need apart from ground while ink
// still reads on it.
func washOf(ground, fill, ink color.NRGBA, from uint8, need float64) color.NRGBA {
	best := alpha(fill, from)
	for a := int(from); a <= 0xff; a++ {
		c := alpha(fill, uint8(a))
		on := over(ground, c)
		if contrast(ink, on) < TextContrast {
			break
		}
		best = c
		if contrast(on, ground) >= need {
			break
		}
	}
	return best
}

// warningInk is the ink of a warning, for its words as well as its icon:
// gunim's amber where that reads on every one of grounds, and on a badge
// of its own colour there, as on a dark look. Else it is yellow, the
// theme's own, moved as little as it takes to read there.
func warningInk(yellow color.NRGBA, grounds ...color.NRGBA) color.NRGBA {
	tint := int(widget.BadgeTint.Default()*100 + 0.5)
	on := func(c color.NRGBA) []color.NRGBA {
		out := slices.Clone(grounds)
		for _, g := range grounds {
			out = append(out, mix(g, c, tint))
		}
		return out
	}
	amber := widget.ToastWarningInk.Default()
	if firm(amber, TextContrast, on(amber)...) == amber {
		return amber
	}
	c := yellow
	// Again and again, as the badge's tint moves along.
	for range 4 {
		c = firm(c, TextContrast, on(c)...)
	}
	return c
}

// inkOn is the ink for words on the solid fill c: fg or bg, the frame's
// own, where one reads at TextContrast, and else white or black,
// whichever reads better.
func inkOn(c, fg, bg color.NRGBA) color.NRGBA {
	if k := standout(c, fg, bg); contrast(k, c) >= TextContrast {
		return k
	}
	return standout(c, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}, color.NRGBA{A: 0xff})
}

// echoOf is the echo's look under t: the colours its block names, the
// rest from the palette, and its strength.
func echoOf(t themes.Theme, pal vt.Palette) ([]theme.Entry, error) {
	var e themes.Echo
	if t.Echo != nil {
		e = *t.Echo
	}
	fg, bg := nrgba(pal.FG), nrgba(pal.BG)
	tones := []struct {
		name  string
		raw   string
		def   color.NRGBA
		token theme.Token[color.NRGBA]
	}{
		{"Problem", e.Problem, nrgba(pal.ANSI[9]), widget.EchoProblem},
		{"Done", e.Done, nrgba(pal.ANSI[10]), widget.EchoDone},
		{"Call", e.Call, nrgba(pal.ANSI[11]), widget.EchoCall},
		{"Wait", e.Wait, mix(fg, bg, 35), widget.EchoWait},
	}
	out := make([]theme.Entry, 0, len(tones)+1)
	for _, tone := range tones {
		c := tone.def
		if strings.TrimSpace(tone.raw) != "" {
			read, err := themes.ParseColour(tone.raw)
			if err != nil {
				return nil, fmt.Errorf("%s: Echo: %s: %w", t.Name, tone.name, err)
			}
			c = nrgba(read)
		}
		out = append(out, theme.Set(tone.token, c))
	}
	if e.Strength != nil {
		if *e.Strength < 0 {
			return nil, fmt.Errorf("%s: Echo: Strength is %v, and it runs from 0, which turns the echo off, upwards", t.Name, *e.Strength)
		}
		out = append(out, theme.Set(widget.EchoStrength, float32(*e.Strength)))
	}
	return out, nil
}

// codeOf is the code editor's colours on fill, with ink for its plain
// text: the terminal's own colours for each kind of word, as a shell
// shows them, each the one of its pair that reads best on fill.
func codeOf(pal vt.Palette, fill, ink color.NRGBA) []theme.Entry {
	ansi := func(dim, bright int) color.NRGBA {
		return standout(fill, nrgba(pal.ANSI[dim]), nrgba(pal.ANSI[bright]))
	}
	return []theme.Entry{
		theme.Set(widget.CodeEditorFill, fill),
		theme.Set(widget.CodeGutterFill, mix(fill, ink, 4)),
		theme.Set(widget.CodeGutterInk, mix(ink, fill, 55)),
		theme.Set(widget.CodeLineFill, alpha(ink, 0x0a)),
		theme.Set(widget.CodeProblem, ansi(1, 9)),
		theme.Set(widget.SyntaxKeyword, ansi(5, 13)),
		theme.Set(widget.SyntaxBuiltin, ansi(6, 14)),
		theme.Set(widget.SyntaxType, ansi(3, 11)),
		theme.Set(widget.SyntaxFunction, ansi(4, 12)),
		theme.Set(widget.SyntaxString, ansi(2, 10)),
		theme.Set(widget.SyntaxNumber, mix(ansi(3, 11), ansi(1, 9), 50)),
		theme.Set(widget.SyntaxComment, mix(ink, fill, 45)),
		theme.Set(widget.SyntaxOperator, mix(ink, fill, 25)),
		theme.Set(widget.SyntaxVariable, ansi(1, 9)),
	}
}

// Of turns a kakel theme into gunim's.
func Of(t themes.Theme) (Themed, error) {
	pal, err := t.Palette()
	if err != nil {
		return Themed{}, err
	}
	look, err := t.Look()
	if err != nil {
		return Themed{}, err
	}
	bg, fg := nrgba(pal.BG), nrgba(pal.FG)
	frameBG, frameFG := bg, fg
	sideBG, sideFG := bg, fg
	if look.Set {
		frameBG, frameFG = nrgba(look.BG), nrgba(look.FG)
		sideBG, sideFG = nrgba(look.SidebarBG), nrgba(look.SidebarFG)
	}
	accent := nrgba(pal.ANSI[12])
	// A theme as stark as Contrast asks more of what marks a choice.
	stark := contrast(frameFG, frameBG) >= 18
	// Its strongest cue, the mark beside a chosen row, reaches
	// TextContrast, as gunim's own contrast themes ask.
	edgeNeed, washNeed, markNeed := SelectContrast, 0.0, SelectContrast
	if stark {
		edgeNeed, washNeed, markNeed = HighSelectContrast, SelectContrast, TextContrast
	}
	buttonBG, buttonFG := mix(frameBG, frameFG, 9), frameFG
	primaryBG := mix(nrgba(pal.ANSI[4]), frameBG, 20)
	primaryInk := color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	borderLines := float32(1)
	var buttonShadow color.NRGBA
	activeInk := sideFG
	if look.Set {
		buttonBG, buttonFG = nrgba(look.ButtonBG), nrgba(look.ButtonFG)
		primaryBG, primaryInk = nrgba(look.ActiveBG), nrgba(look.ActiveFG)
		// A shadow under each button, and a double rule round dialogs,
		// where the theme asks for them, as a text screen drew its boxes.
		if look.ButtonShadow.A != 0 {
			buttonShadow = nrgba(look.ButtonShadow)
		}
		if look.Double {
			borderLines = 2
		}
		activeInk = nrgba(look.CurrentFG)
	}
	surface := mix(frameBG, frameFG, 7)
	rule := mix(frameBG, frameFG, 20)
	// The quiet look: a card a shade off the window, rules and edges a
	// little lighter, and wells, as a field's or a segmented control's
	// track, a shade deeper than the window.
	card, line, edge := mix(frameBG, frameFG, 4), mix(frameBG, frameFG, 10), mix(frameBG, frameFG, 17)
	well := deeper(frameBG, frameFG)
	var buttonEdge color.NRGBA
	if !look.Set {
		buttonEdge = edge
	}
	sideFill, menubar := mix(sideBG, sideFG, 4), mix(frameBG, frameFG, 4)
	// The accent marks a choice on its own, as the bar beside the
	// sidebar's row in front and a focus ring: it stands apart from every
	// ground the window's own parts are drawn on.
	grounds := []color.NRGBA{bg, frameBG, surface, card, sideFill, menubar}
	accent = firm(accent, SelectContrast, grounds...)
	// The sidebar's row in front, a tab in front, and a row chosen in a
	// list: a wash of the accent, with the accent's bar beside it, and
	// in a stark theme a wash that stands apart on its own.
	rowActive := washOf(sideFill, accent, activeInk, 0x2c, washNeed)
	rowHover := alpha(sideFG, 0x10)
	// The lit line of a menu and the palette is a wash of the accent
	// too, with gunim's mark beside it.
	menuHot := washOf(surface, accent, frameFG, 0x24, washNeed)
	// gunim's mark, in the accent, sits on those washes, and the row's
	// words read on them. The split chooser lights its pane pictures
	// with the lit line's wash on the window's ground.
	lit := []color.NRGBA{over(sideFill, rowActive), over(surface, rowActive), over(bg, rowActive), over(surface, menuHot), over(bg, menuHot)}
	accent = firm(accent, markNeed, lit...)
	activeInk = firm(activeInk, TextContrast, sideFill, lit[0])
	tabInk := firm(frameFG, TextContrast, sideFill, lit[0], over(sideFill, rowHover))
	// The letters a search matched in the palette: in the accent where
	// it reads on the palette's ground and on its lit line, and else in
	// the title's own ink, the bold face still marking them.
	markInk := frameFG
	if contrast(accent, surface) >= TextContrast && contrast(accent, lit[3]) >= TextContrast {
		markInk = accent
	}
	// The quiet words: what a setting does, a hint, a placeholder, each
	// as faint as still reads on every ground it is set on.
	faint := legible(sideFG, sideBG, 45, append(grounds, over(sideFill, rowHover), lit[0])...)
	dim := legible(frameFG, frameBG, 45, surface, well, card, lit[3])
	// The options of a segmented control off the pill, which sit in its
	// well, and the pill's ring, which marks the one chosen.
	segInk := legible(frameFG, frameBG, 28, well)
	pillEdge := firm(edge, edgeNeed, well, buttonBG)
	// The default button's words read on it, and its hover moves away
	// from them rather than toward.
	primaryBG = firm(primaryBG, TextContrast, primaryInk)
	primaryHover := mix(primaryBG, standout(primaryInk, color.NRGBA{A: 0xff}, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}), 12)
	echo, err := echoOf(t, pal)
	if err != nil {
		return Themed{}, err
	}
	shape, err := shapeOf(t)
	if err != nil {
		return Themed{}, err
	}
	motion, err := motionOf(t)
	if err != nil {
		return Themed{}, err
	}
	echo = append(append(echo, shape...), motion...)
	// Code sits where a field's text does.
	field := mix(bg, frameBG, 50)
	echo = append(echo, codeOf(pal, field, frameFG)...)
	guest := MarksOf(pal).Guest
	if stark {
		// A line round a row chosen and a toolbar button on, as gunim's
		// contrast themes draw them.
		echo = append(echo, theme.Set(widget.RowSelectEdge, accent), theme.Set(widget.ToolbarActiveEdge, accent))
	}
	th := theme.Make(t.Name, append(echo,
		theme.Set(widget.TextSize, float32(TextBase)),
		theme.Set(widget.Background, bg),
		theme.Set(widget.Ink, frameFG),
		theme.Set(widget.Accent, accent),
		theme.Set(widget.Selection, alpha(nrgba(pal.Selection), 0xa0)),
		theme.Set(widget.DialogFill, surface),
		theme.Set(widget.DialogBorder, rule),
		theme.Set(widget.DialogProblem, standout(surface, nrgba(pal.ANSI[1]), nrgba(pal.ANSI[9]))),
		theme.Set(widget.MenuFill, surface),
		theme.Set(widget.MenuBorder, rule),
		theme.Set(widget.MenuHot, menuHot),
		theme.Set(widget.MenuHint, dim),
		theme.Set(widget.FieldFill, well),
		theme.Set(widget.FieldBorder, edge),
		theme.Set(widget.Placeholder, dim),
		theme.Set(widget.ButtonFill, buttonBG),
		theme.Set(widget.ButtonInk, buttonFG),
		theme.Set(widget.ButtonHover, mix(buttonBG, buttonFG, 12)),
		theme.Set(widget.ButtonPrimaryFill, primaryBG),
		theme.Set(widget.ButtonPrimaryInk, primaryInk),
		theme.Set(widget.ButtonShadow, buttonShadow),
		theme.Set(widget.DialogBorderLines, borderLines),
		theme.Set(widget.ButtonPrimaryHover, primaryHover),
		theme.Set(widget.TooltipFill, alpha(frameFG, 0xf4)),
		theme.Set(widget.TooltipInk, frameBG),
		theme.Set(widget.MenubarFill, menubar),
		theme.Set(widget.SplitLine, mix(bg, fg, 12)),
		theme.Set(widget.ProgressTrack, mix(surface, frameFG, 14)),
		theme.Set(widget.TableStrong, accent),
		theme.Set(widget.PaletteHint, dim),
		theme.Set(widget.PaletteMarkInk, markInk),
		theme.Set(widget.PaletteKeyInk, legible(frameFG, frameBG, 25, surface, lit[3])),
		theme.Set(widget.PaletteIconInk, quiet(frameFG, frameBG, 30, SelectContrast, surface, lit[3])),
		theme.Set(widget.PaletteKeyEdge, mix(frameBG, frameFG, 24)),
		theme.Set(widget.DividerInk, line),
		theme.Set(widget.CardFill, card),
		theme.Set(widget.CardEdge, line),
		theme.Set(widget.ButtonEdge, buttonEdge),
		theme.Set(widget.SegmentedTrack, well),
		theme.Set(widget.SegmentedEdge, line),
		theme.Set(widget.SegmentedPill, buttonBG),
		theme.Set(widget.SegmentedPillEdge, pillEdge),
		theme.Set(widget.SegmentedPillShadow, color.NRGBA{A: 0x4d}),
		theme.Set(widget.SegmentedSelectedInk, buttonFG),
		theme.Set(widget.SegmentedInk, segInk),
		theme.Set(widget.SegmentedPillRadius, float32(6)),
		theme.Set(widget.SegmentedTrackRadius, float32(8)),
		theme.Set(widget.SwitchOff, mix(frameBG, frameFG, 18)),
		theme.Set(widget.ChipCap, mix(frameBG, frameFG, 6)),
		theme.Set(widget.ChipCapEdge, edge),
		theme.Set(SidebarFill, sideFill),
		theme.Set(widget.ListSelected, rowActive),
		// The sidebar's rows, the launcher's, and tables, lists and trees
		// light and select alike.
		theme.Set(widget.RowSelect, rowActive),
		theme.Set(widget.RowHover, rowHover),
		theme.Set(RowActiveInk, activeInk),
		theme.Set(Faint, faint),
		theme.Set(widget.ToastWarningInk, warningInk(nrgba(pal.ANSI[3]), append(slices.Clone(grounds), over(sideFill, rowHover))...)),
		theme.Set(widget.SideFaint, faint),
		theme.Set(widget.CaptionInk, faint),
		theme.Set(Guest, guest),
		theme.Set(GuestName, guestName(guest, sideFill, rowActive)),
		theme.Set(TermBackground, bg),
		// The tab bar in the title bar: its tabs as the sidebar's rows,
		// and a tab dragged on the sidebar's fill.
		theme.Set(dock.BarFill, sideFill),
		theme.Set(dock.TabFront, rowActive),
		theme.Set(dock.TabHover, rowHover),
		theme.Set(dock.TabInk, tabInk),
		theme.Set(dock.TabFaint, faint),
		theme.Set(dock.DropRing, accent),
		theme.Set(dock.DropFill, alpha(accent, 0x33)),
		// widget.CaptionSize's default and a point, as the bar always had.
		theme.Set(dock.TabText, 13),
		theme.Set(dock.TabGap, 2),
		// The top row of bars is the title bar, and a pane stands right
		// under its bar, with the split's own gap between panes.
		theme.Set(dock.BarSpace, 0),
		theme.Set(dock.BarRadius, 0),
		// A narrow gap between panes, which still takes the pointer two
		// pixels either side.
		theme.Set(dock.Gap, float32(2)),
		// The gap between panes is their rule, with a faint grip in its
		// middle to find it by, lit under the pointer.
		theme.Set(dock.Divider, edge),
		theme.Set(dock.DividerHot, accent),
		theme.Set(dock.TabMark, accent),
		theme.Set(dock.EmptyText, ""),
	)...)
	// On stage, the terminal's own colours, and an accent that reads on
	// its ground.
	// The window's own accent where it reads there, so the stage and the
	// frame share one.
	strong := accent
	if contrast(accent, bg) < 4.5 {
		strong = standout(bg, accent, nrgba(pal.ANSI[14]), nrgba(pal.ANSI[11]))
	}
	stageMenu, stageField := mix(bg, fg, 8), deeper(bg, fg)
	stageFaint := legible(fg, bg, 45, bg, stageMenu)
	stage := append(filesOf(pal, strong), codeOf(pal, mix(bg, fg, 6), fg)...)
	if stark {
		stage = append(stage, theme.Set(widget.RowSelectEdge, strong), theme.Set(widget.ToolbarActiveEdge, strong))
	}
	content := theme.Make(t.Name+" content", append(stage,
		theme.Set(widget.Background, bg),
		theme.Set(widget.Ink, fg),
		theme.Set(widget.Accent, strong),
		theme.Set(widget.TableStrong, strong),
		theme.Set(widget.RowSelect, washOf(bg, strong, fg, 0x40, washNeed)),
		theme.Set(widget.MenuBorder, mix(bg, fg, 20)),
		theme.Set(widget.FieldFill, stageField),
		theme.Set(widget.FieldBorder, mix(bg, fg, 17)),
		theme.Set(widget.ProgressTrack, mix(bg, fg, 14)),
		theme.Set(widget.Placeholder, legible(fg, bg, 36, stageField, stageMenu)),
		theme.Set(widget.MenuFill, stageMenu),
		theme.Set(Faint, stageFaint),
		theme.Set(widget.ToastWarningInk, warningInk(nrgba(pal.ANSI[3]), card, stageMenu, bg)),
		theme.Set(widget.SideFaint, stageFaint),
		theme.Set(widget.CaptionInk, stageFaint),
		theme.Set(Guest, guest),
	)...)
	edits := EditsOf(t)
	// The chip lit on a lit line, the palette's and the launcher's, is
	// gunim's: the accent, which stands apart from both lines, so it
	// follows an edit of the accent. Its words are worked out on the
	// accent drawn, edited or not, unless they are edited themselves.
	chipInk := func(drawn theme.Theme) theme.Theme {
		on := widget.Accent.Get(theme.NewLive(drawn))
		return th.With(theme.Set(widget.PaletteChipInk, inkOn(on, frameFG, frameBG)))
	}
	return Themed{Name: t.Name, Theme: edits.Over(chipInk(edits.Over(th))), Content: edits.Over(content), Palette: pal, Source: t,
		Edits: edits, Plain: chipInk(th), PlainContent: content}, nil
}

// guestName is the guest's colour as a name on a tab has it, on the tab's
// fill and a tint of its own.
func guestName(guest, bar, tab color.NRGBA) color.NRGBA {
	rgba := func(c color.NRGBA) color.RGBA { return color.RGBA{R: c.R, G: c.G, B: c.B, A: 0xff} }
	fill := mix(bar, tab, int(tab.A)*100/255)
	tint := int(widget.BadgeTint.Default() * 100)
	// Twice round, as the tint moves along.
	for range 2 {
		guest = nrgba(grid.Readable(rgba(guest), rgba(mix(fill, guest, tint)), 4.5))
	}
	return guest
}

// Edits saved by an older kakel: the tokens since gone, by the ones that
// took their place, and the size words were drawn at before a theme's
// shape or edits scaled them, which a text scale saved then is of.
var (
	renamedTokens = map[string]string{
		"kakel.row.active": widget.RowSelect.Key(),
		"kakel.row.hover":  widget.RowHover.Key(),
	}
	oldTextBase = widget.TextSize.Default()
)

// textBaseKey is saved beside the theme editor's edits: the TextBase the
// text scale among them is of, so a later TextBase draws the words at
// the size saved still.
const textBaseKey = "kakel.text.base"

// EditsOf are the theme editor's changes saved for t. A value this kakel
// cannot read, as one for a token since gone, is left out and said in
// the log: the rest still apply, and the theme does too.
func EditsOf(t themes.Theme) theme.Theme {
	none := theme.Make(t.Name + " edits")
	if len(t.Edits) == 0 {
		return none
	}
	raw, base := []byte(t.Edits), oldTextBase
	var named map[string]json.RawMessage
	if json.Unmarshal(raw, &named) == nil {
		changed := false
		if b, ok := named[textBaseKey]; ok {
			var saved float32
			if json.Unmarshal(b, &saved) == nil && saved > 0 {
				base = saved
			}
			delete(named, textBaseKey)
			changed = true
		}
		// An edit of a token since gone is kept for the one that took
		// its place, unless that one has an edit of its own.
		for old, now := range renamedTokens {
			if v, ok := named[old]; ok {
				if _, has := named[now]; !has {
					named[now] = v
				}
				delete(named, old)
				changed = true
			}
		}
		if changed {
			if again, err := json.Marshal(named); err == nil {
				raw = again
			}
		}
	}
	edits, err := theme.UnmarshalValues(none, raw)
	if err != nil {
		log.Printf("The theme %s keeps the edits kakel could read: %v", t.Name, err)
	}
	// A text scale saved of another TextBase is made one of this one,
	// so the words are drawn at the size saved.
	if v, ok := edits.Value(theme.TextScale.Key()); ok && base != TextBase {
		if scale, ok := v.(float32); ok {
			edits = edits.With(theme.Set(theme.TextScale, scale*base/TextBase))
		}
	}
	// The editor once set the text's size, which a theme's shape now
	// scales: the size saved becomes the scale that draws the words at
	// it still.
	if v, ok := edits.Value(widget.TextSize.Key()); ok {
		if size, ok := v.(float32); ok && !edits.Has(theme.TextScale.Key()) {
			edits = edits.With(theme.Set(theme.TextScale, size/TextBase))
		}
		edits = edits.Without(widget.TextSize.Key())
	}
	return edits
}

// MarshalEdits is the theme editor's changes as saved, with the TextBase
// a text scale among them is of: what [EditsOf] reads back.
func MarshalEdits(edits theme.Theme) (json.RawMessage, error) {
	raw, err := theme.MarshalValues(edits)
	if err != nil || !edits.Has(theme.TextScale.Key()) {
		return raw, err
	}
	var named map[string]json.RawMessage
	if err := json.Unmarshal(raw, &named); err != nil {
		return nil, err
	}
	base, err := json.Marshal(TextBase)
	if err != nil {
		return nil, err
	}
	named[textBaseKey] = base
	return json.Marshal(named)
}

// Register names kakel's themes to the window, for the program
// to switch between.
func Register(w *gunim.Window, all []Themed) {
	for _, t := range all {
		w.RegisterTheme(t.Theme)
	}
}

// Marks are the colours of the rings, from the theme's terminal
// colours: an agent's, another window's, and the guest's of a window
// shared with a link, which is the token Guest too.
type Marks struct{ Agent, Watched, Guest color.NRGBA }

// MarksOf are the rings' colours in a palette.
func MarksOf(p vt.Palette) Marks {
	// Lifted towards whichever of black and white the ground is not.
	black, white := color.RGBA{A: 0xff}, color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	far := black
	if grid.Contrast(white, p.BG) >= grid.Contrast(black, p.BG) {
		far = white
	}
	nrgba := func(c color.RGBA) color.NRGBA { return color.NRGBA{R: c.R, G: c.G, B: c.B, A: 0xff} }
	// The guest's is the bright yellow, moved only as far as reads on the
	// ground.
	guest := p.ANSI[11]
	for at := 1; at <= 6 && grid.Contrast(guest, p.BG) < 3; at++ {
		guest = grid.Blend(p.ANSI[11], far, at, 8)
	}
	return Marks{Agent: nrgba(p.ANSI[6]), Watched: nrgba(grid.Blend(p.ANSI[9], far, 2, 5)), Guest: nrgba(guest)}
}

// The room tokens a theme's Shape.Room scales, and the corners its
// Shape.Corners scales: gunim's own, and the sidebar's.
var (
	roomTokens = []theme.Token[float32]{
		widget.ButtonPadding, widget.ButtonHeight,
		widget.DialogPadding, widget.DialogGap, widget.DialogWidth,
		widget.FieldHeight, widget.FieldPadding,
		widget.MenuPadding, widget.MenuRowHeight, widget.MenuRowPadding, widget.MenuMargin, widget.MenubarHeight,
		widget.MenubarPadding, widget.MenubarInset,
		widget.PaletteRowHeight, widget.PaletteSpacing, widget.PaletteQueryHeight,
		widget.PaletteKeyHeight, widget.PaletteKeyWidth, widget.PaletteKeyPadding, widget.PaletteKeyGap,
		widget.ListSpacing, widget.FormGap, widget.Gap,
		widget.ControlHeight, widget.ControlGap, widget.TabHeight,
		widget.TableRowHeight, widget.TableHeaderHeight, widget.TableCellPadding, widget.RowInset, widget.ToastGap, widget.TilePadding, widget.TileGap,
		widget.SegmentedHeight, widget.SegmentedPadding,
		SidebarRow, SidebarPad, dock.BarHeight, widget.SideRowHeight,
	}
	cornerTokens = []theme.Token[float32]{
		widget.ButtonRadius, widget.DialogRadius, widget.CardRadius, widget.FieldRadius,
		widget.MenuRadius, widget.TooltipRadius, widget.RowRadius, widget.GroupRadius,
		widget.CheckRadius, widget.TileRadius, widget.ToolbarRadius, widget.GridChipRadius,
		widget.MenubarHotRadius, widget.PaletteKeyRadius,
	}
	// roomInsets are the room tokens with a side each: every side is
	// scaled alike.
	roomInsets = []theme.Token[geom.Insets]{widget.TabPadding}
)

// TextBase is the size of the window's words before a theme's shape or
// its edits scale them: a point under gunim's own, as a desktop
// window's words are.
const TextBase float32 = 13

// Measures of the sidebar a theme's Shape scales.
var (
	// SidebarRow is how tall a sidebar row is, and SidebarPad the room
	// at either end of it.
	SidebarRow = theme.Length("kakel.sidebar.row", 28)
	SidebarPad = theme.Length("kakel.sidebar.pad", 12)
)

// shapeOf is a theme's Shape as settings: gunim's corners and room
// scaled from their defaults, and the size of the window's words.
func shapeOf(t themes.Theme) ([]theme.Entry, error) {
	s := t.Shape
	if s == nil {
		return nil, nil
	}
	var out []theme.Entry
	scale := func(name string, v *float64, least, most float64, tokens []theme.Token[float32]) error {
		if v == nil {
			return nil
		}
		if *v < least || *v > most {
			return fmt.Errorf("%s: shape: %s is %v, and it runs from %v to %v", t.Name, name, *v, least, most)
		}
		for _, tok := range tokens {
			out = append(out, theme.Set(tok, tok.Default()*float32(*v)))
		}
		return nil
	}
	if err := errors.Join(scale("corners", s.Corners, 0, 3, cornerTokens), scale("room", s.Room, 0.5, 2, roomTokens)); err != nil {
		return nil, err
	}
	if s.Room != nil {
		k := float32(*s.Room)
		for _, tok := range roomInsets {
			in := tok.Default()
			out = append(out, theme.Set(tok, geom.Insets{Top: in.Top * k, Right: in.Right * k, Bottom: in.Bottom * k, Left: in.Left * k}))
		}
	}
	if s.Text != nil {
		size := float32(*s.Text)
		if size < 9 || size > 24 {
			return nil, fmt.Errorf("%s: shape: text is %v, and it runs from 9 to 24", t.Name, *s.Text)
		}
		// Every size of words, and every row sized by them, in step with
		// it, as gunim scales them for the user's text size.
		out = append(out, theme.Set(theme.TextScale, size/TextBase))
	}
	return out, nil
}

// motionOf is a theme's Motion as settings: every animation gunim and
// kakel draw, near enough instant for "still", with a bounce for
// "lively", and as they are for "calm".
func motionOf(t themes.Theme) ([]theme.Entry, error) {
	var quick, settle, bounce anim.Spring
	switch t.Motion {
	case "", themes.MotionCalm:
		return nil, nil
	case themes.MotionStill:
		// Not quite none: a change that is seen to happen is still read
		// as one, where a jump reads as a flicker.
		quick = anim.Spring{Response: 0.04, Damping: 1}
		settle, bounce = quick, quick
	case themes.MotionLively:
		quick = anim.Spring{Response: 0.3, Damping: 0.62}
		settle = anim.Spring{Response: 0.5, Damping: 0.6}
		bounce = anim.Spring{Response: 0.45, Damping: 0.42}
	default:
		return nil, fmt.Errorf("%s: motion is %q. Write %q, %q or %q", t.Name, t.Motion, themes.MotionStill, themes.MotionCalm, themes.MotionLively)
	}
	return []theme.Entry{
		theme.Set(widget.Quick, quick), theme.Set(widget.Settle, settle), theme.Set(widget.Bounce, bounce),
		theme.Set(widget.Reflow, quick), theme.Set(widget.Crossfade, settle), theme.Set(widget.HeroMotion, settle),
		theme.Set(widget.TileMotion, settle), theme.Set(widget.DragGhostTrail, quick),
		theme.Set(dock.Slide, settle), theme.Set(dock.Glide, quick),
		theme.Set(theme.Switch, settle),
	}, nil
}

// Over returns all with entries set over each theme and its content,
// as the user's settings set over every theme. Plain stays without
// them, as the theme editor's base.
func Over(all []Themed, entries ...theme.Entry) []Themed {
	if len(entries) == 0 {
		return all
	}
	out := make([]Themed, len(all))
	for i, t := range all {
		t.Theme, t.Content = t.Theme.With(entries...), t.Content.With(entries...)
		out[i] = t
	}
	return out
}
