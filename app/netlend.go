package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/marrasen/kakel/agentsock"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
)

// Keys while no laptop is open, lent (#357, layer 4 of
// review/network-plan.md).
//
// A kakel left on, such as a desktop, lends some of its SSH keys: each
// key in Settings › Network has Lend: Off, Ask each time or Without
// asking, kept in lend.json in the network's folder and never taken from
// a record. The keys lent are listed in the kakel's lent-key record, so
// the others know whom to ask.
//
// A program on another kakel, such as ssh -T git@github.com in a shell
// held on a server, finds the lent keys listed by the server's agent
// socket beside any forwarded agent's. Asked to sign with one, the
// server opens an agent@kakel channel over serve to the kakel lending
// it, and that kakel answers through lender: it signs only SSH sign-ins,
// asks its user first unless the key is lent without asking, naming the
// server and the machine signed in to, and rings as an agent's ask does
// until the user has seen it. The private key never leaves it.

// Intents for the keys lent and carried.
type (
	// NetworkLend lends this kakel's key Line, a public key as
	// authorized_keys writes one, as Mode says: "" for nobody, "ask" to
	// ask each time, "free" without asking.
	NetworkLend struct{ Line, Mode string }
	// NetworkLookForKeys looks again for this kakel's SSH keys, in its
	// agent and in ~/.ssh, for Settings › Network to list.
	NetworkLookForKeys struct{}
)

// NetLendKey is one of this kakel's SSH keys, as Settings › Network
// lists it to lend.
type NetLendKey struct {
	Line, Fingerprint, Type, Comment string
	// Mode is how it is lent: "", "ask" or "free".
	Mode string
	// File is its private key file, "" for a key only in the agent.
	File string
	// Here says this kakel holds the key now, in its agent or in a file.
	Here bool
}

// lendHere is the lending kakel's hold on its keys.
type lendHere struct {
	// have are this kakel's keys as last looked for, and looking says a
	// look is on its way.
	have    []NetLendKey
	looking bool
	// choices are how each key is lent, by fingerprint, for serve's
	// goroutines to read.
	choices atomic.Pointer[map[string]netmember.LendChoice]
	// grants are the keys allowed for 10 minutes, until when, by the
	// asking kakel's key and the key's fingerprint.
	mu     sync.Mutex
	grants map[string]time.Time
	// queue holds the turn to ask the user for each asking kakel and
	// key, keyed as grants are, so only one question shows at a time.
	queue map[string]*lendTurn
	// asks are the questions open now, by ID, each with how many more
	// times it rings.
	asks map[uint64]int
	// borrowers are the server kakels of the roster, let in only to
	// borrow the keys lent while this kakel lends any, for serve's
	// goroutines to read.
	borrowers atomic.Pointer[serve.Allowed]
	// kakels is the device keys of every kakel on the roster as the
	// program knows it now, read off the loop: one taken off lends and
	// borrows nothing more, whatever else still lets it in.
	kakels atomic.Pointer[map[string]bool]
	// server takes the network's streams only to lend keys, while this
	// kakel lends a key and Everything is off, and way is its way in.
	server *serve.Server
	way    *serve.Way
}

// borrowHere is a kakel's hold on the keys the others lend it.
type borrowHere struct {
	// links are the connections to the kakels lending, by device ID, on
	// the program's goroutine.
	links map[string]*portLink
	// lent are the keys lent, by their public key's bytes, each with
	// every kakel lending it, for the agent sockets' goroutines to read.
	lent atomic.Pointer[map[string][]lentSource]
	// online are the kakels the relays say are online now, by device ID,
	// copied off the program's goroutine for the agent sockets'.
	online atomic.Pointer[map[string]bool]
	// answered is when each kakel lending last answered a request to
	// sign, by device ID: the one that answered last is asked first.
	mu       sync.Mutex
	answered map[string]time.Time
}

// lentSource is one key another kakel lends this one.
type lentSource struct {
	device, name string
	pub          ssh.PublicKey
	comment      string
	link         *portLink
}

// The ways a key is lent, in lend.json's words.
const (
	lendAsk  = string(netmember.LendAsk)
	lendFree = string(netmember.LendFree)
)

// lendGrant is how long Allow for 10 minutes lets a kakel sign with a
// key without asking again; lendAskWait how long a question waits for
// the user before it refuses; lendWait how long a kakel waits for the
// kakel lending a key to sign; lendReach how long it tries to reach one
// before it asks the next kakel lending the same key.
var (
	lendGrant   = 10 * time.Minute
	lendAskWait = 2 * time.Minute
	lendWait    = 3 * time.Minute
	lendReach   = 20 * time.Second
)

// The words of the question's answers.
const (
	lendAllow    = "Allow"
	lendAllow10  = "Allow anywhere for 10 minutes"
	lendRefuse   = "Refuse"
	signInToKind = "sign-in-to@kakel"
	whyKind      = "why-refused@kakel"
	sessionBind  = "session-bind@openssh.com"
)

// handleNetworkLend carries out an intent about lent and carried keys,
// and reports whether in was one.
func (a *app) handleNetworkLend(in any) bool {
	switch in := in.(type) {
	case NetworkLend:
		a.netLend(in.Line, in.Mode)
	case NetworkLookForKeys:
		a.netLookForKeys()
	case NetworkCarry:
		a.netCarry(in)
	default:
		return false
	}
	return true
}

