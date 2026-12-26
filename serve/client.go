package serve

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/session"
)

// dialTimeout is how long reaching another window may take.
const dialTimeout = 15 * time.Second

// handshakeTimeout is how long the other end has to get through the
// handshake once it has answered, when the caller asks for no other
// bound.
//
// It is its own deadline because ssh.ClientConfig.Timeout is not one:
// that field bounds the TCP connection that ssh.Dial makes, and this
// makes its own connection so that cancelling can close it. Without
// this, something that accepts and then says nothing -- a firewall that
// accepts, a port forwarded to nothing, another service on the port --
// leaves the window saying "opening" for ever.
const handshakeTimeout = 20 * time.Second

// Window is another machine's kakel, taken over from this one.
//
// Sessions opened on it are session.Session like any other, so a pane
// drawing one cannot tell it from a shell on this machine. That is the
// whole shape of it: what crosses the wire is the bytes of a program
// and the size of the pane it is drawn in, and this window draws
// everything else itself.
type Window struct {
	client *ssh.Client
	// agent is how this window's SSH agent is reached, while it forwards
	// it to the other (agent.go).
	agent agentFrom
	// agentShares are the agent shares offered to the other window.
	agentShares agentShares

	// addr is where it was reached, for saying which window this is.
	addr string

	mu     sync.Mutex
	closed bool

	// open is the last the other window said it had open. Written by
	// the goroutine reading the control channel and read by whoever is
	// drawing, so the lock is what keeps a half-written list off the
	// screen.
	open []Open
	// folders are the folders it last said were saved, by machine.
	folders map[string][]string
	// machines are the machines it is connected to.
	machines []Machine
	// name is what the other window calls itself, "" where it says none.
	name string
	// run is the token it gave for the run it is in.
	run string
	// watch says the other window lets this one only watch.
	watchOnly bool
	// waiting says the other window has not let this one in yet.
	waiting bool
	// whole says the other window lets this one reach everything, and
	// shared which of its folders it reaches where it does not.
	whole  bool
	shared []SharedFolder
	// phone is the phone's name, as a phone's browser is told it.
	phone string

	// going is why the other window closed the connection, when it said
	// so before closing it.
	going string

	// control is the control channel, nil while there is none, for
	// saying what this window is in and shows.
	control ssh.Channel
	// hostIn is the pane the other window's user is in, layout how its
	// panes stand, theme its theme as it wrote it, and sizeBy who sets
	// the size of the panes this window is in, as it last said. A window
	// of an older build says none of them.
	hostIn string
	layout []WindowLayout
	theme  []byte
	sizeBy SizeBy
	// laidOut is whether layout was ever said.
	laidOut bool
	// waitFor is what it waits for, as the other window last said, and
	// shareView what its share shows of itself.
	waitFor   string
	shareView *ShareView
	// follows says this window last told the other it follows its user.
	follows bool
	// other is the version the other window said it is.
	other Version
	// changed has a value once the other window has said anything new.
	changed chan struct{}

	// watched is closed when the control channel has ended, which is
	// how Wait knows the last thing the other window said has been
	// read.
	watched chan struct{}

	// listed is closed once the first list of what the other window has
	// open has been read, or once none will be: listedOnce closes it.
	// gotList tells the two apart: it is set as the first list is read.
	listed     chan struct{}
	listedOnce sync.Once
	gotList    bool

	// yield is DialConfig.Yield, never nil, and large holds the one large
	// screen of its panes' that may be held at a time: see ScreenPane.
	yield func()
	large chan struct{}
}

// WindowUser is the user name a kakel window logs in to another as.
// Anything else is plain ssh, whose user name says where its tunnels go
// out from.
const WindowUser = "gridterm"

// DialConfig is what reaching another window takes.
type DialConfig struct {
	// Addr is the machine and port it is serving on, which its host
	// key is checked under.
	Addr string

	// Reach makes the connection the window is reached over, in place
	// of a TCP connection to Addr: a stream through a relay, or through
	// a jump server. A nil one dials Addr from this machine.
	Reach func(ctx context.Context) (net.Conn, error)

	// Shown is what to call the window in what is said, when Addr is
	// not it, as for a window reached through a relay.
	Shown string

	// User is the user name to sign in as: WindowUser when empty,
	// ShareUser(id) to sign in to the share named id, and BackTo(id), or
	// BackUser, to come back to a seat in a share.
	User string

	// Keys are the keys to offer, all in one attempt. The other window
	// has to have one of them listed: there is no other way in, and
	// nothing else is tried.
	Keys []ssh.Signer

	// Auth offers keys one attempt at a time, for a caller with a ladder
	// of them to climb. It is asked again after each attempt the other
	// window refuses, and answers nil when it has nothing left.
	//
	// One of Auth and Keys has to be set. Auth wins when both are.
	Auth ssh.ClientAuthCallback

	// HostKey checks the machine answering is the one meant. It is
	// never nil: a window that took whatever answered would be one that
	// hands a shell to whoever got there first.
	HostKey ssh.HostKeyCallback

	// Patience is how long the other end has to get through the
	// handshake once it has answered. Zero asks for handshakeTimeout.
	Patience time.Duration

	// Saying is told each step as it is tried, for showing somebody what
	// a connection is doing. A nil one is not called.
	//
	// It is called from whichever goroutine is connecting, which is not
	// the one that draws, so an implementation that touches a window has
	// to hand the work to whatever does.
	Saying func(what string)

	// Phone signs in as a phone's browser, through a PhoneDoor (phone.go):
	// Keys are the browser's key, and Phone is asked for the secret the
	// computer asks for after it, and answers it: the PIN for PhonePIN, and
	// a PhonePairing's Encode for PhonePair and PhonePairPIN. "" answers
	// nothing, which tries nothing. A refusal Dial returns as a
	// *PhoneRefusedError.
	Phone func(ask PhoneSays) (string, error)

	// Yield is called now and then while a pane shown as screens is
	// read, as Screens gives one, and lets whatever else runs on the
	// thread run: a web page gives Go one thread, which a pane that
	// floods would otherwise keep from drawing, from typing, and from
	// the timers that keep the connection. A nil one is not called.
	Yield func()
}

// say tells whoever is watching what is being done now, if anybody is.
func (c DialConfig) say(what string) {
	if c.Saying != nil {
		c.Saying(what)
	}
}

