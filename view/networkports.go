package view

import (
	"slices"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/settings"
)

// Settings › Network shows the ports of the user's kakels: those the
// others offer, each with a switch that turns it on here and a tick for
// whether it opens at start, and those this kakel offers, with a form
// that offers another. Ports grow into their lists as they are offered
// and shrink out as they go; what a port says fades as it changes, and
// its tick and its trouble grow in under it.

// netPorts is the two Ports sections of Settings › Network.
type netPorts struct {
	theirs, mine *widget.List
	// none says no kakel offers a port, and noneMine that this one
	// offers none; each grows in while its list is empty.
	none, noneMine *widget.Fold
	name, addr     *widget.TextField
	offer          *widget.Button
	problem        *widget.Label
	problemFold    *widget.Fold
	// off grows in while this kakel offers ports with Everything off,
	// as nobody reaches them then, with serve, the button that turns
	// Everything on.
	off   *widget.Fold
	serve *widget.Button
	// offers are this kakel's ports as the state says them, for the form
	// to add to and take from.
	offers []netmember.Port
	// ssh offers this computer's SSH, and sshFold folds it away once it is
	// offered; sshNote says why it wasn't.
	ssh     *widget.Button
	sshFold *widget.Fold
	sshNote *formNote
}

func newNetPorts() *netPorts {
	n := &netPorts{theirs: widget.NewList(), mine: widget.NewList(),
		none:     widget.NewFold(faintLabel("None of your other computers shares a program."), true),
		noneMine: widget.NewFold(faintLabel("This computer shares no program yet."), true),
		name:     ntField("Name, as T3 Code"), addr: ntField("Address, as 127.0.0.1:3773, or socks"),
		problem: widget.NewLabel("")}
	n.problem.Fades, n.problem.Color = true, widget.FieldErrorInk
	n.problemFold = widget.NewFold(n.problem, false)
	n.offer = widget.NewButton("Share")
	n.offer.Icon = icon.Plus
	n.offer.OnClick = func(u *gunim.UI) gunim.Intent { return n.add(u) }
	offHead := widget.NewLabel(settings.EverythingName + " is off")
	offHead.Face, offHead.Color = widget.BoldFont, widget.ToastWarningInk
	offSays := widget.NewLabel("Your other computers and your phones can't open these until " + settings.EverythingName +
		" is on here: they come in through it.")
	n.serve = widget.NewButton("Turn " + settings.EverythingName + " on")
	n.serve.Icon = icon.Power
	n.serve.OnClick = func(*gunim.UI) gunim.Intent { return app.TurnShare{ID: settings.EverythingID, On: true} }
	n.off = widget.NewFold(ntColumn(offHead, offSays, buttons(n.serve)), false)
	n.ssh = widget.NewButton("Share this computer's SSH")
	n.ssh.Icon = icon.SquareTerminal
	n.ssh.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkOfferSSH{} }
	n.sshNote = newFormNote()
	ssh := widget.Column(buttons(n.ssh),
		faintLabel("Other computers of yours can then use SSH to get into this one, and so can your phones if you add it under What your phones can open. They still sign in."),
		n.sshNote.fold)
	ssh.Cross, ssh.Gap, ssh.PartGaps = widget.CrossStretch, settingsDetail, true
	n.sshFold = widget.NewFold(ssh, true)
	return n
}

// sections are the two sections, for the member page.
func (n *netPorts) sections() []gunim.Node {
	form := widget.Row(n.name, n.addr, n.offer).Grow(n.name, 1).Grow(n.addr, 1)
	form.Cross, form.Gap = widget.CrossCenter, settingsButtons
	return []gunim.Node{
		section("Programs on your other computers", "A program turned on here opens on this computer as if it ran here, at 127.0.0.1.", n.none, n.theirs),
		section("Programs this computer shares", "A program that runs here, as a web page, for your other computers to open. For your phones, add it under What your phones can open too.",
			n.noneMine, n.mine, n.off, form, n.problemFold, n.sshFold),
	}
}

// add offers the port the form names, with the others this kakel
// offers, or says what is wrong with it.
func (n *netPorts) add(u *gunim.UI) gunim.Intent {
	p, err := netmember.ParseOffer(strings.TrimSpace(n.name.Text()) + "=" + strings.TrimSpace(n.addr.Text()))
	if err == nil {
		err = netmember.CheckPorts(append(slices.Clone(n.offers), p))
	}
	if err != nil {
		msg := err.Error()
		n.problem.Text = strings.ToUpper(msg[:1]) + msg[1:] + "."
		n.problemFold.SetOpen(true, u)
		u.Invalidate()
		return app.NetworkOfferRefused{Why: n.problem.Text}
	}
	n.problemFold.SetOpen(false, u)
	n.name.SetText("", u)
	n.addr.SetText("", u)
	return app.NetworkOffer{Ports: append(slices.Clone(n.offers), p)}
}

