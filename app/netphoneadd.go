package app

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/secrets"
)

// Add a phone (review/phones-plan.md, issue 9): a page that walks the
// user through putting a phone on the network with the stock WireGuard
// app. Its first step names the phone and tries each relay's tunnel,
// from the internet and from here. Then each relay's code shows, one at
// a time, until the phone's handshake with that relay is heard; and last
// the start page's link.
//
// The phone's private key is made here. It goes in the secrets, under
// the phone's ID, before anything is signed, and in the codes shown; it
// is in no log line, no error and no other file, and the page forgets
// it as it closes.

// The intents of Add a phone.
type (
	// NetworkPhoneAdd opens Add a phone, once the secrets are unlocked.
	NetworkPhoneAdd struct{}
	// NetworkPhoneHost gives the public name or address phones reach the
	// relay at Relay by, when its own address is not public.
	NetworkPhoneHost struct{ Relay, Host string }
	// NetworkPhoneTry tries every relay again.
	NetworkPhoneTry struct{}
	// NetworkPhoneNext goes on from the step Step: from the first, where
	// Name is the phone's name, by adding the phone and showing its first
	// code. A step the page has left already is no click of now.
	NetworkPhoneNext struct {
		Step int
		Name string
	}
	// NetworkPhoneDone closes Add a phone.
	NetworkPhoneDone struct{}
	// NetworkRelayWireGuard puts the WireGuard key of the relay at Relay
	// in the network, from the Relays section.
	NetworkRelayWireGuard struct{ Relay string }
)

// NetPhone is a phone in the network.
type NetPhone struct {
	ID, Name string
	// KeptBy is the kakel whose secrets keep its key, by name, and Here
	// says it is this one.
	KeptBy string
	Here   bool
}

// What a NetRelay's WireGuard is, as its row says.
const (
	// NetWGWaits says the relay runs WireGuard, and its key is not in
	// the network yet.
	NetWGWaits = "waits"
	// NetWGIn says its key is in the network.
	NetWGIn = "in"
)

// NetPhoneAdd is Add a phone as it stands.
type NetPhoneAdd struct {
	// Seq counts the times the page was opened.
	Seq uint64
	// Step is the step shown: 0 the name and the tests, then one for
	// each code, and last the start page. Steps are their labels.
	Step  int
	Steps []NetPhoneStep
	// Name is the phone's, once it is added.
	Name string
	// Relays are the network's relays, with how each one's tunnel did.
	Relays []NetPhoneRelay
	// Why says what keeps the first code from showing, "" for nothing.
	Why string
	// Again says a line has something to try again.
	Again bool
	// Code is the code this step shows; its Text is empty at step 0.
	Code NetPhoneCode
}

// NetPhoneStep is one step of Add a phone: what it is called, and
// whether the phone reached that relay.
type NetPhoneStep struct {
	Label string
	Done  bool
}

// NetPhoneRelay is a relay in the first step of Add a phone.
type NetPhoneRelay struct {
	// Address is the relay's, and Name what it is called.
	Address, Name string
	// Says is what there is to say of the relay itself, when it can't be
	// tried: it can't be reached, or runs no WireGuard.
	Says NetPhoneLine
	// AskHost says the relay's address is not public, so a name or
	// address phones reach it by is asked for; Host is the one given, and
	// HostProblem what is wrong with it. HostProblems counts those.
	AskHost      bool
	Host         string
	HostProblem  string
	HostProblems uint64
	// Outside is how its tunnel answers from the internet, and Here from
	// the network this kakel is on.
	Outside, Here NetPhoneLine
}

// NetPhoneLine is a line of a relay's, and its tone: "" while nothing is
// known yet, "good", "bad", or "unsure". An empty line is not shown.
type NetPhoneLine struct{ Text, Tone string }

// NetPhoneCode is the code a step of Add a phone shows.
type NetPhoneCode struct {
	// Start says it is the start page's link, the last step, and not a
	// tunnel.
	Start bool
	// Text is what the code holds.
	Text NetPhoneText
	// Relay is what the tunnel's relay is called, and Tunnel the name to
	// type for it in the WireGuard app.
	Relay, Tunnel string
	// Reached says the phone's handshake with the relay was heard.
	Reached bool
	// First says it is the network's first relay, the user's own box,
	// and Others the relays after it.
	First  bool
	Others []string
	// Carries are the services the relay carries now, as "SSH on nas",
	// and SSH says one of them is SSH.
	Carries []string
	SSH     bool
}

// NetPhoneText is the text of a phone's code, which holds its private
// key: printed or logged, by itself or in what holds it, it says nothing
// of it.
type NetPhoneText struct{ read func() string }

// HidePhoneText is text as a NetPhoneText.
func HidePhoneText(text string) NetPhoneText { return NetPhoneText{func() string { return text }} }

// Text is the code's text, for its QR code alone.
func (t NetPhoneText) Text() string {
	if t.read == nil {
		return ""
	}
	return t.read()
}

func (NetPhoneText) String() string { return "(a phone's code)" }

// phoneStart is the start page's address in the tunnel, as its code
// holds it.
const phoneStart = "http://10.98.99.1"

