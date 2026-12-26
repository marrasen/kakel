package view

import (
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/tunnel"

	"github.com/marrasen/kakel/machines"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// The window's side of tunnels: the dialog that opens one, and the
// pane that tells of one.

// tunnelDialog asks for a tunnel over the focused pane's server: a
// forwarded port, or with socks a SOCKS proxy.
func (w *Window) tunnelDialog(socks bool, u *gunim.UI) {
	w.tunnelDialogOn(w.filesKeyOf(w.focused), socks, u)
}

// tunnelDialogOn goes to the place tunnels are added: the + under
// Tunnels, or SOCKS proxies, in machine's pane.
func (w *Window) tunnelDialogOn(machine machines.ID, socks bool, u *gunim.UI) {
	if machine == "" {
		w.toast(widget.Toast{Title: "Tunnels run over a server's connection",
			Body: "Open one from a pane on a server."}, u)
		return
	}
	row := app.MachineRowAddTunnel
	if socks {
		row = app.MachineRowAddSOCKS
	}
	u.Send(w, app.ShowMachine{Machine: machine, Row: row})
}

// tunnelForm is the fields that describe a tunnel, in a form.
type tunnelForm struct {
	form                 *widget.Form
	name, listen, target *widget.TextField
	// auto opens it whenever the machine connects, and way is its direction.
	auto  *widget.Checkbox
	way   *widget.Dropdown
	socks bool
}

// tunnelFields are the fields that describe a tunnel over machine's
// connection, or with socks a SOCKS proxy, filled in from was when it
// is one saved.
func (w *Window) tunnelFields(machine machines.ID, socks bool, was *settings.SavedTunnel) *tunnelForm {
	f := &tunnelForm{name: widget.NewTextField(), listen: widget.NewTextField(), target: widget.NewTextField(), socks: socks}
	f.name.Placeholder, f.listen.Placeholder, f.target.Placeholder = "Optional", "[address:]port", "host:port"
	called := w.nameOf(machine)
	f.way = widget.NewDropdown(widget.Labels("Local — listen here", "Remote — listen on "+called))
	f.way.Label = "Direction"
	f.auto = widget.NewCheckbox("Connect automatically")
	f.auto.Tooltip = "Open it whenever " + called + " connects, and reconnect when the connection drops"
	if _, _, far := machine.Far(); !far && slices.ContainsFunc(w.machineList, func(m machines.Info) bool { return m.ID == machine && !m.Window && !m.Quick }) {
		f.auto.Tooltip = "Connect to " + called + " as kakel starts and open it, and reconnect when the connection drops"
	}
	f.form = widget.NewForm()
	if was != nil {
		f.name.SetText(was.Name, nil)
		f.listen.SetText(was.Listen, nil)
		f.target.SetText(was.Target, nil)
		f.auto.SetChecked(was.Auto, nil)
		if was.Kind == remote.RemoteForward.String() {
			f.way.SetSelected(1, nil)
		}
	}
	f.form.Add("Name", f.name)
	if socks {
		if was == nil {
			f.listen.SetText("1080", nil)
		}
		f.form.Add("Listen on", f.listen)
	} else {
		f.form.Add("Listen on", f.listen).Add("Forward to", f.target)
		// Through a kakel window, the far end cannot be asked to
		// listen: only a connection of this window's own can.
		through, _, _ := machine.Far()
		if !slices.ContainsFunc(w.remoteWindows, func(rw app.RemoteWindow) bool { return rw.Name == through }) {
			f.form.Add("Direction", f.way)
		}
	}
	f.form.Add("", f.auto)
	return f
}

// fields are the form's text fields.
func (f *tunnelForm) fields() []*widget.TextField {
	return []*widget.TextField{f.name, f.listen, f.target}
}

// tunnel is the tunnel the fields say.
func (f *tunnelForm) tunnel() remote.Tunnel {
	t := remote.Tunnel{Kind: remote.LocalForward, Listen: strings.TrimSpace(f.listen.Text()), Target: strings.TrimSpace(f.target.Text())}
	// A port alone is that port on the listening machine only.
	if _, err := strconv.Atoi(t.Listen); err == nil {
		t.Listen = ":" + t.Listen
	}
	switch {
	case f.socks:
		t.Kind, t.Target = remote.DynamicForward, ""
	case f.way.Selected() == 1:
		t.Kind = remote.RemoteForward
	}
	return t
}

// called is the name typed, trimmed.
func (f *tunnelForm) called() string { return strings.TrimSpace(f.name.Text()) }

// lockEnds disables the fields that say where the tunnel goes, for one that is open.
func (f *tunnelForm) lockEnds() {
	f.listen.Disabled, f.target.Disabled, f.way.Disabled = true, true, true
}

// machineOf returns the server pane id is on, "" for this computer.
func (w *Window) machineOf(id string) machines.ID {
	for _, p := range w.panes {
		if p.ID == id {
			return p.Machine
		}
	}
	return ""
}

// savedTunnelItems are the palette's lines for the saved tunnels, each
// over the server it was kept for, by that server's name now.
func (w *Window) savedTunnelItems() []widget.PaletteItem {
	var out []widget.PaletteItem
	for _, s := range w.savedTunnels {
		via := s.Host
		for _, h := range w.saved {
			if s.HostID != "" && h.ID == s.HostID {
				via = h.Name
			}
		}
		what := s.Kind + " tunnel"
		if t, err := tunnel.Read(s); err == nil {
			what = "Tunnel " + t.String()
		}
		if s.Name != "" {
			what = s.Name
		}
		out = append(out, widget.PaletteItem{Title: "Open " + what + " via " + via})
	}
	return out
}

// setSavedTunnels takes the saved tunnels, and puts them in the
// palette when they changed.
func (w *Window) setSavedTunnels(saved []settings.SavedTunnel) {
	if slices.Equal(saved, w.savedTunnels) {
		return
	}
	w.savedTunnels = saved
	w.servers(w.saved)
}

// tunnelPane tells of a tunnel: its account in a terminal, over a bar
// saying what it is doing, with its controls.
type tunnelPane struct {
	col *widget.Flex
	bar *tunnelBar
}

func newTunnelPane(t *term) *tunnelPane {
	bar := newTunnelBar()
	col := widget.Column(t, bar.bar).Grow(t, 1)
	col.Cross, col.Gap = widget.CrossStretch, noGap
	return &tunnelPane{col: col, bar: bar}
}

// Children implements [gunim.Composite].
func (p *tunnelPane) Children() []gunim.Node { return []gunim.Node{p.col} }

// Layout implements [gunim.Node].
func (p *tunnelPane) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	k := kids.At(0)
	k.Layout(gunim.Tight(c.Max))
	k.Place(geom.Point{})
	return c.Max
}

