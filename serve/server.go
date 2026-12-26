package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/marrasen/kakel/session"
	"golang.org/x/crypto/ssh"
)

// handshakeWindow is how long a connection has to authenticate before
// it is dropped. One that never finishes would otherwise hold a
// goroutine and a socket for as long as the window is open.
const handshakeWindow = 30 * time.Second

// handshakesAtOnce is how many callers may be part way through
// connecting. Anyone past that is hung up on straight away.
//
// Nobody has authenticated at this point, so this is the one number
// standing between a stranger who can reach the port and the window
// holding the user's shells. Without it, a caller in a loop pins a
// goroutine and a socket per connection for the whole handshake window.
// One person moving between machines needs one or two.
const handshakesAtOnce = 8

// quietFor is how long the server waits before reporting another
// refused connection.
//
// Refusals are worth telling the user about, and a stranger hammering
// the port can make thousands a second. They are counted and told
// together instead, so the news still arrives without the queue that
// carries it growing without bound.
const quietFor = 5 * time.Second

// pubKeyAlgos are the signature algorithms a client may authenticate
// with.
//
// Pinned rather than left to the library's default, which still carries
// SHA-1 RSA and DSA. OpenSSH stopped accepting the first by default in
// 8.8 and has removed the second.
var pubKeyAlgos = []string{
	ssh.KeyAlgoED25519,
	ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521,
	ssh.KeyAlgoSKED25519, ssh.KeyAlgoSKECDSA256,
	ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSASHA512,
}

