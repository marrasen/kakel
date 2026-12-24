package view

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/machines"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/text"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/secrets"
	"github.com/marrasen/kakel/words"
)

// secretsPane lists what is in the vault, by name, over a bar of what
// can be done with the one the cursor is on. Enter copies it. Under
// the list are the keys that open the vault.
type secretsPane struct {
	w     *Window
	head  *buttonBar
	table *widget.Table
	act   *buttonBar
	// copyAnd is Copy with Show, Edit and Remove after it, in rowActs,
	// which folds them away, sideways, at secretsInMenu: they are in More
	// then.
	copyAnd *line
	rowActs *widget.Fold
	opens   *buttonBar
	keys    *widget.Table
	col     *widget.Flex
	// find narrows the list to the secrets whose name or what they are
	// for holds what is typed in it.
	find *widget.TextField
	st   app.Secrets
	byID map[widget.Key]app.SecretItem
	// The header's buttons and the bar's.
	add, note, lock, unlock, autoLock *widget.Button
	addSSH                            *widget.Button
	typ, cp, reveal, edit, remove     *widget.Button
	addKey, addPass, removeKey        *widget.Button
	keyNames                          map[widget.Key]app.SecretKey
	// hereTrouble says why the secrets kept on this computer only can't
	// be read, folding in under the header while there is something to
	// say.
	hereTrouble     *widget.Label
	hereTroubleFold *widget.Fold
	// hereOK dismisses the line, where it says what happened and not what
	// still is, folding in beside it then.
	hereOK     *widget.Button
	hereOKFold *widget.Fold
	// keyTrouble says what to do of an SSH key, as one that unlocks these
	// secrets came from another computer: a line of its own, under
	// hereTrouble, so neither hides the other.
	keyTrouble     *widget.Label
	keyTroubleFold *widget.Fold
	// Syncing (#474): the switch and its lines over the list, the row's
	// menu, Recently deleted in the header, and the pages that slide in over
	// the list. page names the page shown, "" for the list; twice says the
	// list shows only the items kept twice. shownChange is the last
	// SecretsSync.ShowChange seen, and seen says a state was.
	strip       *secretsStrip
	more        *widget.MenuButton
	recent      *widget.Button
	pages       *widget.Pages
	deleted     *deletedPage
	change      *changePage
	history     *historyPage
	page        string
	twice       bool
	shownChange uint64
	seen        bool
	// stage is the step the pane has taken to fit its width (secretsWhole
	// and on), and tips the tooltips given the buttons whose labels fold.
	// width is the width it was fitted to, and u the window's, as show last
	// had it, for the folds to move.
	stage int
	width float32
	tips  map[*widget.Button]string
	u     *gunim.UI
	// shown is how many rows the list shows, as show last counted them.
	shown int
	// backs are the pages' Back buttons.
	backs []*widget.Button
}

// Handle implements [gunim.Handler]: the keyboard coming into the pane
// makes it the one in front.
func (p *secretsPane) Handle(e gi.Event, u *gunim.UI) bool {
	switch e := e.(type) {
	case gi.FocusEntered:
		p.w.entered(p.w.paneOfKind(app.KindSecrets), u)
	case gi.KeyPress:
		// On a page, Escape and Alt+Left go back to the list, as Back does.
		if p.page != "" && (e.Key == gi.KeyEscape && e.Mods == 0 || e.Key == gi.KeyLeft && e.Mods == gi.ModAlt) {
			p.back(u)
			return true
		}
	}
	return false
}

