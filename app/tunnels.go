package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/tunnel"

	"github.com/marrasen/kakel/logs"
	"github.com/marrasen/kakel/machines"

	"github.com/marrasen/kakel/meter"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// Tunnels: ports forwarded over a connection. Each is a row in the
// sidebar under its machine, saying what it is carrying. Its pane is its
// account, written as it goes: when it opened, each stream that failed,
// and, while asked, the traffic.

// Tunnel is a forwarded port, as the sidebar lists it.
type Tunnel struct {
	ID      string
	Machine machines.ID
	// Label says what it forwards, as ":8080 → db:5432".
	Label string
	// Note says what it is doing: the streams it carries, how many
	// failed, or that it stopped.
	Note string
	// Live is set while it forwards, and Watching while its traffic is
	// written into its account.
	Live, Watching bool
	// Reconnecting says it stopped with its connection, and opens again
	// once that is made again.
	Reconnecting bool
	// Pane is the pane showing its account, or "".
	Pane string
	// Meter counts what goes through it, for the sidebar to draw.
	Meter *meter.Meter
	// As is the tunnel as the saved list writes it, to tell a saved
	// one that is open.
	As settings.SavedTunnel
	// Account is what it has written of itself, and of its traffic while
	// it is watched, for its page to show.
	Account *logs.Lines
	// opened is the tunnel as it was asked for.
	opened remote.Tunnel
}

// Called is what the tunnel is called: its saved name, or else its Label.
func (t Tunnel) Called() string {
	if t.As.Name != "" {
		return t.As.Name
	}
	return t.Label
}

// Intents for tunnels.
type (
	// OpenTunnel forwards a port over the connection to Machine, and
	// saves it for next time with Keep. One open to the network is
	// asked about first; Sure is the answer. Saved says it was opened
	// from the saved list, whose order stays as it is.
	OpenTunnel struct {
		Machine machines.ID
		Tunnel  remote.Tunnel
		Keep    bool
		Sure    bool
		Saved   bool
	}
	// OpenSavedTunnel opens a tunnel kept from before.
	OpenSavedTunnel struct{ Saved settings.SavedTunnel }
	// SaveTunnel puts a tunnel open now on the saved list.
	SaveTunnel struct{ Saved settings.SavedTunnel }
	// AddTunnel saves a tunnel over Machine, which opens whenever the
	// machine connects with Auto, and now, if it is connected.
	AddTunnel struct {
		Machine machines.ID
		Tunnel  remote.Tunnel
		Auto    bool
		Name    string
	}
	// EditTunnel saves the tunnel Was, over Machine, as Tunnel, Auto and
	// Name say now. Open, it opens again as it is now, when its ports
	// changed.
	EditTunnel struct {
		Was     settings.SavedTunnel
		Machine machines.ID
		Tunnel  remote.Tunnel
		Auto    bool
		Name    string
	}
	// CloseTunnel closes a tunnel, or clears the row of one stopped.
	CloseTunnel struct{ ID string }
	// WatchTunnel starts or stops writing a tunnel's traffic into its
	// account.
	WatchTunnel struct {
		ID string
		On bool
	}
	// ShowTunnel opens a tunnel's pane, or goes to it.
	ShowTunnel struct{ ID string }
)

// KindTunnel is a tunnel's pane.
const KindTunnel = "tunnel"

// tunnelIndex returns the index of tunnel id in the state, or -1.
func (a *app) tunnelIndex(id string) int {
	return slices.IndexFunc(a.st.Tunnels, func(t Tunnel) bool { return t.ID == id })
}

// setTunnel changes tunnel id's row, copying the rows first: the
// window holds the last ones published.
func (a *app) setTunnel(id string, change func(*Tunnel)) {
	i := a.tunnelIndex(id)
	if i < 0 {
		return
	}
	a.st.Tunnels = slices.Clone(a.st.Tunnels)
	change(&a.st.Tunnels[i])
}