// ---- The kakel lending ----

// netLendTake reads how m lends this kakel's keys, as this kakel takes
// it as its network, and looks for its keys.
func (a *app) netLendTake(m *netmember.Member) {
	choices := m.LendChoices()
	a.net.lend.choices.Store(&choices)
	a.netBorrowers()
	a.netLookForKeys()
}

// netBorrowers lets the server kakels of the roster in to this one, only
// to borrow the keys it lends, while it lends any: a server gets nothing
// else on a laptop or desktop. A kakel taken off the roster, or every
// server once nothing is lent, is hung up on at once.
func (a *app) netBorrowers() {
	b := &serve.Allowed{}
	kakels := map[string]bool{}
	if r := a.net.roster; r != nil {
		for _, d := range r.Devices {
			if pk, err := ssh.NewPublicKey(d.DeviceKey); err == nil {
				kakels[string(pk.Marshal())] = true
			}
		}
	}
	a.net.lend.kakels.Store(&kakels)
	var lent map[string]netmember.LendChoice
	if c := a.net.lend.choices.Load(); c != nil {
		lent = *c
	}
	if r := a.net.roster; r != nil && a.net.cur.Load() != nil && len(lent) > 0 {
		var lines []string
		for _, d := range r.Devices {
			if d.ID == a.net.info.Device || d.Role == network.RoleAdmin {
				continue
			}
			if pk, err := ssh.NewPublicKey(d.DeviceKey); err == nil {
				name := strings.Join(strings.Fields(a.netKakelName(d)), " ")
				lines = append(lines, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pk)))+" "+name)
			}
		}
		if got, err := serve.ParseAllowed([]byte(strings.Join(lines, "\n")), "the network's server kakels"); err == nil {
			b = got
		}
	}
	a.net.lend.borrowers.Store(b)
	for _, srv := range []*serve.Server{a.serving.server, a.net.lend.server} {
		if srv == nil {
			continue
		}
		for _, c := range srv.SetBorrowers(b) {
			log.Printf("network: hung up on %s, which no longer borrows this kakel's keys", a.clientCalled(c))
		}
	}
	a.netLendServe(b.Len() > 0)
}

// netLendServe has this kakel take the network's streams only to lend
// its keys while it lends any to a server kakel and Everything is off:
// a laptop or desktop not shared lets the servers in to borrow, and
// nobody in for anything else. Everything on takes the streams itself.
func (a *app) netLendServe(lends bool) {
	want := lends && a.serving.server == nil && a.netServes()
	if !want {
		a.netLendUnserve()
		return
	}
	if a.net.lend.server != nil {
		return
	}
	host, err := a.net.m.HostSigner()
	if err != nil {
		a.failed("Couldn't lend your keys", "The network host key: "+err.Error())
		return
	}
	srv, err := serve.Listen(serve.Config{HostKey: host, Later: true, LendOnly: true, Lend: a.lendFor, Net: a.netPeer(),
		OnError: func(err error) { log.Printf("network: lending keys: %v", err) }})
	if err != nil {
		a.failed("Couldn't lend your keys", capital(err.Error()))
		return
	}
	srv.SetBorrowers(a.net.lend.borrowers.Load())
	way, err := srv.Serve(serve.WithHostKey(a.net.door.Listen(), host))
	if err != nil {
		_ = srv.Close()
		a.failed("Couldn't lend your keys", capital(err.Error()))
		return
	}
	a.net.lend.server, a.net.lend.way = srv, way
	log.Printf("network: takes your server kakels' streams, only to lend them the keys lent")
}

// netLendUnserve stops taking the streams only to lend keys.
func (a *app) netLendUnserve() {
	if a.net.lend.server == nil {
		return
	}
	_ = a.net.lend.way.End()
	_ = a.net.lend.server.Close()
	a.net.lend.server, a.net.lend.way = nil, nil
	if a.serving.server == nil {
		a.net.door.Close()
	}
	log.Printf("network: no longer lends keys to your server kakels")
}

// lendLetsIn reports whether the kakel signed in with key borrows the
// keys this kakel lends, and what it is called: a kakel of the roster,
// as the program knows it now, so one taken off it is refused at once.
func (a *app) lendLetsIn(key ssh.PublicKey) (string, bool) {
	m := a.net.cur.Load()
	if m == nil || key == nil {
		return "", false
	}
	if k := a.net.lend.kakels.Load(); k == nil || !(*k)[string(key.Marshal())] {
		return "", false
	}
	if name, ok := a.net.lend.borrowers.Load().Who(key); ok {
		return name, true
	}
	if a.portLetsIn(key.Marshal()) && m.LetsIn(key.Marshal()) {
		name, _ := a.net.ports.letIn.Load().Who(key)
		return name, true
	}
	return "", false
}

// netLendDrop forgets how this kakel lends its keys, as it leaves its
// network.
func (a *app) netLendDrop() {
	a.net.lend.choices.Store(nil)
	a.netLendUnserve()
	a.net.lend.mu.Lock()
	a.net.lend.grants = nil
	a.net.lend.mu.Unlock()
	for _, l := range a.net.borrow.links {
		l.close()
	}
	a.net.borrow.links = nil
	a.net.borrow.lent.Store(nil)
}

