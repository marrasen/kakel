package view

import (
	"slices"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
)

// Phone addresses in Settings › Network: each address phones open, where
// it leads, and the relays that carry it, each a button that is lit while
// it does. A relay that isn't the user's own says what that means first,
// in a warning that grows in under the buttons, with Allow and Cancel.
// Addresses grow into the list as they are added and shrink out as they
// go, and Add an address… unfolds its form under them.

// phoneAddrs is the Phone addresses section.
type phoneAddrs struct {
	node gunim.Node
	list *widget.List
	none *widget.Fold
	// noneSays says there is no address, and what to do when no kakel
	// offers a port.
	noneSays *widget.Label

	// adds folds Add an address… away on a kakel that changes none, with
	// note, what went wrong with the section as a whole.
	add  *widget.Button
	adds *widget.Fold
	note *formNote
	form *addrForm

	// The relays of new addresses: what they are, Change…, and the relays
	// it unfolds.
	carried *widget.Label
	change  *widget.Button
	changes *widget.Fold
	picksIn *widget.Fold
	picks   *carrierPicks
	defNote *formNote

	names     *widget.Switch
	namesNote *formNote
	means     *widget.Label
	meansIn   *widget.Fold
}

// newPhoneAddrs is the section for the state n, which show then shows.
func newPhoneAddrs(n app.NetworkState) *phoneAddrs {
	p := &phoneAddrs{list: widget.NewList(), noneSays: faintLabel(""), note: newFormNote(), defNote: newFormNote(), namesNote: newFormNote(),
		carried: widget.NewLabel(""), means: widget.NewLabel("")}
	p.noneSays.Fades, p.carried.Fades, p.means.Fades = true, true, true
	p.none = widget.NewFold(p.noneSays, false)
	p.add = widget.NewButton("Add an address…")
	p.add.Icon = icon.Plus
	p.form = newAddrForm(n.PhoneMap)
	p.add.OnClick = func(u *gunim.UI) gunim.Intent {
		if p.form.st.PhoneMap.None != "" {
			return app.NetworkAddrNone{}
		}
		p.form.open(u)
		return nil
	}
	p.form.closed = func(u *gunim.UI) { u.Focus(p.add) }
	p.adds = widget.NewFold(buttons(p.add), false)

	p.change = widget.NewButton("Change…")
	p.change.Small = true
	p.change.Tooltip = "Pick the relays that carry new addresses"
	p.picks = newCarrierPicks(n.PhoneMap.Carriers, func(relay string, on bool) gunim.Intent {
		return app.NetworkAddrDefault{Relay: relay, On: on}
	})
	p.picksIn = widget.NewFold(under(p.picks.node, linkUnder), false)
	p.change.OnClick = func(u *gunim.UI) gunim.Intent {
		p.picksIn.SetOpen(!p.picksIn.Open(), u)
		return nil
	}
	p.changes = widget.NewFold(p.change, false)
	p.changes.Axis = widget.Horizontal
	line := widget.NewWrap(p.carried, p.changes)
	line.Gap, line.Cross = settingsButtons, widget.CrossCenter
	carried := widget.Column(line, p.picksIn, p.defNote.fold)
	carried.Cross, carried.PartGaps = widget.CrossStretch, true

	p.names = widget.NewSwitch("Names for phones")
	p.names.Tooltip = "Let phones open a service by a name, as t3.desktop.kakel"
	p.names.OnChange = func(on bool, _ *gunim.UI) gunim.Intent { return app.NetworkAddrNames{On: on} }
	p.meansIn = widget.NewFold(marked(phoneMark("unsure"), p.means), false)
	names := widget.Column(p.names,
		faintLabel("With names on, the relay sees every name the phone looks up while the tunnel is on, and if the relay is down the phone can't look up anything until you turn the tunnel off."),
		faintLabel("Names don't work on a phone with a Private DNS provider set, in Android's Settings › Network › Private DNS. The addresses always do."),
		p.namesNote.fold, p.meansIn)
	names.Cross, names.Gap, names.PartGaps = widget.CrossStretch, settingsDetail, true

	p.node = section("Phone addresses", "Each address a phone can open, and the port of a kakel it leads to. Phones reach these and nothing else.",
		foldColumn(p.none, p.list, p.adds, p.note.fold, p.form.fold, carried, names))
	return p
}

