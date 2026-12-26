package view

import (
	"net/netip"
	"slices"
	"strconv"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
)

// A new hub, on Settings › Network (app/newhub.go): the member page's Hub
// section while another computer is the hub, the question about a hub
// nobody vouched for, the page that makes this computer the hub, and the
// new recovery sheet after it. Every line fades to its new words, and what
// comes and goes folds in and out. The sheet itself is in netsheet.go.

// hubElseSection is the Hub section while another computer is the hub:
// how it stands, and Move the hub here… while it answers. Make this computer
// the hub, while it doesn't, is at the top of the page (top), right under the
// line that says so. The one folds out as the other folds in.
type hubElseSection struct {
	fold             *widget.Fold
	state            *stateLine
	move, take       *widget.Button
	moveAt, top      *widget.Fold
	moveSays, isGone *widget.Label
}

func newHubElseSection() *hubElseSection {
	h := &hubElseSection{state: newStateLine()}
	h.move = widget.NewButton("Move the hub here…")
	h.move.Icon = icon.ArrowRightLeft
	h.move.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkMoveHub{} }
	h.take = widget.NewButton("Make this computer the hub")
	h.take.Icon = icon.Network
	h.take.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkNewHub{} }
	h.moveSays = faintLabel("This computer becomes the hub, and your computers and phones go on with what they have. Pick one that stays on.")
	h.isGone = faintLabel("")
	h.isGone.Fades = true
	h.moveAt = widget.NewFold(ntColumn(h.moveSays, buttons(h.move)), false)
	h.top = widget.NewFold(under(ntColumn(h.isGone, buttons(h.take)), stepOver), false)
	h.fold = widget.NewFold(section("The hub", "Where your computers and phones meet. Another of your computers runs it.",
		folded(h.state.node, h.moveAt)), false)
	return h
}

func (h *hubElseSection) show(n app.NetworkState, u *gunim.UI) {
	hub := n.HubElse
	h.fold.SetOpen(hub != nil, u)
	if hub == nil {
		h.top.SetOpen(false, u)
		return
	}
	if hub.Reached {
		h.state.show(hub.Name+" is the hub.", widget.ToastSuccessInk, true)
	} else {
		h.state.show(hub.Name+" is the hub, and can't be reached now.", look.Faint, false)
		h.isGone.Text = "If it is only off, turn it on again. If it is dead, stolen or gone, this computer can take its place."
	}
	// A server's kakel can't become the hub from here: it has neither.
	h.moveAt.SetOpen(hub.Reached && n.Admin, u)
	h.top.SetOpen(!hub.Reached && n.Admin, u)
	for _, b := range []*widget.Button{h.move, h.take} {
		b.Disabled, b.Why = n.Busy != "", n.Busy
	}
	if u != nil {
		u.Invalidate()
	}
}

// hubAskNote asks about a hub that neither the old hub nor the recovery
// code vouched for, and says which one was turned down, for a change of
// mind. Each grows in as it comes, and shrinks out as it is answered.
type hubAskNote struct {
	node        gunim.Node
	ask, no     *widget.Fold
	says, noSay *widget.Label
	yes, not    *widget.Button
	mine        *widget.Button
}

func newHubAskNote() *hubAskNote {
	h := &hubAskNote{says: widget.NewLabel(""), noSay: faintLabel("")}
	h.says.Fades, h.noSay.Fades = true, true
	head := widget.NewLabel("Another hub")
	head.Face, head.Color = widget.BoldFont, widget.ToastWarningInk
	h.yes, h.not = widget.NewButton("Yes, I did"), widget.NewButton("No")
	h.yes.Icon = icon.Check
	h.mine = widget.NewButton("It was me after all")
	h.ask = widget.NewFold(ntColumn(head, h.says,
		faintLabel("If you didn't, say No: somebody may have one of your computers. This computer then keeps to the old hub."),
		buttons(h.not, h.yes)), false)
	h.no = widget.NewFold(ntColumn(h.noSay, buttons(h.mine)), false)
	h.node = foldsAt(h.ask, h.no)
	return h
}

func (h *hubAskNote) show(n app.NetworkState, u *gunim.UI) {
	if q := n.HubAsk; q != nil {
		h.says.Text = q.Question
		h.yes.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkHubAnswer{Hash: q.Hash, Yes: true} }
		h.not.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkHubAnswer{Hash: q.Hash} }
	}
	if q := n.HubNo; q != nil {
		h.noSay.Text = "You said no to another hub: “" + q.Question + "” This computer keeps to the old one."
		h.mine.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkHubAnswer{Hash: q.Hash, Yes: true} }
	}
	h.ask.SetOpen(n.HubAsk != nil, u)
	h.no.SetOpen(n.HubNo != nil && n.HubAsk == nil, u)
}

// splitNote says that the network went two ways, and settles it for this
// computer's side with the recovery sheet. It grows in as it is seen, and
// shrinks out once it is settled.
type splitNote struct {
	fold, heal *widget.Fold
	says, does *widget.Label
	sheet      *widget.TextArea
	keep       *widget.Button
	note       *formNote
	st         app.NetworkState
}

