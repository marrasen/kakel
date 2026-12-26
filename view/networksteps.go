package view

import (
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
)

// Create a network, step by step, on Settings › Network (app/netsteps.go). One
// step shows at a time, under the step indicator: the one before slides out, and
// the next slides in from the side it lies on. What a choice brings with it folds
// in under it. What is typed is kept here while the steps are open, and handed to
// the program as it is typed. The passphrase is handed over once, with Create.

// noteAfter is how long typing rests before what is typed is kept, and the name
// in it looked up.
const noteAfter = 700 * time.Millisecond

// stepPage is the page of one step: what it shows, how it takes the state, and
// what takes the keyboard as it comes in.
type stepPage struct {
	node, first gunim.Node
	show        func(s *app.NetSteps, n app.NetworkState, u *gunim.UI)
}

// networkSteps are the steps while they are open.
type networkSteps struct {
	t     *networkTab
	draft app.NetDraft
	// pass and again are the passphrase as typed twice.
	pass, again string
	at          string
	page        stepPage
	// st is the steps as last shown.
	st *app.NetSteps
	// unnote stops the note that waits for typing to rest.
	unnote func()
}

// stepsPage is Create a network, or Set up away from home.
func (t *networkTab) stepsPage() gunim.Node {
	s := &networkSteps{t: t, draft: t.st.Steps.Draft}
	t.steps = s
	title := ntHead("")
	title.Fades = true
	marks := widget.NewSteps()
	marksIn := widget.NewFold(under(marks, stepsPad), t.st.Steps.At != app.StepReady)
	var pages *widget.Pages
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		st := n.Steps
		if st == nil {
			return
		}
		s.st = st
		title.Text = stepsTitle(n)
		marksIn.SetOpen(st.At != app.StepReady, u)
		if st.At != app.StepReady {
			items := make([]widget.StepItem, len(st.Steps))
			at := 0
			for i, p := range st.Steps {
				items[i] = widget.StepItem{Label: p.Label, Done: p.Done}
				if p.ID == st.At {
					at = i
				}
			}
			marks.SetItems(items, u)
			marks.SetCurrent(at, u)
		}
		if st.At == s.at {
			s.page.show(st, n, u)
			return
		}
		from := geom.Pt(1, 0)
		if stepOrder(st.At) < stepOrder(s.at) {
			from = geom.Pt(-1, 0)
		}
		s.at = st.At
		if st.At == app.StepRecovery {
			// The network is made: what was typed is used up.
			s.pass, s.again = "", ""
		}
		s.page = s.build(n)
		s.page.show(st, n, nil)
		if pages == nil {
			return
		}
		pages.Show(s.page.node, from, u)
		if u != nil {
			u.FocusFirstLaidOut(s.page.first)
		}
	}
	t.sync(t.st, nil)
	pages = widget.NewPages(s.page.node)
	pages.InTurn, pages.GlideHeight = true, true
	col := widget.Column(title, marksIn, pages)
	col.Cross = widget.CrossStretch
	return col
}

// stepsPad is the room round the step indicator, between the title and the page.
var stepsPad = theme.Insets("kakel.network.steps.pad", geom.Insets{Top: 14, Bottom: 14})

// What folds in on a page takes its room with it: stepOver over what stands
// under other things, stepBelow under what stands over them, and stepUnder under
// the field it is about.
var (
	stepOver  = theme.Insets("kakel.network.step.over", geom.Insets{Top: 16})
	stepBelow = theme.Insets("kakel.network.step.below", geom.Insets{Bottom: 16})
	stepUnder = theme.Insets("kakel.network.step.field", geom.Insets{Top: 8})
)

// stepOrder is where the step id stands among all the steps.
func stepOrder(id string) int {
	return slices.Index([]string{app.StepName, app.StepHub, app.StepRouter, app.StepAddress, app.StepPassphrase,
		app.StepShare, app.StepRecovery, app.StepReady}, id)
}

// stepsTitle is the title over the steps.
func stepsTitle(n app.NetworkState) string {
	switch {
	case n.Steps.Away:
		return "Set up away from home"
	case n.Steps.At != app.StepReady:
		return "Create a network"
	case n.Hub != nil && (!n.Hub.Runs || n.Hub.Blocked):
		return netTitle(n) + " is created"
	}
	return netTitle(n) + " is ready"
}

// build makes the page of the step the state is at.
func (s *networkSteps) build(n app.NetworkState) stepPage {
	switch s.at {
	case app.StepHub:
		return s.hubPage()
	case app.StepRouter:
		return s.routerPage()
	case app.StepAddress:
		return s.addressPage()
	case app.StepPassphrase:
		return s.passPage()
	case app.StepShare:
		return s.sharePage()
	case app.StepRecovery:
		return s.recoveryPage()
	case app.StepReady:
		return s.readyPage()
	}
	return s.namePage()
}

