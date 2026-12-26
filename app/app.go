// Package app is kakel's program side: what the windows show, as State,
// and what happens when they ask for something, as intents. It owns
// the panes' programs, the connections, the files and everything else
// the windows draw, and runs on one goroutine of its own.
package app

import (
	"context"
	"errors"
	"io"
	"log"
	"maps"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/gunim/filemanager"
	"github.com/marrasen/gunim/install"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/tunnel"

	"github.com/marrasen/kakel/screen"

	"github.com/marrasen/kakel/logs"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/words"

	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/marrasen/gunim/single"
	"github.com/marrasen/kakel/glyph"
	"github.com/marrasen/kakel/guestlook"
	"github.com/marrasen/kakel/hold"
	"github.com/marrasen/kakel/jobs"
	"github.com/marrasen/kakel/keys"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/secrets"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
	shellfind "github.com/marrasen/kakel/shells"
	"github.com/marrasen/kakel/shellsetup"
	uiterm "github.com/marrasen/kakel/ui/term"
	"github.com/marrasen/kakel/vfs"
	"github.com/marrasen/kakel/vt"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"
)

// The program side of the window. It owns the panes, how they are
// arranged, and which one has the keyboard, on a goroutine of its own.
// It hears what the window asks for as intents and, after each change,
// publishes the state the window shows.

// State is what the window shows.
type State struct {
	// Window numbers the window, among kakel's own, and Behind says
	// another is in front, which sends the echoes and asks for the
	// user's attention in its place.
	Window int
	Behind bool
	// MirrorOf is the name of the kakel of the user's own whose window this window shows, "" for none.
	MirrorOf string
	// WindowNames is what each of kakel's windows is called, by its number.
	WindowNames map[int]WindowName
	// KeptWindows are the windows of the user's other kakels there are to open, also of those not connected.
	KeptWindows []KeptWindow
	// Panes are the open panes, in the sidebar's order.
	Panes []Pane
	// Layout is where every window's panes stand, in tabs and splits,
	// which the window's dock shows its part of. Every window's, so a tab
	// dragged in from another is known.
	Layout dock.Layout
	Focus  string
	// AllPanes are every window's panes, each saying which window it is
	// in, for the Machines pane to list, and Working the pane last worked
	// in, in whichever window, whose row it lights.
	AllPanes []Pane
	Working  string
	// Overview is every window, with its tabs, for All Panes;
	// Overviewing says All Panes is open somewhere, so the windows share
	// what their panes draw; and OverviewAlone says it opens in a window
	// of its own.
	Overview      []OverWindow
	Overviewing   bool
	OverviewAlone bool
	// InTray says kakel is to show its icon in the system tray, and run
	// on there once its last window closes, where there is a tray.
	InTray bool
	// LauncherKey is the launcher's key, as written.
	LauncherKey string
	// LauncherFiles is where files from the launcher or the tray open:
	// settings.LauncherFilesTab, LauncherFilesBeside or
	// LauncherFilesWindow.
	LauncherFiles string
	// Update is where kakel stands on installing and updating.
	Update Update
	// Sounds and Rings are the events kakel tells of by a sound and by
	// rings around the window, and SystemTitleBar says windows opened
	// from now on take the system's title bar.
	Sounds, Rings  Alerts
	SystemTitleBar bool
	// FontSize is the terminals' font size in logical pixels.
	FontSize float32
	// Fonts are the families to draw the terminals in, and Font the one
	// they are drawn in.
	Fonts []string
	Font  Font
	// Marks are the colours of the rings round shared panes.
	Marks look.Marks
	// KeyFiles are the key files kept, newest first, offered when a
	// server is saved.
	KeyFiles []string
	// Theme names the theme the window is drawn in, and Themes those on
	// offer.
	Theme  string
	Themes []string
	// Asks are the questions connections are waiting on the user for,
	// oldest first.
	Asks []Ask
	// Saved are the saved servers.
	Saved []remote.Host
	// Readers are what the readers show, by pane. Each is replaced
	// whole, never changed in place.
	Readers map[string]Reader
	// Waits are what a layout's waiting panes show, by pane: what each
	// waits for, or why it failed. The map is replaced whole, never
	// changed in place.
	Waits map[string]Waiting
	// Tunnels are the tunnels open, and those stopped until cleared,
	// and SavedTunnels those kept for next time, newest first.
	Tunnels []Tunnel
	// Jobs are the file jobs, running and finished, oldest first.
	Jobs []Job
	// Accounts are the machines with a connection log, in the order
	// their first connection began.
	Accounts []machines.ID
	// Logs are those machines' connection logs, for a machine's pane to
	// read, and LogEnds how far each had got as the state was taken, so
	// a pane can tell one that has a line more.
	Logs    map[machines.ID]*logs.Lines
	LogEnds map[machines.ID]int64
	// Secrets is what the vault holds, by name.
	Secrets Secrets
	// Sharing is the shares and the people, for the Sharing pane.
	Sharing Sharing
	// Network is this kakel's network of the user's own kakels, for
	// Settings › Network.
	Network NetworkState
	// Agents are the agent shares, in the order they were made, and
	// AgentOffer every window's terminals, to tick for one.
	Agents     []Share
	AgentOffer []AgentWindow
	// Serving is this window served to others.
	Serving Serving
	// Guests are, by pane, what each pane shows of the guests of the
	// shares: a ring round it while one sees it, and their names.
	Guests map[string]PaneGuests
	// Windows are the windows this one is connected to.
	Windows []RemoteWindow
	// Joined are the shares this kakel joined, in the order they were
	// joined.
	Joined []JoinedShare
	// Machines are what everything else names machines by, their IDs,
	// with the names to show: the saved servers and windows, and the
	// quick connections.
	Machines []machines.Info
	// SavedCommands are the commands kept, newest first.
	SavedCommands []settings.SavedCommand
	// Shells are the shells found on this machine, and ChosenShell the
	// one new terminals start, "" for the user's own.
	// Connected are the servers connected to, by name, and Dialing the
	// ones being connected to.
	Connected []machines.ID
	Dialing   []machines.ID
	// Dropped are the machines whose connection went by itself, kept on
	// the sidebar, greyed, until cleared.
	Dropped     []machines.ID
	Shells      []ShellChoice
	ChosenShell string
	// DefaultShell is the ID of the shell a new terminal here starts:
	// ChosenShell, or the user's own as found among Shells; "" where
	// that is not known.
	DefaultShell string
	// Profiles are the shells the user described, on this computer and
	// on saved servers, in the order they were added. Each of this
	// computer's is among Shells too, once those are found.
	// ServerShells are the profile each saved server's new terminal
	// runs, by the server's ID.
	Profiles     []settings.Profile
	ServerShells map[string]string
	// NoDisconnectAsk are the machines whose Disconnect closes what is
	// open on them without asking first.
	NoDisconnectAsk []machines.ID
	// ProfileOrder is the order of each machine's profiles, by the
	// machine's ID, "" for this computer: see InOrder.
	ProfileOrder map[string][]string
	// FilesDefault is the folder each machine's files open at, as the
	// user made it, and Defaults the names of what opens by default on
	// each machine known: its shell and its folder.
	FilesDefault map[string]string
	Defaults     map[machines.ID]MachineDefaults
	// MachineFolders is how the Machines pane files the saved servers.
	MachineFolders settings.MachineFolders
	// FolderRefused is the ID of the last folder asked for that was not made, for the row it was named in to go.
	FolderRefused string
	// Found are the user's changes to the profiles kakel finds itself,
	// and which are hidden. FoundShells are the shells found here,
	// hidden ones too, by the names they are found by, and Drives the
	// drives found here, as the file manager's sidebar lists them.
	Found       []settings.FoundProfile
	FoundShells []ShellChoice
	Drives      []FoundDrive
	// HereMachine is the machine a new terminal and New Files open on,
	// from the pane in front, and HereShell the name of the shell such
	// a terminal runs on this computer: the one in front, or else the
	// default. It is "" on a server, or where it is not known.
	HereMachine machines.ID
	HereShell   string
	// MachinesUsed are the machines a pane in front was last on, the
	// latest first, since kakel started.
	MachinesUsed []machines.ID
	// ThisComputer is this computer's settings: where a new terminal
	// starts.
	ThisComputer ThisComputer
	// Favourites are the folders saved on any machine, in the user's
	// order. Locations are those saved for one machine alone, which its
	// files list under its name, and LocationOrder the order of each
	// machine's, with the folders found there, by the machine's ID: see
	// MachinePlaces.
	Favourites    []Favourite
	Locations     []Favourite
	LocationOrder map[string][]string
	// ShellSetup says new shells here are taught to say what they are
	// doing, and TermProgram what they are told the terminal is called,
	// "" for kakel's own name.
	// Shortcuts are the changes the user's shortcuts file makes to the
	// window's keys, and ShortcutsRead counts its reads; ShortcutsAgain
	// says the last read was asked for, and the window says so once it
	// has taken the file. Contents are
	// the themes' colours for the panes, when the themes were read
	// again.
	// SavedCopies are the copies kept, newest first.
	SavedCopies []settings.SavedCopy
	// Layouts are the windows saved to open again, in the order they
	// were saved.
	Layouts []settings.SavedLayout
	// SaveWindow is the window Save Layout saves from this one: this
	// window, or where it holds nothing a layout keeps, the window last
	// worked in; 0 where neither does. SaveFrom is the ID of the layout
	// that window was opened from or last saved as, for Save Layout to
	// offer its name.
	SaveWindow    int
	SaveFrom      string
	Shortcuts     []keys.Change
	ShortcutsRead uint64
	// SettingsTab is the Settings tab last asked for, by its title, or ""
	// for none in particular, and SettingsAsked counts the askings.
	SettingsTab   string
	SettingsAsked uint64
	// ShortcutsProblem says why the shortcuts file could not be read,
	// which leaves the shortcut editor unable to change it.
	ShortcutsProblem string
	// LauncherProblem says why the launcher's key asked for in the
	// shortcut editor was not taken, and LauncherTries counts those
	// asks, so the same failure twice shows twice.
	LauncherProblem string
	LauncherTries   uint64
	// See Shortcuts.
	ShortcutsAgain bool
	Contents       map[string]theme.Theme
	// Looks are the themes whole, when they were read again: for the
	// theme editor, each with its edits.
	Looks       []look.Themed
	ShellSetup  bool
	TermProgram string
	// WordStops are the characters, besides spaces, that end a word in
	// text fields, as the settings or gunim say.
	WordStops string
	// PasteCheck says a paste of several lines, or a large one, opens in
	// an editor before it reaches the pane.
	PasteCheck bool
	Bells      uint64
	// Pings counts what the window sends an echo out for, past its
	// edges.
	Pings        Pings
	SavedTunnels []settings.SavedTunnel
	Status       string
	// Notices are the latest notices, oldest first, for the window to
	// show each once.
	Notices []Notice
	// Views are the latest files to show in the viewer, oldest first,
	// for the window to open each once.
	Views []Viewed
}

// Pings counts what the window tells of, by rings out past its edges
// and by sounds, as the settings say, each time a count goes up.
// Connected and Lost are connections made and lost by themselves;
// Finished and Failed long commands and programs ending well or not;
// Calls bells rung in panes out of sight; Asks agents asking for
// something typed in panes out of sight; and Problems and Dones every
// other failure, and other work finished, such as a copy.
//
// FrontFailed and FrontFinished count long commands that finished in
// the pane in front, and FrontAsks agents asking in it; AskAgain counts
// each time an ask nobody has looked at rings again. The window tells of
// those only while another program has the keyboard, since otherwise
// the user is watching.
type Pings struct {
	Problems, Dones, Calls     uint64
	Asks, FrontAsks, AskAgain  uint64
	Connected, Lost            uint64
	Finished, Failed           uint64
	FrontFinished, FrontFailed uint64
}

// commandLong is how long a command runs before its finish is worth an
// echo: a build or a copy, rather than an ls.
const commandLong = 3 * time.Second

// commandDone sends an echo for a long command that finished in pane
// id: green for exit 0, red for any other.
func (a *app) commandDone(id string, status int) {
	w := a.ownerOf(id)
	p := a.pingsIn(w)
	front := w != nil && a.focusIn(w) == id
	countEnd(p, front, status)
}

// countEnd counts a long command or a program ending with status, in
// the pane in front of its window or not.
func countEnd(p *Pings, front bool, status int) {
	switch {
	case front && status == 0:
		p.FrontFinished++
	case front:
		p.FrontFailed++
	case status == 0:
		p.Finished++
	default:
		p.Failed++
	}
}

// problem and done have the window in front send an echo out for a
// failure, or for work finished, that is no pane's.
func (a *app) problem() { a.pingsIn(a.cur).Problems++ }
func (a *app) done()    { a.pingsIn(a.cur).Dones++ }

// pingsIn is what window w sends echoes out for: a pane's from the
// window it is in, which is where the user looks for it. A window gone
// counts nothing that is shown, nor does a hidden one: nothing of a window opened from afar rings or flashes here.
func (a *app) pingsIn(w *ownWin) *Pings {
	if w == nil || w.hidden {
		return &Pings{}
	}
	return &w.pings
}

// Notice is something to tell the user once, in a toast. Clipboard,
// when set, goes on the clipboard as it shows.
type Notice struct {
	ID          uint64
	Title, Body string
	// Kind says whether it tells of a failure, of work done, or of
	// neither.
	Kind NoticeKind
	// Icon, when set, names the icon before the title in the kind's
	// place, by its Lucide name.
	Icon string
	// Key names the notice: one shown with the key of one still showing
	// takes its place.
	Key string
	// Action names a link on the toast, and On is the intent a click on
	// it sends. A notice with buttons shows no link.
	Action string
	On     gunim.Intent
	// Buttons are the notice's buttons, the first the one it expects. A
	// notice with buttons asks: its toast stays until one of them, or
	// its close button, is clicked, and with no window open it waits
	// for the next one.
	Buttons   []NoticeButton
	Clipboard string
	// Forget has the window take Clipboard back off the clipboard in
	// half a minute, unless something else was copied since.
	Forget bool
	// Close has the window take away the toast showing with Key, and
	// show nothing.
	Close bool
	// win is the window it shows in.
	win int
	// logged is what goes in the Window Log in its place, where it names
	// a secret, which no log ever does: "" for what it says.
	logged string
}

// NoticeButton is a button of a notice that asks: its label, and the
// intent a click on it sends.
type NoticeButton struct {
	Label string
	On    gunim.Intent
}

// NoticeKind is what a notice tells of, which picks its icon.
type NoticeKind uint8

// The kinds of notice.
const (
	NoticePlain NoticeKind = iota
	NoticeWorked
	NoticeFailed
)

