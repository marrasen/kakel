package view

import (
	"slices"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
)

// kakel on the phone in Settings › Network (review/phone-kakel-plan.md): the
// step Computers of Add a phone, which What it can use… shows too, the last
// step that pairs the phone's browser, and Phones reach kakel through. Each
// choice folds what follows it in and out, each list grows and shrinks its
// rows, and the code fades from one secret to the next.

// phoneFoldUnder is the room under each fold of a step here that stands with
// others in one place: a closed one leaves no gap, an open one the gap of a
// row.
var phoneFoldUnder = theme.Insets("kakel.network.phone.fold", geom.Insets{Bottom: 16})

// phoneFolds stands folds in one place of an ntColumn, each with
// phoneFoldUnder under it inside: closed, they leave no gap at all.
func phoneFolds(folds ...gunim.Node) gunim.Node {
	col := widget.Column(folds...)
	col.Cross, col.Gap = widget.CrossStretch, theme.Fixed[float32](0)
	return col
}

// useChoices are the cards of the step Computers, in the order of useKinds.
var useKinds = []string{app.NetUseAll, app.NetUseOnly, app.NetUseNone}

// phoneUsePage is the step Computers, and with edit What it can use…: which
// computers the phone may use, the PIN, and the programs, in a fold.
func (t *networkTab) phoneUsePage(n app.NetworkState) phoneStepPage {
	add := n.PhoneAdd
	edit := add.Edit
	u0 := add.Use
	question := widget.NewLabel("Which computers may this phone use?")
	if edit {
		question.Text = "Which computers may " + add.Name + " use?"
	}
	question.Face = widget.BoldFont
	none := "The phone opens only the programs you pick below."
	if edit {
		none = "The phone opens only the programs your phones open."
	}
	choice := widget.NewRadioGroup(
		widget.RadioItem{Label: "All my computers", Detail: "Also ones you add later."},
		widget.RadioItem{Label: "Only these", Detail: "The ones you tick below."},
		widget.RadioItem{Label: "None", Detail: none})
	choice.SetSelected(max(slices.Index(useKinds, u0.Use), 0), nil)

	// Only these: what a tick is, and a tick for each computer.
	ticks := widget.NewList()
	var rows []*phoneUseRow
	asYou := faintLabel("The phone acts as you. From a computer it may use, it reaches your other computers as you can there, by SSH or otherwise: a tick picks what kakel opens on the phone.")
	onlyCol := ntColumn(asYou, ticks)
	only := widget.NewFold(under(onlyCol, phoneFoldUnder), u0.Use == app.NetUseOnly)
	// All: the computers too old for it.
	oldAll := widget.NewLabel("")
	oldAll.Fades, oldAll.Color = true, widget.ToastWarningInk
	oldAllIn := widget.NewFold(under(oldAll, phoneFoldUnder), false)

	pinHead := widget.NewLabel("PIN on the phone")
	pinHead.Face = widget.BoldFont
	pin := widget.NewCheckbox("Ask for a PIN when kakel is opened on the phone")
	pin.Detail = "So somebody who picks up the unlocked phone can't use your computers."
	pin.SetChecked(u0.PIN, nil)
	pinIn := widget.NewFold(under(ntColumn(pinHead, pin), phoneFoldUnder), u0.Use != app.NetUseNone)

	// Other programs: today's page where it asks, else what phones open.
	var form *phoneForForm
	var picked func() (string, []string)
	var programsBody gunim.Node
	sameWords := widget.NewLabel("")
	sameWords.Fades, sameWords.Color = true, look.Faint
	if add.For != nil {
		form = t.phoneForForm(n)
		form.alone = func() bool { kind, _ := picked(); return kind == app.NetUseNone }
		programsBody = ntColumn(faintLabel("Other programs are the same for all your phones."), form.node)
	} else {
		programsBody = sameWords
	}
	programs := widget.NewSection("Other programs, such as T3 Code", programsBody, u0.Use == app.NetUseNone)

	oldCode := widget.NewLabel("")
	oldCode.Fades, oldCode.Color = true, widget.ToastWarningInk
	oldCodeIn := widget.NewFold(under(oldCode, phoneNoteUnder), false)

	picked = func() (string, []string) {
		kind := useKinds[min(max(choice.Selected(), 0), len(useKinds)-1)]
		var ids []string
		for _, r := range rows {
			if r.box.Checked() {
				ids = append(ids, r.id)
			}
		}
		return kind, ids
	}
	// shown folds in what the choice asks next: the ticks with Only these,
	// the PIN unless None, and the programs with None.
	var computers []app.NetPhoneComputer
	shown := func(u *gunim.UI) {
		kind, _ := picked()
		only.SetOpen(kind == app.NetUseOnly, u)
		pinIn.SetOpen(kind != app.NetUseNone, u)
		var old []string
		for _, c := range computers {
			if c.Old {
				old = append(old, c.Name)
			}
		}
		if len(old) > 0 {
			oldAll.Text = phoneOldWords(old)
		}
		oldAllIn.SetOpen(kind == app.NetUseAll && len(old) > 0, u)
		if form != nil {
			form.recheck(u)
		}
		if u != nil {
			u.Invalidate()
		}
	}
	choice.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		shown(u)
		if useKinds[i] == app.NetUseNone {
			// Nothing else is left to pick.
			programs.SetOpen(true, u)
		}
		return nil
	}

	next := widget.NewButton("Next")
	next.Kind, next.Icon = widget.ButtonPrimary, icon.ArrowRight
	if edit {
		next.Label, next.Icon = "Save", icon.Check
	}
	commit := func(u *gunim.UI) gunim.Intent {
		kind, ids := picked()
		in := app.NetworkPhoneFor{Use: kind, Only: ids, PIN: pin.Checked()}
		if form != nil {
			in.Picked, in.Other = form.picked()
		}
		return in
	}
	next.OnClick = commit
	if form != nil {
		form.other.Keys = enterKeys(func(u *gunim.UI) {
			if !next.Disabled {
				u.Send(next, commit(u))
			}
		})
	}
	cancel := widget.NewButton("Cancel")
	cancel.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneDone{} }
	note := newFormNote()
	col := ntColumn(question,
		faintLabel("The phone can open terminals and files on them, with all the rights you have there."),
		choice, phoneFolds(only, oldAllIn, pinIn, programs), oldCodeIn, note.fold, buttons(next, cancel))
	page := phoneStepPage{node: col, first: choice, show: func(n app.NetworkState, u *gunim.UI) {
		use := n.PhoneAdd.Use
		if use == nil {
			return
		}
		computers = use.Computers
		widget.Sync(ticks, u, use.Computers, func(c app.NetPhoneComputer) widget.Key { return widget.Key(c.ID) },
			func(c app.NetPhoneComputer) *phoneUseRow {
				r := newPhoneUseRow(c, slices.Contains(use.Only, c.ID))
				rows = append(rows, r)
				return r
			},
			func(r *phoneUseRow, c app.NetPhoneComputer, u *gunim.UI) { r.show(c, u) })
		rows = slices.DeleteFunc(rows, func(r *phoneUseRow) bool {
			return !slices.ContainsFunc(use.Computers, func(c app.NetPhoneComputer) bool { return c.ID == r.id })
		})
		if form != nil {
			form.show(n, u)
		}
		switch {
		case len(use.Programs) > 0:
			sameWords.Text = "Other programs are the same for all your phones. They open " + wordList(use.Programs) +
				". Change them in Settings › Network under What your phones can open."
		default:
			sameWords.Text = "Other programs are the same for all your phones. They open none yet: add one in Settings › Network under What your phones can open."
		}
		if len(use.OldCode) > 0 {
			oldCode.Text = n.PhoneAdd.Name + "'s WireGuard code doesn't lead to kakel through " + wordList(use.OldCode) +
				" yet. Saving shows its codes again, to scan."
		}
		oldCodeIn.SetOpen(len(use.OldCode) > 0, u)
		shown(u)
		next.Disabled, next.Why = n.Busy != "", n.Busy
		note.show(ntPhone, n, u)
		if u != nil {
			u.Invalidate()
		}
	}}
	page.show(n, nil)
	return page
}