// Dial reaches another window that is serving.
//
// Cancelling ctx gives up, wherever the handshake has got to: closing
// the connection under it is the only way to stop x/crypto part way
// through one.
func Dial(ctx context.Context, cfg DialConfig) (*Window, error) {
	switch {
	case cfg.Addr == "":
		return nil, errors.New("serve: no address to reach")
	case len(cfg.Keys) == 0 && cfg.Auth == nil:
		return nil, errors.New("serve: no key to reach it with")
	case cfg.HostKey == nil:
		return nil, errors.New("serve: nothing to check the machine by")
	}

	shown := cfg.Addr
	if cfg.Shown != "" {
		shown = cfg.Shown
	}
	cfg.say("reaching " + shown)
	reach := cfg.Reach
	if reach == nil {
		reach = func(ctx context.Context) (net.Conn, error) {
			d := net.Dialer{Timeout: dialTimeout}
			return d.DialContext(ctx, "tcp", cfg.Addr)
		}
	}
	nc, err := reach(ctx)
	if err != nil {
		return nil, fmt.Errorf("serve: reach %s: %w", shown, err)
	}
	cfg.say("asking " + shown + " who it is")
	// Closing the connection is what unblocks the handshake, whichever
	// part of it is waiting.
	stop := context.AfterFunc(ctx, func() { _ = nc.Close() })

	// And a deadline, because the handshake can wait on a machine that
	// answered and then went quiet, and nothing else here bounds that.
	// It covers the version exchange and the key exchange, and is
	// cleared as soon as the host key arrives: signing in can stop to
	// ask for a passphrase, and a deadline running while that dialog is
	// open would close the connection under the user.
	patience := cfg.Patience
	if patience <= 0 {
		patience = handshakeTimeout
	}
	// A stream carried inside another connection, as through a jump
	// server, takes no deadline: a timer closing it stands in.
	var late *time.Timer
	deadline := func(t time.Time) error {
		err := nc.SetDeadline(t)
		if err == nil || cfg.Reach == nil {
			return err
		}
		if late != nil {
			late.Stop()
		}
		if !t.IsZero() {
			late = time.AfterFunc(time.Until(t), func() { _ = nc.Close() })
		}
		return nil
	}
	if err := deadline(time.Now().Add(patience)); err != nil {
		stop()
		_ = nc.Close()
		return nil, fmt.Errorf("serve: reach %s: %w", shown, err)
	}

	var (
		mu       sync.Mutex
		answered bool
	)
	user := cfg.User
	if user == "" {
		user = WindowUser
	}
	client := &ssh.ClientConfig{
		User: user,
		// Says which protocol this kakel speaks, and its build, for the
		// other to tell who should update.
		ClientVersion: This().line(),
		HostKeyCallback: func(hostname string, addr net.Addr, key ssh.PublicKey) error {
			mu.Lock()
			first := !answered
			answered = true
			mu.Unlock()
			// Only the first time. This runs again at every later key
			// exchange, by which point the connection carries sessions
			// and has no deadline to speak of.
			if !first {
				return cfg.HostKey(hostname, addr, key)
			}
			// The far end has answered, so what is left is signing in,
			// which is allowed to wait on the user.
			if err := deadline(time.Time{}); err != nil {
				return fmt.Errorf("serve: reach %s: %w", shown, err)
			}
			cfg.say("it answered, with a " + key.Type() + " host key")
			if err := cfg.HostKey(hostname, addr, key); err != nil {
				return err
			}
			cfg.say("its host key is accepted")
			return nil
		},
	}
	if cfg.Auth != nil {
		// AuthCallback rather than Auth: x/crypto deduplicates by method
		// name, so of several public-key attempts only the first would be
		// tried, and a ladder is several.
		client.AuthCallback = cfg.Auth
	} else {
		// A callback rather than the keys themselves, so the account
		// says when signing in starts: everything before it is this end
		// and the network, everything after it is the other window.
		client.Auth = []ssh.AuthMethod{ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			cfg.say(fmt.Sprintf("signing in as kakel, offering %d keys", len(cfg.Keys)))
			return cfg.Keys, nil
		})}
	}

	if cfg.Phone != nil {
		client.Auth = append(client.Auth, ssh.KeyboardInteractive(func(name, instruction string, questions []string, _ []bool) ([]string, error) {
			ask, ok := ParsePhoneSays(instruction)
			if name != phoneChallenge || !ok || len(questions) != 1 {
				return nil, fmt.Errorf("serve: %s asks for something no phone gives", shown)
			}
			cfg.say("asked for the " + ask.Word)
			answer, err := cfg.Phone(ask)
			if err != nil {
				return nil, err
			}
			return []string{answer}, nil
		}))
	}

	var gone string
	var phoneSaid *PhoneSays
	client.BannerCallback = func(message string) error {
		// The first: a guest offers the key it comes back with before
		// the link's, and why its place ended is the news.
		if why, ok := strings.CutPrefix(message, goneBanner); ok && len(why) <= mostID && gone == "" {
			gone = why
		}
		// The last: it is said as the sign-in is refused.
		if said, ok := strings.CutPrefix(message, phoneBanner); ok && cfg.Phone != nil {
			if says, ok := ParsePhoneSays(said); ok {
				phoneSaid = &says
			}
		}
		return nil
	}
	cc, chans, reqs, err := ssh.NewClientConn(nc, cfg.Addr, client)
	if err != nil && gone != "" {
		_ = nc.Close()
		stop()
		return nil, &GoneError{Why: gone}
	}
	if err != nil && phoneSaid != nil {
		_ = nc.Close()
		stop()
		return nil, &PhoneRefusedError{Says: *phoneSaid}
	}
	if err != nil {
		if !stop() {
			_ = nc.Close()
			return nil, errors.Join(ctx.Err(), err)
		}
		_ = nc.Close()
		return nil, fmt.Errorf("serve: reach %s: %w", shown, err)
	}
	if !stop() {
		// Given up on between the handshake finishing and us noticing.
		_ = cc.Close()
		return nil, ctx.Err()
	}
	// Cleared already by the host-key callback, unless the far end got
	// through the handshake without one, which x/crypto does not allow.
	// Belt and braces: a session left with a deadline dies at it.
	if err := deadline(time.Time{}); err != nil {
		_ = cc.Close()
		return nil, fmt.Errorf("serve: reach %s: %w", shown, err)
	}
	w := &Window{client: ssh.NewClient(cc, chans, reqs), addr: shown,
		watched: make(chan struct{}), listed: make(chan struct{}),
		other: versionOf(cc.ServerVersion()), changed: make(chan struct{}, 1),
		yield: cfg.Yield, large: make(chan struct{}, 1)}
	if w.yield == nil {
		w.yield = func() {}
	}
	w.watch()
	return w, nil
}

// Opens is what the other window last said it had open.
//
// The list it sent, not one worked out here: what a window has open is
// that window's business, and a client that guessed would be a client
// that disagreed with the machine it is looking at.
func (w *Window) Opens() []Open {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]Open(nil), w.open...)
}

// Folders are the folders the other window last said were saved for
// the machines it is connected to, by the key its Opens name each by.
func (w *Window) Folders() map[string][]string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return maps.Clone(w.folders)
}

// Machines are the machines the other window says it is connected to.
func (w *Window) Machines() []Machine {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.machines)
}

// Name is what the other window last said it calls itself, as one line:
// its computer's name in the user's network. "" for one that says none,
// as one of an older build, and to a client held to some panes.
func (w *Window) Name() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.name
}

// Run is the token the other window gave for the run it is in, "" for
// one of an older build, or before its first list.
func (w *Window) Run() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.run
}

// WatchOnly reports whether the other window last said this one may
// only watch: what is typed and the sizes asked for are dropped there.
func (w *Window) WatchOnly() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.watchOnly
}

// Whole reports whether the other window last said this one reaches
// everything there: it may open shells and reach files, as remote
// access does. A client held to a share's panes is told no, and so is
// one of a window of an older build.
func (w *Window) Whole() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.whole
}

// Shared is the folders of the other window's machine this one last
// heard it reaches, held to a share's: by the names its file session
// has at the top, and what it may do in each. One that reaches
// everything is told none, as is one of a window of an older build.
func (w *Window) Shared() []SharedFolder {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.shared)
}