// openTunnel forwards a port. One open to the network, and any remote
// one, since the far machine picks where it listens, is asked about
// first.
func (a *app) openTunnel(in OpenTunnel) error {
	// Through a kakel window, to its own machine or one it reaches, the
	// window dials each stream; otherwise the connection does.
	through, key, far := in.Machine.Far()
	if !far {
		through = in.Machine
	}
	w := a.machines.Get(through).Window
	var conn *remote.Conn
	if w == nil {
		c, ok, err := a.connOf(in.Machine)
		switch {
		case err != nil:
			return err
		case !ok:
			return fmt.Errorf("nothing is connected to %s any more", a.machines.Name(in.Machine))
		}
		conn = c
	}
	t := in.Tunnel
	if err := t.Validate(); err != nil {
		return err
	}
	if (t.Exposed() || t.Kind == remote.RemoteForward) && !in.Sure {
		go a.confirmTunnel(in, a.machines.Name(in.Machine))
		return nil
	}
	if a.settings != nil && !in.Saved {
		saved := tunnel.Saved(a.keptAs(in.Machine), a.serverID(in.Machine), t)
		// Saved before, it keeps whether it opens by itself, and its name.
		if i := slices.IndexFunc(a.settings.Tunnels(), saved.Same); i >= 0 {
			saved.Auto, saved.Name = a.settings.Tunnels()[i].Auto, a.settings.Tunnels()[i].Name
		}
		var err error
		switch {
		case in.Keep:
			err = a.settings.KeepTunnel(saved, mostSavedTunnels)
		case slices.ContainsFunc(a.settings.Tunnels(), saved.Same):
			err = a.settings.DropTunnel(saved)
		}
		a.st.SavedTunnels = a.settings.Tunnels()
		if err != nil {
			return err
		}
	}
	as := tunnel.Saved(a.keptAs(in.Machine), a.serverID(in.Machine), t)
	if i := slices.IndexFunc(a.st.SavedTunnels, as.Same); i >= 0 {
		as.Name = a.st.SavedTunnels[i].Name
	}
	// One that stopped opens again in its own row, its account going on.
	was := slices.IndexFunc(a.st.Tunnels, func(t Tunnel) bool { return !t.Live && t.Machine == in.Machine && t.As.Same(as) })
	id, pane := "", ""
	open := tunnel.New()
	if was >= 0 {
		id, pane = a.st.Tunnels[was].ID, a.st.Tunnels[was].Pane
		open = a.tunnels[id].Again()
	} else {
		a.tunnelSeq++
		id = "t" + strconv.Itoa(a.tunnelSeq)
	}
	cfg := remote.TunnelConfig{
		Tunnel: t,
		Count:  open.Counter(),
		OnError: func(err error) {
			a.events <- func() {
				if a.tunnels[id] == open {
					a.tunnelFailed(id, err)
				}
			}
		},
		OnStopped: func(err error) {
			a.events <- func() {
				if a.tunnels[id] == open {
					_ = a.tunnelStopped(id, "stopped: "+err.Error(), err)
				}
			}
		},
	}
	var f *remote.Forwarder
	var err error
	if w != nil {
		dial := func(ctx context.Context, target string) (net.Conn, error) { return w.Serve.DialOn(ctx, key, target) }
		f, err = remote.OpenTunnelThrough(a.machines.Name(in.Machine), dial, cfg)
	} else {
		f, err = conn.OpenTunnel(a.ctx, cfg)
	}
	if err != nil {
		return err
	}
	open.Started(f)
	// Its page follows what it writes, as a connection's log page does.
	open.Account().Notify(a.logWritten)
	a.tunnels[id] = open
	label := open.Label()
	open.Say("opened " + label + " over " + a.machines.Name(in.Machine))
	row := Tunnel{ID: id, Machine: in.Machine, Label: label, Note: open.Note(), Live: true, Meter: open.Meter(), As: as, Account: open.Account(), Pane: pane, opened: t}
	a.st.Tunnels = slices.Clone(a.st.Tunnels)
	if was >= 0 {
		a.st.Tunnels[was] = row
	} else {
		a.st.Tunnels = append(a.st.Tunnels, row)
	}
	a.worked("Tunnel open", row.Called()+", over "+a.machines.Name(in.Machine), "")
	a.tickTunnels()
	return nil
}

// confirmTunnel asks before opening a tunnel open to the network, and
// opens it on yes. It runs on a goroutine of its own, as asking waits;
// called is what the machine it goes over is called.
func (a *app) confirmTunnel(in OpenTunnel, called string) {
	t := in.Tunnel
	where := "this computer"
	if t.Kind == remote.RemoteForward {
		where = called
	}
	said := "Anyone who can reach " + where + " on that port is connected to " + t.Target + ", with no authentication."
	if t.Kind == remote.DynamicForward {
		said = "Anyone who can reach " + where + " on that port can connect to anything " + called + " can reach, with no authentication."
	}
	if t.Kind == remote.RemoteForward {
		said += " " + called + " chooses where it listens. With GatewayPorts on, that is its whole network."
	}
	ans, err := a.ask(a.ctx, Ask{Title: "Open " + tunnel.ListenName(t) + "?", Text: said, Yes: "Open", Danger: true})
	if err != nil || !ans.Yes {
		return
	}
	in.Sure = true
	a.events <- func() {
		if err := a.openTunnel(in); err != nil {
			a.failed("Couldn't open the tunnel", err.Error())
			a.problem()
		}
	}
}

