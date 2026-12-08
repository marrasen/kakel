package guestconn

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/marrasen/kakel/jail"
	"github.com/marrasen/kakel/serve"
)

// Secret is what a link carries: the key it signs in with, and a hash of
// the host's key, which the host is checked by.
type Secret = serve.LinkSecret

// ParseSecret reads a Secret from a link.
func ParseSecret(text string) (Secret, error) { return serve.ParseLinkSecret(text) }

// Key is a guest's own key, made by its tab and kept by it, so that the
// same tab comes back as the same guest after a reload or a lost network.
type Key [ed25519.SeedSize]byte

// keyText is how a key is written for a tab to keep.
var keyText = base64.RawURLEncoding.Strict()

// NewKey makes a key for a guest.
func NewKey() (Key, error) {
	var k Key
	if _, err := rand.Read(k[:]); err != nil {
		return Key{}, fmt.Errorf("make the guest's key: %w", err)
	}
	return k, nil
}

// String is the key as text, for a tab to keep.
func (k Key) String() string { return keyText.EncodeToString(k[:]) }

// ParseKey reads what String wrote.
func ParseKey(text string) (Key, error) {
	raw, err := keyText.DecodeString(text)
	if err != nil || len(raw) != len(Key{}) {
		return Key{}, errors.New("that is not a guest's key")
	}
	return Key(raw), nil
}

// Lasting is the key kept for k past the page, where the host lets its
// guest come back from another tab: made from k, and k not from it, so
// whoever reads it where it is kept past the tab has only a key the host
// lets back while it lets anyone back from elsewhere.
func (k Key) Lasting() Key {
	return Key(sha256.Sum256(append([]byte("kakel lasting key v1\x00"), k[:]...)))
}

// private is the key as Go's crypto has it.
func (k Key) private() ed25519.PrivateKey { return ed25519.NewKeyFromSeed(k[:]) }

// Phase is how far the guest has come.
type Phase uint8

const (
	// PhaseJoin is a guest to say who it is.
	PhaseJoin Phase = iota
	// PhaseWaiting is a guest the host is being asked about.
	PhaseWaiting
	// PhaseIn is a guest the host let in.
	PhaseIn
	// PhaseOver is the end of it.
	PhaseOver
)

// View is how far the guest has come, and the window once it is in.
type View struct {
	Phase Phase
	State State
}

// Reason is why a share is over, or the guest's part in it: what serve
// says as a client goes, as serve.GoingStopped is.
type Reason string

const (
	// ReasonStopped is the host's Stop Sharing.
	ReasonStopped Reason = serve.GoingStopped
	// ReasonRefused is a host who said no.
	ReasonRefused Reason = serve.GoingRefused
	// ReasonExpired is a link nobody joined with in time.
	ReasonExpired Reason = serve.GoingExpired
	// ReasonUnanswered is a host who was asked and did not answer.
	ReasonUnanswered Reason = serve.GoingUnanswered
	// ReasonAway is a guest who was gone too long.
	ReasonAway Reason = serve.GoingAway
	// ReasonLeft is a guest who left.
	ReasonLeft Reason = serve.GoingLeft
	// ReasonWindowClosed is the window closed, and ReasonQuitting the
	// host's kakel: what the host says as it ends the share for those.
	ReasonWindowClosed Reason = "window-closed"
	ReasonQuitting     Reason = "quitting"
	// ReasonUsed is a link somebody has joined with.
	ReasonUsed Reason = serve.GoingUsed
	// ReasonReplaced is a guest who opened the window somewhere else, told
	// to where it was.
	ReasonReplaced Reason = serve.GoingReplaced
)

// reasonOf is the reason a going says, ReasonStopped for one this kakel
// does not know: a share that ended is what any of them says.
func reasonOf(going string) Reason {
	switch r := Reason(going); r {
	case ReasonRefused, ReasonExpired, ReasonUnanswered, ReasonAway, ReasonLeft, ReasonWindowClosed,
		ReasonQuitting, ReasonUsed, ReasonReplaced:
		return r
	}
	return ReasonStopped
}

// EndedError says the host ended it, and why.
type EndedError struct{ Reason Reason }

