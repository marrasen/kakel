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
	"net/netip"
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
	// NetworkPhoneFor goes on from the step Computers to the phone's
	// name, or saves What it can use…: Use is which computers it may use
	// (NetUseAll, NetUseOnly or NetUseNone), Only those ticked under Only
	// these, by device ID, and PIN whether a PIN is asked for. Picked are
	// the programs ticked, and Other a port of this computer typed, "" for
	// none, where Other programs asks for them. Each gets an address for
	// phones as the phone is added.
	NetworkPhoneFor struct {
		Use    string
		Only   []string
		PIN    bool
		Picked []NetPhonePick
		Other  string
	}
	// NetworkPhoneForBack goes back from the phone's name to Computers.
	NetworkPhoneForBack struct{}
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
	// says it is this one. Known says its record is here: until it is,
	// nobody here knows who keeps the key.
	KeptBy string
	Here   bool
	Known  bool
	// CutShort says its adding was cut short, so kakel takes it off again.
	CutShort bool
	// Lost says its key is gone, so nobody can show its codes: the kakel
	// that kept it left, or its secrets hold it no more.
	Lost bool
	// Status says this kakel hears from the relays how the phone stands:
	// Through is the relay its last handshake was with, by name, Handshake
	// when, zero for none yet, and Endpoint where it came from. NewKey says
	// its handshakes were all with a key it has no more. Unheard are the
	// relays that haven't said yet, by name.
	Status    bool
	Through   string
	Handshake time.Time
	Endpoint  string
	NewKey    bool
	Unheard   []string
	// Uses says which computers it may use in its browser, as its row says
	// it: "all your computers", "laptop and nas" or "programs only".
	Uses string
	// Kakel says it opens kakel in its browser. Then Unpaired says no
	// browser of it is paired yet, or no PIN chosen where one is asked
	// for; Locked that wrong PINs locked it; OldCode names the hubs whose
	// address for kakel its WireGuard codes lack; and Old the computers it
	// may use whose kakel is too old for that.
	Kakel, Unpaired, Locked bool
	OldCode, Old            []string
}

// What a NetRelay's WireGuard is, as its row says.
const (
	// NetWGWaits says the relay runs WireGuard, and its key is not in
	// the network yet.
	NetWGWaits = "waits"
	// NetWGIn says its key is in the network.
	NetWGIn = "in"
	// NetWGChanged says the relay has another key than the network has for
	// it, so no phone gets in by it.
	NetWGChanged = "changed"
)

// NetPhoneAdd is Add a phone as it stands.
type NetPhoneAdd struct {
	// Seq counts the times the page was opened.
	Seq uint64
	// Step is the step shown: 0 the name and the tests, then one for
	// each code, and last the start page. Steps are their labels, and At
	// is where in them Step is: what the phone is for, when it is asked,
	// is a step of Steps too.
	Step  int
	Steps []NetPhoneStep
	At    int
	// Use asks which computers the phone may use, on the step Computers
	// and in What it can use…, nil on the other steps. For asks what
	// programs it is for, in Use's fold, nil when it isn't asked:
	// something is set up for phones already.
	Use *NetPhoneUse
	For *NetPhoneFor
	// Edit says the page is What it can use…, of a phone in the network.
	Edit bool
	// Pair is the last step, kakel on the phone, nil while it isn't
	// shown, and for a phone that opens no kakel, whose last step is the
	// start page.
	Pair *NetPhonePair
	// Kakel says the phone opens kakel in its browser: its code's step
	// says to keep WireGuard on.
	Kakel bool
	// Name is the phone's, once it is added.
	Name string
	// Title is the page's, and Show says it shows the codes of a phone that
	// is in the network already: there is no name to give, and the phone may
	// have tunnels from before.
	Title string
	Show  bool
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
	// Reaches is the hub the step's code leads to, by name.
	Reaches string
	Done    bool
	// Code says it is a code's step, ticked as the phone gets in.
	Code bool
}

// NetPhoneRelay is a relay in the first step of Add a phone.
type NetPhoneRelay struct {
	// Address is the relay's, and Name what it is called.
	Address, Name string
	// Says is what there is to say of the relay itself, when it can't be
	// tried: it can't be reached, or runs no WireGuard.
	Says NetPhoneLine
	// AskHost says a public name or address phones reach it by is asked
	// for: its own address is not public, or the network holds such a name
	// for it, which may be changed. Host is the one it holds or was given,
	// and HostSays which one phones use now, in words. HostWaits says why
	// none can be given just now. HostProblem is what is wrong with the one
	// given last, and HostProblems counts those.
	AskHost      bool
	Host         string
	HostSays     string
	HostWaits    string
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
	// Carries are the services the relay carries now, as "SSH on nas",
	// and SSH says one of them is SSH.
	Carries []string
	SSH     bool
	// Home says what the code at home is for, "" for a code that works
	// from anywhere.
	Home string
	// Again says the phone has scanned this code before, without the
	// hub's address for kakel: its tunnel is to be deleted first.
	Again bool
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
	// phoneAskAgain is how long after a relay didn't answer that it is
	// asked again.
	phoneAskAgain = 15 * time.Second
	// phoneTurnEvery is how often a relay that had too many tests at once
	// is asked again, and phoneTurnWithin for how long: a test lasts a
	// minute on the relay.
	phoneTurnEvery, phoneTurnWithin = 3 * time.Second, 75 * time.Second
	// phoneHereWithin is how long Show the code waits for a hub's tunnel
	// to be tried from here.
	phoneHereWithin = 10 * time.Second
)

// phoneHostOf is the host of the relay rl's own address, "" for a hub
// with no public name: its made-up name is never looked up nor given to
// a phone. Tests give another: their relays are on this computer.
var phoneHostOf = func(rl network.Relay) string {
	if rl.Hub != nil && len(rl.Hub.Hosts) > 0 {
		return rl.Hub.Hosts[0]
	}
	if network.MadeUp(rl.Address) {
		return ""
	}
	if h, _, err := net.SplitHostPort(rl.Address); err == nil {
		return h
	}
	return rl.Address
}