func newSecretsPane(w *Window) *secretsPane {
	p := &secretsPane{w: w, tips: map[*widget.Button]string{}, head: newButtonBar(), act: newButtonBar(), opens: newButtonBar(), byID: map[widget.Key]app.SecretItem{}, keyNames: map[widget.Key]app.SecretKey{}}
	// The count fades from the words before, as the list filters and as the
	// bar narrows.
	p.act.label.Fades = true
	p.head.label.Size, p.head.label.Color = widget.DialogTitleSize, widget.Ink
	p.table = widget.NewTable(slices.Clone(secretsColumns)...)
	// Records come by themselves as the secrets sync: the row Enter acts on stays in sight.
	p.table.HoldCursor = true
	p.table.Row = func(k widget.Key) widget.TableRow {
		it := p.byID[k]
		if isSSHKey(it) {
			return sshKeyRow(it)
		}
		kind := string(it.Kind)
		switch {
		case it.File != "":
			kind = "key passphrase"
		case it.Kind == secrets.NetworkAdminKey:
			kind = "admin key"
		}
		return widget.TableRow{Cells: []string{it.Name, secretFor(it), kind, secretWhere(it)}}
	}
	p.hereTrouble = widget.NewLabel("")
	p.hereTrouble.Fades, p.hereTrouble.Color, p.hereTrouble.Size = true, widget.FieldErrorInk, widget.CaptionSize
	p.hereOK = widget.NewButton("OK")
	p.hereOK.OnClick = widget.Sends(app.DismissSecretsNotice{})
	p.hereOKFold = widget.NewFold(p.hereOK, false)
	p.hereOKFold.Axis = widget.Horizontal
	trouble := widget.Row(p.hereTrouble, p.hereOKFold).Grow(p.hereTrouble, 1)
	trouble.Cross, trouble.Gap = widget.CrossCenter, secretsTroubleGap
	p.hereTroubleFold = widget.NewFold(under(trouble, secretsTroublePad), false)
	p.keyTrouble = widget.NewLabel("")
	p.keyTrouble.Fades, p.keyTrouble.Color, p.keyTrouble.Size = true, widget.FieldErrorInk, widget.CaptionSize
	p.keyTroubleFold = widget.NewFold(under(p.keyTrouble, secretsTroublePad), false)
	p.find = widget.NewTextField()
	p.find.Placeholder, p.find.Icon, p.find.Clearable = "Search", icon.Search, true
	p.find.OnChange = func(_ string, u *gunim.UI) gunim.Intent { p.show(p.st, u); return nil }
	p.table.OnActivate = func(k widget.Key, u *gunim.UI) gunim.Intent { return app.CopySecret{ID: p.byID[k].ID} }
	p.keys = widget.NewTable(slices.Clone(secretsKeyColumns)...)
	p.keys.Row = func(k widget.Key) widget.TableRow {
		s := p.keyNames[k]
		cells := []string{s.Name, s.Note, keyFingerprint(s)}
		return widget.TableRow{Cells: cells, Faint: s.Passphrase}
	}
	button := iconButton
	p.add, p.note = button(icon.Plus, "Add Secret"), button(icon.StickyNote, "Add Note")
	p.lock, p.unlock = button(icon.Lock, "Lock"), button(icon.LockOpen, "Unlock")
	p.typ, p.cp, p.reveal = button(icon.Keyboard, "Type"), button(icon.Copy, "Copy"), button(icon.Eye, "Show")
	// Narrow, Type into a long title gives up its end before the count goes.
	p.act.keep, p.act.squeeze, p.act.squeezeTo = secretsCountKeeps, p.typ, secretsTypeRoom
	p.edit, p.remove = button(icon.Pencil, "Edit"), button(icon.Trash2, "Remove")
	// Short of room, as the pane jumps narrower while their labels fold,
	// each button gives up its own down to its icon, and none lies over
	// the next (line).
	acts := newLine(secretsBarGap, p.reveal, p.edit, p.remove)
	actsIn := &paddedLine{line: acts, leadOf: func(th *theme.Live) float32 { return secretsActLead.Get(th).Left }}
	p.rowActs = widget.NewFold(actsIn, true)
	p.rowActs.Axis = widget.Horizontal
	p.copyAnd = newLine(0, p.cp, p.rowActs)
	p.lock.OnClick, p.unlock.OnClick = widget.Sends(app.LockSecrets{}), widget.Sends(app.UnlockSecrets{})
	p.autoLock = button(icon.Timer, "Off")
	p.autoLock.OnClick = func(u *gunim.UI) gunim.Intent { p.w.autoLockForm(p.st, u); return nil }
	p.add.OnClick = func(u *gunim.UI) gunim.Intent { p.w.secretForm(secrets.Password, nil, "", u); return nil }
	p.note.OnClick = func(u *gunim.UI) gunim.Intent { p.w.secretForm(secrets.Note, nil, "", u); return nil }
	p.addSSH = button(sshKeyIcon, "Add SSH Key")
	p.addSSH.OnClick = func(u *gunim.UI) gunim.Intent { p.w.addSSHKeyDialog(p.st, u); return nil }
	onRow := func(b *widget.Button, do func(app.SecretItem, *gunim.UI)) {
		b.OnClick = func(u *gunim.UI) gunim.Intent {
			if k, ok := p.table.Cursor(); ok {
				do(p.byID[k], u)
			}
			return nil
		}
	}
	// Into the terminal the button names, and no other: one that took
	// the keyboard since is not the one the user read.
	onRow(p.typ, func(it app.SecretItem, u *gunim.UI) {
		if p.st.TypeInto != "" {
			u.Send(p.table, app.TypeSecret{ID: it.ID, Into: p.st.TypeInto})
		}
	})
	onRow(p.cp, func(it app.SecretItem, u *gunim.UI) { u.Send(p.table, app.CopySecret{ID: it.ID}) })
	onRow(p.reveal, func(it app.SecretItem, u *gunim.UI) { u.Send(p.table, app.RevealSecret{ID: it.ID}) })
	onRow(p.edit, func(it app.SecretItem, u *gunim.UI) { u.Send(p.table, app.EditSecret{ID: it.ID}) })
	p.remove.OnClick = func(u *gunim.UI) gunim.Intent {
		// The ones marked with Space, or the one under the cursor.
		var picked []app.SecretItem
		for _, k := range p.table.Marked() {
			picked = append(picked, p.byID[k])
		}
		if len(picked) > 1 {
			p.w.confirmRemoveSecrets(picked, u)
			return nil
		}
		if len(picked) == 1 {
			p.w.confirmRemoveSecret(picked[0], u)
			return nil
		}
		if k, ok := p.table.Cursor(); ok {
			p.w.confirmRemoveSecret(p.byID[k], u)
		}
		return nil
	}
	p.addKey, p.addPass, p.removeKey = button(icon.KeyRound, "Add Key"), button(icon.RectangleEllipsis, "Add Passphrase"),
		button(icon.Trash2, "Remove")
	p.addKey.OnClick = widget.Sends(app.AddSecretsKey{})
	p.addPass.OnClick = func(u *gunim.UI) gunim.Intent { p.w.passphraseForm(p.st, u); return nil }
	p.removeKey.OnClick = func(u *gunim.UI) gunim.Intent {
		if k, ok := p.keys.Cursor(); ok {
			p.w.confirmRemoveKey(p.st, p.keyNames[k], u)
		}
		return nil
	}
	p.strip = newSecretsStrip(p)
	p.more = p.newMore()
	p.recent = button(icon.History, "Recently deleted")
	p.recent.OnClick = func(u *gunim.UI) gunim.Intent { p.openDeleted(u); return nil }
	p.col = widget.Column(p.head, p.strip.fold, p.hereTroubleFold, p.keyTroubleFold, p.find, p.table, p.act, p.opens, p.keys).Grow(p.table, 3).Grow(p.keys, 1)
	p.col.Cross, p.col.Gap = widget.CrossStretch, noGap
	p.deleted, p.change, p.history = newDeletedPage(p), newChangePage(p), newHistoryPage(p)
	p.pages = widget.NewPages(p.col)
	// The page going out goes before the next comes: the list's words and a
	// page's would otherwise show over each other.
	p.pages.InTurn = true
	return p
}

