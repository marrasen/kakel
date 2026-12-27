package view

import (
	"log"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
)

// Settings › Network: this kakel's network of the user's own kakels.
// Out of one, it offers to create one, join one, or recover one with
// the recovery code. In one, it lists the kakels and adds another with
// a one-use invite. Each of these is a page, built when it is shown and
// synced in place after: the pages fade from one to the next, a line of
// trouble or of work going on grows in under a form, and kakels grow
// into the list as they join. Approving a kakel that joined is a
// question of its own, asked wherever kakel is.

// Pages of the Network tab.
const (
	ntOutside = "outside"
	// ntUnread says that the network can't be read now.
	ntUnread = "unread"
	// ntSteps is Create a network, step by step (networksteps.go).
	ntSteps   = "steps"
	ntJoin    = "join"
	ntRecover = "recover"
	// ntRecovering waits for copies of the network that is recovered.
	ntRecovering = "recovering"
	ntWaiting    = "waiting"
	ntMember     = "member"
	ntInvite     = "invite"
	ntNewHub     = "newhub"
	ntSheet      = "sheet"
)

// networkTab is Settings › Network.
type networkTab struct {
	w     *Window
	pages *widget.Pages
	node  gunim.Node
	// mode is the form picked while this kakel is in no network: one of
	// ntJoin and ntRecover, or "" for none.
	mode string
	// shown is the page shown, and sync shows the state on it.
	shown string
	sync  func(n app.NetworkState, u *gunim.UI)
	st    app.NetworkState
	// fills is the last NetJoin.Fills shown. joinPass and joinAgain are the
	// passphrase as typed twice in Join a network, recoverPass and
	// recoverAgain in Recover a network.
	fills                     uint64
	joinPass, joinAgain       string
	recoverPass, recoverAgain string
	// phones is the member page's Phones section, while it is built.
	// phoneSeq is the last NetPhoneAdd.Seq shown, and phonesWere how many
	// phones there were as Add a phone opened.
	phones *phoneList
	// secretsSync is the member page's Passwords, notes and SSH keys, while it is
	// built.
	secretsSync *syncKakels
	addrs       *phoneAddrs
	ports       *netPorts
	phoneSeq    uint64
	phonesWere  int
	// relays is the member page's list of relays, while it is built.
	relays *relayList
	// leave is the button that leaves the network.
	leave *widget.Button
	// steps is Create a network while it is built, and stepsSeq the last
	// NetSteps.Seq shown.
	steps    *networkSteps
	stepsSeq uint64
}

func newNetworkTab(w *Window) *networkTab {
	t := &networkTab{w: w}
	first := t.build(ntOutside)
	t.shown = ntOutside
	t.pages = widget.NewPages(first)
	t.node = settingsPage(t.pages)
	return t
}

// send sends in from the tab.
func (t *networkTab) send(in gunim.Intent, u *gunim.UI) { u.Send(t.pages, in) }

// want is the page the state asks for.
func (t *networkTab) want(n app.NetworkState) string {
	switch {
	case n.Unread != "":
		return ntUnread
	case n.Steps != nil:
		return ntSteps
	case n.Sheet != nil:
		return ntSheet
	case n.Joining:
		return ntWaiting
	case n.In && n.NewHub != nil:
		return ntNewHub
	case n.In && n.Invite.Link != "":
		return ntInvite
	case n.In && n.PhoneAdd != nil:
		return ntPhone
	case n.In:
		return ntMember
	case n.Recover.On:
		return ntRecovering
	case t.mode != "":
		return t.mode
	}
	return ntOutside
}

// show takes the state: the page it asks for fades in, or the one shown
// shows it in place.
func (t *networkTab) show(n app.NetworkState, u *gunim.UI) {
	t.st = n
	if n.Join.Fills != t.fills {
		// A link brought an invite, or nobody let this computer in: Join a
		// network shows it.
		t.fills = n.Join.Fills
		if !n.In && !n.Joining {
			t.mode = ntJoin
			if t.shown == ntJoin {
				t.shown = "" // Built again, with the invite in.
			}
		}
	}
	if n.In || n.Joining {
		t.mode, t.joinPass, t.joinAgain = "", "", ""
		t.recoverPass, t.recoverAgain = "", ""
	} else if n.Recover.On {
		// Given up, the form is there again.
		t.mode = ntRecover
	}
	t.refresh(u)
}

// pick shows a form, out of a network.
func (t *networkTab) pick(mode string, u *gunim.UI) {
	t.mode = mode
	t.refresh(u)
}

func (t *networkTab) refresh(u *gunim.UI) {
	want := t.want(t.st)
	if add := t.st.PhoneAdd; add != nil && add.Seq != t.phoneSeq {
		t.phoneSeq = add.Seq
		if t.shown == ntPhone {
			t.shown = "" // Closed and opened again: built anew.
		}
	}
	if steps := t.st.Steps; steps != nil && steps.Seq != t.stepsSeq {
		t.stepsSeq = steps.Seq
		if t.shown == ntSteps {
			t.shown = "" // Closed and opened again: built anew.
		}
	}
	if want != t.shown {
		was := t.shown
		t.shown = want
		node := t.build(want)
		st, from, first := t.st, geom.Point{}, node
		switch {
		case want == ntSteps:
			// The steps slide in from the right, and back out there.
			from, first = geom.Pt(1, 0), t.steps.page.first
		case was == ntSteps && t.mode == "":
			from = geom.Pt(-1, 0)
		case want == ntPhone:
			// Add a phone slides in from the right, and back out there.
			from = geom.Pt(1, 0)
			t.phonesWere = len(st.Phones)
		case want == ntMember && was == ntPhone:
			from, first = geom.Pt(-1, 0), t.phones.add
			// The phone added grows into its list once the page is in.
			st.Phones = st.Phones[:min(len(st.Phones), t.phonesWere)]
		}
		if t.sync != nil {
			t.sync(st, nil)
		}
		if u != nil {
			t.pages.Show(node, from, u)
			u.FocusFirstLaidOut(first)
			if len(st.Phones) != len(t.st.Phones) {
				u.After(phoneRowAfter, func(u *gunim.UI) {
					if t.shown == ntMember && t.sync != nil {
						t.sync(t.st, u)
					}
				})
			}
		}
		return
	}
	if t.sync != nil {
		t.sync(t.st, u)
	}
}