// Config is what a window needs to serve.
type Config struct {
	// Addr is the address to listen on, exactly as given. It is never
	// widened: a window told to listen on this machine only must not end
	// up reachable from the network.
	Addr string

	// Listeners are more places to take connections from, as a relay
	// hands them over. Addr may be empty when there is one.
	Listeners []net.Listener

	// HostKey is what a client checks this machine by.
	HostKey ssh.Signer

	// Allowed is the set of keys that may connect. An empty set serves
	// nobody, and Listen refuses to start with one rather than open a
	// port that turns every caller away.
	Allowed *Allowed

	// OnJoin is told when a client arrives and OnGone when one goes,
	// with why it went: a client lost to a network fault and one that
	// hung up are different things to be told about.
	//
	// Both are called from the goroutine serving that client, so an
	// implementation has to hand the news to whatever draws.
	OnJoin func(c *Client)
	OnGone func(c *Client, why error)

	// OnStopped is told when the server has stopped listening for a
	// reason other than having been closed, which is the end of it: no
	// further client can connect. Whoever is serving has to say so and
	// stop saying the window is being served.
	OnStopped func(err error)

	// OnError reports a failure that does not stop the server: one
	// connection's, mostly. A nil OnError drops them.
	OnError func(error)

	// Handshake is how long a caller has to authenticate. Zero means
	// handshakeWindow, which is what the program uses; a test sets it
	// short rather than waiting out the real one.
	Handshake time.Duration

	// Image takes an image a client sent, for the clipboard of this
	// machine. A nil one takes none, and a client that sends one is
	// told so.
	Image ImagePutter

	// Open starts something for a client to work in. A nil one serves
	// nothing, and a client that asks is told so.
	Open Opener

	// Attach gives a client what is already running in one of this
	// window's panes. A nil one cannot be worked in from elsewhere, and
	// a client that asks is told so.
	Attach Attacher

	// Watch is Attach for a client that may only watch: the pane keeps
	// its own size, following this window's layout, and the watcher sees
	// the screen at that size. Watching must not take the size from
	// whoever sits at the pane. A nil one uses Attach.
	Watch Attacher

	// OpenOn starts something for a client to work in on a machine this
	// window reaches: a terminal, or command in dir when command is not
	// empty. host is the machine as this window's Open named it, "" for
	// this machine. A nil one refuses, and a client is told so.
	OpenOn func(host, command, dir string, cols, rows int) (session.Session, Attached, error)

	// OpenIn is OpenOn as a layout asks for a pane, over
	// SessionInChannel: dir is also the folder a terminal on this
	// machine starts in, and ErrNoFolder says it is not there. What it
	// returns an error for is refused with the error's words. A nil one
	// refuses the channel by name, as a window of an older build does.
	OpenIn func(host, command, dir string, cols, rows int) (session.Session, Attached, error)

	// CloseOpened closes what this window opened for a client, what, as
	// that client asked once it no longer wanted it. A nil one refuses,
	// and it stays open.
	CloseOpened func(what Attached) error

	// OpenInWindow opens a new terminal on this machine in window, as the layout numbers it, beside pane beside
	// there, "" for anywhere in it, for a client that reaches the whole of this kakel. A nil one refuses the channel
	// by name, as a window of an older build does.
	OpenInWindow func(window int, beside string, cols, rows int) (session.Session, Attached, error)

	// ForClient, when set, gives the opens serve calls for a request
	// from client c, in place of Open, OpenOn, OpenIn and OpenInWindow.
	// Those still say whether each is offered at all, and stand in for
	// any ForClient leaves nil. A kakel uses it to know which of its
	// kakels a new shell is for, so the shell reaches that kakel's SSH
	// agent first (#356).
	ForClient func(c *Client) Opens

	// EndPane closes pane, ending what runs in it, for a client that reaches the whole of this kakel. A nil one
	// refuses.
	EndPane func(pane string) error

	// RenameWindow calls window, as the layout numbers it, name, or what it is called by itself for "", for a client
	// that reaches the whole of this kakel. A nil one refuses.
	RenameWindow func(window int, name string) error

	// Arrange arranges window, as the layout numbers it, as root says, for a client that reaches the whole of this
	// kakel. A pane in known that root leaves out leaves the window, and the window's layout says by from then on.
	// A nil one refuses.
	Arrange func(window int, root *Node, known []string, by string) error

	// DialAs opens a stream to addr for a plain SSH client's tunnel,
	// ssh -L or ssh -J, from the machine the user name it logged in with
	// names: a saved machine this window reaches, or this machine for
	// "kakel". A nil one refuses, and the client is told so.
	DialAs func(ctx context.Context, c *Client, addr string) (net.Conn, error)

	// Dial opens a stream to addr from a machine this window reaches,
	// host as its Open named it, "" for this machine, for a tunnel a
	// client holds. A nil one refuses, and the client is told so.
	Dial func(ctx context.Context, host, addr string) (net.Conn, error)

	// Port opens a stream to the port this kakel offers its network by
	// name, for client c, and for a SOCKS port to target. It must refuse
	// a client that isn't one of the network's kakels, and a port this
	// kakel doesn't offer. A nil one refuses, and the client is told so.
	Port func(ctx context.Context, c *Client, name, target string) (net.Conn, error)

	// Lend opens an agent connection to the SSH keys this kakel lends,
	// for client c, which asked over an agent@kakel channel (#357). It
	// must refuse a client that isn't one of the network's kakels, and
	// answer only through a filter that signs nothing but SSH sign-ins.
	// A nil one refuses, and the client is told so.
	Lend func(ctx context.Context, c *Client) (net.Conn, error)

	// LendOnly says the server lets nobody in but its borrowers
	// (SetBorrowers), and they only to borrow keys by Lend: it may start
	// with no key allowed. A laptop or desktop not shared lends so.
	LendOnly bool

	// Carry seals a private key client c carried here into this kakel's
	// vault, or takes it out again: op is CarryPut or CarryDrop, key the
	// private key in OpenSSH's form for a put, print its fingerprint,
	// comment what it is called. It must refuse a client that may not
	// carry keys here. A nil one refuses, and the client is told so. key
	// is wiped after it returns.
	Carry func(c *Client, op string, key []byte, print, comment string) error

	// AgentShares is told that client c offers n agent shares here, for an
	// agent on this kakel to use, or 0 for no more: it says where such an
	// agent runs, or why c may not. It must refuse a client that isn't one
	// of the network's kakels. The offer ends with c, and OnGone tells of
	// that. A nil one refuses, and the client is told so. See
	// OpenAgentShare.
	AgentShares func(c *Client, n int) (AgentPlace, error)

	// Log gives the connection log of host, a machine this window
	// reaches as its Open named it, as a session to read. A nil one
	// refuses, and the client is told so.
	Log func(host string) (session.Session, error)

	// Disconnect closes this window's connection to host, a machine it
	// reaches as its Open named it, as client c asked. A nil one
	// refuses, and the client is told so.
	Disconnect func(c *Client, host string) error

	// Tunnels hears the tunnels client c holds through this window, all of
	// them, each time they change. It is called from a goroutine of the
	// server's. A nil one drops what it is told.
	Tunnels func(c *Client, notes []TunnelNote)

	// StartAgain starts again the program of something this window has
	// open whose program has ended, in the pane it ended in, for a
	// client that was working in it. A nil one refuses. It is called
	// from a goroutine of the server's.
	//
	// dial says the window may connect again to the machine the program
	// ran on, as it would for its own user; without it, one it is not
	// connected to is refused.
	StartAgain func(want Attached, dial bool) error

	// Files gives a client the files of the machine this window is on.
	// A nil one refuses the channel by name.
	Files Filer

	// OnFiles is told what a scoped client did in the folders of its
	// scope, for the Window Log. A client that reaches everything is not
	// told of: its files are the Files above. It is called from a
	// goroutine of the server's.
	OnFiles func(c *Client, e FileEvent)

	// Opens is what this window has open, for a client that wants to
	// see it. It is called from a goroutine of the server's, so an
	// implementation that reads what the window is drawing has to be
	// safe to call from one. It must not wait on a Publish: the two take
	// turns.
	//
	// A nil one says nothing, and a client watching simply sees an
	// empty list.
	Opens func() Snapshot

	// ScopeFor is the scope client c is held to, from the moment it has
	// signed in, nil for none: it may reach everything. A nil ScopeFor
	// holds nobody. It is called from a goroutine of the server's, before
	// OnJoin. SetScope changes a client's scope after.
	ScopeFor func(c *Client) *Scope

	// Shares are the ways in besides Allowed: see Share. SetShares
	// changes them. A client of a share is held to what ScopeFor says
	// for it, and to nothing without a ScopeFor.
	Shares []Share

	// Ask asks the user whether the client of a share that asks may come
	// in, and answers once they say. ctx ends when the question no
	// longer stands: nobody answered in AskFor, the caller was away too
	// long, or the share ended. It is called on a goroutine of its own.
	// A nil Ask says no to everyone.
	Ask func(ctx context.Context, c *Client) bool

	// OnLetIn is told when a client of a share that waited is let in:
	// asked says the user allowed it, and false that its share let it
	// in unasked once it said who it is. It is called from a goroutine
	// of the server's, so it has to hand the news to whatever draws.
	OnLetIn func(c *Client, asked bool)

	// Claim is a one-time claim (relay.NewClaim) that lets the next caller whose key is not allowed in as the owner:
	// its key signs in, and the claim follows as a password. Claimed then keeps the key, and says what to call it;
	// the claim is spent either way. It is called from a goroutine of the server's.
	Claim   string
	Claimed func(key ssh.PublicKey) (name string, err error)
	// ClaimWasted is called once wrong tries have spent the claim, from a goroutine of the server's.
	ClaimWasted func()

	// Phones lets in the browsers of phones that come by a PhoneDoor
	// (phone.go), and nobody else: nil lets none in. PhonePairs is the
	// pairing secret's end of their sign-in; while it is nil, nothing is
	// paired, and a key the gate doesn't know is refused as PhoneUnpaired.
	Phones     PhoneGate
	PhonePairs PhonePairer
	// OnPhoneRefused is told why a phone's browser through hub was turned
	// away at the gate, for the Window Log, from a goroutine of the
	// server's. No secret is in it.
	OnPhoneRefused func(phone, hub string, err error)
	// PhoneAliveEvery is how often a phone's browser is asked for a sign of
	// life, and PhoneAliveWithin how long it has to give one before it is
	// sent away: phoneAliveEvery and phoneAliveWithin when zero. A test
	// sets them short.
	PhoneAliveEvery, PhoneAliveWithin time.Duration

	// AskFor and AskAwayFor are how long a question stands, and how long
	// a caller asked about is kept while away: the constants of those
	// names when zero. A test sets them short.
	AskFor, AskAwayFor time.Duration

	// SizeByFor is who sets the size of the panes client c is in, from
	// the moment it has signed in: SizeByClient, as when nil, or
	// SizeByHost. It is called from a goroutine of the server's, before
	// OnJoin. SetSizeBy changes it after.
	SizeByFor func(c *Client) SizeBy

	// SizePane sets pane to cols by rows for the clients in it, and
	// gives its size back to this window's own layout for 0 by 0. serve
	// decides who sets the size and calls this with what they ask for.
	// It is called from goroutines of the server's, one call at a time
	// and in order, and must neither wait on the window nor call back
	// into the server: an implementation notes the size and hands it to
	// whatever draws.
	//
	// With it set, a client is attached to a pane with Watch, which
	// leaves its size alone, and this sizes it. A nil one leaves sizing
	// to the sessions Attach gives, resizing the one of whoever sets the
	// size.
	SizePane func(pane string, cols, rows int)

	// SmallestSize has a pane that several clients size take the fewest
	// columns and the fewest rows any of them asks for, so that it fits
	// every one of them. Without it, the newest claim wins, and typing
	// claims anew.
	SmallestSize bool

	// OnSeatEnd hears that a seat in the share named share ended for
	// good, and why, as a Going says it. It is called on a goroutine of
	// its own.
	OnSeatEnd func(share, why string)

	// Screens is pane id as client c is shown it as screens, over
	// chanScreens. It is called for each time one is opened, on a
	// goroutine of the server's, and has to check then that the pane is
	// one to show: an error refuses it. A client held to a scope is
	// asked for none outside it. A nil one refuses every one.
	Screens func(c *Client, id string) (PaneSource, error)

	// Later says the ways in come after Listen, by Serve, as a
	// network's does, so none is needed now.
	Later bool

	// Net is this kakel's side of meeting another kakel of its network,
	// nil for none: see NetPeer.
	Net *NetPeer

	// OnSaid is told when client c has said something about itself down
	// the control channel: the pane it is in, that it follows, or the
	// panes it shows. Read them with In and Shown. It is called from a
	// goroutine of the server's. A nil one is not told.
	OnSaid func(c *Client)
}