func (e *EndedError) Error() string { return "the share is over: " + string(e.Reason) }

// Is makes errors.Is compare the reason.
func (e *EndedError) Is(target error) bool {
	other, ok := target.(*EndedError)
	return ok && other.Reason == e.Reason
}

// What Dial, Join and Session.Err say, besides an EndedError of another
// reason, for errors.Is.
var (
	ErrUsed     error = &EndedError{ReasonUsed}
	ErrExpired  error = &EndedError{ReasonExpired}
	ErrRefused  error = &EndedError{ReasonRefused}
	ErrReplaced error = &EndedError{ReasonReplaced}
	// ErrWrongHost is a far end that is not the one the link is for.
	ErrWrongHost = errors.New("the other end is not the kakel the link is for")
	// ErrDenied is a far end that knows neither the link nor the key.
	ErrDenied = errors.New("the link is not one that kakel gave")
	// ErrLost is a connection that failed, worth another try.
	ErrLost = errors.New("the connection was lost")
	// ErrNotShared is a pane the host does not show.
	ErrNotShared = errors.New("that pane is not shared")
	// ErrNoFiles is a share with no folder.
	ErrNoFiles = errors.New("no files are shared")
	// ErrOtherVersion is a host and a guest that speak another protocol
	// each. The error is a *VersionError, which says whose is older.
	ErrOtherVersion = errors.New("the other end runs another version of kakel")
)

// VersionError is a host and a guest that speak another protocol each.
// errors.Is finds ErrOtherVersion in it.
type VersionError struct {
	// Host is the host's protocol, and Guest the guest's: serve's, but
	// for a host of package guest's kind, whose number is below any of
	// serve's that guests speak.
	Host, Guest int
}

func (e *VersionError) Error() string {
	return fmt.Sprintf("the host speaks protocol %d, and this kakel %d", e.Host, e.Guest)
}

// Is makes errors.Is find ErrOtherVersion.
func (e *VersionError) Is(target error) bool { return target == ErrOtherVersion }

// HostOlder says the host is the older of the two.
func (e *VersionError) HostOlder() bool { return e.Host < e.Guest }

// Kind is what a pane is.
type Kind string

const (
	// KindTerminal is a pane the guest may be shown.
	KindTerminal Kind = "terminal"
	// KindOther is one that is not shared, which stands in the layout and
	// says so.
	KindOther Kind = "other"
	// KindFiles is a Files pane, which shows the share's folder where the
	// guest may have files, and is not shared where it may not.
	KindFiles Kind = "files"
)

// Pane is one pane of the shared window, as its guest is told of it.
type Pane struct {
	// ID names it, for as long as it stands in the window.
	ID    string
	Title string
	Kind  Kind
	// Icon names the picture it has in the host's window.
	Icon string
	// Cols and Rows are a terminal's size.
	Cols, Rows int
	// Ended says its program has ended.
	Ended bool
	// Asking is what the host's agent asks for typed into the terminal,
	// while it waits for it.
	Asking string
	// HostSized says the terminal has a size the guest's page does not
	// set, though the state says GuestSizes.
	HostSized bool
	// Folder is where a Files pane is, inside the share's folder, as
	// "/Reports/2026", and "" where it is elsewhere.
	Folder string
}

// FilesMay is what a guest may do with the share's folder.
type FilesMay = jail.May

// What a guest may do with the share's folder.
const (
	FilesNone   = jail.None
	FilesLook   = jail.Look
	FilesChange = jail.Change
)

// FileEvent is something a guest did in the share's folder, and FileOp
// what.
type (
	FileEvent = jail.Event
	FileOp    = jail.Op
)

// What a guest did in the share's folder.
const (
	FileDownloaded = jail.Downloaded
	FileUploaded   = jail.Uploaded
	FileRenamed    = jail.Renamed
	FileRemoved    = jail.Removed
	FolderCreated  = jail.FolderCreated
	FileChanged    = jail.Changed
	FileTimed      = jail.Timed
	FileWriting    = jail.Writing
)

// IsPartFile reports whether p is a file the jail writes an upload to
// before it is whole.
func IsPartFile(p string) bool { return jail.IsPart(p) }

