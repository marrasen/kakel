package view

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
	"github.com/marrasen/kakel/words"
)

// A share's page: its name and switch, then the four steps, where they
// reach it, who may come in, what they get and what they may do; then
// sizes, keeping a seat while away, and who is in now. A switch or a
// choice is kept as it is made; what is typed has a Save of its own.

// awayChoices are the times a seat is kept for someone away, by the
// share's AwayMinutes.
var awayChoices = []struct {
	title   string
	minutes int
}{{"30 minutes", 0}, {"8 hours", 8 * 60}, {"Until I stop", -1}}

// awayAt is the place of minutes among awayChoices.
func awayAt(minutes int) int {
	return max(0, slices.IndexFunc(awayChoices, func(c struct {
		title   string
		minutes int
	}) bool {
		return c.minutes == minutes
	}))
}

// edit is the intent that changes share id as change says.
func edit(id string, change func(*settings.Share)) gunim.Intent {
	return app.EditShare{ID: id, Edit: change}
}

// typed is a line typed and kept with its own Save, which grows in
// beside it once the line says something new, and goes once it is kept.
type typed struct {
	field *widget.TextField
	save  *widget.Button
	// saving is the fold Save grows in and out in.
	saving *widget.Fold
	kept   string
	node   gunim.Node
}

// typedSave is the room between a typed line and its Save.
var typedSave = theme.Insets("kakel.sharing.save", geom.Insets{Left: 8})

// newTyped makes a line kept by keep, as wide as width.
func newTyped(placeholder string, width float32, keep func(s string, u *gunim.UI)) *typed {
	t := &typed{field: widget.NewTextField(), save: widget.NewButton("Save")}
	t.field.Placeholder = placeholder
	t.saving = widget.NewFold(under(t.save, typedSave), false)
	t.saving.Axis = widget.Horizontal
	t.changed(false, nil)
	commit := func(u *gunim.UI) {
		s := strings.TrimSpace(t.field.Text())
		if s == t.kept {
			return
		}
		t.changed(false, u)
		keep(s, u)
		u.Invalidate()
	}
	t.save.OnClick = func(u *gunim.UI) gunim.Intent { commit(u); return nil }
	t.field.OnChange = func(s string, u *gunim.UI) gunim.Intent {
		t.changed(strings.TrimSpace(s) != t.kept, u)
		u.Invalidate()
		return nil
	}
	t.field.Keys = enterKeys(commit)
	// The line and its Save together are as wide as width, the line
	// giving Save its room as it grows in.
	r := widget.Row(t.field, t.saving).Grow(t.field, 1)
	r.Cross, r.Gap, r.PartGaps = widget.CrossCenter, noGap, true
	t.node = widget.NewSized(r, width, 0)
	return t
}

// changed shows Save while the line says something not kept yet.
func (t *typed) changed(differs bool, u *gunim.UI) {
	t.save.Disabled = !differs
	t.saving.SetOpen(differs, u)
}

// show shows s as what is kept, unless something else is typed there.
func (t *typed) show(s string, u *gunim.UI) {
	was, now := t.kept, strings.TrimSpace(t.field.Text())
	t.kept = s
	if now == was || now == s {
		if t.field.Text() != s {
			t.field.SetText(s, u)
		}
		t.changed(false, u)
		return
	}
	t.changed(true, u)
}

