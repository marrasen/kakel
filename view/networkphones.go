package view

import (
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/words"
)

// Phones in Settings › Network: the phones on the network, under Your
// kakels, and Add a phone, a page of its own that slides in from the
// right and back out. The page walks through its steps under an
// indicator whose fill glides along: what the phone is for, the first
// time, the name and the tests of each relay, one code for each relay,
// and a hub's second code at home, each ticked as the phone reaches it,
// and the start page.

// ntPhone is Add a phone.
const ntPhone = "phone"

// phoneQRSize is the side of a phone's QR code. A config is about 280
// characters: a code of up to 69 modules, 77 with its quiet zone, and
// this gives each 4 pixels, for a camera held in the hand.
var phoneQRSize = theme.Length("kakel.network.phone.qr", 308)

// phoneWordsRoom is the least room the words need beside a code; with
// less they stand under it.
var phoneWordsRoom = theme.Length("kakel.network.phone.words", 220)

// phoneRelayUnder is the room under each relay in the first step.
var phoneRelayUnder = theme.Insets("kakel.network.phone.relay", geom.Insets{Bottom: 14})

// phoneNoteUnder is the room under a phone's line of trouble.
var phoneNoteUnder = theme.Insets("kakel.network.phone.note", geom.Insets{Bottom: 8})

const (
	// phoneTickTime is how long the tick takes to draw itself on.
	phoneTickTime = 350 * time.Millisecond
	// phoneRowAfter is how long after Add a phone starts to slide out the
	// phone's row grows in, so it is seen growing.
	phoneRowAfter = 300 * time.Millisecond
)

// phoneList is the Phones section: the phones, each a row that grows in
// as it is added, and Add a phone….
type phoneList struct {
	node gunim.Node
	list *widget.List
	none *widget.Fold
	add  *widget.Button
	// adds folds the button away on a kakel that adds no phones.
	adds *widget.Fold
	who  *widget.Label
}

func newPhoneList() *phoneList {
	l := &phoneList{list: widget.NewList()}
	l.add = widget.NewButton("Add a phone…")
	l.add.Icon = icon.Smartphone
	l.add.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneAdd{} }
	l.adds = widget.NewFold(buttons(l.add), false)
	l.none = widget.NewFold(faintLabel("No phone is in your network yet."), false)
	l.who = faintLabel("")
	l.who.Fades = true
	l.node = section("Phones", "A phone gets into your network with the WireGuard app, and opens the programs you picked. It needs no kakel.",
		l.adds, l.list, l.none, l.who)
	return l
}

// show shows the phones in n. A kakel that can't sign the roster, as a
// server, only reads them.
func (l *phoneList) show(n app.NetworkState, u *gunim.UI) {
	l.adds.SetOpen(n.Admin, u)
	l.add.Disabled, l.add.Why = n.Busy != "", n.Busy
	l.none.SetOpen(len(n.Phones) == 0, u)
	l.who.Text = "Each phone has a key of its own, and you can remove it here. " +
		"All your phones can open the same programs: those under What your phones can open below."
	if !n.Admin {
		l.who.Text = "A laptop or desktop in the network adds phones. This computer only lists them."
	}
	widget.Sync(l.list, u, n.Phones, func(p app.NetPhone) widget.Key { return widget.Key(p.ID) },
		func(p app.NetPhone) *phoneRow { r := newPhoneRow(); r.show(p, n, nil); return r },
		func(r *phoneRow, p app.NetPhone, u *gunim.UI) { r.show(p, n, u) })
}

// phoneRow is one phone: its icon, its name, which relay it came in by
// last and when, with where from in a tooltip, a line that folds in with
// what to do about it, a dot that lights while it is connected, and its
// menu.
type phoneRow struct {
	held
	name, about *widget.Label
	tip         *widget.Tooltip
	// note says what needs doing, in noteIn.
	note   *widget.Label
	noteIn *widget.Fold
	dot    *widget.StatusDot
	more   *widget.MenuButton
	// does are the intents of the menu's items, in their order.
	does []gunim.Intent
}

// phoneFresh is how long after a handshake a phone is taken for
// connected: WireGuard makes a new one every two minutes while a tunnel
// is in use.
const phoneFresh = 3 * time.Minute

