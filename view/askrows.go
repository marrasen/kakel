package view

import (
	"slices"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
)

// askRowGap is the room between a question's rows to tick.
var askRowGap = theme.Length("kakel.ask.row.gap", 8)

// wideBody is a wide question's body: its text, and its form under it, whose
// first field the dialog gives the keyboard. In a question that stays, the
// strip along its right edge is kept clear for the dialog's scrollbar, whether
// it scrolls or not.
type wideBody struct {
	*widget.Flex
	form *widget.Form
	// more folds open over it, nil for a question that closes as it is
	// answered.
	more *askMore
}

// Layout implements [gunim.Node].
func (b *wideBody) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	if b.more == nil {
		return b.Flex.Layout(c, f, kids)
	}
	strip := widget.ScrollbarGrabWidth.Get(f.Theme) + 2*widget.ScrollbarInset.Get(f.Theme)
	if c.Max.W > strip {
		c.Max.W -= strip
	}
	c.Min.W = max(0, c.Min.W-strip)
	s := b.Flex.Layout(c, f, kids)
	return geom.Sz(s.W+strip, s.H)
}

// Focusables are the form's, and those of what is folded open over it.
func (b *wideBody) Focusables() []gunim.Node {
	var out []gunim.Node
	if b.more != nil {
		out = append(b.more.later.focusables(), b.more.list.focusables()...)
	}
	out = append(out, b.form.Focusables()...)
	if b.more != nil {
		out = append(out, b.more.ticks...)
	}
	return out
}

// askMore is what changes in a question that stays open (app.Ask.Stays): each
// part folds open and shut over the rest, at the top, where it is in view
// however small the window is.
type askMore struct {
	// q is the question as it is now.
	q             app.Ask
	d             *widget.Dialog
	problem, busy *widget.Label
	problemF      *widget.Fold
	busyF         *widget.Fold
	ticks         []gunim.Node
	list, later   *askPart
}

// newAskMore makes the parts of q that may change.
func newAskMore(q app.Ask) *askMore {
	m := &askMore{q: q, problem: fadingLabel(q.Problem), busy: fadingLabel(q.Busy)}
	m.problem.Color, m.busy.Color = widget.DialogDangerInk, look.Faint
	m.problemF, m.busyF = widget.NewFold(m.problem, q.Problem != ""), widget.NewFold(m.busy, q.Busy != "")
	m.later, m.list = newAskPart(q.ID, q.Later), newAskPart(q.ID, q.List)
	return m
}

func fadingLabel(s string) *widget.Label {
	l := widget.NewLabel(s)
	l.Fades = true
	return l
}

// parts are the parts, from the top.
func (m *askMore) parts() []gunim.Node {
	return []gunim.Node{m.problemF, m.busyF, m.later.fold, m.list.fold}
}

// answer puts what the open part holds in ans.
func (m *askMore) answer(ans app.AskAnswered) app.AskAnswered {
	if m.later.fold.Open() {
		ans.Later, ans.Rows = m.later.field.Text(), m.later.ticked()
	} else if m.list.fold.Open() {
		ans.Rows = m.list.ticked()
	}
	return ans
}

// topFirst is how long the view has to go to the top before a long part over it
// folds shut: what is in view would be past the end before it got there.
const topFirst = 200 * time.Millisecond

// update has the dialog show q as it is now. A part that shuts keeps its
// words until it is gone.
func (m *askMore) update(q app.Ask, u *gunim.UI) {
	m.q = q
	if ok := m.d.OK(); ok != nil {
		ok.Disabled = m.waits(q)
	}
	u.Invalidate()
	if m.later.fold.Open() && !q.Later.Open && m.cut(u) {
		u.Reveal(m.problemF)
		u.After(topFirst, m.show)
		return
	}
	m.show(u)
}

// show has the parts be as m.q says.
func (m *askMore) show(u *gunim.UI) {
	q := m.q
	// What is new is said at the top, which may be out of sight by now. The
	// view goes to the top itself: a part that opens may lie under one that is
	// still shrinking away.
	fresh := false
	set := func(f *widget.Fold, l *widget.Label, s string) {
		if s != "" {
			fresh = fresh || !f.Open() || l.Text != s
			l.Text = s
		}
		f.SetOpen(s != "", u)
	}
	set(m.busyF, m.busy, q.Busy)
	set(m.problemF, m.problem, q.Problem)
	for _, p := range []struct {
		part *askPart
		q    app.AskPart
	}{{m.list, q.List}, {m.later, q.Later}} {
		opens, rows := p.part.update(p.q, u)
		if opens && p.part.prompt {
			u.Focus(p.part.field)
		}
		fresh = fresh || opens || rows
	}
	if fresh && m.cut(u) {
		u.Reveal(m.problemF)
	}
	u.Invalidate()
}

