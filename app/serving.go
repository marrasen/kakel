package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/newfile"
	"github.com/marrasen/kakel/internal/winattrs"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/meter"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/session"
	"github.com/marrasen/kakel/settings"
	shellfind "github.com/marrasen/kakel/shells"
	uiterm "github.com/marrasen/kakel/ui/term"
)

// Remote access, as the user knows it: serving, in the code. Another
// kakel, on a machine whose key is in this one's authorized keys,
// connects over SSH and can watch and type in every pane here, open
// shells here, read and write the files of this machine and of the
// servers this kakel is connected to, and hold tunnels through it. It
// goes on with no window open. Older comments call a kakel a window:
// the window served is this whole kakel, and the window connected is
// another one.

// Serving is remote access, as the window shows it.
type Serving struct {
	// On says remote access is on, at Addr, by the host key with
	// Fingerprint.
	On          bool
	Addr        string
	Fingerprint string
	// Clients are the kakels connected, by the name their key has in
	// the authorized keys, and where they came from, and Tunnels the
	// tunnels they hold through this window.
	Clients []ServedClient
	Tunnels []ServedTunnel
	// Port and Anywhere are what serving starts with: the port asked
	// for last, and whether it listened on every network. AtStart is
	// what kakel does as it starts, when remote access was on as it
	// last closed: settings.ServeAsk, ServeAlways or ServeNever.
	Port     int
	Anywhere bool
	AtStart  string
	// Relay is how serving goes through a relay: RelayOn says it does,
	// NoPort that it listens on no port of its own, RelayURL is the
	// relay with its secret, RelayHost the relay without it, and Code
	// what a window connecting gives there. Link is the URL and the
	// code together, for a window connecting to paste.
	RelayOn  bool
	NoPort   bool
	RelayURL string
	// RelayID is the relay remote access goes through, by its id on the
	// relay list, and Relays the list, to pick from.
	RelayID string
	Relays  []RelayChoice
	// RelayVia is the saved server remote access reaches its relay
	// through, empty for this machine. Each use of a relay keeps its
	// own Through.
	RelayVia  machines.ID
	RelayHost string
	Code      string
	Link      string
	// Relayed says the window is served through the relay now; Reached
	// that the relay has it, and RelayTrouble why not when it has not.
	Relayed      bool
	Reached      bool
	RelayTrouble string
	// ConnectRelay is the relay last connected to a window through, by
	// its id on the relay list, to offer again.
	ConnectRelay string
	// ConnectVia is the saved server that relay was reached through,
	// empty for this machine.
	ConnectVia machines.ID
	// Host is this machine's name, for the ssh commands the window
	// explains.
	Host string
	// TunnelsConnect lets plain ssh's tunnels connect this window to
	// saved servers on the way, and go through kakel windows.
	TunnelsConnect bool
	// Proxy is the HTTP proxy relays are reached through, as set: empty
	// for the system's, relay.NoProxy for none.
	Proxy string
	// Allowed are the keys that may connect, by name, from the file at
	// AllowedAt, Keys the same keys with their fingerprints, and
	// Problem what stops that file being read.
	Allowed   []string
	Keys      []serve.AllowedKey
	AllowedAt string
	Problem   string
	// Here are the public keys on this machine that may not connect
	// yet, to pick one to add.
	Here []LocalKey
	// Edits counts the changes asked to the keys that may connect,
	// which worked or did not, for the window that asked to hear how it
	// went.
	Edits uint64
	// Tries counts the times serving was asked to start, which worked
	// or did not, for the window that asked to hear how it went.
	Tries uint64
}

// RelayChoice is a relay on the relay list, as a dialog offers it: by
// its machine, not its secret. Via is the Through offered when it is
// picked for a use that has no Through of its own for it.
type RelayChoice struct {
	ID string
	// Host is the relay's machine, empty for a relay kept from an older
	// kakel whose URL cannot be read.
	Host    string
	Via     machines.ID
	Default bool
	// URL is the relay with its secret, never shown: it tells a link
	// pasted for a relay on the list from one for a new relay.
	URL string
}

// RelayPick is a relay picked in a dialog: one on the list by ID, or a
// new one pasted as URL, which goes on the list. Via is the saved server
// it is reached through for the dialog's use, empty for this machine:
// it changes that use's Through only.
type RelayPick struct {
	ID, URL string
	Via     machines.ID
}

// LocalKey is a public key on this machine: its name, its comment or
// file's, and the .pub file it is in.
type LocalKey struct{ Name, Path string }

// ServedClient is a kakel connected to this one, by its ID here.
//
// As is the machine a plain ssh client's tunnels go out from, by the
// user name it logged in as; empty for another kakel.
type ServedClient struct{ ID, Name, From, As string }

// ServedTunnel is a tunnel a window connected to this one holds through
// it: whose, Client from From, what it forwards, and the machine here
// its streams go out from, by name.
type ServedTunnel struct{ ClientID, Client, From, Label, On string }

// DisconnectClient hangs up on one window this one is served to, by
// its ID in Serving.Clients, or by its name and where it came from.
type DisconnectClient struct{ ID, Name, From string }

// Intents for serving.
type (
	// StartServing turns remote access on, on Port, on this machine only
	// or on every network.
	StartServing struct {
		Port     string
		Anywhere bool
		// NoPort listens on no port, and Relay serves through the relay
		// picked as well, or instead.
		NoPort bool
		Relay  bool
		Pick   RelayPick
	}
	// NewRelayCode gives the window a new code on the relay; the old one
	// lets nobody else in.
	NewRelayCode struct{}
	// CopyRelayLink copies the relay's URL and the code, for a window
	// connecting to paste.
	CopyRelayLink struct{}
	// SetTunnelsConnect sets whether plain ssh's tunnels may connect
	// this window to saved servers, and go through kakel windows.
	SetTunnelsConnect struct{ On bool }
	// SetRelayProxy sets the HTTP proxy relays are reached through: a
	// URL, relay.NoProxy, or empty for the system's.
	SetRelayProxy struct{ Proxy string }
	// StopServing turns it off, hanging up on every kakel connected.
	StopServing struct{}
	// DisconnectClients hangs up on the windows connected.
	DisconnectClients struct{}
	// AllowKey lets the key written as Text connect, as pasted, or the
	// key in the .pub file at Path.
	AllowKey struct{ Text, Path string }
	// DisallowKey takes the key with Fingerprint off the keys that may
	// connect, and hangs up on the windows it let in.
	DisallowKey struct{ Fingerprint string }
	// SetServeAtStart sets what kakel does as it starts when remote
	// access was on as it last closed: settings.ServeAsk, ServeAlways or
	// ServeNever.
	SetServeAtStart struct{ When string }
	// SetServeDefaults sets the port serving starts on, and whether it
	// listens on every network, for the next time it starts.
	SetServeDefaults struct {
		Port     int
		Anywhere bool
	}
)

// serving is the program's side.
type serving struct {
	server *serve.Server
	// leaving are the panes another kakel took out of their window, on their way to a window of their own.
	leaving map[string]bool
	// relay is the window's place on the relay, while it is served
	// through one, and reached and trouble how that is going.
	relay *relay.Listener
	relayWoe
	// code and token are the ones kept in RelayCodeFile, once read.
	code, token string
	// claim is the one-time claim the next startServing arms, "" for none.
	claim string
	// unasked are the saved machines a plain ssh tunnel could not
	// connect to without asking, and when.
	unasked map[machines.ID]time.Time
	clients []*serve.Client
	// ids name the clients to the pane, kept while they are in, so a
	// row's id stays its own as others come and go; next numbers them.
	ids  map[*serve.Client]string
	next int
	// carried are the tunnels each client holds through this window, as
	// it last said.
	carried map[*serve.Client][]serve.TunnelNote
	// shareFor says which share a client that has just signed in is held
	// to, and false for none: it reaches everything, as remote access
	// does. Nil holds nobody, which is how it is until shares come.
	shareFor func(c *serve.Client) (shareScope, bool)
	// scoped are the clients held to a share, and its scope, kept
	// current with every change by keepScopes.
	scoped map[*serve.Client]shareScope
	// filesLogs write to the Window Log what each scoped client did in
	// the folders of its share. Under mu.
	filesLogs map[*serve.Client]*filesLog
	// snap is what this window has open, read by the server's
	// goroutines.
	mu   sync.Mutex
	snap serve.Snapshot
	// sized are the sizes serve gave panes and the program has not
	// applied yet, by pane, 0 by 0 to give one back. Under mu.
	sized map[string][2]int
	// links is the place the Everything share's one-time links open at,
	// while remote access has them, and view what they were last told
	// it shows.
	links sharePlace
	view  *serve.ShareView
	// paths overrides where the host key and the authorized keys are,
	// for a test.
	hostKey, allowed string
	// older serves as a kakel from before a pane could be asked for in a
	// folder, or closed by the window that asked for it, or one it opened
	// be told from another run's, for a test of how a window connected
	// to it does without.
	older bool
}

