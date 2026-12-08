package view

import (
	"image/color"
	"slices"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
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

// Measures of the pages, as gunim has no token for them.
var (
	// pageWidth is the widest a page's column goes, so a wide window
	// does not stretch its lines past reading. It grows with the text.
	pageWidth = theme.TextRow("kakel.sharing.page.width", 980)
	// sectionPad is the room above and under a section, its rule under
	// that.
	sectionPad = theme.Insets("kakel.sharing.section.pad", geom.Insets{Top: 18, Bottom: 18})
	// headPad is the room under a page's head and status line.
	headPad = theme.Insets("kakel.sharing.head.pad", geom.Insets{Bottom: 6})
	// belowPad is the room over what folds in under a choice, and
	// foldersPad over the folders a share gives, under its panes.
	belowPad   = theme.Insets("kakel.sharing.below.pad", geom.Insets{Top: 6})
	foldersPad = theme.Insets("kakel.sharing.folders.pad", geom.Insets{Top: 14})
	// pickRoom is the room above and under a pane or folder under the
	// window it is in; it stands in from the left as far as a
	// checkbox's label (pickIndent).
	pickRoom = theme.Insets("kakel.sharing.pick.pad", geom.Insets{Top: 3, Bottom: 3})
	// ruleRoom is the room round a rule between two windows in a list.
	ruleRoom = theme.Insets("kakel.sharing.rule.room", geom.Insets{Top: 6, Bottom: 10})
	// codePad is the room inside the box a code stands in.
	codePad = theme.Insets("kakel.sharing.code.pad", geom.Insets{Left: 10, Right: 10, Top: 4, Bottom: 4})
)

// pageColumn is a page's content, down from the top, no wider than
// pageWidth in the theme at each layout.
func pageColumn(parts ...gunim.Node) gunim.Node {
	col := widget.Column(parts...)
	col.Cross = widget.CrossStretch
	s := widget.NewSized(col, 0, 0)
	s.WidthFrom = pageWidth
	r := widget.Row(s)
	r.Justify = widget.JustifyStart
	return r
}

// pickIndent is n under the window it is in, lined up with a checkbox's
// label: in past its box and the gap after it, in the theme at each
// layout, with pickRoom above and below.
type pickIndent struct{ n gunim.Node }

// Children implements [gunim.Composite].
func (p *pickIndent) Children() []gunim.Node { return []gunim.Node{p.n} }

// Layout implements [gunim.Node].
func (p *pickIndent) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	room := pickRoom.Get(f.Theme)
	left := room.Left + widget.CheckSize.Get(f.Theme) + widget.ControlGap.Get(f.Theme)
	cs := c
	cs.Max.W, cs.Min.W = max(0, c.Max.W-left-room.Right), max(0, c.Min.W-left-room.Right)
	cs.Min.H = max(0, c.Min.H-room.Top-room.Bottom)
	if c.Max.H > 0 {
		cs.Max.H = max(0, c.Max.H-room.Top-room.Bottom)
	}
	k := kids.At(0)
	size := k.Layout(cs)
	k.Place(geom.Pt(left, room.Top))
	return c.Constrain(geom.Sz(size.W+left+room.Right, size.H+room.Top+room.Bottom))
}

// Paint implements [gunim.Node].
func (p *pickIndent) Paint(pt *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	kids.At(0).Paint(pt)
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
// label, below goes under that, the whole width, and end at the end of
// the label and what it does, as a button that goes with the choice.
func option(box *widget.Checkbox, detail string, below gunim.Node, end ...gunim.Node) gunim.Node {
	box.Detail, box.Below = detail, below
	switch len(end) {
	case 0:
	case 1:
		box.End = end[0]
	default:
		r := widget.Row(end...)
		r.Cross, r.Gap = widget.CrossCenter, settingsButtons
		box.End = r
	}
	return box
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

// shareHead is the head of a share's page: its title, its state in a
// badge, its switch, and the line under them saying how it is now. A
// share's page and an agent share's page have the same one, so as a
// share turns into an agent's, or back, the head stays still and only
// the page under it changes.
type shareHead struct {
	title *widget.Label
	state *widget.Badge
	on    *widget.Switch
	// held waits for the app to have a click on the switch, so a state
	// sent before it does not flip the switch back.
	held   *waiter
	status *stateLine
	node   gunim.Node
}

// newShareHead is the head of the page of share id, called name.
func newShareHead(e *edits, id, name string) *shareHead {
	// The badge beside it says On or Off; the switch says nothing more.
	h := &shareHead{title: widget.NewLabel(name), state: stateBadge(), on: widget.NewSwitch(""), held: e.hold(), status: newStateLine()}
	// The name made up follows what the share gives, and fades to it.
	h.title.Fades = true
	h.on.OnChange = heldChange(h.held, func(v bool, u *gunim.UI) gunim.Intent { return app.TurnShare{ID: id, On: v} })
	h.node = folded(pageHead(h.title, h.state, h.on), h.status.node)
	return h
}

// show shows title, the badge's words and ink, the switch at on once
// the app has its last click, and says under them, after a dot in the
// badge's ink, lit while live.
func (h *shareHead) show(title, badge string, ink theme.Token[color.NRGBA], on, live bool, says string, u *gunim.UI) {
	h.title.Text = title
	h.state.Text, h.state.Ink = badge, ink
	h.on.Tooltip = "Turn " + title + " on or off"
	setHeld(h.on, h.held, on, u)
	h.status.show(says, ink, live)
}

// choiceRow is a setting's title, with detail under it in the faint ink,
// and its control at the row's end, compact: the title above it where
// the row runs short. detail's words may change as the setting does.
func choiceRow(title string, detail *widget.Label, control gunim.Node) gunim.Node {
	t := widget.NewLabel(title)
	text := widget.Column(t, detail)
	text.Cross, text.Gap = widget.CrossStretch, settingsDetail
	r := widget.NewLabelled(text, control)
	r.Gap = settingsControl
	return r
}

// nearRow is a short setting's name with its control right after it,
// rather than at the far end of a wide page; where the row runs short,
// the name stands above the control, whole.
func nearRow(title string, control gunim.Node) gunim.Node {
	l := widget.NewLabelled(widget.NewLabel(title), control)
	l.Whole, l.Gap = true, settingsControl
	return near(l)
}

// near keeps l to the width it needs, at the start of the row, so its
// control stands right after its lead rather than at the far end.
func near(l *widget.Labelled) gunim.Node {
	sp := widget.NewSpacer()
	r := widget.Row(l, sp).Grow(sp, 1)
	r.Cross = widget.CrossStart
	return r
}

// facts are a few short facts in a card, each a faint word and what it
// says, as Where, Who and What, the words lined up after the widest.
type facts struct {
	form   *widget.Form
	values []*widget.Label
}

func newFacts(names ...string) *facts {
	f := &facts{form: widget.NewForm()}
	for _, n := range names {
		v := widget.NewLabel("")
		v.Fades = true
		f.values = append(f.values, v)
		f.form.Add(n, v)
	}
	// The words that name each fact are faint, what it says in ink.
	for _, k := range f.form.Children() {
		if l, ok := k.(*widget.Label); ok && !slices.Contains(f.values, l) {
			l.Color = look.Faint
		}
	}
	return f
}

// show says says, a fact each, in order.
func (f *facts) show(says ...string) {
	for i, v := range f.values {
		if i < len(says) {
			v.Text = says[i]
		}
	}
}