// phoneOldWords says that kakel on the computers old is too old to be used
// from the phone.
func phoneOldWords(old []string) string {
	if len(old) == 1 {
		return "kakel on " + old[0] + " is too old to be used from the phone: update it there."
	}
	return "kakel on " + wordList(old) + " is too old to be used from the phone: update it there."
}

// phoneUseRow is a computer's tick under Only these.
type phoneUseRow struct {
	held
	box *widget.Checkbox
	id  string
}

func newPhoneUseRow(c app.NetPhoneComputer, on bool) *phoneUseRow {
	r := &phoneUseRow{box: widget.NewCheckbox(""), id: c.ID}
	r.box.DetailFades = true
	r.box.SetChecked(on, nil)
	r.show(c, nil)
	r.node = r.box
	return r
}

func (r *phoneUseRow) show(c app.NetPhoneComputer, u *gunim.UI) {
	r.box.Label = c.Name
	if c.Here {
		r.box.Label = c.Name + " · this computer"
	}
	r.box.Detail = ""
	if c.Old {
		r.box.Detail = "kakel there is too old to be used from the phone: update it there."
	}
	if u != nil {
		u.Invalidate()
	}
}

// phoneForForm is what the phone is for, in the fold Other programs, the
// first time a phone is added: a tick for each program the network's kakels
// share, and a field for one more port of this computer.
type phoneForForm struct {
	node   gunim.Node
	other  *widget.TextField
	rows   []*phoneForRow
	list   *widget.List
	none   *widget.Fold
	picked func() ([]app.NetPhonePick, string)
	show   func(n app.NetworkState, u *gunim.UI)
	// nothing folds open while nothing is picked and the phone uses no
	// computer either: that is allowed too, and said. alone tells it so.
	nothing *widget.Fold
	alone   func() bool
	recheck func(u *gunim.UI)
}

