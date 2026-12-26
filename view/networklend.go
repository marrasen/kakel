package view

import (
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
)

// Settings › Network shows the keys that work while every laptop is
// closed (#357): this kakel's SSH keys, each with how it is lent to your
// other kakels, and for a laptop or desktop each other kakel, with a
// tick to carry each of this kakel's key files into its vault. Keys and
// kakels grow into their lists and shrink out, the lend choice's pill
// glides to the choice made, and a tick fades to grey while its key is
// carried.

// netLend is the two sections for keys while no laptop is open.
type netLend struct {
	keys, kakels *widget.List
	none, noOne  *widget.Fold
	carry        *widget.Fold
	again        *widget.Button
}

func newNetLend() *netLend {
	n := &netLend{keys: widget.NewList(), kakels: widget.NewList(),
		none:  widget.NewFold(faintLabel("No SSH key found: none in your SSH agent, and none in ~/.ssh."), false),
		noOne: widget.NewFold(faintLabel("No other kakel is in your network yet."), false)}
	n.again = widget.NewButton("Look for keys again")
	n.again.Icon = icon.RefreshCw
	n.again.Tooltip = "Look again in your SSH agent and in ~/.ssh"
	n.again.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkLookForKeys{} }
	body := widget.Column(n.noOne, n.kakels)
	body.Cross, body.Gap = widget.CrossStretch, widget.DialogGap
	n.carry = widget.NewFold(section("Carry keys to your computers",
		"A copy of the key is sealed into that kakel's own vault. It then signs in with the key with everything else off, "+
			"but a stolen kakel holds your key, so carry one only where you must. "+
			"While the key is carried, anything run on that kakel can use it, even a shell that a share guest with Type types into.", body), false)
	return n
}

// sections are the two sections, for the member page.
func (n *netLend) sections() []gunim.Node {
	return []gunim.Node{
		section("Lend your keys",
			"Your other computers may ask this one to sign in with these keys while your laptops are closed. "+
				"The keys stay here, and this kakel must be on.",
			n.none, n.keys, buttons(n.again)),
		n.carry,
	}
}

// show shows the keys in st.
func (n *netLend) show(st app.NetworkState, u *gunim.UI) {
	k := st.Keys
	n.none.SetOpen(len(k.Lend) == 0, u)
	widget.Sync(n.keys, u, k.Lend, func(l app.NetLendKey) widget.Key { return widget.Key(l.Fingerprint) },
		func(l app.NetLendKey) *lendRow { r := newLendRow(); r.show(l, nil); return r },
		func(r *lendRow, l app.NetLendKey, u *gunim.UI) { r.show(l, u) })
	n.carry.SetOpen(st.Admin, u)
	n.noOne.SetOpen(st.Admin && len(k.Carry) == 0, u)
	widget.Sync(n.kakels, u, k.Carry, func(c app.NetCarryKakel) widget.Key { return widget.Key(c.Device) },
		func(c app.NetCarryKakel) *carryKakelRow { r := newCarryKakelRow(); r.show(c, nil); return r },
		func(r *carryKakelRow, c app.NetCarryKakel, u *gunim.UI) { r.show(c, u) })
}

// lendModes are the lend choices, in the order the control shows them,
// as app.NetworkLend names them.
var lendModes = []string{"", "ask", "free"}

// lendRow is one of this kakel's keys: what it is, its fingerprint, and
// how it is lent.
type lendRow struct {
	held
	name, print, says *widget.Label
	how               *widget.Segmented
	key               app.NetLendKey
}

func newLendRow() *lendRow {
	r := &lendRow{name: widget.NewLabel(""), print: ntMono(""), says: faintLabel("")}
	r.name.Fades, r.print.Fades, r.says.Fades = true, true, true
	r.says.Size = widget.CaptionSize
	r.how = widget.NewSegmented("Off", "Ask each time", "Without asking")
	r.how.OnChange = func(i int, _ *gunim.UI) gunim.Intent {
		if i < 0 || i >= len(lendModes) {
			return nil
		}
		return app.NetworkLend{Line: r.key.Line, Mode: lendModes[i]}
	}
	text := widget.Column(r.name, r.print, r.says)
	text.Cross = widget.CrossStretch
	top := widget.Row(widget.NewIcon(icon.KeyRound, ""), text).Grow(text, 1)
	top.Cross, top.Gap = widget.CrossCenter, settingsButtons
	col := widget.Column(top, r.how)
	col.Cross, col.Gap = widget.CrossStart, settingsDetail
	r.node = col
	return r
}

