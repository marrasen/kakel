package serve

import (
	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/jail"
)

// What one kakel says to another.
//
// Kept to SSH's own shapes wherever there is one that fits. A session
// channel carries the bytes of a program, a window-change request
// carries the size, and an exit-status request carries how it ended --
// the same three things an SSH shell is made of, so both ends can use
// the library's own framing rather than inventing a frame to put inside
// it.
//
// The names carry @kakel so that an ordinary SSH client connecting
// to a serving window is refused by name rather than being handed a
// shell it did not ask for. What it may have is a tunnel, ssh -L or
// ssh -J, on the standard direct-tcpip channel.
const (
	// SessionChannel opens something to work in on the machine being
	// served. Its payload is openSession.
	//
	// Exported because a machine that refuses an ordinary SSH session
	// names it in the refusal, and the client that has to recognise that
	// refusal must match the name rather than a copy of it.
	SessionChannel = "session@gridterm"

	// reqWindowChange says the pane the session is drawn in has changed
	// size. Its payload is windowChange, which is the shape OpenSSH
	// uses for the same thing.
	reqWindowChange = "window-change"

	// reqExitStatus says how the program ended. Its payload is
	// exitStatus.
	reqExitStatus = "exit-status"

	// reqExitSignal says the program ended with no exit status: killed
	// by a signal, or ended some way that gave none. Its payload is
	// exitSignal, the shape SSH uses for the same thing. It comes before
	// reqExitStatus, which says 1 for a window of an older build, which
	// knows only that.
	reqExitSignal = "exit-signal"

	// reqPing asks for an answer to show the connection still carries one. Every kakel refuses it, which is answer
	// enough.
	reqPing = "ping@kakel"

	// reqOpened says what the served window calls what it just opened.
	// Its payload is opened, and it is sent once, before any of the
	// program's own bytes, so a client drawing a pane for it can tell
	// that pane from the row the served window publishes for it.
	reqOpened = "opened@gridterm"

	// reqStartAgain asks the served window to start again the program of
	// something it has open whose program has ended, in the same pane.
	// Its payload is opened, naming it the way Attach does.
	//
	// A request on the connection rather than a field of openSession,
	// which is positional and would break every session between two
	// builds that disagreed about it. A window of an older build throws
	// an unknown request away with a bare no, which a client takes as
	// "cannot" and does something else.
	reqStartAgain = "start-again@gridterm"

	// reqStartAgainConnected is reqStartAgain for a program started
	// again only over a connection the served window already holds: it
	// is refused rather than dialled, for an agent, which may not open
	// connections. Its payload is opened.
	reqStartAgainConnected = "start-again-connected@gridterm"

	// reqDisconnect asks the served window to close its connection to a
	// machine it reaches. Its payload is logOf, which names the machine.
	// The no carries the reason; a window of an older build says a bare
	// no, which a client takes as "cannot".
	reqDisconnect = "disconnect@gridterm"

	// reqTunnels tells the served window the tunnels a client holds
	// through it, all of them each time they change, for it to show whose
	// streams it carries. Its payload is a JSON list of TunnelNote, as a
	// string. No answer is asked for; a window of an older build drops
	// it.
	reqTunnels = "tunnels@gridterm"

	// SessionOnChannel opens something new on a machine the served
	// window reaches, or a command on its own: a terminal, or a command
	// when one is given. Its payload is openOn.
	//
	// A channel of its own rather than more of openSession, which is
	// positional: a window of an older build refuses a channel it does
	// not know by name, and the client says that it cannot, rather than
	// both ends misreading each other.
	SessionOnChannel = "session-on@gridterm"

	// SessionInChannel is SessionOnChannel as a layout opens a pane
	// through the served window: its payload is openOn too, but Dir is
	// the folder a terminal on the served window's own machine starts in
	// as well as a command's, and what cannot be opened is refused with
	// the reason, as a channel's refusal, rather than said in a session
	// that ends at once. A folder that is not there is refused with
	// rejectNoFolder, for the client to ask again without it.
	//
	// A channel of its own, for the same reason SessionOnChannel is one:
	// a window of an older build refuses it by name, and the client
	// opens with SessionOnChannel instead, saying the folder could not
	// be restored, rather than having it silently dropped.
	SessionInChannel = "session-in@gridterm"

	// AttachInChannel is an attach, as SessionChannel's openSession asks
	// for one, refused with the reason, as a channel's refusal, when
	// what it names is not open, rather than taken and then said in a
	// session that ends at once: for a client that opens something new
	// in its place then, as a layout watching a pane again does. Its
	// payload is openSession. A window of an older build refuses it by
	// name.
	AttachInChannel = "attach-in@gridterm"

	// SessionWindowChannel opens a new terminal on the served window's own machine, in one of its windows, for a
	// client that reaches the whole of it and shows that window as its own. Its payload is openInWindow. A window of
	// an older build refuses it by name.
	SessionWindowChannel = "session-window@kakel"

	// reqCloseThere, on a session channel, asks the served window to
	// close the pane it opened for that session: a pane a client asked
	// for and no longer wants, as a layout's pane closed while it was
	// being opened. Only what was opened for that channel can be closed
	// this way, so it names nothing. A window of an older build says a
	// bare no, and the pane stays open there.
	reqCloseThere = "close-there@gridterm"

	// chanDial carries one stream of a tunnel: the served window dials
	// Addr from a machine it reaches, and the channel carries the bytes
	// both ways. Its payload is dialOn. It is refused, saying why, when
	// the dial fails.
	chanDial = "tcp@gridterm"

	// chanPort carries one stream to a port this kakel offers its
	// network, by the port's name: the served window dials the address
	// it offers the port at, and nothing else. A SOCKS port takes
	// Target, the address the stream goes to. Its payload is portOn.
	// Only the kakels of the network reach it (Config.Port), and a
	// window of an older build refuses it as a channel it doesn't know.
	chanPort = "port@kakel"

	// chanDirect is a plain SSH client's tunnel, as ssh -L and ssh -J
	// ask for one: the standard channel, RFC 4254 section 7.2.
	chanDirect = "direct-tcpip"

	// chanLog carries the connection log the served window keeps for a
	// machine it reaches, as a session that only reads: what it has so
	// far, and each line as it is written. Its payload is logOf.
	chanLog = "log@gridterm"
)