// netLend lends this kakel's key line as mode says.
func (a *app) netLend(line, mode string) {
	m := a.net.cur.Load()
	what := "Couldn't change how the key is lent"
	if m == nil {
		a.failed(what, errNotInNetwork.Error())
		return
	}
	pk, comment, err := netmember.LentKey{Key: line}.Public()
	if err != nil {
		a.failed(what, capital(err.Error()))
		return
	}
	print := ssh.FingerprintSHA256(pk)
	name := sshKeyName(pk, comment)
	a.netWriteThen("lend "+name, func(m *netmember.Member) error {
		return m.SetLendChoice(line, netmember.LendMode(mode))
	}, func() {
		choices := m.LendChoices()
		a.net.lend.choices.Store(&choices)
		a.netBorrowers()
		// Any change of how a key is lent ends the grants made for it:
		// Allow for 10 minutes was given for the way it was lent then.
		a.net.lend.mu.Lock()
		for k := range a.net.lend.grants {
			if strings.HasSuffix(k, "\x00"+print) {
				delete(a.net.lend.grants, k)
			}
		}
		a.net.lend.mu.Unlock()
		switch mode {
		case lendAsk:
			log.Printf("network: lends %s (%s) to your other kakels, asking each time", name, print)
		case lendFree:
			log.Printf("network: lends %s (%s) to your other kakels without asking", name, print)
		default:
			log.Printf("network: lends %s (%s) to nobody", name, print)
		}
		a.netLendShown()
		a.showNetwork()
	})
}

// netLendShown sets the modes of the keys listed from how they are lent
// now, and lists the keys lent that this kakel no longer holds.
func (a *app) netLendShown() {
	var choices map[string]netmember.LendChoice
	if c := a.net.lend.choices.Load(); c != nil {
		choices = *c
	}
	have := a.net.lend.have[:0:0]
	seen := map[string]bool{}
	for _, k := range a.net.lend.have {
		if !k.Here {
			continue
		}
		k.Mode = string(choices[k.Fingerprint].Mode)
		have = append(have, k)
		seen[k.Fingerprint] = true
	}
	for print, c := range choices {
		if seen[print] {
			continue
		}
		pk, comment, err := netmember.LentKey{Key: c.Line}.Public()
		if err != nil {
			continue
		}
		have = append(have, NetLendKey{Line: c.Line, Fingerprint: print, Type: pk.Type(), Comment: comment, Mode: string(c.Mode)})
	}
	slices.SortFunc(have, func(x, y NetLendKey) int {
		if c := strings.Compare(strings.ToLower(x.Comment), strings.ToLower(y.Comment)); c != 0 {
			return c
		}
		return strings.Compare(x.Fingerprint, y.Fingerprint)
	})
	a.net.lend.have = have
}

// netLookForKeys looks for this kakel's SSH keys, off the program's
// goroutine, and lists them once found.
func (a *app) netLookForKeys() {
	if a.net.lend.looking {
		return
	}
	a.net.lend.looking = true
	go func() {
		found := findKeys()
		a.toLoop(func() {
			a.net.lend.looking = false
			a.net.lend.have = found
			a.netLendShown()
			a.showNetwork()
		})
	}()
}

// findKeys are the SSH keys this computer holds: in its agent, and the
// private key files in ~/.ssh with a .pub beside them.
func findKeys() []NetLendKey {
	var out []NetLendKey
	seen := map[string]bool{}
	add := func(pk ssh.PublicKey, comment, file string) {
		print := ssh.FingerprintSHA256(pk)
		if seen[print] {
			for i := range out {
				if out[i].Fingerprint == print && out[i].File == "" {
					out[i].File = file
				}
			}
			return
		}
		seen[print] = true
		comment = strings.Join(strings.Fields(comment), " ")
		line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pk)))
		if comment != "" {
			line += " " + comment
		}
		out = append(out, NetLendKey{Line: line, Fingerprint: print, Type: pk.Type(), Comment: comment, File: file, Here: true})
	}
	if c, err := remote.DialAgent(); err == nil {
		keys, err := agent.NewClient(c).List()
		_ = c.Close()
		if err == nil {
			for _, k := range keys {
				if pk, err := ssh.ParsePublicKey(k.Blob); err == nil {
					if _, cert := pk.(*ssh.Certificate); !cert {
						add(pk, k.Comment, "")
					}
				}
			}
		}
	}
	for _, file := range KeysHere() {
		if pk, comment, ok := publicOfFile(file); ok {
			add(pk, comment, file)
		}
	}
	return out
}

// publicOfFile is the public key of the private key file, read from the
// .pub beside it. The private key file itself is not read: listing the
// keys must not open a private key the user didn't choose, so a key
// file with no .pub is not listed.
func publicOfFile(file string) (ssh.PublicKey, string, bool) {
	raw, err := os.ReadFile(file + ".pub")
	if err != nil {
		return nil, "", false
	}
	pk, comment, _, _, err := ssh.ParseAuthorizedKey(raw)
	if err != nil {
		return nil, "", false
	}
	return pk, comment, true
}

// sshKeyName is what a key is called in words: its comment, or its kind.
func sshKeyName(pk ssh.PublicKey, comment string) string {
	if c := strings.TrimSpace(comment); c != "" {
		return c
	}
	return strings.TrimPrefix(pk.Type(), "ssh-") + " key"
}