// State is the shared window, or windows, as they stand.
type State struct {
	// HostName is who shares it.
	HostName string
	// CanType says the guest may type.
	CanType bool
	// Layout is the first window's splits and tabs as gunim's dock.Node
	// writes them, and Theme the host's theme as guestlook writes it.
	// Windows has every window, the first again among them.
	Layout, Theme json.RawMessage
	Windows       []Window
	Panes         []Pane
	// HostIn is the pane the host is in.
	HostIn string
	// Files is what the guest may do with the share's folder, Folder what
	// it is called, and Folders a count of the folders shared.
	Files   FilesMay
	Folder  string
	Folders uint32
	// Room is how large the first window's panes are laid out, and Cell
	// a terminal's cell there, in the host's logical pixels: zero where
	// it has not said.
	Room, Cell Size
	// GuestSizes says the guest's page sets the size of the terminals it
	// shows.
	GuestSizes bool
	// AwayFor is how long the host keeps the share for a guest whose
	// connection is lost: zero for serve's own, AwayForever for as long
	// as the share goes on.
	AwayFor time.Duration
	// Lasting says the share lets the guest's key be kept past the tab.
	Lasting bool
	// KeepPast says what the page does with the key kept past the tab.
	KeepPast KeepPast
}

// KeepPast is what a page does with the key it keeps past the tab.
type KeepPast int

const (
	// KeepWait leaves what the page kept as it is: the share has not
	// said yet whether it is Lasting, or it is and the host has not yet
	// taken the key this connection handed it. A page that came back
	// has its key from before, which the host lets in until it takes
	// the new one, so letting go of it now would leave a page closed
	// meanwhile with a link used.
	KeepWait KeepPast = iota
	// KeepOff lets go of it: the share is not Lasting.
	KeepOff
	// KeepOn keeps it: the share is Lasting, and the host has the key.
	KeepOn
)

// Window is one of the host's windows with panes of the share in it.
type Window struct {
	// Title is what the window is called, "" where the host does not say.
	Title string
	// Layout is its splits and tabs as gunim's dock.Node writes them.
	Layout json.RawMessage
	// Room is how large its panes are laid out, and Cell a terminal's
	// cell there, in the host's logical pixels: zero where it has not
	// said.
	Room, Cell Size
}

// AwayFor is how long a share is kept for a guest who is away where the
// host does not say.
const AwayFor = serve.AwayFor

// AwayForever is a State.AwayFor that keeps a share for a guest who is
// away until the host stops it.
const AwayForever time.Duration = -1

// Size is a width and a height, in the host's logical pixels.
type Size struct{ W, H float32 }

// Cells is the size of a terminal, in columns and rows.
type Cells struct{ Cols, Rows int }

// The most of what the host says that a guest keeps.
const (
	mostPanes           = 256
	mostWindows         = 64
	mostCols, mostRows  = 1000, 500
	mostName, mostTitle = 40, 300
	mostFolder          = 4096
	mostRoom, mostCell  = 32 << 10, 512
)

// within is s where it is no larger than most either way, and zero where
// it is not.
func (s Size) within(most float32) Size {
	if !(s.W > 0 && s.W <= most && s.H > 0 && s.H <= most) {
		return Size{}
	}
	return s
}

// goodSize reports whether a screen of cols by rows is one to hold.
func goodSize(cols, rows int) bool {
	return cols > 0 && rows > 0 && cols <= mostCols && rows <= mostRows
}

// plain is s without what a page should not show, and no longer than
// most characters.
func plain(s string, most int) string { return jail.Plain(s, most) }

// FolderPath is p where it is a path from the top of the share's folder a
// Files pane may be told of: whole, clean, with slashes, no longer than
// mostFolder, and with nothing in its names that is not plain. Any other
// is "", the top.
func FolderPath(p string) string {
	if p == "" || len(p) > mostFolder || p[0] != '/' || path.Clean(p) != p || p == "/" {
		return ""
	}
	for name := range strings.SplitSeq(p[1:], "/") {
		if name == "" || name == "." || name == ".." || plain(name, mostFolder) != name || strings.Contains(name, `\`) {
			return ""
		}
	}
	return p
}