// sharePage is the page of the share with id.
func (p *sharingPane) sharePage(id string) spPage {
	sh0, _ := p.share(id)
	send := func(in gunim.Intent, u *gunim.UI) { p.send(in, u) }
	title := widget.NewLabel(sh0.Name)
	on := widget.NewSwitch("")
	on.Tooltip = "Turn " + sh0.Name + " on or off"
	on.OnChange = func(v bool, u *gunim.UI) gunim.Intent { return app.TurnShare{ID: id, On: v} }
	status := faintLabel("")
	name := newTyped("Name", spPickWidth.Get(nil), func(s string, u *gunim.UI) {
		if s == "" {
			p.w.toast(widget.Toast{Title: "Enter a name", Kind: widget.ToastError}, u)
			return
		}
		send(edit(id, func(sh *settings.Share) { sh.Name = s }), u)
	})

	// 1: where they reach it. The relays, and the machines to go
	// through, are those listed now, as the lists change under the page.
	relayBox, portBox := widget.NewCheckbox("A relay"), widget.NewCheckbox("A port here")
	relays := p.st.Serving.Relays
	relayPick := widget.NewDropdown(widget.Labels(relayLabels(relays)...))
	relayPick.Label = "Relay"
	via, viaIDs := p.w.throughPicker(machines.ID(sh0.Where.RelayVia))
	via.Label = "Reach the relay through"
	noRelays := faintLabel("Add a relay under Set up › Relays first.")
	relayBox.OnChange = func(v bool, u *gunim.UI) gunim.Intent {
		if v && len(relays) == 0 {
			relayBox.SetChecked(false, u)
			p.pick(app.SharingRowRelays, u)
			return nil
		}
		return edit(id, func(sh *settings.Share) {
			sh.Where.OnRelay = v
			if v && sh.Where.Relay == "" && len(relays) > 0 {
				r := relays[max(0, relayPick.Selected())]
				sh.Where.Relay, sh.Where.RelayVia = r.ID, string(r.Via)
			}
		})
	}
	relayPick.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		if i < 0 || i >= len(relays) {
			return nil
		}
		r := relays[i]
		return edit(id, func(sh *settings.Share) { sh.Where.Relay, sh.Where.RelayVia = r.ID, string(r.Via) })
	}
	via.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		v := viaIDs[max(0, min(i, len(viaIDs)-1))]
		return edit(id, func(sh *settings.Share) { sh.Where.RelayVia = string(v) })
	}
	reach := widget.NewDropdown(widget.Labels("This computer only", "All networks"))
	reach.Label = "Listen on"
	reach.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		return edit(id, func(sh *settings.Share) {
			sh.Where.Reach = settings.ReachHere
			if i == 1 {
				sh.Where.Reach = settings.ReachAnywhere
			}
		})
	}
	port := newTyped("Port", spPortWidth.Get(nil), func(s string, u *gunim.UI) {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 65535 {
			p.w.toast(widget.Toast{Title: "Invalid port", Body: "Enter a port from 1 to 65535.", Kind: widget.ToastError}, u)
			return
		}
		send(edit(id, func(sh *settings.Share) { sh.Where.Port = &n }), u)
	})
	portBox.OnChange = func(v bool, u *gunim.UI) gunim.Intent {
		return edit(id, func(sh *settings.Share) {
			sh.Where.OnPort = v
			if v && sh.Where.Port == nil {
				n := remote.ServePort + 1
				for _, other := range p.st.Sharing.Shares {
					if other.Where.Port != nil && *other.Where.Port >= n {
						n = *other.Where.Port + 1
					}
				}
				sh.Where.Port = &n
			}
		})
	}
	viaFold := spThrough(via, viaIDs)
	relayMore := widget.NewFold(spOptions(spOption("Relay", relayPick), viaFold), sh0.Where.OnRelay && len(relays) > 0)
	portMore := widget.NewFold(spOptions(spOption("Port", port.node), spOption("Listen on", reach)), sh0.Where.OnPort)
	noRelaysMore := widget.NewFold(under(noRelays, spIndent), len(relays) == 0)
	where := spBlocks(spStep(1, "Where they reach it"),
		folded(spTick(relayBox, "From anywhere. The relay passes the bytes along and cannot read them."), relayMore, noRelaysMore),
		folded(spTick(portBox, "Same network, or a VPN such as Tailscale."), portMore))

	// 2: who may come in. A person let in grows in as a chip, one taken
	// out shrinks out, and the menu offers whoever is not in yet.
	var addable []app.Person
	addPerson := widget.NewMenuButton("Add a person", nil)
	addPerson.Icon = icon.Plus
	addPerson.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		if i <= 0 || i > len(addable) {
			p.addFor = id
			p.pick(app.SharingRowAddPerson, u)
			return nil
		}
		return app.SetPersonIn{Fingerprint: addable[i-1].Fingerprint, Share: id, In: true}
	}
	chips := newPeopleChips(sh0, p.st.Sharing.People, nil)
	p.chips = chips
	// Add a person comes after who is in, where the eye ends up, and at
	// the start of the words on a pane of any width.
	people := folded(spLead(icon.UsersRound, "People you know", "Their kakel's key. Tick Remember as you let someone in."),
		under(chips.wrap, spPeopleChips), under(atStart(addPerson), spPeopleChips))
	links := widget.NewCheckbox("One-time links")
	links.OnChange = func(v bool, u *gunim.UI) gunim.Intent { return edit(id, func(sh *settings.Share) { sh.Who.Links = v }) }
	newLink := widget.NewButton("New Link")
	newLink.Icon = icon.Link
	newLink.OnClick = func(u *gunim.UI) gunim.Intent { return app.NewShareLink{ID: id} }
	made := newMadeLink()
	webLinks := widget.NewButton("Window Links")
	webLinks.Icon = icon.Globe
	webLinks.OnClick = func(u *gunim.UI) gunim.Intent { p.pick(app.SharingRowLinks, u); return nil }
	web := spIndented(spAside("Only a web browser at their end? Share a window with a link instead.", webLinks))
	// Why New Link does nothing yet, said under it rather than left to
	// a button drawn faint.
	linkWhy := faintLabel(newLinkWhy(sh0))
	linkWhy.Fades = true
	linkWhyFold := widget.NewFold(under(spLeadOf(icon.Info, linkWhy, ""), spPicks), sh0.Who.Links && !canLink(sh0))
	codeBox := widget.NewCheckbox("A code")
	codeBox.OnChange = func(v bool, u *gunim.UI) gunim.Intent { return edit(id, func(sh *settings.Share) { sh.Who.Code = v }) }
	code := selectable("")
	code.Face, code.Size = widget.MonoFont, spCode
	copyCode := widget.NewButton("Copy")
	copyCode.Icon = icon.Copy
	copyCode.OnClick = func(*gunim.UI) gunim.Intent { return app.CopyShareCode{ID: id} }
	newCode := widget.NewButton("New Code")
	newCode.Icon = icon.RefreshCw
	newCode.OnClick = func(*gunim.UI) gunim.Intent { return app.NewShareCode{ID: id} }
	codeRow := codeAndButtons(code, copyCode, newCode)
	codeMore := widget.NewFold(spIndented(codeRow), sh0.Who.Code)
	ask := widget.NewCheckbox("Ask me each time")
	ask.OnChange = func(v bool, u *gunim.UI) gunim.Intent { return edit(id, func(sh *settings.Share) { sh.Who.Ask = v }) }
	who := spBlocks(spStep(2, "Who may come in"),
		people,
		folded(spTick(links, "One person, once, within 15 minutes, in their kakel.", newLink),
			linkWhyFold, made.fold, web),
		folded(spTick(codeBox, "Typed into Connect to Another kakel, with the relay. Lasts until you make a new one."), codeMore),
		spTick(ask, "kakel asks before anyone gets in, known people too."))

	// 3: what they get.
	what := widget.NewSegmented("Everything", "Pick")
	what.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		return edit(id, func(sh *settings.Share) { sh.What.Everything = i == 0 })
	}
	whatSays := faintLabel("")
	lost := faintLabel("Windows and panes picked before kakel last started are no longer shared, as kakel counts them again each time it starts. Pick them again.")
	lost.Color = look.Guest
	picks := widget.NewList()
	noPicks := widget.NewFold(faintLabel("No window has a pane to share."), false)
	folders := widget.NewList()
	addFolder := widget.NewButton("Add Folder…")
	addFolder.Icon = icon.FolderPlus
	addFolder.OnClick = func(*gunim.UI) gunim.Intent { return app.ChooseShareFolder{Window: p.w.winID, ID: id} }
	foldersName := widget.NewLabel("Folders")
	foldersHead := widget.Row(foldersName, addFolder).Grow(foldersName, 1)
	foldersHead.Cross = widget.CrossCenter
	foldersSay := faintLabel("Files on this computer, which they open in their kakel's Files. They reach nothing above a folder.")
	foldersBlock := under(folded(foldersHead, foldersSay, folders), spFolders)
	pickFold := widget.NewFold(under(folded(noPicks, picks, foldersBlock), spPicks), !sh0.What.Everything)
	whatRow := widget.Row(what, whatSays).Grow(whatSays, 1)
	whatRow.Cross, whatRow.Gap = widget.CrossCenter, settingsControl
	lostFold := widget.NewFold(under(lost, spPicks), sh0.PicksLost && !sh0.What.Everything)
	get := spSection(spStep(3, "What they get"), folded(whatRow, lostFold, pickFold))

	// 4: what they may do.
	may := widget.NewSegmented("Watch", "Type")
	may.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		return edit(id, func(sh *settings.Share) { sh.May.Type = i == 1 })
	}
	mayFold := widget.NewFold(settingRow("Terminals", "Type also lets them hand a pane to their own agent.", may), !sh0.What.Everything)
	allMay := widget.NewFold(faintLabel("Everything lets them type, open shells, use files and make tunnels, as you."), sh0.What.Everything)
	size := widget.NewSegmented("Them", "Me")
	size.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		return edit(id, func(sh *settings.Share) {
			sh.SizeBy = settings.SizeByThem
			if i == 1 {
				sh.SizeBy = settings.SizeByMe
			}
		})
	}
	titles := make([]string, len(awayChoices))
	for i, c := range awayChoices {
		titles[i] = c.title
	}
	away := widget.NewSegmented(titles...)
	away.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		m := awayChoices[max(0, min(i, len(awayChoices)-1))].minutes
		return edit(id, func(sh *settings.Share) { sh.AwayMinutes = m })
	}
	do := spBlocks(spStep(4, "What they may do"),
		folded(mayFold, allMay),
		settingRow("Size set by", "Who sets the size of the panes shared. With several in, the last one to type.", size),
		settingRow("Keep while away", "How long a seat waits for someone whose connection drops.", away))

	guests := newGuestList()
	remove := widget.NewButton("Remove Share…")
	remove.Kind, remove.Icon = widget.ButtonDanger, icon.Trash2
	remove.OnClick = func(u *gunim.UI) gunim.Intent {
		sh, _ := p.share(id)
		p.w.askDialog("Remove "+sh.Name+"?", "Everyone in it is disconnected, and its links and code stop working.", "Remove", u,
			func(u *gunim.UI) { send(app.RemoveShare{ID: id}, u) })
		return nil
	}

	col := widget.Column(spHeader(title, status, on), widget.NewCard(spOption("Name", name.node)), where, who, get, do,
		spSection(spHeading("In now"), guests.node), buttons(remove))
	col.Cross, col.Gap = widget.CrossStretch, spGap
	return spPage{node: col, sync: func(st app.State, u *gunim.UI) {
		sh, ok := p.share(id)
		if !ok {
			return
		}
		title.Text = sh.Name
		name.show(sh.Name, u)
		setOn(on, sh.Live, u)
		status.Text = shareStatus(sh)
		setOn(relayBox, sh.Where.OnRelay, u)
		if now := st.Serving.Relays; !slices.Equal(relayLabels(now), relayLabels(relays)) || !sameRelayIDs(now, relays) {
			relays = now
			relayPick.SetItems(widget.Labels(relayLabels(relays)...))
		}
		relayMore.SetOpen(sh.Where.OnRelay && len(relays) > 0, u)
		noRelaysMore.SetOpen(len(relays) == 0, u)
		viaIDs = p.w.syncThrough(via, viaIDs, machines.ID(sh.Where.RelayVia), u)
		viaFold.SetOpen(len(viaIDs) > 1, u)
		if i := slices.IndexFunc(relays, func(r app.RelayChoice) bool { return r.ID == sh.Where.Relay }); i >= 0 && relayPick.Selected() != i {
			relayPick.SetSelected(i, u)
		}
		if i := slices.Index(viaIDs, machines.ID(sh.Where.RelayVia)); i >= 0 && via.Selected() != i {
			via.SetSelected(i, u)
		}
		setOn(portBox, sh.Where.OnPort, u)
		portMore.SetOpen(sh.Where.OnPort, u)
		if sh.Where.Port != nil {
			port.show(strconv.Itoa(*sh.Where.Port), u)
		}
		if i := boolIndex(sh.Where.Reach == settings.ReachAnywhere); reach.Selected() != i {
			reach.SetSelected(i, u)
		}
		setOn(links, sh.Who.Links, u)
		newLink.Disabled = !canLink(sh)
		newLink.Tooltip = newLinkWhy(sh)
		if !canLink(sh) {
			linkWhy.Text = newLinkWhy(sh)
		}
		linkWhyFold.SetOpen(sh.Who.Links && !canLink(sh), u)
		made.show(sh, u)
		setOn(codeBox, sh.Who.Code, u)
		codeMore.SetOpen(sh.Who.Code, u)
		showCode(code, sh.Code)
		copyCode.Disabled = !sh.Live || !sh.Where.OnRelay
		setOn(ask, sh.Who.Ask, u)
		if i := boolIndex(!sh.What.Everything); what.Selected() != i {
			what.SetSelected(i, u)
		}
		pickFold.SetOpen(!sh.What.Everything, u)
		syncPicks(picks, noPicks, id, sh, st.Sharing.Windows, u)
		syncShareFolders(folders, id, sh, u)
		addable = chips.sync(sh, st.Sharing.People, u)
		items := []widget.MenuItem{{Label: "Someone new…", Icon: icon.Plus}}
		for _, pp := range addable {
			items = append(items, widget.MenuItem{Label: pp.Name, Icon: icon.UserRound})
		}
		addPerson.SetItems(items)
		whatSays.Text = "Pick windows, panes and folders."
		if sh.What.Everything {
			whatSays.Text = "Every window, new shells, files and tunnels, as you."
		}
		if i := boolIndex(sh.May.Type); may.Selected() != i {
			may.SetSelected(i, u)
		}
		mayFold.SetOpen(!sh.What.Everything, u)
		lostFold.SetOpen(sh.PicksLost && !sh.What.Everything, u)
		allMay.SetOpen(sh.What.Everything, u)
		if i := boolIndex(sh.SizeBy == settings.SizeByMe); size.Selected() != i {
			size.SetSelected(i, u)
		}
		if i := awayAt(sh.AwayMinutes); away.Selected() != i {
			away.SetSelected(i, u)
		}
		guests.sync(sh.In, u)
		if u != nil {
			u.Invalidate()
		}
	}}
}

