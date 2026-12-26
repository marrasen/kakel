// Package view is kakel's window: it draws the State the program side
// publishes, and turns what the user does into intents for it.
package view

import (
	"cmp"
	"fmt"
	"image/color"
	"log"
	"maps"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/termview"

	"github.com/marrasen/kakel/look"

	"github.com/marrasen/kakel/screen"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/winkeys"
	"github.com/marrasen/kakel/words"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/filemanager"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/meter"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/secrets"
	"github.com/marrasen/kakel/settings"
	shellfind "github.com/marrasen/kakel/shells"
	"github.com/marrasen/kakel/ui"
)

// The window: a sidebar listing the panes, beside the stage, which
// shows the focused pane's group, over a status line.

// The window's own tokens.
var (
	noGap = theme.Length("kakel.nogap", 0)
	// factGap is the room between a question's fact and its note.
	factGap = theme.Length("kakel.ask.fact.gap", 2)
)

// Window is the view the program's state drives.
type Window struct {
	// output has its terminals copy their screens, as it next lays out,
	// once shells of its panes wrote.
	output termview.Output
	anim.Group
	top gunim.Node
	bar *widget.Menubar
	// serversView is the Machines pane, which holds list, the machines
	// and what is open on them; rows are the list's rows as last
	// worked out, and lastWorked the pane last worked in here, other
	// than the Machines pane, whose row is lit.
	serversView *serversPane
	rows        []sideItem
	lastWorked  string
	// listShown says the list is in the tree, and entering is a pane
	// the keyboard came into, asked to be the one in front.
	listShown bool
	entering  string
	// tabs is how the title row stands, and leadRow what stands at its
	// left: the app's mark and the menu button, or the window's title.
	tabs    *titleRow
	leadRow *widget.Flex
	barBox  *widget.Sized
	// barFade holds barBox, fading the window's title in and out as the
	// tabs come and go; paneTitle is the title of the pane in front, for
	// the bar's subtitle while no tabs show.
	barFade   *titleFader
	paneTitle string
	// cards are the Machines pane's machines, a card each.
	cards *serverCards
	stage *stage
	// layout is the menus as the bar has them now: kakel's own, with the
	// lines of the pane in front.
	layout []barMenu
	// fmHosts are the places of the file manager panes, on stage or in
	// parked while their tabs are not showing.
	fmHosts map[string]*fmHost
	parked  *parking
	status  *statusLine
	shells  *screen.Shells
	keys    *ui.Keymap
	terms   map[string]*term
	// termPads hold the terminals, by pane, a little in from the pane's
	// edges.
	termPads map[string]*termview.Pad
	// readers are the readers, by pane.
	readers  map[string]*reader
	choosers map[string]*chooser
	// waitViews are a layout's waiting panes, by pane, and waits what
	// each says, as the program last said.
	waitViews map[string]*waitView
	waits     map[string]app.Waiting
	// typeAll says what is typed goes to every terminal showing, as Type
	// in All Panes asks; lastChips is the state the chips were last shown
	// from, to show them again as it turns on or off.
	typeAll   bool
	lastChips app.State
	// tunnelPanes are the tunnels' panes, and savedTunnels the tunnels
	// kept, as the palette lists them.
	tunnelPanes map[string]*tunnelPane
	// machinePanes are the machines' panes, by pane.
	machinePanes map[string]*machinePane
	// sharePane is the Sharing pane, while it is open in this window.
	sharePane *sharingPane
	// jobs is the jobs pane, once it has been opened.
	jobs *jobsPane
	// secrets is the secrets pane, once opened, and lastTerm the
	// terminal pane that last had the keyboard.
	secrets  *secretsPane
	settings *settingsPane
	// themeEditor is the theme editor's pane, made as it first opens,
	// and looks the themes whole, each with its edits, for it.
	themeEditor *themePane
	looks       map[string]look.Themed
	lastTerm    string
	// agents are the agent shares as last published, and agentAddPane
	// the terminal the palette's lines for adding to one were made for.
	agents       []app.Share
	agentAddPane string
	// serving is the serving as last published.
	serving app.Serving
	// bells is the bells as last published.
	// stopQuiet cancels the wake for the next row's note to go quiet.
	stopQuiet func()
	// presenting says the window fills the screen with the stage alone:
	// title row and the status line slide away, as far as barOpen says.
	presenting bool
	barOpen    *anim.Float
	// savedCommands are the commands kept, and remoteWindows the
	// windows connected to, as last published.
	savedCommands []settings.SavedCommand
	remoteWindows []app.RemoteWindow
	// keptWindows are the windows of the user's other kakels, connected
	// or not, for the palette and the machines' menus.
	keptWindows []app.KeptWindow
	// joined are the shares this kakel joined, as last published.
	joined []app.JoinedShare
	// kakels are the kakels of the network, as the Machines pane shows
	// them, and netRelay the host of its relay.
	kakels   []app.NetDevice
	netRelay string
	// netAway names what the kakels meet at while it can't be reached
	// (app.NetworkState.Away).
	netAway string
	// netIn says this kakel is in a network; netShown are the machines
	// its other kakels show, netShowing its own it shows them, and netLeft
	// what removed kakels left (#354).
	netIn      bool
	netShown   []app.NetShown
	netShowing []machines.ID
	netLeft    []app.NetLeft
	// netShares says this kakel shares machines with the others in its
	// network, as an admin: a machine's gear offers to share it.
	netShares bool
	// netWaits are the machines that are shared once nothing uses them.
	netWaits []app.NetStepMachine
	// netName is the name of the network this kakel is in.
	netName string
	// shellChoices are the shells here, chosenShell the one kept, and
	// defaultShell the one a new terminal starts, as last published.
	shellChoices []app.ShellChoice
	chosenShell  string
	defaultShell string
	// profiles are the profiles on every machine, and serverShells the
	// one each saved server's new terminal runs, as last published.
	profiles     []settings.Profile
	serverShells map[string]string
	// found are the user's changes to the profiles kakel finds, and
	// which are hidden; foundShells and drives what was found here.
	found       []settings.FoundProfile
	foundShells []app.ShellChoice
	drives      []app.FoundDrive
	// hereMachine and hereShell are where a new terminal and Files open,
	// and the shell such a terminal runs, from the pane in front.
	hereMachine machines.ID
	hereShell   string
	// machinesUsed are the machines a pane in front was last on, the
	// latest first, as last published.
	machinesUsed []machines.ID
	// termProgram is what new shells are told the terminal is called,
	// and launcherKey the launcher's key, as last published.
	termProgram string
	launcherKey string
	// update is where kakel stands on installing and updating.
	update app.Update
	// sounds and rings are the events the window tells of by a sound and
	// by rings, and systemTitleBar says windows open with the system's
	// title bar, for the Settings dialog to show.
	sounds, rings  app.Alerts
	systemTitleBar bool
	// favourites are the folders saved on any machine.
	favourites []app.Favourite
	// useOnOpen is when Use Secret asked the secrets to open, for its
	// list to come once they are; zero for none asked.
	useOnOpen time.Time
	// connected are the servers connected to, as last published.
	connected []machines.ID
	// shortcuts is the Settings tab of commands, once Settings is opened,
	// and shortcutsRead the shortcuts file's reads as last taken on.
	shortcuts *shortcutsPane
	// shortcutsRefused says why the window would not take the shortcuts
	// file. launcherProblem and launcherTries are as the state has them.
	shortcutsRefused string
	shortcutsProblem string
	launcherProblem  string
	launcherTries    uint64
	copies           *copiesPane
	shortcutsRead    uint64
	// layoutsView is the Layouts pane; layouts are the layouts, and
	// saveWindow and saveFrom the window Save Layout saves and the layout
	// it was opened from or last saved as, as last published.
	// sayReplaces says again, in an open Save Layout dialog, what the
	// name typed replaces.
	layoutsView *layoutsPane
	layouts     []settings.SavedLayout
	saveWindow  int
	saveFrom    string
	sayReplaces func(*gunim.UI)
	// secretsExist says there are secrets, to keep a new key's passphrase in.
	secretsExist bool
	bells        uint64
	// echo sends rings out past the window's edges, pings the counts
	// last sent for, and away says another program has the keyboard.
	echo  widget.Echo
	pings app.Pings
	away  bool
	// seenAsks are the agents' asks, by pane, the window has told the
	// program were seen.
	seenAsks map[string]string
	// dropLit is how far the window lights, under a pane from another
	// window that the dock takes nowhere.
	dropLit *anim.Float
	// mirrorOf is the kakel whose window this one shows, "" for none; mirrorLit is how far its edge shows, in mirrorHue.
	mirrorOf string
	// called is this window's name where somebody gave it one, or the kakel's whose window it shows, "" for neither.
	called string
	// windowNames is what each of kakel's windows here is called.
	windowNames map[int]app.WindowName
	mirrorLit   *anim.Float
	mirrorHue   color.NRGBA
	// dock is the window's tabs and splits; docked is the layout it was
	// last given, dockFocus the pane it was last told has the keyboard,
	// fronts the pane in front of each group, and plusMenu the menu a right
	// click on a + opens, while it is.
	dock      *dock.Dock
	docked    dock.Layout
	dockFocus string
	fronts    map[string]string
	plusMenu  *gunim.Popup
	// pasteCheck says a paste of several lines, or a large one, opens
	// in an editor first.
	pasteCheck   bool
	savedTunnels []settings.SavedTunnel
	// accounts are the machines with a connection log, as the palette
	// lists them.
	accounts []machines.ID
	focused  string
	palette  *widget.Palette
	// afterPalette is the pane that came to the front while the palette
	// was open, as one that finished starting: it gets the keyboard as
	// the palette closes, not from under the palette as it is typed in.
	afterPalette string
	// drawings keep what each pane's node drew last, by pane, and drawn
	// is that node, for the switcher to show a pane of any kind, and one
	// off the stage as it was last seen.
	drawings map[string]*gunim.Drawing
	// sharedAt is when the window last left a copy of what its panes
	// drew for All Panes in another window, while overviewing says All
	// Panes is open somewhere; overviewAlone says it opens in a window
	// of its own.
	sharedAt      time.Time
	overviewing   bool
	overviewAlone bool
	// stageSaid is where the program was last told the stage is,
	// sizeSaid how large the window is and tabsSaid where its tabs are,
	// dockSaid how large the dock is and cellSaid a terminal's cell.
	stageSaid geom.Rect
	sizeSaid  geom.Size
	tabsSaid  map[string]geom.Rect
	dockSaid  geom.Size
	cellSaid  geom.Size
	// overWins and allPanes are every window and every pane, as All
	// Panes shows them.
	overWins    []app.OverWindow
	allPanes    []app.Pane
	themePicker *widget.Palette
	// keyPicker lists the saved keys, to remove one from the list.
	keyPicker *widget.Palette
	drawn     map[string]gunim.Node
	// vault is the secrets as last published, and afterUnlock a command
	// waiting for them to open.
	vault       app.Secrets
	afterUnlock string
	// title is the window's title as last set.
	title string
	// dropped are the machines whose connection went by itself.
	dropped []machines.ID
	// dialing are the servers being connected to, and keyFiles the key
	// files kept.
	dialing  []machines.ID
	keyFiles []string
	// fonts are the families on offer, and font the one the terminals
	// are drawn in.
	fonts []string
	font  app.Font
	// zoomed gathers Ctrl and the wheel until it makes a point of font
	// size.
	zoomed float32
	// recent are the panes, the most recently used first; walk is a
	// Ctrl+Tab walk under way, walkList its list on screen, and keyMods
	// the modifiers of the key running the command now.
	recent   []string
	walk     *paneWalk
	walkList *walkList
	// walkMark is the ring round the pane a walk has reached, while that
	// pane sits in a split.
	walkMark *walkMark
	keyMods  input.Mods
	// glowing is set while a shared pane's ring keeps frames coming,
	// and revealed is the pane whose row the sidebar last scrolled to.
	glowing  bool
	revealed string
	// chips are what the menu bar says the window is doing for others.
	chips *chipBar
	// shared says a share on now gives this window whole: Stop Sharing
	// Window has something to turn off. sharing is the shares as last
	// published, for Stop Sharing Window to say what else stops.
	shared  bool
	sharing app.Sharing
	// guestIn are the names of the guests in each pane.
	guestIn map[string]string
	size    geom.Size
	// machineList is what the program calls each machine, by its ID.
	machineList []machines.Info
	// panes are the panes as last published, sideOrder them as the
	// sidebar lists them, and sw the switcher while it is open.
	panes []app.Pane
	// tunnels are the tunnels open and stopped, fileJobs the copies,
	// moves and deletes, and noDisconnectAsk the machines whose
	// Disconnect does not ask first.
	tunnels         []app.Tunnel
	fileJobs        []app.Job
	noDisconnectAsk []machines.ID
	// profileOrder is the order of each machine's profiles, and defaults
	// what opens by default on each machine, by name.
	profileOrder map[string][]string
	defaults     map[machines.ID]app.MachineDefaults
	// logSeen is how far each machine's connection log has been read,
	// as its end then: a machine's pane counts the problems after it.
	logSeen   map[machines.ID]int64
	sideOrder []string
	sw        *switcher
	// winID numbers the window among kakel's own, and behind says
	// another is in front. dropLit is how lit the window is for a pane
	// dragged over it from another window.
	winID  int
	behind bool
	// toasts shows the program's notices, and shown is the last one
	// shown.
	toasts *widget.Toasts
	shown  uint64
	// viewedSeen is the last file the program sent the window to view,
	// and secretEditSeen the last secret it sent to change.
	viewedSeen     uint64
	secretEditSeen uint64
	// keyForm is the SSH key form waiting for the program's answer, or
	// open again with why it couldn't be done (keyFormAnswered).
	keyForm *keyForm
	// dialog is the dialog open over the window, which keeps the
	// keyboard until it starts to leave. beforeDialog had the keyboard
	// as it opened, in the pane beforeDialogIn, and takes it back as it
	// closes.
	dialog         *widget.Dialog
	beforeDialog   gunim.Node
	beforeDialogIn string
	// onStage gives the panes their theme's own colours. contents holds
	// each theme's colours for the stage, by name.
	onStage  *widget.Themed
	contents map[string]theme.Theme
	// fontSize is the terminals' font size, as last published, and
	// themes the themes on offer.
	fontSize float32
	themes   []string
	themeNow string
	// ask is the dialog asking a connection's question askID, and
	// saved are the saved servers; serverIDs and paletteIDs are the
	// commands of the Machines menu's items and the palette's, and
	// paletteChips those of the chips of the palette's machines.
	// paletteLast is the command of the chip last picked on each
	// machine, which the palette lights on it next.
	ask   *widget.Dialog
	askID uint64
	// askMore is what changes in it while it is open, nil for one that
	// closes as it is answered.
	askMore *askMore
	saved   []remote.Host
	// folders are how the Machines pane files the saved servers, and folderUndos the folders removed, by ID, to
	// offer Undo for once they are gone.
	folders settings.MachineFolders
	// folderRefused is the ID of the last folder the program would not make.
	folderRefused string
	folderUndos   map[string]folderUndo
	serverIDs     []string
	paletteIDs    []string
	paletteChips  [][]string
	// palettePicks are what the palette's lines for one of a list send,
	// a saved command, tunnel or folder, by their command, as the list
	// was when the palette's was made: the list may change while it is
	// open, and a line picked runs what it shows.
	palettePicks map[string]gunim.Intent
	paletteLast  map[machines.ID]string
	// menus are the bar's menus as made last, and subs the lines of
	// their lines' submenus, as w.layout's. picks are what the lines
	// of the menus the bar has run, and barStale says newer menus wait
	// for the bar to close.
	menus    []widget.BarMenu
	subs     [][][]menuItem
	picks    barPicks
	barStale bool
	// secretCopies counts secrets copied, so only the last one copied
	// clears the clipboard when its time is up.
	secretCopies uint64
}

func NewWindow(sh *screen.Shells, keys *ui.Keymap, all []look.Themed) *Window {
	w := &Window{
		contents:     map[string]theme.Theme{},
		shells:       sh,
		keys:         keys,
		terms:        map[string]*term{},
		termPads:     map[string]*termview.Pad{},
		readers:      map[string]*reader{},
		choosers:     map[string]*chooser{},
		waitViews:    map[string]*waitView{},
		tunnelPanes:  map[string]*tunnelPane{},
		machinePanes: map[string]*machinePane{},
		fmHosts:      map[string]*fmHost{},
	}
	w.stage = newStage(func() *dock.Dock { return w.dock })
	w.status = newStatusLine()
	w.onStage = widget.NewThemed(w.stage, widget.Dark())
	w.cards = newServerCards(w)
	w.serversView = newServersPane(w)
	w.bar = widget.NewMenubar()
	// The menus behind one button, leaving the bar to move the window.
	w.bar.Compact = true
	// It sits in the title bar's row, beside the tabs: the row has its
	// own edge.
	w.bar.NoRule = true
	w.bar.Title = app.ProgramName
	w.layout = baseLayout()
	w.buildBar(false)
	w.bar.OnHighlight = func(m, i int, u *gunim.UI) gunim.Intent {
		id := ""
		p := w.picks
		switch {
		case m < 0 || m >= len(p.layout):
		case p.layout[m].title == "Machines":
			if i >= 0 && i < len(p.serverIDs) {
				id = p.serverIDs[i]
			}
		case i >= 0 && i < len(p.layout[m].items):
			id = p.layout[m].items[i].id
		}
		if m >= 0 && i < 0 {
			// A menu opening: the ticks of the pane's lines as it is now.
			w.tickPaneMenus(u)
		}
		if m < 0 {
			w.barClosed(u)
		}
		if i < 0 {
			id = ""
		}
		w.status.setHint(w.fullTitle(id, m, i), u)
		return nil
	}
	w.bar.OnPick = w.pickLine
	w.bar.OnPickSub = w.pickSubLine
	w.toasts = widget.NewToasts()
	w.chips = newChipBar()
	// The pin before minimize keeps the window above the others.
	controls := widget.NewWindowControls()
	controls.Pin = true
	w.dock = w.newDock()
	w.tabs = newTitleRow()
	w.barBox = widget.NewSized(w.bar, 0, 0)
	w.barFade = &titleFader{child: w.barBox, row: w.tabs}
	w.leadRow = widget.Row(newAppMark(), w.barFade).Grow(w.barFade, 1)
	w.leadRow.Cross, w.leadRow.Gap = widget.CrossStretch, noGap
	tail := widget.Row(w.chips, controls)
	tail.Cross, tail.Gap = widget.CrossStretch, noGap
	w.barOpen = anim.NewFloat(1)
	w.dropLit = anim.NewFloat(0)
	w.mirrorLit = anim.NewFloat(0)
	w.Add(w.barOpen, w.tabs.titleFade, w.dropLit, w.mirrorLit)
	w.top = &frame{w: w, lead: w.leadRow, tail: tail, chips: w.chips, open: w.barOpen}
	// A link to a shared window typed or pasted is a line of its own,
	// first, that joins it as a guest.
	joinLink := ""
	w.palette = &widget.Palette{Placeholder: "Type a command", OnPick: func(i int, u *gunim.UI) gunim.Intent {
		w.paletteClosed(u)
		switch {
		case i == len(w.palette.Items) && joinLink != "":
			return app.JoinShare{Link: joinLink}
		case i < len(w.paletteIDs):
			if in, ok := w.palettePicks[w.paletteIDs[i]]; ok {
				w.afterUnlock = ""
				u.Send(w, in)
				break
			}
			w.run(w.paletteIDs[i], u)
		}
		return nil
	}}
	w.palette.Typed = func(q string) []widget.PaletteItem {
		line, ok := JoinLine(q)
		if !ok {
			joinLink = ""
			return nil
		}
		joinLink = strings.TrimSpace(q)
		return []widget.PaletteItem{{Title: line.Title, Detail: line.Note, Icon: icon.AppWindow}}
	}
	// A machine's chip picked is the one lit on it next.
	w.palette.OnChip = func(i, chip int, u *gunim.UI) gunim.Intent {
		w.paletteClosed(u)
		if i < len(w.paletteChips) && chip < len(w.paletteChips[i]) {
			w.paletteLast[machines.ID(strings.TrimPrefix(w.paletteIDs[i], "machine:"))] = w.paletteChips[i][chip]
			w.palette.Items[i].Chip = chip
			if in, ok := w.palettePicks[w.paletteChips[i][chip]]; ok {
				u.Send(w, in)
				return nil
			}
			w.run(w.paletteChips[i][chip], u)
		}
		return nil
	}
	w.palette.OnCancel = func(u *gunim.UI) gunim.Intent {
		w.paletteClosed(u)
		return nil
	}
	w.paletteLast = map[machines.ID]string{}
	// Its shortcut again closes it: the keys typed in the palette reach
	// the palette alone, which hands on the ones it does not use.
	// The key that closes it, at the end of the query.
	w.palette.Esc = "Esc"
	w.palette.Key = func(k input.KeyPress, u *gunim.UI) bool {
		ev, ok := winkeys.Event(k)
		if !ok || k.Repeat {
			return false
		}
		if id, bound := w.keys.Lookup(ui.ChordOf(ev)); bound && id == "palette.open" {
			w.palette.Close(u)
			return true
		}
		return false
	}
	w.servers(nil)
	w.looks = map[string]look.Themed{}
	for _, t := range all {
		w.contents[t.Name] = t.Content
		w.looks[t.Name] = t
	}
	return w
}

// paletteClosed gives the keyboard to the pane that came to the front
// while the palette was open, as it closes.
func (w *Window) paletteClosed(u *gunim.UI) {
	id := w.afterPalette
	if id == "" {
		return
	}
	w.afterPalette = ""
	w.focused = id
	if n := w.focusNode(id, u); n != nil {
		u.Focus(n)
	}
}

