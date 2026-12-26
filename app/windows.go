package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/marrasen/kakel/relay"

	"github.com/marrasen/kakel/links"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/session"

	"github.com/marrasen/kakel/machines"

	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
	"golang.org/x/crypto/ssh"
)

// Connecting to another kakel with remote access on, called a window in
// the code: over SSH, with a key it allows. It is then a machine in the
// sidebar, like a server: New Terminal opens a shell there, Files its
// files, and what it has open is listed under it, to work in from here.

// RemoteWindow is a window this one is connected to, as the sidebar
// shows it.
type RemoteWindow struct {
	Name machines.ID
	Addr string
	// Open is what it has open, with a screen to work in, less what
	// this window already shows.
	Open []serve.Open
	// Folders are the folders it has saved for the machines it reaches,
	// by its key for each, to offer under their headings.
	Folders map[string][]string
	// Machines are the machines it is connected to, by its key for
	// each, each a heading here with nothing open on it too.
	Machines []string
	// Windows are its windows, for a kakel of the user's own, to open here.
	Windows []ServerWindow
}

// Intents for other windows.
type (
	// ConnectWindow connects to a window served at Addr, which is
	// host, or host:port, with the key in KeyFile, or the usual keys
	// when it is empty. ID is the saved window's, or the quick
	// connection's it is made again for; with none, it is a quick
	// connection of its own.
	ConnectWindow struct {
		Addr, KeyFile string
		ID            machines.ID
		// Via is the saved server the window, or its relay, is reached
		// through, empty for this machine. ViaSet says Via was chosen;
		// without it, a saved window goes the way it was saved to.
		Via    machines.ID
		ViaSet bool
		// NoAsk connects only when nothing has to be asked, as
		// ConnectTo.NoAsk.
		NoAsk bool
		// Only connects, and opens nothing on it.
		Only bool
		// InPlace opens no pane of the log while it connects, as
		// ConnectTo.InPlace.
		InPlace bool
		// Relay, when it picks one, connects through that relay with
		// Code, in place of Addr, reached through Relay.Via.
		Relay RelayPick
		Code  string
		// win is the window it was asked in, once it is under way.
		win int
		// offHub says the hub knows that the kakel of the network it
		// connects to isn't there: only its addresses on the LAN are
		// tried.
		offHub bool
		// rejoin says it joins a share again: the panes it showed show
		// again, or else the pane the host is in opens, though Only.
		rejoin bool
	}
	// DisconnectWindow lets go of a window, by its ID, closing the
	// panes on it.
	DisconnectWindow struct{ ID machines.ID }
	// AttachWindow works in something a window has open, in a pane
	// here.
	AttachWindow struct {
		Window machines.ID
		ID     string
	}
)

// windowDial is a connection to another kakel on its way: how what comes of it
// is told, which a user who asks for it meanwhile changes.
type windowDial struct {
	// quiet, inPlace and logPane are as reachWindow has them for who asked
	// first. byUser says the user asked for it.
	quiet, inPlace, byUser bool
	logPane                string
	// asking counts the questions it has up, which its user may be answering.
	// asked says it put one up.
	asking atomic.Int32
	asked  atomic.Bool
	// givenUp says the user gave it up (giveUp).
	givenUp bool
}

// putsUp counts a question that the dial of ctx, if any, puts up, until the
// returned func is called.
func putsUp(ctx context.Context) func() {
	d, ok := ctx.Value(dialAsking{}).(*windowDial)
	if !ok {
		return func() {}
	}
	d.asking.Add(1)
	d.asked.Store(true)
	return func() { d.asking.Add(-1) }
}

// dialAsking is the key of a connection's windowDial in its context.
type dialAsking struct{}

// KnownWindowsFile is where the host keys of the windows connected to
// are kept.
const KnownWindowsFile = "known_windows"

// serveAddr is an address with the serving port when it names none,
// or a link to a window through a relay, written the one way.
func serveAddr(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	if relay.IsLink(addr) {
		if l, err := relay.ParseLink(addr); err == nil {
			return l.String()
		}
		return addr
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return net.JoinHostPort(strings.Trim(addr, "[]"), strconv.Itoa(remote.ServePort))
	}
	return addr
}

// windowAt is the window known at addr, a served window's address with
// its port: one connected to or being connected to, or one saved; ""
// for none.
func (a *app) windowAt(addr string) machines.ID {
	for _, id := range a.machines.IDs(func(m machines.Machine) bool { return m.Window != nil || m.Dialing != nil }) {
		if w := a.machines.Get(id).Window; w != nil && sameWindow(serveAddr(w.Addr), addr) {
			return id
		}
		if target, window, ok := a.machines.Quick(id); ok && window && sameWindow(serveAddr(target), addr) {
			return id
		}
		if h, ok := a.machines.Saved(id); ok && h.Window && sameWindow(h.ServeAddr(), addr) {
			return id
		}
	}
	if a.book != nil {
		for _, h := range a.book.Hosts() {
			if h.Window && sameWindow(h.ServeAddr(), addr) {
				return machines.ID(h.ID)
			}
		}
	}
	return ""
}

// sameWindow reports whether two windows' addresses reach the same
// window: the same relay and code, or the same machine and port.
func sameWindow(a, b string) bool {
	if relay.IsLink(a) || relay.IsLink(b) {
		la, errA := relay.ParseLink(a)
		lb, errB := relay.ParseLink(b)
		return errA == nil && errB == nil && la.Same(lb)
	}
	return links.SameTarget(a, b)
}