func (t *networkTab) phoneForForm(n app.NetworkState) *phoneForForm {
	f := &phoneForForm{list: widget.NewList()}
	f.none = widget.NewFold(faintLabel("None of your computers shares a program yet. Add one from this computer below, or go on without: you can add programs later."), false)
	f.other = ntField("A port number, as 8080")
	f.other.SetText(n.PhoneAdd.For.Other, nil)
	// Seen in use: the phone's name typed here (#601). The label asks for a
	// number.
	otherLabel := widget.NewLabel("Port number of another program on this computer")
	f.picked = func() ([]app.NetPhonePick, string) {
		var picked []app.NetPhonePick
		for _, r := range f.rows {
			if r.box.Checked() {
				picked = append(picked, app.NetPhonePick{Kakel: r.port.Kakel, Port: r.port.Port})
			}
		}
		return picked, f.other.Text()
	}
	f.nothing = widget.NewFold(faintLabel("With nothing picked, the phone still gets into your network. It has nothing to open there until you add a program, in Settings › Network under What your phones can open."), false)
	f.alone = func() bool { return true }
	f.recheck = func(u *gunim.UI) {
		f.nothing.SetOpen(f.alone() && strings.TrimSpace(f.other.Text()) == "" &&
			!slices.ContainsFunc(f.rows, func(r *phoneForRow) bool { return r.box.Checked() }), u)
	}
	f.other.OnChange = func(_ string, u *gunim.UI) gunim.Intent { f.recheck(u); return nil }
	f.node = ntColumn(
		faintLabel("The phone can also open programs that you pick here: web pages that run on your computers, and SSH with an SSH app."),
		f.list, f.none, otherLabel, f.other,
		faintLabel("Each program that others can reach has a port, a number: often 22 for SSH, and 8080 or 3000 for a web page. This isn't the port you opened in your router. Your other computers and all your phones can open the program too."),
		widget.NewSection("The program is on another computer", faintLabel("Share it on that computer first: in Settings › Network there, under Programs this computer shares, "+
			"or on a server with kakel -serve -offer-port. It then shows here, with a tick."), false),
		f.nothing)
	f.show = func(n app.NetworkState, u *gunim.UI) {
		fr := n.PhoneAdd.For
		if fr == nil {
			return
		}
		widget.Sync(f.list, u, fr.Ports, func(p app.NetPhoneForPort) widget.Key { return widget.Key(p.Kakel + "\x00" + p.Port) },
			func(p app.NetPhoneForPort) *phoneForRow {
				r := newPhoneForRow(p)
				r.box.OnChange = func(_ bool, u *gunim.UI) gunim.Intent { f.recheck(u); return nil }
				f.rows = append(f.rows, r)
				return r
			},
			func(r *phoneForRow, p app.NetPhoneForPort, u *gunim.UI) { r.show(p, u) })
		f.rows = slices.DeleteFunc(f.rows, func(r *phoneForRow) bool {
			return !slices.ContainsFunc(fr.Ports, func(p app.NetPhoneForPort) bool { return p.Kakel == r.port.Kakel && p.Port == r.port.Port })
		})
		f.none.SetOpen(len(fr.Ports) == 0, u)
		f.recheck(u)
	}
	f.show(n, nil)
	return f
}

