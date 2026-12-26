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
	spHeadKakels = "head:kakels"
	// spKakel starts the row of a kakel of the network, before its
	// device ID.
	spKakel = "kakel:"
	// spIn starts a row of someone in a share now: the share's id, a
	// colon, and theirs.
	spIn = "in:"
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
	// shownAgent says the page shown was built for an agent's share: one
	// that turns into a share for people, or back, is built again.
	shownAgent bool
	page       spPage
	// head is the head of a share's page while one shows, and body the
	// page under it, which fades to the other kind as the share turns
	// into an agent's or back, the head staying still.
	head *shareHead
	body *widget.Pages
	// addFor is the share a person being added goes into.
	addFor string
	// chips are the people's chips on a share's page, while it shows.
	chips *peopleChips
	// anyOn says something is shared, or somebody is in.
	anyOn bool
	rowAt int
	st    app.State
	// edits are the changes its pages asked of the app, for their
	// controls to wait for.
	edits edits
}

func newSharingPane(w *Window, id string) *sharingPane {
	p := &sharingPane{w: w, id: id, sel: app.SharingRowOverview}
	p.stopAll = widget.NewButton("Stop all sharing")
	p.stopAll.Icon, p.stopAll.Kind = icon.Power, widget.ButtonQuietDanger
	p.stopAll.Tooltip = "Turn off " + settings.EverythingName + ", every other share, every link and " + settings.AgentName
	p.stopAll.OnClick = countedDo(&p.edits, func(u *gunim.UI) gunim.Intent { return app.StopAllSharing{} })
	foot := widget.Row(p.stopAll)
	foot.Cross = widget.CrossStretch
	p.side = widget.NewSidePages(foot)
	// Each page shows its title: narrow, the bar over it names Sharing,
	// where Back goes.
	p.side.Label, p.side.PageTitles = "Sharing", true
	// Each page's scroller holds the room round it.
	p.side.PagePad = theme.Fixed(geom.Insets{})
	p.side.OnSelect = func(k widget.Key, u *gunim.UI) gunim.Intent {
		p.pick(string(k), u)
		return nil
	}
	p.side.OnPlus = func(k widget.Key, u *gunim.UI) gunim.Intent {
		switch string(k) {
		case spHeadShares:
			// A share at once, its page open, its name made up until
			// one is typed.
			p.send(app.AddShare{}, u)
		case spHeadPeople:
			p.addFor = ""
			p.pick(app.SharingRowAddPerson, u)
		}
		return nil
	}
	p.side.OnButton = func(k widget.Key, i int, u *gunim.UI) gunim.Intent {
		if acts := p.actions[string(k)]; i < len(acts) {
			in := acts[i](u)
			p.edits.sent(in)
			return in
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

// send sends in from the pane, and is the count of it: see [edits.sent].
func (p *sharingPane) send(in gunim.Intent, u *gunim.UI) uint64 {
	n := p.edits.sent(in)
	u.Send(p.side, in)
	return n
}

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
	p.edits.see(st.Sharing.Edits)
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
				p.send(app.SharingRowShown{Pane: p.id}, u)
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
	adding := p.sel == app.SharingRowAddPerson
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
	agent := strings.HasPrefix(p.sel, app.SharingRowShare) && p.isAgent(strings.TrimPrefix(p.sel, app.SharingRowShare))
	if p.shown == p.sel && p.shownAgent == agent {
		if p.page.sync != nil {
			p.page.sync(p.st, u)
		}
		return
	}
	if p.shown == p.sel && p.head != nil && p.body != nil {
		// The same share, turned into an agent's or back: its head
		// stays, and the page under it fades out, then the new one in.
		p.shownAgent = agent
		p.page = p.build(u)
		p.page.sync(p.st, nil)
		p.body.Show(p.page.node, geom.Point{}, u)
		return
	}
	p.shown, p.shownAgent = p.sel, agent
	p.head, p.body = nil, nil
	p.page = p.build(u)
	if p.page.sync != nil {
		p.page.sync(p.st, nil)
	}
	at := p.sel
	switch at {
	case app.SharingRowAddPerson:
		at = spHeadPeople
	}
	node := p.page.node
	if p.head != nil {
		p.body = widget.NewPages(node)
		p.body.InTurn = true
		node = folded(p.head.node, p.body)
	}
	// The scroller holds the page's room, its bar in the room at the
	// right rather than inside it, and keeps the bar clear of the page's
	// controls.
	sc := widget.NewScroll(pageColumn(node))
	sc.Gutter, sc.Padding = true, widget.SidePagePad
	p.side.Show(sc, widget.Key(at), u)
}

// shareHead is the head of share id's page, made as its page is first
// built, and kept while the page shows.
func (p *sharingPane) shareHead(id, name string) *shareHead {
	if p.head == nil {
		p.head = newShareHead(&p.edits, id, name)
	}
	return p.head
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
	case p.sel == app.SharingRowAddPerson:
		return p.addPersonPage()
	case p.sel == app.SharingRowRelays:
		return p.relaysPage()
	case p.sel == app.SharingRowSSH:
		return p.sshPage()
	case strings.HasPrefix(p.sel, spKakel):
		return p.kakelPage(strings.TrimPrefix(p.sel, spKakel))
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
	out = append(out, widget.SideItem{Key: spHeadPeople, Title: "People", Heading: true, Plus: "Add a person"})
	for _, pp := range s.People {
		it := widget.SideItem{Key: widget.Key(app.SharingRowPerson + pp.Fingerprint), Title: pp.Name, Icon: icon.UserRound}
		if pp.Remote {
			it.Icon = icon.KeyRound
		}
		out = append(out, it)
	}
	out = append(out, kakelPeople(st.Network.Devices)...)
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
	// One colour, and one wording, for each state, on every share: on,
	// someone in, and amber only while someone waits for you, saying who
	// is in already too.
	switch {
	case waiting > 0:
		says := strconv.Itoa(waiting) + " waiting"
		if len(names) > 0 {
			says = strconv.Itoa(len(names)) + " in · " + says
		}
		return says, look.Guest
	case len(names) > 0:
		return "On · " + strconv.Itoa(len(names)) + " in", widget.Accent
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
	// Someone waiting has only just come, and their row has the Waiting
	// badge beside the line: where from is all it says.
	if g.Since.IsZero() || g.Waiting {
		return "from " + g.From
	}
	return "since " + g.Since.Format("15:04") + " · from " + g.From
}

// overviewPage says each way in, in a sentence, with its state. The
// shares' cards are a list: a share added grows in, one removed shrinks
// out.
func (p *sharingPane) overviewPage() spPage {
	shares := widget.NewList()
	col := widget.Column(pageHead(widget.NewLabel("Sharing"), nil), faintLabel("Each way in only ever reaches what it says here."), shares)
	col.Cross, col.Gap = widget.CrossStretch, widget.DialogGap
	return spPage{node: col, sync: func(st app.State, u *gunim.UI) {
		people := st.Sharing.People
		widget.Sync(shares, u, st.Sharing.Shares, func(sh app.ShareState) widget.Key { return widget.Key(sh.ID) },
			func(sh app.ShareState) *wayCard {
				id := sh.ID
				sw := widget.NewSwitch("")
				sw.OnChange = counted(&p.edits, func(on bool, u *gunim.UI) gunim.Intent { return app.TurnShare{ID: id, On: on} })
				c := p.newWayCard(shareIcon(sh.Share), sh.Name, app.SharingRowShare+id, sw)
				c.show(sh, people, st, nil)
				return c
			},
			func(c *wayCard, sh app.ShareState, u *gunim.UI) { c.show(sh, people, st, u) })
		if u != nil {
			u.Invalidate()
		}
	}}
}

// wayCard is a way in on the overview: its name, its state in a
// badge, its switch and Open; a short line where something needs
// saying, as a relay not reached; and three facts to scan: where, who
// and what.
type wayCard struct {
	held
	name  *widget.Label
	badge *widget.Badge
	sw    *widget.Switch
	note  *widget.Label
	noted *widget.Fold
	facts *facts
}

func (p *sharingPane) newWayCard(ic *icon.Icon, name, row string, sw *widget.Switch) *wayCard {
	c := &wayCard{name: widget.NewLabel(name), badge: stateBadge(), sw: sw, note: faintLabel(""), facts: newFacts("Where", "Who", "What")}
	c.name.Face = widget.BoldFont
	// The name and the note fade to new words, as the badge does.
	c.name.Fades, c.note.Fades = true, true
	c.noted = widget.NewFold(c.note, false)
	open := widget.NewButton("Open")
	open.Small = true
	open.OnClick = func(u *gunim.UI) gunim.Intent { p.pick(row, u); return nil }
	top := []gunim.Node{widget.NewIcon(ic, ""), c.name, c.badge, widget.NewSpacer()}
	if sw != nil {
		top = append(top, sw)
	}
	top = append(top, open)
	r := widget.Row(top...)
	r.Cross, r.Gap = widget.CrossCenter, settingsButtons
	r.Grow(top[3], 1)
	col := widget.Column(r, c.noted, under(c.facts.form, belowPad))
	col.Cross, col.Gap = widget.CrossStretch, settingsDetail
	c.node = widget.NewCard(col)
	return c
}

// show shows share sh on the card.
func (c *wayCard) show(sh app.ShareState, people []app.Person, st app.State, u *gunim.UI) {
	c.name.Text = sh.Name
	c.badge.Text, c.badge.Ink = shareBadge(sh)
	f := shareFacts(sh, people)
	if ag, ok := st.AgentShare(sh.ID); ok && sh.ForAgent() {
		if ag.On {
			c.badge.Text = agentBadge(ag)
		}
		f = agentFacts(ag)
	}
	c.note.Text = f.note
	c.noted.SetOpen(f.note != "", u)
	c.facts.show(f.where, f.who, f.what)
	if c.sw != nil {
		c.sw.Tooltip = "Turn " + sh.Name + " on or off"
		setOn(c.sw, sh.Live, u)
	}
}

// wayFacts are a way in, as its card says it: where it is reached,
// who may come in and what they get, each in a few words, and a note
// where something needs saying.
type wayFacts struct{ where, who, what, note string }

// shareFacts are share sh's facts, the people among people.
func shareFacts(sh app.ShareState, people []app.Person) wayFacts {
	var f wayFacts
	var where []string
	if sh.ID == settings.EverythingID {
		if sh.RelayHost != "" && sh.Where.OnRelay {
			where = append(where, sh.RelayHost)
		}
		if sh.Addr != "" {
			where = append(where, sh.Addr)
		} else if sh.Where.OnPort {
			where = append(where, "a port here")
		}
		keys := 0
		for _, pp := range people {
			if pp.Remote {
				keys++
			}
		}
		who := []string{words.ManyOf(keys, "key", "keys")}
		if sh.Who.Links {
			who = append(who, "one-time links")
		}
		f.where, f.who, f.what = orNone(where, "Nowhere yet"), strings.Join(who, ", "), "All windows, shells, files and tunnels, as you"
		f.note = troubleNote(sh)
		return f
	}
	if sh.Where.OnRelay && sh.RelayHost != "" {
		where = append(where, sh.RelayHost)
	}
	if sh.Where.OnPort && sh.Where.Port != nil {
		where = append(where, "port "+strconv.Itoa(*sh.Where.Port))
	}
	var who []string
	for _, pp := range people {
		if slices.Contains(sh.Who.People, pp.Fingerprint) {
			who = append(who, firstWord(pp.Name))
		}
	}
	if sh.Who.Links {
		who = append(who, "one-time links")
	}
	if sh.Who.Code {
		who = append(who, "the code")
	}
	picked, folders := 0, 0
	for _, it := range sh.What.Items {
		switch {
		case it.Kind != settings.ItemFolder:
			picked++
		case it.Machine == "" && folderMay(sh.Share, it) > 0:
			folders++
		}
	}
	verb := "to watch"
	if sh.May.Type {
		verb = "to type in"
	}
	switch {
	case sh.What.Everything:
		f.what = "Everything, as you"
	case picked > 0 || folders > 0:
		var got []string
		if picked > 0 {
			got = append(got, words.ManyOf(picked, "window or pane", "windows and panes")+" "+verb)
		}
		if folders > 0 {
			got = append(got, words.ManyOf(folders, "folder", "folders"))
		}
		f.what = strings.Join(got, " · ")
	default:
		f.what = "Nothing picked yet"
	}
	f.where, f.who = orNone(where, "Nowhere yet"), orNone(who, "Nobody yet")
	switch {
	case troubleNote(sh) != "":
		f.note = troubleNote(sh)
	case sh.Who.Ask && len(who) > 0:
		f.note = "kakel asks you before anyone gets in."
	}
	return f
}

// troubleNote says what keeps share sh from being reached, while it is
// on, or "".
func troubleNote(sh app.ShareState) string {
	switch {
	case !sh.Live || sh.RelayHost == "" || !sh.Where.OnRelay:
		return ""
	case sh.Trouble != "":
		return "The relay is not reached: " + sh.Trouble
	case !sh.Reached:
		return "Reaching the relay…"
	}
	return ""
}

// agentFacts are agent share sh's facts.
func agentFacts(sh app.Share) wayFacts {
	f := wayFacts{where: "This computer" + besideHere(sh), who: "An agent, with its code", what: words.ManyOf(len(sh.Panes), "pane", "panes")}
	if len(sh.Panes) == 0 {
		f.what = "No pane yet"
	}
	return f
}

// orNone is parts in a list, or none where there are none.
func orNone(parts []string, none string) string {
	if len(parts) == 0 {
		return none
	}
	return strings.Join(parts, ", ")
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

// guestList lists who is in a share now, each with Disconnect, growing
// in and shrinking out as they come and go.
type guestList struct {
	e    *edits
	list *widget.List
	none *widget.Fold
	node gunim.Node
}

func newGuestList(e *edits) *guestList {
	g := &guestList{e: e, list: widget.NewList(), none: widget.NewFold(faintLabel("Nobody is in now."), true)}
	g.node = folded(g.none, g.list)
	return g
}

// guestRow is one person in a share now.
type guestRow struct {
	held
	name, sub *widget.Label
	off       *widget.Button
}

func newGuestRow(e *edits, x app.Guest) *guestRow {
	r := &guestRow{name: widget.NewLabel(""), sub: faintLabel(""), off: widget.NewButton("Disconnect")}
	// The line under fades to new words, as one waiting is let in.
	r.sub.Fades = true
	id := x.ID
	r.off.OnClick = countedDo(e, func(*gunim.UI) gunim.Intent { return app.KickGuest{ID: id} })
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
		func(x app.Guest) *guestRow { return newGuestRow(g.e, x) }, func(r *guestRow, x app.Guest, _ *gunim.UI) { r.show(x) })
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
	return "They can connect again while their key may use " + settings.EverythingShare + "."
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
	return "a key let into " + settings.EverythingShare
}

// agentBadge is what an agent share's badge says while it is on: how
// many panes it has, or On with none.
func agentBadge(sh app.Share) string {
	if n := len(sh.Panes); n > 0 {
		return words.ManyOf(n, "pane", "panes")
	}
	return "On"
}