// servePaths are the host key's file and the authorized keys'.
func (a *app) servePaths() (hostKey, allowed string, err error) {
	if a.serving.hostKey != "" {
		return a.serving.hostKey, a.serving.allowed, nil
	}
	if hostKey, err = serve.HostKeyPath(); err != nil {
		return "", "", err
	}
	allowed, err = serve.AuthorizedKeysPath()
	return hostKey, allowed, err
}

// servingAllowed is who may connect, and where that is written.
func (a *app) servingAllowed() (allowed *serve.Allowed, at string, err error) {
	_, at, err = a.servePaths()
	if err != nil {
		return nil, "", err
	}
	allowed, err = serve.LoadAllowed(at)
	if err != nil {
		return nil, at, err
	}
	return allowed, at, nil
}

// pubKeyLimit is the largest .pub file read as a key.
const pubKeyLimit = 16 << 10

// localKeys are the public keys on this machine that allowed does not
// let connect: those in ~/.ssh, and beside the saved keys.
func (a *app) localKeys(allowed *serve.Allowed) []LocalKey {
	var paths []string
	if home, err := os.UserHomeDir(); err == nil {
		found, _ := filepath.Glob(filepath.Join(home, ".ssh", "*.pub"))
		paths = append(paths, found...)
	}
	if a.settings != nil {
		for _, k := range a.settings.Keys() {
			paths = append(paths, k+".pub")
		}
	}
	var out []LocalKey
	seen := map[string]bool{}
	for _, p := range paths {
		p = filepath.Clean(p)
		if seen[p] {
			continue
		}
		seen[p] = true
		raw, err := readSmall(p, pubKeyLimit)
		if err != nil {
			continue
		}
		key, comment, err := serve.ParseKey(string(raw))
		if err != nil {
			continue
		}
		if _, ok := allowed.Who(key); ok {
			continue
		}
		name := comment
		if name == "" {
			name = filepath.Base(p)
		}
		out = append(out, LocalKey{Name: name, Path: p})
	}
	return out
}

// readSmall reads the file at path, refusing one larger than limit.
func readSmall(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("%s is too large to be a public key", path)
	}
	return raw, nil
}

// allowKey lets a key connect: one pasted, or one in a .pub file.
func (a *app) allowKey(in AllowKey) error {
	a.st.Serving.Edits++
	defer a.showServing()
	_, at, err := a.servePaths()
	if err != nil {
		return err
	}
	text := in.Text
	if in.Path != "" {
		raw, err := readSmall(in.Path, pubKeyLimit)
		if err != nil {
			return err
		}
		text = string(raw)
	}
	name, err := serve.Allow(at, text)
	if err != nil {
		return err
	}
	a.applyAllowed()
	a.worked(name+" may connect", "Their kakel can use this whole kakel as you while "+settings.EverythingShare+" is on.", "")
	return nil
}

// disallowKey takes a key off the keys that may connect, and hangs up
// on the windows it let in.
func (a *app) disallowKey(in DisallowKey) error {
	a.st.Serving.Edits++
	defer a.showServing()
	_, at, err := a.servePaths()
	if err != nil {
		return err
	}
	name, err := serve.Disallow(at, in.Fingerprint)
	if err != nil {
		return err
	}
	gone := a.applyAllowed()
	body := ""
	if gone > 0 {
		body = "It was disconnected."
	}
	a.worked(name+" may no longer connect", body, "")
	return nil
}

// applyAllowed has the server, while the window is served, take the
// keys that may connect as the file says now; it hangs up on the windows
// a key no longer there let in. It returns how many.
func (a *app) applyAllowed() int {
	srv := a.serving.server
	if srv == nil {
		return 0
	}
	allowed, _, err := a.servingLetIn()
	if err != nil {
		// Unreadable as just written: nobody may connect, and everyone
		// connected is hung up on, until the dialog's reason is fixed.
		allowed = &serve.Allowed{}
	}
	a.netBorrowers()
	return len(srv.SetAllowed(allowed))
}