// lendFor is serve's way to the keys this kakel lends, for client c over
// an agent@kakel channel: only for a kakel of its network, answered by
// lender. It runs on serve's goroutines.
func (a *app) lendFor(_ context.Context, c *serve.Client) (net.Conn, error) {
	var key ssh.PublicKey
	if c != nil {
		key = c.Key()
	}
	name, ok := a.lendLetsIn(key)
	if !ok {
		log.Printf("network: refused to lend keys to %s: only the kakels of this kakel's network borrow its keys", clientAddr(c))
		return nil, errors.New("only the kakels of this kakel's network borrow its keys")
	}
	here, there := net.Pipe()
	l := &lender{a: a, key: key, name: name}
	go func() {
		defer func() { _ = there.Close() }()
		_ = agent.ServeAgent(l, there)
	}()
	return here, nil
}

// lender is the agent one kakel borrowing this one's keys talks to,
// for one agent@kakel channel: it lists the keys lent, and signs only
// SSH sign-ins with them, asking first as each key is lent.
type lender struct {
	a *app
	// key is the borrowing kakel's device key, and name what it is
	// called.
	key  ssh.PublicKey
	name string

	mu sync.Mutex
	// host is where the borrowing kakel says its program signs in to,
	// and bind what OpenSSH's session-bind said, checked.
	host string
	bind *agentsock.SessionBind
	// why is why the last request was refused, for why-refused@kakel.
	why refusal
}

// called is what the borrowing kakel is called now.
func (l *lender) called() string {
	if name, ok := l.a.lendLetsIn(l.key); ok {
		return name
	}
	return l.name
}

// calledAsked is called for a question to the user, waiting a moment for a name that isn't known yet.
func (l *lender) calledAsked() string {
	name := l.called()
	if device := deviceOfKey(l.key); device != "" && name == netmember.Nameless(device) {
		return l.a.nameOnceKnown(l.a.ctx, device)
	}
	return name
}

// refusal is why-refused@kakel's answer: why the last request was
// refused, and whether the user refused it.
type refusal struct {
	ByUser bool
	Why    string
}

// refuse logs what was refused and why, keeps why for the borrowing
// kakel to ask, and is the error said back.
func (l *lender) refuse(what, why string) error {
	return l.refuseBy(what, why, false)
}

// refuseBy is refuse, byUser saying the user refused.
func (l *lender) refuseBy(what, why string, byUser bool) error {
	log.Printf("network: refused %s, asked by %s: %s", what, l.called(), why)
	l.mu.Lock()
	l.why = refusal{ByUser: byUser, Why: why}
	l.mu.Unlock()
	return fmt.Errorf("refused by the kakel lending the key: %s", why)
}

// lent are the keys lent now, by fingerprint.
func (l *lender) lent() map[string]netmember.LendChoice {
	if c := l.a.net.lend.choices.Load(); c != nil {
		return *c
	}
	return nil
}

// stillIn reports whether the borrowing kakel is still one of the
// network's: a kakel removed stops getting signatures at once.
func (l *lender) stillIn() bool {
	_, ok := l.a.lendLetsIn(l.key)
	return ok
}

// List lists the keys lent.
func (l *lender) List() ([]*agent.Key, error) {
	if !l.stillIn() {
		return nil, nil
	}
	var out []*agent.Key
	for _, c := range l.lent() {
		pk, comment, err := netmember.LentKey{Key: c.Line}.Public()
		if err != nil {
			continue
		}
		out = append(out, &agent.Key{Format: pk.Type(), Blob: pk.Marshal(), Comment: comment})
	}
	slices.SortFunc(out, func(x, y *agent.Key) int { return bytes.Compare(x.Blob, y.Blob) })
	return out, nil
}

// Sign is SignWithFlags with none.
func (l *lender) Sign(key ssh.PublicKey, data []byte) (*ssh.Signature, error) {
	return l.SignWithFlags(key, data, 0)
}

// SignWithFlags signs data with a key lent, as the key is lent: only an
// SSH sign-in, only for a kakel still in the network, asking first
// unless the key is lent without asking or was allowed for 10 minutes.
func (l *lender) SignWithFlags(key ssh.PublicKey, data []byte, flags agent.SignatureFlags) (*ssh.Signature, error) {
	print := ssh.FingerprintSHA256(key)
	what := fmt.Sprintf("a request to sign with %s", print)
	if !l.stillIn() {
		return nil, l.refuse(what, "that kakel is not in the network any more")
	}
	if !agentsock.SignIn(data) {
		return nil, l.refuse(fmt.Sprintf("a request to sign %d bytes with %s", len(data), print),
			"that is not an SSH sign-in, and a lent key signs only those")
	}
	choice, ok := l.lent()[print]
	if !ok {
		return nil, l.refuse(what, "this kakel doesn't lend that key")
	}
	pk, comment, _ := netmember.LentKey{Key: choice.Line}.Public()
	name := sshKeyName(pk, comment)
	user := agentsock.SignInUser(data)
	l.mu.Lock()
	host, bind := l.host, l.bind
	l.mu.Unlock()
	var hostKey ssh.PublicKey
	if bind != nil && bytes.Equal(bind.Session, agentsock.SignInSession(data)) {
		hostKey = bind.HostKey
	}
	named := host != ""
	if !named {
		host = "a machine"
		if hostKey != nil {
			host += " with the host key " + ssh.FingerprintSHA256(hostKey)
		}
	}
	grant := string(l.key.Marshal()) + "\x00" + print
	if choice.Mode == netmember.LendAsk && !l.a.lendGranted(grant) {
		// One question at a time for each kakel and key: the others wait
		// behind it, and past a few are refused, so a stolen server can't
		// bury the user in questions.
		release, err := l.a.lendQueue(grant)
		if err != nil {
			return nil, l.refuse(fmt.Sprintf("signing in to %s as %s with %s", host, user, name), err.Error())
		}
		defer release()
		if !l.a.lendGranted(grant) {
			checkName := ""
			if named {
				checkName = host
			}
			allow, ten, byUser, why := l.a.lendAsk(l.calledAsked(), host, user, name, print, checkName, hostKey)
			if !allow {
				return nil, l.refuseBy(fmt.Sprintf("signing in to %s as %s with %s", host, user, name), why, byUser)
			}
			if ten {
				l.a.lendGrantFor(grant)
			}
		}
	}
	sig, err := l.a.lendSign(key, data, flags)
	if err != nil {
		return nil, l.refuse(fmt.Sprintf("signing in to %s as %s with %s (%s)", host, user, name, print), err.Error())
	}
	log.Printf("network: %s signed in to %s as %s with %s (%s), lent by this kakel", l.called(), host, user, name, print)
	return sig, nil
}