// build makes page k, and sets the sync that shows the state on it.
func (t *networkTab) build(k string) gunim.Node {
	t.sync = nil
	switch k {
	case ntUnread:
		return t.unreadPage()
	case ntSteps:
		return t.stepsPage()
	case ntJoin:
		return t.joinPage()
	case ntRecover:
		return t.recoverPage()
	case ntRecovering:
		return t.recoveringPage()
	case ntNewHub:
		return t.newHubPage()
	case ntSheet:
		return t.sheetPage()
	case ntWaiting:
		return t.waitingPage()
	case ntMember:
		return t.memberPage()
	case ntInvite:
		return t.invitePage()
	case ntPhone:
		return t.phonePage()
	}
	return t.outsidePage()
}

// ntColumn is a page's parts, one under the other.
func ntColumn(parts ...gunim.Node) gunim.Node {
	col := widget.Column(parts...)
	col.Cross, col.Gap = widget.CrossStretch, settingsRows
	return col
}

// foldsAt stands folds of which one is open at a time in one place of
// an ntColumn: the closed one leaves no second gap.
func foldsAt(folds ...gunim.Node) gunim.Node {
	col := widget.Column(folds...)
	col.Cross = widget.CrossStretch
	return col
}

// ntHead is a page's title.
func ntHead(title string) *widget.Label {
	l := widget.NewLabel(title)
	l.Face, l.Size = widget.BoldFont, widget.HeadingSize
	return l
}

// ntField is a line to type in, named by its placeholder.
func ntField(placeholder string) *widget.TextField {
	f := widget.NewTextField()
	f.Placeholder = placeholder
	return f
}

// ntMono is text to read closely and copy, as a fingerprint.
func ntMono(s string) *widget.Label {
	l := selectable(s)
	l.Face = widget.MonoFont
	return l
}

// formNote is the line under a form: what went wrong, in the colour of
// trouble, or what is being done, faint, growing in and shrinking out.
type formNote struct {
	says *widget.Label
	fold *widget.Fold
	// problems is NetworkState.Problems as last shown, so the same
	// problem said again flashes its line; heard says it was ever set.
	problems uint64
	heard    bool
}

func newFormNote() *formNote {
	n := &formNote{says: widget.NewLabel("")}
	n.says.Fades = true
	n.fold = widget.NewFold(n.says, false)
	return n
}

// busyElsewhere is the work going on in n, "" for a change of the phone
// addresses: that is said where it was made, and nowhere else.
func busyElsewhere(n app.NetworkState) string {
	if n.PhoneMap.Busy != "" {
		return ""
	}
	return n.Busy
}

// show shows the problem with form, or the work going on.
func (f *formNote) show(form string, n app.NetworkState, u *gunim.UI) {
	switch {
	case n.Busy != "":
		f.says.Text, f.says.Color = n.Busy, look.Faint
		f.fold.SetOpen(true, u)
	case n.Problem != "" && n.Form == form:
		again := f.heard && n.Problems > f.problems && f.fold.Open() && f.says.Text == n.Problem
		f.says.Text, f.says.Color = n.Problem, widget.FieldErrorInk
		f.fold.SetOpen(true, u)
		if again {
			// The same words again would show no change: the line
			// flashes, so a second failed click is seen.
			f.says.Flash(u)
		}
	default:
		f.fold.SetOpen(false, u)
	}
	f.problems, f.heard = n.Problems, true
	if u != nil {
		u.Invalidate()
	}
}

// outsidePage is the page of a kakel in no network.
func (t *networkTab) outsidePage() gunim.Node {
	create := widget.NewButton("Create a network")
	create.Kind, create.Icon = widget.ButtonPrimary, icon.Network
	create.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkStepsOpen{} }
	join := widget.NewButton("Join a network")
	join.Icon = icon.UserPlus
	join.OnClick = func(u *gunim.UI) gunim.Intent { t.pick(ntJoin, u); return nil }
	recover := widget.NewButton("Recover a network")
	recover.Icon = icon.LifeBuoy
	recover.OnClick = func(u *gunim.UI) gunim.Intent { t.pick(ntRecover, u); return nil }
	waits := faintLabel("")
	waits.Fades = true
	waitsIn := widget.NewFold(under(waits, stepBelow), false)
	// A recovery that was signed here goes first: what it waits for, and the way on.
	kept := faintLabel("")
	kept.Fades = true
	keptKeys := widget.NewFold(under(widget.NewLabel(keyringWords), stepBelow), t.st.KeptKeyring)
	keptAgain, keptAside := unreadButtons()
	keptIn := widget.NewFold(under(ntColumn(widget.NewLabel("A recovery that you signed waits on this computer"),
		kept, folded(keptKeys, under(faintLabel(asideWords), stepBelow), wrapButtons(keptAgain, keptAside))), stepBelow), false)
	note, made := newFormNote(), newFormNote()
	for _, f := range []*formNote{note, made} {
		f.fold = widget.NewFold(under(f.says, stepBelow), false)
	}
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		note.show("join", n, u)
		if n.Kept != "" {
			kept.Text = n.Kept
			keptKeys.SetOpen(n.KeptKeyring, u)
		}
		for _, b := range []*widget.Button{keptAgain, keptAside} {
			b.Disabled, b.Why = n.Busy != "", n.Busy
		}
		keptIn.SetOpen(n.Kept != "", u)
		for _, b := range []*widget.Button{create, join} {
			b.Disabled, b.Why = n.Kept != "", ""
			if b.Disabled {
				b.Why = "A recovery waits here. Finish it, or set it aside, first."
			}
		}
		n.Busy = ""
		made.show("create", n, u)
		if n.StepsWait != "" {
			waits.Text = "You were creating the network " + n.StepsWait + ". Create a network goes on where you were."
		}
		waitsIn.SetOpen(n.StepsWait != "", u)
	}
	return ntColumn(ntHead("Your computers, together"),
		widget.NewLabel("Open terminals and files on any of your computers from any other, wherever they are. They share your saved machines."),
		faintLabel("It costs nothing and needs no account. One of your computers is where the others meet."),
		folded(keptIn, waitsIn, note.fold, made.fold, wrapButtons(create, join, recover)))
}