// Client is one window that has taken this one over.
type Client struct {
	// Name is who connected, from the comment on the key they used.
	Name string

	// Addr is where they connected from.
	Addr string

	// User is the user name they logged in with. A kakel window sends
	// its own; to plain ssh it names the machine its tunnels go out
	// from.
	User string

	// At is when they arrived.
	At time.Time

	// Phone is the phone they came from, signed in from its browser through
	// the phone's door. It is zero for any other client.
	Phone Phone

	conn *ssh.ServerConn
	// key is the key they signed with, as its wire bytes.
	key string
	// held is what they may reach, and what they are in.
	held held
	// seat is their sign-in to a share, nil for remote access, and back
	// says they came back to it.
	seat *seat
	back bool
	// borrow says they are let in only to borrow the keys this kakel
	// lends: see SetBorrowers.
	borrow bool
	// offers says they came only to offer agent shares: see AgentsUser.
	offers bool
	// heads are heads of the network going over in parts: see netheads.go.
	heads headsHere

	// phoneHub is the hub a phone's browser came through, "" for any other
	// client, and phoneGen the Server's phoneGen as the gate was last asked
	// about it, as it was let in: see phone.go. Phone says which phone.
	phoneHub string
	phoneGen uint64
	// alive is when a phone's browser last gave a sign of life, and
	// whether it was sent away for giving none: see phoneAlive.
	alive struct {
		mu     sync.Mutex
		heard  time.Time
		silent bool
	}

	// way is the Way they came in by, nil for a listener the server
	// started with.
	way *Way

	// limits is what their connection may still do, nil for one held to
	// nothing: see limits.go. Set before anything is read of it.
	limits *guestLimits

	// other is the version their kakel said it is.
	other Version
	// said is what they said of themselves down the control channel.
	said said

	// going is why the window sends them away, once that is decided, so
	// a close that follows tells them that and not that it stopped. told
	// is made as the telling begins and closed once it is over. Both are
	// under Server.mu.
	going string
	told  chan struct{}
	// listened says the client has listened for what the window says, and
	// listens is closed once it does, made by what waits for that. Both
	// are under Server.mu.
	listened bool
	listens  chan struct{}
}

// Phone is one of the user's phones, as the network's roster names it.
type Phone struct {
	// ID is the phone's ID in the roster, which lasts while the phone
	// is in it. Name is what the user called it there.
	ID, Name string
}

// AllowedBy reports whether the key the client signed with is among a.
func (c *Client) AllowedBy(a *Allowed) bool {
	if c == nil || a == nil {
		return false
	}
	for _, k := range a.keys {
		if string(k.Marshal()) == c.key {
			return true
		}
	}
	return false
}

// SetAllowed changes the keys that may connect, and hangs up on the
// clients a key no longer among them let in, telling them why. It
// returns those clients. An empty set lets nobody in, and hangs up on
// everyone.
func (s *Server) SetAllowed(a *Allowed) []*Client {
	if a == nil {
		a = &Allowed{}
	}
	s.mu.Lock()
	s.allowed.Store(a)
	var out []*Client
	for _, c := range s.clients {
		// A share's client came in by the share, which says who stays,
		// and a borrower by SetBorrowers.
		// A phone's browser by the gate (RecheckPhones).
		if c.seat == nil && !c.borrow && c.Phone.ID == "" && !c.AllowedBy(a) {
			// Its reason noted under the lock, so a Close at the same
			// moment tells it this and not that the server stopped.
			s.sendingAwayLocked(c, GoingKicked)
			out = append(out, c)
		}
	}
	s.mu.Unlock()
	for _, c := range out {
		s.sendAway(c, GoingKicked)
	}
	return out
}