// changed notes a change of the draft: at once for a choice, and once typing
// rests for what is typed.
func (s *networkSteps) changed(typed bool, u *gunim.UI) {
	if s.unnote != nil {
		s.unnote()
		s.unnote = nil
	}
	if u == nil {
		return
	}
	note := func(u *gunim.UI) { s.t.send(app.NetworkStepsNote{Draft: s.sent()}, u) }
	if !typed {
		note(u)
		return
	}
	s.unnote = u.After(noteAfter, func(u *gunim.UI) {
		s.unnote = nil
		if s.t.steps == s && s.t.st.Steps != nil {
			note(u)
		}
	})
}

// sent is the draft to hand over.
func (s *networkSteps) sent() app.NetDraft {
	d := s.draft
	d.Unshared = slices.Clone(d.Unshared)
	return d
}

// go1 goes on from a step, back, or past the router.
func (s *networkSteps) go1(back, skip bool) gunim.Intent {
	if s.unnote != nil {
		s.unnote()
		s.unnote = nil
	}
	return app.NetworkStepsGo{Draft: s.sent(), Back: back, Skip: skip}
}

// stepNav are a step's buttons, and the line over them that says what is wrong,
// or what is being done.
type stepNav struct {
	node       gunim.Node
	note       *formNote
	back, next *widget.Button
	others     []*widget.Button
	row        gunim.Node
}

// nav are the buttons of a step: Back, unless it is the first, Next, and others.
func (s *networkSteps) nav(first bool, others ...*widget.Button) *stepNav {
	v := &stepNav{note: newFormNote(), back: widget.NewButton("Back"), next: widget.NewButton("Next"), others: others}
	v.back.Icon = icon.ArrowLeft
	v.back.OnClick = func(*gunim.UI) gunim.Intent { return s.go1(true, false) }
	v.next.Kind, v.next.Icon = widget.ButtonPrimary, icon.ArrowRight
	v.next.OnClick = func(*gunim.UI) gunim.Intent { return s.go1(false, false) }
	var row []gunim.Node
	if !first {
		row = append(row, v.back)
	}
	row = append(row, v.next)
	for _, b := range others {
		row = append(row, b)
	}
	v.note.fold = widget.NewFold(under(v.note.says, stepBelow), false)
	v.row = wrapButtons(row...)
	v.node = folded(v.note.fold, v.row)
	return v
}

// wrapButtons is a row of buttons that goes on under itself where the page is too
// narrow.
func wrapButtons(bs ...gunim.Node) gunim.Node {
	w := widget.NewWrap(bs...)
	w.Gap = settingsButtons
	return w
}

// enter has Enter in the field f do what the button next does.
func (v *stepNav) enter(fs ...*widget.TextField) {
	for _, f := range fs {
		f.Keys = enterKeys(func(u *gunim.UI) {
			if !v.next.Disabled {
				u.Send(v.next, v.next.OnClick(u))
			}
		})
	}
}

// show shows how the buttons stand: why says what is missing before Next, ""
// when nothing is.
func (v *stepNav) show(why string, n app.NetworkState, u *gunim.UI) {
	v.note.show("create", n, u)
	v.back.Disabled, v.back.Why = n.Busy != "", n.Busy
	for _, b := range v.others {
		b.Disabled, b.Why = n.Busy != "", n.Busy
	}
	if n.Busy != "" {
		why = n.Busy
	}
	v.next.Disabled, v.next.Why = why != "", why
	if u != nil {
		u.Invalidate()
	}
}

// stepAsk is what a page asks, in bold.
func stepAsk(s string) *widget.Label {
	l := widget.NewLabel(s)
	l.Face = widget.BoldFont
	return l
}

// stepPart is a question, what it means, and then its body, close together.
func stepPart(ask, means string, body ...gunim.Node) gunim.Node {
	col := widget.Column(append([]gunim.Node{stepHead(ask, means)}, body...)...)
	col.Cross, col.Gap = widget.CrossStretch, settingsHeading
	return col
}

// stepHead is a question and what it means.
func stepHead(ask, means string) gunim.Node {
	head := widget.Column(stepAsk(ask), faintLabel(means))
	head.Cross, head.Gap = widget.CrossStretch, settingsDetail
	return head
}

// typeIn is a field for a part of the draft.
func (s *networkSteps) typeIn(placeholder string, to *string, then func(u *gunim.UI)) *widget.TextField {
	f := ntField(placeholder)
	f.SetText(*to, nil)
	f.OnChange = func(text string, u *gunim.UI) gunim.Intent {
		*to = text
		s.changed(true, u)
		then(u)
		return nil
	}
	return f
}

// tick is a choice of the draft.
func (s *networkSteps) tick(label string, to *bool) *widget.Checkbox {
	c := widget.NewCheckbox(label)
	c.SetChecked(*to, nil)
	c.OnChange = func(on bool, u *gunim.UI) gunim.Intent {
		*to = on
		s.changed(false, u)
		return nil
	}
	return c
}

// stepCard is rows on a card.
func stepCard(rows ...gunim.Node) gunim.Node {
	col := widget.Column(rows...)
	col.Cross, col.Gap = widget.CrossStretch, settingsRows
	card := widget.NewCard(col)
	card.Padding = settingsTablePad
	return card
}