func newPhoneRow() *phoneRow {
	r := &phoneRow{name: widget.NewLabel(""), about: faintLabel(""), note: widget.NewLabel(""), dot: widget.NewStatusDot(look.Faint)}
	r.name.Fades, r.about.Fades, r.note.Fades = true, true, true
	r.about.Size, r.note.Size = widget.CaptionSize, widget.CaptionSize
	r.tip = widget.NewTooltip(r.about, "")
	r.noteIn = widget.NewFold(under(r.note, phoneNoteUnder), false)
	r.more = widget.NewMenuButton("", nil)
	r.more.Chevron, r.more.Small, r.more.Icon = false, true, icon.Ellipsis
	r.more.OnPick = func(i int, _ *gunim.UI) gunim.Intent {
		if i < 0 || i >= len(r.does) {
			return nil
		}
		return r.does[i]
	}
	text := widget.Column(r.name, r.tip, r.noteIn)
	text.Cross = widget.CrossStretch
	row := widget.Row(widget.NewIcon(icon.Smartphone, "phone"), text, r.dot, r.more).Grow(text, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	r.node = row
	return r
}

func (r *phoneRow) show(p app.NetPhone, n app.NetworkState, u *gunim.UI) {
	now := time.Now()
	r.name.Text = p.Name
	r.about.Text = phoneStatusWords(p, now)
	r.tip.Text = ""
	if p.Endpoint != "" {
		r.tip.Text = "From " + p.Endpoint
	}
	on := phoneOn(p, now)
	r.dot.Ink, r.dot.Halo, r.dot.Label = look.Faint, false, "not connected"
	if on {
		r.dot.Ink, r.dot.Halo, r.dot.Label = widget.ToastSuccessInk, true, "connected"
	}
	note, trouble := phoneNoteWords(p)
	if note != "" {
		r.note.Text, r.note.Color = note, look.Faint
		if trouble {
			r.note.Color = widget.ToastWarningInk
		}
	}
	r.noteIn.SetOpen(note != "", u)

	items, does := phoneMenu(p, n)
	r.does = does
	r.more.Tooltip = "More for " + p.Name
	r.more.Disabled, r.more.Why = len(items) == 0, onlyAdmins
	if !slices.EqualFunc(items, r.more.Items(), func(x, y widget.MenuItem) bool {
		return x.Label == y.Label && x.Disabled == y.Disabled && x.Break == y.Break
	}) {
		r.more.SetItems(items)
	}
	if u != nil {
		u.Invalidate()
	}
}

// phoneMenu is a phone's menu, and what each item does. Only a kakel
// that signs has one.
func phoneMenu(p app.NetPhone, n app.NetworkState) ([]widget.MenuItem, []gunim.Intent) {
	if !n.Admin {
		return nil, nil
	}
	busy := n.Busy != ""
	codes := widget.MenuItem{Label: "Show the codes again…", Icon: icon.QrCode, Disabled: busy}
	switch {
	case p.Lost:
		codes.Label, codes.Disabled = p.Name+"'s codes are lost", true
	case !p.Known:
		codes.Disabled = true
	case !p.Here:
		// Its key is there alone.
		codes.Label, codes.Disabled = p.Name+"'s codes are on "+p.KeptBy, true
	}
	return []widget.MenuItem{
		{Label: "Rename…", Icon: icon.Pencil, Disabled: busy || !p.Known},
		codes,
		{Label: "Give it a new key…", Icon: icon.KeyRound, Disabled: busy},
		{Label: "Remove from network…", Icon: icon.Trash2, Danger: true, Break: true, Disabled: busy},
	}, []gunim.Intent{
		app.NetworkPhoneRename{ID: p.ID}, app.NetworkPhoneCodes{ID: p.ID}, app.NetworkPhoneNewKey{ID: p.ID}, app.NetworkPhoneRemove{ID: p.ID},
	}
}

// phoneOn reports whether the phone p is connected, as its last handshake
// says.
func phoneOn(p app.NetPhone, now time.Time) bool {
	return !p.Handshake.IsZero() && now.Sub(p.Handshake) < phoneFresh
}

// phoneStatusWords says by which relay the phone p came in last, and when.
func phoneStatusWords(p app.NetPhone, now time.Time) string {
	switch {
	case !p.Status:
		// A server hears nothing of the phones.
		switch {
		case p.Here:
			return "Its key is in this kakel's secrets"
		case p.KeptBy != "":
			return "Its key is in " + p.KeptBy + "'s secrets"
		}
		return "A phone in your network"
	case phoneOn(p, now):
		return "through " + p.Through + " · handshake " + phoneAgo(now.Sub(p.Handshake))
	case !p.Handshake.IsZero():
		return p.Through + " · " + words.Ago(now.Sub(p.Handshake))
	case p.NewKey:
		return "hasn't used its new key yet"
	case len(p.Unheard) == 1:
		return "waiting for " + p.Unheard[0] + " to say when it connected"
	case len(p.Unheard) > 1:
		return "waiting for the hubs to say when it connected"
	}
	return "never connected"
}

// phoneAgo is how long ago a handshake was, to 10 seconds in the first
// minute: the relays say every 15.
func phoneAgo(d time.Duration) string {
	if d < time.Minute {
		if s := int(d/(10*time.Second)) * 10; s > 0 {
			return strconv.Itoa(s) + " s ago"
		}
	}
	return words.Ago(d)
}

// phoneNoteWords says what to do about the phone p, "" for nothing, and
// whether it is trouble.
func phoneNoteWords(p app.NetPhone) (says string, trouble bool) {
	switch {
	case p.CutShort && p.Here:
		return "Adding it was cut short. kakel takes it off again once every hub answers and your secrets are unlocked, unless you choose Show the codes again… first", true
	case p.CutShort:
		return "Adding it was cut short. kakel takes it off again once every hub answers and your secrets are unlocked", true
	case p.Lost:
		return "codes lost: give it a new key", true
	case !p.Known:
		return "Its name hasn't reached this kakel yet", false
	}
	return "", false
}

// phonePage is Add a phone, one step shown at a time.
func (t *networkTab) phonePage() gunim.Node {
	steps := widget.NewSteps()
	step := -1
	// said are the steps as last shown.
	var said []app.NetPhoneStep
	var page phoneStepPage
	var pages *widget.Pages
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		add := n.PhoneAdd
		if add == nil {
			return
		}
		sayReached(said, add, u)
		said = add.Steps
		items := make([]widget.StepItem, len(add.Steps))
		for i, s := range add.Steps {
			items[i] = widget.StepItem{Label: s.Label, Done: s.Done}
		}
		steps.SetItems(items, u)
		steps.SetCurrent(add.At, u)
		if add.At == step {
			page.show(n, u)
			return
		}
		from := geom.Pt(1, 0)
		if add.At < step {
			from = geom.Pt(-1, 0)
		}
		step = add.At
		switch {
		case add.For != nil:
			page = t.phoneForPage(n)
		case add.Step == 0 && add.Show:
			page = t.phoneRelaysPage()
		case add.Step == 0:
			page = t.phoneNamePage(n)
		case add.Code.Start:
			page = t.phoneStartPage()
		default:
			page = t.phoneCodePage(add.Step)
		}
		page.show(n, nil)
		if pages == nil {
			return
		}
		pages.Show(page.node, from, u)
		if u != nil {
			u.FocusFirstLaidOut(page.first)
		}
	}
	t.sync(t.st, nil)
	pages = widget.NewPages(page.node)
	pages.InTurn, pages.GlideHeight = true, true
	return ntColumn(ntHead(t.st.PhoneAdd.Title), steps, pages)
}

