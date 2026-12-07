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
// A page is built when its row is picked, and only then. Everything else,
// a switch flipped, a person added, a window opened, somebody coming in,
// is shown in place by the page's sync: lists grow and shrink their rows,
// switches and choices move to their new state, and what is typed and
// where the page is scrolled stay.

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
	// spMays is the room between a pane's permission boxes, and
	// spRuleRoom round the line between two windows on the agent's page.
	spMays     = theme.Length("kakel.sharing.mays", 12)
	spRuleRoom = theme.Insets("kakel.sharing.rule", geom.Insets{Top: 6, Bottom: 10})
	// spFolders is the room above the folders a share gives, under its
	// windows and panes.
	spFolders = theme.Insets("kakel.sharing.folders", geom.Insets{Top: 12})
	// spFolderRow is the room about each folder a share gives.
	spFolderRow = theme.Insets("kakel.sharing.folder", geom.Insets{Left: 28, Top: 4, Bottom: 4})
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
	// shown is the row the page was built for: a state that does not
	// change it syncs the page in place.
	shown string
	page  spPage
	// addFor is the share a person being added goes into.
	addFor string
	// chips are the people's chips on a share's page, while it shows.
	chips *peopleChips
	// anyOn says something is shared, or somebody is in.
	anyOn bool
	rowAt int
	st    app.State
}

