package view

import (
	"log"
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
	ntCreate  = "create"
	ntJoin    = "join"
	ntRecover = "recover"
	ntCode    = "code"
	ntWaiting = "waiting"
	ntMember  = "member"
	ntInvite  = "invite"
	ntNewHub  = "newhub"
	ntSheet   = "sheet"
)

// networkTab is Settings › Network.
type networkTab struct {
	w     *Window
	pages *widget.Pages
	node  gunim.Node
	// mode is the form picked while this kakel is in no network: one of
	// ntCreate, ntJoin and ntRecover, or "" for none.
	mode string
	// shown is the page shown, and sync shows the state on it.
	shown string
	sync  func(n app.NetworkState, u *gunim.UI)
	st    app.NetworkState
	// fills is the last NetworkState.JoinFills taken, and fill the
	// invite a link brought, for the Join form.
	fills uint64
	fill  string
	// phones is the member page's Phones section, while it is built.
	// phoneSeq is the last NetPhoneAdd.Seq shown, and phonesWere how many
	// phones there were as Add a phone opened.
	phones     *phoneList
	addrs      *phoneAddrs
	ports      *netPorts
	phoneSeq   uint64
	phonesWere int
	// relays is the member page's list of relays, while it is built.
	relays *relayList
	// leave is the button that leaves the network.
	leave *widget.Button
	// createAddr is the Create form's relay field, while it is built.
	createAddr *widget.TextField
	// createHost is its public name field, createNoName what an empty
	// one means, and createGo its Create.
	createHost   *widget.TextField
	createNoName *widget.Fold
	createGo     *widget.Button
	// createWhere is where the computers meet, and createPicked folds
	// the fields of its choice in; createHereHost and createAwake are
	// those of this computer.
	createWhere    *widget.RadioGroup
	createPicked   func(i int, u *gunim.UI)
	createHereHost *widget.TextField
	createAwake    *widget.Checkbox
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
	case n.Code != "" && n.Sheet != nil:
		return ntSheet
	case n.Code != "":
		return ntCode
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
	case t.mode != "":
		return t.mode
	}
	return ntOutside
}

