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

// typed is a line typed and kept with its own Save, which folds in
// beside the line once it says something new, and folds away again as
// it is kept, or put back as it was.
type typed struct {
	field *widget.TextField
	save  *widget.Button
	fold  *widget.Fold
	kept  string
	node  gunim.Node
}

// newTyped makes a line kept by keep, as wide as width.
func newTyped(placeholder string, width float32, keep func(s string, u *gunim.UI)) *typed {
	t := &typed{field: widget.NewTextField(), save: widget.NewButton("Save")}
	t.field.Placeholder = placeholder
	t.fold = widget.NewFold(under(t.save, savePad), false)
	t.fold.Axis = widget.Horizontal
	t.field.OnChange = func(s string, u *gunim.UI) gunim.Intent {
		t.changed(u)
		return nil
	}
	newTypedLike(t, keep)
	r := widget.Row(widget.NewSized(t.field, width, 0), t.fold)
	r.Cross = widget.CrossCenter
	t.node = r
	return t
}

// savePad is the room between a typed line and its Save.
var savePad = theme.Insets("kakel.sharing.save.pad", geom.Insets{Left: 8})

// changed folds Save in while the line says something other than what
// is kept, and away while it does not.
func (t *typed) changed(u *gunim.UI) {
	t.fold.SetOpen(strings.TrimSpace(t.field.Text()) != t.kept, u)
	if u != nil {
		u.Invalidate()
	}
}

// show shows s as what is kept, unless something else is typed there.
func (t *typed) show(s string, u *gunim.UI) {
	was, now := t.kept, strings.TrimSpace(t.field.Text())
	t.kept = s
	if (now == was || now == s) && t.field.Text() != s {
		t.field.SetText(s, u)
	}
	t.changed(u)
}

// shareName is the line a share's name is typed in, empty while the
// name is made up, which it shows faint in its place. Cleared, the name
// is made up again.
func (p *sharingPane) shareName(id string, sh app.ShareState) *typed {
	t := newTyped("", 260, func(s string, u *gunim.UI) { p.send(app.RenameShare{ID: id, Name: s}, u) })
	showShareName(t, sh, nil)
	return t
}

// showShareName shows the name of share sh in t: the name typed, or
// none with the name made up in its place.
func showShareName(t *typed, sh app.ShareState, u *gunim.UI) {
	t.field.Placeholder = sh.MadeName
	if sh.NameMade {
		t.show("", u)
		return
	}
	t.show(sh.Name, u)
}