// copyValue copies what says gives, named by what it is.
func (s *networkSteps) copyValue(what string, says func() string) *widget.Button {
	b := widget.NewButton("Copy")
	b.Icon, b.Small, b.Tooltip = icon.Copy, true, "Copy "+what
	b.OnClick = func(u *gunim.UI) gunim.Intent {
		u.SetClipboard(says())
		s.t.w.toast(widget.Toast{Title: "Copied " + says(), Kind: widget.ToastSuccess}, u)
		return nil
	}
	return b
}

// namePage asks what the network is called.
func (s *networkSteps) namePage() stepPage {
	cancel := widget.NewButton("Cancel")
	cancel.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkStepsClose{} }
	v := s.nav(true, cancel)
	p := stepPage{}
	again := func(u *gunim.UI) { p.show(s.st, s.t.st, u) }
	name := s.typeIn("Name, as Home", &s.draft.Name, again)
	name.Select(0, len(s.draft.Name))
	v.enter(name)
	p.first = name
	p.node = ntColumn(stepPart("Name of the network", "Only your own computers see it.", name), v.node)
	p.show = func(_ *app.NetSteps, n app.NetworkState, u *gunim.UI) {
		why := ""
		if strings.TrimSpace(s.draft.Name) == "" {
			why = "Give it a name, as Home."
		}
		v.show(why, n, u)
	}
	return p
}

// stepHubs are where the computers may meet, in the order they are shown.
var stepHubs = []string{app.HubThis, app.HubElse, app.HubLater}

// hubPage asks where the computers meet.
func (s *networkSteps) hubPage() stepPage {
	v := s.nav(false)
	p := stepPage{}
	again := func(u *gunim.UI) { p.show(s.st, s.t.st, u) }
	where := widget.NewRadioGroup(
		widget.RadioItem{Label: "This computer", Icon: icon.Monitor, Detail: "kakel runs the hub here, also while its window is closed."},
		widget.RadioItem{Label: "Another computer of mine", Icon: icon.Server,
			Detail: "One without a screen, or one you are not at: a home server, a small box, or a server you rent."},
		widget.RadioItem{Label: "Later", Icon: icon.Clock, Detail: "Until then your computers reach each other at home only, while this one is on."})
	where.SetSelected(max(0, slices.Index(stepHubs, s.draft.Hub)), nil)
	where.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		s.draft.Hub = stepHubs[i]
		s.changed(false, u)
		again(u)
		return nil
	}

	// This computer.
	laptop := newPhoneLineIn(stepBelow)
	signIn := s.tick("Start kakel when I sign in", &s.draft.SignIn)
	awake := s.tick("Keep this computer awake", &s.draft.Awake)
	here := widget.NewFold(folded(laptop.fold, ntColumn(signIn, awake)), s.draft.Hub == app.HubThis)

	// Another one.
	place := widget.NewSegmented("At home", "Somewhere else")
	if s.draft.Away {
		place.SetSelected(1, nil)
	}
	place.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		s.draft.Away = i == 1
		s.changed(false, u)
		again(u)
		return nil
	}
	atHome := widget.NewFold(under(faintLabel("At home, your router must let the others in to it. A later step shows how."), stepUnder), !s.draft.Away)
	host := s.typeIn("Name, as home.example.com", &s.draft.ElseHost, again)
	leads := newPhoneLineIn(stepUnder)
	run := ntMono("")
	run.Fades = true
	copyRun := s.copyValue("the command", func() string { return run.Text })
	runRow := widget.Row(run, copyRun).Grow(run, 1)
	runRow.Cross, runRow.Gap = widget.CrossCenter, settingsControl
	noName := widget.NewFold(under(faintLabel("Type its name or address above, and the command gets -hub-name with it. "+
		"Without it, your other computers find the hub only while they are at the same place as it."), stepUnder), true)
	line := s.typeIn("The line, kakelhub1.…", &s.draft.Line, again)
	relayAt := s.typeIn("The hub's address, as home.example.com:7443", &s.draft.Relay, again)
	print := s.typeIn("Fingerprint the hub printed, SHA256:…", &s.draft.Print, again)
	claim := s.typeIn("Claim token the hub printed", &s.draft.Claim, again)
	older := widget.NewSection("My hub there is an older kakel -relay", ntColumn(
		faintLabel("If it prints a claim line, paste that above. If not, type what it printed here."), relayAt, print, claim),
		s.draft.Relay != "")
	v.enter(host, line, relayAt, print, claim)
	placed := widget.Row(place)
	elsewhere := widget.NewFold(ntColumn(
		stepPart("Where is that computer?", "Your other computers must be able to reach it from where they are.", folded(placed, atHome)),
		stepPart("Its name on the internet", "Type an address if it has no name.", folded(host, leads.fold)),
		stepPart("Run this on it", "Install kakel there first. The command starts the hub, and starts it again after a restart.", folded(stepCard(runRow), noName)),
		stepPart("Paste the line it prints", "It starts with kakelhub1. and shows that the hub is yours.", line),
		older), s.draft.Hub == app.HubElse)

	p.first = where
	p.node = ntColumn(stepPart("Where do your computers meet?",
		"One computer is the hub: the others find each other through it. Pick one that stays on.", where),
		foldsAt(here, elsewhere), v.node)
	p.show = func(st *app.NetSteps, n app.NetworkState, u *gunim.UI) {
		d := s.draft
		here.SetOpen(d.Hub == app.HubThis, u)
		elsewhere.SetOpen(d.Hub == app.HubElse, u)
		atHome.SetOpen(!d.Away, u)
		if st.Laptop {
			laptop.show(app.NetPhoneLine{Text: "This is a laptop, and makes a poor hub: when you take it with you, the others lose each other.", Tone: "unsure"}, u)
		}
		signedIn, sleeps := "this computer", "the computer may go to sleep"
		if st.Windows {
			signedIn, sleeps = "Windows", "Windows puts the computer to sleep"
		}
		signIn.Detail = "The hub runs while you are signed in to " + signedIn + ". After a restart, sign in once."
		signIn.Disabled = !st.Installed
		signIn.SetChecked(d.SignIn && st.Installed, u)
		if !st.Installed {
			signIn.Detail = "Only an installed kakel can: choose Install kakel… in Settings › General. Until then, start kakel yourself after a restart."
			signIn.Why = "kakel isn't installed on this computer."
		}
		awake.Detail = "While it is on mains power. Without it, " + sleeps + " when nobody uses it, and nobody can reach it."
		leads.show(stepName(st, d.ElseHost), u)
		run.Text = hubCommand(st.HubPort, d.ElseHost)
		noName.SetOpen(app.HomeHost(d.ElseHost) == "", u)
		why := ""
		if d.Hub == app.HubElse {
			switch {
			case d.ElseHost != "" && !app.HomeName(d.ElseHost):
				why = "The name on the internet isn't whole. It looks like home.example.com."
			case strings.TrimSpace(d.Line) == "" && strings.TrimSpace(d.Relay) == "":
				why = "Run the command on that computer, and paste the line it prints."
			}
		}
		v.show(why, n, u)
	}
	return p
}