// Phone is the name of the phone this browser is of, as the other window
// last said it, "" for none: it says it to a phone's browser alone.
func (w *Window) Phone() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.phone
}

// Waiting reports whether the other window last said this one waits
// for its user to let it in, to a share that asks. It reaches nothing
// meanwhile.
func (w *Window) Waiting() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.waiting
}

// ErrNotAShare is Share's error when the other window answers that
// this connection is not to one of its shares: its remote access.
var ErrNotAShare = errors.New("serve: not a share's connection")

// Share asks the other window which share this one signed in to, to
// come back to it as BackTo(share) should the connection drop. A window
// of an older build, or one this one reaches by remote access, says no.
func (w *Window) Share() (string, error) {
	ok, said, err := w.client.SendRequest(reqShareOf, true, nil)
	switch {
	case err != nil:
		return "", fmt.Errorf("serve: ask which share: %w", err)
	case !ok && len(said) > 0:
		return "", fmt.Errorf("%w: %s", ErrNotAShare, Plain(string(said)))
	case !ok:
		return "", errors.New("serve: that kakel does not say which share")
	}
	var reply shareOf
	if err := ssh.Unmarshal(said, &reply); err != nil || reply.Share == "" {
		return "", errors.New("serve: that kakel's answer about its share could not be read")
	}
	return reply.Share, nil
}

// Keep hands the other window key, for this one to come back to its
// seat in a share with, as BackUser, should the connection drop. The
// key signs for this connection, which proves it is held here. A window
// of an older build, or one that is not a share's, says no.
func (w *Window) Keep(key ssh.Signer) error {
	return w.keep(reqKeep, key)
}

// KeepLasting hands the other window key, for a page to come back to
// this one's seat with from past itself, as a browser keeps a key for
// its other tabs. The other window takes it only while the share is
// Lasting, and forgets it once the share is not: however the key signs
// in, it comes back only to a share that is Lasting.
func (w *Window) KeepLasting(key ssh.Signer) error {
	return w.keep(reqKeepLasting, key)
}

// keep hands a key over with the request kind.
func (w *Window) keep(kind string, key ssh.Signer) error {
	sig, err := key.Sign(rand.Reader, keepData(w.client.SessionID()))
	if err != nil {
		return fmt.Errorf("serve: sign with the key to keep: %w", err)
	}
	payload := ssh.Marshal(keepKey{Key: key.PublicKey().Marshal(), Sig: ssh.Marshal(sig)})
	ok, said, err := w.client.SendRequest(kind, true, payload)
	switch {
	case err != nil:
		return fmt.Errorf("serve: keep a key: %w", err)
	case !ok && len(said) > 0:
		return fmt.Errorf("serve: keep a key: %s", Plain(string(said)))
	case !ok:
		return errors.New("serve: that kakel keeps no key")
	}
	return nil
}

// OpenNamed is what this window says about one thing it has open, and
// whether it still has it.
//
// It copies nothing, for a caller that asks on every frame.
func (w *Window) OpenNamed(id string) (Open, bool) {
	if id == "" {
		return Open{}, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, open := range w.open {
		if open.ID == id {
			return open, true
		}
	}
	return Open{}, false
}

// watch listens for what the other window has open.
//
// A window that refuses the channel is one of an older build, or one
// that says nothing about itself. Either way there is nothing to be
// done about it and nothing to tell the user: what it serves still
// works, and the list stays empty.
func (w *Window) watch() {
	ch, reqs, err := w.client.OpenChannel(chanControl, nil)
	if err != nil {
		// Nothing will be read, so nothing waits for it.
		close(w.watched)
		w.listedNow()
		return
	}
	w.mu.Lock()
	w.control = ch
	w.mu.Unlock()
	go w.hear(reqs)
	go func() {
		defer close(w.watched)
		defer w.listedNow()
		defer func() { _ = ch.Close() }()
		// A snapshot a line at a time. The buffer is generous because a
		// window with a great many things open sends a long line, and a
		// line cut in half is a snapshot thrown away.
		lines := bufio.NewScanner(ch)
		lines.Buffer(make([]byte, 0, 64<<10), 4<<20)
		for lines.Scan() {
			var snap Snapshot
			if err := json.Unmarshal(lines.Bytes(), &snap); err != nil {
				// One snapshot that cannot be read changes nothing: the
				// next one replaces it whole.
				continue
			}
			// What names a machine is shown in titles and on chips, as
			// one line.
			for i := range snap.Open {
				snap.Open[i].Host = Line(snap.Open[i].Host)
			}
			for i := range snap.Machines {
				snap.Machines[i].Name = Line(snap.Machines[i].Name)
			}
			w.mu.Lock()
			if snap.Going != "" {
				// The window is going on purpose. It carries no list,
				// so what is open is left as it was.
				w.going = snap.Going
			} else {
				w.open, w.folders, w.machines, w.run, w.watchOnly = snap.Open, snap.Folders, snap.Machines, snap.Run, snap.Watch
				w.name = Line(snap.Window)
				w.waiting, w.whole, w.shared = snap.Waiting, snap.Whole, snap.Shared
				w.phone = Line(snap.Phone)
				w.gotList = true
			}
			w.mu.Unlock()
			if snap.Going == "" {
				w.listedNow()
			}
			w.saidNew()
		}
	}()
}

// listedNow says the first list has been read, or none will be.
func (w *Window) listedNow() { w.listedOnce.Do(func() { close(w.listed) }) }

// Listed is closed once the other window's first list of what it has
// open, and of the machines it reaches, has been read, or once none
// will be: a window that refuses to say, or one gone. Something that
// names a machine by what the window calls it waits for it, bounded:
// the list arrives a moment after the connection is made.
func (w *Window) Listed() <-chan struct{} { return w.listed }

// Heard reports whether the other window's first list has been read.
// Listed closes without one where the window refuses to say, or where
// the control channel ends first, as it does when the connection drops
// a moment after it is made: then what the window would have said of
// itself, Whole among it, is not known, rather than said to be no.
func (w *Window) Heard() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.gotList
}

// Addr is where this window was reached.
func (w *Window) Addr() string { return w.addr }

// Attach works in something the other window already has open, as it
// was described down the control channel.
//
// The whole description is sent back, not just its ID: an ID is a place
// in a list, and the other window checks that the place still holds
// what this one was told it held.
//
// What comes back reads as that pane's screen, starting with what is
// already on it, and writing to it types there. It keeps running on
// that machine either way: this is a second pair of eyes on it, not a
// hand-over.
func (w *Window) Attach(open Open, cols, rows int) (session.Session, error) {
	// Nothing to be told: this window already knows what it asked for.
	return w.session(SessionChannel, ssh.Marshal(openSession{
		Cols: uint32(cols), Rows: uint32(rows),
		Attach:     open.ID,
		AttachHost: open.Host, AttachKind: open.Kind,
	}), nil)
}

// ErrCannotAttachIn is what AttachIn says of a window of an older build.
var ErrCannotAttachIn = errors.New("serve: that kakel is too old to say before an attach that it has nothing to attach to")

