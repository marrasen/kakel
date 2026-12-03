package view

import (
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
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

// typed is a line typed and kept with its own Save, which wakes once
// the line says something new.
type typed struct {
	field *widget.TextField
	save  *widget.Button
	kept  string
	node  gunim.Node
}

// newTyped makes a line kept by keep, as wide as width.
func newTyped(placeholder string, width float32, keep func(s string, u *gunim.UI)) *typed {
	t := &typed{field: widget.NewTextField(), save: widget.NewButton("Save")}
	t.field.Placeholder = placeholder
	t.save.Disabled = true
	commit := func(u *gunim.UI) {
		s := strings.TrimSpace(t.field.Text())
		if s == t.kept {
			return
		}
		t.save.Disabled = true
		keep(s, u)
		u.Invalidate()
	}
	t.save.OnClick = func(u *gunim.UI) gunim.Intent { commit(u); return nil }
	t.field.OnChange = func(s string, u *gunim.UI) gunim.Intent {
		t.save.Disabled = strings.TrimSpace(s) == t.kept
		u.Invalidate()
		return nil
	}
	t.field.Keys = enterKeys(commit)
	r := widget.Row(widget.NewSized(t.field, width, 0), t.save)
	r.Cross, r.Gap = widget.CrossCenter, settingsButtons
	t.node = r
	return t
}

// show shows s as what is kept, unless something else is typed there.
func (t *typed) show(s string, u *gunim.UI) {
	was, now := t.kept, strings.TrimSpace(t.field.Text())
	t.kept = s
	if now == was || now == s {
		if t.field.Text() != s {
			t.field.SetText(s, u)
		}
		t.save.Disabled = true
		return
	}
	t.save.Disabled = false
}

// sharePage is the page of the share with id.
func (p *sharingPane) sharePage(id string) spPage {
	sh0, _ := p.share(id)
	send := func(in gunim.Intent, u *gunim.UI) { p.send(in, u) }
	title := widget.NewLabel(sh0.Name)
	on := widget.NewSwitch("On")
	on.OnChange = func(v bool, u *gunim.UI) gunim.Intent { return app.TurnShare{ID: id, On: v} }
	status := faintLabel("")
	name := newTyped("Name", 260, func(s string, u *gunim.UI) {
		if s == "" {
			p.w.toast(widget.Toast{Title: "A share needs a name"}, u)
			return
		}
		send(edit(id, func(sh *settings.Share) { sh.Name = s }), u)
	})

	// 1: where they reach it.
	relayBox, portBox := widget.NewCheckbox("A relay"), widget.NewCheckbox("A port here")
	relays := p.st.Serving.Relays
	relayLabels := make([]string, len(relays))
	for i, r := range relays {
		relayLabels[i] = r.Host
		if relayLabels[i] == "" {
			relayLabels[i] = "A relay kakel cannot read"
		}
	}
	relayPick := widget.NewDropdown(widget.Labels(relayLabels...))
	relayPick.Label = "Relay"
	via, viaIDs := p.w.throughPicker(machines.ID(sh0.Where.RelayVia))
	via.Label = "Through"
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
	reach := widget.NewDropdown(widget.Labels("This machine only", "All networks"))
	reach.Label = "Listen on"
	reach.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		return edit(id, func(sh *settings.Share) {
			sh.Where.Reach = settings.ReachHere
			if i == 1 {
				sh.Where.Reach = settings.ReachAnywhere
			}
		})
	}
	port := newTyped("Port", 90, func(s string, u *gunim.UI) {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 65535 {
			p.w.toast(widget.Toast{Title: "Not a port", Body: s + " is not a port number from 1 to 65535.", Kind: widget.ToastError}, u)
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
	relayMore := widget.NewFold(under(folded(relayPick, via), spIndent), sh0.Where.OnRelay)
	portMore := widget.NewFold(under(folded(port.node, reach), spIndent), sh0.Where.OnPort)
	where := spSection(spStep(1, "Where they reach it"),
		spTick(relayBox, "From anywhere. The relay passes the bytes along and cannot read them."), relayMore, noRelaysFold(noRelays, len(relays) == 0),
		spTick(portBox, "Same network, or a VPN such as Tailscale."), portMore)

	// 2: who may come in.
	var chips []gunim.Node
	var addable []app.Person
	for _, pp := range p.st.Sharing.People {
		if slices.Contains(sh0.Who.People, pp.Fingerprint) {
			c := widget.NewChip("", pp.Name)
			c.Icon = icon.UserRound
			fp := pp.Fingerprint
			c.OnRemove = func(*gunim.UI) gunim.Intent { return app.SetPersonIn{Fingerprint: fp, Share: id} }
			chips = append(chips, c)
		} else {
			addable = append(addable, pp)
		}
	}
	addItems := []widget.MenuItem{{Label: "Someone new…", Icon: icon.Plus}}
	for _, pp := range addable {
		addItems = append(addItems, widget.MenuItem{Label: pp.Name, Icon: icon.UserRound})
	}
	addPerson := widget.NewMenuButton("Add person", addItems)
	addPerson.Icon = icon.Plus
	addPerson.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		if i <= 0 {
			p.addFor = id
			p.pick(app.SharingRowAddPerson, u)
			return nil
		}
		return app.SetPersonIn{Fingerprint: addable[i-1].Fingerprint, Share: id, In: true}
	}
	if len(chips) == 0 {
		chips = append(chips, faintLabel("Nobody yet."))
	}
	chipRow := widget.Row(append(chips, addPerson)...)
	chipRow.Cross, chipRow.Gap = widget.CrossCenter, settingsButtons
	people := folded(widget.NewLabel("People you know"),
		under(faintLabel(`Their kakel's key. "Remember" after you allow someone adds them here.`), spIndent),
		under(chipRow, spIndent))
	links := widget.NewCheckbox("One-time links")
	links.OnChange = func(v bool, u *gunim.UI) gunim.Intent { return edit(id, func(sh *settings.Share) { sh.Who.Links = v }) }
	newLink := widget.NewButton("New Link")
	newLink.Icon = icon.Link
	newLink.OnClick = func(u *gunim.UI) gunim.Intent { return app.NewShareLink{ID: id} }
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
	codeRow := widget.Row(code, widget.NewSpacer(), copyCode, newCode)
	codeRow.Grow(codeRow.Children()[1], 1)
	codeRow.Cross, codeRow.Gap = widget.CrossCenter, settingsButtons
	codeMore := widget.NewFold(under(codeRow, spIndent), sh0.Who.Code)
	ask := widget.NewSwitch("Ask me each time")
	ask.OnChange = func(v bool, u *gunim.UI) gunim.Intent { return edit(id, func(sh *settings.Share) { sh.Who.Ask = v }) }
	who := spSection(spStep(2, "Who may come in"),
		people,
		spTick(links, "For anyone, in kakel. Each lets one person in, once, within 15 minutes.", newLink),
		spTick(codeBox, "Typed into Connect to Another kakel, with the relay. Lasts until you make a new one."), codeMore,
		spTick(ask, "kakel asks before anyone gets in, known people too."))

	// 3: what they get.
	what := widget.NewSegmented("Everything", "Pick")
	what.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		return edit(id, func(sh *settings.Share) { sh.What.Everything = i == 0 })
	}
	whatSays := faintLabel("")
	lost := faintLabel("Windows and panes picked before kakel last started are no longer shared, as kakel counts them again each time it starts. Pick them again.")
	lost.Color = look.Guest
	lostFold := widget.NewFold(lost, sh0.PicksLost)
	var picks []gunim.Node
	type paneBox struct {
		box  *widget.Checkbox
		win  int
		pane string
	}
	var boxes []paneBox
	for _, win := range p.st.Sharing.Windows {
		n := win.N
		wb := widget.NewCheckbox(win.Title)
		wb.OnChange = func(v bool, u *gunim.UI) gunim.Intent {
			return edit(id, func(sh *settings.Share) {
				setItem(sh, settings.ShareItem{Kind: settings.ItemWindow, ID: strconv.Itoa(n), Grows: true}, v)
			})
		}
		boxes = append(boxes, paneBox{box: wb, win: n})
		picks = append(picks, spTick(wb, "The whole window, and whatever you move into it."))
		for _, pn := range win.Panes {
			pid := pn.ID
			pb := widget.NewCheckbox(pn.Title)
			pb.OnChange = func(v bool, u *gunim.UI) gunim.Intent {
				return edit(id, func(sh *settings.Share) { setItem(sh, settings.ShareItem{Kind: settings.ItemPane, ID: pid}, v) })
			}
			boxes = append(boxes, paneBox{box: pb, win: n, pane: pid})
			picks = append(picks, under(pb, spIndent))
		}
	}
	if len(picks) == 0 {
		picks = append(picks, faintLabel("No window has a pane to share."))
	}
	pickFold := widget.NewFold(folded(picks...), !sh0.What.Everything)
	whatRow := widget.Row(what, whatSays).Grow(whatSays, 1)
	whatRow.Cross, whatRow.Gap = widget.CrossCenter, settingsControl
	get := spSection(spStep(3, "What they get"), whatRow, lostFold, pickFold)

	// 4: what they may do.
	may := widget.NewSegmented("Watch", "Type")
	may.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		return edit(id, func(sh *settings.Share) { sh.May.Type = i == 1 })
	}
	maySays := faintLabel("")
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
	do := spSection(spStep(4, "What they may do"),
		settingRow("Terminals", "", folded(may, maySays)),
		settingRow("Size set by", "Who sets the size of the panes shared. With several in, the last one to type.", size),
		settingRow("Keep while away", "How long a place is kept for someone whose connection drops.", away))

	guests := newGuestList()
	remove := widget.NewButton("Remove Share…")
	remove.Kind, remove.Icon = widget.ButtonDanger, icon.Trash2
	remove.OnClick = func(u *gunim.UI) gunim.Intent {
		p.w.askDialog("Remove "+sh0.Name+"?", "Everyone in it is sent away, and its links and code stop working.", "Remove", u,
			func(u *gunim.UI) { send(app.RemoveShare{ID: id}, u) })
		return nil
	}

	col := widget.Column(spTitleRow(title, on), status, settingRow("Name", "", name.node), where, who, get, do,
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
		relayMore.SetOpen(sh.Where.OnRelay && len(relays) > 0, u)
		if i := slices.IndexFunc(relays, func(r app.RelayChoice) bool { return r.ID == sh.Where.Relay }); i >= 0 && relayPick.Selected() != i {
			relayPick.SetSelected(i, u)
		}
		if i := slices.Index(viaIDs, machines.ID(sh.Where.RelayVia)); i >= 0 && via.Selected() != i {
			via.SetSelected(i, u)
		}
		via.Disabled = len(viaIDs) <= 1
		setOn(portBox, sh.Where.OnPort, u)
		portMore.SetOpen(sh.Where.OnPort, u)
		if sh.Where.Port != nil {
			port.show(strconv.Itoa(*sh.Where.Port), u)
		}
		if i := boolIndex(sh.Where.Reach == settings.ReachAnywhere); reach.Selected() != i {
			reach.SetSelected(i, u)
		}
		setOn(links, sh.Who.Links, u)
		newLink.Disabled = !sh.Who.Links || !sh.Live || !sh.Where.OnRelay
		newLink.Tooltip = newLinkWhy(sh)
		setOn(codeBox, sh.Who.Code, u)
		codeMore.SetOpen(sh.Who.Code, u)
		showCode(code, sh.Code)
		copyCode.Disabled = !sh.Live || !sh.Where.OnRelay
		setOn(ask, sh.Who.Ask, u)
		if i := boolIndex(!sh.What.Everything); what.Selected() != i {
			what.SetSelected(i, u)
		}
		pickFold.SetOpen(!sh.What.Everything, u)
		lostFold.SetOpen(sh.PicksLost && !sh.What.Everything, u)
		whatSays.Text = "Pick windows and panes."
		if sh.What.Everything {
			whatSays.Text = "Every window, new shells, files and tunnels, as you."
		}
		for _, b := range boxes {
			whole := slices.ContainsFunc(sh.What.Items, func(it settings.ShareItem) bool {
				return it.Kind == settings.ItemWindow && it.ID == strconv.Itoa(b.win)
			})
			if b.pane == "" {
				setOn(b.box, whole, u)
				continue
			}
			mine := slices.ContainsFunc(sh.What.Items, func(it settings.ShareItem) bool { return it.Kind == settings.ItemPane && it.ID == b.pane })
			setOn(b.box, whole || mine, u)
			b.box.Disabled = whole
		}
		if i := boolIndex(sh.May.Type); may.Selected() != i {
			may.SetSelected(i, u)
		}
		may.Disabled = sh.What.Everything
		maySays.Text = "Type also lets them hand a pane to their own agent."
		if sh.What.Everything {
			maySays.Text = "Everything lets them do all of it."
		}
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

// noRelaysFold says to add a relay, while there is none.
func noRelaysFold(n gunim.Node, open bool) gunim.Node {
	return widget.NewFold(under(n, spIndent), open)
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

// newLinkWhy says what New Link does, or why it cannot yet.
func newLinkWhy(sh app.ShareState) string {
	switch {
	case !sh.Who.Links:
		return "Tick One-time links first"
	case !sh.Where.OnRelay:
		return "Links go through a relay: tick A relay first"
	case !sh.Live:
		return "Turn the share on first"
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
	on := widget.NewSwitch("On")
	status := faintLabel("")
	portOn, relayOn := widget.NewSwitch("On a port of this computer"), widget.NewSwitch("Through a relay")
	portOn.SetChecked(!s.NoPort, nil)
	relayOn.SetChecked(s.RelayOn, nil)
	reach := widget.NewDropdown(widget.Labels("This machine only", "All networks"))
	reach.Label = "Listen on"
	reach.SetSelected(boolIndex(s.Anywhere), nil)
	port := newTyped("Port", 90, nil)
	port.field.SetText(strconv.Itoa(s.Port), nil)
	port.kept = strconv.Itoa(s.Port)
	keepPort := func(text string, u *gunim.UI) {
		n, err := strconv.Atoi(text)
		if err != nil || n < 0 || n > 65535 {
			p.w.toast(widget.Toast{Title: "Not a port", Body: text + " is not a port number. 0 picks a free one.", Kind: widget.ToastError}, u)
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
	portMore := widget.NewFold(under(folded(port.node, reach), spIndent), !s.NoPort)
	relayMore := widget.NewFold(under(folded(relays.node, via), spIndent), s.RelayOn)
	changeOff := faintLabel("Turn remote access off to change how it is reached.")
	changeFold := widget.NewFold(changeOff, s.On)
	how := spSection(spStep(1, "How they reach this kakel"),
		spTick(portOn, "For machines on the same network, or a VPN such as Tailscale."), portMore,
		spTick(relayOn, "When the other computer cannot reach this one. Both reach the relay instead."), relayMore, changeFold)

	code := selectable("")
	code.Face, code.Size = widget.MonoFont, spCode
	copyLink := widget.NewButton("Copy Link")
	copyLink.Icon, copyLink.Kind = icon.Copy, widget.ButtonPrimary
	copyLink.OnClick = func(*gunim.UI) gunim.Intent { return app.CopyRelayLink{} }
	newCode := widget.NewButton("New Code")
	newCode.Icon = icon.RefreshCw
	newCode.OnClick = func(*gunim.UI) gunim.Intent { return app.NewRelayCode{} }
	codeRow := widget.Row(code, widget.NewSpacer(), copyLink, newCode)
	codeRow.Grow(codeRow.Children()[1], 1)
	codeRow.Cross, codeRow.Gap = widget.CrossCenter, settingsButtons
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
	keyFoot := widget.Row(addKey, faintLabel("Only these keys get in, through the port or the relay alike."))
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
	hostRow := widget.Row(widget.NewLabel("Host key"), host, widget.NewSpacer(), copyHost)
	hostRow.Grow(hostRow.Children()[2], 1)
	hostRow.Cross, hostRow.Gap = widget.CrossCenter, settingsButtons
	knowIt := spSection(spStep(4, "How they know it is this kakel"), hostRow,
		faintLabel("The other kakel shows this the first time. It should match. It shows here while remote access is on."))

	guests := newGuestList()
	atStart := widget.NewSegmented("Ask", "Turn on", "Stay off")
	atStart.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		return app.SetServeAtStart{When: serveAtStart[max(0, min(i, len(serveAtStart)-1))].value}
	}
	tunnels := widget.NewSwitch("")
	tunnels.OnChange = func(v bool, u *gunim.UI) gunim.Intent { return app.SetTunnelsConnect{On: v} }
	options := spSection(spHeading("Options"),
		settingRow("When kakel starts", "If remote access was on as kakel last closed.", atStart),
		settingRow("Tunnels may connect servers", "A tunnel may connect a saved server that is not connected yet, when that needs nothing asked here.", tunnels))

	col := widget.Column(spTitleRow(title, on), status,
		faintLabel("Another kakel with an allowed key uses this whole kakel as you. It stays on with no window open."),
		how, typeIt, who, knowIt, spSection(spHeading("Connected now"), guests.node), options)
	col.Cross, col.Gap = widget.CrossStretch, spGap
	return spPage{node: col, sync: func(st app.State, u *gunim.UI) {
		s := st.Serving
		setOn(on, s.On, u)
		for _, n := range []*widget.Switch{portOn, relayOn} {
			n.Disabled = s.On
		}
		port.field.Disabled, reach.Disabled, via.Disabled = s.On, s.On, s.On || len(viaIDs) <= 1
		relays.setDisabled(s.On)
		changeFold.SetOpen(s.On, u)
		portMore.SetOpen(portOn.Checked(), u)
		relayMore.SetOpen(relayOn.Checked(), u)
		status.Text = remoteStatus(s)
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
			func(pp app.Person) *keyRow { return newKeyRow(pp) },
			func(r *keyRow, pp app.Person, _ *gunim.UI) {
				r.name.Text, r.print.Text = pp.Name, shortPrint(pp.Fingerprint)
			})
		for _, sh := range st.Sharing.Shares {
			if sh.ID == settings.EverythingID {
				guests.sync(sh.In, u)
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
		t.save.Disabled = true
		keep(s, u)
		u.Invalidate()
	}
	t.save.OnClick = func(u *gunim.UI) gunim.Intent { commit(u); return nil }
	t.field.Keys = enterKeys(commit)
	return t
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
	name, print *widget.Label
	guestRow
}

func newKeyRow(pp app.Person) *keyRow {
	r := &keyRow{name: widget.NewLabel(pp.Name), print: faintLabel(shortPrint(pp.Fingerprint))}
	r.print.Face = widget.MonoFont
	bin := widget.NewIconButton(icon.Trash2, "Take its remote access away")
	fp := pp.Fingerprint
	bin.OnClick = func(*gunim.UI) gunim.Intent { return app.SetPersonRemote{Fingerprint: fp} }
	text := widget.Column(r.name, r.print)
	text.Cross, text.Gap = widget.CrossStretch, settingsDetail
	r.node = widget.Row(widget.NewIcon(icon.KeyRound, ""), text, bin).Grow(text, 1)
	r.node.Cross, r.node.Gap = widget.CrossCenter, settingsButtons
	return r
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