// stepName is where the name host leads, once that is known.
func stepName(st *app.NetSteps, host string) app.NetPhoneLine {
	if st.NameOf != strings.TrimSpace(host) {
		return app.NetPhoneLine{}
	}
	return st.Name
}

// hubCommand is what starts a hub on another computer, reached at host.
func hubCommand(port int, host string) string {
	s := "kakel -serve -hub " + strconv.Itoa(port)
	if host = app.HomeHost(host); host != "" {
		s += " -hub-name " + host
	}
	return s + " -install"
}

// routerPage asks for the address the router shows, and says what to add there.
func (s *networkSteps) routerPage() stepPage {
	away := s.st.Away
	skip := widget.NewButton("Skip")
	skip.OnClick = func(*gunim.UI) gunim.Intent { return s.go1(false, true) }
	if away {
		skip = widget.NewButton("Cancel")
		skip.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkStepsClose{} }
	}
	v := s.nav(away, skip)
	p := stepPage{}
	again := func(u *gunim.UI) { p.show(s.st, s.t.st, u) }
	intro := widget.NewLabel("Your other computers reach this one from outside only if your router lets them in. " +
		"You open one port, a numbered door, that leads to this computer. You need the router's password.")
	if !s.st.ToThis {
		intro.Text = "Your other computers reach the hub from outside only if your router lets them in. " +
			"You open one port, a numbered door, that leads to the hub's computer. You need the router's password."
	}
	open := widget.NewButton("Open the router's page")
	open.Icon = icon.ExternalLink
	open.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkRouterOpen{} }
	wan := s.typeIn("Address, as 192.0.2.44", &s.draft.WAN, again)
	v.enter(wan)
	says := newPhoneLineIn(stepUnder)
	// A hub elsewhere has its name already: it says which address to look for,
	// and one click says that the router shows it.
	leads := newPhoneLineIn(stepBelow)
	same := widget.NewButton("")
	same.Icon = icon.Check
	same.OnClick = func(u *gunim.UI) gunim.Intent {
		wan.SetText(s.st.NameAt, u)
		return wan.OnChange(s.st.NameAt, u)
	}
	sameRow := widget.NewFold(under(buttons(same), stepBelow), false)
	waysBack := rich("Go ", "Back", " and put the hub in another place of yours, or on a server you rent.")
	if away {
		waysBack = rich("Put the hub ", "in another place of yours", ", or on a server you rent: under Every hub, in order, on the Network page, choose Add a hub….")
	}
	ways := widget.NewFold(stepPart("What you can do", "Do one of these. Until then, your computers reach each other at home only.", numbered(
		rich("Ask your provider for ", "a public IPv4 address", " of your own. Some give one for free."), waysBack)), false)

	// What to type on the router's page.
	var values []*widget.Label
	var cells []gunim.Node
	thisOne := widget.NewFold(faintLabel("(this one)"), s.st.ToThis)
	for _, what := range []string{"Protocol", "Port from outside", "To computer", "To port"} {
		says := ntMono("")
		says.Fades = true
		values = append(values, says)
		var cell gunim.Node = says
		if what == "To computer" {
			cell = wrapButtons(says, thisOne)
		}
		cells = append(cells, faintName(what), middle(cell), s.copyValue(strings.ToLower(what[:1])+what[1:], func() string { return says.Text }))
	}
	grid := widget.NewGrid([]widget.Track{widget.Auto(), widget.Fr(1), widget.Auto()}, cells...)
	grid.ColumnGap, grid.RowGap = settingsControl, settingsButtons
	whom := "this computer"
	if !s.st.ToThis {
		whom = "the hub's computer"
	}
	forward := widget.NewFold(ntColumn(
		stepPart("2. Add a port forward", "It may be called port forwarding, NAT or virtual server.", stepCard(grid)),
		widget.NewSection("What is a port forward?", faintLabel(
			"Your router lets your computers out to the internet, but lets nobody in. "+
				"A port forward opens one numbered door, and leads it to one computer. "+
				"Only kakel listens behind this one, and it answers nobody but your own computers and phones. "+
				"Also give "+whom+" a fixed address in the router, often called a DHCP reservation, or the door may lead to the wrong computer one day."), false)), true)

	// The hub elsewhere has its name, and keeps it when this is skipped.
	named := !away && s.st.HubHost != ""
	means := "Look for WAN, Internet or Status on the router's page. It tells whether this can work at all."
	if named {
		means = "Look for WAN, Internet or Status on the router's page. This is only a check that a port forward can work: your computers use " + s.st.HubHost + "."
	}
	parts := []gunim.Node{intro, buttons(open),
		stepPart("1. The address your router shows for the internet", means, folded(leads.fold, sameRow, wan, says.fold)),
		foldsAt(ways, forward), v.node}
	switch {
	case named:
		parts = append(parts, faintLabel("Skip this if your router leads the port to the hub already, or to do it later. "+
			"Your computers look for the hub at "+s.st.HubHost+", and reach it from outside once the port is forwarded."))
	case !away:
		parts = append(parts, faintLabel("Skip this to use the network at home only. You can do it later."))
	}
	p.first = wan
	p.node = ntColumn(parts...)
	p.show = func(st *app.NetSteps, n app.NetworkState, u *gunim.UI) {
		open.Disabled = st.Router == ""
		open.Why = "kakel doesn't know your router's address. It is often printed on the router."
		open.Tooltip = "http://" + st.Router
		got := app.JudgeWAN(s.draft.WAN, st.Router, st.Here)
		says.show(got.Says, u)
		if named {
			leads.show(stepName(st, st.HubHost), u)
			if st.NameAt != "" {
				same.Label = "My router shows " + st.NameAt
			}
			sameRow.SetOpen(st.NameAt != "" && st.NameOf == st.HubHost, u)
		}
		ways.SetOpen(got.Dead(), u)
		forward.SetOpen(!got.Dead(), u)
		port := strconv.Itoa(st.Port)
		to := st.To
		if to == "" {
			to = "the hub's address at home"
		}
		for i, text := range []string{"UDP", port, to, port} {
			values[i].Text = text
		}
		why := ""
		if !got.Goes() {
			why = "Type the address your router shows for the internet."
			if !away {
				why += " Or choose Skip."
			}
		}
		v.show(why, n, u)
	}
	return p
}