// madeLink is the last one-time link made to a share, shown under One-time
// links while it waits to be opened: the link, Copy, and until when it
// lets someone in. It folds open as a link is made and shut as it is
// opened or runs out.
type madeLink struct {
	fold *widget.Fold
	link *widget.Label
	note *widget.Label
	copy *widget.Button
	// shown is the link shown, and until when it lasts; copied says
	// Copy was pressed for it.
	shown  string
	until  time.Time
	copied bool
}

func newMadeLink() *madeLink {
	m := &madeLink{link: selectable(""), note: faintLabel(""), copy: widget.NewButton("Copy")}
	m.link.Face, m.link.NoWrap = widget.MonoFont, true
	m.note.Fades = true
	m.copy.Icon = icon.Copy
	m.copy.OnClick = func(u *gunim.UI) gunim.Intent {
		u.SetClipboard(m.shown)
		m.copied = true
		m.say(u)
		return nil
	}
	row := widget.Row(m.link, m.copy).Grow(m.link, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	col := widget.Column(row, m.note)
	col.Cross, col.Gap = widget.CrossStretch, settingsDetail
	m.fold = widget.NewFold(spIndented(col), false)
	return m
}

// show shows sh's link, or folds shut when it has none.
func (m *madeLink) show(sh app.ShareState, u *gunim.UI) {
	if sh.Link != m.shown {
		// A new link is on the clipboard already: made is copied.
		m.shown, m.until, m.copied = sh.Link, sh.LinkUntil, true
		m.link.Text = shortLink(sh.Link)
		m.say(u)
		if sh.Link != "" && u != nil {
			shown := sh.Link
			u.After(time.Until(sh.LinkUntil), func(u *gunim.UI) {
				if m.shown == shown {
					m.fold.SetOpen(false, u)
				}
			})
		}
	}
	m.fold.SetOpen(m.shown != "" && time.Now().Before(m.until), u)
}

// shortLink is a link cut in its middle where it is long: where it goes
// and how it ends, enough to tell one from another, while Copy copies
// it whole.
func shortLink(s string) string {
	const head, tail = 32, 10
	r := []rune(s)
	if len(r) <= head+tail+1 {
		return s
	}
	return string(r[:head]) + "…" + string(r[len(r)-tail:])
}

// say says until when the link lets someone in, and that it is copied.
func (m *madeLink) say(u *gunim.UI) {
	s := "They paste it into Share › Connect to Another kakel. It works once, until " + m.until.Format("15:04") + "."
	if m.copied {
		s = "Copied. " + s
	}
	m.note.Text = s
	if u != nil {
		u.Invalidate()
	}
}

// relayLabels are the relays as a list offers them.
func relayLabels(relays []app.RelayChoice) []string {
	out := make([]string, len(relays))
	for i, r := range relays {
		out[i] = r.Host
		if out[i] == "" {
			out[i] = unreadableRelay
		}
	}
	return out
}

// sameRelayIDs reports whether a and b are the same relays in order.
func sameRelayIDs(a, b []app.RelayChoice) bool {
	return slices.EqualFunc(a, b, func(x, y app.RelayChoice) bool { return x.ID == y.ID })
}

// peopleChips are the people let into a share, as chips that grow in
// and shrink out, before the button that adds one.
type peopleChips struct {
	share string
	wrap  *widget.Wrap
	none  *widget.Fold
	// chips are the chips shown, by fingerprint, each in a fold that
	// grows it in and shrinks it out, in order.
	chips map[string]*widget.Fold
	order []string
}

// newPeopleChips are the chips of the people of sh, there at once, then
// add.
func newPeopleChips(sh app.ShareState, people []app.Person, add gunim.Node) *peopleChips {
	c := &peopleChips{share: sh.ID, none: widget.NewFold(faintLabel("Nobody yet."), true), chips: map[string]*widget.Fold{}}
	c.none.Axis = widget.Horizontal
	kids := []gunim.Node{c.none}
	for _, pp := range people {
		if slices.Contains(sh.Who.People, pp.Fingerprint) {
			f := c.newChip(pp)
			f.Comes = false
			c.chips[pp.Fingerprint] = f
			c.order = append(c.order, pp.Fingerprint)
			kids = append(kids, f)
		}
	}
	c.none.SetOpen(len(c.order) == 0, nil)
	if add != nil {
		kids = append(kids, add)
	}
	c.wrap = widget.NewWrap(kids...)
	c.wrap.Gap, c.wrap.Cross = settingsButtons, widget.CrossCenter
	return c
}

// newChip is the chip of person pp.
func (c *peopleChips) newChip(pp app.Person) *widget.Fold {
	ch := widget.NewChip("", pp.Name)
	ch.Icon = icon.UserRound
	fp, share := pp.Fingerprint, c.share
	ch.OnRemove = func(*gunim.UI) gunim.Intent { return app.SetPersonIn{Fingerprint: fp, Share: share} }
	f := widget.NewFold(ch, true)
	f.Axis, f.Comes = widget.Horizontal, true
	return f
}

// sync shows the people of sh among people, and returns those not in it,
// to add.
func (c *peopleChips) sync(sh app.ShareState, people []app.Person, u *gunim.UI) (addable []app.Person) {
	var in []app.Person
	for _, pp := range people {
		if slices.Contains(sh.Who.People, pp.Fingerprint) {
			in = append(in, pp)
		} else {
			addable = append(addable, pp)
		}
	}
	if u == nil {
		// As the page is built, with the chips it was built with.
		return addable
	}
	c.none.SetOpen(len(in) == 0, u)
	keep := map[string]bool{}
	for _, pp := range in {
		keep[pp.Fingerprint] = true
	}
	for _, fp := range c.order {
		if !keep[fp] {
			u.Remove(c.chips[fp])
			delete(c.chips, fp)
		}
	}
	c.order = c.order[:0]
	for i, pp := range in {
		f, ok := c.chips[pp.Fingerprint]
		if !ok {
			f = c.newChip(pp)
			c.chips[pp.Fingerprint] = f
			u.InsertAt(c.wrap, i+1, f)
		}
		if ch, ok := f.Children()[0].(*widget.Chip); ok && ch.Label != pp.Name {
			ch.Label = pp.Name
		}
		c.order = append(c.order, pp.Fingerprint)
	}
	return addable
}

// pickRow is a window or a pane on a share's page, to tick.
type pickRow struct {
	held
	box *widget.Checkbox
}

// pickThing is a window, or a pane in one, to pick.
type pickThing struct {
	win         int
	pane, title string
}

// syncPicks lists the windows and their panes to pick for share id, sh
// as it is now: a window opened grows in, one closed shrinks out, and
// the boxes move to what is picked.
func syncPicks(list *widget.List, none *widget.Fold, id string, sh app.ShareState, windows []app.PickWindow, u *gunim.UI) {
	var items []pickThing
	for _, win := range windows {
		items = append(items, pickThing{win: win.N, title: win.Title})
		for _, pn := range win.Panes {
			items = append(items, pickThing{win: win.N, pane: pn.ID, title: pn.Title})
		}
	}
	none.SetOpen(len(items) == 0, u)
	whole := func(n int) bool {
		return slices.ContainsFunc(sh.What.Items, func(it settings.ShareItem) bool {
			return it.Kind == settings.ItemWindow && it.ID == strconv.Itoa(n)
		})
	}
	show := func(r *pickRow, it pickThing, u *gunim.UI) {
		r.box.Label = it.title
		if it.pane == "" {
			setOn(r.box, whole(it.win), u)
			return
		}
		mine := slices.ContainsFunc(sh.What.Items, func(x settings.ShareItem) bool { return x.Kind == settings.ItemPane && x.ID == it.pane })
		setOn(r.box, whole(it.win) || mine, u)
		r.box.Disabled = whole(it.win)
		r.box.Tooltip = ""
		if r.box.Disabled {
			r.box.Tooltip = "Shared with its whole window"
		}
	}
	widget.Sync(list, u, items,
		func(it pickThing) widget.Key {
			if it.pane != "" {
				return widget.Key("p:" + it.pane)
			}
			return widget.Key("w:" + strconv.Itoa(it.win))
		},
		func(it pickThing) *pickRow {
			r := &pickRow{box: widget.NewCheckbox(it.title)}
			if it.pane == "" {
				n := it.win
				r.box.OnChange = func(v bool, u *gunim.UI) gunim.Intent {
					return edit(id, func(sh *settings.Share) {
						setItem(sh, settings.ShareItem{Kind: settings.ItemWindow, ID: strconv.Itoa(n), Grows: true}, v)
					})
				}
				r.node = spTick(r.box, "The whole window: every pane in it, and whatever you move into it.")
			} else {
				pid := it.pane
				r.box.OnChange = func(v bool, u *gunim.UI) gunim.Intent {
					return edit(id, func(sh *settings.Share) { setItem(sh, settings.ShareItem{Kind: settings.ItemPane, ID: pid}, v) })
				}
				r.node = under(r.box, spIndent)
			}
			show(r, it, nil)
			return r
		},
		show)
}

// setItem puts it among what sh gives, or takes it out.
func setItem(sh *settings.Share, it settings.ShareItem, in bool) {
	sh.What.Items = slices.DeleteFunc(sh.What.Items, func(have settings.ShareItem) bool { return have.Kind == it.Kind && have.ID == it.ID })
	if in {
		sh.What.Items = append(sh.What.Items, it)
	}
}

// setOn sets a switch or a box, moving it, unless it is so already.
func setOn(t interface {
	Checked() bool
	SetChecked(bool, *gunim.UI)
}, on bool, u *gunim.UI) {
	if t.Checked() != on {
		t.SetChecked(on, u)
	}
}

// boolIndex is 1 for true and 0 for false, as a choice of two.
func boolIndex(b bool) int {
	if b {
		return 1
	}
	return 0
}

// canLink reports whether New Link can make a link to sh now.
func canLink(sh app.ShareState) bool { return sh.Who.Links && sh.Live && sh.Where.OnRelay }

// newLinkWhy says what New Link does, or why it cannot yet.
func newLinkWhy(sh app.ShareState) string {
	switch {
	case !sh.Who.Links:
		return "Tick One-time links first"
	case !sh.Where.OnRelay:
		return "Links go through a relay: tick A relay to make one"
	case !sh.Live:
		return "Turn the share on to make a link"
	}
	return "Make a link for one person and copy it"
}

// shareStatus is the line under a share's title: on or off, where, and
// who is in.
func shareStatus(sh app.ShareState) string {
	if !sh.Live {
		return "Off"
	}
	parts := []string{"On"}
	if sh.RelayHost != "" && sh.Where.OnRelay {
		r := "through " + sh.RelayHost
		switch {
		case sh.Trouble != "":
			r += " (not reached: " + sh.Trouble + ")"
		case !sh.Reached:
			r += " (reaching it…)"
		}
		parts = append(parts, r)
	}
	if sh.Addr != "" {
		parts = append(parts, "at "+sh.Addr)
	}
	in := 0
	for _, g := range sh.In {
		if !g.Waiting {
			in++
		}
	}
	if in > 0 {
		parts = append(parts, words.ManyOf(in, "person", "people")+" in")
	}
	return strings.Join(parts, " · ")
}

// remotePage is remote access's page: the Everything share, as remote
// access always was.
func (p *sharingPane) remotePage() spPage {
	s := p.st.Serving
	send := func(in gunim.Intent, u *gunim.UI) { p.send(in, u) }
	title := widget.NewLabel("Remote access")
	on := widget.NewSwitch("")
	on.Tooltip = "Turn remote access on or off"
	status := faintLabel("")
	portOn, relayOn := widget.NewCheckbox("A port here"), widget.NewCheckbox("A relay")
	portOn.SetChecked(!s.NoPort, nil)
	relayOn.SetChecked(s.RelayOn, nil)
	reach := widget.NewDropdown(widget.Labels("This computer only", "All networks"))
	reach.Label = "Listen on"
	reach.SetSelected(boolIndex(s.Anywhere), nil)
	port := newTyped("Port", spPortWidth.Get(nil), nil)
	port.field.SetText(strconv.Itoa(s.Port), nil)
	port.kept = strconv.Itoa(s.Port)
	keepPort := func(text string, u *gunim.UI) {
		n, err := strconv.Atoi(text)
		if err != nil || n < 0 || n > 65535 {
			p.w.toast(widget.Toast{Title: "Invalid port", Body: "Enter a port from 0 to 65535. 0 picks a free one.", Kind: widget.ToastError}, u)
			return
		}
		port.kept = text
		send(app.SetServeDefaults{Port: n, Anywhere: reach.Selected() == 1}, u)
	}
	port = newTypedLike(port, keepPort)
	reach.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		n, _ := strconv.Atoi(port.kept)
		return app.SetServeDefaults{Port: n, Anywhere: i == 1}
	}
	relays := newRelayPicker(s.Relays, s.RelayID, s.RelayVia)
	relaysAre := relaysShown(s.Relays, s.RelayID, s.RelayVia)
	via, viaIDs := p.w.throughPicker(s.RelayVia)
	via.Label = "Reach the relay through"
	relays.followVia(via, viaIDs, nil)
	relays.OnChange = func(u *gunim.UI) { relays.followVia(via, viaIDs, u) }
	keepWhere := func(u *gunim.UI) {
		pick := relays.pick(viaIDs[max(0, min(via.Selected(), len(viaIDs)-1))])
		send(edit(settings.EverythingID, func(sh *settings.Share) {
			sh.Where.OnPort, sh.Where.OnRelay = portOn.Checked(), relayOn.Checked()
			if pick.ID != "" {
				sh.Where.Relay, sh.Where.RelayVia = pick.ID, string(pick.Via)
			}
		}), u)
	}
	portOn.OnChange = func(_ bool, u *gunim.UI) gunim.Intent { keepWhere(u); return nil }
	relayOn.OnChange = func(_ bool, u *gunim.UI) gunim.Intent { keepWhere(u); return nil }
	on.OnChange = func(v bool, u *gunim.UI) gunim.Intent {
		if !v {
			return app.StopServing{}
		}
		if why := relays.check(); relayOn.Checked() && why != "" {
			on.SetChecked(false, u)
			p.w.toast(widget.Toast{Title: "Choose a relay", Body: why, Kind: widget.ToastError}, u)
			return nil
		}
		through := viaIDs[max(0, min(via.Selected(), len(viaIDs)-1))]
		return app.StartServing{Port: strings.TrimSpace(port.field.Text()), Anywhere: reach.Selected() == 1,
			NoPort: !portOn.Checked(), Relay: relayOn.Checked(), Pick: relays.pick(through)}
	}
	portMore := widget.NewFold(spOptions(spOption("Port", port.node), spOption("Listen on", reach)), !s.NoPort)
	viaFold := spThrough(via, viaIDs)
	relayMore := widget.NewFold(spOptions(folded(spOption("Relay", relays.list), relays.adding), viaFold), s.RelayOn)
	// While it is on, how it is reached is said, not offered: it is
	// changed with remote access off.
	reachSays := widget.NewLabel(remoteReachSays(s))
	reachSays.Fades = true
	locked := widget.NewFold(spLeadOf(icon.Lock, reachSays, "Turn remote access off to change how it is reached."), s.On)
	editing := widget.NewFold(spLined(
		folded(spTick(relayOn, "From anywhere, when the other computer cannot reach this one. The relay passes the bytes along and cannot read them."), relayMore),
		folded(spTick(portOn, "Same network, or a VPN such as Tailscale."), portMore)), !s.On)
	how := spSection(spStep(1, "How they reach this kakel"), locked, editing)

	code := selectable("")
	code.Face, code.Size = widget.MonoFont, spCode
	copyLink := widget.NewButton("Copy Link")
	copyLink.Icon = icon.Copy
	copyLink.Tooltip = "Copy the relay's link with the code, made once remote access is on through a relay"
	copyLink.OnClick = func(*gunim.UI) gunim.Intent { return app.CopyRelayLink{} }
	newCode := widget.NewButton("New Code")
	newCode.Icon = icon.RefreshCw
	newCode.OnClick = func(*gunim.UI) gunim.Intent { return app.NewRelayCode{} }
	// Copy Link is there once there is a link: remote access on,
	// through a relay.
	copyLinkFold := widget.NewFold(copyLink, s.Link != "")
	copyLinkFold.Axis = widget.Horizontal
	codeRow := codeAndButtons(code, copyLinkFold, newCode)
	typeIt := spSection(spStep(2, "What they type at the other end"), codeRow,
		faintLabel("In Share › Connect to Another kakel, paste the link, or the relay and this code. The code stays the same each time. New Code shuts out the old one."))

	keys := widget.NewList()
	addKey := widget.NewButton("Add Key…")
	addKey.Icon = icon.Plus
	addKey.OnClick = func(u *gunim.UI) gunim.Intent {
		p.addFor = settings.EverythingID
		p.pick(app.SharingRowAddPerson, u)
		return nil
	}
	keyNote := faintLabel("Only these keys get in, through the port or the relay alike.")
	// The words wrap in the room the button leaves, so a narrow pane never
	// cuts the button's name.
	keyFoot := widget.Row(addKey, keyNote).Grow(keyNote, 1)
	keyFoot.Cross, keyFoot.Gap = widget.CrossCenter, settingsControl
	problem := faintLabel("")
	problem.Color = widget.ToastErrorInk
	problemFold := widget.NewFold(problem, s.Problem != "")
	who := spSection(spStep(3, "Who may come in"), problemFold, keys, keyFoot)

	host := selectable("")
	host.Face = widget.MonoFont
	copyHost := widget.NewButton("Copy")
	copyHost.Icon = icon.Copy
	copyHost.OnClick = func(u *gunim.UI) gunim.Intent {
		u.SetClipboard(p.st.Serving.Fingerprint)
		p.w.toast(widget.Toast{Title: "Host key copied", Kind: widget.ToastSuccess}, u)
		return nil
	}
	hostText := widget.Column(widget.NewLabel("Host key"), host)
	hostText.Cross, hostText.Gap = widget.CrossStretch, settingsDetail
	hostRow := spEnded(hostText, []gunim.Node{copyHost})
	knowIt := spSection(spStep(4, "How they know it is this kakel"), hostRow,
		faintLabel("The other kakel shows this the first time. It should match. It shows here while remote access is on."))

	guests := newGuestList()
	offAll := widget.NewButton("Disconnect All")
	offAll.Tooltip = "Hang up on every kakel connected. They can connect again while their keys have remote access."
	offAll.OnClick = func(*gunim.UI) gunim.Intent { return app.DisconnectClients{} }
	// Only for two or more: for one, their row's Disconnect does it.
	offAllFold := widget.NewFold(buttons(offAll), false)
	atStart := widget.NewSegmented("Ask", "Turn on", "Stay off")
	atStart.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		return app.SetServeAtStart{When: serveAtStart[max(0, min(i, len(serveAtStart)-1))].value}
	}
	tunnels := widget.NewCheckbox("Tunnels may connect servers")
	tunnels.OnChange = func(v bool, u *gunim.UI) gunim.Intent { return app.SetTunnelsConnect{On: v} }
	options := spBlocks(spHeading("Options"),
		settingRow("When kakel starts", "If remote access was on as kakel last closed.", atStart),
		spTick(tunnels, "A tunnel may connect a saved server that is not connected yet, when that needs nothing asked here."))

	col := widget.Column(spHeader(title, status, on),
		faintLabel("Another kakel with an allowed key uses this whole kakel as you. It stays on with no window open."),
		how, typeIt, who, knowIt, spSection(spHeading("In now"), guests.node, offAllFold), options)
	col.Cross, col.Gap = widget.CrossStretch, spGap
	return spPage{node: col, sync: func(st app.State, u *gunim.UI) {
		s := st.Serving
		setOn(on, s.On, u)
		if now := relaysShown(s.Relays, s.RelayID, s.RelayVia); now != relaysAre {
			// Set again only when the list or the pick changed, so a
			// relay being added keeps what is typed.
			relaysAre = now
			relays.set(s.Relays, s.RelayID, s.RelayVia, u)
		}
		if labels, ids := p.w.throughChoices(); !slices.Equal(ids, viaIDs) || len(labels) != len(via.Items()) {
			viaIDs = p.w.syncThrough(via, viaIDs, s.RelayVia, u)
			relays.followVia(via, viaIDs, u)
		}
		viaFold.SetOpen(len(viaIDs) > 1, u)
		for _, n := range []*widget.Checkbox{portOn, relayOn} {
			n.Disabled = s.On
		}
		port.field.Disabled, reach.Disabled, via.Disabled = s.On, s.On, s.On || len(viaIDs) <= 1
		relays.setDisabled(s.On)
		locked.SetOpen(s.On, u)
		editing.SetOpen(!s.On, u)
		reachSays.Text = remoteReachSays(s)
		portMore.SetOpen(portOn.Checked(), u)
		relayMore.SetOpen(relayOn.Checked(), u)
		status.Text = remoteStatus(s)
		showCode(code, s.Code)
		copyLink.Disabled = s.Link == ""
		copyLinkFold.SetOpen(s.Link != "", u)
		host.Text, host.Face, host.Color = s.Fingerprint, widget.MonoFont, widget.Ink
		if host.Text == "" {
			host.Text, host.Face, host.Color = "Shown once it is on", widget.Font, look.Faint
		}
		copyHost.Disabled = s.Fingerprint == ""
		problem.Text = s.Problem
		problemFold.SetOpen(s.Problem != "", u)
		var keyed []app.Person
		for _, pp := range st.Sharing.People {
			if pp.Remote {
				keyed = append(keyed, pp)
			}
		}
		widget.Sync(keys, u, keyed, func(pp app.Person) widget.Key { return widget.Key(pp.Fingerprint) },
			func(pp app.Person) *keyRow { return newKeyRow(pp) },
			func(r *keyRow, pp app.Person, _ *gunim.UI) {
				r.name.Text, r.print.Text = pp.Name, shortPrint(pp.Fingerprint)
			})
		for _, sh := range st.Sharing.Shares {
			if sh.ID == settings.EverythingID {
				guests.sync(sh.In, u)
				offAllFold.SetOpen(len(sh.In) > 1, u)
			}
		}
		if i := max(0, slices.IndexFunc(serveAtStart, func(c struct{ title, value string }) bool { return c.value == s.AtStart })); atStart.Selected() != i {
			atStart.SetSelected(i, u)
		}
		setOn(tunnels, s.TunnelsConnect, u)
		if u != nil {
			u.Invalidate()
		}
	}}
}