// sayReached has a screen reader say that the phone reached a relay, as
// its step is ticked: nothing has the keyboard there to read it out. was
// are the steps before.
func sayReached(was []app.NetPhoneStep, add *app.NetPhoneAdd, u *gunim.UI) {
	for i := range min(len(was), len(add.Steps)) {
		if s := add.Steps[i]; s.Code && s.Done && !was[i].Done && s.Label == was[i].Label {
			u.Announce(phoneReachedWords(add.Name, s.Reaches))
		}
	}
}

// phoneReachedWords are the words of the tick as the phone called name
// gets in by relay.
func phoneReachedWords(name, relay string) string { return name + " reached " + relay }

// phoneStepPage is the page of one step: what it shows, how it takes the
// state, and what takes the keyboard as it comes in.
type phoneStepPage struct {
	node  gunim.Node
	show  func(n app.NetworkState, u *gunim.UI)
	first gunim.Node
}

// phoneNamePage is the first step: the phone's name, and how each
// relay's tunnel answers.
func (t *networkTab) phoneNamePage(n app.NetworkState) phoneStepPage {
	name := ntField("Name, as pixel")
	name.SetText("phone", nil)
	name.Select(0, len("phone"))
	list := widget.NewList()
	next := widget.NewButton("Show the code")
	next.Kind, next.Icon = widget.ButtonPrimary, icon.QrCode
	commit := func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneNext{Name: name.Text()} }
	next.OnClick = commit
	name.Keys = enterKeys(func(u *gunim.UI) {
		if !next.Disabled {
			u.Send(next, commit(u))
		}
	})
	again := widget.NewButton("Try again")
	again.Icon = icon.RefreshCw
	again.Tooltip = "Check again that the phone will get in"
	again.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneTry{} }
	cancel := widget.NewButton("Cancel")
	cancel.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneDone{} }
	note := newFormNote()
	label := widget.NewLabel("What do you call the phone?")
	label.Face = widget.BoldFont
	row := []gunim.Node{next, again, cancel}
	if n.PhoneAdd.At > 0 {
		// The first step asked what the phone is for.
		back := widget.NewButton("Back")
		back.Icon = icon.ArrowLeft
		back.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneForBack{} }
		row = []gunim.Node{back, next, again, cancel}
	}
	col := ntColumn(label, name,
		faintLabel("Meanwhile kakel checks that the phone will get in."),
		list, note.fold, buttons(row...))
	return phoneStepPage{node: col, first: name, show: func(n app.NetworkState, u *gunim.UI) {
		add := n.PhoneAdd
		syncPhoneRelays(list, n, u)
		next.Disabled, next.Why = add.Why != "" || n.Busy != "", add.Why
		again.Disabled, again.Why = !add.Again || n.Busy != "", "Everything is fine, or still being checked"
		if n.Busy != "" {
			next.Why, again.Why = n.Busy, n.Busy
		}
		note.show(ntPhone, n, u)
		if u != nil {
			u.Invalidate()
		}
	}}
}

