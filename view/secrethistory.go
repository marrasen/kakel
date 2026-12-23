package view

import (
	"strings"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/secrets"
	"github.com/marrasen/kakel/words"
)

// History (#517): an item's earlier values, the newest first, a page that
// slides in over the list as Recently deleted does. Each row has Show, which
// folds its value open under it, Copy and Put Back; Forget History… is in the
// bar under them, and asks first.

// historyPage is the History page.
type historyPage struct {
	p     *secretsPane
	node  gunim.Node
	title *widget.Label
	about *widget.Label
	stays *widget.Fold
	list  *widget.List
	// rowsAt holds the rows' card, and noneAt the words for none.
	rowsAt, noneAt *widget.Fold
	bar            *buttonBar
	forget         *widget.Button
	// st is the page as the app published it last, and seen says it
	// published this item's: where it goes after that, the page goes too.
	st   *app.SecretHistory
	id   string
	seen bool
	// back is the page's Back, first its first row, nil for none, and rows
	// all of them. folded says the rows' buttons show their icons alone, as
	// the pane's do where it is narrow.
	back   *widget.Button
	first  *historyRow
	rows   []*historyRow
	folded bool
}

func newHistoryPage(p *secretsPane) *historyPage {
	h := &historyPage{p: p, title: widget.NewLabel("History"), about: faintLabel(""), list: widget.NewList(), bar: newButtonBar()}
	h.about.Fades = true
	stays := faintLabel("Some of them stay on this computer only: your network holds as many earlier values as it can.")
	stays.Color = widget.ToastWarningInk
	h.stays = widget.NewFold(stays, false)
	card := widget.NewCard(h.list)
	card.Padding = settingsTablePad
	// With no rows, the card folds away as the words that say so fold in
	// under it: neither lies over the other as the last rows shrink out.
	h.rowsAt = widget.NewFold(card, false)
	none := widget.NewCard(faintLabel("No earlier values. Each change keeps here the value it replaces."))
	none.Padding = settingsTablePad
	h.noneAt = widget.NewFold(none, false)
	h.forget = iconButton(icon.Eraser, "Forget History…")
	h.forget.Kind = widget.ButtonQuietDanger
	h.forget.OnClick = func(u *gunim.UI) gunim.Intent {
		if h.st != nil {
			p.w.confirmForgetHistory(*h.st, u)
		}
		return nil
	}
	h.node = p.subPage(h.title, settingsPage(ntColumn(h.about, h.stays, h.rowsAt, h.noneAt)), h.bar)
	h.back = p.backs[len(p.backs)-1]
	return h
}

// focusTarget is what takes the keyboard on the page: the first row's Show,
// or Hide, and Back where there is no row, as once the history is forgotten.
func (h *historyPage) focusTarget() gunim.Node {
	if h.first != nil {
		if h.first.hideAt.Open() {
			return h.first.hideAt
		}
		return h.first.showAt
	}
	return h.back
}

// show shows the page as the app has it, nil for none.
func (h *historyPage) show(st *app.SecretHistory, u *gunim.UI) {
	if st == nil || st.ID != h.id {
		// Kept as the page goes, as its words are.
		return
	}
	h.st, h.seen = st, true
	h.title.Text = "History of " + st.Name
	switch {
	case st.Here:
		h.about.Text = "Earlier values, the newest first. Like the item, they are kept on this computer only."
	case h.p.st.Sync.Syncs:
		h.about.Text = "Earlier values, the newest first, on all your laptops and desktops. They stay until you forget them."
	default:
		h.about.Text = "Earlier values, the newest first. They stay until you forget them."
	}
	h.stays.SetOpen(st.Stays, u)
	h.first, h.rows = nil, h.rows[:0]
	widget.Sync(h.list, u, st.Earlier, func(e app.SecretEarlier) widget.Key { return widget.Key(e.ID) },
		func(e app.SecretEarlier) *historyRow {
			r := newHistoryRow(st.ID, e.ID)
			r.fold(h.folded, nil)
			r.show(*st, e, nil)
			h.firstIs(r, e, st)
			return r
		},
		func(r *historyRow, e app.SecretEarlier, u *gunim.UI) { r.show(*st, e, u); h.firstIs(r, e, st) })
	h.rowsAt.SetOpen(len(st.Earlier) > 0, u)
	h.noneAt.SetOpen(st.Read && len(st.Earlier) == 0, u)
	if h.first == nil && u != nil && h.p.page == "history" && u.Focused() == nil {
		// The rows that had the keyboard went, as the history was
		// forgotten: Back has it, not nothing.
		u.Focus(h.back)
	}
	switch {
	case !st.Read:
		h.bar.set("Looking…", u)
	case len(st.Earlier) == 0:
		h.bar.set("No earlier values", u)
	default:
		h.bar.set(words.Count(len(st.Earlier), "earlier value"), u, h.forget)
	}
}

