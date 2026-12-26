// Package settings keeps the choices kakel remembers between runs.
package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/internal/jsoncheck"
)

// fileVersion is written into the file so a later shape can be told from
// this one.
const fileVersion = 1

// File is what the settings are kept in, in the directory conf gives
// kakel.
const File = "settings.json"

// How far a serving window may be reached from, as it is written down.
const (
	ReachHere     = "here"
	ReachAnywhere = "anywhere"
)

// ErrUnsaveable is returned when the settings cannot be written because
// they could not be read.
var ErrUnsaveable = errors.New("the settings could not be read, so they will not be written over")

// rename puts a finished temporary file in place of the real one. A
// variable so a test can fail it and see that the old file survives.
var rename = os.Rename

// stored is the shape of the file.
type stored struct {
	Version int `json:"version"`

	// rest are the settings a newer kakel wrote that this one doesn't
	// know, kept to be written back as they came.
	rest []jsoncheck.Member

	// Relays are the relays kakel knows, each with its secret and the
	// way it is reached. Every relay field picks from them.
	Relays []SavedRelay `json:"relays,omitempty"`

	// Shares are the shares kept, by id. Everything, today's remote
	// access, is always one of them.
	Shares []Share `json:"shares,omitempty"`

	// ConnectRelay is the relay last connected to another kakel
	// through, by its id in Relays, and ConnectVia the saved server it
	// was reached through then, empty for this machine. Each use of a
	// relay keeps its own Through.
	ConnectRelay string `json:"connectRelay,omitempty"`
	ConnectVia   string `json:"connectVia,omitempty"`

	// Reconnect are the saved kakels of the user's own, by ID, connected as kakel last ended, to connect to again
	// as it starts.
	Reconnect []string `json:"reconnect,omitempty"`

	// MachineWindows are what the windows of each kakel of the user's own were called as last heard, by the kakel's
	// ID, to open one of them with no connection to it yet. It stands here, as an older kakel keeps a setting it
	// does not know only at the top.
	MachineWindows map[string][]string `json:"machineWindows,omitempty"`

	// ShareLinkRelay is the relay a window is shared with a link
	// through, by its id in Relays. It is here, not in ShareLink, as an
	// older kakel turns away the whole file for a field it does not know
	// inside one it does. New settings go at the top level, where an
	// older kakel keeps what it does not know and writes it back.
	ShareLinkRelay string `json:"shareLinkRelay,omitempty"`
	// ShareLinkVia is the saved server that relay is reached through
	// for links, empty for this machine.
	ShareLinkVia string `json:"shareLinkVia,omitempty"`

	// ShareNames says which shares' names were made up, by the share's
	// ID, and which of those are frozen: see sharenames.go. It is here,
	// not in Share, for the same reason as ShareLinkRelay.
	ShareNames map[string]ShareNamed `json:"shareNames,omitempty"`

	// SharePicks are the lasting names of the shares' windows and
	// panes, by the share's ID: see storedPick. They are put on the
	// items as the file is read, and taken off them as it is written.
	SharePicks map[string][]storedPick `json:"sharePicks,omitempty"`

	// ShareLasting are the IDs of the shares whose link guests may come
	// back from another tab: see ShareWho.Lasting.
	ShareLasting []string `json:"shareLasting,omitempty"`

	// ShareForWindow are the shares Share This Window… made, by ID, each
	// with a stamp of the share: see Share.ForWindow and putForWindow.
	ShareForWindow map[string]string `json:"shareForWindow,omitempty"`

	// ShareKakels are the other kakels of the user's network an agent may
	// run on, by the agent share's ID: see Share.Kakels and putKakels.
	ShareKakels map[string]sharedKakels `json:"shareKakels,omitempty"`

	// ShareLink is what a window was shared with a link with, by an
	// older kakel: see ShareLink.
	ShareLink *storedShareLink `json:"shareLink,omitempty"`

	// The settings remote access was kept in before there were shares
	// and one relay list. An older kakel still reads them, so they are
	// written as a copy of the Everything share and the relay list (see
	// oldSharing), and read back to hear what an older kakel changed
	// (see moveSharing). In memory they are always empty.
	//
	// ServePort is a pointer because a field left out is a choice
	// nobody has made, which is not the same as port 0. ServeOn says
	// remote access was on as kakel last closed. ServeReach is ReachHere
	// or ReachAnywhere. Relay is the relay remote access went through,
	// and RelayLast the one last connected to a kakel through, with its
	// secret.
	ServePort  *int      `json:"servePort,omitempty"`
	ServeOn    *bool     `json:"serveOn,omitempty"`
	ServeReach *string   `json:"serveReach,omitempty"`
	Relay      *oldRelay `json:"relay,omitempty"`
	RelayLast  string    `json:"relayLast,omitempty"`

	// TunnelsConnect lets plain ssh's tunnels through a served window
	// connect it to saved servers not connected yet, and go on through
	// kakel windows it is connected to. Off, they reach what a kakel
	// window connecting reaches: what is connected already.
	TunnelsConnect bool `json:"tunnelsConnect,omitempty"`

	// Proxy is the HTTP proxy a relay is reached through: a URL, "none"
	// to go straight there, or empty for the one the system names.
	Proxy string `json:"proxy,omitempty"`

	// AgentHost is the agent program picked, as an older kakel keeps
	// it. It is moved into the agent share as it is read, and written
	// as a copy of it (see moveAgent). In memory it is always empty.
	AgentHost *string `json:"agentHost,omitempty"`

	// Shell is the shell a new pane runs, by the id the shell list gives
	// it.
	Shell *string `json:"shell,omitempty"`

	// Profiles are the shells the user described, in the order they
	// were added.
	Profiles []Profile `json:"profiles,omitempty"`

	// ServerShells are the profile each saved server's new terminal
	// runs, by the server's id. The server list turns away a field it
	// does not know, so they are kept here.
	ServerShells map[string]string `json:"serverShells,omitempty"`

	// NoDisconnectAsk are the machines, by id, whose Disconnect closes
	// what is open on them without asking first: "" is never one, as
	// this computer has no connection to close.
	NoDisconnectAsk []string `json:"noDisconnectAsk,omitempty"`

	// ProfileOrder is the order of each machine's profiles, by the
	// machine's id, "" for this computer, as the profiles' ids: the
	// user's own and those kakel finds. One left out comes after those
	// in it, in the order it was found or added.
	ProfileOrder map[string][]string `json:"profileOrder,omitempty"`

	// FilesDefault is the folder each machine's files open at, by the
	// machine's id, "" for this computer: "found:" and a found folder's
	// id, as found:home, or "fav:" and a favourite's path.
	FilesDefault map[string]string `json:"filesDefault,omitempty"`

	// MachineFolders is how the Machines pane files the saved servers.
	MachineFolders MachineFolders `json:"machineFolders,omitzero"`

	// Locations are folders saved for one machine alone, which the file
	// manager lists under that machine's name while it shows its files,
	// beside the folders found there. LocationOrder is the order of each
	// machine's, by the machine's id, as keys: "found:" and a found
	// folder's id, or "loc:" and a location's path. One left out comes
	// after those in it.
	Locations     []Favourite         `json:"locations,omitempty"`
	LocationOrder map[string][]string `json:"locationOrder,omitempty"`

	// Found are the user's changes to the profiles kakel finds itself,
	// its shells, drives and each server's login shell and home, and
	// which of them are hidden. Those are found again each run, so
	// only what the user changed is kept.
	Found []FoundProfile `json:"found,omitempty"`

	// AgentMay is what an older kakel's hand-over dialog's tick boxes
	// were last set to. It is kept for that kakel; here each pane
	// ticked for the agent starts Read only, with every other box off.
	AgentMay *AgentMay `json:"agentMay,omitempty"`

	// Commands are the commands the user asked to keep, newest first.
	Commands []SavedCommand `json:"commands,omitempty"`

	// NoTray keeps kakel out of the system tray: closing its last
	// window ends it, as it did before it had a tray icon.
	NoTray *bool `json:"noTray,omitempty"`
	// Updates says what kakel does with a newer release: "off" looks
	// for none, "install" fetches it and puts it in place for the next
	// start, and anything else, as at first, says it is out.
	Updates string `json:"updates,omitempty"`
	// Beta takes beta releases too, as updates, where set; unset, a beta
	// build takes them and a release does not.
	Beta *bool `json:"beta,omitempty"`
	// LauncherKey is the key, from any program, that opens the
	// launcher, as a shortcut is written; "none" takes none.
	LauncherKey string `json:"launcherKey,omitempty"`
	// GuestName is what the user called itself as it last joined a window
	// another kakel shared with a link.
	GuestName string `json:"guestName,omitempty"`
	// LauncherFiles is where files asked for from the launcher or the
	// tray open: LauncherFilesTab, as when empty, LauncherFilesBeside
	// or LauncherFilesWindow.
	LauncherFiles string `json:"launcherFiles,omitempty"`
	// StartFolder is where a new terminal on this computer starts when
	// nothing names another folder; empty for the home folder.
	// LocalFolders are folders on this computer that were worth opening
	// files at, before there were favourites; read once, to move them.
	StartFolder  string   `json:"startFolder,omitempty"`
	LocalFolders []string `json:"localFolders,omitempty"`
	// SecretHints say which logins and key files the secrets keep
	// something for, as hashes that name none of them, so a connection
	// knows to ask for the secrets to be unlocked while they are locked.
	SecretHints []string `json:"secretHints,omitempty"`
	// SecretHintsKnown says the hints were taken from the secrets once,
	// so none means the secrets hold no sign-in.
	SecretHintsKnown bool `json:"secretHintsKnown,omitempty"`
	// FilesInWindow is no longer read: it said whether files opened in
	// a window of their own or in a pane, before the file manager became
	// a pane. It is kept so older settings files still load.
	FilesInWindow bool `json:"filesInWindow,omitempty"`
	// Favourites are folders saved on any machine, in the order the user
	// left them. FavouritesMoved says the folders saved before there
	// were favourites, LocalFolders and each server's Folders, became
	// favourites, which happens once.
	Favourites      []Favourite `json:"favourites,omitempty"`
	FavouritesMoved bool        `json:"favouritesMoved,omitempty"`
	// FavouritesSeeded says the favourites a new user starts with were
	// added, once, so the ones removed stay removed.
	FavouritesSeeded bool `json:"favouritesSeeded,omitempty"`
	// TrayHinted says kakel has told the user, once, that it started in
	// the tray with no window.
	TrayHinted bool `json:"trayHinted,omitempty"`
	// OldSkillOffered says kakel has offered, once, to remove the skill an earlier kakel wrote.
	OldSkillOffered bool `json:"oldSkillOffered,omitempty"`
	// ServeAtStart is what kakel does at start about serving its window
	// again, when it was served as it last closed: ask, as when empty,
	// ServeAlways or ServeNever.
	ServeAtStart string `json:"serveAtStart,omitempty"`
	// Sounds and Rings are the events kakel tells of by a sound, and by
	// rings around the window; left out, DefaultSounds and DefaultRings.
	// SystemTitleBar gives windows the system's title bar and frame.
	Sounds         *Alerts `json:"sounds,omitempty"`
	Rings          *Alerts `json:"rings,omitempty"`
	SystemTitleBar bool    `json:"systemTitleBar,omitempty"`

	// ShellSetup turns on teaching a shell on this machine to say where
	// it is and where each command starts. A field left out is on: it
	// costs a cleared pane and it is what makes a path in the output
	// clickable.
	ShellSetup *bool `json:"shellSetup,omitempty"`

	// PasteCheck opens a paste of more than one line, or a large one,
	// in an editor before it reaches the pane. A field left out is on.
	PasteCheck *bool `json:"pasteCheck,omitempty"`

	// TermProgram is what the window calls itself in TERM_PROGRAM. A
	// field left out is kakel's own name, which is the true one.
	TermProgram *string `json:"termProgram,omitempty"`

	// WordStops are the characters, besides spaces, that end a word in
	// text fields: where Ctrl+Left and Ctrl+Right stop. A field left out
	// is gunim's own list; empty ends words at spaces only.
	WordStops *string `json:"wordStops,omitempty"`

	// Tunnels are the tunnels the user asked to keep, newest first.
	Tunnels []SavedTunnel `json:"tunnels,omitempty"`

	// Copies are the file copies the user asked to keep, newest first.
	Copies []SavedCopy `json:"copies,omitempty"`

	// Layouts are the windows the user saved to open again, in the order
	// they were saved.
	Layouts layoutList `json:"layouts,omitempty"`

	// LayoutPanes are the panes layouts opened through another kakel
	// window, to watch again while they are still open there.
	LayoutPanes layoutPaneList `json:"layoutPanes,omitempty"`

	// Keys are the private key files the user keeps, newest first, to
	// pick from when making a connection.
	Keys []string `json:"keys,omitempty"`

	// Theme is the colour theme the window is drawn in, by name.
	Theme *string `json:"theme,omitempty"`

	// FontSize is the size the text is drawn at, in points.
	FontSize *float64 `json:"fontSize,omitempty"`
	// FontFamily is the typeface picked in Settings or the palette, empty for
	// the one that comes with kakel.
	FontFamily *string `json:"fontFamily,omitempty"`
	// Window is where the window was, and how big, as it last closed.
	Window *WindowPlace `json:"window,omitempty"`
	// FilesWindow is where a window of file manager panes alone was,
	// and how big, as it last closed.
	FilesWindow *WindowPlace `json:"filesWindow,omitempty"`
	// WindowScale and FilesWindowScale are the scale of Window and
	// FilesWindow. They are settings of their own, beside the places
	// and never in them, because a kakel before them reads a place
	// strictly and would turn the whole file away for a field it does
	// not know; a setting it does not know it keeps and writes back.
	WindowScale      *placeScale `json:"windowScale,omitempty"`
	FilesWindowScale *placeScale `json:"filesWindowScale,omitempty"`
}