// phoneForPage asks what the phone is for, the first time a phone is
// added: a tick for each port the network's kakels offer, and a field for
// one more port of this computer.
func (t *networkTab) phoneForPage(n app.NetworkState) phoneStepPage {
	list := widget.NewList()
	none := widget.NewFold(faintLabel("None of your computers shares a program yet. Add one from this computer below, or go on without: you can add programs later."), false)
	other := ntField("The program's port number, as 8080")
	other.SetText(n.PhoneAdd.For.Other, nil)
	otherLabel := widget.NewLabel("Another program on this computer")
	next := widget.NewButton("Next")
	next.Kind, next.Icon = widget.ButtonPrimary, icon.ArrowRight
	var rows []*phoneForRow
	commit := func(u *gunim.UI) gunim.Intent {
		var picked []app.NetPhonePick
		for _, r := range rows {
			if r.box.Checked() {
				picked = append(picked, app.NetPhonePick{Kakel: r.port.Kakel, Port: r.port.Port})
			}
		}
		return app.NetworkPhoneFor{Picked: picked, Other: other.Text()}
	}
	next.OnClick = commit
	other.Keys = enterKeys(func(u *gunim.UI) {
		if !next.Disabled {
			u.Send(next, commit(u))
		}
	})
	cancel := widget.NewButton("Cancel")
	cancel.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneDone{} }
	// nothing folds open while nothing is picked: that is allowed too.
	nothing := widget.NewFold(faintLabel("With nothing picked, the phone still gets into your network. It has nothing to open there until you add a program, in Settings › Network under What your phones can open."), true)
	picked := func(u *gunim.UI) {
		nothing.SetOpen(strings.TrimSpace(other.Text()) == "" && !slices.ContainsFunc(rows, func(r *phoneForRow) bool { return r.box.Checked() }), u)
	}
	other.OnChange = func(_ string, u *gunim.UI) gunim.Intent { picked(u); return nil }
	note := newFormNote()
	label := widget.NewLabel("What should the phone be able to open?")
	label.Face = widget.BoldFont
	col := ntColumn(label,
		faintLabel("The phone gets into your network by itself. It can then open the programs that you pick here: web pages that run on your computers, and SSH with an SSH app."),
		list, none, otherLabel, other,
		faintLabel("Each program that others can reach has a port, a number: often 22 for SSH, and 8080 or 3000 for a web page. This isn't the port you opened in your router. Your other computers and all your phones can open the program too."),
		widget.NewSection("The program is on another computer", faintLabel("Share it on that computer first: in Settings › Network there, under Programs this computer shares, "+
			"or on a server with kakel -serve -offer-port. It then shows here, with a tick."), false),
		nothing, note.fold, buttons(next, cancel))
	page := phoneStepPage{node: col, show: func(n app.NetworkState, u *gunim.UI) {
		f := n.PhoneAdd.For
		if f == nil {
			return
		}
		widget.Sync(list, u, f.Ports, func(p app.NetPhoneForPort) widget.Key { return widget.Key(p.Kakel + "\x00" + p.Port) },
			func(p app.NetPhoneForPort) *phoneForRow {
				r := newPhoneForRow(p)
				r.box.OnChange = func(_ bool, u *gunim.UI) gunim.Intent { picked(u); return nil }
				rows = append(rows, r)
				return r
			},
			func(r *phoneForRow, p app.NetPhoneForPort, u *gunim.UI) { r.show(p, u) })
		// Rows gone from the list are picked no more.
		rows = slices.DeleteFunc(rows, func(r *phoneForRow) bool {
			return !slices.ContainsFunc(f.Ports, func(p app.NetPhoneForPort) bool { return p.Kakel == r.port.Kakel && p.Port == r.port.Port })
		})
		none.SetOpen(len(f.Ports) == 0, u)
		picked(u)
		next.Disabled, next.Why = n.Busy != "", n.Busy
		note.show(ntPhone, n, u)
		if u != nil {
			u.Invalidate()
		}
	}}
	// The keyboard starts at the first tick, or with none at the field.
	page.show(n, nil)
	page.first = other
	if len(rows) > 0 {
		page.first = rows[0].box
	}
	return page
}