// Pane is one pane, as the Machines pane lists it.
type Pane struct {
	ID    string
	Title string
	// Window numbers the window it is in, among kakel's own; it is set
	// in AllPanes alone.
	Window int
	// Machine is the server the pane's shell runs on, "" for this
	// computer.
	Machine machines.ID
	// On is the machine the pane runs on when that is a server the
	// window in Machine reached, and "" for the window's own.
	On string
	// Gone is what the kakel in Machine was called, once it was removed
	// from the network: its tab still says where it ran.
	Gone string
	// Joined is the key of the share joined that the pane shows a pane
	// of, as JoinedShare.Key, and From who shares it; "" for a pane of
	// this kakel's own.
	Joined, From string
	// Kind says what the pane is: a terminal, a file manager or a reader.
	Kind string
	// Named is set once the user has named the pane, and shell is the
	// title its shell last gave it.
	Named bool
	shell string
	// Tunnel is the tunnel a tunnel's pane tells of.
	Tunnel string
	// Ended says the program in a terminal pane has ended; the pane
	// stays, asking whether to start it again.
	Ended bool
	// Rang says its program rang the bell since the user last looked.
	Rang bool
	// Asking is what an agent asks the user to type into a terminal pane,
	// for as long as it waits for it, and "" while nothing waits.
	Asking string
	// Reconnecting says the pane waits for its connection to a kakel of the user's own to come back, to show the same
	// pane there again.
	Reconnecting bool
	// Note is what the program in the pane says about itself: how far
	// along it is, and its last message.
	Note string
	// Command says the pane runs one command rather than a shell, and
	// offers to run it again when it finishes.
	Command bool
	// MaybeCommand says its title may be a command line all the same: it
	// watches a pane on another kakel that did not say it is a shell.
	MaybeCommand bool
	// ShellKind is the kind of shell a terminal pane runs, as bash or
	// PowerShell, for colouring code pasted into it. It is NoRoute for a
	// pane running a command, and for one opened through another kakel
	// window, whose shell this one cannot see.
	ShellKind shellsetup.Route
	// SplitFrom is, for a split's chooser, the pane it was split from.
	SplitFrom string
	// Becomes is, for a layout's waiting pane, the kind of pane it waits
	// to be: settings.LayoutTerminal, LayoutCommand or LayoutFiles, for
	// its icon.
	Becomes string
	// Draft says a machine's pane holds a server not saved yet.
	Draft bool
	// Row is the row a machine's pane is asked to show, and RowAt
	// counts the asks, so the same row asked for again is shown again.
	Row   string
	RowAt int
}

// Picture names the image of the pane's kind, in look.KindIcons.
func (p Pane) Picture() string {
	switch p.Kind {
	case KindFileManager:
		return "files"
	case KindReader:
		return "reader"
	case KindLog:
		return "log"
	case KindSecrets:
		return "secrets"
	case KindSettings, KindMachine:
		return "settings"
	case KindSharing:
		return "sharing"
	case KindThemeEditor:
		return "theme"
	case KindJobs:
		return "jobs"
	case KindCopies:
		return "copy"
	case KindServers:
		return "servers"
	case KindLayouts:
		return "layouts"
	case KindTunnel:
		return "tunnel"
	case KindChooser:
		return "split"
	case KindWaiting:
		// What it waits to be.
		switch p.Becomes {
		case settings.LayoutFiles:
			return "files"
		case settings.LayoutCommand:
			return "command"
		}
		return "terminal"
	}
	if p.Command {
		return "command"
	}
	return "terminal"
}

// Box is one part of what a window shows, for All Panes to draw: a
// pane, or a split of two boxes. boxOf makes it from the layout.
type Box struct {
	// Pane names the pane a leaf shows; a split has none.
	Pane string
	// ID names a split.
	ID       string
	Vertical bool
	// Share is the first box's share of the split's space.
	Share float32
	A, B  *Box
}

// Intents: what the window asks the program for.
type (
	// NewTerminal opens a shell in a pane of its own.
	NewTerminal struct{}
	// NewTab opens a tab like the one in front: a file manager at the
	// folder a file manager there shows, and otherwise a terminal. Group
	// is the group of the bar whose + asked, "" for the one with the
	// keyboard.
	NewTab struct{ Group string }
	// SplitPane splits the focused pane, and opens a shell in the new
	// half: to the right, or below with Vertical. The shell is on the
	// focused pane's machine, or on Machine with Elsewhere; Shell names
	// one of this computer's shells.
	SplitPane struct {
		Vertical  bool
		Machine   machines.ID
		Elsewhere bool
		Shell     string
		// Instead opens it in the place of that split's chooser, on the
		// machine of the pane the chooser was split from.
		Instead string
	}
	// MovePane moves Pane out of wherever it is and into a split beside
	// Beside: to the right, or below with Vertical.
	MovePane struct {
		Pane, Beside string
		Vertical     bool
		// Instead moves it into the place of that split's chooser.
		Instead string
	}
	// ChooseSplit splits the focused pane at once, to the right, or
	// below with Vertical, and puts a chooser in the new half: what goes
	// there is picked in it, and it gives its place to that.
	ChooseSplit struct{ Vertical bool }
	// ClosePane closes a pane, or the focused one when Pane is empty.
	ClosePane struct{ Pane string }
	// FocusPane gives a pane the keyboard, bringing its group on stage.
	FocusPane struct{ Pane string }
	// NextPane moves the keyboard to the next pane in the sidebar, or
	// the one before with Back.
	NextPane struct{ Back bool }
	// PopOut takes the focused pane out of its split, onto a stage of
	// its own.
	PopOut struct{}
	// SplitMoved says where the pointer left a split's divider.
	SplitMoved struct {
		Split string
		Share float32
	}
	// Exit closes the window, and every shell in it, after asking while
	// anything is open.
	Exit struct{}
	// RenamePane names a pane; its shell's titles no longer change it.
	// An empty name hands the name back to the shell.
	RenamePane struct{ Pane, Title string }
	// DialogClosed says a dialog closed without a change, so the window
	// gives the keyboard back.
	DialogClosed struct{}
	// SetPasteCheck turns on or off opening a paste of several lines,
	// or a large one, in an editor before it reaches the pane.
	SetPasteCheck struct{ On bool }
	// SetWordStops keeps the characters that end a word in text fields,
	// or with Reset, goes back to gunim's own.
	SetWordStops struct {
		Stops string
		Reset bool
	}
	// RunSavedCommand runs a command kept from before.
	RunSavedCommand struct{ Saved settings.SavedCommand }
	// OpenOn opens a terminal on Machine, "" for this computer. Login
	// opens the account's own shell on a server whose new terminal runs
	// a profile.
	OpenOn struct {
		Machine machines.ID
		Login   bool
		// Group is the group of the bar it was asked from, "" for none.
		Group string
	}
	// FilesOn opens a file manager pane on Machine, at Path, or at home
	// when Path is empty.
	FilesOn struct {
		Machine machines.ID
		Path    string
	}
	// ShowScrollback opens what a terminal pane has kept, scrollback
	// and screen, in a reader beside it, to search and copy from.
	ShowScrollback struct{ Pane string }
	// ReloadServers reads the saved servers again, for a list changed
	// by another window or by hand.
	ReloadServers struct{}
	// ClearFinished closes the panes whose programs have ended and
	// clears the tunnels that stopped.
	ClearFinished struct{}
	// FontSize makes the terminals' text a point larger, or smaller,
	// or, with no Step, the size it started at.
	FontSize struct{ Step int }
	// SetFontSize sets the terminals' font size, in logical pixels.
	SetFontSize struct{ Size float32 }
	// PickTheme draws the window, terminals and all, in a theme.
	PickTheme struct{ Name string }
	// PreviewTheme shows a theme, as picking it would, and keeps nothing:
	// the theme picker shows the one its highlight is on. Name empty
	// ends the preview, and the theme in use comes back.
	PreviewTheme struct{ Name string }
	// ConnectTo connects to a saved server by its ID, Server, or to one
	// typed as user@host:port, as a quick connection, and opens a shell
	// there. Connected already, it opens another shell. As is the ID of
	// the quick connection a typed one is made again for.
	ConnectTo struct {
		// win is the window it was asked in, once it is under way.
		win        int
		Target     string
		Server, As machines.ID
		// Quiet connects for a file manager window, which says how it
		// went: no pane of its log, no toast and no flash in kakel's
		// windows. Sign-in questions still come.
		Quiet bool
		// Only connects, and opens nothing on it: no terminal when
		// nothing else waits on the connection.
		Only bool
		// InPlace connects for a card or a machine's pane, which show
		// how it is going themselves: no pane of its log opens, and a
		// failure's toast offers the log instead.
		InPlace bool
		// NoAsk connects only when nothing has to be asked: a key or a
		// secret already open is enough, and a question fails it. For
		// a connection nobody here asked for, whose questions would
		// wait on a screen nobody is at.
		NoAsk bool
		// back is the rejoin a connection made again by itself is for,
		// which is given up once that one is.
		back *rejoin
	}
	// SaveServer saves a server, in place of the one named Under when
	// that is set. Shell is the ID of the profile its new terminal runs,
	// empty for the account's own shell.
	//
	// Pane is the draft machine pane it was added in, which becomes the
	// server's, and Connect opens a terminal on it once it is saved.
	SaveServer struct {
		Host    remote.Host
		Under   string
		Shell   string
		Pane    string
		Connect bool
	}
	// RemoveServer forgets a saved server.
	RemoveServer struct{ ID machines.ID }
	// AskAnswered answers a question: Yes and the answers, or no.
	AskAnswered struct {
		ID      uint64
		Yes     bool
		Answers []string
		// Later is what the field of Ask.Later holds, and Rows are the IDs
		// of the rows ticked in the part that is open (AskPart).
		Later string
		Rows  []string
		// Ticking says that a box was ticked, or unticked, and nothing is
		// answered yet: it comes from a question that stays.
		Ticking bool
	}
)