// firstIs notes r as a row, and as the first, where e is the first earlier
// value.
func (h *historyPage) firstIs(r *historyRow, e app.SecretEarlier, st *app.SecretHistory) {
	h.rows = append(h.rows, r)
	if len(st.Earlier) > 0 && st.Earlier[0].ID == e.ID {
		h.first = r
	}
}

// fold folds the rows' buttons to their icons, or unfolds them, as the pane
// narrows or widens.
func (h *historyPage) fold(folded bool, u *gunim.UI) {
	h.folded = folded
	for _, r := range h.rows {
		r.fold(folded, u)
	}
}

// fold folds the row's buttons to their icons, each with its label as its
// tooltip then.
func (r *historyRow) fold(folded bool, u *gunim.UI) {
	for _, b := range r.buttons {
		b.SetLabelFolded(folded, u)
		b.Tooltip = ""
		if folded {
			b.Tooltip = b.Label
		}
	}
}

// openHistory opens History on the item it, and asks for its earlier values.
func (p *secretsPane) openHistory(it app.SecretItem, u *gunim.UI) {
	h := p.history
	if h.id != it.ID {
		// Another item's: its rows go before the page comes.
		widget.Sync(h.list, nil, []app.SecretEarlier(nil), func(e app.SecretEarlier) widget.Key { return widget.Key(e.ID) },
			func(app.SecretEarlier) *historyRow { return nil }, func(*historyRow, app.SecretEarlier, *gunim.UI) {})
	}
	h.id, h.seen, h.st, h.first = it.ID, false, nil, nil
	h.title.Text, h.about.Text = "History of "+it.Name, ""
	h.stays.SetOpen(false, nil)
	h.rowsAt.SetOpen(false, nil)
	h.noneAt.SetOpen(false, nil)
	h.bar.set("Looking…", nil)
	p.open("history", h.node, h.list, u)
	u.Send(h.list, app.ShowSecretHistory{ID: it.ID})
}

// historyGone reports whether the page's item, or its history, went since
// the page was shown: removed, or the secrets locked.
func (h *historyPage) gone(st *app.SecretHistory) bool {
	return h.seen && (st == nil || st.ID != h.id)
}

// historyValuePad is the room round a value shown, under its row.
var historyValuePad = theme.Insets("kakel.secrets.history.value", geom.Insets{Top: 4, Bottom: 12})

// historyRow is an earlier value: when and where it was replaced, what it
// was named then, and its value folded under it while shown.
type historyRow struct {
	*widget.Flex
	when, detail   *widget.Label
	value          *widget.Label
	valueAt        *widget.Fold
	showAt, hideAt *widget.Fold
	copyB, put     *widget.Button
	buttons        []*widget.Button
}

func newHistoryRow(item, earlier string) *historyRow {
	r := &historyRow{when: widget.NewLabel(""), detail: faintLabel(""), value: widget.NewLabel("")}
	r.detail.Size, r.detail.Fades = widget.CaptionSize, true
	r.value.Face, r.value.Selectable, r.value.Fades = widget.MonoFont, true, true
	small := func(ic *icon.Icon, label string, in gunim.Intent) *widget.Button {
		b := iconButton(ic, label)
		b.Small, b.Ghost = true, true
		b.OnClick = widget.Sends(in)
		return b
	}
	// Show and Hide take turns, one folding away as the other comes: a
	// label that changed in place would pop.
	show := small(icon.Eye, "Show", app.ShowEarlierValue{ID: item, Earlier: earlier})
	hide := small(icon.EyeOff, "Hide", app.ShowEarlierValue{ID: item, Earlier: earlier, Hide: true})
	r.showAt, r.hideAt = widget.NewFold(show, true), widget.NewFold(hide, false)
	r.showAt.Axis, r.hideAt.Axis = widget.Horizontal, widget.Horizontal
	r.copyB = small(icon.Copy, "Copy", app.CopyEarlierValue{ID: item, Earlier: earlier})
	r.put = small(icon.Undo2, "Put Back", app.PutEarlierBack{ID: item, Earlier: earlier})
	r.buttons = []*widget.Button{show, hide, r.copyB, r.put}
	text := widget.Column(r.when, r.detail)
	text.Cross = widget.CrossStretch
	acts := widget.Row(r.showAt, r.hideAt, r.copyB, r.put)
	acts.Cross, acts.Gap = widget.CrossCenter, settingsButtons
	top := widget.Row(text, acts).Grow(text, 1)
	top.Cross, top.Gap = widget.CrossCenter, settingsButtons
	r.valueAt = widget.NewFold(under(r.value, historyValuePad), false)
	r.Flex = widget.Column(top, r.valueAt)
	r.Cross = widget.CrossStretch
	return r
}

