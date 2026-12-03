package view

import (
	"fmt"
	"image/color"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/settings"
	"github.com/marrasen/kakel/words"
)

// The Sharing pane: every way into this kakel in one place, laid out as
// a machine's pane is, on gunim's SidePages. Down the left, the overview
// at the top; the shares, with the people in each now under it; the
// people kakel knows; and what is set up once, the relays and plain
// ssh's tunnels. Stop all sharing is at the foot. The page of the row
// picked is on the right.
//
// A page is built when its row is picked, or when what it lists changes:
// windows, people, the relays. Anything else, a switch flipped, a code
// made, somebody coming in, is shown in place by the page's sync, so
// what is typed stays, and switches and choices move to their new state
// rather than the page fading in again.

// Keys of the Sharing pane's rows, beside those app names.
const (
	spHeadShares = "head:shares"
	spHeadPeople = "head:people"
	spHeadSetUp  = "head:setup"
	// spIn starts a row of someone in a share now: the share's id, a
	// colon, and theirs.
	spIn = "in:"
)

// Room on the Sharing pane's pages.
var (
	spWidth    = theme.Length("kakel.sharing.width", 720)
	spGap      = theme.Length("kakel.sharing.gap", 22)
	spRows     = theme.Length("kakel.sharing.rows", 12)
	spTitle    = theme.Length("kakel.sharing.title", 20)
	spCode     = theme.Length("kakel.sharing.code", 26)
	spStepRoom = theme.Length("kakel.sharing.step", 8)
	spIndent   = theme.Insets("kakel.sharing.indent", geom.Insets{Left: 28})
)

// spPage is a page of the Sharing pane: its node, and what shows the
// state on it in place.
type spPage struct {
	node gunim.Node
	sync func(st app.State, u *gunim.UI)
}

// sharingPane is the Sharing pane.
type sharingPane struct {
	w  *Window
	id string
	// side is the list and the page right of it, actions what each row's
	// buttons do, by its key, in order.
	side    *widget.SidePages
	actions map[string][]func(*gunim.UI) gunim.Intent
	stopAll *widget.Button
	sel     string
	// shown is the row the page was built for, and shownOf what it
	// lists, so a state that changes neither syncs the page in place.
	shown, shownOf string
	page           spPage
	// addFor is the share a person being added goes into.
	addFor string
	// anyOn says something is shared, or somebody is in.
	anyOn bool
	rowAt int
	st    app.State
}

func newSharingPane(w *Window, id string) *sharingPane {
	p := &sharingPane{w: w, id: id, sel: app.SharingRowOverview}
	p.stopAll = widget.NewButton("Stop all sharing")
	p.stopAll.Icon, p.stopAll.Kind = icon.Power, widget.ButtonDanger
	p.stopAll.Tooltip = "Turn off remote access, every share, every link and the agent's share"
	p.stopAll.OnClick = func(u *gunim.UI) gunim.Intent { return app.StopAllSharing{} }
	foot := widget.Row(p.stopAll)
	foot.Cross = widget.CrossStretch
	p.side = widget.NewSidePages(foot)
	p.side.Label = "Sharing"
	p.side.OnSelect = func(k widget.Key, u *gunim.UI) gunim.Intent {
		p.pick(string(k), u)
		return nil
	}
	p.side.OnPlus = func(k widget.Key, u *gunim.UI) gunim.Intent {
		switch string(k) {
		case spHeadShares:
			p.pick(app.SharingRowAddShare, u)
		case spHeadPeople:
			p.addFor = ""
			p.pick(app.SharingRowAddPerson, u)
		}
		return nil
	}
	p.side.OnButton = func(k widget.Key, i int, u *gunim.UI) gunim.Intent {
		if acts := p.actions[string(k)]; i < len(acts) {
			return acts[i](u)
		}
		return nil
	}
	return p
}

// Children implements [gunim.Composite].
func (p *sharingPane) Children() []gunim.Node { return []gunim.Node{p.side} }