// rejectNoFolder is the reason SessionInChannel is refused with for a
// folder that is not there: a number of kakel's own, past those RFC 4254
// gives, as the refusal's words are for people and may change.
const rejectNoFolder ssh.RejectionReason = 0x6b616b01

// rejectNotOpen is the reason AttachInChannel is refused with for what
// is not open, as the attacher returns ErrNotOpen for it.
const rejectNotOpen ssh.RejectionReason = 0x6b616b02

// opened names what the served window opened, in the same three parts a
// client would use to ask for it again.
//
// The same fields as Attached, in the same order, so the two convert
// into each other and the compiler refuses the conversion the moment
// they stop matching.
type opened struct {
	ID   string
	Host string
	Kind string
}

// openSession is what a client asks for when it opens a session
// channel: the size of the pane it will be drawn in.
//
// SSH's own encoding is positional: there are no field names and no
// room for a field one end knows and the other does not. So both
// windows have to be the same build, and one that is not is refused by
// name when this fails to parse.
//
// The size comes with the request rather than in one that follows it. A
// program reads the size as it starts, and one that started at eighty
// by twenty-four and was told the truth afterwards has already drawn
// its first screen wrong.
type openSession struct {
	Cols uint32
	Rows uint32

	// Attach names something the served window already has open, to
	// work in that rather than start something new. Empty asks for
	// something new.
	//
	// It is the ID of an Open the served window sent down the control
	// channel, so a client can only ask for what it was told about.
	Attach string

	// AttachHost and AttachKind are the machine and the sort of thing
	// that Open said it was.
	//
	// They are not authorisation: the key the client signed with is what
	// decides whether it may be here at all. They are integrity. An ID
	// names a place in a list the served window builds afresh, and if
	// ids ever stop being a counter that is never reused, one that has
	// been handed out again would silently connect a client to something
	// else. The label is deliberately not among them: a shell sets its
	// own title, so it changes at every prompt.
	AttachHost string
	AttachKind string
}

// openOn is what a client asks for when it opens a session on a machine
// the served window reaches: the size of the pane it will be drawn in,
// the machine, as the served window's Open named it (its Key), and the
// command to run there, split on spaces, in Dir. No command asks for a
// terminal. Host "" is the served window's own machine.
type openOn struct {
	Cols    uint32
	Rows    uint32
	Host    string
	Command string
	Dir     string
}

// dialOn is what a client asks for when it opens a stream: the machine,
// as the served window's Open named it, "" for its own, and the address
// to reach from there.
type dialOn struct {
	Host string
	Addr string
}