// AttachIn is Attach for a client that opens something new in its
// place where it is not open: what the other window cannot attach to is
// an error saying why, rather than a session that says it and ends. A
// window of an older build says ErrCannotAttachIn, and one that does not
// have it open ErrNotOpen.
func (w *Window) AttachIn(open Open, cols, rows int) (session.Session, error) {
	sess, err := w.session(AttachInChannel, ssh.Marshal(openSession{
		Cols: uint32(cols), Rows: uint32(rows),
		Attach:     open.ID,
		AttachHost: open.Host, AttachKind: open.Kind,
	}), nil)
	var refused *ssh.OpenChannelError
	switch {
	case !errors.As(err, &refused):
		return sess, err
	case refused.Reason == ssh.UnknownChannelType:
		return nil, ErrCannotAttachIn
	case refused.Reason == rejectNotOpen:
		return nil, ErrNotOpen
	}
	return nil, errors.New(Line(refused.Message))
}

// Files opens a file session on the machine the other window is on.
//
// What comes back is a stream, not a filesystem. What runs on it is the
// caller's business, the same way it is the serving window's: this
// package carries the bytes.
func (w *Window) Files() (*FileSession, error) { return w.FilesOn("") }

// FilesOn opens a file session on a machine the other window can reach.
//
// host is that machine as the other window names it, which is the name
// it sent down the control channel. Empty asks for the machine the
// other window is on.
func (w *Window) FilesOn(host string) (*FileSession, error) {
	if w.isClosed() {
		return nil, errors.New("serve: that kakel is disconnected")
	}
	ch, reqs, err := w.client.OpenChannel(chanFiles, ssh.Marshal(openFiles{Host: host}))
	if err != nil {
		return nil, fmt.Errorf("serve: ask %s for %s: %w", w.addr, filesCalled(host), err)
	}
	go ssh.DiscardRequests(reqs)

	f := &FileSession{Channel: ch, said: make(chan string, 1)}
	go func() {
		out, _ := io.ReadAll(ch.Stderr())
		f.said <- strings.TrimSpace(string(out))
	}()
	return f, nil
}

// filesCalled names what a file session was asked for, for a failure to
// open one.
func filesCalled(host string) string {
	if host == "" {
		return "its files"
	}
	return "the files of " + host
}

// FileSession is a file session on the other machine.
//
// It is a stream: read it, write to it, close it. What runs on it is
// the caller's business.
type FileSession struct {
	ssh.Channel
	said chan string
}

// Said is what the other end said about a session it could not start.
//
// That reason arrives on the channel's error stream, which is the only
// place it exists: it happened over there. It waits for that stream to
// end, so it is for the path where starting the session failed and the
// channel has gone with it. Empty means the other end said nothing.
func (f *FileSession) Said() string {
	why := <-f.said
	// Put back, so asking twice says the same thing rather than the
	// second asking waiting for a stream that has already ended.
	f.said <- why
	return why
}

// Open starts something to work in on the other machine, sized for the
// pane it will be drawn in.
//
// named is called with what the other window calls what it opened, which
// it says at once. It runs on a goroutine of this session's, so a caller
// that touches a window has to hand the work to whatever draws. A nil
// one asks not to be told, and an older window at the far end never
// says.
func (w *Window) Open(cols, rows int, named func(Attached)) (session.Session, error) {
	if w.isClosed() {
		return nil, errors.New("serve: that kakel is disconnected")
	}
	// Sent as asked. The machine that has to make a terminal this size
	// is the one that clamps it, and a second clamp here would only
	// hide what this window actually asked for.
	return w.session(SessionChannel, ssh.Marshal(openSession{Cols: uint32(cols), Rows: uint32(rows)}), named)
}

// ErrCannotOpenOn is what OpenOn says when the window over there does
// not know how: a build from before it could.
var ErrCannotOpenOn = errors.New("serve: that kakel is too old to open anything on the machines it reaches")

// OpenOn asks the other window for a terminal on host, a machine it
// reaches as its Open named it, or for command in dir there when command
// is not empty. Host "" is that window's own machine. named is as for
// Open.
func (w *Window) OpenOn(host, command, dir string, cols, rows int, named func(Attached)) (session.Session, error) {
	sess, err := w.session(SessionOnChannel, ssh.Marshal(openOn{Cols: uint32(cols), Rows: uint32(rows), Host: host, Command: command, Dir: dir}), named)
	var open *ssh.OpenChannelError
	if errors.As(err, &open) && open.Reason == ssh.UnknownChannelType {
		return nil, ErrCannotOpenOn
	}
	return sess, err
}

// ErrCannotOpenIn is what OpenIn says when the window over there does
// not know how: a build from before it could, which OpenOn still opens
// on, with no folder for a terminal.
var ErrCannotOpenIn = errors.New("serve: that kakel is too old to open a terminal in a folder")

// ErrNoFolder is what OpenIn says when the folder asked for is not
// there, on the machine that would open it. The served window refuses
// the channel with rejectNoFolder for it, so the two ends agree on a
// number rather than on these words, which may change.
var ErrNoFolder = errors.New("serve: that folder is not there")

// OpenIn is OpenOn as a layout asks for a pane: dir is also the folder
// a terminal on the window's own machine starts in, a folder not there
// is ErrNoFolder, and what the window cannot open is an error saying
// why, where OpenOn hands back a session that says it and ends. A
// window of an older build says ErrCannotOpenIn.
func (w *Window) OpenIn(host, command, dir string, cols, rows int, named func(Attached)) (session.Session, error) {
	sess, err := w.session(SessionInChannel, ssh.Marshal(openOn{Cols: uint32(cols), Rows: uint32(rows), Host: host, Command: command, Dir: dir}), named)
	var open *ssh.OpenChannelError
	switch {
	case !errors.As(err, &open):
		return sess, err
	case open.Reason == ssh.UnknownChannelType:
		return nil, ErrCannotOpenIn
	case open.Reason == rejectNoFolder:
		return nil, ErrNoFolder
	}
	return nil, errors.New(Line(open.Message))
}

// ErrNotClosedThere is what CloseThere says when the window over there
// did not close what it opened: one of a build from before it could, or
// one that had closed it already.
var ErrNotClosedThere = errors.New("serve: that kakel did not close it")

// ErrCannotStartAgain is what StartAgain says when the window over there
// does not know how: a build from before it could.
var ErrCannotStartAgain = errors.New("serve: that kakel cannot start things again")

// ErrNotOpen is what StartAgain says when the other window no longer
// has what was asked for open: closed there, it cannot start again. Its
// words are sent to the other end and matched there, so they stay as
// they are whatever else is renamed.
var ErrNotOpen = errors.New("serve: that is not open in that window any more")

// StartAgain asks the other window to start again, in the same pane, the
// program of something it has open whose program has ended. Attach to it
// afterwards to watch what it starts.
func (w *Window) StartAgain(what Attached) error { return w.startAgain(reqStartAgain, what) }

// StartAgainConnected is StartAgain for a program the other window starts
// again only over a connection it already holds: one it would have to
// dial is refused, saying so. A window from before it could says
// ErrCannotStartAgain.
func (w *Window) StartAgainConnected(what Attached) error {
	return w.startAgain(reqStartAgainConnected, what)
}