var (
	// phoneTickHold is how long the tick shows before the page slides on
	// to the next code. The relay tells of a handshake within a second.
	phoneTickHold = 800 * time.Millisecond
	// phoneAskWithin is how long a relay is given to say whether it runs
	// WireGuard.
	phoneAskWithin = 10 * time.Second
	// phoneTurnEvery is how often a relay that had too many tests at once
	// is asked again, and phoneTurnWithin for how long: a test lasts a
	// minute on the relay.
	phoneTurnEvery, phoneTurnWithin = 3 * time.Second, 75 * time.Second
)

// phoneHostOf is the host of the relay rl's own address. Tests give
// another: their relays are on this computer.
var phoneHostOf = func(rl network.Relay) string {
	if h, _, err := net.SplitHostPort(rl.Address); err == nil {
		return h
	}
	return rl.Address
}

// phoneHostPrivate reports whether phones on mobile data can't reach the
// relay rl by the host of its own address. It may look the name up, so
// it is never called on the program's goroutine.
func phoneHostPrivate(rl network.Relay) bool { return network.NotPublic(phoneHostOf(rl)) }

// How the relay stands in Add a phone.
type phoneRelayState int

const (
	// phoneAsking waits for the relay to say whether it runs WireGuard.
	phoneAsking phoneRelayState = iota
	// phoneAway couldn't be asked, and phoneNoWG runs none.
	phoneAway
	phoneNoWG
	// phoneOtherKey shows another key than the network has for it.
	phoneOtherKey
	// phoneNeedsHost waits for a public name, and phoneUnsigned for its
	// key to go in the network.
	phoneNeedsHost
	phoneUnsigned
	// phoneIn is in the network, and its tunnel is tried.
	phoneIn
)

// phoneRelay is a relay in Add a phone, on the program's goroutine.
type phoneRelay struct {
	rl           network.Relay
	state        phoneRelayState
	info         relay.WireGuardInfo
	private      bool
	host         string
	hostProblem  string
	hostProblems uint64
	why          string
	// tried says its tunnel was tried since it was looked at, or given
	// its name. tries counts the tests started, so an old one's answer is
	// dropped; outside and here are theirs.
	tried         bool
	tries         int
	outside, here phoneProbe
}

// phoneProbe is how a test of a relay's tunnel stands.
type phoneProbe struct {
	done bool
	// tried says the test ran, and ok that the tunnel answered. by is
	// the relay that tried it, from outside.
	tried, ok bool
	by        string
	// alone says no other relay is there to try it from outside, and why
	// what kept the test from running.
	alone bool
	why   string
}

// phoneAdding is Add a phone, on the program's goroutine.
type phoneAdding struct {
	seq    uint64
	ctx    context.Context
	cancel context.CancelFunc
	relays []*phoneRelay
	step   int
	// turn holds one test from outside at a time: a relay runs one for a
	// kakel.
	turn chan struct{}
	// The phone, once it is in the network, its private key, and the
	// addresses of the relays it has a code for.
	phone network.Phone
	name  string
	key   NetPhoneText
	codes []string
	// reached are the relays whose tick showed, by address.
	reached map[string]bool
}

// errPhoneNoTurn says a relay held as many tests as it may all along.
var errPhoneNoTurn = errors.New("it has too many tests running; try again in a minute")

// handleNetworkPhones carries out an intent about phones, and reports
// whether it was one.
func (a *app) handleNetworkPhones(in any) bool {
	switch in := in.(type) {
	case NetworkPhoneAdd:
		a.phoneAdd()
	case NetworkPhoneHost:
		a.phoneHost(in.Relay, in.Host)
	case NetworkPhoneTry:
		if add := a.net.adding; add != nil && add.step == 0 && a.net.busy == "" {
			a.phoneLook(add)
		}
	case NetworkPhoneNext:
		a.phoneNext(in)
	case NetworkPhoneDone:
		a.phoneDone()
	case NetworkRelayWireGuard:
		a.relayWireGuard(in.Relay)
	default:
		return false
	}
	return true
}

// phoneAdd opens Add a phone, with the secrets unlocked first: the key
// it makes goes there, and the admin key is there.
func (a *app) phoneAdd() {
	const what = "Couldn't add a phone"
	m := a.net.m
	if a.net.adding != nil || a.net.busy != "" || m == nil {
		return
	}
	if !m.Joined() || a.net.info.AdminItem == "" {
		a.failed(what, "Only a laptop or desktop holding the network's admin key adds phones.")
		return
	}
	a.withSecrets(what, func(v *secrets.Vault) error {
		if a.net.m != m || a.net.adding != nil {
			return nil
		}
		if _, err := a.netAdminKey(v); err != nil {
			return err
		}
		ctx, cancel := context.WithCancel(a.net.ctx)
		a.net.phoneAdds++
		add := &phoneAdding{seq: a.net.phoneAdds, ctx: ctx, cancel: cancel, turn: make(chan struct{}, 1), reached: map[string]bool{}}
		a.net.adding = add
		a.netProblem("phone", nil)
		a.phoneLook(add)
		return nil
	})
}

