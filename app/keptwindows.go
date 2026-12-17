package app

import (
	"context"
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/serve"
)

// The windows of the user's other kakels, to pick from with no connection to them: what each was called as last heard
// is kept, and picking one connects, finds the window by its name and shows it here. It opens in a window of its own
// at once, with a waiting pane that says what it waits for until the first pane of the window there is in.

// Intents for the windows of the user's other kakels.
type (
	// OpenKeptWindow opens the window called Name of the kakel Machine in a window here, connecting to it first where
	// it is not connected, or brings forward the window here that shows it.
	OpenKeptWindow struct {
		Machine machines.ID
		Name    string
	}
	// TakeOffered has waiting pane Pane, whose window is gone there, wait for the one called Name in its place.
	TakeOffered struct{ Pane, Name string }
)

// KeptWindow is a window of a kakel of the user's own, as it says now, or as it last said.
type KeptWindow struct {
	Machine machines.ID
	// On is what its kakel is called, and Name what it is called there.
	On, Name string
	// Connected says its kakel is connected, and Here that a window here shows it.
	Connected, Here bool
}

// Note says where k is, and how it stands.
func (k KeptWindow) Note() string {
	switch {
	case !k.Connected:
		return k.On + " · not connected"
	case k.Here:
		return k.On + " · open here"
	}
	return k.On
}

// Also are other words k is found by in the launcher and the palette.
func (k KeptWindow) Also() []string { return []string{k.On, "window", "remote", "kakel", "open"} }

// Key names k by its kakel and its name, for a list of them.
func (k KeptWindow) Key() string { return string(k.Machine) + "\x00" + k.Name }

// mostKeptWindows is the most windows kept for one kakel.
const mostKeptWindows = 50

// keptWindows is what the windows of the user's other kakels wait for and are kept as.
type keptWindows struct {
	// waits are the waiting panes of windows being opened, by pane.
	waits map[string]*windowWait
	// missing is when a kakel was first heard without a window kept for it. It is still kept until that has held for
	// broughtBackWait: a kakel that starts again brings its windows back one by one, and one that quits closes them.
	missing map[machines.ID]time.Time
	// unsaved says the settings could not be saved, which is said once and not tried again.
	unsaved bool
}

// windowWait is a window here that waits to show the one called name of the kakel machine, in waiting pane pane.
type windowWait struct {
	machine    machines.ID
	name, pane string
	win        *ownWin
	// finding says the kakel is connected and the window looked for there, failed that it did not come, and gen counts
	// its starts, so what one gone before brings late is let go.
	finding, failed bool
	gen             int
}

// savedName is a window's name as it is kept: what a kakel says, fit for a list.
func savedName(name string) string { return CleanWindowName(oneLine(name)) }

// keepsWindows reports whether the windows of the kakel name are kept: one saved, or one of the network.
func (a *app) keepsWindows(name machines.ID) bool {
	h, saved := a.machines.Saved(name)
	return saved && h.Window || a.machines.IsKakel(name)
}