func (w *Window) startAgain(kind string, what Attached) error {
	if w.isClosed() {
		return errors.New("serve: that kakel is disconnected")
	}
	ok, reply, err := w.client.SendRequest(kind, true, ssh.Marshal(opened(what)))
	switch {
	case err != nil:
		return fmt.Errorf("serve: ask %s to start it again: %w", w.addr, err)
	case ok:
		return nil
	case len(reply) == 0:
		return ErrCannotStartAgain
	case string(reply) == ErrNotOpen.Error():
		return ErrNotOpen
	}
	return errors.New(Line(string(reply)))
}

// open asks the other window for a session and wraps what comes back.
func (w *Window) session(kind string, payload []byte, named func(Attached)) (session.Session, error) {
	if w.isClosed() {
		return nil, errors.New("serve: that kakel is disconnected")
	}
	ch, reqs, err := w.client.OpenChannel(kind, payload)
	if err != nil {
		return nil, fmt.Errorf("serve: open a session on %s: %w", w.addr, err)
	}
	s := &remoteSession{ch: ch, named: named,
		done: make(chan struct{}), saidDone: make(chan struct{})}
	go s.readRequests(reqs)
	// A window that paces what it sends is told what this one took: see
	// stream.go. One of an older build sends as SSH's window lets it.
	s.paced = w.other.Protocol >= pacedProtocol
	// What the other end says went wrong, into the same stream as the
	// program's own output. It is the only place a pane can show it,
	// and a pane that opened and closed with nothing in it would leave
	// the user with no idea why.
	go func() {
		defer close(s.saidDone)
		// What it said goes to the log too, where it stays once the
		// pane has gone.
		var said strings.Builder
		defer func() {
			if why := strings.TrimSpace(said.String()); why != "" {
				log.Printf("the kakel at %s said: %s", w.addr, strings.Join(strings.Fields(why), " "))
			}
		}()
		to := io.MultiWriter(errWriter{s}, &capped{b: &said, room: saidRoom})
		// A reason cut in half by a connection that dropped is worse
		// than no reason: the user reads what arrived as the whole of
		// it. So the failure is put on the end of what it cut.
		if _, err := io.Copy(&PlainWriter{To: to}, ch.Stderr()); err != nil {
			_, _ = to.Write([]byte(
				"\r\nkakel: the rest of that was lost: " + err.Error() + "\r\n"))
		}
	}()
	return s, nil
}

// saidRoom is how much of what the other end said the log keeps.
const saidRoom = 2048

// capped keeps the first room bytes written to it, and takes the rest
// without keeping it.
type capped struct {
	b    *strings.Builder
	room int
}

func (c *capped) Write(p []byte) (int, error) {
	if n := min(len(p), c.room-c.b.Len()); n > 0 {
		c.b.Write(p[:n])
	}
	return len(p), nil
}

// errWriter puts what the other end said onto a session's own stream,
// so a pane drawing that session shows it.
type errWriter struct{ s *remoteSession }

func (e errWriter) Write(p []byte) (int, error) {
	e.s.mu.Lock()
	defer e.s.mu.Unlock()
	e.s.said = append(e.s.said, p...)
	return len(p), nil
}

// Wait blocks until the connection to the other window ends.
//
// A window that quit at the far end is still held here, saying it is
// taken over, until something notices. Nothing else would.
func (w *Window) Wait() error {
	err := w.client.Wait()
	// The other window says why it is going down the control channel,
	// immediately before closing. Waiting for that channel to end gives
	// the line the moment it needs to be read, so a window that stopped
	// sharing is not reported as a connection that dropped. The wait is
	// bounded because a control channel that never opened, or a link
	// that is wedged, must not hold a window open here.
	select {
	case <-w.watched:
	case <-time.After(saidWhyIn):
	}
	return err
}

// saidWhyIn is how long Wait gives the other window's last word to
// arrive after the connection has ended.
const saidWhyIn = 500 * time.Millisecond

// Going is why the other window closed the connection on purpose, and
// empty when it did not say. It is worth reading once Wait has
// returned.
func (w *Window) Going() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.going
}

// Close lets go of the other window. Everything opened on it goes too.
func (w *Window) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	w.mu.Unlock()
	return w.client.Close()
}

// Ping asks the other window for an answer, any answer, and fails should none come within d.
func (w *Window) Ping(d time.Duration) error {
	done := make(chan error, 1)
	go func() {
		_, _, err := w.client.SendRequest(reqPing, true, nil)
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(d):
		return ErrNoAnswer
	}
}

// ErrNoAnswer is Ping's error when the other window did not answer in time.
var ErrNoAnswer = errors.New("serve: the other window did not answer")

func (w *Window) isClosed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.closed
}

// remoteSession is a program running in another window.
//
// It is a session.Session, so the pane drawing it cannot tell it from a
// shell on this machine. No local pseudo-terminal is involved: the
// channel carries the bytes and window-change carries the size, which
// is what the other end turns back into a real terminal.
type remoteSession struct {
	ch ssh.Channel

	// said is what the other end sent on the channel's error stream,
	// waiting to be read as though the program had written it.
	mu   sync.Mutex
	said []byte

	// saidDone is closed when the error stream has ended, so a read
	// that has run out of program output knows there is no more of it
	// coming.
	saidDone chan struct{}

	// named is told what the other window calls what it opened. Read and
	// cleared only by readRequests, which is the one goroutine that
	// touches it.
	named func(Attached)

	// done is closed when the other end has said how the program ended,
	// or the channel has gone without it saying. status and gotOne are
	// written before that and read after it, so the close is what keeps
	// them straight.
	done   chan struct{}
	status uint32
	gotOne bool
	// ended says it ended with no status, and signal what stopped it.
	ended  bool
	signal string

	closeOnce sync.Once
	closeErr  error

	// paced says the other window is told how much of the output was
	// taken, and taken is how much has been since it was last told.
	// Only Read touches them.
	paced bool
	taken int
}

// CloseThere asks the other window to close the pane it opened for this
// session, which is no longer wanted here, as a layout's pane closed
// while it was being opened. It is asked before the session is closed:
// closing the session alone leaves the pane open there, as it is when
// a pane here that watches one closes.
func (s *remoteSession) CloseThere() error {
	ok, err := s.ch.SendRequest(reqCloseThere, true, nil)
	switch {
	case err != nil:
		return fmt.Errorf("serve: ask to close it there: %w", err)
	case !ok:
		return ErrNotClosedThere
	}
	return nil
}

// Mirrors implements session.Mirrors: the other window runs the program
// in a terminal of its own, which answers what the program asks.
func (s *remoteSession) Mirrors() bool { return true }

// Read gives what the program said, and what the other end said about
// it.
func (s *remoteSession) Read(p []byte) (int, error) {
	if n := s.takeSaid(p); n > 0 {
		return n, nil
	}
	// What was read before has been taken, as more is asked for.
	if s.paced && s.taken >= tookEvery {
		// A connection that went says so as it is read.
		_, _ = s.ch.SendRequest(reqTook, false, ssh.Marshal(tookSaid{Bytes: uint32(s.taken)}))
		s.taken = 0
	}
	n, err := s.ch.Read(p)
	s.taken += n
	if n == 0 && err != nil {
		// The channel has gone. Anything the other end said about why
		// came on the error stream, which a goroutine of its own is
		// copying, so that goroutine is waited for rather than raced
		// with: a refusal that lost the race is a pane that closed
		// with nothing in it and a user with no idea why.
		//
		// It ends when the channel does, so the wait is as long as the
		// read that has already returned.
		<-s.saidDone
		if said := s.takeSaid(p); said > 0 {
			return said, nil
		}
	}
	return n, err
}