func newSharingPane(w *Window, id string) *sharingPane {
	p := &sharingPane{w: w, id: id, sel: app.SharingRowOverview}
	p.stopAll = widget.NewButton("Stop all sharing")
	p.stopAll.Icon, p.stopAll.Kind = icon.Power, widget.ButtonDanger
	p.stopAll.Tooltip = "Turn off remote access, every share, every link and " + settings.AgentName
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
	// Narrow, the page comes in over the list, as for a row clicked.
	p.side.SetPageOpen(true, u)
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
				p.side.SetPageOpen(true, u)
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
	if p.shown == p.sel {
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
	p.shown = p.sel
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

// build makes the page of the row picked.
func (p *sharingPane) build(u *gunim.UI) spPage {
	switch {
	case p.sel == app.SharingRowShare+settings.EverythingID:
		return p.remotePage()
	case p.isAgent(strings.TrimPrefix(p.sel, app.SharingRowShare)):
		return p.agentPage(strings.TrimPrefix(p.sel, app.SharingRowShare))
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
	}
	return p.overviewPage()
}

// isAgent says the share with id is an agent share.
func (p *sharingPane) isAgent(id string) bool {
	_, ok := p.st.AgentShare(id)
	return ok && id != ""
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
	live := p.w.allLiveLinks()
	links := len(live)
	if links > 0 {
		on++
	}
	p.anyOn = on > 0 || in > 0
	head := widget.SideItem{Key: app.SharingRowOverview, Title: "Sharing", Icon: icon.Share2, Head: true,
		Sub: words.ManyOf(on, "way in on", "ways in on") + " · " + words.ManyOf(in, "person in", "people in")}
	out := []widget.SideItem{head, {Key: spHeadShares, Title: "Shares", Heading: true, Plus: "Add a share"}}
	for _, sh := range s.Shares {
		it := widget.SideItem{Key: widget.Key(app.SharingRowShare + sh.ID), Title: sh.Name, Icon: shareIcon(sh.Share)}
		it.Badge, it.BadgeInk = shareBadge(sh)
		if ag, ok := st.AgentShare(sh.ID); ok && sh.ForAgent() && ag.On {
			it.Badge = agentBadge(ag)
		}
		it.Faint = !sh.Live
		out = append(out, it)
		for _, g := range sh.In {
			key := spIn + sh.ID + ":" + g.ID
			gi := widget.SideItem{Key: widget.Key(key), Title: g.Name, Sub: guestSub(g), Icon: icon.UserRound, Indent: 1,
				Buttons: []widget.SideButton{{Icon: icon.X, Tooltip: "Disconnect " + g.Name + ". " + comeBackSays(g)}}}
			if g.Waiting {
				gi.Badge, gi.BadgeInk = "Waiting", look.Guest
			}
			id := g.ID
			p.actions[key] = []func(*gunim.UI) gunim.Intent{func(*gunim.UI) gunim.Intent { return app.KickGuest{ID: id} }}
			out = append(out, gi)
		}
	}
	li := widget.SideItem{Key: app.SharingRowLinks, Title: "Window links", Icon: icon.Globe, Faint: links == 0}
	if text, waits := linkChip(live); text != "" {
		li.Badge, li.BadgeInk = strings.TrimPrefix(text, "Shared · "), widget.ToastSuccessInk
		if waits {
			li.BadgeInk = look.Guest
		}
	}
	out = append(out, li, widget.SideItem{Key: spHeadPeople, Title: "People", Heading: true, Plus: "Add a person"})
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

// shareIcon is a share's icon: a screen for remote access, a robot for
// an agent share, a share of some windows otherwise.
func shareIcon(sh settings.Share) *icon.Icon {
	switch {
	case sh.ID == settings.EverythingID:
		return icon.Monitor
	case sh.ForAgent():
		return icon.Bot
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

// overviewPage says each way in, in a sentence, with its state. The
// shares' cards are a list: a share added grows in, one removed shrinks
// out.
func (p *sharingPane) overviewPage() spPage {
	title := widget.NewLabel("Sharing")
	title.Face, title.Size = widget.BoldFont, spTitle
	type static struct {
		c     *wayCard
		state func(app.State) (string, theme.Token[color.NRGBA], string)
	}
	var fixed []static
	add := func(ic *icon.Icon, name, row string, state func(app.State) (string, theme.Token[color.NRGBA], string)) gunim.Node {
		c := p.newWayCard(ic, name, row, nil)
		fixed = append(fixed, static{c, state})
		return c
	}
	shares := widget.NewList()
	links := add(icon.Globe, "Window links", app.SharingRowLinks, func(st app.State) (string, theme.Token[color.NRGBA], string) {
		text, waits := linkChip(p.w.allLiveLinks())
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
	col := widget.Column(title, faintLabel("Each way in only ever reaches what it says here."), shares, links)
	col.Cross, col.Gap = widget.CrossStretch, spRows
	return spPage{node: col, sync: func(st app.State, u *gunim.UI) {
		people := st.Sharing.People
		widget.Sync(shares, u, st.Sharing.Shares, func(sh app.ShareState) widget.Key { return widget.Key(sh.ID) },
			func(sh app.ShareState) *wayCard {
				id := sh.ID
				sw := widget.NewSwitch("")
				sw.OnChange = func(on bool, u *gunim.UI) gunim.Intent { return app.TurnShare{ID: id, On: on} }
				c := p.newWayCard(shareIcon(sh.Share), sh.Name, app.SharingRowShare+id, sw)
				c.show(sh, people, st, nil)
				return c
			},
			func(c *wayCard, sh app.ShareState, u *gunim.UI) { c.show(sh, people, st, u) })
		for _, f := range fixed {
			text, ink, says := f.state(st)
			f.c.badge.Text, f.c.badge.Ink = text, ink
			f.c.says.Text = says
		}
		if u != nil {
			u.Invalidate()
		}
	}}
}

// wayCard is a way in on the overview: its name, a badge, a sentence,
// and a switch for a share.
type wayCard struct {
	held
	name, says *widget.Label
	badge      *widget.Badge
	sw         *widget.Switch
}

func (p *sharingPane) newWayCard(ic *icon.Icon, name, row string, sw *widget.Switch) *wayCard {
	c := &wayCard{name: widget.NewLabel(name), says: widget.NewLabel(""), badge: widget.NewBadge(""), sw: sw}
	c.name.Face = widget.BoldFont
	// The name and the sentence fade to new words, as the badge does.
	c.name.Fades, c.says.Fades = true, true
	open := widget.NewButton("Open")
	open.OnClick = func(u *gunim.UI) gunim.Intent { p.pick(row, u); return nil }
	top := []gunim.Node{widget.NewIcon(ic, ""), c.name, c.badge, widget.NewSpacer()}
	if sw != nil {
		top = append(top, sw)
	}
	top = append(top, open)
	r := widget.Row(top...)
	r.Cross, r.Gap = widget.CrossCenter, settingsButtons
	r.Grow(top[3], 1)
	col := widget.Column(r, c.says)
	col.Cross, col.Gap = widget.CrossStretch, settingsDetail
	c.node = widget.NewCard(col)
	return c
}

// show shows share sh on the card.
func (c *wayCard) show(sh app.ShareState, people []app.Person, st app.State, u *gunim.UI) {
	c.name.Text = sh.Name
	c.badge.Text, c.badge.Ink = shareBadge(sh)
	c.says.Text = shareSays(sh, people)
	if ag, ok := st.AgentShare(sh.ID); ok && sh.ForAgent() {
		if ag.On {
			c.badge.Text = agentBadge(ag)
		}
		c.says.Text = agentSays(ag)
	}
	if c.sw != nil {
		c.sw.Tooltip = "Turn " + sh.Name + " on or off"
		setOn(c.sw, sh.Live, u)
	}
}

// held is a row of a list: the node it shows, and what it updates.
type held struct{ node gunim.Node }

// Children implements [gunim.Composite].
func (h *held) Children() []gunim.Node { return []gunim.Node{h.node} }

// Layout implements [gunim.Node].
func (h *held) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	k := kids.At(0)
	s := k.Layout(c)
	k.Place(geom.Point{})
	return s
}

// Paint implements [gunim.Node].
func (h *held) Paint(p *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	kids.At(0).Paint(p)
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
	picked, folders := 0, 0
	for _, it := range sh.What.Items {
		switch {
		case it.Kind != settings.ItemFolder:
			picked++
		case it.Machine == "" && folderMay(sh.Share, it) > 0:
			folders++
		}
	}
	switch {
	case len(who) == 0:
		s = "Nobody can come in yet"
	case sh.What.Everything:
		s = andList(who) + " can use everything, as you"
	case picked > 0 || folders > 0:
		var can []string
		if picked > 0 {
			verb := "watch"
			if sh.May.Type {
				verb = "type in"
			}
			can = append(can, verb+" the "+words.ManyOf(picked, "thing you picked", "things you picked"))
		}
		if folders > 0 {
			can = append(can, "open "+words.ManyOf(folders, "folder", "folders"))
		}
		s = andList(who) + " can " + strings.Join(can, " and ")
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
	held
	name, sub *widget.Label
	off       *widget.Button
}

func newGuestRow(x app.Guest) *guestRow {
	r := &guestRow{name: widget.NewLabel(""), sub: faintLabel(""), off: widget.NewButton("Disconnect")}
	// The line under fades to new words, as one waiting is let in.
	r.sub.Fades = true
	id := x.ID
	r.off.OnClick = func(*gunim.UI) gunim.Intent { return app.KickGuest{ID: id} }
	text := widget.Column(r.name, r.sub)
	text.Cross, text.Gap = widget.CrossStretch, settingsDetail
	row := widget.Row(widget.NewIcon(icon.UserRound, ""), text, r.off).Grow(text, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	r.node = row
	r.show(x)
	return r
}

// show shows x on the row.
func (r *guestRow) show(x app.Guest) {
	r.name.Text = x.Name
	sub := guestSub(x)
	if x.Via != "" {
		sub += " · by " + viaSaid(x.Via)
	}
	if x.Waiting {
		sub += " · waiting for you to allow them"
	}
	r.sub.Text = sub
	r.off.Tooltip = comeBackSays(x)
}

func (g *guestList) sync(in []app.Guest, u *gunim.UI) {
	g.none.SetOpen(len(in) == 0, u)
	widget.Sync(g.list, u, in, func(x app.Guest) widget.Key { return widget.Key(x.ID) },
		newGuestRow, func(r *guestRow, x app.Guest, _ *gunim.UI) { r.show(x) })
}

// comeBackSays says whether somebody disconnected can come back: one of
// a share's people can, while still among them; a link or the code
// lets nobody back in; remote access lets in the keys that have it.
func comeBackSays(g app.Guest) string {
	switch fmt.Sprint(g.Via) {
	case "person":
		return "They can come back while they are among this share's people."
	case "link", "code":
		return "They can't come back by the same link or code."
	}
	return "They can connect again while their key has remote access."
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

// agentSays is an agent share in a sentence, and how it is now.
func agentSays(sh app.Share) string {
	says := "An agent on this computer reads and types in the panes you pick, from any window. It stays on this computer. "
	switch n := len(sh.Panes); {
	case !sh.On && n > 0:
		return says + "It is off, keeping its " + words.ManyOf(n, "pane", "panes") + " and its code."
	case !sh.On:
		return says + "It is off."
	case n == 0:
		return says + "It is on, with no pane now."
	}
	return says + "It has " + words.ManyOf(len(sh.Panes), "pane", "panes") + " now."
}

// agentBadge is what an agent share's badge says while it is on: how
// many panes it has, or On with none.
func agentBadge(sh app.Share) string {
	if n := len(sh.Panes); n > 0 {
		return words.ManyOf(n, "pane", "panes")
	}
	return "On"
}