// show takes the state: the page it asks for fades in, or the one shown
// shows it in place.
func (t *networkTab) show(n app.NetworkState, u *gunim.UI) {
	t.st = n
	if n.JoinFills != t.fills {
		// A link brought an invite: the Join form shows it.
		t.fills, t.fill = n.JoinFills, n.JoinInvite
		if !n.In && !n.Joining {
			t.mode = ntJoin
			if t.shown == ntJoin {
				t.shown = "" // Built again, with the invite in.
			}
		}
	}
	if n.In || n.Joining {
		t.mode = ""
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
	if want != t.shown {
		was := t.shown
		t.shown = want
		node := t.build(want)
		st, from, first := t.st, geom.Point{}, node
		switch {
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
	case ntCreate:
		return t.createPage()
	case ntJoin:
		return t.joinPage()
	case ntRecover:
		return t.recoverPage()
	case ntCode:
		return t.codePage()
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
	create.OnClick = func(u *gunim.UI) gunim.Intent { t.pick(ntCreate, u); return nil }
	join := widget.NewButton("Join a network")
	join.Icon = icon.UserPlus
	join.OnClick = func(u *gunim.UI) gunim.Intent { t.pick(ntJoin, u); return nil }
	recover := widget.NewButton("Recover with a code")
	recover.Icon = icon.LifeBuoy
	recover.OnClick = func(u *gunim.UI) gunim.Intent { t.pick(ntRecover, u); return nil }
	about := widget.NewLabel("Your kakels can form a network of their own: each sees the others through a relay you run, " +
		"with no account anywhere. Create the network on this kakel, or join one another kakel of yours made.")
	note := newFormNote()
	t.sync = func(n app.NetworkState, u *gunim.UI) { note.show("join", n, u) }
	return ntColumn(ntHead("Your network"), about, note.fold, buttons(create, join, recover))
}

// back is a form's Back, to the page of a kakel in no network.
func (t *networkTab) back() *widget.Button {
	b := widget.NewButton("Back")
	b.Icon = icon.ArrowLeft
	b.OnClick = func(u *gunim.UI) gunim.Intent { t.pick("", u); return nil }
	return b
}

// formButtons are a form's buttons, go first; busy, go waits.
func formButtons(goB *widget.Button, others ...gunim.Node) gunim.Node {
	return buttons(append([]gunim.Node{goB}, others...)...)
}

// Where the network's computers meet, on the Create form.
const (
	createHere      = 0
	createElsewhere = 1
)

// createPage makes a network: on this computer as its hub, or on a
// relay or hub elsewhere. Picking one folds the other's fields away.
func (t *networkTab) createPage() gunim.Node {
	plan := t.st.HubPlan
	if plan == nil {
		plan = &app.NetHubPlan{}
	}
	name := ntField("Name, as Home")
	where := widget.NewRadioGroup(
		widget.RadioItem{Label: "This computer", Icon: icon.Monitor,
			Detail: "One computer is the hub: the others find each other through it. Pick one that stays on."},
		widget.RadioItem{Label: "A relay or hub elsewhere", Icon: icon.Server,
			Detail: "One you run on a server, with kakel -serve -hub, or kakel -relay."})
	if plan.Laptop {
		where.SetSelected(createElsewhere, nil)
	}
	t.createWhere = where

	// This computer: the public name, the port to forward, staying awake.
	laptop := widget.NewFold(faintLabel("A laptop makes a poor hub: when you take it with you, the others lose each other."), plan.Laptop)
	hereHost := ntField("Your home's public name, as home.example.net, for your computers elsewhere")
	t.createHereHost = hereHost
	forward := faintLabel(forwardWords(plan))
	forward.Fades = true
	awake := widget.NewCheckbox("Keep this computer awake")
	awake.SetChecked(true, nil)
	t.createAwake = awake
	here := widget.NewFold(ntColumn(laptop, hereHost, forward, awake,
		faintLabel("While it is on mains power. Without it, the computer may go to sleep when nobody uses it, and nobody can reach it."),
		faintLabel("kakel must be running on it: it stays in the tray when you close its window.")), where.Selected() == createHere)

	addr := ntField("The hub's line, kakelhub1.…, a relay's host:port, or its claim line")
	t.createAddr = addr
	print := ntField("Fingerprint the relay printed, SHA256:…")
	claim := ntField("Claim token the relay printed")
	host := ntField("The relay's public name, as home.example.net, for your kakels elsewhere")
	t.createHost = host
	// A claim line holds the fingerprint and the token: their fields fold
	// away, and the public name the line may lack folds in. Left empty,
	// it says what that means.
	apart := widget.NewFold(ntColumn(print, claim), true)
	noName := widget.NewFold(faintLabel("Without a public name, your kakels and phones away from home can't reach the hub. "+
		"At home they find it on the LAN. You can give one later."), true)
	t.createNoName = noName
	whole := widget.NewFold(ntColumn(host, noName,
		faintLabel("Forward the relay's UDP port on your router to it, for your kakels elsewhere.")), false)
	host.OnChange = func(s string, u *gunim.UI) gunim.Intent {
		noName.SetOpen(strings.TrimSpace(s) == "", u)
		return nil
	}
	elsewhere := widget.NewFold(ntColumn(
		faintLabel("Start the hub first: kakel -serve -hub 24873 -hub-name home.example.net -install, and paste the one line it prints. "+
			"A relay, kakel -relay -network-listen :7443 -wireguard-listen :51820, prints a claim line to paste at home, "+
			"or copy its address, fingerprint and claim token here."),
		addr, foldsAt(apart, whole)), where.Selected() == createElsewhere)
	t.createPicked = func(i int, u *gunim.UI) {
		here.SetOpen(i == createHere, u)
		elsewhere.SetOpen(i == createElsewhere, u)
	}
	where.OnChange = func(i int, u *gunim.UI) gunim.Intent { t.createPicked(i, u); return nil }

	create := widget.NewButton("Create")
	create.Kind = widget.ButtonPrimary
	commit := func(u *gunim.UI) {
		if where.Selected() == createHere {
			t.send(app.NetworkCreate{Name: name.Text(), Here: true, Host: hereHost.Text(), Awake: awake.Checked()}, u)
			return
		}
		in := app.NetworkCreate{Name: name.Text(), Relay: addr.Text(), Fingerprint: print.Text(), Claim: claim.Text()}
		// A public name typed, then folded away by a line that has its
		// own or by no line at all, isn't sent.
		if whole.Open() {
			in.Host = host.Text()
		}
		t.send(in, u)
	}
	create.OnClick = func(u *gunim.UI) gunim.Intent { commit(u); return nil }
	t.createGo = create
	for _, f := range []*widget.TextField{name, hereHost, addr, print, claim, host} {
		f.Keys = enterKeys(commit)
	}
	addr.OnChange = func(s string, u *gunim.UI) gunim.Intent {
		line := app.IsClaimLine(s)
		apart.SetOpen(!line, u)
		// A line that names the relay's public host needs none typed.
		whole.SetOpen(line && !app.ClaimLineHasHost(s), u)
		return nil
	}
	note := newFormNote()
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		note.show(ntCreate, n, u)
		create.Disabled = n.Busy != ""
		if n.HubPlan != nil {
			forward.Text = forwardWords(n.HubPlan)
		}
	}
	return ntColumn(ntHead("Create a network"), name,
		sectionHeading("Where do your computers meet?"), where, foldsAt(here, elsewhere),
		faintLabel("The network's admin key goes in your secrets, which kakel starts if you have none. You get a recovery code to write down."),
		note.fold, formButtons(create, t.back()))
}

// forwardWords says what the router must forward to this computer, for
// the hub here to be reached from elsewhere.
func forwardWords(plan *app.NetHubPlan) string {
	if plan == nil || plan.Port == 0 {
		return "To be reached from elsewhere, your router must forward one UDP port to this computer."
	}
	to := "this computer"
	if plan.At != "" {
		to += ", " + plan.At
	}
	return "To be reached from elsewhere, your router must forward UDP port " + strconv.Itoa(plan.Port) + " to " + to +
		", port " + strconv.Itoa(plan.Port) + "."
}

// joinPage joins with an invite.
func (t *networkTab) joinPage() gunim.Node {
	invite := ntField("Invite: the kakel://network link from the other kakel")
	if t.fill != "" {
		invite.SetText(t.fill, nil)
		t.fill = ""
	}
	join := widget.NewButton("Join")
	join.Kind = widget.ButtonPrimary
	commit := func(u *gunim.UI) { t.send(app.NetworkJoin{Invite: invite.Text()}, u) }
	join.OnClick = func(u *gunim.UI) gunim.Intent { commit(u); return nil }
	invite.Keys = enterKeys(commit)
	note := newFormNote()
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		note.show(ntJoin, n, u)
		join.Disabled = n.Busy != ""
	}
	return ntColumn(ntHead("Join a network"),
		faintLabel("On a kakel already in the network, open Settings › Network › Add a kakel…, copy the invite, and paste it here."),
		invite, note.fold, formButtons(join, t.back()))
}

// recoverPage takes the network back with the recovery code.
func (t *networkTab) recoverPage() gunim.Node {
	addr := ntField("Relay address, as home.example.net:7443")
	print := ntField("Fingerprint the relay printed, SHA256:…")
	door := ntField("Door key the relay printed, for a relay on UDP alone")
	code := ntField("Recovery code")
	rec := widget.NewButton("Recover")
	rec.Kind = widget.ButtonPrimary
	commit := func(u *gunim.UI) {
		t.send(app.NetworkRecover{Relay: addr.Text(), Fingerprint: print.Text(), Door: door.Text(), Code: code.Text()}, u)
	}
	rec.OnClick = func(u *gunim.UI) gunim.Intent { commit(u); return nil }
	for _, f := range []*widget.TextField{addr, print, door, code} {
		f.Keys = enterKeys(commit)
	}
	note := newFormNote()
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		note.show(ntRecover, n, u)
		rec.Disabled = n.Busy != ""
	}
	return ntColumn(ntHead("Recover with a code"),
		faintLabel("Every laptop and desktop of yours lost? The recovery code makes this kakel an admin of the network, "+
			"and opens its config. A new code is made at once, and the old one stops working."),
		addr, print, door,
		faintLabel("A relay your kakels reach over UDP alone: give its UDP port in the address, as home.example.net:51820, "+
			"and its door key, kept in the file door_key in the relay's -dir."),
		code, note.fold, formButtons(rec, t.back()))
}