// connectWindow connects to a served window, and opens a terminal on
// it once it has.
func (a *app) connectWindow(in ConnectWindow) error {
	if in.Relay.ID != "" || strings.TrimSpace(in.Relay.URL) != "" {
		r, u, err := a.pickedRelay(in.Relay)
		if err != nil {
			return err
		}
		code, claim, err := relay.ParseCodeClaim(in.Code)
		if err != nil {
			return err
		}
		in.Addr, in.Via, in.ViaSet = relay.Link{Relay: u, Code: code, Claim: claim}.WithClaim(), in.Relay.Via, true
		in.Relay = RelayPick{ID: r.ID}
	}
	return a.reachWindow(in, false, nil)
}

// reachWindow connects to a served window, as connectThen does a
// server: then runs once it has, or could not, with why; with then nil,
// a terminal opens on it. quiet is for a file manager window, which says
// how it went itself: no pane of its log, no toast and no flash. Sign-in
// questions still come, the secrets answering them where they can.
func (a *app) reachWindow(in ConnectWindow, quiet bool, then func(error)) error {
	terminal := then == nil && !in.Only
	if in.win == 0 {
		in.win = a.askedIn()
	}
	// A one-time claim is used once, never kept with the address
	claim := ""
	if l, err := relay.ParseLink(strings.TrimSpace(in.Addr)); err == nil {
		claim = l.Claim
	}
	addr := serveAddr(in.Addr)
	if addr == "" {
		return errors.New("type the address of the kakel to connect to")
	}
	// A one-time link to a share in the form kakel wrote before links
	// opened at relay/s/ is the relay and code it is reached by, and the
	// link's secret to sign in with. Read for one release more.
	var secret *serve.LinkSecret
	share := ""
	if l, sh, s, ok := parseShareKeyLink(addr); ok {
		addr, share, secret = l.String(), sh, &s
	}
	// A window through a relay is reached by the relay and its code.
	var link *relay.Link
	var dialer relay.Dialer
	if relay.IsLink(addr) {
		l, err := relay.ParseLink(addr)
		if err != nil {
			return err
		}
		link = &l
	}
	// A kakel of the network goes by its device ID, through the
	// network relay, signed in to by roster.
	device, isKakel := machines.ID(addr).NetDevice()
	var netSignIn *remote.DeviceSignIn
	var netThrough func(context.Context) (net.Conn, error)
	if isKakel {
		var err error
		if netSignIn, netThrough, err = a.netReach(device); err != nil {
			return err
		}
		// Its LAN addresses first, with a head start on the relay.
		netSignIn.Direct = a.netDirects(device)
		if in.offHub {
			netThrough = func(context.Context) (net.Conn, error) { return nil, errNotAtHub }
		}
		in.ID, in.Via, in.ViaSet, in.KeyFile = machines.ID(addr), "", true, ""
	}
	name := in.ID
	if name == "" {
		// Typed: a window known at that address already is that one,
		// rather than a second connection under a second heading.
		name = a.windowAt(addr)
		// A saved one is dialled with its own key when none was typed,
		// as it is from the Machines menu.
		if h, saved := a.machines.Saved(name); saved && strings.TrimSpace(in.KeyFile) == "" {
			in.KeyFile = h.KeyFile()
		}
	}
	// A saved window goes the way it was saved to, unless asked
	// otherwise.
	if h, saved := a.machines.Saved(name); saved && !in.ViaSet {
		in.Via = machines.ID(h.Via)
	}
	if link != nil {
		dialer = a.relayDialer(in.Via, refusedFor(in))
	}
	if _, saved := a.machines.Saved(name); !isKakel && (name == "" || (!saved && !a.machines.IsQuick(name))) {
		// A quick one, or one again that was forgotten meanwhile, as
		// when its row was cleared before the reconnect was answered.
		if name == "" {
			name = a.machines.NewQuick(addr, true)
		} else {
			a.machines.KeepQuick(name, addr, true)
		}
	}
	switch {
	case a.machines.Get(name).Window != nil:
		return fmt.Errorf("already connected to %s", a.machines.Name(name))
	case a.machines.Get(name).Dialing != nil:
		// On its way already: that connection is the one asked for, and
		// whoever asked hears how it went. A quiet try that the user asks
		// for meanwhile is theirs, and says how it went.
		if d := a.dials[name]; d != nil && !quiet && !in.NoAsk && !d.byUser {
			d.quiet, d.inPlace, d.byUser = false, in.InPlace, true
			if !in.InPlace {
				d.logPane = a.watchDial(name)
			}
			if then == nil {
				then = func(error) {}
			}
		}
		if then != nil {
			a.machines.At(name).Waiters = append(a.machines.At(name).Waiters,
				a.orAsking(in.NoAsk, func() error { return a.reachWindow(in, quiet, then) }, then))
		}
		return nil
	}
	// Connected to again some other way: the question is answered.
	a.withdrawLost(name)
	if ms := a.mshares[name]; ms != nil && in.rejoin && secret == nil && ms.link != nil && ms.back == nil {
		// A one-time link lets in once, and no key was handed over to
		// come back with: this kakel's own keys would only be turned
		// away, which says less than this does.
		a.machineShareDialing(name)
		a.machineShareMissed(name, remote.ErrSeatGone)
		a.showWindows()
		return remote.ErrSeatGone
	}
	again := ConnectWindow{Addr: addr, KeyFile: in.KeyFile, Via: in.Via, Relay: in.Relay}
	if secret != nil {
		// A one-time link is to a share: it stands under Shared with you
		// from the start.
		a.keepMachineShare(name, share, again)
	}
	a.machineShareDialing(name)
	if stop := a.tellingLeft[name]; stop != nil {
		// Joined again: the host is not told this kakel left.
		stop()
		delete(a.tellingLeft, name)
	}
	// A share joined before is come back to by the seat this kakel has
	// there, and the key it handed over for that. A one-time link's seat
	// is the only way back to its share, so Join Again and Reconnect stop
	// there when it is gone. Any other connection to the same address,
	// as Connect for its remote access, goes on in as at first, and
	// stands as what the host says it is: a share ended long ago does
	// not stand in its way.
	var back *remote.BackSeat
	var backKey ssh.Signer
	// byLink is the one-time link the share was joined by, while it is
	// come back to by that link's seat.
	var byLink *serve.LinkSecret
	if ms := a.mshares[name]; ms != nil {
		backKey = ms.back
		if ms.back != nil && ms.share != "" && secret == nil {
			back = &remote.BackSeat{Share: ms.share, Key: ms.back, Only: ms.link != nil, Again: in.rejoin}
			byLink = ms.link
			if ms.link != nil {
				back.HostKey = ms.link.HostKeyCallback()
			}
		}
		if share == "" {
			share = ms.share
		}
	}
	if secret != nil {
		byLink = secret
	}
	dctx, cancel := context.WithCancel(a.ctx)
	if in.NoAsk {
		dctx = context.WithValue(dctx, noAsking{}, true)
	}
	dial := &windowDial{quiet: quiet, inPlace: in.InPlace, byUser: !quiet && !in.NoAsk}
	dctx = context.WithValue(dctx, dialAsking{}, dial)
	if a.dials == nil {
		a.dials = map[machines.ID]*windowDial{}
	}
	a.dials[name] = dial
	a.machines.At(name).Dialing = cancel
	acct := a.dialLog(name)
	shown := relay.Shown(addr)
	if isKakel {
		shown = a.machines.Name(name)
	}
	logLine(acct, "", "connecting to the kakel at "+shown)
	if !quiet && !in.InPlace {
		dial.logPane = a.watchDial(name)
	}
	began := time.Now()
	kept := &signIns{}
	called := oneLine(a.machines.Name(name))
	// What it is called as that is said, as on its card, and not where it is
	named := func() string { return a.machines.Name(name) }
	guest := a.guestName()
	peer := a.netPeer()
	forward := isKakel && a.netForwards(device)
	a.showStatus()
	go func() {
		r := remote.Reach{
			Addr: addr, KeyFile: strings.TrimSpace(in.KeyFile), Ring: a.ring, Ask: newAsker(a, name).keeping(kept),
			Known:  knownWindows,
			Saying: func(what string) { logLine(acct, "", what) },
			Wrong: func(what string) {
				logLine(acct, badly, what)
				log.Printf("connecting to the kakel %s: %s", called, oneLine(what))
			},
		}
		r.Link, r.Share, r.Back = secret, share, back
		r.Name, r.About = guest, GuestAbout()
		// The seat passed over, this kakel signs in by its own keys, not
		// the link's seat.
		var passedOver atomic.Bool
		// went is the way a kakel of the network was reached by: its LAN
		// address, or "" for the relay.
		var went atomic.Pointer[string]
		r.PassedOver = func() { passedOver.Store(true) }
		switch {
		case isKakel:
			sign := *netSignIn
			sign.Went = func(direct string) { went.Store(&direct) }
			r.Shown, r.Device, r.Through = shown, &sign, netThrough
		case link != nil:
			r.Addr, r.Shown = link.KnownAs(), link.Shown()
			r.Through = func(ctx context.Context) (net.Conn, error) { return relay.Join(ctx, *link, dialer) }
			// Through a relay by a code, which lets in any key: a user
			// with no SSH key, as most on Windows, signs in with kakel's
			// own, kept in kakel's private folder and never in ~/.ssh.
			// No key was named, as one named is the only one offered.
			if strings.TrimSpace(in.KeyFile) == "" {
				r.Own = ownKey
			}
			r.Claim = claim
		case in.Via != "":
			through := a.dialThrough(in.Via, refusedFor(in))
			r.Through = func(ctx context.Context) (net.Conn, error) { return through(ctx, "tcp", addr) }
		}
		win, err := remote.ReachWindow(dctx, r)
		// Which share of the other kakel's this is, "" for its remote
		// access, or a kakel too old to say. One reached by a one-time
		// link is a share whatever it says: the one the link named.
		sharedAs := ""
		var askErr, keepErr error
		// Given up on while asking: the connection goes, and asking
		// stops with it.
		stop := func() bool { return true }
		if err == nil {
			// Its own name for it: win is nil once the connection is given
			// up, and what runs beside this may look only after that.
			w := win
			stop = context.AfterFunc(dctx, func() { _ = w.Close() })
			// Two kakels of one network meeting say which roster each
			// holds, and the newer goes over. Only a kakel whose host key
			// the roster pinned hears it: any other server may say it is
			// in this network, and is told nothing.
			if isKakel {
				go func() {
					if _, _, err := w.MeetNetwork(peer); err != nil {
						log.Printf("network: meeting the kakel %s: %v", called, err)
					}
				}()
				if forward {
					a.netCarryAgent(win, called, func(what string) { logLine(acct, "", what) })
				}
			}
			sharedAs, askErr = win.Share()
			sharedAs = shareSaid(sharedAs, askErr, share, secret != nil)
		}
		if passedOver.Load() {
			byLink = nil
		}
		if err == nil && sharedAs != "" {
			// A key of this kakel's own, handed to the host to come back
			// to the seat with, by Join Again or a lost connection made
			// again: a link lets in once, and a code may ask again.
			if backKey == nil {
				backKey, keepErr = newBackKey()
			}
			if keepErr == nil {
				keepErr = win.Keep(backKey)
			}
			if keepErr != nil {
				backKey = nil
			}
		}
		if err == nil && (!stop() || dctx.Err() != nil) {
			_ = win.Close()
			win, err = nil, context.Canceled
		}
		a.events <- func() {
			if err == nil && dctx.Err() != nil {
				// Given up on as it came in, before this ran
				late := win
				go func() { _ = late.Close() }()
				win, err = nil, context.Canceled
			}
			a.machines.At(name).Dialing = nil
			if a.dials[name] == dial {
				delete(a.dials, name)
			}
			logPane := dial.logPane
			cancel()
			a.showStatus()
			// Whoever asked for it again waits on this one.
			waiting := a.machines.Get(name).Waiters
			a.machines.At(name).Waiters = nil
			dialLog := ""
			defer func() {
				for _, w := range waiting {
					w(err)
				}
				if d := a.dials[name]; d != nil && d.logPane == "" {
					d.logPane = dialLog
				}
				if then != nil {
					then(err)
				}
			}()
			if err != nil {
				a.machineShareMissed(name, err)
				logLine(acct, badly, "could not connect: "+err.Error())
				if errors.Is(err, context.Canceled) && logPane != "" {
					// Given up on purpose: its log goes with it. A
					// failure leaves the log up, saying why.
					a.closePane(logPane)
				}
				switch {
				case dial.quiet || errors.Is(err, errDeclined) || errors.Is(err, context.Canceled):
				case in.NoAsk && errors.Is(err, errNoAsking):
					// Whoever asked for it meanwhile has it tried again, with what it has to ask, its log still up
					dialLog = logPane
				case dial.inPlace:
					a.post(Notice{Kind: NoticeFailed, Title: "Couldn't connect to the kakel at " + named(), Body: err.Error(),
						Action: "Show Log", On: ShowMachine{Machine: name, Row: MachineRowLog}})
					a.problem()
				default:
					a.failed("Couldn't connect to the kakel at "+named(), err.Error())
					a.problem()
				}
				return
			}
			logLine(acct, well, "connected in "+time.Since(began).Round(10*time.Millisecond).String())
			if d := went.Load(); isKakel && d != nil {
				a.netWent(name, *d)
				if *d != "" {
					logLine(acct, well, "directly, on the LAN at "+*d)
				} else {
					logLine(acct, well, "through the relay")
				}
			}
			if said := sayVersionOf("The kakel at "+named(), win.Other()); said != "" {
				logLine(acct, badly, said)
				a.post(Notice{Title: "Another version of kakel", Body: said})
			}
			if called := oneLine(a.machines.Name(name)); called == shown {
				log.Printf("connected to the kakel %s", called)
			} else {
				log.Printf("connected to the kakel %s at %s", called, shown)
			}
			if link != nil && a.settings != nil {
				// The relay picked, by its id; or else the one on the
				// list with the URL, or a new one. Connecting keeps its
				// own Through with it and changes no other: not the
				// relay's own, and not remote access's or links'.
				r, ok := a.settings.RelayByID(in.Relay.ID)
				var err error
				if !ok || r.URL != link.Relay.String() {
					r, err = a.settings.KeepRelay(link.Relay.String(), string(in.Via))
				}
				if err == nil {
					err = a.settings.PutConnectRelay(r.ID, string(in.Via))
				}
				a.keep("the relay connected through", err)
				a.showServing()
			}
			a.keepSignIns(kept)
			if !dial.quiet {
				a.done()
			}
			if askErr != nil && (sharedAs != "" || a.mshares[name] != nil) {
				log.Printf("the kakel %s did not say which share this is: %v", called, askErr)
			}
			if keepErr != nil {
				log.Printf("couldn't hand the kakel %s a key to come back to its share with: %v", called, keepErr)
			}
			// at is where it is kept: in Machines, joined as the user's own for the first time
			at := name
			if a.remembers(name, sharedAs, askErr) {
				if id, err := a.rememberOwn(name, addr, in); err != nil {
					a.failed("Couldn't save "+called+" in Machines", err.Error())
				} else {
					at = id
				}
			}
			a.holdWindow(at, addr, in.KeyFile, in.Via, win)
			if sharedAs != "" {
				// A share of the other kakel's: the pane the host is in
				// opens, not a new shell, or what was open here shows
				// again.
				a.machineShareIn(at, sharedAs, again, terminal || in.rejoin, in.win, backKey, byLink)
				terminal = false
			} else if a.mshares[at] != nil {
				// No share after all: remote access, a machine.
				a.dropMachineShare(a.mshares[at])
			}
			// Its tabs open as they are there, and a new shell only where it has none
			a.dialed(logPane, at, false, in.win)
			delete(a.startReconnect, at)
			if terminal {
				a.openOwnTabs(at, in.win, nil)
			}
			a.openAutoTunnels(at)
		}
	}()
	return nil
}