// What the pages of a network that can't be read say of its keys.
const (
	keyringWords = "The system keyring holds the keys, and it may be locked. Unlock it, or sign out and in again, and choose Try again."
	asideWords   = "Are the keys gone for good, as with a new keyring or a folder copied from another computer, or are files damaged? " +
		"Then Try again can't help. Choose Set aside…, and you can create, join or recover a network here. Nothing is deleted."
)

// unreadButtons are Try again and Set aside…, for what can't be read.
func unreadButtons() (again, aside *widget.Button) {
	again = widget.NewButton("Try again")
	again.Kind, again.Icon = widget.ButtonPrimary, icon.RefreshCw
	again.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkOpenAgain{} }
	aside = widget.NewButton("Set aside…")
	aside.Icon = icon.Archive
	aside.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkSetAside{} }
	return again, aside
}

// unreadPage is the page of a kakel in a network that it can't read now. Nothing on
// it makes, joins or recovers one: Set aside… leads to that.
func (t *networkTab) unreadPage() gunim.Node {
	why := faintLabel("")
	why.Fades = true
	locked := widget.NewFold(under(widget.NewLabel(keyringWords), stepBelow), t.st.UnreadKeyring)
	again, aside := unreadButtons()
	note := newFormNote()
	note.fold = widget.NewFold(under(note.says, stepBelow), false)
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		if n.Unread != "" {
			why.Text = n.Unread
		}
		locked.SetOpen(n.UnreadKeyring, u)
		note.show("open", n, u)
		for _, b := range []*widget.Button{again, aside} {
			b.Disabled, b.Why = n.Busy != "", n.Busy
		}
	}
	return ntColumn(ntHead("kakel can't open your network"),
		widget.NewLabel("This computer is in a network, but kakel can't read it now. Until it can, your other computers and this one can't reach each other."),
		why, folded(locked, under(faintLabel(asideWords), stepBelow), note.fold, wrapButtons(again, aside)))
}

// formButtons are a form's buttons, go first; busy, go waits.
func formButtons(goB *widget.Button, others ...gunim.Node) gunim.Node {
	return buttons(append([]gunim.Node{goB}, others...)...)
}

// leaveButton removes this kakel's own copy of the network, after asking.
func leaveButton() *widget.Button {
	b := widget.NewButton("Leave…")
	b.Icon = icon.LogOut
	b.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkLeave{} }
	return b
}

// netTitle is the network's name, or words for one not named here.
func netTitle(n app.NetworkState) string {
	if n.Name != "" {
		return n.Name
	}
	return "your network"
}

// memberPage is the network this kakel is in: Add a computer… over its
// kakels, its ports, its keys, its relays and this kakel.
func (t *networkTab) memberPage() gunim.Node {
	title := ntHead(netTitle(t.st))
	state := newStateLine()
	standing := newHubStanding(true)
	list := widget.NewList()
	relays := newRelayList()
	t.relays = relays
	phones := newPhoneList()
	t.phones = phones
	kakelHubs := newKakelHubs()
	addrs := newPhoneAddrs(t.st)
	t.addrs = addrs
	role := widget.NewLabel("")
	devPrint := ntMono("")
	kept := faintLabel("")
	for _, l := range []*widget.Label{title, role, devPrint, kept} {
		l.Fades = true
	}
	add := widget.NewButton("Add a computer…")
	add.Kind, add.Icon = widget.ButtonPrimary, icon.UserPlus
	add.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkInvite{Role: "admin"} }
	newKeys := widget.NewButton("Replace this kakel's keys…")
	newKeys.Icon = icon.KeyRound
	newKeys.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkReplaceKeys{} }
	t.leave = leaveButton()
	note := newFormNote()
	fork := newForkNote()
	lanSays := widget.NewLabel("")
	lanSays.Fades = true
	home := widget.NewSwitch("This network is home")
	home.Tooltip = "Your computers on it reach this one directly. Only for a network you trust, never a café's."
	home.OnChange = func(on bool, _ *gunim.UI) gunim.Intent { return app.NetworkHome{On: on} }
	ports := newNetPorts()
	t.ports = ports
	lend := newNetLend()
	oldKeys := newOldKeysSection()
	hub := newHubHereSection(t)
	hubElse := newHubElseSection()
	moved := newHubMovedNote()
	asks := newHubAskNote()
	split := newSplitNote()
	paper := newSheetSection(t.w)
	secretsSync := newSyncKakels()
	t.secretsSync = secretsSync
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		title.Text = netTitle(n)
		secretsSync.show(n.Secrets, u)
		hub.show(n, u)
		hubElse.show(n, u)
		moved.show(n, u)
		asks.show(n, u)
		split.show(n, u)
		paper.show(n, u)
		lanSays.Text = lanWords(n.LAN)
		home.SetChecked(n.LAN.Home, u)
		home.Disabled = !n.LAN.Private || n.LAN.Unknown || n.LAN.Unsupported
		fork.show(n, u)
		phones.show(n, u)
		kakelHubs.show(n, u)
		addrs.show(n, u)
		ports.show(n, u)
		lend.show(n, u)
		oldKeys.show(n, u)
		showStanding(state, n)
		standing.show(n, u)
		relays.show(n, u)
		role.Text = "A " + roleTitle(n.Role) + " in the network"
		devPrint.Text = n.Fingerprint
		kept.Text = ""
		if n.KeysKept != "" {
			kept.Text = "Its keys are kept " + n.KeysKept + "."
		}
		add.Disabled = !n.Admin || n.Busy != ""
		add.Why = "Only a laptop or desktop holding the network's admin key adds kakels."
		newKeys.Disabled = add.Disabled
		newKeys.Why = "A server can't sign the roster: remove it from a laptop or desktop, and add it again with a new invite."
		if n.Busy != "" {
			add.Why, newKeys.Why = n.Busy, n.Busy
		}
		note.show("", app.NetworkState{Busy: busyElsewhere(n)}, u)
		widget.Sync(list, u, n.Devices, func(d app.NetDevice) widget.Key { return widget.Key(d.ID) },
			func(d app.NetDevice) *kakelRow { r := newKakelRow(); r.show(d, n, nil); return r },
			func(r *kakelRow, d app.NetDevice, u *gunim.UI) { r.show(d, n, u) })
		if u != nil {
			u.Invalidate()
		}
	}
	// What is used most comes first: Add a computer… at the head of the kakels, then
	// the ports, used each day, and the switch for home. What is set up
	// once follows: lending, the relays, and this kakel's keys.
	parts := []gunim.Node{pageHead(title, nil), folded(state.node, hubElse.top, standing.node), foldsAt(fork.fold, split.fold, moved.fold), asks.node,
		section("Your computers", "Each computer in the network, by the name it gave.", buttons(add), note.fold, list),
		oldKeys.fold, secretsSync.fold, phones.node, kakelHubs.node, foldsAt(hub.node, hubElse.fold, paper.fold)}
	parts = append(parts, ports.sections()...)
	parts = append(parts, addrs.node,
		section("Direct at home", "At home, your computers reach each other without the hub.", lanSays, home))
	parts = append(parts, lend.sections()...)
	parts = append(parts,
		section("Every hub, in order", "The hub is where your computers meet. With several, they try them from the top down.", relays.node),
		section("This computer", "", role, devPrint, kept, buttons(newKeys, t.leave)))
	return ntColumn(parts...)
}