// phoneDone closes Add a phone, and forgets the key it showed.
func (a *app) phoneDone() {
	add := a.net.adding
	if add == nil {
		return
	}
	add.cancel()
	a.net.adding = nil
	a.showNetwork()
}

// phonePaneClosed closes Add a phone with the Settings pane it shows on,
// so no code waits there to show again.
func (a *app) phonePaneClosed(kind string) {
	if kind == KindSettings && a.net.adding != nil {
		a.phoneDone()
	}
}

// onAdding runs do on the program's goroutine while add is still open.
func (a *app) onAdding(add *phoneAdding, do func()) {
	select {
	case a.events <- func() {
		if a.net.adding == add {
			do()
			a.showNetwork()
		}
	}:
	case <-add.ctx.Done():
	}
}

// phoneLook asks every relay whether it runs WireGuard, puts each key
// the network lacks in it, every relay given that version, and then
// tries each tunnel.
func (a *app) phoneLook(add *phoneAdding) {
	m, r := a.net.m, a.net.roster
	if m == nil || r == nil {
		return
	}
	was := add.relays
	add.relays = nil
	for _, rl := range r.Relays {
		pr := &phoneRelay{rl: rl}
		for _, old := range was {
			if old.rl.Address == rl.Address {
				// A host asked for stays asked for, to be changed.
				pr.private, pr.host = old.private, old.host
			}
		}
		add.relays = append(add.relays, pr)
	}
	a.showNetwork()
	rls := slices.Clone(r.Relays)
	go func() {
		type found struct {
			info    relay.WireGuardInfo
			err     error
			private bool
		}
		out := make([]found, len(rls))
		done := make(chan struct{})
		for i, rl := range rls {
			go func() {
				defer func() { done <- struct{}{} }()
				ctx, cancel := context.WithTimeout(add.ctx, phoneAskWithin)
				defer cancel()
				c := m.ClientOf(rl)
				defer c.Close()
				if out[i].info, out[i].err = c.WireGuard(ctx); out[i].err != nil {
					return
				}
				if rl.WireGuard != nil && rl.WireGuard.Host != "" {
					out[i].private = network.NotPublic(rl.WireGuard.Host)
				} else {
					out[i].private = phoneHostPrivate(rl)
				}
			}()
		}
		for range rls {
			<-done
		}
		a.onAdding(add, func() {
			for i, f := range out {
				pr := a.phoneRelayAt(add, rls[i].Address)
				if pr == nil {
					continue
				}
				a.phoneFound(pr, f.info, f.err, f.private)
			}
			a.phoneSign(add)
		})
	}()
}

// phoneRelayAt is the relay at addr in add, or nil.
func (a *app) phoneRelayAt(add *phoneAdding, addr string) *phoneRelay {
	for _, pr := range add.relays {
		if pr.rl.Address == addr {
			return pr
		}
	}
	return nil
}

// phoneFound takes what the relay pr said of its WireGuard, and whether
// its host is one phones can't reach.
func (a *app) phoneFound(pr *phoneRelay, info relay.WireGuardInfo, err error, private bool) {
	var status *relay.NetStatusError
	wg := pr.rl.WireGuard
	switch {
	case errors.As(err, &status) && status.Status == http.StatusNotFound:
		pr.state = phoneNoWG
		log.Printf("network: the relay at %s runs no WireGuard, so phones can't use it", pr.rl.Address)
	case err != nil:
		pr.state, pr.why = phoneAway, err.Error()
		log.Printf("network: ask the relay at %s for its WireGuard key: %v", pr.rl.Address, err)
	case wg != nil && len(wg.Key) > 0 && string(wg.Key) != string(info.Key):
		pr.state = phoneOtherKey
		log.Printf("network: the relay at %s has another WireGuard key than the network has for it", pr.rl.Address)
	case private:
		pr.info, pr.private, pr.state = info, true, phoneNeedsHost
	case !wg.LiveWG() || wg.Port != info.Port:
		pr.info, pr.state = info, phoneUnsigned
	default:
		pr.info, pr.state = info, phoneIn
	}
}

// phoneSign puts in the network the key of each relay waiting for it,
// each in a roster version of its own, has every relay take them, and
// tries every tunnel not tried yet.
func (a *app) phoneSign(add *phoneAdding) {
	var rls []*phoneRelay
	for _, pr := range add.relays {
		if pr.state == phoneUnsigned {
			rls = append(rls, pr)
		}
	}
	if len(rls) == 0 {
		a.phoneTryAll(add)
		return
	}
	type put struct {
		addr string
		wg   network.RelayWG
	}
	var puts []put
	for _, pr := range rls {
		wg := network.RelayWG{Key: pr.info.Key, Port: pr.info.Port, Host: pr.host}
		if pr.host == "" && pr.rl.WireGuard != nil {
			wg.Host = pr.rl.WireGuard.Host
		}
		puts = append(puts, put{pr.rl.Address, wg})
	}
	a.netWithAdmin("Couldn't add the relay's WireGuard key", "Adding the relays' WireGuard keys to the network…",
		func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
			for _, p := range puts {
				if err := m.SetRelayWireGuard(ctx, admin, p.addr, p.wg); err != nil {
					return err
				}
			}
			if err := m.EveryRelayHolds(ctx); err != nil {
				// The phone isn't added while this stands; a test of the
				// others can still say something.
				log.Printf("network: the relays' WireGuard keys: %v", err)
			}
			return nil
		}, func(err error) {
			if a.net.adding != add {
				return
			}
			if err != nil {
				for _, pr := range rls {
					pr.state, pr.why = phoneAway, err.Error()
				}
				log.Printf("network: couldn't put the relays' WireGuard keys in the network: %v", err)
			} else {
				for _, p := range puts {
					log.Printf("network: the WireGuard key of the relay at %s is in the network, on UDP port %d", p.addr, p.wg.Port)
				}
				for _, pr := range rls {
					pr.state = phoneIn
				}
			}
			a.phoneTryAll(add)
		})
}

