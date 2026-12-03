package view

import (
	"image/color"
	"net"
	"slices"
	"strconv"
	"strings"

	gi "github.com/marrasen/gunim/input"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/agenthost"
	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
	"github.com/marrasen/kakel/words"
)

// The Sharing pane's other pages: a person, adding a person or a share,
// the relays, plain ssh's tunnels, the window links and the agent.

// enterKeys has Enter, alone, do commit.
func enterKeys(commit func(*gunim.UI)) func(gi.KeyPress, *gunim.UI) bool {
	return func(k gi.KeyPress, u *gunim.UI) bool {
		if k.Key != gi.KeyEnter || k.Mods != 0 {
			return false
		}
		commit(u)
		return true
	}
}

// askDialog asks title, with text under it, and runs yes on the button
// named yes, which does harm.
func (w *Window) askDialog(title, text, yes string, u *gunim.UI, then func(*gunim.UI)) {
	d := widget.NewDialog(title)
	d.Body = widget.NewLabel(text)
	d.SetButtons(yes, "Cancel")
	d.Danger = true
	d.OnAccept = func(u *gunim.UI) gunim.Intent { then(u); return app.DialogClosed{} }
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// personPage is the page of the person with fingerprint fp: their name,
// remote access, and the shares that let them in.
func (p *sharingPane) personPage(fp string) spPage {
	pp, _ := p.person(fp)
	title := widget.NewLabel(pp.Name)
	name := newTyped("Name", 260, func(s string, u *gunim.UI) { p.send(app.RenamePerson{Fingerprint: fp, Name: s}, u) })
	print := selectable(fp)
	print.Face = widget.MonoFont
	remoteOn := widget.NewSwitch("Remote access")
	remoteOn.OnChange = func(v bool, u *gunim.UI) gunim.Intent { return app.SetPersonRemote{Fingerprint: fp, On: v} }
	var rows []gunim.Node
	boxes := map[string]*widget.Checkbox{}
	for _, sh := range p.st.Sharing.Shares {
		if sh.ID == settings.EverythingID {
			continue
		}
		id := sh.ID
		b := widget.NewCheckbox(sh.Name)
		b.OnChange = func(v bool, u *gunim.UI) gunim.Intent { return app.SetPersonIn{Fingerprint: fp, Share: id, In: v} }
		boxes[id] = b
		rows = append(rows, b)
	}
	if len(rows) == 0 {
		rows = append(rows, faintLabel("There is no share yet. Add one with the + beside Shares."))
	}
	forget := widget.NewButton("Forget Them…")
	forget.Kind, forget.Icon = widget.ButtonDanger, icon.Trash2
	forget.OnClick = func(u *gunim.UI) gunim.Intent {
		p.w.askDialog("Forget "+pp.Name+"?", "Their key loses remote access and every share, and anyone it let in now is sent away.", "Forget", u,
			func(u *gunim.UI) { p.send(app.RemovePerson{Fingerprint: fp}, u) })
		return nil
	}
	col := widget.Column(spTitleRow(title), settingRow("Name", "", name.node), settingRow("Key", "", print),
		spSection(spHeading("Remote access"), spTick(remoteOn, "Their kakel uses this whole kakel as you, while remote access is on.")),
		spSection(spHeading("Shares that let them in"), rows...), buttons(forget))
	col.Cross, col.Gap = widget.CrossStretch, spGap
	return spPage{node: col, sync: func(st app.State, u *gunim.UI) {
		pp, ok := p.person(fp)
		if !ok {
			return
		}
		title.Text = pp.Name
		name.show(pp.Name, u)
		setOn(remoteOn, pp.Remote, u)
		for id, b := range boxes {
			setOn(b, slices.Contains(pp.Shares, id), u)
		}
	}}
}

// addPersonPage adds a key: pasted, or one of this machine's.
func (p *sharingPane) addPersonPage() spPage {
	into := p.addFor
	key := widget.NewTextField()
	key.Placeholder = "ssh-ed25519 AAAA… name"
	add := widget.NewButton("Add")
	add.Kind = widget.ButtonPrimary
	commit := func(u *gunim.UI) {
		if strings.TrimSpace(key.Text()) == "" {
			u.Focus(key)
			return
		}
		p.send(app.AddPerson{Text: key.Text(), Share: into}, u)
		p.back(into, u)
	}
	add.OnClick = func(u *gunim.UI) gunim.Intent { commit(u); return nil }
	key.Keys = enterKeys(commit)
	row := widget.Row(key, add).Grow(key, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	parts := []gunim.Node{spTitleRow(widget.NewLabel("Add a person")),
		faintLabel("A person is their kakel's public key: the .pub file beside their key, or what Share › Connect to Another kakel shows them."),
		spSection(spHeading("Paste their key"), row)}
	if here := p.st.Sharing.Here; len(here) > 0 {
		var rows []gunim.Node
		for _, k := range here {
			path := k.Path
			b := widget.NewButton("Add")
			b.OnClick = func(u *gunim.UI) gunim.Intent {
				p.send(app.AddPerson{Path: path, Share: into}, u)
				p.back(into, u)
				return nil
			}
			rows = append(rows, settingRow(k.Name, k.Path, b))
		}
		parts = append(parts, spSection(spHeading("Or a key on this machine"), rows...))
	}
	switch {
	case into == settings.EverythingID:
		parts = append(parts, faintLabel("They get remote access: their kakel uses this whole kakel as you."))
	case into != "":
		sh, _ := p.share(into)
		parts = append(parts, faintLabel("They are let into "+sh.Name+", and nothing else."))
	default:
		parts = append(parts, faintLabel("Known people reach nothing until you let them into a share, or give them remote access."))
	}
	col := widget.Column(parts...)
	col.Cross, col.Gap = widget.CrossStretch, spGap
	return spPage{node: col}
}

// back goes to the page a person was added from.
func (p *sharingPane) back(into string, u *gunim.UI) {
	if into != "" {
		p.pick(app.SharingRowShare+into, u)
	}
}

// addSharePage names a new share.
func (p *sharingPane) addSharePage() spPage {
	name := widget.NewTextField()
	name.Placeholder = "Pairing with Bob"
	create := widget.NewButton("Create")
	create.Kind = widget.ButtonPrimary
	commit := func(u *gunim.UI) {
		if strings.TrimSpace(name.Text()) == "" {
			u.Focus(name)
			return
		}
		p.send(app.AddShare{Name: name.Text()}, u)
	}
	create.OnClick = func(u *gunim.UI) gunim.Intent { commit(u); return nil }
	name.Keys = enterKeys(commit)
	row := widget.Row(name, create).Grow(name, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	col := widget.Column(spTitleRow(widget.NewLabel("Add a share")),
		faintLabel("A share lets people in to what you pick, and nothing else. It starts off, through the default relay, for one-time links, asking you each time, to watch. Change any of it on its page."),
		spSection(spHeading("Name"), row))
	col.Cross, col.Gap = widget.CrossStretch, spGap
	return spPage{node: col}
}

// relaysPage is the relay list, the proxy, and how to run a relay.
func (p *sharingPane) relaysPage() spPage {
	s := p.st.Serving
	var parts []gunim.Node
	parts = append(parts, spTitleRow(widget.NewLabel("Relays")),
		faintLabel("A relay joins two ends that cannot reach each other. Remote access, shares and Connect to Another kakel all pick from this one list."))
	stars := map[string]*widget.IconButton{}
	for _, r := range s.Relays {
		id := r.ID
		hostName := r.Host
		if hostName == "" {
			hostName = "A relay kakel cannot read"
		}
		t := widget.NewLabel(hostName)
		t.Face = widget.BoldFont
		star := widget.NewIconButton(icon.Star, "Make it the one new shares use")
		star.OnClick = func(*gunim.UI) gunim.Intent { return app.SetDefaultRelay{ID: id} }
		stars[id] = star
		bin := widget.NewIconButton(icon.Trash2, "Take it off the list")
		bin.OnClick = func(*gunim.UI) gunim.Intent { return app.RemoveRelay{ID: id} }
		top := widget.Row(widget.NewIcon(icon.Server, ""), t, widget.NewSpacer(), star, bin)
		top.Grow(top.Children()[2], 1)
		top.Cross, top.Gap = widget.CrossCenter, settingsButtons
		via, ids := p.w.throughPicker(r.Via)
		via.Label = "Through"
		via.Disabled = len(ids) <= 1
		via.OnChange = func(i int, u *gunim.UI) gunim.Intent {
			return app.SetRelayVia{ID: id, Via: ids[max(0, min(i, len(ids)-1))]}
		}
		col := widget.Column(top, settingRow("Through", "Offered first when a use picks it. Each use keeps its own.", via))
		col.Cross, col.Gap = widget.CrossStretch, spRows
		parts = append(parts, widget.NewCard(col))
	}
	if len(s.Relays) == 0 {
		parts = append(parts, faintLabel("There is no relay yet."))
	}
	url := widget.NewTextField()
	url.Placeholder = "Paste https://relay.example.com/k/…"
	add := widget.NewButton("Add")
	add.Kind = widget.ButtonPrimary
	commit := func(u *gunim.UI) {
		if _, err := relay.ParseURL(strings.TrimSpace(url.Text())); err != nil {
			p.w.toast(widget.Toast{Title: "Not a relay's URL", Body: words.UpperFirst(err.Error()) + ".", Kind: widget.ToastError}, u)
			return
		}
		p.send(app.AddRelay{URL: url.Text()}, u)
		url.SetText("", u)
	}
	add.OnClick = func(u *gunim.UI) gunim.Intent { commit(u); return nil }
	url.Keys = enterKeys(commit)
	addRow := widget.Row(url, add).Grow(url, 1)
	addRow.Cross, addRow.Gap = widget.CrossCenter, settingsButtons
	parts = append(parts, spSection(spHeading("Add a relay"), addRow, faintLabel("The URL holds the relay's secret. Keep it to the people who should use it.")))
	proxy := newTyped("the system's", 260, func(t string, u *gunim.UI) {
		if _, err := relay.ParseProxy(t); err != nil {
			p.w.toast(widget.Toast{Title: "Not a proxy", Body: words.UpperFirst(err.Error()) + ".", Kind: widget.ToastError}, u)
			return
		}
		p.send(app.SetRelayProxy{Proxy: t}, u)
	})
	parts = append(parts, spSection(spHeading("Proxy"), settingRow("HTTP proxy",
		`Empty uses HTTPS_PROXY or the Windows proxy. "none" goes straight there.`, proxy.node)))
	run := "kakel -relay -domain relay.example.com"
	line := selectable(run)
	line.Face = widget.MonoFont
	copyIt := widget.NewButton("Copy")
	copyIt.Icon = icon.Copy
	copyIt.OnClick = func(u *gunim.UI) gunim.Intent {
		u.SetClipboard(run)
		p.w.toast(widget.Toast{Title: "Command copied", Kind: widget.ToastSuccess}, u)
		return nil
	}
	runRow := widget.Row(line, copyIt).Grow(line, 1)
	runRow.Cross, runRow.Gap = widget.CrossCenter, settingsButtons
	parts = append(parts, spSection(spHeading("Run your own"), runRow,
		faintLabel("On a server with ports 443 and 80 open. It prints its URL to paste above. Behind nginx or Caddy, use -listen 127.0.0.1:8080 instead.")))
	col := widget.Column(parts...)
	col.Cross, col.Gap = widget.CrossStretch, spRows
	return spPage{node: col, sync: func(st app.State, u *gunim.UI) {
		proxy.show(st.Serving.Proxy, u)
		for _, r := range st.Serving.Relays {
			if b := stars[r.ID]; b != nil {
				b.Ink, b.Tooltip = starInk(r.Default)
			}
		}
		if u != nil {
			u.Invalidate()
		}
	}}
}

// sshPage explains plain ssh's tunnels through this kakel.
func (p *sharingPane) sshPage() spPage {
	s := p.st.Serving
	host := s.Host
	if host == "" {
		host = "this-machine"
	}
	port := strconv.Itoa(s.Port)
	if s.On && s.Addr != "" {
		if _, pt, err := net.SplitHostPort(s.Addr); err == nil {
			port = pt
		}
	}
	direct := s.On && s.Addr != "" || !s.On && !s.NoPort
	relayed := s.Relayed || !s.On && s.RelayOn
	parts := []gunim.Node{spTitleRow(widget.NewLabel("Tunnels with ssh"))}
	say := func(text string) { parts = append(parts, widget.NewLabel(text)) }
	example := func(title, cmd string) {
		line := selectable(cmd)
		line.Face = widget.MonoFont
		copyIt := widget.NewButton("Copy")
		copyIt.Icon = icon.Copy
		copyIt.OnClick = func(u *gunim.UI) gunim.Intent {
			u.SetClipboard(cmd)
			p.w.toast(widget.Toast{Title: "Command copied", Kind: widget.ToastSuccess}, u)
			return nil
		}
		row := widget.Row(line, copyIt).Grow(line, 1)
		row.Cross, row.Gap = widget.CrossCenter, settingsButtons
		parts = append(parts, widget.NewCard(folded(faintLabel(title), row)))
	}
	say("Plain ssh, on any machine, can make tunnels through this kakel, with the keys that have remote access. There is no shell, so -N is always given.")
	if direct {
		example("Port 8080 on the other machine reaches intranet port 80, as this machine finds it:",
			"ssh -p "+port+" -N -L 8080:intranet:80 kakel@"+host)
		if !s.Anywhere {
			say("The port listens on this machine only. For another machine, choose all networks, or a relay.")
		}
	}
	if relayed {
		link := s.Link
		if link == "" {
			link = "<the relay's URL>#<code>"
		}
		example("Through the relay, with kakel on the other machine to reach it:",
			`ssh -o ProxyCommand="kakel -relay-pipe `+link+`" -N -L 8080:intranet:80 kakel@`+host)
	}
	if !direct && !relayed {
		say("Turn on remote access first, on a port or through a relay.")
	}
	say("The user name says where the tunnel goes out from: kakel for this machine, or a machine saved here, by its name in lower case with dashes for spaces.")
	var names []string
	for _, h := range p.w.saved {
		names = append(names, remote.CommandName(h.Name))
	}
	if len(names) > 0 {
		at := "-p " + port + " "
		if !direct {
			at = ""
		}
		example("For instance, out from "+p.w.saved[0].Name+":", "ssh "+at+"-N -L 8080:intranet:80 "+names[0]+"@"+host)
		parts = append(parts, selectable("Saved here: "+strings.Join(names, ", ")))
	}
	if s.TunnelsConnect {
		say("A saved server that is not connected is connected to on the way, when that needs nothing asked here. Otherwise the tunnel is refused, saying to connect it here first.")
	} else {
		say("A saved server has to be connected here already. Remote access › Options › Tunnels may connect servers lets a tunnel connect it on the way.")
	}
	if direct {
		example("-J and -W work the same way. To reach intranet's own ssh through this kakel:", "ssh -J kakel@"+host+":"+port+" user@intranet")
	}
	if s.Fingerprint != "" {
		say("ssh asks to trust this kakel's host key the first time; it should be this one:")
		parts = append(parts, selectable(s.Fingerprint))
	}
	col := widget.Column(parts...)
	col.Cross, col.Gap = widget.CrossStretch, spRows
	return spPage{node: col}
}

// linksPage shares this window with a link, for a web browser: what the
// Share Window with Link dialog was.
func (p *sharingPane) linksPage(u *gunim.UI) spPage {
	b := newLinkBox(p.w, nil)
	b.create.Disabled = p.w.linkSetup.NoClient
	p.w.linkBox = b
	b.sync(p.w.linksHere(), nil)
	b.tick(u)
	title := widget.NewLabel("Window links")
	none := widget.NewLabel(linkNoneSays)
	none.Color = widget.ToastErrorInk
	noneFold := widget.NewFold(none, p.w.linkSetup.NoClient)
	col := widget.Column(spTitleRow(title),
		faintLabel("Somebody with only a web browser works in this window with you: window "+strconv.Itoa(p.w.winID)+", the one this pane is in. A link lets in one person, once, and only after you allow them."),
		noneFold, widget.NewCard(b))
	col.Cross, col.Gap = widget.CrossStretch, spGap
	return spPage{node: col, sync: func(_ app.State, u *gunim.UI) {
		noneFold.SetOpen(p.w.linkSetup.NoClient, u)
		b.create.Disabled = p.w.linkSetup.NoClient
		if p.w.linkBox == b && u != nil {
			p.w.showLinkBox(u)
		}
	}}
}

// agentPage shares panes with an agent on this computer: what the Agent
// Share dialog was. Ticking a pane shares it at once, and what the agent
// may do in it is ticked under it.
func (p *sharingPane) agentPage() spPage {
	st := p.st.Share
	shared := map[string]app.SharedPane{}
	for _, sp := range st.Panes {
		shared[sp.Pane] = sp
	}
	host := widget.NewDropdown(widget.Labels(agenthost.Names()...))
	host.Label = "Agent"
	host.SetSelected(max(0, slices.Index(agenthost.Names(), st.Host)), nil)
	hostName := func() string { return agenthost.Names()[max(0, min(host.Selected(), len(agenthost.All)-1))] }
	code := selectable(st.Code)
	code.Face = widget.MonoFont
	if st.Code == "" {
		code.Text = "Made as the first pane is shared"
	}
	copyPrompt := widget.NewButton("Copy Prompt")
	copyPrompt.Icon, copyPrompt.Kind = icon.Copy, widget.ButtonPrimary
	copyPrompt.Disabled = st.Code == ""
	copyPrompt.OnClick = func(u *gunim.UI) gunim.Intent { return app.CopyAgentPrompt{Host: hostName()} }
	setup := widget.NewButton("Set Up…")
	setup.OnClick = func(u *gunim.UI) gunim.Intent { p.w.setupDialog(agenthost.Named(hostName()), u); return nil }
	stop := widget.NewButton("Stop Sharing")
	stop.Kind = widget.ButtonDanger
	stop.Disabled = st.Code == ""
	stop.OnClick = func(*gunim.UI) gunim.Intent { return app.StopSharing{} }
	var rows []gunim.Node
	for _, pn := range p.st.AllPanes {
		if pn.Kind != app.KindTerminal {
			continue
		}
		label := pn.Title
		if pn.Machine != "" {
			label += " on " + p.w.nameOf(pn.Machine)
		}
		id := pn.ID
		box := widget.NewCheckbox(label)
		sp, on := shared[id]
		box.SetChecked(on, nil)
		box.OnChange = func(v bool, u *gunim.UI) gunim.Intent {
			if v {
				return app.SharePane{Pane: id}
			}
			return app.UnsharePane{Pane: id}
		}
		rows = append(rows, box)
		if on {
			may := sp.May
			var mays []gunim.Node
			for _, m := range []struct {
				label string
				on    *bool
			}{
				{"Read only", &may.ReadOnly}, {"Read what was cleared", &may.ReadBack},
				{"Open more panes", &may.OpenMore}, {"Start it again", &may.Restart},
			} {
				mb := widget.NewCheckbox(m.label)
				mb.SetChecked(*m.on, nil)
				at := m.on
				mb.OnChange = func(v bool, u *gunim.UI) gunim.Intent {
					*at = v
					return app.SetAgentMay{Pane: id, May: settings.AgentMay(may)}
				}
				mays = append(mays, mb)
			}
			mr := widget.Row(mays...)
			mr.Gap = settingsControl
			rows = append(rows, under(mr, spIndent))
		}
	}
	if len(rows) == 0 {
		rows = append(rows, faintLabel("There is no terminal to share."))
	}
	codeRow := widget.Row(widget.NewLabel("Code"), code, widget.NewSpacer(), copyPrompt, setup)
	codeRow.Grow(codeRow.Children()[2], 1)
	codeRow.Cross, codeRow.Gap = widget.CrossCenter, settingsButtons
	col := widget.Column(spTitleRow(widget.NewLabel("AI agent")),
		faintLabel("An agent on this computer with the code reads and types in the panes ticked, and reaches nothing else. Take a pane out and it is gone at once. Nothing goes over the network."),
		spSection(spHeading("The agent"), settingRow("Program", "Copy Prompt is written for it.", host), codeRow),
		spSection(spHeading("Panes it has"), rows...), buttons(stop))
	col.Cross, col.Gap = widget.CrossStretch, spGap
	return spPage{node: col}
}

// starInk is a relay's star: lit for the default.
func starInk(def bool) (theme.Token[color.NRGBA], string) {
	if def {
		return widget.Accent, "New shares use it"
	}
	return look.Faint, "Make it the one new shares use"
}