// faintName is the name of a value, beside it.
func faintName(s string) gunim.Node {
	row := widget.Row(faintLabel(s))
	row.Cross = widget.CrossCenter
	return row
}

// middle stands n in the middle of its cell's height.
func middle(n gunim.Node) gunim.Node {
	row := widget.Row(n).Grow(n, 1)
	row.Cross = widget.CrossCenter
	return row
}

// addressPage asks for the home's name on the internet.
func (s *networkSteps) addressPage() stepPage {
	var others []*widget.Button
	if s.st.Away {
		cancel := widget.NewButton("Cancel")
		cancel.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkStepsClose{} }
		others = append(others, cancel)
	}
	v := s.nav(false, others...)
	if s.st.Away {
		v.next.Label, v.next.Icon = "Save", icon.Check
	}
	p := stepPage{}
	again := func(u *gunim.UI) { p.show(s.st, s.t.st, u) }
	wan := app.JudgeWAN(s.draft.WAN, s.st.Router, s.st.Here)
	// Only an address others can come in by stands in for a name.
	can := wan.Kind == app.WANPublic || wan.Kind == app.WANIPv6
	if !can {
		s.draft.NoName = false
	}
	host := s.typeIn("Name, as home.example.com", &s.draft.Host, again)
	v.enter(host)
	leads := newPhoneLineIn(stepUnder)
	guide := widget.NewLink("How to get a name")
	guide.Icon = icon.ExternalLink
	guide.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkNameGuide{} }
	none := s.tick("", &s.draft.NoName)
	change := none.OnChange
	none.OnChange = func(on bool, u *gunim.UI) gunim.Intent {
		in := change(on, u)
		again(u)
		return in
	}
	if can {
		none.Label = "I have no name, use the address " + wan.Addr.String()
	}
	costs := newPhoneLineIn(stepOver)
	noneIn := widget.NewFold(folded(none, costs.fold), can)
	outer := widget.NewFold(faintLabel("With no name, type the address that the outer router shows for the internet."), wan.Kind == app.WANPrivate)
	p.first = host
	if s.draft.NoName {
		p.first = none
	}
	p.node = ntColumn(stepPart("Your home's name on the internet",
		"Your provider may change your home's address at any time. A name that follows it is often called DDNS, and most routers can give you one, free.",
		folded(host, leads.fold)), widget.Row(guide), foldsAt(noneIn, outer), v.node)
	p.show = func(st *app.NetSteps, n app.NetworkState, u *gunim.UI) {
		d := s.draft
		host.Disabled, host.Why = d.NoName, "The address is used, with no name."
		said := stepName(st, d.Host)
		if d.NoName {
			said = app.NetPhoneLine{}
		}
		leads.show(said, u)
		cost := app.NetPhoneLine{}
		if d.NoName {
			cost = app.NetPhoneLine{Text: "When your provider changes the address, computers elsewhere can't find home, and you may have to visit them. You can give a name later.", Tone: "unsure"}
		}
		costs.show(cost, u)
		why := ""
		if !d.NoName && !app.HomeName(d.Host) {
			why = "Type your home's name on the internet. It looks like home.example.com."
		}
		v.show(why, n, u)
	}
	return p
}