// Layout implements [gunim.Node]: the whole pane.
func (p *sharingPane) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	k := kids.At(0)
	k.Layout(gunim.Constraints{Min: c.Max, Max: c.Max})
	k.Place(geom.Pt(0, 0))
	return c.Max
}

// Paint implements [gunim.Node].
func (p *sharingPane) Paint(pt *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	kids.At(0).Paint(pt)
}

// send sends in from the pane.
func (p *sharingPane) send(in gunim.Intent, u *gunim.UI) { u.Send(p.side, in) }

// pick shows row k's page.
func (p *sharingPane) pick(k string, u *gunim.UI) {
	if share, _, ok := strings.Cut(strings.TrimPrefix(k, spIn), ":"); strings.HasPrefix(k, spIn) && ok {
		// Somebody in a share: the share's page, where they are listed.
		k = app.SharingRowShare + share
	}
	p.sel = k
	p.refresh(u)
}

// show takes the state.
func (p *sharingPane) show(st app.State, u *gunim.UI) {
	p.st = st
	for _, pn := range st.Panes {
		if pn.ID == p.id && pn.RowAt != p.rowAt {
			p.rowAt = pn.RowAt
			if pn.Row != "" {
				// Asked for again: its page is made afresh, as a dialog
				// opened again was.
				p.shown = ""
				p.sel = pn.Row
				if strings.HasPrefix(pn.Row, app.SharingRowAddPerson+":") {
					p.sel, p.addFor = app.SharingRowAddPerson, strings.TrimPrefix(pn.Row, app.SharingRowAddPerson+":")
				}
				u.Send(p.side, app.SharingRowShown{Pane: p.id})
			}
		}
	}
	p.refresh(u)
}

// share is the share with id, as it is now.
func (p *sharingPane) share(id string) (app.ShareState, bool) {
	i := slices.IndexFunc(p.st.Sharing.Shares, func(s app.ShareState) bool { return s.ID == id })
	if i < 0 {
		return app.ShareState{}, false
	}
	return p.st.Sharing.Shares[i], true
}

// person is the person with fingerprint fp.
func (p *sharingPane) person(fp string) (app.Person, bool) {
	i := slices.IndexFunc(p.st.Sharing.People, func(pp app.Person) bool { return pp.Fingerprint == fp })
	if i < 0 {
		return app.Person{}, false
	}
	return p.st.Sharing.People[i], true
}

// refresh lists the rows and shows the page of the row picked: built
// again when its row or what it lists has changed, synced otherwise.
func (p *sharingPane) refresh(u *gunim.UI) {
	items := p.items()
	have := func(k string) bool {
		return slices.ContainsFunc(items, func(it widget.SideItem) bool { return string(it.Key) == k && !it.Heading })
	}
	adding := p.sel == app.SharingRowAddShare || p.sel == app.SharingRowAddPerson
	if !adding && !have(p.sel) {
		p.sel = app.SharingRowOverview
	}
	picked := widget.Key(p.sel)
	if adding {
		picked = ""
	}
	p.side.SetItems(items, u)
	// Stop all sharing shows while anything is shared.
	if p.side.FootShown() != p.anyOn {
		p.side.SetFootShown(p.anyOn, u)
	}
	p.side.SetSelected(picked, u)
	of := p.sel + "\x00" + p.listed()
	if p.shown == p.sel && p.shownOf == of {
		if p.page.sync != nil {
			p.page.sync(p.st, u)
		}
		return
	}
	if p.shown == app.SharingRowLinks && p.sel != app.SharingRowLinks {
		// Leaving the links: the ended ones go, as the dialog's closing
		// took them away.
		if p.w.linkBox != nil && p.w.linkBox.d == nil {
			p.w.linkBox = nil
		}
		if u != nil {
			p.send(app.ClearLinks{Window: p.w.winID}, u)
		}
	}
	p.shown, p.shownOf = p.sel, of
	p.page = p.build(u)
	if p.page.sync != nil {
		p.page.sync(p.st, nil)
	}
	at := p.sel
	switch at {
	case app.SharingRowAddShare:
		at = spHeadShares
	case app.SharingRowAddPerson:
		at = spHeadPeople
	}
	p.side.Show(widget.NewScroll(spColumn(p.page.node)), widget.Key(at), u)
}