// takeSaid takes what the other end said about the session, if any is
// waiting.
func (s *remoteSession) takeSaid(p []byte) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.said) == 0 {
		return 0
	}
	n := copy(p, s.said)
	s.said = s.said[n:]
	return n
}

// Write sends input. No lock of our own: a session is never written to
// from two places at once, and a lock shared with Close is how a pane
// stops being closeable. Write blocks until the far end has room, and
// Close is the only thing that can unblock it.
func (s *remoteSession) Write(p []byte) (int, error) { return s.ch.Write(p) }

// Resize tells the other end the pane changed size.
func (s *remoteSession) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	_, err := s.ch.SendRequest(reqWindowChange, false, ssh.Marshal(windowChange{
		Cols: uint32(cols), Rows: uint32(rows),
	}))
	if err != nil {
		return fmt.Errorf("serve: resize a session: %w", err)
	}
	return nil
}

// Wait blocks until the program ends and says how it went.
//
// A session whose channel closed without the other end saying how it
// ended is a connection that dropped, not a program that finished. The
// two are different things to show somebody, and returning nothing for
// both would make this whole exchange pointless.
func (s *remoteSession) Wait() error {
	<-s.done
	switch {
	case s.ended:
		return &SignalError{Signal: s.signal}
	case !s.gotOne:
		return ErrNoEnding
	case s.status != 0:
		return &ExitError{Status: int(s.status)}
	}
	return nil
}

// ErrNoEnding is how a program another window ran ended when the
// connection went before that window said how: cut off, not finished.
var ErrNoEnding = errors.New("serve: the connection went before it said how that ended")

// SignalError is how a program another window ran ended when it gave no
// exit status: stopped by Signal, or some way that says none.
type SignalError struct{ Signal string }

func (e *SignalError) Error() string {
	if e.Signal == "" {
		return "serve: it ended with no exit status"
	}
	return "serve: it was stopped by signal " + e.Signal
}

// ExitError is how a program another window ran ended, when it failed:
// its exit status, or 1 for a failure that had none.
type ExitError struct{ Status int }

func (e *ExitError) Error() string { return fmt.Sprintf("serve: it ended with status %d", e.Status) }

// ExitStatus is the program's exit status.
func (e *ExitError) ExitStatus() int { return e.Status }

// Close hangs the program up.
func (s *remoteSession) Close() error {
	s.closeOnce.Do(func() {
		if err := s.ch.Close(); err != nil && !errors.Is(err, io.EOF) {
			s.closeErr = fmt.Errorf("serve: close a session: %w", err)
		}
	})
	return s.closeErr
}

// readRequests takes what the other end says about the program while it
// runs, which is how it ended.
func (s *remoteSession) readRequests(reqs <-chan *ssh.Request) {
	defer close(s.done)
	for req := range reqs {
		if req.Type == reqOpened && s.named != nil {
			// A name that cannot be read is no name at all, and this
			// window then draws its own row for the pane and leaves the
			// other window's row beside it: two rows for one shell,
			// which is what it did before there was a name to send.
			//
			// Answered before it is named. The other window closes what
			// it opened when the connection goes with no answer, and
			// whoever hears the name may let go of the connection at
			// once, as this kakel does when it quits.
			if req.WantReply {
				_ = req.Reply(false, nil)
				req.WantReply = false
			}
			var got opened
			if err := ssh.Unmarshal(req.Payload, &got); err == nil && got.ID != "" {
				s.named(Attached(got))
				// Once. A second one would name the pane something else
				// while it is still drawing the first.
				s.named = nil
			}
		}
		if req.Type == reqExitSignal {
			var got exitSignal
			if err := ssh.Unmarshal(req.Payload, &got); err == nil {
				s.ended, s.signal = true, got.Signal
			}
		}
		if req.Type == reqExitStatus {
			var got exitStatus
			// A status that cannot be read is no status at all, which
			// Wait reports as a connection that went. Taking it as a
			// clean finish would be the one answer that is certainly
			// wrong.
			if err := ssh.Unmarshal(req.Payload, &got); err == nil {
				s.status, s.gotOne = got.Status, true
			}
		}
		if req.WantReply {
			_ = req.Reply(false, nil)
		}
	}
}

// SendImage puts an image on the clipboard of the window being
// served, so a program running there can be pasted it.
//
// It blocks until the window has said whether the image landed, so it
// is called from a goroutine of its own rather than from whatever draws.
func (w *Window) SendImage(png []byte) error {
	if w.isClosed() {
		return errors.New("serve: that kakel is disconnected")
	}
	if len(png) == 0 {
		return errors.New("serve: there is no image to send")
	}
	if len(png) > mostClipboardBytes {
		return fmt.Errorf("serve: the image is %d bytes, and kakel takes %d",
			len(png), mostClipboardBytes)
	}
	ch, reqs, err := w.client.OpenChannel(chanClipboard, nil)
	if err != nil {
		return fmt.Errorf("serve: send an image to %s: %w", w.addr, err)
	}
	defer func() { _ = ch.Close() }()
	go ssh.DiscardRequests(reqs)

	if _, err := ch.Write(png); err != nil {
		return fmt.Errorf("serve: send an image to %s: %w", w.addr, err)
	}
	// Nothing more is coming, which is what the other end reads to.
	if err := ch.CloseWrite(); err != nil {
		return fmt.Errorf("serve: send an image to %s: %w", w.addr, err)
	}
	// Nothing back means it landed. Anything else is why it did not.
	said, err := io.ReadAll(io.LimitReader(ch, mostSaid))
	if err != nil {
		return fmt.Errorf("serve: %s took an image and said nothing back: %w", w.addr, err)
	}
	if len(said) > 0 {
		return fmt.Errorf("serve: %s would not take the image: %s", w.addr, said)
	}
	return nil
}

// mostSaid caps what a window can say went wrong, so a window that
// answers with a stream rather than a sentence cannot fill this one.
const mostSaid = 4 << 10

// ErrCannotForward is what DialOn says when the window over there does
// not know how: a build from before it could.
var ErrCannotForward = errors.New("serve: that kakel is too old to carry tunnels to the machines it reaches")

// DialOn opens a stream to addr from host, a machine the other window
// reaches as its Open named it, "" for its own: one stream of a tunnel
// through that window. It gives up when ctx ends, and a stream that
// opens after that is closed.
func (w *Window) DialOn(ctx context.Context, host, addr string) (net.Conn, error) {
	return w.openStream(ctx, chanDial, ssh.Marshal(dialOn{Host: host, Addr: addr}), addr, ErrCannotForward)
}

// ErrDisconnected is what a stream asked of a window whose connection
// has gone says, matched with errors.Is.
var ErrDisconnected = errors.New("serve: that kakel is disconnected")

// gone is a stream that couldn't open as the connection under it went:
// it says what went wrong, and is an ErrDisconnected.
type gone struct{ error }

func (g gone) Unwrap() error      { return g.error }
func (gone) Is(target error) bool { return target == ErrDisconnected }

// ErrNoPorts is what DialPort says when the window over there does not
// know ports: a build from before kakels offered them.
var ErrNoPorts = errors.New("serve: that kakel is too old to offer ports")