// passPage asks for the passphrase of the secrets, when there are none.
func (s *networkSteps) passPage() stepPage {
	v := s.nav(false)
	p := stepPage{}
	part := newPassPart(&s.pass, &s.again, s.st.Locked, func(u *gunim.UI) { p.show(s.st, s.t.st, u) })
	v.enter(part.one, part.two)
	p.first = part.one
	if s.st.Locked {
		p.first = v.next
	}
	p.node = ntColumn(part.node, v.node)
	p.show = func(st *app.NetSteps, n app.NetworkState, u *gunim.UI) { v.show(part.show(st.Locked, u), n, u) }
	return p
}

// sharePage asks what this computer shares, and makes the network.
func (s *networkSteps) sharePage() stepPage {
	v := s.nav(false)
	v.next.Label, v.next.Icon = "Create", nil
	v.next.OnClick = func(*gunim.UI) gunim.Intent {
		return app.NetworkStepsCreate{Draft: s.sent(), Passphrase: s.pass}
	}
	part := newSharePart(s.st.Machines, &s.draft.Use, &s.draft.Unshared, func(u *gunim.UI) { s.changed(false, u) })
	another := widget.NewButton("Use another port")
	another.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkStepsPort{} }
	taken := widget.NewFold(under(buttons(another), stepBelow), false)
	v.node = folded(v.note.fold, taken, v.row)
	later := "You can change all of this later."
	if s.st.Windows && s.draft.Hub != app.HubElse {
		later += " When the hub starts, Windows may ask whether kakel may use the network: choose Allow."
	}
	p := stepPage{first: part.use}
	if s.st.Everything {
		p.first = v.next
	}
	p.node = ntColumn(part.node, faintLabel(later), v.node)
	p.show = func(st *app.NetSteps, n app.NetworkState, u *gunim.UI) {
		part.show(st.Everything, u)
		taken.SetOpen(st.PortTaken, u)
		v.show("", n, u)
	}
	return p
}

// everythingOn is what is said of sharing while Everything is on.
const everythingOn = "Everything is on already, so your network's computers can use this one. Turn it off in the Sharing pane."

// recoveryPage is the recovery sheet. There is no Back: the network is made.
func (s *networkSteps) recoveryPage() stepPage {
	v := s.nav(true)
	onPaper := false
	p := stepPage{}
	panel := newSheetPanel(s.t.w, func(on bool, u *gunim.UI) {
		onPaper = on
		p.show(s.st, s.t.st, u)
	})
	v.next.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkCodeSaved{} }
	p.first = panel.node
	p.node = ntColumn(stepPart("Your recovery sheet",
		"Your way back in if every laptop and desktop of yours is lost. Keep it on paper, away from your computers.", panel.node), v.node)
	p.show = func(_ *app.NetSteps, n app.NetworkState, u *gunim.UI) {
		panel.show(n.Sheet, u)
		why := ""
		if !onPaper {
			why = "Print it or write it down first, and say so."
		}
		v.show(why, n, u)
	}
	return p
}

