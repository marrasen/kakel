package view

import (
	"slices"
	"strings"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
)

// Join a network, on Settings › Network, in one page (app/netjoin.go), and the
// page that waits to be let in. What is asked besides the invite is asked by the
// parts that Create's steps have too: passPart and sharePart.

// passPart asks for the passphrase of the secrets, typed twice, or says that they
// are made already.
type passPart struct {
	node        gunim.Node
	one, two    *widget.TextField
	ask         *widget.Fold
	made        *phoneLine
	pass, again *string
}

// newPassPart types into pass and again, and calls changed for each change.
// locked says that the secrets are made.
func newPassPart(pass, again *string, locked bool, changed func(u *gunim.UI)) *passPart {
	p := &passPart{pass: pass, again: again, made: newPhoneLine()}
	field := func(label string, to *string) *widget.TextField {
		f := ntField(label)
		f.Secret, f.EyeLabel, f.EyeHideLabel = true, "Show passphrase", "Hide passphrase"
		f.SetText(*to, nil)
		f.OnChange = func(text string, u *gunim.UI) gunim.Intent {
			*to = text
			changed(u)
			return nil
		}
		return f
	}
	p.one, p.two = field("Passphrase", pass), field("Passphrase again", again)
	both := widget.Column(p.one, p.two)
	both.Cross, both.Gap = widget.CrossStretch, settingsButtons
	nobody := newPhoneLine()
	nobody.show(app.NetPhoneLine{Text: "Nobody can reset it. If you forget it, the passwords saved on this computer are lost.", Tone: "unsure"}, nil)
	p.ask = widget.NewFold(ntColumn(both, faintLabel("You type it when kakel needs your secrets. Four or more words are easy to remember and hard to guess."), nobody.fold), !locked)
	p.node = stepPart("Passphrase for your secrets",
		"Your secrets are a locked store on this computer. kakel keeps your passwords there, and the key that adds and removes computers in your network.",
		foldsAt(p.ask, p.made.fold))
	return p
}

// show shows whether the secrets are made, and returns what is still to type, ""
// for nothing.
func (p *passPart) show(locked bool, u *gunim.UI) (why string) {
	p.ask.SetOpen(!locked, u)
	if locked {
		p.made.show(app.NetPhoneLine{Text: "Your secrets are created, with the passphrase you chose.", Tone: "good"}, u)
	}
	p.two.Problem = ""
	switch {
	case locked:
	case *p.pass == "":
		return "Type a passphrase first."
	case *p.pass != *p.again:
		if !strings.HasPrefix(*p.pass, *p.again) {
			p.two.Problem = "The two passphrases are not the same"
		}
		return "Type the same passphrase again."
	}
	return ""
}

// sharePart asks what this computer shares: itself, with Everything, and its saved
// machines.
type sharePart struct {
	node gunim.Node
	use  *widget.Checkbox
	// machines folds away where this computer comes in as a server, which shares
	// none. nil with no machine saved.
	machines *widget.Fold
	already  *phoneLine
	picked   *bool
}

// newSharePart picks into use and unshared, the machines not to share by ID, and
// calls changed for each pick.
func newSharePart(saved []app.NetStepMachine, use *bool, unshared *[]string, changed func(u *gunim.UI)) *sharePart {
	p := &sharePart{already: newPhoneLineIn(stepUnder), picked: use}
	p.use = widget.NewCheckbox("Let my other computers use this one")
	p.use.SetChecked(*use, nil)
	p.use.Detail = "They open terminals and files here, as you. A stolen laptop of yours could too, until you remove it from the network."
	p.use.OnChange = func(on bool, u *gunim.UI) gunim.Intent {
		*use = on
		changed(u)
		return nil
	}
	var ticks []gunim.Node
	for _, m := range saved {
		c := widget.NewCheckbox(m.Name)
		c.Detail = m.Target
		c.SetChecked(!slices.Contains(*unshared, m.ID), nil)
		c.OnChange = func(on bool, u *gunim.UI) gunim.Intent {
			*unshared = slices.DeleteFunc(slices.Clone(*unshared), func(id string) bool { return id == m.ID })
			if !on {
				*unshared = append(*unshared, m.ID)
			}
			changed(u)
			return nil
		}
		ticks = append(ticks, c)
	}
	// The place for a choice of what is kept the same on all the laptops and
	// desktops (#472 to #474).
	p.node = ntColumn(stepAsk("What does this computer share?"), folded(p.use, p.already.fold))
	if len(ticks) > 0 {
		p.machines = widget.NewFold(under(stepPart("Share these machines",
			"Your other computers get their names, addresses and folders. Passwords and key files stay here. "+
				"kakel also signs in to each machine and puts your laptops' and desktops' keys on it, so that they sign in there with no password.", stepCard(ntColumn(ticks...))), stepOver), true)
		p.node = folded(p.node, p.machines)
	}
	return p
}