// show shows the ports in n.
func (n *netPorts) show(st app.NetworkState, u *gunim.UI) {
	n.offers = st.Offers
	n.none.SetOpen(len(st.Ports) == 0, u)
	n.noneMine.SetOpen(len(st.Offers) == 0, u)
	n.off.SetOpen(len(st.Offers) > 0 && !st.Serving, u)
	n.ssh.Disabled, n.ssh.Why = st.OfferSSH.Trying || st.OfferSSH.Done, "Looking for this computer's SSH server…"
	looking := ""
	if st.OfferSSH.Trying {
		looking = n.ssh.Why
	}
	n.sshNote.show(app.NetFormOfferSSH, app.NetworkState{Busy: looking, Problem: st.Problem, Form: st.Form, Problems: st.Problems}, u)
	n.sshFold.SetOpen(!st.OfferSSH.Done, u)
	widget.Sync(n.theirs, u, st.Ports, func(p app.NetPort) widget.Key { return widget.Key(p.Kakel + "\x00" + p.Name) },
		func(p app.NetPort) *portRow { r := newPortRow(); r.show(p, nil); return r },
		func(r *portRow, p app.NetPort, u *gunim.UI) { r.show(p, u) })
	widget.Sync(n.mine, u, st.Offers, func(p netmember.Port) widget.Key { return widget.Key(p.Name) },
		func(p netmember.Port) *offerRow { r := n.newOfferRow(); r.show(p, nil); return r },
		func(r *offerRow, p netmember.Port, u *gunim.UI) { r.show(p, u) })
}

// portRow is a port another kakel offers: a switch named for it and its
// kakel, where it goes there and where it listens here, the tick that
// opens it at start while it is on, and why it didn't open.
type portRow struct {
	held
	on      *widget.Switch
	about   *widget.Label
	atStart *widget.Checkbox
	start   *widget.Fold
	problem *widget.Label
	trouble *widget.Fold
	// stream says why the last connection through it failed, while it
	// is on.
	stream     *widget.Label
	streamFold *widget.Fold
	// port is the port shown, for the controls to name.
	port app.NetPort
}

func newPortRow() *portRow {
	r := &portRow{on: widget.NewSwitch(""), about: faintLabel(""), atStart: widget.NewCheckbox("Open at start"),
		problem: widget.NewLabel("")}
	r.about.Fades, r.about.Size = true, widget.CaptionSize
	r.problem.Fades, r.problem.Color = true, widget.FieldErrorInk
	r.atStart.Detail = "Opens as kakel starts, with no click."
	r.start = widget.NewFold(r.atStart, false)
	r.trouble = widget.NewFold(r.problem, false)
	r.stream = widget.NewLabel("")
	r.stream.Fades, r.stream.Color, r.stream.Size = true, widget.FieldErrorInk, widget.CaptionSize
	r.streamFold = widget.NewFold(r.stream, false)
	r.on.OnChange = func(on bool, _ *gunim.UI) gunim.Intent {
		return app.NetworkPort{Kakel: r.port.Kakel, Name: r.port.Name, On: on}
	}
	r.atStart.OnChange = func(on bool, _ *gunim.UI) gunim.Intent {
		return app.NetworkPortAtStart{Kakel: r.port.Kakel, Name: r.port.Name, AtStart: on}
	}
	col := widget.Column(r.on, r.about, r.start, r.streamFold, r.trouble)
	col.Cross, col.Gap = widget.CrossStretch, settingsDetail
	r.node = col
	return r
}

func (r *portRow) show(p app.NetPort, u *gunim.UI) {
	r.port = p
	r.on.Label = p.Name + " on " + p.KakelName
	r.on.SetChecked(p.On, u)
	here := "here at " + p.Local
	if p.On {
		here = "open here at " + p.Local
	}
	r.about.Text = p.Where + " on " + p.KakelName + " · " + here
	r.atStart.SetChecked(p.AtStart, u)
	r.start.SetOpen(p.On, u)
	if p.Problem != "" {
		// Kept as it folds away, as the stream line's, so the words go
		// with it.
		r.problem.Text = p.Problem
	}
	r.trouble.SetOpen(p.Problem != "", u)
	if p.Stream != "" {
		// Kept as it folds away, so the words go with it.
		r.stream.Text = p.Stream
	}
	r.streamFold.SetOpen(p.On && p.Stream != "", u)
	if u != nil {
		u.Invalidate()
	}
}

// offerRow is a port this kakel offers: its name, where it goes, and a
// button that stops offering it.
type offerRow struct {
	held
	name  *widget.Label
	about *widget.Label
	stop  *widget.Button
	port  netmember.Port
}

func (n *netPorts) newOfferRow() *offerRow {
	r := &offerRow{name: widget.NewLabel(""), about: faintLabel("")}
	r.name.Fades, r.about.Fades = true, true
	r.about.Size = widget.CaptionSize
	r.stop = widget.NewButton("Stop sharing")
	r.stop.OnClick = func(*gunim.UI) gunim.Intent {
		return app.NetworkOffer{Ports: slices.DeleteFunc(slices.Clone(n.offers), func(p netmember.Port) bool { return p.Name == r.port.Name })}
	}
	text := widget.Column(r.name, r.about)
	text.Cross = widget.CrossStretch
	row := widget.Row(widget.NewIcon(icon.Cable, ""), text, r.stop).Grow(text, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	r.node = row
	return r
}

func (r *offerRow) show(p netmember.Port, u *gunim.UI) {
	r.port = p
	r.name.Text = p.Name
	r.about.Text = p.Where()
	r.about.Color = look.Faint
	r.stop.Tooltip = "Stop sharing " + p.Name + " with your other computers"
	if u != nil {
		u.Invalidate()
	}
}