// run carries out a command: the window's own here, and the program's
// by asking it.
func (w *Window) run(id string, u *gunim.UI) bool {
	if id != w.afterUnlock {
		// Another command since: the one waiting is let go.
		w.afterUnlock = ""
	}
	switch id {
	case "pane.splitRight", "pane.splitDown":
		w.askSplit(id == "pane.splitDown", u)
		return true
	case "palette.open":
		// Its shortcut again closes it, when the key reaches the window
		// rather than the palette, which hands it on through its Key.
		if w.palette.IsOpen() {
			w.palette.Close(u)
			return true
		}
		// Its agent share lines follow the pane in front, which may
		// have changed since the list was last made.
		w.servers(w.saved)
		w.palette.Open(w, geom.Rc(0, 48, w.size.W, 0), u)
		return true
	case "menu.open":
		// The menus live in the menu bar, which comes back for them.
		w.present(false, u)
		w.bar.Open(0, u)
		return true
	case "view.switcher":
		if w.overviewAlone && w.sw == nil {
			// Over the whole screen, in a window of its own.
			u.Send(w, app.ToggleOverview{})
			return true
		}
		w.openSwitcher(u)
		return true
	case "pane.nextInSidebar", "pane.previousInSidebar":
		// In the sidebar's own order, which the window has: grouped by
		// machine, as the rows are read.
		if next := w.paneInSidebar(id == "pane.previousInSidebar"); next != "" {
			u.Send(w, app.FocusPane{Pane: next})
		}
		return true
	case "pane.next", "pane.previous":
		step := 1
		if id == "pane.previous" {
			step = -1
		}
		w.walkRecent(step, u)
		if w.keyMods&input.ModControl == 0 {
			// Run from the palette or the menu, with no Ctrl to let go
			// of: one step.
			w.endWalk(u)
		}
		return true
	case "pane.rename":
		w.rename(u)
		return true
	case "window.rename":
		w.renameOwnWindow(w.winID, u)
		return true
	case "layout.save":
		w.saveLayoutDialog(u)
		return true
	case "server.connect":
		w.connectDialog(u)
		return true
	case "server.add":
		u.Send(w, app.AddServer{})
		return true
	case "server.import":
		u.Send(w, app.ImportSSHConfig{})
		return true
	case "view.theme":
		w.pickTheme(u)
		return true
	case "agent.typed":
		u.Send(w, app.ShowTyped{Pane: w.focused})
		return true
	case "pane.scrollback":
		if k := w.kindOf(w.focused); k != app.KindTerminal && k != app.KindLog {
			w.toast(widget.Toast{Title: "The pane in front is not a terminal", Body: "Find in Scrollback searches what a terminal or a log has kept."}, u)
			return true
		}
		u.Send(w, app.ShowScrollback{Pane: w.focused})
		return true
	case "conn.command":
		w.commandDialog(u)
		return true
	case "sidebar.focus":
		w.focusSidebar(u)
		return true
	case "app.launcherKey":
		w.launcherKeyDialog(u)
		return true
	case "app.thisComputer":
		u.Send(w, app.ShowMachine{})
		return true
	case "secrets.use":
		w.useSecret(u)
		return true
	case "app.install":
		w.installDialog(u)
		return true
	case "app.settings":
		u.Send(w, app.ShowSettings{})
		return true
	case "tab.newWindow", "servers.window", "secrets.window":
		// A little down and to the right of this window, as large.
		at, size := geom.Pt(40, 40), w.size
		switch id {
		case "servers.window":
			u.Send(w, app.ToolWindow{Kind: app.KindServers, At: at, Size: size})
		case "secrets.window":
			u.Send(w, app.ToolWindow{Kind: app.KindSecrets, At: at, Size: size})
		default:
			u.Send(w, app.PaneToNewWindow{Pane: w.focused, At: at, Size: size})
		}
		return true
	case "sidebar.closeRow":
		row, ok := u.Focused().(*sideRow)
		switch {
		case !ok:
			w.toast(widget.Toast{Title: "No row selected", Body: "Close Selected Row works on the row the Machines pane has the keyboard on."}, u)
		case row.closes == nil:
			w.toast(widget.Toast{Title: "That row cannot be closed", Body: "Disconnect the machine from the status button on its card."}, u)
		default:
			u.Send(row, row.closes)
		}
		return true
	case "server.editThis", "server.forget":
		m := w.machineOf(w.focused)
		if id == "server.editThis" && m == "" {
			u.Send(w, app.ShowMachine{})
			return true
		}
		i := slices.IndexFunc(w.saved, func(h remote.Host) bool { return machines.ID(h.ID) == m })
		if i < 0 {
			w.toast(widget.Toast{Title: "This pane is on no saved server", Body: "Machine Settings and Remove This Server work on a pane on a saved server."}, u)
			return true
		}
		if id == "server.editThis" {
			u.Send(w, app.ShowMachine{Machine: m})
		} else {
			w.confirmRemove(m, u)
		}
		return true
	case "sshkey.make":
		w.makeKeyDialog(u)
		return true
	case "sshkey.forget":
		w.removeSavedKey(u)
		return true
	case "sshkey.add":
		w.addSavedKey(u)
		return true
	case "files.manager":
		// On the machine of the pane in front, as Files is.
		u.Send(w, app.OpenFileManager{Machine: w.machineOf(w.focused)})
		return true
	case "help.shortcuts":
		u.Send(w, app.ShowSettings{Tab: app.SettingsTabShortcuts})
		return true
	case "app.network":
		u.Send(w, app.ShowSettings{Tab: app.SettingsTabNetwork})
		return true
	case "shortcuts.write":
		u.Send(w, app.WriteShortcuts{Bindings: w.keys.Bindings()})
		return true
	case "app.about":
		u.Send(w, app.ShowAbout{})
		return true
	case "help.files":
		w.fileLocationsDialog(u)
		return true
	case "view.fullScreen":
		w.present(!w.presenting, u)
		return true
	case "pane.typeAll":
		w.setTypeAll(!w.typeAll, u)
		return true
	case "view.pin":
		if err := u.SetPinned(!u.Pinned()); err != nil {
			w.failed("Couldn't keep the window on top", err.Error(), u)
		}
		w.tickSwitch(id, u.Pinned())
		return true
	case "shell.termProgram":
		w.termProgramDialog(u)
		return true
	case "pane.maximize":
		w.dock.ToggleMax(w.focused, u)
		return true
	case "serve.attach":
		w.connectWindowDialog(u)
		return true
	case "conn.disconnect":
		if m := w.machineOf(w.focused); m != "" {
			w.disconnect(m, u)
		} else {
			w.toast(widget.Toast{Title: "This pane is on this computer", Body: "Disconnect closes the connection to a server or another kakel."}, u)
		}
		return true
	case "share.pane":
		w.showSharing("", u)
		return true
	case "share.link":
		u.Send(w, app.ShareThisWindow{Window: w.winID})
		return true
	case "share.stop":
		w.stopSharingWindow(u)
		return true
	case "serve.window":
		w.showSharing(app.SharingRowShare+settings.EverythingID, u)
		return true
	case "serve.ssh":
		w.showSharing(app.SharingRowSSH, u)
		return true
	case "agent.share":
		// Share with Agent makes a new agent share each time, with the
		// terminal in front in it, and opens its page.
		pane := ""
		if w.kindOf(w.focused) == app.KindTerminal {
			pane = w.focused
		}
		u.Send(w, app.NewAgentShare{Pane: pane})
		return true
	case "agent.permissions":
		// The page of the agent share the terminal in front is in, where
		// its permissions are ticked under it; the first one's otherwise.
		w.showSharing(w.agentRowOf(w.focused), u)
		return true
	case "agent.take":
		u.Send(w, app.UnsharePane{Pane: w.focused})
		return true
	case "secrets.change", "secrets.forget", "secrets.removeKey", "secrets.addPassphrase", "secrets.autoLock":
		w.secretsCommand(id, u)
		return true
	case "secrets.export":
		w.exportForm(u)
		return true
	case "secrets.import":
		w.importForm(u)
		return true
	case "secrets.add", "secrets.addNote":
		kind := secrets.Password
		if id == "secrets.addNote" {
			kind = secrets.Note
		}
		w.secretForm(kind, nil, "", u)
		return true
	case "conn.tunnel", "conn.socks":
		w.tunnelDialog(id == "conn.socks", u)
		return true
	case "edit.cut", "edit.copy", "edit.paste", "edit.selectAll":
		if _, ok := w.fmHosts[w.focused]; ok {
			// The file manager's own, on the files selected.
			filemanager.Run(u, app.FilePaneViews(w.focused), fileCommands[id])
			return true
		}
	}
	switch id {
	case "edit.paste":
		if t, ok := w.terms[w.focused]; ok {
			t.PasteClipboard(u)
		}
		return true
	case "edit.copy":
		if t, ok := w.terms[w.focused]; ok {
			t.CopySelection(u)
		}
		return true
	case "edit.selectAll":
		if t, ok := w.terms[w.focused]; ok {
			t.Shell().T.SelectAll()
			t.Sync()
			u.Invalidate()
		}
		return true
	}
	if w.runItem(id, u) {
		return true
	}
	if in, ok := commandIntent(id); ok {
		u.Send(w, in)
		return true
	}
	// The terminal in front's own, as the palette and the menus run
	// them: copying, pasting, scrolling back.
	if t, ok := w.terms[w.focused]; ok {
		return t.Command(id, u)
	}
	if rd, ok := w.readers[w.focused]; ok && rd.r != nil && (id == "view.scrollUp" || id == "view.scrollDown") {
		page := -1
		if id == "view.scrollDown" {
			page = 1
		}
		rd.r.ScrollPages(page)
		rd.sync()
		u.Invalidate()
		return true
	}
	return false
}

// OutputArrived takes word that shells of the window's panes wrote:
// the window draws again, and each terminal copies its screen as it
// lays out, once a frame however often the word comes. It is the part
// of Update that output needs, at a fraction of its cost.
func (w *Window) OutputArrived(u *gunim.UI) {
	w.output.Arrived(u)
}

// Children implements [gunim.Composite].
func (w *Window) Children() []gunim.Node { return []gunim.Node{w.top, w.toasts} }

// Layout implements [gunim.Node]. The switcher, while open, covers the
// window.
func (w *Window) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	w.size = c.Max
	// The next step of the title row's change, once the last is done.
	w.settleTitleRow(f.Theme)
	w.output.Copy(func(yield func(*termview.Term) bool) {
		for _, t := range w.terms {
			if !yield(t.Term) {
				return
			}
		}
	})
	for k := range kids.All {
		if k.Node() == w.toasts {
			// The toasts sit in the bottom right corner.
			const margin = 16
			s := k.Layout(gunim.Constraints{Max: geom.Sz(c.Max.W-2*margin, c.Max.H-2*margin)})
			k.Place(geom.Pt(c.Max.W-margin-s.W, c.Max.H-margin-s.H))
			continue
		}
		k.Layout(gunim.Tight(c.Max))
		k.Place(geom.Point{})
	}
	return c.Max
}

// Paint implements [gunim.Node].
func (w *Window) Paint(p *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	for k := range kids.All {
		k.Paint(p)
	}
	w.paintMirrorEdge(p, box)
	w.paintDropLit(p, f, box)
	w.shareDrawings(f)
	w.sayStage(f, box)
}

// openDialog shows d over the window, with the keyboard, until it
// closes.
func (w *Window) openDialog(d *widget.Dialog, u *gunim.UI) {
	// The dialog takes the keyboard itself as it arrives, to its first
	// field, and holds it until it closes.
	w.beforeDialog, w.beforeDialogIn = u.Focused(), w.focused
	u.Insert(w, d)
	w.dialog = d
	// The pane takes the keyboard back once the dialog has closed: to
	// what had it before, where that is still there.
	w.focused = ""
}

// formOf is the form a dialog's body is, or nil. A dialog scrolls a
// body taller than the window itself.
func formOf(body gunim.Node) *widget.Form {
	if f, ok := body.(*widget.Form); ok {
		return f
	}
	if b, ok := body.(*wideBody); ok {
		return b.form
	}
	return nil
}

// formRows are a form's labels and fields, in order, through every one of
// its parts.
func formRows(f *widget.Form) []gunim.Node {
	var out []gunim.Node
	for _, part := range f.Children() {
		if c, ok := part.(gunim.Composite); ok {
			out = append(out, c.Children()...)
		}
	}
	return out
}

// zoom makes the font a point larger for each notch the wheel turns
// away from the user, with Ctrl held, and smaller toward.
func (w *Window) zoom(s input.Scroll, u *gunim.UI) {
	w.zoomed += s.Delta.Y / zoomNotch
	steps := int(w.zoomed)
	if steps == 0 {
		return
	}
	w.zoomed -= float32(steps)
	u.Send(w, app.FontSize{Step: steps})
}

// zoomNotch is how far the wheel turns for a point of font size: a
// notch, as the drivers count it.
const zoomNotch = 40

// showFonts takes the families on offer into the palette, and draws
// every terminal and reader in the family in use.
func (w *Window) showFonts(st app.State) {
	if st.Font != w.font {
		for _, t := range w.terms {
			t.Cells().Faces = st.Font.Faces
		}
		for _, r := range w.readers {
			r.cells.Faces = st.Font.Faces
		}
	}
	w.fonts, w.font = st.Fonts, st.Font
	w.servers(w.saved)
}

// showTitle names the window after the pane in front: "kakel" and the
// pane's title on the window's own title bar, and the two together for
// the taskbar. The title is the one its row in the sidebar shows, which
// follows what its program calls it, with a shell's path given as the
// shell's name.
func (w *Window) showTitle(st app.State, u *gunim.UI) {
	pane := ""
	for _, p := range st.Panes {
		if p.ID == st.Focus {
			pane = w.titleOf(p)
		}
	}
	title := app.ProgramName
	if pane != "" {
		title = app.ProgramName + " — " + pane
	}
	// The window's own name comes first, where somebody gave it one.
	called := ""
	if n := st.WindowNames[st.Window]; n.Own {
		called = n.Name
	} else if st.MirrorOf != "" {
		called = st.MirrorOf
	}
	if called != "" {
		title = called + " — " + title
	}
	w.windowNames = st.WindowNames
	w.showMirror(st.MirrorOf, u)
	if called != w.called {
		// Where the title shows, with no tabs in its place, the old one
		// fades out and the new one in: settleTitleRow.
		w.called = called
		u.Invalidate()
	}
	if title != w.title {
		w.title = title
		u.SetTitle(title)
		u.Invalidate()
	}
	// The tab bar names the panes while it shows.
	w.paneTitle = pane
	if w.tabs.laid {
		pane = ""
	}
	if w.bar.Subtitle != pane {
		w.bar.Subtitle = pane
		u.Invalidate()
	}
}

// ownTitle is what the window's title bar calls it: its own name, or kakel's.
func (w *Window) ownTitle() string {
	if w.called != "" {
		return w.called
	}
	return app.ProgramName
}

// showMirror fades in an edge on a window that shows a window of the kakel called of, in that kakel's colour,
// or out once it shows none.
func (w *Window) showMirror(of string, u *gunim.UI) {
	if of == w.mirrorOf {
		return
	}
	w.mirrorOf = of
	if of != "" {
		w.mirrorHue = hueOf(of)
		w.mirrorLit.Animate(1, widget.Settle.Get(u.Theme()))
	} else {
		w.mirrorLit.Animate(0, widget.Settle.Get(u.Theme()))
	}
	u.Invalidate()
}

// paintMirrorEdge draws the thin edge of a window showing a window of another kakel.
func (w *Window) paintMirrorEdge(p *paint.Painter, box geom.Size) {
	on := min(max(w.mirrorLit.Value(), 0), 1)
	if on < 0.01 {
		return
	}
	c := w.mirrorHue
	c.A = uint8(float32(c.A) * on)
	r := geom.Rect{Max: box.Point()}
	p.RRectStroke(r.Inset(geom.Uniform(1)), 0, paint.Fill{}, paint.Stroke{Width: 2, Color: c})
}

// secretsCommand carries out a command on the secrets that picks one
// first, or takes a passphrase. A locked vault is unlocked first, and
// the command carried on once it is open.
func (w *Window) secretsCommand(id string, u *gunim.UI) {
	st := w.vault
	if !st.Open {
		w.afterUnlock = id
		u.Send(w, app.UnlockSecrets{})
		return
	}
	w.afterUnlock = ""
	switch id {
	case "secrets.change", "secrets.forget":
		if len(st.Items) == 0 {
			w.toast(widget.Toast{Title: "No secrets yet", Body: "Add one with Add Secret."}, u)
			return
		}
		choices := make([]widget.PaletteItem, len(st.Items))
		for i, it := range st.Items {
			choices[i] = widget.PaletteItem{Title: it.Name, Hint: secretFor(it)}
		}
		items := st.Items
		w.chooseFrom("Which secret?", choices, func(i int, u *gunim.UI) {
			it := items[i]
			if id == "secrets.change" {
				u.Send(w, app.EditSecret{ID: it.ID})
				return
			}
			w.confirmRemoveSecret(it, u)
		}, u)
	case "secrets.removeKey":
		choices := make([]widget.PaletteItem, len(st.Keys))
		for i, k := range st.Keys {
			var hint []string
			for _, part := range []string{k.Note, keyFingerprint(k)} {
				if part != "" {
					hint = append(hint, part)
				}
			}
			choices[i] = widget.PaletteItem{Title: k.Name, Hint: strings.Join(hint, " · ")}
		}
		keys := st.Keys
		w.chooseFrom("Which key?", choices, func(i int, u *gunim.UI) { w.confirmRemoveKey(st, keys[i], u) }, u)
	case "secrets.autoLock":
		w.autoLockForm(st, u)
	case "secrets.addPassphrase":
		if st.Passphrase {
			w.toast(widget.Toast{Title: "The secrets already take a passphrase", Body: "Remove Secrets Key takes it away first."}, u)
			return
		}
		w.passphraseForm(st, u)
	}
}

// chooseFrom offers items in a palette, and runs then with the one
// picked.
func (w *Window) chooseFrom(placeholder string, items []widget.PaletteItem, then func(i int, u *gunim.UI), u *gunim.UI) {
	p := &widget.Palette{Placeholder: placeholder, Items: items}
	p.OnPick = func(i int, u *gunim.UI) gunim.Intent { then(i, u); return nil }
	p.Open(w, geom.Rc(0, 48, w.size.W, 0), u)
}

// pickTheme offers the themes in a palette, the one on marked.
func (w *Window) pickTheme(u *gunim.UI) {
	p := &widget.Palette{Placeholder: "Pick a theme"}
	for _, name := range w.themes {
		hint := ""
		if name == w.themeNow {
			hint = "in use"
		}
		p.Items = append(p.Items, widget.PaletteItem{Title: name, Hint: hint})
	}
	names := w.themes
	p.OnPick = func(i int, u *gunim.UI) gunim.Intent { u.Send(w, app.PickTheme{Name: names[i]}); return nil }
	// The theme the highlight is on shows at once, the window and the
	// terminals in it, from the first move: the highlight the palette
	// opens with is not one the user put there. Closed with nothing
	// picked, the theme in use comes back.
	opened := false
	p.OnHighlight = func(i int, u *gunim.UI) gunim.Intent {
		if !opened {
			opened = true
			return nil
		}
		if i >= 0 && i < len(names) {
			u.Send(w, app.PreviewTheme{Name: names[i]})
		}
		return nil
	}
	p.OnCancel = func(u *gunim.UI) gunim.Intent { u.Send(w, app.PreviewTheme{}); return nil }
	w.themePicker = p
	p.Open(w, geom.Rc(0, 48, w.size.W, 0), u)
}

// removeSavedKey offers the saved key files, to take one off the list the
// server form offers.
func (w *Window) removeSavedKey(u *gunim.UI) {
	if len(w.keyFiles) == 0 {
		w.toast(widget.Toast{Title: "No saved keys", Body: "A key is saved when it is created here, chosen for a server, or added with Add Saved Key."}, u)
		return
	}
	p := &widget.Palette{Placeholder: "Saved keys"}
	files := slices.Clone(w.keyFiles)
	for _, f := range files {
		p.Items = append(p.Items, widget.PaletteItem{Title: f, Icon: icon.KeyRound})
	}
	p.OnPick = func(i int, u *gunim.UI) gunim.Intent { u.Send(w, app.RemoveSavedKey{Path: files[i]}); return nil }
	w.keyPicker = p
	p.Open(w, geom.Rc(0, 48, w.size.W, 0), u)
}

// addSavedKey offers the private keys in ~/.ssh that are not saved yet,
// and a path typed, to put one on the list the server form offers.
func (w *Window) addSavedKey(u *gunim.UI) {
	p := &widget.Palette{Placeholder: "A key in ~/.ssh, or the path to one"}
	var files []string
	for _, f := range app.KeysHere() {
		if !slices.Contains(w.keyFiles, f) {
			files = append(files, f)
			p.Items = append(p.Items, widget.PaletteItem{Title: filepath.Base(f), Icon: icon.KeyRound, Also: []string{f}})
		}
	}
	// A path typed is offered first, to add a key kept elsewhere.
	typed := ""
	p.Typed = func(q string) []widget.PaletteItem {
		typed = strings.TrimSpace(q)
		if !strings.ContainsAny(typed, `/\~`) {
			typed = ""
			return nil
		}
		return []widget.PaletteItem{{Title: "Add " + typed, Icon: icon.FileInput}}
	}
	// An index past the keys is the path typed.
	p.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		switch {
		case i >= 0 && i < len(files):
			u.Send(w, app.AddSavedKey{Path: files[i]})
		case i == len(files) && typed != "":
			u.Send(w, app.AddSavedKey{Path: typed})
		}
		return nil
	}
	w.keyPicker = p
	p.Open(w, geom.Rc(0, 48, w.size.W, 0), u)
}