// closeTunnel closes a tunnel and takes its row away. Its pane stays,
// with what it did to read.
func (a *app) closeTunnel(id string) error {
	var err error
	if open, ok := a.tunnels[id]; ok {
		delete(a.tunnels, id)
		err = open.Close()
	}
	if i := a.tunnelIndex(id); i >= 0 {
		machine, _, far := a.st.Tunnels[i].Machine.Far()
		if !far {
			machine = a.st.Tunnels[i].Machine
		}
		a.st.Tunnels = slices.Delete(slices.Clone(a.st.Tunnels), i, i+1)
		a.stopIdleRejoin(machine)
	}
	return err
}

// tunnelFailed counts a stream that failed on a tunnel still open. The
// first is shown; the rest are counted on the row.
func (a *app) tunnelFailed(id string, err error) {
	open, ok := a.tunnels[id]
	if !ok || open.Done() {
		return
	}
	first := open.Failed(err)
	a.setTunnel(id, func(t *Tunnel) { t.Note = open.Note() })
	label := a.st.Tunnels[a.tunnelIndex(id)].Called()
	if first {
		a.failed("Trouble on the tunnel "+label, err.Error())
		a.problem()
	} else {
		// Told once; each after it is in the log, as in the tunnel's own.
		log.Printf("Trouble on the tunnel %s: %v", label, err)
	}
}

// tunnelStopped marks a tunnel that ended on its own. Its row stays,
// greyed, until it is cleared, and the user is told once, with err
// when there is one.
func (a *app) tunnelStopped(id, why string, err error) error {
	open, ok := a.tunnels[id]
	if !ok || open.Done() {
		return nil
	}
	closeErr := open.Stop(why)
	a.setTunnel(id, func(t *Tunnel) { t.Live, t.Watching, t.Note = false, false, "stopped" })
	if err != nil {
		a.failed("Tunnel "+a.st.Tunnels[a.tunnelIndex(id)].Called()+" stopped", err.Error())
		a.problem()
	}
	return closeErr
}

// tellWindowsTunnels tells each kakel window connected to the tunnels
// this one holds through it, when they have changed since it was last
// told, for it to show whose streams it carries.
func (a *app) tellWindowsTunnels() {
	for _, name := range a.machines.Windows() {
		w := a.machines.Get(name).Window
		var notes []serve.TunnelNote
		for _, t := range a.st.Tunnels {
			window, key, far := t.Machine.Far()
			if !far {
				window = t.Machine
			}
			if window == name && t.Live {
				notes = append(notes, serve.TunnelNote{Host: key, Label: t.Label})
			}
		}
		if slices.Equal(notes, w.Told) {
			continue
		}
		w.Told = notes
		// Asking for no answer, it waits for nothing from the other end.
		if err := w.Serve.TellTunnels(notes); err != nil {
			log.Printf("telling %s of the tunnels through it: %v", a.machines.Name(name), err)
		}
	}
}

// tunnelsDiedOn stops the tunnels over a connection that has gone, a
// window's taking those to the machines beyond it along. A
// local one listens here, which the far end going does nothing to, so
// each is closed. A connection let go of on purpose takes its tunnels'
// rows with it; one that dropped leaves them, stopped, until cleared or
// opened again. Those that connect automatically wait for that.
func (a *app) tunnelsDiedOn(machine machines.ID, letGo bool) error {
	var errs []error
	for _, t := range slices.Clone(a.st.Tunnels) {
		switch {
		case !t.Machine.Of(machine):
		case letGo:
			errs = append(errs, a.closeTunnel(t.ID))
		case t.Live:
			errs = append(errs, a.tunnelStopped(t.ID, "stopped: the connection closed", nil))
			if a.autoTunnel(t) {
				a.setTunnel(t.ID, func(t *Tunnel) { t.Reconnecting, t.Note = true, "reconnecting" })
			}
		}
	}
	return errors.Join(errs...)
}