// sharePage is the page of the share with id.
func (p *sharingPane) sharePage(id string) spPage {
	sh0, _ := p.share(id)
	send := func(in gunim.Intent, u *gunim.UI) { p.send(in, u) }
	e := &p.edits
	head := p.shareHead(id, sh0.Name)
	name := p.shareName(id, sh0)

	// Where they reach it. The relays, and the machines to go through,
	// are those listed now, as the lists change under the page.
	relayBox, portBox := widget.NewCheckbox("A relay"), widget.NewCheckbox("A port here")
	relays := p.st.Serving.Relays
	relayPick := widget.NewDropdown(widget.Labels(relayLabels(relays)...))
	relayPick.Label = "Relay"
	via, viaIDs := p.w.throughPicker(machines.ID(sh0.Where.RelayVia))
	via.Label = "Through"
	// Through shows only where there is a choice: a saved server to
	// reach the relay through.
	viaFold := widget.NewFold(under(settingRow("Through", throughSays, via), belowPad), len(viaIDs) > 1)
	noRelays := faintLabel(noRelaysSays(p.st.Network.In))
	// Each control the user changes waits for the app to have the change
	// before a state sets it again: see [edits].
	relayHeld, pickHeld, viaHeld, reachHeld, portHeld := p.edits.hold(), p.edits.hold(), p.edits.hold(), p.edits.hold(), p.edits.hold()
	relayBox.OnChange = heldChange(relayHeld, func(v bool, u *gunim.UI) gunim.Intent {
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
	})
	relayPick.OnChange = heldChange(pickHeld, func(i int, u *gunim.UI) gunim.Intent {
		if i < 0 || i >= len(relays) {
			return nil
		}
		r := relays[i]
		return edit(id, func(sh *settings.Share) { sh.Where.Relay, sh.Where.RelayVia = r.ID, string(r.Via) })
	})
	via.OnChange = heldChange(viaHeld, func(i int, u *gunim.UI) gunim.Intent {
		v := viaIDs[max(0, min(i, len(viaIDs)-1))]
		return edit(id, func(sh *settings.Share) { sh.Where.RelayVia = string(v) })
	})
	reach := widget.NewDropdown(widget.Labels(reachChoices...))
	reach.Label = "Reached from"
	reach.OnChange = heldChange(reachHeld, func(i int, u *gunim.UI) gunim.Intent {
		return edit(id, func(sh *settings.Share) {
			sh.Where.Reach = settings.ReachHere
			if i == 1 {
				sh.Where.Reach = settings.ReachAnywhere
			}
		})
	})
	port := newTyped("Port", 90, func(s string, u *gunim.UI) {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 65535 {
			p.w.toast(widget.Toast{Title: "Invalid port", Body: "Enter a port from 1 to 65535.", Kind: widget.ToastError}, u)
			return
		}
		send(edit(id, func(sh *settings.Share) { sh.Where.Port = &n }), u)
	})
	portBox.OnChange = heldChange(portHeld, func(v bool, u *gunim.UI) gunim.Intent {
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
	})
	// This computer, and An agent on this computer, make the share an
	// agent's: its page turns into the agent's.
	// The box stays ticked while kakel asks, and unticks on Cancel, or
	// where the share comes back not an agent's after all, as kakel
	// could not make it one. sent says it was asked to.
	// hereHeld waits for the app to have that ask, so a state from
	// before it does not untick the box.
	here := widget.NewCheckbox("This computer")
	sent, hereHeld := false, p.edits.hold()
	asked := func(n uint64) { sent = true; hereHeld.wait(n) }
	here.OnChange = func(v bool, u *gunim.UI) gunim.Intent {
		if v {
			p.toAgent(id, u, func(u *gunim.UI) { here.SetChecked(false, u) }, asked)
		}
		return nil
	}
	relayMore := widget.NewFold(under(folded(nearRow("Relay", relayPick), viaFold), belowPad), sh0.Where.OnRelay && len(relays) > 0)
	portMore := widget.NewFold(under(folded(nearRow("Port", port.node), under(nearRow("Reached from", reach), belowPad)), belowPad), sh0.Where.OnPort)
	noRelaysMore := widget.NewFold(under(noRelays, belowPad), len(relays) == 0)
	where := section("Where they reach it", "How another kakel, or a web browser, finds this share.",
		option(relayBox, "From anywhere. The relay passes the bytes along and cannot read them.", folded(relayMore, noRelaysMore)),
		option(portBox, "Same network, or a VPN such as Tailscale.", portMore),
		option(here, hereSays, nil))

	// Who may come in. A person let in grows in as a chip, one taken
	// out shrinks out, and the menu offers whoever is not in yet.
	var addable []app.Person
	addPerson := widget.NewMenuButton("Add a person", nil)
	addPerson.Icon = icon.Plus
	addPerson.OnPick = counted(e, func(i int, u *gunim.UI) gunim.Intent {
		if i <= 0 || i > len(addable) {
			p.addFor = id
			p.pick(app.SharingRowAddPerson, u)
			return nil
		}
		return app.SetPersonIn{Fingerprint: addable[i-1].Fingerprint, Share: id, In: true}
	})
	chips := newPeopleChips(e, sh0, p.st.Sharing.People, addPerson)
	p.chips = chips
	people := labelled("People you know",
		`Their kakel's key. "Remember them for this share", ticked as you allow someone, adds them here.`, chips.wrap)
	linksHeld, backHeld, codeHeld, askHeld := p.edits.hold(), p.edits.hold(), p.edits.hold(), p.edits.hold()
	links := widget.NewCheckbox("One-time links")
	links.OnChange = heldChange(linksHeld, func(v bool, u *gunim.UI) gunim.Intent { return edit(id, func(sh *settings.Share) { sh.Who.Links = v }) })
	newLink := widget.NewButton("New Link")
	newLink.Icon, newLink.Small = icon.Link, true
	newLink.OnClick = countedDo(e, func(u *gunim.UI) gunim.Intent { return app.NewShareLink{ID: id} })
	made := newMadeLink()
	making := newMakingLink()
	// Come back from another tab: under One-time links, folding in and
	// out with that tick.
	back := widget.NewCheckbox("Come back from another tab")
	back.Detail = anotherTabSays
	back.OnChange = heldChange(backHeld, func(v bool, u *gunim.UI) gunim.Intent {
		return edit(id, func(sh *settings.Share) { sh.Who.Lasting = v })
	})
	backMore := widget.NewFold(under(back, belowPad), sh0.Who.Links)
	codeBoxed := widget.NewCheckbox("A code")
	codeBoxed.OnChange = heldChange(codeHeld, func(v bool, u *gunim.UI) gunim.Intent { return edit(id, func(sh *settings.Share) { sh.Who.Code = v }) })
	code := selectable("")
	copyCode := widget.NewButton("Copy")
	copyCode.Icon, copyCode.Small = icon.Copy, true
	copyCode.OnClick = countedDo(e, func(*gunim.UI) gunim.Intent { return app.CopyShareCode{ID: id} })
	newCode := widget.NewButton("New Code")
	newCode.Icon, newCode.Small = icon.RefreshCw, true
	newCode.OnClick = countedDo(e, func(*gunim.UI) gunim.Intent { return app.NewShareCode{ID: id} })
	codeRow := codeAndButtons(code, copyCode, newCode)
	codeMore := widget.NewFold(under(codeRow, belowPad), sh0.Who.Code)
	ask := widget.NewCheckbox("Ask me each time")
	ask.OnChange = heldChange(askHeld, func(v bool, u *gunim.UI) gunim.Intent { return edit(id, func(sh *settings.Share) { sh.Who.Ask = v }) })
	agent := widget.NewCheckbox("An agent on this computer")
	agent.OnChange = func(v bool, u *gunim.UI) gunim.Intent {
		if v {
			p.toAgent(id, u, func(u *gunim.UI) { agent.SetChecked(false, u) }, asked)
		}
		return nil
	}
	// Ask is not a way in: it stands apart, under the ways in.
	who := section("Who may come in", "Turn on the ways in you use.",
		people,
		option(links, "For anyone, in a web browser or in kakel. Each lets one person in, once, within 15 minutes.",
			folded(making.fold, made.fold, backMore), newLink),
		option(codeBoxed, "Typed into Connect to Another kakel, with the relay. Lasts until you make a new one.", codeMore),
		option(agent, agentWhoSays, nil),
		under(option(ask, "kakel asks before anyone gets in, known people too.", nil), linkUnder))

	// What they get.
	whatHeld, mayHeld, sizeHeld, awayHeld := p.edits.hold(), p.edits.hold(), p.edits.hold(), p.edits.hold()
	what := widget.NewSegmented("Everything", "Pick")
	what.OnChange = heldChange(whatHeld, func(i int, u *gunim.UI) gunim.Intent {
		return edit(id, func(sh *settings.Share) { sh.What.Everything = i == 0 })
	})
	whatSays := faintLabel("")
	whatSays.Fades = true
	notes := p.newPickNotes(id)
	picks := widget.NewList()
	noPicks := widget.NewFold(faintLabel("No window has a pane to share."), false)
	folders := widget.NewList()
	addFolder := widget.NewButton("Add Folder…")
	addFolder.Icon, addFolder.Small = icon.FolderPlus, true
	addFolder.OnClick = countedDo(e, func(*gunim.UI) gunim.Intent { return app.ChooseShareFolder{Window: p.w.winID, ID: id} })
	foldersHead := widget.NewLabelled(labelled("Folders",
		"Files on this computer, which they open in their kakel's Files. They reach nothing above a folder."), addFolder)
	foldersBlock := under(folded(foldersHead, folders), foldersPad)
	pickFold := widget.NewFold(folded(noPicks, picks, foldersBlock), !sh0.What.Everything)
	whatRow := widget.Row(what, whatSays).Grow(whatSays, 1)
	whatRow.Cross, whatRow.Gap = widget.CrossCenter, settingsControl
	get := section("What they get", "Everything they see, they see live.", whatRow, notes.node, pickFold)

	// What they may do.
	may := widget.NewSegmented("Watch", "Type")
	may.OnChange = heldChange(mayHeld, func(i int, u *gunim.UI) gunim.Intent {
		return edit(id, func(sh *settings.Share) { sh.May.Type = i == 1 })
	})
	maySays := faintLabel("")
	maySays.Fades = true
	size := widget.NewSegmented("Them", "Me")
	size.OnChange = heldChange(sizeHeld, func(i int, u *gunim.UI) gunim.Intent {
		return edit(id, func(sh *settings.Share) {
			sh.SizeBy = settings.SizeByThem
			if i == 1 {
				sh.SizeBy = settings.SizeByMe
			}
		})
	})
	titles := make([]string, len(awayChoices))
	for i, c := range awayChoices {
		titles[i] = c.title
	}
	away := widget.NewSegmented(titles...)
	away.OnChange = heldChange(awayHeld, func(i int, u *gunim.UI) gunim.Intent {
		m := awayChoices[max(0, min(i, len(awayChoices)-1))].minutes
		return edit(id, func(sh *settings.Share) { sh.AwayMinutes = m })
	})
	do := section("What they may do", "With the terminals they get.",
		choiceRow("Terminals", maySays, may),
		settingRow("Size set by", "Who sets the size of the panes shared. With several in, the last one to type.", size),
		settingRow("Keep while away", "How long a place is kept for someone whose connection drops.", away))

	guests := newGuestList(&p.edits)
	remove := dangerButton("Remove Share…")
	remove.Icon = icon.Trash2
	remove.OnClick = func(u *gunim.UI) gunim.Intent {
		sh, _ := p.share(id)
		p.w.askDialog("Remove "+sh.Name+"?", "Everyone in it is disconnected, and its links and code stop working.", "Remove", u,
			func(u *gunim.UI) { send(app.RemoveShare{ID: id}, u) })
		return nil
	}

	col := widget.Column(section("Name", "Empty, kakel names it after what it gives.", name.node),
		where, who, get, do,
		section("In now", "", guests.node), under(buttons(remove), sectionPad))
	col.Cross = widget.CrossStretch
	return spPage{node: col, sync: func(st app.State, u *gunim.UI) {
		sh, ok := p.share(id)
		if !ok {
			return
		}
		badge, ink := shareBadge(sh)
		head.show(sh.Name, badge, ink, sh.Live, sh.Live, shareStatus(sh), u)
		showShareName(name, sh, u)
		if sent && hereHeld.settled() && !sh.Where.Here {
			// Asked, and not an agent's: kakel said why.
			sent = false
			setOn(here, false, u)
			setOn(agent, false, u)
		}
		onRelay := setHeld(relayBox, relayHeld, sh.Where.OnRelay, u)
		if now := st.Serving.Relays; !slices.Equal(relayLabels(now), relayLabels(relays)) || !sameRelayIDs(now, relays) {
			relays = now
			relayPick.SetItems(widget.Labels(relayLabels(relays)...))
		}
		relayMore.SetOpen(onRelay && len(relays) > 0, u)
		noRelays.Text = noRelaysSays(st.Network.In)
		noRelaysMore.SetOpen(len(relays) == 0, u)
		viaIDs = p.w.syncThrough(via, viaIDs, machines.ID(sh.Where.RelayVia), u)
		viaFold.SetOpen(len(viaIDs) > 1, u)
		if i := slices.IndexFunc(relays, func(r app.RelayChoice) bool { return r.ID == sh.Where.Relay }); i >= 0 && pickHeld.settled() && relayPick.Selected() != i {
			relayPick.SetSelected(i, u)
		}
		if i := slices.Index(viaIDs, machines.ID(sh.Where.RelayVia)); i >= 0 && viaHeld.settled() && via.Selected() != i {
			via.SetSelected(i, u)
		}
		portMore.SetOpen(setHeld(portBox, portHeld, sh.Where.OnPort, u), u)
		if sh.Where.Port != nil {
			port.show(strconv.Itoa(*sh.Where.Port), u)
		}
		if i := boolIndex(sh.Where.Reach == settings.ReachAnywhere); reachHeld.settled() && reach.Selected() != i {
			reach.SetSelected(i, u)
		}
		linksOn := setHeld(links, linksHeld, sh.Who.Links, u)
		newLink.Disabled = !sh.Who.Links || !sh.Where.OnRelay || sh.MakingLink
		newLink.Tooltip = newLinkWhy(sh)
		making.fold.SetOpen(sh.MakingLink, u)
		made.show(sh, u)
		setHeld(back, backHeld, sh.Who.Lasting, u)
		backMore.SetOpen(linksOn, u)
		// The code folds open once the state has it, and shut as the box
		// unticks.
		codeMore.SetOpen(setHeld(codeBoxed, codeHeld, sh.Who.Code, u) && sh.Who.Code, u)
		showCode(code, sh.Code)
		copyCode.Disabled = !sh.Live || !sh.Where.OnRelay
		setHeld(ask, askHeld, sh.Who.Ask, u)
		if i := boolIndex(!sh.What.Everything); whatHeld.settled() && what.Selected() != i {
			what.SetSelected(i, u)
		}
		pickFold.SetOpen(what.Selected() == 1, u)
		syncPicks(picks, noPicks, id, sh, st.Sharing.Windows, &p.edits, u)
		syncShareFolders(folders, id, sh, e, u)
		addable = chips.sync(sh, st.Sharing.People, u)
		items := []widget.MenuItem{{Label: "Someone new…", Icon: icon.Plus}}
		for _, pp := range addable {
			items = append(items, widget.MenuItem{Label: pp.Name, Icon: icon.UserRound})
		}
		addPerson.SetItems(items)
		notes.sync(sh.Picks, sh.On, u)
		// What the page says goes with Everything or Pick as it shows,
		// which may wait for the app to have it.
		everything := what.Selected() == 0
		whatSays.Text = "Pick windows, panes and folders."
		if everything {
			whatSays.Text = "All windows, shells, files and tunnels, as you."
		}
		if i := boolIndex(sh.May.Type); mayHeld.settled() && may.Selected() != i {
			may.SetSelected(i, u)
		}
		may.Disabled = everything
		maySays.Text = "Type also lets them hand a pane to their own agent."
		if everything {
			maySays.Text = "Everything lets them do all of it."
		}
		if i := boolIndex(sh.SizeBy == settings.SizeByMe); sizeHeld.settled() && size.Selected() != i {
			size.SetSelected(i, u)
		}
		if i := awayAt(sh.AwayMinutes); awayHeld.settled() && away.Selected() != i {
			away.SetSelected(i, u)
		}
		guests.sync(sh.In, u)
		if u != nil {
			u.Invalidate()
		}
	}}
}