// foldColumn is ntColumn for parts that fold away: each takes the gap
// beside it along.
func foldColumn(parts ...gunim.Node) gunim.Node {
	col := widget.Column(parts...)
	col.Cross, col.Gap, col.PartGaps = widget.CrossStretch, settingsRows, true
	return col
}

// marked is words with their mark before the first line.
func marked(mark *widget.Icon, says *widget.Label) gunim.Node {
	row := widget.Row(mark, says).Grow(says, 1)
	row.Cross, row.Gap = widget.CrossStart, settingsButtons
	return row
}

// busyOn is n as a form's note shows it: what is being done only on the
// form it was asked on.
func busyOn(n app.NetworkState, form string) app.NetworkState {
	out := app.NetworkState{Problem: n.Problem, Form: n.Form, Problems: n.Problems}
	if n.PhoneMap.BusyForm == form {
		out.Busy = n.PhoneMap.Busy
	}
	return out
}

// onlyAdmins says why a server kakel changes no address.
const onlyAdmins = "Only a laptop or desktop holding the network's admin key changes the phone addresses."

// addrsWait says why the addresses can't be changed now, "" when they
// can.
func addrsWait(n app.NetworkState) string {
	if !n.Admin {
		return onlyAdmins
	}
	return n.PhoneMap.Wait
}

// show shows the addresses in n.
func (p *phoneAddrs) show(n app.NetworkState, u *gunim.UI) {
	m, wait := n.PhoneMap, addrsWait(n)
	p.noneSays.Text = "Phones can open nothing on your kakels yet."
	p.add.Disabled, p.add.Why = wait != "", wait
	if len(m.Kakels) == 0 {
		const offer = "None of your kakels offers a port yet. Offer one under Ports this kakel offers."
		p.noneSays.Text = offer
		if wait == "" {
			p.add.Disabled, p.add.Why = true, offer
		}
	}
	p.none.SetOpen(len(m.Rows) == 0, u)
	p.adds.SetOpen(n.Admin, u)
	p.note.show(app.NetFormAddrs, busyOn(n, app.NetFormAddrs), u)
	widget.Sync(p.list, u, m.Rows, func(r app.NetPhoneAddr) widget.Key { return widget.Key(r.Key) },
		func(r app.NetPhoneAddr) *addrRow { row := newAddrRow(r); row.show(r, n, nil); return row },
		func(row *addrRow, r app.NetPhoneAddr, u *gunim.UI) { row.show(r, n, u) })
	p.form.show(n, u)

	p.carried.Text = m.Default
	p.changes.SetOpen(n.Admin, u)
	p.picks.show(m.Carriers, wait, u)
	p.defNote.show(app.NetFormAddrDefault, busyOn(n, app.NetFormAddrDefault), u)

	p.names.SetChecked(m.Names, u)
	p.names.Disabled, p.names.Why = wait != "", wait
	p.namesNote.show(app.NetFormAddrNames, busyOn(n, app.NetFormAddrNames), u)
	if m.NamesNote != "" {
		p.means.Text = m.NamesNote
	}
	p.meansIn.SetOpen(m.NamesNote != "", u)
	if u != nil {
		u.Invalidate()
	}
}

// addrRow is one address: the address, where it leads, its name, the
// relays that carry it, and what keeps phones from opening it.
type addrRow struct {
	held
	icon              *widget.Icon
	addr, goes, named *widget.Label
	namedIn           *widget.Fold
	// says is what keeps phones from opening it, beside mark.
	mark    *widget.Icon
	says    *widget.Label
	saysIn  *widget.Fold
	picks   *carrierPicks
	picksIn *widget.Fold
	note    *formNote
	more    *widget.MenuButton
	row     app.NetPhoneAddr
	// does are the intents of the menu's items, in their order.
	does []gunim.Intent
}