func newSplitNote() *splitNote {
	s := &splitNote{says: widget.NewLabel(""), does: widget.NewLabel(""), note: newFormNote()}
	s.says.Fades, s.does.Fades = true, true
	head := widget.NewLabel("Your network went two ways")
	head.Face, head.Color = widget.BoldFont, widget.ToastWarningInk
	s.sheet = widget.NewTextArea()
	s.sheet.Placeholder, s.sheet.Rows, s.sheet.MaxRows = "Your recovery sheet, or its code", 2, 7
	s.sheet.OnChange = func(_ string, u *gunim.UI) gunim.Intent { s.ready(u); return nil }
	s.keep = widget.NewButton("Keep this computer's side")
	s.keep.Icon = icon.Merge
	s.keep.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkHeal{Sheet: s.sheet.Text()} }
	s.heal = widget.NewFold(under(ntColumn(s.sheet,
		faintLabel("The sheet's code is used up by this, and you get a new sheet."), s.note.fold, buttons(s.keep)), addrPicksOver), false)
	s.fold = widget.NewFold(folded(ntColumn(head, s.says, s.does), s.heal), false)
	return s
}

func (s *splitNote) show(n app.NetworkState, u *gunim.UI) {
	s.st = n
	if sp := n.Split; sp != nil {
		s.says.Text, s.does.Text = sp.Says, sp.Does
		s.heal.SetOpen(sp.Heals, u)
	}
	s.fold.SetOpen(n.Split != nil, u)
	s.note.show("split", n, u)
	s.ready(u)
}

// ready lets the button be clicked once there is a sheet to use.
func (s *splitNote) ready(u *gunim.UI) {
	s.keep.Disabled, s.keep.Why = s.st.Busy != "", s.st.Busy
	if s.st.Busy == "" && s.sheet.Text() == "" {
		s.keep.Disabled, s.keep.Why = true, "Paste or type your recovery sheet first."
	}
	if u != nil {
		u.Invalidate()
	}
}

// newHubPage makes this computer the hub, the old one gone: who was heard
// from meanwhile, what to do on the router, and the recovery sheet.
func (t *networkTab) newHubPage() gunim.Node {
	first := t.st.NewHub
	if first == nil {
		first = &app.NetNewHub{}
	}
	about := widget.NewLabel(newHubAbout(first))
	about.Fades = true
	wait := newStateLine()
	missing := widget.NewLabel("")
	missing.Fades, missing.Color = true, widget.ToastWarningInk
	missingAt := widget.NewFold(missing, false)
	router := widget.NewLabel("")
	router.Fades = true
	// Where the old hub's name leads: this place's address on the internet is
	// asked for when it isn't known, and the page says so when the name leads
	// to another place.
	wanSays := newPhoneLine()
	wan := ntField("The address your router here shows for the internet, as 203.0.113.20")
	wan.OnChange = func(text string, _ *gunim.UI) gunim.Intent { return app.NetworkNewHubWAN{WAN: text} }
	wanHead := widget.NewLabel("")
	wanHead.Fades = true
	wanAt := widget.NewFold(ntColumn(wanHead, wan, wanSays.fold), false)
	elsewhere := widget.NewLabel("")
	elsewhere.Fades, elsewhere.Color = true, widget.ToastWarningInk
	elsewhereAt := widget.NewFold(elsewhere, false)
	sheet := widget.NewTextArea()
	sheet.Placeholder, sheet.Rows, sheet.MaxRows = "Your recovery sheet, or its code", 2, 7
	next := widget.NewButton("Next")
	next.Kind = widget.ButtonPrimary
	next.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkNewHubGo{Sheet: sheet.Text()} }
	without := widget.NewButton("I don't have the sheet")
	without.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkNewHubGo{Without: true} }
	cancel := widget.NewButton("Cancel")
	cancel.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkNewHubStop{} }
	note := newFormNote()
	phones := widget.NewFold(faintLabel("Your phones need new codes after: the old hub's key is gone with it."), first.Phones)
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		if h := n.NewHub; h != nil {
			about.Text = newHubAbout(h)
			if len(h.Heard) > 0 {
				wait.show("Heard from: "+wordList(h.Heard)+".", widget.ToastSuccessInk, true)
			} else {
				wait.show("Waiting to hear from your other computers.", look.Faint, false)
			}
			if len(h.Missing) > 0 {
				missing.Text = missingWords(h)
			}
			missingAt.SetOpen(len(h.Missing) > 0, u)
			to := "this computer"
			if h.At != "" {
				to += ", " + h.At
			}
			router.Text = "On your router, forward UDP port " + strconv.Itoa(h.Port) + " to " + to + ", and no longer to the old hub."
			if h.Elsewhere != "" {
				router.Text = "On the router here, forward UDP port " + strconv.Itoa(h.Port) + " to " + to + "."
				elsewhere.Text = h.Elsewhere
			}
			if h.AskWAN {
				wanHead.Text = "Your computers find the hub by " + h.Home + ". To see whether that leads here, look on the router's page for the address it shows for the internet, under WAN, Internet or Status."
				if _, err := netip.ParseAddr(h.Home); err == nil {
					wanHead.Text = "Your computers find the hub at " + h.Home + ". To see whether that is the router here, look on its page for the address it shows for the internet, under WAN, Internet or Status."
				}
			}
			wanSays.show(h.WANSays, u)
			wanAt.SetOpen(h.AskWAN, u)
			elsewhereAt.SetOpen(h.Elsewhere != "", u)
		}
		note.show("newhub", n, u)
		for _, b := range []*widget.Button{next, without, cancel} {
			b.Disabled, b.Why = n.Busy != "", n.Busy
		}
		if next.Disabled = n.Busy != "" || sheet.Text() == ""; next.Disabled && n.Busy == "" {
			next.Why = "Paste or type your recovery sheet first."
		}
		if h := n.NewHub; h != nil && h.Anyway && n.Busy == "" {
			without.Disabled, without.Why = true, "The old hub answers still, so only your recovery sheet can take its place."
		}
		if u != nil {
			u.Invalidate()
		}
	}
	sheet.OnChange = func(_ string, u *gunim.UI) gunim.Intent { t.refresh(u); return nil }
	return ntColumn(ntHead("Make this computer the hub"), about,
		foldsAt(wait.node, missingAt), router, foldsAt(wanAt, elsewhereAt),
		widget.NewLabel("The recovery sheet shows your other computers that it is you. Its code is used up by this, and you get a new sheet."),
		sheet, phones, note.fold, buttons(next, without, cancel))
}