// readyPage says that the network is made, how it stands, and what is next.
func (s *networkSteps) readyPage() stepPage {
	state := newStateLine()
	standing := newHubStanding(false)
	add := widget.NewButton("Add a computer…")
	add.Kind, add.Icon = widget.ButtonPrimary, icon.UserPlus
	add.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkInvite{Role: "admin"} }
	phone := widget.NewButton("Add a phone…")
	phone.Icon = icon.Smartphone
	phone.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkPhoneAdd{} }
	done := widget.NewButton("Close")
	done.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkStepsClose{} }
	note := newFormNote()
	waits := newPhoneLineIn(stepBelow)
	p := stepPage{first: add}
	note.fold = widget.NewFold(under(note.says, stepBelow), false)
	p.node = ntColumn(folded(state.node, standing.node), widget.NewLabel("Now add your other computers. You can add your phone too."),
		folded(waits.fold, note.fold, wrapButtons(add, phone, done)))
	p.show = func(_ *app.NetSteps, n app.NetworkState, u *gunim.UI) {
		showStanding(state, n)
		standing.show(n, u)
		note.show("create", n, u)
		waits.show(shareWaitsLine(n.ShareWaits), u)
		for _, b := range []*widget.Button{add, phone, done} {
			b.Disabled, b.Why = n.Busy != "", n.Busy
		}
	}
	return p
}

// shareWaitsLine says which machines aren't shared yet, and what they wait for.
func shareWaitsLine(waits []app.NetStepMachine) app.NetPhoneLine {
	if len(waits) == 0 {
		return app.NetPhoneLine{}
	}
	var names []string
	for _, w := range waits {
		names = append(names, w.Name)
	}
	s := names[0] + " isn't shared with your other computers yet, as you use it now. kakel shares it by itself once you disconnect it and close what is open on it."
	if last := len(names) - 1; last > 0 {
		s = strings.Join(names[:last], ", ") + " and " + names[last] + " aren't shared with your other computers yet, as you use them now. " +
			"kakel shares each by itself once you disconnect it and close what is open on it."
	}
	return app.NetPhoneLine{Text: s, Tone: "unsure"}
}

// How the hub this computer runs stands for those outside home.
const (
	hubOff     = "off"
	hubBlocked = "blocked"
	hubHome    = "home"
	hubNobody  = "nobody"
	hubReached = "reached"
	// hubSix is reached over IPv6 only, which says nothing of the port forward.
	hubSix = "reached over IPv6"
)

// hubStands is how h stands.
func hubStands(h *app.NetHubHere) string {
	switch {
	case !h.Runs:
		return hubOff
	case h.Blocked:
		return hubBlocked
	case h.Away:
		return hubReached
	case h.Away6:
		return hubSix
	case !h.Named:
		return hubHome
	}
	return hubNobody
}

// showStanding shows on l how n stands: by its hub, when this computer runs the
// one there is, or that one told of somebody from outside, and by its relays and
// hubs else.
func showStanding(l *stateLine, n app.NetworkState) {
	if n.Hub == nil && len(n.Relays) == 1 {
		// The hub runs on another computer, and tells who came in there.
		if rl := n.Relays[0]; rl.Reached && rl.Hub == app.NetHubIn && (rl.Away || rl.Away6) {
			n.Hub = &app.NetHubHere{Runs: true, Named: true, Away: rl.Away, Away6: rl.Away6, AwayBy: rl.AwayBy, AwayAt: rl.AwayAt}
		}
	}
	if e := n.HubElse; n.Hub == nil && e != nil && !e.Reached && len(n.Relays) <= 1 {
		// Named, as the hub section says it, with the way on right under it.
		l.show(e.Name+" is the hub, and can't be reached now", look.Faint, false)
		return
	}
	if n.Hub == nil || len(n.Relays) > 1 {
		words, on := relaysWords(n.Relays)
		ink := look.Faint
		if on {
			ink = widget.ToastSuccessInk
		}
		l.show(words, ink, on)
		return
	}
	switch hubStands(n.Hub) {
	case hubOff:
		l.show("The hub is off", look.Faint, false)
	case hubBlocked:
		l.show("The hub runs, but Windows keeps the others out", widget.FieldErrorInk, false)
	case hubReached:
		l.show(reachedWords(n.Hub, time.Now()), widget.ToastSuccessInk, true)
	case hubSix:
		l.show(reachedWords(n.Hub, time.Now()), widget.ToastWarningInk, false)
	case hubHome:
		l.show("Works at home only", look.Faint, false)
	default:
		l.show("Nobody has come in from outside yet", widget.ToastWarningInk, false)
	}
}

// reachedWords says who came in from outside last, and when.
func reachedWords(h *app.NetHubHere, now time.Time) string {
	s := "Reached from outside"
	if hubStands(h) == hubSix {
		s += " over IPv6 only"
	}
	if h.AwayAt.IsZero() {
		return s
	}
	at := h.AwayAt.Local()
	day := at.Format("2 January 2006")
	switch now.Local().Format(time.DateOnly) {
	case at.Format(time.DateOnly):
		day = "today"
	case at.AddDate(0, 0, 1).Format(time.DateOnly):
		day = "yesterday"
	}
	if h.AwayBy == "" {
		return s + ", " + day + " at " + at.Format("15:04")
	}
	return s + ": " + h.AwayBy + ", " + day + " at " + at.Format("15:04")
}