var (
	// addrRowUnder is the room under each address.
	addrRowUnder = theme.Insets("kakel.network.addr", geom.Insets{Bottom: 14})
	// addrRest puts what is under an address in line with it, past its
	// icon, and addrHeadGap is the room between.
	addrRest    = theme.Insets("kakel.network.addr.rest", geom.Insets{Left: 24})
	addrHeadGap = theme.Length("kakel.network.addr.gap", 0)
	// addrPicksOver is the room over an address's relays.
	addrPicksOver = theme.Insets("kakel.network.addr.relays", geom.Insets{Top: 6})
)

func newAddrRow(a app.NetPhoneAddr) *addrRow {
	r := &addrRow{addr: ntMono(""), goes: widget.NewLabel(""), named: ntMono(""), says: widget.NewLabel(""), note: newFormNote()}
	r.icon = widget.NewIcon(icon.Globe, "")
	if a.SSH {
		r.icon.Icon = icon.SquareTerminal
	}
	for _, l := range []*widget.Label{r.addr, r.goes, r.named, r.says} {
		l.Fades = true
	}
	r.named.Size, r.named.Color = widget.CaptionSize, look.Faint
	r.namedIn = widget.NewFold(r.named, false)
	r.mark = phoneMark("unsure")
	r.saysIn = widget.NewFold(marked(r.mark, r.says), false)
	r.picks = newCarrierPicks(a.Relays, func(relay string, on bool) gunim.Intent {
		return app.NetworkAddrVia{Key: r.row.Key, Relay: relay, On: on}
	})
	r.picksIn = widget.NewFold(under(r.picks.node, addrPicksOver), !a.Gone)
	r.more = widget.NewMenuButton("", nil)
	r.more.Chevron, r.more.Small, r.more.Icon = false, true, icon.Ellipsis
	r.more.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		if i < len(r.does) {
			return r.does[i]
		}
		return nil
	}
	head := widget.Row(r.icon, r.addr, r.more).Grow(r.addr, 1)
	head.Cross, head.Gap = widget.CrossCenter, settingsButtons
	rest := widget.Column(r.goes, r.namedIn, r.saysIn, r.picksIn, r.note.fold)
	rest.Cross, rest.PartGaps = widget.CrossStretch, true
	col := widget.Column(head, under(rest, addrRest))
	col.Cross, col.Gap = widget.CrossStretch, addrHeadGap
	r.node = under(col, addrRowUnder)
	return r
}