// startServing serves the window.
func (a *app) startServing(in StartServing) error {
	// The one-time claim is armed once, by this start alone
	claim := a.serving.claim
	a.serving.claim = ""
	if a.serving.server != nil {
		return fmt.Errorf("%s is already on, at %s", settings.EverythingShare, a.servedWhere())
	}
	// In a network, its kakels reach this one through the network
	// relay: no other way in is needed.
	if in.NoPort && !in.Relay && !a.netServes() {
		return errors.New("choose a port, a relay, or both")
	}
	port := 0
	if !in.NoPort {
		n, err := strconv.Atoi(strings.TrimSpace(in.Port))
		if err != nil || n < 0 || n > 65535 {
			return fmt.Errorf("%q is not a port number", strings.TrimSpace(in.Port))
		}
		port = n
	}
	var relayURL relay.URL
	var relayID string
	via := in.Pick.Via
	if in.Relay {
		r, u, err := a.pickedRelay(in.Pick)
		if err != nil {
			return err
		}
		relayURL, relayID = u, r.ID
	}
	keyAt, allowedAt, err := a.servePaths()
	if err != nil {
		return err
	}
	hostKey, err := serve.HostKey(keyAt)
	if err != nil {
		return err
	}
	allowed, err := serve.LoadAllowed(allowedAt)
	if err != nil {
		return err
	}
	// The kakels of the network are let in by the roster: none to add
	// first.
	allowed = allowed.Plus(a.netAllowed())
	// Served to the network alone, it waits for the first of them: the roster
	// lets each in as it joins.
	toNet := in.NoPort && !in.Relay
	if allowed.Len() == 0 && claim == "" && !toNet {
		return fmt.Errorf("no key may connect yet. Put the public key of the machine you will connect from in %s", allowedAt)
	}
	host := "127.0.0.1"
	if in.Anywhere {
		host = ""
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	if in.NoPort {
		addr = ""
	}
	post := func(f func()) { a.events <- f }
	var lns []net.Listener
	var rl *relay.Listener
	if in.Relay {
		code, token, err := a.keptRelay()
		if err != nil {
			return err
		}
		rl, err = relay.Listen(relay.HostConfig{Relay: relayURL, Code: code, Token: token, Dialer: a.relayDialer(via, &throughRefused{}),
			OnState: func(code string, err error) { post(func() { a.relayState(rl, code, err) }) }})
		if err != nil {
			return err
		}
		lns = append(lns, rl)
	}
	cfg := a.serveConfig()
	cfg.Addr, cfg.Listeners, cfg.Allowed, cfg.HostKey = addr, lns, allowed, hostKey
	// The network's way in comes after, by netServe.
	cfg.Later = a.netServes()
	if claim != "" {
		cfg.Claim, cfg.Claimed, cfg.ClaimWasted = claim, a.claimedBy(allowedAt), a.claimWasted
	}
	// Only those who come by the Everything share's links are asked.
	cfg.Ask = a.askAboutGuest
	// The phones' browsers, by the door of their own (netpage.go). An
	// unknown browser is refused as unpaired, unless the last step of Add a
	// phone pairs it now (netphonepair.go).
	page := a.pageGate()
	cfg.Phones, cfg.OnPhoneRefused, cfg.PhonePairs = page, page.refused, &a.net.pairs
	cfg.OnJoin = func(c *serve.Client) {
		if c.Phone.ID != "" {
			page.joined(c)
		}
		post(func() { a.clientCame(c) })
	}
	cfg.OnGone = func(c *serve.Client, why error) {
		if c.Phone.ID != "" {
			page.gone(c)
		}
		post(func() { a.clientWent(c, why) })
	}
	cfg.OnStopped = func(err error) {
		post(func() {
			a.serving.server, a.serving.clients, a.serving.carried, a.serving.scoped, a.serving.ids = nil, nil, nil, nil, nil
			a.serving.relay, a.serving.links, a.serving.view = nil, sharePlace{}, nil
			a.net.way = nil
			a.net.phones.setOn(false, settings.EverythingName+" stopped")
			a.pageUnserve(false)
			a.netPortsShut(true)
			a.netLANGone()
			// Keys lent go on being lent, by the network alone.
			a.netLendServe(a.net.lend.borrowers.Load().Len() > 0)
			a.failed("Couldn't keep "+settings.EverythingShare+" on", err.Error())
			a.problem()
			a.showServing()
			if a.opts.serve.on {
				a.stopWith = fmt.Errorf("kakel -serve: %s stopped: %w", settings.EverythingName, err)
			}
		})
	}
	// Written to the window log, which this reaches from any goroutine.
	cfg.OnError = func(err error) { log.Printf("%s: %v", settings.EverythingName, err) }
	srv, err := serve.Listen(cfg)
	if err != nil {
		if rl != nil {
			_ = rl.Close()
		}
		return err
	}
	a.serving.server, a.serving.relay = srv, rl
	a.serving.relayWoe = relayWoe{}
	a.netServe()
	log.Printf("%s is shared, at %s", settings.EverythingName, a.servedWhere())
	if a.settings != nil {
		reach := settings.ReachHere
		if in.Anywhere {
			reach = settings.ReachAnywhere
		}
		a.keep("how "+settings.EverythingName+" is reached", a.settings.EditShare(settings.EverythingID, func(sh *settings.Share) {
			if !in.NoPort {
				sh.Where.Port, sh.Where.Reach = &port, reach
			}
			sh.Where.OnPort, sh.Where.OnRelay = !in.NoPort, in.Relay
			if relayID != "" {
				sh.Where.Relay, sh.Where.RelayVia = relayID, string(via)
			}
			sh.On = true
		}))
	}
	if err := a.applyEverythingLinks(); err != nil {
		a.failed("Couldn't make "+settings.EverythingShare+" take links", err.Error())
		if a.opts.serve.on {
			a.stopWith = fmt.Errorf("kakel -serve: make %s take links: %w", settings.EverythingShare, err)
		}
	}
	a.tellServed()
	a.netTellServed()
	a.showServing()
	return nil
}

// serveConfig is what serving this kakel is the same in, for remote
// access and the shares alike: what is open here, and what a client may
// do with it.
func (a *app) serveConfig() serve.Config {
	post := func(f func()) { a.events <- f }
	openIn, closeOpened := a.openInFor, a.closeOpenedFor
	if a.serving.older {
		openIn, closeOpened = nil, nil
	}
	return serve.Config{
		Net:         a.netPeer(),
		Opens:       a.opens,
		ScopeFor:    a.scopeFor,
		Attach:      a.attachFor,
		Watch:       a.watchFor,
		Open:        a.openFor,
		OpenOn:      a.openOnFor,
		OpenIn:      openIn,
		CloseOpened: closeOpened,
		// Only remote access lets a kakel in to the whole of this one, which serve checks
		OpenInWindow: a.openInWindowFor,
		// Each open knows the kakel it is for, so a shell it starts
		// reaches that kakel's SSH agent first (#356). What a phone opens
		// goes in that phone's own window here.
		ForClient: func(c *serve.Client) serve.Opens {
			from, phone := c.Key(), c.Phone
			return serve.Opens{
				Open: func(cols, rows int) (session.Session, serve.Attached, error) {
					return a.openFrom(from, phone, cols, rows)
				},
				OpenOn: func(host, command, dir string, cols, rows int) (session.Session, serve.Attached, error) {
					return a.openOnHow(from, phone, host, command, dir, false, cols, rows)
				},
				OpenIn: func(host, command, dir string, cols, rows int) (session.Session, serve.Attached, error) {
					return a.openInFrom(from, phone, host, command, dir, cols, rows)
				},
				OpenInWindow: func(window int, beside string, cols, rows int) (session.Session, serve.Attached, error) {
					return a.openInWindowFrom(from, window, beside, cols, rows)
				},
			}
		},
		Arrange:      a.arrangeFor,
		RenameWindow: a.renameWindowFor,
		EndPane:      a.endPaneFor,
		Dial:         a.dialFor,
		DialAs:       a.dialAs,
		Port:         a.portFor,
		AgentShares:  a.agentShares,
		Lend:         a.lendFor,
		Carry:        a.carryFor,
		Log:          a.logFor,
		Disconnect:   a.disconnectFor,
		StartAgain:   a.startAgainFor,
		SizeByFor:    a.sizeByFor,
		SizePane:     a.sizeServed,
		Files:        a.serveFiles,
		OnFiles:      a.clientFiles,
		Image:        func(png []byte) error { return takeImage(png) },
		Screens:      a.screensFor,
		Tunnels: func(c *serve.Client, notes []serve.TunnelNote) {
			post(func() { a.clientsTunnels(c, notes) })
		},
		// Where a guest is, and what it shows, rings the panes: told
		// on the next publish, which any event brings.
		OnSaid: func(c *serve.Client) {
			if c.Phone.ID != "" {
				// In sight or out of it: the PIN's 15 minutes run out of it.
				a.pageGate().said(c)
			}
			post(func() {})
		},
		OnLetIn: func(c *serve.Client, asked bool) {
			post(func() {
				// Let in, the share keeps the name they saw.
				a.freezeShareName(c.Share())
				if !asked {
					a.inUnasked(c)
					return
				}
				// In now, by the name they gave: the share's page and the
				// window's sidebar say so.
				a.showServing()
			})
		},
	}
}

// inUnasked says somebody came into a share without the user being
// asked, once they said who they are: by a one-time link, into a share
// whose Ask me each time is off. Nothing else tells the user, so this
// does, and the Window Log keeps it.
func (a *app) inUnasked(c *serve.Client) {
	who := visitorName(c)
	if c.Share() == settings.EverythingID {
		log.Printf("%s is in, by a one-time link, from %s, unasked", who, c.Addr)
		a.notify(who+" is in, by a one-time link", "From "+c.Addr+". They can use this whole computer as you.", "")
	} else {
		log.Printf("%s joined %s, from %s, unasked", who, a.shareName(c.Share()), c.Addr)
		a.notify(who+" joined "+a.shareName(c.Share()), "From "+c.Addr+".", "")
	}
	a.showServing()
}

// stopServing stops serving, and says not to offer it again next time.
func (a *app) stopServing() error {
	srv := a.serving.server
	if srv == nil {
		return nil
	}
	a.serving.server, a.serving.clients, a.serving.carried, a.serving.scoped, a.serving.ids = nil, nil, nil, nil, nil
	// The place for its links closes with the server; the relay keeps
	// its id for the next time.
	a.serving.relay, a.serving.links, a.serving.view = nil, sharePlace{}, nil
	a.net.way = nil
	a.net.phones.setOn(false, settings.EverythingName+" is off")
	a.pageUnserve(false)
	a.netPortsShut(true)
	a.netAgentStop()
	a.netLANGone()
	a.net.door.Close()
	// Keys lent go on being lent, by the network alone.
	a.netLendServe(a.net.lend.borrowers.Load().Len() > 0)
	log.Printf("%s is no longer shared", settings.EverythingName)
	if a.settings != nil {
		a.keep("that "+settings.EverythingName+" is off", a.settings.PutServeOn(false))
	}
	a.showServing()
	return srv.Close()
}

// disconnectClients hangs up on every window connected, and ends every
// seat in a share for good, those of callers away too, so none of them
// comes back by itself.
func (a *app) disconnectClients() error {
	if a.serving.server != nil {
		return a.serving.server.KickAll()
	}
	var errs []error
	for _, c := range a.serving.clients {
		if err := c.Close(); err != nil && !serve.Ended(err) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// disconnectClient hangs up on one window this one is served to, and
// ends its seat in a share for good, if it has one.
func (a *app) disconnectClient(in DisconnectClient) error {
	found := false
	for _, c := range a.serving.clients {
		if in.ID != "" && a.serving.ids[c] != in.ID || in.ID == "" && (a.clientListed(c) != in.Name || a.clientFrom(c) != in.From && c.Addr != in.From) {
			continue
		}
		found = true
		// Kicked rather than only hung up on: a share's client would
		// otherwise come back to its seat as soon as it was gone.
		if a.serving.server != nil {
			if err := a.serving.server.Kick(c); err != nil {
				return err
			}
			continue
		}
		if err := c.Close(); err != nil && !serve.Ended(err) {
			return err
		}
	}
	if found {
		return nil
	}
	// Gone before the button was pressed: said, rather than a button
	// that did nothing. One that came back is named, as its row reads
	// the same.
	for _, c := range a.serving.clients {
		if a.clientListed(c) == in.Name {
			return fmt.Errorf("%s had already gone and has connected again since, from %s, so nothing was disconnected. Disconnect it again to hang up on the one connected now", in.Name, a.clientFrom(c))
		}
	}
	return fmt.Errorf("%s had already gone, so there was nothing to disconnect", in.Name)
}

func (a *app) clientCame(c *serve.Client) {
	if c.OffersOnly() {
		// A kakel of the network that offers the agents here its agent
		// shares, and reaches nothing: kept up for as long as both run, and
		// made again whenever it drops.
		log.Printf("%s connected from %s, to offer agent shares, and nothing else", a.clientCalled(c), a.clientFrom(c))
		return
	}
	// A kakel of the network connected already, opening a connection of
	// its own for its files, is no news.
	again := c.Share() == "" && slices.ContainsFunc(a.serving.clients, func(o *serve.Client) bool {
		return o.Share() == "" && o.Key() != nil && c.Key() != nil && string(o.Key().Marshal()) == string(c.Key().Marshal()) &&
			netKey(a.netAllowed(), c.Key())
	})
	a.serving.clients = append(a.serving.clients, c)
	if a.serving.ids == nil {
		a.serving.ids = map[*serve.Client]string{}
	}
	a.serving.next++
	a.serving.ids[c] = "r" + strconv.Itoa(a.serving.next)
	if !a.serving.older {
		a.tellServedView()
	}
	what := "It can use every pane, open shells, read and write files, and make tunnels, as you."
	if sc := c.Scope(); sc != nil {
		what = "It can watch the panes shared with it."
		if sc.Type {
			what = "It can type in the panes shared with it."
		}
	}
	if c.Borrows() {
		// A server kakel come to borrow a key lent: the question, if
		// one is asked, is the news.
		log.Printf("%s connected from %s, to borrow the SSH keys this kakel lends, and nothing else", a.clientCalled(c), a.clientFrom(c))
		a.showServing()
		return
	}
	if c.Waiting() {
		// By a link, and asked about: not in yet.
		a.showServing()
		return
	}
	if c.Phone.ID != "" {
		// A phone's browser comes in each time its page comes into sight:
		// shown among those connected, and said in the Window Log, a few
		// times a minute at most, and with no notice each time.
		pageSay(c.Phone.ID, "in", "network: %s is in, through the hub at %s; it can use this whole computer, as you",
			a.clientListed(c), hubWhere(a.net.m, c.PhoneHub()))
		a.showServing()
		return
	}
	// A guest of a share, as one let in by a link coming back to their
	// seat, goes by the name they gave, not their key's.
	who := func() string {
		if c.Share() != "" {
			return visitorName(c)
		}
		return a.clientListed(c)
	}
	if again {
		log.Printf("%s opened another connection, for its files", who())
	} else {
		a.onceNamed([]string{a.clientKakel(c)}, func() {
			if said := sayVersionOf(who(), c.Other()); said != "" {
				what += " " + said
			}
			title, body := who()+" connected", "From "+a.clientFrom(c)+". "+what
			if !slices.Contains(a.serving.clients, c) {
				// It was here all the same, and giving no name must not hide that
				body += " It has disconnected again."
			}
			a.notify(title, body, "")
		})
	}
	a.showServing()
}

// clientsTunnels notes the tunnels client c holds through this window,
// to show whose streams it carries.
func (a *app) clientsTunnels(c *serve.Client, notes []serve.TunnelNote) {
	if !slices.Contains(a.serving.clients, c) {
		return
	}
	if a.serving.carried == nil {
		a.serving.carried = map[*serve.Client][]serve.TunnelNote{}
	}
	// What a client says is shown here: kept to so many rows, each one
	// line of plain words.
	if len(notes) > mostCarried {
		notes = notes[:mostCarried]
	}
	clean := make([]serve.TunnelNote, 0, len(notes))
	for _, n := range notes {
		clean = append(clean, serve.TunnelNote{Host: oneLine(n.Host), Label: oneLine(n.Label)})
	}
	a.serving.carried[c] = clean
	a.showServing()
}

// mostCarried is how many tunnels of one client are shown.
const mostCarried = 50

// oneLine is what a client said, as one line of plain words, cut short.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(serve.Plain(s)), " ")
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120]) + "…"
	}
	return s
}