// spColumn is a page's content, no wider than spWidth.
func spColumn(n gunim.Node) gunim.Node {
	s := widget.NewSized(n, spWidth.Get(nil), 0)
	r := widget.Row(s)
	r.Justify = widget.JustifyStart
	return r
}

// listed is what the page picked lists, which builds it again when it
// changes: the windows and their panes, the people, the relays, the
// saved servers, and for a share whether it gives everything.
func (p *sharingPane) listed() string {
	var b strings.Builder
	s := p.st.Sharing
	switch {
	case strings.HasPrefix(p.sel, app.SharingRowShare):
		for _, win := range s.Windows {
			fmt.Fprintf(&b, "%d %s;", win.N, win.Title)
			for _, pn := range win.Panes {
				b.WriteString(pn.ID + " " + pn.Title + ",")
			}
		}
		for _, pp := range s.People {
			b.WriteString(pp.Fingerprint + pp.Name + strings.Join(pp.Shares, ",") + boolWord(pp.Remote))
		}
		sh, _ := p.share(strings.TrimPrefix(p.sel, app.SharingRowShare))
		b.WriteString(boolWord(sh.What.Everything) + boolWord(sh.PicksLost))
		for _, r := range p.st.Serving.Relays {
			b.WriteString(r.ID + r.Host)
		}
		for _, h := range p.w.saved {
			b.WriteString(h.ID)
		}
	case strings.HasPrefix(p.sel, app.SharingRowPerson):
		for _, sh := range s.Shares {
			b.WriteString(sh.ID + sh.Name)
		}
		pp, _ := p.person(strings.TrimPrefix(p.sel, app.SharingRowPerson))
		b.WriteString(pp.Name)
	case p.sel == app.SharingRowOverview:
		for _, sh := range s.Shares {
			b.WriteString(sh.ID)
		}
	case p.sel == app.SharingRowRelays:
		for _, r := range p.st.Serving.Relays {
			fmt.Fprintf(&b, "%s %s %s %v;", r.ID, r.Host, r.Via, r.Default)
		}
		for _, h := range p.w.saved {
			b.WriteString(h.ID)
		}
	case p.sel == app.SharingRowAddPerson:
		for _, k := range s.Here {
			b.WriteString(k.Path)
		}
		b.WriteString(p.addFor)
	case p.sel == app.SharingRowSSH:
		fmt.Fprintf(&b, "%+v", p.st.Serving)
	case p.sel == app.SharingRowAgent:
		for _, pn := range p.st.AllPanes {
			if pn.Kind == app.KindTerminal {
				b.WriteString(pn.ID + pn.Title)
			}
		}
		for _, sp := range p.st.Share.Panes {
			fmt.Fprintf(&b, "%s%+v", sp.Pane, sp.May)
		}
		b.WriteString(boolWord(p.st.Share.Code != ""))
	}
	return b.String()
}

// build makes the page of the row picked.
func (p *sharingPane) build(u *gunim.UI) spPage {
	switch {
	case p.sel == app.SharingRowShare+settings.EverythingID:
		return p.remotePage()
	case strings.HasPrefix(p.sel, app.SharingRowShare):
		return p.sharePage(strings.TrimPrefix(p.sel, app.SharingRowShare))
	case strings.HasPrefix(p.sel, app.SharingRowPerson):
		return p.personPage(strings.TrimPrefix(p.sel, app.SharingRowPerson))
	case p.sel == app.SharingRowAddShare:
		return p.addSharePage()
	case p.sel == app.SharingRowAddPerson:
		return p.addPersonPage()
	case p.sel == app.SharingRowRelays:
		return p.relaysPage()
	case p.sel == app.SharingRowSSH:
		return p.sshPage()
	case p.sel == app.SharingRowLinks:
		return p.linksPage(u)
	case p.sel == app.SharingRowAgent:
		return p.agentPage()
	}
	return p.overviewPage()
}