func (r *addrRow) show(a app.NetPhoneAddr, n app.NetworkState, u *gunim.UI) {
	r.row = a
	what := a.Port + " on " + a.KakelName
	r.addr.Text = a.Addr
	r.goes.Text = what
	if a.Goes != "" {
		r.goes.Text += " · " + a.Goes
	}
	r.addr.Color, r.goes.Color, r.says.Color, r.icon.Color = widget.Ink, widget.Ink, widget.Ink, widget.Ink
	r.mark.Color = widget.ToastWarningInk
	if a.Gone {
		r.addr.Color, r.goes.Color, r.says.Color, r.icon.Color = look.Faint, look.Faint, look.Faint, look.Faint
		r.mark.Color = look.Faint
	}
	if a.Name != "" {
		r.named.Text = a.Name
		if !n.PhoneMap.Names {
			r.named.Text += " (names are off)"
		}
	}
	r.namedIn.SetOpen(a.Name != "", u)
	if a.Says != "" {
		r.says.Text = a.Says
	}
	r.saysIn.SetOpen(a.Says != "", u)
	wait := addrsWait(n)
	if !a.Gone {
		r.picks.about = what
		r.picks.show(a.Relays, wait, u)
	}
	r.picksIn.SetOpen(!a.Gone, u)
	r.note.show(a.Form(), busyOn(n, a.Form()), u)

	r.more.Tooltip = "More for " + a.Addr + ", " + what
	var items []widget.MenuItem
	r.does = nil
	add := func(it widget.MenuItem, in gunim.Intent) { items, r.does = append(items, it), append(r.does, in) }
	if !a.Gone {
		copies := "Copy link"
		if a.SSH {
			copies = "Copy ssh command"
		}
		add(widget.MenuItem{Label: copies, Icon: icon.Copy}, app.NetworkAddrCopy{Key: a.Key})
		if n.Admin {
			add(widget.MenuItem{Label: "Name…", Icon: icon.Pencil, Disabled: wait != ""}, app.NetworkAddrName{Key: a.Key})
		}
	}
	if n.Admin {
		add(widget.MenuItem{Label: "Delete", Icon: icon.Trash2, Danger: true, Break: len(items) > 0, Disabled: wait != ""}, app.NetworkAddrDelete{Key: a.Key})
	}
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

// carrierPicks are the network's relays as buttons, each lit while its
// relay carries what they are about. One that isn't the user's own box
// asks first, in a warning that grows in under them.
type carrierPicks struct {
	node gunim.Node
	wrap *widget.Wrap
	// each are the buttons, by relay, each in a fold that grows it in as a
	// relay is added and shrinks it out as one is removed; order is the
	// relays as shown.
	each  map[string]*carrierPick
	order []string

	warn   *widget.Fold
	says   *widget.Label
	allow  *widget.Button
	cancel *widget.Button
	// asking is the relay the warning is about, "" while it is shut.
	asking string
	// pick is what a click does, and about what the buttons carry, for a
	// screen reader.
	pick  func(relay string, on bool) gunim.Intent
	about string
}

// carrierPick is one relay's button.
type carrierPick struct {
	fold *widget.Fold
	b    *widget.Button
	c    app.NetPhoneCarrier
}

func newCarrierPicks(cs []app.NetPhoneCarrier, pick func(relay string, on bool) gunim.Intent) *carrierPicks {
	p := &carrierPicks{each: map[string]*carrierPick{}, says: widget.NewLabel(""), pick: pick, about: "new addresses"}
	lead := faintLabel("Carried by")
	lead.Size = widget.CaptionSize
	kids := []gunim.Node{lead}
	for _, c := range cs {
		k := p.newPick(c)
		p.each[c.Relay], p.order = k, append(p.order, c.Relay)
		kids = append(kids, k.fold)
	}
	p.wrap = widget.NewWrap(kids...)
	p.wrap.Gap, p.wrap.Cross = settingsButtons, widget.CrossCenter
	p.says.Fades = true
	p.allow, p.cancel = widget.NewButton("Allow"), widget.NewButton("Cancel")
	p.allow.OnClick = func(u *gunim.UI) gunim.Intent {
		relay := p.asking
		p.shut(u)
		if relay == "" {
			return nil
		}
		return p.pick(relay, true)
	}
	p.cancel.OnClick = func(u *gunim.UI) gunim.Intent { p.shut(u); return nil }
	warn := widget.Column(marked(phoneMark("unsure"), p.says), buttons(p.allow, p.cancel))
	warn.Cross, warn.Gap = widget.CrossStretch, settingsButtons
	p.warn = widget.NewFold(under(warn, linkUnder), false)
	col := widget.Column(p.wrap, p.warn)
	col.Cross = widget.CrossStretch
	p.node = col
	return p
}

// shut folds the warning away, the keyboard back at the relay it was
// about.
func (p *carrierPicks) shut(u *gunim.UI) {
	if k := p.each[p.asking]; k != nil && u != nil {
		u.Focus(k.b)
	}
	p.asking = ""
	p.warn.SetOpen(false, u)
}

func (p *carrierPicks) newPick(c app.NetPhoneCarrier) *carrierPick {
	k := &carrierPick{b: widget.NewButton(c.Name), c: c}
	k.b.Small = true
	k.b.OnClick = func(u *gunim.UI) gunim.Intent {
		switch {
		case p.asking == k.c.Relay:
			p.shut(u)
			return nil
		case !k.c.On && k.c.Warn != "":
			p.asking, p.says.Text = k.c.Relay, k.c.Warn
			p.allow.Tooltip = "Let " + k.c.Name + " carry " + p.about
			p.warn.SetOpen(true, u)
			u.Focus(p.allow)
			return nil
		}
		return p.pick(k.c.Relay, !k.c.On)
	}
	k.fold = widget.NewFold(k.b, true)
	k.fold.Axis = widget.Horizontal
	return k
}

// show shows the relays cs. wait, when not "", says why none can be
// clicked now.
func (p *carrierPicks) show(cs []app.NetPhoneCarrier, wait string, u *gunim.UI) {
	if u != nil {
		p.arrange(cs, u)
	}
	for _, c := range cs {
		k := p.each[c.Relay]
		if k == nil {
			continue
		}
		k.c = c
		k.b.Label, k.b.Active = c.Name, c.On
		k.b.Disabled, k.b.Why = wait != "", wait
		if !c.On && c.Why != "" && wait == "" {
			k.b.Disabled, k.b.Why = true, c.Why
		}
		k.b.Tooltip = capitalWord(c.Name) + " doesn't carry " + p.about + ": click to have it carry"
		if c.On {
			k.b.Tooltip = capitalWord(c.Name) + " carries " + p.about + ": click to stop it"
		}
	}
	p.allow.Disabled, p.allow.Why = wait != "", wait
	if k := p.each[p.asking]; p.asking != "" && (k == nil || k.c.On || k.c.Why != "") {
		// Ticked or gone meanwhile, as on another kakel.
		p.asking = ""
		p.warn.SetOpen(false, u)
	} else if k != nil {
		p.says.Text = k.c.Warn
	}
}

// arrange puts the buttons in the order of cs: a relay added grows in, and
// one removed shrinks out. Relays in a new order all come in again.
func (p *carrierPicks) arrange(cs []app.NetPhoneCarrier, u *gunim.UI) {
	var want []string
	for _, c := range cs {
		want = append(want, c.Relay)
	}
	if slices.Equal(want, p.order) {
		return
	}
	stay := slices.DeleteFunc(slices.Clone(p.order), func(r string) bool { return !slices.Contains(want, r) })
	were := slices.DeleteFunc(slices.Clone(want), func(r string) bool { return !slices.Contains(p.order, r) })
	again := !slices.Equal(stay, were)
	for relay, k := range p.each {
		if again || !slices.Contains(want, relay) {
			k.fold.Comes = true
			u.Remove(k.fold)
			delete(p.each, relay)
		}
	}
	for i, c := range cs {
		if p.each[c.Relay] == nil {
			k := p.newPick(c)
			k.fold.Comes = true
			p.each[c.Relay] = k
			u.InsertAt(p.wrap, i+1, k.fold)
		}
	}
	p.order = want
}

// addrForm is Add an address: a kakel, one of its ports, the address and
// name it gets, filled in and free to change, and the relays to carry it.
type addrForm struct {
	fold        *widget.Fold
	kakel, port *widget.Dropdown
	addr, name  *widget.TextField
	nameIn      *widget.Fold
	why         *widget.Label
	whyIn       *widget.Fold
	picks       *carrierPicks
	note        *formNote
	commit      *widget.Button
	// closed is run as the form closes.
	closed func(u *gunim.UI)

	st app.NetworkState
	// on and of are the kakel and the port picked, by ID and name.
	on, of string
	// autoAddr and autoName are what kakel filled in last: a field still
	// saying that follows the pick.
	autoAddr, autoName string
	// via are the relays ticked here, nil while they are those that carry
	// new addresses.
	via   map[string]bool
	added uint64
}

func newAddrForm(m app.NetPhoneMap) *addrForm {
	f := &addrForm{kakel: widget.NewDropdown(widget.Labels("")), port: widget.NewDropdown(widget.Labels("")),
		addr: ntField("Address and port, as 10.98.99.2:3773"), name: ntField("Name, as t3.desktop.kakel, or none"),
		why: faintLabel(""), note: newFormNote(), added: m.Added}
	f.kakel.Label, f.port.Label = "Kakel", "Port"
	f.kakel.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		if i < len(f.st.PhoneMap.Kakels) {
			f.on, f.of = f.st.PhoneMap.Kakels[i].ID, ""
			f.fill(u)
		}
		return nil
	}
	f.port.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		if k, _ := f.picked(); i < len(k.Ports) {
			f.of = k.Ports[i].Name
			f.fill(u)
		}
		return nil
	}
	f.why.Fades = true
	f.whyIn = widget.NewFold(f.why, false)
	f.nameIn = widget.NewFold(f.name, false)
	f.picks = newCarrierPicks(m.Carriers, func(relay string, on bool) gunim.Intent {
		f.tick(relay, on)
		return nil
	})
	f.commit = widget.NewButton("Add")
	f.commit.Kind = widget.ButtonPrimary
	f.commit.Tooltip = "Asks to unlock your secrets first, if they are locked"
	add := func(u *gunim.UI) gunim.Intent {
		in := app.NetworkAddrAdd{Kakel: f.on, Port: f.of, Addr: f.addr.Text()}
		if f.st.PhoneMap.Names {
			in.Name = f.name.Text()
		}
		for _, c := range f.carriers() {
			if c.On {
				in.Via = append(in.Via, c.Relay)
			}
		}
		return in
	}
	f.commit.OnClick = add
	for _, t := range []*widget.TextField{f.addr, f.name} {
		t.Keys = enterKeys(func(u *gunim.UI) {
			if !f.commit.Disabled {
				u.Send(f.commit, add(u))
			}
		})
	}
	cancel := widget.NewButton("Cancel")
	cancel.OnClick = func(u *gunim.UI) gunim.Intent { f.close(u); return nil }
	picks := widget.NewWrap(f.kakel, f.port)
	picks.Gap = settingsButtons
	title := widget.NewLabel("Which port do phones reach?")
	title.Face = widget.BoldFont
	f.fold = widget.NewFold(foldColumn(title, picks, f.addr, f.nameIn, f.whyIn,
		faintLabel("kakel picked a free address. You can change it, and the port in it."),
		f.picks.node, f.note.fold, formButtons(f.commit, cancel)), false)
	return f
}

