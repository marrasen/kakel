package phoneview

import (
	"image/color"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/look"
)

// listScreen is the user's computers: a card for each, under a bar.
type listScreen struct {
	filling
	cards *widget.List
	// hub says what is wrong with the hub, over the cards, and note says
	// quietly what the browser keeps, under them.
	hub, hubSays, note *widget.Label
	hubFold, noteFold  *widget.Fold
	// empty and under stand in the list while it has no cards.
	empty, under *widget.Label
}

func newListScreen() *listScreen {
	l := &listScreen{cards: widget.NewList(), hub: fading(""), hubSays: fading(""), note: fading(""),
		empty: fading(lookingTitle), under: fading("")}
	l.hub.Face = widget.BoldFont
	l.hubSays.Color, l.note.Color, l.under.Color = look.Faint, look.Faint, look.Faint
	l.note.Size = widget.CaptionSize
	l.empty.Face = widget.BoldFont
	hub := widget.Column(l.hub, l.hubSays)
	hub.Gap, hub.Cross = cardGap, widget.CrossStretch
	// The room between the hub's card, or the note, and the cards is in
	// their folds: folded away, they take none.
	hubPad := widget.NewPad(widget.NewCard(hub))
	hubPad.Padding = hubUnder
	notePad := widget.NewPad(l.note)
	notePad.Padding = noteOver
	l.hubFold = widget.NewFold(hubPad, false)
	l.noteFold = widget.NewFold(notePad, false)
	empty := widget.Column(l.empty, l.under)
	empty.Gap, empty.Cross = cardGap, widget.CrossStretch
	l.cards.SetEmpty(empty, nil)
	col := widget.Column(l.hubFold, l.cards, l.noteFold)
	col.Cross = widget.CrossStretch
	bar := widget.NewTopBar(listTitle)
	pad := widget.NewPad(col)
	pad.Padding = listPad
	scroll := widget.NewScroll(pad)
	bar.Lifts(scroll)
	l.body = screenOf(bar, scroll)
	return l
}

func (l *listScreen) update(st State, u *gunim.UI) {
	if st.Hub != "" {
		setText(l.hub, st.Hub, u)
		setText(l.hubSays, st.HubSays, u)
	}
	l.hubFold.SetOpen(st.Hub != "", u)
	if st.Note != "" {
		setText(l.note, st.Note, u)
	}
	l.noteFold.SetOpen(st.Note != "", u)
	if st.Empty != "" {
		setText(l.empty, st.Empty, u)
		setText(l.under, st.Under, u)
	}
	widget.Sync(l.cards, u, st.Cards,
		func(c Card) widget.Key { return widget.Key(c.ID) },
		newCard,
		func(c *card, s Card, u *gunim.UI) { c.set(s, u) })
}

// The dots' colours: on, being reached, and asking for something.
var (
	dotOff  = theme.Color("kakel.phone.dot.off", color.NRGBA{R: 0x8a, G: 0x93, B: 0xa6, A: 0xff})
	dotBusy = theme.Color("kakel.phone.dot.busy", color.NRGBA{R: 0xe0, G: 0xa1, B: 0x3a, A: 0xff})
	dotAsks = theme.Color("kakel.phone.dot.asks", color.NRGBA{R: 0x5e, G: 0x9c, B: 0xff, A: 0xff})
)

// dotInk is the colour of a dot that stands as d.
func dotInk(d Dot) theme.Token[color.NRGBA] {
	switch d {
	case DotOn:
		return widget.StatusOn
	case DotBusy:
		return dotBusy
	case DotAsks:
		return dotAsks
	}
	return dotOff
}

// card is one computer: its dot and name, and under them its terminals
// with New terminal while it is reached, or what it says while it isn't.
type card struct {
	holder
	id   string
	dot  *widget.StatusDot
	name *widget.Label
	// says is what it says, with link under it, in saysFold; terms are
	// its terminals and New terminal, in termsFold.
	says                *widget.Label
	link                *widget.Link
	linkFold            *widget.Fold
	saysFold, termsFold *widget.Fold
	terms               *widget.List
	newRow              *widget.ListRow
	linked              Link
	dotIs               Dot
}

// newKey is New terminal's key among a computer's terminals.
const newKey = "\x00new"

