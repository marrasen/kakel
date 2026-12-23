package view

import (
	"slices"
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
	// list builds only the rows in view, so a history of hundreds scrolls
	// as one of three does.
	list *widget.VirtualList
	// noneAt holds the words for none.
	noneAt *widget.Fold
	bar    *buttonBar
	forget *widget.Button
	// st is the page as the app published it last, and seen says it
	// published this item's: where it goes after that, the page goes too.
	st   *app.SecretHistory
	id   string
	seen bool
	// back is the page's Back. folded says the rows' buttons show their
	// icons alone, as the pane's do where it is narrow.
	back   *widget.Button
	folded bool
	// keys are the earlier values listed, in order, earlier each by its key,
	// and rows the rows built for them, kept as they scroll out so each
	// stays as it was.
	keys    []widget.Key
	earlier map[widget.Key]app.SecretEarlier
	rows    map[widget.Key]*historyRow
	// made are the rows made since the page opened, also those that went.
	made []*historyRow
}

func newHistoryPage(p *secretsPane) *historyPage {
	h := &historyPage{p: p, title: widget.NewLabel("History"), about: faintLabel(""), bar: newButtonBar(),
		earlier: map[widget.Key]app.SecretEarlier{}, rows: map[widget.Key]*historyRow{}}
	h.list = widget.NewVirtualList(h.build)
	h.list.Estimate = 48
	h.about.Fades = true
	stays := faintLabel("Some of them stay on this computer only: your network holds as many earlier values as it can.")
	stays.Color = widget.ToastWarningInk
	h.stays = widget.NewFold(under(stays, historyNotePad), false)
	// With no rows, the words that say so fold in as the last rows shrink
	// out of the list.
	h.noneAt = widget.NewFold(under(faintLabel("No earlier values. Each change keeps here the value it replaces."), historyNotePad), false)
	h.forget = iconButton(icon.Eraser, "Forget History…")
	h.forget.Kind = widget.ButtonQuietDanger
	h.forget.OnClick = func(u *gunim.UI) gunim.Intent {
		if h.st != nil {
			p.w.confirmForgetHistory(*h.st, u)
		}
		return nil
	}
	body := folded(under(h.about, syncStripPad), h.stays, h.noneAt, h.list).Grow(h.list, 1)
	h.node = p.subPage(h.title, body, h.bar)
	h.back = p.backs[len(p.backs)-1]
	return h
}

// historyNotePad is the room round the page's words above its rows, and
// historyRowPad round each row, inside it, so a row that grows in or shrinks
// out has room to as it scales.
var (
	historyNotePad = theme.Insets("kakel.secrets.history.note", geom.Insets{Left: 12, Right: 12, Bottom: 10})
	historyRowPad  = theme.Insets("kakel.secrets.history.row", geom.Insets{Left: 12, Right: 4})
)

// build makes the row of the earlier value k as it comes into view, or
// gives back the one made before, as it was.
func (h *historyPage) build(k widget.Key) gunim.Node {
	if r := h.rows[k]; r != nil {
		return r
	}
	e, ok := h.earlier[k]
	if !ok || h.st == nil {
		return &emptyNode{}
	}
	r := newHistoryRow(h.st.ID, e.ID)
	r.fold(h.folded, nil)
	r.show(*h.st, e, nil)
	h.rows[k] = r
	h.made = append(h.made, r)
	return r
}

// first is the first row, nil where there is none or it isn't built.
func (h *historyPage) first() *historyRow {
	if len(h.keys) == 0 {
		return nil
	}
	return h.rows[h.keys[0]]
}

// focusTarget is what takes the keyboard on the page: the first row's Show,
// or Hide, and Back where there is no row, as once the history is forgotten.
func (h *historyPage) focusTarget() gunim.Node {
	if first := h.first(); first != nil {
		if first.hideAt.Open() {
			return first.hideAt
		}
		return first.showAt
	}
	return h.back
}