// open unfolds the form, filled in anew.
func (f *addrForm) open(u *gunim.UI) {
	if !f.fold.Open() {
		f.reset(u)
	}
	f.fold.SetOpen(true, u)
	u.Focus(f.kakel)
}

// close folds it away, the keyboard back at the button that opened it.
func (f *addrForm) close(u *gunim.UI) {
	f.fold.SetOpen(false, u)
	f.picks.asking = ""
	f.picks.warn.SetOpen(false, u)
	if u != nil && f.closed != nil {
		f.closed(u)
	}
}

// reset forgets what was picked and typed.
func (f *addrForm) reset(u *gunim.UI) {
	f.on, f.of, f.via = "", "", nil
	f.addr.SetText("", u)
	f.name.SetText("", u)
	f.autoAddr, f.autoName = "", ""
	f.fill(u)
}

// picked are the kakel and the port picked: the first of each while none
// is.
func (f *addrForm) picked() (app.NetPhoneKakel, app.NetPhonePort) {
	ks := f.st.PhoneMap.Kakels
	if len(ks) == 0 {
		return app.NetPhoneKakel{}, app.NetPhonePort{}
	}
	k := ks[max(0, slices.IndexFunc(ks, func(k app.NetPhoneKakel) bool { return k.ID == f.on }))]
	return k, k.Ports[max(0, slices.IndexFunc(k.Ports, func(p app.NetPhonePort) bool { return p.Name == f.of }))]
}