// show shows whether Everything is on already. With it on, the tick says so, and
// what was picked comes back once it is off.
func (p *sharePart) show(everything bool, u *gunim.UI) {
	p.use.SetChecked(*p.picked || everything, u)
	p.use.Disabled, p.use.Why = everything, everythingOn
	said := app.NetPhoneLine{}
	if everything {
		said = app.NetPhoneLine{Text: everythingOn, Tone: "good"}
	}
	p.already.show(said, u)
}

// joinPage is Join a network: the invite, the passphrase where there are no
// secrets yet, and what this computer shares.
func (t *networkTab) joinPage() gunim.Node {
	j := t.st.Join
	draft := j.Draft
	draft.Unshared = slices.Clone(draft.Unshared)
	var show func(u *gunim.UI)
	changed := func(u *gunim.UI) {
		if u == nil {
			return
		}
		d := draft
		d.Unshared = slices.Clone(d.Unshared)
		t.send(app.NetworkJoinNote{Draft: d}, u)
		show(u)
	}
	link := newPhoneLineIn(stepBelow)
	invite := ntField("The line, kakel://network…")
	invite.SetText(draft.Invite, nil)
	invite.OnChange = func(s string, u *gunim.UI) gunim.Intent {
		draft.Invite = s
		changed(u)
		return nil
	}
	says := newPhoneLineIn(stepUnder)
	pass := newPassPart(&t.joinPass, &t.joinAgain, j.Locked, func(u *gunim.UI) { show(u) })
	passIn := widget.NewFold(under(pass.node, stepOver), j.Pass)
	share := newSharePart(j.Machines, &draft.Use, &draft.Unshared, changed)

	join := widget.NewButton("Join")
	join.Kind = widget.ButtonPrimary
	join.OnClick = func(*gunim.UI) gunim.Intent {
		in := app.NetworkJoin{Invite: draft.Invite, Use: draft.Use, Unshared: slices.Clone(draft.Unshared)}
		if passIn.Open() {
			in.Passphrase = t.joinPass
		}
		return in
	}
	enter := enterKeys(func(u *gunim.UI) {
		if !join.Disabled {
			u.Send(join, join.OnClick(u))
		}
	})
	invite.Keys, pass.one.Keys, pass.two.Keys = enter, enter, enter
	cancel := widget.NewButton("Cancel")
	cancel.OnClick = func(u *gunim.UI) gunim.Intent {
		if t.st.Join.Asking {
			return app.NetworkCancelJoin{}
		}
		t.joinPass, t.joinAgain = "", ""
		t.pick("", u)
		return nil
	}
	note := newFormNote()
	note.fold = widget.NewFold(under(note.says, stepBelow), false)

	show = func(u *gunim.UI) {
		n := t.st
		j := n.Join
		got := app.ReadInvite(draft.Invite, time.Now())
		says.show(got.Says, u)
		outside := app.NetPhoneLine{}
		if j.Link {
			outside = app.NetPhoneLine{Text: "A link from outside kakel brought this invite. Join only a network of your own: its computers can use what you share.", Tone: "unsure"}
		}
		link.show(outside, u)
		// A server holds no key of the network's, and shares no machines.
		passIn.SetOpen(j.Pass && !got.Server, u)
		if share.machines != nil {
			share.machines.SetOpen(!got.Server, u)
		}
		share.show(j.Everything, u)
		why := pass.show(j.Locked, u)
		if !passIn.Open() {
			why = ""
		}
		switch {
		case n.Busy != "":
			why = n.Busy
		case strings.TrimSpace(draft.Invite) == "":
			why = "Paste the invite first."
		case !got.Good:
			why = got.Says.Text
		}
		join.Disabled, join.Why = why != "", why
		invite.Disabled, invite.Why = n.Busy != "", n.Busy
		cancel.Disabled, cancel.Why = n.Busy != "" && !j.Asking, n.Busy
		note.show(ntJoin, n, u)
		if u != nil {
			u.Invalidate()
		}
	}
	t.sync = func(_ app.NetworkState, u *gunim.UI) { show(u) }
	return ntColumn(ntHead("Join a network"),
		folded(link.fold, stepPart("Invite",
			"On a computer that is in the network, open Settings › Network and choose Add a computer… there. Copy the line it shows, and paste it here.",
			folded(invite, says.fold)), passIn),
		share.node, faintLabel("You can change all of this later."),
		folded(note.fold, wrapButtons(join, cancel)))
}

