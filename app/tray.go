package app

import (
	"errors"
	"image"
	"log"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/marrasen/gunim/single"
	"github.com/marrasen/kakel/appicon"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/settings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
)

// kakel lives in the system tray while the tray will have it: an icon
// whose menu lists the servers, each with what can be opened on it,
// which works whether a window is open or not. Closing the last window
// then leaves kakel running there, and Exit, or Quit kakel on the
// icon's menu, ends it. A kakel started meanwhile hands its command
// line to this one, which opens a window for it.

// Intents for the tray.
type (
	// ToggleTray keeps kakel in the tray, or out of it, and says so for
	// next time.
	ToggleTray struct{}
)

// Tray is what the program needs of gunim's tray: showing an icon, and
// keeping the program running with no window.
type Tray struct {
	Set      func(gunim.Tray) error
	StayOpen func(bool)
	// Notify shows a message from the icon, and may be nil.
	Notify func(title, body string) error
}

// trayState is the tray icon as shown: what each line of its menu does,
// by its ID, and the menu it was made from, to make it again only when
// that changes.
type trayState struct {
	on      bool
	actions map[int]func()
	was     string
	// gen numbers the menus made, in the high bits of their lines' IDs,
	// so a pick from a menu since replaced does nothing. failed is the
	// menu the tray last refused, not offered again until it changes.
	gen    int
	failed string
}

// inTray reports whether kakel runs on in the tray once its last window
// closes.
func (a *app) inTray() bool { return a.tray.on && !a.gone }

// trayWanted reports whether the settings want the tray.
func (a *app) trayWanted() bool {
	return a.traySet.Set != nil && a.opts.Trays() && (a.settings == nil || a.settings.Tray())
}

// showTray shows the tray icon, made again when what its menu lists has
// changed, or takes it away when it is not wanted.
func (a *app) showTray() {
	if !a.trayWanted() {
		if a.tray.on {
			_ = a.traySet.Set(gunim.Tray{})
			a.tray = trayState{}
			a.traySet.StayOpen(false)
		}
		return
	}
	sig := a.traySig()
	if a.tray.on && sig == a.tray.was || !a.tray.on && sig == a.tray.failed && a.tray.failed != "" {
		return
	}
	gen := a.tray.gen + 1
	items, actions := a.trayMenu(gen)
	pick := func(id int) {
		a.events <- func() {
			if f := a.tray.actions[id]; f != nil && !a.gone {
				f()
			}
		}
	}
	click := func() {
		a.events <- func() {
			if !a.gone {
				a.toTray(a.showServers)
			}
		}
	}
	err := a.traySet.Set(gunim.Tray{Icon: trayIcons(), Tooltip: ProgramName, Items: items, OnPick: pick, OnClick: click})
	if err != nil && a.tray.on && !errors.Is(err, gunim.ErrNoTray) {
		// An icon up already that the taskbar wouldn't update, as Windows
		// refuses now and then while Explorer is busy, is still up: kept,
		// with its menu as it was, and the new one tried again shortly.
		// Taken as lost, it opened a window nobody asked for.
		log.Printf("updating the tray icon: %v", err)
		gen := a.tray.gen
		time.AfterFunc(2*time.Second, func() {
			a.events <- func() {
				if a.tray.on && a.tray.gen == gen && !a.gone {
					a.tray.was = ""
					a.showTray()
				}
			}
		})
		return
	}
	if err != nil {
		// Said once, and not tried again until the menu changes: a
		// tray that refused refuses again, and a window flooded with
		// notices is worse than a missing icon.
		switch {
		case a.tray.failed != "":
		case errors.Is(err, gunim.ErrNoTray):
			log.Printf("no tray to show kakel in: %v", err)
		default:
			a.failed("Couldn't show kakel in the tray", err.Error())
		}
		lost := a.tray.on
		a.tray = trayState{gen: gen, failed: sig}
		if lost {
			// The icon was the way back to kakel: with no window
			// shown, one opens rather than kakel ending, or going on
			// with nothing to reach it by.
			if len(a.shownWins()) == 0 {
				a.newWindow(a.showServers)
			}
			a.traySet.StayOpen(false)
		}
		return
	}
	a.tray = trayState{on: true, actions: actions, was: sig, gen: gen}
	a.traySet.StayOpen(true)
}