// newHubAbout says whose place this computer takes, and why.
func newHubAbout(h *app.NetNewHub) string {
	if h.Anyway {
		return h.Old + " answers, but won't give its place up. This computer takes it with your recovery sheet, for good."
	}
	return h.Old + " doesn't answer. This computer takes its place, for good. If it is only off, turn it on again instead."
}

// missingWords says what going on without some kakels risks.
func missingWords(h *app.NetNewHub) string {
	if h.Since == "" {
		return "Not heard from: " + wordList(h.Missing) + ". If one of them removed a computer while this one was away, that computer could get back in."
	}
	if len(h.Missing) == 1 {
		return "Not heard from: " + h.Missing[0] + ". If it removed a computer since " + h.Since + ", that computer could get back in."
	}
	return "Not heard from: " + wordList(h.Missing) + ". If one of them removed a computer since " + h.Since + ", that computer could get back in."
}

// hubMovedNote says which computers haven't come to the hub here, taken over in
// another place, since it is known by another name, and what to do on each. It
// grows in as the name changes, its lines fade to the computers still missing,
// and it shrinks out once they all came.
type hubMovedNote struct {
	fold             *widget.Fold
	says             *widget.Label
	laptops, servers *widget.Fold
	laptopSays       *widget.Label
	serverSays       *widget.Label
	command          *widget.Label
}

func newHubMovedNote() *hubMovedNote {
	h := &hubMovedNote{says: widget.NewLabel(""), laptopSays: widget.NewLabel(""), serverSays: widget.NewLabel(""), command: ntMono("")}
	h.says.Color = widget.ToastWarningInk
	for _, l := range []*widget.Label{h.says, h.laptopSays, h.serverSays, h.command} {
		l.Fades = true
	}
	h.laptops = widget.NewFold(h.laptopSays, false)
	h.servers = widget.NewFold(ntColumn(h.serverSays, h.command), false)
	h.fold = widget.NewFold(ntColumn(h.says, foldsAt(h.laptops, h.servers)), false)
	return h
}

func (h *hubMovedNote) show(n app.NetworkState, u *gunim.UI) {
	var mv *app.NetHubMoved
	if n.Hub != nil {
		mv = n.Hub.Moved
	}
	h.fold.SetOpen(mv != nil, u)
	if mv == nil {
		return
	}
	h.says.Text = "Not at the hub here yet: " + wordList(append(slices.Clone(mv.Laptops), mv.Servers...)) + ". They look for it at " + mv.Old +
		". Turn that name on in the router here, and they all come by themselves. Or tell each where the hub is now:"
	if mv.OldIsAddress {
		h.says.Text = "Not at the hub here yet: " + wordList(append(slices.Clone(mv.Laptops), mv.Servers...)) + ". They look for it at " + mv.Old +
			", the router where it was. Tell each where the hub is now:"
	}
	h.laptopSays.Text = "On " + wordList(mv.Laptops) + ": open kakel there. In Settings › Network, under Every hub, in order, type " + mv.Name +
		" as the hub's new address, and click Connect. Or bring it here once."
	h.serverSays.Text = "On " + wordList(mv.Servers) + ", type this over SSH: its service keeps its other options. Or remove it, and join it again with a new invite."
	h.command.Text = "kakel -serve -install -hub-at " + mv.Name
	h.laptops.SetOpen(len(mv.Laptops) > 0, u)
	h.servers.SetOpen(len(mv.Servers) > 0, u)
	if u != nil {
		u.Invalidate()
	}
}