// phoneHostPrivate reports whether phones on mobile data can't reach the
// relay rl by the host of its own address. It may look the name up, so
// it is never called on the program's goroutine.
func phoneHostPrivate(rl network.Relay) bool { return network.NotPublic(phoneHostOf(rl)) }

// phoneHostWords says why phones on mobile data can't reach the relay rl,
// called big, by its own address, up to the colon: "Home's address,
// 192.168.1.5, is private", or for a hub with no public name "Home is at
// UDP port 51820 at home, with no public name".
func phoneHostWords(big string, rl network.Relay) string {
	if host := phoneHostOf(rl); host != "" {
		return big + "'s address, " + host + ", is private"
	}
	return big + " is at " + rl.Where() + ", with no public name"
}

// How the relay stands in Add a phone.
type phoneRelayState int

const (
	// phoneAsking waits for the relay to say whether it runs WireGuard.
	phoneAsking phoneRelayState = iota
	// phoneAway couldn't be asked, and phoneNoWG runs none.
	phoneAway
	phoneNoWG
	// phoneRefused answered, and can't be used for why.
	phoneRefused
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
	rl      network.Relay
	state   phoneRelayState
	info    relay.WireGuardInfo
	private bool
	host    string
	// port is the port typed after host, which phones don't use.
	port         string
	hostProblem  string
	hostProblems uint64
	why          string
	// tried says its tunnel was tried since it was looked at, or given
	// its name. tries counts the tests started, so an old one's answer is
	// dropped; outside and here are theirs.
	tried         bool
	tries         int
	outside, here phoneProbe
	// waited says its tunnel was tried from here for phoneHereWithin
	// without an answer: the page goes on as if it had failed.
	waited bool
	// home is where a hub answers on the LAN at home, host:port, as its
	// code at home holds it; "" for a relay that is no hub, or one whose
	// address at home this kakel doesn't know.
	home string
}

// phoneProbe is how a test of a relay's tunnel stands.
type phoneProbe struct {
	done bool
	// tried says the test ran, and ok that the tunnel answered. by is
	// the relay that tried it, from outside.
	tried, ok bool
	by        string
	// alone says the network has no other relay to try it from outside, and
	// away names those it has that can't be reached. why is what kept the
	// test from running.
	alone bool
	away  string
	why   string
	// noName says the host's name has no address, where it was tried.
	noName bool
}

// held is the public name the network holds for the relay, "" for none.
func (pr *phoneRelay) held() string {
	if pr.rl.WireGuard == nil {
		return ""
	}
	return pr.rl.WireGuard.Host
}

// asksHost reports whether a public name is asked for, or may be changed.
func (pr *phoneRelay) asksHost() bool { return pr.private || pr.held() != "" }

// takesHost reports whether the relay's own answer is in, so that a name
// given for it can be signed with its key.
func (pr *phoneRelay) takesHost() bool {
	return pr.state == phoneNeedsHost || pr.state == phoneUnsigned || pr.state == phoneIn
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
	codes []phoneCodeAt
	// reached are the codes whose tick showed, by step.
	reached map[int]bool
	// asksFor says the first step asks what the phone is for, forPassed
	// that the page went on from it to the name, and forDone that the
	// ports picked there, forPicked and forOther, have their addresses.
	asksFor, forPassed, forDone bool
	forPicked                   []NetPhonePick
	forOther                    string
	// forWorks says a step that makes some of what the phone is for, or
	// the phone, is under way: what follows that takes it back, by the note
	// in net.phoneFor, when the phone isn't added.
	forWorks bool
	// title is the page's. show says it shows the codes of a phone in the
	// network already (phoneOpen), and straight that it goes on to them by
	// itself once every relay is in order. known are the phone's last
	// handshakes as it opened, by relay: the tick needs a newer one.
	// rekeyed says the phone was just given the key the codes hold.
	title                   string
	show, straight, rekeyed bool
	known                   map[string]int64
	// use is what the step Computers asks (netphoneuse.go), and edit says
	// the page is What it can use… of the phone in the network.
	use  phoneUse
	edit bool
	// kakelIn are the hubs' addresses for kakel that the codes shown send
	// into their tunnels, and again the codes' steps shown again for one
	// the phone scanned before without it.
	kakelIn []netip.Addr
	again   map[int]bool
	// ticked are the hubs ticked to show kakel as the phone was added, by
	// name: its last step says so.
	ticked []string
	// pair is the pairing of the last step, nil while none is open, and
	// pairHub the hub its code goes through, by Address.
	pair    *phonePair
	pairHub string
	// pairing says the secrets are being opened for the pairing.
	pairing bool
}

// errPhoneNoTurn says a relay held as many tests as it may all along.
var errPhoneNoTurn = errors.New("it has too many tests running; try again in a minute")