// items are the list's rows.
func (p *sharingPane) items() []widget.SideItem {
	s, st := p.st.Sharing, p.st
	p.actions = map[string][]func(*gunim.UI) gunim.Intent{}
	on, in := 0, 0
	for _, sh := range s.Shares {
		if sh.Live {
			on++
		}
		for _, g := range sh.In {
			if !g.Waiting {
				in++
			}
		}
	}
	links := len(p.w.liveLinks())
	if links > 0 {
		on++
	}
	if st.Share.Code != "" && len(st.Share.Panes) > 0 {
		on++
	}
	p.anyOn = on > 0 || in > 0
	head := widget.SideItem{Key: app.SharingRowOverview, Title: "Sharing", Icon: icon.Share2, Head: true,
		Sub: words.ManyOf(on, "way in on", "ways in on") + " · " + words.ManyOf(in, "person in", "people in")}
	out := []widget.SideItem{head, {Key: spHeadShares, Title: "Shares", Heading: true, Plus: "Add a share"}}
	for _, sh := range s.Shares {
		it := widget.SideItem{Key: widget.Key(app.SharingRowShare + sh.ID), Title: sh.Name, Icon: shareIcon(sh.Share)}
		it.Badge, it.BadgeInk = shareBadge(sh)
		it.Faint = !sh.Live
		out = append(out, it)
		for _, g := range sh.In {
			key := spIn + sh.ID + ":" + g.ID
			gi := widget.SideItem{Key: widget.Key(key), Title: g.Name, Sub: guestSub(g), Icon: icon.UserRound,
				Buttons: []widget.SideButton{{Icon: icon.X, Tooltip: "Disconnect " + g.Name}}}
			if g.Waiting {
				gi.Badge, gi.BadgeInk = "Waiting", look.Guest
			}
			id := g.ID
			p.actions[key] = []func(*gunim.UI) gunim.Intent{func(*gunim.UI) gunim.Intent { return app.KickGuest{ID: id} }}
			out = append(out, gi)
		}
	}
	li := widget.SideItem{Key: app.SharingRowLinks, Title: "Window links", Icon: icon.Globe, Faint: links == 0}
	if text, waits := linkChip(p.w.liveLinks()); text != "" {
		li.Badge, li.BadgeInk = strings.TrimPrefix(text, "Shared · "), widget.ToastSuccessInk
		if waits {
			li.BadgeInk = look.Guest
		}
	}
	ag := widget.SideItem{Key: app.SharingRowAgent, Title: "AI agent", Icon: icon.Bot, Faint: len(st.Share.Panes) == 0}
	if n := len(st.Share.Panes); n > 0 && st.Share.Code != "" {
		ag.Badge, ag.BadgeInk = words.ManyOf(n, "pane", "panes"), widget.ToastSuccessInk
	}
	out = append(out, li, ag, widget.SideItem{Key: spHeadPeople, Title: "People", Heading: true, Plus: "Add a person"})
	for _, pp := range s.People {
		it := widget.SideItem{Key: widget.Key(app.SharingRowPerson + pp.Fingerprint), Title: pp.Name, Icon: icon.UserRound}
		if pp.Remote {
			it.Icon = icon.KeyRound
		}
		out = append(out, it)
	}
	relays := widget.SideItem{Key: app.SharingRowRelays, Title: "Relays", Icon: icon.Server}
	if n := len(st.Serving.Relays); n > 0 {
		relays.Badge, relays.BadgeInk = strconv.Itoa(n), look.Faint
	}
	return append(out, widget.SideItem{Key: spHeadSetUp, Title: "Set up", Heading: true}, relays,
		widget.SideItem{Key: app.SharingRowSSH, Title: "Tunnels with ssh", Icon: icon.SquareTerminal})
}

// shareIcon is a share's icon: a screen for remote access, a share of
// some windows otherwise.
func shareIcon(sh settings.Share) *icon.Icon {
	if sh.ID == settings.EverythingID {
		return icon.Monitor
	}
	return icon.Share2
}