// phoneTryAll tries the tunnel of every relay in the network that wasn't
// tried since it was looked at.
func (a *app) phoneTryAll(add *phoneAdding) {
	r, m := a.net.roster, a.net.m
	if r == nil || m == nil {
		return
	}
	for _, pr := range add.relays {
		if i := slices.IndexFunc(r.Relays, func(rl network.Relay) bool { return rl.Address == pr.rl.Address }); i >= 0 {
			pr.rl = r.Relays[i]
		}
	}
	for _, pr := range add.relays {
		if pr.state == phoneIn && !pr.tried {
			a.phoneTry(add, m, pr)
		}
	}
	a.showNetwork()
}

// phoneTry tries the tunnel of pr: from here, as a phone on this network
// would, and from another relay, as a phone on mobile data would.
func (a *app) phoneTry(add *phoneAdding, m *netmember.Member, pr *phoneRelay) {
	pr.tried = true
	pr.tries++
	try, rl := pr.tries, pr.rl
	pr.here, pr.outside = phoneProbe{}, phoneProbe{}
	name := a.phoneRelayName(rl.Address)
	var others []network.Relay
	for _, o := range add.relays {
		if o != pr && o.state != phoneAway {
			others = append(others, o.rl)
		}
	}
	took := func(where string, p phoneProbe, put func(p phoneProbe)) {
		a.onAdding(add, func() {
			if pr.tries != try || a.phoneRelayAt(add, rl.Address) != pr {
				return
			}
			p.done = true
			put(p)
			switch {
			case p.ok:
				log.Printf("network: %s's WireGuard at %s answers %s", name, relay.WGEndpoint(rl), where)
			case p.alone:
			default:
				log.Printf("network: %s's WireGuard at %s doesn't answer %s: %s", name, relay.WGEndpoint(rl), where, p.why)
			}
		})
	}
	go func() {
		took("from this network", a.phoneFromHere(add.ctx, m, rl), func(p phoneProbe) { pr.here = p })
	}()
	go func() {
		took("from outside", a.phoneFromOutside(add, m, rl, others), func(p phoneProbe) { pr.outside = p })
	}()
}

// phonePeer puts a test peer on the relay rl, and is what a probe with
// it needs. The relay removes it after a minute.
func phonePeer(ctx context.Context, m *netmember.Member, rl network.Relay) (relay.WGProbeAsk, error) {
	key, err := netmember.NewWireGuardKey()
	if err != nil {
		return relay.WGProbeAsk{}, err
	}
	c := m.ClientOf(rl)
	defer c.Close()
	var test relay.WGTest
	if err := phoneTurn(ctx, func() (err error) { test, err = c.WGTest(ctx, key.PublicKey().Bytes()); return err }); err != nil {
		return relay.WGProbeAsk{}, err
	}
	return relay.WGProbeAsk{Endpoint: relay.WGEndpoint(rl), Key: rl.WireGuard.Key, Private: key.Bytes(), Addr: test.Addr}, nil
}

// phoneTurn runs ask, a relay's test door, again after a pause while the
// relay says it has too many tests.
func phoneTurn(ctx context.Context, ask func() error) error {
	for end := time.Now().Add(phoneTurnWithin); ; {
		err := ask()
		var status *relay.NetStatusError
		if !errors.As(err, &status) || status.Status != http.StatusTooManyRequests {
			return err
		}
		if time.Now().After(end) || !sleepFor(ctx, phoneTurnEvery) {
			return errPhoneNoTurn
		}
	}
}

// phoneFromHere tries rl's tunnel from this computer.
func (a *app) phoneFromHere(ctx context.Context, m *netmember.Member, rl network.Relay) phoneProbe {
	ask, err := phonePeer(ctx, m, rl)
	if err != nil {
		return phoneProbe{why: err.Error()}
	}
	if err := relay.TryWireGuard(ctx, ask); err != nil {
		return phoneProbe{tried: true, why: err.Error()}
	}
	return phoneProbe{tried: true, ok: true}
}