// codePage shows the recovery code, once.
func (t *networkTab) codePage() gunim.Node {
	code := ntMono(t.st.Code)
	code.Size, code.Fades = widget.HeadingSize, true
	copyB := widget.NewButton("Copy")
	copyB.Icon = icon.Copy
	copyB.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkCopy{What: "code"} }
	saved := widget.NewButton("I've saved it")
	saved.Kind, saved.Icon = widget.ButtonPrimary, icon.Check
	saved.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkCodeSaved{} }
	note := newFormNote()
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		if n.Code != "" {
			code.Text = n.Code
		}
		// What went wrong making the network, as when this kakel
		// couldn't keep its copy: the code is how to get it back.
		note.show("create", n, u)
	}
	return ntColumn(ntHead("Your recovery code"),
		widget.NewLabel("Write it down and keep it somewhere safe, away from your computers. kakel shows it only this once."),
		code,
		faintLabel("With it, a new kakel takes the network back and reads its config if every laptop and desktop of yours is lost."),
		note.fold,
		buttons(copyB, saved))
}

// waitingPage waits for the kakel that made the invite to approve this
// one, showing the device key to check there.
func (t *networkTab) waitingPage() gunim.Node {
	print := ntMono(t.st.Fingerprint)
	print.Fades = true
	kept := faintLabel("")
	kept.Fades = true
	cancel := widget.NewButton("Cancel")
	cancel.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkCancelJoin{} }
	dot := widget.NewStatusDot(look.Guest)
	dot.Halo = true
	waitWords := faintLabel("Waiting for approval")
	waitWords.Fades = true
	wait := widget.Row(dot, waitWords)
	wait.Cross, wait.Gap = widget.CrossCenter, settingsButtons
	// Approved, the join can't be cancelled: the button folds away.
	// It may still leave: what it waits for may never come.
	cancelFold := widget.NewFold(buttons(cancel), !t.st.Listed)
	leaveFold := widget.NewFold(buttons(leaveButton()), t.st.Listed)
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		waitWords.Text = "Waiting for approval"
		if n.Listed {
			waitWords.Text = "Approved. Waiting for the network's key…"
		}
		cancelFold.SetOpen(!n.Listed, u)
		leaveFold.SetOpen(n.Listed, u)
		print.Text = n.Fingerprint
		kept.Text = ""
		if n.KeysKept != "" {
			kept.Text = "This kakel's keys are kept " + n.KeysKept + "."
		}
	}
	return ntColumn(ntHead("Joining "+netTitle(t.st)), wait,
		widget.NewLabel("On the kakel that made the invite, approve this kakel. Check it shows this same device key:"),
		print, kept, foldsAt(cancelFold, leaveFold))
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