// What This computer, An agent on this computer and Through say on a
// page, and the choices of where a port is reached from.
const (
	hereSays     = "An agent, through kakel -mcp: on this computer, and on the kakels of your network you tick."
	agentWhoSays = "Reads and types in the panes you pick, with a code of its own. Goes with This computer."
	throughSays  = "The saved server that reaches the relay, for a network that cannot reach it."
)

var reachChoices = []string{"Here only", "Any network"}

// toAgent makes the share with id an agent's. It asks first where that
// puts someone out, lets go of something it gives, naming each, or
// throws away its code; Cancel runs undo, and sent runs as it is asked.
func (p *sharingPane) toAgent(id string, u *gunim.UI, undo func(*gunim.UI), sent func(uint64)) {
	sh, ok := p.share(id)
	if !ok {
		undo(u)
		return
	}
	do := func(u *gunim.UI) {
		sent(p.send(app.SetShareHere{ID: id, Here: true}, u))
	}
	if !sh.Live && len(sh.In) == 0 && len(sh.AgentLoses) == 0 && sh.Code == "" {
		do(u)
		return
	}
	var says []string
	if sh.Live || len(sh.In) > 0 {
		says = append(says, "It turns off, and anyone in it is disconnected.")
	}
	says = append(says, "An agent on this computer gets its terminal panes, read only to begin with.")
	if len(sh.AgentLoses) > 0 {
		says = append(says, "It lets go of what an agent cannot take: "+strings.Join(sh.AgentLoses, "; ")+".")
	}
	if sh.Code != "" {
		says = append(says, "Its code stops working.")
	}
	p.w.askDialogOr("Give "+sh.Name+" to an agent?", strings.Join(says, " "), "Give to Agent", u, do, undo)
}

