package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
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
	// lent are the keys lent, by their public key's bytes, for the
	// agent sockets' goroutines to read.
	lent atomic.Pointer[map[string]lentSource]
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
// kakel lending a key to sign.
var (
	lendGrant   = 10 * time.Minute
	lendAskWait = 2 * time.Minute
	lendWait    = 3 * time.Minute
)

// The words of the question's answers.
const (
	lendAllow    = "Allow"
	lendAllow10  = "Allow for 10 minutes"
	lendRefuse   = "Refuse"
	signInToKind = "sign-in-to@kakel"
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
			log.Printf("network: hung up on %s, which no longer borrows this kakel's keys", c.Name)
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
		if mode == "" {
			// A key lent to nobody keeps no grant either.
			a.net.lend.mu.Lock()
			for k := range a.net.lend.grants {
				if strings.HasSuffix(k, "\x00"+print) {
					delete(a.net.lend.grants, k)
				}
			}
			a.net.lend.mu.Unlock()
		}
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
// private key files in ~/.ssh whose public key reads.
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
// .pub beside it, or from the file itself when it has no passphrase.
func publicOfFile(file string) (ssh.PublicKey, string, bool) {
	if raw, err := os.ReadFile(file + ".pub"); err == nil {
		if pk, comment, _, _, err := ssh.ParseAuthorizedKey(raw); err == nil {
			return pk, comment, true
		}
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, "", false
	}
	s, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		return nil, "", false
	}
	return s.PublicKey(), filepath.Base(file), true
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
}

// refuse logs what was refused and why, and is the error said back.
func (l *lender) refuse(what, why string) error {
	log.Printf("network: refused %s, asked by %s: %s", what, l.name, why)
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
	hostKey := ""
	if bind != nil && bytes.Equal(bind.Session, agentsock.SignInSession(data)) {
		hostKey = ssh.FingerprintSHA256(bind.HostKey)
	}
	if host == "" {
		host = "a machine"
		if hostKey != "" {
			host += " with the host key " + hostKey
		}
	}
	grant := string(l.key.Marshal()) + "\x00" + print
	if choice.Mode == netmember.LendAsk && !l.a.lendGranted(grant) {
		allow, ten, why := l.a.lendAsk(l.name, host, user, name, print, hostKey)
		if !allow {
			return nil, l.refuse(fmt.Sprintf("signing in to %s as %s with %s", host, user, name), why)
		}
		if ten {
			l.a.lendGrantFor(grant)
		}
	}
	sig, err := l.a.lendSign(key, data, flags)
	if err != nil {
		log.Printf("network: couldn't sign in to %s as %s with %s (%s) for %s: %v", host, user, name, print, l.name, err)
		return nil, err
	}
	log.Printf("network: %s signed in to %s as %s with %s (%s), lent by this kakel", l.name, host, user, name, print)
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

// lendAsk asks the user whether the kakel called who may sign in to host
// as user with the key called name, fingerprint print, and reports
// whether they allowed it, whether for 10 minutes, and otherwise why
// not. It rings as an agent's ask does until the user has seen it. It
// runs off the program's goroutine.
func (a *app) lendAsk(who, host, user, name, print, hostKey string) (allow, ten bool, why string) {
	if a.opts.serve.on {
		return false, false, "this kakel runs without a window, so nobody is there to ask: lend the key Without asking, or from a kakel with a window"
	}
	facts := []AskFact{{Label: "Key", Name: name, Note: print}}
	if hostKey != "" {
		facts = append(facts, AskFact{Label: "Host key of " + host, Name: hostKey, Note: "as " + who + " saw it"})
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
		Small: []string{who + " says where it signs in to; this kakel can't check the name. It signs only this sign-in, " +
			"and your key stays here."},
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
			return false, false, "you refused it"
		}
		return true, firstAnswer(ans) == lendAllow10, ""
	case <-time.After(lendAskWait):
		a.toLoop(func() { a.dropAsk(id) })
		return false, false, fmt.Sprintf("nobody answered in %v", lendAskWait)
	case <-a.ctx.Done():
		return false, false, "this kakel is closing"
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
	out := map[string]lentSource{}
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
			// The first kakel to lend a key keeps it, by device ID, so
			// every look picks the same one.
			if have, ok := out[string(pk.Marshal())]; ok && have.device < device {
				continue
			}
			out[string(pk.Marshal())] = lentSource{device: device, name: l.shown, pub: pk, comment: comment, link: l}
		}
	}
	b.lent.Store(&out)
}

// lentList are the keys the others lend now.
func (a *app) lentList() map[string]lentSource {
	if p := a.net.borrow.lent.Load(); p != nil {
		return *p
	}
	return nil
}

// borrowSign asks the kakel lending src to sign data, flags picking the
// RSA hash, for a program here signing in to host, with what OpenSSH's
// session-bind said, nil for none. It runs off the program's goroutine,
// and waits while the kakel lending asks its user.
func (a *app) borrowSign(src lentSource, data []byte, flags agent.SignatureFlags, host string, bind []byte) (*ssh.Signature, error) {
	ctx, cancel := context.WithTimeout(a.ctx, lendWait)
	defer cancel()
	conn, err := src.link.dialLent(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s, which lends the key, can't be reached: %w", src.name, err)
	}
	defer func() { _ = conn.Close() }()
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
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%s didn't answer in %v", src.name, lendWait)
		}
		return nil, fmt.Errorf("%s: %w", src.name, err)
	}
	return sig, nil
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