// app is the program side's state. It belongs to the goroutine running
// run.
type app struct {
	// c is the first window's client.
	c gunim.Client
	// out is where kakel -serve prints how to connect, nil for standard output.
	out io.Writer
	// stopWith, once set, ends the run with it as the error. endErr is what failed as kakel ended, which it ends with.
	stopWith error
	endErr   error
	// hold is the holder shells start through, and nil for none; held are the shells of it open here, and heldGone says
	// kakel has let them go as it ends.
	hold     *hold.Client
	heldMu   sync.Mutex
	held     []*hold.Pane
	heldGone bool
	// rejoins are the dropped connections being made again by themselves, by the machine: to kakels of the user's own,
	// and to servers with tunnels that connect automatically. rejoinTries are the tries a server's last one took.
	// unheard counts the connections in a row to a kakel that dropped before it said what it has open.
	rejoins     map[machines.ID]*rejoin
	rejoinTries map[machines.ID]int
	unheard     map[machines.ID]int
	// kakelAsked are the windows on kakels of the network asked for and
	// not there yet, and tabsComing the kakels whose tabs are being opened
	// here.
	kakelAsked map[machines.ID]*kakelAsk
	tabsComing map[machines.ID]*tabsComing
	// keepsReconnect says this run connected again to the kakels kept to, and keeps the list as it ends.
	// startReconnect are those of them not connected to yet.
	keepsReconnect bool
	startReconnect map[machines.ID]bool
	// keptReconnect is the list of them as last written down (reconnectMoved).
	keptReconnect []string
	// keepingAgain tries once more to write that list down, set after it couldn't be.
	keepingAgain *time.Timer
	// dials are the connections to other kakels on their way.
	dials map[machines.ID]*windowDial
	// dropWaits are the panes that ended with no status on a window of the user's own, true while they wait to hear
	// whether its whole connection dropped.
	dropWaits map[string]bool
	// removedFrom are the panes on kakels this one may not reach any
	// more, as it was removed from their network: by the pane's ID, the
	// words its end says in place of offering to reconnect.
	removedFrom map[string]string
	// heldIn is the shell at the holder each pane runs, by the pane's ID.
	heldIn map[string]string
	// tabs is what keeps kakel -serve's windows between runs.
	tabs tabsKeeper
	// lastOn are the machines a pane in front was last on, the latest
	// first.
	lastOn []machines.ID
	// wins are kakel's windows, cur the one in front, nextWin numbers
	// them, and winOf is the window each pane is in. intents carries
	// what each window asks for. openWindow opens another, and opening
	// counts those on their way.
	wins    []*ownWin
	cur     *ownWin
	nextWin int
	// fills counts the windows layouts filled in this run.
	fills      int
	intents    chan windowIn
	openWindow WindowOpener
	// openHidden opens a window that does not show on this screen, for
	// what another kakel opens here while no window of kakel shows; nil
	// opens it as openWindow does (see farwindows.go).
	openHidden WindowOpener
	// openedNames are what the connections of the kakels that opened panes here called them, by their keys.
	openedNames map[string]string
	// hiding says a hidden window is on its way, and noTraySince since when there has been no tray to find one in.
	hiding      bool
	noTraySince time.Time
	// placed, when set, says where a window is on the screen, in place
	// of asking it, for a test.
	placed func(w *ownWin) (driver.Placement, bool)
	// closedWindow hears of each window closed, for whoever opened it to
	// let it go.
	closedWindow func(*gunim.Window)
	opening      int
	// linksAt is where each pane with links runs, for its paths, which
	// its terminal looks up on a goroutine of its own.
	linksAt map[string]*atomic.Pointer[machines.ID]
	// notRun are the command panes whose connection was not made when
	// they were asked to run again, for their question to say so.
	notRun map[string]bool
	// sending counts the pasted images on their way to another
	// machine, and sendingTo names where the last went, for the status
	// line.
	sending   int
	sendingTo string
	// jobLines are what the jobs running say on the status line, and
	// saying what else is said there, by what says it.
	jobLines []string
	saying   map[string]string
	// openedFor are the panes opened here for another window, which
	// their rows say for as long as they are open.
	openedFor map[string]bool
	// openedFrom are the kakels of the network each pane opened for
	// another window was opened for, by the key it signs in with, so a
	// shell started again reaches that kakel's agent as the first did.
	openedFrom map[string]ssh.PublicKey
	// phones are the phones that opened something here, by their IDs, as
	// they last named themselves; toPhone the panes opened for one that
	// wait for its window to open, by the phone's ID, and phoneOpening
	// the phones whose window is opening (phonewindow.go).
	phones       map[string]serve.Phone
	toPhone      map[string]string
	phoneOpening map[string]bool
	// run is this run's token, which the windows connected to this one
	// are told, so a pane ID one of them kept is known to be this run's.
	// Made at random as kakel starts, and never logged.
	runToken string
	// farPanes are the panes here that watch a pane this kakel opened on
	// another window, or watches again there, by pane: what a layout
	// saved from them writes down, connected or not.
	farPanes map[string]farPane
	// claimed are the panes on other windows being watched again, or
	// attached to by hand, as the attach to each is on its way, with the
	// waiting pane that will watch it, "" for a hand attach: see claimOf.
	claimed map[string]string
	// recordEdits are what is waiting to be written of the panes layouts
	// opened on other windows, and recordWrites how often it was, for a
	// test.
	recordEdits  []func([]settings.LayoutPane) []settings.LayoutPane
	recordWrites int
	// naming are the panes opened for a layout on another window that
	// the window has not yet said what it calls, with the window: what
	// is waiting to be written is written once it has.
	naming map[string]machines.ID
	// listWaits are what waits for each window connected to to list what
	// it has open, in the order it asked: see whenListed.
	listWaits map[machines.ID][]listWait
	// turns are the copies of layouts opened whose windows have not all
	// started their slots yet, in the order they were opened: see
	// takeTurn.
	turns []*layoutTurn
	// programTitle is the title each pane's program last gave, as it
	// gave it, to name the pane again once the shells here are known.
	programTitle map[string]string
	// parked counts the file sessions relayed for another window that
	// are left waiting to end, by the connection they ride on.
	parked map[*remote.Conn]int
	// choosers are the split choosers open, by the pane each was split
	// from.
	choosers map[string]string
	// slots are a layout's waiting panes, by pane, each with what goes
	// in it; layoutDials the machines a layout started connecting to,
	// whose dial is given up once no waiting pane wants it.
	slots       map[string]*slot
	layoutDials map[machines.ID]bool
	// layoutJoins counts, by machine, the layouts waiting on a dial that
	// something else started, to tell them from the other waiters.
	layoutJoins map[machines.ID]int
	// kept is what is known of the windows of the user's other kakels, and those being opened.
	kept keptWindows
	// hopDialing are the jump hosts being signed in to on the way to
	// another machine, each with the machine whose dial does it, for a
	// second dial through the same jump host to wait for.
	hopDialing map[machines.ID]machines.ID
	// farLogs are the logs of machines beyond windows on their way here,
	// so a second ask waits for the first rather than opening another.
	farLogs map[machines.ID]bool
	// starting counts the panes on their way, a shell on a server being
	// started, which keep an empty window open for them; stayEmpty keeps
	// it open with none, as when the first pane could not be opened,
	// until one is.
	starting  int
	stayEmpty bool
	shells    *screen.Shells
	st        State
	// layout is where every window's panes stand.
	layout dock.Layout
	// staged is the release put in place of this program, which starts
	// the next time kakel does; its Version is "" for none.
	staged install.Release
	// work is the window last worked in, other than a tool window, and
	// fromTool says an intent from a tool window is being handled.
	work     *ownWin
	fromTool bool
	// next numbers the panes.
	next int
	// splits numbers the splits made, for their ids.
	// notices counts the notices made.
	notices uint64
	// viewed counts the files shown in the viewer, for each one's ID,
	// and viewing holds those being read, by machine and path.
	viewed  uint64
	viewing map[string]bool
	// ctx ends with the window. machines is every machine known and
	// what is kept on its connection, ring holds the keys unlocked so
	// far, and book is the saved servers.
	ctx      context.Context
	machines *machines.Registry
	ring     *remote.Ring
	// heldKeys are the SSH keys of the secrets the ring holds (sshkeysync.go).
	heldKeys heldKeys
	book     *remote.Book
	// replies waits for the answers to asks, by ID, and askIDs counts
	// them.
	replies map[uint64]chan AskAnswered
	// staying hears the answers to the questions that stay open, by ID.
	staying map[uint64]func(AskAnswered)
	// draftTyped are the draft machine panes with something typed in
	// them, which ask before they close.
	draftTyped map[string]bool
	// draftAsked are those whose closing is being asked about.
	draftAsked map[string]bool
	// local is this computer's filesystem, once something needs it.
	local vfs.FS
	// themes are the themes on offer, and palette the terminals' now.
	// settings is kakel's settings file, which keeps the theme
	// picked.
	themes   []look.Themed
	palette  vt.Palette
	settings *settings.Settings
	// jobs is the queue of file work, and running the jobs followed.
	jobs    *jobs.Queue
	running []*running
	// jobSeq counts the jobs, and watching is set while a goroutine
	// looks at them.
	jobSeq   int
	watching bool
	askIDs   atomic.Uint64
	// tunnels are the tunnels by ID, tunnelSeq counts them, ticking is
	// set while their notes are kept up to date, and quiet says a tick
	// changed nothing, so nothing is published.
	tunnels map[string]*tunnel.Held
	// secrets is the vault, once asked for, and secretsAt where it is
	// kept, when a test says. lastTerminal is the terminal pane that
	// last had the keyboard, for typing a secret into.
	secrets   *secrets.Vault
	secretsAt string
	// net is this kakel's network, and networkAt where networks are
	// kept, when a test says (conf.Private() otherwise).
	net   netHere
	netsh netSharedHere
	// hub is the hub this kakel runs, for its network.
	hub hubHere
	// steps are Create a network, step by step.
	steps     stepsHere
	join      joinHere
	networkAt string
	// moving is the program's hold on moving saved kakels to their cards
	// in the network (#360), and knownWindowsAt where the windows'
	// host keys are kept, when a test says.
	moving         movingIn
	knownWindowsAt string
	lastTerminal   string
	// secretEdits counts the secrets sent to a form to change, and
	// secretEditing is the one waiting for its window to show it.
	secretEdits   uint64
	secretEditing []SecretEdit
	// agents is the share of panes with an agent.
	agents agents
	// serving serves this window to others.
	serving serving
	// shares are the saved shares served, beside remote access.
	shares shareRuns
	// leaving is set while the window asks whether to close, and
	// watchingVault while an open secrets pane reads the vault again.
	leaving       bool
	watchingVault bool
	// vaultRead is the read of the secrets' files that runs off the
	// program's goroutine (readVault).
	vaultRead vaultReading
	// sync is how the synced secrets stand here (secretssync.go).
	sync secretsSync
	// goneWatches counts the times secrets-gone.json was kept, off the
	// program's goroutine too (secretsgone.go).
	goneWatches atomic.Uint64
	// hubAsked is set once hubAlone has asked, until kakel is no longer
	// alone with the hub.
	hubAsked bool
	// history is the History page's (#517).
	history map[int]*secretHistory
	// keepingHere are the IDs of items on their way to be kept on this
	// computer only: a History open on one follows it to its new ID, and
	// doesn't say it was removed meanwhile.
	keepingHere map[string]bool
	// copied is the last secret put on the clipboard, and copiedAt when.
	copied   string
	copiedAt time.Time
	// opts are what the command line asked for; fixedFont is a family
	// -font-family named, and shotErr why a -shot script gave up.
	opts      Options
	fixedFont string
	shotErr   error
	// gone says the window is on its way out, leaving with what it
	// shows; its panes close once it has gone.
	gone bool
	// paneAt is the address each pane on a server was opened at, to say
	// so when a pane is reconnected somewhere else.
	paneAt map[string]string
	// noticed is the number of the last message each pane's program
	// sent, and lastToast when the last pop-up went up.
	noticed   map[string]uint64
	lastToast time.Time
	// asksWatched are the asks for a secret whose end is waited for, to
	// show it: one wait each, however often an agent asks again.
	asksWatched map[*uiterm.SecretAsk]bool
	// askRings are the asks for a secret that ring again while nobody
	// has looked at the window they are in; see askRang.
	askRings map[*uiterm.SecretAsk]*askRing
	// families are the monospaced families found here, and keptFont
	// the one picked from the Font menu last time, taken once they are
	// found.
	families []glyph.Family
	keptFont string
	// previewing is the theme in use while the theme picker shows
	// another; empty when it shows none.
	previewing string
	// themeTrouble is what went wrong reading the themes as the window
	// opened, said once it is up.
	themeTrouble error
	// checking says a check for a newer release is on its way.
	checking bool
	// commands are what each command pane runs, to run it again.
	commands map[string]command
	// argvs are what each local pane runs, to start it again and to
	// know how to hand it an image.
	argvs map[string][]string
	// startLines are the start lines of each terminal a layout opened,
	// typed or not, so a layout saved from its window keeps them.
	startLines map[string][]string
	// linesFrom are the layout and the slot each terminal opened from a
	// layout, or saved into one, stands for, so start lines given to that
	// slot since reach the pane, and a layout saved from its window
	// keeps them.
	linesFrom map[string]layoutSlot
	// fromSlot is the layout and the slot each pane opened from a layout,
	// or saved into one, stands for, for as long as it lives: the name
	// a share keeps it by, to find it again after kakel restarts.
	fromSlot map[string]paneSlot
	// paneFills is, for each pane a layout opened, app.fills as its copy
	// of the layout was filled (slot.filled): when that copy opened, not
	// when the pane started.
	paneFills map[string]int
	// picks is what this run knows of shares' picks beyond the
	// settings: those that closed, and those found again since.
	picks sharePicks
	// farHost is the machine a pane attached from another window runs
	// on, when that is a machine the window reached rather than its own.
	farHost map[string]string
	// far remembers which paths on servers are there, for links.
	far pathsFar
	// typed is what agents typed, by pane.
	typed map[string]*typedLog
	// restarts and endings count each pane's starts again and its ends,
	// for a window that asked for one to hear how it went.
	restarts map[string]int
	endings  map[string]int
	// endCounted says the end of the run a pane holds now is counted in
	// endings; see countEnding.
	endCounted map[string]bool
	// restarting holds the panes whose program is being started again
	// on another goroutine, until it has started or failed to.
	restarting map[string]bool
	// nextShell is the command the next terminal here starts, once,
	// and nextDir the folder the next local one starts in.
	nextShell []string
	nextDir   string
	// nextFar is what the next terminal on a saved server runs, once: a
	// profile's ID, or LoginShell. farRuns is the profile each server
	// pane runs, to start it again and to open another like it.
	nextFar map[machines.ID]string
	farRuns map[string]string
	// traySet shows kakel's icon in the tray, tray is the icon as shown,
	// and handovers are the command lines kakels started meanwhile hand
	// this one.
	traySet   Tray
	tray      trayState
	handovers <-chan single.Handover
	// openLaunch opens the launcher's window, hotKeys takes its key from
	// every program, and launch is the launcher as it is.
	openLaunch LauncherOpener
	// openOverview opens All Panes' own window, monitors says what the
	// monitors are, and over is that window while it is open.
	openOverview OverviewOpener
	monitors     func() []driver.Monitor
	over         overState
	// joined are the shares this kakel joined, by guestKey, in the
	// order joinedOrder has them.
	joined      map[string]*joinedShare
	joinedOrder []string
	// mshares are the shares joined as machines, by the machine, in the
	// order mshareOrder has them (see joinedmachines.go).
	mshares     map[machines.ID]*machineShare
	mshareOrder []machines.ID
	// tellingLeft stops telling a share's host in the background that
	// this kakel left, by the machine (tellMachineLeft): joined again,
	// the seat is this kakel's again.
	tellingLeft map[machines.ID]context.CancelFunc
	// files makes the file manager's panes; serverPlaces are the servers as its places list them, read
	// off the program's goroutine, fmFiles the machines' files as it
	// reads them, and fmFavs the favourites its windows share.
	files        FileWindows
	updateWins   UpdateWindows
	serverPlaces atomic.Pointer[[]filemanager.Place]
	fmFiles      map[machines.ID]*fmFS
	fmFavs       *fmFavourites
	fmNames      atomic.Pointer[map[string]string]
	// drivesSeen are the drives the file manager's places last found
	// here, read off the program's goroutine.
	drivesSeen atomic.Pointer[[]FoundDrive]
	// fmPanes are the file manager panes, by pane, and fmRoute their file
	// managers, for the windows' goroutines to hand their intents to.
	fmPanes map[string]*fmPane
	// fmTitles are the file system and the name of the folder each file
	// manager pane said it shows last, and fmFolders the file system and
	// the folder's path, by pane, under fmTitleMu.
	fmTitleMu sync.Mutex
	fmTitles  map[string][2]string
	fmFolders map[string][2]string
	fmRoute   atomic.Pointer[[]*filemanager.Window]
	// fmRunners, when set, are the windows fmBusy asks in place of
	// fmRoute's, for a test.
	fmRunners func() []fmRunner
	hotKeys   HotKeys
	// shortcutUndo is the way back from the last edit of the shortcuts.
	shortcutUndo *shortcutUndo
	launch       launchState
	// openPrompt opens a window of its own for a question that wants
	// something typed, and prompt is that window as it is.
	openPrompt PromptOpener
	prompt     promptState
	// detected are the shells findShells found on this machine, once
	// scanned says they have been looked for, and found are those and
	// then the profiles; shellGoneSaid says the kept shell was found
	// gone, which is said once a run. looked says the search has
	// answered, which it does even when it fails.
	detected      []shellfind.Shell
	found         []shellfind.Shell
	scanned       bool
	looked        bool
	shellGoneSaid bool
	// ownShell is the ID of the user's own shell among those found.
	ownShell string
	// registerThemes names themes to the window, for reading them
	// again.
	registerThemes func([]look.Themed)
	tunnelSeq      int
	ticking        bool
	quiet          bool
	// wake hears that a shell wrote, and events carries changes from
	// the shells' goroutines to this one. wrote holds the panes whose
	// shells wrote since the windows were last told, under wroteMu.
	// sound is told which sounds play.
	sound  SoundSetter
	wake   chan struct{}
	events chan func()
	// logOwed says a connection's log has a line the windows are yet to
	// be shown.
	logOwed atomic.Bool
	wroteMu sync.Mutex
	wrote   map[string]bool
}

// OutputArrived tells a window that shells of its panes wrote: it draws
// again, and each terminal copies its screen as it does, however often
// they write. It goes as a patch, rather than as the window's state,
// which costs every window a whole update.
type OutputArrived struct{}

// tellOutput tells each window whose panes' shells wrote since it last
// heard.
func (a *app) tellOutput() {
	a.wroteMu.Lock()
	panes := a.wrote
	a.wrote = nil
	a.wroteMu.Unlock()
	told := map[*ownWin]bool{}
	for id := range panes {
		w := a.ownerOf(id)
		if w == nil || w.gone || told[w] {
			continue
		}
		told[w] = true
		_ = w.c.Patch(WindowTopic, OutputArrived{})
	}
	if len(panes) == 0 {
		return
	}
	// All Panes draws every window's panes.
	if a.over.c != nil {
		_ = a.over.c.Patch(OverviewTopic, OutputArrived{})
	}
	for _, w := range a.liveWins() {
		if w.overview && !told[w] {
			told[w] = true
			_ = w.c.Patch(WindowTopic, OutputArrived{})
		}
	}
}

func newApp(c gunim.Client, sh *screen.Shells) *app {
	a := &app{
		runToken:     newRunToken(),
		farPanes:     map[string]farPane{},
		claimed:      map[string]string{},
		naming:       map[string]machines.ID{},
		listWaits:    map[machines.ID][]listWait{},
		c:            c,
		shells:       sh,
		st:           State{FontSize: defaultFontSize, Fonts: compiledFamilies(), Font: defaultFont()},
		layout:       dock.Layout{Grouped: true},
		ring:         remote.NewRing(),
		replies:      map[uint64]chan AskAnswered{},
		draftTyped:   map[string]bool{},
		draftAsked:   map[string]bool{},
		tunnels:      map[string]*tunnel.Held{},
		agents:       agents{shares: map[string]*share{}},
		commands:     map[string]command{},
		noticed:      map[string]uint64{},
		paneAt:       map[string]string{},
		farLogs:      map[machines.ID]bool{},
		notRun:       map[string]bool{},
		choosers:     map[string]string{},
		slots:        map[string]*slot{},
		layoutDials:  map[machines.ID]bool{},
		layoutJoins:  map[machines.ID]int{},
		kept:         keptWindows{waits: map[string]*windowWait{}, missing: map[machines.ID]time.Time{}, none: map[machines.ID]bool{}},
		hopDialing:   map[machines.ID]machines.ID{},
		saying:       map[string]string{},
		openedFor:    map[string]bool{},
		rejoins:      map[machines.ID]*rejoin{},
		unheard:      map[machines.ID]int{},
		rejoinTries:  map[machines.ID]int{},
		kakelAsked:   map[machines.ID]*kakelAsk{},
		tabsComing:   map[machines.ID]*tabsComing{},
		dropWaits:    map[string]bool{},
		removedFrom:  map[string]string{},
		programTitle: map[string]string{},
		parked:       map[*remote.Conn]int{},
		linksAt:      map[string]*atomic.Pointer[machines.ID]{},
		argvs:        map[string][]string{},
		startLines:   map[string][]string{},
		linesFrom:    map[string]layoutSlot{},
		fromSlot:     map[string]paneSlot{},
		paneFills:    map[string]int{},
		farHost:      map[string]string{},
		nextFar:      map[machines.ID]string{},
		farRuns:      map[string]string{},
		typed:        map[string]*typedLog{},
		restarts:     map[string]int{},
		endings:      map[string]int{},
		endCounted:   map[string]bool{},
		restarting:   map[string]bool{},
		far:          pathsFar{known: map[string]farPath{}, asking: map[string]bool{}},
		wake:         make(chan struct{}, 1),
		events:       make(chan func(), 64),
		intents:      make(chan windowIn, 64),
	}
	a.machines = machines.New(func() *remote.Book { return a.book })
	a.addWindow(c, nil)
	return a
}