// shownWhere is where the relay rl is, for a person: its Where, which
// never says a hub's made-up Address, or its Address when Where is unset.
func shownWhere(rl app.NetRelay) string {
	if rl.Where != "" {
		return rl.Where
	}
	return rl.Address
}

// relaysWords says, for the line under the network's name, which hubs
// this kakel reaches, and whether it reaches any.
func relaysWords(rs []app.NetRelay) (string, bool) {
	var on, off []string
	for _, r := range rs {
		if r.Reached {
			on = append(on, shownWhere(r))
		} else {
			off = append(off, shownWhere(r))
		}
	}
	switch {
	case len(rs) == 0:
		return "The network has no hub yet", false
	case len(off) == 0 && len(rs) == 1:
		return "The hub at " + shownWhere(rs[0]) + " is reached", true
	case len(off) == 0:
		return "Every hub is reached", true
	case len(on) == 0 && len(rs) == 1:
		return "The hub at " + shownWhere(rs[0]) + " can't be reached now", false
	case len(on) == 0:
		return "No hub can be reached now", false
	}
	return "Reached through " + strings.Join(on, " and ") + "; " + strings.Join(off, " and ") + " can't be reached now", true
}

// relayList is the network's relays, in the roster's order, each a row
// that grows in as it is added and shrinks out as it is removed, and
// Add a relay…, which unfolds its form under the list.
type relayList struct {
	node gunim.Node
	list *widget.List
	// add opens the form; form is it, folding open and shut.
	add                *widget.Button
	form               *widget.Fold
	addr, print, claim *widget.TextField
	// apart folds the fingerprint and the token away for a hub's line.
	apart  *widget.Fold
	commit *widget.Button
	note   *formNote
	// added is the last NetworkState.RelaysAdded taken: one more shuts
	// and empties the form.
	added uint64
}

func newRelayList() *relayList {
	l := &relayList{list: widget.NewList(), note: newFormNote()}
	l.addr = ntField("The hub's line, kakelhub1.…, or its host:port")
	l.print = ntField("Fingerprint the hub printed, SHA256:…")
	l.claim = ntField("Claim token the hub printed")
	l.commit = widget.NewButton("Add")
	l.commit.Kind = widget.ButtonPrimary
	cancel := widget.NewButton("Cancel")
	l.add = widget.NewButton("Add a hub…")
	l.add.Icon = icon.Plus
	commit := func(u *gunim.UI) gunim.Intent {
		return app.NetworkRelayAdd{Relay: l.addr.Text(), Fingerprint: l.print.Text(), Claim: l.claim.Text()}
	}
	l.commit.OnClick = commit
	for _, f := range []*widget.TextField{l.addr, l.print, l.claim} {
		f.Keys = enterKeys(func(u *gunim.UI) { u.Send(l.commit, commit(u)) })
	}
	l.add.OnClick = func(u *gunim.UI) gunim.Intent {
		l.form.SetOpen(true, u)
		u.Focus(l.addr)
		return nil
	}
	cancel.OnClick = func(u *gunim.UI) gunim.Intent { l.form.SetOpen(false, u); return nil }
	// A hub's line holds the fingerprint and the token: their fields fold
	// away as it is pasted.
	l.apart = widget.NewFold(ntColumn(l.print, l.claim), true)
	l.addr.OnChange = func(s string, u *gunim.UI) gunim.Intent {
		l.apart.SetOpen(!app.IsHubLine(s), u)
		return nil
	}
	form := ntColumn(
		faintLabel("On the server, start the hub first: kakel -serve -hub 24873 -hub-name home.example.net -install. "+
			"Paste the one line it prints. Your computers try it after the hubs above."),
		faintLabel("An older hub on a server, kakel -relay -network-listen :7443, takes its address, fingerprint and claim token instead."),
		l.addr, l.apart, l.note.fold, formButtons(l.commit, cancel))
	l.form = widget.NewFold(form, false)
	l.node = ntColumn(l.list, buttons(l.add), l.form)
	return l
}