// DialPort opens a stream to the port the other kakel offers its
// network as name, and for a SOCKS port on to target. It gives up when
// ctx ends, and a stream that opens after that is closed.
func (w *Window) DialPort(ctx context.Context, name, target string) (net.Conn, error) {
	return w.openStream(ctx, chanPort, ssh.Marshal(portOn{Name: name, Target: target}), name, ErrNoPorts)
}

// openStream opens a channel of kind with payload, which carries one
// stream to what, as a network connection. old is what a window that
// doesn't know kind says.
func (w *Window) openStream(ctx context.Context, kind string, payload []byte, what string, old error) (net.Conn, error) {
	if w.isClosed() {
		return nil, ErrDisconnected
	}
	type opened struct {
		ch   ssh.Channel
		reqs <-chan *ssh.Request
		err  error
	}
	got := make(chan opened, 1)
	go func() {
		ch, reqs, err := w.client.OpenChannel(kind, payload)
		got <- opened{ch, reqs, err}
	}()
	var o opened
	select {
	case o = <-got:
	case <-ctx.Done():
		go func() {
			if late := <-got; late.err == nil {
				go ssh.DiscardRequests(late.reqs)
				_ = late.ch.Close()
			}
		}()
		return nil, fmt.Errorf("serve: reach %s through %s: %w", what, w.addr, ctx.Err())
	}
	ch, reqs, err := o.ch, o.reqs, o.err
	var open *ssh.OpenChannelError
	switch {
	case errors.As(err, &open) && open.Reason == ssh.UnknownChannelType:
		return nil, old
	case errors.As(err, &open):
		return nil, errors.New(Plain(open.Message))
	case err != nil:
		return nil, fmt.Errorf("serve: open a stream on %s: %w", w.addr, gone{err})
	}
	go ssh.DiscardRequests(reqs)
	return channelConn{Channel: ch, from: w.client.LocalAddr(), to: w.client.RemoteAddr()}, nil
}

// channelConn is a stream on the connection to another window, as a
// network connection: the tunnels carry it as they do any other.
type channelConn struct {
	ssh.Channel
	from, to net.Addr
}

func (c channelConn) LocalAddr() net.Addr  { return c.from }
func (c channelConn) RemoteAddr() net.Addr { return c.to }

// The deadlines are not kept: a channel has none, and the tunnels close
// a stream rather than wait on one.
func (channelConn) SetDeadline(time.Time) error      { return nil }
func (channelConn) SetReadDeadline(time.Time) error  { return nil }
func (channelConn) SetWriteDeadline(time.Time) error { return nil }

// ErrCannotShowLog is what OpenLog says when the window over there does
// not know how: a build from before it could.
var ErrCannotShowLog = errors.New("serve: that kakel is too old to show the logs of the machines it reaches")

// OpenLog reads the connection log the other window keeps for host, a
// machine it reaches as its Open named it: what it has so far, and each
// line as it is written, until either end closes it.
func (w *Window) OpenLog(host string) (session.Session, error) {
	sess, err := w.session(chanLog, ssh.Marshal(logOf{Host: host}), nil)
	var open *ssh.OpenChannelError
	switch {
	case errors.As(err, &open) && open.Reason == ssh.UnknownChannelType:
		return nil, ErrCannotShowLog
	case errors.As(err, &open):
		return nil, errors.New(Plain(open.Message))
	}
	return sess, err
}

// ErrCannotDisconnect is what DisconnectOn says when the window over
// there does not know how: a build from before it could, or one that
// lets nobody else close its connections.
var ErrCannotDisconnect = errors.New("serve: that kakel cannot be asked to close its connections")

// DisconnectOn asks the other window to close its connection to host, a
// machine it reaches as its Open named it, and what it has open there.
func (w *Window) DisconnectOn(host string) error {
	if w.isClosed() {
		return errors.New("serve: that kakel is disconnected")
	}
	ok, reply, err := w.client.SendRequest(reqDisconnect, true, ssh.Marshal(logOf{Host: host}))
	switch {
	case err != nil:
		return fmt.Errorf("serve: ask %s to disconnect %s: %w", w.addr, host, err)
	case ok:
		return nil
	case len(reply) == 0:
		return ErrCannotDisconnect
	}
	return errors.New(Plain(string(reply)))
}

// TellTunnels tells the other window the tunnels this one holds through
// it, all of them, to show whose streams it carries. A window of an
// older build drops it.
func (w *Window) TellTunnels(notes []TunnelNote) error {
	if w.isClosed() {
		return errors.New("serve: that kakel is disconnected")
	}
	raw, err := json.Marshal(notes)
	if err != nil {
		return err
	}
	_, _, err = w.client.SendRequest(reqTunnels, false, ssh.Marshal(tunnelsSaid{JSON: string(raw)}))
	return err
}

// hear reads what the other window says down the control channel
// besides what it has open: where its user is, how its panes stand, its
// theme, and who sets the size. What this window does not know, or
// cannot read, it drops.
func (w *Window) hear(reqs <-chan *ssh.Request) {
	for req := range reqs {
		ok := w.heard(req)
		if req.WantReply {
			_ = req.Reply(ok, nil)
		}
		if ok {
			w.saidNew()
		}
	}
}

// heard takes one thing the other window said, reporting whether it was
// one this kakel knows and could read.
func (w *Window) heard(req *ssh.Request) bool {
	if known, ok := w.heardGuest(req); known {
		return ok
	}
	switch req.Type {
	case reqFocus:
		var f focusSaid
		if ssh.Unmarshal(req.Payload, &f) != nil || len(f.Pane) > mostID {
			return false
		}
		w.mu.Lock()
		w.hostIn = f.Pane
		w.mu.Unlock()
	case reqLayout:
		var l layoutSaid
		if ssh.Unmarshal(req.Payload, &l) != nil {
			return false
		}
		layout, err := readLayout(l.JSON)
		if err != nil {
			return false
		}
		w.mu.Lock()
		w.layout, w.laidOut = layout, true
		w.mu.Unlock()
	case reqTheme:
		var t themeSaid
		if ssh.Unmarshal(req.Payload, &t) != nil || len(t.Theme) > mostTheme {
			return false
		}
		w.mu.Lock()
		w.theme = []byte(t.Theme)
		w.mu.Unlock()
	case reqSizeBy:
		var b sizeBySaid
		if ssh.Unmarshal(req.Payload, &b) != nil {
			return false
		}
		by := SizeByClient
		switch b.By {
		case sizeByHost:
			by = SizeByHost
		case sizeByClient:
		default:
			// Someone new this kakel does not know: whoever it is, it
			// is not this window.
			by = SizeByHost
		}
		w.mu.Lock()
		w.sizeBy = by
		w.mu.Unlock()
	default:
		return false
	}
	return true
}

// saidNew notes that the other window said something new.
func (w *Window) saidNew() {
	select {
	case w.changed <- struct{}{}:
	default:
	}
}

// Changed has a value whenever the other window has said something new
// down the control channel: what it has open, where its user is, how
// its panes stand, its theme or who sets the size. Several changes
// before it is read leave one value.
func (w *Window) Changed() <-chan struct{} { return w.changed }

// Other is the version the other window's kakel says it is: Protocol 0
// for one from before there were numbers. Update says which should
// update.
func (w *Window) Other() Version { return w.other }