// shareBadge is what the badge at a share's row says, and its ink.
func shareBadge(sh app.ShareState) (string, theme.Token[color.NRGBA]) {
	if !sh.Live {
		return "Off", look.Faint
	}
	waiting := 0
	var names []string
	for _, g := range sh.In {
		if g.Waiting {
			waiting++
		} else {
			names = append(names, g.Name)
		}
	}
	switch {
	case waiting > 0:
		return words.ManyOf(waiting, "waits", "wait"), look.Guest
	case len(names) == 1 && sh.ID != settings.EverythingID:
		return firstWord(names[0]) + " in", look.Guest
	case len(names) > 0:
		return "On · " + strconv.Itoa(len(names)) + " in", widget.ToastSuccessInk
	}
	return "On", widget.ToastSuccessInk
}

// firstWord is the first word of a name.
func firstWord(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return s
}

// guestSub says where somebody in a share came from, and since when.
func guestSub(g app.Guest) string {
	if g.Since.IsZero() {
		return "from " + g.From
	}
	return "since " + g.Since.Format("15:04") + " · from " + g.From
}

// overviewPage says each way in, in a sentence, with its state.
func (p *sharingPane) overviewPage() spPage {
	title := widget.NewLabel("Sharing")
	title.Face, title.Size = widget.BoldFont, spTitle
	parts := []gunim.Node{title, faintLabel("Each way in only ever reaches what it says here.")}
	type card struct {
		badge *widget.Badge
		says  *widget.Label
		state func(app.State) (string, theme.Token[color.NRGBA], string)
	}
	var cards []card
	add := func(ic *icon.Icon, name, row string, sw *widget.Switch, state func(app.State) (string, theme.Token[color.NRGBA], string)) {
		c := card{badge: widget.NewBadge(""), says: widget.NewLabel(""), state: state}
		t := widget.NewLabel(name)
		t.Face = widget.BoldFont
		open := widget.NewButton("Open")
		open.OnClick = func(u *gunim.UI) gunim.Intent { p.pick(row, u); return nil }
		top := []gunim.Node{widget.NewIcon(ic, ""), t, c.badge, widget.NewSpacer()}
		if sw != nil {
			top = append(top, sw)
		}
		top = append(top, open)
		r := widget.Row(top...)
		r.Cross, r.Gap = widget.CrossCenter, settingsButtons
		r.Grow(top[3], 1)
		col := widget.Column(r, c.says)
		col.Cross, col.Gap = widget.CrossStretch, settingsDetail
		parts = append(parts, widget.NewCard(col))
		cards = append(cards, c)
	}
	switches := map[string]*widget.Switch{}
	for _, sh := range p.st.Sharing.Shares {
		id := sh.ID
		sw := widget.NewSwitch("")
		sw.Tooltip = "Turn " + sh.Name + " on or off"
		sw.OnChange = func(on bool, u *gunim.UI) gunim.Intent { return app.TurnShare{ID: id, On: on} }
		switches[id] = sw
		add(shareIcon(sh.Share), sh.Name, app.SharingRowShare+id, sw, func(st app.State) (string, theme.Token[color.NRGBA], string) {
			for _, s := range st.Sharing.Shares {
				if s.ID == id {
					b, ink := shareBadge(s)
					return b, ink, shareSays(s, st.Sharing.People)
				}
			}
			return "", look.Faint, ""
		})
	}
	add(icon.Globe, "Window links", app.SharingRowLinks, nil, func(st app.State) (string, theme.Token[color.NRGBA], string) {
		text, waits := linkChip(p.w.liveLinks())
		says := "Somebody with only a web browser works in one window with you. A link lets in one person, once, and only after you allow them. "
		if text == "" {
			return "Off", look.Faint, says + "No window is shared now."
		}
		ink := widget.ToastSuccessInk
		if waits {
			ink = look.Guest
		}
		return strings.TrimPrefix(text, "Shared · "), ink, says + "Shared now."
	})
	add(icon.Bot, "AI agent", app.SharingRowAgent, nil, func(st app.State) (string, theme.Token[color.NRGBA], string) {
		says := "An agent on this computer reads and types in the panes you pick, and nothing else. It stays on this computer. "
		if n := len(st.Share.Panes); n > 0 && st.Share.Code != "" {
			return words.ManyOf(n, "pane", "panes"), widget.ToastSuccessInk, says + "It has " + words.ManyOf(n, "pane", "panes") + " now."
		}
		return "Off", look.Faint, says + "It has no pane now."
	})
	col := widget.Column(parts...)
	col.Cross, col.Gap = widget.CrossStretch, spRows
	return spPage{node: col, sync: func(st app.State, u *gunim.UI) {
		for _, c := range cards {
			text, ink, says := c.state(st)
			c.badge.Text, c.badge.Ink = text, ink
			c.says.Text = says
		}
		for _, sh := range st.Sharing.Shares {
			if sw := switches[sh.ID]; sw != nil && sw.Checked() != sh.Live {
				sw.SetChecked(sh.Live, u)
			}
		}
		if u != nil {
			u.Invalidate()
		}
	}}
}