// fill shows what is picked, and fills in the address and the name that
// go with it, where the user typed none of their own.
func (f *addrForm) fill(u *gunim.UI) {
	k, p := f.picked()
	f.on, f.of = k.ID, p.Name
	var kakels, ports []string
	for _, k := range f.st.PhoneMap.Kakels {
		kakels = append(kakels, k.Name)
	}
	for _, p := range k.Ports {
		ports = append(ports, p.Name+" · "+p.Where)
	}
	setChoices(f.kakel, kakels, slices.IndexFunc(f.st.PhoneMap.Kakels, func(o app.NetPhoneKakel) bool { return o.ID == k.ID }), u)
	setChoices(f.port, ports, slices.IndexFunc(k.Ports, func(o app.NetPhonePort) bool { return o.Name == p.Name }), u)
	follow(f.addr, &f.autoAddr, p.Addr, u)
	follow(f.name, &f.autoName, p.DNS, u)
	if p.Note != "" {
		f.why.Text = p.Note
	}
	f.whyIn.SetOpen(p.Note != "" && f.addr.Text() == f.autoAddr, u)
	f.ticks(u)
}

// setChoices makes labels the choices of d, with the one at i chosen.
func setChoices(d *widget.Dropdown, labels []string, i int, u *gunim.UI) {
	if len(labels) == 0 {
		labels = []string{"None"}
	}
	if !slices.EqualFunc(d.Items(), labels, func(it widget.MenuItem, l string) bool { return it.Label == l }) {
		d.SetItems(widget.Labels(labels...))
	}
	if i = max(i, 0); d.Selected() != i {
		d.SetSelected(i, u)
	}
}

