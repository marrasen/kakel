package guestview

import (
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/look"
)

// Page is which page shows.
type Page uint8

// The pages, in the order they come.
const (
	// PageJoin asks for the guest's name.
	PageJoin Page = iota
	// PageWaiting waits for the host's answer, or, after a reload, for
	// the connection.
	PageWaiting
	// PageWindow is the shared window.
	PageWindow
	// PageOver says how it ended.
	PageOver
)

// State is what the page shows.
type State struct {
	Page Page

	// Name is what the guest calls itself, as first shown.
	Name string
	// Busy says a Join is on its way, and Trouble why the last one did
	// not get there.
	Busy    bool
	Trouble string
	// Kakel is how far the link is on its way to kakel installed here,
	// from the join page's Open in kakel. While it is on its way, or
	// there, the page does not join.
	Kakel Handed

	// Lost says the connection is lost and being made again, and Why what
	// keeps it from being, where there is more to say.
	Lost bool
	Why  string

	// Over says how it ended.
	Over Over

	// HostName and the rest are the shared window's, once the guest is
	// in. They stay as they were while the connection is lost.
	HostName string
	CanType  bool
	// Layout is the host's windows, each its own branch of the one tree,
	// and Windows the windows, in the same order: none where the host's
	// panes stand in no window it says.
	Layout  dock.Layout
	Windows []Window
	Panes   []guestconn.Pane
	HostIn  string
	// Files is what the guest may do with the share's folder, Folder
	// what the folder is called, and Folders the count of folders the
	// host has shared.
	Files   guestconn.FilesMay
	Folder  string
	Folders uint32
	// Shows counts the times the folder came to be shown in the Files panes:
	// each has file managers of its own, and so a place of its own for each.
	// The page may miss that the folder was gone in between.
	Shows uint32
	// Room is how large the host's panes are laid out, their bars with
	// them, and Cell a terminal's cell there, in the host's logical
	// pixels: zero where the host has not said.
	Room, Cell geom.Size
	// GuestSizes says the page sets the size of the terminals it shows:
	// the panes fill it, their text the page's own size, and the host
	// sizes each program to what fits.
	GuestSizes bool
	// Held are the terminals on the screen that are not shown, and why.
	Held map[string]Held
	// Shut are the terminals whose panes are not open, or have yet to
	// show their first screen: what is typed in one waits for that.
	Shut map[string]bool
	// Untyped counts, by pane, the times something typed was for nobody,
	// and Conn the connections there have been.
	Untyped map[string]int
	Conn    int

	// Theme is what the host's panes and their tabs are drawn in, with
	// the host's own colours, and Own what the page says itself is.
	// Themes counts the themes there have been.
	Theme  look.Themed
	Own    theme.Theme
	Themes int
}

// Window is one of the host's windows: what it is called, "" where the
// host does not say, and its panes, in the order they stand.
type Window struct {
	// ID names the window from one state to the next: the first of its
	// panes, as the host says no name of its own for a window.
	ID    string
	Title string
	Panes []string
}

// Over is a page that says how it ended.
type Over struct {
	Title, Text string
	// Act is what can be done about it, and Word the button for that.
	Act  Act
	Word string
	// Browser says the link may do in a browser what it cannot here, as
	// the browser runs the host's own kakel: kakel offers it for a share
	// it joined.
	Browser bool
}

// Handed is how far the link is on its way to kakel installed on the
// machine.
type Handed uint8

// How far the link is on its way to kakel, in the order it goes.
const (
	// HandedNot is a link not handed to kakel: the join page itself.
	HandedNot Handed = iota
	// HandedOpening is a link handed to kakel, the page waiting to see
	// whether kakel took it.
	HandedOpening
	// HandedOpened is a link kakel took: the page went out of sight.
	HandedOpened
	// HandedMissing is a link nothing took: kakel may not be installed.
	HandedMissing
	// HandedUnsure is a link the page cannot tell of: it lost the
	// keyboard and got it back, as to a browser's question whether to
	// open kakel, which may have been answered either way.
	HandedUnsure
)

// Held is why a terminal is not shown.
type Held uint8

// Why a terminal is not shown.
const (
	// HeldLarge is one a page cannot hold with the others.
	HeldLarge Held = iota + 1
	// HeldMany is one of too many at once.
	HeldMany
)

// Act is what a guest can do at the end.
type Act uint8

// What a guest can do at the end.
const (
	ActNone Act = iota
	// ActRetry tries once more.
	ActRetry
	// ActHere has the window here, and not in the other tab.
	ActHere
)

// Intents, from the page.
type (
	// Join joins as Name.
	Join struct{ Name string }
	// Leave leaves the share, for good.
	Leave struct{}
	// ToKakel hands the link to kakel installed here, where the join page
	// offers it, and JoinHere has the join page back, to join in the page
	// after all. GetKakel opens the page kakel is downloaded from.
	ToKakel  struct{}
	JoinHere struct{}
	GetKakel struct{}
	// Do does what the page at the end offers.
	Do struct{ Act Act }
	// Shown says which panes are on the screen.
	Shown struct{ Panes []string }
	// In says which pane the guest is in.
	In struct{ Pane string }
	// Follows says whether the guest follows the host: while it does, it
	// is in whichever pane the host is in.
	Follows struct{ On bool }
	// Fits says how many columns and rows a terminal has room for on the
	// page, at the page's own size of text.
	Fits struct {
		Pane       string
		Cols, Rows int
	}
)

// The topic the State is published on, and what else the view is told.
const topic = "guest"

// outputArrived tells the view that a program wrote.
type outputArrived struct{}

// notCopied tells the view that the browser kept a copy off the
// clipboard.
type notCopied struct{ why string }

// rang tells the view that a pane's bell rang.
type rang struct{ pane string }