// Add refuses: a lent key is never changed from afar.
func (l *lender) Add(agent.AddedKey) error {
	return l.refuse("a request to add a key", "a kakel borrowing keys only signs in with them")
}

// Remove refuses.
func (l *lender) Remove(ssh.PublicKey) error {
	return l.refuse("a request to remove a key", "a kakel borrowing keys only signs in with them")
}

// RemoveAll refuses.
func (l *lender) RemoveAll() error {
	return l.refuse("a request to remove every key", "a kakel borrowing keys only signs in with them")
}

// Lock refuses.
func (l *lender) Lock([]byte) error {
	return l.refuse("a request to lock the agent", "a kakel borrowing keys only signs in with them")
}

// Unlock refuses.
func (l *lender) Unlock([]byte) error {
	return l.refuse("a request to unlock the agent", "a kakel borrowing keys only signs in with them")
}

// Signers is never served.
func (l *lender) Signers() ([]ssh.Signer, error) { return nil, agentsock.ErrRefused }

// signInTo is the sign-in-to@kakel extension: where the borrowing
// kakel's program says it signs in to.
type signInTo struct {
	Host string
}

// mostHost is the longest a host's name may be, as the question shows
// it.
const mostHost = 253

// Extension takes session-bind, checked, and where the program signs in
// to, for the question, and knows no other.
func (l *lender) Extension(kind string, contents []byte) ([]byte, error) {
	switch kind {
	case sessionBind:
		b, err := agentsock.ReadSessionBind(contents)
		if err != nil {
			log.Printf("network: a session-bind from %s didn't check: %v", l.name, err)
			return nil, err
		}
		l.mu.Lock()
		l.bind = &b
		l.mu.Unlock()
		return nil, nil
	case whyKind:
		l.mu.Lock()
		why := l.why
		l.mu.Unlock()
		if why.Why == "" {
			return nil, agent.ErrExtensionUnsupported
		}
		// An extension's answer starts with SSH_AGENT_SUCCESS.
		return append([]byte{6}, ssh.Marshal(why)...), nil
	case signInToKind:
		var to signInTo
		if err := ssh.Unmarshal(contents, &to); err != nil {
			return nil, err
		}
		host := plainHost(to.Host)
		l.mu.Lock()
		l.host = host
		l.mu.Unlock()
		return nil, nil
	}
	return nil, agent.ErrExtensionUnsupported
}

// plainHost is a host's name as another kakel said it, safe to show:
// printable, on one line, and not too long.
func plainHost(s string) string {
	s = strings.Join(strings.Fields(serve.Plain(s)), " ")
	if len(s) > mostHost {
		s = s[:mostHost] + "…"
	}
	return s
}

// lendGranted reports whether grant was allowed for 10 minutes and still
// is.
func (a *app) lendGranted(grant string) bool {
	a.net.lend.mu.Lock()
	defer a.net.lend.mu.Unlock()
	until, ok := a.net.lend.grants[grant]
	if ok && time.Now().After(until) {
		delete(a.net.lend.grants, grant)
		return false
	}
	return ok
}

// lendGrantFor allows grant for lendGrant.
func (a *app) lendGrantFor(grant string) {
	a.net.lend.mu.Lock()
	defer a.net.lend.mu.Unlock()
	if a.net.lend.grants == nil {
		a.net.lend.grants = map[string]time.Time{}
	}
	a.net.lend.grants[grant] = time.Now().Add(lendGrant)
}

// lendQueueMost is how many requests from one kakel for one key may wait
// for the user at once, the one asked now among them; more are refused.
const lendQueueMost = 3