// run serves the window until it closes or ctx ends.
func (a *app) run(ctx context.Context) error {
	a.ctx = ctx
	if clientE2E != nil {
		clientE2E(a)
	}
	a.palette = vt.DefaultPalette()
	for _, t := range a.themes {
		a.st.Themes = append(a.st.Themes, t.Name)
	}
	log.Printf("kakel %s started on %s/%s", thisVersion(), runtime.GOOS, runtime.GOARCH)
	// On unless the settings say otherwise, read or not.
	a.st.PasteCheck = true
	a.st.WordStops = widget.WordStops.Default()
	a.loadSettings()
	if over := a.themeOver(); len(over) > 0 {
		// The themes went to the windows before the settings were read.
		a.themes = look.Over(a.themes, over...)
		if a.registerThemes != nil {
			a.registerThemes(a.themes)
		}
	}
	// The theme picked last time, or the first.
	if len(a.themes) > 0 {
		name := a.themes[0].Name
		if a.settings != nil {
			if picked, ok := a.settings.Theme(); ok {
				if slices.ContainsFunc(a.themes, func(t look.Themed) bool { return t.Name == picked }) {
					name = picked
				} else {
					// Said rather than swapped quietly: a window in another
					// theme with no word reads as one that forgot.
					log.Printf("the theme %q is not in the list any more, so this window is %q", picked, name)
				}
			}
		}
		a.pickTheme(name)
	}
	a.showShare()
	a.showServing()
	a.loadNetwork()
	a.scanShells()
	a.scanFonts()
	// Whether there are secrets, read off the disk and left locked.
	if _, err := a.vault(); err == nil {
		a.showVault()
	}
	if err := a.loadShortcuts(false); err != nil {
		a.failed("Couldn't read the shortcuts file", err.Error())
	}
	if a.settings != nil {
		// Windows and panes picked last run are other ones now.
		a.startShares()
	}
	switch {
	case a.opts.serve.on:
		if err := a.serveAsAsked(); err != nil {
			if a.stopWith != nil {
				a.closeAll()
				return a.stopWith
			}
			return fmt.Errorf("kakel -serve: %w", err)
		}
	case a.settings != nil && a.settings.ServeOn() && a.serving.server == nil:
		a.serveAgain()
	}
	a.netPortsShut(a.serving.server == nil)
	a.loadBook()
	a.showFavourites()
	a.moveFolders()
	a.seedFavourites()
	a.showLook()
	if a.themeTrouble != nil {
		a.failed("Couldn't read all the themes", a.themeTrouble.Error())
	}
	if err := a.applyOptions(); err != nil {
		return err
	}
	a.takeLauncherKey()
	a.startUpdates()
	a.sayCrashed()
	a.offerOldSkillRemoval()
	a.startPings()
	a.startGit()
	switch {
	case a.opts.join != "":
		a.startJoining()
	case a.opts.StartsInTray():
		a.startInTray()
	case a.opts.filesSet:
		// Started for a folder, as Windows starts it for one opened
		// anywhere: the first window holds a file manager pane there,
		// on the file Windows was likely asked to show in it.
		a.showTray()
		if err := a.filePaneOn(machines.Local, shellPick(recentFolder(), a.opts.files), Placement{}, true); err != nil {
			a.failed("Couldn't open the folder", err.Error())
			a.openFirstOrSay()
		}
	case a.opts.launcher:
		// Started for the launcher alone: no terminal with it.
		a.openLauncher()
	case a.hold != nil:
		a.openHeldOrFirst()
	default:
		a.openFirstOrSay()
	}
	if a.opts.networkJoin != "" && !a.opts.serve.on {
		a.takeNetworkJoin(a.opts)
	}
	if a.opts.join == "" && !a.opts.launcher && a.hold == nil {
		// The kakels of the user's own connected as kakel last ended
		a.reconnectAtStart()
		a.connectTunnelServers()
	}
	a.publish()
	if a.opts.shot != "" {
		list, err := parseShot(a.opts.shot)
		if err != nil {
			return fmt.Errorf("-shot: %w", err)
		}
		go a.runShot(list)
	}
	if d, ok := StressFor(); ok {
		go a.stress(ctx, d)
	}
	if startE2E != nil {
		startE2E(a)
	}
	for _, w := range a.wins {
		a.serveWin(w)
	}
	// Something found as it started ends it, as one found later does
	if a.stopWith != nil {
		a.closeAll()
		return a.stopWith
	}
	for {
		select {
		case <-ctx.Done():
			return a.stoppedFromOutside()
		case in := <-a.intents:
			if in.closed && ctx.Err() != nil {
				// Closed as kakel is stopped from outside: stopped as ctx.Done is, the holder keeping its shells
				continue
			}
			if in.closed && a.closedByDriver(in.w) {
				// The driver heard the signal first, and closed the window before kakel heard it (#381)
				log.Printf("a window closed, though kakel did not close it: kakel is stopping, and leaves its shells to kakel's shell holder")
				return a.stoppedFromOutside()
			}
			if in.closed {
				a.windowClosed(in.w)
				// The last gone, unless kept in the tray or another is on
				// its way, as the first, hidden, gives way to one shown.
				// A file manager window open keeps kakel too, and so does
				// a question in a window of its own.
				if len(a.wins) == 0 && !a.inTray() && a.opening == 0 && !a.prompted() && a.hubKeepsKakel() {
					// The hub runs here, with no tray to stay in: settle
					// asks Exit's question, and a No opens a window again.
					break
				}
				if len(a.wins) == 0 && !a.inTray() && a.opening == 0 && !a.prompted() {
					a.closeAll()
					a.leaveTray()
					return errors.Join(a.endErr, a.c.Err())
				}
				break
			}
			if a.gone || in.w.gone {
				// On its way out: nothing more is done.
				continue
			}
			if a.overviewIn(in.w, in.env.Intent) {
				break
			}
			a.front(in.w)
			a.handleFrom(in.env.Intent)
		case h, ok := <-a.handovers:
			if !ok {
				a.handovers = nil
				break
			}
			// Said not taken on the way out, so the kakel handing it over
			// runs as the one.
			take := !a.gone
			if h.Take != nil {
				h.Take(take)
			}
			if take {
				a.handover(h)
			}
		case <-a.wake:
			// Only the windows drawing those panes need to hear, and
			// none of the rest of what follows an event.
			a.tellOutput()
			continue
		case f := <-a.events:
			f()
		}
		if a.stopWith != nil {
			a.closeAll()
			return a.stopWith
		}
		if a.settle() {
			// Leaving with no window to wait for, as from the tray.
			a.closeAll()
			a.leaveTray()
			return nil
		}
		if a.gone {
			continue
		}
		if a.quiet {
			a.quiet = false
			continue
		}
		if a.kindOfPane(a.st.Focus) == KindTerminal {
			a.lastTerminal = a.st.Focus
		}
		a.setPane(a.st.Focus, func(p *Pane) { p.Rang = false })
		a.publish()
	}
}

// settle is what the run loop does after each event. Empty, and
// connecting to nothing that would open a pane, a window leaves, and the
// last one takes the program with it. Left with nothing on screen while
// the hub runs here, kakel asks Exit's question once. It reports whether
// kakel is done.
func (a *app) settle() bool {
	a.rehome()
	a.hiddenAlone()
	a.leaveIfEmpty()
	a.leaveEmpty()
	a.showPrompt()
	a.hubAlone()
	return a.nothingLeft()
}

// hubAlone asks Exit's question once each time kakel is left with no
// window, no tray, no window on its way and no question, while the hub
// keeps it running: however that came about, as a question in a window
// of its own answered Cancel after the last window closed. Without it,
// kakel would run on unseen with the hub.
func (a *app) hubAlone() {
	alone := len(a.wins) == 0 && len(a.liveWins()) == 0 && !a.inTray() && a.opening == 0 &&
		!a.prompted() && !a.leaving && a.hubKeepsKakel()
	if !alone {
		a.hubAsked = false
		return
	}
	if a.hubAsked {
		return
	}
	a.hubAsked = true
	a.hubLastWindowGone()
}

// stoppedFromOutside ends kakel stopped from outside, as by Ctrl+C where it was started, or SIGTERM: where the window
// is is kept as on any other way out. Its panes stay as they are, so the holder keeps their shells, and a kakel
// watching them hears its connection drop, not each shell end.
func (a *app) stoppedFromOutside() error {
	if !a.gone {
		a.keepPlaces()
		a.endErr = a.keepReconnect()
		a.saysWaiting()
	}
	a.takeSecretBack()
	a.hangUp()
	// The hub says goodbye, so the others try again at once.
	a.hubClose()
	a.leaveTray()
	return a.endErr
}

// closedByDriver reports whether window w closed though kakel did not let it go, in a kakel whose shells the holder
// keeps: the driver closed it, as kakel -serve is stopped. The headless driver hears SIGINT and SIGTERM itself, and
// may close the windows before kakel hears the same signal. Closed as any other window, its panes would close, and end
// their shells at the holder.
func (a *app) closedByDriver(w *ownWin) bool {
	return a.hold != nil && !w.gone && !a.gone
}

// nothingLeft reports whether kakel is done, with no window of its own
// to wait for: leaving, or with nothing else to stay for, no tray, no
// window on its way and no question.
func (a *app) nothingLeft() bool {
	return (a.gone || !a.inTray() && a.opening == 0 && !a.prompted() && !a.hubKeepsKakel()) && len(a.liveWins()) == 0 && len(a.wins) == 0
}

// startJoining starts kakel for a link to a shared window: its first
// window holds the Machines pane, where the share joined stands under
// Shared with you, and the question asks for the name to join with.
func (a *app) startJoining() {
	a.showTray()
	if err := a.joinShare(JoinShare{Link: a.opts.join, Outside: true}); err != nil {
		a.failed(failedTitle(JoinShare{}), err.Error())
		a.showServers()
	}
}

// startInTray starts kakel as it starts with the computer, or with
// nothing to do: the plain start. Into the tray, the first window,
// opened hidden, let go unseen; with no tray to start in, a window of
// its own, seen, holding a terminal.
//
// The layouts kept to open at start open then, each in a window of its
// own: the first in place of the window with the terminal, which would
// stand beside it alone, and in place of the word that kakel is in the
// tray, as the windows show where it is. One that cannot be opened is
// said, and the start goes on as with none.
func (a *app) startInTray() {
	a.showTray()
	first := a.cur
	opened, unopened := a.openAtStart()
	switch {
	case opened:
	case !a.inTray():
		a.newWindow(func() {
			a.openFirstOrSay()
			a.sayUnopened(unopened)
		})
	case len(unopened) > 0:
		// No window to say it in: one pop-up from the tray, which shows
		// one at a time, in place of the word that kakel is in the tray,
		// which waits for the next start.
		a.toast("Couldn't open the layout", strings.Join(unopened, "\n"))
	case !a.opts.tray:
		a.sayInTray()
	}
	a.letWindowGo(first)
}

// loadSettings reads kakel's settings, and takes what they keep.
func (a *app) loadSettings() {
	if path, err := settings.Path(); err == nil {
		if s, err := settings.Load(path); err == nil {
			a.settings = s
			a.st.SavedTunnels = s.Tunnels()
			a.st.SavedCommands = s.Commands()
			a.st.ChosenShell, _ = s.Shell()
			a.st.Profiles = s.Profiles()
			a.st.ServerShells = s.ServerShells()
			a.st.NoDisconnectAsk = noAskOf(s)
			a.st.ProfileOrder = s.ProfileOrder()
			a.st.FilesDefault = s.FilesDefault()
			a.st.MachineFolders = s.MachineFolders()
			a.st.Found = s.Found()
			a.mergeShells()
			a.st.ThisComputer.StartFolder = s.Local()
			a.st.ShellSetup = s.ShellSetup()
			a.st.PasteCheck = s.PasteCheck()
			a.st.TermProgram = s.TermProgram()
			a.st.WordStops = a.wordStops()
			a.st.SavedCopies = s.Copies()
			a.st.Layouts = s.Layouts()
			a.st.KeyFiles = s.Keys()
			if size, ok := s.FontSize(); ok && !a.opts.sizeSet {
				a.st.FontSize = fontSizeIn(float32(size))
			}
			a.keptFont, _ = s.FontFamily()
		} else {
			a.unreadable("the settings", path+" is repaired or removed, and kakel is started again", err)
		}
	} else {
		a.failed("Couldn't find where to keep the settings", err.Error()+"\n\nNothing changed is kept.")
	}
}

// loadBook reads the saved servers.
func (a *app) loadBook() {
	if path, err := remote.BookPath(); err == nil {
		if b, err := remote.LoadBook(path); err == nil {
			a.book = b
			a.st.Saved = b.Hosts()
			a.giveSavedIDs()
		} else {
			a.unreadable("the server list", path+" is repaired or removed, and the list read again", err)
		}
	} else {
		a.failed("Couldn't find where to keep the server list", err.Error()+"\n\nNothing changed is kept.")
	}
}

// unreadable says that what, a file of kakel's, could not be read, and
// that nothing is written to it until what until says: a file kakel
// cannot read is not one to write over.
func (a *app) unreadable(what, until string, err error) {
	a.failed("Couldn't read "+what, err.Error()+"\n\nNothing changed is kept until "+until+".")
}

// errUnderOtherName is why nothing opens on a machine that was
// connected to under another name than the one asked for: said, rather
// than connected to again and again.
var errUnderOtherName = errors.New("the connection was made under another name. Open a terminal on it from the Machines pane")