// phonePairPage is the last step, kakel on the phone: the code for the
// phone's camera, what to do on the phone, and each browser that paired.
func (t *networkTab) phonePairPage(n app.NetworkState) phoneStepPage {
	name := n.PhoneAdd.Name
	head := widget.NewLabel("Now scan this with the phone's camera, not with WireGuard.")
	head.Face = widget.BoldFont
	ticked := widget.NewLabel("")
	ticked.Fades = true
	tickedIn := widget.NewFold(under(ticked, phoneFoldUnder), false)
	why := widget.NewLabel("")
	why.Fades, why.Color = true, widget.ToastWarningInk
	hubs := widget.NewList()
	whyIn := widget.NewFold(under(ntColumn(why, hubs), phoneFoldUnder), false)
	again := widget.NewButton("Show")
	again.Icon = icon.QrCode
	again.Tooltip = "Show the WireGuard code again"
	again.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneCodeAgain{} }
	oldSays := widget.NewLabel("")
	oldSays.Fades, oldSays.Color = true, widget.ToastWarningInk
	oldIn := widget.NewFold(under(ntColumn(oldSays, buttons(again)), phoneFoldUnder), false)
	warn := widget.NewLabel("")
	warn.Fades, warn.Color = true, widget.ToastWarningInk
	warnIn := widget.NewFold(under(warn, phoneFoldUnder), false)

	code := widget.NewQRCode("")
	code.Label = "The code that opens kakel in the phone's browser"
	code.Size = phoneQRSize
	pinWords := widget.NewLabel("")
	pinWords.Fades = true
	// Where the phone has codes for more hubs that show kakel: which one
	// this code is for. The browser pairs through it alone.
	others := widget.NewLabel("")
	others.Fades = true
	othersIn := widget.NewFold(under(others, phoneFoldUnder), false)
	home := widget.NewLabel("Then add the page to the phone's home screen, and open kakel from there from now on.")
	home.Face = widget.BoldFont
	browsers := widget.NewList()
	full := widget.NewFold(under(faintLabel("Four browsers paired, the most at one time. Show the codes again… pairs more."), phoneFoldUnder), false)
	failed := widget.NewLabel("")
	failed.Fades, failed.Color = true, widget.FieldErrorInk
	failedIn := widget.NewFold(under(failed, phoneFoldUnder), false)
	codeIn := widget.NewFold(ntColumn(head,
		qrBeside(code,
			faintLabel("It opens kakel in the phone's browser."),
			phoneFolds(othersIn, pinWords),
			home,
			faintLabel("iPhone: tap Share, then Add to Home Screen."),
			faintLabel("Android: tap ⋮, then Add to Home screen.")),
		phoneFolds(under(browsers, phoneFoldUnder), full, failedIn)), false)
	onWords := faintLabel("")
	onIn := widget.NewFold(under(onWords, phoneFoldUnder), false)
	done := widget.NewButton("Done")
	done.Kind, done.Icon = widget.ButtonPrimary, icon.Check
	done.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneDone{} }
	node := ntColumn(phoneFolds(tickedIn, whyIn, oldIn, warnIn, codeIn, onIn), buttons(done))
	return phoneStepPage{node: node, first: done, show: func(n app.NetworkState, u *gunim.UI) {
		p := n.PhoneAdd.Pair
		if p == nil {
			return
		}
		if len(p.Ticked) > 0 {
			ticked.Text = "Your phones reach kakel through " + wordList(p.Ticked) + ". You can change that in Settings › Network, under Phones reach kakel through."
		}
		tickedIn.SetOpen(len(p.Ticked) > 0, u)
		if p.Why != "" {
			why.Text = p.Why
		}
		whyIn.SetOpen(p.Why != "", u)
		syncKakelHubs(hubs, p.Hubs, n, u)
		if p.OldCode {
			oldSays.Text = name + "'s WireGuard code is from before " + p.Hub + " showed kakel. Show it again, and scan it with WireGuard first."
		}
		oldIn.SetOpen(p.OldCode, u)
		if len(p.Warn) > 0 {
			warn.Text = strings.Join(p.Warn, " ")
		}
		warnIn.SetOpen(len(p.Warn) > 0, u)
		text := p.Text.Text()
		if text != "" {
			setPhoneCode(code, text)
		}
		if len(p.Others) > 0 {
			others.Text = "This code is for " + p.Hub + ": open kakel with the " + p.Hub + " tunnel on. Through " + wordList(p.Others) +
				", kakel can't open on this phone yet."
		}
		othersIn.SetOpen(len(p.Others) > 0, u)
		switch {
		case !p.PIN:
			pinWords.Text = "It asks for no PIN: you turned that off."
		case p.Chosen:
			pinWords.Text = "The PIN is chosen. Any other browser on this phone uses the same one."
		case p.NewPIN:
			pinWords.Text = "The phone asks there for a new PIN, twice."
		default:
			pinWords.Text = "The phone asks for a PIN there, twice."
		}
		codeIn.SetOpen(text != "", u)
		widget.Sync(browsers, u, p.Browsers, func(b app.NetPhoneBrowser) widget.Key { return widget.Key(b.Name + "\x00" + b.At.String()) },
			func(b app.NetPhoneBrowser) *phoneLineRow { return newPhoneLineRow(phonePairedWords(b, name)) },
			func(r *phoneLineRow, b app.NetPhoneBrowser, u *gunim.UI) {})
		full.SetOpen(p.Full, u)
		if p.Failed != "" {
			failed.Text = "Couldn't pair the browser: " + p.Failed + "."
		}
		failedIn.SetOpen(p.Failed != "", u)
		// Said once there is a hub: its tunnel is named after it.
		if hub := p.Hub; hub != "" {
			onWords.Text = "kakel opens on the phone only while WireGuard is on and " + hub + " is on. If the page doesn't load, open the WireGuard app and turn " + hub + " on."
		}
		onIn.SetOpen(p.Hub != "", u)
		if u != nil {
			u.Invalidate()
		}
	}}
}