// phoneForRow is a port's tick in what the phone is for: its name and
// kakel, and where it answers there under it.
type phoneForRow struct {
	held
	box  *widget.Checkbox
	port app.NetPhoneForPort
}

func newPhoneForRow(p app.NetPhoneForPort) *phoneForRow {
	r := &phoneForRow{box: widget.NewCheckbox(p.Label), port: p}
	r.box.SetChecked(p.On, nil)
	r.show(p, nil)
	r.node = r.box
	return r
}

func (r *phoneForRow) show(p app.NetPhoneForPort, u *gunim.UI) {
	r.port = p
	r.box.Label = p.Label
	r.box.Detail = "At " + p.Where + " there"
	if p.SSH {
		r.box.Detail = "At " + p.Where + " there. The phone needs an SSH app for it."
	}
	if u != nil {
		u.Invalidate()
	}
}

// phoneRelaysPage is the first step of the codes of a phone in the
// network: what there is to say of the relays before they show. With
// every relay in order it goes on by itself.
func (t *networkTab) phoneRelaysPage() phoneStepPage {
	list := widget.NewList()
	next := widget.NewButton("Show the codes")
	next.Kind, next.Icon = widget.ButtonPrimary, icon.QrCode
	next.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneNext{} }
	again := widget.NewButton("Try again")
	again.Icon = icon.RefreshCw
	again.Tooltip = "Ask every hub again"
	again.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneTry{} }
	stop := widget.NewButton("Close")
	stop.Tooltip = "The phone stays in the network"
	stop.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneDone{} }
	note := newFormNote()
	col := ntColumn(faintLabel("Each hub has a code of its own."), list, note.fold, buttons(next, again, stop))
	return phoneStepPage{node: col, first: next, show: func(n app.NetworkState, u *gunim.UI) {
		add := n.PhoneAdd
		syncPhoneRelays(list, n, u)
		next.Disabled, next.Why = add.Why != "" || n.Busy != "", add.Why
		again.Disabled, again.Why = !add.Again || n.Busy != "", "Every hub is fine, or still being asked"
		if n.Busy != "" {
			next.Why, again.Why = n.Busy, n.Busy
		}
		note.show(ntPhone, n, u)
		if u != nil {
			u.Invalidate()
		}
	}}
}