// reason is err as a pane or a notice gives the reason for a failure: a
// sentence, with a capital and a full stop.
func reason(err error) string {
	s := strings.TrimSpace(words.UpperFirst(err.Error()))
	if s != "" && !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

// errNoSettings refuses a change to what is saved while the settings
// could not be read: a file kakel cannot read is not one to write over.
var errNoSettings = errors.New("the settings could not be read, so nothing can be saved")

// keep says when something could not be kept for next time.
func (a *app) keep(what string, err error) {
	if err != nil {
		a.failed("Couldn't keep "+what+" for next time", err.Error())
		if a.opts.serve.on {
			// Nobody sees the toast under kakel -serve: it ends, with the error
			a.stopWith = fmt.Errorf("kakel -serve: keep %s: %w", what, err)
		}
	}
}

// failedTitle heads what is said when in could not be done, with what
// was being done: "Couldn't change the theme" says more than that
// something did not work.
func failedTitle(in gunim.Intent) string {
	switch in := in.(type) {
	case NewTerminal, OpenOn, OpenShellNamed, OpenDefaultShell:
		return "Couldn't open a terminal"
	case SplitPane:
		return "Couldn't split the pane"
	case PickTheme:
		return "Couldn't change the theme"
	case PickFont:
		return "Couldn't change the font"
	case ConnectTo:
		return "Couldn't connect"
	case ConnectWindow, AttachWindow:
		return "Couldn't connect to the other kakel"
	case JoinShare, RejoinShare:
		return "Couldn't join the share"
	case LeaveShare:
		return "Couldn't leave the share"
	case OpenShared, ArrangeLikeHost, FollowHost:
		return "Couldn't open the shared pane"
	case OpenSharedFolder:
		return "Couldn't open the shared folder"
	case Disconnect, DisconnectWindow:
		return "Couldn't disconnect"
	case OpenFiles, FilesOn:
		return "Couldn't open the files"
	case DropFiles:
		return "Couldn't take the files dropped"
	case SaveProfile:
		return "Couldn't save the profile"
	case RemoveProfile:
		return "Couldn't remove the profile"
	case SaveFound:
		return "Couldn't save the profile"
	case HideFound:
		return "Couldn't hide or show the profile"
	case ShowMachine:
		return "Couldn't open the machine's settings"
	case SetDefaultProfile:
		return "Couldn't make it the default"
	case ConnectMachine:
		return "Couldn't connect"
	case SetDisconnectAsk:
		return "Couldn't save whether to ask before disconnecting"
	case ReorderProfiles:
		return "Couldn't save the order of the profiles"
	case SetDefaultFiles:
		return "Couldn't make it the default"
	case NewMachineFolder:
		return "Couldn't create the folder"
	case RenameMachineFolder:
		return "Couldn't rename the folder"
	case MoveMachineFolder:
		return "Couldn't move the folder"
	case RemoveMachineFolder:
		return "Couldn't remove the folder"
	case RestoreMachineFolder:
		return "Couldn't restore the folder"
	case FileMachines:
		return "Couldn't move it to the folder"
	case SetMachineSize:
		return "Couldn't change the card's size"
	case ShutMachineFolder:
		return "Couldn't expand or collapse the folder"
	case PickMachinesView:
		return "Couldn't save the Machines pane's view"
	case ReorderPlaces:
		return "Couldn't save the order of the folders"
	case ForgetCommand:
		return "Couldn't remove the command"
	case ForgetCopy:
		return "Couldn't remove the copy"
	case ForgetTunnel:
		return "Couldn't remove the tunnel"
	case SaveTunnel, AddTunnel, EditTunnel:
		return "Couldn't save the tunnel"
	case SaveFavourite:
		if in.Location {
			return "Couldn't save the location"
		}
		return "Couldn't save the favourite"
	case RemoveFavourite:
		if in.Location {
			return "Couldn't remove the location"
		}
		return "Couldn't remove the favourite"
	case SetLauncherKey:
		return "Couldn't change the launcher's key"
	case EditShortcut:
		return "Couldn't change the shortcut"
	case RestoreShortcuts:
		return "Couldn't undo the change to the shortcuts"
	case SetLauncherFiles:
		return "Couldn't save where files open"
	case InstallKakel:
		return "Couldn't install kakel"
	case AllowKey:
		return "Couldn't add the key"
	case DisallowKey:
		return "Couldn't remove the key"
	case SetUpdates, SetBeta:
		return "Couldn't keep the update setting"
	case SaveLook:
		return "Couldn't keep the settings"
	case ToggleAutostart:
		return "Couldn't change whether kakel starts with the computer"
	case ToggleFolders:
		return "Couldn't change whether folders open with kakel"
	case PasteImageAsFile, PasteImage:
		return "Couldn't paste the image"
	case SaveServer:
		return "Couldn't save the server"
	case ImportSSHConfig:
		return "Couldn't import the SSH config"
	case RemoveServer:
		return "Couldn't remove the server"
	case OpenTunnel, OpenSavedTunnel:
		return "Couldn't open the tunnel"
	case CloseTunnel:
		return "Couldn't close the tunnel"
	case RunCommand, RunSavedCommand:
		return "Couldn't run the command"
	case StartServing:
		return "Couldn't turn on " + settings.EverythingShare
	case StopServing:
		return "Couldn't turn off " + settings.EverythingShare
	case ShareThisWindow:
		return "Couldn't share the window"
	case NewRelayCode:
		return "Couldn't make a new code"
	case CopyRelayLink:
		return "Couldn't copy the link"
	case SetRelayProxy:
		return "Couldn't set the proxy"
	case SetTunnelsConnect:
		return "Couldn't change what ssh tunnels may connect"
	case SharePane, UnsharePane, NewAgentShare, StopSharing:
		return "Couldn't change what is shared"
	case ShowScrollback:
		return "Couldn't show the scrollback"
	case MakeKey:
		return "Couldn't create the key"
	case RemoveSavedKey:
		return "Couldn't remove the saved key"
	case AddSavedKey:
		return "Couldn't add the saved key"
	case RunSavedCopy, RepeatJob:
		return "Couldn't copy"
	case SaveLayout:
		return "Couldn't save the layout"
	case RenameLayout:
		return "Couldn't rename the layout"
	case SaveStartLines:
		return "Couldn't save the start lines"
	case SetLayoutAtStart:
		return "Couldn't change whether the layout opens at start"
	case RemoveLayout:
		return "Couldn't remove the layout"
	case RestoreLayout:
		return "Couldn't restore the layout"
	case OpenLayout:
		return "Couldn't open the layout"
	}
	return "That didn't work"
}

// stayIfEmpty keeps an empty window open, for what went wrong opening
// its pane to be read: the log that was its one pane closed as the
// connection was made.
func (a *app) stayIfEmpty() {
	if len(a.st.Panes) == 0 {
		a.stayEmpty = true
	}
}

// openFirstOrSay opens the first pane. One that cannot be opened
// leaves the window there, saying why, for a pane to be opened another
// way: started from a desktop icon, a program that closed at once would
// say nothing at all.
func (a *app) openFirstOrSay() {
	if err := a.openFirst(); err != nil {
		a.failed("Couldn't open the first pane", err.Error())
		a.stayEmpty = true
	}
}

// leaveIfEmpty ends the program once it is empty and idle, or in the
// tray lets its windows go and stays. The hub running here keeps it as
// the tray does: once its windows have gone, hubAlone asks Exit's
// question rather than end the hub unasked.
func (a *app) leaveIfEmpty() {
	if !a.emptyAndIdle() {
		return
	}
	if !a.inTray() && !a.hubKeepsKakel() {
		a.leave()
		return
	}
	for _, w := range a.liveWins() {
		a.letWindowGo(w)
	}
}

// emptyAndIdle reports whether the program has no pane and none on its
// way, and so leaves: nothing connecting, no window or shell opening,
// no file manager window open, no window kakel is a guest in, and not
// kept open, as after the first pane failed or under kakel -serve.
func (a *app) emptyAndIdle() bool {
	return len(a.st.Panes) == 0 && len(a.st.Asks) == 0 && len(a.machines.Dialing()) == 0 && a.opening == 0 && a.starting == 0 && !a.stayEmpty &&
		a.launch.c == nil && !a.launch.opening && !a.opts.serve.on
}

func (a *app) publish() {
	if a.files != nil {
		a.notePlaces()
	}
	a.forgetUnused()
	a.keepFocusShown()
	a.keptMoved()
	a.reconnectMoved()
	a.shareWaited()
	a.tellMirrors()
	a.nameWindows()
	a.tellJoinedFocus()
	a.tellMachineShareFocus()
	a.noteMachineUsed()
	a.st.Machines = a.machines.Infos()
	a.notePanes()
	a.st.Joined = a.joinedState()
	st := a.st
	st.Panes = slices.Clone(a.st.Panes)
	st.AllPanes = a.allPanes()
	st.AgentOffer = a.agentOffer()
	st.Sharing = a.sharingNotes(st.Sharing)
	st.Guests = a.paneGuests()
	st.Overview = a.overview()
	st.Overviewing, st.OverviewAlone = a.overviewOpen(), a.overviewAlone()
	a.noteWork()
	if !a.gone {
		a.showTray()
		a.publishLauncher()
		a.publishOverview()
	}
	st.InTray = a.trayWanted()
	st.LauncherKey = a.launcherKey()
	st.LauncherFiles = a.launcherFiles()
	st.Working = ""
	if a.work != nil && !a.work.gone {
		st.Working = a.focusIn(a.work)
	}
	st.Notices = slices.Clone(a.st.Notices)
	st.Views = slices.Clone(a.st.Views)
	st.Asks = slices.Clone(a.st.Asks)
	st.Saved = slices.Clone(a.st.Saved)
	st.Themes = slices.Clone(a.st.Themes)
	st.Tunnels = slices.Clone(a.st.Tunnels)
	st.Jobs = slices.Clone(a.st.Jobs)
	st.Accounts = slices.Clone(a.st.Accounts)
	st.Logs = make(map[machines.ID]*logs.Lines, len(st.Accounts))
	st.LogEnds = make(map[machines.ID]int64, len(st.Accounts))
	for _, m := range st.Accounts {
		if l := a.machines.Get(m).Log; l != nil {
			st.Logs[m], st.LogEnds[m] = l, l.End()
		}
	}
	st.Agents = slices.Clone(a.st.Agents)
	st.Serving.Clients = slices.Clone(a.st.Serving.Clients)
	st.Serving.Allowed = slices.Clone(a.st.Serving.Allowed)
	st.Windows = slices.Clone(a.st.Windows)
	st.SavedCommands = slices.Clone(a.st.SavedCommands)
	st.Shells = slices.Clone(a.st.Shells)
	st.Profiles = slices.Clone(a.st.Profiles)
	st.ServerShells = maps.Clone(a.st.ServerShells)
	st.NoDisconnectAsk = slices.Clone(a.st.NoDisconnectAsk)
	st.ProfileOrder = maps.Clone(a.st.ProfileOrder)
	st.FilesDefault = maps.Clone(a.st.FilesDefault)
	st.MachineFolders = a.st.MachineFolders.Clone()
	st.Defaults = a.machineDefaults()
	st.Found = slices.Clone(a.st.Found)
	st.FoundShells = slices.Clone(a.st.FoundShells)
	st.Drives = slices.Clone(a.st.Drives)
	st.Locations = slices.Clone(a.st.Locations)
	st.LocationOrder = maps.Clone(a.st.LocationOrder)
	st.DefaultShell = a.defaultShell()
	st.HereMachine, st.HereShell = a.filesKey(a.st.Focus), a.shellHere()
	st.MachinesUsed = slices.Clone(a.lastOn)
	st.SavedCopies = slices.Clone(a.st.SavedCopies)
	st.Layouts = slices.Clone(a.st.Layouts)
	st.WindowNames = a.windowNames()
	st.KeptWindows = a.keptWindowList()
	st.Connected = a.machines.Connected()
	st.Dialing = a.machines.Dialing()
	st.Dropped = a.machines.Dropped()
	a.tellServed()
	a.tellWindowsTunnels()
	st.SavedTunnels = slices.Clone(a.st.SavedTunnels)
	st.Layout = a.layout.Clone()
	st.Secrets.Waiting = a.waitingForSecret()
	st.Secrets.TypeInto, st.Secrets.TypeIntoTitle = a.typeTarget()
	st.Secrets.Editing = slices.Clone(a.secretEditing)
	st.Secrets.KeyForm = a.heldKeys.answer
	for _, w := range a.wins {
		if !w.gone {
			_ = w.c.Publish(WindowTopic, a.stateFor(w, st))
		}
	}
	// After the state that gives each its place.
	a.showFilePanes()
	a.keepServerTabs()
}

func (a *app) handle(in gunim.Intent) {
	// A History page goes with its window's Secrets tab, however that
	// goes: closed, or moved to another window.
	defer a.historiesGone()
	if a.handleTab(in) || a.handleOverview(in) || a.handleServers(in) || a.handleSharing(in) || a.handleNetwork(in) || a.handleShared(in) || a.handleSecretsSync(in) || a.secretsHistoryIntent(in) {
		return
	}
	var err error
	switch in := in.(type) {
	case NewTerminal:
		err = a.openTerminal(Placement{})
	case NewTab:
		if !a.newFilePaneLike(a.st.Focus) {
			err = a.openTerminal(Placement{Group: in.Group})
		}
	case SplitPane:
		err = a.split(in)
	case ChooseSplit:
		a.chooseSplit(in)
	case MovePane:
		a.movePane(in)
	case ClosePane:
		id := in.Pane
		if id == "" {
			id = a.st.Focus
		}
		if !a.endThere(id) {
			a.closePane(id)
		}
	case FocusPane:
		if a.has(in.Pane) {
			a.focusRaised(in.Pane)
		}
	case WindowFocused:
		// In front already, as it asked.
	case AsksSeen:
		a.asksSeen(in.Panes)
	case CloseWindow:
		a.closeWindow(a.cur)
	case PaneToWindow:
		a.moveToWindow(in.Pane, a.cur)
	case PaneToNewWindow:
		a.paneToNewWindow(in)
	case OpenKeptWindow:
		err = a.openKeptWindow(in)
	case TakeOffered:
		a.takeOffered(in)
	case OpenServerWindow:
		err = a.openServerWindow(in)
	case RenameWindow:
		err = a.renameOwnWindow(in)
	case RenameServerWindow:
		err = a.renameServerWindow(in)
	case ShowWindow:
		if w := a.winByID(in.Window); w != nil && !w.gone {
			a.raise(w)
			a.front(w)
		}
	case NextPane:
		a.nextPane(in.Back)
	case PopOut:
		a.popOut()
	case SplitMoved:
		a.layout.SetShare(in.Split, in.Share)
	case Exit:
		a.askToQuit()
	case RenamePane:
		for i := range a.st.Panes {
			if p := &a.st.Panes[i]; p.ID == in.Pane {
				p.Named = in.Title != ""
				p.Title = in.Title
				if !p.Named {
					p.Title = p.shell
				}
			}
		}
	case PreviewTheme:
		a.previewTheme(in.Name)
	case PickTheme:
		// Picked, the preview is over: what it showed is what is on.
		a.previewing = ""
		// Written down once it is on: a theme not in the list is not
		// one to come back to.
		if !a.pickTheme(in.Name) {
			err = fmt.Errorf("there is no theme called %q", in.Name)
			break
		}
		if a.settings != nil {
			if err := a.settings.PutTheme(in.Name); err != nil {
				a.failed("Couldn't keep the theme for next time", err.Error())
			}
		}
	case SetFontSize:
		a.st.FontSize = fontSizeIn(in.Size)
		if a.settings != nil {
			if err := a.settings.PutFontSize(float64(a.st.FontSize)); err != nil {
				a.failed("Couldn't keep the font size for next time", err.Error())
			}
		}
	case SetServeAtStart:
		if a.settings != nil {
			err = a.settings.PutServeAtStart(in.When)
		}
		a.showServing()
	case SetServeDefaults:
		if a.settings != nil {
			reach := settings.ReachHere
			if in.Anywhere {
				reach = settings.ReachAnywhere
			}
			err = a.settings.PutServe(in.Port, reach)
		}
		a.showServing()
	case FontSize:
		size := defaultFontSize
		if in.Step != 0 {
			size = fontSizeIn(a.st.FontSize + float32(in.Step))
		}
		a.st.FontSize = size
		if a.settings != nil {
			if err := a.settings.PutFontSize(float64(size)); err != nil {
				a.failed("Couldn't keep the font size for next time", err.Error())
			}
		}
	case PickFont:
		err = a.pickFont(in.Name)
	case ConnectTo:
		err = a.connect(in)
	case OpenFiles:
		err = a.openFiles()
	case SaveServer:
		err = a.saveServer(in)
		// A machine shown to the other kakels is shown as saved now.
		a.netShowSync()
	case ImportSSHConfig:
		err = a.importSSHConfig()
	case RemoveServer:
		err = a.removeServer(in.ID)
		a.netShowSync()
	case AskAnswered:
		if a.stayAnswered(in) {
			break
		}
		if reply, ok := a.replies[in.ID]; ok {
			a.dropAsk(in.ID)
			reply <- in
		}
	case OpenTunnel:
		err = a.openTunnel(in)
	case OpenSavedTunnel:
		err = a.openSavedTunnel(in.Saved)
	case CloseTunnel:
		err = a.closeTunnel(in.ID)
	case WatchTunnel:
		a.watchTunnel(in)
	case ShowTunnel:
		a.showTunnel(in.ID)
	case ShowSecrets:
		a.showSecretsPane(func(string) {})
	case ShowSecretsChange:
		a.showSecretsChange()
	case UnlockSecrets:
		a.withSecrets("Couldn't open the secrets", func(*secrets.Vault) error { return nil })
	case LockSecrets:
		a.lockSecrets()
	case DismissSecretsNotice:
		a.dismissSecretsNotice()
	case SetSecretsLockAfter:
		a.setSecretsLockAfter(in.After)
	case PutSecret:
		a.putSecret(in)
	case AddSSHKey:
		a.addSSHKey(in)
	case SaveSSHKeyAs:
		a.saveSSHKeyAs(in)
	case ChangeSSHKey:
		a.changeSSHKey(in)
	case KeepSSHKeyHere:
		a.keepKeyHere(in.ID)
	case RemoveSecret:
		a.removeSecrets("Couldn't remove the secret", []string{in.ID})
	case RemoveSecrets:
		a.removeSecrets("Couldn't remove the secrets", in.IDs)
	case CopySecret:
		a.copySecret(in.ID)
	case TypeSecret:
		a.typeSecret(in.ID, in.Into)
	case EditSecret:
		a.editSecret(in.ID)
	case SecretEditShown:
		a.secretEditShown(in.Seq)
	case RevealSecret:
		a.revealSecret(in.ID)
	case AddSecretsKey:
		a.addSecretsKey()
	case RemoveSecretsKey:
		a.removeSecretsKey(in.Fingerprint)
	case AddSecretsPassphrase:
		a.addSecretsPassphrase(in.Passphrase)
	case ExportSecrets:
		a.exportSecrets(in)
	case ImportSecrets:
		a.importSecrets(in)
	case SharePane:
		err = a.sharePane(in.Share, in.Pane)
	case UnsharePane:
		err = a.unsharePane(in.Share, in.Pane)
	case NewAgentShare:
		err = a.newAgentShare(in.Pane)
	case StopSharing:
		err = a.stopSharing()
	case SetAgentMay:
		a.setAgentMay(in)
	case CopyAgentPrompt:
		a.copyAgentPrompt(in.Share, in.Host, in.Kakel)
	case CopyAgentSetup:
		a.copyAgentSetup(in.Share, in.Host, in.Kakel)
	case StartServing:
		err = a.startServing(in)
		a.st.Serving.Tries++
	case StopServing:
		err = a.stopServing()
	case NewRelayCode:
		err = a.newRelayCode()
	case CopyRelayLink:
		err = a.copyRelayLink()
	case SetRelayProxy:
		err = a.setRelayProxy(in.Proxy)
	case SetTunnelsConnect:
		if a.settings == nil {
			err = errors.New("the settings could not be read, so this cannot be kept")
			break
		}
		err = a.settings.PutTunnelsConnect(in.On)
		a.showServing()
	case ShareThisWindow:
		err = a.shareThisWindow(in.Window)
	case StopSharingWindow:
		a.stopSharingWindow(in.Window)
	case DisconnectClients:
		err = a.disconnectClients()
	case DisconnectClient:
		err = a.disconnectClient(in)
	case SetShareSizeBy:
		err = a.setShareSizeBy(in)
	case ClearMachine:
		a.clearMachine(in.ID)
	case ConnectWindow:
		err = a.connectWindow(in)
	case JoinShare:
		err = a.joinShare(in)
	case LeaveShare:
		err = a.leaveShare(in.Share)
	case RejoinShare:
		err = a.rejoinShare(in.Share)
	case ForgetShare:
		a.forgetShare(in.Share)
	case OpenShared:
		err = a.openShared(in.Share, in.Pane, Placement{})
	case OpenSharedFolder:
		err = a.openSharedFolder(in.Share)
	case ArrangeLikeHost:
		err = a.arrangeLikeHost(in.Share)
	case FollowHost:
		err = a.setFollowHost(in.Share, in.On)
	case OpenShareInBrowser:
		a.openShareInBrowser(in.Share)
	case DisconnectWindow:
		err = a.disconnectWindow(in.ID)
	case AttachWindow:
		err = a.attachWindow(in)
	case Disconnect:
		err = a.disconnect(in.Machine)
	case ShowLog:
		a.showLog(in.Machine)
	case ShowJobs:
		a.showJobsPane()
	case CancelJob:
		a.cancelJob(in.ID)
	case ClearJobs:
		a.clearJobs(true)
		a.showJobs()
	case DropJob:
		a.running = slices.DeleteFunc(a.running, func(r *running) bool { return r.id == in.ID && r.ended })
		a.showJobs()
	case RunCommand:
		err = a.runCommand(in)
	case RunSavedCommand:
		err = a.runSavedCommand(in.Saved)
	case OpenShellNamed:
		if p, ok := a.serverProfile(in.ID); ok {
			err = a.open(a.runNextOn(p), Placement{})
			break
		}
		argv := a.shellCommand(in.ID)
		if argv == nil {
			err = fmt.Errorf("this computer has no shell called %q", in.ID)
			break
		}
		a.nextShell = argv
		err = a.open("", Placement{})
	case SetPasteCheck:
		a.st.PasteCheck = in.On
		if a.settings != nil {
			err = a.settings.PutPasteCheck(in.On)
		}
	case SetWordStops:
		if a.settings != nil {
			err = a.settings.PutWordStops(in.Stops, !in.Reset)
		}
		a.st.WordStops = a.wordStops()
		// Every theme again, with the stops over it, and the window's
		// own taken again so its fields have them.
		a.readThemes()
	case SetTermProgram:
		a.st.TermProgram = strings.TrimSpace(in.Called)
		if a.settings != nil {
			err = a.settings.PutTermProgram(a.st.TermProgram)
		}
	case PickShell:
		err = a.pickShell(in.ID)
	case SaveProfile:
		err = a.saveProfile(in.Profile)
	case RemoveProfile:
		err = a.removeProfile(in.ID)
	case SaveFound:
		err = a.saveFound(in.Found)
	case HideFound:
		err = a.hideFound(in)
	case ShowMachine:
		err = a.showMachine(in.Machine, in.Row)
	case AddServer:
		a.addServer()
	case DraftTyped:
		a.draftTyped[in.Pane] = in.Typed
	case SetDefaultProfile:
		err = a.setDefaultProfile(in)
	case SetDisconnectAsk:
		err = a.setDisconnectAsk(in)
	case ReorderProfiles:
		err = a.reorderProfiles(in)
	case SetDefaultFiles:
		err = a.setDefaultFiles(in)
	case NewMachineFolder:
		err = a.newMachineFolder(in)
	case RenameMachineFolder:
		err = a.renameMachineFolder(in)
	case MoveMachineFolder:
		err = a.moveMachineFolder(in)
	case RemoveMachineFolder:
		err = a.removeMachineFolder(in)
	case RestoreMachineFolder:
		err = a.restoreMachineFolder(in)
	case FileMachines:
		err = a.fileMachines(in)
	case SetMachineSize:
		err = a.setMachineSize(in)
	case ShutMachineFolder:
		err = a.shutMachineFolder(in)
	case PickMachinesView:
		err = a.pickMachinesView(in)
	case ReorderPlaces:
		err = a.reorderPlaces(in)
	case ConnectMachine:
		err = a.connectMachine(in.Machine)
	case MachineRowShown:
		a.setPane(in.Pane, func(p *Pane) { p.Row = "" })
	case ForgetCommand:
		err = a.forgetCommand(in.Saved)
	case ForgetTunnel:
		err = a.forgetTunnel(in.Saved)
	case SaveTunnel:
		err = a.saveTunnel(in.Saved)
	case AddTunnel:
		err = a.addTunnel(in)
	case EditTunnel:
		err = a.editTunnel(in)
	case SaveFavourite:
		err = a.saveFavourite(in)
	case RemoveFavourite:
		err = a.removeFavourite(in)
	case OpenDefaultShell:
		if err = a.pickShell(""); err == nil {
			err = a.open("", Placement{})
		}
	case OpenOn:
		if in.Login && in.Machine != "" {
			a.nextFar[in.Machine] = LoginShell
		}
		err = a.open(in.Machine, Placement{Group: in.Group})
	case FilesOn:
		err = a.filesOn(in.Machine, in.Path)
	case OpenFilesOn:
		if in.NewTab {
			err = a.filePaneOn(in.Machine, in.Path, Placement{Group: in.Group}, false)
		} else {
			err = a.filesOn(in.Machine, in.Path)
		}
	case OpenFileManager:
		err = a.openFileManager(in.Machine, in.Path)
	case ReloadShortcuts:
		err = a.loadShortcuts(true)
	case WriteShortcuts:
		err = a.writeShortcuts(in.Bindings)
	case EditShortcut:
		err = a.editShortcut(in.Op, in.BuiltIn)
	case RestoreShortcuts:
		err = a.restoreShortcuts()
	case ReloadThemes:
		a.reloadThemes()
	case WriteThemeFile:
		err = a.writeThemeFile()
	case SaveThemeEdits:
		err = a.saveThemeEdits(in)
	case CheckUpdates:
		a.checkUpdates()
	case AllowKey:
		err = a.allowKey(in)
	case DisallowKey:
		err = a.disallowKey(in)
	case ShowWhatsNew:
		err = a.showWhatsNew(in.From)
	case ShowReadyUpdate:
		a.showReadyUpdate()
	case RestartIntoUpdate:
		err = a.restartIntoUpdate()
	case ShowAbout:
		err = a.showAbout()
	case NoTextToPaste:
		a.noTextToPaste()
	case ClipboardUnreadable:
		a.failed("Couldn't read the clipboard", in.Why)
	case gunim.ClipboardFailed:
		a.failed("Couldn't copy to the clipboard", words.UpperFirst(strings.TrimPrefix(in.Reason, "glfw: "))+".")
	case MakePortable:
		a.makePortable()
	case MakeKey:
		err = a.makeKey(in)
	case LockKeys:
		a.lockKeys()
	case RemoveSavedKey:
		err = a.removeSavedKey(in.Path)
	case AddSavedKey:
		err = a.addSavedKey(in.Path)
	case ShowTyped:
		err = a.showTyped(in.Pane)
	case RepeatJob:
		err = a.repeatJob(in.ID)
	case SaveCopy:
		err = a.saveCopy(in)
		a.showJobs()
	case RunSavedCopy:
		err = a.runSavedCopy(in.Saved)
	case ForgetCopy:
		err = a.forgetCopy(in.Saved)
	case ShowCopies:
		a.showCopies()
	case SaveLayout:
		var l settings.SavedLayout
		var left leftOut
		var replaced bool
		if l, left, replaced, err = a.saveLayout(in); err == nil {
			a.sayLayoutSaved(l, replaced, left)
		}
	case RenameLayout:
		err = a.renameLayout(in)
	case SaveStartLines:
		err = a.saveStartLines(in)
	case SetLayoutAtStart:
		err = a.setLayoutAtStart(in)
	case RemoveLayout:
		err = a.removeLayout(in.ID)
	case RestoreLayout:
		err = a.restoreLayout(in)
	case ShowLayouts:
		a.showLayouts()
	case OpenLayout:
		err = a.openLayout(in.ID)
	case RetryWaiting:
		a.retryWaiting(in.Pane)
	case ReadAgain:
		if r, ok := a.st.Readers[in.Pane]; ok {
			// A scrollback is read off its pane again, as it stands now,
			// while the pane is there to read.
			if t := a.terminal(r.Of); t != nil {
				r.Lines = scrollbackText(t)
			}
			r.Seq++
			a.setReader(in.Pane, r)
		}
	case SaveLines:
		a.saveLines(in)
	case AskAction:
		err = a.askAction(in)
	case DropFiles:
		err = a.dropFiles(in)
	case PasteImageAsFile:
		err = a.pasteImage(in.Pane, true)
	case PasteImage:
		err = a.pasteImage(in.Pane, false)
	case ViewLink:
		a.viewLink(in)
	case ShowScrollback:
		err = a.showScrollback(in.Pane)
	case ReloadServers:
		err = a.reloadServers()
	case ClearFinished:
		a.clearFinished()
	case OpenLauncher:
		a.openLauncher()
	case InstallKakel:
		err = a.installKakel(in)
	case SetUpdates:
		err = a.setUpdates(in.What)
		a.showUpdate()
	case SetBeta:
		err = a.setBeta(in.On)
		a.showUpdate()
	case SaveLook:
		err = a.saveLook(in)
	case ToggleAutostart:
		err = a.toggleAutostart()
		a.showUpdate()
	case ToggleFolders:
		err = a.toggleFolders()
		a.showUpdate()

	case SetLauncherKey:
		err = a.setLauncherKey(in.Key)
		if in.InRow {
			// Said on the row it was asked on, and written down as every
			// failure is.
			a.st.LauncherTries++
			a.st.LauncherProblem = ""
			if err != nil {
				log.Printf("%s: %v", failedTitle(in), err)
				a.st.LauncherProblem, err = words.UpperFirst(err.Error())+".", nil
			}
		}
	case SetLauncherFiles:
		if a.settings != nil {
			err = a.settings.PutLauncherFiles(in.Where)
		}
	case ToggleTray:
		if a.settings != nil {
			if err := a.settings.PutTray(!a.settings.Tray()); err != nil {
				a.failed("Couldn't keep the tray for next time", err.Error())
			}
		}
		a.showTray()

	case DialogClosed:
	}
	if err != nil {
		a.failed(failedTitle(in), err.Error())
	}
}

// notify tells the user something, once, in a toast.
func (a *app) notify(title, body, clip string) { a.notice(NoticePlain, title, body, clip) }

// worked tells the user that something they asked for is done.
func (a *app) worked(title, body, clip string) { a.notice(NoticeWorked, title, body, clip) }

// failed tells the user that something went wrong, and why.
func (a *app) failed(title, why string) { a.notice(NoticeFailed, title, why, "") }

// notice tells the user something, once, in a toast of its kind.
func (a *app) notice(kind NoticeKind, title, body, clip string) {
	a.post(Notice{Title: title, Body: body, Kind: kind, Clipboard: clip})
}

// secretNotice is notice for one that names a secret: logged is what the
// Window Log says instead, which names none.
func (a *app) secretNotice(kind NoticeKind, title, body, logged string) {
	a.post(Notice{Title: title, Body: body, Kind: kind, logged: logged})
}

// post shows n in the window in front, numbered after the last.
func (a *app) post(n Notice) { a.postIn(a.frontID(), n) }

// postIn shows n in window win, or in the window in front where win has
// gone.
func (a *app) postIn(win int, n Notice) {
	if w := a.winByID(win); w == nil || w.gone {
		win = a.frontID()
	}
	// Into the Window Log too, where it stays once the toast has gone:
	// a failure is read again there, or copied. What it puts on the
	// clipboard is not: that may be a secret.
	switch {
	case n.logged != "":
		log.Print(n.logged)
	case n.Body != "":
		log.Printf("%s: %s", n.Title, n.Body)
	default:
		log.Print(n.Title)
	}
	a.notices++
	// A window shows only the notices meant for it. One that asks, with
	// no window open, waits for the next: see addWindow.
	n.ID, n.win = a.notices, win
	if len(n.Buttons) > 0 && len(a.shownWins()) == 0 {
		n.win = 0
	}
	a.st.Notices = append(a.st.Notices, n)
	a.trimNotices()
	if noticedE2E != nil {
		noticedE2E(n)
	}
}

// noticedE2E is told of every notice shown, in a build for the
// end-to-end tests (e2e.go), and nil in every other.
var noticedE2E func(Notice)

// trimNotices keeps the newest few notices: the window has shown the
// rest by now.
func (a *app) trimNotices() {
	if n := len(a.st.Notices); n > 8 {
		a.st.Notices = slices.Delete(a.st.Notices, 0, n-8)
	}
}

// paneForLog says what a pane is, for the window log: its title, its
// kind when it is no terminal, and where it runs. A command's title is
// its command line, which may hold a password, so a command is only
// called one, and what may be one a terminal.
func (a *app) paneForLog(p Pane) string {
	if a.paneHidden(p.ID) {
		// Nothing of what is in a window opened from afar, whose title its program sets from what it does there
		return "a hidden pane opened from " + oneLine(a.openerOf(p.ID))
	}
	s := fmt.Sprintf("%q", oneLine(p.Title))
	switch {
	case p.Command:
		s = "a command"
	case p.MaybeCommand:
		s = "a terminal"
	}
	if p.Kind != KindTerminal {
		s += " (" + p.Kind + ")"
	}
	if m := paneMachine(p); m != "" {
		s += " on " + oneLine(a.machines.Name(m))
	}
	return s
}

// titleOf returns a pane's title, or empty; "Hidden pane" for one in a window opened from afar, as All Panes says.
func (a *app) titleOf(id string) string {
	if a.paneHidden(id) {
		return "Hidden pane"
	}
	for _, p := range a.st.Panes {
		if p.ID == id {
			return p.Title
		}
	}
	return ""
}

func (a *app) has(id string) bool {
	return slices.ContainsFunc(a.st.Panes, func(p Pane) bool { return p.ID == id })
}

// Placement says where a new pane goes: on a stage of its own, or
// beside a pane, below it with vertical.
type Placement struct {
	Beside   string
	Vertical bool
	// Instead puts the pane in the place of that one, a split's chooser,
	// which goes: the chooser's split is the one it lands in.
	Instead string
	// Group puts it as a tab of that group, as a bar's + asked.
	Group string
	// Win is the window it was asked for in, for one that comes later,
	// where nothing above says: that window, if it is open still, and
	// not whichever the user has gone to since.
	Win int
	// quiet leaves the window in front and the keyboard as they are, and
	// unsaid leaves a terminal of another kakel's that couldn't open for
	// the one who asked to say.
	quiet, unsaid bool
	// phone is the ID of the phone it was opened for, "" for none: it goes
	// in that phone's own window, and nowhere else (phonewindow.go).
	phone string
}

// asked is at, with the window it is asked for in.
func (a *app) asked(at Placement) Placement {
	if at.Win == 0 {
		at.Win = a.askedIn()
	}
	return at
}

// askedIn is the window something asked for now goes in, 0 where that is
// settled as it comes: asked in a tool window, it goes in the window
// worked in.
func (a *app) askedIn() int {
	if a.cur == nil || a.cur.gone || a.isTool(a.cur) {
		return 0
	}
	return a.cur.id
}

// landsIn is the window at puts a pane in, when that is not the one in
// front: one asked for there before the user went to another.
func (a *app) landsIn(at Placement) *ownWin {
	win := at.Win
	if at.Group != "" {
		if n, ok := a.layout.Where(at.Group); ok {
			win = n
		}
	}
	if w := a.winByID(win); w != nil && !w.gone && w != a.cur {
		return w
	}
	return nil
}

// hooks are what a pane's shell tells the program.
func (a *app) hooks(id string) screen.Hooks {
	called := ""
	if a.settings != nil {
		called = a.settings.TermProgram()
	}
	return screen.Hooks{
		// The name a shell here is told, so the two ways of asking
		// never disagree.
		Program: called,
		Output: func() {
			a.wroteMu.Lock()
			if a.wrote == nil {
				a.wrote = map[string]bool{}
			}
			a.wrote[id] = true
			a.wroteMu.Unlock()
			select {
			case a.wake <- struct{}{}:
			default:
			}
		},
		Title: func(t string) { a.events <- func() { a.retitle(id, t) } },
		Exit:  func() { a.events <- func() { a.paneEnded(id) } },
		Bell: func() {
			a.events <- func() {
				w := a.ownerOf(id)
				if (w == nil || w.gone) && a.toPhone[id] == "" {
					// A pane waiting for a window: the one in front. One
					// waiting for its phone's window rings nothing.
					w = a.cur
				}
				if w != nil && !w.hidden {
					w.bells++
				}
				if w == nil || a.focusIn(w) != id {
					a.setPane(id, func(p *Pane) { p.Rang = true })
					a.pingsIn(w).Calls++
				}
			}
		},
		CommandDone: func(status int, ok bool, took time.Duration) {
			if !ok || took < commandLong {
				return
			}
			a.events <- func() { a.commandDone(id, status) }
		},
		Clipboard: func(s string) {
			a.events <- func() { a.programCopied(id, s) }
		},
	}
}

// programCopied puts s, which the program in pane id sent with OSC 52,
// on the clipboard. The clipboard holds text, so bytes that are not
// text are turned away and the user told: Windows refuses a NUL, and
// the toast would otherwise say it was copied when nothing was. That
// happens when a file is sent as it is, base64 once, where the program
// meant to copy the file's base64.
func (a *app) programCopied(id, s string) {
	if a.paneHidden(id) {
		// The kakel that opened it copies it there, from what it is sent; nothing of it on this screen or clipboard
		log.Printf("a program in a window opened from afar copied something: left to %s", a.openerOf(id))
		return
	}
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		a.failed("Not copied", fmt.Sprintf("%s sent %d bytes that are not text, and the clipboard holds text. To copy a file's base64, base64 it twice: once for the text, once for OSC 52.", a.titleOf(id), len(s)))
		return
	}
	a.worked("Copied to the clipboard", fmt.Sprintf("%d characters, from %s", utf8.RuneCountInString(s), a.titleOf(id)), s)
}