// shareSays is a share in a sentence: who reaches what, where, to do
// what, and how it is now.
func shareSays(sh app.ShareState, people []app.Person) string {
	if sh.ID == settings.EverythingID {
		s := "Your own kakel on another computer uses this whole kakel as you: every window, new shells, files and tunnels. Only the keys you allow get in."
		if !sh.Live {
			return s + " It is off."
		}
		var where []string
		if sh.Addr != "" {
			where = append(where, "at "+sh.Addr)
		}
		if sh.Code != "" && sh.RelayHost != "" {
			where = append(where, "through "+sh.RelayHost+" as "+sh.Code)
		}
		if len(where) == 0 {
			return s + " It is on."
		}
		return s + " It is on, " + strings.Join(where, " and ") + "."
	}
	var who []string
	var names []string
	for _, pp := range people {
		if slices.Contains(sh.Who.People, pp.Fingerprint) {
			names = append(names, firstWord(pp.Name))
		}
	}
	who = append(who, names...)
	if sh.Who.Links {
		who = append(who, "anyone with a one-time link")
	}
	if sh.Who.Code {
		who = append(who, "anyone with the code")
	}
	var where []string
	if sh.Where.OnRelay && sh.RelayHost != "" {
		where = append(where, "through "+sh.RelayHost)
	}
	if sh.Where.OnPort && sh.Where.Port != nil {
		where = append(where, "on port "+strconv.Itoa(*sh.Where.Port))
	}
	var s string
	switch n := len(sh.What.Items); {
	case len(who) == 0:
		s = "Nobody can come in yet"
	case sh.What.Everything:
		s = andList(who) + " can use everything, as you"
	case n > 0:
		verb := "watch"
		if sh.May.Type {
			verb = "type in"
		}
		s = andList(who) + " can " + verb + " the " + words.ManyOf(n, "thing you picked", "things you picked")
	default:
		s = andList(who) + " can reach nothing yet"
	}
	if len(where) > 0 {
		s += ", " + strings.Join(where, " and ")
	}
	s += "."
	if sh.Who.Ask {
		s += " kakel asks you first."
	}
	if !sh.Live {
		return s + " It is off."
	}
	in := 0
	for _, g := range sh.In {
		if !g.Waiting {
			in++
		}
	}
	return s + " It is on, with " + words.ManyOf(in, "person", "people") + " in."
}

// andList is a list in words, "A, B and C", its first letter a capital.
func andList(items []string) string {
	s := items[len(items)-1]
	if len(items) > 1 {
		s = strings.Join(items[:len(items)-1], ", ") + " and " + s
	}
	return words.UpperFirst(s)
}

// spStep is a step's heading: its number and what it is.
func spStep(n int, title string) gunim.Node {
	b := widget.NewBadge(strconv.Itoa(n))
	t := widget.NewLabel(title)
	t.Face = widget.BoldFont
	r := widget.Row(b, t)
	r.Cross, r.Gap = widget.CrossCenter, settingsButtons
	return r
}