func (a *app) clientWent(c *serve.Client, why error) {
	if c.OffersOnly() {
		log.Printf("%s no longer offers agent shares", a.clientCalled(c))
		return
	}
	a.serving.clients = slices.DeleteFunc(a.serving.clients, func(have *serve.Client) bool { return have == c })
	delete(a.serving.ids, c)
	delete(a.serving.carried, c)
	delete(a.serving.scoped, c)
	a.serving.mu.Lock()
	fl := a.serving.filesLogs[c]
	delete(a.serving.filesLogs, c)
	a.serving.mu.Unlock()
	if fl != nil {
		fl.end()
	}
	if c.Phone.ID != "" {
		// A phone that sleeps loses its connection: no problem of this
		// computer's.
		if why != nil && !serve.Ended(why) {
			pageSay(c.Phone.ID, "out", "network: %s's connection ended: %v", a.clientListed(c), why)
		} else {
			pageSay(c.Phone.ID, "out", "network: %s left", a.clientListed(c))
		}
		a.showServing()
		return
	}
	if why != nil && !serve.Ended(why) {
		a.onceNamed([]string{a.clientKakel(c)}, func() { a.failed("Connection to "+a.clientCalled(c)+" lost", why.Error()) })
		a.problem()
	} else {
		log.Printf("%s disconnected", a.clientCalled(c))
	}
	a.showServing()
}

// showServing publishes the serving.
func (a *app) showServing() {
	// The count of tries goes on, for the windows waiting on theirs.
	s := Serving{Port: remote.ServePort, Tries: a.st.Serving.Tries}
	if a.settings != nil {
		if port, ok := a.settings.ServePort(); ok {
			s.Port = port
		}
		if reach, ok := a.settings.ServeReach(); ok {
			s.Anywhere = reach == settings.ReachAnywhere
		}
		s.AtStart = a.settings.ServeAtStart()
	}
	s.Edits = a.st.Serving.Edits
	allowed, at, err := a.servingAllowed()
	s.AllowedAt = at
	if err != nil {
		s.Problem = err.Error()
		if s.Problem != a.st.Serving.Problem {
			log.Printf("Couldn't read the keys allowed to connect: %s", s.Problem)
		}
	} else {
		s.Allowed, s.Keys = allowed.Names(), allowed.Keys()
		s.Here = a.localKeys(allowed)
	}
	if a.settings != nil {
		w := a.settings.Everything().Where
		s.RelayOn, s.NoPort, s.RelayID = w.OnRelay, !w.OnPort, w.Relay
		if r, ok := a.settings.RelayByID(w.Relay); ok {
			s.RelayURL, s.RelayVia = r.URL, machines.ID(w.RelayVia)
		}
		if r, ok := a.settings.ConnectRelay(); ok {
			s.ConnectRelay, s.ConnectVia = r.ID, machines.ID(a.settings.ConnectVia())
		}
		s.Relays = relayChoices(a.settings.Relays())
		s.Proxy = a.settings.Proxy()
		s.TunnelsConnect = a.settings.TunnelsConnect()
	}
	if host, err := os.Hostname(); err == nil {
		s.Host = host
	}
	if code, _, err := a.relayKept(); err == nil {
		s.Code = code
	}
	if rl := a.serving.relay; rl != nil {
		s.RelayURL, s.Code = rl.Relay().String(), rl.Code()
		s.Relayed, s.Reached, s.RelayTrouble = true, a.serving.reached, a.serving.trouble
	}
	if u, err := relay.ParseURL(s.RelayURL); err == nil {
		s.RelayHost = u.Host()
		if s.Code != "" {
			s.Link = relay.Link{Relay: u, Code: s.Code}.String()
		}
	}
	if srv := a.serving.server; srv != nil {
		s.On, s.Addr, s.Fingerprint = true, srv.Addr(), serve.Fingerprint(srv.HostKey())
		for _, c := range a.serving.clients {
			sc := ServedClient{ID: a.serving.ids[c], Name: a.clientListed(c), From: a.clientFrom(c)}
			if c.User != serve.WindowUser {
				sc.As = c.User
			}
			s.Clients = append(s.Clients, sc)
			for _, n := range a.serving.carried[c] {
				on := "this computer"
				if n.Host != "" {
					on = n.Host
					if id, ok := a.machines.Find(n.Host); ok {
						on = a.machines.Name(id)
					}
				}
				s.Tunnels = append(s.Tunnels, ServedTunnel{ClientID: sc.ID, Client: sc.Name, From: sc.From, Label: n.Label, On: on})
			}
		}
	}
	a.st.Serving = s
	a.showSharing()
	if a.st.Network.In && a.st.Network.Serving != s.On || a.st.Network.Steps != nil && a.st.Network.Steps.Everything != s.On {
		// The ports this kakel offers are reached only while it serves, and the
		// step Share says whether it does.
		a.showNetwork()
	}
}