// open opens a shell on machine, "" for this one, as a new pane placed
// at at. A remote shell opens over the machine's connection in the
// background, and its pane arrives once it has.
func (a *app) open(machine machines.ID, at Placement) error { return a.openThen(machine, at, nil) }

// freeTitle is name, for a new pane, or where an open pane has that
// title already, name with the lowest number from 2 that none has.
func (a *app) freeTitle(name string) string {
	taken := map[string]bool{}
	for _, p := range a.st.Panes {
		// A layout's waiting pane is called what the pane it waits for
		// will be, which takes its name and not the next number.
		if p.Kind != KindWaiting {
			taken[p.Title] = true
		}
	}
	if !taken[name] {
		return name
	}
	for n := 2; ; n++ {
		if t := name + " " + strconv.Itoa(n); !taken[t] {
			return t
		}
	}
}

// openThen is open, telling then the pane it opened, or why it could
// not, once it has. then runs on the program's goroutine, and may be
// nil.
func (a *app) openThen(machine machines.ID, at Placement, then func(id string, err error)) error {
	if then == nil {
		then = func(string, error) {}
	}
	at = a.asked(at)
	// Taken now, so the terminal after this one runs its own; one that
	// connects first is given it back.
	run := ""
	if machine != "" {
		run = a.farRun(machine)
	}
	if window, key, far := machine.Far(); far {
		// Beyond a window: that window opens it, on its connection.
		a.next++
		id := "p" + strconv.Itoa(a.next)
		// Named after the server alone: where it is reached through is
		// said beside it.
		return a.openThrough(window, key, command{}, id, a.freeTitle(key), at, then)
	}
	if machine != "" && a.machines.Get(machine).Conn == nil && a.machines.Get(machine).Window == nil {
		// Not connected: connected to first, as a saved server's plus
		// in the sidebar does.
		return a.dialAgain(machine, func(err error) {
			if err != nil {
				then("", err)
				return
			}
			if a.machines.Get(machine).Conn == nil && a.machines.Get(machine).Window == nil {
				// Connected, but by another name than this one: said,
				// rather than connected to again and again.
				a.failed("Couldn't open a shell on "+a.machines.Name(machine), reason(errUnderOtherName))
				then("", errUnderOtherName)
				return
			}
			a.nextFar[machine] = run
			if err := a.openThen(machine, at, then); err != nil {
				a.failed("Couldn't open a shell on "+a.machines.Name(machine), err.Error())
				a.problem()
			}
		})
	}
	a.next++
	id := "p" + strconv.Itoa(a.next)
	if machine == "" {
		// The shell picked for this one, or else the one kept.
		argv := a.nextShell
		a.nextShell = nil
		if argv == nil {
			argv = a.localShell()
		}
		dir := a.dirHere()
		if a.nextDir != "" {
			dir = a.nextDir
		}
		return a.startLocalIn(id, argv, dir, at, then)
	}
	if a.machines.Get(machine).Window != nil {
		return a.openThrough(machine, "", command{}, id, a.freeTitle(a.machines.Name(machine)), at, then)
	}
	conn, ok, err := a.connOf(machine)
	switch {
	case err != nil:
		return err
	case !ok:
		return fmt.Errorf("kakel: %s is not connected", a.machines.Name(machine))
	}
	a.startFar(machine, conn, run, "", id, at, nil, then)
	return nil
}