// spSection is a heading over a card of rows.
func spSection(head gunim.Node, rows ...gunim.Node) gunim.Node {
	col := widget.Column(rows...)
	col.Cross, col.Gap = widget.CrossStretch, spRows
	all := widget.Column(head, widget.NewCard(col))
	all.Cross, all.Gap = widget.CrossStretch, spStepRoom
	return all
}

// spHeading is a plain heading.
func spHeading(title string) gunim.Node {
	t := widget.NewLabel(title)
	t.Face = widget.BoldFont
	return t
}

// spTitleRow is a page's title, with what goes at its end.
func spTitleRow(title *widget.Label, end ...gunim.Node) gunim.Node {
	title.Face, title.Size = widget.BoldFont, spTitle
	kids := append([]gunim.Node{title, widget.NewSpacer()}, end...)
	r := widget.Row(kids...).Grow(kids[1], 1)
	r.Cross, r.Gap = widget.CrossCenter, settingsButtons
	return r
}

// spTick is a box ticked with a line under it saying what it does, and
// what goes at its end.
func spTick(box gunim.Node, detail string, end ...gunim.Node) gunim.Node {
	kids := []gunim.Node{box}
	if detail != "" {
		kids = append(kids, under(faintLabel(detail), spIndent))
	}
	text := widget.Column(kids...)
	text.Cross, text.Gap = widget.CrossStretch, settingsDetail
	all := append([]gunim.Node{text}, end...)
	r := widget.Row(all...).Grow(text, 1)
	r.Cross, r.Gap = widget.CrossCenter, settingsControl
	return r
}

// guestList lists who is in a share now, each with Disconnect, growing
// in and shrinking out as they come and go.
type guestList struct {
	list *widget.List
	none *widget.Fold
	node gunim.Node
}

func newGuestList() *guestList {
	g := &guestList{list: widget.NewList(), none: widget.NewFold(faintLabel("Nobody is in now."), true)}
	g.node = folded(g.none, g.list)
	return g
}

// guestRow is one person in a share now.
type guestRow struct {
	name, sub *widget.Label
	off       *widget.Button
	node      *widget.Flex
}

// Children implements [gunim.Composite].
func (r *guestRow) Children() []gunim.Node { return []gunim.Node{r.node} }

// Layout implements [gunim.Node].
func (r *guestRow) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	k := kids.At(0)
	s := k.Layout(c)
	k.Place(geom.Point{})
	return s
}

// Paint implements [gunim.Node].
func (r *guestRow) Paint(p *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	kids.At(0).Paint(p)
}

func (g *guestList) sync(in []app.Guest, u *gunim.UI) {
	g.none.SetOpen(len(in) == 0, u)
	widget.Sync(g.list, u, in, func(x app.Guest) widget.Key { return widget.Key(x.ID) },
		func(x app.Guest) *guestRow {
			r := &guestRow{name: widget.NewLabel(""), sub: faintLabel(""), off: widget.NewButton("Disconnect")}
			id := x.ID
			r.off.OnClick = func(*gunim.UI) gunim.Intent { return app.KickGuest{ID: id} }
			text := widget.Column(r.name, r.sub)
			text.Cross, text.Gap = widget.CrossStretch, settingsDetail
			r.node = widget.Row(widget.NewIcon(icon.UserRound, ""), text, r.off).Grow(text, 1)
			r.node.Cross, r.node.Gap = widget.CrossCenter, settingsButtons
			return r
		},
		func(r *guestRow, x app.Guest, _ *gunim.UI) {
			r.name.Text = x.Name
			sub := guestSub(x)
			if x.Via != "" {
				sub += " · by " + viaSaid(x.Via)
			}
			if x.Waiting {
				sub += " · waiting for you to allow them"
			}
			r.sub.Text = sub
		})
}

// viaSaid is how somebody came in, in a few words.
func viaSaid(v any) string {
	switch fmt.Sprint(v) {
	case "person":
		return "their key"
	case "link":
		return "a link"
	case "code":
		return "the code"
	}
	return "remote access"
}