// Paint implements [gunim.Node].
func (p *tunnelPane) Paint(pt *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	kids.At(0).Paint(pt)
}

// tunnelBar says what a tunnel is doing, beside the buttons that watch
// its traffic and close it. A stopped tunnel's bar offers to clear
// its row; a closed one's says so.
type tunnelBar struct {
	bar          *buttonBar
	watch, close *widget.Button
}

func newTunnelBar() *tunnelBar {
	return &tunnelBar{bar: newButtonBar(), watch: widget.NewButton(""), close: widget.NewButton("")}
}

// show brings the bar up to date with t, which ok says still has a row.
func (b *tunnelBar) show(t app.Tunnel, ok bool, u *gunim.UI) {
	switch {
	case ok && t.Live:
		b.watch.Label, b.watch.Icon, b.watch.OnClick = "Watch the Traffic", icon.Activity, widget.Sends(app.WatchTunnel{ID: t.ID, On: true})
		if t.Watching {
			b.watch.Label, b.watch.Icon, b.watch.OnClick = "Stop Watching", icon.EyeOff, widget.Sends(app.WatchTunnel{ID: t.ID})
		}
		b.close.Label, b.close.Icon, b.close.OnClick = "Close Tunnel", icon.Unplug, widget.Sends(app.CloseTunnel{ID: t.ID})
		b.bar.set(t.Called()+" · "+t.Note, u, b.watch, b.close)
	case ok:
		b.close.Label, b.close.Icon, b.close.OnClick = "Clear", icon.X, widget.Sends(app.CloseTunnel{ID: t.ID})
		doing := "stopped"
		if t.Reconnecting {
			doing = "reconnecting"
		}
		b.bar.set(t.Called()+" · "+doing, u, b.close)
	default:
		b.bar.set("This tunnel has closed.", u)
	}
}