// lendQueue waits for grant's turn to ask the user, behind any question
// open for the same kakel and key, and is how to give the turn back. It
// refuses, logged by the caller, when lendQueueMost already wait.
func (a *app) lendQueue(grant string) (func(), error) {
	h := &a.net.lend
	h.mu.Lock()
	if h.queue == nil {
		h.queue = map[string]*lendTurn{}
	}
	t := h.queue[grant]
	if t == nil {
		t = &lendTurn{turn: make(chan struct{}, 1)}
		h.queue[grant] = t
	}
	if t.waiting >= lendQueueMost {
		h.mu.Unlock()
		return nil, fmt.Errorf("%d requests to sign with that key already wait for an answer", t.waiting)
	}
	t.waiting++
	h.mu.Unlock()
	done := func() {
		h.mu.Lock()
		t.waiting--
		if t.waiting == 0 && h.queue[grant] == t {
			delete(h.queue, grant)
		}
		h.mu.Unlock()
	}
	select {
	case t.turn <- struct{}{}:
		return func() { <-t.turn; done() }, nil
	case <-time.After(lendWait):
		done()
		return nil, fmt.Errorf("an earlier request to sign with that key waited for an answer for %v", lendWait)
	case <-a.ctx.Done():
		done()
		return nil, errors.New("this kakel is closing")
	}
}

// lendTurn is the turn to ask the user about one kakel and key: turn is
// held while asking, and waiting counts the requests holding or waiting
// for it.
type lendTurn struct {
	turn    chan struct{}
	waiting int
}