func newCard(s Card) *card {
	c := &card{id: s.ID, dot: widget.NewStatusDot(dotInk(s.Dot)), name: fading(s.Name), says: fading(s.Says),
		link: widget.NewLink(s.LinkWords), terms: widget.NewList()}
	c.name.Face = widget.BoldFont
	c.says.Color = look.Faint
	c.link.OnClick = func(*gunim.UI) gunim.Intent {
		switch c.linked {
		case LinkPIN:
			return PINAsked{}
		case LinkRetry:
			return Retry{Comp: c.id}
		case LinkConnect:
			return Connect{Comp: c.id}
		}
		return nil
	}
	c.linked, c.dotIs = s.Link, s.Dot
	c.newRow = widget.NewListRow(newTermRow, "")
	c.newRow.Lead, c.newRow.Plain = icon.Plus, true
	// The card's own fill under the +, so it reads as the drawing's
	// plain + beside the words.
	c.newRow.LeadInk, c.newRow.LeadFill = widget.Accent, widget.CardFill
	c.newRow.OnClick = widget.Sends(NewTerm{Comp: s.ID})
	// The dot stands as wide as a row's icon, so the name and the rows'
	// words start at one left edge.
	head := widget.Row(widget.NewSized(c.dot, rowLead, 0), c.name)
	head.Gap, head.Cross = sayGap, widget.CrossCenter
	head.Grow(c.name, 1)
	c.linkFold = widget.NewFold(c.link, s.Link != LinkNone)
	under := widget.Column(c.says, c.linkFold)
	under.Gap, under.Cross = cardGap, widget.CrossStart
	c.saysFold = widget.NewFold(under, s.Says != "")
	c.termsFold = widget.NewFold(widget.NewThemed(c.terms, termRows), s.Open)
	col := widget.Column(head, c.saysFold, c.termsFold)
	col.Gap, col.Cross = cardGap, widget.CrossStretch
	c.body = widget.NewCard(col)
	c.syncTerms(s, nil)
	return c
}

// set shows s: what changed fades, folds and glides to it.
func (c *card) set(s Card, u *gunim.UI) {
	setText(c.name, s.Name, u)
	if c.dotIs != s.Dot {
		c.dotIs, c.dot.Ink = s.Dot, dotInk(s.Dot)
		u.Invalidate()
	}
	if s.Says != "" {
		setText(c.says, s.Says, u)
	}
	c.saysFold.SetOpen(s.Says != "", u)
	if s.Link != LinkNone {
		c.linked = s.Link
		if c.link.Text != s.LinkWords {
			c.link.Text = s.LinkWords
			u.Invalidate()
		}
	}
	c.linkFold.SetOpen(s.Link != LinkNone, u)
	c.termsFold.SetOpen(s.Open, u)
	if s.Open {
		c.syncTerms(s, u)
	}
}

// hubUnder is the room under the hub's card, and noteOver over the note.
var (
	hubUnder = theme.Insets("kakel.phone.hub.under", geom.Insets{Bottom: 12})
	// listPad is the room round the cards: the bar is room enough over
	// them.
	listPad  = theme.Insets("kakel.phone.list.pad", geom.Insets{Left: 16, Right: 16, Bottom: 16})
	noteOver = theme.Insets("kakel.phone.note.over", geom.Insets{Top: 12})
)

// rowLead is the width of a row's icon, and of the dot beside a
// computer's name.
const rowLead = 24

// termRows are the rows of a card's terminals: as tall as a finger needs
// and no more, with one size of icon, and their words on the name's left
// edge.
var termRows = theme.Make("kakel.phone.rows",
	// 48 dp at the page's own text size: a line of it and the room over
	// and under it. A row grows past that only for larger text.
	theme.Set(widget.ListRowHeight, 0),
	theme.Set(widget.ListRowLeadSize, rowLead),
	theme.Set(widget.ListRowPadding, 0),
	theme.Set(widget.ListRowPadY, 9),
	theme.Set(widget.ListRowGap, sayGap.Default()),
)

// termRow is a row of a computer's list: a terminal, or New terminal.
type termRow struct {
	Row
	isNew bool
}

// syncTerms shows s's terminals, and New terminal after them.
func (c *card) syncTerms(s Card, u *gunim.UI) {
	rows := make([]termRow, 0, len(s.Terms)+1)
	for _, r := range s.Terms {
		rows = append(rows, termRow{Row: r})
	}
	rows = append(rows, termRow{Row: Row{ID: newKey}, isNew: true})
	widget.Sync(c.terms, u, rows,
		func(r termRow) widget.Key { return widget.Key(r.ID) },
		func(r termRow) *widget.ListRow {
			if r.isNew {
				return c.newRow
			}
			row := widget.NewListRow(r.Title, "")
			row.End, row.Plain, row.Fades = r.End, true, true
			// Its icon says it is a terminal, to be tapped.
			row.Lead, row.LeadInk, row.LeadFill = icon.Terminal, look.Faint, widget.CardFill
			row.OnClick = widget.Sends(OpenTerm{Comp: c.id, ID: r.ID})
			return row
		},
		func(row *widget.ListRow, r termRow, u *gunim.UI) {
			if r.isNew {
				return
			}
			if row.Title != r.Title || row.End != r.End {
				row.Title, row.End = r.Title, r.End
				u.Invalidate()
			}
		})
}