// memberPage is the network this kakel is in: Add a kakel… over its
// kakels, its ports, its keys, its relays and this kakel.
func (t *networkTab) memberPage() gunim.Node {
	title := ntHead(netTitle(t.st))
	state := newStateLine()
	list := widget.NewList()
	relays := newRelayList()
	t.relays = relays
	phones := newPhoneList()
	t.phones = phones
	addrs := newPhoneAddrs(t.st)
	t.addrs = addrs
	role := widget.NewLabel("")
	devPrint := ntMono("")
	kept := faintLabel("")
	for _, l := range []*widget.Label{title, role, devPrint, kept} {
		l.Fades = true
	}
	add := widget.NewButton("Add a kakel…")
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
	home.Tooltip = "Your kakels on it reach this one directly. Only for a network you trust, never a café's."
	home.OnChange = func(on bool, _ *gunim.UI) gunim.Intent { return app.NetworkHome{On: on} }
	ports := newNetPorts()
	t.ports = ports
	keys := newNetKeys()
	lend := newNetLend()
	hub := newHubHereSection(t)
	hubElse := newHubElseSection()
	asks := newHubAskNote()
	split := newSplitNote()
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		title.Text = netTitle(n)
		hub.show(n, u)
		hubElse.show(n, u)
		asks.show(n, u)
		split.show(n, u)
		lanSays.Text = lanWords(n.LAN)
		home.SetChecked(n.LAN.Home, u)
		home.Disabled = !n.LAN.Private || n.LAN.Unknown || n.LAN.Unsupported
		fork.show(n, u)
		phones.show(n, u)
		addrs.show(n, u)
		ports.show(n, u)
		keys.show(n, u)
		lend.show(n, u)
		words, on := relaysWords(n.Relays)
		if on {
			state.show(words, widget.ToastSuccessInk, true)
		} else {
			state.show(words, look.Faint, false)
		}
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
			func(d app.NetDevice) *kakelRow { r := newKakelRow(); r.show(d, nil); return r },
			func(r *kakelRow, d app.NetDevice, u *gunim.UI) { r.show(d, u) })
		if u != nil {
			u.Invalidate()
		}
	}
	// What is used most comes first: Add a kakel… at the head of the kakels, then
	// the ports, used each day, and the switch for home. What is set up
	// once follows: keys, lending, the relays, and this kakel's keys.
	parts := []gunim.Node{pageHead(title, nil), state.node, foldsAt(fork.fold, split.fold), asks.node,
		section("Your kakels", "Each kakel in the network, by the name it gave.", buttons(add), note.fold, list),
		phones.node, foldsAt(hub.node, hubElse.fold)}
	parts = append(parts, ports.sections()...)
	parts = append(parts, addrs.node,
		section("Direct at home", "On a home network, your kakels reach each other without the relay.", lanSays, home))
	parts = append(parts, keys.sections()...)
	parts = append(parts, lend.sections()...)
	parts = append(parts,
		section("Relays", "Where your kakels meet, tried in this order, and each certificate's fingerprint.", relays.node),
		section("This kakel", "", role, devPrint, kept, buttons(newKeys, t.leave)))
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