// connectDialog asks for a server to connect to without saving it, a
// quick connection, or a saved one typed by its name.
func (w *Window) connectDialog(u *gunim.UI) {
	target := widget.NewTextField()
	target.Placeholder = "user@host or user@host:port"
	d := widget.NewDialog("Quick Connect")
	d.Body = widget.NewForm().Add("Server", target)
	d.SetButtons("Connect", "Cancel")
	d.OnAccept = func(u *gunim.UI) gunim.Intent {
		typed := strings.TrimSpace(target.Text())
		for _, h := range w.saved {
			if strings.EqualFold(h.Name, typed) {
				return app.ConnectTo{Server: machines.ID(h.ID)}
			}
		}
		return app.ConnectTo{Target: typed}
	}
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// showAsk shows the oldest question a connection is waiting on, in a
// dialog, and takes the dialog away when its question goes, as when the
// connection gives up.
func (w *Window) showAsk(asks []app.Ask, u *gunim.UI) {
	// One whose last answer is being carried out leaves room for another, as
	// the one that unlocks the secrets for it, and comes back after it.
	at := max(slices.IndexFunc(asks, func(q app.Ask) bool { return q.Busy == "" }), 0)
	if w.ask != nil {
		i := slices.IndexFunc(asks, func(q app.Ask) bool { return q.ID == w.askID })
		if i >= 0 && (i == at || asks[i].Busy == "") {
			if w.askMore != nil {
				w.askMore.update(asks[i], u)
			}
			return
		}
		u.Remove(w.ask)
		w.ask, w.askMore = nil, nil
	}
	if len(asks) == 0 || w.dialog != nil && u.Presence(w.dialog) != gunim.Exiting {
		return
	}
	q := asks[at]
	d, more := askDialogMore(q, w)
	w.ask, w.askID, w.askMore = d, q.ID, more
	w.openDialog(d, u)
	// A question can come while another window is in front, as when a
	// file manager window connects. One to type an answer to, asked here
	// only where it could not have a window of its own, brings the
	// window forward with the keyboard, as it is what the user waits
	// on; any other is said in the taskbar.
	if len(q.Prompts) > 0 {
		u.ToFront()
	} else {
		u.RequestAttention()
	}
}

// askDialog is the dialog that asks q, its buttons' intents sent from
// the node from: in a kakel window, or in a window of its own.
func askDialog(q app.Ask, from gunim.Node) *widget.Dialog {
	d, _ := askDialogMore(q, from)
	return d
}

// askDialogMore is askDialog, with what changes in it for a question that
// stays, nil for any other.
func askDialogMore(q app.Ask, from gunim.Node) (*widget.Dialog, *askMore) {
	var more *askMore
	form := widget.NewForm()
	var above gunim.Node
	if q.Text != "" {
		note := widget.NewLabel(q.Text)
		if q.Preformatted {
			// Lines kept whole, as a key or a table means them, and
			// scrolled sideways where they are wider than the dialog.
			note.Face, note.Selectable, note.NoWrap = widget.MonoFont, true, true
		}
		var shown gunim.Node = note
		if q.Preformatted && strings.Count(q.Text, "\n") >= mostPromptLines {
			// A long one, as a crash's trace, scrolls in a room of its
			// own rather than making the dialog taller than the screen.
			shown = &linesHigh{child: widget.NewScroll(note), lines: mostPromptLines}
		}
		if q.Wide {
			above = shown
		} else {
			form.Add("", shown)
		}
	}
	for _, line := range q.Small {
		l := widget.NewLabel(line)
		l.Size, l.Color = widget.CaptionSize, look.Faint
		form.Add("", l)
	}
	// What it is about: each a name in bold, with a note under it.
	for _, fact := range q.Facts {
		name := widget.NewLabel(fact.Name)
		name.Face, name.Color = widget.BoldFont, widget.Ink
		if fact.Note == "" {
			form.Add(fact.Label, name)
			continue
		}
		note := widget.NewLabel(fact.Note)
		note.Size, note.Color = widget.CaptionSize, look.Faint
		col := widget.Column(name, note)
		col.Gap = factGap
		form.Add(fact.Label, col)
	}
	if q.Stays {
		more = newAskMore(q)
	} else if q.Problem != "" {
		problem := widget.NewLabel(q.Problem)
		problem.Color = widget.DialogDangerInk
		form.Add("", problem)
	}
	var fields []*widget.TextField
	for i, prompt := range q.Prompts {
		f := widget.NewTextField()
		f.Secret = i < len(q.Secret) && q.Secret[i]
		if i < len(q.Values) && q.Values[i] != "" {
			// What it holds already, all of it picked, to keep or to type
			// over.
			f.SetText(q.Values[i], nil)
			f.Select(0, len([]rune(q.Values[i])))
		}
		fields = append(fields, f)
		form.Add(strings.TrimSuffix(strings.TrimSpace(prompt), ":"), f)
	}
	// Boxes to tick, each on a line of its own.
	var ticks []*widget.Checkbox
	for i, t := range q.Ticks {
		c := widget.NewCheckbox(t)
		if i < len(q.Ticked) && q.Ticked[i] {
			c.SetChecked(true, nil)
		}
		ticks = append(ticks, c)
		if more != nil {
			// The width of the dialog, for a label with a name and a time.
			more.ticks = append(more.ticks, c)
			continue
		}
		form.Add("", c)
	}
	var also *widget.Checkbox
	if q.Also != "" {
		also = widget.NewCheckbox(q.Also)
	}
	// A saved secret to answer with instead: picked, it stands for what
	// would be typed, and there is nothing typed to keep.
	var saved *widget.Dropdown
	if len(q.Saved) > 0 {
		saved = widget.NewDropdown(widget.Labels(append([]string{"None, type it"}, q.Saved...)...))
		saved.Label = "Saved secret"
		saved.OnChange = func(i int, u *gunim.UI) gunim.Intent {
			for _, f := range fields {
				f.Disabled = i > 0
			}
			if also != nil {
				also.Disabled = i > 0
			}
			u.Invalidate()
			return nil
		}
		form.Add("Or use", saved)
	}
	if also != nil {
		form.Add("", also)
	}
	d := widget.NewDialog(q.Title)
	if more != nil {
		more.d, d.StayOpen, d.GrowDown = d, true, true
	}
	// Buttons that do something and leave the question up.
	for _, act := range q.Actions {
		if act == "Copy" {
			copied := q.Copy
			d.AddAction(act, func(u *gunim.UI) gunim.Intent { u.SetClipboard(copied); return nil })
			continue
		}
		d.AddAction(act, func(u *gunim.UI) gunim.Intent { u.Send(from, app.AskAction{ID: q.ID, Action: act}); return nil })
	}
	d.Body = form
	if above != nil {
		col := widget.Column(above, form)
		col.Gap = widget.FormGap
		d.Body = &wideBody{Flex: col, form: form}
	}
	if more != nil {
		col := widget.Column(slices.Concat(more.parts(), []gunim.Node{d.Body}, more.ticks)...)
		col.Gap, col.PartGaps = widget.FormGap, true
		d.Body = &wideBody{Flex: col, form: form, more: more}
	}
	id := q.ID
	answer := func(choice string) gunim.Intent {
		answers := make([]string, len(fields))
		for i, f := range fields {
			answers[i] = f.Text()
		}
		if choice != "" {
			answers = append(answers, choice)
		}
		for _, c := range ticks {
			yes := ""
			if c.Checked() {
				yes = "yes"
			}
			answers = append(answers, yes)
		}
		if also != nil {
			yes := ""
			if also.Checked() {
				yes = "yes"
			}
			answers = append(answers, yes)
		}
		if saved != nil {
			answers = append(answers, strconv.Itoa(saved.Selected()-1))
		}
		ans := app.AskAnswered{ID: id, Yes: true, Answers: answers}
		if more != nil {
			ans = more.answer(ans)
		}
		return ans
	}
	no := q.No
	if no == "" {
		no = "Cancel"
	}
	switch {
	case len(q.Words) > 0:
		// The one button lets nobody in, and has the keyboard: nothing is
		// picked by an Enter meant for another window.
		d.Body = newWordsBody(q, form, func(words string, u *gunim.UI) {
			d.Close(u)
			u.Send(from, answer(words))
		})
		d.SetButtons(no, "")
		d.OnAccept = widget.Sends(app.AskAnswered{ID: id})
	case len(q.Choose) > 0:
		d.SetButtons(q.Choose[0], no)
		// Where the first choice is the safe one, such as Leave It
		// beside Replace, Tab from the fields reaches it first.
		d.DefaultFirst = q.FirstIsSafe
		d.OnAccept = func(u *gunim.UI) gunim.Intent { return answer(q.Choose[0]) }
		for _, c := range q.Choose[1:] {
			d.AddButton(c, func(u *gunim.UI) gunim.Intent { return answer(c) })
		}
	default:
		d.SetButtons(q.Yes, no)
		d.OnAccept = func(u *gunim.UI) gunim.Intent { return answer("") }
	}
	d.OnDismiss = widget.Sends(app.AskAnswered{ID: id})
	if also != nil {
		// No says whether the box was ticked too, for a box that goes
		// with either answer, such as Don't ask again.
		also.OnChange = func(on bool, _ *gunim.UI) gunim.Intent {
			d.OnDismiss = widget.Sends(app.AskAnswered{ID: id})
			if on {
				d.OnDismiss = widget.Sends(app.AskAnswered{ID: id, Answers: []string{"yes"}})
			}
			return nil
		}
	}
	d.Danger, d.Careful = q.Danger, q.Careful || len(q.Words) > 0
	d.Icon = askIcons[q.Icon]
	if q.Plain {
		d.SetButtons(q.Yes, "")
	}
	if more != nil && d.OK() != nil {
		d.OK().Disabled = more.waits(q)
	}
	return d, more
}

// servers fills the Machines menu and the palette: the window's own
// commands, then the saved servers, each to connect to, and in the
// palette to edit or remove too.
func (w *Window) servers(saved []remote.Host) {
	w.saved = saved
	hint := func(id string) string {
		if chord, ok := w.keys.ChordFor(id); ok {
			return chordLabel(chord)
		}
		return ""
	}
	// The saved servers first, under Connect To, then what is
	// always there.
	m := widget.BarMenu{Title: "Machines"}
	w.serverIDs = nil
	if len(saved) > 0 {
		m.Items = append(m.Items, widget.MenuItem{Label: "Connect To", Caption: true})
		w.serverIDs = append(w.serverIDs, "")
		for _, h := range saved {
			id := "server.open." + remote.CommandName(h.Name)
			m.Items = append(m.Items, widget.MenuItem{Label: h.Name, Hint: hint(id), Icon: icon.Server})
			w.serverIDs = append(w.serverIDs, id)
		}
	}
	m.Items = append(m.Items,
		widget.MenuItem{Label: "Quick Connect…", Hint: hint("server.connect"), Icon: icon.Plug, Break: len(saved) > 0},
		widget.MenuItem{Label: "Open Launcher", Icon: icon.Search},
		widget.MenuItem{Label: "Add Server…", Icon: icon.Plus},
		widget.MenuItem{Label: "Import from SSH Config", Icon: icon.FileInput},
		widget.MenuItem{Label: "Reload Server List", Icon: icon.RefreshCw})
	w.serverIDs = append(w.serverIDs, "server.connect", "app.launcher", "server.add", "server.import", "server.reload")
	if i := w.menuAt("Machines"); i >= 0 && i < len(w.menus) {
		// The lines always there first.
		n := len(m.Items)
		w.menus[i] = withAccessKeys(m, n-5, n-4, n-3, n-2, n-1)
		w.publishBar()
	}
	if w.palette.IsOpen() {
		// Its list stays as it is while something is looked for in it: what
		// it has found are places in the list, and would be other commands
		// in another. Opened, it is made again.
		return
	}
	// First every machine by name, the latest used first, the saved
	// servers not connected to as well, as the launcher has them: one
	// line each, with what opens on it as chips, a terminal and a
	// server's profiles, or this computer's shells by name, its files,
	// this computer's settings, its log, and for a server saved,
	// connecting to it, editing it and removing it. Then the commands,
	// and each folder saved for a machine.
	// A switch's tick is set as the state comes, so it is carried over
	// to the list made again here.
	ticked := map[string]bool{}
	for i, id := range w.paletteIDs {
		if i < len(w.palette.Items) && w.palette.Items[i].Checked {
			ticked[id] = true
		}
	}
	defer func() {
		for i, id := range w.paletteIDs {
			if ticked[id] && i < len(w.palette.Items) {
				w.palette.Items[i].Checked = true
			}
		}
	}()
	w.palette.Items, w.paletteIDs, w.paletteChips, w.palettePicks = nil, nil, nil, map[string]gunim.Intent{}
	machineLine := func(m machines.ID) {
		where, ic := w.nameOf(m), icon.Server
		var note string
		var also []string
		if m == "" {
			where, ic = "This computer", icon.Laptop
		}
		if slices.Contains(w.machines(), m) && m != "" {
			note = "connected"
		}
		cmd := w.cmdName(m)
		var titles, ids []string
		chip := func(title, id string) { titles, ids = append(titles, title), append(ids, id) }
		// A kakel of the network opens a window on it first, as its card
		// does, connected or not.
		if i := slices.IndexFunc(w.kakels, func(d app.NetDevice) bool { return !d.This && d.Machine == m }); i >= 0 && m != "" {
			device, _ := m.NetDevice()
			id := kakelOpenPrefix + device
			chip("Open Window", id)
			w.palettePicks[id] = app.OpenKakel{Device: device}
			also = append(also, "open window", "window", "kakel", "network", "computer")
		}
		if m == "" && len(w.shellChoices) > 0 {
			// The shells, in the order the user put them in.
			shellIDs := w.shellIDs()
			for i, sh := range w.shellChoices {
				chip(sh.Title, shellIDs[i])
			}
		} else {
			// Its shells, each by its name, in the order the user put
			// them in.
			for _, sh := range w.defaults[m].Shells {
				switch {
				case strings.HasPrefix(sh.Action, "shell:"):
					chip(sh.Name, shellfind.CommandID(strings.TrimPrefix(sh.Action, "shell:")))
				case sh.Action == "login":
					chip(sh.Name, "conn.login."+cmd)
				default:
					chip(sh.Name, "conn.terminal."+cmd)
				}
			}
		}
		if w.showsFiles(m) {
			// Called after the folder they open at.
			files := w.defaults[m].Files
			if files == "" {
				files = "Files"
			}
			chip(files, "conn.files."+cmd)
		}
		if m == "" {
			chip("Settings", "app.thisComputer")
			also = append(also, commandAlso["app.thisComputer"]...)
		}
		if slices.Contains(w.accounts, m) {
			chip("Connection Log", "conn.log."+cmd)
		}
		keys := ""
		if i := slices.IndexFunc(saved, func(h remote.Host) bool { return machines.ID(h.ID) == m }); i >= 0 {
			h := saved[i]
			name := remote.CommandName(h.Name)
			where = h.Name
			if note == "" {
				chip("Connect", "server.open."+name)
			}
			chip("Settings", "server.edit."+name)
			chip("Remove", "server.remove."+name)
			keys = hint("server.open." + name)
			also = append(also, h.Address)
			if h.Window {
				ic, note = icon.AppWindow, strings.TrimSuffix("another kakel · "+note, " · ")
			}
		}
		w.palette.Items = append(w.palette.Items, widget.PaletteItem{Title: where, Detail: note, Icon: ic, Hint: keys,
			Also: append(also, "machine", "server", "connect", "terminal", "files"), Chips: titles, Chip: max(slices.Index(ids, w.paletteLast[m]), 0)})
		w.paletteIDs = append(w.paletteIDs, "machine:"+string(m))
		w.paletteChips = append(w.paletteChips, ids)
	}
	lined := map[machines.ID]bool{}
	for _, m := range w.paletteMachines() {
		if !w.offersNothing(m) {
			machineLine(m)
			lined[m] = true
		}
	}
	// The layouts, each to open: a window is opened as one is a
	// machine.
	items, ids := w.layoutItems(hint)
	for i, it := range items {
		w.palette.Items = append(w.palette.Items, it)
		w.paletteIDs = append(w.paletteIDs, ids[i])
		w.paletteChips = append(w.paletteChips, nil)
	}
	// The kakels of the network that no line above has: each opens a
	// window on it, as its card's Open Window does.
	for _, d := range w.kakels {
		if d.This || d.Machine == "" || lined[d.Machine] {
			continue
		}
		device, _ := d.Machine.NetDevice()
		w.palette.Items = append(w.palette.Items, widget.PaletteItem{Title: d.Name, Detail: kakelNote(d), Icon: openWindowIcon,
			Chips: []string{"Open Window"}, Also: []string{"open window", "window", "kakel", "machine", "computer", "network", "terminal", "connect"}})
		id := kakelOpenPrefix + device
		w.paletteIDs = append(w.paletteIDs, id)
		w.paletteChips = append(w.paletteChips, []string{id})
		w.palettePicks[id] = app.OpenKakel{Device: device}
	}
	// Then the windows of the user's other kakels, connected or not.
	for _, k := range w.keptWindows {
		w.palette.Items = append(w.palette.Items, widget.PaletteItem{Title: k.Name, Detail: k.Note(), Icon: look.KindIcons["keptwindow"], Also: k.Also()})
		w.paletteIDs = append(w.paletteIDs, keptOpenPrefix+k.Key())
		w.paletteChips = append(w.paletteChips, nil)
	}
	for _, c := range commands {
		if notInPalette[c.id] {
			continue
		}
		w.palette.Items = append(w.palette.Items, widget.PaletteItem{Title: w.commandTitle(c.id, c.title), Icon: commandIcons[c.id],
			Hint: hint(c.id), Also: commandAlso[c.id]})
		w.paletteIDs = append(w.paletteIDs, c.id)
		w.paletteChips = append(w.paletteChips, nil)
		if c.id == "agent.share" {
			// Beside making a new agent share, a line for each one there
			// is, to put the terminal in front in it.
			for _, it := range w.agentAddItems() {
				w.palette.Items = append(w.palette.Items, it.item)
				w.paletteIDs = append(w.paletteIDs, agentAddPrefix+it.share)
				w.paletteChips = append(w.paletteChips, nil)
			}
		}
	}
	// A connection's log, of an account no machine above has.
	for _, m := range w.accounts {
		if slices.Contains(w.paletteMachines(), m) {
			continue
		}
		w.palette.Items = append(w.palette.Items, widget.PaletteItem{Title: "Connection Log of " + w.nameOf(m), Icon: icon.ScrollText,
			Also: []string{"log", "account"}})
		w.paletteIDs = append(w.paletteIDs, "conn.log."+w.cmdName(m))
	}
	for _, m := range w.paletteMachines() {
		where := w.nameOf(m)
		if m == "" {
			where = "This computer"
		}
		for i, f := range w.foldersOn(m) {
			w.palette.Items = append(w.palette.Items, widget.PaletteItem{Title: f.Label(), Detail: where, Icon: icon.Folder,
				Also: []string{"files", "favourite", "new file manager", f.Path}})
			id := "conn.files." + w.cmdName(m) + "." + strconv.Itoa(i+1)
			w.paletteIDs = append(w.paletteIDs, id)
			w.palettePicks[id] = app.OpenFilesOn{Machine: m, Path: f.Path}
		}
	}
	// Each shell here by its name, the one a new terminal starts said;
	// with more than one, which new terminals start.
	if len(w.shellChoices) > 0 {
		ids := w.shellIDs()
		for i, s := range w.shellChoices {
			where := "This computer"
			if s.ID == w.defaultShell {
				where += " · default"
			}
			w.palette.Items = append(w.palette.Items, widget.PaletteItem{Title: s.Title, Detail: where, Icon: icon.SquareTerminal, Hint: hint(ids[i]),
				Also: []string{"new " + s.Title, "new terminal", "terminal", "shell"}})
			w.paletteIDs = append(w.paletteIDs, ids[i])
			if len(w.shellChoices) > 1 && s.ID != w.chosenShell {
				w.palette.Items = append(w.palette.Items, widget.PaletteItem{Title: "Start " + s.Title + " in New Terminals"})
				w.paletteIDs = append(w.paletteIDs, "shell.pick."+s.ID)
			}
		}
		if len(w.shellChoices) > 1 && w.chosenShell != "" {
			w.palette.Items = append(w.palette.Items, widget.PaletteItem{Title: "Start The Default Shell in New Terminals"})
			w.paletteIDs = append(w.paletteIDs, "shell.pick.")
		}
	}
	// And each profile on a saved server, by its name and the server's.
	for _, h := range saved {
		for _, p := range w.profilesOn(machines.ID(h.ID)) {
			where := h.Name
			if p.ID == w.serverShells[h.ID] {
				where += " · default"
			}
			id := shellfind.CommandID(p.ID)
			w.palette.Items = append(w.palette.Items, widget.PaletteItem{Title: p.Name, Detail: where, Icon: icon.SquareTerminal, Hint: hint(id),
				Also: []string{"new " + p.Name, "new terminal", "terminal", "shell", h.Name}})
			w.paletteIDs = append(w.paletteIDs, id)
		}
	}
	for i, it := range w.savedCommandItems() {
		id := "conn.saved." + strconv.Itoa(i+1)
		w.palette.Items = append(w.palette.Items, it)
		w.paletteIDs = append(w.paletteIDs, id)
		w.palettePicks[id] = app.RunSavedCommand{Saved: w.savedCommands[i]}
	}
	for _, name := range w.fonts {
		id := app.FontCommandID(name)
		w.palette.Items = append(w.palette.Items, widget.PaletteItem{Title: "Font: " + name, Hint: hint(id)})
		w.paletteIDs = append(w.paletteIDs, id)
	}
	for i, it := range w.savedTunnelItems() {
		id := "conn.savedtunnel." + strconv.Itoa(i+1)
		w.palette.Items = append(w.palette.Items, it)
		w.paletteIDs = append(w.paletteIDs, id)
		w.palettePicks[id] = app.OpenSavedTunnel{Saved: w.savedTunnels[i]}
	}
}

// runItem carries out a command on one thing of many, by kakel's
// name for it: a saved server, a machine, a folder saved on one, a
// shell, a saved command or tunnel. It reports false for any other id.
func (w *Window) runItem(id string, u *gunim.UI) bool {
	if w.runJoined(id, u) {
		return true
	}
	savedNamed := func(cmd string) (remote.Host, bool) {
		for _, h := range w.saved {
			if remote.CommandName(h.Name) == cmd {
				return h, true
			}
		}
		return remote.Host{}, false
	}
	machineNamed := func(cmd string) (machines.ID, bool) {
		for _, m := range append(w.machines(), w.accounts...) {
			if w.cmdName(m) == cmd {
				return m, true
			}
		}
		if h, ok := savedNamed(cmd); ok {
			return machines.ID(h.ID), true
		}
		return "", false
	}
	nth := func(at string) (int, bool) {
		n, err := strconv.Atoi(at)
		return n - 1, err == nil && n > 0
	}
	switch {
	case strings.HasPrefix(id, "server.open."):
		if h, ok := savedNamed(strings.TrimPrefix(id, "server.open.")); ok {
			u.Send(w, app.ConnectTo{Server: machines.ID(h.ID)})
		}
	case strings.HasPrefix(id, "server.edit."):
		if h, ok := savedNamed(strings.TrimPrefix(id, "server.edit.")); ok {
			u.Send(w, app.ShowMachine{Machine: machines.ID(h.ID)})
		}
	case strings.HasPrefix(id, "server.remove."):
		if h, ok := savedNamed(strings.TrimPrefix(id, "server.remove.")); ok {
			w.confirmRemove(machines.ID(h.ID), u)
		}
	case strings.HasPrefix(id, "conn.log."):
		if m, ok := machineNamed(strings.TrimPrefix(id, "conn.log.")); ok {
			u.Send(w, app.ShowMachine{Machine: m, Row: app.MachineRowLog})
		}
	case strings.HasPrefix(id, "conn.login."):
		if m, ok := machineNamed(strings.TrimPrefix(id, "conn.login.")); ok {
			u.Send(w, app.OpenOn{Machine: m, Login: true})
		}
	case strings.HasPrefix(id, "conn.terminal."):
		if m, ok := machineNamed(strings.TrimPrefix(id, "conn.terminal.")); ok {
			u.Send(w, app.OpenOn{Machine: m})
		}
	case strings.HasPrefix(id, "conn.files."):
		rest := strings.TrimPrefix(id, "conn.files.")
		if m, ok := machineNamed(rest); ok {
			u.Send(w, app.OpenFilesOn{Machine: m})
			break
		}
		// A folder offered on a machine: its number follows the
		// machine's name, whose own name may hold stops.
		cut := strings.LastIndex(rest, ".")
		if cut < 0 {
			break
		}
		m, ok := machineNamed(rest[:cut])
		i, numbered := nth(rest[cut+1:])
		if folders := w.foldersOn(m); ok && numbered && i < len(folders) {
			u.Send(w, app.OpenFilesOn{Machine: m, Path: folders[i].Path})
		}
	case strings.HasPrefix(id, shellfind.CommandPrefix):
		if i := slices.Index(w.shellIDs(), id); i >= 0 {
			u.Send(w, app.OpenShellNamed{ID: w.shellChoices[i].ID})
			break
		}
		// Not one of this computer's: a profile on a saved server.
		for _, h := range w.saved {
			for _, p := range w.profilesOn(machines.ID(h.ID)) {
				if shellfind.CommandID(p.ID) == id {
					u.Send(w, app.OpenShellNamed{ID: p.ID})
				}
			}
		}
	case strings.HasPrefix(id, "shell.pick."):
		u.Send(w, app.PickShell{ID: strings.TrimPrefix(id, "shell.pick.")})
	case strings.HasPrefix(id, "conn.saved."):
		if i, ok := nth(strings.TrimPrefix(id, "conn.saved.")); ok && i < len(w.savedCommands) {
			u.Send(w, app.RunSavedCommand{Saved: w.savedCommands[i]})
		}
	case strings.HasPrefix(id, "font.use."):
		for _, name := range w.fonts {
			if app.FontCommandID(name) == id {
				u.Send(w, app.PickFont{Name: name})
			}
		}
	case strings.HasPrefix(id, "conn.savedtunnel."):
		if i, ok := nth(strings.TrimPrefix(id, "conn.savedtunnel.")); ok && i < len(w.savedTunnels) {
			u.Send(w, app.OpenSavedTunnel{Saved: w.savedTunnels[i]})
		}
	case strings.HasPrefix(id, keptOpenPrefix):
		for _, k := range w.keptWindows {
			if keptOpenPrefix+k.Key() == id {
				u.Send(w, app.OpenKeptWindow{Machine: k.Machine, Name: k.Name})
				break
			}
		}
	case strings.HasPrefix(id, layoutOpenPrefix):
		u.Send(w, app.OpenLayout{ID: strings.TrimPrefix(id, layoutOpenPrefix)})
	case strings.HasPrefix(id, agentAddPrefix):
		// The terminal the lines were made for, not one that came to
		// the front while the palette was open.
		u.Send(w, app.SharePane{Share: strings.TrimPrefix(id, agentAddPrefix), Pane: w.agentAddPane})
	default:
		return false
	}
	return true
}

// shellIDs are kakel's names for the commands that open a terminal
// with each of the shells here, in the order of shellChoices.
func (w *Window) shellIDs() []string {
	list := make([]shellfind.Shell, len(w.shellChoices))
	for i, s := range w.shellChoices {
		list[i] = shellfind.Shell{ID: s.ID}
	}
	return shellfind.CommandIDs(list)
}

// savingClashes says what stands in the way of saving h in place of
// old: a new name something is connected as, a kakel saved twice, a
// connected kakel moved.
func (w *Window) savingClashes(h remote.Host, old *remote.Host) string {
	was := ""
	if old != nil {
		was = old.ID
	}
	if h.Window {
		for _, s := range w.saved {
			if s.Window && (was == "" || s.ID != was) && s.ServeAddr() == h.ServeAddr() {
				return fmt.Sprintf("%s is already saved as the kakel at %s; a kakel has one entry in the list.", s.Name, relay.Shown(h.ServeAddr()))
			}
		}
	}
	for _, rw := range w.remoteWindows {
		if was != "" && rw.Name == machines.ID(was) && (!h.Window || rw.Addr != h.ServeAddr()) {
			return fmt.Sprintf("%s is connected at %s; disconnect it before changing where it is.", old.Name, relay.Shown(rw.Addr))
		}
	}
	return ""
}

// confirmRemove asks before forgetting the saved server with ID id.
func (w *Window) confirmRemove(id machines.ID, u *gunim.UI) {
	d := widget.NewDialog("Remove " + w.nameOf(id) + "?")
	if said := w.removeSays(id); said != "" {
		d.Body = widget.NewLabel(said)
	}
	d.SetButtons("Remove", "Cancel")
	d.Danger = true
	d.OnAccept = widget.Sends(app.RemoveServer{ID: id})
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// filesKeyOf is the name a pane's files are kept under, as the program
// names it.
func (w *Window) filesKeyOf(id string) machines.ID {
	for _, p := range w.panes {
		if p.ID == id {
			if p.On != "" {
				return machines.FarID(p.Machine, p.On)
			}
			return p.Machine
		}
	}
	return ""
}

// foldersOn are the folders offered for a machine: its favourites, the
// ones a window saved for a machine beyond it, and on this computer
// each WSL distribution's, which Windows serves on a share of its own.
func (w *Window) foldersOn(m machines.ID) []app.Favourite {
	var out []app.Favourite
	for _, f := range w.favourites {
		if f.Machine == m {
			out = append(out, f)
		}
	}
	if window, key, far := m.Far(); far {
		// Beyond a window: the ones it saved for the machine.
		for _, rw := range w.remoteWindows {
			if rw.Name == window {
				for _, path := range rw.Folders[key] {
					out = append(out, app.Favourite{Machine: m, Path: path})
				}
			}
		}
		return out
	}
	if m == "" {
		for _, s := range w.shellChoices {
			if s.Folder != "" {
				out = append(out, app.Favourite{Path: s.Folder})
			}
		}
	}
	return out
}

// removeSays is what removing a server closes, and that a shared one
// goes from every kakel in the network; nothing when neither is so.
func (w *Window) removeSays(name machines.ID) string {
	said := w.removeCloses(name)
	if remote.IsShared(string(name)) {
		network := w.netName
		if network == "" {
			network = "your network"
		}
		said = strings.TrimSpace(said + " It is shared, so it goes from every kakel in " + network + ".")
	}
	return said
}

// removeCloses is what removing a server closes, and nothing when it
// closes nothing.
func (w *Window) removeCloses(name machines.ID) string {
	called := w.nameOf(name)
	switch {
	case slices.ContainsFunc(w.remoteWindows, func(rw app.RemoteWindow) bool { return rw.Name == name }):
		return called + " is connected. Removing it closes the connection and its panes."
	case slices.Contains(w.connected, name):
		said := called + " is connected. Removing it closes the connection"
		panes := 0
		for _, p := range w.panes {
			if p.Machine == name {
				panes++
			}
		}
		if panes > 0 {
			said += " and everything through it: " + words.Count(panes, "pane")
		}
		return said + "."
	case slices.Contains(w.dropped, name):
		left := 0
		for _, p := range w.panes {
			if p.Machine == name && p.Kind != app.KindLog {
				left++
			}
		}
		said := "Its connection was lost."
		if slices.Contains(w.dialing, name) {
			said += " Removing it cancels the reconnect in progress"
			if left > 0 {
				said += " and closes its " + words.Count(left, "ended pane")
			}
			return said + "."
		}
		if left > 0 {
			return said + " Removing it closes its " + words.Count(left, "ended pane") + "."
		}
	case slices.Contains(w.dialing, name):
		return "Removing it cancels the connection in progress."
	}
	return ""
}

// rename asks for a new name for the pane with the keyboard.
func (w *Window) rename(u *gunim.UI) {
	id := w.focused
	current := ""
	for _, p := range w.panes {
		if p.ID == id {
			current = p.Title
		}
	}
	if id == "" {
		return
	}
	name := widget.NewTextField()
	name.SetText(current, nil)
	name.Placeholder = "The shell's own title"
	d := widget.NewDialog("Rename the pane")
	d.Body = widget.NewForm().Add("Name", name)
	d.SetButtons("Rename", "Cancel")
	d.OnAccept = func(u *gunim.UI) gunim.Intent { return app.RenamePane{Pane: id, Title: name.Text()} }
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// nameOf is what machine id is called, as the program says: a saved
// server's name, a quick connection's address, "this computer" for "".
func (w *Window) nameOf(id machines.ID) string { return nameIn(w.machineList, id) }

// nameIn is what list calls machine id.
func nameIn(list []machines.Info, id machines.ID) string {
	if win, _, far := id.Far(); far {
		return farNameIn(list, id) + " through " + nameIn(list, win)
	}
	if id == "" {
		return "this computer"
	}
	for _, m := range list {
		if m.ID == id {
			return m.Name
		}
	}
	return string(id)
}

// farHostName is what a window calls the machine beyond it that key,
// window and the window's own key for it joined by farSep, names.
func (w *Window) farHostName(key machines.ID) string { return farNameIn(w.machineList, key) }

// farNameIn is farHostName, from list.
func farNameIn(list []machines.Info, key machines.ID) string {
	for _, m := range list {
		if m.ID == key {
			return m.Name
		}
	}
	_, host, _ := key.Far()
	return host
}

// quick reports whether machine id is a quick connection.
func (w *Window) quick(id machines.ID) bool {
	return slices.ContainsFunc(w.machineList, func(m machines.Info) bool { return m.ID == id && m.Quick })
}

// named is nameOf for the sidebar: a machine's name, and whether it is
// a quick connection.
func (w *Window) named(id machines.ID) (string, bool) {
	if _, _, far := id.Far(); far {
		// Under its window's heading: its own name alone.
		return w.farHostName(id), false
	}
	return w.nameOf(id), w.quick(id)
}

// cmdName is what a machine is called in a command's ID, as a
// shortcuts file names it: by its name, not its ID.
func (w *Window) cmdName(id machines.ID) string {
	if id == "" {
		return remote.CommandName("")
	}
	return remote.CommandName(w.nameOf(id))
}

// paneInSidebar is the pane after the focused one in the sidebar, or
// the one before with back, going round.
func (w *Window) paneInSidebar(back bool) string {
	n := len(w.sideOrder)
	if n == 0 {
		return ""
	}
	i := slices.Index(w.sideOrder, w.focused)
	switch {
	case i < 0:
		return w.sideOrder[0]
	case back:
		return w.sideOrder[(i+n-1)%n]
	}
	return w.sideOrder[(i+1)%n]
}

// openSwitcher shows every pane, shrunk into a grid over the window.
func (w *Window) openSwitcher(u *gunim.UI) {
	if w.sw != nil || len(w.panes) == 0 {
		return
	}
	sw := newSwitcher(w, w.overWins, w.allPanes, w.focused, u)
	if len(sw.tiles) == 0 {
		return
	}
	w.sw = sw
	u.Send(w, app.OverviewShown{On: true})
	u.Insert(w, w.sw)
	u.Focus(w.sw)
	w.sw.light(w.sw.hot, u)
}

// closeSwitcher lets the switcher go. With back, the keyboard goes back
// to the pane that had it; otherwise to the pane picked, once the
// program has put it on stage.
func (w *Window) closeSwitcher(back bool, u *gunim.UI) {
	if w.sw == nil {
		return
	}
	u.Remove(w.sw)
	w.sw = nil
	u.Send(w, app.OverviewShown{})
	if n := w.focusNode(w.focused, u); n != nil && back {
		u.Focus(n)
		return
	}
	w.focused = ""
}

// ctrlHeld tells every terminal that Ctrl went down or came up; the one
// under the pointer lights or unlights its link.
func (w *Window) ctrlHeld(k input.Key, mods input.Mods, down bool, u *gunim.UI) {
	for _, t := range w.terms {
		t.CtrlHeld(k, mods, down, u)
	}
}

// CatchKey implements [gunim.KeyCatcher]: the window's shortcuts while
// nothing has the keyboard, as after a click on room that takes none.
// The keys then go to gunim's root, above the window, and would reach no
// shortcut. With anything focused, Handle has heard them already.
// Letting go of Ctrl ends a walk here too: one that reached a pane with
// nothing to take the keyboard, as Settings is, left its list up.
func (w *Window) CatchKey(e input.Event, u *gunim.UI) bool {
	if u.Focused() != nil {
		return false
	}
	if r, ok := e.(input.KeyRelease); ok && w.walk != nil && walkKey(r) {
		w.endWalk(u)
		return true
	}
	return w.shortcut(e, u)
}

// Handle implements [gunim.Handler]: the window's shortcuts, which the
// focused pane passes on.
func (w *Window) Handle(e input.Event, u *gunim.UI) bool {
	if s, ok := e.(input.Scroll); ok && s.Mods&input.ModControl != 0 {
		w.zoom(s, u)
		return true
	}
	if w.dragOverDock(e, u) {
		return true
	}
	if d, ok := e.(input.Drop); ok && len(d.Paths) > 0 {
		// Dropped somewhere that is no terminal: the sidebar, a pane
		// that is no terminal, the menu bar. The focused pane is what the user is
		// working in, and is where the files are wanted.
		u.Send(w, app.DropFiles{Paths: d.Paths})
		return true
	}
	// Ctrl lights the link under the pointer in whichever pane it is
	// over, whatever has the keyboard.
	switch k := e.(type) {
	case input.WindowFocusGained:
		w.setAway(false, u)
		w.tellAsksSeen(u)
		if w.behind {
			u.Send(w, app.WindowFocused{})
		}
	case input.WindowFocusLost:
		w.setAway(true, u)
		// Another program took the keyboard, as a screenshot tool does,
		// and no release of Ctrl will come: the walk ends where it is,
		// and no link stays lit.
		w.endWalk(u)
		w.ctrlHeld(input.KeyLeftControl, 0, false, u)
		return false
	case input.KeyPress:
		w.ctrlHeld(k.Key, k.Mods, true, u)
	case input.KeyRelease:
		w.ctrlHeld(k.Key, k.Mods, false, u)
	}
	if r, ok := e.(input.KeyRelease); ok {
		if w.walk != nil && walkKey(r) {
			w.endWalk(u)
			return true
		}
		return false
	}
	return w.shortcut(e, u)
}

// shortcut runs the window's command e is the shortcut for, and reports
// whether there was one.
func (w *Window) shortcut(e input.Event, u *gunim.UI) bool {
	k, ok := e.(input.KeyPress)
	if !ok {
		return false
	}
	ev, ok := winkeys.Event(k)
	if !ok {
		return false
	}
	id, ok := w.keys.Lookup(ui.ChordOf(ev))
	if !ok {
		return w.refreshKey(k, u)
	}
	w.keyMods = k.Mods
	defer func() { w.keyMods = 0 }()
	return w.run(id, u)
}

// refreshKey lists the folder of the file manager in front again for
// F5 or Ctrl+R, which reached the window: the keyboard is elsewhere, as
// on the sidebar or on nothing, after a click on a tab.
func (w *Window) refreshKey(k input.KeyPress, u *gunim.UI) bool {
	if _, ok := w.fmHosts[w.focused]; !ok {
		return false
	}
	if k.Key != input.KeyF5 && (k.Key != input.KeyR || k.Mods != input.ModControl) {
		return false
	}
	w.runPane(filemanager.CmdRefresh, u)
	return true
}

// sameMap reports whether a and b are one map, not two alike.
func sameMap[K comparable, V any](a, b map[K]V) bool {
	return reflect.ValueOf(a).UnsafePointer() == reflect.ValueOf(b).UnsafePointer()
}

// Update shows st.
func (w *Window) Update(st app.State, u *gunim.UI) {
	// The keyboard may have gone before the view came, as a server's window never has it
	if away := u.KeyboardAway(); away != w.away {
		w.setAway(away, u)
	}
	w.panes = st.Panes
	w.overWins, w.allPanes = overviewOf(st)
	if st.Overviewing && !w.overviewing {
		// Shared at once, not a while after.
		w.sharedAt = time.Time{}
	}
	w.overviewing, w.overviewAlone = st.Overviewing, st.OverviewAlone
	w.machineList = st.Machines
	w.winID, w.behind = st.Window, st.Behind
	if st.Theme != w.themeNow {
		if c, ok := w.contents[st.Theme]; ok {
			w.onStage.Use(c)
		}
	}
	w.themes, w.themeNow = st.Themes, st.Theme
	if !slices.Equal(st.Fonts, w.fonts) || st.Font != w.font {
		w.showFonts(st)
	}
	if st.FontSize != w.fontSize {
		w.fontSize = st.FontSize
		for _, t := range w.terms {
			t.Cells().Size = st.FontSize
		}
		for _, r := range w.readers {
			r.cells.Size = st.FontSize
		}
	}
	saved := make([]machines.ID, 0, len(st.Saved))
	for _, h := range st.Saved {
		saved = append(saved, machines.ID(h.ID))
	}
	all := st.AllPanes
	if all == nil {
		// Published by hand, as in a test: this window's alone.
		all = st.Panes
	}
	// The Machines pane lists the rest, not itself.
	all = slices.DeleteFunc(slices.Clone(all), func(p app.Pane) bool { return p.Kind == app.KindServers })
	w.joined = st.Joined
	// The panes of the shares joined go on the shares' cards, not under
	// this computer.
	own := slices.DeleteFunc(slices.Clone(all), func(p app.Pane) bool { return shareOfPane(p, st.Joined) != "" })
	rows := sidebarRows(own, st.Tunnels, app.Share{Panes: st.AgentPanes()}, st.Windows, saved, w.named, st.Dropped...)
	rows = withoutShareMachines(rows, st.Joined)
	rows = joinedRows(rows, all, app.Share{Panes: st.AgentPanes()}, st.Joined)
	// The kakels of the network, each with a card, connected or not, and
	// a line in the palette.
	kakelsAgain := !slices.EqualFunc(w.kakels, st.Network.Devices, func(x, y app.NetDevice) bool {
		return x.Machine == y.Machine && x.Name == y.Name && x.Role == y.Role
	})
	w.kakels, w.netRelay = st.Network.Devices, relayHostOf(firstReached(st.Network))
	if kakelsAgain {
		defer func() { w.servers(w.saved) }()
	}
	w.netAway = st.Network.Away
	w.netShares, w.netName, w.netWaits = st.Network.Shares, st.Network.Name, st.Network.ShareWaits
	w.netIn, w.netShown, w.netShowing, w.netLeft = st.Network.In, st.Network.Shown, st.Network.Showing, st.Network.Left
	rows = kakelRows(rows, st.Network.Devices)
	rows = shownRows(rows, st.Network.Shown, st.Network.Left)
	// The kakels connected to this one, under this computer.
	for i, c := range st.Serving.Clients {
		at := slices.IndexFunc(rows, func(r sideItem) bool { return r.key == "machine:" }) + 1
		for at < len(rows) && !rows[at].heading {
			at++
		}
		// By its ID, so its row takes a name that comes later in its place
		key := "client:" + cmp.Or(c.ID, c.Name+":"+strconv.Itoa(i))
		item := sideItem{key: key, text: c.Name, note: "from " + c.From, local: func(u *gunim.UI) { w.showSharing(app.SharingRowShare+settings.EverythingID, u) },
			closes: app.DisconnectClient{ID: c.ID, Name: c.Name, From: c.From}}
		rows = slices.Insert(rows, at, item)
		// Under it, a row for each tunnel it holds through this window.
		for j, t := range st.Serving.Tunnels {
			if t.ClientID != c.ID || t.Client != c.Name || t.From != c.From {
				continue
			}
			at++
			rows = slices.Insert(rows, at, sideItem{key: key + ":tunnel:" + strconv.Itoa(j), text: t.Label, note: "for " + c.Name + ", on " + t.On,
				local: func(u *gunim.UI) { w.showSharing(app.SharingRowShare+settings.EverythingID, u) }})
		}
	}
	rows = w.shareGuestRows(rows, st)
	rows = w.markRows(rows, st)
	rows = windowGroups(rows, st, w.nameOf)
	rows = windowNotes(rows, st.AllPanes, st.Window)
	w.rows = rows
	w.sideOrder = w.sideOrder[:0]
	for _, r := range rows {
		// This window's own: a tunnel's row may name a pane in another.
		if r.pane != "" && !r.heading && slices.ContainsFunc(st.Panes, func(p app.Pane) bool { return p.ID == r.pane }) {
			w.sideOrder = append(w.sideOrder, r.pane)
		}
	}
	// The pane last worked in, in whichever window; this window's own
	// when nothing says.
	switch {
	case st.Working != "":
		w.lastWorked = st.Working
	case slices.ContainsFunc(st.Panes, func(p app.Pane) bool { return p.ID == st.Focus && p.Kind != app.KindServers }):
		w.lastWorked = st.Focus
	case !slices.ContainsFunc(all, func(p app.Pane) bool { return p.ID == w.lastWorked }):
		w.lastWorked = ""
	}
	w.setSavedTunnels(st.SavedTunnels)
	w.agents = st.Agents
	w.termProgram = st.TermProgram
	w.launcherKey = st.LauncherKey
	w.update = st.Update
	w.sounds, w.rings, w.systemTitleBar = st.Sounds, st.Rings, st.SystemTitleBar
	w.secretsExist = st.Secrets.Exists
	w.shortcutsProblem = st.ShortcutsProblem
	w.launcherProblem, w.launcherTries = st.LauncherProblem, st.LauncherTries
	if st.ShortcutsRead != w.shortcutsRead {
		w.shortcutsRead = st.ShortcutsRead
		if w.applyShortcuts(st.Shortcuts, u) && st.ShortcutsAgain {
			// Said only now: a file naming a command there is none of
			// is refused here, and "reloaded" would be untrue.
			w.toast(widget.Toast{Title: "Shortcuts reloaded"}, u)
		}
	}
	if st.Looks != nil {
		w.looks = map[string]look.Themed{}
		for _, t := range st.Looks {
			w.looks[t.Name] = t
		}
	}
	if w.themeEditor != nil {
		w.themeEditor.follow(w.looks[st.Theme], u)
		if !slices.ContainsFunc(st.Panes, func(p app.Pane) bool { return p.Kind == app.KindThemeEditor }) {
			w.themeEditor.drop(u)
		}
	}
	if st.Contents != nil && !sameMap(st.Contents, w.contents) {
		// Themes read again. Each update carries them from then on, and
		// wearing the same theme again would only cost a pass over it.
		w.contents = st.Contents
		if c, ok := w.contents[st.Theme]; ok {
			w.onStage.Use(c)
		}
	}
	renamed := len(st.Windows) != len(w.remoteWindows)
	for i := 0; !renamed && i < len(st.Windows); i++ {
		renamed = st.Windows[i].Name != w.remoteWindows[i].Name
	}
	w.remoteWindows = st.Windows
	w.dialing = st.Dialing
	w.dropped = st.Dropped
	w.keyFiles = st.KeyFiles
	if renamed || !slices.Equal(st.Connected, w.connected) || !slices.Equal(st.KeptWindows, w.keptWindows) {
		w.connected, w.keptWindows = st.Connected, st.KeptWindows
		w.servers(w.saved)
	}
	w.setSavedCommands(st.SavedCommands)
	w.saveWindow, w.saveFrom = st.SaveWindow, st.SaveFrom
	w.setLayouts(st.Layouts, u)
	if !slices.Equal(st.Shells, w.shellChoices) || st.ChosenShell != w.chosenShell || st.DefaultShell != w.defaultShell ||
		!slices.Equal(st.Favourites, w.favourites) {
		w.shellChoices, w.chosenShell, w.favourites = st.Shells, st.ChosenShell, st.Favourites
		w.defaultShell = st.DefaultShell
		w.servers(w.saved)
	}
	if !reflect.DeepEqual(st.Profiles, w.profiles) || !maps.Equal(st.ServerShells, w.serverShells) || !reflect.DeepEqual(st.Found, w.found) ||
		!slices.Equal(st.FoundShells, w.foundShells) || !slices.Equal(st.Drives, w.drives) || !reflect.DeepEqual(st.ProfileOrder, w.profileOrder) || !reflect.DeepEqual(st.Defaults, w.defaults) {
		w.profiles, w.serverShells, w.found, w.foundShells, w.drives = st.Profiles, st.ServerShells, st.Found, st.FoundShells, st.Drives
		w.profileOrder, w.defaults = st.ProfileOrder, st.Defaults
		w.servers(w.saved)
	}
	w.tunnels, w.fileJobs, w.noDisconnectAsk = st.Tunnels, st.Jobs, st.NoDisconnectAsk
	// A log read in a pane of its own is read.
	for _, p := range st.Panes {
		if p.ID == st.Focus && p.Kind == app.KindLog && st.Logs[p.Machine] != nil {
			w.sawLog(p.Machine, st.Logs[p.Machine].End())
		}
	}
	// A new terminal and Files are named for what they open, which
	// follows the pane in front.
	if st.HereMachine != w.hereMachine || st.HereShell != w.hereShell {
		w.hereMachine, w.hereShell = st.HereMachine, st.HereShell
		w.buildBar(true)
	}
	// The palette's machines go in the order they were last used.
	if !slices.Equal(st.MachinesUsed, w.machinesUsed) {
		w.machinesUsed = st.MachinesUsed
		w.servers(w.saved)
	}
	w.echoFor(st, u)
	if st.Bells > w.bells {
		// The window the bell rang in asks for attention where it lacks
		// the keyboard. With it, Windows would only flicker its frame.
		w.bells = st.Bells
		if w.away {
			u.RequestAttention()
		}
	}
	w.pasteCheck = st.PasteCheck
	w.shared, w.sharing = windowShared(st, w.winID), st.Sharing
	w.serving = st.Serving
	if !slices.Equal(st.Accounts, w.accounts) {
		w.accounts = st.Accounts
		w.servers(w.saved)
	}
	w.showAsk(st.Asks, u)
	// Every field: Edit This Server fills its form from these.
	if !reflect.DeepEqual(st.Saved, w.saved) {
		w.servers(st.Saved)
	}

	w.placeFilePanes(st, u)
	// Before the layout, so a waiting pane made now says it at once.
	w.waits = st.Waits
	w.guestIn = map[string]string{}
	for _, p := range st.Panes {
		w.guestIn[p.ID] = guestsIn(st, p.ID)
	}
	w.showLayout(st, u)
	// After the layout, which says which panes are on stage.
	w.tellAsksSeen(u)
	// After the panes are built, so one made now shows the state too.
	if w.settings != nil && u.Presence(w.settings) != gunim.Exiting {
		w.settings.show(st, u)
	}
	if sp := w.sharePane; sp != nil {
		switch {
		case !slices.ContainsFunc(st.Panes, func(p app.Pane) bool { return p.ID == sp.id }):
			w.sharePane = nil
		case u.Presence(sp) != gunim.Exiting:
			sp.show(st, u)
		}
	}
	for id, mp := range w.machinePanes {
		if !slices.ContainsFunc(st.Panes, func(p app.Pane) bool { return p.ID == id }) {
			delete(w.machinePanes, id)
			continue
		}
		// Off stage it is out of the tree, where its rows cannot be
		// added to; it catches up as it comes back.
		if u.Presence(mp) == gunim.Exiting {
			continue
		}
		mp.show(st, u)
	}
	open := map[string]bool{}
	for _, p := range st.Panes {
		open[p.ID] = true
	}
	for id, r := range w.readers {
		if !open[id] {
			delete(w.readers, id)
			continue
		}
		r.show(st.Readers[id], u)
	}
	for id, v := range w.waitViews {
		if !open[id] {
			delete(w.waitViews, id)
			continue
		}
		v.show(st.Waits[id], u)
	}
	for id, c := range w.choosers {
		if !open[id] {
			delete(w.choosers, id)
			continue
		}
		// What it offers follows the panes, the shells and the machines.
		c.refresh(u)
	}
	// Panes off stage are out of the tree, where nothing can be added
	// to them; each catches up as it comes back.
	if w.jobs != nil && u.Presence(w.jobs) != gunim.Exiting {
		w.jobs.show(st.Jobs, u)
	}
	if w.copies != nil && u.Presence(w.copies) != gunim.Exiting {
		w.copies.show(st.SavedCopies, u)
	}
	if w.layoutsView != nil && u.Presence(w.layoutsView) != gunim.Exiting {
		w.layoutsView.show(st.Layouts, u)
	}
	if w.shortcuts != nil && u.Presence(w.shortcuts) != gunim.Exiting {
		w.shortcuts.show(w, u)
	}
	if w.secrets != nil && u.Presence(w.secrets) != gunim.Exiting {
		w.secrets.show(st.Secrets, u)
	}
	w.listShown = slices.ContainsFunc(w.dock.Shown(), func(id string) bool { return w.kindOf(id) == app.KindServers }) &&
		u.Presence(w.cards.grid) != gunim.Exiting
	w.folders, w.folderRefused = st.MachineFolders, st.FolderRefused
	w.showServers(st, u)
	w.offerFolderUndos(u)
	w.vault = st.Secrets
	w.showSecretEdits(st.Secrets, u)
	w.keyFormAnswered(st.Secrets.KeyForm, u)
	w.useWhenOpen(u)
	w.noteFocus(st.Focus)
	if w.walk != nil {
		// Once the stage has laid the pane reached out, the ring goes to
		// it.
		focus, split := st.Focus, w.inSplit()
		u.After(0, func(u *gunim.UI) { w.markWalk(focus, split, u) })
	}
	shared := map[string]bool{}
	for _, sp := range st.AgentPanes() {
		shared[sp.Pane] = true
	}
	for _, p := range st.Panes {
		if t, ok := w.terms[p.ID]; ok {
			t.agent = shared[p.ID] && !p.Ended
			t.marks = st.Marks
			t.SetChip(chipWords(p), u)
		}
	}
	w.showGuests(st, u)
	w.glow(u)
	w.keepDrawings(st, u)
	if st.AllPanes != nil {
		forgetShared(func(id string) bool {
			return slices.ContainsFunc(st.AllPanes, func(p app.Pane) bool { return p.ID == id })
		})
	}
	w.showTitle(st, u)
	if id := w.afterUnlock; id != "" && st.Secrets.Open {
		w.run(id, u)
	}
	if w.kindOf(st.Focus) == app.KindTerminal {
		w.lastTerm = st.Focus
	}
	for id, p := range w.tunnelPanes {
		if !open[id] {
			delete(w.tunnelPanes, id)
			continue
		}
		if u.Presence(p) == gunim.Exiting {
			continue
		}
		var t app.Tunnel
		ok := false
		for _, pane := range st.Panes {
			if pane.ID == id {
				i := slices.IndexFunc(st.Tunnels, func(t app.Tunnel) bool { return t.ID == pane.Tunnel })
				if ok = i >= 0; ok {
					t = st.Tunnels[i]
				}
			}
		}
		p.bar.show(t, ok, u)
	}
	for id, t := range w.terms {
		if w.shells.Get(id) == nil || !open[id] {
			// Ended, or moved to another window, which draws it from
			// now on.
			delete(w.terms, id)
			delete(w.termPads, id)
			continue
		}
		t.Sync()
		t.LookAgain(u)
		if id == st.Focus {
			t.Blink(u)
		}
	}
	if w.dialog != nil && u.Presence(w.dialog) == gunim.Exiting {
		w.dialog = nil
	}
	// The pane with the keyboard gets it when it changes, and back when
	// nothing has it, as when the split it sat in went away around it.
	if w.entering != "" && (st.Focus == w.entering || !slices.ContainsFunc(st.Panes, func(p app.Pane) bool { return p.ID == w.entering })) {
		if st.Focus == w.entering {
			w.focused = st.Focus
		}
		w.entering = ""
	}
	// A state still on its way, from before a tab was picked here, may
	// name a pane the dock no longer shows: the next one names the right
	// one.
	if w.palette.IsOpen() && w.entering == "" && w.sw == nil && w.dialog == nil && (st.Focus != w.focused || w.afterPalette != "") && (st.Focus == "" || slices.Contains(w.dock.Shown(), st.Focus)) {
		// Typed in now, as a pane that finished starting comes to the
		// front: it gets the keyboard as the palette closes, not from
		// under the palette.
		w.afterPalette = st.Focus
	} else if w.entering == "" && w.sw == nil && w.dialog == nil && (st.Focus != w.focused || u.Focused() == nil) && (st.Focus == "" || slices.Contains(w.dock.Shown(), st.Focus)) {
		w.afterPalette = ""
		w.focused = st.Focus
		n := w.focusNode(st.Focus, u)
		if b := w.beforeDialog; b != nil {
			w.beforeDialog = nil
			// Back to what had the keyboard before a dialog, in the
			// same pane, where it is still drawn.
			if _, drawn := u.Bounds(b); drawn && w.beforeDialogIn == st.Focus && st.Focus != "" {
				n = b
			}
		}
		if n != nil {
			u.Focus(n)
		}
	}

	w.status.set(st.Status, u)
	w.lastChips = st
	w.showTypeAll(u)
	w.showChips(st)
	w.showViews(st, u)
	for _, n := range st.Notices {
		if n.ID <= w.shown {
			continue
		}
		w.shown = n.ID
		if n.Close {
			w.toasts.Close(n.Key, u)
			continue
		}
		if n.Clipboard != "" {
			u.SetClipboard(n.Clipboard)
			if n.Forget {
				copied := n.Clipboard
				w.secretCopies++
				mine := w.secretCopies
				u.After(app.ClipboardHolds*time.Second, func(u *gunim.UI) {
					// Only the secret goes; what was copied since stays,
					// and a copy of it made since has its own time.
					if u.Clipboard() == copied && w.secretCopies == mine {
						u.SetClipboard("")
					}
				})
			}
		}
		// Logged already, as the program posted it.
		t := widget.Toast{Title: n.Title, Body: n.Body, Kind: toastKinds[n.Kind], Icon: askIcons[n.Icon], Key: n.Key}
		for _, b := range n.Buttons {
			t.Buttons = append(t.Buttons, widget.ToastButton{Label: b.Label, OnClick: func(bool, *gunim.UI) gunim.Intent { return b.On }})
		}
		if len(n.Buttons) == 0 {
			// A notice that asks shows its buttons alone.
			t.Action, t.OnClick = n.Action, widget.Sends(n.On)
		}
		w.toasts.Show(t, u)
	}
	// The menus take the pane in front's lines, and tick a switch while
	// it is on, such as the sidebar while it shows.
	w.layoutMenus(u)
	for m := range w.layout {
		if len(w.layout[m].items) == 0 {
			continue
		}
		for i, it := range w.layout[m].items {
			if it.pane != "" {
				w.menus[m].Items[i].Checked = it.on
				w.menus[m].Items[i].Disabled = false
				continue
			}
			if on, isSwitch := w.switchOn(it.id, st, u); isSwitch {
				w.menus[m].Items[i].Checked = on
			}
			w.menus[m].Items[i].Disabled = !it.caption && !w.applies(it.id)
		}
	}
	for i, id := range w.paletteIDs {
		if on, isSwitch := w.switchOn(id, st, u); isSwitch && i < len(w.palette.Items) {
			w.palette.Items[i].Checked = on
		}
	}
	// All Panes, open, shows the panes where they are now.
	if w.sw != nil {
		w.sw.sync(w.overWins, w.allPanes, u)
	}
	u.Invalidate()
}

// applies reports whether command id can act on the pane in front now,
// for the menus to grey out the lines that cannot.
func (w *Window) applies(id string) bool {
	switch id {
	case "conn.disconnect":
		return w.machineOf(w.focused) != ""
	case "server.editThis", "server.forget":
		m := w.machineOf(w.focused)
		if id == "server.editThis" && m == "" {
			return true
		}
		return m != "" && slices.ContainsFunc(w.saved, func(h remote.Host) bool { return machines.ID(h.ID) == m })
	case "pane.scrollback":
		k := w.kindOf(w.focused)
		return w.focused != "" && (k == app.KindTerminal || k == app.KindLog)
	case "edit.copy", "edit.paste", "edit.selectAll":
		_, term := w.terms[w.focused]
		_, files := w.fmHosts[w.focused]
		return term || files
	case "edit.cut":
		_, files := w.fmHosts[w.focused]
		return files
	case "view.scrollUp", "view.scrollDown":
		_, term := w.terms[w.focused]
		rd, reader := w.readers[w.focused]
		return term || reader && rd.r != nil
	case "pane.close", "pane.rename":
		return w.focused != ""
	case "share.stop":
		return w.shared
	case "sshkey.forget":
		return len(w.keyFiles) > 0
	case "tab.next", "tab.previous", "tab.moveLeft", "tab.moveRight", "tab.newWindow":
		// A window's only tab has nowhere to go; it is its window.
		if id == "tab.newWindow" {
			return len(w.panes) > 1
		}
		return w.groupTabs() > 1
	case "pane.maximize":
		return w.inSplit() || w.dock.Maxed() != ""
	case "tab.close":
		return w.focused != ""
	case "app.install":
		return w.update.Installable && !w.update.Installed
	case "app.autostart":
		return w.update.Installed
	case "app.folders":
		return w.update.Installed && w.update.FoldersHere
	}
	return true
}

// tickSwitch ticks the menus' and the palette's rows for the switch id
// at once, for a switch the window turns itself, which no new state
// follows.
func (w *Window) tickSwitch(id string, on bool) {
	for m := range w.layout {
		for i, it := range w.layout[m].items {
			if it.id == id {
				w.menus[m].Items[i].Checked = on
			}
		}
	}
	for i, pid := range w.paletteIDs {
		if pid == id && i < len(w.palette.Items) {
			w.palette.Items[i].Checked = on
		}
	}
}

// switchOn reports whether the command id switches something, and
// whether that is on now.
func (w *Window) switchOn(id string, st app.State, u *gunim.UI) (on, isSwitch bool) {
	switch id {
	case "pane.typeAll":
		return w.typeAll, true
	case "sidebar.toggle":
		return slices.ContainsFunc(st.AllPanes, func(p app.Pane) bool { return p.Kind == app.KindServers }), true
	case "pane.maximize":
		return w.dock.Maxed() != "", true
	case "view.fullScreen":
		return u.FullScreen(), true
	case "view.pin":
		return u.Pinned(), true
	case "app.tray":
		return st.InTray, true
	case "app.autostart":
		return st.Update.Autostart, true
	case "app.folders":
		return st.Update.Folders, true
	}
	return false, false
}

// kindOf returns the kind of pane id.
func (w *Window) kindOf(id string) string {
	for _, p := range w.panes {
		if p.ID == id {
			return p.Kind
		}
	}
	return app.KindTerminal
}

// titleOf is what the window's title and a tab call pane p, as titleIn
// says.
func (w *Window) titleOf(p app.Pane) string { return titleIn(w.machineList, p) }

// titleIn is what the window's title and a tab call pane p, with the
// machines' names in list: its title, and for files on another machine,
// which machine first, as their folder alone does not say; and for a
// terminal through another kakel window, which machine after, as the
// window's own title for it, "PowerShell 7", does not say either. The
// Machines pane lists them under their machine already, and takes the
// title alone.
func titleIn(list []machines.Info, p app.Pane) string {
	switch {
	case p.Joined != "" && p.From != "" && p.Kind == app.KindFileManager:
		// A share's folder: whose share first.
		return p.From + ": " + p.Title
	case p.Joined != "" && p.From != "":
		// A pane of a share joined: whose computer it runs on after.
		if strings.HasSuffix(p.Title, " on "+p.From) {
			return p.Title
		}
		return p.Title + " on " + p.From
	case p.Machine == "":
		return p.Title
	case p.Gone != "" && !slices.ContainsFunc(list, func(m machines.Info) bool { return m.ID == p.Machine }):
		// Its kakel was removed from the network, and from the list: the
		// tab still says where it ran.
		if strings.Contains(p.Title, p.Gone) {
			return p.Title
		}
		return p.Title + " on " + p.Gone
	case p.Kind == app.KindFileManager:
		return captionIn(list, p) + ": " + p.Title
	case p.Kind != app.KindTerminal || !slices.ContainsFunc(list, func(m machines.Info) bool { return m.ID == p.Machine && m.Window }):
		return p.Title
	}
	on := nameIn(list, p.Machine)
	if p.On != "" {
		on = farNameIn(list, machines.FarID(p.Machine, p.On))
	}
	if strings.Contains(p.Title, on) {
		// Called after it already, until the window names it.
		return p.Title
	}
	return p.Title + " on " + on
}

// captionIn is where pane p runs and its title, naming machines from
// list. A file manager pane's is where it runs alone: the file manager
// names the folder already.
func captionIn(list []machines.Info, p app.Pane) string {
	where := nameIn(list, p.Machine)
	switch {
	case p.Machine == "":
		where = "This computer"
	case p.On != "":
		where = nameIn(list, machines.FarID(p.Machine, p.On))
	}
	if p.Kind == app.KindFileManager {
		return where
	}
	return where + ": " + p.Title
}

// bareNode returns the node that shows pane id, made on first use.
func (w *Window) bareNode(id string) gunim.Node {
	switch w.kindOf(id) {
	case app.KindFileManager:
		h, ok := w.fmHosts[id]
		if !ok {
			// Placed before the stage is built; this one came since.
			h = &fmHost{w: w, id: id}
			w.fmHosts[id] = h
		}
		return h
	case app.KindServers:
		return w.serversView
	case app.KindCopies:
		if w.copies == nil {
			w.copies = newCopiesPane(w)
		}
		return w.copies
	case app.KindLayouts:
		if w.layoutsView == nil {
			w.layoutsView = newLayoutsPane(w)
		}
		return w.layoutsView
	case app.KindSecrets:
		if w.secrets == nil {
			w.secrets = newSecretsPane(w)
		}
		return w.secrets
	case app.KindSettings:
		if w.settings == nil {
			w.settings = newSettingsPane(w)
		}
		return w.settings
	case app.KindThemeEditor:
		if w.themeEditor == nil {
			w.themeEditor = newThemePane(w)
		}
		return w.themeEditor
	case app.KindJobs:
		if w.jobs == nil {
			w.jobs = newJobsPane()
			w.jobs.w = w
		}
		return w.jobs
	case app.KindSharing:
		if w.sharePane == nil || w.sharePane.id != id {
			w.sharePane = newSharingPane(w, id)
		}
		return w.sharePane
	case app.KindMachine:
		mp, ok := w.machinePanes[id]
		if !ok {
			mp = newMachinePane(w, id)
			w.machinePanes[id] = mp
		}
		return mp
	case app.KindTunnel:
		p, ok := w.tunnelPanes[id]
		if !ok {
			if w.shellGone(id) {
				return blankPane{}
			}
			p = newTunnelPane(w.term(id))
			w.tunnelPanes[id] = p
		}
		return p
	case app.KindReader:
		r, ok := w.readers[id]
		if !ok {
			r = newReader(w, id)
			w.readers[id] = r
		}
		return r
	case app.KindChooser:
		c, ok := w.choosers[id]
		if !ok {
			c = newChooser(w, id)
			w.choosers[id] = c
		}
		return c
	case app.KindWaiting:
		v, ok := w.waitViews[id]
		if !ok {
			v = newWaitView(w, id)
			w.waitViews[id] = v
		}
		return v
	}
	if w.shellGone(id) {
		return blankPane{}
	}
	t := w.term(id)
	pad, ok := w.termPads[id]
	if !ok || pad.Term != t {
		pad = &termview.Pad{Term: t}
		w.termPads[id] = pad
	}
	return pad
}

// entered takes pane id as the one in front, as the keyboard has come
// into it: a click in a list or on a button in a pane says so no other
// way, and the menus grey out what can't act on the pane in front.
//
// Not while no pane is in front, as while a dialog is open: the
// keyboard coming back to a pane as the dialog closes is gunim's, and
// the program may have put another pane in front meanwhile.
func (w *Window) entered(id string, u *gunim.UI) {
	if id != "" && w.focused != "" && id != w.focused {
		u.Send(w, app.FocusPane{Pane: id})
		// The keyboard is in it already, where it was clicked: the
		// answer must not move it to the pane's own first node.
		w.entering = id
	}
}

// paneOfKind is the pane of a kind there is one of, such as Help, or "".
func (w *Window) paneOfKind(kind string) string {
	for _, p := range w.panes {
		if p.Kind == kind {
			return p.ID
		}
	}
	return ""
}

// focusNode returns the node in pane id that takes the keyboard, or
// nil when there is none yet.
func (w *Window) focusNode(id string, u *gunim.UI) gunim.Node {
	if t, ok := w.terms[id]; ok {
		return t
	}
	if _, ok := w.fmHosts[id]; ok {
		return filemanager.FocusIn(u, app.FilePaneViews(id))
	}
	if r, ok := w.readers[id]; ok {
		return r
	}
	if c, ok := w.choosers[id]; ok {
		return c.first()
	}
	if v, ok := w.waitViews[id]; ok {
		return v.focusTarget()
	}
	if w.kindOf(id) == app.KindServers {
		return w.serversRow(u)
	}
	if w.kindOf(id) == app.KindJobs && w.jobs != nil {
		return w.jobs.clear
	}
	if w.kindOf(id) == app.KindSecrets && w.secrets != nil {
		return w.secrets.focusTarget()
	}
	if w.kindOf(id) == app.KindSettings && w.settings != nil && w.settings.onShortcuts() {
		return w.shortcuts.focusTarget()
	}
	if w.kindOf(id) == app.KindCopies && w.copies != nil {
		return w.copies.table
	}
	if w.kindOf(id) == app.KindLayouts && w.layoutsView != nil {
		return w.layoutsView.focusTarget(u)
	}
	if mp, ok := w.machinePanes[id]; ok {
		return mp.side.List()
	}
	if sp := w.sharePane; sp != nil && sp.id == id {
		return sp.side.List()
	}
	return nil
}

// shellGone reports whether pane id has no shell to show, nor a
// terminal made already. The state the window shows may be older than
// the shells: a pane closed since, as a connection's when the
// connection is given up, still names one that has gone.
func (w *Window) shellGone(id string) bool {
	_, made := w.terms[id]
	return !made && w.shells.Get(id) == nil
}

// notInPalette are commands the palette leaves out: the secrets' own
// work, which the Secrets pane holds, so finding "secret" offers what is
// done with one, and where to manage them.
var notInPalette = map[string]bool{
	"secrets.open": true, "secrets.window": true, "secrets.add": true, "secrets.addNote": true,
	"secrets.change": true, "secrets.forget": true, "secrets.export": true, "secrets.import": true,
	"secrets.addKey": true, "secrets.addPassphrase": true, "secrets.removeKey": true,
	// Chips on each machine's line: This computer's settings, and a
	// new terminal and files on the machine in front.
	"app.thisComputer": true, "conn.terminal": true, "conn.files": true,
}

// blankPane stands in for a pane that has nothing to show yet, or any
// more: it takes its room and draws nothing.
type blankPane struct{}

// Layout implements [gunim.Node].
func (blankPane) Layout(c gunim.Constraints, _ gunim.Frame, _ gunim.Children) geom.Size {
	return c.Max
}

// Paint implements [gunim.Node].
func (blankPane) Paint(*paint.Painter, gunim.Frame, geom.Size, gunim.Children) {}

func (w *Window) term(id string) *term {
	if t, ok := w.terms[id]; ok {
		return t
	}
	t := w.newTerm(id)
	if w.away {
		t.SetAway(true, nil)
	}
	if w.fontSize > 0 {
		t.Cells().Size = w.fontSize
	}
	t.Cells().Faces = w.font.Faces
	w.terms[id] = t
	return t
}

// stage holds the panes the dock shows, each where the dock says, under
// the dock's bars and dividers. A pane keeps the size it comes to rest at
// while a split slides, cut to the room it has on the way, so a terminal
// is resized once, as the slide ends.
type stage struct {
	anim.Group
	dock func() *dock.Dock
	// origin is where the stage stands in the dock's space.
	origin geom.Point
	shown  []string
	nodes  map[string]gunim.Node
	ids    map[gunim.Node]string
	// covers are the panes coming in as a tab picked came to the front.
	covers map[string]*paneCover
	// at is where each pane on stage was last laid out, and leaving are
	// the layout's waiting panes that have given their place to the pane
	// they waited for, or closed, each where it stood: drawn over what
	// came, as they fade away.
	at      map[string]geom.Rect
	leaving map[gunim.Node]geom.Rect
}

// paneCover is how much of the window's background still lies over a
// pane that came to the front, from 1 down to 0, and from the side its
// tab lies on: -1 left, 1 right, 0 neither. What came clears from that
// side first.
type paneCover struct {
	left *anim.Float
	from float32
}

func newStage(d func() *dock.Dock) *stage {
	return &stage{dock: d, nodes: map[string]gunim.Node{}, ids: map[gunim.Node]string{}, covers: map[string]*paneCover{},
		at: map[string]geom.Rect{}, leaving: map[gunim.Node]geom.Rect{}}
}

// stageIn is how what comes on stage with another tab clears: quickly,
// so a switch never waits on it.
var stageIn = anim.Tween{Duration: 150 * time.Millisecond, Ease: anim.EaseOut}

// comeIn shows pane id coming in, from the side from says. Only the
// drawing moves: the pane is in place, and the keyboard is where it goes,
// from the start.
func (s *stage) comeIn(id string, from float32) {
	c := &paneCover{left: anim.NewFloat(1), from: from}
	c.left.Animate(0, stageIn)
	s.covers[id] = c
}

// Step implements [gunim.Animator].
func (s *stage) Step(dt time.Duration) bool {
	moving := s.Group.Step(dt)
	for id, c := range s.covers {
		if c.left.Step(dt) {
			moving = true
		} else {
			delete(s.covers, id)
		}
	}
	return moving
}

// show has the stage hold panes ids, each shown by the node node gives.
// Those leaving go before the new arrive, so a pane moving keeps its
// node.
func (s *stage) show(ids []string, node func(string) gunim.Node, u *gunim.UI) {
	wanted := map[string]gunim.Node{}
	for _, id := range ids {
		wanted[id] = node(id)
	}
	for id, n := range s.nodes {
		if wanted[id] != n {
			if _, waited := n.(*waitView); waited && !s.arranged(id) {
				// Gone from the layout, not only off stage: it fades
				// where it stood, over the pane that took its place.
				if r, ok := s.at[id]; ok {
					s.leaving[n] = r
				}
			}
			delete(s.at, id)
			u.Remove(n)
			delete(s.nodes, id)
			delete(s.ids, n)
			delete(s.covers, id)
		}
	}
	for _, id := range ids {
		if n := wanted[id]; s.nodes[id] != n {
			s.nodes[id], s.ids[n] = n, id
			u.Insert(s, n)
		}
	}
	s.shown = slices.Clone(ids)
}

// arranged reports whether pane id is still in the dock's layout, off
// stage or on it.
func (s *stage) arranged(id string) bool {
	l := s.dock().Arrangement()
	return l.Node(id) != nil
}

// Layout implements [gunim.Node]: each pane on stage where the dock has
// it, at the size it comes to rest at. What left with the tab before
// takes no room: its parts that animate their own leaving, as a machine's
// cards fade, hold it in the tree until they are done, and it must not
// show while they are.
func (s *stage) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	d := s.dock()
	here := map[gunim.Node]bool{}
	for k := range kids.All {
		here[k.Node()] = true
		if r, ok := s.leaving[k.Node()]; ok && k.Presence() == gunim.Exiting {
			k.Layout(gunim.Tight(r.Size()))
			k.Place(r.Min)
			continue
		}
		id, on := s.ids[k.Node()]
		if !on || k.Presence() == gunim.Exiting {
			k.Layout(gunim.Constraints{})
			continue
		}
		r, ok := d.Rect(id)
		final, _ := d.FinalRect(id)
		if !ok {
			k.Layout(gunim.Constraints{})
			continue
		}
		k.Layout(gunim.Tight(final.Size()))
		k.Place(r.Min.Sub(s.origin))
		s.at[id] = geom.Rect{Min: r.Min.Sub(s.origin), Max: r.Min.Sub(s.origin).Add(final.Size().Point())}
	}
	// Those the engine has let go of are gone for good.
	for n := range s.leaving {
		if !here[n] {
			delete(s.leaving, n)
		}
	}
	return c.Max
}

// Paint implements [gunim.Node]. A pane draws as it is, unmoved, so a
// terminal draws its cells as it did the frame before; a pane coming in
// has the background over it, thinning, as a single shape. That is far
// cheaper on a large window than a layer the size of a pane, faded or
// moved, would be.
func (s *stage) Paint(p *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	dk := s.dock()
	for k := range kids.All {
		id, on := s.ids[k.Node()]
		if !on || k.Presence() == gunim.Exiting {
			continue
		}
		at, ok := dk.Rect(id)
		if !ok {
			continue
		}
		final, _ := dk.FinalRect(id)
		r := geom.Rect{Min: at.Min.Sub(s.origin), Max: at.Max.Sub(s.origin)}
		if d := at.Size(); math.Abs(float64(d.W-final.Size().W)) > 0.5 || math.Abs(float64(d.H-final.Size().H)) > 0.5 {
			func() {
				defer p.Layer(paint.LayerOpts{Bounds: r, Opacity: 1, Clip: true})()
				k.Paint(p)
			}()
		} else {
			k.Paint(p)
		}
		if c := s.covers[id]; c != nil {
			paintCover(p, f, r, c)
		}
	}
	for k := range kids.All {
		if _, ok := s.leaving[k.Node()]; ok && k.Presence() == gunim.Exiting {
			k.Paint(p)
		}
	}
}

// paintCover lies the window's background over r, as far as c has left.
func paintCover(p *paint.Painter, f gunim.Frame, r geom.Rect, pc *paneCover) {
	c := min(max(pc.left.Value(), 0), 1)
	if c <= 0 || r.Size().W <= 0 || r.Size().H <= 0 {
		return
	}
	bg := widget.Background.Get(f.Theme)
	at := func(c float32) color.NRGBA {
		v := bg
		v.A = uint8(float32(bg.A)*min(max(c, 0), 1) + 0.5)
		return v
	}
	if pc.from == 0 {
		p.RRect(r, 0, paint.Solid(at(c)))
		return
	}
	// The side the tab lies on clears ahead of the other.
	near, far := r.Min, geom.Pt(r.Max.X, r.Min.Y)
	if pc.from > 0 {
		near, far = far, near
	}
	p.RRect(r, 0, paint.Fill{Gradient: &paint.Gradient{From: near, To: far, Start: at(1.5*c - 0.5), End: at(1.5 * c)}})
}

// sideItem is one row of the sidebar: a machine's heading, or a pane
// or a tunnel under it. pane is the pane that lights the row while it
// has the keyboard, click what a click asks for, and note is said
// small at the end. dim marks a tunnel that has stopped.
type sideItem struct {
	key, text, note string
	pane            string
	click           gunim.Intent
	// closes is what closing the row asks the program, when it can be
	// closed from the sidebar.
	closes gunim.Intent
	// local is what a click does in the window, for a row whose click
	// asks the program nothing.
	local        func(*gunim.UI)
	heading, dim bool
	// depth sets a row a step in, as a machine a window reached is.
	depth int
	// kind picks the row's icon, live says how it is doing now, for the
	// mark in front of it, and nil gives it none; fill is how far its
	// work has got, drawn while filling; traffic is what it carries,
	// drawn as a little graph.
	kind    string
	live    func(now time.Time) meter.State
	fill    float32
	filling bool
	traffic *meter.Meter
	// shared says, for a pane's row, whether an agent works in the pane
	// and another window watches it, for the row's stripe to glow in
	// their colours, as the pane's rings do.
	shared func() (agent, watched bool)
	hues   look.Marks
	// guests says a guest of the window the pane is in sees it.
	guests bool
	// group says the row heads the rows after it on its card, as the window their tabs are in; under is the group a
	// row stands in, "" for none.
	group bool
	under string
	// rename asks for another name for the window a group's row heads, nil where it has none to give.
	rename func(*Window, *gunim.UI)
}

// shareGuestRows puts a row under this computer for each guest of a
// share who sees a pane of this window: "Guest: Bob", in this window,
// with an × that puts them out. A click opens the share's page. Rows
// grow in and shrink out as guests come and go, as every row does.
func (w *Window) shareGuestRows(rows []sideItem, st app.State) []sideItem {
	for _, sh := range st.Sharing.Shares {
		if sh.ID == settings.EverythingID {
			// Remote access's own have their rows already.
			continue
		}
		for _, g := range sh.In {
			if g.Waiting || !slices.Contains(g.Windows, st.Window) {
				continue
			}
			at := slices.IndexFunc(rows, func(r sideItem) bool { return r.key == "machine:" }) + 1
			for at < len(rows) && !rows[at].heading {
				at++
			}
			row := app.SharingRowShare + sh.ID
			rows = slices.Insert(rows, at, sideItem{key: "guest:" + g.ID, text: "Guest: " + g.Name, note: "in this window",
				local: func(u *gunim.UI) { w.showSharing(row, u) }, closes: app.KickGuest{ID: g.ID}})
		}
	}
	return rows
}

// sidebarRows lists the panes under their machines, this computer
// first, then each server in the order its first pane opened, and
// each server's tunnels after its panes. A tunnel's pane is lit on the
// tunnel's row.
func sidebarRows(panes []app.Pane, tunnels []app.Tunnel, share app.Share, windows []app.RemoteWindow, saved []machines.ID, named func(machines.ID) (string, bool), dropped ...machines.ID) []sideItem {
	if named == nil {
		named = func(m machines.ID) (string, bool) { return string(m), false }
	}
	notes := map[string]string{}
	for _, p := range share.Panes {
		notes[p.Pane] = p.Note
	}
	order := []machines.ID{machines.Local}
	seen := map[machines.ID]bool{machines.Local: true}
	add := func(m machines.ID) {
		if !seen[m] {
			seen[m] = true
			order = append(order, m)
		}
	}
	for _, p := range panes {
		add(p.Machine)
	}
	for _, t := range tunnels {
		add(t.Machine)
	}
	for _, w := range windows {
		add(w.Name)
	}
	// The saved servers, each under its heading with its plus, which
	// connects to it.
	for _, name := range saved {
		add(name)
	}
	// And the ones whose connection went, kept until cleared.
	for _, name := range dropped {
		add(name)
	}
	shown := map[string]bool{}
	for _, t := range tunnels {
		shown[t.ID] = true
	}
	paneRow := func(p app.Pane) sideItem { return paneItem(p, notes[p.ID]) }
	var out []sideItem
	for _, m := range order {
		name, quick := named(m)
		if m == "" {
			name = "This computer"
		}
		if quick {
			// Not saved: forgotten once nothing is open on it. Said in
			// the heading, whose right is its plus.
			name += " (quick)"
		}
		out = append(out, sideItem{key: "machine:" + string(m), text: name, heading: true})
		for _, p := range panes {
			if p.Machine == m && p.On == "" && !shown[p.Tunnel] {
				out = append(out, paneRow(p))
			}
		}
		// Its tunnels, before the machines a window reaches, which have
		// headings of their own.
		for _, t := range tunnels {
			if t.Machine == m {
				out = append(out, sideItem{key: "tunnel:" + t.ID, text: t.Called(), note: t.Note, pane: t.Pane, click: app.ShowMachine{Machine: t.Machine, Row: tunnelKey(t.As.Kind, t.As.Listen, t.As.Target)}, closes: app.CloseTunnel{ID: t.ID}, dim: !t.Live})
			}
		}
		var far []string
		for _, w := range windows {
			if w.Name != m {
				continue
			}
			// What the window has open on its own machine, to work in
			// from here.
			for _, o := range w.Open {
				if o.Key() == "" {
					out = append(out, sideItem{key: "window:" + string(m) + ":" + o.ID, text: o.Label, note: "there", click: app.AttachWindow{Window: m, ID: o.ID}, dim: true})
				} else if !slices.Contains(far, o.Key()) {
					far = append(far, o.Key())
				}
			}
		}
		for _, p := range panes {
			if p.Machine == m && p.On != "" && !slices.Contains(far, p.On) {
				far = append(far, p.On)
			}
		}
		// And the machines it is connected to with nothing open there.
		for _, w := range windows {
			if w.Name != m {
				continue
			}
			for _, key := range w.Machines {
				if !slices.Contains(far, key) {
					far = append(far, key)
				}
			}
		}
		// Each machine the window reached, under a heading of its own a
		// step in: this window's panes on it, and what the window has
		// open there.
		for _, host := range far {
			hostName, _ := named(machines.FarID(m, host))
			out = append(out, sideItem{key: "machine:" + string(machines.FarID(m, host)), text: hostName, heading: true, depth: 1})
			for _, p := range panes {
				if p.Machine == m && p.On == host {
					out = append(out, paneRow(p))
				}
			}
			for _, w := range windows {
				if w.Name != m {
					continue
				}
				for _, o := range w.Open {
					if o.Key() == host {
						out = append(out, sideItem{key: "window:" + string(m) + ":" + o.ID, text: o.Label, note: "there", click: app.AttachWindow{Window: m, ID: o.ID}, dim: true})
					}
				}
			}
		}
	}
	return out
}

// paneItem is p's row: its title, and its note, which says it ended,
// an agent asks for something typed there, or it rang, or else the
// agent's note and the pane's own, such as who else is watching it,
// both.
func paneItem(p app.Pane, note string) sideItem {
	switch {
	case p.Ended:
		note = "ended"
	case p.Asking != "":
		note = "agent asks"
	case p.Rang:
		note = "bell"
	case note == "":
		note = p.Note
	case p.Note != "":
		note += ", " + p.Note
	}
	return sideItem{key: p.ID, text: p.Title, note: note, pane: p.ID, click: app.FocusPane{Pane: p.ID}, closes: app.ClosePane{Pane: p.ID}, dim: p.Ended}
}

// quietNotes takes the notes that have stood long enough off their
// rows, and wakes again for the next to.
func (w *Window) quietNotes(u *gunim.UI) {
	if w.stopQuiet != nil {
		w.stopQuiet()
		w.stopQuiet = nil
	}
	now := time.Now()
	var next time.Duration
	for _, key := range w.cards.keys() {
		row, ok := w.cards.row(key)
		if !ok || row.said == "" || row.pointed || row.typed {
			continue
		}
		row.showNote(now)
		if left := noteFor - now.Sub(row.saidAt); left > 0 && (next == 0 || left < next) {
			next = left
		}
	}
	u.Invalidate()
	if next > 0 {
		w.stopQuiet = u.After(next, w.quietNotes)
	}
}

// sideRow is a row in the sidebar. A pane's row shows its title, lit
// while the pane has the keyboard, and a click brings the pane
// forward. A machine's heading is small and dim.
type sideRow struct {
	anim.Group
	w *Window
	// drag is a press on a saved server's card header, which a move starts dragging to a folder.
	drag dragFrom
	// keys works the row by Enter or Space, as gunim's buttons go: goes
	// to it, or opens a machine card's menu.
	keys widget.ActKey
	// grow is how far a card's row has grown in, 0 to 1, as it comes
	// into a card already shown and as it goes; nil for a row that came
	// with its card and has not begun to go, which stands whole.
	grow *anim.Float
	// machine is the machine a heading heads, which its plus opens a
	// menu for; menu is that menu while it is open, which holds the
	// keyboard, and back what had the keyboard before.
	machine machines.ID
	menu    *widget.Menu
	popup   *gunim.Popup
	back    gunim.Node
	key     string
	heading bool
	click   gunim.Intent
	closes  gunim.Intent
	local   func(*gunim.UI)
	// ring grows while the row has the keyboard.
	ring   *anim.Float
	title  *widget.Label
	note   *widget.Label
	active *anim.Float
	hover  *anim.Float
	on     bool
	// marks is what the row shows besides its words: its mark, icon,
	// fill and traffic.
	marks rowMarks
	// said is the row's note, said since saidAt; once it has stood for
	// noteFor it comes off the row, giving the name its width back,
	// and the pointer or the keyboard on the row brings it out again.
	said           string
	saidAt         time.Time
	pointed, typed bool
	// dim says the row's thing has ended, and its words are faint.
	dim bool
	// group says the row heads a window's rows on a card, and indent is how far in the row stands, moving as it
	// joins a group or leaves one.
	group  bool
	indent *anim.Float
	// rename asks for another name for the window the row heads, nil for none, and menuAt is where its menu opens,
	// nil for the row's end.
	rename func(*Window, *gunim.UI)
	menuAt *geom.Point
	// slide is how far the row stands from its place on a card, coming to 0 as it slides there.
	slide *anim.Float
	// card is what a machine's heading shows as a card's header, nil for
	// a plain row; chips are its buttons, and chipRects where they are.
	card  *cardInfo
	chips []*widget.Button
	// gear is the gear among chips, as the tree holds it: a button a
	// screen reader calls "Settings for" the machine.
	gear      *widget.IconButton
	chipRects []geom.Rect
	// chipFades fade each of chips in and out as it comes and goes,
	// made at the first layout as the buttons stand then.
	chipFades []*anim.Float
	// headH is a card's header's height, which grows and shrinks as its
	// bottom row of buttons comes and goes; headCompact says whether it
	// stood compact at the last layout.
	headH       *anim.Float
	headCompact bool
	// rooms are how much of its room each of chips takes, from 0 to 1:
	// one that comes grows into its room as it fades in, and one that
	// goes shrinks out of it, so the others move aside, or close up, and
	// none lies on another. twin measures a button's width
	// with its words and without them. connEnd is where the status
	// switch ended at the last layout, once laid.
	rooms    []*anim.Float
	twin     *widget.Button
	connEnd  float32
	connLaid bool
	// connWords runs from 0, the switch bare, to 1, saying its words.
	// coming is how much wider the card gets once the Machines pane's
	// rail has slid where it goes, which its words are judged by.
	connWords *anim.Float
	coming    float32
	// conn is a card's status switch, which connects and disconnects;
	// nil on this computer's card.
	conn *connSwitch
	// tags are a share's card's, saying what it lets this kakel do, or a
	// kakel of the network's, saying the path to it; presence is how far
	// a kakel of the network's dot is lit, 1 online and 0 away.
	tags     []*widget.Badge
	presence *anim.Float
	// subWas is what a card's who and where said before it last changed,
	// and subSwap how far the new words have faded in over it: 1 once
	// they have, nil before they ever changed.
	subWas  string
	subSwap *anim.Float
	// tagEnd is where a card's tags must end, before its chip, and
	// tagFades fade each tag in and out as it has room there or not.
	// tagCut is where they are cut off now, before the chip as it
	// stands, wider than it will be while its words go.
	tagEnd   float32
	tagCut   float32
	tagFades []*anim.Float
	// tagsAt is where a card's tags start, after the room its buttons
	// take.
	tagsAt float32
	// textX is where a card's name and who and where start, and
	// nameRoom and subRoom how wide each can be; nameAt and subAt are
	// where they were drawn, and nameCut and subCut say they were cut,
	// for cutTip to say them whole.
	textX, nameRoom, subRoom float32
	nameAt, subAt            geom.Rect
	nameCut, subCut          bool
	cutTip                   widget.PartTip
}

// noteFor is how long a sidebar row's note stands before it goes quiet.
const noteFor = 4 * time.Second

// quiet reports whether the row's note has stood long enough, at now,
// to come off the row.
func (r *sideRow) quiet(now time.Time) bool {
	return r.said != "" && now.Sub(r.saidAt) >= noteFor && !r.pointed && !r.typed
}

// showNote shows the note, or nothing once it has gone quiet.
func (r *sideRow) showNote(now time.Time) {
	text := r.said
	if r.quiet(now) {
		text = ""
	}
	if r.note.Text != text {
		r.note.Text = text
	}
}

func (w *Window) newSideRow(it sideItem) *sideRow {
	r := &sideRow{w: w, heading: it.heading, title: widget.NewLabel(""), note: widget.NewLabel(""), active: anim.NewFloat(0), hover: anim.NewFloat(0)}
	r.title.MaxLines, r.note.MaxLines = 1, 1
	r.note.Size, r.note.Color = widget.CaptionSize, look.Faint
	if it.heading {
		r.title.Size, r.title.Color = widget.CaptionSize, look.Faint
	}
	r.set(it)
	r.ring = anim.NewFloat(0)
	r.marks.guested = anim.NewFloat(anim.OnOff(it.guests))
	r.indent, r.slide = anim.NewFloat(float32(it.depth*depthStep)), anim.NewFloat(0)
	r.Add(r.active, r.hover, r.ring, r.marks.guested, r.indent, r.slide)
	return r
}

// set shows it on the row.
func (r *sideRow) set(it sideItem) {
	r.title.Text = it.text
	if it.note != r.said {
		r.said, r.saidAt = it.note, time.Now()
	}
	r.showNote(time.Now())
	r.click, r.local, r.closes, r.key = it.click, it.local, it.closes, it.key
	r.marks.set(it)
	if m, ok := strings.CutPrefix(it.key, "machine:"); ok && it.heading {
		r.machine = machines.ID(m)
	}
	if !it.heading {
		r.dim, r.group, r.rename = it.dim, it.group, it.rename
		// A window renamed fades from what it was called, and so does a
		// kakel connected to this one whose name came after it.
		r.title.Fades = it.group || strings.HasPrefix(it.key, "client:")
		r.title.Size = widget.TextSize
		if it.group {
			r.title.Size = widget.CaptionSize
		}
		r.inkTitle()
	}
}

// inkTitle colours the row's words: faint when dim, the theme's colour
// for whatever is in front while it is, and the usual ink otherwise.
func (r *sideRow) inkTitle() {
	switch {
	case r.heading:
	case r.dim, r.group:
		r.title.Color = look.Faint
	case r.on:
		r.title.Color = look.RowActiveInk
	default:
		r.title.Color = widget.Ink
	}
}

func (r *sideRow) setActive(on bool, u *gunim.UI) {
	if on == r.on {
		return
	}
	r.on = on
	r.inkTitle()
	to := float32(0)
	if on {
		to = 1
	}
	r.active.Animate(to, widget.Quick.Get(u.Theme()))
}

// Children implements [gunim.Composite].
func (r *sideRow) Children() []gunim.Node {
	out := []gunim.Node{r.title, r.note}
	for i, b := range r.chips {
		if i == chipGear && r.gear != nil {
			out = append(out, r.gear)
			continue
		}
		out = append(out, b)
	}
	if r.conn != nil {
		out = append(out, r.conn.node)
	}
	for _, t := range r.tags {
		out = append(out, t)
	}
	return out
}

// Transition implements [gunim.Transitioner]: a card's row grows in
// as it comes, and shrinks out as it goes. Any other row comes and goes
// with what holds it.
func (r *sideRow) Transition(p gunim.Presence, f gunim.Frame) bool {
	if r.grow == nil {
		return true
	}
	to := float32(1)
	if p == gunim.Exiting {
		to = 0
	}
	if r.grow.Target() != to {
		r.grow.Animate(to, widget.Settle.Get(f.Theme))
	}
	return !r.grow.Active()
}

// grown is how far the row has grown in, 0 to 1.
func (r *sideRow) grown() float32 {
	if r.grow == nil {
		return 1
	}
	return min(max(r.grow.Value(), 0), 1)
}

// growFrom has the row grow from what is now, to come or go: from 0 as
// it comes, and from whole as it goes, where it stood whole.
func (r *sideRow) growFrom(v float32) {
	if r.grow == nil {
		r.grow = anim.NewFloat(v)
		r.Add(r.grow)
	}
}

// Layout implements [gunim.Node]: the title at the start, the note at
// the end.
func (r *sideRow) Layout(c gunim.Constraints, f gunim.Frame, kids gunim.Children) geom.Size {
	if r.card != nil {
		return r.layoutCard(c, f, kids)
	}
	// As tall, and with as much room at the ends, as the theme says.
	const gap = 8
	if to := anim.OnOff(r.marks.guests); r.marks.guested.Target() != to {
		r.marks.guested.Animate(to, widget.Settle.Get(f.Theme))
		f.RedrawAt(f.Now)
	}
	if to := float32(r.marks.depth * depthStep); r.indent.Target() != to {
		r.indent.Animate(to, widget.Settle.Get(f.Theme))
		f.RedrawAt(f.Now)
	}
	r.marks.indent = r.indent.Value()
	padX, height := look.SidebarPad.Get(f.Theme), look.SidebarRow.Get(f.Theme)
	// Room at the end for the cross a closing row shows on hover, and
	// for a traffic graph.
	end := c.Max.W - padX - r.marks.endRoom(r)
	note := kids.At(1)
	ns := note.Layout(gunim.Constraints{Max: geom.Sz(max(0, c.Max.W-2*padX)/2, height)})
	note.Place(geom.Pt(end-ns.W, (height-ns.H)/2))
	start := padX + r.marks.startRoom(r)
	room := end - start
	if ns.W > 0 {
		room -= ns.W + gap
	}
	if r.heading {
		room -= plusWidth
	}
	k := kids.At(0)
	s := k.Layout(gunim.Constraints{Max: geom.Sz(max(0, room), height)})
	k.Place(geom.Pt(start, (height-s.H)/2))
	r.marks.laid(padX, end, height, c.Max.W)
	return c.Constrain(geom.Sz(c.Max.W, height))
}

// Paint implements [gunim.Node].
func (r *sideRow) Paint(p *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	if r.card != nil {
		r.paintCard(p, f, box, kids)
		return
	}
	inset := widget.RowBand(box.W, 1, max(box.H-2, 0), f.Theme)
	widget.PaintRow(p, inset, widget.RowLook{Hover: r.hover.Value(), Select: r.active.Value(), Focus: 1, Cursor: r.ring.Value()}, f.Theme)
	r.marks.paintUnder(p, f, inset)
	kids.At(0).Paint(p)
	kids.At(1).Paint(p)
	r.marks.paint(p, f, r)
	if r.heading {
		r.paintPlus(p, f, box)
	}
}

// Focusable implements [gunim.Focusable]: every row but a heading, for
// working the sidebar from the keyboard.
func (r *sideRow) Focusable() bool { return r.takesKeys() || r.popup != nil }

// takesKeys reports whether the keyboard goes to the row as it moves
// along the list: every row but a plain heading, a card's header too.
func (r *sideRow) takesKeys() bool { return !r.heading || r.card != nil }

// activate does what a click on the row does.
func (r *sideRow) activate(u *gunim.UI) {
	if r.local != nil {
		r.local(u)
	} else if r.click != nil {
		u.Send(r, r.click)
	}
}

// Handle implements [gunim.Handler].
func (r *sideRow) Handle(e input.Event, u *gunim.UI) bool {
	if r.card != nil {
		return r.handleCard(e, u)
	}
	if r.heading {
		return r.handleHeading(e, u)
	}
	// A key pressed while its menu is open is the menu's.
	if k, press := e.(input.KeyPress); press && r.groupKey(k, u) {
		return true
	}
	if act, took := actKey(&r.keys, e, input.ModControl|input.ModAlt|input.ModSuper); took {
		if act && r.menu == nil {
			r.activate(u)
		}
		return true
	}
	switch e := e.(type) {
	case input.PointerEnter:
		r.hover.Animate(1, widget.Quick.Get(u.Theme()))
		r.pointed = true
		r.showNote(time.Now())
	case input.PointerLeave:
		r.hover.Animate(0, widget.Settle.Get(u.Theme()))
		r.pointed = false
		r.showNote(time.Now())
		r.w.quietNotes(u)
	case input.PointerDown:
		if e.Button == input.ButtonPrimary {
			if r.closes != nil && r.marks.onCross(e.Pos) {
				// The cross at the end: close the row, rather than go to it.
				u.Send(r, r.closes)
				return true
			}
			r.keys.Drop()
			r.activate(u)
			return true
		}
		if e.Button == input.ButtonSecondary && r.rename != nil {
			r.w.openGroupMenu(r, e.Pos, u)
			return true
		}
		return false
	case input.FocusGained:
		r.ring.Animate(1, widget.Quick.Get(u.Theme()))
		r.typed = true
		r.showNote(time.Now())
	case input.FocusLost:
		r.ring.Animate(0, widget.Settle.Get(u.Theme()))
		r.typed = false
		r.showNote(time.Now())
		r.w.quietNotes(u)
	case input.KeyPress:
		if e.Mods&(input.ModControl|input.ModAlt|input.ModSuper) != 0 {
			// The window's, as Ctrl+PageDown to the next tab.
			return false
		}
		switch {
		case e.Key == input.KeyUp, e.Key == input.KeyDown, e.Key == input.KeyLeft, e.Key == input.KeyRight:
			// To what is next to the row on the screen.
			r.w.cards.move(r, e.Key, u)
		case e.Key == input.KeyPageUp, e.Key == input.KeyPageDown:
			// A page of rows.
			step := sidebarPage
			if e.Key == input.KeyPageUp {
				step = -step
			}
			r.w.focusRowsAway(r.key, step, u)
		case e.Key == input.KeyHome:
			r.w.focusRow("", 1, u)
		case e.Key == input.KeyEnd:
			r.w.focusRowsAway(r.key, len(r.w.cards.keys()), u)
		case e.Key == input.KeyDelete && r.closes != nil:
			u.Send(r, r.closes)
		case e.Key == input.KeyEscape:
			// Back to the pane last worked in, wherever it is.
			if id := r.w.lastWorked; id != "" && id != r.w.focused {
				u.Send(r, app.FocusPane{Pane: id})
			} else if n := r.w.focusNode(r.w.focused, u); n != nil {
				u.Focus(n)
			}
		default:
			return false
		}
	default:
		return false
	}
	return false
}

// statusLine says what just happened, under the stage. Empty, it takes
// no room; given something to say, it grows into place.
//
// While a menu is open it says instead the full title of the item
// highlighted, over the bottom of the stage when the line has no room of
// its own: the terminal keeps its size while the pointer runs down a
// menu.
type statusLine struct {
	anim.Group
	label  *widget.Label
	height *anim.Float
	text   string
	hint   *widget.Label
	hinted string
	// hidden folds the line away whatever it says, while the window is
	// presenting.
	hidden bool
}

func newStatusLine() *statusLine {
	l := widget.NewLabel("")
	l.Size, l.Color, l.MaxLines = widget.CaptionSize, look.Faint, 1
	h := widget.NewLabel("")
	h.Size, h.MaxLines = widget.CaptionSize, 1
	s := &statusLine{label: l, height: anim.NewFloat(0), hint: h}
	s.Add(s.height)
	return s
}

// setHint shows a menu item's full title, or with "" the status again.
func (s *statusLine) setHint(text string, u *gunim.UI) {
	if text == s.hinted {
		return
	}
	s.hinted = text
	s.hint.Text = text
	u.Invalidate()
}

func (s *statusLine) set(text string, u *gunim.UI) {
	if text == s.text {
		return
	}
	s.text = text
	if text != "" {
		s.label.Text = text
	}
	s.fold(u)
}

// hide folds the line away while on is set, whatever it says.
func (s *statusLine) hide(on bool, u *gunim.UI) {
	s.hidden = on
	s.fold(u)
}

// fold grows the line to its height while it has something to say and
// shows, and folds it away otherwise.
func (s *statusLine) fold(u *gunim.UI) {
	to := float32(0)
	if s.text != "" && !s.hidden {
		to = statusHeight
	}
	if s.height.Target() != to {
		s.height.Animate(to, widget.Settle.Get(u.Theme()))
	}
}

// Children implements [gunim.Composite].
func (s *statusLine) Children() []gunim.Node { return []gunim.Node{s.label, s.hint} }

// statusHeight is the line's height once grown.
const statusHeight = 24

// Layout implements [gunim.Node].
func (s *statusLine) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	h := max(0, s.height.Value())
	room := gunim.Constraints{Max: geom.Sz(max(0, c.Max.W-24), statusHeight)}
	k := kids.At(0)
	size := k.Layout(room)
	k.Place(geom.Pt(12, (statusHeight-size.H)/2))
	k = kids.At(1)
	size = k.Layout(room)
	k.Place(geom.Pt(12, h-statusHeight+(statusHeight-size.H)/2))
	return c.Constrain(geom.Sz(c.Max.W, h))
}

// Paint implements [gunim.Node]: the line shows as far as it has grown,
// and a menu's hint over it and the stage's bottom.
func (s *statusLine) Paint(p *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	if s.hinted != "" {
		p.RRect(geom.Rc(0, box.H-statusHeight, box.W, statusHeight), 0, paint.Solid(widget.MenubarFill.Get(f.Theme)))
		kids.At(1).Paint(p)
		return
	}
	if box.H < 1 {
		return
	}
	defer p.Layer(paint.LayerOpts{Bounds: geom.Rect{Max: box.Point()}, Opacity: 1, Clip: true})()
	kids.At(0).Paint(p)
}

// fullTitle is what a menu line does, in full: the palette's title for
// its command, which says the half a heading over the line leaves out,
// or else the line as the menu shows it. It is empty for no line.
func (w *Window) fullTitle(id string, menu, item int) string {
	if menu < 0 || item < 0 || menu >= len(w.bar.Menus) || item >= len(w.bar.Menus[menu].Items) {
		return ""
	}
	if at := slices.Index(w.paletteIDs, id); id != "" && at >= 0 {
		return w.palette.Items[at].Title
	}
	return shownText(w.bar.Menus[menu].Items[item].Label)
}

// focusRow gives the keyboard to the row step rows from the one keyed
// from, passing over headings, or to the first row when from is "".
func (w *Window) focusRow(from string, step int, u *gunim.UI) {
	keys := w.cards.keys()
	at := slices.Index(keys, widget.Key(from))
	if at < 0 {
		at, step = -1, 1
	}
	for i := at + step; i >= 0 && i < len(keys); i += step {
		if row, ok := w.cards.row(keys[i]); ok && row.takesKeys() {
			u.Focus(row)
			return
		}
	}
}

// sidebarPage is how many rows PageUp and PageDown move in the sidebar.
const sidebarPage = 8

// focusRowsAway gives the keyboard to the row n rows past from, or
// before it for a negative n, counting only rows that take it, and
// stopping at the last one there is.
func (w *Window) focusRowsAway(from string, n int, u *gunim.UI) {
	keys := w.cards.keys()
	at := slices.Index(keys, widget.Key(from))
	step := 1
	if n < 0 {
		step, n = -1, -n
	}
	var last *sideRow
	for i := at + step; i >= 0 && i < len(keys) && n > 0; i += step {
		if row, ok := w.cards.row(keys[i]); ok && row.takesKeys() {
			last = row
			n--
		}
	}
	if last != nil {
		u.Focus(last)
	}
}

// focusSidebar gives the keyboard to the Machines pane's list: to the
// row of the pane last worked in, or its first row, opening the pane
// first, or going to it where it is.
func (w *Window) focusSidebar(u *gunim.UI) {
	if id := w.paneOfKind(app.KindServers); id != "" && id == w.focused {
		if n := w.serversRow(u); n != nil {
			u.Focus(n)
		}
		return
	}
	// Opened, or brought here from where it is; the keyboard goes to
	// its list as it comes on stage.
	u.Send(w, app.ShowServers{})
}

// machines are the machines panes can open on: this computer, the
// servers connected to, and the windows connected to.
func (w *Window) machines() []machines.ID {
	out := []machines.ID{machines.Local}
	out = append(out, w.connected...)
	for _, rw := range w.remoteWindows {
		out = append(out, rw.Name)
	}
	return out
}

// commandTitle is what command id, called title in the list of
// commands, is called now. A new terminal is called for what it opens
// from the pane in front: "New PowerShell 7", or "New Terminal on
// skylake"; New Files for where: "Files on This computer". Under the
// Machine menu's Open Here, Terminal is called for its shell.
func (w *Window) commandTitle(id, title string) string {
	where := "This computer"
	if w.hereMachine != "" {
		where = w.nameOf(w.hereMachine)
	}
	switch {
	case id == "conn.terminal" && title == "Terminal":
		if w.hereShell != "" {
			return w.hereShell
		}
	case id == "conn.terminal" && w.hereShell != "":
		return "New " + w.hereShell
	case id == "conn.terminal" && w.hereMachine != "":
		return "New Terminal on " + where
	case id == "conn.files" && title != "Files":
		return "Files on " + where
	}
	return title
}

// paletteMachines are the machines the palette opens things on, as the
// launcher does: those of machines, then each saved server not among
// them, which is connected to first. The ones used lately come first,
// the latest first.
func (w *Window) paletteMachines() []machines.ID {
	out := w.machines()
	for _, h := range w.saved {
		if m := machines.ID(h.ID); !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	rank := func(m machines.ID) int {
		if i := slices.Index(w.machinesUsed, m); i >= 0 {
			return i
		}
		return len(w.machinesUsed)
	}
	slices.SortStableFunc(out, func(a, b machines.ID) int { return rank(a) - rank(b) })
	return out
}

// showMachineMenu opens a heading's menu of items, each with its icon and doing its act;
// an item with no act is a caption over the group under it.
func (w *Window) showMachineMenu(r *sideRow, items []string, icons []*icon.Icon, acts []func(*gunim.UI), u *gunim.UI, checked ...string) {
	r.closeMenu(u)
	lines := make([]widget.MenuItem, len(items))
	for i, label := range items {
		lines[i].Label = label
		lines[i].Checked = slices.Contains(checked, label)
		if i < len(icons) {
			lines[i].Icon = icons[i]
		}
		if i < len(acts) && acts[i] == nil {
			lines[i].Caption, lines[i].Break = true, i > 0
		}
	}
	w.showRowMenu(r, lines, acts, u)
}

// showRowMenu opens lines as a heading's menu, under it, each doing its
// act when picked.
func (w *Window) showRowMenu(r *sideRow, lines []widget.MenuItem, acts []func(*gunim.UI), u *gunim.UI) {
	r.closeMenu(u)
	menu := widget.NewMenu(lines)
	menu.OnPick = func(i int, u *gunim.UI) gunim.Intent {
		r.closeMenu(u)
		if i >= 0 && i < len(acts) && acts[i] != nil {
			acts[i](u)
		}
		return nil
	}
	box, _ := u.Bounds(r)
	r.menu = menu
	r.back = u.Focused()
	r.popup = u.OpenPopup(r, menu, gunim.PopupOptions{
		Anchor:  r.menuAnchor(box.Size(), u.Theme()),
		Max:     geom.Sz(360, 480),
		Dismiss: r.closeMenu,
	})
	// The heading holds the keyboard while its menu is open, and
	// passes keys to it.
	u.Focus(r)
}

// plusWidth is the room the plus takes at the end of a heading.
const plusWidth = 28

// handleHeading shows a heading's plus under the pointer, and opens the
// machine's menu from it.
func (r *sideRow) handleHeading(e input.Event, u *gunim.UI) bool {
	switch e := e.(type) {
	case input.PointerEnter:
		r.hover.Animate(1, widget.Quick.Get(u.Theme()))
	case input.PointerLeave:
		r.hover.Animate(0, widget.Settle.Get(u.Theme()))
	case input.PointerDown:
		if e.Button != input.ButtonPrimary {
			return false
		}
		r.w.openMachineMenu(r, u)
		return true
	case input.KeyPress:
		if r.menu == nil {
			return false
		}
		if e.Key == input.KeyEscape || e.Key == input.KeyTab {
			r.closeMenu(u)
			return true
		}
		return r.menu.Key(e, u)
	default:
		return false
	}
	return false
}

// closeMenu closes a heading's menu, and gives the keyboard back.
func (r *sideRow) closeMenu(u *gunim.UI) {
	if r.popup == nil {
		return
	}
	r.popup.Close()
	r.popup, r.menu, r.menuAt = nil, nil, nil
	if r.back != nil {
		u.Focus(r.back)
		r.back = nil
	}
}

// askIcons are the icons a question or a notice can show before its
// title, by their Lucide names.
var askIcons = map[string]*icon.Icon{
	"refresh-cw":   icon.RefreshCw,
	"shield-alert": icon.ShieldAlert,
	"share-2":      icon.Share2,
	"key-round":    icon.KeyRound,
	"log-in":       icon.LogIn,
	"unplug":       icon.Unplug,
	"lock":         icon.Lock,
	"user-round":   icon.UserRound,
	"smartphone":   icon.Smartphone,
}

// toastKinds are the toasts for the kinds of notice.
var toastKinds = map[app.NoticeKind]widget.ToastKind{
	app.NoticePlain:  widget.ToastPlain,
	app.NoticeWorked: widget.ToastSuccess,
	app.NoticeFailed: widget.ToastError,
}

// paintPlus draws a heading's plus, faint, and brighter under the
// pointer.
func (r *sideRow) paintPlus(p *paint.Painter, f gunim.Frame, box geom.Size) {
	c := look.Faint.Get(f.Theme)
	if t := r.hover.Value(); t > 0.01 {
		c = anim.Mix(anim.ColorCodec, c, widget.Accent.Get(f.Theme), min(t, 1))
	}
	// Lucide's plus spans 14 of its 24 units: 17 across draws it 10 wide.
	cx, cy := box.W-6-plusWidth/2, box.H/2
	drawIcon(p, icon.Plus, geom.Rc(cx-8.5, cy-8.5, 17, 17), c, 1.5)
}

// openMachineMenu opens the menu of what can be opened on a heading's
// machine, under the heading.
func (w *Window) openMachineMenu(r *sideRow, u *gunim.UI) {
	m := r.machine
	if key, ok := shareKeyOf(m); ok {
		w.openShareMenu(r, key, u)
		return
	}
	var items []string
	var icons []*icon.Icon
	var acts []func(*gunim.UI)
	add := func(ic *icon.Icon, title string, act func(*gunim.UI)) {
		items, icons = append(items, title), append(icons, ic)
		acts = append(acts, act)
	}
	if isLeftCard(m) {
		w.addLeftItems(m, add)
		w.showMachineMenu(r, items, icons, acts, u)
		return
	}
	send := func(in gunim.Intent) func(*gunim.UI) { return func(u *gunim.UI) { u.Send(w, in) } }
	if r.kakelAway() {
		// A kakel of the network not connected: nothing that needs a
		// connection, only what the network does with it.
		w.addKeptWindows(m, add)
		checked := w.addKakelItems(m, add)
		w.showMachineMenu(r, items, icons, acts, u, checked...)
		return
	}
	window := slices.ContainsFunc(w.remoteWindows, func(rw app.RemoteWindow) bool { return rw.Name == m })
	for _, h := range w.saved {
		if machines.ID(h.ID) == m && h.Window && !window {
			// Saved as a window and not connected: nothing that needs a
			// shell applies, and its card's buttons do the rest.
			add(icon.Folder, "Files", send(app.OpenFilesOn{Machine: m}))
			w.addKeptWindows(m, add)
			w.addFolderItems(m, r, add)
			w.showMachineMenu(r, items, icons, acts, u)
			return
		}
	}
	// Grouped under headings: what opens here, then the files, then
	// what goes through the connection, then the connection and the
	// saved server.
	heading := func(title string) { add(nil, title, nil) }
	// Its shells, each by its name, in the order the user put them in.
	heading("Shells")
	for _, sh := range w.defaults[m].Shells {
		add(icon.SquareTerminal, sh.Name, send(shellOpens(m, sh)))
	}
	add(icon.SquareChevronRight, "Command…", func(u *gunim.UI) { w.commandDialogOn(m, u) })
	// The windows of a kakel of the user's own, each opened here as it is there.
	for _, rw := range w.remoteWindows {
		if rw.Name != m || len(rw.Windows) == 0 {
			continue
		}
		heading("Open Window")
		for _, sw := range rw.Windows {
			add(look.KindIcons["keptwindow"], sw.Name, send(app.OpenServerWindow{Machine: m, Window: sw.Window}))
		}
	}
	heading("Files")
	// The folder its files open at, by its name, first.
	def := w.defaults[m].Files
	if w.showsFiles(m) && def != "" {
		add(icon.House, def, send(app.OpenFilesOn{Machine: m}))
	}
	for _, f := range w.foldersOn(m) {
		if app.FilesFavourite+f.Path == w.defaults[m].FilesKey {
			// The default, listed first already.
			continue
		}
		ic := icon.Folder
		if slices.Contains(w.favourites, f) {
			ic = icon.Star
		}
		add(ic, f.Label(), send(app.OpenFilesOn{Machine: m, Path: f.Path}))
	}
	add(icon.AppWindow, "New File Manager Window", send(app.OpenFileManager{Machine: m}))
	if m != "" {
		heading("Forward")
		add(icon.Cable, "Tunnel…", func(u *gunim.UI) { w.tunnelDialogOn(m, false, u) })
		add(icon.Network, "SOCKS Proxy…", func(u *gunim.UI) { w.tunnelDialogOn(m, true, u) })
	}
	if slices.Contains(w.dropped, m) {
		// Its connection went: the row stays until this clears it.
		heading("Connection")
		add(icon.X, "Clear", send(app.ClearMachine{ID: m}))
	}
	if _, _, shown := m.Shown(); !shown {
		// A machine another kakel shows stands under that kakel's card,
		// in no folder.
		w.addFolderItems(m, r, add)
	}
	checked := w.addKakelItems(m, add)
	w.showMachineMenu(r, items, icons, acts, u, checked...)
}

// addKeptWindows adds, for the card of a kakel not connected, the windows
// it last said it has: opening one connects to it first.
func (w *Window) addKeptWindows(m machines.ID, add func(*icon.Icon, string, func(*gunim.UI))) {
	first := true
	for _, k := range w.keptWindows {
		if k.Machine != m {
			continue
		}
		if first {
			add(nil, "Open Window", nil)
			first = false
		}
		add(look.KindIcons["keptwindow"], k.Name, func(u *gunim.UI) { u.Send(w, app.OpenKeptWindow{Machine: k.Machine, Name: k.Name}) })
	}
}

// keptOpenPrefix starts the palette's line that opens a window of another
// of the user's kakels.
const keptOpenPrefix = "window.kept."

// addKakelItems adds, for the card of a kakel of the network, what the
// network does with it: Forward agent, ticked while a window on it
// carries this kakel's SSH agent there, and Remove from network…, which
// asks first. It returns the items ticked.
func (w *Window) addKakelItems(m machines.ID, add func(*icon.Icon, string, func(*gunim.UI))) []string {
	device, ok := m.NetDevice()
	if !ok {
		return nil
	}
	d, _ := w.kakelOf(m)
	add(nil, "Network", nil)
	add(icon.KeyRound, forwardAgentItem, func(u *gunim.UI) { u.Send(w, app.NetworkForwardAgent{Device: device, On: !d.ForwardAgent}) })
	add(icon.UserMinus, "Remove from network…", func(u *gunim.UI) { u.Send(w, app.NetworkRemove{Device: device}) })
	if d.ForwardAgent {
		return []string{forwardAgentItem}
	}
	return nil
}

// forwardAgentItem is the item of a kakel's menu that turns Forward
// agent on and off.
const forwardAgentItem = "Forward agent"

// askSplit splits the focused pane at once, to the right or below with
// vertical, and puts a chooser in the new half, where a new terminal or
// a pane to move there is picked. With no pane to split, it opens a
// terminal.
func (w *Window) askSplit(vertical bool, u *gunim.UI) {
	if w.focused == "" {
		u.Send(w, app.SplitPane{Vertical: vertical})
		return
	}
	u.Send(w, app.ChooseSplit{Vertical: vertical})
}

// keepDrawings keeps what each pane draws, and lets go of the drawings
// of panes that have closed.
func (w *Window) keepDrawings(st app.State, u *gunim.UI) {
	if w.drawings == nil {
		w.drawings, w.drawn = map[string]*gunim.Drawing{}, map[string]gunim.Node{}
	}
	live := map[string]bool{}
	for _, p := range st.Panes {
		live[p.ID] = true
		n := w.madeNode(p.ID)
		if n == nil || w.drawn[p.ID] == n {
			continue
		}
		if old := w.drawn[p.ID]; old != nil {
			u.ForgetDrawing(old)
		}
		w.drawn[p.ID], w.drawings[p.ID] = n, u.KeepDrawing(n)
	}
	for id, n := range w.drawn {
		if !live[id] {
			u.ForgetDrawing(n)
			delete(w.drawn, id)
			delete(w.drawings, id)
		}
	}
}

// madeNode is the node that shows pane id, or nil when none has been
// made: bareNode without the making.
func (w *Window) madeNode(id string) gunim.Node {
	var n gunim.Node
	switch w.kindOf(id) {
	case app.KindFileManager:
		if h, ok := w.fmHosts[id]; ok {
			n = h
		}
	case app.KindServers:
		n = w.serversView
	case app.KindCopies:
		if w.copies != nil {
			n = w.copies
		}
	case app.KindLayouts:
		if w.layoutsView != nil {
			n = w.layoutsView
		}
	case app.KindSecrets:
		if w.secrets != nil {
			n = w.secrets
		}
	case app.KindSettings:
		if w.settings != nil {
			n = w.settings
		}
	case app.KindThemeEditor:
		if w.themeEditor != nil {
			n = w.themeEditor
		}
	case app.KindJobs:
		if w.jobs != nil {
			n = w.jobs
		}
	case app.KindMachine:
		if mp, ok := w.machinePanes[id]; ok {
			n = mp
		}
	case app.KindSharing:
		if w.sharePane != nil && w.sharePane.id == id {
			n = w.sharePane
		}
	case app.KindTunnel:
		if p, ok := w.tunnelPanes[id]; ok {
			n = p
		}
	case app.KindReader:
		if r, ok := w.readers[id]; ok {
			n = r
		}
	case app.KindChooser:
		if c, ok := w.choosers[id]; ok {
			n = c
		}
	case app.KindWaiting:
		if v, ok := w.waitViews[id]; ok {
			n = v
		}
	default:
		if t, ok := w.terms[id]; ok {
			n = t
		}
	}
	return n
}

// failed says something the window itself tried failed, as the
// program's failures are said: in a toast, with a red echo, and in the
// Window Log, where it stays once the toast has gone.
func (w *Window) failed(title, why string, u *gunim.UI) {
	w.toast(widget.Toast{Title: title, Body: why, Kind: widget.ToastError}, u)
	w.echo.Ping(u, widget.EchoProblem)
}

// showSharing goes to the Sharing pane, at row, "" for where it was.
func (w *Window) showSharing(row string, u *gunim.UI) { u.Send(w, app.ShowSharing{Row: row}) }

// agentAddPrefix starts the palette's id for putting the terminal in
// front in an agent share; the share's id follows.
const agentAddPrefix = "agent.add."

// agentAdd is a palette line that puts the terminal in front in an
// agent share.
type agentAdd struct {
	item  widget.PaletteItem
	share string
}

// agentAddItems are the palette's lines for putting the terminal in
// front in an agent share, one for each share it is not in yet. None
// when the pane in front is not a terminal.
func (w *Window) agentAddItems() []agentAdd {
	w.agentAddPane = ""
	if w.focused == "" || w.kindOf(w.focused) != app.KindTerminal {
		return nil
	}
	w.agentAddPane = w.focused
	var out []agentAdd
	for _, sh := range w.agents {
		if slices.ContainsFunc(sh.Panes, func(p app.SharedPane) bool { return p.Pane == w.focused }) {
			continue
		}
		// A share that is off keeps the pane, but no agent comes in by
		// it until it is turned on, so the line says so.
		note := ""
		if !sh.On {
			note = "off"
		}
		out = append(out, agentAdd{share: sh.ID, item: widget.PaletteItem{Title: "Add to Agent Share: " + sh.Name, Detail: note, Icon: icon.Bot,
			Also: []string{"agent", "share pane with agent", "add this pane to the share", "ai agent", sh.Name}}})
	}
	return out
}

// agentRowOf is the Sharing pane's row of the agent share pane is in,
// the first one's when it is in none, or the overview when there is
// no agent share.
func (w *Window) agentRowOf(pane string) string {
	for _, sh := range w.agents {
		if slices.ContainsFunc(sh.Panes, func(p app.SharedPane) bool { return p.Pane == pane }) {
			return app.SharingRowShare + sh.ID
		}
	}
	if len(w.agents) > 0 {
		return app.SharingRowShare + w.agents[0].ID
	}
	return app.SharingRowOverview
}

// toast shows t, and writes it in the Window Log, where it stays once
// the toast has gone. Every toast the window shows itself goes through
// here; the program's notices are logged as it posts them.
func (w *Window) toast(t widget.Toast, u *gunim.UI) {
	if t.Body != "" {
		log.Printf("%s: %s", t.Title, t.Body)
	} else {
		log.Print(t.Title)
	}
	w.toasts.Show(t, u)
}

// echoFor tells of each count in st.Pings that went up, by rings out
// past the window's edges and by a sound, each as the settings say: a
// connection made or lost, a long command or a program ending, a bell
// or an agent's ask out of sight, and any other failure or work
// finished. While another program has the keyboard, everything is out
// of sight: a bell in any pane, and a long command finishing in the
// pane in front. A bell in sight lights the window's edges softly
// instead. A faint ring goes out again and again from the window in
// front while a connection is being made.
func (w *Window) echoFor(st app.State, u *gunim.UI) {
	// Each window counts its own: a pane's from the window it is in.
	was, now := w.pings, st.Pings
	w.pings = now
	tell := func(happened, ring, sound bool, tone theme.Token[color.NRGBA], cue gunim.Cue) {
		if !happened {
			return
		}
		if ring {
			w.echo.Ping(u, tone)
		}
		if sound {
			u.Cue(cue, w)
		}
	}
	sounds, rings := st.Sounds, st.Rings
	tell(now.Connected > was.Connected, rings.Connected, sounds.Connected, widget.EchoDone, gunim.CueConnected)
	tell(now.Lost > was.Lost, rings.Lost, sounds.Lost, widget.EchoProblem, gunim.CueDisconnected)
	tell(now.Failed > was.Failed || now.FrontFailed > was.FrontFailed && w.away,
		rings.Finished, sounds.Finished, widget.EchoProblem, gunim.CueFailed)
	tell(now.Finished > was.Finished || now.FrontFinished > was.FrontFinished && w.away,
		rings.Finished, sounds.Finished, widget.EchoDone, gunim.CueDone)
	tell(now.Problems > was.Problems, rings.Other, sounds.Other, widget.EchoProblem, gunim.CueFailed)
	tell(now.Dones > was.Dones, rings.Other, sounds.Other, widget.EchoDone, gunim.CueDone)
	// An agent asking for something to be typed rings as a bell does,
	// out of sight; and while the window lacks the keyboard it asks for
	// attention in the taskbar too, as the user may be anywhere, and the
	// agent waits on them. A window counts as having the keyboard only
	// once the system has said so: one opened behind others at start has
	// heard nothing. Until the ask is seen, it rings again now and then,
	// rings only, no sound; see tellAsksSeen.
	unkeyed := !u.KeyboardHere()
	asked := now.Asks > was.Asks || now.FrontAsks > was.FrontAsks && unkeyed
	if asked && unkeyed {
		u.RequestAttention()
	}
	if now.AskAgain > was.AskAgain && unkeyed && rings.Bell {
		w.echo.Ping(u, widget.EchoCall)
	}
	switch rang := st.Bells > w.bells; {
	case now.Calls > was.Calls || asked || rang && w.away:
		tell(true, rings.Bell, sounds.Bell, widget.EchoCall, gunim.CueBell)
	case rang:
		// A bell in the pane in front, in the window with the keyboard:
		// a soft glow, and its sound, say it rang.
		if rings.Bell {
			w.echo.Glow(u, widget.EchoCall)
		}
		if sounds.Bell {
			u.Cue(gunim.CueBell, w)
		}
	}
	w.echo.Wait(u, widget.EchoWait, ringsConnecting(st))
}

// ringsConnecting reports whether the window st is for sends the faint
// rings of a connection being made: the window in front alone, where it
// was asked for. A ring is a window of its own round this one, and on
// Windows one shown for a window behind can bring that window forward.
func ringsConnecting(st app.State) bool {
	return len(st.Dialing) > 0 && st.Rings.Connected && !st.Behind
}

// present fills the screen with the stage, the pane or split in front,
// with on set, as F11 asks: the window goes full screen, the menu bar
// slides up, the sidebar slides away to the left and the status line
// folds. With on unset all of it comes back.
func (w *Window) present(on bool, u *gunim.UI) {
	if on == w.presenting {
		return
	}
	w.presenting = on
	u.SetFullScreen(on)
	spring := widget.Settle.Get(u.Theme())
	to := float32(1)
	if on {
		to = 0
	}
	w.barOpen.Animate(to, spring)
	w.status.hide(on, u)
	if on {
		w.toast(widget.Toast{Title: "Full screen", Body: "F11 brings the menus back."}, u)
	}
	u.Invalidate()
}

// setTypeAll turns Type in All Panes on or off: what is typed goes to
// every terminal in the split on stage, each showing its cursor.
func (w *Window) setTypeAll(on bool, u *gunim.UI) {
	w.typeAll = on
	w.showTypeAll(u)
	w.tickSwitch("pane.typeAll", on)
	w.showChips(w.lastChips)
	u.Invalidate()
}

// showTypeAll has the terminals on stage type along while Type in All
// Panes is on, and the rest not.
func (w *Window) showTypeAll(u *gunim.UI) {
	on := map[string]bool{}
	if w.typeAll {
		for _, id := range w.dock.Shown() {
			on[id] = true
		}
	}
	for id, t := range w.terms {
		t.SetAlong(on[id], u)
	}
}

// typingAlong is the other terminals what is typed in t goes to: those
// in the split on stage with it, while Type in All Panes is on.
func (w *Window) typingAlong(t *term) []*termview.Term {
	if !w.typeAll {
		return nil
	}
	leaves := w.dock.Shown()
	if !slices.Contains(leaves, t.id) {
		return nil
	}
	var out []*termview.Term
	for _, id := range leaves {
		if o, ok := w.terms[id]; ok && o != t && !o.Shell().T.Exited() {
			out = append(out, o.Term)
		}
	}
	return out
}

// boxLeaves adds the panes an arrangement shows to out.
func boxLeaves(b *app.Box, out []string) []string {
	switch {
	case b == nil:
		return out
	case b.Pane != "":
		return append(out, b.Pane)
	}
	return boxLeaves(b.B, boxLeaves(b.A, out))
}

// stopSharingWindow turns off the shares that give this window. A share
// that gives more, other windows or panes, folders or tunnels, stops
// giving them as well, so the user is asked first, told which.
func (w *Window) stopSharingWindow(u *gunim.UI) {
	stop := app.StopSharingWindow{Window: w.winID}
	title, text := stopSharingAsk(w.sharing, w.winID)
	if text == "" {
		u.Send(w, stop)
		return
	}
	w.askDialog(title, text, "Stop Sharing", u, func(u *gunim.UI) { u.Send(w, stop) })
}

// stopSharingAsk is the question Stop Sharing Window asks on window win,
// its title and its words, or "" for no question: no share on now gives
// the window and more besides.
func stopSharingAsk(s app.Sharing, win int) (title, text string) {
	names, others, windowsOnly := alsoShared(s, win)
	if len(others) == 0 {
		return "", ""
	}
	text = joinAnd(names) + " also gives " + joinAnd(others) + ". Stopping turns the whole share off, so "
	switch {
	case windowsOnly && len(others) == 1:
		text += "that window stops being shared too."
	case windowsOnly:
		text += "those windows stop being shared too."
	case len(others) == 1:
		text += "that stops being shared too."
	default:
		text += "those stop being shared too."
	}
	title = "Stop sharing more than this window?"
	if windowsOnly {
		title = "Stop sharing other windows too?"
	}
	return title, text + " Off is a pause: turn it on again in Sharing."
}

// alsoShared names, in quotes, the shares on now that give window win
// whole and give more besides, and what more: other windows by their
// titles, folders and tunnels by their names. windowsOnly says all of
// it is windows.
func alsoShared(s app.Sharing, win int) (names, others []string, windowsOnly bool) {
	st := app.State{Sharing: s}
	if !windowShared(st, win) {
		return nil, nil, false
	}
	id := strconv.Itoa(win)
	title := func(n int) string {
		for _, pw := range s.Windows {
			if pw.N == n && pw.Title != "" {
				return pw.Title
			}
		}
		return "Window " + strconv.Itoa(n)
	}
	paneWin := map[string]int{}
	for _, pw := range s.Windows {
		for _, p := range pw.Panes {
			paneWin[p.ID] = pw.N
		}
	}
	seen := map[string]bool{}
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			others = append(others, name)
		}
	}
	windowsOnly = true
	for _, sh := range s.Shares {
		if !sh.Live || !slices.ContainsFunc(sh.What.Items, func(it settings.ShareItem) bool {
			return it.Kind == settings.ItemWindow && it.Live() && it.ID == id
		}) {
			continue
		}
		more := sh.What.Everything
		if more {
			windowsOnly = false
			add("everything else")
		}
		for _, it := range sh.What.Items {
			switch {
			case it.Kind == settings.ItemFolder:
				more, windowsOnly = true, false
				add(`folder "` + lastPart(it.Path) + `"`)
				continue
			case it.Kind == settings.ItemTunnel:
				more, windowsOnly = true, false
				add(`tunnel "` + it.ID + `"`)
				continue
			case !it.Live():
				continue
			}
			n, ok := paneWin[it.ID]
			if it.Kind == settings.ItemWindow {
				var err error
				n, err = strconv.Atoi(it.ID)
				ok = err == nil
			}
			if !ok || n == win {
				continue
			}
			more = true
			add(title(n))
		}
		if more {
			names = append(names, `"`+sh.Name+`"`)
		}
	}
	if len(others) == 0 {
		windowsOnly = false
	}
	return names, others, windowsOnly
}