// windowsHeard keeps what the windows of the kakel name, connected to as w, are called, for when it is not connected.
func (a *app) windowsHeard(name machines.ID, w *machines.Window, wins []ServerWindow) {
	if a.settings == nil || a.kept.unsaved || !a.keepsWindows(name) || !a.ownWindow(name, w) {
		return
	}
	var names []string
	for _, sw := range wins {
		if n := savedName(sw.Title); !sw.Mirror && n != "" && !slices.Contains(names, n) && len(names) < mostKeptWindows {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		// Not heard yet, or with no window now
		return
	}
	have := a.settings.MachineWindows()[string(name)]
	if !slices.ContainsFunc(have, func(n string) bool { return !slices.Contains(names, n) }) {
		delete(a.kept.missing, name)
	} else {
		since, ok := a.kept.missing[name]
		if !ok {
			since = time.Now()
			a.kept.missing[name] = since
		}
		if time.Since(since) >= broughtBackWait {
			delete(a.kept.missing, name)
		} else {
			// Those gone are kept a while, after those there
			for _, n := range have {
				if !slices.Contains(names, n) && len(names) < mostKeptWindows {
					names = append(names, n)
				}
			}
		}
	}
	if !slices.Equal(have, names) {
		a.keepWindowNames(name, names)
	}
}

// keepWindowNames keeps names as what the windows of the kakel name are called, nil to forget them.
func (a *app) keepWindowNames(name machines.ID, names []string) {
	if a.settings == nil || a.kept.unsaved || names == nil && a.settings.MachineWindows()[string(name)] == nil {
		return
	}
	if err := a.settings.EditMachineWindows(func(m map[string][]string) { m[string(name)] = names }); err != nil {
		a.kept.unsaved = true
		log.Printf("couldn't keep what the windows of your other kakels are called, so they can be opened only while connected: %v", err)
	}
}

// forgetNetWindows forgets the windows of each kakel of the network but those in still.
func (a *app) forgetNetWindows(still map[string]string) {
	if a.settings == nil {
		return
	}
	for id := range a.settings.MachineWindows() {
		device, ok := machines.ID(id).NetDevice()
		if _, in := still[device]; ok && !in {
			a.keepWindowNames(machines.ID(id), nil)
		}
	}
}

// keptWindowList is every window of the user's other kakels there is to open: what each connected says it has, and
// what the others last said, by their kakels' names.
func (a *app) keptWindowList() []KeptWindow {
	heard := map[machines.ID]bool{}
	var out []KeptWindow
	for _, rw := range a.st.Windows {
		seen := map[string]bool{}
		for _, sw := range rw.Windows {
			n := savedName(sw.Title)
			if sw.Mirror || n == "" || seen[n] {
				continue
			}
			seen[n], heard[rw.Name] = true, true
			out = append(out, KeptWindow{Machine: rw.Name, On: a.machines.Name(rw.Name), Name: n, Connected: true, Here: sw.Here})
		}
	}
	if a.settings != nil {
		for id, names := range a.settings.MachineWindows() {
			m := machines.ID(id)
			if heard[m] || !a.keepsWindows(m) {
				continue
			}
			for _, n := range names {
				out = append(out, KeptWindow{Machine: m, On: a.machines.Name(m), Name: n, Connected: a.machines.Get(m).Window != nil,
					Here: a.mirrorNamed(m, n) != nil})
			}
		}
	}
	slices.SortStableFunc(out, func(x, y KeptWindow) int {
		if c := strings.Compare(strings.ToLower(x.On), strings.ToLower(y.On)); c != 0 {
			return c
		}
		return strings.Compare(string(x.Machine), string(y.Machine))
	})
	return out
}

// mirrorNamed is the window here showing the window called name of the kakel machine, nil for none.
func (a *app) mirrorNamed(machine machines.ID, name string) *ownWin {
	for _, w := range a.wins {
		if !w.gone && w.mirror != nil && w.mirror.machine == machine && strings.EqualFold(savedName(w.mirror.name), name) {
			return w
		}
	}
	return nil
}

// keptWaitIn is what window w waits to show, nil for nothing.
func (a *app) keptWaitIn(w *ownWin) *windowWait {
	for _, k := range a.kept.waits {
		if k.win == w {
			return k
		}
	}
	return nil
}

// windowThere is the window called name of the kakel connected to as w, by its number there, and what its windows are
// called.
func windowThere(w *machines.Window, name string) (window int, ok bool, names []string) {
	for i, l := range w.Serve.Layout() {
		if l.Root == nil || l.Mirror {
			continue
		}
		n := savedName(calledThere(l, i+1).Title)
		names = append(names, n)
		if !ok && strings.EqualFold(n, name) {
			window, ok = l.Window, true
		}
	}
	return window, ok, names
}

// openKeptWindow carries out OpenKeptWindow.
func (a *app) openKeptWindow(in OpenKeptWindow) error {
	if here := a.mirrorNamed(in.Machine, in.Name); here != nil {
		a.front(here)
		here.c.ToFront()
		return a.connectAgain(in.Machine)
	}
	for _, k := range a.kept.waits {
		if k.machine == in.Machine && strings.EqualFold(k.name, in.Name) && !k.win.gone {
			// On its way already, or failed: tried again
			a.front(k.win)
			k.win.c.ToFront()
			a.retryKept(k)
			return nil
		}
	}
	if w := a.machines.Get(in.Machine).Window; w != nil && a.ownWindow(in.Machine, w) {
		if n, ok, _ := windowThere(w, in.Name); ok {
			if here := a.mirrorOf(in.Machine, n); here != nil {
				a.front(here)
				here.c.ToFront()
				return nil
			}
		}
	} else if w == nil && !a.keepsWindows(in.Machine) {
		return errNotListed(a.machines.Name(in.Machine))
	}
	a.openWindowOr(nil, geom.Pt(40, 40), a.opts.WindowSize(), nil, func(w *ownWin) bool {
		a.next++
		k := &windowWait{machine: in.Machine, name: in.Name, pane: "p" + strconv.Itoa(a.next), win: w}
		a.keepWindow(w.id)
		a.layout.Window(w.id).Root = &dock.Node{ID: k.pane, Kind: dock.Item}
		a.layout.Mend(nil)
		a.st.Panes = append(a.st.Panes, Pane{ID: k.pane, Kind: KindWaiting, Title: in.Name, Named: true})
		a.kept.waits[k.pane] = k
		a.stayEmpty = false
		a.setFocusIn(w, k.pane)
		a.startKept(k)
		return true
	}, nil)
	return nil
}

// connectAgain connects to the kakel machine again, for a window here that shows one of its and has panes that ended
// with the connection: they make way for the window's as it is then. One coming back by itself is left to.
func (a *app) connectAgain(machine machines.ID) error {
	m := a.machines.Get(machine)
	if m.Window != nil || m.Dialing != nil {
		return nil
	}
	if r := a.rejoins[machine]; r != nil {
		if r.stuck {
			return a.signInAgain(machine, r)
		}
		return nil
	}
	return a.dialKakel(machine, func(err error) {
		if err != nil && !errors.Is(err, errDeclined) && !errors.Is(err, context.Canceled) {
			a.failed("Couldn't connect to "+a.machines.Name(machine), reason(err))
		}
	})
}

// startKept connects to k's kakel, where it is not connected, and then looks for the window there.
func (a *app) startKept(k *windowWait) {
	k.gen++
	k.failed, k.finding = false, false
	k.win.mirror = nil
	gen := k.gen
	still := func() bool { return a.kept.waits[k.pane] == k && k.gen == gen && !k.failed }
	name := a.machines.Name(k.machine)
	if a.machines.Get(k.machine).Window != nil {
		a.findKept(k, still)
		return
	}
	a.setWait(k.pane, Waiting{Doing: "Connecting to " + name + "…"})
	title := "Couldn't connect to " + name
	joined := a.machines.Get(k.machine).Dialing != nil
	err := a.dialKakel(k.machine, func(err error) {
		if joined {
			a.layoutJoins[k.machine]--
		} else {
			delete(a.layoutDials, k.machine)
		}
		switch {
		case !still():
		case errors.Is(err, errDeclined) || errors.Is(err, context.Canceled):
			a.keptFailed(k, title, "Cancelled.", nil)
		case err != nil:
			a.keptFailed(k, title, reason(err), nil)
		case a.machines.Get(k.machine).Window == nil:
			a.keptFailed(k, title, reason(errUnderOtherName), nil)
		default:
			a.findKept(k, still)
		}
	})
	switch {
	case err != nil:
		a.keptFailed(k, title, reason(err), nil)
	case joined:
		a.layoutJoins[k.machine]++
	case a.machines.Get(k.machine).Dialing != nil:
		a.layoutDials[k.machine] = true
	}
}

// dialKakel connects to the kakel machine, saved or of the network, for what shows how that goes itself: nothing of
// it opens here. then hears how it went.
func (a *app) dialKakel(machine machines.ID, then func(error)) error {
	if a.machines.IsKakel(machine) {
		return a.reachWindow(ConnectWindow{Addr: string(machine), ID: machine, InPlace: true}, false, then)
	}
	return a.dialInPlace(machine, then)
}

// findKept looks for k's window on its kakel, connected now, until listWaitFor has passed: what windows it has comes
// a moment after the connection, and later yet where it just started again.
func (a *app) findKept(k *windowWait, still func() bool) {
	k.finding = true
	a.setWait(k.pane, Waiting{Doing: "Opening " + k.name + "…"})
	if a.tryKept(k) {
		return
	}
	go func() {
		select {
		case <-time.After(listWaitFor):
		case <-a.ctx.Done():
			return
		}
		select {
		case a.events <- func() {
			if still() && k.finding && !a.tryKept(k) {
				a.keptMissing(k)
			}
		}:
		case <-a.ctx.Done():
		}
	}()
}

// tryKept has k's window show the one it waits for, where its kakel has it, and reports whether there is nothing more
// to look for.
func (a *app) tryKept(k *windowWait) bool {
	w := a.machines.Get(k.machine).Window
	if w == nil {
		return false
	}
	if !a.ownWindow(k.machine, w) {
		if !listed(w) {
			// It has not said yet
			return false
		}
		k.finding = false
		a.keptFailed(k, "Couldn't open "+k.name, a.machines.Name(k.machine)+" is not a kakel of your own: only its own key opens its windows.", nil)
		return true
	}
	n, ok, _ := windowThere(w, k.name)
	if !ok {
		return false
	}
	k.finding = false
	if here := a.mirrorOf(k.machine, n); here != nil {
		// Opened some other way meanwhile
		a.front(here)
		here.c.ToFront()
		a.remove(k.pane)
		return true
	}
	k.win.mirror = newMirror(k.machine, n)
	k.win.mirror.cover = k.pane
	log.Printf("opened a window of the kakel %s here, as it is there", oneLine(a.machines.Name(k.machine)))
	a.syncMirror(k.win)
	return true
}

// keptMissing says k's window is not on its kakel any more, and offers those that are. It is not kept from then on.
func (a *app) keptMissing(k *windowWait) {
	w := a.machines.Get(k.machine).Window
	on := a.machines.Name(k.machine)
	if w == nil {
		a.keptFailed(k, "Couldn't open "+k.name, "The connection to "+on+" was lost.", nil)
		return
	}
	if !listed(w) {
		a.keptFailed(k, "Couldn't open "+k.name, on+" has not said what windows it has.", nil)
		return
	}
	_, _, names := windowThere(w, k.name)
	if a.keepsWindows(k.machine) && len(names) > 0 {
		a.keepWindowNames(k.machine, names[:min(len(names), mostKeptWindows)])
	}
	why := on + " has no window called that any more."
	if len(names) > 0 {
		why += " Open another of its windows:"
	}
	a.keptFailed(k, k.name+" is gone", why, names)
}

// keptFailed has k's pane say under title why its window did not open, and offer to try again, or the windows called
// offers in its place.
func (a *app) keptFailed(k *windowWait, title, why string, offers []string) {
	log.Printf("%s: %s", oneLine(title), oneLine(why))
	k.failed, k.finding = true, false
	k.win.mirror = nil
	a.setWait(k.pane, Waiting{Failed: title, Why: why, Offers: offers})
}

// retryKept tries k again, where it failed.
func (a *app) retryKept(k *windowWait) {
	if k.failed {
		a.startKept(k)
	}
}

// takeOffered carries out TakeOffered.
func (a *app) takeOffered(in TakeOffered) {
	k := a.kept.waits[in.Pane]
	if k == nil || !k.failed {
		return
	}
	if here := a.mirrorNamed(k.machine, in.Name); here != nil {
		a.front(here)
		here.c.ToFront()
		a.remove(k.pane)
		return
	}
	k.name = in.Name
	a.setPane(k.pane, func(p *Pane) { p.Title = in.Name })
	a.startKept(k)
}

// keptHeard looks again for the windows waited for on the kakel name, which said what it has.
func (a *app) keptHeard(name machines.ID) {
	for _, k := range a.kept.waits {
		if k.machine == name && k.finding {
			a.tryKept(k)
		}
	}
}

// keptDropped has the windows waiting on the kakel name, whose connection went, connect again, or say it was ended
// where the user ended it.
func (a *app) keptDropped(name machines.ID, ended bool) {
	// Heard afresh on the next connection
	delete(a.kept.missing, name)
	for _, k := range a.kept.waits {
		switch {
		case k.machine != name || k.failed:
		case ended:
			a.keptFailed(k, "Couldn't open "+k.name, "The connection to "+a.machines.Name(name)+" was ended.", nil)
		default:
			a.startKept(k)
		}
	}
}

// coverGone takes waiting pane id off window win, arranged already without it, now that a pane of the window it waited
// for is in.
func (a *app) coverGone(win *ownWin) {
	id := win.mirror.cover
	win.mirror.cover = ""
	delete(a.kept.waits, id)
	a.forgetSlot(id)
	a.remove(id)
}

// nothingShown has win's waiting pane say that none of what the window there holds can be shown here, once that is
// known: with nothing on its way, and what that kakel has open heard.
func (a *app) nothingShown(win *ownWin, l serve.WindowLayout, sw *machines.Window) {
	m := win.mirror
	k := a.kept.waits[m.cover]
	if k == nil || m.attaching > 0 || m.opening > 0 || !listed(sw) {
		return
	}
	for _, far := range itemsOf(l.Root, nil) {
		if open, ok := sw.Serve.OpenNamed(far); !m.failed[far] && (!ok || open.Kind == "Terminal") {
			// Still to come
			return
		}
	}
	a.keptFailed(k, "Couldn't open "+k.name, "Nothing in it can be shown here: only its terminals can.", nil)
}

// keptClosed lets waiting pane id go as it closes: the connection made for it is given up where nothing else waits
// for it.
func (a *app) keptClosed(id string) {
	k := a.kept.waits[id]
	if k == nil {
		return
	}
	delete(a.kept.waits, id)
	a.forgetSlot(id)
	if m := k.win.mirror; m != nil && m.cover == id {
		k.win.mirror = nil
	}
	a.giveUpDial(k.machine)
}