// newTypedLike is t with keep as what its Save does.
func newTypedLike(t *typed, keep func(string, *gunim.UI)) *typed {
	commit := func(u *gunim.UI) {
		s := strings.TrimSpace(t.field.Text())
		if s == t.kept {
			return
		}
		t.changed(false, u)
		keep(s, u)
		u.Invalidate()
	}
	t.save.OnClick = func(u *gunim.UI) gunim.Intent { commit(u); return nil }
	t.field.Keys = enterKeys(commit)
	return t
}

// remoteReachSays says how remote access is reached, in short, for the
// line that stands for the choices while it is on.
func remoteReachSays(s app.Serving) string {
	var parts []string
	if s.RelayOn {
		host := s.RelayHost
		if host == "" {
			if i := slices.IndexFunc(s.Relays, func(r app.RelayChoice) bool { return r.ID == s.RelayID }); i >= 0 {
				host = s.Relays[i].Host
			}
		}
		if host == "" {
			host = "a relay"
		}
		parts = append(parts, "Through "+host)
	}
	if !s.NoPort {
		where := "this computer only"
		if s.Anywhere {
			where = "all networks"
		}
		port := "a free port"
		if s.Port > 0 {
			port = "port " + strconv.Itoa(s.Port)
		}
		parts = append(parts, words.UpperFirst(port)+", "+where)
	}
	return strings.Join(parts, " · ")
}