// lastPart is the last part of path, its folder's own name.
func lastPart(path string) string {
	path = strings.TrimRight(path, `/\`)
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		path = path[i+1:]
	}
	if path == "" {
		return "/"
	}
	return path
}

// windowShared reports whether a share on now gives window win whole.
func windowShared(st app.State, win int) bool {
	id := strconv.Itoa(win)
	return slices.ContainsFunc(st.Sharing.Shares, func(sh app.ShareState) bool {
		return sh.Live && slices.ContainsFunc(sh.What.Items, func(it settings.ShareItem) bool {
			return it.Kind == settings.ItemWindow && it.Live() && it.ID == id
		})
	})
}

// askDialog asks title, with text under it, and runs yes on the button
// named yes, which does harm.
func (w *Window) askDialog(title, text, yes string, u *gunim.UI, then func(*gunim.UI)) {
	w.askDialogOr(title, text, yes, u, then, nil)
}

// askDialogOr is askDialog that runs no, where it is set, on Cancel.
func (w *Window) askDialogOr(title, text, yes string, u *gunim.UI, then, no func(*gunim.UI)) {
	d := widget.NewDialog(title)
	d.Body = widget.NewLabel(text)
	d.SetButtons(yes, "Cancel")
	d.Danger = true
	d.OnAccept = func(u *gunim.UI) gunim.Intent { then(u); return app.DialogClosed{} }
	d.OnDismiss = func(u *gunim.UI) gunim.Intent {
		if no != nil {
			no(u)
		}
		return app.DialogClosed{}
	}
	w.openDialog(d, u)
}

// tellAsksSeen tells the program of each agent's ask the user has seen,
// for it to ring no more: one in a pane on stage, while the window has
// the keyboard. One in a tab behind, or in a window the user is not in,
// is not seen, badge or not, and goes on ringing while the window lacks
// the keyboard. Each ask is told of once.
func (w *Window) tellAsksSeen(u *gunim.UI) {
	asking := map[string]string{}
	for _, p := range w.panes {
		if p.Asking != "" {
			asking[p.ID] = p.Asking
		}
	}
	// An ask over, or another in its place, is forgotten.
	maps.DeleteFunc(w.seenAsks, func(id, what string) bool { return asking[id] != what })
	if !u.KeyboardHere() {
		return
	}
	var seen []string
	for _, id := range w.dock.Shown() {
		if what := asking[id]; what != "" && w.seenAsks[id] != what {
			if w.seenAsks == nil {
				w.seenAsks = map[string]string{}
			}
			w.seenAsks[id] = what
			seen = append(seen, id)
		}
	}
	if len(seen) > 0 {
		u.Send(w, app.AsksSeen{Panes: seen})
	}
}

// setAway hides the panes' cursors while the window is without the keyboard, and shows them again once it is back.
func (w *Window) setAway(away bool, u *gunim.UI) {
	w.away = away
	for _, t := range w.terms {
		t.SetAway(away, u)
	}
}

// chipWords is what the chip on pane p says: what an agent asks for, or that it waits for its connection.
func chipWords(p app.Pane) string {
	switch {
	case p.Asking != "":
		return termview.AskingWords(p.Asking)
	case p.Reconnecting:
		return termview.ReconnectingWords
	}
	return ""
}