// phoneFromOutside has the first of others that can try rl's tunnel.
func (a *app) phoneFromOutside(add *phoneAdding, m *netmember.Member, rl network.Relay, others []network.Relay) phoneProbe {
	if len(others) == 0 {
		return phoneProbe{alone: true}
	}
	select {
	case add.turn <- struct{}{}:
		defer func() { <-add.turn }()
	case <-add.ctx.Done():
		return phoneProbe{}
	}
	var last error
	for _, o := range others {
		ask, err := phonePeer(add.ctx, m, rl)
		if err != nil {
			return phoneProbe{why: err.Error()}
		}
		c := m.ClientOf(o)
		var res relay.WGProbeResult
		err = phoneTurn(add.ctx, func() (err error) { res, err = c.WGProbe(add.ctx, ask); return err })
		c.Close()
		if err != nil {
			last = err
			continue
		}
		return phoneProbe{tried: true, ok: res.OK, by: o.Address, why: res.Error}
	}
	return phoneProbe{why: last.Error()}
}

// phoneHost takes the public name or address the user gave for the relay
// at addr: checked to be public, put in the network, and tried.
func (a *app) phoneHost(addr, host string) {
	add := a.net.adding
	if add == nil || add.step != 0 || a.net.busy != "" {
		return
	}
	pr := a.phoneRelayAt(add, addr)
	if pr == nil || !pr.private || pr.state == phoneAsking {
		return
	}
	host = cleanHost(host)
	name := a.phoneRelayName(addr)
	go func() {
		why := phoneHostWhy(name, host)
		a.onAdding(add, func() {
			pr := a.phoneRelayAt(add, addr)
			if pr == nil || a.net.busy != "" {
				return
			}
			pr.hostProblem = why
			if why != "" {
				pr.hostProblems++
				log.Printf("network: the public name of the relay at %s: %s", addr, why)
				return
			}
			pr.host, pr.state, pr.tried = host, phoneUnsigned, false
			a.phoneSign(add)
		})
	}()
}

// cleanHost is the host typed, without spaces, a scheme, a path or a
// port somebody copied with it.
func cleanHost(host string) string {
	host = strings.TrimSpace(host)
	if _, rest, ok := strings.Cut(host, "://"); ok {
		host = rest
	}
	host, _, _ = strings.Cut(host, "/")
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.Trim(host, "[]")
}

// phoneHostWhy says what is wrong with host as where phones reach the
// relay called name, "" for nothing. It may look the name up.
func phoneHostWhy(name, host string) string {
	switch {
	case host == "":
		return "Type " + name + "'s public name or address, as home.example.net."
	case netmember.CheckHost(host) != nil:
		return capital(netmember.CheckHost(host).Error()) + "."
	case network.NotPublic(host):
		return host + " is a private name or address too: a phone on mobile data can't reach it."
	}
	return ""
}

// phoneNext goes on from a step: adds the phone, or shows what comes
// after the code shown.
func (a *app) phoneNext(in NetworkPhoneNext) {
	add := a.net.adding
	if add == nil || in.Step != add.step || a.net.busy != "" {
		return
	}
	if add.step > 0 {
		if add.step <= len(add.codes) {
			add.step++
			a.showNetwork()
		}
		return
	}
	name := strings.TrimSpace(in.Name)
	a.netProblem("phone", nil)
	if err := a.net.m.NewPhoneName(name); err != nil {
		a.netProblem("phone", err)
		return
	}
	if why := a.phoneWaits(add); why != "" {
		a.netProblem("phone", errors.New(why))
		return
	}
	a.phoneMake(add, name)
}

// phoneWaits says what keeps the phone from being added, "" for
// nothing.
func (a *app) phoneWaits(add *phoneAdding) string {
	in := false
	for _, pr := range add.relays {
		name := a.phoneRelayName(pr.rl.Address)
		switch pr.state {
		case phoneAsking:
			return "Wait for the relays to answer"
		case phoneNeedsHost:
			return "Give " + name + "'s public name or address first"
		case phoneUnsigned:
			return capital(name) + "'s WireGuard key is not in the network yet: try again"
		case phoneIn:
			in = true
		}
	}
	if !in {
		return "No relay runs WireGuard for the phone yet"
	}
	return ""
}