// joinWordsSize is the size of the four words, to be read across a room.
var joinWordsSize = theme.Length("kakel.network.join.words.size", 22)

// joinWordsPad is the room round them on their card.
var joinWordsPad = theme.Insets("kakel.network.join.words.pad", geom.Insets{Left: 18, Top: 14, Right: 18, Bottom: 14})

// waitingPage waits to be let in, with what to compare on the computer that made
// the invite: the four words, or the device key where that one doesn't know them.
func (t *networkTab) waitingPage() gunim.Node {
	words := widget.NewLabel("")
	words.Face, words.Size, words.Fades, words.Selectable = widget.BoldFont, joinWordsSize, true, true
	card := widget.NewCard(words)
	card.Padding = joinWordsPad
	print, print2 := ntMono(""), ntMono("")
	kept := faintLabel("")
	until := faintLabel("")
	waitWords := faintLabel("")
	for _, l := range []*widget.Label{print, print2, kept, until, waitWords} {
		l.Fades = true
	}
	cancel := widget.NewButton("Cancel")
	cancel.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkCancelJoin{} }
	dot := widget.NewStatusDot(look.Guest)
	dot.Halo = true
	wait := widget.Row(dot, waitWords)
	wait.Cross, wait.Gap = widget.CrossCenter, settingsButtons
	byWords := widget.NewFold(ntColumn(
		widget.NewLabel("The computer that made the invite asks about this one. Pick these four words there. All four must match:"), card,
		faintLabel("If they are not among those it shows, choose None of these there: somebody may be in between the two computers."),
		widget.NewSection("Device key", ntColumn(faintLabel("This computer's own key. The four words are made from it too."), print), false)), t.st.Join.Words != "")
	byKey := widget.NewFold(ntColumn(
		widget.NewLabel("The computer that made the invite asks about this one. Let it in there if it shows this same device key:"), print2,
		faintLabel("If it asks about four words instead, choose None of these there: somebody may be in between the two computers.")), t.st.Join.Words == "")
	untilFold := widget.NewFold(until, !t.st.Listed)
	out := widget.NewLabel("")
	out.Fades = true
	outFold := widget.NewFold(out, false)
	// Let in, the join can't be cancelled: the button folds away.
	// It may still leave: what it waits for may never come.
	cancelFold := widget.NewFold(buttons(cancel), !t.st.Listed)
	leaveFold := widget.NewFold(buttons(leaveButton()), t.st.Listed)
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		waitWords.Text, until.Text = "Waiting to be let in", "The invite is good until "+n.Join.Until.Format("15:04")+". You can close kakel meanwhile: it goes on when you open it again."
		ranOut := !n.Listed && !n.Join.Until.IsZero() && !time.Now().Before(n.Join.Until)
		switch {
		case n.Listed:
			waitWords.Text = "Let in. Waiting for the network's key…"
		case ranOut:
			waitWords.Text = "The invite ran out"
			out.Text = "It was good until " + n.Join.Until.Format("15:04") + ", and the other computer asks no more. " +
				"If you let this computer in there before that, wait: it is in once your secrets are open there. " +
				"If not, choose Cancel, make a new invite there, and join with that."
		}
		words.Text = n.Join.Words
		asked := !n.Listed && !ranOut
		byWords.SetOpen(n.Join.Words != "" && asked, u)
		byKey.SetOpen(n.Join.Words == "" && asked, u)
		untilFold.SetOpen(asked, u)
		outFold.SetOpen(ranOut, u)
		cancelFold.SetOpen(!n.Listed, u)
		leaveFold.SetOpen(n.Listed, u)
		print.Text, print2.Text = n.Fingerprint, n.Fingerprint
		kept.Text = ""
		if n.KeysKept != "" {
			kept.Text = "This kakel's keys are kept " + n.KeysKept + "."
		}
		if u != nil {
			u.Invalidate()
		}
	}
	return ntColumn(ntHead("Joining "+netTitle(t.st)), wait, foldsAt(byWords, byKey, untilFold, outFold), kept, foldsAt(cancelFold, leaveFold))
}