// portOn is a stream to a port a kakel offers, by its name, and for a
// SOCKS port where it goes.
type portOn struct {
	Name   string
	Target string
}

// logOf is the machine whose connection log a client asks for, as the
// served window's Open named it.
type logOf struct {
	Host string
}

// TunnelNote is one tunnel a client holds through the served window: the
// machine its streams are dialled from, as the served window's Open
// named it, "" for its own, and what the tunnel says it forwards.
type TunnelNote struct {
	Host  string `json:"host"`
	Label string `json:"label"`
}

// tunnelsSaid is reqTunnels' payload: the notes, as JSON.
type tunnelsSaid struct {
	JSON string
}

// windowChange is the size of the pane a session is drawn in.
//
// The pixel sizes are part of the shape OpenSSH uses and are sent as
// zero: a pane is measured in cells, and the two ends do not share a
// font to turn those into pixels with.
type windowChange struct {
	Cols     uint32
	Rows     uint32
	WidthPx  uint32
	HeightPx uint32
}

// exitSignal is how a program ended that gave no exit status: the
// signal, "" when it was not one, and the rest of SSH's shape, unused.
type exitSignal struct {
	Signal     string
	CoreDumped bool
	Error      string
	Lang       string
}

// exitStatus is how a program ended.
type exitStatus struct {
	Status uint32
}

// chanFiles carries a file session on the machine being served, or on
// a machine that window is connected to. Its payload is openFiles, and
// no payload at all asks for the machine being served. The channel
// carries the bytes; what runs on it is the window's business.
const chanFiles = "files@gridterm"

// chanClipboard carries an image from a client to the clipboard of the
// window being served, so a program running there can be pasted one.
//
// A channel of its own rather than a line down the control channel: a
// screenshot is megabytes, and the control channel is what says what a
// window has open. One would hold up the other.
//
// The client writes the image as a PNG and stops writing. The window
// answers with nothing when the image landed, and with why it did not
// when it did not, so there is no framing to agree on beyond that.
const chanClipboard = "clipboard@gridterm"

// mostClipboardBytes is the largest image a window will take. A
// screenshot of a large screen is a few megabytes; this is well past
// that, and it is what stops a client filling this window's memory.
const mostClipboardBytes = 64 << 20

// chanControl carries what the window being served has open.
//
// The client opens it; the served window writes a snapshot down it
// whenever what it has open changes, and reads nothing back. One line
// of JSON per snapshot, because a snapshot is a list of a length
// neither end knows in advance and SSH's own encoding has no good shape
// for that. It carries no bytes of anybody's program, so the cost of
// the encoding does not matter.
const chanControl = "control@gridterm"

// OpenTerminal is an Open's Kind for a terminal, as kakel's window
// calls it to the windows and phones it serves.
const OpenTerminal = "Terminal"

// Open is one thing the window being served has open.
//
// Its own type rather than conns.Entry: an entry carries the closures
// that reveal and close the thing, which mean nothing on the other side
// of a wire, and the two would drift apart the moment one of them
// gained a field the other could not carry.
type Open struct {
	// ID names this one for as long as it is open, so the client can
	// ask about it again.
	ID string `json:"id"`

	// Host is the machine it is on, as the served window calls it. That
	// window's "Local" is this one's "the machine I took over".
	Host string `json:"host"`

	// HostID is what the served window knows that machine by, which
	// its name may change under. A window that sends one sends Host to
	// be shown, and takes HostID back where it asks for the machine. A
	// window from before sends neither, or Host alone.
	HostID string `json:"hostId,omitempty"`

	// Kind, Label and Note are what the panel says about it. Kind is in
	// gridterm's words: OpenTerminal for a terminal.
	Kind  string `json:"kind"`
	Label string `json:"label"`
	Note  string `json:"note"`

	// Shell says it is a terminal with a shell in it, so its label is
	// what the shell calls itself. Any other's may be a command line,
	// which may hold a password: a command's, and one of a window of an
	// older build, which never says.
	Shell bool `json:"shell,omitempty"`

	// State is what it is doing: opened, active, settled or closed.
	State string `json:"state"`

	// Window says the machine it is on is another kakel the served
	// window has taken over, rather than a machine it has a shell on.
	//
	// A client cannot open anything there: it is a window, with panes of
	// its own, and the files behind it are that window's to serve. So a
	// client shows it as a window and offers nothing on it.
	Window bool `json:"window,omitempty"`

	// Cols and Rows are how big the screen is over there, for something
	// with a screen, and zero for anything else.
	//
	// Watching does not resize it: it is drawn on that machine too, and
	// a window that shrank somebody's shell to fit a pane they are not
	// looking at would reach further than it was asked to. So the size
	// is sent instead, and the pane watching it can say what it is.
	Cols int `json:"cols,omitempty"`
	Rows int `json:"rows,omitempty"`

	// Ended says its program has ended, and the pane waits to be started
	// again or closed. A window of an older build never says it.
	Ended bool `json:"ended,omitempty"`

	// Phone is the ID of the phone whose window it stands in: a window
	// that holds what that phone opened. Its page finds its own
	// terminals by it, and by their labels, also after the served kakel
	// started again. "" for any other window, from an older build, and
	// to a client held to some panes.
	Phone string `json:"phone,omitempty"`
}