// syncPhoneRelays shows the relays of the first step in list.
func syncPhoneRelays(list *widget.List, n app.NetworkState, u *gunim.UI) {
	widget.Sync(list, u, n.PhoneAdd.Relays, func(r app.NetPhoneRelay) widget.Key { return widget.Key(r.Address) },
		func(r app.NetPhoneRelay) *phoneRelayRow {
			row := newPhoneRelayRow(r)
			row.show(r, n.Busy, nil)
			return row
		},
		func(row *phoneRelayRow, r app.NetPhoneRelay, u *gunim.UI) { row.show(r, n.Busy, u) })
}

// hubCalled heads what is said of the hub called name.
func hubCalled(name string) string { return "The hub " + name }

// phoneRelayRow is a relay in the first step: what it is called, and its
// lines, each fading from trying to its answer with its icon.
type phoneRelayRow struct {
	held
	name                *widget.Label
	says, outside, here *phoneLine
	// ask folds open where the relay's own address is private, or the
	// network holds a public name for it: now says which one phones use,
	// host is the field for another, and wrong what is wrong with it.
	ask   *widget.Fold
	now   *widget.Label
	nowIn *widget.Fold
	host  *widget.TextField
	use   *widget.Button
	wrong *formNote
	gave  string
	addr  string
}

func newPhoneRelayRow(rl app.NetPhoneRelay) *phoneRelayRow {
	r := &phoneRelayRow{name: widget.NewLabel(hubCalled(rl.Name)), says: newPhoneLine(), outside: newPhoneLine(), here: newPhoneLine(),
		host: ntField("Public name or address, as home.example.net"), use: widget.NewButton("Use it"), wrong: newFormNote(), addr: rl.Address}
	r.name.Face, r.name.Fades = widget.BoldFont, true
	commit := func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneHost{Relay: r.addr, Host: r.host.Text()} }
	r.use.OnClick = commit
	r.host.Keys = enterKeys(func(u *gunim.UI) {
		if !r.use.Disabled {
			u.Send(r.use, commit(u))
		}
	})
	line := widget.Row(r.host, r.use).Grow(r.host, 1)
	line.Cross, line.Gap = widget.CrossCenter, settingsButtons
	r.now = widget.NewLabel("")
	r.now.Fades = true
	r.nowIn = widget.NewFold(r.now, false)
	ask := widget.Column(r.nowIn, line, r.wrong.fold)
	ask.Cross, ask.Gap = widget.CrossStretch, settingsDetail
	r.ask = widget.NewFold(ask, false)
	col := widget.Column(r.name, r.says.fold, r.ask, r.outside.fold, r.here.fold)
	col.Cross, col.Gap = widget.CrossStretch, settingsDetail
	r.node = under(col, phoneRelayUnder)
	return r
}

func (r *phoneRelayRow) show(rl app.NetPhoneRelay, busy string, u *gunim.UI) {
	r.name.Text = hubCalled(rl.Name)
	r.says.show(rl.Says, u)
	r.outside.show(rl.Outside, u)
	r.here.show(rl.Here, u)
	if rl.Host != r.gave {
		r.gave = rl.Host
		if r.host.Text() == "" {
			r.host.SetText(rl.Host, u)
		}
	}
	if rl.HostSays != "" {
		r.now.Text = rl.HostSays
	}
	r.nowIn.SetOpen(rl.HostSays != "", u)
	why := busy
	if why == "" {
		why = rl.HostWaits
	}
	r.use.Disabled, r.use.Why = why != "", why
	r.wrong.show("host", app.NetworkState{Problem: rl.HostProblem, Form: "host", Problems: rl.HostProblems}, u)
	r.ask.SetOpen(rl.AskHost, u)
}

// phoneLine is one line of a relay's: an icon for its tone, which draws
// itself on as the tone comes, and its words, which fade.
type phoneLine struct {
	fold *widget.Fold
	// marks has one icon for each tone, and shows one at a time.
	marks *widget.Pages
	says  *widget.Label
	tone  string
}

func newPhoneLine() *phoneLine { return newPhoneLineIn(noPad) }

// newPhoneLineIn is one with room round it, which folds away with it.
func newPhoneLineIn(room theme.Token[geom.Insets]) *phoneLine {
	l := &phoneLine{says: widget.NewLabel(""), marks: widget.NewPages(phoneMark(""))}
	l.says.Fades = true
	row := widget.Row(l.marks, l.says).Grow(l.says, 1)
	row.Cross, row.Gap = widget.CrossStart, settingsButtons
	l.fold = widget.NewFold(under(row, room), false)
	return l
}