// trayIcons is kakel's icon at the sizes a tray picks from.
func trayIcons() []image.Image {
	var out []image.Image
	for _, n := range []int{16, 20, 24, 32, 48} {
		out = append(out, appicon.Draw(n))
	}
	return out
}

// traySig changes when the tray icon's menu would: what it lists, the
// shells, the saved servers and their profiles, and which are
// connected.
func (a *app) traySig() string {
	var sig strings.Builder
	for _, sh := range a.st.Shells {
		sig.WriteString(sh.ID + "\x00" + sh.Title + "\x00")
	}
	sig.WriteString("\x01")
	for _, h := range a.st.Saved {
		sig.WriteString(h.ID + "\x00" + h.Name + "\x00")
		if h.Window {
			sig.WriteString("window\x00")
		}
		for _, p := range a.profilesOn(machines.ID(h.ID)) {
			sig.WriteString("\x02" + p.ID + "\x00" + p.Name + "\x00")
		}
	}
	for _, f := range a.st.Found {
		if f.Hidden {
			sig.WriteString("\x03" + f.HostID + "\x00" + f.ID + "\x00")
		}
	}
	sig.WriteString("\x01")
	for _, m := range a.machines.Connected() {
		sig.WriteString(string(m) + "\x00")
	}
	sig.WriteString("\x01" + a.hiddenSig())
	return sig.String()
}

// trayMenu is the tray icon's menu, and what each of its lines does.
func (a *app) trayMenu(gen int) ([]gunim.TrayItem, map[int]func()) {
	actions := map[int]func(){}
	next := gen << 16
	act := func(f func()) int {
		next++
		actions[next] = f
		return next
	}
	machine := func(m machines.ID, title string) gunim.TrayItem {
		var sub []gunim.TrayItem
		// Each shell by its name, in the order the user put them in, then
		// the files, called after the folder they open at.
		for _, sh := range a.shellsOn(m) {
			in := Launch{Machine: m, Action: sh.Action}
			sub = append(sub, gunim.TrayItem{Title: sh.Name, ID: act(func() { a.toTray(func() { a.launchOn(in) }) })})
		}
		if a.showsFiles(m) {
			sub = append(sub, gunim.TrayItem{Title: a.defaultFiles(m).name, ID: act(func() { a.filesFromOutside(m, "") })})
		}
		if m != machines.Local {
			sub = append(sub, gunim.TrayItem{Title: "Connection Log", ID: act(func() { a.toTray(func() { a.handle(ShowMachine{Machine: m, Row: MachineRowLog}) }) })})
		}
		return gunim.TrayItem{Title: title, Items: sub}
	}
	items := []gunim.TrayItem{
		{Title: "Machines", ID: act(func() { a.toTray(a.showServers) }), Default: true},
		{Title: "Open Launcher", ID: act(a.openLauncher)},
		{Separator: true},
		machine(machines.Local, "This computer"),
	}
	connected := a.machines.Connected()
	for _, h := range a.st.Saved {
		m := machines.ID(h.ID)
		if a.offersNothing(m) {
			continue
		}
		title := h.Name
		for _, c := range connected {
			if c == m {
				title += " (connected)"
			}
		}
		items = append(items, machine(m, title))
	}
	items = append(items, gunim.TrayItem{Separator: true})
	// A window another kakel opened here, not shown: found here
	for _, w := range a.hiddenWins() {
		items = append(items, gunim.TrayItem{Title: "Show " + a.hiddenName(w), ID: act(func() { a.showHidden(w) })})
	}
	items = append(items,
		gunim.TrayItem{Title: "New Window", ID: act(func() { a.newWindow(func() { a.handle(NewTerminal{}) }) })},
		gunim.TrayItem{Title: "Secrets", ID: act(func() { a.toTray(func() { a.showSecretsPane(func(string) {}) }) })},
		gunim.TrayItem{Title: "Settings", ID: act(func() { a.toTray(a.showSettings) })},
		gunim.TrayItem{Separator: true},
		gunim.TrayItem{Title: "Quit kakel", ID: act(func() {
			if len(a.whatIsOpen()) == 0 {
				// Nothing open to ask about.
				a.exitNow()
				return
			}
			a.toTray(a.askToQuit)
		})},
	)
	return items, actions
}