// autoTunnel reports whether t is saved to connect automatically.
func (a *app) autoTunnel(t Tunnel) bool {
	return slices.ContainsFunc(a.st.SavedTunnels, func(s settings.SavedTunnel) bool { return s.Auto && s.Same(t.As) })
}

// watchTunnel starts or stops writing a tunnel's traffic down.
func (a *app) watchTunnel(in WatchTunnel) {
	open, ok := a.tunnels[in.ID]
	if !ok || open.Done() {
		return
	}
	open.Watch(in.On)
	a.setTunnel(in.ID, func(t *Tunnel) { t.Watching = in.On })
}

// showTunnel goes to a tunnel's pane, opening it first when it has
// none: a terminal reading the tunnel's account.
func (a *app) showTunnel(id string) {
	i := a.tunnelIndex(id)
	if i < 0 {
		return
	}
	t := a.st.Tunnels[i]
	if t.Pane != "" && a.has(t.Pane) {
		a.bringHere(t.Pane)
		return
	}
	open, ok := a.tunnels[id]
	if !ok {
		return
	}
	a.next++
	pane := "p" + strconv.Itoa(a.next)
	sh := screen.Open(open.Account().Open(), a.palette, a.hooks(pane))
	a.addPane(Pane{ID: pane, Title: "Tunnel " + t.Label, Machine: t.Machine, Kind: KindTunnel, Tunnel: id}, sh, Placement{})
	a.setTunnel(id, func(t *Tunnel) { t.Pane = pane })
}

// tunnelPaneGone lets a tunnel know its pane has closed, and stops
// writing its traffic down: nobody is reading it.
func (a *app) tunnelPaneGone(pane string) {
	for _, t := range a.st.Tunnels {
		if t.Pane != pane {
			continue
		}
		if open, ok := a.tunnels[t.ID]; ok && t.Watching && !open.Done() {
			open.Watch(false)
		}
		a.setTunnel(t.ID, func(t *Tunnel) { t.Pane, t.Watching = "", false })
	}
}

// tickTunnels brings the tunnels' notes up to date each second, while
// any is open. Only a change is published.
func (a *app) tickTunnels() {
	if a.ticking {
		return
	}
	a.ticking = true
	var tick func()
	tick = func() {
		a.quiet = true
		live := 0
		for id, open := range a.tunnels {
			if open.Done() {
				continue
			}
			live++
			if n := open.Note(); n != a.st.Tunnels[a.tunnelIndex(id)].Note {
				a.setTunnel(id, func(t *Tunnel) { t.Note = n })
				a.quiet = false
			}
		}
		if live == 0 {
			a.ticking = false
			return
		}
		time.AfterFunc(time.Second, func() { a.events <- tick })
	}
	time.AfterFunc(time.Second, func() { a.events <- tick })
}

// openSavedTunnel opens a tunnel kept from before, over the machine it
// was kept on, by the name that machine has now.
func (a *app) openSavedTunnel(saved settings.SavedTunnel) error {
	t, err := tunnel.Read(saved)
	if err != nil {
		return err
	}
	machine, err := a.machineNow(saved.Host, saved.HostID)
	if err != nil {
		return err
	}
	return a.openTunnel(OpenTunnel{Machine: machine, Tunnel: t, Keep: true, Saved: true})
}

// addTunnel saves a tunnel, and opens it at once when it opens by
// itself and its machine is connected.
func (a *app) addTunnel(in AddTunnel) error {
	if err := in.Tunnel.Validate(); err != nil {
		return err
	}
	if a.settings == nil {
		return errNoSettings
	}
	saved := tunnel.Saved(a.keptAs(in.Machine), a.serverID(in.Machine), in.Tunnel)
	saved.Auto, saved.Name = in.Auto, in.Name
	err := a.settings.KeepTunnel(saved, mostSavedTunnels)
	a.st.SavedTunnels = a.settings.Tunnels()
	if err != nil || !in.Auto || !a.reachable(in.Machine) {
		return err
	}
	return a.openTunnel(OpenTunnel{Machine: in.Machine, Tunnel: in.Tunnel, Keep: true, Saved: true})
}