// phoneMake makes the phone called name: its key, kept in the secrets
// first; one roster version with it; and that version on every relay.
// Only then does a code show. When any of it fails nothing stays: the
// phone is taken off again, and its key out of the secrets.
func (a *app) phoneMake(add *phoneAdding, name string) {
	m := a.net.m
	var codes []string
	for _, pr := range add.relays {
		if pr.state == phoneIn {
			codes = append(codes, pr.rl.Address)
		}
	}
	a.withSecrets("Couldn't add "+name, func(v *secrets.Vault) error {
		if a.net.adding != add || add.step != 0 || a.net.busy != "" {
			return nil
		}
		admin, err := a.netAdminKey(v)
		if err != nil {
			return err
		}
		key, err := netmember.NewWireGuardKey()
		if err != nil {
			return err
		}
		id := network.NewID()
		private := base64.StdEncoding.EncodeToString(key.Bytes())
		it, err := v.Put(secrets.Item{Name: "Phone key: " + name, Kind: secrets.PhoneKey, Phone: id,
			Notes: "Opens your network to the phone " + name + "."}, private)
		if err != nil {
			return err
		}
		a.net.busy = "Adding " + name + " to the network…"
		a.showNetwork()
		var phone network.Phone
		a.netStep(func(ctx context.Context) error {
			// A relay that can't take the change now would leave the
			// phone half made, so it is asked before anything is signed.
			if err := m.EveryRelayHolds(ctx); err != nil {
				return err
			}
			var err error
			if phone, err = m.AddPhone(ctx, admin, id, name, key.PublicKey().Bytes()); err == nil {
				err = m.EveryRelayHolds(ctx)
			}
			if err == nil {
				return nil
			}
			if gone := m.RemovePhone(ctx, admin, id); gone != nil {
				return fmt.Errorf("%w. It may still be in the network, with a key nobody holds: %w", err, gone)
			}
			return err
		}, func(err error) {
			a.net.busy = ""
			if a.net.m == m {
				if r, rerr := m.Roster(); rerr == nil {
					a.netKnows(r, m.Names())
				}
			}
			if err != nil {
				a.phoneKeyGone(it.ID)
				a.netProblem("phone", fmt.Errorf("couldn't add %s: %w", name, err))
				return
			}
			log.Printf("network: added the phone %s, at %s", name, phone.Addr)
			go a.netRefresh(a.net.ctx, m, nil, 0)
			if a.net.adding != add {
				// The page closed while the relays took it.
				a.worked("Added "+name, "Its key is in your secrets.", "")
				return
			}
			add.phone, add.name, add.key, add.codes, add.step = phone, name, HidePhoneText(private), codes, 1
		})
		return nil
	})
}

// phoneKeyGone takes the key of a phone that was not added out of the
// secrets.
func (a *app) phoneKeyGone(item string) {
	a.withSecrets("Couldn't take the phone's key out of your secrets", func(v *secrets.Vault) error {
		if err := v.Remove(item); err != nil && !errors.Is(err, secrets.ErrNoSuchItem) {
			return err
		}
		return nil
	})
}

// phonesSeen takes what the relay at addr said of the phones: the tick
// of the code shown comes with the phone's first handshake there, and
// the next code a moment after.
func (a *app) phonesSeen(m *netmember.Member, addr string, phones []relay.PhoneStatus) {
	a.events <- func() {
		add := a.net.adding
		if a.net.m != m || add == nil || add.step == 0 || add.reached[addr] ||
			!slices.ContainsFunc(phones, func(p relay.PhoneStatus) bool { return p.ID == add.phone.ID && p.Handshake > 0 }) {
			return
		}
		add.reached[addr] = true
		log.Printf("network: %s reached %s", add.name, a.phoneRelayName(addr))
		a.showNetwork()
		step := add.step
		if step > len(add.codes) || add.codes[step-1] != addr {
			return
		}
		time.AfterFunc(phoneTickHold, func() {
			a.onAdding(add, func() {
				if add.step == step {
					add.step++
				}
			})
		})
	}
}

// phoneRelayName is what the relay at addr is called.
func (a *app) phoneRelayName(addr string) string {
	if r := a.net.roster; r != nil {
		for i, rl := range r.Relays {
			if rl.Address == addr {
				return r.RelayNames()[i]
			}
		}
	}
	return network.RelayName(network.Relay{Address: addr})
}

// phoneConfig is the WireGuard config of a phone with the private key
// key, for the relay rl: what its code holds.
func phoneConfig(key string, p network.Phone, rl network.Relay, names bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Interface]\nPrivateKey = %s\nAddress = %s/32\n", key, p.Addr)
	if names {
		b.WriteString("DNS = 10.98.99.1\n")
	}
	fmt.Fprintf(&b, "MTU = 1280\n\n[Peer]\nPublicKey = %s\nEndpoint = %s\nAllowedIPs = %s\nPersistentKeepalive = 25\n",
		base64.StdEncoding.EncodeToString(rl.WireGuard.Key), relay.WGEndpoint(rl), network.ServicesRange)
	return b.String()
}

// phonesState are the network's phones, in the roster's order.
func (a *app) phonesState() []NetPhone {
	r := a.net.roster
	if r == nil {
		return nil
	}
	var out []NetPhone
	for _, p := range r.Phones {
		b := a.net.phoneNames[p.ID]
		n := NetPhone{ID: p.ID, Name: b.Name, Here: b.KeptBy == a.net.info.Device}
		if n.Name == "" {
			n.Name = "Phone " + network.IDPrefix(p.ID)
		}
		if b.KeptBy != "" {
			n.KeptBy = a.net.names[b.KeptBy]
		}
		out = append(out, n)
	}
	return out
}