// startLocalIn starts argv on this computer in folder dir, "" for where
// it starts, as terminal pane id placed at at, and tells then.
func (a *app) startLocalIn(id string, argv []string, dir string, at Placement, then func(id string, err error)) error {
	// Called after its shell, until the shell names the pane.
	title := a.freeTitle(a.localShellName(argv))
	sess, err := a.startLocalSession(argv, dir, screen.Cols, screen.Rows, true)
	if err != nil {
		return fmt.Errorf("kakel: start the shell: %w", err)
	}
	sh := screen.Open(sess, a.palette, a.withLinks(a.hooks(id), id, ""))
	a.argvs[id] = withoutFolder(argv)
	a.noteHeld(id, sess)
	a.addPane(Pane{ID: id, Title: title}, sh, at)
	then(id, nil)
	return nil
}

// startFar starts a shell running run, a profile's ID or LoginShell, on
// machine over conn, as pane id placed at at, and tells then how it
// went, on the program's goroutine. dir, when set, is the folder it
// starts in: a profile's command runs there in place of the profile's
// own folder, and the account's own shell is started there by /bin/sh,
// which the caller has seen the server has. still, when set, says
// whether the pane is still wanted once the shell has started: a shell
// for a pane no longer wanted is closed, and nothing is said.
func (a *app) startFar(machine machines.ID, conn *remote.Conn, run, dir, id string, at Placement, still func() bool, then func(id string, err error)) {
	profile, _ := a.farProfile(machine, run)
	cfg := a.farConfig(machine, run, screen.Cols, screen.Rows)
	switch {
	case dir == "":
	case len(cfg.Command) > 0:
		cfg.Dir = dir
	default:
		cfg.Command = loginIn(dir)
	}
	a.starting++
	go func() {
		sess, err := conn.Shell(a.ctx, cfg)
		a.events <- func() {
			a.starting--
			if still != nil && !still() {
				if err == nil {
					_ = sess.Close()
				}
				return
			}
			if err != nil && at.phone != "" {
				// The phone that asked says so, and the Window Log: nothing here rings or shows
				then("", err)
				return
			}
			if err != nil {
				a.failed("Couldn't open a shell on "+a.machines.Name(machine), err.Error())
				a.problem()
				a.stayIfEmpty()
				then("", err)
				return
			}
			a.teachFar(machine, sess, profile)
			if profile.ID != "" {
				a.farRuns[id] = profile.ID
			}
			a.paneAt[id] = a.machines.Get(machine).Reached
			// Called after the server, and the profile it runs, until its
			// shell names the pane: "tmux on Picard".
			called := a.machines.Name(machine)
			if profile.ID != "" {
				called = profile.Name + " on " + called
			}
			title := a.freeTitle(called)
			a.addPane(Pane{ID: id, Title: title, Machine: machine}, screen.Open(sess, a.palette, a.withLinks(a.hooks(id), id, machine)), at)
			then(id, nil)
		}
	}()
}

// loginIn is the command that starts the account's own shell on a
// POSIX server in folder dir: the shell the server would start, as a
// login shell, with what it was handed on the command line and in its
// environment as it would have, after changing to dir. The folder goes
// as an argument, never into the script, so no name can be read as
// shell. A cd that fails says why in the pane, and the shell starts
// where the login lands.
func loginIn(dir string) []string {
	return []string{"/bin/sh", "-c", `cd -- "$1"; exec "${SHELL:-/bin/sh}" -l`, "sh", dir}
}

// shellKindOf is the kind of shell pane p runs: on this computer, the
// one it was started with; on a server, its profile's, or else its
// login shell, taken to be POSIX; through another kakel window, or a
// profile's program the setup is not written for, unknown.
func (a *app) shellKindOf(p Pane) shellsetup.Route {
	switch {
	case p.Machine == "":
		argv := a.localArgv(p.ID)
		if _, ok := a.profileOf(argv); ok && !shellsetup.Knows(argv) {
			return shellsetup.NoRoute
		}
		return shellsetup.RouteFor(argv)
	case a.machines.Get(p.Machine).Window != nil:
		return shellsetup.NoRoute
	}
	profile, ok := a.farProfile(p.Machine, a.farRuns[p.ID])
	if ok && !shellsetup.Knows(profile.Command) {
		return shellsetup.NoRoute
	}
	return shellsetup.RouteFor(profile.Command)
}

// addPane shows a new pane, with the keyboard: beside at.beside while
// that pane is still open, and otherwise on a stage of its own.
func (a *app) addPane(p Pane, sh *screen.Shell, at Placement) {
	if sh != nil {
		a.shells.Set(p.ID, sh)
	}
	if at.phone != "" {
		a.addPhonePane(p, at.phone)
		return
	}
	if a.slots[at.Instead] != nil {
		a.intoSlot(p, at.Instead)
		return
	}
	// Into the window of the pane it goes beside, or the one in front.
	if w := a.ownerOf(at.Beside); w != nil && !w.gone {
		a.front(w)
	}
	if w := a.ownerOf(at.Instead); w != nil && !w.gone {
		a.front(w)
	}
	// Or the window it was asked for in, with the user left where they
	// are.
	var there *ownWin
	if a.ownerOf(at.Beside) == nil && a.ownerOf(at.Instead) == nil {
		if there = a.landsIn(at); there == nil {
			// Asked for in a tool window: in the window worked in.
			a.workFor(p.Kind)
		}
	}
	if p.Kind == KindTerminal && !p.Command {
		p.ShellKind = a.shellKindOf(p)
	}
	a.st.Panes = append(a.st.Panes, p)
	if p.Kind != KindChooser && p.Kind != KindLog {
		log.Printf("opened %s", a.paneForLog(p))
	}
	a.stayEmpty = false
	a.place(p.ID, at)
	if there != nil {
		a.setFocusIn(there, p.ID)
		return
	}
	a.st.Focus = p.ID
}

// place puts a pane in no window yet where at says: in the place of a
// chooser, in a split beside another pane, or as a tab of the group with
// the keyboard in the window in front.
func (a *app) place(id string, at Placement) {
	if at.Instead != "" && a.layout.Node(at.Instead) == nil {
		// The chooser has gone already, to an earlier pick: beside the
		// pane it was split from, then, in the same split.
		at = Placement{Beside: a.choosers[at.Instead], Win: at.Win}
	}
	if g := a.layout.GroupOf(at.Instead); at.Instead != "" && g != nil {
		// In the chooser's place, which goes, as picked in it.
		i := slices.IndexFunc(g.Kids, func(k *dock.Node) bool { return k.ID == at.Instead })
		a.layout.Add(id, dock.Target{At: g.ID, Index: i})
		a.layout.Remove(at.Instead)
		a.dropChooser(at.Instead)
		return
	}
	if at.Group != "" && a.layout.Node(at.Group) != nil {
		a.layout.Add(id, dock.Target{At: at.Group, Index: -1})
		return
	}
	if at.Beside != "" && a.layout.Node(at.Beside) != nil {
		side := dock.Right
		if at.Vertical {
			side = dock.Bottom
		}
		a.layout.Add(id, dock.Target{At: at.Beside, Side: side})
		return
	}
	if w := a.landsIn(Placement{Win: at.Win}); w != nil {
		a.putIn(id, w.id)
		return
	}
	a.putIn(id, a.frontID())
}

