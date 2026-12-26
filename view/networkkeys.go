package view

import (
	"slices"
	"strings"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/words"
)

// Settings › Network shows the keys kakel puts on the machines shared
// with your kakels (#356): the public keys listed, with a form that
// lists another, and each shared machine, saying whether your keys are
// on it, with a tick for each server kakel that may sign in to it with
// its own key. Keys and machines grow into their lists and shrink out;
// what a machine says fades as it changes, and its ticks grow in once
// there is a server kakel to tick.

// netKeys is the two key sections of Settings › Network.
type netKeys struct {
	keys, machines *widget.List
	none, noMach   *widget.Fold
	line           *widget.TextField
	add            *widget.Button
	again          *widget.Button
	form           *widget.Fold
	servers        []app.NetDevice
	admin          bool
	// adding is the fingerprint of the key Add key sent, "" when none:
	// the field is cleared once that key is listed, and not before.
	adding string
}

func newNetKeys() *netKeys {
	n := &netKeys{keys: widget.NewList(), machines: widget.NewList(),
		none:   widget.NewFold(faintLabel("No other keys. Your laptops and desktops have keys of their own."), true),
		noMach: widget.NewFold(faintLabel("No machine is shared with your computers yet. Share one from its menu in Machines."), true),
		line:   ntField("Paste a public key, as ssh-ed25519 AAAA… you@laptop")}
	n.add = widget.NewButton("Add key")
	n.add.Icon = icon.Plus
	n.add.OnClick = func(u *gunim.UI) gunim.Intent {
		line := strings.TrimSpace(n.line.Text())
		if line == "" {
			return nil
		}
		// The field keeps the line until it is listed, so a bad paste
		// is still there to fix when the toast says what is wrong.
		n.adding = app.KeyPrint(line)
		return app.NetworkAddKey{Line: line}
	}
	n.again = widget.NewButton("Write again")
	n.again.Icon = icon.RefreshCw
	n.again.Tooltip = "Put your keys on every shared machine again now"
	n.again.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkWriteKeys{} }
	form := widget.Row(n.line, n.add).Grow(n.line, 1)
	form.Cross, form.Gap = widget.CrossCenter, settingsButtons
	n.form = widget.NewFold(form, false)
	return n
}

// sections are the two sections, for the member page.
func (n *netKeys) sections() []gunim.Node {
	return []gunim.Node{
		section("Your keys on your servers", "kakel puts your laptops' and desktops' keys on each machine you share, so any of them signs in there with no password. Keys that you list here go there too.",
			n.none, n.keys, n.form),
		section("Shared machines", "Whether your keys are on each. A server of yours signs in to one only where you tick it.",
			n.noMach, n.machines, buttons(n.again)),
	}
}

// show shows the keys in st.
func (n *netKeys) show(st app.NetworkState, u *gunim.UI) {
	k := st.Keys
	n.admin, n.servers = st.Admin, k.Servers
	n.none.SetOpen(len(k.Listed) == 0, u)
	n.noMach.SetOpen(len(k.Machines) == 0, u)
	n.form.SetOpen(st.Admin, u)
	if print := app.KeyPrint(n.line.Text()); print != "" && print == n.adding && slices.ContainsFunc(k.Listed, func(l app.NetListedKey) bool { return l.Fingerprint == print }) {
		// Listed now: the field is done with it.
		n.line.SetText("", u)
		n.adding = ""
	}
	n.again.Disabled = !st.Admin || len(k.Machines) == 0
	n.again.Why = "Only a laptop or desktop holding the network's admin key writes your keys."
	widget.Sync(n.keys, u, k.Listed, func(l app.NetListedKey) widget.Key { return widget.Key(l.Fingerprint) },
		func(l app.NetListedKey) *listedKeyRow { r := n.newListedKeyRow(); r.show(l, nil); return r },
		func(r *listedKeyRow, l app.NetListedKey, u *gunim.UI) { r.show(l, u) })
	widget.Sync(n.machines, u, k.Machines, func(m app.NetKeysMachine) widget.Key { return widget.Key(m.ID) },
		func(m app.NetKeysMachine) *keysMachineRow { r := n.newMachineRow(); r.show(m, nil); return r },
		func(r *keysMachineRow, m app.NetKeysMachine, u *gunim.UI) { r.show(m, u) })
}

// listedKeyRow is one listed key: what it is, its fingerprint, and Remove.
type listedKeyRow struct {
	held
	name, print *widget.Label
	remove      *widget.Button
	key         app.NetListedKey
}