// show brings the pane up to date with the vault.
func (p *secretsPane) show(st app.Secrets, u *gunim.UI) {
	p.st = st
	// Those marked keep their marks where their rows change, as an item
	// kept on this computer only moves to a row of its own.
	var marked []string
	for _, k := range p.table.Marked() {
		marked = append(marked, p.byID[k].ID)
	}
	clear(p.byID)
	keys := make([]widget.Key, 0, len(st.Items))
	var marks []widget.Key
	finding := strings.ToLower(strings.TrimSpace(p.find.Text()))
	if len(st.Sync.Twice) == 0 {
		p.twice = false
	}
	for _, it := range st.Items {
		k := secretKey(it)
		p.byID[k] = it
		if finding != "" && !strings.Contains(strings.ToLower(it.Name+" "+secretFor(it)+" "+kindWords(it)), finding) {
			continue
		}
		if p.twice && !slices.Contains(st.Sync.Twice, it.ID) {
			continue
		}
		keys = append(keys, k)
		if slices.Contains(marked, it.ID) {
			marks = append(marks, k)
		}
	}
	p.table.SetKeys(keys, u)
	if len(marked) > 0 {
		p.table.SetMarked(marks)
	}
	p.showSync(st, u)
	if st.HereTrouble != "" {
		// Kept as it folds away, so the words go with it.
		p.hereTrouble.Text = st.HereTrouble
	}
	p.hereTroubleFold.SetOpen(st.Open && st.HereTrouble != "", u)
	if st.HereTrouble != "" {
		// Kept as the line folds away, as its words are.
		p.hereOKFold.SetOpen(st.HereDismiss, u)
	}
	if st.KeyTrouble != "" {
		// Kept as it folds away, so the words go with it.
		p.keyTrouble.Text = st.KeyTrouble
	}
	p.keyTroubleFold.SetOpen(st.Open && st.KeyTrouble != "", u)
	clear(p.keyNames)
	var slots []widget.Key
	for _, k := range st.Keys {
		p.keyNames[widget.Key(k.Fingerprint)] = k
		slots = append(slots, widget.Key(k.Fingerprint))
	}
	p.keys.SetKeys(slots, u)
	p.typ.Label, p.typ.Disabled, p.typ.Tooltip = "Type", true, "Click into a terminal first: Type types into it"
	if st.TypeInto != "" {
		// The tooltip has all of the title, which the label may cut.
		p.typ.Label, p.typ.Disabled, p.typ.Tooltip = "Type into "+shortened(st.TypeIntoTitle, typeIntoLongest), false, "Type into "+st.TypeIntoTitle
	}
	// The time beside the icon, and all of it in the tooltip; folded, the
	// time goes with the other labels.
	p.autoLock.Label, p.autoLock.Tooltip = "Off", "Auto-lock: off. How long the secrets stay open while nothing uses them"
	if st.LockAfter > 0 {
		p.autoLock.Label = words.Duration(st.LockAfter)
		p.autoLock.Tooltip = "Auto-lock: " + p.autoLock.Label + ". How long the secrets stay open while nothing uses them"
	}
	if st.Open {
		p.opens.set("What opens them", u, p.addKey, p.addPass, p.removeKey)
	} else {
		p.opens.set("", u)
	}
	switch {
	case !st.Open:
		p.head.set("Secrets", u, p.unlock)
	default:
		p.head.set(secretsHeading(st), u, p.headButtons(st)...)
	}
	p.shown = len(keys)
	p.more.SetItems(p.moreItems(p.cursorItem()))
	p.u = u
	p.fit(u)
}

// secretsCountKeeps is the room the count under the list keeps, as "4 of 28
// secrets", where Type into a long title would take it.
const secretsCountKeeps = 96

// secretsActLead is the room before Show, after Copy, inside the fold that
// takes it away: as the bar has between its buttons.
var secretsActLead = theme.Insets("kakel.secrets.act.lead", geom.Insets{Left: secretsBarGap})

// showAct sets the bar under the list for what it shows. Its labels folded,
// it says only how many; at secretsInMenu it keeps Type, Copy and More: Show,
// Edit and Remove are in More, and leave the bar as it narrows.
func (p *secretsPane) showAct(u *gunim.UI) {
	st := p.st
	buttons := []gunim.Node{p.typ, p.copyAnd, p.more}
	enter := " · Enter copies the one selected"
	if p.stage >= secretsFolded {
		enter = ""
	}
	p.rowActs.SetOpen(p.stage < secretsInMenu, u)
	switch shown := p.shown; {
	case !st.Open:
		p.act.set("Locked", u)
	case len(st.Items) == 0:
		p.act.set("No secrets yet", u)
	case shown == len(st.Items):
		p.act.set(words.Count(len(st.Items), "secret")+enter, u, buttons...)
	case shown == 0:
		p.act.set("No matches in "+words.Count(len(st.Items), "secret"), u)
	default:
		p.act.set(strconv.Itoa(shown)+" of "+words.Count(len(st.Items), "secret")+enter, u, buttons...)
	}
}

// headButtons are the header's buttons while the secrets are open.
func (p *secretsPane) headButtons(st app.Secrets) []gunim.Node {
	if st.Sync.Syncs {
		return []gunim.Node{p.add, p.note, p.addSSH, p.recent, p.lock, p.autoLock}
	}
	return []gunim.Node{p.add, p.note, p.addSSH, p.lock, p.autoLock}
}

// Children implements [gunim.Composite].
func (p *secretsPane) Children() []gunim.Node { return []gunim.Node{p.pages} }