// Close hangs up on a client.
func (c *Client) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

// Server is a window listening for another to take it over.
//
// It is started by hand and never by default. Everything about it is
// off until the user turns it on: no port, no host key on disk, and
// nobody allowed to connect.
type Server struct {
	cfg Config
	// sending is how a session's output is sent: paced, for a client
	// that says what it took, unless a measure of the others has it be
	// one of those (streambench_test.go).
	sending sendHow
	// ln is the port listened on, nil when there is none, and lns are
	// every place connections come from, the port among them.
	ln  net.Listener
	lns []net.Listener
	// allowed are the keys that may connect now: cfg's, until
	// SetAllowed changes them.
	allowed atomic.Pointer[Allowed]
	// borrowers are the keys let in only to borrow the keys this kakel
	// lends (#357).
	borrowers atomic.Pointer[Allowed]
	// claim is the one-time claim not yet spent, "" for none, and claimTries the wrong ones tried. Under mu.
	claim      string
	claimTries int
	// phoneGen counts the RecheckPhones begun, under mu: a phone's browser
	// asked about before one is asked again (phoneIn).
	phoneGen uint64

	mu      sync.Mutex
	clients []*Client
	closed  bool
	// agents are the clients that forward their SSH agent here, the
	// newest last (agent.go).
	agents []*Client
	// agentShares are the agent shares offered here, the newest last
	// (agentshare.go).
	agentShares []agentOffer
	// agentSharesLost are those of windows that have gone, the newest
	// last, so an agent is told that rather than that nobody offers it.
	agentSharesLost []lostOffer

	// shares are the ways in besides allowed, links the one-time links
	// to them by the wire bytes of their keys, and seats the sign-ins to
	// them that are kept.
	shares []Share
	links  map[string]*link
	seats  map[*seat]struct{}
	// spentLinks are the wire bytes of the keys of links let go of: used,
	// run out, or of a share that ended. None is ever kept.
	spentLinks map[string]struct{}
	// endedWhy is why the seats ended that the keys, as wire bytes,
	// brought back: for telling a caller coming back with one.
	endedWhy map[string]string
	// kicked are the keys of callers by a code sent away with Kick, by
	// share: none gets in by that share's code again until it changes.
	kicked map[string]kickedCode
	// codeTries count the sign-ins by a code, by the rules triesFrom,
	// for one address, and triesTo, for one share.
	codeTries          map[string]*tries
	triesFrom, triesTo tryRule

	// arriving are the connections that have been accepted and have not
	// finished authenticating. Closing has to reach them too, or a
	// caller that says nothing holds a socket open for the whole
	// handshake window after the window stopped serving.
	arriving map[net.Conn]struct{}

	// watching are the clients listening for what this window has open.
	watching []*watcher

	// publishing makes a client's first snapshot and each Publish take
	// turns. Without it a client arriving could read what was open, a
	// Publish could tell everyone something newer, and then the older
	// snapshot would land last and stay.
	publishing sync.Mutex

	// view is what this window last said of how it stands besides what
	// it has open: its user's focus, its layout and its theme. Under
	// publishing.
	view view

	// sizes are the clients' claims to the size of the panes they are
	// in.
	sizes sizing

	// refused counts the connections turned away since the last time
	// the user was told, toldAt is when that was, and turnedAway counts
	// every one of them for a test to wait on.
	refused    int
	toldAt     time.Time
	turnedAway int
}

// Listen starts serving.
//
// It refuses to start when nobody is allowed to connect. A listening
// port that turns every caller away is worse than no port: it says the
// window is being served when it is not, and it is one forgotten line
// in a file away from being served to whoever adds it. Only one with no
// address yet may wait for the first to be let in: its ways in come
// Later, as a network's, whose roster lets each kakel in as it joins.
func Listen(cfg Config) (*Server, error) {
	switch {
	case cfg.HostKey == nil:
		return nil, errors.New("serve: no host key to identify this machine by")
	case cfg.LendOnly && (cfg.Allowed.Len() > 0 || len(cfg.Shares) > 0 || cfg.Claim != ""):
		return nil, errors.New("serve: a server lending keys only lets nobody else in")
	case cfg.Allowed.Len() == 0 && len(cfg.Shares) == 0 && cfg.Claim == "" && !cfg.LendOnly &&
		(!cfg.Later || cfg.Addr != "" || len(cfg.Listeners) > 0):
		return nil, errors.New(
			"serve: no keys are allowed to connect")
	case cfg.Addr == "" && len(cfg.Listeners) == 0 && !cfg.Later:
		return nil, errors.New("serve: no address to listen on")
	}

	s := &Server{
		cfg: cfg, arriving: map[net.Conn]struct{}{}, shares: slices.Clone(cfg.Shares),
		claim:     cfg.Claim,
		triesFrom: codeTriesFrom, triesTo: codeTriesTo,
	}
	if cfg.Allowed == nil {
		cfg.Allowed = &Allowed{}
	}
	s.allowed.Store(cfg.Allowed)
	if cfg.Addr != "" {
		ln, err := net.Listen("tcp", cfg.Addr)
		if err != nil {
			return nil, fmt.Errorf("serve: listen on %s: %w", cfg.Addr, err)
		}
		s.ln = ln
		s.lns = append(s.lns, ln)
	}
	s.lns = append(s.lns, cfg.Listeners...)
	for _, ln := range s.lns {
		go s.accept(ln)
	}
	return s, nil
}

// Addr is where the server is listening, which is not always what it
// was asked for: a port of 0 is whichever one the system gave it. It is
// empty when the server takes connections from Listeners alone.
func (s *Server) Addr() string {
	if s == nil || s.ln == nil {
		return ""
	}
	return s.ln.Addr().String()
}

// HostKey returns the public half of the key this server presents.
//
// Asked of the running server rather than read back from disk. The file
// can be removed or replaced while the window is serving, and a caller
// that read it would hand the user a fingerprint to check that the
// server never presents -- which teaches them to click past the one
// warning that matters.
func (s *Server) HostKey() ssh.PublicKey {
	if s == nil || s.cfg.HostKey == nil {
		return nil
	}
	return s.cfg.HostKey.PublicKey()
}