// Key is what the machine it is on goes by when asked for again: its ID
// in the served window, or its name from a window that sends none.
func (o Open) Key() string {
	if o.HostID != "" {
		return o.HostID
	}
	return o.Host
}

// HasScreen reports whether this is something a watcher can be shown.
//
// The size is what says so: only something with a screen carries one.
// A connection, a tunnel or a client working in that window is a row on
// its panel and nothing a second pair of eyes can be put on.
func (o Open) HasScreen() bool { return o.Cols > 0 && o.Rows > 0 }

// Snapshot is everything the window being served has open.
type Snapshot struct {
	// Window is what the served window calls itself, for a client
	// showing several at once.
	Window string `json:"window"`

	// Run is a token the served window makes at random as it starts, the
	// same for as long as it runs: the IDs in Open are that run's, and a
	// client that kept one to come back to takes it as naming the same
	// pane only under the same token. A window of an older build sends
	// none, and nothing is come back to there.
	Run string `json:"run,omitempty"`

	// Open is what it has open, in the order it opened them.
	Open []Open `json:"open"`

	// Folders are the folders saved for the machines it is connected
	// to, by the key its Opens name each by, for a client to offer.
	Folders map[string][]string `json:"folders,omitempty"`

	// Machines are the machines it is connected to, by that same key,
	// with their names, for a client to give each a heading with
	// nothing open there too. A window of an older build sends none.
	Machines []Machine `json:"machines,omitempty"`

	// Going says the window is about to close the connection on
	// purpose, and why. Empty in an ordinary snapshot, and the only
	// field set when it is not: a client that reads one of these leaves
	// its list of what is open alone.
	//
	// Without it a window that stopped sharing and a network that
	// dropped look the same at the other end, and the client shows a
	// socket error for something the user did on purpose.
	Going string `json:"going,omitempty"`

	// Watch says the client it is sent to may only watch: what it
	// types and the sizes it asks for are dropped. Only a client held to
	// a Scope without Type is told it.
	Watch bool `json:"watch,omitempty"`

	// Waiting says the client it is sent to signed in to a share that
	// asks, and waits for the user to let it in: it reaches nothing
	// until a snapshot without it comes. A client of an older build
	// sees an empty list it may only watch.
	Waiting bool `json:"waiting,omitempty"`

	// Whole says the client it is sent to reaches everything: it may
	// open shells and reach files, as remote access does, rather than
	// being held to a share's panes and folders. Publish sets it on
	// every snapshot; a scoped client is sent none. A window of an
	// older build never sends it.
	Whole bool `json:"whole,omitempty"`

	// Shared are the folders of this machine a scoped client reaches,
	// each by its name at the top of its file session, and what it may
	// do there. A client that reaches everything, or nothing, is sent
	// none, and so is one a window of an older build serves.
	Shared []SharedFolder `json:"shared,omitempty"`

	// Phone is, to a phone's browser alone, what the user called that
	// phone in the roster, for its page to say: "pixel". Any other client
	// is sent none, and so is one a window of an older build serves.
	Phone string `json:"phone,omitempty"`
}

// SharedFolder is one folder a scoped client reaches, as it is told of
// it: by its name at the top of its file session, not where it is.
type SharedFolder struct {
	Name string   `json:"name"`
	May  jail.May `json:"may"`
}

// Machine is a machine a window is connected to: Key as its Opens name
// it, and Name as the window calls it.
type Machine struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// Why a window closes a connection on purpose. A client that is told
// one of these says what happened instead of showing a network error.
const (
	// GoingStopped says the window stopped sharing.
	GoingStopped = "stopped"

	// GoingKicked says this client in particular was thrown out, while
	// the window goes on serving anybody else.
	GoingKicked = "kicked"
)

