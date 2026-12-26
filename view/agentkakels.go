package view

import (
	"image/color"
	"strconv"

	"github.com/marrasen/kakel/agenthost"
	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/words"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// agentKakels is the part of an agent share's page for the other kakels
// of the user's network: each one ticked lets an agent there use the
// share. It grows in as this kakel is in a network with others, and
// shrinks out as it leaves.
type agentKakels struct {
	p     *sharingPane
	share string
	// host is the agent program picked on the page.
	host func() string
	list *widget.List
	fold *widget.Fold
	node gunim.Node
}

func (p *sharingPane) newAgentKakels(share string, host func() string) *agentKakels {
	k := &agentKakels{p: p, share: share, host: host, list: widget.NewList()}
	k.fold = widget.NewFold(section("Your other computers", "Ticked, an agent there uses the panes with the same code. Set it up once on each.", k.list), false)
	k.node = k.fold
	return k
}

// sync shows the kakels as st stands to them.
func (k *agentKakels) sync(st app.Share, u *gunim.UI) {
	k.fold.SetOpen(len(st.Kakels) > 0, u)
	if len(st.Kakels) == 0 {
		// The rows shrink away with the part they are in, whole.
		return
	}
	widget.Sync(k.list, u, st.Kakels, func(s app.ShareKakel) widget.Key { return widget.Key(s.ID) },
		func(s app.ShareKakel) *agentKakelRow {
			r := k.newRow(s.ID)
			r.show(s, st.On, nil)
			return r
		},
		func(r *agentKakelRow, s app.ShareKakel, u *gunim.UI) { r.show(s, st.On, u) })
}

// agentKakelRow is a kakel of the network on an agent share's page:
// ticked, how it stands and what sets an agent up there fold open under
// its name.
type agentKakelRow struct {
	held
	box    *widget.Checkbox
	ticked *waiter
	says   *stateLine
	more   *widget.Fold
	prompt *widget.Button
	at     agenthost.Place
}

func (k *agentKakels) newRow(id string) *agentKakelRow {
	p := k.p
	r := &agentKakelRow{box: widget.NewCheckbox(""), ticked: p.edits.hold(), says: newStateLine()}
	r.box.OnChange = heldChange(r.ticked, func(v bool, u *gunim.UI) gunim.Intent {
		// It opens under the click; how it stands comes after.
		r.more.SetOpen(v, u)
		return app.SetAgentKakel{Share: k.share, Kakel: id, On: v}
	})
	r.prompt = widget.NewButton("Copy Prompt")
	r.prompt.Icon, r.prompt.Small = icon.Copy, true
	r.prompt.OnClick = countedDo(&p.edits, func(*gunim.UI) gunim.Intent {
		return app.CopyAgentPrompt{Share: k.share, Host: k.host(), Kakel: id}
	})
	setup := widget.NewButton("Set Up…")
	setup.Small = true
	setup.OnClick = func(u *gunim.UI) gunim.Intent {
		p.w.setupDialog(k.share, agenthost.Named(k.host()), id, r.at, u)
		return nil
	}
	btns := widget.Row(r.prompt, setup)
	btns.Cross, btns.Gap = widget.CrossCenter, settingsButtons
	col := widget.Column(r.says.node, btns)
	col.Cross, col.Gap = widget.CrossStart, settingsDetail
	r.more = widget.NewFold(under(col, ruleRoom), false)
	r.node = option(r.box, "", r.more)
	return r
}

// show shows the kakel s, of a share that is on.
func (r *agentKakelRow) show(s app.ShareKakel, on bool, u *gunim.UI) {
	r.box.Label, r.at = s.Name, s.Place
	ticked := setHeld(r.box, r.ticked, s.On, u)
	r.more.SetOpen(ticked, u)
	r.prompt.Disabled = !on
	if !ticked {
		// What it said stays while it folds away.
		return
	}
	says, ink, lit := kakelStands(s, on)
	r.says.show(says, ink, lit)
}

// kakelStands is how kakel s stands to a share, in words, with its dot's
// ink and whether it is lit.
func kakelStands(s app.ShareKakel, on bool) (string, theme.Token[color.NRGBA], bool) {
	switch {
	case !on:
		return "Connects while the share is on", look.Faint, false
	case s.State == app.KakelReady && s.Working > 0:
		return words.ManyOf(s.Working, "agent working", "agents working"), widget.ToastSuccessInk, true
	case s.State == app.KakelReady:
		return "Connected", widget.ToastSuccessInk, true
	case s.State == app.KakelLost && s.Why != "":
		return "Connection failed: " + s.Why, widget.ToastErrorInk, false
	case s.State == app.KakelOffline:
		return "Offline", look.Faint, false
	}
	return "Connecting…", look.Faint, false
}

// besideHere is where an agent may use share sh, after "this computer":
// " only", or the kakels ticked.
func besideHere(sh app.Share) string {
	var on []string
	for _, k := range sh.Kakels {
		if k.On {
			on = append(on, k.Name)
		}
	}
	switch len(on) {
	case 0:
		return " only"
	case 1:
		return " and " + on[0]
	}
	return " and " + strconv.Itoa(len(on)) + " other computers"
}