// Clients returns who is connected right now.
func (s *Server) Clients() []*Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*Client(nil), s.clients...)
}

// Close stops listening and hangs up on everyone, including on anyone
// part way through connecting.
func (s *Server) Close() error {
	// Before the lock and before anything is closed, so a client is
	// told this was deliberate while there is still a connection to
	// tell it on. One already being sent away hears its own reason.
	s.tellAllGoing(GoingStopped)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	clients := s.clients
	s.clients, s.agentShares = nil, nil
	lns := slices.Clone(s.lns)
	arriving := make([]net.Conn, 0, len(s.arriving))
	for nc := range s.arriving {
		arriving = append(arriving, nc)
	}
	clear(s.arriving)
	s.mu.Unlock()

	var err error
	for _, ln := range lns {
		err = errors.Join(err, ln.Close())
	}
	for _, c := range clients {
		if got := c.Close(); got != nil {
			err = errors.Join(err, got)
		}
	}
	s.endSeats()
	// The half-connected go without their errors being gathered: they
	// have no session yet, and a socket closed under a handshake fails
	// that handshake by design.
	for _, nc := range arriving {
		_ = nc.Close()
	}
	return err
}

// accept takes connections until the listener is closed.
func (s *Server) accept(ln net.Listener) {
	for {
		nc, err := ln.Accept()
		if err == nil {
			if ln == s.ln {
				nc = portConn{nc}
			}
			go s.handshake(nc, nil)
			continue
		}
		if s.isClosed() {
			return
		}
		// The listener itself failed, which is the end of it: nothing
		// can be accepted on it again. Serving stops rather than
		// carrying on looking like a window that can still be reached.
		_ = s.Close()
		if s.cfg.OnStopped != nil {
			s.cfg.OnStopped(fmt.Errorf("serve: stopped listening on %s: %w", ln.Addr(), err))
		}
		return
	}
}

// Serve takes connections from ln as well, while the server runs, until
// the Way it returns is stopped, which closes ln. Unlike a listener the
// server started with, ln failing ends ln alone, said to OnError: the
// server and its other listeners go on, as ln is one way in of several,
// one a share has of its own. A server closed already closes ln and says
// so.
func (s *Server) Serve(ln net.Listener) (*Way, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = ln.Close()
		return nil, errors.New("serve: this kakel is no longer served")
	}
	s.lns = append(s.lns, ln)
	s.mu.Unlock()
	w := &Way{s: s, ln: ln}
	go func() {
		for {
			nc, err := ln.Accept()
			if err == nil {
				go s.handshake(nc, w)
				continue
			}
			if !w.stopped.Load() && !s.isClosed() {
				s.onError(fmt.Errorf("serve: stopped listening on %s: %w", ln.Addr(), err))
			}
			return
		}
	}()
	return w, nil
}

// Way is a listener taken on with Serve: one way in to the server, and
// the seats that came in by it.
type Way struct {
	s       *Server
	ln      net.Listener
	once    sync.Once
	err     error
	stopped atomic.Bool
	// ended says End has been called: nobody gets in by it after, not
	// even a caller part way through connecting. It is s.mu's.
	ended bool
}

// Stop closes the way's listener. Whoever came in by it stays in.
func (w *Way) Stop() error {
	if w == nil {
		return nil
	}
	w.once.Do(func() {
		w.stopped.Store(true)
		w.s.mu.Lock()
		w.s.lns = slices.DeleteFunc(w.s.lns, func(have net.Listener) bool { return have == w.ln })
		w.s.mu.Unlock()
		w.err = w.ln.Close()
	})
	return w.err
}

// End stops the way and ends every seat that came in by it last, those
// of callers away too, sending whoever is in them away, told
// GoingStopped. The seats end before it returns; the people in them are
// told and hung up on after, off the caller's goroutine. A caller with no seat who came in by it is hung up on as
// well. A caller who may still come in by another way, as one of a
// share's people, may sign in again there; a seat once ended does not
// come back.
func (w *Way) End() error {
	if w == nil {
		return nil
	}
	err := w.Stop()
	s := w.s
	s.mu.Lock()
	w.ended = true
	var out []goingAway
	for st := range s.seats {
		if st.way != w {
			continue
		}
		if c := s.endSeatLocked(st, GoingStopped); c != nil {
			out = append(out, s.sendingAwayLocked(c, GoingStopped))
		}
	}
	for _, c := range s.clients {
		if c.way == w && c.seat == nil && !slices.ContainsFunc(out, func(g goingAway) bool { return g.c == c }) {
			out = append(out, s.sendingAwayLocked(c, GoingStopped))
		}
	}
	s.mu.Unlock()
	// Told and hung up on off this goroutine, which is often the app's:
	// a guest that stopped reading must not freeze the window.
	s.sendAllAway(out)
	return err
}