// reqKeep hands the served window a key for the client to come back to
// its seat in a share with, as BackUser, if its connection drops. Its
// payload is keepKey. A window of an older build says a bare no.
const reqKeep = "keep@kakel"

// reqKeepLasting hands the served window a key for the client to come
// back with past the page it signed in from, as a browser keeps one for
// its other tabs: only while its share is Lasting, by any user name. Its
// payload is keepKey, signed as reqKeep's is. A window of an older build
// says a bare no.
const reqKeepLasting = "keep-lasting@kakel"

// reqShareOf asks the served window which share the client signed in
// to, for it to name that share when it comes back, as BackTo makes the
// user name. The reply to a share's client is shareOf; a client of
// remote access is told no, saying why. A window of an older build says
// a bare no.
//
// A request of its own rather than a field of Snapshot or of anything
// else already said: every client asks it once, after signing in, and a
// share's ID is no business of the panes a snapshot lists.
const reqShareOf = "share-of@kakel"

// shareOf is the reply to reqShareOf.
type shareOf struct {
	Share string
}

// keepKey is a key handed over with reqKeep, and its signature of
// keepData for the connection, which proves the client holds it.
type keepKey struct {
	Key []byte
	Sig []byte
}

// openFiles is what a client asks for when it opens a file session: the
// machine whose files it wants.
//
// Empty, and no payload at all, both ask for the machine the served
// window is on. That is what a client of an older build sends, and what
// a client asking for the window's own disk sends.
type openFiles struct {
	// Host is the machine as the served window calls it, which is the
	// name that window sent down the control channel.
	Host string
}

// Requests on the control channel, which carries more than the list of
// what is open since Protocol 1. Each is a request of its own on the
// channel, never sent wanting an answer, rather than a line of JSON
// among the snapshots: a client of an older build reads every line as a
// Snapshot, and a line that was not one would empty its list. Both ends
// of an older build drop requests on the control channel unread, so a
// kakel that does not know one of these loses nothing by being sent it.
//
// Each payload is a positional struct of its own, which never gains or
// reorders a field. Something new is a new request.
const (
	// From the served window.

	// reqFocus says which pane the served window's user is in. Its
	// payload is focusSaid. A scoped client is told "" while that pane is
	// not one of its own.
	reqFocus = "focus@kakel"

	// reqLayout says how the served window's panes stand: its windows'
	// splits and tabs, as JSON of a list of WindowLayout, in a
	// layoutSaid. A scoped client is told only the windows with its panes
	// in, with only its panes in them.
	reqLayout = "layout@kakel"

	// reqTheme says the served window's theme, as the served window
	// writes it, in a themeSaid. serve does not read it.
	reqTheme = "theme@kakel"

	// reqSizeBy says who sets the size of the panes the client is in, in
	// a sizeBySaid.
	reqSizeBy = "size-by@kakel"

	// From the client.

	// reqIn says which pane the client is in, or that it follows the
	// served window's user into whichever pane that is. Its payload is
	// inSaid.
	reqIn = "in@kakel"

	// reqShown names the panes the client has on screen, as JSON of a
	// list of their IDs, in a shownSaid. A client that says it sets the
	// size only of those, while the share has the client set it.
	reqShown = "shown@kakel"

	// reqArrange asks the served window to arrange one of its windows as the client has it, for a client that
	// reaches the whole of it: JSON of a WindowLayout, and of the panes the client knew were in it, in an
	// arrangeSaid. It wants an answer.
	reqArrange = "arrange@kakel"

	// reqEnd asks the served window to close one of its panes, ending what runs in it, for a client that reaches the
	// whole of it: the pane by its ID, in an endSaid. It wants an answer.
	reqEnd = "end@kakel"

	// reqRename asks the served window to call one of its windows something, for a client that reaches the whole of
	// it, in a renameSaid. It wants an answer.
	reqRename = "rename-window@kakel"
)

// mostWindowName is the most bytes of a window's name a client may ask for.
const mostWindowName = 1 << 10

// renameSaid is reqRename's payload: the window by its number in the layout, and its name, "" for the one it has by
// itself.
type renameSaid struct {
	Window uint32
	Name   string
}

// endSaid is reqEnd's payload.
type endSaid struct {
	Pane string
}