// handleNetworkPhones carries out an intent about phones, and reports
// whether it was one.
func (a *app) handleNetworkPhones(in any) bool {
	switch in := in.(type) {
	case NetworkPhoneAdd:
		a.stepsPast()
		a.phoneAdd()
	case NetworkPhoneHost:
		a.phoneHost(in.Relay, in.Host)
	case NetworkPhoneTry:
		if add := a.net.adding; add != nil && add.step == 0 && a.net.busy == "" {
			a.phoneLook(add)
		}
	case NetworkPhoneNext:
		a.phoneNext(in)
	case NetworkPhoneFor:
		a.phoneForNext(in)
	case NetworkPhoneForBack:
		if add := a.net.adding; add != nil && !add.show && !add.edit && add.step == 0 && a.net.busy == "" && !add.forWorks && !add.forDone {
			add.forPassed = false
			a.netProblem("phone", nil)
			if add.asksFor {
				a.phoneForUndo(add)
			}
		}
	case NetworkPhoneUse:
		a.phoneUseOpen(in.ID)
	case NetworkPhoneUnlock:
		a.phoneUnlock(in.ID)
	case NetworkKakelHub:
		a.kakelHubTick(in.Relay, in.On)
	case NetworkPhoneCodeAgain:
		a.phoneCodeAgain()
	case NetworkPhoneDone:
		a.phoneDone()
		a.phoneForSweep()
		a.phoneShowQueued()
	case NetworkPhoneRename:
		a.phoneRename(in.ID)
	case NetworkPhoneCodes:
		a.phoneCodesAgain(in.ID)
	case NetworkPhoneNewKey:
		a.phoneNewKey(in.ID)
	case NetworkPhoneRemove:
		a.phoneRemove(in.ID)
	case NetworkRelayKeyChanged:
		a.relayKeyChanged(in.Relay)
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
		add := &phoneAdding{title: "Add a phone", seq: a.net.phoneAdds, ctx: ctx, cancel: cancel, turn: make(chan struct{}, 1),
			reached: map[int]bool{}, known: map[string]int64{}, asksFor: a.phoneAsksFor(), use: phoneUseStart()}
		a.net.adding = add
		a.netProblem("phone", nil)
		a.phoneLook(add)
		return nil
	})
}

// phoneDone closes Add a phone, and forgets the key it showed. Closed
// before the phone is added, what the page offered for it goes too.
func (a *app) phoneDone() {
	add := a.net.adding
	if add == nil {
		return
	}
	add.cancel()
	a.net.adding = nil
	a.phonePairEnd(add)
	if add.step == 0 && !add.forWorks && !add.edit {
		a.phoneForUndo(add)
	}
	a.phoneLeftUnpaired(add)
	a.showNetwork()
}