// show shows the page as the app has it, nil for none.
func (h *historyPage) show(st *app.SecretHistory, u *gunim.UI) {
	if st == nil {
		// Gone, as the page went, the secrets locked or the item was
		// removed: its words stay as it slides away, but no value does.
		h.wipe()
		return
	}
	if st.ID != h.id {
		// Not this page's item: another opening, on its way.
		return
	}
	h.st, h.seen = st, true
	h.title.Text = "History of " + st.Name
	switch {
	case st.Here:
		h.about.Text = "Earlier values, the newest first. Those from while it is kept on this computer only stay here. Those from before are on your other laptops and desktops too."
	case h.p.st.Sync.Syncs:
		h.about.Text = "Earlier values, the newest first, on all your laptops and desktops. They stay until you forget them."
	default:
		h.about.Text = "Earlier values, the newest first. They stay until you forget them."
	}
	h.stays.SetOpen(st.Stays, u)
	clear(h.earlier)
	h.keys = h.keys[:0]
	for _, e := range st.Earlier {
		k := widget.Key(e.ID)
		h.earlier[k] = e
		h.keys = append(h.keys, k)
	}
	for k, r := range h.rows {
		if e, ok := h.earlier[k]; ok {
			r.show(*st, e, u)
		} else {
			// It shrinks out as it goes, and isn't built again.
			delete(h.rows, k)
		}
	}
	h.list.SetKeys(slices.Clone(h.keys), u)
	h.noneAt.SetOpen(st.Read && len(st.Earlier) == 0, u)
	if f := focusedIn(u); len(st.Earlier) == 0 && u != nil && h.p.page == "history" && (f == nil || f == gunim.Node(h.forget) || h.inRows(f)) {
		// The rows that had the keyboard went, as the history was
		// forgotten, and Forget History… with them: Back has it, not
		// nothing.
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

// wipe forgets every value the page's rows show, at once: the page went.
func (h *historyPage) wipe() {
	for _, r := range h.made {
		r.wipe()
	}
}

// focusedIn is what has the keyboard in u, nil for nothing or no u.
func focusedIn(u *gunim.UI) gunim.Node {
	if u == nil {
		return nil
	}
	return u.Focused()
}

// inRows reports whether n is a part of a row the page has had since it
// opened, one that takes the keyboard.
func (h *historyPage) inRows(n gunim.Node) bool {
	for _, r := range h.made {
		if n == gunim.Node(r.showAt) || n == gunim.Node(r.hideAt) || n == gunim.Node(r.value) || n == gunim.Node(r.more) {
			return true
		}
		for _, b := range r.buttons {
			if n == gunim.Node(b) {
				return true
			}
		}
	}
	return false
}

// fold folds the rows' buttons to their icons, or unfolds them, as the pane
// narrows or widens.
func (h *historyPage) fold(folded bool, u *gunim.UI) {
	h.folded = folded
	for _, r := range h.rows {
		r.fold(folded, u)
	}
}

// fold folds the row's buttons to their icons, or unfolds them. Each says,
// in its tooltip and to a screen reader, which earlier value it is for.
func (r *historyRow) fold(folded bool, u *gunim.UI) {
	for _, b := range r.buttons {
		b.SetLabelFolded(folded, u)
	}
}

// openHistory opens History on the item it, and asks for its earlier values.
func (p *secretsPane) openHistory(it app.SecretItem, u *gunim.UI) {
	h := p.history
	// The rows of before go before the page comes: it opens anew, at its
	// top, every value hidden.
	h.wipe()
	h.list.SetKeys(nil, nil)
	h.list.JumpTo(0)
	clear(h.rows)
	clear(h.earlier)
	h.id, h.seen, h.st, h.keys, h.made = it.ID, false, nil, h.keys[:0], nil
	h.title.Text, h.about.Text = "History of "+it.Name, ""
	h.stays.SetOpen(false, nil)
	h.noneAt.SetOpen(false, nil)
	h.bar.set("Looking…", nil)
	p.open("history", h.node, h.list, u)
	u.Send(h.list, app.ShowSecretHistory{ID: it.ID})
}

// historyGone reports whether the page's item, or its history, went since
// the page was shown: removed, or the secrets locked.
func (h *historyPage) gone(st *app.SecretHistory) bool {
	return h.seen && st == nil
}

// historyValuePad is the room round a value shown, under its row.
var historyValuePad = theme.Insets("kakel.secrets.history.value", geom.Insets{Top: 4, Bottom: 12})

// historyRow is an earlier value: when and where it was replaced, what the
// change changed, and its value folded under it while shown.
type historyRow struct {
	*widget.Flex
	when, detail   *widget.Label
	value, more    *widget.Label
	valueAt        *widget.Fold
	detailAt       *widget.Fold
	showAt, hideAt *widget.Fold
	copyB, put     *widget.Button
	buttons        []*widget.Button
	// shown is what the row last showed.
	shown bool
}

func newHistoryRow(item, earlier string) *historyRow {
	r := &historyRow{when: widget.NewLabel(""), detail: faintLabel(""), value: widget.NewLabel(""), more: faintLabel("")}
	r.detail.Size, r.detail.Fades = widget.CaptionSize, true
	r.value.Face, r.value.Selectable, r.value.Fades = widget.MonoFont, true, true
	r.more.Fades, r.more.Selectable = true, true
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
	// Folded away where what changed isn't known: no empty line.
	r.detailAt = widget.NewFold(r.detail, false)
	text := widget.Column(r.when, r.detailAt)
	text.Cross = widget.CrossStretch
	acts := widget.Row(r.showAt, r.hideAt, r.copyB, r.put)
	acts.Cross, acts.Gap = widget.CrossCenter, settingsButtons
	top := widget.Row(text, acts).Grow(text, 1)
	top.Cross, top.Gap = widget.CrossCenter, settingsButtons
	shown := widget.Column(r.value, r.more)
	shown.Cross, shown.Gap = widget.CrossStretch, settingsButtons
	r.valueAt = widget.NewFold(under(shown, historyValuePad), false)
	in := widget.Column(top, r.valueAt)
	in.Cross = widget.CrossStretch
	r.Flex = widget.Column(under(in, historyRowPad))
	r.Cross = widget.CrossStretch
	return r
}

func (r *historyRow) show(st app.SecretHistory, e app.SecretEarlier, u *gunim.UI) {
	r.when.Text = earlierWhen(e, time.Now())
	if d := earlierDetail(st, e); d != "" {
		r.detail.Text = d
		r.detailAt.SetOpen(true, u)
	} else {
		// The words stay as it folds away.
		r.detailAt.SetOpen(false, u)
	}
	if e.Shown {
		// Kept as it folds away, so the value goes with it.
		r.value.Text, r.more.Text = earlierValue(e), earlierMore(e)
	}
	r.valueAt.SetOpen(e.Shown, u)
	r.showAt.SetOpen(!e.Shown, u)
	r.hideAt.SetOpen(e.Shown, u)
	if !e.Shown && !r.valueAt.Closing() {
		r.value.Text, r.more.Text = "", ""
	}
	if f := focusedIn(u); f != nil && e.Shown != r.shown {
		// The button pressed folds away as the other comes: the keyboard
		// goes with it, not into a button folded to nothing.
		show, hide := r.buttons[0], r.buttons[1]
		switch {
		case e.Shown && (f == gunim.Node(show) || f == gunim.Node(r.showAt)):
			u.Focus(hide)
		case !e.Shown && (f == gunim.Node(hide) || f == gunim.Node(r.hideAt)):
			u.Focus(show)
		}
	}
	r.shown = e.Shown
	// Each button says which earlier value it is for, as a row of them
	// sounds alike.
	of := earlierWhen(e, time.Now())
	for _, b := range r.buttons {
		b.Tooltip = b.Label + ": the value from " + of
	}
	r.put.Disabled = e.NoPutBack
	r.put.Why = ""
	if r.put.Disabled {
		r.put.Why = "An SSH key and a passphrase can't take each other's place, so this one can't be put back."
	}
	if u != nil {
		u.Invalidate()
	}
}

// wipe forgets the value the row shows, at once, and folds it shut.
func (r *historyRow) wipe() {
	r.value.Text, r.more.Text = "", ""
	r.valueAt.SetOpen(false, nil)
	r.showAt.SetOpen(true, nil)
	r.hideAt.SetOpen(false, nil)
	r.shown = false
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

// earlierDetail says what the change that replaced e changed, and, where
// it changed them, what the item was named, who it was for and what it was:
// "Name and notes changed, was named Work mail". Where that isn't known, as
// of a value from before kakel noted it, it says nothing: no guess.
func earlierDetail(st app.SecretHistory, e app.SecretEarlier) string {
	changed := e.Changed
	var what []string
	for _, f := range changed {
		if w := fieldWord(f, e.Kind); w != "" {
			what = append(what, w)
		}
	}
	if len(what) == 0 {
		return ""
	}
	s := joinWords(what) + " changed"
	var was []string
	if slices.Contains(changed, secrets.FieldKind) && e.Kind != "" {
		was = append(was, "was a "+kindName(e.Kind))
	}
	if slices.Contains(changed, secrets.FieldName) && e.Name != "" {
		was = append(was, "was named "+e.Name)
	}
	if slices.Contains(changed, secrets.FieldUser) {
		if e.User == "" {
			was = append(was, "was for nobody")
		} else {
			was = append(was, "was for "+e.User)
		}
	}
	if len(was) > 0 {
		s += ", " + strings.Join(was, ", ")
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// fieldWord is a field as a row says it changed: the value as the kind
// calls it.
func fieldWord(f secrets.Field, k secrets.Kind) string {
	switch f {
	case secrets.FieldValue:
		switch k {
		case secrets.SSHKey:
			return "key and passphrase"
		case secrets.Passphrase:
			return "passphrase"
		case secrets.Note:
			return "text"
		}
		return "password"
	case secrets.FieldPassphrase:
		return "passphrase"
	case secrets.FieldKind:
		return "kind"
	case secrets.FieldName:
		return "name"
	case secrets.FieldUser:
		return "user"
	case secrets.FieldURL:
		return "address"
	case secrets.FieldNotes:
		return "notes"
	case secrets.FieldLogins:
		return "places to sign in"
	case secrets.FieldFile:
		return "key file"
	}
	return ""
}

// joinWords is words as a list in a sentence: "a", "a and b", "a, b and c".
func joinWords(words []string) string {
	switch len(words) {
	case 0:
		return ""
	case 1:
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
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

// earlierMore is what Show shows of an earlier value beside the value itself:
// its notes and its places to sign in, where the change changed them. Where
// what it changed isn't known, those it had.
func earlierMore(e app.SecretEarlier) string {
	var parts []string
	unknown := len(e.Changed) == 0
	if unknown && e.Notes != "" || slices.Contains(e.Changed, secrets.FieldNotes) {
		if e.Notes == "" {
			parts = append(parts, "It had no notes.")
		} else {
			parts = append(parts, "Notes: "+e.Notes)
		}
	}
	if unknown && len(e.Logins) > 0 || slices.Contains(e.Changed, secrets.FieldLogins) {
		if len(e.Logins) == 0 {
			parts = append(parts, "It signed in nowhere.")
		} else {
			parts = append(parts, "Signed in to "+joinWords(e.Logins)+".")
		}
	}
	return strings.Join(parts, "\n")
}

// confirmForgetHistory asks before forgetting an item's earlier values: it
// can't be undone, and it reaches every computer. It forgets those it counts,
// and no other that comes meanwhile.
func (w *Window) confirmForgetHistory(h app.SecretHistory, u *gunim.UI) {
	d := widget.NewDialog("Forget the history of " + h.Name + "?")
	its := "Its " + words.Count(len(h.Earlier), "earlier value") + " go"
	if len(h.Earlier) == 1 {
		its = "Its earlier value goes"
	}
	text := its + " from this computer. This can't be undone."
	switch {
	case h.Here:
		text = its + " from this computer, and those from before it was kept here from your other laptops and desktops too. This can't be undone."
	case w.vault.Sync.Syncs:
		text = its + " from this computer and from all your other laptops and desktops, also those that are off or locked now. This can't be undone."
	case w.vault.Sync.Shown:
		text = its + " from this computer, and from your other laptops and desktops once syncing is on. This can't be undone."
	}
	seen := make([]string, 0, len(h.Earlier))
	for _, e := range h.Earlier {
		seen = append(seen, e.ID)
	}
	d.Body = widget.NewLabel(text)
	d.SetButtons("Forget", "Cancel")
	d.Danger = true
	d.OnAccept, d.OnDismiss = widget.Sends(app.ForgetSecretHistory{ID: h.ID, Seen: seen}), widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// letSyncDialog asks before syncing an item kept on this computer only that
// has earlier values: they go too only where the tick says so, and are
// forgotten otherwise, on the others too.
func (w *Window) letSyncDialog(it app.SecretItem, u *gunim.UI) {
	d := widget.NewDialog("Sync " + it.Name + " again?")
	said := widget.NewLabel("It has " + words.Count(it.Earlier, "earlier value") + ".")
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
		return "Its earlier value goes to your other laptops and desktops with it."
	case send:
		return "Its earlier values go to your other laptops and desktops with it."
	case n == 1:
		return "Its earlier value is forgotten, here and on your other laptops and desktops."
	}
	return "Its earlier values are forgotten, here and on your other laptops and desktops."
}
