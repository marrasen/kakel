package view

import (
	"image/color"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/look"
)

// How the Sharing pane's pages are put together, from gunim's widgets
// alone: a head with the page's title, its state in a badge and its
// switch; a line under it saying how it is now, after a dot in the
// state's colour; then sections, each its title and what it is for
// beside its choices on a wide page and above them on a narrow one, a
// rule under each. A choice is a checkbox with what it does under its
// label, what goes with it under that, folding in and out as it is
// ticked, and its button at the row's end.

// One-off measures of the pages, as gunim has no token for them.
var (
	// pageWidth is the widest a page's column goes, so a wide window
	// does not stretch its lines past reading.
	pageWidth = theme.Fixed[float32](980)
	// sectionPad is the room above and under a section, its rule under
	// that.
	sectionPad = theme.Fixed(geom.Insets{Top: 18, Bottom: 18})
	// headPad is the room under a page's head and status line.
	headPad = theme.Fixed(geom.Insets{Bottom: 6})
	// belowPad is the room over what folds in under a choice, and
	// foldersPad over the folders a share gives, under its panes.
	belowPad   = theme.Fixed(geom.Insets{Top: 6})
	foldersPad = theme.Fixed(geom.Insets{Top: 14})
	// pickPad is the room round a pane or folder under the window it is
	// in, lined up with a checkbox's label.
	pickPad = theme.Fixed(geom.Insets{Left: 26, Top: 3, Bottom: 3})
	// ruleRoom is the room round a rule between two windows in a list.
	ruleRoom = theme.Fixed(geom.Insets{Top: 6, Bottom: 10})
	// codePad is the room inside the box a code stands in.
	codePad = theme.Fixed(geom.Insets{Left: 10, Right: 10, Top: 4, Bottom: 4})
)

// pageColumn is a page's content, down from the top, no wider than
// pageWidth.
func pageColumn(parts ...gunim.Node) gunim.Node {
	col := widget.Column(parts...)
	col.Cross = widget.CrossStretch
	s := widget.NewSized(col, pageWidth.Get(nil), 0)
	r := widget.Row(s)
	r.Justify = widget.JustifyStart
	return r
}

// pageHead is a page's title, in the heading's size, with state after
// it where there is one, and end at the row's end, as a switch.
func pageHead(title *widget.Label, state *widget.Badge, end ...gunim.Node) gunim.Node {
	title.Face, title.Size = widget.BoldFont, widget.HeadingSize
	kids := []gunim.Node{title}
	if state != nil {
		kids = append(kids, state)
	}
	sp := widget.NewSpacer()
	kids = append(append(kids, sp), end...)
	r := widget.Row(kids...).Grow(sp, 1)
	r.Cross, r.Gap = widget.CrossCenter, settingsButtons
	return r
}

// stateBadge is the badge after a page's title that says how its share
// is: On, Off, or who is in.
func stateBadge() *widget.Badge {
	b := widget.NewBadge("")
	b.Dot = true
	return b
}

// stateLine is the line under a page's head: a dot in the state's
// colour, and what it says, faint.
type stateLine struct {
	dot  *widget.StatusDot
	says *widget.Label
	node gunim.Node
}

func newStateLine() *stateLine {
	s := &stateLine{dot: widget.NewStatusDot(look.Faint), says: faintLabel("")}
	s.says.Fades = true
	r := widget.Row(s.dot, s.says).Grow(s.says, 1)
	r.Cross, r.Gap = widget.CrossCenter, settingsButtons
	s.node = under(r, headPad)
	return s
}

// show says text after a dot in ink, with its halo while it is on.
func (s *stateLine) show(text string, ink theme.Token[color.NRGBA], on bool) {
	s.says.Text = text
	s.dot.Ink, s.dot.Halo = ink, on
}

// section is a part of a page: title, and about, what it is for, beside
// body on a wide page and above it on a narrow one, gliding between the
// two, with a rule under it.
func section(title, about string, body ...gunim.Node) gunim.Node {
	t := widget.NewLabel(title)
	t.Face = widget.BoldFont
	lead := []gunim.Node{t}
	if about != "" {
		lead = append(lead, faintLabel(about))
	}
	lc := widget.Column(lead...)
	lc.Cross, lc.Gap = widget.CrossStretch, settingsDetail
	bc := widget.Column(body...)
	bc.Cross, bc.Gap = widget.CrossStretch, widget.DialogGap
	l := widget.NewLabelled(lc, bc)
	l.LeadWidth, l.Gap = widget.LabelledLead, settingsControl
	b := widget.NewBox(l)
	b.Edge, b.Sides, b.Padding = widget.DividerInk, widget.EdgeBottom, sectionPad
	return b
}

// option is a choice ticked in box: detail says what it does under its
// label, below goes under that, and end at the row's end, level with the
// label and what it does, as a button that goes with the choice.
func option(box *widget.Checkbox, detail string, below gunim.Node, end ...gunim.Node) gunim.Node {
	box.Detail, box.Below = detail, below
	if len(end) == 0 {
		return box
	}
	r := widget.Row(append([]gunim.Node{box}, end...)...).Grow(box, 1)
	r.Cross, r.Gap = widget.CrossStart, settingsControl
	return r
}

// labelled is a few words standing for a choice that is not ticked, as
// People you know, bold, with what it is under it, and below that.
func labelled(title, detail string, below ...gunim.Node) gunim.Node {
	t := widget.NewLabel(title)
	t.Face = widget.BoldFont
	kids := []gunim.Node{t}
	if detail != "" {
		kids = append(kids, faintLabel(detail))
	}
	col := widget.Column(append(kids, below...)...)
	col.Cross, col.Gap = widget.CrossStretch, settingsDetail
	return col
}

// codeBox is a code standing in a field's box, in the mono face, a
// little larger than the words round it.
func codeBox(code *widget.Label) gunim.Node {
	code.Face, code.Size, code.NoWrap = widget.MonoFont, widget.DialogTitleSize, true
	b := widget.NewBox(code)
	b.Fill, b.Edge, b.Radius, b.Padding = widget.FieldFill, widget.FieldBorder, widget.FieldRadius, codePad
	return b
}

// dangerButton is a button that throws something away, quiet until
// pressed: red words on a red ring.
func dangerButton(label string) *widget.Button {
	b := widget.NewButton(label)
	b.Kind = widget.ButtonQuietDanger
	return b
}