// shareSaid is which share of the other kakel's a connection is, from
// what it said, said, or why it could not say, askErr: "" for its
// remote access. known is the share it was reached for, "" for none,
// and byLink says a one-time link reached it. A share it is, unless the
// host answers plainly that it is not: a link's, whatever the host
// says, or one joined before whose host could not say this time.
func shareSaid(said string, askErr error, known string, byLink bool) string {
	if said == "" && (byLink || askErr != nil && !errors.Is(askErr, serve.ErrNotAShare)) {
		return known
	}
	return said
}

// errNotAtHub is why a kakel of the network isn't asked for at a hub that
// knows it isn't there.
var errNotAtHub = errors.New("it isn't at the hub now")

// knownWindows is the file of windows' host keys.
func knownWindows() (string, error) {
	dir, err := serve.Dir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(dir, KnownWindowsFile), nil
}

// holdWindow keeps a window connected to, following what it has open
// and noticing when it goes.
func (a *app) holdWindow(name machines.ID, addr, keyFile string, via machines.ID, win *serve.Window) {
	letGo := make(chan struct{})
	w := &machines.Window{Serve: win, Addr: addr, KeyFile: keyFile, Via: via, Bound: map[string]string{}, Gone: letGo}
	a.machines.At(name).Window = w
	a.machines.At(name).Dropped = false
	a.showWindows()
	if a.machines.IsKakel(name) {
		// Its card says the way it is reached now.
		a.showNetwork()
	}
	// Its panes here that waited for it show the same panes again
	a.rejoined(name)
	a.keptBack(name)
	a.filesBack(name)
	gone := make(chan struct{})
	go func() {
		why := win.Wait()
		close(gone)
		a.events <- func() {
			a.windowGone(name, w, why)
			close(letGo)
		}
	}()
	// Asked for an answer as the computer wakes: a connection that went while it slept is made again at once
	go a.pingOnWake(name, w, gone)
	// Its windows here show what it says as it says it
	go func() {
		for {
			select {
			case <-gone:
				return
			case <-a.ctx.Done():
				return
			case <-win.Changed():
			}
			a.events <- func() {
				if a.machines.Get(name).Window == w {
					a.showWindows()
					a.mirrorsHeard(name)
				}
			}
		}
	}()
	// What it has open changes as its user works; it is looked at
	// twice a second.
	go func() {
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-gone:
				return
			case <-a.ctx.Done():
				return
			case <-t.C:
			}
			a.events <- func() {
				if a.machines.Get(name).Window != w {
					a.quiet = true
					return
				}
				changed := !slices.Equal(w.Seen, win.Opens()) ||
					!maps.EqualFunc(w.Folders, win.Folders(), slices.Equal) || !slices.Equal(w.Reaches, win.Machines())
				if since, ok := a.kept.missing[name]; ok && time.Since(since) >= broughtBackWait {
					// A window there has been gone long enough to forget
					changed = true
				}
				if changed {
					// Read first: a share's first pane, Follow and a
					// layout's panes go by the list as it is now.
					a.showWindows()
				}
				if !a.machineShareMoved(name, w) && !changed {
					a.quiet = true
				}
			}
		}
	}()
}