// phoneAddState is Add a phone as the page shows it, nil while it is
// closed.
func (a *app) phoneAddState() *NetPhoneAdd {
	add, r := a.net.adding, a.net.roster
	if add == nil || r == nil {
		return nil
	}
	out := &NetPhoneAdd{Seq: add.seq, Step: add.step, Name: add.name, Steps: []NetPhoneStep{{Label: "Name", Done: add.step > 0}}}
	if add.step == 0 {
		out.Why = a.phoneWaits(add)
	}
	for i, pr := range add.relays {
		name := a.phoneRelayName(pr.rl.Address)
		if add.step == 0 && pr.state != phoneAway && pr.state != phoneNoWG && pr.state != phoneOtherKey {
			out.Steps = append(out.Steps, NetPhoneStep{Label: name})
		}
		l := a.phoneRelayLines(add, i, pr, name)
		out.Again = out.Again || pr.state == phoneAway || pr.state == phoneNoWG || pr.state == phoneUnsigned && a.net.busy == "" ||
			pr.outside.done && !pr.outside.ok && !pr.outside.alone || pr.here.done && !pr.here.ok
		out.Relays = append(out.Relays, l)
	}
	for _, addr := range add.codes {
		out.Steps = append(out.Steps, NetPhoneStep{Label: a.phoneRelayName(addr), Done: add.reached[addr]})
	}
	out.Steps = append(out.Steps, NetPhoneStep{Label: "Start page"})
	if add.step > 0 {
		out.Code = a.phoneCode(add, r)
	}
	return out
}

// phoneCode is the code the step of add shows.
func (a *app) phoneCode(add *phoneAdding, r *network.Roster) NetPhoneCode {
	if add.step > len(add.codes) {
		return NetPhoneCode{Start: true, Text: HidePhoneText(phoneStart)}
	}
	addr := add.codes[add.step-1]
	i := slices.IndexFunc(r.Relays, func(rl network.Relay) bool { return rl.Address == addr })
	if i < 0 || !r.Relays[i].WireGuard.LiveWG() {
		return NetPhoneCode{Relay: a.phoneRelayName(addr)}
	}
	rl, names := r.Relays[i], r.RelayNames()
	c := NetPhoneCode{Text: HidePhoneText(phoneConfig(add.key.Text(), add.phone, rl, r.PhoneNames)),
		Relay: names[i], Tunnel: r.TunnelNames()[i], Reached: add.reached[addr], First: i == 0}
	for j := range r.Relays {
		if j > 0 {
			c.Others = append(c.Others, names[j])
		}
	}
	for _, pa := range r.LivePhoneAddrs() {
		if !pa.Carries(rl.WireGuard.Key) {
			continue
		}
		on := a.net.names[pa.Device]
		if on == "" {
			on = "a kakel no longer here"
		}
		c.Carries = append(c.Carries, pa.Port+" on "+on)
		c.SSH = c.SSH || pa.SSH()
	}
	return c
}

// phoneRelayLines is the relay pr, at i in the network's order and
// called name, as the first step shows it.
func (a *app) phoneRelayLines(add *phoneAdding, i int, pr *phoneRelay, name string) NetPhoneRelay {
	big := capital(name)
	out := NetPhoneRelay{Address: pr.rl.Address, Name: name, AskHost: pr.private, Host: pr.host,
		HostProblem: pr.hostProblem, HostProblems: pr.hostProblems}
	if out.Host == "" && pr.rl.WireGuard != nil {
		out.Host = pr.rl.WireGuard.Host
	}
	switch pr.state {
	case phoneAsking:
		out.Says = NetPhoneLine{Text: "Asking " + name + " whether it runs WireGuard…"}
		return out
	case phoneAway:
		out.Says = NetPhoneLine{Text: big + " can't be set up for phones now: " + pr.why, Tone: "bad"}
		return out
	case phoneNoWG:
		out.Says = NetPhoneLine{Text: big + "'s relay runs no WireGuard, so the phone can't use it. Start it with -wireguard-listen :51820, then try again.", Tone: "unsure"}
		return out
	case phoneOtherKey:
		out.Says = NetPhoneLine{Text: big + "'s WireGuard key is not the one the network has for it, so phones can't use it.", Tone: "bad"}
		return out
	case phoneNeedsHost:
		out.Says = NetPhoneLine{Text: big + "'s address, " + phoneHostOf(pr.rl) + ", is private: a phone on mobile data can't reach it. Give a public name or address that leads to it.", Tone: "unsure"}
		return out
	case phoneUnsigned:
		out.Says = NetPhoneLine{Text: big + " runs WireGuard. Its key goes in the network before it is tried."}
		return out
	}
	port := strconv.Itoa(pr.info.Port)
	o := pr.outside
	switch {
	case !o.done:
		out.Outside = NetPhoneLine{Text: "From outside: trying…"}
	case o.ok:
		out.Outside = NetPhoneLine{Text: fmt.Sprintf("%s answers on UDP %s from outside (%s tried it).", big, port, a.phoneRelayName(o.by)), Tone: "good"}
	case o.alone:
		out.Outside = NetPhoneLine{Text: "There is no other relay to try UDP " + port + " from outside. Try it on mobile data after.", Tone: "unsure"}
	case !o.tried:
		out.Outside = NetPhoneLine{Text: "kakel couldn't try " + name + " from outside: " + o.why + ". Try it on mobile data after.", Tone: "unsure"}
	default:
		fix := "check the router forwards UDP " + port + " to the relay's box."
		if i > 0 {
			fix = "check the server's firewall lets UDP " + port + " in."
		}
		out.Outside = NetPhoneLine{Text: "From the internet, " + big + "'s tunnel can't be reached: " + fix +
			" Until then the phone won't get in by it on mobile data.", Tone: "bad"}
	}
	h := pr.here
	switch {
	case !h.done:
		out.Here = NetPhoneLine{Text: "From this Wi-Fi: trying…"}
	case h.ok && o.ok:
		out.Here = NetPhoneLine{Text: big + " also answers from this Wi-Fi.", Tone: "good"}
	case h.ok:
		out.Here = NetPhoneLine{Text: big + " answers from this Wi-Fi.", Tone: "good"}
	case !h.tried:
		out.Here = NetPhoneLine{Text: "kakel couldn't try " + name + " from this Wi-Fi: " + h.why + ".", Tone: "unsure"}
	default:
		says := "From this Wi-Fi, " + big + "'s tunnel can't be reached"
		if i == 0 && o.ok {
			says += ": the router doesn't send it back in"
		}
		says += "."
		for _, other := range add.relays {
			if other != pr && other.state == phoneIn && (other.here.ok || !other.here.done) {
				says += " On this Wi-Fi the phone will need " + a.phoneRelayName(other.rl.Address) + "."
				break
			}
		}
		out.Here = NetPhoneLine{Text: says, Tone: "bad"}
	}
	return out
}