func (n *netKeys) newListedKeyRow() *listedKeyRow {
	r := &listedKeyRow{name: widget.NewLabel(""), print: ntMono("")}
	r.name.Fades, r.print.Fades = true, true
	r.remove = widget.NewButton("Remove")
	r.remove.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkRemoveKey{Fingerprint: r.key.Fingerprint} }
	text := widget.Column(r.name, r.print)
	text.Cross = widget.CrossStretch
	row := widget.Row(widget.NewIcon(icon.KeyRound, ""), text, r.remove).Grow(text, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	r.node = row
	return r
}

func (r *listedKeyRow) show(l app.NetListedKey, u *gunim.UI) {
	r.key = l
	r.name.Text = strings.TrimPrefix(l.Type, "ssh-")
	if l.Comment != "" {
		r.name.Text += " · " + l.Comment
	}
	r.print.Text = l.Fingerprint
	r.remove.Tooltip = "Take this key off your shared machines"
	if u != nil {
		u.Invalidate()
	}
}

// keysMachineRow is one shared machine: its name, whether your keys are
// on it, and a tick for each server kakel.
type keysMachineRow struct {
	held
	n          *netKeys
	name, says *widget.Label
	// signIn asks what putting the keys there needs, in signInIn.
	signIn    *widget.Button
	signInIn  *widget.Fold
	ticks     *widget.List
	ticksFold *widget.Fold
	machine   app.NetKeysMachine
}

func (n *netKeys) newMachineRow() *keysMachineRow {
	r := &keysMachineRow{n: n, name: widget.NewLabel(""), says: widget.NewLabel(""), ticks: widget.NewList()}
	r.name.Fades, r.says.Fades = true, true
	r.name.Face = widget.BoldFont
	r.says.Size = widget.CaptionSize
	r.ticksFold = widget.NewFold(r.ticks, false)
	r.signIn = widget.NewButton("Sign in…")
	r.signIn.Icon, r.signIn.Small = icon.LogIn, true
	r.signIn.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkKeysSignIn{Machine: r.machine.ID} }
	r.signInIn = widget.NewFold(under(buttons(r.signIn), stepUnder), false)
	col := widget.Column(r.name, r.says, r.signInIn, r.ticksFold)
	col.Cross, col.Gap = widget.CrossStretch, settingsDetail
	r.node = col
	return r
}

func (r *keysMachineRow) show(m app.NetKeysMachine, u *gunim.UI) {
	r.machine = m
	r.name.Text = m.Name
	r.says.Text = m.Says
	if !m.When.IsZero() && m.State != "waiting" {
		r.says.Text += " · " + words.Ago(time.Since(m.When))
	}
	// says fades, so its colour fades to the new state's too.
	switch m.State {
	case "written":
		r.says.Color = widget.ToastSuccessInk
	case "failed":
		r.says.Color = widget.FieldErrorInk
	case "asks":
		r.says.Color = widget.ToastWarningInk
	default:
		r.says.Color = look.Faint
	}
	r.signIn.Tooltip = "Connect to " + m.Name + ", which asks what it needs"
	r.signInIn.SetOpen(m.State == "asks", u)
	widget.Sync(r.ticks, u, r.n.servers, func(d app.NetDevice) widget.Key { return widget.Key(d.ID) },
		func(d app.NetDevice) *tickRow { t := r.newTick(d.ID); t.show(d, nil); return t },
		func(t *tickRow, d app.NetDevice, u *gunim.UI) { t.show(d, u) })
	r.ticksFold.SetOpen(len(r.n.servers) > 0, u)
	if u != nil {
		u.Invalidate()
	}
}

// tickRow is the tick that lets one server kakel sign in to a shared
// machine with its own key.
type tickRow struct {
	held
	row *keysMachineRow
	box *widget.Checkbox
}

func (r *keysMachineRow) newTick(device string) *tickRow {
	t := &tickRow{row: r, box: widget.NewCheckbox("")}
	t.box.OnChange = func(on bool, _ *gunim.UI) gunim.Intent {
		return app.NetworkTickServer{Machine: r.machine.ID, Device: device, On: on}
	}
	t.node = t.box
	return t
}

func (t *tickRow) show(d app.NetDevice, u *gunim.UI) {
	t.box.Label = "Let " + d.Name + " sign in with its own key"
	t.box.Detail = "Only where it needs to: a stolen server reaches every machine it is ticked for."
	t.box.Disabled = !t.row.n.admin
	t.box.SetChecked(slices.Contains(t.row.machine.Servers, d.ID), u)
}