// windowGone lets go of a window whose connection has ended. Its panes
// end with it, and say so.
func (a *app) windowGone(name machines.ID, w *machines.Window, why error) {
	if a.machines.Get(name).Window != w {
		return
	}
	a.machines.At(name).Window = nil
	a.machineShareGone(name, w)
	if a.machines.IsKakel(name) {
		// It was there until now, also where no hub saw it
		if device, ok := name.NetDevice(); ok && a.net.m != nil {
			if a.net.seen == nil {
				a.net.seen = map[string]time.Time{}
			}
			a.net.seen[device] = time.Now()
			a.netSaveSeen()
		}
		a.showNetwork()
	}
	// The servers reached through it go with it: let go of with it
	// when it was let go of, and dropped with it when it dropped.
	if w.Leaving {
		a.machines.Each(func(_ machines.ID, m *machines.Machine) {
			if m.Conn != nil && m.Behind == name {
				m.LetGo = true
			}
		})
	}
	if err := a.tunnelsDiedOn(name, w.Leaving); err != nil {
		a.failed("Trouble closing the tunnels through "+a.machines.Name(name), err.Error())
	}
	for key, fm := range a.fmFiles {
		if key.Of(name) {
			fm.way = ConnectWindow{Addr: w.Addr, KeyFile: w.KeyFile, ID: name, Via: w.Via, ViaSet: true, rejoin: a.mshares[name] != nil}
		}
	}
	a.machines.Each(func(key machines.ID, m *machines.Machine) {
		if m.Files != nil && key.Of(name) {
			_ = m.Files.Close()
			m.Files = nil
			a.forgetFar(key)
			a.fmGone(key)
		}
	})
	if w.Leaving || w.Serve.Heard() {
		// However it ended, the drops before it were not in a row with the next.
		delete(a.unheard, name)
	}
	said := "Its panes here have ended."
	switch going := w.Serve.Going(); {
	case goingSaid(going) != "":
		said = goingSaid(going) + " " + said
	case going == "":
		if w.Leaving {
			break
		}
		a.machines.At(name).Dropped = true
		logLine(a.machines.Get(name).Log, "", "connection lost")
		if why != nil {
			log.Printf("lost the connection to the kakel %s: %s", oneLine(a.machines.Name(name)), oneLine(serve.Plain(why.Error())))
		} else {
			log.Printf("lost the connection to the kakel %s", oneLine(a.machines.Name(name)))
		}
		if a.comesBack(name, w) {
			if a.droppedUnheard(name, w) {
				a.showWindows()
				return
			}
			// The user's own: made again by itself, with nothing asked
			log.Printf("connecting to the kakel %s again", oneLine(a.machines.Name(name)))
			a.reconnectOwn(name, w)
			a.keptDropped(name, false)
			a.showWindows()
			return
		}
		// The connection went, rather than the window saying so on
		// purpose: offered to reach again, the connection alone, with
		// what it has open listed once it answers.
		text := a.machines.Name(name)
		if why != nil && !serve.Ended(why) {
			text += "\n\n" + lostWords(why)
		}
		a.problem()
		a.tunnelsNotBack(name)
		again := ConnectWindow{Addr: w.Addr, KeyFile: w.KeyFile, ID: name, Via: w.Via, ViaSet: true}
		ctx, cancel := context.WithCancel(a.ctx)
		a.withdrawLost(name)
		a.machines.At(name).Lost = cancel
		a.askThen(ctx, Ask{Title: "Connection lost", Icon: "unplug", Text: text, Yes: "Reconnect", No: "Close"}, func(ans AskAnswered) {
			if ctx.Err() != nil {
				// Withdrawn while the answer was on its way.
				return
			}
			a.machines.At(name).Lost = nil
			cancel()
			if !ans.Yes {
				return
			}
			again.Only = true
			// A share's panes show again.
			again.rejoin = a.mshares[name] != nil
			if err := a.reachWindow(again, false, nil); err != nil {
				a.failed("Couldn't reconnect to "+a.machines.Name(name), err.Error())
				a.problem()
			}
		})
		a.keptDropped(name, true)
		a.showWindows()
		return
	}
	a.keptDropped(name, true)
	a.tunnelsNotBack(name)
	// Panes still waiting to show their panes there again end with it
	a.giveUpRejoin(name)
	logLine(a.machines.Get(name).Log, "", "disconnected")
	device, _ := name.NetDevice()
	a.onceNamed([]string{device}, func() { a.notify("Disconnected from the kakel at "+a.machines.Name(name), said, "") })
	a.showWindows()
}