// hubStanding is what there is to do about how the hub stands for those outside
// home: let them in through Windows' firewall, try it, or change how home is
// found.
type hubStanding struct {
	node gunim.Node
	// blocked, doubts, try and home fold in under each other, and change is
	// there for as long as home has a name.
	blocked, doubts, try, home, change *widget.Fold
	// why is what the firewall does, doubt what may be wrong with how home is
	// found, and means what is known of the port forward.
	why, doubt *phoneLine
	means      *widget.Label
	setUp, fix *widget.Button
	full       bool
	// port and to are what to check on the router.
	port, to *widget.RichText
}

// newHubStanding is it, full on the Network page, with what to check and the way
// to the router's steps, and short on the last page of the steps.
func newHubStanding(full bool) *hubStanding {
	h := &hubStanding{full: full, why: newPhoneLineIn(stepBelow), doubt: newPhoneLine(), means: faintLabel(""), port: rich(""), to: rich("")}
	h.means.Fades = true
	open := widget.NewButton("Open Windows settings")
	open.Icon = icon.ExternalLink
	open.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkFirewallOpen{} }
	away := func(*gunim.UI) gunim.Intent { return app.NetworkStepsOpen{Away: true} }
	h.setUp = widget.NewButton("Set up away from home…")
	h.setUp.Icon, h.setUp.OnClick = icon.Router, away
	h.fix = widget.NewButton("Change router and address…")
	h.fix.Icon, h.fix.OnClick = icon.Router, away
	h.blocked = widget.NewFold(under(folded(h.why.fold, buttons(open)), stepOver), false)
	h.home = widget.NewFold(under(buttons(h.setUp), stepOver), false)
	h.change = widget.NewFold(under(buttons(h.fix), stepOver), false)
	h.doubts = widget.NewFold(under(h.doubt.fold, stepOver), false)
	var try gunim.Node = h.means
	if full {
		try = ntColumn(h.means, widget.NewSection("It didn't work", numbered(h.port, h.to,
			rich("The phone must be on ", "mobile data", ", with its Wi-Fi off."),
			rich("Some networks block UDP, the kind of traffic kakel sends. Try once from another place.")), false))
	}
	h.try = widget.NewFold(under(try, stepOver), false)
	h.node = foldsAt(h.blocked, h.doubts, h.try, h.home, h.change)
	return h
}

// meansOf is what is known of the port forward while nobody came in by it, and
// how to try it.
func (h *hubStanding) meansOf(stands string) string {
	six := stands == hubSix
	s := "kakel can't test the port forward from inside the network the hub is on. "
	if six {
		s = "IPv6 doesn't need the port forward, so kakel doesn't know yet whether the forward works. " +
			"Until it does, computers and phones on networks without IPv6 may not reach the hub. "
	}
	switch {
	case h.full && six:
		return s + "To try it, connect a laptop of your network from a place without IPv6, and open kakel there."
	case h.full:
		return s + "To try it, turn on your phone's hotspot, connect a laptop of your network to it, and open kakel there."
	case six:
		return s + "The line above changes by itself once one of them comes in."
	}
	return s + "Once you have added a laptop, connect it to your phone's hotspot and open kakel there. The line above then changes by itself."
}

// show shows what there is to do about n's hub.
func (h *hubStanding) show(n app.NetworkState, u *gunim.UI) {
	stands := ""
	hub := n.Hub
	if hub != nil {
		stands = hubStands(hub)
		if hub.Blocked {
			h.why.show(app.NetPhoneLine{Text: strings.Join(hub.Firewall, "\n"), Tone: "bad"}, u)
		}
		h.doubt.show(hub.Doubt, u)
		port := strconv.Itoa(hub.Port)
		h.port.Spans = rich("Check the router: the forward is for ", "UDP", ", not TCP, and both ports are ", port, ".").Spans
		h.to.Spans = rich("It must lead to ", hub.At, ", this computer's address now.").Spans
		if hub.At == "" {
			h.to.Spans = rich("It must lead to this computer.").Spans
		}
	}
	try := stands == hubNobody || stands == hubSix
	if try {
		h.means.Text = h.meansOf(stands)
	}
	h.blocked.SetOpen(stands == hubBlocked, u)
	h.doubts.SetOpen(hub != nil && hub.Runs && hub.Doubt.Text != "", u)
	h.try.SetOpen(try, u)
	// How home is found can always be changed on the Network page, whatever is
	// known of it.
	h.home.SetOpen(stands == hubHome || h.full && hub != nil && !hub.Named, u)
	h.change.SetOpen(h.full && hub != nil && hub.Named, u)
	for _, b := range []*widget.Button{h.setUp, h.fix} {
		b.Disabled, b.Why = true, ""
		switch {
		case n.Busy != "":
			b.Why = n.Busy
		case !n.Admin:
			b.Why = "Only a laptop or desktop holding the network's admin key changes how home is found."
		case hub != nil && !hub.Runs:
			b.Why = "Turn the hub on first: it tells your other computers how to find home."
		default:
			b.Disabled = false
		}
	}
	if u != nil {
		u.Invalidate()
	}
}