// remoteStatus is the line under remote access's title.
func remoteStatus(s app.Serving) string {
	if !s.On {
		return "Off"
	}
	parts := []string{"On"}
	if s.Addr != "" {
		parts = append(parts, "at "+s.Addr)
	}
	if s.Relayed {
		r := "through " + s.RelayHost
		switch {
		case s.RelayTrouble != "":
			r += " (not reached: " + s.RelayTrouble + ")"
		case !s.Reached:
			r += " (reaching it…)"
		}
		parts = append(parts, r)
	}
	if n := len(s.Clients); n > 0 {
		parts = append(parts, words.ManyOf(n, "kakel", "kakels")+" connected")
	}
	return strings.Join(parts, " · ")
}

// keyRow is a key that has remote access, with a bin that takes it away.
type keyRow struct {
	held
	name, print *widget.Label
}

func newKeyRow(pp app.Person) *keyRow {
	r := &keyRow{name: widget.NewLabel(pp.Name), print: faintLabel(shortPrint(pp.Fingerprint))}
	r.print.Face = widget.MonoFont
	bin := widget.NewIconButton(icon.Trash2, "Remove remote access")
	fp := pp.Fingerprint
	bin.OnClick = func(*gunim.UI) gunim.Intent { return app.SetPersonRemote{Fingerprint: fp} }
	text := widget.Column(r.name, r.print)
	text.Cross, text.Gap = widget.CrossStretch, settingsDetail
	row := widget.Row(widget.NewIcon(icon.KeyRound, ""), text, bin).Grow(text, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	r.node = row
	return r
}

// codeAndButtons is a code with its buttons at the end of its row. Where
// the code, or the words that stand in for it, would not fit beside them
// on one line, the buttons glide under it.
func codeAndButtons(code *widget.Label, buttons ...gunim.Node) *widget.Labelled {
	row := widget.Row(buttons...)
	row.Cross, row.Gap, row.PartGaps = widget.CrossCenter, settingsButtons, true
	l := widget.NewLabelled(code, row)
	l.Whole = true
	return l
}

// showCode shows a code large, or says in plain small words that there
// is none yet.
func showCode(l *widget.Label, code string) {
	if code == "" {
		l.Text, l.Face, l.Size, l.Color = "Made when it is turned on", widget.Font, widget.TextSize, look.Faint
		return
	}
	l.Text, l.Face, l.Size, l.Color = code, widget.MonoFont, spCode, widget.Ink
}

// folderRow is a folder a share gives, with what may be done in it and
// a button to take it out.
type folderRow struct {
	held
	may *widget.Segmented
}

// sharedFolders are the folders on this computer share sh gives, and
// what may be done in each, in the order they were added.
func sharedFolders(sh settings.Share) []settings.ShareItem {
	var out []settings.ShareItem
	for _, it := range sh.What.Items {
		if it.Kind == settings.ItemFolder && it.Machine == "" {
			out = append(out, it)
		}
	}
	return out
}

// folderMay is the place among filesMays of what may be done with
// folder it of sh: its own, or else the share's.
func folderMay(sh settings.Share, it settings.ShareItem) int {
	files := sh.May.Files
	if it.May != nil {
		files = it.May.Files
	}
	switch files {
	case settings.FilesLook:
		return 1
	case settings.FilesChange:
		return 2
	}
	return 0
}

// filesOfMay is what may be done with a folder, as the place i among
// filesMays says.
func filesOfMay(i int) string {
	switch i {
	case 1:
		return settings.FilesLook
	case 2:
		return settings.FilesChange
	}
	return settings.FilesNone
}

// setFolder changes what may be done in folder path of sh, or takes it
// out where files is nil.
func setFolder(sh *settings.Share, path string, files *string) {
	i := slices.IndexFunc(sh.What.Items, func(it settings.ShareItem) bool {
		return it.Kind == settings.ItemFolder && it.Machine == "" && it.Path == path
	})
	switch {
	case i < 0:
	case files == nil:
		sh.What.Items = slices.Delete(sh.What.Items, i, i+1)
	default:
		sh.What.Items[i].May = &settings.ShareMay{Files: *files}
	}
}

// syncShareFolders lists the folders share id gives, sh as it is now:
// one added grows in, one taken out shrinks out, and each choice moves
// to what may be done.
func syncShareFolders(list *widget.List, id string, sh app.ShareState, u *gunim.UI) {
	show := func(r *folderRow, it settings.ShareItem, u *gunim.UI) {
		if i := folderMay(sh.Share, it); r.may.Selected() != i {
			r.may.SetSelected(i, u)
		}
	}
	widget.Sync(list, u, sharedFolders(sh.Share),
		func(it settings.ShareItem) widget.Key { return widget.Key(it.Path) },
		func(it settings.ShareItem) *folderRow {
			path := it.Path
			r := &folderRow{may: widget.NewSegmented(filesMays...)}
			r.may.Tooltip = "What they may do in " + path
			r.may.OnChange = func(i int, u *gunim.UI) gunim.Intent {
				files := filesOfMay(i)
				return edit(id, func(sh *settings.Share) { setFolder(sh, path, &files) })
			}
			drop := widget.NewIconButton(icon.X, "Stop sharing this folder")
			drop.OnClick = func(*gunim.UI) gunim.Intent {
				return edit(id, func(sh *settings.Share) { setFolder(sh, path, nil) })
			}
			controls := widget.Row(r.may, drop)
			controls.Cross, controls.Gap = widget.CrossCenter, settingsControl
			// The path whole on its line: where it does not fit beside
			// what may be done, it stands above it.
			row := widget.NewLabelled(folderLabel(path), controls)
			row.Whole = true
			r.node = under(row, spFolderRow)
			show(r, it, nil)
			return r
		},
		show)
}