// oldRelay is how remote access went through a relay, as kakel kept it
// before the relay list. It is written as a copy for an older kakel.
type oldRelay struct {
	URL    string `json:"url,omitempty"`
	On     bool   `json:"on,omitempty"`
	NoPort bool   `json:"noPort,omitempty"`
	Via    string `json:"via,omitempty"`
}

// ShareLink is what a window was shared with a link with, as kakel up
// to v0.12.2-beta.28 last set it, when window links were a feature of
// their own. kakel now shares a window as any share, and only reads the
// name kept here; the rest is kept as it was, for an older kakel.
type ShareLink struct {
	// Name is what the guest is told the host is called.
	Name string `json:"name,omitempty"`
	// Watch says the guest only watches until it is let type.
	Watch bool `json:"watch,omitempty"`
	// ForGuest says the guest's page sets the size of the terminals.
	ForGuest bool `json:"forGuest,omitempty"`
	// AwayMinutes is how long the share is kept for a guest whose
	// connection is lost, in minutes: 0 for the time kakel keeps one by
	// default, and -1 until sharing is stopped. Lasting says the guest may
	// come back from another tab of its browser.
	AwayMinutes int  `json:"awayMinutes,omitempty"`
	Lasting     bool `json:"lasting,omitempty"`
	// RelayID is the relay it goes through, by its id in the relay list,
	// and RelayVia the saved server it is reached through for links,
	// empty for this machine. They are kept at the top level of the
	// file, as ShareLinkRelay and ShareLinkVia.
	RelayID  string `json:"-"`
	RelayVia string `json:"-"`
}

// storedShareLink is ShareLink as the file holds it: with the relay's
// URL and Via, as an older kakel reads them, written as a copy of the
// relay on the list (see oldSharing).
type storedShareLink struct {
	ShareLink
	Relay string `json:"relay,omitempty"`
	Via   string `json:"via,omitempty"`
}

// ShareLink is what a window is shared with a link with, as last set.
func (s *Settings) ShareLink() ShareLink {
	s.mu.Lock()
	defer s.mu.Unlock()
	var l ShareLink
	if s.have.ShareLink != nil {
		l = s.have.ShareLink.ShareLink
	}
	l.RelayID, l.RelayVia = s.have.ShareLinkRelay, s.have.ShareLinkVia
	return l
}

// PutShareLink keeps what a window is shared with a link with, and saves.
func (s *Settings) PutShareLink(l ShareLink) error {
	return s.put(func(f *stored) {
		f.ShareLinkRelay, f.ShareLinkVia, l.RelayID, l.RelayVia = l.RelayID, l.RelayVia, "", ""
		f.ShareLink = &storedShareLink{ShareLink: l}
	})
}

// Proxy is the HTTP proxy a relay is reached through, as set: empty
// for the system's.
func (s *Settings) Proxy() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.have.Proxy
}

// PutProxy keeps the HTTP proxy a relay is reached through.
func (s *Settings) PutProxy(proxy string) error {
	return s.put(func(f *stored) { f.Proxy = proxy })
}

// TunnelsConnect reports whether plain ssh's tunnels may connect the
// served window to saved servers, and go through kakel windows.
func (s *Settings) TunnelsConnect() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.have.TunnelsConnect
}

// PutTunnelsConnect keeps whether plain ssh's tunnels may connect the
// served window to saved servers.
func (s *Settings) PutTunnelsConnect(on bool) error {
	return s.put(func(f *stored) { f.TunnelsConnect = on })
}