// show shows the relays in n, and how the form stands.
func (l *relayList) show(n app.NetworkState, u *gunim.UI) {
	can := relayCan{remove: n.Admin && len(n.Relays) > 1 && n.Busy == "", cert: n.Admin && n.Busy == "", busy: n.Busy}
	widget.Sync(l.list, u, n.Relays, func(r app.NetRelay) widget.Key { return widget.Key(r.Address) },
		func(r app.NetRelay) *relayRow { row := newRelayRow(); row.show(r, can, nil); return row },
		func(row *relayRow, r app.NetRelay, u *gunim.UI) { row.show(r, can, u) })
	l.add.Disabled = !n.Admin || n.Busy != ""
	l.add.Why = "Only a laptop or desktop holding the network's admin key adds hubs."
	l.commit.Disabled = n.Busy != ""
	said := n
	said.Busy = busyElsewhere(n)
	l.note.show("relay", said, u)
	if n.RelaysAdded != l.added {
		l.added = n.RelaysAdded
		for _, f := range []*widget.TextField{l.addr, l.print, l.claim} {
			f.SetText("", u)
		}
		l.apart.SetOpen(true, u)
		l.form.SetOpen(false, u)
	}
}

// relayRow is one relay of the network: its address, its fingerprint, a
// dot that lights while this kakel holds its control socket there,
// how the copy held stands against it, Replace certificate… and Remove.
type relayRow struct {
	held
	icon *widget.Icon
	dot  *widget.StatusDot
	addr *widget.Label
	// about is the fingerprint, on a line of its own, as people compare
	// it whole, and printed folds it in: a hub with none has a head of
	// one line, the icon and the dot beside its name.
	about   *widget.Label
	printed *widget.Fold
	// sync says how the copy held stands against the relay, under the
	// fingerprint, and synced folds it in.
	sync   *widget.Label
	synced *widget.Fold
	// tip shows the address and the fingerprint whole, cut as they are
	// in a narrow row.
	tip    *widget.Tooltip
	cert   *widget.Button
	remove *widget.Button
	// guard says how the relay's WireGuard stands, for phones, and join
	// puts it in the network.
	guard, guardJoin *widget.Fold
	guardSays        *widget.Label
	join             *widget.Button
	// moved folds in changed, where the relay has another WireGuard key
	// than the network has for it.
	moved   *widget.Fold
	changed *widget.Button
	// hub says how the relay stands for kakels over UDP; hubJoin puts its
	// hub in the network, and tcpOff stops kakels using its TCP port.
	hub, hubJoin, hubTCP, hubTCPOn *widget.Fold
	hubSays                        *widget.Label
	letIn, tcpOff, tcpOn           *widget.Button
	// lost folds in, for a hub in the network, the field for its new
	// address: open, and why, while the hub can't be reached; while it
	// answers, behind a quiet link, as for a hub taken over anyway whose
	// old one still answers here. typing says the link was followed.
	lost             *widget.Fold
	lostWhy, atAsk   *widget.Fold
	atOpen           *widget.Fold
	lostSays         *widget.Label
	atLink           *widget.Link
	at               *widget.TextField
	try              *widget.Button
	typing, lostSeen bool
}

// relayCan is what the relay rows' buttons may do now: busy, when not
// "", says what runs.
type relayCan struct {
	remove, cert bool
	busy         string
}

func newRelayRow() *relayRow {
	r := &relayRow{dot: widget.NewStatusDot(look.Faint), addr: widget.NewLabel(""), about: faintLabel(""),
		cert: widget.NewButton("Replace certificate…"), remove: widget.NewButton("Remove")}
	r.addr.Fades, r.about.Fades = true, true
	r.about.Size = widget.CaptionSize
	r.sync = faintLabel("")
	r.sync.Fades, r.sync.Size = true, widget.CaptionSize
	r.synced = widget.NewFold(under(r.sync, relaySays), false)
	r.guardSays = faintLabel("")
	r.guardSays.Fades, r.guardSays.Size = true, widget.CaptionSize
	r.join = widget.NewButton("Add to the network")
	r.join.Icon = icon.Smartphone
	r.join.Tooltip = "Let phones use this hub, with the WireGuard app"
	r.guard = widget.NewFold(under(r.guardSays, relaySays), false)
	r.guardJoin = widget.NewFold(under(buttons(r.join), linkUnder), false)
	r.changed = widget.NewButton("This hub's WireGuard key changed…")
	r.changed.Icon = icon.KeyRound
	r.changed.Tooltip = "Put the key the hub has now in the network"
	r.moved = widget.NewFold(under(buttons(r.changed), linkUnder), false)
	r.hubSays = faintLabel("")
	r.hubSays.Fades, r.hubSays.Size = true, widget.CaptionSize
	r.hub = widget.NewFold(under(r.hubSays, relaySays), false)
	r.letIn = widget.NewButton("Let kakels in over UDP")
	r.letIn.Icon = icon.Network
	r.letIn.Tooltip = "Your computers reach this hub over UDP, on the port phones use, and need no TCP port"
	r.hubJoin = widget.NewFold(under(buttons(r.letIn), linkUnder), false)
	r.tcpOff = widget.NewButton("Stop using TCP…")
	r.tcpOff.Icon = icon.Unplug
	r.tcpOff.Tooltip = "Your computers use UDP alone, so you can close the TCP port on your router"
	r.hubTCP = widget.NewFold(under(buttons(r.tcpOff), linkUnder), false)
	r.tcpOn = widget.NewButton("Use TCP again…")
	r.tcpOn.Icon = icon.Plug
	r.tcpOn.Tooltip = "Your computers try the TCP port again, after UDP, and older kakels use it"
	r.hubTCPOn = widget.NewFold(under(buttons(r.tcpOn), linkUnder), false)
	r.lostSays = widget.NewLabel("")
	r.lostSays.Fades, r.lostSays.Size, r.lostSays.Color = true, widget.CaptionSize, widget.ToastWarningInk
	r.at = ntField("The hub's new address, as 203.0.113.7 or home.example.net")
	r.try = widget.NewButton("Connect")
	r.lostWhy = widget.NewFold(under(r.lostSays, lostUnder), false)
	r.atLink = widget.NewLink("The hub's new address…")
	r.atLink.OnClick = func(u *gunim.UI) gunim.Intent {
		r.typing = true
		r.showAt(u)
		u.Focus(r.at)
		return nil
	}
	r.atAsk = widget.NewFold(r.atLink, false)
	r.atOpen = widget.NewFold(ntColumn(r.at, buttons(r.try)), false)
	r.lost = widget.NewFold(under(folded(r.lostWhy, r.atAsk, r.atOpen), linkUnder), false)
	r.cert.Icon = icon.RefreshCw
	r.remove.Kind, r.remove.Icon = widget.ButtonQuietDanger, icon.Trash2
	// The head is a kakel row's: an icon, the address over the
	// fingerprint, each on a line of its own and fading out where it is
	// cut, with both whole in a tooltip, and the dot. How it stands,
	// what the hub says and the buttons go under the words, in from the
	// icon: a fold shut takes no room.
	r.addr.NoWrap, r.about.NoWrap = true, true
	r.printed = widget.NewFold(r.about, false)
	words := widget.Column(r.addr, r.printed)
	words.Cross, words.Gap = widget.CrossStretch, noGap
	r.tip = widget.NewTooltip(words, "")
	r.icon = widget.NewIcon(icon.Server, "hub")
	head := widget.Row(r.icon, r.tip, r.dot).Grow(r.tip, 1)
	head.Cross, head.Gap = widget.CrossCenter, settingsButtons
	more := folded(r.synced, r.hub, r.lost, r.hubJoin, r.hubTCP, r.hubTCPOn, r.guard, r.guardJoin, r.moved,
		under(buttons(r.cert, r.remove), relayButtons))
	r.node = folded(head, under(more, relayIndent))
	return r
}