// putIn adds pane id to window win: as a tab of its group with the
// keyboard, or alone in a window with none.
func (a *app) putIn(id string, win int) {
	a.keepWindow(win)
	if g := a.keysGroup(win); g != nil {
		a.layout.Add(id, dock.Target{At: g.ID, Index: -1})
		return
	}
	a.layout.Add(id, dock.Target{Win: win})
}

// machineOf returns the machine a pane is on, "" for this one.
func (a *app) machineOf(id string) machines.ID {
	for _, p := range a.st.Panes {
		if p.ID == id {
			return p.Machine
		}
	}
	return ""
}

// noteMachineUsed puts the machine of the pane in front first among
// the machines used.
func (a *app) noteMachineUsed() {
	i := slices.IndexFunc(a.st.Panes, func(p Pane) bool { return p.ID == a.st.Focus })
	if i < 0 {
		return
	}
	m := a.st.Panes[i].Machine
	if len(a.lastOn) > 0 && a.lastOn[0] == m {
		return
	}
	a.lastOn = slices.Insert(slices.DeleteFunc(a.lastOn, func(u machines.ID) bool { return u == m }), 0, m)
}

// openTerminal opens a shell where the focused pane is, on a stage of
// its own: on this computer, the one the focused pane runs.
func (a *app) openTerminal(at Placement) error {
	a.likeHere()
	if w := a.mirrorAt(a.asked(at)); w != nil {
		// In a window of a kakel of the user's own, a new tab opens there
		return a.open(w.mirror.machine, at)
	}
	return a.open(a.filesKey(a.st.Focus), at)
}

// split opens a shell beside the focused pane, on its machine.
func (a *app) split(in SplitPane) error {
	from := a.st.Focus
	at := Placement{Beside: from, Vertical: in.Vertical}
	machine := a.filesKey(from)
	if in.Instead != "" {
		// From the chooser: on its machine, which is the one of the pane
		// it was split from even once that has closed; like that pane's
		// shell; and in the chooser's place.
		from = a.choosers[in.Instead]
		machine = a.filesKey(in.Instead)
		at = Placement{Instead: in.Instead}
	}
	if in.Elsewhere {
		machine = in.Machine
	}
	if p, ok := a.serverProfile(in.Shell); ok {
		machine = a.runNextOn(p)
	} else if in.Shell != "" {
		argv := a.shellCommand(in.Shell)
		if argv == nil {
			return fmt.Errorf("this computer has no shell called %q", in.Shell)
		}
		a.nextShell, machine = argv, ""
	} else if machine == a.filesKey(from) || in.Instead != "" && machine == a.filesKey(in.Instead) {
		a.likeHere()
	}
	return a.open(machine, at)
}

// KindChooser is a split's new half before anything is put in it: it
// offers new terminals and the panes to move there.
const KindChooser = "chooser"

// chooseSplit splits the focused pane at once and puts a chooser in the
// new half.
func (a *app) chooseSplit(in ChooseSplit) {
	// Split from a chooser, the new one is like the pane that one was
	// split from.
	from := a.here()
	if a.st.Focus == "" || !a.has(a.st.Focus) {
		return
	}
	a.next++
	id := "p" + strconv.Itoa(a.next)
	a.choosers[id] = from
	a.addPane(a.paneOn(a.filesKey(from), Pane{ID: id, Title: "Split", Kind: KindChooser, SplitFrom: from}), nil, Placement{Beside: a.st.Focus, Vertical: in.Vertical})
}

// dropChooser takes away a chooser that has given its place to what was
// picked in it.
// It keeps what it was split from, for a second pick that finds it
// gone; a few strings, kept for the run.
func (a *app) dropChooser(id string) {
	delete(a.farHost, id)
	if i := slices.IndexFunc(a.st.Panes, func(p Pane) bool { return p.ID == id }); i >= 0 {
		a.st.Panes = slices.Delete(a.st.Panes, i, i+1)
	}
}

// movePane moves a pane that is open into a split beside another, as
// Split Right and Split Down can: the way to two file manager panes
// side by side.
func (a *app) movePane(in MovePane) {
	target := in.Beside
	if in.Instead != "" {
		target = in.Instead
	}
	if in.Pane == target || !a.has(in.Pane) || !a.has(target) {
		return
	}
	from, to := a.ownerOf(in.Pane), a.ownerOf(target)
	i := slices.IndexFunc(a.st.Panes, func(p Pane) bool { return p.ID == in.Pane })
	next := a.take(in.Pane)
	if from != to {
		a.refocus(from, in.Pane, next, i)
	}
	a.place(in.Pane, Placement{Beside: in.Beside, Vertical: in.Vertical, Instead: in.Instead})
	a.focus(in.Pane)
}

// take takes a pane out of the layout, and reports the pane that should
// have the keyboard in its place, as beside says.
func (a *app) take(id string) string {
	next := a.beside(id)
	a.layout.Remove(id)
	return next
}

// closePane closes a pane. What stands beside it in a split grows over
// its room, and takes the keyboard.
func (a *app) closePane(id string) {
	if !a.has(id) || a.closeFilePane(id) || a.keepDraft(id) {
		return
	}
	a.remove(id)
}

// remove takes a pane away at once.
func (a *app) remove(id string) {
	i := slices.IndexFunc(a.st.Panes, func(p Pane) bool { return p.ID == id })
	if i < 0 {
		return
	}
	delete(a.draftTyped, id)
	delete(a.draftAsked, id)
	// Not each pane as the program exits: that is one line, where it
	// exits.
	if p := a.st.Panes[i]; p.Kind != KindChooser && p.Kind != KindLog && !a.gone {
		log.Printf("closed %s", a.paneForLog(p))
	}
	a.phonePaneClosed(a.st.Panes[i].Kind)
	if a.st.Panes[i].Kind == KindSecrets {
		// What its History showed goes with the tab (historiesGone).
		defer a.historiesGone()
	}
	if w := a.ownerOf(id); w != nil {
		// Read now, while the pane is there to say: a window whose last
		// pane closes is a file manager window still as it goes.
		w.files = a.filesWin(w)
	}
	if p := a.st.Panes[i]; p.Kind == KindLog && p.Machine != "" && p.On == "" {
		// Closing the log of a connection being made gives it up: it is
		// where the dial is watched from. One beyond a window is only
		// read.
		a.giveUp(p.Machine)
	}
	if sh := a.shells.Get(id); sh != nil {
		sh.Close()
	}
	a.shells.Set(id, nil)
	a.dropFilePane(id)
	delete(a.heldIn, id)
	delete(a.linksAt, id)
	delete(a.notRun, id)
	delete(a.choosers, id)
	delete(a.openedFor, id)
	delete(a.openedFrom, id)
	delete(a.toPhone, id)
	delete(a.farPanes, id)
	if _, ok := a.naming[id]; ok {
		delete(a.naming, id)
		defer a.settleRecords()
	}
	delete(a.programTitle, id)
	if _, ok := a.st.Readers[id]; ok {
		m := maps.Clone(a.st.Readers)
		delete(m, id)
		a.st.Readers = m
	}
	// A share that had it has it no more: shown with Remove.
	a.pickClosed(settings.ItemPane, id)
	a.tunnelPaneGone(id)
	a.joinedPaneGone(id)
	delete(a.commands, id)
	delete(a.argvs, id)
	delete(a.startLines, id)
	delete(a.linesFrom, id)
	delete(a.fromSlot, id)
	delete(a.paneFills, id)
	delete(a.farRuns, id)
	delete(a.noticed, id)
	delete(a.paneAt, id)
	delete(a.farHost, id)
	delete(a.typed, id)
	delete(a.restarts, id)
	delete(a.endings, id)
	delete(a.endCounted, id)
	delete(a.restarting, id)
	delete(a.dropWaits, id)
	delete(a.removedFrom, id)
	// A scrollback of it has nothing left to read again, and says so.
	for rid, r := range a.st.Readers {
		if r.Of == id && rid != id {
			r.Gone = "closed"
			a.setReader(rid, r)
		}
	}
	for _, sh := range a.agents.shares {
		if sh.panes[id] != nil {
			_ = a.unsharePane("", id)
			break
		}
	}
	a.slotClosed(id)
	a.keptClosed(id)
	w := a.ownerOf(id)
	next := a.take(id)
	a.refocus(w, id, next, i)
	a.st.Panes = slices.Delete(a.st.Panes, i, i+1)
}

func (a *app) nextPane(back bool) {
	panes := a.panesIn(a.cur)
	n := len(panes)
	if n == 0 {
		return
	}
	i := slices.IndexFunc(panes, func(p Pane) bool { return p.ID == a.st.Focus })
	step := 1
	if back {
		step = n - 1
	}
	a.st.Focus = panes[(i+step)%n].ID
}

// popOut moves the focused pane out of its split, into the tabs beside
// it.
func (a *app) popOut() {
	id := a.st.Focus
	g := a.layout.GroupOf(id)
	if g == nil {
		return
	}
	p := a.layout.Parent(g.ID)
	if p == nil {
		a.notify("Nothing to pop out", "This pane is not in a split: there are no tabs beside it to join.", "")
		return
	}
	near := p.Kids[0]
	if near.ID == g.ID {
		near = p.Kids[1]
	}
	into := a.layout.GroupOf(frontOf(near))
	if into == nil {
		return
	}
	a.layout.Move(id, dock.Target{At: into.ID, Index: -1})
}

func (a *app) retitle(id, title string) {
	if title != "" {
		a.programTitle[id] = title
	}
	if a.watchesWindow(id) {
		// The window it watches says what the pane is called, as its
		// own tab does: "Command Prompt" rather than the path the
		// program gave.
		return
	}
	a.setTitle(id, a.shellTitle(id, title))
}

// setTitle is what pane id is called now, unless the user named it.
func (a *app) setTitle(id, title string) {
	renamed := false
	for i := range a.st.Panes {
		if p := &a.st.Panes[i]; p.ID == id && title != "" {
			p.shell = title
			if !p.Named && p.Title != title {
				p.Title, renamed = title, true
			}
		}
	}
	if renamed && a.nameShares(a.st.Sharing.People) {
		// A share named after the pane follows it.
		a.showServing()
	}
}

// defaultFontSize is the terminals' font size to begin with, and
// minFontSize and maxFontSize the smallest and largest it is set to, in
// logical pixels: 6 to 72 points, as the old app took.
const (
	defaultFontSize float32 = 15
	minFontSize             = guestlook.LeastFontSize
	maxFontSize             = guestlook.MostFontSize
)

// fontSizeIn is size kept between the smallest and largest font sizes.
func fontSizeIn(size float32) float32 { return min(max(size, minFontSize), maxFontSize) }

// MinFontSize and MaxFontSize are the smallest and largest font sizes,
// in logical pixels, for a field to hold them to.
const (
	MinFontSize = minFontSize
	MaxFontSize = maxFontSize
)

// WindowTopic is what the program publishes the window's state to.
const WindowTopic = "window"

func itoa(n int) string { return strconv.Itoa(n) }

// pickTheme draws the window in the theme named: gunim fades its
// colours across, and each terminal takes the new palette, what is on
// its screen included.
func (a *app) pickTheme(name string) bool {
	for _, t := range a.themes {
		if t.Name != name {
			continue
		}
		a.st.Theme = name
		a.palette = t.Palette
		a.st.Marks = look.MarksOf(t.Palette)
		// A guest is told the colours before what is drawn in them.
		a.tellServedView()
		for _, sh := range a.shells.All() {
			sh.SetPalette(t.Palette)
		}
		for _, w := range a.wins {
			_ = w.c.SetTheme(name)
		}
		if c := a.prompt.c; c != nil {
			_ = c.SetTheme(name)
		}
		return true
	}
	return false
}

// previewTheme shows theme name as picking it would, keeping nothing,
// or with name empty, brings back the theme in use before the preview.
func (a *app) previewTheme(name string) {
	if name == "" {
		if was := a.previewing; was != "" {
			a.previewing = ""
			a.pickTheme(was)
		}
		return
	}
	if a.previewing == "" {
		a.previewing = a.st.Theme
	}
	a.pickTheme(name)
}

// Config is what the program side starts with: its first window, the
// shells the windows draw, a way to open more windows and word of one
// gone, the command line, and the themes on offer, with what went wrong
// reading them.
type Config struct {
	Client     gunim.Client
	Window     *gunim.Window
	Shells     *screen.Shells
	OpenWindow WindowOpener
	// OpenHiddenWindow opens a window as OpenWindow does, without
	// showing it; unset, OpenWindow opens it.
	OpenHiddenWindow WindowOpener
	WindowClosed     func(*gunim.Window)
	Options          Options
	Themes           []look.Themed
	ThemeTrouble     error
	RegisterThemes   func([]look.Themed)
	// Tray shows kakel in the system tray, and Handovers are the command
	// lines kakels started later hand this one; either may be unset.
	Tray      Tray
	Handovers <-chan single.Handover
	// OpenLauncher opens the launcher's window, and HotKeys takes its key
	// from every program; either may be unset.
	OpenLauncher LauncherOpener
	// OpenOverview opens All Panes in a window of its own, over the
	// monitor Monitors names; unset, All Panes opens over the window it
	// is asked in.
	OpenOverview OverviewOpener
	Monitors     func() []driver.Monitor
	HotKeys      HotKeys
	// Files opens the file manager's windows; unset, files open in panes.
	Files FileWindows
	// OpenPrompt opens a window of its own for a question that wants
	// something typed; unset, it is asked in a dialog.
	OpenPrompt PromptOpener
	// Sound is told which sounds play; unset, none do.
	Sound SoundSetter
	// Updates opens gunim's windows of an update; unset, kakel asks
	// about one in its own dialogs.
	Updates UpdateWindows
	// Out is where kakel -serve prints how to connect; unset, standard output.
	Out io.Writer
	// Hold is the holder kakel -serve starts its shells through; nil, kakel starts them itself.
	Hold *hold.Client
}

// Start runs the program side until its last window closes.
func Start(ctx context.Context, cfg Config) error {
	a := newApp(cfg.Client, cfg.Shells)
	a.wins[0].gw = cfg.Window
	a.openWindow = cfg.OpenWindow
	a.openHidden = cfg.OpenHiddenWindow
	a.closedWindow = cfg.WindowClosed
	a.opts = cfg.Options
	a.themes = cfg.Themes
	a.themeTrouble = cfg.ThemeTrouble
	a.registerThemes = cfg.RegisterThemes
	a.traySet = cfg.Tray
	a.handovers = cfg.Handovers
	a.openLaunch = cfg.OpenLauncher
	a.openOverview, a.monitors = cfg.OpenOverview, cfg.Monitors
	a.files = cfg.Files
	a.openPrompt = cfg.OpenPrompt
	a.hotKeys = cfg.HotKeys
	a.sound = cfg.Sound
	a.updateWins = cfg.Updates
	a.out = cfg.Out
	a.hold = cfg.Hold
	defer closeToaster()
	return errors.Join(a.run(ctx), a.shotErr)
}

// wordStops are the characters that end a word in text fields: the
// settings' or, with none saved, gunim's own.
func (a *app) wordStops() string {
	if a.settings != nil {
		if s, ok := a.settings.WordStops(); ok {
			return s
		}
	}
	return widget.WordStops.Default()
}

// themeOver is what the settings set over every theme.
func (a *app) themeOver() []theme.Entry {
	if a.settings == nil {
		return nil
	}
	if _, ok := a.settings.WordStops(); !ok {
		return nil
	}
	return []theme.Entry{theme.Set(widget.WordStops, a.wordStops())}
}