// The pane fits itself to the room it has, a step at a time, each step taken
// only where the one before leaves too little (secretsFits):
//
//   - secretsWhole: every column, every button with its label.
//   - secretsFolded: the buttons of the header, the bar and the pages fold their
//     labels away, and say them in their tooltips. Type and Copy, used most,
//     keep theirs.
//   - secretsNameWhere: User or key and Kind fade out, whole, and leave Name
//     and Where, as in the narrow drawing; Recently deleted's Deleted and the
//     keys' note go with them.
//   - secretsInMenu: Show, Edit and Remove fold into More.
//
// Each step moves as it comes and goes: the labels fold, a column's words
// fade at its full width before it narrows, so none shows cut, and the three
// buttons fold away sideways.
const (
	secretsWhole = iota
	secretsFolded
	secretsNameWhere
	secretsInMenu
)

// secretsColumns are the list's columns: Name shares what the others leave,
// which keep their widths, as long as they show.
var (
	secretsColumns = []widget.TableColumn{{Title: "Name"}, {Title: "User or key", Width: 200}, {Title: "Kind", Width: 110},
		{Title: "Where", Width: 170}}
	// secretsGoing are the columns that go at secretsNameWhere.
	secretsGoing = []int{1, 2}
	// The fingerprint in a column of its own, wide enough for all of it:
	// half of one can seem to match the wrong key. Narrow, the table
	// scrolls sideways to it.
	secretsKeyColumns = []widget.TableColumn{{Title: "Key"}, {Title: "", Width: 150}, {Title: "Fingerprint", Width: 470}}
	// secretsKeyLeast is the least the key's name has.
	secretsKeyLeast = float32(180)
	// secretsNameLeast is the least room Name keeps beside the columns
	// shown: under it, the next step is taken.
	secretsNameLeast = theme.Length("kakel.secrets.name.least", 150)
)

// secretsBarPad and secretsBarGap are the bars' room at the ends and between
// their buttons, as buttonBar lays them out; secretsTitleRoom is the most
// room a heading asks for, the rest of a long one cut.
const (
	secretsBarPad    = 12
	secretsBarGap    = 8
	secretsTitleRoom = 160
	// secretsTypeRoom is the room Type asks for: a longer label gives up
	// its end before the bar takes a step.
	secretsTypeRoom = 96
)

// stageFor is the step the pane takes at width w.
func (p *secretsPane) stageFor(w float32, th *theme.Live) int {
	for s := secretsWhole; s < secretsInMenu; s++ {
		if p.fits(s, w, th) {
			return s
		}
	}
	return secretsInMenu
}

// fits reports whether the header, the list and the bar under it all fit a
// pane w wide at step s.
func (p *secretsPane) fits(s int, w float32, th *theme.Live) bool {
	button := func(b *widget.Button, fold bool) float32 {
		label, folded := b.Widths(th)
		if fold {
			return folded
		}
		return label
	}
	row := func(title string, size float32, nodes ...float32) float32 {
		need := 2*secretsBarPad + min(text.Default().Shape(title, size).Advance, secretsTitleRoom)
		for _, n := range nodes {
			need += secretsBarGap + n
		}
		return need
	}
	fold := s >= secretsFolded
	var head []float32
	if p.st.Open {
		for _, n := range p.headButtons(p.st) {
			if b, ok := n.(*widget.Button); ok {
				head = append(head, button(b, fold))
			}
		}
	} else {
		head = append(head, button(p.unlock, fold))
	}
	if row(secretsHeading(p.st), widget.DialogTitleSize.Get(th), head...) > w {
		return false
	}
	inset := widget.RowInset.Get(th)
	cols := secretsNameLeast.Get(th) + 2*inset
	for i, c := range secretsColumns {
		if c.Width > 0 && (s < secretsNameWhere || !slices.Contains(secretsGoing, i)) {
			cols += c.Width
		}
	}
	if cols > w {
		return false
	}
	typ, _ := p.typ.Widths(th)
	cp, _ := p.cp.Widths(th)
	more, _ := p.more.Widths(th)
	acts := secretsActLead.Get(th).Left + 2*secretsBarGap
	for _, b := range []*widget.Button{p.reveal, p.edit, p.remove} {
		acts += button(b, fold)
	}
	return row("", widget.CaptionSize.Get(th), secretsCountKeeps, min(typ, secretsTypeRoom), cp+acts, more) <= w
}

// fit fits the pane to its width, a step at a time, as stageFor has it: the
// steps move with u, and are taken at once without.
func (p *secretsPane) fit(u *gunim.UI) {
	if p.width > 0 && u != nil {
		p.stage = p.stageFor(p.width, u.Theme())
	}
	s := p.stage
	inset := float32(8)
	if u != nil {
		inset = widget.RowInset.Get(u.Theme())
	}
	for _, i := range secretsGoing {
		p.table.SetColumnShown(i, s < secretsNameWhere, u)
	}
	p.deleted.table.SetColumnShown(1, s < secretsNameWhere, u)
	p.keys.SetColumnShown(1, s < secretsNameWhere, u)
	p.fitKeys(inset)
	p.showAct(u)
	fold := s >= secretsFolded
	p.autoLock.SetLabelFolded(fold, u)
	for _, b := range p.backs {
		b.SetLabelFolded(fold, u)
	}
	p.history.fold(fold, u)
	for _, b := range []*widget.Button{p.add, p.note, p.addSSH, p.recent, p.lock, p.addKey, p.addPass, p.removeKey, p.reveal, p.edit, p.remove} {
		b.SetLabelFolded(fold, u)
		if fold && (b.Tooltip == "" || b.Tooltip == p.tips[b]) {
			b.Tooltip, p.tips[b] = b.Label, b.Label
		}
		if !fold && b.Tooltip == p.tips[b] {
			b.Tooltip = ""
		}
	}
}