// ownNetName is what this computer is called in the user's network, as a
// phone's page shows it, and "" outside one. A client held to a share's
// panes is never told it (serve.Scope).
func (a *app) ownNetName() string {
	if a.net.m == nil {
		return ""
	}
	return strings.TrimSpace(a.net.m.Told().DeviceName)
}

// tellServed tells the windows connected what this one has open, when
// that has changed. It runs after every change the program publishes.
func (a *app) tellServed() {
	if a.serving.server == nil && a.shares.server == nil {
		return
	}
	snap := serve.Snapshot{Window: a.ownNetName()}
	if !a.serving.older {
		snap.Run = a.runToken
	}
	for _, p := range a.st.Panes {
		kind := servedKind(p.Kind)
		if kind == "" {
			continue
		}
		// By its name, which the other window shows, and asks for back.
		host := ""
		if p.Machine != "" {
			host = a.machines.Name(p.Machine)
		}
		// Its ID for a saved machine; a quick one goes by its address,
		// which lasts where its ID does not.
		hostID := ""
		if _, saved := a.machines.Saved(p.Machine); saved {
			hostID = string(p.Machine)
		}
		o := serve.Open{ID: p.ID, Host: host, HostID: hostID, Kind: kind, Label: p.Title, State: meter.Opened.String(), Ended: p.Ended,
			Shell: !a.serving.older && p.Kind == KindTerminal && !p.Command && !p.MaybeCommand}
		if t := a.terminal(p.ID); t != nil {
			size := t.Size()
			o.Cols, o.Rows = size.Cols, size.Rows
		}
		if !a.serving.older {
			// Its phone's page finds it by this, and its label
			o.Phone = a.phoneOfPane(p.ID)
		}
		snap.Open = append(snap.Open, o)
	}
	// The folders saved for each server connected to, which a client
	// offers under its heading, by the ID the Opens name it by.
	for _, id := range a.machines.Connected() {
		// By the key the Opens name it by: its ID when saved, its
		// name when not.
		key := a.machines.Name(id)
		if _, saved := a.machines.Saved(id); saved {
			key = string(id)
		}
		snap.Machines = append(snap.Machines, serve.Machine{Key: key, Name: a.machines.Name(id)})
		if h, ok := a.machines.Saved(id); ok {
			if folders := a.favouritesOn(id); len(folders) > 0 {
				if snap.Folders == nil {
					snap.Folders = map[string][]string{}
				}
				snap.Folders[h.ID] = folders
			}
		}
	}
	a.serving.mu.Lock()
	same := a.serving.snap.Run == snap.Run && a.serving.snap.Window == snap.Window && slices.Equal(a.serving.snap.Open, snap.Open) && slices.Equal(a.serving.snap.Machines, snap.Machines) &&
		maps.EqualFunc(a.serving.snap.Folders, snap.Folders, slices.Equal)
	a.serving.snap = snap
	a.serving.mu.Unlock()
	// Before the list goes out, so a pane that came into a shared window
	// is in the list its client is sent. A pane moved between windows
	// changes no list, so this runs whether the list changed or not.
	a.keepScopes()
	if !same {
		for _, srv := range []*serve.Server{a.serving.server, a.shares.server} {
			if srv != nil {
				srv.Publish(snap)
			}
		}
	}
	if !a.serving.older {
		a.tellServedView()
	}
}

// servedKind is what a pane is called to another window, in gridterm's
// words, and "" for one that is not offered: the jobs and the secrets
// belong to this window.
func servedKind(kind string) string {
	switch kind {
	case KindTerminal:
		return serve.OpenTerminal
	case KindFileManager:
		return "Files"
	case KindReader:
		return "Reader"
	case KindTunnel, KindLog:
		return "Log"
	}
	return ""
}

// opens is what this window has open, for the server's goroutines.
func (a *app) opens() serve.Snapshot {
	a.serving.mu.Lock()
	defer a.serving.mu.Unlock()
	return a.serving.snap
}

// attachFor gives a connected window a pane that is open here, both
// windows drawing it at the size the watcher asks for.
func (a *app) attachFor(want serve.Attached, cols, rows int) (session.Session, error) {
	return onApp(a, func() (session.Session, error) {
		t := a.terminal(want.ID)
		if t == nil {
			return nil, notOpenHere(want.ID)
		}
		return a.watchPane(t, cols, rows, true)
	})
}

// watchFor is attachFor for a client that may only watch: the pane
// keeps following this window's layout.
func (a *app) watchFor(want serve.Attached, cols, rows int) (session.Session, error) {
	return onApp(a, func() (session.Session, error) {
		t := a.terminal(want.ID)
		if t == nil {
			return nil, notOpenHere(want.ID)
		}
		return a.watchPane(t, cols, rows, false)
	})
}

// openFor opens a shell here for a connected window, in a pane of its
// own that this window shows too.
func (a *app) openFor(cols, rows int) (session.Session, serve.Attached, error) {
	return a.openFrom(nil, serve.Phone{}, cols, rows)
}

// openFrom is openFor for the kakel signed in with from, nil for none
// known, or for phone: then in that phone's own window.
func (a *app) openFrom(from ssh.PublicKey, phone serve.Phone, cols, rows int) (session.Session, serve.Attached, error) {
	type opened struct {
		sess session.Session
		id   string
	}
	got, err := onApp(a, func() (opened, error) {
		defer a.openingFor(from)()
		var id string
		if err := a.openThen("", a.phonePlace(phone), func(pane string, _ error) { id = pane }); err != nil {
			return opened{}, err
		}
		a.noteOpenedFor(id, from)
		sess, err := a.watchPane(a.terminal(id), cols, rows, true)
		return opened{sess, id}, err
	})
	if err != nil {
		return nil, serve.Attached{}, err
	}
	return got.sess, serve.Attached{ID: got.id, Kind: serve.OpenTerminal}, nil
}

// openOnFor opens a terminal, or command in dir when there is one, on
// a machine this window reaches, for a connected window, in a pane of
// its own here that the other window watches. host is the machine as
// this window's list names it, "" for this machine.
func (a *app) openOnFor(host, command, dir string, cols, rows int) (session.Session, serve.Attached, error) {
	return a.openOnHow(nil, serve.Phone{}, host, command, dir, false, cols, rows)
}

// openInFor is openOnFor as a layout in a connected window asks for a
// pane: a terminal on this machine starts in dir too, and a folder on
// this machine that is not there is serve.ErrNoFolder, for that window
// to say so and ask again without it. dir is as the pane's shell said
// it there, which a shell here may have said in its own way, as
// PowerShell's C:/Users/me, Git Bash's /c/Users/me or a WSL shell's
// /home/me: it is read as the shell new terminals start here would say
// it, which is the shell that will start in it. It is looked for on this
// goroutine, the server's, as a share that has gone would hold up the
// program. A terminal on a machine this window reaches starts where
// that machine starts it: whether it can start elsewhere is not known
// here.
func (a *app) openInFor(host, command, dir string, cols, rows int) (session.Session, serve.Attached, error) {
	return a.openInFrom(nil, serve.Phone{}, host, command, dir, cols, rows)
}