// cut reports whether some of the question is out of sight. With all of it in
// view there is nothing to scroll to, and the dialog's scroll, which wasn't
// given a height yet, would go there once there is.
func (m *askMore) cut(u *gunim.UI) bool {
	body, ok := u.Bounds(m.d.Body)
	foot, shown := u.Bounds(m.d.OK())
	head, _ := u.Bounds(m.d)
	return ok && shown && (body.Max.Y > foot.Min.Y || body.Min.Y < head.Min.Y)
}

// waits reports whether q takes no yes now.
func (m *askMore) waits(q app.Ask) bool {
	return q.Busy != "" || q.Later.Open && q.Later.Wait || q.List.Open && q.List.Wait
}

// askPart is a part of a question (app.AskPart): its words, its field, and
// rows to tick.
type askPart struct {
	id    uint64
	fold  *widget.Fold
	text  *widget.Label
	field *widget.TextField
	// prompt says it has the field.
	prompt bool
	// hold holds the rows shown, in rowsF: others take their place as those
	// shrink away.
	hold  *widget.Flex
	rowsF *widget.Fold
	rows  []*askRow
	was   []app.AskRow
}

// askRow is a row, and its box.
type askRow struct {
	app.AskRow
	box *widget.Checkbox
	// note says app.AskRow.Note, nil for none: other words fade in.
	note *widget.Label
}

func newAskPart(id uint64, p app.AskPart) *askPart {
	m := &askPart{id: id, text: fadingLabel(p.Text), field: widget.NewTextField(), prompt: p.Prompt != ""}
	col := []gunim.Node{m.text}
	if m.prompt {
		m.field.Secret = true
		m.field.Placeholder = "The sheet, or the code on it"
		// A row, and no form: a form has the view follow its field, and what
		// is said over it is to be in view (askMore.update).
		row := widget.Row(widget.NewLabel(p.Prompt), m.field)
		row.Cross = widget.CrossCenter
		col = append(col, row.Grow(m.field, 1))
	}
	var rows []gunim.Node
	if m.build(p.Rows, true) {
		rows = append(rows, m.rowsF)
	}
	m.hold = widget.Column(rows...)
	m.hold.PartGaps = true
	all := widget.Column(append(col, m.hold)...)
	all.Gap, all.PartGaps = widget.FormGap, true
	m.fold = widget.NewFold(all, p.Open)
	return m
}

// build makes the boxes of rows, in a fold of their own, open or to grow in,
// and reports whether there are any.
func (m *askPart) build(rows []app.AskRow, open bool) bool {
	m.was, m.rows, m.rowsF = rows, nil, nil
	if len(rows) == 0 {
		return false
	}
	// Each heading starts a group, with more room between those.
	var groups, col []gunim.Node
	group := func() {
		if len(col) > 0 {
			g := widget.Column(col...)
			g.Gap = askRowGap
			groups, col = append(groups, g), nil
		}
	}
	for i, r := range rows {
		if r.Head != "" {
			group()
			col = append(col, m.head(rows[i:], i))
		}
		c := widget.NewCheckbox(r.Label)
		c.Detail, c.Disabled = r.Detail, r.Fixed
		row := &askRow{AskRow: r, box: c}
		var below []gunim.Node
		if r.Note != "" {
			row.note = fadingLabel(r.Note)
			row.note.Color = widget.Placeholder
			below = append(below, row.note)
		}
		if r.Warn != "" {
			w := widget.NewLabel(r.Warn)
			w.Color = widget.ToastWarningInk
			below = append(below, w)
		}
		switch len(below) {
		case 0:
		case 1:
			c.Below = below[0]
		default:
			c.Below = widget.Column(below...)
		}
		c.SetChecked(r.Ticked, nil)
		m.rows = append(m.rows, row)
		col = append(col, c)
	}
	for _, row := range m.rows {
		row.box.OnChange = func(_ bool, u *gunim.UI) gunim.Intent { return m.changed(u, row) }
	}
	m.follow(nil)
	group()
	list := widget.Column(groups...)
	list.Gap = widget.FormGap
	m.rowsF = widget.NewFold(list, open)
	m.rowsF.Comes = !open
	return true
}