// disconnectFar asks window to close its connection to the machine it
// reaches by key. What is open on it, there and here, ends with it.
func (a *app) disconnectFar(window machines.ID, key string) error {
	w := a.machines.Get(window).Window
	if w == nil {
		return fmt.Errorf("kakel is not connected to %s any more", a.machines.Name(window))
	}
	far := machines.FarID(window, key)
	called := a.machines.Name(far)
	go func() {
		err := w.Serve.DisconnectOn(key)
		a.events <- func() {
			if err != nil {
				a.failed("Couldn't disconnect "+called, err.Error())
				return
			}
			a.worked("Disconnected "+called, "", "")
		}
	}()
	return nil
}

// withdrawLost takes back the question offering to reconnect to
// machine, if there is one.
func (a *app) withdrawLost(machine machines.ID) {
	if cancel := a.machines.Get(machine).Lost; cancel != nil {
		cancel()
		a.machines.At(machine).Lost = nil
	}
}

// disconnectWindow lets go of a window.
func (a *app) disconnectWindow(name machines.ID) error {
	w := a.machines.Get(name).Window
	ok := w != nil
	if !ok {
		return nil
	}
	// Let go of on purpose: nothing to offer to reconnect.
	w.Leaving = true
	// The servers reached through it are let go of with it. Said now:
	// each can see its connection end before the window's own end is
	// heard of, and would be taken as dropped.
	a.machines.Each(func(_ machines.ID, m *machines.Machine) {
		if m.Conn != nil && m.Behind == name {
			m.LetGo = true
		}
	})
	err := w.Serve.Close()
	if serve.Ended(err) {
		err = nil
	}
	return err
}