// noPad is no room at all.
var noPad = theme.Insets("kakel.pad.none", geom.Insets{})

// phoneMark is the icon of a line's tone.
func phoneMark(tone string) *widget.Icon {
	var ic *widget.Icon
	switch tone {
	case "good":
		ic = widget.NewIcon(icon.Check, "good")
		ic.Color = widget.ToastSuccessInk
	case "bad":
		ic = widget.NewIcon(icon.X, "problem")
		ic.Color = widget.FieldErrorInk
	case "unsure":
		ic = widget.NewIcon(icon.Info, "note")
		ic.Color = widget.ToastWarningInk
	default:
		ic = widget.NewIcon(icon.LoaderCircle, "")
		ic.Color, ic.Spin = look.Faint, true
	}
	return ic
}

func (l *phoneLine) show(s app.NetPhoneLine, u *gunim.UI) {
	if s.Text != "" {
		l.says.Text = s.Text
		l.says.Color = widget.Ink
		if s.Tone == "" {
			l.says.Color = look.Faint
		}
		if s.Tone != l.tone {
			l.tone = s.Tone
			mark := phoneMark(s.Tone)
			if u != nil && s.Tone != "" {
				mark.DrawOn(phoneTickTime)
			}
			l.marks.Show(mark, geom.Point{}, u)
		}
	}
	l.fold.SetOpen(s.Text != "", u)
	if u != nil {
		u.Invalidate()
	}
}

// numbered is what to do on the phone, a numbered line each, the words
// of all of them starting at one x.
func numbered(does ...*widget.RichText) gunim.Node {
	var cells []gunim.Node
	for i, d := range does {
		cells = append(cells, faintLabel(strconv.Itoa(i+1)+"."), d)
	}
	g := widget.NewGrid([]widget.Track{widget.Auto(), widget.Fr(1)}, cells...)
	g.ColumnGap, g.RowGap = settingsButtons, settingsDetail
	return g
}

// rich is words, with every other part, from the second, in bold.
func rich(parts ...string) *widget.RichText {
	var spans []widget.RichSpan
	for i, p := range parts {
		s := widget.RichSpan{Text: p}
		if i%2 == 1 {
			s.Face = widget.BoldFont
		}
		spans = append(spans, s)
	}
	return widget.NewRichText(spans...)
}

// qrBeside puts a code beside what to do with it, or above it in a pane
// too narrow for both.
func qrBeside(code *widget.QRCode, words ...gunim.Node) gunim.Node {
	l := widget.NewLabelled(widget.Row(code), ntColumn(words...))
	l.LeadWidth, l.BodyRoom = code.Size, phoneWordsRoom
	l.Gap, l.Under = settingsRows, settingsRows
	return l
}

// setPhoneCode has code hold text. A text it can't hold is logged by its
// length, never by what it says: it holds the phone's key.
func setPhoneCode(code *widget.QRCode, text string) {
	if code.Text == text {
		return
	}
	code.Text = text
	if code.Err() != nil {
		log.Printf("network: the phone's config, %d bytes, is too long for a QR code", len(text))
	}
}