func (r *lendRow) show(l app.NetLendKey, u *gunim.UI) {
	r.key = l
	r.name.Text = strings.TrimPrefix(l.Type, "ssh-")
	if l.Comment != "" {
		r.name.Text += " · " + l.Comment
	}
	r.print.Text = l.Fingerprint
	// The control's name, for a screen reader: which key it lends.
	r.how.Tooltip = "How " + l.Fingerprint + " is lent"
	switch {
	case !l.Here:
		r.says.Text = "Not on this computer now: nothing is signed with it until it is back"
	case l.File == "":
		r.says.Text = "In your SSH agent"
	default:
		r.says.Text = l.File
	}
	for i, m := range lendModes {
		if m == l.Mode {
			r.how.SetSelected(i, u)
		}
	}
	if u != nil {
		u.Invalidate()
	}
}

// carryKakelRow is one other kakel, with a tick for each key that may be
// carried to it.
type carryKakelRow struct {
	held
	name  *widget.Label
	ticks *widget.List
	none  *widget.Fold
	k     app.NetCarryKakel
}

func newCarryKakelRow() *carryKakelRow {
	r := &carryKakelRow{name: widget.NewLabel(""), ticks: widget.NewList(),
		none: widget.NewFold(faintLabel("No key file in ~/.ssh to carry."), false)}
	r.name.Fades = true
	r.name.Face = widget.BoldFont
	col := widget.Column(r.name, r.none, r.ticks)
	col.Cross, col.Gap = widget.CrossStretch, settingsDetail
	r.node = col
	return r
}

func (r *carryKakelRow) show(c app.NetCarryKakel, u *gunim.UI) {
	r.k = c
	r.name.Text = c.Name
	r.none.SetOpen(len(c.Keys) == 0, u)
	widget.Sync(r.ticks, u, c.Keys, func(k app.NetCarryKey) widget.Key { return widget.Key(k.Fingerprint) },
		func(k app.NetCarryKey) *carryTick { t := r.newTick(); t.show(k, nil); return t },
		func(t *carryTick, k app.NetCarryKey, u *gunim.UI) { t.show(k, u) })
	if u != nil {
		u.Invalidate()
	}
}

// carryTick carries one key to one kakel, or takes it out.
type carryTick struct {
	held
	row *carryKakelRow
	box *widget.Checkbox
	key app.NetCarryKey
}

func (r *carryKakelRow) newTick() *carryTick {
	t := &carryTick{row: r, box: widget.NewCheckbox("")}
	t.box.OnChange = func(on bool, _ *gunim.UI) gunim.Intent {
		return app.NetworkCarry{Device: r.k.Device, File: t.key.File, Fingerprint: t.key.Fingerprint, On: on}
	}
	t.node = t.box
	return t
}

func (t *carryTick) show(k app.NetCarryKey, u *gunim.UI) {
	t.key = k
	name := k.Comment
	if name == "" {
		name = strings.TrimPrefix(k.Type, "ssh-") + " key"
	}
	t.box.Label = "Carry " + name + " to " + t.row.k.Name
	switch {
	case k.Busy && !k.Want:
		t.box.Detail = "Taking it out…"
	case k.Busy:
		t.box.Detail = "Carrying it…"
	case k.Carried && k.File == "":
		t.box.Detail = k.Fingerprint + " · carried from another of your computers"
	case k.Carried:
		t.box.Detail = k.Fingerprint + " · carried, sealed in its vault"
	default:
		t.box.Detail = k.Fingerprint
	}
	// A key only another kakel holds can be taken out here, not carried.
	t.box.Disabled = k.Busy || k.File == "" && !k.Carried
	// While busy the tick shows what was asked, not what is so yet, so
	// it doesn't flick back while the key is on its way.
	on := k.Carried
	if k.Busy {
		on = k.Want
	}
	t.box.SetChecked(on, u)
}