// showWindows publishes the windows connected to.
func (a *app) showWindows() {
	var out []RemoteWindow
	for _, name := range a.machines.Windows() {
		w := a.machines.Get(name).Window
		w.Seen, w.Folders, w.Reaches = w.Serve.Opens(), w.Serve.Folders(), w.Serve.Machines()
		for _, o := range w.Seen {
			if o.Key() != "" {
				a.machines.NameFar(name, o.Key(), o.Host)
			}
		}
		rw := RemoteWindow{Name: name, Addr: w.Addr, Folders: w.Folders, Windows: a.serverWindows(name, w)}
		a.windowsHeard(name, w, rw.Windows)
		for _, m := range w.Reaches {
			a.machines.NameFar(name, m.Key, m.Name)
			rw.Machines = append(rw.Machines, m.Key)
		}
		for _, o := range w.Seen {
			if !o.HasScreen() {
				continue
			}
			if pane, ok := w.Bound[o.ID]; ok && a.has(pane) {
				a.setTitle(pane, o.Label)
				continue
			}
			rw.Open = append(rw.Open, o)
		}
		out = append(out, rw)
	}
	a.st.Windows = out
}

// watchesWindow reports whether pane id watches something a window
// connected to has open.
func (a *app) watchesWindow(id string) bool {
	for _, name := range a.machines.Windows() {
		for _, pane := range a.machines.Get(name).Window.Bound {
			if pane == id {
				return true
			}
		}
	}
	return false
}

// openThrough opens something new on window, a kakel window connected
// to, in a pane here: a terminal on the machine it reaches by key, ""
// for its own, or cmd there when cmd has a command. The window opens it
// in a pane of its own, which this one watches. then hears the pane,
// or why there is none.
func (a *app) openThrough(window machines.ID, key string, cmd command, id, title string, at Placement, then func(string, error)) error {
	return a.openThroughHow(window, key, cmd, id, title, at, throughHow{}, then)
}