// phoneCodePage is the step of one relay's code: the code, what to do
// with it, a line that ticks as the phone gets in, and who can read
// what.
func (t *networkTab) phoneCodePage(step int) phoneStepPage {
	add := t.st.PhoneAdd
	c, name := add.Code, add.Name
	code := widget.NewQRCode("")
	code.Label = "The code for " + c.Relay + "'s tunnel"
	code.Size = phoneQRSize
	wait := newPhoneLine()
	first := rich("On the phone, install ", "WireGuard", " from the Play Store or App Store.")
	if step > 1 {
		first = rich("Open ", "WireGuard", " on the phone again.")
	}
	if add.Show {
		// The app takes no second tunnel of a name it has.
		first = rich("Open ", "WireGuard", " on the phone. If it has a tunnel called ", c.Tunnel, ", delete that first.")
	}
	does := numbered(first,
		rich("Tap ", "+", ", then ", "Scan from QR code", ", and scan this."),
		rich("Name the tunnel ", c.Tunnel, ", and turn it on."))
	next := widget.NewButton("Next")
	next.Kind, next.Icon = widget.ButtonPrimary, icon.ArrowRight
	next.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneNext{Step: step} }
	stop := widget.NewButton("Close")
	stop.Tooltip = "The phone stays in the network"
	stop.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneDone{} }
	keep := widget.NewLabel("")
	keep.Fades = true
	carries := widget.NewLabel("")
	carries.Fades = true
	keeps := widget.Column(keep, under(carries, linkUnder))
	keeps.Cross = widget.CrossStretch
	var beside []gunim.Node
	if c.Home != "" {
		// A hub's code at home: what it is for comes first.
		home := widget.NewLabel(c.Home)
		home.Face = widget.BoldFont
		beside = append(beside, home)
	}
	beside = append(beside, does, wait.fold,
		faintLabel("Only what you open on your own computers goes this way. The rest of the phone's traffic goes out as before."))
	parts := []gunim.Node{qrBeside(code, beside...), keeps}
	codes := 0
	for _, s := range add.Steps {
		if s.Code {
			codes++
		}
	}
	if codes > 1 {
		parts = append(parts, faintLabel("Have one of the tunnels on at a time. The phone opens the same programs through each."))
	}
	parts = append(parts, buttons(next, stop))
	return phoneStepPage{node: ntColumn(parts...), first: next, show: func(n app.NetworkState, u *gunim.UI) {
		c := n.PhoneAdd.Code
		setPhoneCode(code, c.Text.Text())
		if c.Reached {
			wait.show(app.NetPhoneLine{Text: phoneReachedWords(name, c.Relay), Tone: "good"}, u)
		} else {
			wait.show(app.NetPhoneLine{Text: "Waiting for " + name + " to reach " + c.Relay + "…"}, u)
		}
		keep.Text = phoneKeepWords(name, c)
		carries.Text = phoneCarriesWords(name, c)
		if u != nil {
			u.Invalidate()
		}
	}}
}

// phoneKeepWords says who must not see a code, and that the relay reads
// what the phone sends. kakel can't know whose a relay is.
func phoneKeepWords(name string, c app.NetPhoneCode) string {
	return "This code is " + name + "'s key: show it to nobody else. " + capitalWord(c.Relay) + " is the computer that lets the phone in, and it can read what the phone sends to web pages. " +
		"If it is a server you rent, think of who else can get into it."
}

// phoneCarriesWords is the warning under a relay's code: what someone
// with control of it could open, from the addresses it carries now.
func phoneCarriesWords(name string, c app.NetPhoneCode) string {
	if len(c.Carries) == 0 {
		return "The phone has no program to open through " + c.Relay + " yet."
	}
	says := "Through " + c.Relay + ", " + name + " opens " + wordList(c.Carries) + ". Whoever controls " + c.Relay + " could open the same."
	if c.SSH {
		says += " SSH stays safe, as it asks for a sign-in of its own."
	}
	return says
}

// wordList is ws in a sentence: "a", "a and b", "a, b and c".
func wordList(ws []string) string {
	if len(ws) < 2 {
		return strings.Join(ws, "")
	}
	return strings.Join(ws[:len(ws)-1], ", ") + " and " + ws[len(ws)-1]
}

// capitalWord is s with a capital first letter.
func capitalWord(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// phoneStartPage is the last step: the start page's link.
func (t *networkTab) phoneStartPage() phoneStepPage {
	code := widget.NewQRCode("")
	code.Label = "The start page's link, as a QR code"
	code.Size = phoneQRSize
	link := ntMono("")
	done := widget.NewButton("Done")
	done.Kind, done.Icon = widget.ButtonPrimary, icon.Check
	done.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneDone{} }
	node := ntColumn(
		qrBeside(code,
			numbered(
				rich("Leave one tunnel turned ", "on", "."),
				rich("Scan this with the phone's ", "camera", ", and open the link."),
				rich("Add the page to the phone's ", "home screen", ", to find it again.")),
			link,
			faintLabel("This page lists what the phone can open. Chrome says \"Not secure\" beside its address. That is expected here: WireGuard encrypts the way to the hub.")),
		buttons(done))
	return phoneStepPage{node: node, first: done, show: func(n app.NetworkState, u *gunim.UI) {
		text := n.PhoneAdd.Code.Text.Text()
		link.Text = text
		setPhoneCode(code, text)
	}}
}