// openInFrom is openInFor for the kakel signed in with from, nil for
// none known, or for phone.
func (a *app) openInFrom(from ssh.PublicKey, phone serve.Phone, host, command, dir string, cols, rows int) (session.Session, serve.Attached, error) {
	if dir != "" && host == "" {
		here, err := onApp(a, func() (string, error) { return a.newShellPath(dir, pathSep == `\`), nil })
		if err != nil {
			return nil, serve.Attached{}, err
		}
		dir = folderHere(here)
		if dir == "" {
			return nil, serve.Attached{}, serve.ErrNoFolder
		}
	}
	return a.openOnHow(from, phone, host, command, dir, true, cols, rows)
}

// newShellPath is folder dir, as a shell said it, as this computer names
// it, read as the shell new terminals start would say it: on Windows
// that system says, a WSL shell's /home/me is the distribution's share,
// and Git Bash's /c/Users/me is C:\Users\me.
func (a *app) newShellPath(dir string, windows bool) string {
	sh, _ := shellfind.Running(a.found, a.localShell())
	return localPathOf(sh, dir, windows)
}

// closeOpenedFor closes pane what.ID, which this window opened for a
// connected window that no longer wants it: one closed here, or never
// opened for another window, is left as it is.
func (a *app) closeOpenedFor(what serve.Attached) error {
	_, err := onApp(a, func() (struct{}, error) {
		if !a.openedFor[what.ID] {
			return struct{}{}, fmt.Errorf("%q was not opened for another kakel", what.ID)
		}
		if i := slices.IndexFunc(a.st.Panes, func(p Pane) bool { return p.ID == what.ID }); i >= 0 {
			log.Printf("the kakel that opened %s no longer wants it", a.paneForLog(a.st.Panes[i]))
			a.closePane(what.ID)
		}
		return struct{}{}, nil
	})
	return err
}

// openOnHow is openOnFor, and with in, openInFor, its folder found,
// for the kakel signed in with from, nil for none known, or for phone.
func (a *app) openOnHow(from ssh.PublicKey, phone serve.Phone, host, command, dir string, in bool, cols, rows int) (session.Session, serve.Attached, error) {
	type result struct {
		id  string
		err error
	}
	done := make(chan result, 1)
	// Noted as opened for the other kakel as it is placed, on the program's goroutine, before anything settles
	// where it goes: one opened while no window shows here stays off this screen (#577)
	then := func(id string, err error) {
		if err == nil && id != "" {
			a.noteOpenedFor(id, from)
		}
		done <- result{id, err}
	}
	_, err := onApp(a, func() (struct{}, error) {
		defer a.openingFor(from)()
		machine, err := a.servedMachine(host)
		if err != nil {
			return struct{}{}, err
		}
		at := a.phonePlace(phone)
		if command == "" && in && dir != "" && machine == machines.Local {
			// The shell new terminals start, in dir, as a layout's
			// terminal here starts.
			a.next++
			return struct{}{}, a.startLocalIn("p"+strconv.Itoa(a.next), a.slotArgv(settings.SavedPane{}, dir), dir, at, then)
		}
		if command == "" {
			return struct{}{}, a.openThen(machine, at, then)
		}
		return struct{}{}, a.runCommandThen(RunCommand{Machine: machine, Line: command, Dir: dir, phone: at.phone}, then)
	})
	if err != nil {
		return nil, serve.Attached{}, err
	}
	var got result
	select {
	case got = <-done:
	case <-a.ctx.Done():
		return nil, serve.Attached{}, a.ctx.Err()
	}
	if got.err != nil {
		if phone.ID != "" {
			// Said on the phone, which nothing here shows
			log.Printf("couldn't open a terminal for the phone %s: %v", oneLine(phone.Name), got.err)
		}
		return nil, serve.Attached{}, got.err
	}
	sess, err := onApp(a, func() (session.Session, error) {
		t := a.terminal(got.id)
		if t == nil {
			return nil, errors.New("it closed here before it could be shown")
		}
		a.noteOpenedFor(got.id, from)
		return a.watchPane(t, cols, rows, true)
	})
	if err != nil {
		return nil, serve.Attached{}, err
	}
	return sess, serve.Attached{ID: got.id, Host: host, Kind: serve.OpenTerminal}, nil
}

// dialFor opens a stream to addr from a machine this window reaches,
// for a tunnel a connected window holds: from this machine for host "",
// or over the connection to a server connected here.
func (a *app) dialFor(ctx context.Context, host, addr string) (net.Conn, error) {
	if rec, ok := strings.CutPrefix(host, shownDialPrefix); ok {
		// A machine this kakel shows its network: the address it saved,
		// whatever the asker names.
		return a.dialShown(ctx, rec)
	}
	conn, err := onApp(a, func() (*remote.Conn, error) {
		machine, err := a.servedMachine(host)
		if err != nil || machine == machines.Local {
			return nil, err
		}
		return a.machines.Get(machine).Conn, nil
	})
	switch {
	case err != nil:
		return nil, err
	case conn == nil:
		var d net.Dialer
		return d.DialContext(ctx, "tcp", addr)
	}
	return conn.Dial(ctx, addr)
}

// logFor gives a connected window the connection log this window keeps
// for host, a machine it has connected to, to read. Its own window log
// is its own, and a kakel window beyond this one keeps its own logs.
func (a *app) logFor(host string) (session.Session, error) {
	return onApp(a, func() (session.Session, error) {
		id, ok := a.machines.Find(host)
		switch {
		case host == "" || !ok || id == machines.Local:
			return nil, fmt.Errorf("that kakel keeps no connection log for %q", host)
		case a.machines.IsWindow(id):
			return nil, fmt.Errorf("%s is another kakel, which keeps its own logs", a.machines.Name(id))
		}
		l := a.machines.Get(id).Log
		if l == nil {
			return nil, fmt.Errorf("that kakel has not connected to %s, so it has no log of it", a.machines.Name(id))
		}
		return l.Open(), nil
	})
}

// disconnectFor closes this window's connection to host, as the
// connected window c asked, and says who asked. This machine is not
// one to disconnect.
func (a *app) disconnectFor(c *serve.Client, host string) error {
	_, err := onApp(a, func() (struct{}, error) {
		if host == "" {
			return struct{}{}, errors.New("a kakel cannot disconnect from its own machine")
		}
		machine, err := a.servedMachine(host)
		if err != nil {
			return struct{}{}, err
		}
		if err := a.disconnect(machine); err != nil {
			return struct{}{}, err
		}
		called := a.machines.Name(machine)
		a.onceNamed([]string{a.clientKakel(c)}, func() {
			a.notify(a.clientListed(c)+" disconnected "+called, "Asked from the kakel connected from "+a.clientFrom(c)+".", "")
		})
		return struct{}{}, nil
	})
	return err
}

// servedMachine is the machine a connected window asks for something
// on, as this window's list names it: this machine for "", or a server
// connected here. A kakel window beyond this one is refused: what it
// has is its own to open. What it says is read in the window that
// asked, so it calls this one "that kakel".
func (a *app) servedMachine(host string) (machines.ID, error) {
	if host == "" {
		return machines.Local, nil
	}
	id, ok := a.machines.Find(host)
	switch {
	case !ok:
		return "", fmt.Errorf("that kakel knows no machine called %s", host)
	case a.machines.IsWindow(id):
		return "", fmt.Errorf("%s is another kakel, which opens what it has itself", a.machines.Name(id))
	case a.machines.Get(id).Conn == nil:
		return "", fmt.Errorf("that kakel is not connected to %s", a.machines.Name(id))
	}
	return id, nil
}

// startAgainFor starts again a pane's program, for a connected window
// working in it, over a connection this window holds. Whether the
// window asked to have it dialled makes no difference: it never is.
func (a *app) startAgainFor(want serve.Attached, _ bool) error {
	type count struct {
		restarts, endings int
		running           bool
	}
	was, err := onApp(a, func() (count, error) {
		t := a.terminal(want.ID)
		if t == nil {
			// Closed here: the other window opens one of its own.
			return count{}, serve.ErrNotOpen
		}
		if !t.Exited() {
			// Running already, as when another window asked first:
			// nothing to start, and nothing to wait for.
			return count{running: true}, nil
		}
		// An end the terminal has not yet told this window of is the
		// one it starts again from, and counted before, not after.
		a.countEnding(want.ID)
		c := count{restarts: a.restarts[want.ID], endings: a.endings[want.ID]}
		// Never dialled for another window, whichever it asked for: a
		// connection this window makes is for someone at it to make,
		// where its questions are asked. A window of an older build asks
		// with dial set, and is refused as well.
		if machine := a.machineOf(want.ID); machine != "" && a.machines.Get(machine).Conn == nil && a.machines.Get(machine).Window == nil {
			// Said so that it reads right in the window that asked.
			return c, fmt.Errorf("the kakel it runs in is no longer connected to %s. Reconnect to %s from that kakel first", a.machines.Name(machine), a.machines.Name(machine))
		}
		return c, a.startAgainOr(want.ID, false)
	})
	if err != nil || was.running {
		return err
	}
	// Answered once it has started again, so what attaches to it next
	// finds it: a shell on a server beyond this window comes back a
	// moment later, after a password asked here, maybe. One that could
	// not start ends again, asking again, and says so.
	deadline := time.Now().Add(startAgainWait)
	for {
		now, err := onApp(a, func() (count, error) {
			if a.terminal(want.ID) == nil {
				return count{}, serve.ErrNotOpen
			}
			return count{restarts: a.restarts[want.ID], endings: a.endings[want.ID]}, nil
		})
		switch {
		case err != nil:
			return err
		case now.restarts > was.restarts:
			return nil
		case now.endings > was.endings:
			return errors.New("it could not start again")
		case time.Now().After(deadline):
			return errors.New("it did not start again in time")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// startAgainWait is the longest a window asking for a pane to start
// again waits for it: long enough for a password to be typed.
const startAgainWait = 2 * time.Minute

// serveFiles gives a connected window the files of this machine, or
// of a server this window is connected to, carried over its
// connection.
func (a *app) serveFiles(client context.Context, host string, ch io.ReadWriteCloser) error {
	if host == "" {
		opts := []sftp.ServerOption{sftp.WindowsRootEnumeratesDrives()}
		if home, err := os.UserHomeDir(); err == nil {
			opts = append(opts, sftp.WithServerWorkingDirectory(home))
		}
		var conn io.ReadWriteCloser = keptOpen{ch}
		if winattrs.Lookup != nil {
			// Windows: how OneDrive keeps each file goes with it, and how
			// much room each drive has, which the SFTP server can't say.
			home, _ := os.UserHomeDir()
			conn = winattrs.Proxy(conn, home, winattrs.Lookup, winattrs.Space, winattrs.Keep)
		}
		srv, err := sftp.NewServer(conn, opts...)
		if err != nil {
			return err
		}
		served := srv.Serve()
		if errors.Is(served, io.EOF) {
			served = nil
		}
		return errors.Join(served, srv.Close())
	}
	conn, err := onApp(a, func() (*remote.Conn, error) {
		// Asked for by the ID or the name this window gave it.
		id, known := a.machines.Find(host)
		if known {
			if c, ok, err := a.connOf(id); ok {
				if err == nil && a.parked[c] >= mostParked {
					// A machine that has stopped answering is given no
					// more to leave waiting.
					return nil, fmt.Errorf("%d file sessions to %s are still waiting to end, as it has stopped answering", a.parked[c], a.machines.Name(id))
				}
				return c, err
			}
			host = a.machines.Name(id)
		}
		return nil, fmt.Errorf("that kakel is not connected to %s", host)
	})
	if err != nil {
		return err
	}
	relay, err := conn.FileSubsystem(a.ctx)
	if err != nil {
		return fmt.Errorf("could not open a file session on %s: %w", host, err)
	}
	// What the client sends, on to the machine, and what the machine
	// says, back to the client.
	sent, back := make(chan error, 1), make(chan error, 1)
	go func() { _, err := io.Copy(relay, ch); sent <- err }()
	go func() { _, err := io.Copy(ch, relay); back <- err }()
	plain := func(err error) error {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	select {
	case err := <-back:
		// The machine's end came first. The copy from the client waits
		// on the client's channel, which is closed once this returns,
		// so it ends then: nothing is left waiting on the machine.
		return errors.Join(plain(err), relay.Close())
	case err := <-sent:
		// The client is finished, which is how a file session usually
		// ends. The copy from the machine ends once the machine answers
		// the close. One that has stopped answering never does: the copy
		// is left waiting, counted against the connection until it ends,
		// which it does when the connection goes. A client whose whole
		// connection has gone is waited for no longer, and what it left
		// is counted too.
		closed := relay.Close()
		parked := true
		select {
		case <-back:
			parked = false
		case <-client.Done():
		case <-time.After(relayGrace):
		}
		if parked {
			go func() {
				post(a, func() { a.parked[conn]++ })
				<-back
				post(a, func() {
					if a.parked[conn]--; a.parked[conn] <= 0 {
						delete(a.parked, conn)
					}
				})
			}()
		}
		return errors.Join(plain(err), closed)
	}
}

// mostParked is how many file sessions may be left waiting to end on a
// connection before another is refused, and relayGrace how long one is
// given to end once closed.
const (
	mostParked = 4
	relayGrace = 5 * time.Second
)

// post runs f on the program's goroutine, unless the program is closing.
func post(a *app, f func()) {
	select {
	case a.events <- f:
	case <-a.ctx.Done():
	}
}

// keptOpen keeps the SFTP server from closing the channel, which the
// server that gave it closes.
type keptOpen struct{ io.ReadWriteCloser }

func (keptOpen) Close() error { return nil }

// watchPane is a session on a pane that is open here: the screen as it
// stands and then everything the program writes, and what is typed
// going to the program. With hold, the pane keeps the watcher's size
// while it is watched. Without, as for a client that may only watch, it
// keeps following this window's layout.
func (a *app) watchPane(t *uiterm.Terminal, cols, rows int, hold bool) (session.Session, error) {
	post := func(f func()) {
		select {
		case a.events <- f:
		case <-a.ctx.Done():
		}
	}
	w, err := screen.Watch(t, func(cols, rows int) {
		if hold {
			go post(func() { t.Hold(cols, rows) })
		}
	}, func() {
		go post(func() {
			if t.Watched() == 0 {
				t.Release()
			}
		})
	})
	if err != nil {
		return nil, err
	}
	if hold {
		t.Hold(cols, rows)
	}
	return w, nil
}

// offerToServeAgain asks, as kakel starts, whether to turn remote access
// on again, when it was on as kakel last closed. It runs on a
// goroutine of its own, as asking waits.
func (a *app) offerToServeAgain() {
	s := a.st.Serving
	where := "this computer only"
	if s.Anywhere {
		where = "all networks"
	}
	port := "on port " + strconv.Itoa(s.Port)
	if s.Port == 0 {
		port = "on whichever port was free"
	}
	said := port + ", listening on " + where
	switch {
	case s.NoPort && !s.RelayOn:
		said = "for your network's computers"
	case s.RelayOn && s.NoPort:
		said = "through the relay " + s.RelayHost + ", as " + s.Code
	case s.RelayOn:
		said += ", and through the relay " + s.RelayHost + ", as " + s.Code
	}
	ans, err := a.ask(a.ctx, Ask{Title: "Turn on " + settings.EverythingShare + " again?", Text: "It was on when kakel last closed: " + said + ".",
		Yes: "Turn On", No: "Not Now", Also: "Don't ask again"})
	if err != nil && !errors.Is(err, errDeclined) {
		return
	}
	// Don't ask again keeps the answer given, either one.
	if n := len(ans.Answers); n > 0 && ans.Answers[n-1] == "yes" {
		keep := settings.ServeNever
		if ans.Yes {
			keep = settings.ServeAlways
		}
		a.events <- func() {
			if a.settings != nil {
				if err := a.settings.PutServeAtStart(keep); err != nil {
					a.failed("Couldn't keep that for next time", err.Error())
				}
			}
		}
	}
	if !ans.Yes {
		return
	}
	a.events <- func() {
		if err := a.startServing(a.servedLast()); err != nil {
			a.failed("Couldn't turn on "+settings.EverythingShare, err.Error())
		}
	}
}

// servedWhere says where the window is served: its port, its relay, or
// both.
func (a *app) servedWhere() string {
	var where []string
	if srv := a.serving.server; srv != nil && srv.Addr() != "" {
		where = append(where, srv.Addr())
	}
	if rl := a.serving.relay; rl != nil {
		where = append(where, rl.Addr().String())
	}
	if a.net.way != nil {
		where = append(where, "your network")
	}
	return strings.Join(where, " and ")
}

// RelayCodeFile is the file the code a window is served under on a
// relay is kept in, with the token that keeps it: beside the host key,
// so each machine has its own, even where the settings roam between
// machines, and nobody else can read the token.
const RelayCodeFile = "relay_code"

// keptRelay is the code and token the window is served under on a
// relay: the ones kept, made and kept the first time they are asked
// for.
func (a *app) keptRelay() (code, token string, err error) {
	code, token, err = a.relayKept()
	if err != nil || code != "" {
		return code, token, err
	}
	return a.keepRelayCode(relay.NewCode(), relay.NewToken())
}

// relayKept is the code and token kept, empty when none is: nothing is
// written to the disk until serving through a relay asks for one.
func (a *app) relayKept() (code, token string, err error) {
	if a.serving.code != "" {
		return a.serving.code, a.serving.token, nil
	}
	path, err := a.relayCodePath()
	if err != nil {
		return "", "", err
	}
	raw, err := newfile.ReadShared(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", "", err
	}
	lines := strings.Fields(string(raw))
	if len(lines) == 2 {
		if c, err := relay.ParseCode(lines[0]); err == nil && len(lines[1]) >= 16 {
			a.serving.code, a.serving.token = c, lines[1]
			return c, lines[1], nil
		}
	}
	return "", "", nil
}

// keepRelayCode keeps code and token as the ones the window is served
// under on a relay.
func (a *app) keepRelayCode(code, token string) (string, string, error) {
	path, err := a.relayCodePath()
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", "", err
	}
	if err := newfile.Replace(path, []byte(code+"\n"+token+"\n"), 0o600); err != nil {
		return "", "", fmt.Errorf("keep the code on the relay: %w", err)
	}
	a.serving.code, a.serving.token = code, token
	// Your kakels find a kakel saved by its code by the code's hash.
	a.netTellServed()
	return code, token, nil
}

// relayCodePath is where the code on a relay is kept: beside the host
// key.
func (a *app) relayCodePath() (string, error) {
	keyAt, _, err := a.servePaths()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(keyAt), RelayCodeFile), nil
}

// relayState hears how the window's place on the relay is going.
func (a *app) relayState(rl *relay.Listener, code string, err error) {
	// One from before a new code, which says nothing of the new one.
	if a.serving.relay != rl || code != rl.Code() {
		return
	}
	where := rl.Addr().String()
	switch {
	case err == nil:
		if !a.serving.reached {
			log.Printf("%s goes through the relay, as %s", settings.EverythingName, where)
		}
		a.relayHad(&a.serving.relayWoe)
	default:
		why := err.Error()
		if why != a.serving.trouble {
			log.Printf("couldn't reach the relay for %s: %s; trying again", where, why)
		}
		a.relayLost(&a.serving.relayWoe, "relay", "Couldn't reach the relay", why)
	}
	a.showServing()
}

// newRelayCode gives the window a new code on the relay, at once when
// it is served through one, and for the next time otherwise.
func (a *app) newRelayCode() error {
	_, token, err := a.keptRelay()
	if err != nil {
		return err
	}
	code, _, err := a.keepRelayCode(relay.NewCode(), token)
	if err != nil {
		return err
	}
	if rl := a.serving.relay; rl != nil {
		if err := rl.SetCode(code); err != nil {
			return err
		}
		a.serving.reached = false
		log.Printf("%s has a new code on the relay, %s", settings.EverythingName, code)
	}
	a.showServing()
	return nil
}

// copyRelayLink copies the relay and the code, for a window connecting.
func (a *app) copyRelayLink() error {
	link := a.st.Serving.Link
	if link == "" {
		return errors.New("kakel has no code on a relay yet")
	}
	a.worked("Link copied", "Paste it into Connect to Another kakel on the other machine. It holds the relay's secret.", link)
	return nil
}

// servedLast is serving as it was last started.
func (a *app) servedLast() StartServing {
	s := a.st.Serving
	return StartServing{Port: strconv.Itoa(s.Port), Anywhere: s.Anywhere,
		NoPort: s.NoPort, Relay: s.RelayOn, Pick: RelayPick{ID: s.RelayID, Via: s.RelayVia}}
}

// relayChoices are the relays on the list as a dialog offers them.
func relayChoices(relays []settings.SavedRelay) []RelayChoice {
	out := make([]RelayChoice, len(relays))
	for i, r := range relays {
		out[i] = RelayChoice{ID: r.ID, Host: r.Host(), Via: machines.ID(r.Via), Default: r.Default, URL: r.URL}
	}
	return out
}

// pickedRelay is the relay p picks, on the relay list: one picked from
// the list by its id, or a pasted one found by its URL or put on the
// list new, with p.Via the Through first offered for it. It changes no
// relay's Through: p.Via is the Through of the dialog's use alone, kept
// with that use by the caller. It returns the relay as kept and its
// URL.
func (a *app) pickedRelay(p RelayPick) (settings.SavedRelay, relay.URL, error) {
	url := strings.TrimSpace(p.URL)
	if a.settings == nil {
		if url == "" {
			return settings.SavedRelay{}, relay.URL{}, errNoSettings
		}
		// Nowhere to keep it: used as it is, this once.
		u, err := relay.ParseURL(url)
		return settings.SavedRelay{URL: u.String()}, u, err
	}
	var r settings.SavedRelay
	if url == "" {
		var ok bool
		if r, ok = a.settings.RelayByID(p.ID); !ok {
			return settings.SavedRelay{}, relay.URL{}, errors.New("that relay is no longer on the list of relays")
		}
	} else {
		u, err := relay.ParseURL(url)
		if err != nil {
			return settings.SavedRelay{}, relay.URL{}, err
		}
		if r, err = a.settings.KeepRelay(u.String(), string(p.Via)); err != nil {
			// Used as it is, this once, as before there was a list.
			a.keep("the relay on the list of relays", err)
			return settings.SavedRelay{URL: u.String()}, u, nil
		}
		a.showServing()
	}
	u, err := relay.ParseURL(r.URL)
	return r, u, err
}

// relayDialer is how this machine reaches a relay: from the saved
// server via, or from here when it is empty, and through the HTTP proxy
// set, or the one the system names. refused, when set, keeps a sign-in
// to via turned down from being asked for again.
func (a *app) relayDialer(via machines.ID, refused *throughRefused) relay.Dialer {
	set := ""
	if a.settings != nil {
		set = a.settings.Proxy()
	}
	pick, err := relay.Proxy(set)
	if err != nil {
		// Checked as it was set, so only a file edited by hand gets
		// here: said, and the system's taken instead.
		log.Printf("the proxy set for relays cannot be used, so the system's is: %v", err)
		pick, _ = relay.Proxy("")
	}
	d := relay.Dialer{Proxy: pick}
	if via != "" {
		d.Dial = a.dialThrough(via, refused)
	}
	return d
}

// setRelayProxy sets the HTTP proxy relays are reached through.
func (a *app) setRelayProxy(proxy string) error {
	proxy = strings.TrimSpace(proxy)
	if _, err := relay.ParseProxy(proxy); err != nil {
		return err
	}
	if a.settings == nil {
		return errors.New("the settings could not be read, so the proxy cannot be kept")
	}
	if err := a.settings.PutProxy(proxy); err != nil {
		return err
	}
	a.showServing()
	return nil
}

// notOpenHere is why a window cannot attach to id: it is not open here.
// It reads as it always has, and is serve.ErrNotOpen to whoever asks, so
// a window watching it again opens a new one in its place.
type notOpenHere string

func (id notOpenHere) Error() string {
	return fmt.Sprintf("there is no terminal called %q open here any more", string(id))
}

func (notOpenHere) Is(target error) bool { return target == serve.ErrNotOpen }

// serveAgain turns Everything on as it was when kakel last closed: at once as
// the user said to, or after asking. Where only the network's own computers come
// in, as its user chose, there is nothing to ask.
func (a *app) serveAgain() {
	last := a.servedLast()
	if a.net.unread != "" && last.NoPort && !last.Relay {
		// Its network is on its way (networkOpenAgain).
		return
	}
	switch a.settings.ServeAtStart() {
	case settings.ServeNever:
		return
	case settings.ServeAlways:
	default:
		if !last.NoPort || last.Relay || !a.netServes() {
			go a.offerToServeAgain()
			return
		}
	}
	if err := a.startServing(last); err != nil {
		a.failed("Couldn't turn on "+settings.EverythingShare, err.Error())
	}
}