// handshake authenticates one connection.
// way is the Way it came by, nil for a listener the server started with.
func (s *Server) handshake(nc net.Conn, way *Way) {
	switch s.arrived(nc) {
	case arrivedClosed:
		// Closed while this one was being accepted.
		_ = nc.Close()
		return
	case arrivedBusy:
		// Too many callers part way through connecting. Hung up on
		// rather than queued: nobody here has authenticated, and a
		// queue is what a stranger with a loop would be filling.
		_ = nc.Close()
		if _, phone := nc.(*phoneConn); phone {
			s.onRefused(fmt.Errorf("serve: %s was turned away, %d of the phones' browsers are already signing in",
				nc.RemoteAddr(), phoneHandshakesAtOnce))
			return
		}
		s.onRefused(fmt.Errorf(
			"serve: %s was turned away, %d callers are already connecting",
			nc.RemoteAddr(), handshakesAtOnce))
		return
	}
	// A connection that never finishes authenticating is dropped rather
	// than left holding a goroutine for the life of the window.
	window := s.cfg.Handshake
	if window <= 0 {
		window = handshakeWindow
	}
	timer := time.AfterFunc(window, func() { _ = nc.Close() })

	_, onPort := nc.(portConn)
	code := codeWayOf(nc)
	raw := nc
	phone, isPhone := nc.(*phoneConn)
	// Only a link's caller may be a kakel of package guest's, and only
	// over a LinkDoor is it listened for: any other caller's bytes go
	// straight to SSH.
	oldGuest := false
	if code.links {
		var line string
		nc, line = peekVersion(raw)
		oldGuest = isOldGuest(line)
	}
	// claimed is the seat a caller coming back has been let past the door
	// to, held for it until it has taken it or failed to.
	var claimed *seat
	release := func() {
		s.unclaimSeat(claimed)
		claimed = nil
	}
	defer release()
	cfg := &ssh.ServerConfig{
		// Public keys and nothing else. No password callback and no
		// keyboard-interactive: a window is served to the keys its owner
		// listed, and anything else would be a second way in that nobody
		// asked for.
		PublicKeyAuthAlgorithms: pubKeyAlgos,
		PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if _, ok := key.(*ssh.Certificate); ok {
				// A certificate has an expiry, principals and a
				// revocation list behind it, and none of that is
				// checked here. The list holds keys, not authorities.
				return nil, errors.New("serve: a certificate is not a key this kakel knows")
			}
			if oldGuest {
				// Let in to nothing, to be told to update: see guests.go.
				return &ssh.Permissions{Extensions: map[string]string{oldGuestExt: "", keyExt: string(key.Marshal())}}, nil
			}
			if only, ok := s.networkOnly(raw, key); only && !ok {
				return nil, fmt.Errorf("serve: %s is not a kakel of the network, and this way in is for them only", Fingerprint(key))
			}
			d, err := s.doorFor(key, meta.User(), code)
			if err == nil && d.claim && onPort {
				// The one-time claim comes through the relay, never the port
				d, err = door{}, fmt.Errorf("serve: %s is not allowed to connect", Fingerprint(key))
			}
			var gone *goneError
			if errors.As(err, &gone) {
				// Let in to nothing, to be told why: see guests.go.
				return &ssh.Permissions{Extensions: map[string]string{goneExt: gone.why, keyExt: string(key.Marshal())}}, nil
			}
			if err != nil {
				return nil, err
			}
			// Carried on the connection rather than in a variable of
			// this function. This runs for every key a client offers,
			// including ones it only asks about and never signs with,
			// so what it decides has to travel with the key it decided
			// about.
			return d.perms(key), nil
		},
		// Called only once the client has proved it holds the key, and
		// handed the permissions that key was approved with. It is the
		// one place the name and the key that signed are known to be
		// the same key.
		VerifiedPublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey,
			perms *ssh.Permissions, algo string) (*ssh.Permissions, error) {
			if perms == nil || perms.Extensions[keyExt] != string(key.Marshal()) {
				return nil, errors.New("serve: the key that signed was never approved")
			}
			if _, ok := perms.Extensions[oldGuestExt]; ok && oldGuest {
				return perms, nil
			}
			if why, ok := perms.Extensions[goneExt]; ok {
				// Refused, and told why, now the key is proved: see
				// guests.go.
				return nil, &ssh.BannerError{Err: errors.New("serve: gone: " + why), Message: goneBanner + why}
			}
			// Asked again: the approval above is kept for the
			// connection from the first time the key was offered, and
			// the key may have been taken off the list since, or its
			// way in changed.
			_, inNet := s.networkOnly(raw, key)
			d, err := s.doorFor(key, meta.User(), code)
			was := doorOf(perms)
			// Called something else since, it is the same key by the same
			// way in, and goes by the name it has now.
			was.name = d.name
			if err != nil || !inNet || d != was {
				return nil, fmt.Errorf("serve: %s is no longer allowed to connect", Fingerprint(key))
			}
			perms = d.perms(key)
			if d.claim {
				// The key is proved: the one-time claim follows it as a password
				return nil, &ssh.PartialSuccessError{Next: ssh.ServerAuthCallbacks{
					PasswordCallback: func(_ ssh.ConnMetadata, claim []byte) (*ssh.Permissions, error) {
						name, err := s.spendClaim(key, string(claim))
						if err != nil {
							return nil, err
						}
						return door{name: name}.perms(key), nil
					},
				}}
			}
			// A link is spent here, once its key is proved: of two
			// callers with the same link, one gets this far first. A
			// Named share's is spent as its caller says who it is.
			if d.via == ViaLink && !d.back && s.spentAtSignIn(d.share) && !s.spendLink(key) {
				return nil, errors.New("serve: that link has been used")
			}
			// A code lets in any key, so sign-ins by one are counted,
			// and slowed down once there are many.
			// A caller taking its own seat again is not counted: one seat
			// coming and going must not keep every other caller out.
			if d.via == ViaCode && !d.back && !s.hasSeatIn(d.share, string(key.Marshal())) {
				if err := s.tryCode(d.share, meta.RemoteAddr()); err != nil {
					return nil, err
				}
			}
			// A seat come back to is held for the caller from here, or
			// its time away could end it after the caller is past the
			// door, and the caller be hung up on.
			if d.back {
				st, ok := s.claimSeat(d, string(key.Marshal()))
				if !ok {
					return nil, errors.New("serve: that place has ended")
				}
				release()
				claimed = st
			}
			return perms, nil
		},
	}
	if isPhone {
		// A door of its own, which reads no list of the others: see
		// phone.go.
		cfg.PublicKeyCallback, cfg.VerifiedPublicKeyCallback = nil, nil
		s.phoneAuth(phone, cfg)
	}
	// A network's own listener shows the network's host key, which the
	// roster pins.
	cfg.AddHostKey(s.hostKeyFor(raw))
	// Says which protocol this kakel speaks, and its build, for a client
	// to tell who should update.
	cfg.ServerVersion = This().line()
	if oldGuest {
		cfg.ServerVersion = oldGuestNewer
	}

	conn, chans, reqs, err := ssh.NewServerConn(nc, cfg)
	inTime := timer.Stop()
	if err == nil && inTime && oldGuest && conn.Permissions != nil {
		if _, ok := conn.Permissions.Extensions[oldGuestExt]; ok {
			// Held while it reads the number, and counted among the
			// callers connecting meanwhile: any key gets this far.
			holdOldGuest(conn, chans, reqs)
			s.departed(raw)
			return
		}
	}
	s.departed(raw)
	switch {
	case err != nil:
		_ = nc.Close()
		// Told about rather than dropped, but counted rather than told
		// one at a time: a stranger with a loop makes thousands.
		s.onRefused(fmt.Errorf("serve: %s could not connect: %w", nc.RemoteAddr(), err))
		return
	case !inTime:
		// The handshake finished just as the window for it ran out, and
		// the socket has been closed under it. Treated as the timeout
		// it was rather than as a client that is connected on a
		// connection that is not.
		_ = conn.Close()
		s.onRefused(fmt.Errorf("serve: %s took too long to connect", nc.RemoteAddr()))
		return
	}
	var d door
	signed := ""
	if conn.Permissions != nil {
		d = doorOf(conn.Permissions)
		signed = conn.Permissions.Extensions[keyExt]
	}

	c := &Client{Name: d.name, Addr: conn.RemoteAddr().String(), User: conn.User(), At: time.Now(), conn: conn, key: signed,
		other: versionOf(conn.ClientVersion()), way: way, borrow: d.borrow,
		offers: conn.User() == AgentsUser && d.share == "" && !d.borrow}
	var old *Client
	ok := false
	if isPhone {
		// Which phone is the sign-in's alone: the phone the knock was
		// for, whose browser's key the gate found, by the name the gate
		// gave. Nothing the page says goes in it.
		c.Phone, c.phoneHub, c.offers, c.borrow = Phone{ID: phone.phone, Name: d.name}, phone.hub, false, false
		// Heard from as it signs in: see phoneAlive.
		c.alive.heard = time.Now()
		var err error
		if old, ok, err = s.phoneIn(c, d); err != nil {
			if s.cfg.OnPhoneRefused != nil {
				s.cfg.OnPhoneRefused(c.Phone.ID, c.phoneHub, err)
			}
			s.onRefused(fmt.Errorf("serve: %s could not connect: %w", nc.RemoteAddr(), err))
		}
	} else {
		old, ok = s.add(c, d)
	}
	release()
	if old != nil {
		s.sendAway(old, GoingReplaced)
	}
	if !ok {
		// Closed while this one was authenticating, or its way in went.
		_ = conn.Close()
		return
	}
	if c.seat != nil && c.seat.limits != nil {
		ctx, stop := context.WithCancel(context.Background())
		defer stop()
		c.limits = &guestLimits{ctx: ctx, seatLimits: c.seat.limits}
	}
	switch {
	case c.seat != nil:
		if !c.Waiting() {
			sc := s.shareScope(c)
			c.held.mu.Lock()
			c.held.scope = sc
			c.held.mu.Unlock()
		}
	case s.cfg.ScopeFor != nil:
		if sc := s.cfg.ScopeFor(c); sc != nil {
			c.held.mu.Lock()
			c.held.scope = sc.clone()
			c.held.mu.Unlock()
		}
	}
	if s.tooOldToSay(c) {
		// It would wait to say who it is for ever.
		s.endSeat(c.seat, GoingUpdate)
	}
	if s.cfg.SizeByFor != nil {
		by := s.cfg.SizeByFor(c)
		c.held.mu.Lock()
		c.held.sizeBy = by
		c.held.mu.Unlock()
	}
	if s.cfg.OnJoin != nil {
		s.cfg.OnJoin(c)
	}

	go s.answerRequests(c, reqs)
	// live ends when the connection has finished, and served closes once
	// every session on it has been hung up on.
	live, finished := context.WithCancel(context.Background())
	defer finished()
	served := make(chan struct{})
	go func() {
		defer close(served)
		s.serveChannels(live, c, chans)
	}()
	if c.Phone.ID != "" {
		go s.phoneAlive(live, c)
	}

	why := conn.Wait()
	finished()
	// Waited for before the client is said to have gone. A window that
	// said so first would be one where a shell is still being hung up
	// on while the row for it has already left the panel.
	<-served
	s.endFolders(c)
	s.drop(c)
	s.leftSeat(c)
	if s.cfg.OnGone != nil {
		s.cfg.OnGone(c, why)
	}
}