func (r *historyRow) show(st app.SecretHistory, e app.SecretEarlier, u *gunim.UI) {
	r.when.Text = earlierWhen(e, time.Now())
	r.detail.Text = earlierDetail(st, e)
	if e.Shown {
		// Kept as it folds away, so the value goes with it.
		r.value.Text = earlierValue(e)
	}
	r.valueAt.SetOpen(e.Shown, u)
	r.showAt.SetOpen(!e.Shown, u)
	r.hideAt.SetOpen(e.Shown, u)
	if !e.Shown && !r.valueAt.Closing() {
		r.value.Text = ""
	}
	if u != nil {
		u.Invalidate()
	}
}

// earlierWhen says when and where an earlier value was replaced: "12
// December 2026, 14:03, on robin-laptop", without the year this year.
func earlierWhen(e app.SecretEarlier, now time.Time) string {
	at := e.At.Local()
	layout := "2 January 2006, 15:04"
	if at.Year() == now.Year() {
		layout = "2 January, 15:04"
	}
	s := at.Format(layout)
	if e.From != "" {
		s += ", on " + e.From
	}
	return s
}

// earlierDetail says what the item was then, where it differs from now:
// another name, who it signed in as, or another kind.
func earlierDetail(st app.SecretHistory, e app.SecretEarlier) string {
	var parts []string
	if e.Name != "" && e.Name != st.Name {
		parts = append(parts, "named "+e.Name)
	}
	if e.User != "" {
		parts = append(parts, "for "+e.User)
	}
	if e.Kind != st.Kind && e.Kind != "" {
		parts = append(parts, "a "+kindName(e.Kind))
	}
	if e.Kind == secrets.SSHKey {
		parts = append(parts, "the key with its passphrase")
	}
	if len(parts) == 0 {
		return ""
	}
	s := strings.Join(parts, ", ")
	return strings.ToUpper(s[:1]) + s[1:]
}

// kindName is a kind of secret as the History page says it.
func kindName(k secrets.Kind) string {
	switch k {
	case secrets.SSHKey:
		return "SSH key"
	case secrets.Passphrase:
		return "key passphrase"
	}
	return string(k)
}

// earlierValue is what Show shows of an earlier value: an SSH key's
// passphrase, as Show of the item does.
func earlierValue(e app.SecretEarlier) string {
	switch {
	case e.Empty && e.Kind == secrets.SSHKey:
		return "No passphrase"
	case e.Empty:
		return "Nothing was saved under this name."
	}
	return e.Value
}

// confirmForgetHistory asks before forgetting an item's earlier values: it
// can't be undone, and it reaches every computer.
func (w *Window) confirmForgetHistory(h app.SecretHistory, u *gunim.UI) {
	d := widget.NewDialog("Forget the history of " + h.Name + "?")
	n := words.Count(len(h.Earlier), "earlier value")
	text := "Its " + n + " go from this computer. This can't be undone."
	switch {
	case h.Here:
		text = "Its " + n + " go. They were kept on this computer only, as the item is. This can't be undone."
	case w.vault.Sync.Syncs:
		text = "Its " + n + " go from this computer and from all your other laptops and desktops, also those that are off or locked now. This can't be undone."
	case w.vault.Sync.Shown:
		text = "Its " + n + " go from this computer, and from your other laptops and desktops once syncing is on. This can't be undone."
	}
	d.Body = widget.NewLabel(text)
	d.SetButtons("Forget", "Cancel")
	d.Danger = true
	d.OnAccept, d.OnDismiss = widget.Sends(app.ForgetSecretHistory{ID: h.ID}), widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// letSyncDialog asks before syncing an item kept on this computer only that
// has earlier values: they go too only where the tick says so, and are
// forgotten here otherwise.
func (w *Window) letSyncDialog(it app.SecretItem, u *gunim.UI) {
	d := widget.NewDialog("Sync " + it.Name + " again?")
	said := widget.NewLabel("It has " + words.Count(it.Earlier, "earlier value") + ", kept on this computer only.")
	then := widget.NewLabel(letSyncThen(it.Earlier, false))
	then.Fades = true
	tick := widget.NewCheckbox("Send its earlier values too")
	tick.OnChange = func(on bool, u *gunim.UI) gunim.Intent {
		then.Text = letSyncThen(it.Earlier, on)
		u.Invalidate()
		return nil
	}
	col := widget.Column(said, then, tick)
	col.Cross, col.Gap = widget.CrossStretch, widget.FormGap
	d.Body = col
	d.SetButtons("Sync", "Cancel")
	d.OnAccept = func(*gunim.UI) gunim.Intent { return app.LetSecretSync{ID: it.ID, History: tick.Checked()} }
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// letSyncThen says what becomes of the earlier values as the item syncs,
// with the tick or without.
func letSyncThen(n int, send bool) string {
	switch {
	case send && n == 1:
		return "It goes to your other computers with the item."
	case send:
		return "They go to your other computers with the item."
	case n == 1:
		return "It doesn't go, and is forgotten here."
	}
	return "They don't go, and are forgotten here."
}