// relayIndent puts what is under a hub row's head in line with its words,
// past the icon and the gap after it.
var relayIndent = theme.Insets("kakel.network.relay.indent", geom.Insets{Left: 24})

// lostUnder is the room under why the hub can't be reached, above the
// field for its new address.
var lostUnder = theme.Insets("kakel.network.lost.under", geom.Insets{Bottom: 16})

// relaySays is the room above a line of what a hub row says, under the
// head, another line or a button.
var relaySays = theme.Insets("kakel.network.relay.says", geom.Insets{Top: 4})

// relayButtons is the room round a hub row's buttons: above, as under a
// link, and below, setting the row apart from the next.
var relayButtons = theme.Insets("kakel.network.relay.buttons", geom.Insets{Top: 10, Bottom: 6})

func (r *relayRow) show(rl app.NetRelay, can relayCan, u *gunim.UI) {
	r.addr.Text = shownWhere(rl)
	if rl.Fingerprint != "" {
		// The fingerprint stays as it was while its line folds away.
		r.about.Text = rl.Fingerprint
	}
	r.printed.SetOpen(rl.Fingerprint != "", u)
	if rl.Sync != "" {
		// The words stay as they were while the line folds away.
		r.sync.Text = rl.Sync
	}
	r.synced.SetOpen(rl.Sync != "", u)
	r.tip.Text = r.addr.Text
	if rl.Fingerprint != "" {
		r.tip.Text += "\n" + rl.Fingerprint
	}
	r.dot.Ink, r.dot.Halo, r.dot.Label = look.Faint, false, "not reached"
	if rl.Reached {
		r.dot.Ink, r.dot.Halo, r.dot.Label = widget.ToastSuccessInk, true, "reached"
	}
	addr := rl.Address
	switch rl.WireGuard {
	case app.NetWGWaits:
		r.guardSays.Text = "runs WireGuard · not in the network yet"
	case app.NetWGChanged:
		r.guardSays.Text = "its WireGuard key is not the one the network has for it, so no phone gets in by it"
	case app.NetWGIn:
		r.guardSays.Text = "WireGuard for phones, on UDP " + strconv.Itoa(rl.UDP)
	}
	r.guard.SetOpen(rl.WireGuard != "", u)
	r.guardJoin.SetOpen(rl.WireGuard == app.NetWGWaits, u)
	r.guardSays.Color = look.Faint
	if rl.WireGuard == app.NetWGChanged {
		r.guardSays.Color = widget.ToastWarningInk
	}
	r.moved.SetOpen(rl.WireGuard == app.NetWGChanged, u)
	r.showHub(rl, can, u)
	r.changed.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkRelayKeyChanged{Relay: addr} }
	r.changed.Disabled = !can.cert
	r.changed.Why = "Only a laptop or desktop holding the network's admin key changes it."
	r.join.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkRelayWireGuard{Relay: addr} }
	r.join.Disabled = !can.cert
	r.join.Why = "Only a laptop or desktop holding the network's admin key adds it."
	r.remove.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkRelayRemove{Relay: addr} }
	r.remove.Disabled = !can.remove
	r.remove.Why = "The network keeps one hub at least, and only a laptop or desktop holding its admin key removes one."
	r.remove.Tooltip = "Take the hub at " + r.addr.Text + " off the network"
	r.cert.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkReplaceRelayCert{Relay: addr} }
	r.cert.Disabled = !can.cert
	r.cert.Why = "Only a laptop or desktop holding the network's admin key replaces a hub's certificate."
	r.cert.Tooltip = "Have the hub at " + r.addr.Text + " make a new certificate, and pin it in the roster"
	if can.busy != "" {
		r.remove.Why, r.cert.Why, r.join.Why, r.changed.Why = can.busy, can.busy, can.busy, can.busy
		r.letIn.Why, r.tcpOff.Why, r.tcpOn.Why = can.busy, can.busy, can.busy
	}
	if u != nil {
		u.Invalidate()
	}
}