// phonePairedWords is the line of a browser that paired.
func phonePairedWords(b app.NetPhoneBrowser, phone string) string {
	return b.Name + " on " + phone + " paired at " + b.At.Format("15:04")
}

// phoneLineRow is a line that grows into a list, ticked.
type phoneLineRow struct {
	held
}

func newPhoneLineRow(says string) *phoneLineRow {
	l := newPhoneLine()
	l.show(app.NetPhoneLine{Text: says, Tone: "good"}, nil)
	return &phoneLineRow{held: held{node: l.fold}}
}

// kakelHubs is the section Phones reach kakel through: a tick for each hub.
type kakelHubs struct {
	node gunim.Node
	list *widget.List
}

func newKakelHubs() *kakelHubs {
	h := &kakelHubs{list: widget.NewList()}
	h.node = section("Phones reach kakel through", "Your phones reach your computers through these. Whoever runs one could use your computers through your phones, "+
		"so tick only computers you own, not a rented server.", h.list)
	return h
}

func (h *kakelHubs) show(n app.NetworkState, u *gunim.UI) { syncKakelHubs(h.list, n.KakelHubs, n, u) }

// syncKakelHubs shows hubs in list, a tick each.
func syncKakelHubs(list *widget.List, hubs []app.NetKakelHub, n app.NetworkState, u *gunim.UI) {
	widget.Sync(list, u, hubs, func(k app.NetKakelHub) widget.Key { return widget.Key(k.Address) },
		func(k app.NetKakelHub) *kakelHubRow { r := newKakelHubRow(k); r.show(k, n, nil); return r },
		func(r *kakelHubRow, k app.NetKakelHub, u *gunim.UI) { r.show(k, n, u) })
}

// kakelHubRow is a hub's tick.
type kakelHubRow struct {
	held
	box  *widget.Checkbox
	addr string
}

func newKakelHubRow(k app.NetKakelHub) *kakelHubRow {
	r := &kakelHubRow{box: widget.NewCheckbox(k.Name), addr: k.Address}
	r.box.DetailFades = true
	r.box.SetChecked(k.On, nil)
	r.box.OnChange = func(on bool, u *gunim.UI) gunim.Intent { return app.NetworkKakelHub{Relay: r.addr, On: on} }
	r.node = r.box
	return r
}

func (r *kakelHubRow) show(k app.NetKakelHub, n app.NetworkState, u *gunim.UI) {
	r.box.Label = k.Name
	r.box.Detail = ""
	// Why it is unticked, where that is so.
	switch {
	case k.On:
	case k.Rented && k.Never:
		r.box.Detail = "kakel can't tell if this is your own computer. Leave it unticked if you rent it."
	case !k.Never:
		r.box.Detail = "Unticked, here or on another of your laptops and desktops."
	}
	r.box.SetChecked(k.On, u)
	r.box.Disabled, r.box.Why = !n.Admin || n.Busy != "", onlyAdmins
	if n.Busy != "" {
		r.box.Why = n.Busy
	}
	if u != nil {
		u.Invalidate()
	}
}