// follow puts to in the field t while it says what kakel put there last,
// auto, or nothing.
func follow(t *widget.TextField, auto *string, to string, u *gunim.UI) {
	if now := t.Text(); now == *auto && now != to {
		t.SetText(to, u)
	}
	*auto = to
}

// carriers are the relays as they are ticked here, warning of the port
// picked.
func (f *addrForm) carriers() []app.NetPhoneCarrier {
	_, p := f.picked()
	out := slices.Clone(f.st.PhoneMap.Carriers)
	for i, c := range out {
		if f.via != nil {
			out[i].On = f.via[c.Relay]
		}
		// One that can't carry it isn't ticked, though new addresses
		// should go through it.
		out[i].On = out[i].On && c.Why == ""
		if c.Warn != "" {
			out[i].Warn = app.PhoneCarrierWarn(c.Name, p.Name, p.SSH)
		}
	}
	return out
}

// tick ticks relay here, or unticks it.
func (f *addrForm) tick(relay string, on bool) {
	via := map[string]bool{}
	for _, c := range f.carriers() {
		via[c.Relay] = c.On
	}
	via[relay] = on
	f.via = via
	f.ticks(nil)
}

func (f *addrForm) ticks(u *gunim.UI) {
	f.picks.about = f.of
	f.picks.show(f.carriers(), addrsWait(f.st), u)
}

// show shows the form as n has it. An address added folds it away.
func (f *addrForm) show(n app.NetworkState, u *gunim.UI) {
	f.st = n
	m := n.PhoneMap
	wait := addrsWait(n)
	f.commit.Disabled, f.commit.Why = wait != "", wait
	if len(m.Kakels) == 0 {
		f.commit.Disabled, f.commit.Why = true, "None of your kakels offers a port now"
	}
	f.nameIn.SetOpen(m.Names, u)
	if f.added != m.Added {
		f.added = m.Added
		f.close(u)
	}
	if f.fold.Open() {
		f.fill(u)
		if !n.Admin || m.None != "" {
			f.close(u)
		}
	}
	f.note.show(app.NetFormAddrAdd, busyOn(n, app.NetFormAddrAdd), u)
}