// arrangeSaid is reqArrange's payload: JSON of a WindowLayout, a JSON list of the panes the client knew were in the
// window, and what the client calls this arrangement, which the window's layout says once it is arranged so.
type arrangeSaid struct {
	JSON  string
	Known string
	By    string
}

// openInWindow is SessionWindowChannel's payload: the size, the window by its number in the layout, and the pane
// the terminal goes beside there, "" for anywhere in it.
type openInWindow struct {
	Cols, Rows uint32
	Window     uint32
	Beside     string
}

// focusSaid is reqFocus' payload: the pane, "" for none the client may
// know of.
type focusSaid struct {
	Pane string
}

// layoutSaid is reqLayout's payload.
type layoutSaid struct {
	JSON string
}

// themeSaid is reqTheme's payload.
type themeSaid struct {
	Theme string
}

// sizeBySaid is reqSizeBy's payload: sizeByClient or sizeByHost.
type sizeBySaid struct {
	By string
}

// What sizeBySaid says.
const (
	sizeByClient = "client"
	sizeByHost   = "host"
)

// inSaid is reqIn's payload: the pane the client is in, or Follow for
// whichever the served window's user is in.
type inSaid struct {
	Pane   string
	Follow bool
}

// shownSaid is reqShown's payload.
type shownSaid struct {
	JSON string
}

// The most of what is said down the control channel, at either end.
const (
	// mostLayout bounds a layout's JSON, mostNodes its parts, mostDepth
	// how deep it goes, and mostID a pane's ID or a part's name.
	mostLayout = 256 << 10
	mostNodes  = 1024
	mostDepth  = 64
	mostID     = 128
	// mostTheme bounds a theme.
	mostTheme = 256 << 10
	// mostShown bounds how many panes a client says it shows.
	mostShown = 1024
)

// A session's output is paced by its client, between two kakels that
// both speak pacedProtocol or later: see stream.go. The client says
// what it took with reqTook, from the first byte of the output on, and
// the host sends no more than a little over what it took. With a kakel
// of an older build at either end, neither is done, and the output goes
// as SSH's own window lets it.
//
// reqTook is on a session channel, from the client, wanting no answer.
// Its payload is tookSaid: how many bytes more of the output the client
// has taken, read and handed to whatever draws it.
const reqTook = "took@kakel"

// tookSaid is reqTook's payload: how many bytes more were taken.
type tookSaid struct {
	Bytes uint32
}

// What a guest of a share says and is told, as the page of a window
// shared by a link needs. Each payload is a positional struct of its
// own, as above.
const (
	// reqName says who the caller is, as the client's connection as a
	// whole: its payload is nameSaid, and it wants an answer. A caller to
	// a Named share waits until it has said.
	reqName = "name@kakel"

	// reqLeave says the caller goes for good, as the client's
	// connection as a whole, wanting an answer: its seat ends, and
	// nothing brings it back.
	reqLeave = "leave@kakel"

	// reqWait, on the control channel from the served window, says what
	// a client waits for, in a waitSaid: WaitName, WaitHost, or "" once
	// it is in. It is the one thing said to a client that waits.
	reqWait = "wait@kakel"

	// reqShareView, on the control channel from the served window, says
	// what the client's share shows of itself, in a shareViewSaid: the
	// JSON of a ShareView, with only the client's own panes.
	reqShareView = "share-view@kakel"
)

// nameSaid is reqName's payload.
type nameSaid struct {
	Name, About string
}

// waitSaid is reqWait's payload.
type waitSaid struct {
	For string
}

// shareViewSaid is reqShareView's payload.
type shareViewSaid struct {
	JSON string
}

// The most of what a guest says of itself, in characters, and of a
// share's view, in bytes.
const (
	mostGuestName  = 40
	mostGuestAbout = 100
	mostShareView  = 1 << 20
)

// chanScreens shows a client one pane as screens: the whole screen at
// the size the pane has here, and the output after it, again each time
// the size changes or the client falls behind. A terminal drawing it
// has this window's size, changed at the very place in the output it
// was here, as a web page needs, which has no program of its own to
// size. The client opens it, from screensProtocol on. Its payload is
// openScreens, and what goes down it is frames: see frames.go.
//
// The client says what it took with reqTook, as tookSaid, for every
// screensTookEvery it takes. Nothing else is asked down it.
const chanScreens = "screens@kakel"

// openScreens names the pane a client asks to be shown as screens, by
// the ID its Open gave it.
type openScreens struct {
	ID string
}