// relayOrHub is what rl is called: a hub, which your kakels reach over
// UDP, or a relay (WORDING.md).
func relayOrHub(rl app.NetRelay) string {
	if rl.Hub == app.NetHubIn {
		return "hub"
	}
	return "relay"
}

// relaysWords says, for the line under the network's name, which relays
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
		return "The roster lists no relay", false
	case len(off) == 0 && len(rs) == 1:
		return "The " + relayOrHub(rs[0]) + " at " + shownWhere(rs[0]) + " is reached", true
	case len(off) == 0:
		return "Every relay is reached", true
	case len(on) == 0 && len(rs) == 1:
		return "The " + relayOrHub(rs[0]) + " at " + shownWhere(rs[0]) + " can't be reached now", false
	case len(on) == 0:
		return "No relay can be reached now", false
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
	l.addr = ntField("The hub's line, kakelhub1.…, or a relay's host:port")
	l.print = ntField("Fingerprint the relay printed, SHA256:…")
	l.claim = ntField("Claim token the relay printed")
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
			"Paste the one line it prints. Your kakels try it after the hubs above."),
		faintLabel("A relay on a server, kakel -relay -network-listen :7443, takes its address, fingerprint and claim token instead."),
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

// relayRow is one relay of the network: a dot that lights while this
// kakel holds its control socket there, its address, its fingerprint,
// how the copy held stands against it, Replace certificate… and Remove.
type relayRow struct {
	held
	dot    *widget.StatusDot
	addr   *widget.Label
	about  *widget.Label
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
	// lost folds in why the hub can't be reached, with a field for its new
	// address.
	lost     *widget.Fold
	lostSays *widget.Label
	at       *widget.TextField
	try      *widget.Button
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
	r.guardSays = faintLabel("")
	r.guardSays.Fades, r.guardSays.Size = true, widget.CaptionSize
	r.join = widget.NewButton("Add to the network")
	r.join.Icon = icon.Smartphone
	r.join.Tooltip = "Let phones use this relay, with the WireGuard app"
	r.guard = widget.NewFold(r.guardSays, false)
	r.guardJoin = widget.NewFold(under(buttons(r.join), linkUnder), false)
	r.changed = widget.NewButton("This relay's WireGuard key changed…")
	r.changed.Icon = icon.KeyRound
	r.changed.Tooltip = "Put the key the relay has now in the network"
	r.moved = widget.NewFold(under(buttons(r.changed), linkUnder), false)
	r.hubSays = faintLabel("")
	r.hubSays.Fades, r.hubSays.Size = true, widget.CaptionSize
	r.hub = widget.NewFold(r.hubSays, false)
	r.letIn = widget.NewButton("Let kakels in over UDP")
	r.letIn.Icon = icon.Network
	r.letIn.Tooltip = "Your kakels reach this relay over UDP, on the port phones use, and need no TCP port"
	r.hubJoin = widget.NewFold(under(buttons(r.letIn), linkUnder), false)
	r.tcpOff = widget.NewButton("Stop using TCP…")
	r.tcpOff.Icon = icon.Unplug
	r.tcpOff.Tooltip = "Your kakels use UDP alone, so you can close the TCP port on your router"
	r.hubTCP = widget.NewFold(under(buttons(r.tcpOff), linkUnder), false)
	r.tcpOn = widget.NewButton("Use TCP again…")
	r.tcpOn.Icon = icon.Plug
	r.tcpOn.Tooltip = "Your kakels try the TCP port again, after UDP, and older kakels use it"
	r.hubTCPOn = widget.NewFold(under(buttons(r.tcpOn), linkUnder), false)
	r.lostSays = widget.NewLabel("")
	r.lostSays.Fades, r.lostSays.Size, r.lostSays.Color = true, widget.CaptionSize, widget.ToastWarningInk
	r.at = ntField("The hub's new address, as 203.0.113.7 or home.example.net")
	r.try = widget.NewButton("Connect")
	r.lost = widget.NewFold(under(ntColumn(r.lostSays, r.at, buttons(r.try)), linkUnder), false)
	r.cert.Icon = icon.RefreshCw
	r.remove.Kind, r.remove.Icon = widget.ButtonQuietDanger, icon.Trash2
	// The buttons go under the words, which keep the row's width: an
	// address and a fingerprint are long.
	text := widget.Column(r.addr, r.about, r.hub, r.lost, r.hubJoin, r.hubTCP, r.hubTCPOn, r.guard, r.guardJoin, r.moved, buttons(r.cert, r.remove))
	text.Cross = widget.CrossStretch
	row := widget.Row(r.dot, text).Grow(text, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	r.node = row
	return r
}

func (r *relayRow) show(rl app.NetRelay, can relayCan, u *gunim.UI) {
	r.addr.Text = shownWhere(rl)
	r.about.Text = rl.Fingerprint
	if rl.Sync != "" {
		r.about.Text = rl.Sync + " · " + rl.Fingerprint
	}
	r.dot.Ink, r.dot.Halo = look.Faint, false
	if rl.Reached {
		r.dot.Ink, r.dot.Halo = widget.ToastSuccessInk, true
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
	r.remove.Why = "The network keeps one relay at least, and only a laptop or desktop holding its admin key removes one."
	r.remove.Tooltip = "Take the relay at " + r.addr.Text + " off the network"
	r.cert.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkReplaceRelayCert{Relay: addr} }
	r.cert.Disabled = !can.cert
	r.cert.Why = "Only a laptop or desktop holding the network's admin key replaces a relay's certificate."
	r.cert.Tooltip = "Have the relay at " + r.addr.Text + " make a new certificate, and pin it in the roster"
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
		r.hubSays.Text = "can take your kakels over UDP port " + strconv.Itoa(rl.HubUDP) + " · not in the network yet"
	case app.NetHubIn:
		r.hubSays.Text = "your kakels come in over UDP port " + strconv.Itoa(rl.HubUDP)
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
	r.lostSays.Text = rl.Lost
	r.lost.SetOpen(rl.Hub == app.NetHubIn && rl.Lost != "", u)
	r.try.Disabled = rl.Trying
	r.try.Why = "Trying it…"
	try := func(u *gunim.UI) gunim.Intent { return app.NetworkHubAt{Relay: addr, At: r.at.Text()} }
	r.try.OnClick = try
	r.at.Keys = enterKeys(func(u *gunim.UI) { u.Send(r.try, try(u)) })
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
		return "kakel can't check this recovery against the relay at " + relays[0] + ". " +
			"If you lost that relay for good, take it anyway. If you didn't, wait: someone may be blocking it."
	}
	return "kakel can't check this recovery against the relays at " + strings.Join(relays[:len(relays)-1], ", ") +
		" and " + relays[len(relays)-1] + ". " +
		"If you lost those relays for good, take it anyway. If you didn't, wait: someone may be blocking them."
}