// HostIn is the pane the other window's user is in, as it last said:
// "" for none this window may know of, or for a window of an older
// build, which never says.
func (w *Window) HostIn() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.hostIn
}

// Layout is how the other window last said its panes stand, nil for
// one that has not said.
func (w *Window) Layout() []WindowLayout {
	w.mu.Lock()
	defer w.mu.Unlock()
	return cloneLayout(w.layout)
}

// LaidOut reports whether the other window has said how its panes stand.
// It says so a moment after its first list of what it has open (Listed):
// before that, a window missing from Layout may be there all the same.
func (w *Window) LaidOut() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.laidOut
}

// Theme is the other window's theme, as it wrote it, nil for one that
// has not said.
func (w *Window) Theme() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.theme)
}

// SizeBy is who the other window last said sets the size of the panes
// this window is in: SizeByClient, as a window of an older build has
// it, or SizeByHost.
func (w *Window) SizeBy() SizeBy {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.sizeBy
}

// Follows reports whether this window last told the other it follows
// its user.
func (w *Window) Follows() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.follows
}

// In tells the other window which of its panes this one is in, and
// that it follows its user no more.
func (w *Window) In(pane string) error {
	return w.sayIn(inSaid{Pane: pane})
}

// Follow tells the other window this one follows its user, into
// whichever pane that is.
func (w *Window) Follow() error {
	return w.sayIn(inSaid{Follow: true})
}

func (w *Window) sayIn(in inSaid) error {
	if err := w.say(reqIn, ssh.Marshal(in)); err != nil {
		return err
	}
	w.mu.Lock()
	w.follows = in.Follow
	w.mu.Unlock()
	return nil
}

// Shown tells the other window which of its panes this one has on
// screen. While the share has this window set sizes, it sets only
// theirs: a pane put away gives its size up, to another client in it or
// back to the other window. A window that never says sets the size of
// every pane it is in, as one of an older build does.
func (w *Window) Shown(panes []string) error {
	if len(panes) > mostShown {
		return fmt.Errorf("serve: %d panes shown, over the %d that may be said", len(panes), mostShown)
	}
	if panes == nil {
		panes = []string{}
	}
	raw, err := json.Marshal(panes)
	if err != nil {
		return fmt.Errorf("serve: say the panes shown: %w", err)
	}
	return w.say(reqShown, ssh.Marshal(shownSaid{JSON: string(raw)}))
}

// ErrNotArranged is what Arrange says when the window over there did not arrange its window: one of a build from
// before it could, or one that could not, which says why in its own log.
var ErrNotArranged = errors.New("serve: that kakel did not arrange its window")

// Arrange asks the other window to arrange its window, as its layout numbers it, as root says, root naming its
// panes by their IDs there. A pane known to be in the window that root leaves out leaves the window; one not known
// stays. The window's layout says by once it is arranged so. Only a window that reaches the whole of the other may.
func (w *Window) Arrange(window int, root *Node, known []string, by string) error {
	raw, err := json.Marshal(WindowLayout{Window: window, Root: root})
	if err != nil {
		return fmt.Errorf("serve: say how to arrange the window: %w", err)
	}
	knew, err := json.Marshal(known)
	if err != nil {
		return fmt.Errorf("serve: say which panes the window had: %w", err)
	}
	if len(raw)+len(knew) > mostLayout {
		return fmt.Errorf("serve: that arrangement is over the %d bytes that may be said", mostLayout)
	}
	w.mu.Lock()
	ch := w.control
	w.mu.Unlock()
	if ch == nil {
		return errors.New("serve: that kakel says nothing of itself, and hears nothing")
	}
	ok, err := ch.SendRequest(reqArrange, true, ssh.Marshal(arrangeSaid{JSON: string(raw), Known: string(knew), By: by}))
	if err != nil {
		return fmt.Errorf("serve: ask the other kakel to arrange its window: %w", err)
	}
	if !ok {
		return ErrNotArranged
	}
	return nil
}

// ErrNotEnded is what EndPane says when the window over there did not close the pane: one of a build from before it
// could, or one that could not, which says why in its own log.
var ErrNotEnded = errors.New("serve: that kakel did not close the pane")

// EndPane asks the other window to close its pane pane, ending what runs in it. Only a window that reaches the whole
// of the other may.
func (w *Window) EndPane(pane string) error {
	w.mu.Lock()
	ch := w.control
	w.mu.Unlock()
	if ch == nil {
		return errors.New("serve: that kakel says nothing of itself, and hears nothing")
	}
	ok, err := ch.SendRequest(reqEnd, true, ssh.Marshal(endSaid{Pane: pane}))
	if err != nil {
		return fmt.Errorf("serve: ask the other kakel to close the pane: %w", err)
	}
	if !ok {
		return ErrNotEnded
	}
	return nil
}

// ErrNotRenamed is what RenameWindow says when the window over there did not rename its window: one of a build from
// before it could, or one that could not, which says why in its own log.
var ErrNotRenamed = errors.New("serve: that kakel did not rename its window")

// RenameWindow asks the other window to call its window, as its layout numbers it, name, or what it is called by
// itself for "". Only a window that reaches the whole of the other may.
func (w *Window) RenameWindow(window int, name string) error {
	if len(name) > mostWindowName {
		return fmt.Errorf("serve: that name is over the %d bytes that may be said", mostWindowName)
	}
	w.mu.Lock()
	ch := w.control
	w.mu.Unlock()
	if ch == nil {
		return errors.New("serve: that kakel says nothing of itself, and hears nothing")
	}
	ok, err := ch.SendRequest(reqRename, true, ssh.Marshal(renameSaid{Window: uint32(window), Name: name}))
	if err != nil {
		return fmt.Errorf("serve: ask the other kakel to rename its window: %w", err)
	}
	if !ok {
		return ErrNotRenamed
	}
	return nil
}

// ErrCannotOpenInWindow is what OpenInWindow says when the window over there does not know how: a build from before
// it could.
var ErrCannotOpenInWindow = errors.New("serve: that kakel is too old to open a terminal in one of its windows")

// OpenInWindow asks the other window for a new terminal on its own machine in its window, as its layout numbers it,
// beside its pane beside there, "" for anywhere in it. named is as for Open.
func (w *Window) OpenInWindow(window int, beside string, cols, rows int, named func(Attached)) (session.Session, error) {
	payload := ssh.Marshal(openInWindow{Cols: uint32(cols), Rows: uint32(rows), Window: uint32(window), Beside: beside})
	sess, err := w.session(SessionWindowChannel, payload, named)
	var open *ssh.OpenChannelError
	if errors.As(err, &open) && open.Reason == ssh.UnknownChannelType {
		return nil, ErrCannotOpenInWindow
	}
	return sess, err
}

// say sends one request down the control channel, wanting no answer: a
// window of an older build drops it.
func (w *Window) say(kind string, payload []byte) error {
	w.mu.Lock()
	ch := w.control
	w.mu.Unlock()
	if ch == nil {
		return errors.New("serve: that kakel says nothing of itself, and hears nothing")
	}
	if _, err := ch.SendRequest(kind, false, payload); err != nil {
		return fmt.Errorf("serve: tell the other kakel: %w", err)
	}
	return nil
}