// editTunnel saves the tunnel edited. Where it is open, it takes the
// new name at once, and opens again as it is now where its ports changed.
func (a *app) editTunnel(in EditTunnel) error {
	if err := in.Tunnel.Validate(); err != nil {
		return err
	}
	if a.settings == nil {
		return errNoSettings
	}
	now := tunnel.Saved(a.keptAs(in.Machine), a.serverID(in.Machine), in.Tunnel)
	now.Auto, now.Name = in.Auto, in.Name
	err := a.settings.ReplaceTunnel(in.Was, now, mostSavedTunnels)
	a.st.SavedTunnels = a.settings.Tunnels()
	if err != nil {
		return err
	}
	if now.Same(in.Was) {
		for _, t := range a.st.Tunnels {
			if t.As.Same(now) {
				a.setTunnel(t.ID, func(t *Tunnel) { t.As.Name = now.Name })
			}
		}
		a.tunnelsStillWait()
		return nil
	}
	for _, t := range a.st.Tunnels {
		if t.Reconnecting && t.As.Same(in.Was) {
			// It opens as it is now once its machine is back.
			a.setTunnel(t.ID, func(t *Tunnel) { t.As = now })
			a.tunnelsStillWait()
			return nil
		}
		if t.Live && t.As.Same(in.Was) {
			if err := a.closeTunnel(t.ID); err != nil {
				return err
			}
			return a.openTunnel(OpenTunnel{Machine: in.Machine, Tunnel: in.Tunnel, Keep: true, Saved: true})
		}
	}
	a.tunnelsStillWait()
	return nil
}

// tunnelsStillWait has each tunnel waiting for its connection say it
// stopped, where it no longer connects automatically, and stops
// connecting to a server that no tunnel waits for.
func (a *app) tunnelsStillWait() {
	for _, t := range slices.Clone(a.st.Tunnels) {
		if t.Reconnecting && !a.autoTunnel(t) {
			a.setTunnel(t.ID, func(t *Tunnel) { t.Reconnecting, t.Note = false, "stopped" })
			a.stopIdleRejoin(t.Machine)
		}
	}
	for name, r := range a.rejoins {
		if r.opening {
			a.stopIdleRejoin(name)
		}
	}
}

// reachable reports whether a tunnel can be opened over m now: a
// connection of this window's to it, or a kakel window that reaches it.
func (a *app) reachable(m machines.ID) bool {
	through, _, far := m.Far()
	if !far {
		through = m
	}
	if a.machines.Get(through).Window != nil {
		return true
	}
	_, ok, err := a.connOf(m)
	return ok && err == nil
}

// openAutoTunnels opens the tunnels saved to open by themselves over m,
// as m connects, with those to the machines beyond a window. One that
// cannot open says why, and the rest go on. One that was open as its
// connection dropped opens with nothing asked: it was agreed to.
func (a *app) openAutoTunnels(m machines.ID) {
	for _, saved := range a.st.SavedTunnels {
		host, _, _ := strings.Cut(saved.Host, KeptFarSep)
		if !saved.Auto || !(saved.HostID == string(m) || saved.HostID == "" && host == a.keptAs(m)) {
			continue
		}
		if slices.ContainsFunc(a.st.Tunnels, func(t Tunnel) bool { return t.Live && t.As.Same(saved) }) {
			continue
		}
		t, err := tunnel.Read(saved)
		over := m
		if err == nil && strings.Contains(saved.Host, KeptFarSep) {
			over, err = a.machineNow(saved.Host, saved.HostID)
		}
		if err == nil {
			agreed := slices.ContainsFunc(a.st.Tunnels, func(o Tunnel) bool { return !o.Live && o.Machine == over && o.opened == t })
			err = a.openTunnel(OpenTunnel{Machine: over, Tunnel: t, Keep: true, Saved: true, Sure: agreed})
		}
		if err != nil {
			a.failed("Couldn't open the tunnel "+saved.Listen, err.Error())
		}
	}
	a.tunnelsNotBack(m)
}

// saveTunnel puts saved on the saved list.
func (a *app) saveTunnel(saved settings.SavedTunnel) error {
	if a.settings == nil {
		return errNoSettings
	}
	err := a.settings.KeepTunnel(saved, mostSavedTunnels)
	a.st.SavedTunnels = a.settings.Tunnels()
	return err
}

// serverID is the ID of the saved server named machine, or "".
func (a *app) serverID(machine machines.ID) string {
	// Beyond a window: the window's.
	machine, _, _ = machine.Far()
	if _, ok := a.machines.Saved(machine); ok {
		return string(machine)
	}
	return ""
}

// mostSavedTunnels is how many tunnels are kept.
const mostSavedTunnels = 50