// fromAgent makes agent share id one for people again, through a relay
// or on a port as relay says, asking first where an agent is in it;
// Cancel runs undo.
func (p *sharingPane) fromAgent(id string, relay bool, u *gunim.UI, undo func(*gunim.UI)) {
	do := func(u *gunim.UI) { p.send(app.SetShareHere{ID: id, Relay: relay, Port: !relay}, u) }
	ag, _ := p.st.AgentShare(id)
	if !ag.On {
		do(u)
		return
	}
	p.w.askDialogOr("Let people into "+ag.Name+"?",
		"It turns off, the agent in it is disconnected, and its code stops working. Its panes stay picked, for people to watch.",
		"Let People In", u, do, undo)
}

// anotherTabSays is what Come back from another tab lets in.
const anotherTabSays = "Someone let in by a link can open it again in a new tab, or the same kakel, and come straight back in, with nothing asked. Anyone with their device gets back in as them."

// madeLink is the last one-time link made to a share, shown under
// One-time links while it waits to be opened: the link, Copy, and until
// when it lets someone in. It folds open as a link is made, and shut as
// it is opened, let go or runs out.
type madeLink struct {
	fold *widget.Fold
	link *widget.Label
	note *widget.Label
	copy *widget.Button
	// body is what the fold opens on: the link, Copy, and how long it
	// lasts.
	body gunim.Node
	// shown is the link shown, and until when it lasts; copied says it
	// is on the clipboard, as New Link put it there or Copy did.
	shown  string
	until  time.Time
	copied bool
}