// leaveTray takes the icon out of the tray, as kakel ends, and lets the
// launcher's key and window go, and the window of a question.
func (a *app) leaveTray() {
	a.closeLauncher()
	a.closePrompt()
	if a.launch.release != nil {
		a.launch.release()
		a.launch.release = nil
	}
	if a.tray.on {
		_ = a.traySet.Set(gunim.Tray{})
		a.traySet.StayOpen(false)
		a.tray = trayState{}
	}
}

// toTray does f, asked for from the tray, in the window last worked in,
// brought to the front, or in a window of its own when none is open.
func (a *app) toTray(f func()) {
	w := a.work
	if w == nil || w.gone || w.hidden {
		w = nil
		for _, o := range a.shownWins() {
			w = o
			break
		}
	}
	if w == nil {
		a.newWindow(f)
		return
	}
	a.front(w)
	w.c.ToFront()
	f()
}

// filesFromOutside opens the files on m, at path or at home, as asked
// from outside kakel's windows, by the tray or the launcher: where the
// settings say, in a tab of the window worked in as at first.
func (a *app) filesFromOutside(m machines.ID, path string) {
	switch a.launcherFiles() {
	case settings.LauncherFilesWindow:
		if err := a.openFileManager(m, path); err != nil {
			a.failed("Couldn't open the files on "+a.machines.Name(m), err.Error())
		}
	case settings.LauncherFilesBeside:
		a.toTray(func() { a.handle(OpenFilesOn{Machine: m, Path: path}) })
	default:
		// A tab, not a split: the pane that had the keyboard there may
		// be one the user has not looked at for a while.
		a.toTray(func() { a.handle(OpenFilesOn{Machine: m, Path: path, NewTab: true}) })
	}
}

// launcherFiles is where files from the launcher or the tray open.
func (a *app) launcherFiles() string {
	if a.settings == nil {
		return settings.LauncherFilesTab
	}
	return a.settings.LauncherFiles()
}

// newWindow opens a window, brings it to the front, and does f in it.
func (a *app) newWindow(f func()) { a.newWindowAt(nil, f) }

// newWindowAt is newWindow, with the window at place on the screen, or
// where a new window goes for nil.
func (a *app) newWindowAt(place *driver.Placement, f func()) { a.newWindowOr(place, f, nil) }

// newWindowOr is newWindowAt, calling failed, when set, where the window could not open.
func (a *app) newWindowOr(place *driver.Placement, f, failed func()) {
	a.openWindowOr(nil, geom.Pt(40, 40), a.opts.WindowSize(), place, func(w *ownWin) bool {
		a.front(w)
		w.c.ToFront()
		f()
		if len(a.panesIn(w)) == 0 && !a.onTheirWay() {
			// Nothing opened: the window stays, with what f said,
			// until something does.
			a.stayEmpty = true
		}
		return true
	}, failed)
}

// onTheirWay reports whether a pane is on its way, as a shell while its
// server answers.
func (a *app) onTheirWay() bool { return len(a.machines.Dialing()) > 0 || a.starting > 0 }