// put changes the settings as edit says, on the file as it is now,
// and saves.
func (s *Settings) put(edit func(f *stored)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The file first: another window may have changed it since this one
	// read it, and writing a copy built from a stale read would throw
	// that work away.
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	edit(&s.have)
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// SavedCommand is a command line the user asked to keep, the directory
// it runs in, and the machine it was saved on.
//
// The line is offered on every machine, because the same command often
// runs on several. The directory is not: a path belongs to the machine
// it was typed on.
type SavedCommand struct {
	Line string `json:"line"`
	Dir  string `json:"dir,omitempty"`
	Host string `json:"host,omitempty"`

	// HostID is the id of the saved server Host names, and empty for a
	// machine on no list. Host is what is shown; the id is what the
	// command runs on, because a name can be given to another server.
	HostID string `json:"hostId,omitempty"`
}

// SavedTunnel is a tunnel the user asked to keep, so the same one can
// be opened again without typing the ports out.
//
// The machine is named rather than held: one that dropped and came
// back is a different connection under the same name, and the tunnel
// is opened over whatever is connected when it is asked for.
type SavedTunnel struct {
	// Host is the machine it runs over, as the sidebar names it.
	Host string `json:"host"`

	// HostID is the id of the saved server Host names, and empty for a
	// machine on no list. Host is what is shown; the id is what the
	// tunnel runs over, because a name can be given to another server.
	HostID string `json:"hostId,omitempty"`

	// Kind is which way it goes, written as remote.TunnelKind spells
	// it: "local", "remote" or "socks".
	Kind string `json:"kind"`

	// Listen is the address it listens on, and Target what it reaches.
	// A dynamic one has no target: whoever connects says where it is
	// going.
	Listen string `json:"listen"`
	Target string `json:"target,omitempty"`

	// Auto opens it whenever its machine connects, and as it is saved
	// with the machine connected; without it, it waits to be opened.
	Auto bool `json:"auto,omitempty"`

	// Name is what the user calls it, shown in place of its ports, and
	// empty for none.
	Name string `json:"name,omitempty"`
}

// Same reports whether two saved tunnels are the same tunnel, which is
// what stops one being kept twice.
//
// The machine is the same by its id when both have one, and by its name
// when either has none, the way a saved copy's ends are.
func (t SavedTunnel) Same(other SavedTunnel) bool {
	return sameEnd(t.Host, t.HostID, other.Host, other.HostID) && t.Kind == other.Kind &&
		t.Listen == other.Listen && t.Target == other.Target
}

// SavedCopy is a file copy the user asked to keep, so the same one can
// be run again without opening a browser to find the files.
//
// The ends are named rather than held: a machine that dropped and came
// back is a different connection under the same name, and a window is
// not there at all until this one connects to it again.
type SavedCopy struct {
	// From and To name the machines the copy is between, as the sidebar
	// names them. An empty one is the machine kakel runs on.
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`

	// FromID and ToID are the ids of the saved servers the ends are on,
	// and empty for a machine on no list. The name is what the row
	// shows and the id is what the copy is run on: a name can be given
	// up in a rename and given to another machine.
	//
	// A copy saved before servers had ids has none, and is given them
	// when a window opens with both lists.
	FromID string `json:"fromId,omitempty"`
	ToID   string `json:"toId,omitempty"`

	// FromWindow and ToWindow name the window an end is reached
	// through, and are empty for a machine this window reaches itself.
	FromWindow string `json:"fromWindow,omitempty"`
	ToWindow   string `json:"toWindow,omitempty"`

	// At is the directory the files are copied from, Into is where they
	// go, and Names is what is copied.
	At    string   `json:"at"`
	Into  string   `json:"into"`
	Names []string `json:"names"`
}

// Same reports whether two saved copies do the same work, which is what
// keeping one twice and forgetting one go by.
//
// An end is the same by its id when both have one, and by its name when
// either has none: a copy saved before servers had ids is still the one
// the same work would save now.
func (c SavedCopy) Same(o SavedCopy) bool {
	return sameEnd(c.From, c.FromID, o.From, o.FromID) &&
		sameEnd(c.To, c.ToID, o.To, o.ToID) &&
		c.FromWindow == o.FromWindow && c.ToWindow == o.ToWindow &&
		c.At == o.At && c.Into == o.Into && slices.Equal(sorted(c.Names), sorted(o.Names))
}

// sameEnd reports whether two ends of saved copies are on one machine.
func sameEnd(name, id, otherName, otherID string) bool {
	if id != "" && otherID != "" {
		return id == otherID
	}
	return name == otherName
}

// sorted is the names in order, so which way round they were picked out
// does not make one copy two.
func sorted(names []string) []string {
	out := slices.Clone(names)
	slices.Sort(out)
	return out
}

// Profile is a shell the user described, offered beside the shells
// kakel finds, as Windows Terminal offers its profiles.
type Profile struct {
	// ID names the profile in Shell and in a command id. It is given
	// once, from the first name, and a rename leaves it as it was, so a
	// shell kept for new terminals and a key bound to the profile stay
	// with it.
	ID   string `json:"id"`
	Name string `json:"name"`

	// HostID is the id of the saved server the profile runs on, and
	// empty for this computer.
	HostID string `json:"hostId,omitempty"`

	// Command is the program, then its arguments.
	Command []string `json:"command"`

	// Folder is where a new terminal on the profile starts, in place of
	// the start folder; empty for that.
	Folder string `json:"folder,omitempty"`

	// Env are variables the shell is started with, each NAME=value.
	Env []string `json:"env,omitempty"`

	// Setup says whether the shell is taught to say what it is doing;
	// unset, as its machine says: Shell Setup here, and on a saved
	// server, the server's own tick.
	Setup *bool `json:"setup,omitempty"`

	// Ended says when a pane whose program ended asks whether to start it again; otherwise the pane closes.
	Ended EndAsk `json:"ended,omitempty"`
}

// EndAsk says when a pane whose program ended asks whether to start it again.
type EndAsk string

// The choices for EndAsk.
const (
	// EndAskAlways asks every time, and is the default.
	EndAskAlways EndAsk = ""
	// EndAskFailed asks when the program failed or its status is unknown.
	EndAskFailed EndAsk = "failed"
	// EndAskNever never asks.
	EndAskNever EndAsk = "never"
)

// FoundProfile is what the user changed of a profile kakel finds
// itself, by the machine it is on, HostID, empty for this computer, and
// its ID: a shell's, such as "cmd" or "wsl:Ubuntu", "login" for a
// server's own shell, "home" for its home folder, or "drive:" and a
// drive's path. Empty fields leave the found profile's own.
type FoundProfile struct {
	HostID string `json:"hostId,omitempty"`
	ID     string `json:"id"`

	// Name is shown in its place.
	Name string `json:"name,omitempty"`

	// Hidden takes it out of every list that offers it: the palette,
	// the launcher, the tray, the menus, the Shell setting and the file
	// manager's sidebar.
	Hidden bool `json:"hidden,omitempty"`

	// Color and Icon are, for a folder, its colour and icon, as a
	// Favourite has them.
	Color string `json:"color,omitempty"`
	Icon  string `json:"icon,omitempty"`

	// Folder, Env, Setup and Ended are, for a terminal, as a Profile has them.
	Folder string   `json:"folder,omitempty"`
	Env    []string `json:"env,omitempty"`
	Setup  *bool    `json:"setup,omitempty"`
	Ended  EndAsk   `json:"ended,omitempty"`
}

// empty reports whether f changes nothing, and so need not be kept.
func (f FoundProfile) empty() bool {
	return f.Name == "" && !f.Hidden && f.Folder == "" && len(f.Env) == 0 && f.Setup == nil && f.Ended == EndAskAlways && f.Color == "" && f.Icon == ""
}

// AgentMay is what a hand-over allows an agent beyond reading a pane and
// typing into it.
//
// Every one of them is off unless the user ticks it, so the zero value
// is what a hand-over gives when nothing has been remembered.
type AgentMay struct {
	// Restart lets the agent start a closed pane's program again.
	Restart bool `json:"restart,omitempty"`

	// OpenMore lets it open another pane on the machine this one is on.
	OpenMore bool `json:"openMore,omitempty"`

	// ReadOnly refuses its typing, for watching without touching.
	ReadOnly bool `json:"readOnly,omitempty"`

	// ReadBack lets it read above the last clear.
	ReadBack bool `json:"readBack,omitempty"`
}

// Settings are the choices kakel remembers between runs.
//
// Settings that could not be read refuse to save. A file nobody could
// parse is somebody's settings, and replacing it with an empty one loses
// them for good; the failure is reported and the user gets to repair the
// file.
//
// Every change re-reads the file first, so a second window's work is
// never written over by a copy built from a stale read.
//
// Settings are safe to use from several goroutines.
type Settings struct {
	path string

	mu   sync.Mutex
	have stored

	// loadErr is why the file could not be read, and is what stops it
	// being written over.
	loadErr error

	// oldShared are the shells a kakel before this kept in the file for
	// machines shared with the user's kakels, as last read. They still
	// load, and stay until kakel moves them out, but none is written
	// that wasn't there: an older kakel refuses the file over one.
	oldShared map[string]string
}

// Dir returns the directory kakel keeps its files in.
func Dir() (string, error) { return conf.Dir() }

// Path returns where the settings live.
func Path() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, File), nil
}

// Load reads the settings.
//
// It always returns usable Settings, and an error when the file could not
// be read. Those settings remember nothing and will not save, so a window
// can still open while the user is told what is wrong with their file.
//
// A file that is not there is not an error: it is what the first run
// looks like.
func Load(path string) (*Settings, error) {
	s := &Settings{path: path}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s, s.rereadLocked()
}

// Unusable returns settings that remember nothing and will not save,
// because of err.
//
// It exists for a caller that could not work out where the file lives.
func Unusable(err error) *Settings {
	if err == nil {
		err = errors.New("the settings are unavailable")
	}
	return &Settings{loadErr: err}
}

// Err returns why the settings cannot be saved, or nil.
func (s *Settings) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadErr
}

// Path returns the file the settings are kept in.
func (s *Settings) Path() string { return s.path }

// ServeOn reports whether remote access, the Everything share, was on
// as kakel last closed.
func (s *Settings) ServeOn() bool { return s.Everything().On }

// PutServeOn writes down whether remote access is on, for the next run
// to offer.
func (s *Settings) PutServeOn(on bool) error {
	return s.EditShare(EverythingID, func(sh *Share) { sh.On = on })
}

// ServePort is the port remote access was last set to, and whether one
// was saved.
func (s *Settings) ServePort() (int, bool) {
	p := s.Everything().Where.Port
	if p == nil {
		return 0, false
	}
	return *p, true
}

// ServeReach is how far remote access was last set to be reachable
// from, and whether one was saved.
func (s *Settings) ServeReach() (string, bool) {
	r := s.Everything().Where.Reach
	return r, r != ""
}

// PutServe remembers the port remote access listens on and how far it
// reaches, and saves.
//
// The port is remembered as it was typed, so 0 stays 0 and goes on
// meaning whichever port is free.
func (s *Settings) PutServe(port int, reach string) error {
	return s.EditShare(EverythingID, func(sh *Share) { sh.Where.Port, sh.Where.Reach = &port, reach })
}

// AgentHost is the agent picked: the agent the first agent share with
// one has its prompt written for, and whether one was picked.
func (s *Settings) AgentHost() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := agentHostAt(s.have.Shares); i >= 0 {
		return s.have.Shares[i].Agent.Host, true
	}
	return "", false
}

// AgentHostOf is the agent the agent share id is for, or the agent
// picked when it has none, and whether there is one.
func (s *Settings) AgentHostOf(id string) (string, bool) {
	if sh, ok := s.Share(id); ok && sh.Agent != nil && sh.Agent.Host != "" {
		return sh.Agent.Host, true
	}
	return s.AgentHost()
}

// PutAgentHost keeps the agent the agent share id is for, and saves.
// With no agent share yet, the first is made for it.
func (s *Settings) PutAgentHost(id, name string) error {
	if name == "" {
		return errors.New("settings: the agent host has no name")
	}
	if _, ok := s.Share(id); !ok && id == AgentID && len(s.AgentShares()) == 0 {
		if _, err := s.AddAgentShare(); err != nil {
			return err
		}
	}
	return s.EditShare(id, func(sh *Share) { sh.Agent = &ShareAgent{Host: name} })
}

// Commands are the commands the user asked to keep, newest first.
func (s *Settings) Commands() []SavedCommand {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.have.Commands)
}

// KeepCommand puts a command at the front of the list and saves, keeping
// at most most of them. A command already in the list moves to the front
// with whatever it was given here.
//
// The list is edited after the file has been reread, not before, so a
// command another window saved in the meantime is kept.
func (s *Settings) KeepCommand(cmd SavedCommand, most int) error {
	return s.putCommands(func(have []SavedCommand) []SavedCommand {
		want := append([]SavedCommand{cmd}, dropLine(have, cmd.Line)...)
		if most > 0 && len(want) > most {
			want = want[:most]
		}
		return want
	})
}

// DropCommand takes a command out of the list and saves.
func (s *Settings) DropCommand(line string) error {
	return s.putCommands(func(have []SavedCommand) []SavedCommand {
		return dropLine(have, line)
	})
}

// Profiles are the shells the user described, in the order they were
// added.
func (s *Settings) Profiles() []Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.have.Profiles)
}

// PutProfile puts a profile in place of the one with its id, or after
// the rest when none has it, and saves.
//
// fit, when given, is handed the profiles as the file holds them now,
// not as this window last read them, and returns p as it is to be kept
// or why it cannot be. So a profile another kakel added since is seen:
// a new one's id is chosen among the ids that are free, and a name or
// command line already taken is refused.
func (s *Settings) PutProfile(p Profile, fit func(have []Profile) (Profile, error)) error {
	return s.putProfiles(func(have []Profile) ([]Profile, error) {
		if fit != nil {
			var err error
			if p, err = fit(have); err != nil {
				return nil, err
			}
		}
		if i := slices.IndexFunc(have, func(at Profile) bool { return at.ID == p.ID }); i >= 0 {
			have[i] = p
			return have, nil
		}
		return append(have, p), nil
	})
}

// DropProfile takes the profile with id out of the list and saves.
func (s *Settings) DropProfile(id string) error {
	return s.putProfiles(func(have []Profile) ([]Profile, error) {
		return slices.DeleteFunc(have, func(at Profile) bool { return at.ID == id }), nil
	})
}

// DropProfilesOn takes the profiles on the saved server hostID out of
// the list, and the one its new terminal runs, and saves.
func (s *Settings) DropProfilesOn(hostID string) error {
	if hostID == "" {
		return errors.New("settings: no server named")
	}
	return s.putProfiles(func(have []Profile) ([]Profile, error) {
		return slices.DeleteFunc(have, func(at Profile) bool { return at.HostID == hostID }), nil
	})
}

// putProfiles rereads the file, edits the list it holds and saves,
// unless the edit fails. A server's new terminal no longer runs a
// profile taken out.
func (s *Settings) putProfiles(edit func([]Profile) ([]Profile, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	profiles, err := edit(slices.Clone(s.have.Profiles))
	if err != nil {
		return err
	}
	before := s.have
	s.have.Profiles = profiles
	s.have.ServerShells = maps.Clone(s.have.ServerShells)
	maps.DeleteFunc(s.have.ServerShells, func(host, id string) bool { return !hasProfile(s.have.Profiles, host, id) })
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// ServerShell is the id of the profile the saved server hostID's new
// terminal runs, "" for the account's own shell.
func (s *Settings) ServerShell(hostID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.have.ServerShells[hostID]
}

// ServerShells are the profile each saved server's new terminal runs,
// by the server's id.
func (s *Settings) ServerShells() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.have.ServerShells)
}

// PutServerShell has the saved server hostID's new terminal run the
// profile profileID, or the account's own shell when that is empty,
// and saves.
func (s *Settings) PutServerShell(hostID, profileID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The file first, for the same reason PutServe reads it first.
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.ServerShells = maps.Clone(s.have.ServerShells)
	if profileID == "" {
		delete(s.have.ServerShells, hostID)
	} else {
		if s.have.ServerShells == nil {
			s.have.ServerShells = map[string]string{}
		}
		s.have.ServerShells[hostID] = profileID
	}
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// ProfileOrder is the order of each machine's profiles, by the
// machine's id.
func (s *Settings) ProfileOrder() map[string][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string][]string, len(s.have.ProfileOrder))
	for k, v := range s.have.ProfileOrder {
		out[k] = slices.Clone(v)
	}
	return out
}

// FilesDefault is the folder each machine's files open at, by the
// machine's id.
func (s *Settings) FilesDefault() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.have.FilesDefault)
}

// PutFilesDefault makes key the folder the machine hostID's files open
// at, and saves.
func (s *Settings) PutFilesDefault(hostID, key string) error {
	return s.put(func(f *stored) {
		f.FilesDefault = maps.Clone(f.FilesDefault)
		if f.FilesDefault == nil {
			f.FilesDefault = map[string]string{}
		}
		f.FilesDefault[hostID] = key
	})
}

// Locations are the folders saved for one machine alone.
func (s *Settings) Locations() []Favourite {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.have.Locations)
}

// EditLocations hands edit the locations as the file holds them now, as
// EditFavourites does, and keeps what it returns, unless it fails.
func (s *Settings) EditLocations(edit func([]Favourite) ([]Favourite, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	locs, err := edit(slices.Clone(s.have.Locations))
	if err != nil {
		return err
	}
	before := s.have
	s.have.Locations = slices.Clone(locs)
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// LocationOrder is the order of each machine's locations and found
// folders, by the machine's id.
func (s *Settings) LocationOrder() map[string][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string][]string, len(s.have.LocationOrder))
	for k, v := range s.have.LocationOrder {
		out[k] = slices.Clone(v)
	}
	return out
}

// PutLocationOrder keeps keys as the order of the locations and found
// folders of the machine hostID, and saves.
func (s *Settings) PutLocationOrder(hostID string, keys []string) error {
	return s.put(func(f *stored) {
		f.LocationOrder = maps.Clone(f.LocationOrder)
		if f.LocationOrder == nil {
			f.LocationOrder = map[string][]string{}
		}
		f.LocationOrder[hostID] = slices.Clone(keys)
	})
}

// DropFilesOn forgets where the files of the machine hostID open, its
// locations and their order, and saves: a machine shared with the
// user's kakels keeps them in its record instead.
func (s *Settings) DropFilesOn(hostID string) error {
	if hostID == "" {
		return errors.New("settings: no machine named")
	}
	return s.put(func(f *stored) {
		if _, ok := f.FilesDefault[hostID]; ok {
			f.FilesDefault = maps.Clone(f.FilesDefault)
			delete(f.FilesDefault, hostID)
		}
		if _, ok := f.LocationOrder[hostID]; ok {
			f.LocationOrder = maps.Clone(f.LocationOrder)
			delete(f.LocationOrder, hostID)
		}
		if slices.ContainsFunc(f.Locations, func(l Favourite) bool { return l.Machine == hostID }) {
			f.Locations = slices.DeleteFunc(slices.Clone(f.Locations), func(l Favourite) bool { return l.Machine == hostID })
		}
	})
}

// PutProfileOrder keeps ids as the order of the profiles on the machine
// hostID, and saves.
func (s *Settings) PutProfileOrder(hostID string, ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The file first, for the same reason PutServe reads it first.
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.ProfileOrder = maps.Clone(s.have.ProfileOrder)
	if s.have.ProfileOrder == nil {
		s.have.ProfileOrder = map[string][]string{}
	}
	s.have.ProfileOrder[hostID] = slices.Clone(ids)
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// NoDisconnectAsk are the machines, by id, whose Disconnect does not
// ask first.
func (s *Settings) NoDisconnectAsk() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.have.NoDisconnectAsk)
}

// PutDisconnectAsk has Disconnect on the machine id ask first, or not,
// and saves.
func (s *Settings) PutDisconnectAsk(id string, ask bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The file first, for the same reason PutServe reads it first.
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.NoDisconnectAsk = slices.DeleteFunc(slices.Clone(s.have.NoDisconnectAsk), func(at string) bool { return at == id })
	if !ask && id != "" {
		s.have.NoDisconnectAsk = append(s.have.NoDisconnectAsk, id)
	}
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// Found are the user's changes to the profiles kakel finds itself.
func (s *Settings) Found() []FoundProfile {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.have.Found)
}

// PutFound keeps f as the change to the found profile with its machine
// and id, in place of the one kept before; one that changes nothing is
// dropped. Then it saves.
func (s *Settings) PutFound(f FoundProfile) error {
	return s.putFound(func(have []FoundProfile) []FoundProfile {
		same := func(at FoundProfile) bool { return at.HostID == f.HostID && at.ID == f.ID }
		if i := slices.IndexFunc(have, same); i >= 0 {
			have[i] = f
		} else {
			have = append(have, f)
		}
		return slices.DeleteFunc(have, FoundProfile.empty)
	})
}

// DropFoundOn forgets the changes to the found profiles on the saved
// server hostID, as the server is removed, and saves.
func (s *Settings) DropFoundOn(hostID string) error {
	if hostID == "" {
		return errors.New("settings: no server named")
	}
	return s.putFound(func(have []FoundProfile) []FoundProfile {
		return slices.DeleteFunc(have, func(at FoundProfile) bool { return at.HostID == hostID })
	})
}

// putFound rereads the file, edits the found profiles it holds and
// saves.
func (s *Settings) putFound(edit func([]FoundProfile) []FoundProfile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.Found = edit(slices.Clone(s.have.Found))
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// hasProfile reports whether profiles holds id on the saved server
// hostID.
func hasProfile(profiles []Profile, hostID, id string) bool {
	if strings.HasPrefix(hostID, SharedMachinePrefix) {
		// A machine shared with the user's kakels keeps its profiles in
		// the network's store, and its shell in the network's folder.
		// One a kakel before that wrote here still reads, so kakel can
		// move it out. None is written here now, as an older kakel
		// refuses the file over one: saveLocked turns a new one away.
		return true
	}
	return slices.ContainsFunc(profiles, func(p Profile) bool { return p.ID == id && p.HostID == hostID })
}

// SharedMachinePrefix starts the ID of a machine shared with the user's
// kakels, as remote.SharedPrefix: its profiles are kept in the network's
// store.
const SharedMachinePrefix = "shared-"

// Tunnels are the tunnels the user asked to keep, newest first.
func (s *Settings) Tunnels() []SavedTunnel {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.have.Tunnels)
}

// KeepTunnel puts a tunnel at the front of the list and saves, keeping
// at most most of them. One already in the list moves to the front.
func (s *Settings) KeepTunnel(t SavedTunnel, most int) error {
	return s.putTunnels(func(have []SavedTunnel) []SavedTunnel {
		want := append([]SavedTunnel{t}, dropTunnel(have, t)...)
		if most > 0 && len(want) > most {
			want = want[:most]
		}
		return want
	})
}

// ReplaceTunnel puts now in the list in was's place, as an edit does,
// and saves; was not in it, now goes to the front.
func (s *Settings) ReplaceTunnel(was, now SavedTunnel, most int) error {
	return s.putTunnels(func(have []SavedTunnel) []SavedTunnel {
		i := slices.IndexFunc(have, func(at SavedTunnel) bool { return at.Same(was) })
		if i < 0 {
			want := append([]SavedTunnel{now}, dropTunnel(have, now)...)
			if most > 0 && len(want) > most {
				want = want[:most]
			}
			return want
		}
		have[i] = now
		// Edited into one saved already: the one edited stands for both.
		for j := len(have) - 1; j >= 0; j-- {
			if j != i && have[j].Same(now) {
				have = slices.Delete(have, j, j+1)
			}
		}
		return have
	})
}

// DropTunnel takes a tunnel out of the list and saves.
func (s *Settings) DropTunnel(t SavedTunnel) error {
	return s.putTunnels(func(have []SavedTunnel) []SavedTunnel {
		return dropTunnel(have, t)
	})
}

// dropTunnel is the list without one tunnel.
func dropTunnel(have []SavedTunnel, t SavedTunnel) []SavedTunnel {
	return slices.DeleteFunc(have, func(at SavedTunnel) bool { return at.Same(t) })
}

// FillServerIDs gives the saved commands, tunnels and copies that name a
// machine but carry no id the id idOf gives for that name, and saves if
// any of them changed. idOf answers empty for a name on no list.
//
// For settings saved before servers had ids. Done once, when the window
// has both lists, rather than when each is used: the names are trusted
// to mean what they meant when they were saved, and the longer that is
// left the likelier a rename has made them mean something else.
//
// An end of a copy behind a window is left alone. Its name is from that
// window's list, not from the one idOf reads.
func (s *Settings) FillServerIDs(idOf func(name string) string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	changed := false
	fill := func(name string, id *string) {
		if *id != "" || name == "" {
			return
		}
		if got := idOf(name); got != "" {
			*id, changed = got, true
		}
	}
	before := s.have
	commands := slices.Clone(s.have.Commands)
	for i := range commands {
		fill(commands[i].Host, &commands[i].HostID)
	}
	tunnels := slices.Clone(s.have.Tunnels)
	for i := range tunnels {
		fill(tunnels[i].Host, &tunnels[i].HostID)
	}
	copies := slices.Clone(s.have.Copies)
	for i := range copies {
		if copies[i].FromWindow == "" {
			fill(copies[i].From, &copies[i].FromID)
		}
		if copies[i].ToWindow == "" {
			fill(copies[i].To, &copies[i].ToID)
		}
	}
	if !changed {
		return nil
	}
	s.have.Commands, s.have.Tunnels, s.have.Copies = commands, tunnels, copies
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// putTunnels rereads the file, edits the list it holds and saves.
func (s *Settings) putTunnels(edit func([]SavedTunnel) []SavedTunnel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.Tunnels = edit(slices.Clone(s.have.Tunnels))
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// putCommands rereads the file, edits the list it holds and saves.
func (s *Settings) putCommands(edit func([]SavedCommand) []SavedCommand) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.Commands = edit(slices.Clone(s.have.Commands))
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// Copies are the copies the user keeps, newest first.
func (s *Settings) Copies() []SavedCopy {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.have.Copies)
}

// KeepCopy puts a copy at the front of the list and saves, keeping at
// most most of them. One already in the list moves to the front.
func (s *Settings) KeepCopy(saved SavedCopy, most int) error {
	return s.putCopies(func(have []SavedCopy) []SavedCopy {
		want := append([]SavedCopy{saved}, dropCopy(have, saved)...)
		if most > 0 && len(want) > most {
			want = want[:most]
		}
		return want
	})
}

// DropCopy takes a copy out of the list and saves.
func (s *Settings) DropCopy(saved SavedCopy) error {
	return s.putCopies(func(have []SavedCopy) []SavedCopy {
		return dropCopy(have, saved)
	})
}

// putCopies rereads the file, edits the list it holds and saves.
func (s *Settings) putCopies(edit func([]SavedCopy) []SavedCopy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.Copies = edit(slices.Clone(s.have.Copies))
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// dropCopy is the copies with one of them left out.
func dropCopy(have []SavedCopy, want SavedCopy) []SavedCopy {
	return slices.DeleteFunc(have, func(c SavedCopy) bool { return c.Same(want) })
}

// dropLine is the commands with one line left out.
func dropLine(have []SavedCommand, line string) []SavedCommand {
	return slices.DeleteFunc(have, func(cmd SavedCommand) bool { return cmd.Line == line })
}

// Theme is the colour theme the window is drawn in, and whether one
// was picked.
func (s *Settings) Theme() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.have.Theme == nil {
		return "", false
	}
	return *s.have.Theme, true
}

// PutTheme remembers the colour theme, and saves.
func (s *Settings) PutTheme(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The file first, for the same reason PutServe reads it first.
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.Theme = &name
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// FontSize is the size the text is drawn at, in points, and whether one
// was ever written down.
func (s *Settings) FontSize() (float64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.have.FontSize == nil {
		return 0, false
	}
	return *s.have.FontSize, true
}

// FontFamily is the typeface picked in Settings or the palette, and whether one
// was ever picked.
func (s *Settings) FontFamily() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.have.FontFamily == nil {
		return "", false
	}
	return *s.have.FontFamily, true
}

// PutFontFamily remembers the typeface picked, and saves.
func (s *Settings) PutFontFamily(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.FontFamily = &name
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// PutFontSize remembers the size the text is drawn at, and saves.
func (s *Settings) PutFontSize(pt float64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The file first, for the same reason PutServe reads it first.
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.FontSize = &pt
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// WindowPlace is where a window was on the screen, and whether it was
// maximized: X and Y its top left corner, W and H its size, all in the
// screen's own coordinates, as gunim reads them. A maximized window's
// are where it goes back to when it is no longer maximized. Scale is
// the screen's coordinates per logical pixel there, so a window opened
// after the scale changed keeps its size; 0 where it was not known.
type WindowPlace struct {
	X         float32 `json:"x"`
	Y         float32 `json:"y"`
	W         float32 `json:"width"`
	H         float32 `json:"height"`
	Maximized bool    `json:"maximized,omitempty"`
	Scale     float32 `json:"scale,omitempty"`
}

// UnmarshalJSON reads a place, passing over fields it does not know, so
// a field a later kakel adds does not lock this one out of the file.
func (p *WindowPlace) UnmarshalJSON(raw []byte) error {
	type plain WindowPlace
	var out plain
	if err := json.Unmarshal(raw, &out); err != nil {
		return err
	}
	*p = WindowPlace(out)
	return nil
}

// placeScale is the scale of a window's place, kept beside the place
// with the place's bounds: a kakel that knows no scale rewrites the
// place and keeps this as it was, and then the bounds tell the scale is
// another place's.
type placeScale struct {
	X     float32 `json:"x"`
	Y     float32 `json:"y"`
	W     float32 `json:"width"`
	H     float32 `json:"height"`
	Scale float32 `json:"scale"`
}

// UnmarshalJSON reads a scale, passing over fields it does not know.
func (sc *placeScale) UnmarshalJSON(raw []byte) error {
	type plain placeScale
	var out plain
	if err := json.Unmarshal(raw, &out); err != nil {
		return err
	}
	*sc = placeScale(out)
	return nil
}

// of reports whether the scale is place p's.
func (sc *placeScale) of(p WindowPlace) bool {
	return sc != nil && sc.X == p.X && sc.Y == p.Y && sc.W == p.W && sc.H == p.H
}

// placeField picks a window's place and its scale in the file.
type placeField func(f *stored) (**WindowPlace, **placeScale)

func mainWindow(f *stored) (**WindowPlace, **placeScale)  { return &f.Window, &f.WindowScale }
func filesWindow(f *stored) (**WindowPlace, **placeScale) { return &f.FilesWindow, &f.FilesWindowScale }

// Window is where the window was as it last closed, and whether that
// was ever written down.
func (s *Settings) Window() (WindowPlace, bool) { return s.place(mainWindow) }

// PutWindow remembers where the window is, and saves.
func (s *Settings) PutWindow(p WindowPlace) error { return s.putPlace(mainWindow, p) }

// FilesWindow is where a window of file manager panes alone was as it
// last closed, and whether that was ever written down.
func (s *Settings) FilesWindow() (WindowPlace, bool) { return s.place(filesWindow) }

// PutFilesWindow remembers where a window of file manager panes alone
// is, and saves.
func (s *Settings) PutFilesWindow(p WindowPlace) error { return s.putPlace(filesWindow, p) }

// place returns the place field picks, with its scale where the scale
// kept is that place's, and whether one was written down.
func (s *Settings) place(field placeField) (WindowPlace, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, scale := field(&s.have)
	if *at == nil {
		return WindowPlace{}, false
	}
	p := **at
	if p.Scale == 0 && (*scale).of(p) {
		p.Scale = (*scale).Scale
	}
	return p, true
}

// putPlace remembers p in the place field picks, its scale beside it,
// and saves.
func (s *Settings) putPlace(field placeField, p WindowPlace) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	at, scale := field(&s.have)
	place := p
	place.Scale = 0
	*at, *scale = &place, nil
	if p.Scale > 0 {
		*scale = &placeScale{X: p.X, Y: p.Y, W: p.W, H: p.H, Scale: p.Scale}
	}
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// Keys are the key files the user keeps, newest first.
func (s *Settings) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.have.Keys)
}

// KeepKey puts a key file at the front of the list and saves, keeping at
// most most of them. One already in the list moves to the front.
func (s *Settings) KeepKey(path string, most int) error {
	return s.putKeys(func(have []string) []string {
		want := append([]string{path}, dropKey(have, path)...)
		if most > 0 && len(want) > most {
			want = want[:most]
		}
		return want
	})
}

// RemoveSavedKey takes a key file off the list and saves. The file itself is
// left where it is.
func (s *Settings) RemoveSavedKey(path string) error {
	return s.putKeys(func(have []string) []string { return dropKey(have, path) })
}

// putKeys rereads the file, edits the list it holds and saves.
func (s *Settings) putKeys(edit func([]string) []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.Keys = edit(slices.Clone(s.have.Keys))
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// dropKey is the key files with one left out.
func dropKey(have []string, path string) []string {
	return slices.DeleteFunc(have, func(at string) bool { return at == path })
}

// Tray reports whether kakel shows a tray icon and keeps running there
// once its last window closes, which it does until told not to.
func (s *Settings) Tray() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.have.NoTray == nil || !*s.have.NoTray
}

// Update choices, as the settings write them.
const (
	UpdatesOff     = "off"
	UpdatesNotify  = "notify"
	UpdatesInstall = "install"
)

// Updates is what kakel does with a newer release: UpdatesOff,
// UpdatesInstall, or UpdatesNotify, which it does until told otherwise.
func (s *Settings) Updates() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch s.have.Updates {
	case UpdatesOff, UpdatesInstall:
		return s.have.Updates
	}
	return UpdatesNotify
}

// Beta reports whether updates take beta releases too, and whether the
// user said: unset, it is for the build to say.
func (s *Settings) Beta() (on, set bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.have.Beta == nil {
		return false, false
	}
	return *s.have.Beta, true
}

// PutBeta keeps whether updates take beta releases too, and saves.
func (s *Settings) PutBeta(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.Beta = &on
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// PutUpdates keeps what kakel does with a newer release, and saves.
func (s *Settings) PutUpdates(what string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.Updates = what
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// LauncherKey is the launcher's key as written in the settings, or ""
// for the one kakel comes with.
func (s *Settings) LauncherKey() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.have.LauncherKey
}

// GuestName is what the user called itself as it last joined a shared
// window, or "" for never.
func (s *Settings) GuestName() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.have.GuestName
}

// PutGuestName keeps what the user calls itself as a guest, and saves.
func (s *Settings) PutGuestName(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.GuestName = name
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// PutLauncherKey keeps the launcher's key, and saves.
func (s *Settings) PutLauncherKey(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.LauncherKey = key
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// Local is this computer's settings: the folder a new terminal starts
// in, empty for home.
func (s *Settings) Local() (start string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.have.StartFolder
}

// PutLocal keeps this computer's settings, and saves.
func (s *Settings) PutLocal(start string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.StartFolder = start
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// SecretHints are the hashes of the logins and key files the secrets
// keep something for, and whether they have been taken from the secrets
// yet.
func (s *Settings) SecretHints() ([]string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.have.SecretHints), s.have.SecretHintsKnown
}

// PutSecretHints keeps the hashes of the logins and key files the
// secrets keep something for, and saves.
func (s *Settings) PutSecretHints(hints []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.SecretHints, s.have.SecretHintsKnown = slices.Clone(hints), true
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// Favourite is a folder saved on a machine: Machine is its ID, empty
// for this computer, and Name the name the user gave it, empty for the
// folder's own.
type Favourite struct {
	Machine string `json:"machine,omitempty"`
	Path    string `json:"path"`
	Name    string `json:"name,omitempty"`
	// Color and Icon are the favourite's colour and icon, by the names
	// the file manager gives them; empty for a plain folder.
	Color string `json:"color,omitempty"`
	Icon  string `json:"icon,omitempty"`
}

// Favourites are the folders saved on any machine, and whether the
// folders saved before them were moved to them.
func (s *Settings) Favourites() (favs []Favourite, moved bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.have.Favourites), s.have.FavouritesMoved
}

// PutFavourites keeps the favourites, and saves.
func (s *Settings) PutFavourites(favs []Favourite) error {
	return s.EditFavourites(func([]Favourite) ([]Favourite, error) { return favs, nil })
}

// EditFavourites hands edit the favourites as the file holds them now,
// not as this window last read them, and keeps what it returns, unless
// it fails. So a favourite another kakel pinned since is not lost.
func (s *Settings) EditFavourites(edit func([]Favourite) ([]Favourite, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	favs, err := edit(slices.Clone(s.have.Favourites))
	if err != nil {
		return err
	}
	before := s.have
	s.have.Favourites = slices.Clone(favs)
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// SeedFavourites adds defaults to the favourites, once, after those
// there are, leaving out a folder a favourite already names, and saves.
// Once seeded, it does nothing, so a default removed stays removed.
func (s *Settings) SeedFavourites(defaults []Favourite) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	if s.have.FavouritesSeeded {
		return nil
	}
	before := s.have
	favs := slices.Clone(s.have.Favourites)
	for _, f := range defaults {
		if !slices.ContainsFunc(favs, func(o Favourite) bool { return o.Machine == f.Machine && o.Path == f.Path }) {
			favs = append(favs, f)
		}
	}
	s.have.Favourites, s.have.FavouritesSeeded = favs, true
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// MoveFolders makes the folders saved before there were favourites into
// favourites, once, and saves: this computer's LocalFolders first, then
// from, the folders pinned before and those of the servers. A folder a favourite already
// names is left out.
func (s *Settings) MoveFolders(from []Favourite) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	if s.have.FavouritesMoved {
		return nil
	}
	before := s.have
	favs := slices.Clone(s.have.Favourites)
	add := func(f Favourite) {
		if !slices.ContainsFunc(favs, func(o Favourite) bool { return o.Machine == f.Machine && o.Path == f.Path }) {
			favs = append(favs, f)
		}
	}
	for _, path := range s.have.LocalFolders {
		add(Favourite{Path: path})
	}
	for _, f := range from {
		add(f)
	}
	s.have.Favourites, s.have.FavouritesMoved, s.have.LocalFolders = favs, true, nil
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// What kakel does at start about serving its window again.
const (
	ServeAsk    = ""
	ServeAlways = "always"
	ServeNever  = "never"
)

// ServeAtStart is what kakel does at start about serving its window
// again: ServeAsk, ServeAlways or ServeNever.
func (s *Settings) ServeAtStart() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.have.ServeAtStart
}

// PutServeAtStart keeps what kakel does at start about serving its
// window again, and saves.
func (s *Settings) PutServeAtStart(what string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.ServeAtStart = what
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// Where files asked for from the launcher or the tray open.
const (
	// LauncherFilesTab opens them in a tab of the window last worked in.
	LauncherFilesTab = ""
	// LauncherFilesBeside opens them there too, in a split beside the
	// file manager with the keyboard, when one has it.
	LauncherFilesBeside = "beside"
	// LauncherFilesWindow opens them in a window of their own.
	LauncherFilesWindow = "window"
)

// LauncherFiles is where files asked for from the launcher or the tray
// open: LauncherFilesTab, LauncherFilesBeside or LauncherFilesWindow.
func (s *Settings) LauncherFiles() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.have.LauncherFiles
}

// PutLauncherFiles keeps where files from the launcher or the tray
// open, and saves.
func (s *Settings) PutLauncherFiles(where string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.LauncherFiles = where
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// TrayHinted reports whether the user was told kakel starts in the tray.
func (s *Settings) TrayHinted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.have.TrayHinted
}

// PutTrayHinted keeps that the user was told kakel starts in the tray,
// and saves.
func (s *Settings) PutTrayHinted() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.TrayHinted = true
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// OldSkillOffered reports whether kakel has offered to remove the skill an earlier kakel wrote.
func (s *Settings) OldSkillOffered() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.have.OldSkillOffered
}

// PutOldSkillOffered keeps that kakel offered to remove the old skill, and saves.
func (s *Settings) PutOldSkillOffered() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.OldSkillOffered = true
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// PutTray turns the tray icon on or off, and saves.
func (s *Settings) PutTray(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	off := !on
	s.have.NoTray = &off
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// ShellSetup reports whether a shell on this machine is taught to say
// what it is doing. Nothing saved means it is.
func (s *Settings) ShellSetup() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.have.ShellSetup == nil || *s.have.ShellSetup
}

// TermProgram is what the window calls itself in TERM_PROGRAM, and is
// empty for kakel's own name.
func (s *Settings) TermProgram() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.have.TermProgram == nil {
		return ""
	}
	return *s.have.TermProgram
}

// PutTermProgram writes what the window calls itself, and saves. An
// empty name goes back to kakel's own.
func (s *Settings) PutTermProgram(called string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The file first, for the same reason PutServe reads it first.
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	if called = strings.TrimSpace(called); called == "" {
		s.have.TermProgram = nil
	} else {
		s.have.TermProgram = &called
	}
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// WordStops returns the characters that end a word in text fields, and
// false when none are saved, for gunim's own.
func (s *Settings) WordStops() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.have.WordStops == nil {
		return "", false
	}
	return *s.have.WordStops, true
}

// PutWordStops writes the characters that end a word in text fields,
// and saves. With set false it goes back to gunim's own.
func (s *Settings) PutWordStops(stops string, set bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The file first, for the same reason PutServe reads it first.
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	if set {
		s.have.WordStops = &stops
	} else {
		s.have.WordStops = nil
	}
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// PasteCheck reports whether a paste of several lines, or a large one,
// opens in an editor first. Nothing saved means it does.
func (s *Settings) PasteCheck() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.have.PasteCheck == nil || *s.have.PasteCheck
}

// PutPasteCheck turns that on or off, and saves.
func (s *Settings) PutPasteCheck(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The file first, for the same reason PutServe reads it first.
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.PasteCheck = &on
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// PutShellSetup turns that on or off, and saves.
func (s *Settings) PutShellSetup(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The file first, for the same reason PutServe reads it first.
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.ShellSetup = &on
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// Shell is the shell a new pane was last opened on, and whether one was
// saved.
func (s *Settings) Shell() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.have.Shell == nil {
		return "", false
	}
	return *s.have.Shell, true
}

// PutShell remembers which shell a new pane runs, and saves.
func (s *Settings) PutShell(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The file first, for the same reason PutServe reads it first.
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.Shell = &id
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// ForgetShell takes the pick away, so a new pane runs whatever the
// machine's own default is, and saves.
func (s *Settings) ForgetShell() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The file first, for the same reason PutServe reads it first.
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	s.have.Shell = nil
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}

// rereadLocked reads the file into the settings, replacing what they
// hold.
//
// A file that is not there leaves nothing remembered and no error: that
// is what the first run looks like, and also what it looks like after the
// user deletes it.
func (s *Settings) rereadLocked() error {
	if s.path == "" {
		// Nothing was ever read, so there is nothing to reread. Settings
		// built by Unusable keep the reason they are unusable.
		if s.loadErr == nil {
			s.loadErr = errors.New("settings: nowhere to keep the settings")
		}
		return s.loadErr
	}

	have, err := read(s.path)
	if err != nil {
		s.loadErr = err
		s.have = stored{}
		return err
	}
	s.loadErr = nil
	s.have = have
	s.oldShared = sharedShells(have.ServerShells)
	return nil
}

// sharedShells are the entries of shells for machines shared with the
// user's kakels.
func sharedShells(shells map[string]string) map[string]string {
	var out map[string]string
	for host, id := range shells {
		if strings.HasPrefix(host, SharedMachinePrefix) {
			if out == nil {
				out = map[string]string{}
			}
			out[host] = id
		}
	}
	return out
}

// read parses the file, or says why it could not.
func read(path string) (stored, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		// No version either: the version written is the one this build
		// writes, stamped on the way out.
		var file stored
		moveSharing(&file)
		moveShareNames(&file)
		return file, nil
	}
	if err != nil {
		return stored{}, fmt.Errorf("settings: read %s: %w", path, err)
	}

	// A key written twice is not a file to guess at: Go's decoder keeps
	// the last one, so the next save would make that permanent.
	if err := jsoncheck.NoRepeatedKeys(raw); err != nil {
		return stored{}, fmt.Errorf("settings: %s: %w", path, err)
	}

	// The version before the rest, or settings written by a newer
	// kakel that also added a field are turned away for the field
	// instead, in the decoder's words rather than in words the user can
	// act on.
	var version struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(raw, &version); err != nil {
		return stored{}, fmt.Errorf("settings: %s is not readable: %w", path, err)
	}
	switch {
	case version.Version > fileVersion:
		return stored{}, fmt.Errorf(
			"settings: %s was written by a newer kakel (version %d)", path, version.Version)
	case version.Version < 1:
		// Covers a file of "null" or "{}" as well as one written with no
		// version at all.
		return stored{}, fmt.Errorf("settings: %s has no version number", path)
	}

	// One set of settings, and nothing after it.
	whole := json.NewDecoder(bytes.NewReader(raw))
	var one json.RawMessage
	if err := whole.Decode(&one); err != nil {
		return stored{}, fmt.Errorf("settings: %s is not readable: %w", path, err)
	}
	if _, err := whole.Token(); !errors.Is(err, io.EOF) {
		return stored{}, fmt.Errorf("settings: there is more in %s than one set of settings", path)
	}

	// Nothing is dropped on the way through. A setting this build does
	// not know about, written by a newer kakel sharing the file, as a
	// roaming profile does between machines, is kept as it is and
	// written back with the rest. Within a setting, what isn't known
	// turns the file away, as it can't be kept apart.
	var file stored
	known, rest, err := jsoncheck.SplitUnknown(one, &file)
	if err != nil {
		return stored{}, fmt.Errorf("settings: %s is not readable: %w", path, err)
	}
	dec := json.NewDecoder(bytes.NewReader(known))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		return stored{}, fmt.Errorf("settings: %s is not readable: %w", path, err)
	}
	file.rest = rest
	moveSharing(&file)
	moveShareNames(&file)
	if err := check(file); err != nil {
		return stored{}, fmt.Errorf("settings: %s: %w", path, err)
	}
	return file, nil
}

// check reports a value that cannot be read back, or nil.
func check(file stored) error {
	if err := checkSharing(file); err != nil {
		return err
	}
	// Which agents there are is the window's business, not this package's, so only an empty name is
	// turned away: it names nothing and could not be offered back to the dialog.
	if h := file.AgentHost; h != nil && *h == "" {
		return errors.New("the agent host has no name")
	}
	// Which shells there are is the window's business, not this package's, so only an empty id is
	// turned away: it names nothing and could not be opened.
	if sh := file.Shell; sh != nil && *sh == "" {
		return errors.New("the shell has no id")
	}
	// Which themes there are is the window's business, so only an empty
	// name is turned away: it names nothing and could not be found.
	if th := file.Theme; th != nil && *th == "" {
		return errors.New("the theme has no name")
	}
	profiles := make(map[string]bool, len(file.Profiles))
	for i, p := range file.Profiles {
		// What a profile runs is the window's business, so only one
		// that names nothing is turned away: it could not be opened.
		if p.ID == "" {
			return fmt.Errorf("profile %d has no id", i+1)
		}
		if len(p.Command) == 0 || p.Command[0] == "" {
			return fmt.Errorf("profile %d, %q, has nothing to run", i+1, p.Name)
		}
		// One id twice over opens the first whichever is picked.
		if profiles[p.ID] {
			return fmt.Errorf("profile %d, %q, is in the list twice", i+1, p.ID)
		}
		profiles[p.ID] = true
	}
	for host, id := range file.ServerShells {
		// A profile that is not there, or is another machine's, could
		// not be opened on the server.
		if host == "" || !hasProfile(file.Profiles, host, id) {
			return fmt.Errorf("server %q runs %q, which is not one of its profiles", host, id)
		}
	}
	if err := checkMachineFolders(file.MachineFolders); err != nil {
		return err
	}
	kept := make(map[string]bool, len(file.Keys))
	for i, path := range file.Keys {
		// Which key files there are is the window's business, so only an
		// empty path is turned away: it names nothing and could not be
		// offered back.
		if path == "" {
			return fmt.Errorf("key file %d has no path", i+1)
		}
		if kept[path] {
			return fmt.Errorf("key file %d, %q, is in the list twice", i+1, path)
		}
		kept[path] = true
	}
	seen := make(map[string]bool, len(file.Commands))
	for i, cmd := range file.Commands {
		// What runs is the window's business, so only an empty line is
		// turned away: it names nothing and could not be offered back.
		if cmd.Line == "" {
			return fmt.Errorf("saved command %d has nothing to run", i+1)
		}
		// A line twice over is a dead key in the dialog that offers
		// them: stepping from it lands on itself.
		if seen[cmd.Line] {
			return fmt.Errorf("saved command %d, %q, is in the list twice", i+1, cmd.Line)
		}
		seen[cmd.Line] = true
	}
	for i, saved := range file.Copies {
		// Which files there are is the window's business, so only a copy
		// with nothing to copy is turned away: it names nothing and
		// could not be run.
		if len(saved.Names) == 0 {
			return fmt.Errorf("saved copy %d has nothing to copy", i+1)
		}
		// One twice over is a dead cross in the dialog that offers them:
		// forgetting either takes both out of the file and leaves a row
		// nothing answers.
		if slices.ContainsFunc(file.Copies[:i], saved.Same) {
			return fmt.Errorf("saved copy %d, %q, is in the list twice", i+1, saved.Names[0])
		}
	}
	return checkLayouts(file.Layouts)
}

// saveLocked writes the settings out.
//
// Through a temporary file in the same directory and a rename, so a crash
// or a full disk leaves the old settings where they were rather than half
// of the new ones.
func (s *Settings) saveLocked() error {
	if s.loadErr != nil {
		// The one place the rule lives, so a mutator added later cannot
		// forget it.
		return fmt.Errorf("%w: %w", ErrUnsaveable, s.loadErr)
	}
	if s.path == "" {
		return errors.New("settings: nowhere to save the settings")
	}
	// Nothing is written that cannot be read back, or a bad write locks
	// the user out of their own settings: every later change rereads the
	// file first and fails on the same thing.
	if err := check(s.have); err != nil {
		return fmt.Errorf("settings: will not write the settings %s: %w", s.path, err)
	}
	// A shared machine's shell is kept in the network's folder. One the
	// file held as read may stay, so the rest of the file still saves,
	// but none is added or changed here.
	for host, id := range sharedShells(s.have.ServerShells) {
		if was, ok := s.oldShared[host]; !ok || was != id {
			return fmt.Errorf("settings: will not write the settings %s: server %q is shared with your computers, and its shell is kept in the network's folder", s.path, host)
		}
	}
	s.have.Version = fileVersion
	stampShareNames(&s.have)
	raw, err := json.MarshalIndent(withOldSharing(s.have), "", "  ")
	if err != nil {
		return fmt.Errorf("settings: write the settings %s: %w", s.path, err)
	}
	// The settings a newer kakel wrote, and this one doesn't know.
	if raw, err = jsoncheck.AppendUnknown(raw, s.have.rest); err != nil {
		return fmt.Errorf("settings: write the settings %s: %w", s.path, err)
	}
	raw = append(raw, '\n')

	// The file the path really names. A rename replaces a link rather
	// than what it points at, so a settings file linked in from
	// somewhere else would be quietly detached and stop being updated.
	// Only "it is not there" means there is no link to follow, which is
	// what the first save meets.
	path, err := filepath.EvalSymlinks(s.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		path = s.path
	case err != nil:
		return fmt.Errorf("settings: write the settings %s: %w", s.path, err)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("settings: write the settings %s: %w", s.path, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("settings: write the settings %s: %w", s.path, err)
	}
	name := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return fmt.Errorf("settings: write the settings %s: %w", s.path, err)
	}
	// Flushed before the rename, or a crash can leave the new name
	// pointing at an empty file.
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return fmt.Errorf("settings: write the settings %s: %w", s.path, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("settings: write the settings %s: %w", s.path, err)
	}
	if err := rename(name, path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("settings: write the settings %s: %w", s.path, err)
	}
	return nil
}