// roleTitle names a role.
func roleTitle(role string) string {
	if role == "server" {
		return "server"
	}
	return "laptop or desktop"
}

// kakelRow is one kakel in the network: its icon, name, role and
// fingerprint, and a dot that lights while it is online.
type kakelRow struct {
	held
	ic    *widget.Icon
	name  *widget.Label
	about *widget.Label
	dot   *widget.StatusDot
}

func newKakelRow() *kakelRow {
	r := &kakelRow{ic: widget.NewIcon(icon.Laptop, ""), name: widget.NewLabel(""), about: faintLabel(""),
		dot: widget.NewStatusDot(look.Faint)}
	r.name.Fades, r.about.Fades = true, true
	r.about.Size = widget.CaptionSize
	text := widget.Column(r.name, r.about)
	text.Cross = widget.CrossStretch
	row := widget.Row(r.ic, text, r.dot).Grow(text, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	r.node = row
	return r
}

func (r *kakelRow) show(d app.NetDevice, u *gunim.UI) {
	r.ic.Icon = icon.Laptop
	if d.Role == "server" {
		r.ic.Icon = icon.Server
	}
	r.name.Text = d.Name
	if d.This {
		r.name.Text += " · this kakel"
	}
	r.about.Text = roleTitle(d.Role) + " · " + d.Fingerprint
	r.dot.Ink, r.dot.Halo = look.Faint, false
	if d.Online {
		r.dot.Ink, r.dot.Halo = widget.ToastSuccessInk, true
	}
	r.ic.Name = roleTitle(d.Role)
	if u != nil {
		u.Invalidate()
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
		until.Text = "It lets one kakel in, until " + n.Invite.Expires.Format("15:04") + ". You approve it once it joins."
		if sel == 1 {
			how.Text = "On the server: kakel -serve -network-join '<the invite>'. It prints its device key, to check when you approve it."
		} else {
			how.Text = "On the other kakel: Settings › Network › Join a network, and paste it. Or run kakel -network-join '<the invite>'."
		}
		copyB.Disabled = n.Busy != ""
		note.show("", app.NetworkState{Busy: n.Busy}, u)
		if u != nil {
			u.Invalidate()
		}
	}
	words := ntColumn(until, link, how)
	beside := widget.Row(code, words).Grow(words, 1)
	beside.Cross, beside.Gap = widget.CrossStart, settingsRows
	return ntColumn(ntHead("Add a kakel"), kind, beside, note.fold, buttons(copyB, done))
}

// lanWords says how this kakel stands on the LAN, for Settings ›
// Network.
func lanWords(l app.NetLAN) string {
	switch {
	case l.Unsupported:
		return "Direct at home isn't on this system yet: your kakels reach this one through the relay."
	case !l.Private:
		return "This computer has no private LAN address now, so your kakels reach it through the relay."
	case l.Unknown:
		return "kakel can't tell this network apart from others, as it has no gateway it knows, so it can't be home: your kakels reach this one through the relay."
	case !l.Home:
		return "This network isn't home, so kakel doesn't listen on it: your kakels reach this one through the relay. Mark it as home only if you trust it."
	case l.Problem != "":
		return "kakel couldn't listen on this network: " + l.Problem
	case !l.Serving:
		return "This network is home. Your kakels on it reach this one directly while Everything is on."
	case l.Declined && len(l.Listening) == 0:
		return "This network is home, but kakel doesn't listen on it: you said Not now about the Windows firewall. Turn the switch off and on to be asked again."
	case l.Waiting && len(l.Listening) == 0:
		return "This network is home. kakel listens on it once you say Continue to the question about the Windows firewall."
	case len(l.Listening) == 0:
		return "This network is home."
	}
	how := "you marked it as home"
	if l.Why == "relay" {
		how = "kakel found the relay on it"
	}
	return "Your kakels on this network reach this one directly, at " + strings.Join(l.Listening, ", ") + " (" + how + ")."
}