// phonePaneClosed closes Add a phone with the Settings pane it shows on,
// so no code waits there to show again.
func (a *app) phonePaneClosed(kind string) {
	if kind != KindSettings {
		return
	}
	var unseen []string
	if add := a.net.adding; add != nil {
		if add.rekeyed && add.step == 0 {
			unseen = []string{add.name}
		}
		a.phoneDone()
		a.phoneForSweep()
	}
	a.phonesUnshown(unseen...)
	a.phoneMapForget()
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
		pr := &phoneRelay{rl: rl, home: phoneHomeOf(m, rl)}
		for _, old := range was {
			if old.rl.Address == rl.Address {
				// A host asked for stays asked for, to be changed.
				pr.private, pr.host, pr.port = old.private, old.host, old.port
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
			a.phoneSameKeys(add)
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
		log.Printf("network: the hub at %s runs no WireGuard, so phones can't use it", pr.rl.Where())
	case err != nil:
		pr.state, pr.why = phoneAway, err.Error()
		log.Printf("network: ask the hub at %s for its WireGuard key: %v", pr.rl.Where(), err)
	case wg != nil && len(wg.Key) > 0 && string(wg.Key) != string(info.Key):
		pr.state = phoneOtherKey
		log.Printf("network: the hub at %s has another WireGuard key than the network has for it", pr.rl.Where())
	case private && pr.homeOnly():
		// A hub with no public name: its code at home is all the phone
		// gets, until one is given.
		pr.info, pr.private, pr.state = info, true, phoneIn
		pr.host, pr.port = "", ""
		if !wg.LiveWG() || wg.Port != info.Port {
			pr.state = phoneUnsigned
		}
	case private:
		pr.info, pr.private, pr.state = info, true, phoneNeedsHost
		pr.host, pr.port = "", ""
	case !wg.LiveWG() || wg.Port != info.Port:
		pr.info, pr.state = info, phoneUnsigned
	default:
		pr.info, pr.state = info, phoneIn
	}
}

// phoneSameKeys refuses, before any is signed, each relay that answered
// with the same WireGuard key as another: phones tell the relays apart by
// their keys.
func (a *app) phoneSameKeys(add *phoneAdding) {
	for _, pr := range add.relays {
		if pr.state != phoneUnsigned && pr.state != phoneNeedsHost || pr.rl.WireGuard.LiveWG() {
			continue
		}
		var same []string
		for _, o := range add.relays {
			held := o.rl.WireGuard != nil && slices.Equal(o.rl.WireGuard.Key, pr.info.Key)
			if o != pr && (held || slices.Equal(o.info.Key, pr.info.Key)) {
				same = append(same, a.phoneRelayName(o.rl.Address))
			}
		}
		if len(same) > 0 {
			pr.why = "it has the same WireGuard key as " + strings.Join(same, " and ") +
				". Each hub needs a key of its own: remove the file wireguard_key from the folder of the one that was copied, and start it again"
		}
	}
	for _, pr := range add.relays {
		if pr.why != "" && (pr.state == phoneUnsigned || pr.state == phoneNeedsHost) {
			pr.state = phoneRefused
			log.Printf("network: the hub at %s can't be used for phones: %s", pr.rl.Where(), pr.why)
		}
	}
}

// phoneSign puts in the network the key of each relay waiting for it,
// each in a roster version of its own, has every relay take them, and
// tries every tunnel not tried yet. One relay's problem is its own: the
// others go on.
func (a *app) phoneSign(add *phoneAdding) {
	type put struct {
		pr   *phoneRelay
		addr string
		wg   network.RelayWG
		err  error
	}
	var puts []*put
	for _, pr := range add.relays {
		if pr.state != phoneUnsigned {
			continue
		}
		wg := network.RelayWG{Key: pr.info.Key, Port: pr.info.Port, Host: pr.host}
		if wg.Host == "" {
			wg.Host = pr.held()
		}
		puts = append(puts, &put{pr: pr, addr: pr.rl.Address, wg: wg})
	}
	if len(puts) == 0 {
		a.phoneTryAll(add)
		return
	}
	a.netWithAdmin("Couldn't add the hub's WireGuard key", "Adding the hubs' WireGuard keys to the network…",
		func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
			for _, p := range puts {
				p.err = m.SetRelayWireGuard(ctx, admin, p.addr, p.wg)
			}
			if err := m.EveryRelayHolds(ctx); err != nil {
				// The phone isn't added while this stands; a test of the
				// others can still say something.
				log.Printf("network: the hubs' WireGuard keys: %v", err)
			}
			return nil
		}, func(error) {
			for _, p := range puts {
				if p.err != nil {
					log.Printf("network: couldn't put the WireGuard key of the hub at %s in the network: %v", p.pr.rl.Where(), p.err)
					p.pr.state, p.pr.why = phoneRefused, p.err.Error()
					continue
				}
				log.Printf("network: the WireGuard key of the hub at %s is in the network, on UDP port %d", p.pr.rl.Where(), p.wg.Port)
				p.pr.state = phoneIn
			}
			if a.net.adding == add {
				a.phoneTryAll(add)
			}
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
	if add.straight {
		// The codes of a phone in the network: with every relay in order
		// there is nothing to say first.
		add.straight = false
		if a.phoneInOrder(add) {
			a.phoneShowCodes(add)
			a.showNetwork()
			return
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
	pr.here, pr.outside, pr.waited = phoneProbe{}, phoneProbe{}, false
	name := a.phoneRelayName(rl.Address)
	var others []network.Relay
	var away []string
	for _, o := range add.relays {
		switch {
		case o == pr:
		case o.state == phoneAway:
			away = append(away, a.phoneRelayName(o.rl.Address))
		default:
			others = append(others, o.rl)
		}
	}
	took := func(where, at string, p phoneProbe, put func(p phoneProbe)) {
		a.onAdding(add, func() {
			if pr.tries != try || a.phoneRelayAt(add, rl.Address) != pr {
				return
			}
			p.done = true
			put(p)
			switch {
			case p.ok:
				log.Printf("network: %s's WireGuard at %s answers %s", name, at, where)
			case p.alone:
			case p.away != "":
				log.Printf("network: %s's WireGuard isn't tried from outside: %s can't be reached", name, p.away)
			default:
				log.Printf("network: %s's WireGuard at %s doesn't answer %s: %s", name, at, where, p.why)
			}
		})
	}
	if pr.homeOnly() {
		// A hub with no public name is tried at home alone: from outside
		// nothing leads to it.
		at := pr.home
		pr.outside = phoneProbe{done: true, alone: true}
		go func() {
			took("from this network", at, a.phoneFromHere(add.ctx, m, rl, at), func(p phoneProbe) { pr.here = p })
		}()
		return
	}
	at := relay.WGEndpoint(rl)
	if pr.home != "" {
		a.after(add.ctx, phoneHereWithin, func() {
			if a.net.adding != add || pr.tries != try || a.phoneRelayAt(add, rl.Address) != pr || pr.here.done {
				return
			}
			pr.waited = true
			log.Printf("network: no word of %s's WireGuard at %s from this network within %v: the phone gets a code for home too", name, at, phoneHereWithin)
			a.showNetwork()
		})
	}
	go func() {
		took("from this network", at, a.phoneFromHere(add.ctx, m, rl, at), func(p phoneProbe) { pr.here = p })
	}()
	go func() {
		took("from outside", at, a.phoneFromOutside(add, m, rl, others, away), func(p phoneProbe) { pr.outside = p })
	}()
}

// phonePeer puts a test peer on the relay rl, and is what a probe with
// it, of the relay's WireGuard at endpoint, needs. The relay removes it
// after a minute.
func phonePeer(ctx context.Context, m *netmember.Member, rl network.Relay, endpoint string) (relay.WGProbeAsk, error) {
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
	return relay.WGProbeAsk{Endpoint: endpoint, Key: rl.WireGuard.Key, Private: key.Bytes(), Addr: test.Addr}, nil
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

// phoneFromHere tries rl's tunnel at endpoint from this computer.
func (a *app) phoneFromHere(ctx context.Context, m *netmember.Member, rl network.Relay, endpoint string) phoneProbe {
	if endpoint == "" {
		return phoneProbe{why: "it has no address phones can use"}
	}
	ask, err := phonePeer(ctx, m, rl, endpoint)
	if err != nil {
		return phoneProbe{why: err.Error()}
	}
	if err := relay.TryWireGuard(ctx, ask); err != nil {
		return phoneProbe{tried: true, why: err.Error(), noName: errors.Is(err, relay.ErrWGNoName)}
	}
	return phoneProbe{tried: true, ok: true}
}

// phoneFromOutside has the first of others that can try rl's tunnel. away
// are the relays that can't be reached to try it.
func (a *app) phoneFromOutside(add *phoneAdding, m *netmember.Member, rl network.Relay, others []network.Relay, away []string) phoneProbe {
	if len(others) == 0 {
		return phoneProbe{alone: len(away) == 0, away: strings.Join(away, " and ")}
	}
	select {
	case add.turn <- struct{}{}:
		defer func() { <-add.turn }()
	case <-add.ctx.Done():
		return phoneProbe{}
	}
	var last error
	for _, o := range others {
		ask, err := phonePeer(add.ctx, m, rl, relay.WGEndpoint(rl))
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
		return phoneProbe{tried: true, ok: res.OK, by: o.Address, why: res.Error, noName: res.NoName}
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
	if pr == nil || !pr.asksHost() || !pr.takesHost() {
		return
	}
	host, port := cleanHost(host)
	name := a.phoneRelayName(addr)
	go func() {
		why := phoneHostWhy(name, host)
		a.onAdding(add, func() {
			// Tried again meanwhile, the relay is being asked anew, and
			// this answer is about one no longer shown.
			if a.phoneRelayAt(add, addr) != pr || !pr.takesHost() || a.net.busy != "" {
				return
			}
			pr.hostProblem = why
			if why != "" {
				pr.hostProblems++
				log.Printf("network: the public name of the hub at %s: %s", pr.rl.Where(), why)
				return
			}
			pr.host, pr.port, pr.state, pr.tried = host, port, phoneUnsigned, false
			a.phoneSign(add)
		})
	}()
}

// cleanHost is the host typed, without spaces, a scheme or a path
// somebody copied with it, and the port, "" for none.
func cleanHost(host string) (string, string) {
	host = strings.TrimSpace(host)
	if _, rest, ok := strings.Cut(host, "://"); ok {
		host = rest
	}
	host, _, _ = strings.Cut(host, "/")
	port := ""
	if h, p, err := net.SplitHostPort(host); err == nil {
		host, port = h, p
	}
	return strings.Trim(host, "[]"), port
}

// unusedPort says that the port somebody typed after a relay's public
// name is not used, "" when there was none, or it is the one in use.
func unusedPort(typed string, udp int) string {
	if typed == "" || typed == strconv.Itoa(udp) {
		return ""
	}
	return fmt.Sprintf(" The port you typed, %s, isn't used: phones use UDP %d, the port the hub listens on.", typed, udp)
}

// phoneHostWhy says what is wrong with host as where phones reach the
// relay called name, "" for nothing. It may look the name up, so it is
// never called on the program's goroutine.
func phoneHostWhy(name, host string) string {
	switch {
	case host == "":
		return "Type " + name + "'s public name or address, as home.example.net."
	case netmember.CheckHost(host) != nil:
		return capital(netmember.CheckHost(host).Error()) + "."
	case network.NotPublic(host):
		return host + " is a private name or address too: a phone on mobile data can't reach it."
	case !network.HasAddress(host):
		return host + " has no address: check the name, and that this computer is online."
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
			a.phoneStep(add)
			a.showNetwork()
		}
		return
	}
	if add.show {
		a.netProblem("phone", nil)
		if why := a.phoneWaits(add); why != "" {
			a.netProblem("phone", errors.New(why))
			return
		}
		a.phoneShowCodes(add)
		a.showNetwork()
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
	if add.asksFor && !add.forDone || !add.asksFor && a.net.phoneFor.note != nil {
		// Without a click past what the phone is for, nothing was
		// picked there.
		a.phoneFor(add, name)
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
		if add.show && add.hasCode(pr) {
			in = true
			continue
		}
		switch pr.state {
		case phoneAsking:
			return "Wait for the hubs to answer"
		case phoneNeedsHost:
			return "Give " + name + "'s public name or address first"
		case phoneUnsigned:
			return capital(name) + "'s WireGuard key is not in the network yet: try again"
		case phoneIn:
			in = true
			if pr.home != "" && !pr.homeOnly() && !pr.here.done && !pr.waited {
				// Whether the phone needs a code at home too.
				return "Wait for kakel to try " + name + " from this Wi-Fi"
			}
		}
	}
	if !in {
		return "No hub runs WireGuard for the phone yet"
	}
	return ""
}

// errPhoneClosed says Add a phone was closed before anything was signed.
var errPhoneClosed = errors.New("Add a phone was closed")

// phoneMake makes the phone called name: a note that it is being added,
// and its key, kept in the secrets first; one roster version with it; and
// that version on every relay. Only then does a code show. When any of it
// fails, or the page closes before that code, phoneUndo takes it back.
func (a *app) phoneMake(add *phoneAdding, name string) {
	m := a.net.m
	codes := add.codesOf(func(pr *phoneRelay) bool { return pr.state == phoneIn })
	a.withSecrets("Couldn't add "+name, func(v *secrets.Vault) (err error) {
		if a.net.adding != add || add.step != 0 || a.net.busy != "" {
			return nil
		}
		defer func() {
			if err != nil {
				a.phoneForUndo(add)
			}
		}()
		admin, err := a.netAdminKey(v)
		if err != nil {
			return err
		}
		key, err := netmember.NewWireGuardKey()
		if err != nil {
			return err
		}
		p := phoneLeft{id: network.NewID(), name: name, key: base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()), started: true}
		private := base64.StdEncoding.EncodeToString(key.Bytes())
		if err := m.PhoneStarted(p.note()); err != nil {
			return err
		}
		it, err := v.Put(secrets.Item{Name: phoneKeyName(name), Kind: secrets.PhoneKey, Phone: p.id, Network: m.Told().Network, Device: m.Told().Device,
			Notes: phoneKeyNotes(name)}, private)
		if err != nil {
			return errors.Join(err, m.PhoneSettled(p.id))
		}
		p.items = []string{it.ID}
		a.net.phoneMaking = p.id
		a.phoneNotes()
		a.net.busy = "Adding " + name + " to the network…"
		a.showNetwork()
		var phone network.Phone
		tried := false
		with := a.phoneWith(add)
		add.forWorks = true
		a.netStep(func(ctx context.Context) error {
			// A relay that can't take the change now would leave the
			// phone half made, so it is asked before anything is signed.
			if err := m.EveryRelayHolds(ctx); err != nil {
				return err
			}
			if add.ctx.Err() != nil {
				return errPhoneClosed
			}
			tried = true
			var err error
			if phone, err = m.AddPhoneWith(ctx, admin, p.id, name, key.PublicKey().Bytes(), with); err != nil {
				return err
			}
			return m.EveryRelayHolds(ctx)
		}, func(err error) {
			if errors.Is(err, errPhoneClosed) {
				err = nil
			}
			if err == nil && a.net.adding == add {
				err = m.PhoneSettled(p.id)
			}
			if err != nil || a.net.adding != add {
				a.phoneUndo(add, m, admin, p, tried, err)
				return
			}
			a.net.busy, a.net.phoneMaking = "", ""
			add.forWorks = false
			if a.net.phoneFor.by == add {
				a.phoneForSettled()
			}
			a.phoneNotes()
			a.phoneRosterNow(m)
			log.Printf("network: added the phone %s, at %s", name, phone.Addr)
			a.phoneTickedSaid(add, with)
			go a.netRefresh(a.net.ctx, m, nil, 0)
			add.phone, add.name, add.key, add.codes, add.step = phone, name, HidePhoneText(private), codes, 1
			add.kakelIn = a.phoneCodesKakel(add)
		})
		return nil
	})
}

// phonesSeen takes what the relay at addr said of the phones: the tick
// of the code shown comes with the phone's first handshake there, and
// the next code a moment after.
func (a *app) phonesSeen(m *netmember.Member, addr string, phones []relay.PhoneStatus) {
	a.events <- func() {
		add := a.net.adding
		if a.net.m != m {
			return
		}
		phones := a.phoneStatus(addr, phones, time.Now())
		a.showNetwork()
		if add == nil || add.step == 0 {
			return
		}
		i := slices.IndexFunc(phones, func(p relay.PhoneStatus) bool { return p.ID == add.phone.ID && p.Handshake > add.known[addr] })
		if i < 0 {
			return
		}
		// The code shown, or else the first of the relay's not ticked yet.
		// A hub's code at home ticks with a handshake after the one that
		// ticked its other code, and from the LAN: its other tunnel's
		// handshakes come from out on the internet.
		fits := func(step int) bool {
			if step < 1 || step > len(add.codes) || add.reached[step] {
				return false
			}
			c := add.codes[step-1]
			return c.addr == addr && (c.home == "" || c.alone || phoneAtHome(phones[i].Endpoint))
		}
		step := add.step
		if !fits(step) {
			step = 0
			for j := range add.codes {
				if fits(j + 1) {
					step = j + 1
					break
				}
			}
		}
		if step == 0 {
			return
		}
		add.known[addr] = phones[i].Handshake
		add.reached[step] = true
		log.Printf("network: %s reached %s", add.name, a.phoneCodeName(add, step))
		a.showNetwork()
		if step != add.step || add.show && !add.rekeyed {
			return
		}
		time.AfterFunc(phoneTickHold, func() {
			a.onAdding(add, func() {
				if add.step == step {
					a.phoneStep(add)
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
// key, for the relay rl at endpoint: what its code holds. kakel is the
// hub's own address for kakel's page, when it shows it: that one address
// goes into this hub's tunnel too, and into no other's.
func phoneConfig(key string, p network.Phone, rl network.Relay, names bool, endpoint string, kakel netip.Addr) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Interface]\nPrivateKey = %s\nAddress = %s/32\n", key, p.Addr)
	if names {
		b.WriteString("DNS = 10.98.99.1\n")
	}
	allowed := network.ServicesRange
	if kakel.IsValid() {
		allowed += ", " + netip.PrefixFrom(kakel, 32).String()
	}
	fmt.Fprintf(&b, "MTU = 1280\n\n[Peer]\nPublicKey = %s\nEndpoint = %s\nAllowedIPs = %s\nPersistentKeepalive = 25\n",
		base64.StdEncoding.EncodeToString(rl.WireGuard.Key), endpoint, allowed)
	return b.String()
}

// phonesState are the network's phones, in the roster's order.
func (a *app) phonesState() []NetPhone {
	r := a.net.roster
	if r == nil {
		return nil
	}
	var out []NetPhone
	var page map[string]bool
	if a.net.m != nil {
		page = a.net.m.PageKakels()
	}
	for _, p := range r.Phones {
		b, known := a.net.phoneNames[p.ID]
		n := NetPhone{ID: p.ID, Name: b.Name, Here: known && b.KeptBy == a.net.info.Device, Known: known, CutShort: a.phoneCutShort(p.ID)}
		if n.Name == "" {
			n.Name = "Phone " + network.IDPrefix(p.ID)
		}
		if b.KeptBy != "" {
			n.KeptBy = a.newsName(b.KeptBy)
			if d, in := r.Device(b.KeptBy); in {
				n.KeptBy = a.netKakelName(d)
			} else {
				n.Lost = true
			}
		}
		a.phoneSeenState(&n, p)
		a.phoneKakelState(&n, p, page)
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
	out := &NetPhoneAdd{Seq: add.seq, Step: add.step, Name: add.name, Title: add.title, Show: add.show, Edit: add.edit, Kakel: a.phoneOpensKakel(add),
		Steps: []NetPhoneStep{{Label: "Name", Done: add.step > 0}}}
	if add.edit {
		out.Steps = nil
		out.Use = a.phoneUseState(add)
		return out
	}
	if add.show {
		out.Steps[0].Label = "Hubs"
	} else {
		out.Steps = append([]NetPhoneStep{{Label: "Computers", Done: add.forPassed || add.forDone}}, out.Steps...)
		if add.forPassed || add.forDone {
			out.At = 1
		} else {
			out.Use = a.phoneUseState(add)
			if add.asksFor {
				out.For = a.phoneForState(add)
			}
		}
	}
	if add.step > 0 {
		out.At = len(out.Steps) - 1 + add.step
	}
	if add.step == 0 {
		out.Why = a.phoneWaits(add)
	}
	// first is the first step with a code.
	first := len(out.Steps)
	for i, pr := range add.relays {
		name := a.phoneRelayName(pr.rl.Address)
		if add.step == 0 && (add.hasCode(pr) || pr.state != phoneAway && pr.state != phoneNoWG && pr.state != phoneOtherKey && pr.state != phoneRefused) {
			out.Steps = append(out.Steps, NetPhoneStep{Label: name, Reaches: name})
		}
		l := a.phoneRelayLines(add, i, pr, name)
		out.Again = out.Again || pr.state == phoneAway || pr.state == phoneNoWG || pr.state == phoneRefused || pr.state == phoneOtherKey || pr.state == phoneUnsigned && a.net.busy == "" ||
			pr.outside.done && !pr.outside.ok && !pr.outside.alone || pr.here.done && !pr.here.ok
		out.Relays = append(out.Relays, l)
	}
	for i := range add.codes {
		out.Steps = append(out.Steps, NetPhoneStep{Label: a.phoneCodeName(add, i+1), Reaches: a.phoneRelayName(add.codes[i].addr), Done: add.reached[i+1], Code: true})
	}
	hubs := map[string]bool{}
	for _, s := range out.Steps[first:] {
		hubs[s.Reaches] = true
	}
	for i := first; i < len(out.Steps); i++ {
		switch s := &out.Steps[i]; {
		case s.Label != s.Reaches:
		case len(hubs) == 1:
			// The hub's name says nothing where there is no other to tell
			// it from.
			s.Label = "Code"
		default:
			s.Label = "Code for " + s.Label
		}
	}
	if out.Kakel {
		out.Steps = append(out.Steps, NetPhoneStep{Label: "kakel on the phone"})
	} else {
		out.Steps = append(out.Steps, NetPhoneStep{Label: "Start page"})
	}
	if add.step > 0 {
		out.Code = a.phoneCode(add, r)
	}
	if add.step > len(add.codes) && out.Kakel {
		out.Pair = a.phonePairState(add)
	}
	return out
}

// phoneCode is the code the step of add shows.
func (a *app) phoneCode(add *phoneAdding, r *network.Roster) NetPhoneCode {
	if add.step > len(add.codes) {
		return NetPhoneCode{Start: true, Text: HidePhoneText(phoneStart)}
	}
	at := add.codes[add.step-1]
	addr := at.addr
	i := slices.IndexFunc(r.Relays, func(rl network.Relay) bool { return rl.Address == addr })
	endpoint := at.home
	if i >= 0 && endpoint == "" {
		endpoint = relay.WGEndpoint(r.Relays[i])
	}
	if i < 0 || !r.Relays[i].WireGuard.LiveWG() || endpoint == "" {
		return NetPhoneCode{Relay: a.phoneRelayName(addr)}
	}
	rl, names := r.Relays[i], r.RelayNames()
	kakel, _ := r.KakelHubOf(rl.Address)
	c := NetPhoneCode{Text: HidePhoneText(phoneConfig(add.key.Text(), add.phone, rl, r.PhoneNames, endpoint, kakel)),
		Relay: names[i], Tunnel: r.TunnelNames()[i], Reached: add.reached[add.step], Again: add.again[add.step]}
	if at.home != "" {
		c.Tunnel, c.Home = phoneHomeTunnels(r)[i], phoneHomeWords(names[i], c.Tunnel, at)
	}
	for _, pa := range r.LivePhoneAddrs() {
		if !pa.Carries(rl.WireGuard.Key) {
			continue
		}
		on := a.newsName(pa.Device)
		if on == "" {
			on = "a kakel no longer here"
		}
		c.Carries = append(c.Carries, pa.Port+" on "+on)
		c.SSH = c.SSH || a.phoneSSH(pa)
	}
	return c
}

// phoneRelayLines is the relay pr, at i in the network's order and
// called name, as the first step shows it.
func (a *app) phoneRelayLines(add *phoneAdding, i int, pr *phoneRelay, name string) NetPhoneRelay {
	big := capital(name)
	out := NetPhoneRelay{Address: pr.rl.Address, Name: name, AskHost: pr.asksHost() && (pr.takesHost() || pr.state == phoneAsking), Host: pr.host,
		HostProblem: pr.hostProblem, HostProblems: pr.hostProblems}
	if out.Host == "" {
		out.Host = pr.held()
	}
	if held := pr.held(); held != "" {
		out.HostSays = "Phones reach " + name + " at " + held + "." + unusedPort(pr.port, pr.info.Port) + " To change that, type another name or address."
	}
	if pr.state == phoneAsking {
		out.HostWaits = "Wait for the hub to answer"
	}
	switch pr.state {
	case phoneAsking:
		out.Says = NetPhoneLine{Text: "Asking " + name + " whether it runs WireGuard…"}
		return out
	case phoneAway:
		out.Says = NetPhoneLine{Text: big + " can't be reached now: " + pr.why + ". A phone, and what it opens, can be added once every hub answers.", Tone: "bad"}
		switch {
		case add.show && !add.hasCode(pr):
			out.Says.Text = big + " can't be reached now, so the phone gets no code for it: " + pr.why + "."
		case add.hasCode(pr):
			out.Says = NetPhoneLine{Text: big + " can't be reached now: " + pr.why + ". Its code works once it can.", Tone: "unsure"}
		}
		return out
	case phoneRefused:
		out.Says = NetPhoneLine{Text: big + " can't be set up for phones: " + pr.why + ".", Tone: "bad"}
		return out
	case phoneNoWG:
		out.Says = NetPhoneLine{Text: big + "'s hub runs no WireGuard, so the phone can't use it. Start it with -wireguard-listen :51820, then try again.", Tone: "unsure"}
		return out
	case phoneOtherKey:
		out.Says = NetPhoneLine{Text: big + "'s WireGuard key is not the one the network has for it, so phones can't use it. Close this, and choose This hub's WireGuard key changed… under Every hub, in order.", Tone: "bad"}
		return out
	case phoneNeedsHost:
		says := phoneHostWords(big, pr.rl)
		if held := pr.held(); held != "" {
			says = big + "'s public name, " + held + ", leads to a private address"
		}
		out.Says = NetPhoneLine{Text: says + ": a phone on mobile data can't reach it. Give a public name or address that leads to it.", Tone: "unsure"}
		return out
	case phoneUnsigned:
		out.Says = NetPhoneLine{Text: big + " runs WireGuard. Its key goes in the network before it is tried."}
		return out
	}
	if pr.homeOnly() {
		return a.phoneHomeLines(out, pr, name)
	}
	port := strconv.Itoa(pr.info.Port)
	host, _, _ := net.SplitHostPort(relay.WGEndpoint(pr.rl))
	o := pr.outside
	switch {
	case !o.done:
		out.Outside = NetPhoneLine{Text: "From outside: trying…"}
	case o.ok:
		out.Outside = NetPhoneLine{Text: fmt.Sprintf("%s answers on UDP %s from outside (%s tried it).", big, port, a.phoneRelayName(o.by)), Tone: "good"}
	case o.alone:
		out.Outside = NetPhoneLine{Text: "kakel can't check from here whether the phone gets in over mobile data. Try that with its Wi-Fi off once you are done. The router must forward UDP port " + port + ".", Tone: "unsure"}
	case o.away != "":
		out.Outside = NetPhoneLine{Text: capital(o.away) + " can't be reached now, so kakel can't check whether the phone gets in over mobile data. Try that with its Wi-Fi off once you are done.", Tone: "unsure"}
	case o.noName:
		out.Outside = NetPhoneLine{Text: "From outside, " + host + " has no address: check the name.", Tone: "bad"}
	case !o.tried:
		out.Outside = NetPhoneLine{Text: "kakel couldn't try " + name + " from outside: " + o.why + ". Try it on mobile data once you are done.", Tone: "unsure"}
	default:
		fix := "check the router forwards UDP " + port + " to the hub's box."
		if i > 0 {
			fix = "check the server's firewall lets UDP " + port + " in."
		}
		out.Outside = NetPhoneLine{Text: "The phone can't get in to " + name + " from the internet: " + fix +
			" Until then it doesn't work on mobile data.", Tone: "bad"}
	}
	h, homeToo := pr.here, ""
	if pr.homeToo(add.show) {
		// Some routers don't send a connection to the home's own name back
		// in: the phone gets a second code, with the hub's address on the
		// LAN.
		homeToo = " The phone gets a second code, for use at home."
	}
	switch {
	case !h.done && pr.waited:
		out.Here = NetPhoneLine{Text: "From this Wi-Fi, " + name + " hasn't answered yet." + homeToo, Tone: "unsure"}
	case !h.done:
		out.Here = NetPhoneLine{Text: "From this Wi-Fi: trying…"}
	case h.ok && o.ok:
		out.Here = NetPhoneLine{Text: big + " also answers from this Wi-Fi.", Tone: "good"}
	case h.ok:
		out.Here = NetPhoneLine{Text: big + " answers from this Wi-Fi.", Tone: "good"}
	case h.noName:
		out.Here = NetPhoneLine{Text: "From this Wi-Fi, " + host + " has no address: check the name.", Tone: "bad"}
	case !h.tried:
		out.Here = NetPhoneLine{Text: "kakel couldn't try " + name + " from this Wi-Fi: " + h.why + "." + homeToo, Tone: "unsure"}
	default:
		says := "From this Wi-Fi, " + name + " can't be reached by its public name"
		if i == 0 && o.ok {
			says += ", as with many routers"
		}
		says += "."
		tone := "bad"
		if homeToo != "" {
			says += homeToo
			tone = "unsure"
		} else {
			for _, other := range add.relays {
				if other != pr && other.state == phoneIn && other.here.ok {
					says += " On this Wi-Fi the phone will need " + a.phoneRelayName(other.rl.Address) + "."
					break
				}
			}
		}
		out.Here = NetPhoneLine{Text: says, Tone: tone}
	}
	return out
}

// relayWireGuardAsk asks the relay rl for its WireGuard key as its
// control socket opens, so its row can say that it runs WireGuard.
func (a *app) relayWireGuardAsk(ctx context.Context, m *netmember.Member, c *relay.NetworkClient, rl network.Relay) {
	if m.Info.Role != network.RoleAdmin {
		return
	}
	within, cancel := context.WithTimeout(ctx, phoneAskWithin)
	defer cancel()
	info, err := c.WireGuard(within)
	var status *relay.NetStatusError
	none := errors.As(err, &status) && status.Status == http.StatusNotFound
	if err != nil {
		info = relay.WireGuardInfo{}
	}
	a.events <- func() {
		if h := a.net.relays[rl.Address]; a.net.m == m && h != nil {
			h.wireGuard, h.noWireGuard = info, none
			a.showNetwork()
			if err != nil && !none && h.reached {
				// It didn't say: asked again, while its control socket
				// is open.
				go func() {
					if sleepFor(ctx, phoneAskAgain) {
						c := m.ClientOf(rl)
						defer c.Close()
						a.relayWireGuardAsk(ctx, m, c, rl)
					}
				}()
			}
		}
	}
}

// relayWireGuardWords is how rl's WireGuard stands, and its UDP port.
func (a *app) relayWireGuardWords(rl network.Relay) (string, int) {
	if rl.WireGuard.LiveWG() {
		if h := a.net.relays[rl.Address]; h != nil && len(h.wireGuard.Key) > 0 && !slices.Equal(h.wireGuard.Key, rl.WireGuard.Key) {
			return NetWGChanged, h.wireGuard.Port
		}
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
	const what = "Couldn't add the hub's WireGuard to the network"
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
		host, typed := "", ""
		if phoneHostPrivate(rl) {
			q := Ask{Title: "Where do phones reach " + name + "?", Icon: "smartphone",
				Text: phoneHostWords("The hub", rl) + ": a phone on mobile data can't reach it. " +
					"Give a public name or address that leads to it.",
				Prompts: []string{"Public name or address"}, Yes: "Add to the network"}
			for {
				ans, err := a.ask(a.ctx, q)
				if err != nil || !ans.Yes || len(ans.Answers) == 0 {
					return
				}
				host, typed = cleanHost(ans.Answers[0])
				if q.Problem = phoneHostWhy(name, host); q.Problem == "" {
					break
				}
				log.Printf("network: the public name of the hub at %s: %s", rl.Where(), q.Problem)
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
					log.Printf("network: the WireGuard key of the hub at %s is in the network, on UDP port %d", rl.Where(), port)
					a.worked(capital(name)+"'s WireGuard is in the network", "Phones can use this hub now. Add one under Phones."+unusedPort(typed, port), "")
				})
			a.showNetwork()
		}
	}()
}