// mostTicked is how many rows under a heading are ticked one by one: over
// more, a button takes them all.
const mostTicked = 4

// head is the heading over the first of rows, the one at index at, with a
// button that unticks all under it where they are many.
func (m *askPart) head(rows []app.AskRow, at int) gunim.Node {
	l := widget.NewLabel(rows[0].Head)
	l.Face, l.Color = widget.BoldFont, widget.Ink
	n, free := 1, 0
	for n < len(rows) && rows[n].Head == "" {
		n++
	}
	for _, r := range rows[:n] {
		if !r.Fixed && r.Ticked {
			free++
		}
	}
	if free <= mostTicked {
		return l
	}
	b := widget.NewButton("Untick all")
	b.Ghost = true
	b.OnClick = func(u *gunim.UI) gunim.Intent {
		var off []*askRow
		for _, r := range m.rows[at : at+n] {
			if !r.Fixed && r.box.Checked() {
				r.box.SetChecked(false, u)
				off = append(off, r)
			}
		}
		return m.changed(u, off...)
	}
	row := widget.Row(l, b)
	row.Justify, row.Cross = widget.JustifyBetween, widget.CrossCenter
	return row
}

// follow has the rows that go with another (app.AskRow.With) be as it is.
// changed are those just ticked or unticked.
func (m *askPart) follow(u *gunim.UI, changed ...*askRow) {
	for _, r := range m.rows {
		if r.With == "" || r.Fixed {
			continue
		}
		i := slices.IndexFunc(m.rows, func(x *askRow) bool { return x.ID == r.With })
		if i < 0 {
			continue
		}
		on := m.rows[i].box.Checked()
		if !on {
			r.box.SetChecked(false, u)
		} else if slices.Contains(changed, m.rows[i]) {
			r.box.SetChecked(true, u)
		}
		r.box.Disabled = !on
	}
}

// changed tells the program which rows are ticked, after the user ticked or
// unticked rows.
func (m *askPart) changed(u *gunim.UI, rows ...*askRow) gunim.Intent {
	m.follow(u, rows...)
	return app.AskAnswered{ID: m.id, Ticking: true, Rows: m.ticked()}
}

// ticked are the IDs of the rows that are.
func (m *askPart) ticked() []string {
	out := []string{}
	for _, r := range m.rows {
		if r.box.Checked() {
			out = append(out, r.ID)
		}
	}
	return out
}

// focusables are what Tab moves through, while it is open.
func (m *askPart) focusables() []gunim.Node {
	if !m.fold.Open() {
		return nil
	}
	var out []gunim.Node
	if m.prompt {
		out = append(out, m.field)
	}
	for _, r := range m.rows {
		if !r.box.Disabled {
			out = append(out, r.box)
		}
	}
	return out
}

// update has it show p, and reports whether that opens it, and whether it has
// other rows. What the user ticked stays while the rows are the same ones.
func (m *askPart) update(p app.AskPart, u *gunim.UI) (opens, fresh bool) {
	opens = p.Open && !m.fold.Open()
	if !p.Open {
		// It keeps its words until it is gone.
		m.fold.SetOpen(false, u)
		return false, false
	}
	if p.Text != "" {
		m.text.Text = p.Text
	}
	if opens || !slices.EqualFunc(p.Rows, m.was, func(a, b app.AskRow) bool {
		a.Ticked, b.Ticked = false, false
		if a.Note != "" && b.Note != "" {
			// The row says the new one in the place of the old.
			a.Note, b.Note = "", ""
		}
		return a == b
	}) {
		if old := m.rowsF; old != nil {
			old.Comes = true
			u.Remove(old)
		}
		fresh = true
		if m.build(p.Rows, false) {
			u.Insert(m.hold, m.rowsF)
		}
	} else {
		for i, r := range p.Rows {
			if row := m.rows[i]; row.note != nil {
				row.Note, row.note.Text = r.Note, r.Note
			}
		}
		m.was = p.Rows
	}
	m.fold.SetOpen(true, u)
	return opens, fresh
}
