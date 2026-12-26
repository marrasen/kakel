package view

import (
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/words"
)

// Settings › Network has a way to take off the keys that earlier kakels put on
// the shared machines by themselves: each machine with a button of its own, and
// one for all. Nothing is done on a machine before its button is pressed. The
// section folds away where no machine is shared.

// oldKeysSection is that section.
type oldKeysSection struct {
	fold *widget.Fold
	list *widget.List
	all  *widget.Button
	left []machines.ID
}

func newOldKeysSection() *oldKeysSection {
	s := &oldKeysSection{list: widget.NewList()}
	s.all = widget.NewButton("Take them off all")
	s.all.Icon = icon.KeyRound
	s.all.Tooltip = "Sign in to each in turn, and delete kakel's lines from authorized_keys there"
	s.all.Why = "kakel's keys are off all of them, or on their way off."
	s.all.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkKeysOff{Machines: s.left} }
	s.fold = widget.NewFold(section("Take kakel's keys off your machines",
		"Earlier betas put your computers' keys on the machines you share, where they could sign in, without asking. This kakel doesn't. "+
			"Update kakel on all your laptops and desktops first: an older one can put them back. "+
			"Then press the button for a machine. kakel signs in there, and deletes only its own lines from authorized_keys. "+
			"It asks before it deletes another kakel network's.",
		s.list, buttons(s.all)), false)
	return s
}

// show shows the machines in n.
func (s *oldKeysSection) show(n app.NetworkState, u *gunim.UI) {
	s.left = nil
	for _, m := range n.Keys.Old {
		if m.State == "" || m.State == "failed" {
			s.left = append(s.left, m.ID)
		}
	}
	s.all.Disabled = len(s.left) == 0
	widget.Sync(s.list, u, n.Keys.Old, func(m app.NetOldKeys) widget.Key { return widget.Key(m.ID) },
		func(m app.NetOldKeys) *oldKeysRow { r := newOldKeysRow(); r.show(m, nil); return r },
		func(r *oldKeysRow, m app.NetOldKeys, u *gunim.UI) { r.show(m, u) })
	s.fold.SetOpen(len(n.Keys.Old) > 0, u)
}

// oldKeysRow is one machine: its name, how it stands, and its button.
type oldKeysRow struct {
	held
	name, says *widget.Label
	off        *widget.Button
	machine    machines.ID
}

func newOldKeysRow() *oldKeysRow {
	r := &oldKeysRow{name: widget.NewLabel(""), says: widget.NewLabel(""), off: widget.NewButton("Take off…")}
	r.name.Fades, r.says.Fades = true, true
	r.name.Face = widget.BoldFont
	r.says.Size = widget.CaptionSize
	r.off.Small = true
	r.off.Why = "kakel is at it."
	r.off.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkKeysOff{Machines: []machines.ID{r.machine}} }
	text := widget.Column(r.name, r.says)
	text.Cross, text.Gap = widget.CrossStretch, settingsDetail
	row := widget.Row(text, r.off).Grow(text, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	r.node = row
	return r
}

func (r *oldKeysRow) show(m app.NetOldKeys, u *gunim.UI) {
	r.machine = m.ID
	r.name.Text, r.says.Text = m.Name, m.Says
	if !m.When.IsZero() {
		r.says.Text += " · " + words.Ago(time.Since(m.When))
	}
	// says fades, so its colour fades to the new state's too.
	switch m.State {
	case "off":
		r.says.Color = widget.ToastSuccessInk
	case "failed":
		r.says.Color = widget.FieldErrorInk
	default:
		r.says.Color = look.Faint
	}
	r.off.Tooltip = "Sign in to " + m.Name + ", and delete kakel's lines from authorized_keys there"
	r.off.Disabled = m.State == "waiting" || m.State == "working"
	if u != nil {
		u.Invalidate()
	}
}