// throughHow is how openThroughHow asks a window for something.
type throughHow struct {
	// in asks as a layout's pane does, with serve.Window.OpenIn: a
	// terminal on the window's own machine starts in cmd.dir too, and
	// what the window cannot open is a failure saying why rather than a
	// pane saying it. A folder not there is said, with instead, the
	// sentence saying where it opens instead, and it opens there.
	in      bool
	instead string
	// still, when set, says whether the pane is still wanted once it has
	// opened: one no longer wanted is closed, there too, and then hears
	// nothing.
	still func() bool
	// landed, when set, hears pane id here, once it is open and the
	// window has said what it calls it, which can come before or after.
	landed func(id string)
}

// afterNamed runs opened on the program's goroutine once namedWait has passed.
func (a *app) afterNamed(opened func()) {
	go func() {
		select {
		case <-time.After(namedWait):
		case <-a.ctx.Done():
			return
		}
		select {
		case a.events <- opened:
		case <-a.ctx.Done():
		}
	}()
}

// waitOpening has the window here that pane id is in, where it shows a window of another kakel, wait for a terminal
// asked for there, which it is not to show twice. The func ends the wait, however often it is called.
func (a *app) waitOpening(id string) func() {
	w := a.ownerOf(id)
	if w == nil || w.mirror == nil {
		return func() {}
	}
	m := w.mirror
	m.opening++
	return func() {
		if m == nil {
			return
		}
		m.opening--
		if w.mirror == m {
			a.syncMirror(w)
		}
		m = nil
	}
}

// openThroughHow is openThrough, asking as how says.
func (a *app) openThroughHow(window machines.ID, key string, cmd command, id, title string, at Placement, how throughHow, then func(string, error)) error {
	at = a.asked(at)
	w := a.machines.Get(window).Window
	if w == nil {
		delete(a.commands, id)
		return fmt.Errorf("kakel is not connected to %s any more", a.machines.Name(window))
	}
	on := window
	if key != "" {
		on = machines.FarID(window, key)
	}
	// In a window here showing one of its windows, it opens in that window there
	var mw *ownWin
	var mm *mirror
	besideFar, inWindow := "", 0
	if mw = a.mirrorAt(at); mw != nil && (mw.mirror.machine != window || key != "" || len(cmd.argv) > 0 || how.in) {
		mw = nil
	}
	if mw != nil {
		if err := a.mirrorFound(mw.mirror); err != nil {
			delete(a.commands, id)
			return err
		}
		mm, inWindow = mw.mirror, mw.mirror.window
		besideFar = a.besideThere(mw, at)
		mm.opening++
	}
	// opened ends the wait of the window here for the terminal it asked for there, once it is named
	opened := func() {
		if mm == nil {
			return
		}
		mm.opening--
		if mw.mirror == mm {
			a.syncMirror(mw)
		}
		mm = nil
	}
	a.starting++
	// What the window calls it, and whether the pane is here yet: both
	// read and written on the program's goroutine only. The name can
	// come before the pane is added, as the session is handed back once
	// the window takes the channel, so it waits for the pane then; bound
	// to a pane not yet here, it was lost, and starting the pane again
	// opened another shell there in place of the one it had.
	var far serve.Attached
	added := false
	go func() {
		// What the window calls it arrives on a goroutine of the
		// connection's, and is written down on the program's.
		named := func(n serve.Attached) {
			go func() {
				a.events <- func() {
					if !added {
						far = n
						return
					}
					a.bindFar(w, n.ID, id)
					a.noteFarPane(window, w, id, n)
					delete(a.naming, id)
					if how.landed != nil {
						how.landed(id)
					}
					opened()
				}
			}()
		}
		var sess session.Session
		var err error
		// What became of the folder: not there, or not restored by a
		// window that cannot start a terminal in one.
		noFolder, older := false, false
		dir := cmd.dir
		if how.in {
			sess, err = w.Serve.OpenIn(key, joinLine(cmd.argv), dir, screen.Cols, screen.Rows, named)
			if errors.Is(err, serve.ErrNoFolder) {
				noFolder, dir = true, ""
				sess, err = w.Serve.OpenIn(key, joinLine(cmd.argv), dir, screen.Cols, screen.Rows, named)
			}
			if errors.Is(err, serve.ErrCannotOpenIn) {
				// A window of a build before it could: opened as it
				// opens anything, a terminal with no folder.
				older, err = dir != "" && len(cmd.argv) == 0, nil
			}
		}
		if mw != nil {
			sess, err = w.Serve.OpenInWindow(inWindow, besideFar, screen.Cols, screen.Rows, named)
			if errors.Is(err, serve.ErrCannotOpenInWindow) {
				// An older kakel there: opened as any terminal is, and then arranged
				sess, err = nil, nil
			}
		}
		switch {
		case sess != nil || err != nil:
		case key == "" && len(cmd.argv) == 0:
			// A terminal on its own machine, as every build can open.
			sess, err = w.Serve.Open(screen.Cols, screen.Rows, named)
		default:
			sess, err = w.Serve.OpenOn(key, joinLine(cmd.argv), dir, screen.Cols, screen.Rows, named)
		}
		a.events <- func() {
			a.starting--
			wanted := how.still == nil || how.still()
			if err != nil || far.ID != "" || !wanted {
				defer opened()
			} else if mm != nil {
				// Named a moment after, or never: the window here waits no longer than namedWait
				a.afterNamed(opened)
			}
			if !wanted {
				delete(a.commands, id)
				if err == nil {
					a.closeThere(window, sess)
				}
				return
			}
			switch {
			case noFolder:
				a.failed("Folder not found", cmd.dir+"\n\n"+how.instead)
			case older:
				a.failed("Couldn't restore the folder", cmd.dir+"\n\n"+a.machines.Name(window)+" runs an older kakel. "+how.instead)
			}
			if c, ok := a.commands[id]; ok && noFolder {
				// Run where it ran, as a command here whose folder has
				// gone is: kept so, it would be said again at each open.
				c.dir = ""
				a.commands[id] = c
			}
			if err != nil {
				delete(a.commands, id)
				what := "Couldn't open a shell on "
				if len(cmd.argv) > 0 {
					what = "Couldn't run " + joinLine(cmd.argv) + " on "
				}
				if !at.unsaid {
					a.failed(what+a.machines.Name(on), err.Error())
					a.stayIfEmpty()
				}
				then("", err)
				return
			}
			if how.landed != nil {
				// What a layout writes of it waits for what the window
				// calls it, which can come a moment after the pane.
				a.naming[id] = window
			}
			add := a.addPane
			if at.quiet {
				add = a.addPaneQuietly
			}
			add(a.paneOn(on, Pane{ID: id, Title: title, Command: len(cmd.argv) > 0}), screen.Open(sess, a.palette, a.windowHooks(id, window, on, key)), at)
			added = true
			a.bindFar(w, far.ID, id)
			a.showWindows()
			if far.ID != "" {
				delete(a.naming, id)
				a.noteFarPane(window, w, id, far)
				if how.landed != nil {
					how.landed(id)
				}
			}
			then(id, nil)
		}
	}()
	return nil
}