// relayWireGuardAsk asks the relay rl for its WireGuard key as its
// control socket opens, so its row can say that it runs WireGuard.
func (a *app) relayWireGuardAsk(ctx context.Context, m *netmember.Member, c *relay.NetworkClient, rl network.Relay) {
	if m.Info.Role != network.RoleAdmin {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, phoneAskWithin)
	defer cancel()
	info, err := c.WireGuard(ctx)
	if err != nil {
		info = relay.WireGuardInfo{}
	}
	a.events <- func() {
		if h := a.net.relays[rl.Address]; a.net.m == m && h != nil {
			h.wireGuard = info
			a.showNetwork()
		}
	}
}

// relayWireGuardWords is how rl's WireGuard stands, and its UDP port.
func (a *app) relayWireGuardWords(rl network.Relay) (string, int) {
	if rl.WireGuard.LiveWG() {
		return NetWGIn, rl.WireGuard.Port
	}
	if h := a.net.relays[rl.Address]; h != nil && len(h.wireGuard.Key) > 0 {
		return NetWGWaits, h.wireGuard.Port
	}
	return "", 0
}

// relayWireGuard is Add to the network: the WireGuard key of the relay
// at addr goes in the roster, with a public name asked for when the
// relay's own address is private.
func (a *app) relayWireGuard(addr string) {
	const what = "Couldn't add the relay's WireGuard to the network"
	m, r, h := a.net.m, a.net.roster, a.net.relays[addr]
	if m == nil || r == nil || h == nil || len(h.wireGuard.Key) == 0 || a.net.busy != "" {
		return
	}
	i := slices.IndexFunc(r.Relays, func(rl network.Relay) bool { return rl.Address == addr })
	if i < 0 {
		return
	}
	rl, name := r.Relays[i], a.phoneRelayName(addr)
	go func() {
		host := ""
		if phoneHostPrivate(rl) {
			q := Ask{Title: "Where do phones reach " + name + "?", Icon: "smartphone",
				Text: "The relay's address, " + phoneHostOf(rl) + ", is private: a phone on mobile data can't reach it. " +
					"Give a public name or address that leads to it.",
				Prompts: []string{"Public name or address"}, Yes: "Add to the network"}
			for {
				ans, err := a.ask(a.ctx, q)
				if err != nil || !ans.Yes || len(ans.Answers) == 0 {
					return
				}
				host = cleanHost(ans.Answers[0])
				if q.Problem = phoneHostWhy(name, host); q.Problem == "" {
					break
				}
				log.Printf("network: the public name of the relay at %s: %s", addr, q.Problem)
				q.Values = []string{ans.Answers[0]}
			}
		}
		a.events <- func() {
			if a.net.m != m || a.net.busy != "" {
				return
			}
			port := 0
			a.netWithAdmin(what, "Adding "+name+"'s WireGuard to the network…",
				func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
					// Asked again: the relay may have started with another
					// key or port since.
					c := m.ClientOf(rl)
					info, err := c.WireGuard(ctx)
					c.Close()
					if err != nil {
						return err
					}
					port = info.Port
					if err := m.SetRelayWireGuard(ctx, admin, addr, network.RelayWG{Key: info.Key, Port: info.Port, Host: host}); err != nil {
						return err
					}
					return m.EveryRelayHolds(ctx)
				}, func(err error) {
					if err != nil {
						a.failed(what, err.Error())
						return
					}
					log.Printf("network: the WireGuard key of the relay at %s is in the network, on UDP port %d", addr, port)
					a.worked(capital(name)+"'s WireGuard is in the network", "Phones can use this relay now. Add one under Phones.", "")
				})
			a.showNetwork()
		}
	}()
}