// whoExt is where the name of the key that signed is kept between the
// authentication callback and the connection it authenticated.
const whoExt = "gridterm-who"

// keyExt is where the key that signed is kept beside its name, for
// telling which clients a key taken off the list let in.
const keyExt = "kakel-key"

// What arrived decides about a connection that has just been accepted.
type arrival int

const (
	arrivedOK     arrival = iota // it may go on to authenticate
	arrivedClosed                // the server is closed
	arrivedBusy                  // too many are already connecting
)

// arrived records a connection being authenticated, or says why it may
// not be.
func (s *Server) arrived(nc net.Conn) arrival {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The phones' browsers are counted apart, and so are the others.
	_, phone := nc.(*phoneConn)
	n, most := 0, handshakesAtOnce
	if phone {
		most = phoneHandshakesAtOnce
	}
	for have := range s.arriving {
		if _, p := have.(*phoneConn); p == phone {
			n++
		}
	}
	switch {
	case s.closed:
		return arrivedClosed
	case n >= most:
		return arrivedBusy
	}
	s.arriving[nc] = struct{}{}
	return arrivedOK
}

// onRefused tells the user a caller was turned away, at most once every
// quietFor and with a count of the ones since.
//
// Counted rather than dropped. The user asked for this port to be open
// and is the only one who can decide what a stream of refusals means,
// so the news has to reach them -- but not once per packet, down a
// queue that has no depth to overflow.
func (s *Server) onRefused(err error) {
	s.mu.Lock()
	now := time.Now()
	s.refused++
	s.turnedAway++
	if !s.toldAt.IsZero() && now.Sub(s.toldAt) < quietFor {
		s.mu.Unlock()
		return
	}
	since := s.refused - 1
	s.refused, s.toldAt = 0, now
	s.mu.Unlock()

	if since > 0 {
		err = fmt.Errorf("%w (and %d more since)", err, since)
	}
	s.onError(err)
}