// namedWait is how long a window showing one there waits for the terminal it asked for there to be named.
const namedWait = 5 * time.Second

// closeThere closes sess, which window opened in a pane of its own for a
// pane here no longer wanted, and asks the window to close that pane:
// closing the session alone leaves it open there. A window of an older
// build cannot, and its pane stays, which is written in the Window Log;
// so is a window that does not answer within closeThereWait, which is
// not waited for longer.
func (a *app) closeThere(window machines.ID, sess session.Session) {
	called := a.machines.Name(window)
	go func() {
		defer func() { _ = sess.Close() }()
		c, ok := sess.(interface{ CloseThere() error })
		if !ok {
			return
		}
		done := make(chan error, 1)
		go func() { done <- c.CloseThere() }()
		t := time.NewTimer(closeThereWait)
		defer t.Stop()
		var err error
		select {
		case err = <-done:
		case <-t.C:
			err = errors.New("it did not answer")
		}
		if err != nil {
			log.Printf("couldn't close the pane %s opened for a pane closed here: %v", called, err)
		}
	}()
}

// closeThereWait is the longest closeThere waits for the window to say
// it closed what it opened.
const closeThereWait = 10 * time.Second

// attachWindow works in something a window has open, in a pane here,
// or goes to the pane already showing it.
func (a *app) attachWindow(in AttachWindow) error {
	return a.attachWindowAt(in.Window, in.ID, a.asked(Placement{}), false, nil)
}

// giveUp stops a connection being made to machine, and reports
// whether there was one.
func (a *app) giveUp(machine machines.ID) bool {
	cancel := a.machines.Get(machine).Dialing
	ok := cancel != nil
	if ok {
		if d := a.dials[machine]; d != nil {
			d.givenUp = true
		}
		cancel()
		logLine(a.account(machine), "", "given up")
	}
	return ok
}

// Disconnect closes the connection to a server or a window. Its panes
// end, and say so, and can be started again once it is connected
// again.
type Disconnect struct{ Machine machines.ID }

// disconnect closes the connection to machine.
func (a *app) disconnect(machine machines.ID) error {
	if window, key, far := machine.Far(); far {
		return a.disconnectFar(window, key)
	}
	// Disconnected on purpose, a connection made again by itself stops trying, nor is made as kakel next starts
	delete(a.startReconnect, machine)
	if ask := a.kakelAsked[machine]; ask != nil {
		a.askedDone(ask)
	}
	r := a.rejoins[machine]
	rejoining := r != nil
	if rejoining && r.start {
		// Not connected to yet in this run, it has nothing here to clear
		a.machines.At(machine).Dropped = false
	}
	a.giveUpRejoin(machine)
	if a.giveUp(machine) {
		return nil
	}
	if a.machines.Get(machine).Window != nil {
		return a.disconnectWindow(machine)
	}
	if rejoining {
		return nil
	}
	conn := a.machines.Get(machine).Conn
	if conn == nil {
		// Gone already, as when a Disconnect asked about first is said yes
		// to after the connection dropped: nothing is left to close, and
		// nothing to say.
		return nil
	}
	// Let go of on purpose: its row goes with it, and those of the
	// servers reached through it.
	a.machines.At(machine).LetGo = true
	a.machines.LetGoOfRiders(conn)
	return conn.Close()
}

// refusedFor is what reaching the window in asks of the server it goes
// through: nothing, when in asks nothing.
func refusedFor(in ConnectWindow) *throughRefused {
	if in.NoAsk {
		return &throughRefused{noAsk: true}
	}
	return nil
}

// ownKey is kakel's own key, the one it signs in with where any key
// will do and the user has none: made the first time, and the same key
// after, so a host that remembers it lets it in again.
func ownKey() (ssh.Signer, error) {
	path, err := serve.OwnKeyPath()
	if err != nil {
		return nil, err
	}
	return serve.OwnKey(path)
}

// newBackKey is a key of this kakel's own, kept in memory, to come back
// to a seat in a share with.
func newBackKey() (ssh.Signer, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("make a key to come back with: %w", err)
	}
	return ssh.NewSignerFromKey(priv)
}