// hostKeyNote says how the host key a borrowing kakel saw compares with
// the one this kakel's ~/.ssh/known_hosts knows for host, read only: the
// borrowing kakel names the host itself, and a stolen one could make
// that up. It is "" when there is no host name or no known_hosts to
// look in.
func hostKeyNote(host string, key ssh.PublicKey) string {
	if host == "" || key == nil {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	file := filepath.Join(home, ".ssh", "known_hosts")
	if _, err := os.Stat(file); err != nil {
		return ""
	}
	check, err := knownhosts.New(file)
	if err != nil {
		log.Printf("network: couldn't read %s to check a host key: %v", file, err)
		return ""
	}
	addr := host
	if _, _, err := net.SplitHostPort(host); err != nil {
		addr = net.JoinHostPort(host, "22")
	}
	err = check(addr, &net.TCPAddr{IP: net.IPv4zero, Port: 22}, key)
	var ke *knownhosts.KeyError
	var re *knownhosts.RevokedError
	switch {
	case err == nil:
		return "matches the key this kakel knows for " + host
	case errors.As(err, &re):
		return "is REVOKED in this kakel's known_hosts for " + host
	case errors.As(err, &ke) && len(ke.Want) == 0:
		return "this kakel doesn't know " + host + "'s key"
	case errors.As(err, &ke):
		for _, w := range ke.Want {
			if w.Key.Type() == key.Type() {
				return "DIFFERS from the key this kakel knows for " + host
			}
		}
		return "this kakel knows a different kind of key for " + host + ", not this one"
	}
	return ""
}

// lendAsk asks the user whether the kakel called who may sign in to host
// as user with the key called name, fingerprint print, and reports
// whether they allowed it, whether for 10 minutes, whether the user
// refused, and otherwise why not. checkName is the host's name, "" when
// none was said, and hostKey the host key the kakel saw, nil for none:
// the question says whether this kakel knows that key for that name. It
// rings as an agent's ask does until the user has seen it. It runs off
// the program's goroutine.
func (a *app) lendAsk(who, host, user, name, print, checkName string, hostKey ssh.PublicKey) (allow, ten, byUser bool, why string) {
	if a.opts.serve.on {
		return false, false, false, "this kakel runs without a window, so nobody is there to ask: lend the key Without asking, or from a kakel with a window"
	}
	facts := []AskFact{{Label: "Key", Name: name, Note: print}}
	if hostKey != nil {
		note := hostKeyNote(checkName, hostKey)
		if note == "" {
			note = "as " + who + " saw it"
		}
		facts = append(facts, AskFact{Label: "Host key", Name: ssh.FingerprintSHA256(hostKey), Note: note})
	}
	as := ""
	if user != "" {
		as = " as " + user
	}
	q := Ask{
		Title:  "Lend your key to " + who + "?",
		Text:   fmt.Sprintf("%s wants to sign in to %s%s with %s.", who, host, as, name),
		Facts:  facts,
		Choose: []string{lendAllow, lendAllow10}, No: lendRefuse,
		Small: []string{who + " says where it signs in to; this kakel can't check the name. Allow signs only this sign-in, " +
			"and your key stays here.",
			lendAllow10 + " lets " + who + " sign in anywhere with this key for the next 10 minutes, without asking."},
		Icon: "key-round",
	}
	reply := make(chan AskAnswered, 1)
	var id uint64
	a.toLoop(func() {
		q.ID = a.askIDs.Add(1)
		id = q.ID
		a.replies[q.ID] = reply
		a.pose(q)
		a.lendRing(q.ID, true)
		log.Printf("network: asked whether %s may sign in to %s%s with %s (%s)", who, host, as, name, print)
	})
	select {
	case ans := <-reply:
		if !ans.Yes {
			return false, false, true, "you refused it"
		}
		return true, firstAnswer(ans) == lendAllow10, false, ""
	case <-time.After(lendAskWait):
		a.toLoop(func() { a.dropAsk(id) })
		return false, false, false, fmt.Sprintf("nobody answered in %v", lendAskWait)
	case <-a.ctx.Done():
		return false, false, false, "this kakel is closing"
	}
}

// lendRing rings for the question id, as an agent's ask does: once now,
// first, and again every askRingEvery, askRingsMost times at most, while
// it is open and nobody has looked at it. On the program's goroutine.
func (a *app) lendRing(id uint64, first bool) {
	open := slices.ContainsFunc(a.st.Asks, func(q Ask) bool { return q.ID == id })
	if a.net.lend.asks == nil {
		a.net.lend.asks = map[uint64]int{}
	}
	left, ok := a.net.lend.asks[id]
	switch {
	case first:
		left = askRingsMost
	case !ok || !open || left <= 0:
		delete(a.net.lend.asks, id)
		return
	}
	w := a.askWindow("")
	if first {
		a.pingsIn(w).Asks++
	} else {
		left--
		a.pingsIn(w).AskAgain++
	}
	a.net.lend.asks[id] = left
	time.AfterFunc(askRingEvery, func() { a.toLoop(func() { a.lendRing(id, false) }) })
}

// lendSign signs data with this kakel's key, flags picking the RSA
// hash: with the key in its agent, an unlocked key, or the key's file,
// opened with the passphrase the vault keeps when it has one. It runs
// off the program's goroutine.
func (a *app) lendSign(key ssh.PublicKey, data []byte, flags agent.SignatureFlags) (*ssh.Signature, error) {
	want := key.Marshal()
	if c, err := remote.DialAgent(); err == nil {
		defer func() { _ = c.Close() }()
		ag := agent.NewClient(c)
		if keys, err := ag.List(); err == nil {
			for _, k := range keys {
				if bytes.Equal(k.Blob, want) {
					return ag.SignWithFlags(key, data, flags)
				}
			}
		}
	}
	if a.ring != nil {
		for _, s := range a.ring.Signers() {
			if bytes.Equal(s.PublicKey().Marshal(), want) {
				return signWithFlags(s, data, flags)
			}
		}
	}
	for _, file := range KeysHere() {
		pk, _, ok := publicOfFile(file)
		if !ok || !bytes.Equal(pk.Marshal(), want) {
			continue
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		s, err := ssh.ParsePrivateKey(raw)
		var locked *ssh.PassphraseMissingError
		if errors.As(err, &locked) {
			pass := make(chan string, 1)
			a.toLoop(func() { pass <- a.passphraseInHand(file) })
			select {
			case p := <-pass:
				if p == "" {
					return nil, fmt.Errorf("%s needs its passphrase, and the vault here is locked or doesn't keep it: unlock the vault on this kakel", file)
				}
				s, err = ssh.ParsePrivateKeyWithPassphrase(raw, []byte(p))
			case <-a.ctx.Done():
				return nil, a.ctx.Err()
			}
		}
		clear(raw)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", file, err)
		}
		return signWithFlags(s, data, flags)
	}
	return nil, errors.New("this kakel doesn't hold that key now: it is neither in its agent nor in ~/.ssh")
}

// signWithFlags signs data with s, flags picking the RSA hash as an
// agent's do.
func signWithFlags(s ssh.Signer, data []byte, flags agent.SignatureFlags) (*ssh.Signature, error) {
	if s.PublicKey().Type() == ssh.KeyAlgoRSA {
		if as, ok := s.(ssh.AlgorithmSigner); ok {
			switch {
			case flags&agent.SignatureFlagRsaSha512 != 0:
				return as.SignWithAlgorithm(rand.Reader, data, ssh.KeyAlgoRSASHA512)
			case flags&agent.SignatureFlagRsaSha256 != 0:
				return as.SignWithAlgorithm(rand.Reader, data, ssh.KeyAlgoRSASHA256)
			}
		}
	}
	return s.Sign(rand.Reader, data)
}

// ---- The kakel borrowing ----

// netLentKnow takes, on the program's goroutine, the keys the others
// lend now, from the copy held, and the connections to ask them by.
// With changed, the roster changed too, and each connection signs in by
// the roster as it is now.
func (a *app) netLentKnow(changed bool) {
	m := a.net.m
	if m == nil || !m.Joined() {
		return
	}
	b := &a.net.borrow
	lent := m.Lent()
	if b.links == nil {
		b.links = map[string]*portLink{}
	}
	for device, l := range b.links {
		if _, still := lent[device]; still && !changed {
			continue
		}
		if _, still := lent[device]; !still {
			l.close()
			delete(b.links, device)
			continue
		}
		if sign, through, err := a.netReach(device); err == nil {
			l.signWith(sign, through)
		} else {
			l.close()
			delete(b.links, device)
		}
	}
	out := map[string][]lentSource{}
	for device, keys := range lent {
		l := b.links[device]
		if l == nil {
			sign, through, err := a.netReach(device)
			if err != nil {
				continue
			}
			l = &portLink{shown: a.netPortKakelName(device)}
			l.signWith(sign, through)
			b.links[device] = l
		}
		for _, k := range keys {
			pk, comment, err := k.Public()
			if err != nil {
				continue
			}
			// Every kakel lending a key keeps it, so one closed leaves the
			// others to ask.
			blob := string(pk.Marshal())
			out[blob] = append(out[blob], lentSource{device: device, name: l.shown, pub: pk, comment: comment, link: l})
		}
	}
	for _, srcs := range out {
		slices.SortFunc(srcs, func(x, y lentSource) int { return strings.Compare(x.device, y.device) })
	}
	b.lent.Store(&out)
}

// netBorrowOnline copies, on the program's goroutine, which kakels the
// relays say are online, for the agent sockets to ask those first.
func (a *app) netBorrowOnline(now map[string]bool) {
	on := maps.Clone(now)
	a.net.borrow.online.Store(&on)
}

// lendOrder is the order to ask the kakels lending one key in: those
// online first, by the relays or by a connection open now, then the one
// that last answered, then by device ID, so every look picks the same.
func (a *app) lendOrder(srcs []lentSource) []lentSource {
	var online map[string]bool
	if p := a.net.borrow.online.Load(); p != nil {
		online = *p
	}
	b := &a.net.borrow
	b.mu.Lock()
	answered := maps.Clone(b.answered)
	b.mu.Unlock()
	on := func(s lentSource) bool { return online[s.device] || s.link.open() }
	out := slices.Clone(srcs)
	slices.SortStableFunc(out, func(x, y lentSource) int {
		if ox, oy := on(x), on(y); ox != oy {
			if ox {
				return -1
			}
			return 1
		}
		if c := answered[y.device].Compare(answered[x.device]); c != 0 {
			return c
		}
		return strings.Compare(x.device, y.device)
	})
	return out
}

// lendAnswered notes that the kakel device answered a request to sign.
func (a *app) lendAnswered(device string) {
	b := &a.net.borrow
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.answered == nil {
		b.answered = map[string]time.Time{}
	}
	b.answered[device] = time.Now()
}

// lentList are the keys the others lend now, each with every kakel
// lending it.
func (a *app) lentList() map[string][]lentSource {
	if p := a.net.borrow.lent.Load(); p != nil {
		return *p
	}
	return nil
}

// errRefusedByUser is why a sign-in was refused when the user of the
// kakel lending the key said Refuse: the others lending it are not
// asked then.
var errRefusedByUser = errors.New("refused")

// borrowSign asks the kakels lending a key, srcs, to sign data, flags
// picking the RSA hash, for a program here signing in to host, with what
// OpenSSH's session-bind said, nil for none. It asks them one at a time
// in lendOrder's order, and asks the next when one can't be reached or
// won't sign, but not when its user refused. It runs off the program's
// goroutine, and waits while a kakel lending asks its user.
func (a *app) borrowSign(srcs []lentSource, data []byte, flags agent.SignatureFlags, host string, bind []byte) (*ssh.Signature, error) {
	if len(srcs) == 0 {
		return nil, errors.New("no kakel lends that key now")
	}
	print := ssh.FingerprintSHA256(srcs[0].pub)
	var whys []string
	for _, src := range a.lendOrder(srcs) {
		sig, err := a.borrowSignFrom(src, data, flags, host, bind)
		if err == nil {
			return sig, nil
		}
		if errors.Is(err, errRefusedByUser) {
			log.Printf("network: %s refused to sign with %s: its user said Refuse, so no other kakel is asked", src.name, print)
			return nil, err
		}
		log.Printf("network: %s didn't sign with %s: %v", src.name, print, err)
		whys = append(whys, err.Error())
	}
	return nil, errors.New(strings.Join(whys, "; "))
}

// borrowSignFrom asks the kakel lending src to sign, as borrowSign does.
// An error that wraps errRefusedByUser says its user refused.
func (a *app) borrowSignFrom(src lentSource, data []byte, flags agent.SignatureFlags, host string, bind []byte) (*ssh.Signature, error) {
	reach, cancelReach := context.WithTimeout(a.ctx, lendReach)
	conn, err := src.link.dialLent(reach)
	cancelReach()
	if err != nil {
		return nil, fmt.Errorf("%s, which lends the key, can't be reached: %w", src.name, err)
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithTimeout(a.ctx, lendWait)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	ag := agent.NewClient(conn)
	if host != "" {
		if _, err := ag.Extension(signInToKind, ssh.Marshal(signInTo{Host: host})); err != nil && !errors.Is(err, agent.ErrExtensionUnsupported) {
			return nil, fmt.Errorf("%s: %w", src.name, err)
		}
	}
	if bind != nil {
		if _, err := ag.Extension(sessionBind, bind); err != nil && !errors.Is(err, agent.ErrExtensionUnsupported) {
			return nil, fmt.Errorf("%s: %w", src.name, err)
		}
	}
	sig, err := ag.SignWithFlags(src.pub, data, flags)
	if err == nil {
		a.lendAnswered(src.device)
		return sig, nil
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%s didn't answer in %v", src.name, lendWait)
	}
	// An agent says only that it failed: the kakel lending says why when
	// asked, and whether its user refused.
	if raw, werr := ag.Extension(whyKind, nil); werr == nil && len(raw) > 0 {
		var why refusal
		if ssh.Unmarshal(raw[1:], &why) == nil {
			a.lendAnswered(src.device)
			w := plainHost(why.Why)
			if why.ByUser {
				return nil, fmt.Errorf("%s: %w: %s", src.name, errRefusedByUser, w)
			}
			return nil, fmt.Errorf("%s: refused: %s", src.name, w)
		}
	}
	return nil, fmt.Errorf("%s: %w", src.name, err)
}

// dialLent opens a channel to the keys the kakel lends. A connection
// found gone is made again, once.
func (l *portLink) dialLent(ctx context.Context) (net.Conn, error) {
	for try := 0; ; try++ {
		win, err := l.window(ctx)
		if err != nil {
			return nil, err
		}
		c, err := win.OpenLent(ctx)
		if errors.Is(err, serve.ErrDisconnected) && try == 0 && ctx.Err() == nil {
			_ = win.Close()
			l.drop(win)
			continue
		}
		return c, err
	}
}

// open reports whether the link has a connection open now.
func (l *portLink) open() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.win != nil
}