// fitKeys gives the key's name room to read where what the other columns
// leave it is less: from there it holds its width, and the fingerprint
// scrolls. inset is the room at the table's ends.
func (p *secretsPane) fitKeys(inset float32) {
	keys := slices.Clone(secretsKeyColumns)
	rest := p.width - 2*inset - keys[2].Width
	if p.stage < secretsNameWhere {
		rest -= keys[1].Width
	}
	if rest < secretsKeyLeast {
		keys[0].Width = secretsKeyLeast
	}
	if !sameColumns(p.keys.Columns, keys) {
		p.keys.Columns = keys
	}
}

// sameColumns reports whether a and b have the same titles and widths.
func sameColumns(a, b []widget.TableColumn) bool {
	return slices.EqualFunc(a, b, func(x, y widget.TableColumn) bool { return x.Title == y.Title && x.Width == y.Width })
}

// Layout implements [gunim.Node].
func (p *secretsPane) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	if c.Max.W != p.width {
		p.width = c.Max.W
		p.fitKeys(widget.RowInset.Get(f.Theme))
		if s := p.stageFor(p.width, f.Theme); s != p.stage {
			p.stage = s
			p.fit(p.u)
		}
	}
	k := kids.At(0)
	k.Layout(gunim.Tight(c.Max))
	k.Place(geom.Point{})
	return c.Max
}

// Paint implements [gunim.Node].
func (p *secretsPane) Paint(pt *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	pt.RRect(geom.Rect{Max: box.Point()}, 0, paint.Solid(widget.Background.Get(f.Theme)))
	kids.At(0).Paint(pt)
}

// typeIntoLongest is how much of the terminal's title the Type button
// shows.
const typeIntoLongest = 32