// showHub shows how the relay stands for kakels over UDP: its port and
// whether TCP is used too, Let kakels in over UDP while its hub is not in
// the network, Stop using TCP… or Use TCP again, and, while it can't be
// reached, why, with a field for its new address.
func (r *relayRow) showHub(rl app.NetRelay, can relayCan, u *gunim.UI) {
	addr := rl.Address
	switch rl.Hub {
	case app.NetHubWaits:
		r.hubSays.Text = "can take your computers over UDP port " + strconv.Itoa(rl.HubUDP) + " · not in the network yet"
	case app.NetHubIn:
		r.hubSays.Text = "your computers come in over UDP port " + strconv.Itoa(rl.HubUDP)
		if rl.HubTCP {
			r.hubSays.Text += ", and TCP"
		}
		if rl.At != "" {
			r.hubSays.Text += " · also tried at " + rl.At
		}
	}
	r.hub.SetOpen(rl.Hub != "", u)
	r.hubJoin.SetOpen(rl.Hub == app.NetHubWaits, u)
	r.letIn.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkRelayHub{Relay: addr} }
	r.letIn.Disabled, r.tcpOff.Disabled, r.tcpOn.Disabled = !can.cert, !can.cert, !can.cert
	r.letIn.Why = "Only a laptop or desktop holding the network's admin key adds it."
	r.tcpOff.Why = "Only a laptop or desktop holding the network's admin key changes it."
	r.tcpOn.Why = r.tcpOff.Why
	// Only a hub that came from a relay with a TCP address has TCP to
	// stop or start again.
	hasTCP := rl.Hub == app.NetHubIn && rl.Where == rl.Address
	r.hubTCP.SetOpen(hasTCP && rl.HubTCP && can.cert, u)
	r.hubTCPOn.SetOpen(hasTCP && !rl.HubTCP && can.cert, u)
	r.tcpOff.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkRelayHubTCP{Relay: addr, On: false} }
	r.tcpOn.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkRelayHubTCP{Relay: addr, On: true} }
	if rl.Lost != "" {
		r.lostSays.Text = rl.Lost
	}
	r.lostSeen = rl.Lost != ""
	r.lost.SetOpen(rl.Hub == app.NetHubIn, u)
	r.showAt(u)
	r.try.Disabled = rl.Trying
	r.try.Why = "Trying it…"
	try := func(u *gunim.UI) gunim.Intent { return app.NetworkHubAt{Relay: addr, At: r.at.Text()} }
	r.try.OnClick = try
	r.at.Keys = enterKeys(func(u *gunim.UI) { u.Send(r.try, try(u)) })
}

// showAt opens the field for the hub's new address while the hub can't be
// reached, with why, or once its link was followed; and the link otherwise.
func (r *relayRow) showAt(u *gunim.UI) {
	r.lostWhy.SetOpen(r.lostSeen, u)
	r.atOpen.SetOpen(r.lostSeen || r.typing, u)
	r.atAsk.SetOpen(!r.lostSeen && !r.typing, u)
}

// forkNote is the notice of a recovery that has waited an hour on
// relays kakel can't read: what the risk is, and Take it anyway. It
// grows in when the hour is up and shrinks out once the recovery is
// taken; its words fade as they change.
type forkNote struct {
	says *widget.Label
	take *widget.Button
	fold *widget.Fold
}

func newForkNote() *forkNote {
	n := &forkNote{says: widget.NewLabel("")}
	n.says.Fades = true
	head := widget.NewLabel("A recovery waits")
	head.Face, head.Color = widget.BoldFont, widget.ToastWarningInk
	n.take = widget.NewButton("Take it anyway")
	n.take.Icon = icon.LifeBuoy
	n.take.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkTakeFork{} }
	n.fold = widget.NewFold(ntColumn(head, n.says, buttons(n.take)), false)
	return n
}

// show shows the recovery waiting in n, if one has waited an hour.
func (f *forkNote) show(n app.NetworkState, u *gunim.UI) {
	if len(n.ForkWait) > 0 {
		f.says.Text = forkWords(n.ForkWait)
	}
	f.take.Disabled = n.Busy != ""
	f.take.Why = n.Busy
	f.fold.SetOpen(len(n.ForkWait) > 0, u)
}

// forkWords says, for the notice, what a recovery waiting on relays
// kakel can't read risks.
func forkWords(relays []string) string {
	if len(relays) == 1 {
		return "kakel can't check this recovery against the hub at " + relays[0] + ". " +
			"If you lost that hub for good, take it anyway. If you didn't, wait: someone may be blocking it."
	}
	return "kakel can't check this recovery against the hubs at " + strings.Join(relays[:len(relays)-1], ", ") +
		" and " + relays[len(relays)-1] + ". " +
		"If you lost those hubs for good, take it anyway. If you didn't, wait: someone may be blocking them."
}

// roleTitle names a role.
func roleTitle(role string) string {
	if role == "server" {
		return "server"
	}
	return "laptop or desktop"
}

// kakelRow is one kakel in the network: its icon, name, role and
// fingerprint, a dot that lights while it is online, and its menu, as
// its card in Machines has it.
type kakelRow struct {
	held
	ic    *widget.Icon
	name  *widget.Label
	about *widget.Label
	dot   *widget.StatusDot
	more  *widget.MenuButton
	// does are the intents of the menu's items, in their order.
	does []gunim.Intent
}