// departed forgets a connection that has finished authenticating, one
// way or the other.
func (s *Server) departed(nc net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.arriving, nc)
}

// add records a client that came in at door d, reporting whether the
// server is still open and the way in still there. old is a client of
// the same seat that c takes it from, to send away.
func (s *Server) add(c *Client, d door) (old *Client, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || (c.way != nil && c.way.ended) {
		// The way it came by ended while it was connecting.
		return nil, false
	}
	if d.share != "" {
		// Checked under the lock SetShares and the time away take, so a
		// seat that ends either finds this client in it, or this finds
		// it ended.
		if old, ok = s.seatLocked(c, d); !ok {
			return nil, false
		}
		if old != nil {
			// Noted under the lock, as SetAllowed does.
			s.sendingAwayLocked(old, GoingReplaced)
		}
	} else if c.Phone.ID != "" {
		// A phone's browser the gate let in, unless a RecheckPhones began
		// since it was asked (phoneIn).
		if c.phoneGen != s.phoneGen {
			return nil, false
		}
	} else if c.borrow {
		// The same for a borrower, under the lock SetBorrowers takes.
		if !c.AllowedBy(s.borrowers.Load()) {
			return nil, false
		}
	} else if !c.AllowedBy(s.allowed.Load()) {
		// Checked under the lock SetAllowed takes, so a key taken off
		// the list either finds this client among those to hang up on,
		// or this finds it gone.
		return nil, false
	}
	s.clients = append(s.clients, c)
	return old, true
}

// drop forgets a client that has gone.
func (s *Server) drop(c *Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.agents = slices.DeleteFunc(s.agents, func(have *Client) bool { return have == c })
	s.loseAgentShares(c)
	for i, have := range s.clients {
		if have != c {
			continue
		}
		copy(s.clients[i:], s.clients[i+1:])
		s.clients[len(s.clients)-1] = nil
		s.clients = s.clients[:len(s.clients)-1]
		return
	}
}

func (s *Server) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *Server) onError(err error) {
	if s.cfg.OnError != nil {
		s.cfg.OnError(err)
	}
}

// answerRequests answers what client c asks of the connection as a
// whole: starting something again, or letting go of a machine this
// window reaches. Anything else is refused.
func (s *Server) answerRequests(c *Client, reqs <-chan *ssh.Request) {
	for req := range reqs {
		if c.borrow {
			// A borrower opens agent@kakel channels, and asks nothing.
			if req.WantReply {
				_ = req.Reply(false, []byte(onlyBorrows))
			}
			continue
		}
		if c.offers {
			if !s.answerAgentShares(c, req) && req.WantReply {
				_ = req.Reply(false, []byte(onlyOffers))
			}
			continue
		}
		if !s.mayAsk(c) {
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
			continue
		}
		if c.Phone.ID != "" && !phoneRequests[req.Type] {
			// A phone's browser asks only what it may (phoneRequests).
			if req.WantReply {
				_ = req.Reply(false, []byte(phoneOnly))
			}
			continue
		}
		if req.Type == reqShareOf {
			// Asked by a share's client, to come back to it by name.
			if req.WantReply {
				if share := c.Share(); share != "" {
					_ = req.Reply(true, ssh.Marshal(shareOf{Share: share}))
				} else {
					_ = req.Reply(false, []byte("this is not a share's connection"))
				}
			}
			continue
		}
		if s.answerGuest(c, req) {
			continue
		}
		if req.Type == reqKeep || req.Type == reqKeepLasting {
			// A share's client, waiting or in, keeps its seat this way.
			err := s.keep(c, req.Payload, req.Type == reqKeepLasting)
			if req.WantReply {
				if err != nil {
					_ = req.Reply(false, []byte(err.Error()))
				} else {
					_ = req.Reply(true, nil)
				}
			}
			continue
		}
		if c.scopeOf() == nil && s.answerNetwork(c, req) {
			continue
		}
		if c.scopeOf() == nil && s.answerAgent(c, req) {
			continue
		}
		if c.scopeOf() == nil && s.answerCarry(c, req) {
			continue
		}
		if c.scopeOf() == nil && s.answerAgentShares(c, req) {
			continue
		}
		if c.scopeOf() != nil {
			// A scoped client starts nothing again, lets go of no
			// machine, and holds no tunnels to tell of.
			if req.WantReply {
				_ = req.Reply(false, []byte(notShared))
			}
			continue
		}
		if req.Type == reqTunnels {
			var said tunnelsSaid
			var notes []TunnelNote
			if ssh.Unmarshal(req.Payload, &said) == nil && json.Unmarshal([]byte(said.JSON), &notes) == nil && s.cfg.Tunnels != nil {
				s.cfg.Tunnels(c, notes)
			}
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
			continue
		}
		if req.Type == reqDisconnect && s.cfg.Disconnect != nil {
			var want logOf
			if err := ssh.Unmarshal(req.Payload, &want); err != nil {
				_ = req.Reply(false, []byte("that request could not be read"))
				continue
			}
			if err := s.cfg.Disconnect(c, want.Host); err != nil {
				_ = req.Reply(false, []byte(err.Error()))
				continue
			}
			_ = req.Reply(true, nil)
			continue
		}
		if req.Type != reqStartAgain && req.Type != reqStartAgainConnected || s.cfg.StartAgain == nil {
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
			continue
		}
		var want opened
		if err := ssh.Unmarshal(req.Payload, &want); err != nil {
			_ = req.Reply(false, []byte("that request could not be read"))
			continue
		}
		if err := s.cfg.StartAgain(Attached(want), req.Type == reqStartAgain); err != nil {
			// The reason goes back with the no, so the client can tell
			// a refusal from a window that does not know how.
			_ = req.Reply(false, []byte(err.Error()))
			continue
		}
		_ = req.Reply(true, nil)
	}
}