// shortened is s cut to n letters, ending in … where it was cut.
func shortened(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// showSecretEdits opens the form changing each secret the program sent
// the window, with its value, that it has not shown; and says it has,
// for the value to go.
func (w *Window) showSecretEdits(st app.Secrets, u *gunim.UI) {
	for _, e := range st.Editing {
		if e.Seq <= w.secretEditSeen {
			continue
		}
		w.secretEditSeen = e.Seq
		it := e.Item
		if isSSHKey(it) {
			w.sshKeyForm(it, u)
		} else if e.Again != "" {
			// Open again with what was typed, which couldn't be saved.
			w.secretFormOf(it.Kind, &it, e.Was, e.Value, e.Again, u)
		} else {
			w.secretForm(it.Kind, &it, e.Value, u)
		}
		u.Send(w, app.SecretEditShown{Seq: e.Seq})
	}
}

// secretForm asks for a new secret of kind, or a change to old, whose
// value is was. A password is typed hidden, with a box to show it and a
// button that makes one up; a note is typed in the open. Name is what
// the user calls it, and User name the account it signs in as, as a
// password manager keeps it; where it signs in by itself is shown, not
// typed.
func (w *Window) secretForm(kind secrets.Kind, old *app.SecretItem, was string, u *gunim.UI) {
	w.secretFormOf(kind, old, was, was, "", u)
}

// secretFormOf is secretForm, opened with typed in the value's field, and
// again, where it is set, saying above the fields why it is open again.
// An old without an ID is a new one, which couldn't be saved.
func (w *Window) secretFormOf(kind secrets.Kind, old *app.SecretItem, was, typed, again string, u *gunim.UI) {
	name, user, value := widget.NewTextField(), widget.NewTextField(), widget.NewTextField()
	user.Placeholder = "Optional"
	value.Secret = true
	// A note is lines of text, and a password one line, hidden.
	var field gunim.Node = value
	text := value.Text
	label, title, missing := "Password", "Add Secret", "Enter a password"
	if kind == secrets.Note {
		note := widget.NewTextArea()
		field, text = note, note.Text
		label, title, missing = "Note", "Add Note", "Enter a note"
		if old != nil {
			note.SetText(typed, nil)
		}
	}
	id := ""
	if old != nil {
		id = old.ID
		if id != "" {
			title = "Edit " + old.Name
		}
		name.SetText(old.Name, nil)
		user.SetText(old.User, nil)
		value.SetText(typed, nil)
	} else if m := w.machineOf(w.lastTerm); m != "" {
		// Named after the server in front of the user, which a password
		// typed now is nearly always for.
		name.SetText(w.nameOf(m), nil)
	}
	// Named after a server, completed from the servers' names.
	servers := w.serverNames()
	name.OnChange = func(text string, u *gunim.UI) gunim.Intent { name.Ghost = restOf(false, servers, text); return nil }
	form := widget.NewForm()
	if again != "" {
		why := widget.NewLabel(again)
		why.Color = widget.FieldErrorInk
		form.Add("", why)
	}
	form.Add("Name", name).Add("User name", user).Add(label, field)
	if old != nil && len(old.Logins) > 0 {
		signs := widget.NewLabel(strings.Join(old.Logins, ", ") + ", by itself")
		signs.Color = widget.Placeholder
		form.Add("Signs in to", signs)
	}
	d := widget.NewDialog(title)
	if kind != secrets.Note {
		reveal := widget.NewCheckbox("Show password")
		reveal.OnChange = func(on bool, u *gunim.UI) gunim.Intent { value.Secret = !on; u.Invalidate(); return nil }
		form.Add("", reveal)
		d.AddAction("Generate", func(u *gunim.UI) gunim.Intent {
			if made, err := secrets.NewPassword(secrets.PasswordLength); err == nil {
				value.SetText(made, nil)
				value.Flash()
				u.Invalidate()
			}
			return nil
		})
	}
	d.Body = form
	d.SetButtons("Save", "Cancel")
	d.Check = func() string {
		switch {
		case strings.TrimSpace(name.Text()) == "":
			return "Enter a name"
		case text() == "":
			return missing
		}
		return ""
	}
	d.OnAccept = func(u *gunim.UI) gunim.Intent {
		// With the value the form opened with: one unchanged isn't written
		// again, and one changed somewhere else meanwhile is kept beside.
		return app.PutSecret{ID: id, Name: strings.TrimSpace(name.Text()), User: strings.TrimSpace(user.Text()), Kind: kind, Value: text(), Was: was}
	}
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// confirmRemoveSecret asks before taking a secret out of the vault.
func (w *Window) confirmRemoveSecret(it app.SecretItem, u *gunim.UI) {
	d := widget.NewDialog("Remove " + it.Name + "?")
	d.Body = widget.NewLabel("This can't be undone.")
	if it.Kind == secrets.PhoneKey {
		d.Body = widget.NewLabel("The phone goes on working, but this kakel can no longer show its codes. This can't be undone.")
	}
	if said := removeWords([]app.SecretItem{it}, w.vault.Sync); said != "" {
		d.Body = widget.NewLabel(said)
	}
	if it.Kind == secrets.NetworkAdminKey {
		// It never syncs: what it is for is what matters.
		d.Body = widget.NewLabel(adminKeyGoes)
	}
	if isSSHKey(it) {
		said := "This can't be undone."
		if s := removeWords([]app.SecretItem{it}, w.vault.Sync); s != "" {
			said = s
		}
		d.Body = widget.NewLabel(said + " " + keyFilesStay)
	}
	d.SetButtons("Remove", "Cancel")
	d.Danger = true
	d.OnAccept, d.OnDismiss = widget.Sends(app.RemoveSecret{ID: it.ID}), widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// keyFilesStay is what removing an SSH key leaves: the key files, on this
// computer and the others, which kakel never removes. One a computer made from
// a passphrase it saved for its own file is removed there too.
const keyFilesStay = "Key files stay where they are, on each computer. A passphrase a computer saved for its own copy of the key is this SSH key now, and goes with it."

// confirmRemoveSecrets asks before removing several secrets at once.
func (w *Window) confirmRemoveSecrets(items []app.SecretItem, u *gunim.UI) {
	names := make([]string, len(items))
	ids := make([]string, len(items))
	for i, it := range items {
		names[i], ids[i] = it.Name, it.ID
	}
	d := widget.NewDialog("Remove " + words.Count(len(items), "secret") + "?")
	body := strings.Join(names, ", ") + ". This can't be undone."
	if slices.ContainsFunc(items, func(it app.SecretItem) bool { return it.Kind == secrets.NetworkAdminKey }) {
		body = strings.Join(names, ", ") + ". Without its network admin key, this kakel can no longer add kakels to your network. This can't be undone."
	} else if said := removeWords(items, w.vault.Sync); said != "" {
		body = strings.Join(names, ", ") + ". " + said
	}
	if slices.ContainsFunc(items, isSSHKey) {
		body += " " + keyFilesStay
	}
	d.Body = widget.NewLabel(body)
	d.SetButtons("Remove "+strconv.Itoa(len(items)), "Cancel")
	d.Danger = true
	d.OnAccept, d.OnDismiss = widget.Sends(app.RemoveSecrets{IDs: ids}), widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// passphraseForm asks for a passphrase that opens the secrets where
// none of their keys is.
func (w *Window) passphraseForm(st app.Secrets, u *gunim.UI) {
	if st.Passphrase {
		w.toast(widget.Toast{Title: app.HasPassphrase[0], Body: app.HasPassphrase[1]}, u)
		return
	}
	pass, again := widget.NewTextField(), widget.NewTextField()
	pass.Secret, again.Secret = true, true
	d := widget.NewDialog("Add Secrets Passphrase")
	d.Body = widget.NewForm().
		Add("", widget.NewLabel("Unlocks your secrets on a computer without your SSH keys. Anyone with a copy of your secrets can try to guess it, so make it long.")).
		Add("Passphrase", pass).Add("Confirm", again)
	d.SetButtons("Add", "Cancel")
	d.Check = func() string {
		switch {
		case pass.Text() == "":
			return "Enter a passphrase"
		case pass.Text() != again.Text():
			return "Passphrases don't match"
		}
		return ""
	}
	d.OnAccept = func(u *gunim.UI) gunim.Intent { return app.AddSecretsPassphrase{Passphrase: pass.Text()} }
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// autoLockChoices are the times the secrets may be left unused before
// they lock themselves, the first being never.
var autoLockChoices = []time.Duration{0, time.Minute, 5 * time.Minute, 15 * time.Minute,
	30 * time.Minute, time.Hour, 4 * time.Hour, 8 * time.Hour}

// autoLockForm asks how long the secrets may go unused before they lock
// themselves.
func (w *Window) autoLockForm(st app.Secrets, u *gunim.UI) {
	choices := slices.Clone(autoLockChoices)
	if !slices.Contains(choices, st.LockAfter) {
		// A time set some other way is kept on offer, so opening this
		// and pressing Save does not change it.
		choices = append(choices, st.LockAfter)
		slices.Sort(choices)
	}
	titles := make([]string, len(choices))
	for i, c := range choices {
		titles[i] = "Never"
		if c > 0 {
			titles[i] = words.Duration(c)
		}
	}
	pick := widget.NewDropdown(widget.Labels(titles...))
	pick.Label = "Lock when unused for"
	pick.SetSelected(slices.Index(choices, st.LockAfter), nil)
	d := widget.NewDialog("Auto-Lock Secrets")
	d.Body = widget.NewForm().
		Add("", widget.NewLabel("Copying, typing, showing or changing a secret counts as using them, and so does signing in with one. Locking forgets the SSH keys that open them, as Lock does.")).
		Add("Lock when unused for", pick).
		Add("", widget.NewLabel("Kept inside the secrets, so only someone who can open them can change it."))
	d.SetButtons("Save", "Cancel")
	d.OnAccept = func(u *gunim.UI) gunim.Intent {
		return app.SetSecretsLockAfter{After: choices[max(0, min(pick.Selected(), len(choices)-1))]}
	}
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// confirmRemoveKey asks before a key, or the passphrase, stops opening
// the secrets, saying what still opens them after.
func (w *Window) confirmRemoveKey(st app.Secrets, k app.SecretKey, u *gunim.UI) {
	if len(st.Keys) < 2 {
		w.toast(widget.Toast{Title: app.OnlyOneKey[0], Body: app.OnlyOneKey[1]}, u)
		return
	}
	d := widget.NewDialog("Remove " + k.Name + "?")
	d.Body = widget.NewLabel(k.Removing)
	d.SetButtons("Remove", "Cancel")
	d.Danger = true
	d.OnAccept, d.OnDismiss = widget.Sends(app.RemoveSecretsKey{Fingerprint: k.Fingerprint}), widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// exportForm asks where to write the secrets, in plain text, for
// another manager to read.
func (w *Window) exportForm(u *gunim.UI) {
	// Nothing filled in: that there is no path until one is typed is
	// what keeps this from happening by accident. A question naming the
	// file follows.
	path := widget.NewTextField()
	path.Placeholder = "~/secrets.csv"
	completesPaths(path)
	d := widget.NewDialog("Export Secrets")
	said := "The file holds every secret in plain text."
	if slices.ContainsFunc(w.vault.Items, func(it app.SecretItem) bool { return it.Earlier > 0 }) {
		said += " Earlier values under History aren't exported."
	}
	d.Body = widget.NewForm().
		Add("", widget.NewLabel(said)).
		Add("File", path)
	d.SetButtons("Export…", "Cancel")
	d.Check = func() string {
		if strings.TrimSpace(path.Text()) == "" {
			return "Enter a file"
		}
		return ""
	}
	d.OnAccept = func(u *gunim.UI) gunim.Intent { return app.ExportSecrets{Path: path.Text()} }
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// importForm asks for a CSV file another manager wrote, and what to do
// with a secret that is here already.
func (w *Window) importForm(u *gunim.UI) {
	path := widget.NewTextField()
	path.Placeholder = "~/Downloads/passwords.csv"
	completesPaths(path)
	dup := widget.NewDropdown(widget.Labels(app.KeepBoth, app.SkipThem, app.Replace))
	dup.Label = "Duplicates"
	d := widget.NewDialog("Import Secrets")
	d.Body = widget.NewForm().Add("File", path).Add("Duplicates", dup)
	d.SetButtons("Import", "Cancel")
	d.Check = func() string {
		if strings.TrimSpace(path.Text()) == "" {
			return "Enter a file"
		}
		return ""
	}
	d.OnAccept = func(u *gunim.UI) gunim.Intent {
		return app.ImportSecrets{Path: path.Text(), Duplicates: []string{app.KeepBoth, app.SkipThem, app.Replace}[max(0, min(dup.Selected(), 2))]}
	}
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// makeKeyDialog asks where to write a new SSH key, and with what
// passphrase: one typed, or, with the secrets there, one made up and
// kept in them.
func (w *Window) makeKeyDialog(u *gunim.UI) {
	path, comment, pass, again := widget.NewTextField(), widget.NewTextField(), widget.NewTextField(), widget.NewTextField()
	if at, err := remote.DefaultKeyPath(); err == nil {
		path.SetText(at, nil)
	}
	completesPaths(path)
	comment.Placeholder, pass.Placeholder = "Optional", "Optional"
	pass.Secret, again.Secret = true, true
	form := widget.NewForm().
		Add("", widget.NewLabel("Creates an ed25519 key pair. The public key is saved beside it, with .pub added to the name.")).
		Add("File", path).Add("Comment", comment)
	var generate *widget.Checkbox
	if w.secretsExist {
		generate = widget.NewCheckbox("Generate a passphrase and save it in your secrets")
		// Ticked, the passphrase fields take nothing: they are emptied
		// and disabled.
		generate.OnChange = func(on bool, u *gunim.UI) gunim.Intent {
			if on {
				pass.SetText("", nil)
				again.SetText("", nil)
			}
			pass.Disabled, again.Disabled = on, on
			u.Invalidate()
			return nil
		}
		form.Add("", generate)
	}
	form.Add("Passphrase", pass).Add("Confirm", again)
	made := func() bool { return generate != nil && generate.Checked() }
	d := widget.NewDialog("New SSH Key")
	d.Body = form
	d.SetButtons("Create", "Cancel")
	d.Check = func() string {
		switch {
		case strings.TrimSpace(path.Text()) == "":
			return "Enter a file"
		case !made() && pass.Text() != again.Text():
			return "Passphrases don't match"
		}
		// What would make it fail, said now, while what was typed is
		// still here to change.
		at, err := conf.Tilde(path.Text())
		if err == nil {
			err = remote.KeyPathProblem(at)
		}
		if err != nil {
			return words.UpperFirst(err.Error())
		}
		return ""
	}
	d.OnAccept = func(u *gunim.UI) gunim.Intent {
		return app.MakeKey{Path: path.Text(), Comment: comment.Text(), Passphrase: pass.Text(), Generate: made()}
	}
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// secretsHeading is the pane's heading: the secrets, and the terminal
// waiting for one, when one is.
func secretsHeading(st app.Secrets) string {
	if st.Waiting != "" {
		return "Secrets — " + st.Waiting + " is waiting for one"
	}
	return "Secrets"
}

// secretFor is who or what a secret is for, as the list shows it: the
// key a passphrase opens by its whole path, which tells two keys with
// the same file name apart.
func secretFor(it app.SecretItem) string {
	if isSSHKey(it) {
		return it.Fingerprint
	}
	if it.File != "" {
		return it.File
	}
	if it.Kind == secrets.NetworkAdminKey {
		// What it is, as nobody typed it in (#475).
		return adminKeyFor
	}
	return it.User
}

// adminKeyFor says what the network admin key is for, in the list.
const adminKeyFor = "Adds and removes your computers"

// adminKeyGoes says what removing the network admin key means.
const adminKeyGoes = "kakel made it when this computer created or joined the network. With it, this computer adds and removes your computers. " +
	"Once it is gone, it can't any more: your other laptops and desktops, or your recovery sheet, still can, and the network goes on. This can't be undone."

// secretsTroublePad is the room round the line saying the secrets kept on
// this computer only don't read: in from the edge as the header's words are.
var secretsTroublePad = theme.Insets("kakel.secrets.trouble.pad", geom.Insets{Left: 12, Right: 12, Top: 6, Bottom: 8})

// secretsTroubleGap is the room between that line and its OK button.
var secretsTroubleGap = theme.Length("kakel.secrets.trouble.gap", 12)

// secretKey is the row of a secret in the list: its ID, and where it is
// kept. A table cell has no fade of its own, so where a secret changes in
// place, as Let sync keeps its ID, its row is another: the one that was
// shrinks out as the new one grows in, and the cursor stays on its place.
func secretKey(it app.SecretItem) widget.Key {
	if it.Here {
		return widget.Key(it.ID + "\x00here")
	}
	return widget.Key(it.ID)
}

// kindWords is what kind of secret it is, as the list says it and a search
// finds it.
func kindWords(it app.SecretItem) string {
	switch {
	case isSSHKey(it):
		return "SSH key " + it.KeyType
	case it.File != "":
		return "key passphrase"
	}
	// Not "password" or "note": "wor" would find every password.
	return ""
}

// secretWhere is where a secret is kept, as the list shows it: said only
// of one kept on this computer only, out of the vault file and never
// synced.
func secretWhere(it app.SecretItem) string {
	switch {
	case it.Here:
		return "On this computer only"
	case isSSHKey(it) && it.Trouble != "":
		// Why, in Edit.
		return "Doesn't sign in here"
	case it.Trouble != "":
		// A passphrase of a key file that stays one, while the rest sync.
		return "Stays on this computer"
	}
	return ""
}

// keyFingerprint is a key's fingerprint as the list shows it: none for
// the passphrase.
func keyFingerprint(k app.SecretKey) string {
	if k.Passphrase {
		return ""
	}
	return k.Fingerprint
}

// serverNames are the names a secret may be for: the saved servers',
// and the machines connected.
func (w *Window) serverNames() []string {
	var out []string
	for _, h := range w.saved {
		out = append(out, h.Name)
	}
	for _, m := range w.machines() {
		if n := w.nameOf(m); m != machines.Local && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// completesPaths has a field that takes a path on this machine offer
// the rest of a file's or folder's name as it is typed, as Go To does.
func completesPaths(f *widget.TextField) {
	var c pathCompleter
	f.OnChange = func(text string, _ *gunim.UI) gunim.Intent { f.Ghost = c.rest(text); return nil }
}

// pathCompleter completes paths on this machine, reading each folder
// once while it is typed in, rather than on every key: a folder of
// thousands, or one on a slow mount, would hold up the window each time.
type pathCompleter struct {
	dir   string
	names []string
}

// rest is what completes typed into a path on this machine, "" for
// none: the rest of the one name in its folder that starts so, or of
// the part the names that do share.
func (c *pathCompleter) rest(typed string) string {
	at, err := conf.ExpandHome(typed)
	if err != nil || typed == "" {
		return ""
	}
	dir, leaf := filepath.Split(at)
	// Typed up to a separator: a folder, with no name begun in it.
	if leaf == "" || strings.HasSuffix(typed, string(filepath.Separator)) || strings.HasSuffix(typed, "/") {
		return ""
	}
	if dir != c.dir {
		c.dir, c.names = dir, namesIn(dir)
	}
	return restOf(runtime.GOOS == "windows", c.names, leaf)
}

// restOf is what the names starting with leaf share after it, and empty
// when nothing does: whatever the case, where the filesystem pays case
// no mind.
func restOf(anyCase bool, names []string, leaf string) string {
	rest, found := "", false
	for _, name := range names {
		if len(name) <= len(leaf) {
			continue
		}
		starts := strings.HasPrefix(name, leaf)
		if anyCase {
			starts = strings.EqualFold(name[:len(leaf)], leaf)
		}
		if !starts {
			continue
		}
		after := name[len(leaf):]
		if !found {
			rest, found = after, true
			continue
		}
		n := 0
		for n < len(rest) && n < len(after) && rest[n] == after[n] {
			n++
		}
		rest = rest[:n]
		if rest == "" {
			return ""
		}
	}
	return rest
}

// restOfPath is a completer's rest, for a path typed once.
func restOfPath(typed string) string {
	var c pathCompleter
	return c.rest(typed)
}

// namesIn are the names in folder dir, a folder's, or a link's to one,
// ending in the separator.
func namesIn(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		isDir := e.IsDir()
		if e.Type()&fs.ModeSymlink != 0 {
			if info, err := os.Stat(filepath.Join(dir, n)); err == nil {
				isDir = info.IsDir()
			}
		}
		if isDir {
			n += string(filepath.Separator)
		}
		names = append(names, n)
	}
	return names
}
