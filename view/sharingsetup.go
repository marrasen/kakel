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
	"github.com/marrasen/kakel/machines"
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
// remote access, and the shares that let them in, a share added growing
// in among them.
func (p *sharingPane) personPage(fp string) spPage {
	pp, _ := p.person(fp)
	title := widget.NewLabel(pp.Name)
	name := newTyped("Name", 260, func(s string, u *gunim.UI) { p.send(app.RenamePerson{Fingerprint: fp, Name: s}, u) })
	print := selectable(fp)
	print.Face = widget.MonoFont
	remoteOn := widget.NewSwitch("Remote access")
	remoteOn.OnChange = func(v bool, u *gunim.UI) gunim.Intent { return app.SetPersonRemote{Fingerprint: fp, On: v} }
	shares := widget.NewList()
	none := widget.NewFold(faintLabel("There is no share yet. Add one with the + beside Shares."), false)
	forget := widget.NewButton("Remove Person…")
	forget.Kind, forget.Icon = widget.ButtonDanger, icon.Trash2
	forget.OnClick = func(u *gunim.UI) gunim.Intent {
		pp, _ := p.person(fp)
		p.w.askDialog("Remove "+pp.Name+"?", "Their key loses remote access and every share, and anyone it let in now is disconnected.", "Remove", u,
			func(u *gunim.UI) { p.send(app.RemovePerson{Fingerprint: fp}, u) })
		return nil
	}
	col := widget.Column(spTitleRow(title), settingRow("Name", "", name.node), settingRow("Key", "", print),
		spSection(spHeading("Remote access"), spTick(remoteOn, "Their kakel uses this whole kakel as you, while remote access is on.")),
		spSection(spHeading("Shares that let them in"), none, shares), buttons(forget))
	col.Cross, col.Gap = widget.CrossStretch, spGap
	return spPage{node: col, sync: func(st app.State, u *gunim.UI) {
		pp, ok := p.person(fp)
		if !ok {
			return
		}
		title.Text = pp.Name
		name.show(pp.Name, u)
		setOn(remoteOn, pp.Remote, u)
		list := slices.DeleteFunc(slices.Clone(st.Sharing.Shares), func(sh app.ShareState) bool { return sh.ID == settings.EverythingID })
		none.SetOpen(len(list) == 0, u)
		show := func(b *widget.Checkbox, sh app.ShareState, u *gunim.UI) {
			b.Label = sh.Name
			setOn(b, slices.Contains(pp.Shares, sh.ID), u)
		}
		widget.Sync(shares, u, list, func(sh app.ShareState) widget.Key { return widget.Key(sh.ID) },
			func(sh app.ShareState) *widget.Checkbox {
				id := sh.ID
				b := widget.NewCheckbox(sh.Name)
				b.OnChange = func(v bool, u *gunim.UI) gunim.Intent { return app.SetPersonIn{Fingerprint: fp, Share: id, In: v} }
				show(b, sh, nil)
				return b
			}, show)
		if u != nil {
			u.Invalidate()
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
	here := widget.NewList()
	hereFold := widget.NewFold(spSection(spHeading("Or a key on this computer"), here), false)
	parts = append(parts, hereFold)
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
	return spPage{node: col, sync: func(st app.State, u *gunim.UI) {
		keys := st.Sharing.Here
		hereFold.SetOpen(len(keys) > 0, u)
		widget.Sync(here, u, keys, func(k app.LocalKey) widget.Key { return widget.Key(k.Path) },
			func(k app.LocalKey) *held {
				path := k.Path
				b := widget.NewButton("Add")
				b.OnClick = func(u *gunim.UI) gunim.Intent {
					p.send(app.AddPerson{Path: path, Share: into}, u)
					p.back(into, u)
					return nil
				}
				return &held{node: settingRow(k.Name, k.Path, b)}
			}, nil)
	}}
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
	name.Placeholder = "Optional"
	create := widget.NewButton("Create")
	create.Kind = widget.ButtonPrimary
	commit := func(u *gunim.UI) { p.send(app.AddShare{Name: name.Text()}, u) }
	create.OnClick = func(u *gunim.UI) gunim.Intent { commit(u); return nil }
	name.Keys = enterKeys(commit)
	row := widget.Row(name, create).Grow(name, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	agent := widget.NewButton(settings.AgentName)
	agent.Icon = icon.Bot
	agent.OnClick = func(u *gunim.UI) gunim.Intent { p.send(app.NewAgentShare{}, u); return nil }
	agentSays := faintLabel("An agent on this computer, with panes you pick and a code of its own.")
	agentRow := widget.Row(agentSays, agent).Grow(agentSays, 1)
	agentRow.Cross, agentRow.Gap = widget.CrossCenter, settingsButtons
	col := widget.Column(spTitleRow(widget.NewLabel("Add a share")),
		faintLabel("A share lets people in to what you pick, and nothing else. It starts off, through the default relay, for one-time links, asking you each time, to watch. Change any of it on its page."),
		faintLabel("Leave the name empty and kakel names it after what it shares, until somebody joins."),
		spSection(spHeading("Name"), row),
		spSection(spHeading("For an agent"), agentRow))
	col.Cross, col.Gap = widget.CrossStretch, spGap
	return spPage{node: col}
}

// relaysPage is the relay list, the proxy, and how to run a relay.
func (p *sharingPane) relaysPage() spPage {
	s := p.st.Serving
	var parts []gunim.Node
	parts = append(parts, spTitleRow(widget.NewLabel("Relays")),
		faintLabel("A relay joins two ends that cannot reach each other. Remote access, shares and Connect to Another kakel all pick from this one list."))
	list := widget.NewList()
	none := widget.NewFold(faintLabel("There is no relay yet."), len(s.Relays) == 0)
	parts = append(parts, list, none)
	url := widget.NewTextField()
	url.Placeholder = "Paste https://relay.example.com/k/…"
	add := widget.NewButton("Add")
	add.Kind = widget.ButtonPrimary
	commit := func(u *gunim.UI) {
		if _, err := relay.ParseURL(strings.TrimSpace(url.Text())); err != nil {
			p.w.toast(widget.Toast{Title: "Invalid relay URL", Body: words.UpperFirst(err.Error()) + ".", Kind: widget.ToastError}, u)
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
			p.w.toast(widget.Toast{Title: "Invalid proxy", Body: words.UpperFirst(err.Error()) + ".", Kind: widget.ToastError}, u)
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
		none.SetOpen(len(st.Serving.Relays) == 0, u)
		widget.Sync(list, u, st.Serving.Relays, func(r app.RelayChoice) widget.Key { return widget.Key(r.ID) },
			func(r app.RelayChoice) *relayCard { c := p.newRelayCard(r); c.show(r, nil); return c },
			func(c *relayCard, r app.RelayChoice, u *gunim.UI) { c.show(r, u) })
		if u != nil {
			u.Invalidate()
		}
	}}
}

// relayCard is a relay on the list, with its star, its bin and its
// Through.
type relayCard struct {
	held
	w    *Window
	name *widget.Label
	star *widget.IconButton
	via  *widget.Dropdown
	ids  []machines.ID
}

func (p *sharingPane) newRelayCard(r app.RelayChoice) *relayCard {
	id := r.ID
	c := &relayCard{w: p.w, name: widget.NewLabel("")}
	c.name.Face = widget.BoldFont
	c.star = widget.NewIconButton(icon.Star, "Use for new shares")
	c.star.OnClick = func(*gunim.UI) gunim.Intent { return app.SetDefaultRelay{ID: id} }
	bin := widget.NewIconButton(icon.Trash2, "Remove relay")
	bin.OnClick = func(*gunim.UI) gunim.Intent { return app.RemoveRelay{ID: id} }
	top := widget.Row(widget.NewIcon(icon.Server, ""), c.name, widget.NewSpacer(), c.star, bin)
	top.Grow(top.Children()[2], 1)
	top.Cross, top.Gap = widget.CrossCenter, settingsButtons
	c.via, c.ids = p.w.throughPicker(r.Via)
	c.via.Label = "Through"
	c.via.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		return app.SetRelayVia{ID: id, Via: c.ids[max(0, min(i, len(c.ids)-1))]}
	}
	col := widget.Column(top, settingRow("Through", "Offered first when a use picks it. Each use keeps its own.", c.via))
	col.Cross, col.Gap = widget.CrossStretch, spRows
	c.node = widget.NewCard(col)
	return c
}

// show shows r on the card.
func (c *relayCard) show(r app.RelayChoice, u *gunim.UI) {
	c.name.Text = r.Host
	if c.name.Text == "" {
		c.name.Text = unreadableRelay
	}
	c.star.Ink, c.star.Tooltip = starInk(r.Default)
	c.ids = c.w.syncThrough(c.via, c.ids, r.Via, u)
}

// sshLine is a line of the ssh page: something said, a command to copy
// under what it does, or words to select.
type sshLine struct{ say, title, cmd, plain string }

// key is the line's key in its list: its words, so a line that says
// something new shrinks out as the new one grows in.
func (l sshLine) key() widget.Key {
	return widget.Key(l.say + "\x00" + l.title + "\x00" + l.cmd + "\x00" + l.plain)
}

// sshLines are what the ssh page says, for serving s and the servers
// saved.
func sshLines(s app.Serving, saved []remote.Host) []sshLine {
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
	var out []sshLine
	say := func(text string) { out = append(out, sshLine{say: text}) }
	example := func(title, cmd string) { out = append(out, sshLine{title: title, cmd: cmd}) }
	say("Plain ssh, on any machine, can make tunnels through this kakel, with the keys that have remote access. There is no shell, so -N is always given.")
	if direct {
		example("Port 8080 on the other machine reaches intranet port 80, as this computer finds it:",
			"ssh -p "+port+" -N -L 8080:intranet:80 kakel@"+host)
		if !s.Anywhere {
			say("The port listens on this computer only. For another machine, choose all networks, or a relay.")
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
	say("The user name says where the tunnel goes out from: kakel for this computer, or a machine saved here, by its name in lower case with dashes for spaces.")
	var names []string
	for _, h := range saved {
		names = append(names, remote.CommandName(h.Name))
	}
	if len(names) > 0 {
		at := "-p " + port + " "
		if !direct {
			at = ""
		}
		example("For instance, out from "+saved[0].Name+":", "ssh "+at+"-N -L 8080:intranet:80 "+names[0]+"@"+host)
		out = append(out, sshLine{plain: "Saved here: " + strings.Join(names, ", ")})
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
		out = append(out, sshLine{plain: s.Fingerprint})
	}
	return out
}

// sshPage explains plain ssh's tunnels through this kakel. What it says
// follows remote access as it changes, line by line.
func (p *sharingPane) sshPage() spPage {
	lines := widget.NewList()
	col := widget.Column(spTitleRow(widget.NewLabel("Tunnels with ssh")), lines)
	col.Cross, col.Gap = widget.CrossStretch, spRows
	return spPage{node: col, sync: func(st app.State, u *gunim.UI) {
		widget.Sync(lines, u, sshLines(st.Serving, p.w.saved), sshLine.key, func(l sshLine) *held {
			switch {
			case l.cmd != "":
				line := selectable(l.cmd)
				line.Face = widget.MonoFont
				copyIt := widget.NewButton("Copy")
				copyIt.Icon = icon.Copy
				cmd := l.cmd
				copyIt.OnClick = func(u *gunim.UI) gunim.Intent {
					u.SetClipboard(cmd)
					p.w.toast(widget.Toast{Title: "Command copied", Kind: widget.ToastSuccess}, u)
					return nil
				}
				row := widget.Row(line, copyIt).Grow(line, 1)
				row.Cross, row.Gap = widget.CrossCenter, settingsButtons
				return &held{node: widget.NewCard(folded(faintLabel(l.title), row))}
			case l.plain != "":
				return &held{node: selectable(l.plain)}
			}
			return &held{node: widget.NewLabel(l.say)}
		}, nil)
	}}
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

// agentPage is an agent share's page: the agent and its setup, the
// code, and the terminals of every window, a window at a time, each
// ticked while the agent has it, with what it may do there under it. A
// window opened grows in, one closed shrinks out, and so does each pane.
// Off, the code and the panes ticked stay: the code folds away, and is
// back as it was when the share is on again.
func (p *sharingPane) agentPage(id string) spPage {
	st, _ := p.st.AgentShare(id)
	title := widget.NewLabel(st.Name)
	title.Fades = true
	sh0, _ := p.share(id)
	name := p.shareName(id, sh0)
	on := widget.NewSwitch("")
	on.OnChange = func(v bool, _ *gunim.UI) gunim.Intent { return app.TurnShare{ID: id, On: v} }
	host := widget.NewDropdown(widget.Labels(agenthost.Names()...))
	host.Label = "Agent"
	host.SetSelected(max(0, slices.Index(agenthost.Names(), st.Host)), nil)
	hostName := func() string { return agenthost.Names()[max(0, min(host.Selected(), len(agenthost.All)-1))] }
	setup := widget.NewButton("Set Up…")
	setup.OnClick = func(u *gunim.UI) gunim.Intent { p.w.setupDialog(id, agenthost.Named(hostName()), u); return nil }
	hostRow := widget.Row(widget.NewLabel("Agent"), host, setup).Grow(host, 1)
	hostRow.Cross, hostRow.Gap = widget.CrossCenter, settingsButtons

	code := selectable("")
	code.Face, code.Size, code.NoWrap = widget.MonoFont, spCode, true
	// While off, the code folds away and a quiet line says it is kept,
	// in the ordinary text.
	codeOn := widget.NewFold(code, false)
	offSays := faintLabel("Turn it on for a code.")
	offSays.Fades = true
	codeOff := widget.NewFold(offSays, true)
	codeBox := folded(codeOn, codeOff)
	copyPrompt := widget.NewButton("Copy Prompt")
	copyPrompt.Icon, copyPrompt.Kind = icon.Copy, widget.ButtonPrimary
	copyPrompt.OnClick = func(u *gunim.UI) gunim.Intent { return app.CopyAgentPrompt{Share: id, Host: hostName()} }
	copyCode := widget.NewButton("Copy Code")
	copyCode.Icon = icon.Copy
	copyCode.OnClick = func(u *gunim.UI) gunim.Intent {
		sh, _ := p.st.AgentShare(id)
		u.SetClipboard(sh.Code)
		p.w.toast(widget.Toast{Title: "Code copied", Kind: widget.ToastSuccess}, u)
		return nil
	}
	newCode := widget.NewButton("New Code")
	newCode.Icon = icon.RefreshCw
	newCode.Tooltip = "Make another code. The one now lets nobody in after, and an agent it let in is disconnected."
	newCode.OnClick = func(u *gunim.UI) gunim.Intent { return app.NewShareCode{ID: id} }
	// The code keeps to one line: where it would not fit whole beside
	// its buttons, they glide under it.
	codeButtons := widget.Row(copyPrompt, copyCode, newCode)
	codeButtons.Cross, codeButtons.Gap = widget.CrossCenter, settingsButtons
	codeRow := widget.NewLabelled(codeBox, codeButtons)
	codeRow.Whole = true

	remove := widget.NewButton("Remove Share…")
	remove.Kind, remove.Icon = widget.ButtonDanger, icon.Trash2
	remove.OnClick = func(u *gunim.UI) gunim.Intent {
		sh, _ := p.st.AgentShare(id)
		p.w.askDialog("Remove "+sh.Name+"?", "The agent in it is disconnected, its code stops working, and its panes are no longer picked.", "Remove", u,
			func(u *gunim.UI) { p.send(app.RemoveShare{ID: id}, u) })
		return nil
	}

	windows := widget.NewList()
	none := widget.NewFold(faintLabel("There is no terminal to share."), false)
	notes := p.newPickNotes(id)
	col := widget.Column(spTitleRow(title, on),
		faintLabel("An agent on this computer reads and types in the panes ticked below. It stays on this computer."),
		settingRow("Name", "", name.node),
		spSection(spStep(1, "Set up the agent, once"), hostRow, faintLabel("Set Up adds kakel's tool to the agent, so it can ask kakel for panes.")),
		spSection(spStep(2, "Give it the code"), codeRow, faintLabel("The code is all the agent needs, and reaches this share's panes only. Off and on again it stays the same; New Code makes another.")),
		spSection(spStep(3, "Pick the panes it may use"), notes.node, none, windows),
		buttons(remove))
	col.Cross, col.Gap = widget.CrossStretch, spGap
	return spPage{node: col, sync: func(all app.State, u *gunim.UI) {
		st, ok := all.AgentShare(id)
		if !ok {
			return
		}
		if sh, ok := p.share(id); ok {
			showShareName(name, sh, u)
		}
		title.Text = st.Name
		on.Tooltip = "Turn " + st.Name + " on or off"
		setOn(on, st.On, u)
		if st.Code != "" {
			// Off, the code keeps its last text while it folds away.
			code.Text = st.Code
		}
		if st.Code != "" {
			offSays.Text = "Off. The code is kept, and works again when you turn it on."
		} else {
			offSays.Text = "Turn it on for a code."
		}
		codeOn.SetOpen(st.On, u)
		codeOff.SetOpen(!st.On, u)
		copyPrompt.Disabled, copyCode.Disabled = !st.On, !st.On
		newCode.Disabled = st.Code == ""
		shared := agentShared{share: id, panes: map[string]app.SharedPane{}, labels: map[string]string{}}
		for _, sp := range st.Panes {
			shared.panes[sp.Pane] = sp
		}
		for _, aw := range all.AgentOffer {
			for _, o := range aw.Panes {
				shared.labels[o.ID] = offerLabel(p.w, o)
			}
		}
		none.SetOpen(len(all.AgentOffer) == 0, u)
		notes.sync(all.Sharing.Notes(id), st.On, u)
		first := -1
		if len(all.AgentOffer) > 0 {
			first = all.AgentOffer[0].N
		}
		widget.Sync(windows, u, all.AgentOffer, func(aw app.AgentWindow) widget.Key { return widget.Key(strconv.Itoa(aw.N)) },
			func(aw app.AgentWindow) *agentGroup {
				g := p.newAgentGroup()
				g.show(p.w, aw, aw.N != first, shared, nil)
				return g
			},
			func(g *agentGroup, aw app.AgentWindow, u *gunim.UI) { g.show(p.w, aw, aw.N != first, shared, u) })
		if u != nil {
			u.Invalidate()
		}
	}}
}

// agentGroup is one window on the agent's page: a line over it when a
// window comes before it, its name, and its terminals.
type agentGroup struct {
	held
	rule  *widget.Fold
	head  *widget.Label
	panes *widget.List
	p     *sharingPane
}

func (p *sharingPane) newAgentGroup() *agentGroup {
	g := &agentGroup{rule: widget.NewFold(under(widget.NewDivider(), spRuleRoom), false), head: faintLabel(""), panes: widget.NewList(), p: p}
	g.head.Face = widget.BoldFont
	col := widget.Column(g.head, g.panes)
	col.Cross, col.Gap = widget.CrossStretch, settingsDetail
	g.node = folded(g.rule, col)
	return g
}

// agentShared is the agent share's id, the panes in it, by pane, and
// every pane offered's label, to name the pane an opened one goes by.
type agentShared struct {
	share  string
	panes  map[string]app.SharedPane
	labels map[string]string
}

// offerLabel is pane o's label on the agent's page: its title, and the
// machine it is on.
func offerLabel(w *Window, o app.AgentOffer) string {
	if o.Machine != "" {
		return o.Title + " on " + w.nameOf(o.Machine)
	}
	return o.Title
}

// show shows window aw, its panes shared as shared says, under a line
// when ruled.
func (g *agentGroup) show(w *Window, aw app.AgentWindow, ruled bool, shared agentShared, u *gunim.UI) {
	g.rule.SetOpen(ruled, u)
	g.head.Text = aw.Title
	widget.Sync(g.panes, u, aw.Panes, func(o app.AgentOffer) widget.Key { return widget.Key(o.ID) },
		func(o app.AgentOffer) *agentRow {
			r := g.p.newAgentRow(shared.share, o.ID)
			r.show(w, o, shared, nil)
			return r
		},
		func(r *agentRow, o app.AgentOffer, u *gunim.UI) { r.show(w, o, shared, u) })
}

// agentRow is a terminal on the agent's page: ticked while the agent has
// it, with what it allows in a badge, and the boxes that change it
// folded open under it.
type agentRow struct {
	held
	box   *widget.Checkbox
	badge *widget.Badge
	more  *widget.Fold
	mays  [4]*widget.Checkbox
}

// agentMays are what an agent may do in a pane, in the order they show.
var agentMays = [4]string{"Read only", "Read what was cleared", "Open more panes", "Start it again"}

// agentMay is the field of may that the choice at i is.
func agentMay(may *settings.AgentMay, i int) *bool {
	return [4]*bool{&may.ReadOnly, &may.ReadBack, &may.OpenMore, &may.Restart}[i]
}

// agentAllows is what a pane allows the agent, in a few words, for its
// badge.
func agentAllows(may settings.AgentMay) string {
	parts := []string{"Can type"}
	if may.ReadOnly {
		parts[0] = "Read only"
	}
	if may.OpenMore {
		parts = append(parts, "open panes")
	}
	if may.Restart {
		parts = append(parts, "start again")
	}
	if may.ReadBack {
		parts = append(parts, "read cleared")
	}
	return strings.Join(parts, " · ")
}

func (p *sharingPane) newAgentRow(share, id string) *agentRow {
	r := &agentRow{box: widget.NewCheckbox(""), badge: widget.NewBadge("")}
	r.badge.SetHidden(true, nil)
	r.box.OnChange = func(v bool, u *gunim.UI) gunim.Intent {
		if v {
			return app.SharePane{Share: share, Pane: id}
		}
		return app.UnsharePane{Share: share, Pane: id}
	}
	var kids []gunim.Node
	for i, label := range agentMays {
		mb := widget.NewCheckbox(label)
		mb.OnChange = func(v bool, u *gunim.UI) gunim.Intent {
			var may settings.AgentMay
			sh, _ := p.st.AgentShare(share)
			for _, sp := range sh.Panes {
				if sp.Pane == id {
					may = sp.May
				}
			}
			*agentMay(&may, i) = v
			return app.SetAgentMay{Share: share, Pane: id, May: may}
		}
		r.mays[i] = mb
		kids = append(kids, mb)
	}
	// A link, not a button: it fits on the line with the boxes.
	typed := widget.NewLink("Typing History")
	typed.OnClick = func(*gunim.UI) gunim.Intent { return app.ShowTyped{Pane: id} }
	kids = append(kids, typed)
	// The boxes and Typing History share a line on a page of the usual
	// width, and wrap, whole, where it is narrow.
	mr := widget.NewWrap(kids...)
	mr.Cross, mr.Gap = widget.CrossCenter, spMays
	top := widget.Row(r.box, r.badge).Grow(r.box, 1)
	top.Cross, top.Gap = widget.CrossCenter, settingsButtons
	r.more = widget.NewFold(under(mr, spIndent), false)
	r.node = folded(top, r.more)
	return r
}

// show shows offered pane o on the row, shared as shared says.
func (r *agentRow) show(w *Window, o app.AgentOffer, shared agentShared, u *gunim.UI) {
	r.box.Label = offerLabel(w, o)
	sp, on := shared.panes[o.ID]
	// A pane ticked stays one to untick, whatever it may do now.
	r.box.Disabled, r.box.Why = o.Cannot != "" && !on, o.Cannot
	setOn(r.box, on, u)
	r.more.SetOpen(on, u)
	if r.badge.Hidden() == on {
		r.badge.SetHidden(!on, u)
	}
	if !on {
		// Unticked, the badge and boxes keep what they last showed
		// while they shrink away.
		return
	}
	r.badge.Text = agentAllows(sp.May)
	r.badge.Ink = widget.ToastSuccessInk
	if !sp.May.ReadOnly {
		r.badge.Ink = look.Guest
	}
	// A pane the agent opened goes by the pane it came from: its boxes
	// show what that one allows, and are set there.
	why := ""
	if sp.From != "" {
		from := shared.labels[sp.From]
		if from == "" {
			from = "the pane it was opened from"
		}
		why = "Set on " + from
	}
	for i, mb := range r.mays {
		mb.Disabled, mb.Why = why != "", why
		setOn(mb, *agentMay(&sp.May, i), u)
	}
}

// starInk is a relay's star: lit for the default.
func starInk(def bool) (theme.Token[color.NRGBA], string) {
	if def {
		return widget.Accent, "Default for new shares"
	}
	return look.Faint, "Use for new shares"
}
