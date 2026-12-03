package view

import (
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/words"
)

// remoteAccessSays is what turning remote access on gives, said in its
// dialog and in the settings.
const remoteAccessSays = "Another kakel with an allowed key can use this whole kakel as you: the panes of every window, new shells, files and tunnels. Plain ssh with an allowed key can make tunnels. It works with no window open too."

// servingDialog is the Remote Access dialog: it turns remote access on,
// or, while it is on, says where and to whom.
func (w *Window) servingDialog(s app.Serving, u *gunim.UI) {
	if s.On {
		w.servedDialog(s, u)
		return
	}
	form := widget.NewForm().Add("", widget.NewLabel(remoteAccessSays))
	addAllowed(form, s)
	onPort := widget.NewCheckbox("On a port of this machine")
	onPort.SetChecked(!s.NoPort, nil)
	port := widget.NewTextField()
	port.SetText(strconv.Itoa(s.Port), nil)
	port.Placeholder = "0 picks a free port"
	where := widget.NewDropdown(widget.Labels("This machine only", "All networks"))
	where.Label = "Listen on"
	if s.Anywhere {
		where.SetSelected(1, nil)
	}
	onRelay := widget.NewCheckbox("Through a relay")
	onRelay.SetChecked(s.RelayOn, nil)
	relays := newRelayPicker(s.Relays, s.RelayID, s.RelayVia)
	relayVia, viaIDs := w.throughPicker(s.RelayVia)
	relays.followVia(relayVia, viaIDs, nil)
	relays.OnChange = func(u *gunim.UI) { relays.followVia(relayVia, viaIDs, u) }
	relays.url.OnChange = func(_ string, u *gunim.UI) gunim.Intent { relays.followVia(relayVia, viaIDs, u); return nil }
	enable := func() {
		port.Disabled, where.Disabled = !onPort.Checked(), !onPort.Checked()
		relays.setDisabled(!onRelay.Checked())
		relayVia.Disabled = !onRelay.Checked() || len(viaIDs) <= 1
	}
	enable()
	onPort.OnChange = func(bool, *gunim.UI) gunim.Intent { enable(); return nil }
	onRelay.OnChange = func(bool, *gunim.UI) gunim.Intent { enable(); return nil }
	// Said beside the field, as the field opens with a port in it and
	// a placeholder would never show.
	form.Add("", onPort).Add("Port", port).Add("", widget.NewLabel("0 picks a free port.")).Add("Listen on", where)
	form.Add("", onRelay).Add("Relay", relays.node).Add("Through", relayVia)
	if s.RelayVia != "" && !slices.Contains(viaIDs, s.RelayVia) {
		form.Add("", widget.NewLabel("The server the relay was reached through is no longer saved, so this machine reaches it now."))
	}
	form.Add("", widget.NewLabel(relayCodeSays(s)))
	d := widget.NewDialog("Remote Access")
	d.Body = form
	d.SetButtons("Turn On", "Cancel")
	w.keyActions(d, s)
	d.Check = func() string {
		n, err := strconv.Atoi(strings.TrimSpace(port.Text()))
		switch {
		case !onPort.Checked() && !onRelay.Checked():
			return "Choose a port, a relay, or both."
		case onPort.Checked() && (err != nil || n < 0 || n > 65535):
			return "The port is a number from 0 to 65535."
		case onRelay.Checked() && relays.check() != "":
			return relays.check()
		case len(s.Allowed) == 0:
			return "Add a key that may connect first."
		}
		return ""
	}
	d.OnAccept = func(u *gunim.UI) gunim.Intent {
		// Shown once it is on: the host key, to check from the other
		// end. Nothing, if it did not start.
		w.servingAsked, w.servingTries = true, s.Tries
		return app.StartServing{Port: port.Text(), Anywhere: where.Selected() == 1,
			NoPort: !onPort.Checked(), Relay: onRelay.Checked(),
			Pick: relays.pick(viaIDs[max(0, min(relayVia.Selected(), len(viaIDs)-1))])}
	}
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// relayCodeSays is what the Remote Access dialog says of the code kakel
// has on a relay.
func relayCodeSays(s app.Serving) string {
	if s.Code == "" {
		return "A code is made for the other end to type. It stays the same each time."
	}
	return "The other end types the code " + s.Code + ". It stays the same each time."
}

// relaySays is how remote access through the relay is going.
func relaySays(s app.Serving) string {
	switch {
	case s.Reached:
		return "Reached. Other kakels connect with the code."
	case s.RelayTrouble != "":
		return "Not reached: " + s.RelayTrouble + ". Trying again."
	}
	return "Reaching the relay…"
}

// servedDialog says where remote access is on and who is connected.
func (w *Window) servedDialog(s app.Serving, u *gunim.UI) {
	form := widget.NewForm()
	if s.Addr != "" {
		form.Add("Address", widget.NewLabel(s.Addr))
	}
	var code, state *widget.Label
	if s.Relayed {
		code, state = widget.NewLabel(s.Code), widget.NewLabel(relaySays(s))
		form.Add("Relay", widget.NewLabel(s.RelayHost)).Add("Code", code).Add("", state)
	}
	form.Add("Host key", widget.NewLabel(s.Fingerprint))
	who := widget.NewLabel(connectedSays(s))
	form.Add("Connected", who)
	addAllowed(form, s)
	d := widget.NewDialog("Remote Access")
	d.Body = form
	d.SetButtons("Done", "")
	w.keyActions(d, s)
	d.AddAction("Use with ssh…", func(u *gunim.UI) gunim.Intent {
		d.Close(u)
		w.sshDialog(w.serving, u)
		return nil
	})
	if s.Relayed {
		d.AddAction("Copy Link", func(u *gunim.UI) gunim.Intent { return app.CopyRelayLink{} })
		d.AddAction("New Code", func(u *gunim.UI) gunim.Intent { return app.NewRelayCode{} })
	}
	d.AddButton("Disconnect All", func(u *gunim.UI) gunim.Intent { return app.DisconnectClients{} })
	d.AddButton("Turn Off", func(u *gunim.UI) gunim.Intent { return app.StopServing{} })
	d.OnAccept, d.OnDismiss = widget.Sends(app.DialogClosed{}), widget.Sends(app.DialogClosed{})
	w.served = &servedShown{d: d, who: who, code: code, state: state}
	w.openDialog(d, u)
}

// addAllowed adds the keys that may connect to form, or why none can.
func addAllowed(form *widget.Form, s app.Serving) {
	switch {
	case s.Problem != "":
		form.Add("", widget.NewLabel(words.UpperFirst(s.Problem)+"."))
	case len(s.Keys) == 0:
		form.Add("Allowed", widget.NewLabel("No key may connect yet. Add the public key of the machine you will connect from."))
	default:
		lines := make([]string, len(s.Keys))
		for i, k := range s.Keys {
			lines[i] = k.Name
			if k.Name != k.Fingerprint {
				lines[i] += "  ·  " + shortPrint(k.Fingerprint)
			}
		}
		form.Add("Allowed", widget.NewLabel(strings.Join(lines, "\n")))
	}
}

// shortPrint is a key's fingerprint cut to what tells keys apart at a
// glance.
func shortPrint(fp string) string {
	if r := []rune(fp); len(r) > 19 {
		return string(r[:19]) + "…"
	}
	return fp
}

// keyActions adds Add Key… and Remove Key… to d, a Remote Access
// dialog, which close it and open their own; the Remote Access dialog
// opens again once the change has been tried.
func (w *Window) keyActions(d *widget.Dialog, s app.Serving) {
	if s.Problem != "" {
		return
	}
	d.AddAction("Add Key…", func(u *gunim.UI) gunim.Intent {
		d.Close(u)
		w.addKeyDialogFrom(s, true, u)
		return nil
	})
	if len(s.Keys) > 0 {
		d.AddAction("Remove Key…", func(u *gunim.UI) gunim.Intent {
			d.Close(u)
			w.removeKeyPickerFrom(s, true, u)
			return nil
		})
	}
}

// addKeyDialogFrom asks for a key that may connect: pasted, or one of
// this machine's. With again, the Remote Access dialog opens again once the
// key has been tried, as for one asked from there.
func (w *Window) addKeyDialogFrom(s app.Serving, again bool, u *gunim.UI) {
	text := widget.NewTextArea()
	text.Placeholder = "ssh-ed25519 AAAA… name@machine"
	choices := []string{"Paste one below"}
	for _, k := range s.Here {
		choices = append(choices, k.Name)
	}
	pick := widget.NewDropdown(widget.Labels(choices...))
	pick.Label = "Key"
	pick.Disabled = len(s.Here) == 0
	here := slices.Clone(s.Here)
	form := widget.NewForm().
		Add("", widget.NewLabel("The public key of the machine you will connect from: the line in its ~/.ssh/id_ed25519.pub, or the like.")).
		Add("Key", pick).
		Add("", text)
	d := widget.NewDialog("Add a Key That May Connect")
	d.Body = form
	d.SetButtons("Add", "Cancel")
	d.Check = func() string {
		if pick.Selected() == 0 && strings.TrimSpace(text.Text()) == "" {
			return "Paste a public key, or pick one on this machine."
		}
		return ""
	}
	d.OnAccept = func(u *gunim.UI) gunim.Intent {
		w.keysAsked, w.keysEdits = again, w.serving.Edits
		if i := pick.Selected() - 1; i >= 0 && i < len(here) {
			return app.AllowKey{Path: here[i].Path}
		}
		return app.AllowKey{Text: text.Text()}
	}
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// removeKeyPickerFrom offers the keys that may connect, to take one
// off; with again, as addKeyDialogFrom.
func (w *Window) removeKeyPickerFrom(s app.Serving, again bool, u *gunim.UI) {
	p := &widget.Palette{Placeholder: "The key that may no longer connect"}
	keys := slices.Clone(s.Keys)
	for _, k := range keys {
		p.Items = append(p.Items, widget.PaletteItem{Title: k.Name, Hint: k.Type + "  " + k.Fingerprint, Icon: icon.KeyRound})
	}
	p.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		w.keysAsked, w.keysEdits = again, w.serving.Edits
		u.Send(w, app.DisallowKey{Fingerprint: keys[i].Fingerprint})
		return nil
	}
	w.keyPicker = p
	p.Open(w, geom.Rc(0, 48, w.size.W, 0), u)
}

// connectedSays is who is connected by remote access, one a line.
func connectedSays(s app.Serving) string {
	if len(s.Clients) == 0 {
		return "Nobody yet."
	}
	var lines []string
	for _, c := range s.Clients {
		line := c.Name + ", from " + c.From
		if c.As != "" {
			line += ", with ssh, through " + c.As
		}
		lines = append(lines, line)
		for _, t := range s.Tunnels {
			if t.Client == c.Name && t.From == c.From {
				lines = append(lines, "    a tunnel, "+t.Label+", on "+t.On)
			}
		}
	}
	return strings.Join(lines, "\n")
}

// servedShown is the dialog saying remote access is on, while it is
// open, and its line of who is connected.
type servedShown struct {
	d   *widget.Dialog
	who *widget.Label
	// code and state are the code on the relay and how reaching it is
	// going, nil when remote access goes through none.
	code, state *widget.Label
}

// showServed keeps the dialog saying remote access is on up to date as
// others connect and go, closes it once it is turned off, and opens it
// once turning it on was asked for and has worked.
func (w *Window) showServed(s app.Serving, u *gunim.UI) {
	if sh := w.served; sh != nil {
		switch {
		case u.Presence(sh.d) == gunim.Exiting || w.dialog != sh.d:
			w.served = nil
		case !s.On:
			w.served = nil
			sh.d.Close(u)
		default:
			sh.who.Text = connectedSays(s)
			if sh.code != nil {
				sh.code.Text, sh.state.Text = s.Code, relaySays(s)
			}
			u.Invalidate()
		}
	}
	// A key added or taken off, once it has been tried: the Remote Access
	// dialog again, with the keys as they are now.
	if w.keysAsked && s.Edits > w.keysEdits && (w.dialog == nil || u.Presence(w.dialog) == gunim.Exiting) {
		w.keysAsked = false
		w.servingDialog(s, u)
	}
	// The one asked for, once it has been tried: shown if it started,
	// once the dialog that asked has gone.
	if w.servingAsked && s.Tries > w.servingTries {
		if !s.On {
			w.servingAsked = false
		} else if w.dialog == nil || u.Presence(w.dialog) == gunim.Exiting {
			w.servingAsked = false
			w.servedDialog(s, u)
		}
	}
}

// connectWindowDialog asks for another kakel to connect to: at an
// address, or through a relay by its code.
func (w *Window) connectWindowDialog(u *gunim.UI) {
	how := widget.NewDropdown(widget.Labels("Directly", "Through a relay"))
	how.Label = "Connect"
	addr, key := widget.NewTextField(), widget.NewTextField()
	addr.Placeholder = "host, or host:" + strconv.Itoa(remote.ServePort)
	key.Placeholder = "the usual keys in ~/.ssh"
	code := widget.NewTextField()
	code.Placeholder = "XXXX-XXXX"
	relays := newRelayPicker(w.serving.Relays, w.serving.ConnectRelay, w.serving.ConnectVia)
	if w.serving.ConnectRelay != "" {
		how.SetSelected(1, nil)
	}
	via, viaIDs := w.throughPicker("")
	// A link pasted whole, the relay and the code, is split into the
	// two. Through follows the relay, whether pasted or typed.
	relays.url.OnChange = func(text string, u *gunim.UI) gunim.Intent {
		if l, err := relay.ParseLink(text); err == nil {
			relays.show(l.Relay, u)
			code.SetText(l.Code, u)
		}
		relays.followVia(via, viaIDs, u)
		return nil
	}
	via.Disabled = len(viaIDs) <= 1
	if how.Selected() == 1 {
		relays.followVia(via, viaIDs, nil)
	}
	relays.OnChange = func(u *gunim.UI) { relays.followVia(via, viaIDs, u) }
	// A link to a shared window pasted as the address joins it as a
	// guest, in a window of its own: said under the address, and the
	// rest of the form is not used.
	// Another link pasted over the first cross-fades to what it says.
	joins, joinSays := widget.NewPages(faintLabel("")), ""
	joinFold := widget.NewFold(under(joins, linkUnder), false)
	joining := false
	applies := func() {
		viaRelay := how.Selected() == 1
		addr.Disabled = viaRelay
		relays.setDisabled(!viaRelay || joining)
		code.Disabled = !viaRelay || joining
		how.Disabled, key.Disabled = joining, joining
		via.Disabled = joining || len(viaIDs) <= 1
	}
	applies()
	addr.OnChange = func(text string, u *gunim.UI) gunim.Intent {
		if l, _, err := app.ShareLinkOf(text); err == nil {
			if says := "Shared window on " + l.Host() + ". Connect joins it as a guest."; says != joinSays {
				joinSays = says
				// Unseen while the fold is shut: in place at once.
				var at *gunim.UI
				if joining {
					at = u
				}
				joins.Show(faintLabel(says), geom.Point{}, at)
			}
		}
		if now := app.IsShareLink(text); now != joining {
			joining = now
			joinFold.SetOpen(now, u)
			applies()
			u.Invalidate()
		}
		if l, err := relay.ParseLink(text); err == nil {
			addr.SetText("", u)
			relays.show(l.Relay, u)
			relays.followVia(via, viaIDs, u)
			code.SetText(l.Code, u)
			how.SetSelected(1, u)
			applies()
			u.Invalidate()
		}
		return nil
	}
	how.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		if i == 1 {
			relays.followVia(via, viaIDs, u)
		}
		applies()
		return nil
	}
	d := widget.NewDialog("Connect to Another kakel")
	d.Body = widget.NewForm().
		Add("", widget.NewLabel("Remote access must be on in the other kakel, with this machine's public key in its authorized keys.")).
		Add("Connect", how).Add("Address", folded(addr, joinFold)).Add("Relay", relays.node).Add("Code", code).Add("Through", via).Add("Key file", key)
	d.SetButtons("Connect", "Cancel")
	d.Check = func() string {
		if joining {
			return ""
		}
		if how.Selected() == 1 {
			if why := relays.check(); why != "" {
				return why
			}
			if _, err := relay.ParseCode(code.Text()); err != nil {
				return words.UpperFirst(err.Error()) + "."
			}
			return ""
		}
		if strings.TrimSpace(addr.Text()) == "" {
			return "Type the other kakel's address."
		}
		return ""
	}
	d.OnAccept = func(u *gunim.UI) gunim.Intent {
		if joining {
			return app.JoinShare{Link: addr.Text()}
		}
		through := viaIDs[max(0, min(via.Selected(), len(viaIDs)-1))]
		in := app.ConnectWindow{Addr: addr.Text(), KeyFile: key.Text(), Via: through, ViaSet: true}
		if how.Selected() == 1 {
			in.Addr, in.Relay, in.Code = "", relays.pick(through), code.Text()
		}
		return in
	}
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// throughPicker offers the saved servers to reach something through,
// after "This machine", with picked chosen, and their IDs in the same
// order, "" for this machine. Another kakel is not offered.
func (w *Window) throughPicker(picked machines.ID) (*widget.Dropdown, []machines.ID) {
	labels := []string{"This machine"}
	ids := []machines.ID{""}
	for _, h := range w.saved {
		if !h.Window {
			labels = append(labels, h.Name)
			ids = append(ids, machines.ID(h.ID))
		}
	}
	d := widget.NewDropdown(widget.Labels(labels...))
	d.Label = "Through"
	for i, id := range ids {
		if id != "" && id == picked {
			d.SetSelected(i, nil)
		}
	}
	return d, ids
}

// sshDialog explains plain ssh's tunnels through this kakel, with the
// commands as they would be typed on another machine: this one's port,
// name, relay and saved machines, each with a Copy beside it.
func (w *Window) sshDialog(s app.Serving, u *gunim.UI) {
	host := s.Host
	if host == "" {
		host = "this-machine"
	}
	port := strconv.Itoa(s.Port)
	if s.On && s.Addr != "" {
		if _, p, err := net.SplitHostPort(s.Addr); err == nil {
			port = p
		}
	}
	direct := s.On && s.Addr != "" || !s.On && !s.NoPort
	relayed := s.Relayed || !s.On && s.RelayOn
	// A column rather than a form: the text has the width, and a form's
	// column of names would stand empty beside all of it.
	var parts []gunim.Node
	say := func(text string) { parts = append(parts, widget.NewLabel(text)) }
	say("Plain ssh, on any machine, can make tunnels through this kakel, with the same keys another kakel connects with. There is no shell, so -N is always given.")
	example := func(title, cmd string) {
		line := selectable(cmd)
		line.Face = widget.MonoFont
		copyIt := widget.NewButton("Copy")
		copyIt.OnClick = func(u *gunim.UI) gunim.Intent {
			u.SetClipboard(cmd)
			w.toast(widget.Toast{Title: "Command copied", Kind: widget.ToastSuccess}, u)
			return nil
		}
		row := widget.Row(line, copyIt).Grow(line, 1)
		row.Cross, row.Gap = widget.CrossCenter, settingsButtons
		parts = append(parts, faintLabel(title), row)
	}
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
	for _, h := range w.saved {
		names = append(names, remote.CommandName(h.Name))
	}
	if len(names) > 0 {
		at := "-p " + port + " "
		if !direct {
			at = ""
		}
		example("For instance, out from "+w.saved[0].Name+":", "ssh "+at+"-N -L 8080:intranet:80 "+names[0]+"@"+host)
		parts = append(parts, selectable("Saved here: "+strings.Join(names, ", ")))
	}
	if s.TunnelsConnect {
		say("A saved server that is not connected is connected to on the way, when that needs nothing asked here: a key, or a password in the secrets while they are open. Otherwise the tunnel is refused, saying to connect it here first. Another kakel connected here can be gone through too.")
	} else {
		say("A saved server has to be connected here already. Settings › Sharing › Tunnels may connect lets a tunnel connect it on the way, when that needs nothing asked here, and go through other kakels connected here.")
	}
	if direct {
		example("-J and -W work the same way. To reach intranet's own ssh through this kakel:",
			"ssh -J kakel@"+host+":"+port+" user@intranet")
	}
	if s.Fingerprint != "" {
		say("ssh asks to trust this kakel's host key the first time; it should be this one:")
		parts = append(parts, selectable(s.Fingerprint))
	}
	d := widget.NewDialog("Tunnels with ssh")
	col := widget.Column(parts...)
	col.Gap = settingsButtons
	d.Body = widget.NewSized(col, 560, 0)
	d.SetButtons("Done", "")
	d.OnAccept, d.OnDismiss = widget.Sends(app.DialogClosed{}), widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}