func newKakelRow() *kakelRow {
	r := &kakelRow{ic: widget.NewIcon(icon.Laptop, ""), name: widget.NewLabel(""), about: faintLabel(""),
		dot: widget.NewStatusDot(look.Faint)}
	r.name.Fades, r.about.Fades = true, true
	r.about.Size = widget.CaptionSize
	r.more = widget.NewMenuButton("", nil)
	r.more.Chevron, r.more.Small, r.more.Icon = false, true, icon.Ellipsis
	r.more.OnPick = func(i int, _ *gunim.UI) gunim.Intent {
		if i < 0 || i >= len(r.does) {
			return nil
		}
		return r.does[i]
	}
	text := widget.Column(r.name, r.about)
	text.Cross = widget.CrossStretch
	row := widget.Row(r.ic, text, r.dot, r.more).Grow(text, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	r.node = row
	return r
}

func (r *kakelRow) show(d app.NetDevice, n app.NetworkState, u *gunim.UI) {
	r.ic.Icon = icon.Laptop
	if d.Role == "server" {
		r.ic.Icon = icon.Server
	}
	r.name.Text = d.Name
	if d.This {
		r.name.Text += " · this computer"
	}
	r.about.Text = roleTitle(d.Role) + " · " + d.Fingerprint
	r.dot.Ink, r.dot.Halo = look.Faint, false
	if d.Online {
		r.dot.Ink, r.dot.Halo = widget.ToastSuccessInk, true
	}
	r.ic.Name = roleTitle(d.Role)
	items, does := kakelMenu(d, n)
	r.does = does
	r.more.Tooltip = "More for " + d.Name
	r.more.Disabled, r.more.Why = len(items) == 0, "To take this computer out, choose Leave… under This computer"
	if !slices.EqualFunc(items, r.more.Items(), func(x, y widget.MenuItem) bool {
		return x.Label == y.Label && x.Disabled == y.Disabled && x.Break == y.Break && x.Checked == y.Checked
	}) {
		r.more.SetItems(items)
	}
	if u != nil {
		u.Invalidate()
	}
}

// kakelMenu is the menu of a kakel of the network on its row, as on its
// card in Machines: Open Window, Forward agent, ticked while a window on
// it carries this kakel's SSH agent there, and Remove from network…,
// which asks first, for the recovery code too where this kakel holds no
// admin key. This kakel has none.
func kakelMenu(d app.NetDevice, n app.NetworkState) ([]widget.MenuItem, []gunim.Intent) {
	if d.This {
		return nil, nil
	}
	remove := widget.MenuItem{Label: "Remove from network…", Icon: icon.UserMinus, Danger: true, Break: true,
		Disabled: n.Busy != ""}
	return []widget.MenuItem{
		{Label: "Open Window", Icon: openWindowIcon},
		{Label: forwardAgentItem, Icon: icon.KeyRound, Checked: d.ForwardAgent},
		remove,
	}, []gunim.Intent{
		app.OpenKakel{Device: d.ID},
		app.NetworkForwardAgent{Device: d.ID, On: !d.ForwardAgent},
		app.NetworkRemove{Device: d.ID},
	}
}

// inviteQRSize is the side of the invite's QR code. An invite carries
// every relay, so with two its link runs to about 585 characters: a
// code of up to 93 modules, 101 with its quiet zone, and this gives
// each module 3 pixels, enough for a camera across a desk.
var inviteQRSize = theme.Length("kakel.network.invite.qr", 340)

// invitePage is the invite open: its role, the link to copy, and how
// long it lasts.
func (t *networkTab) invitePage() gunim.Node {
	kind := widget.NewSegmented("Laptop or desktop", "Server")
	kind.Tooltip = "The kind of kakel to add"
	kind.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		role := "admin"
		if i == 1 {
			role = "server"
		}
		return app.NetworkInvite{Role: role}
	}
	link := ntMono("")
	link.Fades = true
	until := widget.NewLabel("")
	until.Fades = true
	how := faintLabel("")
	how.Fades = true
	// The link as a QR code too, for a camera to take; a new invite
	// fades in over the one before.
	code := widget.NewQRCode("")
	code.Label = "Invite as a QR code"
	code.Size = inviteQRSize
	copyB := widget.NewButton("Copy")
	copyB.Kind, copyB.Icon = widget.ButtonPrimary, icon.Copy
	copyB.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkCopy{What: "invite"} }
	done := widget.NewButton("Done")
	done.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkInviteClose{} }
	note := newFormNote()
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		sel := 0
		if n.Invite.Role == "server" {
			sel = 1
		}
		if kind.Selected() != sel {
			kind.SetSelected(sel, u)
		}
		link.Text = n.Invite.Link
		if code.Text != n.Invite.Link {
			code.Text = n.Invite.Link
			if err := code.Err(); err != nil {
				log.Printf("network: the invite has no QR code: %v", err)
			}
		}
		until.Text = "It lets one computer ask to come in, until " + n.Invite.Expires.Format("15:04") + ". Your yes is asked for here then."
		if sel == 1 {
			how.Text = "On the server: kakel -serve -install -network-join '<the line>'. It prints four words. Pick the same ones here, when this computer asks."
		} else {
			how.Text = "On the other computer, open kakel, choose Join a network in Settings › Network, and paste it. It shows four words. Pick the same ones here, when this computer asks."
		}
		copyB.Disabled = n.Busy != ""
		note.show("", app.NetworkState{Busy: n.Busy}, u)
		if u != nil {
			u.Invalidate()
		}
	}
	return ntColumn(ntHead("Add a computer"), kind, qrBeside(code, until, link, how), note.fold, buttons(copyB, done))
}

// lanWords says how this kakel stands on the LAN, for Settings ›
// Network.
func lanWords(l app.NetLAN) string {
	switch {
	case l.Unsupported:
		return "Direct at home isn't on this system yet: your computers reach this one through the hub."
	case !l.Private:
		return "This computer has no private LAN address now, so your computers reach it through the hub."
	case l.Unknown:
		return "kakel can't tell this network apart from others, as it has no gateway it knows, so it can't be home: your computers reach this one through the hub."
	case !l.Home:
		return "This network isn't home, so kakel doesn't listen on it: your computers reach this one through the hub. Mark it as home only if you trust it."
	case l.Problem != "":
		return "kakel couldn't listen on this network: " + l.Problem
	case !l.Serving:
		return "This network is home. Your computers on it reach this one directly while Everything is on."
	case l.Declined && len(l.Listening) == 0:
		return "This network is home, but kakel doesn't listen on it: you said Not now about the Windows firewall. Turn the switch off and on to be asked again."
	case l.Waiting && len(l.Listening) == 0:
		return "This network is home. kakel listens on it once you say Continue to the question about the Windows firewall."
	case len(l.Listening) == 0:
		return "This network is home."
	}
	how := "you marked it as home"
	if l.Why == "relay" {
		how = "kakel found the hub on it"
	}
	return "Your computers on this network reach this one directly, at " + strings.Join(l.Listening, ", ") + " (" + how + ")."
}
