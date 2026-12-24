package view

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/words"
)

// Syncing the passwords, notes and SSH keys (#474), as the Secrets pane and Settings ›
// Network show it: the switch, a line of how it stands, the words to pick on
// the other computer while this one asks, and lines that ask for a look. In
// the pane, Recently deleted and the list of what a computer removed could
// read are pages that slide in over the list, with Back.

// syncSwitchLabel is what the switch is called, in the pane and in Settings.
const syncSwitchLabel = "Keep passwords, notes and SSH keys the same on my laptops and desktops"

// syncStripPad is the room round the switch over the list, in line with the
// bars.
var syncStripPad = theme.Insets("kakel.secrets.sync.pad", geom.Insets{Left: 12, Right: 12, Top: 10, Bottom: 10})

// syncBarPad is the room in the bar over a page of the pane.
var syncBarPad = theme.Insets("kakel.secrets.page.bar", geom.Insets{Left: 4, Right: 12, Top: 4, Bottom: 4})

// syncLine is how syncing stands: a dot in its tone, or a turning ring while
// something is being done, and words that fade from the ones before.
type syncLine struct {
	marks *widget.Pages
	dot   *widget.StatusDot
	spin  *widget.Icon
	says  *widget.Label
	fold  *widget.Fold
}

func newSyncLine() *syncLine {
	l := &syncLine{dot: widget.NewStatusDot(look.Faint), says: faintLabel("")}
	l.spin = widget.NewIcon(icon.LoaderCircle, "")
	l.spin.Color, l.spin.Spin = look.Faint, true
	l.marks = widget.NewPages(l.dot)
	l.says.Fades = true
	row := widget.Row(l.marks, l.says).Grow(l.says, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	l.fold = widget.NewFold(row, false)
	return l
}

// show says text in tone: "good", "unsure", "busy" or "" for neither. An
// empty text folds the line away, its words going with it.
func (l *syncLine) show(text, tone string, u *gunim.UI) {
	if text != "" {
		l.says.Text = text
		switch tone {
		case "good":
			l.dot.Ink, l.dot.Halo = widget.ToastSuccessInk, true
		case "unsure":
			l.dot.Ink, l.dot.Halo = widget.ToastWarningInk, false
		default:
			l.dot.Ink, l.dot.Halo = look.Faint, false
		}
		var mark gunim.Node = l.dot
		if tone == "busy" {
			mark = l.spin
		}
		l.marks.Show(mark, geom.Point{}, u)
	}
	l.fold.SetOpen(text != "", u)
}

// syncNews is a line that asks for a look, with its button, folding in while
// there is something to say.
type syncNews struct {
	kind   string
	says   *widget.Label
	button *widget.Button
	// close ends what button started, as the list showing only the items
	// kept twice: it folds in as button folds away, so neither renames.
	close             *widget.Button
	buttonAt, closeAt *widget.Fold
	fold              *widget.Fold
}

func newSyncNews(kind string, click func(*syncNews, *gunim.UI) gunim.Intent) *syncNews {
	n := &syncNews{kind: kind, says: widget.NewLabel(""), button: widget.NewButton("Show"), close: widget.NewButton("Close")}
	n.says.Fades = true
	n.button.Small, n.close.Small = true, true
	n.button.OnClick = func(u *gunim.UI) gunim.Intent { return click(n, u) }
	n.close.OnClick = n.button.OnClick
	n.buttonAt, n.closeAt = widget.NewFold(n.button, true), widget.NewFold(n.close, false)
	n.buttonAt.Axis, n.closeAt.Axis = widget.Horizontal, widget.Horizontal
	ic := widget.NewIcon(icon.Info, "")
	ic.Color = widget.ToastWarningInk
	row := widget.Row(ic, n.says, n.buttonAt, n.closeAt).Grow(n.says, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	n.fold = widget.NewFold(under(row, linkUnder), false)
	return n
}

// show says text, with button, or with Close where closing.
func (n *syncNews) show(text, button string, closing bool, u *gunim.UI) {
	if text != "" {
		n.says.Text = text
		if button != "" {
			n.button.Label = button
		}
		n.buttonAt.SetOpen(!closing, u)
		n.closeAt.SetOpen(closing, u)
	}
	n.fold.SetOpen(text != "", u)
}

// syncSwitch is the switch, with what is said under its name.
type syncSwitch struct {
	sw        *widget.Switch
	line      *syncLine
	words     *widget.Label
	wordsFold *widget.Fold
	node      gunim.Node
}

func newSyncSwitch() *syncSwitch {
	s := &syncSwitch{sw: widget.NewSwitch(""), line: newSyncLine(), words: ntMono("")}
	s.sw.Tooltip = syncSwitchLabel
	s.sw.OnChange = func(on bool, _ *gunim.UI) gunim.Intent {
		if on {
			return app.SecretsSyncOn{}
		}
		return app.SecretsSyncOff{}
	}
	s.words.Size, s.words.Fades = widget.HeadingSize, true
	s.wordsFold = widget.NewFold(under(s.words, linkUnder), false)
	text := widget.Column(widget.NewLabel(syncSwitchLabel), s.line.fold, s.wordsFold)
	text.Cross, text.Gap = widget.CrossStretch, settingsDetail
	// In a row even where it is narrow: the words wrap, and the switch stays
	// beside them.
	r := widget.Row(text, s.sw).Grow(text, 1)
	r.Cross, r.Gap = widget.CrossStart, settingsControl
	s.node = r
	return s
}

// show shows st; quiet leaves the line out, where rows under it say the same.
func (s *syncSwitch) show(st app.SecretsSync, quiet bool, u *gunim.UI) {
	s.sw.SetChecked(st.On, u)
	s.sw.Disabled = st.Locked || st.Busy != ""
	switch {
	case st.Busy != "":
		s.line.show(st.Busy, "busy", u)
	case quiet:
		s.line.show("", "", u)
	default:
		s.line.show(st.Line, st.Tone, u)
	}
	if st.Words != "" {
		s.words.Text = st.Words
	}
	s.wordsFold.SetOpen(st.Words != "" && st.Busy == "", u)
}

// secretsStrip is the switch and the lines asking for a look, over the
// Secrets pane's list, folding in while this kakel is a laptop or desktop in
// a network.
type secretsStrip struct {
	sw   *syncSwitch
	news []*syncNews
	fold *widget.Fold
}

func newSecretsStrip(p *secretsPane) *secretsStrip {
	s := &secretsStrip{sw: newSyncSwitch()}
	for _, kind := range []string{app.NewsLook, app.NewsTwice, app.NewsChange} {
		s.news = append(s.news, newSyncNews(kind, p.newsClicked))
	}
	parts := []gunim.Node{s.sw.node}
	for _, n := range s.news {
		parts = append(parts, n.fold)
	}
	col := folded(parts...)
	b := widget.NewBox(col)
	b.Padding, b.Edge, b.Sides = syncStripPad, widget.DividerInk, widget.EdgeBottom
	s.fold = widget.NewFold(b, false)
	return s
}

// show shows st; twice says the list shows only the items kept twice.
func (s *secretsStrip) show(st app.SecretsSync, twice bool, u *gunim.UI) {
	s.fold.SetOpen(st.Shown, u)
	s.sw.show(st, false, u)
	for _, n := range s.news {
		i := slices.IndexFunc(st.News, func(x app.SecretsNews) bool { return x.Kind == n.kind })
		if i < 0 {
			n.show("", "", false, u)
			continue
		}
		text, closing := st.News[i].Text, false
		if n.kind == app.NewsTwice && twice {
			// The list shows only those: Close shows all of it again.
			text, closing = "The list shows only the "+keptTwice(len(st.Twice))+". Remove the ones you don't need.", true
		}
		n.show(text, st.News[i].Button, closing, u)
	}
}

// keptTwice says how many items are kept twice, of the IDs of both of each
// two.
func keptTwice(ids int) string {
	return strconv.Itoa(max(1, (ids+1)/2)) + " kept twice"
}

// newsClicked is a click on a line's button.
func (p *secretsPane) newsClicked(n *syncNews, u *gunim.UI) gunim.Intent {
	switch n.kind {
	case app.NewsTwice:
		if p.twice {
			// Seen: the whole list again, and the line goes.
			p.twice = false
			p.show(p.st, u)
			return app.SecretsNewsSeen{Kind: app.NewsTwice}
		}
		p.twice = true
		p.find.SetText("", u)
		p.show(p.st, u)
	case app.NewsChange:
		p.openChange(u)
	case app.NewsLook:
		return app.SecretsLookAgain{}
	}
	return nil
}

// subPage is a page of the pane over its list: a bar with Back and a title,
// and what is under it.
func (p *secretsPane) subPage(title *widget.Label, body gunim.Node, more ...gunim.Node) gunim.Node {
	back := widget.NewButton("Secrets")
	back.Icon, back.Ghost, back.Tooltip = icon.ArrowLeft, true, "Back to Secrets"
	back.OnClick = func(u *gunim.UI) gunim.Intent { p.back(u); return nil }
	// Narrow, it folds to its arrow, as the bars' buttons do.
	p.backs = append(p.backs, back)
	title.Size, title.MaxLines, title.Fades = widget.DialogTitleSize, 1, true
	row := widget.Row(back, title).Grow(title, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	bar := widget.NewBox(row)
	bar.Fill, bar.Padding, bar.Edge, bar.Sides = widget.MenuFill, syncBarPad, widget.MenuBorder, widget.EdgeBottom
	col := widget.Column(append([]gunim.Node{bar, body}, more...)...).Grow(body, 1)
	col.Cross, col.Gap = widget.CrossStretch, noGap
	return col
}

// back slides the list in again, from the left, with the keyboard on what
// opened the page.
func (p *secretsPane) back(u *gunim.UI) {
	was := p.page
	p.page = ""
	p.pages.Show(p.col, geom.Pt(-1, 0), u)
	if was == "history" {
		// What it showed is forgotten, values and all, here and by the app.
		p.history.wipe()
		u.Send(p.table, app.CloseSecretHistory{})
	}
	switch {
	case was == "deleted" && slices.Contains(p.head.shown, gunim.Node(p.recent)):
		u.FocusFirstLaidOut(p.recent)
	default:
		u.FocusFirstLaidOut(p.table)
	}
}

// focusTarget is what takes the keyboard in the pane, where nothing in it
// has it: the list, or the page shown over it.
func (p *secretsPane) focusTarget() gunim.Node {
	switch p.page {
	case "deleted":
		return p.deleted.table
	case "history":
		return p.history.focusTarget()
	case "change":
		return p.change.all
	}
	return p.table
}

// open slides the page called name in, from the right, with the keyboard on
// first, its list.
func (p *secretsPane) open(name string, page, first gunim.Node, u *gunim.UI) {
	p.page = name
	p.pages.Show(page, geom.Pt(1, 0), u)
	u.FocusFirstLaidOut(first)
}

// deletedColumns are Recently deleted's columns. Deleted fades away whole as
// the list's columns do, at secretsNameWhere, leaving Name and when it is
// removed for good.
var deletedColumns = []widget.TableColumn{{Title: "Name"}, {Title: "Deleted", Width: 260}, {Title: "Removed for good", Width: 170}}

// deletedPage is Recently deleted: what was removed in the last 30 days,
// with Put Back.
type deletedPage struct {
	node  gunim.Node
	table *widget.Table
	bar   *buttonBar
	put   *widget.Button
	byKey map[widget.Key]app.DeletedItem
}

func newDeletedPage(p *secretsPane) *deletedPage {
	d := &deletedPage{bar: newButtonBar(), byKey: map[widget.Key]app.DeletedItem{}}
	d.table = widget.NewTable(slices.Clone(deletedColumns)...)
	d.table.Row = func(k widget.Key) widget.TableRow {
		it := d.byKey[k]
		return widget.TableRow{Cells: []string{it.Name, deletedWhere(it), endsIn(it.Ends, time.Now())}}
	}
	d.put = iconButton(icon.Undo2, "Put Back")
	d.put.OnClick = func(u *gunim.UI) gunim.Intent {
		if k, ok := d.table.Cursor(); ok {
			return app.PutSecretBack{Record: d.byKey[k].Record}
		}
		return nil
	}
	d.table.OnActivate = func(k widget.Key, _ *gunim.UI) gunim.Intent { return app.PutSecretBack{Record: d.byKey[k].Record} }
	about := faintLabel("They stay 30 days, on all your laptops and desktops.")
	body := folded(under(about, syncStripPad), d.table).Grow(d.table, 1)
	d.node = p.subPage(widget.NewLabel("Recently deleted"), body, d.bar)
	return d
}

func (d *deletedPage) show(st app.SecretsSync, u *gunim.UI) {
	clear(d.byKey)
	var keys []widget.Key
	for _, it := range st.Deleted {
		k := widget.Key(it.Record)
		d.byKey[k] = it
		keys = append(keys, k)
	}
	d.table.SetKeys(keys, u)
	if len(keys) == 0 {
		said := "Nothing was removed in the last 30 days"
		if st.Listed == 0 {
			said = "Looking…"
		}
		d.bar.set(said, u)
		return
	}
	d.bar.set(strconv.Itoa(len(keys))+" deleted", u, d.put)
}

// deletedWhere is where and when an item was removed, as Recently deleted
// says it: "here, 12 December" or "on robin-laptop, 17 December".
func deletedWhere(it app.DeletedItem) string {
	day := it.Gone.Local().Format("2 January")
	switch {
	case it.Here:
		return "here, " + day
	case it.From != "":
		return "on " + it.From + ", " + day
	}
	return day
}

// endsIn says when an item under Recently deleted is removed for good.
func endsIn(ends, now time.Time) string {
	days := int(ends.Sub(now).Hours() / 24)
	if days < 1 {
		return "within a day"
	}
	return "in " + words.Count(days, "day")
}

// changePage is the list of what a computer removed could read: those that
// sign in to servers first, each ticked off as it is changed here with Edit,
// or by hand.
type changePage struct {
	node      gunim.Node
	title     *widget.Label
	bar       *widget.ProgressBar
	count     *widget.Label
	keys      *widget.List
	servers   *widget.List
	others    *widget.List
	keysAt    *widget.Fold
	serversAt *widget.Fold
	othersAt  *widget.Fold
	all       *widget.Checkbox
}

func newChangePage(p *secretsPane) *changePage {
	c := &changePage{title: widget.NewLabel(""), bar: widget.NewProgressBar(), count: faintLabel(""),
		keys: widget.NewList(), servers: widget.NewList(), others: widget.NewList()}
	c.count.Fades = true
	// A tick of its own, as the rows have: a button would need a verb that
	// isn't one of kakel's.
	all := widget.NewCheckbox("All of them are changed")
	all.DetailFades = true
	all.OnChange = func(on bool, _ *gunim.UI) gunim.Intent {
		return app.TickAllSecretChanges{Off: !on}
	}
	c.all = all
	count := widget.Row(c.count, all).Grow(c.count, 1)
	count.Cross = widget.CrossCenter
	group := func(title string, l *widget.List) *widget.Fold {
		card := widget.NewCard(l)
		card.Padding = settingsTablePad
		return widget.NewFold(headed(title, card), false)
	}
	// The SSH keys first: one takes the most to change (#516).
	c.keysAt = group("SSH keys", c.keys)
	c.serversAt, c.othersAt = group("They sign in to your servers", c.servers), group("Other passwords", c.others)
	c.node = p.subPage(c.title, settingsPage(ntColumn(
		widget.NewLabel("Change the important ones: first where you use them, as on the website, then here with Edit. That ticks them off. Tick one yourself if it doesn't matter. Their earlier values, under History, could be read too."),
		c.bar, count, foldsAt(c.keysAt, c.serversAt, c.othersAt))))
	return c
}

func (c *changePage) show(ch *app.SecretsChange, u *gunim.UI) {
	if ch == nil {
		// Kept as the page goes, as its words are.
		return
	}
	c.title.Text = ch.Device + " could read these"
	c.count.Text = fmt.Sprintf("%d of %d ticked off", ch.Ticked, ch.Total)
	if ch.Elsewhere > 0 {
		// Those this computer hasn't got: ticked off where they are.
		c.count.Text += ". " + words.ManyOf(ch.Elsewhere, "more is", "more are") + " on your other computers"
	}
	// Ticked only where all are: not while some on other computers wait.
	// Where a click would change nothing, and the tick spring back, it
	// can't be clicked, and says why.
	here := ch.Total > 0 && ch.Ticked == ch.Total
	c.all.SetChecked(here && ch.Elsewhere == 0, u)
	c.all.Disabled, c.all.Detail, c.all.Why = false, "", ""
	switch {
	case here && ch.Elsewhere > 0:
		c.all.Disabled = true
		c.all.Detail = "Every one here is. Tick the rest off on your other computers."
		c.all.Why = c.all.Detail
	case here && ch.ByHand == 0:
		c.all.Disabled = true
		c.all.Detail = "Edit ticked off each one. To change one again, untick it in its row."
		c.all.Why = c.all.Detail
	}
	if ch.Total > 0 {
		// Those on other computers count too: the bar isn't full while they
		// wait.
		c.bar.SetValue(float32(ch.Ticked)/float32(ch.Total+ch.Elsewhere), u)
	}
	var keys, servers, others []app.ChangeItem
	for _, it := range ch.Items {
		if it.Key {
			keys = append(keys, it)
		} else if it.Server {
			servers = append(servers, it)
		} else {
			others = append(others, it)
		}
	}
	for _, g := range []struct {
		l     *widget.List
		f     *widget.Fold
		items []app.ChangeItem
	}{{c.keys, c.keysAt, keys}, {c.servers, c.serversAt, servers}, {c.others, c.othersAt, others}} {
		widget.Sync(g.l, u, g.items, func(it app.ChangeItem) widget.Key { return widget.Key(it.ID) },
			func(it app.ChangeItem) *changeRow { r := newChangeRow(it.ID); r.show(it, nil); return r },
			func(r *changeRow, it app.ChangeItem, u *gunim.UI) { r.show(it, u) })
		g.f.SetOpen(len(g.items) > 0, u)
	}
}

// changeRow is an item on the list: a tick with its name and who it signs in
// as, and Edit… while it isn't ticked off.
type changeRow struct {
	*widget.Checkbox
	edit *widget.Fold
}

func newChangeRow(id string) *changeRow {
	r := &changeRow{Checkbox: widget.NewCheckbox("")}
	r.DetailFades = true
	b := widget.NewButton("Edit…")
	b.Small, b.Icon = true, icon.Pencil
	b.OnClick = widget.Sends(app.EditSecret{ID: id})
	r.edit = widget.NewFold(b, false)
	r.edit.Axis = widget.Horizontal
	r.End = r.edit
	r.OnChange = func(on bool, _ *gunim.UI) gunim.Intent { return app.TickSecretChange{ID: id, On: on} }
	return r
}

func (r *changeRow) show(it app.ChangeItem, u *gunim.UI) {
	r.Label, r.Detail = it.Name, it.About
	r.SetChecked(it.Ticked, u)
	// An SSH key is changed by making a new one: a new passphrase on it,
	// which Edit gives, leaves the key the removed computer had.
	r.edit.SetOpen(!it.Ticked && !it.Gone && !it.Key, u)
	if u != nil {
		u.Invalidate()
	}
}

// openChange opens the list of what a removed computer could read.
func (p *secretsPane) openChange(u *gunim.UI) {
	if p.st.Sync.Change == nil {
		return
	}
	p.change.show(p.st.Sync.Change, inTree(u, p.change.node))
	p.open("change", p.change.node, p.change.node, u)
}

// openDeleted opens Recently deleted, and asks for the list.
func (p *secretsPane) openDeleted(u *gunim.UI) {
	p.deleted.show(p.st.Sync, inTree(u, p.deleted.node))
	p.open("deleted", p.deleted.node, p.deleted.table, u)
	u.Send(p.deleted.table, app.ShowRecentlyDeleted{})
}

// inTree is u where n is in the window, and nil where it isn't, as a page
// not shown: what it shows is there as it comes.
func inTree(u *gunim.UI, n gunim.Node) *gunim.UI {
	if u.Holds(n) {
		return u
	}
	return nil
}

// showSync shows syncing as st has it: the strip, the pages, and the
// header's and the menu's parts of it.
func (p *secretsPane) showSync(st app.Secrets, u *gunim.UI) {
	sy := st.Sync
	if len(sy.Twice) == 0 {
		p.twice = false
	}
	p.strip.show(sy, p.twice, u)
	p.deleted.show(sy, inTree(u, p.deleted.node))
	p.change.show(sy.Change, inTree(u, p.change.node))
	p.history.show(st.History, inTree(u, p.history.node))
	switch {
	case p.page == "change" && sy.Change == nil, p.page == "deleted" && !sy.Syncs, p.page != "" && !st.Open,
		p.page == "history" && p.history.gone(st.History):
		p.back(u)
	}
	if !sy.ShowChange {
		p.askedChange = false
	} else if !p.askedChange && sy.Change != nil {
		p.askedChange = true
		p.openChange(u)
		u.Send(p.change.all, app.SecretsNewsSeen{Kind: app.NewsChange})
	}
}

// moreItems are the row's menu, for the item it:
// what the bar's buttons do, and keeping it on this computer only or letting
// it sync again, while the secrets sync.
func (p *secretsPane) moreItems(it app.SecretItem, ok bool) []widget.MenuItem {
	items := []widget.MenuItem{
		{Label: "Type", Icon: icon.Keyboard, Disabled: p.st.TypeInto == "" || !ok},
		{Label: "Copy", Icon: icon.Copy, Disabled: !ok},
		{Label: "Show", Icon: icon.Eye, Disabled: !ok},
		{Label: "Edit…", Icon: icon.Pencil, Disabled: !ok},
		{Label: "History", Icon: icon.History, Disabled: !ok},
	}
	if ok && isSSHKey(it) {
		items = append(items, widget.MenuItem{Label: "Save as File…", Icon: icon.Save})
	}
	// While in a network with syncing off, an SSH key, or a passphrase of a
	// key file, which would become one and go as syncing is turned on, is
	// kept here first: nothing has gone, so nothing is asked.
	if ok && p.st.Sync.Shown && !p.st.Sync.Syncs && !it.Here && (isSSHKey(it) || it.File != "") {
		items = append(items, widget.MenuItem{Label: "Keep on this computer only", Icon: icon.Monitor, Break: true})
	}
	switch {
	case ok && it.Here && p.st.Sync.Syncs:
		items = append(items, widget.MenuItem{Label: "Sync with my laptops and desktops", Icon: icon.RefreshCw, Break: true})
	case p.st.Sync.Syncs:
		items = append(items, widget.MenuItem{Label: "Keep on this computer only…", Icon: icon.Monitor, Break: true, Disabled: !ok || !it.Synced})
	}
	return append(items, widget.MenuItem{Label: "Remove…", Icon: icon.Trash2, Danger: true, Break: true, Disabled: !ok})
}

// cursorItem is the item under the list's cursor.
func (p *secretsPane) cursorItem() (app.SecretItem, bool) {
	k, ok := p.table.Cursor()
	if !ok {
		return app.SecretItem{}, false
	}
	it, ok := p.byID[k]
	return it, ok
}

// newMore makes the row's menu button.
func (p *secretsPane) newMore() *widget.MenuButton {
	b := widget.NewMenuButton("", nil)
	b.Icon, b.Tooltip = icon.Ellipsis, "More"
	open := b.OnClick
	b.OnClick = func(u *gunim.UI) gunim.Intent {
		// For the row the cursor is on now.
		b.SetItems(p.moreItems(p.cursorItem()))
		return open(u)
	}
	b.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		it, ok := p.cursorItem()
		items := b.Items()
		if !ok || i < 0 || i >= len(items) {
			return nil
		}
		switch items[i].Label {
		case "Type":
			return app.TypeSecret{ID: it.ID, Into: p.st.TypeInto}
		case "Copy":
			return app.CopySecret{ID: it.ID}
		case "Show":
			return app.RevealSecret{ID: it.ID}
		case "Edit…":
			return app.EditSecret{ID: it.ID}
		case "History":
			p.openHistory(it, u)
		case "Sync with my laptops and desktops":
			if it.Earlier > 0 {
				// Its earlier values go too only where the user says so.
				p.w.letSyncDialog(it, u)
				return nil
			}
			return app.LetSecretSync{ID: it.ID}
		case "Keep on this computer only…":
			p.w.keepHereDialog(it, p.st.Sync.Others, u)
		case "Keep on this computer only":
			return app.KeepSSHKeyHere{ID: it.ID}
		case "Save as File…":
			p.w.saveSSHKeyDialog(it, u)
		case "Remove…":
			p.w.confirmRemoveSecret(it, u)
		}
		return nil
	}
	return b
}

// keepHereDialog asks before keeping the item it on this computer only, with
// a tick to remove the copies the others have.
func (w *Window) keepHereDialog(it app.SecretItem, others []string, u *gunim.UI) {
	d := widget.NewDialog("Keep " + it.Name + " on this computer only?")
	has, tick := " has a copy", "Remove the copy on "
	if len(others) > 1 {
		has, tick = " have copies", "Remove the copies on "
	}
	text := "Changes made here no longer reach your other computers. From then on, nothing else keeps it unless you export it."
	if len(others) > 0 {
		text = words.And(others) + has + ". Changes made here no longer reach " + pronounOf(others) + "."
	}
	said := widget.NewLabel(text)
	parts := []gunim.Node{said}
	// What becomes of the others' copies, as the tick says.
	var remove *widget.Checkbox
	var copies *widget.Label
	if len(others) > 0 {
		copies = widget.NewLabel(copiesStay(others, false))
		copies.Fades = true
		remove = widget.NewCheckbox(tick + words.And(others))
		remove.OnChange = func(on bool, u *gunim.UI) gunim.Intent {
			copies.Text = copiesStay(others, on)
			// Ticked, OK removes, and is no longer the one Enter presses:
			// it fades to the look of a button that destroys.
			d.Danger = on
			u.Invalidate()
			return nil
		}
		parts = append(parts, copies, remove)
	}
	col := widget.Column(parts...)
	col.Cross, col.Gap = widget.CrossStretch, widget.FormGap
	d.Body = col
	d.SetButtons("OK", "Cancel")
	// With the tick, OK removes the others' copies: Enter doesn't press it
	// then, but Cancel, and only a click on OK, or Enter on it, goes on.
	d.Keys = func(e input.Event, u *gunim.UI) bool {
		k, ok := e.(input.KeyPress)
		if !ok || remove == nil || !remove.Checked() || k.Key != input.KeyEnter && k.Key != input.KeyKPEnter {
			return false
		}
		// As Cancel: the dialog says it closed.
		if c := d.Cancel(); c.OnClick != nil {
			u.Send(c, c.OnClick(u))
		}
		return true
	}
	d.OnAccept = func(*gunim.UI) gunim.Intent {
		return app.KeepSecretHere{ID: it.ID, OthersKeep: remove == nil || !remove.Checked()}
	}
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// copiesStay says what becomes of the copies on others as an item is kept on
// this computer only: they stay as they are, or, removed, they go.
func copiesStay(others []string, removed bool) string {
	switch {
	case removed && len(others) > 1:
		return "Its copies on " + words.And(others) + " are removed. From then on, nothing else keeps it unless you export it."
	case removed:
		return "Its copy on " + others[0] + " is removed. From then on, nothing else keeps it unless you export it."
	case len(others) > 1:
		return "Its copies on " + words.And(others) + " stay as they are now. From then on, nothing else keeps it unless you export it."
	}
	return "Its copy on " + others[0] + " stays as it is now. From then on, nothing else keeps it unless you export it."
}

// pronounOf is "it" for one computer, "them" for more.
func pronounOf(names []string) string { return itOrThem(len(names)) }

// itOrThem is "it" for one, "them" for more.
func itOrThem(n int) string {
	if n > 1 {
		return "them"
	}
	return "it"
}

// removeWords say what Remove does with items, while the secrets sync: those
// that sync go on the others too, for 30 days under Recently deleted, and
// those on this computer only go here alone. "" where nothing syncs.
func removeWords(items []app.SecretItem, sy app.SecretsSync) string {
	if !sy.Syncs {
		return ""
	}
	synced := slices.ContainsFunc(items, func(it app.SecretItem) bool { return it.Synced })
	here := slices.ContainsFunc(items, func(it app.SecretItem) bool { return it.Here })
	it := "It is"
	if len(items) > 1 {
		it = "They are"
	}
	switch {
	case synced && len(sy.Others) > 0:
		return it + " removed on " + words.And(sy.Others) + " too. You can put " + itOrThem(len(items)) + " back for 30 days, under Recently deleted."
	case synced:
		return "You can put " + itOrThem(len(items)) + " back for 30 days, under Recently deleted."
	case here:
		return it + " on this computer only, and removed here alone. This can't be undone."
	}
	return ""
}

// syncKakels is the list under Passwords, notes and SSH keys in Settings › Network:
// each other kakel, and how it stands with the secrets.
type syncKakels struct {
	sw   *syncSwitch
	list *widget.List
	fold *widget.Fold
}

func newSyncKakels() *syncKakels {
	s := &syncKakels{sw: newSyncSwitch(), list: widget.NewList()}
	s.fold = widget.NewFold(section("Passwords, notes and SSH keys", "Those in Secrets. Each SSH key goes with its passphrase.",
		s.sw.node, s.list), false)
	return s
}

func (s *syncKakels) show(st app.SecretsSync, u *gunim.UI) {
	s.fold.SetOpen(st.Shown, u)
	// The rows say how each computer stands: the line under the switch says
	// it where no other laptop or desktop has a row.
	computers := slices.ContainsFunc(st.Kakels, func(k app.SecretsKakel) bool { return !k.Server })
	s.sw.show(st, computers, u)
	widget.Sync(s.list, u, st.Kakels, func(k app.SecretsKakel) widget.Key { return widget.Key(k.Name) },
		func(k app.SecretsKakel) *syncKakelRow { r := newSyncKakelRow(); r.show(k, nil); return r },
		func(r *syncKakelRow, k app.SecretsKakel, u *gunim.UI) { r.show(k, u) })
}

// syncKakelRow is a kakel in that list: its icon, its name, what it says, and
// a dot in its tone.
type syncKakelRow struct {
	*widget.Flex
	icon  *widget.Icon
	name  *widget.Label
	about *widget.Label
	dot   *widget.StatusDot
}

func newSyncKakelRow() *syncKakelRow {
	r := &syncKakelRow{icon: widget.NewIcon(icon.Laptop, ""), name: widget.NewLabel(""), about: faintLabel(""),
		dot: widget.NewStatusDot(look.Faint)}
	r.about.Size, r.about.Fades = widget.CaptionSize, true
	text := widget.Column(r.name, r.about)
	text.Cross = widget.CrossStretch
	r.Flex = widget.Row(r.icon, text, r.dot).Grow(text, 1)
	r.Cross, r.Gap = widget.CrossCenter, settingsButtons
	return r
}

func (r *syncKakelRow) show(k app.SecretsKakel, u *gunim.UI) {
	r.icon.Icon = icon.Laptop
	if k.Server {
		r.icon.Icon = icon.Server
	}
	r.name.Text, r.about.Text = k.Name, k.Says
	r.about.Color, r.dot.Ink, r.dot.Halo = look.Faint, look.Faint, false
	switch k.Tone {
	case "good":
		r.dot.Ink, r.dot.Halo = widget.ToastSuccessInk, true
	case "unsure":
		r.dot.Ink, r.about.Color = widget.ToastWarningInk, widget.ToastWarningInk
	}
	if u != nil {
		u.Invalidate()
	}
}