// rehome puts what belongs to no window any more, as a pane that
// arrived after its window closed in the tray, or a question for it,
// into the window in front, opening one when none is open.
func (a *app) rehome() {
	if a.gone {
		return
	}
	var lost, far []string
	phoned := map[string][]string{}
	for _, p := range a.st.Panes {
		if w := a.ownerOf(p.ID); w == nil || w.gone {
			if phone := a.toPhone[p.ID]; phone != "" {
				// Opened for a phone: in its own window, and no other
				phoned[phone] = append(phoned[phone], p.ID)
				continue
			}
			if a.hidesPane(p.ID) {
				// Opened for another kakel while no window shows here: unseen
				far = append(far, p.ID)
				continue
			}
			lost = append(lost, p.ID)
		}
	}
	if len(far) > 0 {
		a.hideFar(far)
	}
	if len(phoned) > 0 {
		a.rehomePhones(phoned)
	}
	asks := false
	for _, q := range a.st.Asks {
		if w := a.winByID(q.win); (w == nil || w.gone) && !q.alone {
			asks = true
		}
	}
	if len(lost) == 0 && !asks {
		return
	}
	live := a.shownWins()
	if len(live) == 0 {
		if a.opening == 0 {
			a.newWindow(func() {})
		}
		return
	}
	w := a.cur
	if w == nil || w.gone || w.hidden {
		w = live[0]
		a.front(w)
	}
	for _, id := range lost {
		a.layout.Remove(id)
		a.putIn(id, w.id)
	}
	for i := range a.st.Asks {
		if o := a.winByID(a.st.Asks[i].win); o == nil || o.gone {
			a.st.Asks[i].win = w.id
		}
	}
	if len(lost) > 0 && a.focusIn(w) == "" {
		a.setFocusIn(w, lost[0])
	}
}

// handover opens a window for the command line a kakel started
// meanwhile handed over: a terminal, or what its options ask for, in
// the folder it was started in. A link the system started that kakel for
// is read as ReadCommandLine reads it, never as options, and one it
// refuses opens nothing.
func (a *app) handover(h single.Handover) {
	o, err := ReadCommandLine(h.Args)
	switch {
	case errors.Is(err, errLinkRefused):
		log.Print(err)
		return
	case err == nil && o.join != "":
		a.handle(JoinShare{Link: o.join, Outside: true})
		return
	case err == nil && o.networkJoin != "":
		a.takeNetworkJoin(o)
		return
	case err == nil && o.launcher:
		a.openLauncher()
		return
	case err == nil && o.filesSet:
		a.openFolder(shellPick(recentFolder(), o.files))
		return
	case err == nil && o.quit:
		a.askToQuit()
		return
	case err == nil && o.tray:
		// Started with the computer while one runs: it is there already.
		return
	}
	if err != nil {
		a.newWindow(func() {
			a.failed("Couldn't read the command line", err.Error())
			a.openFirstFor(Options{}, h.Dir)
		})
		return
	}
	a.newWindow(func() { a.openFirstFor(o, h.Dir) })
}

// sayInTray tells the user, the first time kakel starts in the tray by
// hand, where it went: with no window, a start would look like nothing.
func (a *app) sayInTray() {
	if a.settings == nil || a.settings.TrayHinted() {
		return
	}
	a.toast("kakel is in the tray", chordName(a.launcherKey())+" opens the launcher. Its icon in the tray opens a window.")
	if err := a.settings.PutTrayHinted(); err != nil {
		log.Printf("keeping that the tray was shown: %v", err)
	}
}

// chordName is a key as written in the settings, ctrl+alt+k, as a person
// reads it: Ctrl+Alt+K, and Win for super on Windows.
func chordName(k string) string {
	parts := strings.Split(k, "+")
	for i, p := range parts {
		switch {
		case p == "super" && runtime.GOOS == "windows":
			p = "Win"
		case len(p) == 1:
			p = strings.ToUpper(p)
		case p != "":
			p = strings.ToUpper(p[:1]) + p[1:]
		}
		parts[i] = p
	}
	return strings.Join(parts, "+")
}

// openFirstFor opens the first pane of a window as o asks, a local
// shell in dir. A command asked for is no profile, so it starts where
// any other would.
func (a *app) openFirstFor(o Options, dir string) {
	start := ""
	if strings.TrimSpace(o.command) == "" {
		start = a.keptFolder()
	}
	dir = a.startDir(dir, start)
	if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
		a.nextDir = dir
	}
	was := a.opts
	a.opts.ssh, a.opts.command = o.ssh, o.command
	a.openFirstOrSay()
	a.opts.ssh, a.opts.command = was.ssh, was.command
	a.nextDir = ""
}