func newMadeLink() *madeLink {
	m := &madeLink{link: selectable(""), note: faintLabel(""), copy: widget.NewButton("Copy")}
	m.link.Fades = true
	m.note.Fades = true
	m.copy.Icon, m.copy.Small = icon.Copy, true
	m.copy.Tooltip = "Copy the link again"
	m.copy.OnClick = func(u *gunim.UI) gunim.Intent {
		u.SetClipboard(m.shown)
		m.copied = true
		m.say(u)
		return nil
	}
	box := codeBox(m.link)
	// A link is long: it wraps in its box, so all of it reads on a
	// narrow page too, in the size of the words round it.
	m.link.NoWrap, m.link.Size = false, widget.TextSize
	row := widget.Row(box, m.copy).Grow(box, 1)
	row.Cross, row.Gap = widget.CrossStart, settingsButtons
	col := widget.Column(row, m.note)
	col.Cross, col.Gap = widget.CrossStretch, settingsDetail
	m.body = under(col, belowPad)
	m.fold = widget.NewFold(m.body, false)
	return m
}

// show shows sh's link, or folds shut when it has none.
func (m *madeLink) show(sh app.ShareState, u *gunim.UI) {
	if sh.Link != m.shown {
		// A new link is on the clipboard already: New Link copied it.
		m.shown, m.until, m.copied = sh.Link, sh.LinkUntil, sh.Link != ""
		if sh.Link != "" {
			// Shutting, the fold keeps the last link it showed.
			m.link.Text = sh.Link
			m.say(u)
		}
		if sh.Link != "" && u != nil {
			// The page scrolls to it, down to when it lasts, where it
			// opens past the window's bottom, as on a narrow page: from
			// the fold's first frames, the scroll following the page
			// down as the fold grows.
			u.Reveal(m.body)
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

// makingLink is what New Link shows while it waits for the relay to
// have the share's place: a bar that says it is on its way, folding open
// under New Link as it is pressed and shut as the link is made.
type makingLink struct{ fold *widget.Fold }

func newMakingLink() *makingLink {
	bar := widget.NewProgressBar()
	bar.Indeterminate = true
	col := widget.Column(faintLabel("Making the link, once the relay has the share…"), widget.NewSized(bar, waitBar, 0))
	col.Cross, col.Gap = widget.CrossStart, settingsDetail
	return &makingLink{fold: widget.NewFold(under(col, belowPad), false)}
}

// say says until when the link lets someone in, and that it is copied.
func (m *madeLink) say(u *gunim.UI) {
	s := "Send it to one person. It opens in a web browser, or in kakel, once, until " + m.until.Format("15:04") + "."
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
	e     *edits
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
func newPeopleChips(e *edits, sh app.ShareState, people []app.Person, add gunim.Node) *peopleChips {
	c := &peopleChips{e: e, share: sh.ID, none: widget.NewFold(faintLabel("Nobody yet."), true), chips: map[string]*widget.Fold{}}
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
	c.wrap = widget.NewWrap(append(kids, add)...)
	c.wrap.Gap, c.wrap.Cross = settingsButtons, widget.CrossCenter
	return c
}

// newChip is the chip of person pp.
func (c *peopleChips) newChip(pp app.Person) *widget.Fold {
	ch := widget.NewChip("", pp.Name)
	ch.Icon = icon.UserRound
	fp, share := pp.Fingerprint, c.share
	ch.OnRemove = countedDo(c.e, func(*gunim.UI) gunim.Intent { return app.SetPersonIn{Fingerprint: fp, Share: share} })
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
	// wait waits for the app to have the box's change.
	wait *waiter
}

// pickThing is a window, or a pane in one, to pick.
type pickThing struct {
	win         int
	pane, title string
}

// syncPicks lists the windows and their panes to pick for share id, sh
// as it is now: a window opened grows in, one closed shrinks out, and
// the boxes move to what is picked.
func syncPicks(list *widget.List, none *widget.Fold, id string, sh app.ShareState, windows []app.PickWindow, e *edits, u *gunim.UI) {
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
			return it.Kind == settings.ItemWindow && it.Live() && it.ID == strconv.Itoa(n)
		})
	}
	show := func(r *pickRow, it pickThing, u *gunim.UI) {
		r.box.Label = it.title
		if it.pane == "" {
			setHeld(r.box, r.wait, whole(it.win), u)
			return
		}
		mine := slices.ContainsFunc(sh.What.Items, func(x settings.ShareItem) bool { return x.Kind == settings.ItemPane && x.Live() && x.ID == it.pane })
		setHeld(r.box, r.wait, whole(it.win) || mine, u)
		r.box.Disabled = whole(it.win)
	}
	widget.Sync(list, u, items,
		func(it pickThing) widget.Key {
			if it.pane != "" {
				return widget.Key("p:" + it.pane)
			}
			return widget.Key("w:" + strconv.Itoa(it.win))
		},
		func(it pickThing) *pickRow {
			r := &pickRow{box: widget.NewCheckbox(it.title), wait: e.hold()}
			if it.pane == "" {
				n := it.win
				r.box.OnChange = heldChange(r.wait, func(v bool, u *gunim.UI) gunim.Intent {
					return edit(id, func(sh *settings.Share) {
						setItem(sh, settings.ShareItem{Kind: settings.ItemWindow, ID: strconv.Itoa(n), Grows: true}, v)
					})
				})
				r.box.Detail = "The whole window, and whatever you move into it."
				r.node = r.box
			} else {
				pid := it.pane
				r.box.OnChange = heldChange(r.wait, func(v bool, u *gunim.UI) gunim.Intent {
					return edit(id, func(sh *settings.Share) { setItem(sh, settings.ShareItem{Kind: settings.ItemPane, ID: pid}, v) })
				})
				r.node = &pickIndent{r.box}
			}
			show(r, it, nil)
			return r
		},
		show)
}

// setItem puts it among what sh gives, or takes it out.
func setItem(sh *settings.Share, it settings.ShareItem, in bool) {
	sh.What.Items = slices.DeleteFunc(sh.What.Items, func(have settings.ShareItem) bool {
		return have.Kind == it.Kind && have.Live() && have.ID == it.ID
	})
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

// hubNoLink says that a network's hub makes no links, for one who has a
// hub and no relay (WORDING.md, "Hub and relay").
const hubNoLink = "A link needs a relay: your hub is for your own computers and phones, and a browser can't reach it."

// noRelaysSays is the line under A relay while the relay list is empty:
// in a network, first that the hub can't stand in for a relay.
func noRelaysSays(inNetwork bool) string {
	const add = "Add a relay under Set up › Relays first."
	if inNetwork {
		return hubNoLink + " " + add
	}
	return add
}

// newLinkWhy says what New Link does, or why it cannot yet.
func newLinkWhy(sh app.ShareState) string {
	switch {
	case !sh.Who.Links:
		return "Tick One-time links first"
	case !sh.Where.OnRelay:
		return "Links go through a relay: tick A relay first"
	case sh.MakingLink:
		return "Making a link: waiting for the relay"
	case !sh.On:
		return "Turns the share on, makes a link for one person and copies it"
	}
	return "Makes a link for one person and copies it"
}

// everythingLinkWhy says what New Link does on remote access's page, or
// why it cannot yet.
func everythingLinkWhy(sh app.ShareState, s app.Serving) string {
	switch {
	case !sh.Who.Links:
		return "Tick One-time links first"
	case !s.RelayOn:
		return "Links go through a relay: tick A relay first"
	case !s.On:
		return "Turn " + settings.EverythingName + " on first"
	case !s.Relayed:
		return "Links go through a relay, and " + settings.EverythingShare + " is not on one"
	}
	return "Makes a link for one person and copies it"
}

// shareStatus is the line under a share's title: off, or where it is
// on. Who is in, and how many, the badge beside the title says, and the
// list under In now, so the line does not say it again.
func shareStatus(sh app.ShareState) string {
	if !sh.Live {
		return "Off"
	}
	var parts []string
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
	if sh.Where.Here {
		parts = append(parts, "for an agent on this computer")
	}
	return onSays(parts)
}

// onSays is what the line under an On share's title says: parts, the
// first in capitals. With none, it says so, rather than On a third time
// beside the badge and the switch.
func onSays(parts []string) string {
	if len(parts) == 0 {
		return "Not reached from anywhere yet"
	}
	return words.UpperFirst(strings.Join(parts, " · "))
}

// atStartWords say what the answer to "When kakel starts" is about. Ask has nothing
// to ask where only the network's own computers come in (app serveAgain).
const atStartWords = "If " + settings.EverythingShare + " was on as kakel last closed. With Ask, it turns on without a question where only your network's computers can come in."

// remotePage is remote access's page: the Everything share, as remote
// access always was.
func (p *sharingPane) remotePage() spPage {
	s := p.st.Serving
	send := func(in gunim.Intent, u *gunim.UI) { p.send(in, u) }
	title := widget.NewLabel(settings.EverythingName)
	state := stateBadge()
	// The badge beside it says On or Off; the switch says nothing more.
	on := widget.NewSwitch("")
	status := newStateLine()
	relayOn, portOn := widget.NewCheckbox("A relay"), widget.NewCheckbox("A port here")
	portOn.SetChecked(!s.NoPort, nil)
	relayOn.SetChecked(s.RelayOn, nil)
	reach := widget.NewDropdown(widget.Labels(reachChoices...))
	reach.Label = "Reached from"
	reach.SetSelected(boolIndex(s.Anywhere), nil)
	port := newTyped("Port", 90, nil)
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
	reach.OnChange = counted(&p.edits, func(i int, u *gunim.UI) gunim.Intent {
		n, _ := strconv.Atoi(port.kept)
		return app.SetServeDefaults{Port: n, Anywhere: i == 1}
	})
	relays := newRelayPicker(s.Relays, s.RelayID, s.RelayVia)
	relays.inNetwork = p.st.Network.In
	relaysAre := relaysShown(s.Relays, s.RelayID, s.RelayVia)
	via, viaIDs := p.w.throughPicker(s.RelayVia)
	via.Label = "Through"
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
	on.Tooltip = "Turn " + settings.EverythingName + " on or off"
	on.OnChange = counted(&p.edits, func(v bool, u *gunim.UI) gunim.Intent {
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
	})
	portMore := widget.NewFold(under(folded(nearRow("Port", port.node), under(nearRow("Reached from", reach), belowPad)), belowPad), !s.NoPort)
	// Through shows only where there is a choice.
	viaFold := widget.NewFold(under(settingRow("Through", throughSays, via), belowPad), len(viaIDs) > 1)
	relayMore := widget.NewFold(under(folded(nearRow("Relay", relays.list), relays.adding, viaFold), belowPad), s.RelayOn)
	changeOff := faintLabel("Turn " + settings.EverythingName + " off to change how it is reached.")
	changeFold := widget.NewFold(changeOff, s.On)
	how := section("Where they reach it", "How your kakel on another computer finds this one.",
		option(relayOn, "From anywhere. The relay passes the bytes along and cannot read them.", relayMore),
		option(portOn, "Same network, or a VPN such as Tailscale.", portMore),
		changeFold)

	code := selectable("")
	copyLink := widget.NewButton("Copy Link")
	copyLink.Icon, copyLink.Kind, copyLink.Small = icon.Copy, widget.ButtonPrimary, true
	copyLink.OnClick = countedDo(&p.edits, func(*gunim.UI) gunim.Intent { return app.CopyRelayLink{} })
	newCode := widget.NewButton("New Code")
	newCode.Icon, newCode.Small = icon.RefreshCw, true
	newCode.OnClick = countedDo(&p.edits, func(*gunim.UI) gunim.Intent { return app.NewRelayCode{} })
	codeRow := codeAndButtons(code, copyLink, newCode)
	typeIt := section("What they type", "At the other end, in Share › Connect to Another kakel.", codeRow,
		faintLabel("Paste the link, or the relay and this code. The code stays the same each time. New Code shuts out the old one."))

	keys := widget.NewList()
	addKey := widget.NewButton("Add Key…")
	addKey.Icon, addKey.Small = icon.Plus, true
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
	// One-time links: anyone who opens one, once let in, uses this whole
	// computer, so the warning stands beside New Link whenever they are
	// ticked, folding in and out with the tick.
	links := widget.NewCheckbox("One-time links")
	linksHeld, askHeld := p.edits.hold(), p.edits.hold()
	links.OnChange = heldChange(linksHeld, func(v bool, u *gunim.UI) gunim.Intent {
		return edit(settings.EverythingID, func(sh *settings.Share) { sh.Who.Links = v })
	})
	newLink := widget.NewButton("New Link")
	newLink.Icon, newLink.Small = icon.Link, true
	newLink.OnClick = countedDo(&p.edits, func(u *gunim.UI) gunim.Intent { return app.NewShareLink{ID: settings.EverythingID} })
	warn := widget.NewLabel(app.EverythingLinkWarning)
	warn.Color = widget.ToastErrorInk
	warnFold := widget.NewFold(under(warn, belowPad), false)
	made := newMadeLink()
	// Whether a link's guest waits for Allow: on as links are ticked on,
	// and off lets the user reach this computer from a browser with
	// nobody at it to press Allow.
	ask := widget.NewCheckbox("Ask me each time")
	ask.Detail = "kakel asks before anyone gets in by a link. Off, a link lets them in at once, and you are told."
	ask.OnChange = heldChange(askHeld, func(v bool, u *gunim.UI) gunim.Intent {
		return edit(settings.EverythingID, func(sh *settings.Share) { sh.Who.Ask = v })
	})
	askFold := widget.NewFold(under(ask, belowPad), false)
	linksRow := option(links, "For anyone, through the relay, in a web browser or in kakel. Each lets one person in, once, within 15 minutes.",
		folded(warnFold, made.fold, askFold), newLink)
	who := section("Who may come in", "Only the keys listed here, and whoever opens a one-time link.",
		problemFold, labelled("Keys let in", "", keys, keyFoot), linksRow)

	host := selectable("")
	host.Face = widget.MonoFont
	copyHost := widget.NewButton("Copy")
	copyHost.Icon, copyHost.Small = icon.Copy, true
	copyHost.OnClick = func(u *gunim.UI) gunim.Intent {
		u.SetClipboard(p.st.Serving.Fingerprint)
		p.w.toast(widget.Toast{Title: "Host key copied", Kind: widget.ToastSuccess}, u)
		return nil
	}
	// The key on one line, Copy right after it, and the words that name
	// it before them: above them where the row runs short, and the key
	// fading at its end only where even the whole row is too short, Copy
	// whole. Kept near, the row is only as wide as they are.
	host.NoWrap = true
	keyAndCopy := widget.Row(host, copyHost).Grow(host, 1)
	keyAndCopy.Cross, keyAndCopy.Gap = widget.CrossCenter, settingsButtons
	knowIt := section("How they know it is this kakel", "The other kakel shows this the first time. It should match.", nearRow("Host key", keyAndCopy),
		faintLabel("It shows here while "+settings.EverythingShare+" is on."))

	guests := newGuestList(&p.edits)
	offAll := widget.NewButton("Disconnect All")
	offAll.Tooltip = "Hang up on every kakel connected. They can connect again while their keys are let in."
	offAll.OnClick = countedDo(&p.edits, func(*gunim.UI) gunim.Intent { return app.DisconnectClients{} })
	atStart := widget.NewSegmented("Ask", "Turn on", "Stay off")
	atStart.OnChange = counted(&p.edits, func(i int, u *gunim.UI) gunim.Intent {
		return app.SetServeAtStart{When: serveAtStart[max(0, min(i, len(serveAtStart)-1))].value}
	})
	tunnels := widget.NewSwitch("")
	tunnels.OnChange = counted(&p.edits, func(v bool, u *gunim.UI) gunim.Intent { return app.SetTunnelsConnect{On: v} })
	options := section("Options", "",
		settingRow("When kakel starts", atStartWords, atStart),
		settingRow("Tunnels may connect servers", "A tunnel may connect a saved server that is not connected yet, when that needs nothing asked here.", tunnels))

	offAll.Small = true
	col := widget.Column(pageHead(title, state, on), status.node,
		faintLabel("Another kakel with an allowed key uses this whole kakel as you. It stays on with no window open."),
		how, typeIt, who, knowIt, section("Connected now", "", guests.node, buttons(offAll)), options)
	col.Cross = widget.CrossStretch
	return spPage{node: col, sync: func(st app.State, u *gunim.UI) {
		s := st.Serving
		relays.inNetwork = st.Network.In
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
		for _, n := range []*widget.Checkbox{relayOn, portOn} {
			n.Disabled = s.On
		}
		port.field.Disabled, reach.Disabled, via.Disabled = s.On, s.On, s.On || len(viaIDs) <= 1
		viaFold.SetOpen(len(viaIDs) > 1, u)
		relays.setDisabled(s.On)
		changeFold.SetOpen(s.On, u)
		portMore.SetOpen(portOn.Checked(), u)
		relayMore.SetOpen(relayOn.Checked(), u)
		if sh, ok := p.share(settings.EverythingID); ok {
			state.Text, state.Ink = shareBadge(sh)
		}
		status.show(remoteStatus(s), state.Ink, s.On)
		showCode(code, s.Code)
		copyLink.Disabled = s.Link == ""
		host.Text = s.Fingerprint
		if host.Text == "" {
			host.Text = "Shown once it is on"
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
			func(pp app.Person) *keyRow { return newKeyRow(&p.edits, pp) },
			func(r *keyRow, pp app.Person, _ *gunim.UI) {
				r.name.Text, r.print.Text = pp.Name, shortPrint(pp.Fingerprint)
			})
		for _, sh := range st.Sharing.Shares {
			if sh.ID == settings.EverythingID {
				guests.sync(sh.In, u)
				offAll.Disabled = len(sh.In) == 0
				linksOn := setHeld(links, linksHeld, sh.Who.Links, u)
				warnFold.SetOpen(linksOn, u)
				made.show(sh, u)
				setHeld(ask, askHeld, sh.Who.Ask, u)
				askFold.SetOpen(linksOn, u)
				newLink.Disabled = !sh.Who.Links || !s.On || !s.Relayed
				newLink.Tooltip = everythingLinkWhy(sh, s)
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

// newTypedLike is t with keep as what its Save, and Enter, do.
func newTypedLike(t *typed, keep func(string, *gunim.UI)) *typed {
	commit := func(u *gunim.UI) {
		s := strings.TrimSpace(t.field.Text())
		if s == t.kept {
			return
		}
		keep(s, u)
		t.changed(u)
	}
	t.save.OnClick = func(u *gunim.UI) gunim.Intent { commit(u); return nil }
	t.field.Keys = enterKeys(commit)
	return t
}

// remoteStatus is the line under Everything's title, as shareStatus is
// under a share's: where it is on. The badge says how many are in.
func remoteStatus(s app.Serving) string {
	if !s.On {
		return "Off"
	}
	var parts []string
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
	return onSays(parts)
}

// keyRow is a key that has remote access, with a bin that takes it away.
type keyRow struct {
	held
	name, print *widget.Label
}

func newKeyRow(e *edits, pp app.Person) *keyRow {
	r := &keyRow{name: widget.NewLabel(pp.Name), print: faintLabel(shortPrint(pp.Fingerprint))}
	r.print.Face = widget.MonoFont
	bin := widget.NewIconButton(icon.Trash2, "Take this key out")
	fp := pp.Fingerprint
	bin.OnClick = countedDo(e, func(*gunim.UI) gunim.Intent { return app.SetPersonRemote{Fingerprint: fp} })
	text := widget.Column(r.name, r.print)
	text.Cross, text.Gap = widget.CrossStretch, settingsDetail
	// The bin right after the key it takes out, not at the far end of a
	// wide page.
	end := widget.NewSpacer()
	row := widget.Row(widget.NewIcon(icon.KeyRound, ""), text, bin, end).Grow(end, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	r.node = row
	return r
}

// codeAndButtons is a code with its buttons right after it, as nearRow
// has a short setting's control. Where the code, or the words that stand
// in for it, would not fit beside them on one line, the buttons glide
// under it.
func codeAndButtons(code *widget.Label, buttons ...gunim.Node) gunim.Node {
	return near(codeBeside(code, buttons...))
}

// codeBeside is a code with its buttons beside it, at the end of all the
// room it is given, or under it, the code kept whole.
func codeBeside(code *widget.Label, buttons ...gunim.Node) *widget.Labelled {
	row := widget.Row(buttons...)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	l := widget.NewLabelled(codeBox(code), row)
	l.Whole, l.Gap = true, settingsControl
	return l
}

// showCode shows a code large, or says in plain small words that there
// is none yet.
func showCode(l *widget.Label, code string) {
	if code == "" {
		l.Text, l.Face, l.Size, l.Color = "Made when it is turned on", widget.Font, widget.TextSize, look.Faint
		return
	}
	l.Text, l.Face, l.Size, l.Color = code, widget.MonoFont, widget.DialogTitleSize, widget.Ink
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
func syncShareFolders(list *widget.List, id string, sh app.ShareState, e *edits, u *gunim.UI) {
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
			r.may.OnChange = counted(e, func(i int, u *gunim.UI) gunim.Intent {
				files := filesOfMay(i)
				return edit(id, func(sh *settings.Share) { setFolder(sh, path, &files) })
			})
			drop := widget.NewIconButton(icon.X, "Stop sharing this folder")
			drop.OnClick = countedDo(e, func(*gunim.UI) gunim.Intent {
				return edit(id, func(sh *settings.Share) { setFolder(sh, path, nil) })
			})
			controls := widget.Row(r.may, drop)
			controls.Cross, controls.Gap = widget.CrossCenter, settingsControl
			// The path whole on its line: where it does not fit beside
			// what may be done, it stands above it.
			row := widget.NewLabelled(folderLabel(path), controls)
			row.Whole = true
			r.node = &pickIndent{row}
			show(r, it, nil)
			return r
		},
		show)
}
