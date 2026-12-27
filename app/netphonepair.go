package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/serve"
)

// Pairing a phone's browser at the computer (review/phone-kakel-plan.md,
// "Pairing" and "What passes between the page, the hub and a computer"). The
// last step of Add a phone, and of Show the codes again…, shows a code with
// kakel's page at the hub's own address and a secret after the #. The phone's
// browser makes a key, and signs in with it at this computer through that hub;
// serve asks it for the secret (serve.PhonePairer), and this takes it: the key
// and the PIN the browser chose go into the roster in one change, signed here.
//
// The secret is 16 random bytes. It works only on a knock for the phone being
// added, through the hub the code names, and only while the step is open. It
// is made anew every ten minutes, and as soon as too many wrong ones came. At
// most four browsers pair at one step: a phone's browser, and the page on its
// home screen, which on an iPhone keeps data of its own. It is compared in
// constant time, never logged, and wiped as the step closes.

const (
	// pairEvery is how often the pairing secret is made anew.
	pairEvery = 10 * time.Minute
	// pairBrowsers is how many browsers pair at one step.
	pairBrowsers = 4
	// pairWrongMost is how many wrong secrets are taken before the secret
	// is made anew: the code on the screen changes, and the one guessed at
	// is gone.
	pairWrongMost = 5
	// pairSignWithin is how long signing a browser into the roster may take.
	pairSignWithin = 20 * time.Second
)

// pairedBrowser is a browser that paired at the step, as the step lists it.
type pairedBrowser struct {
	browser string
	at      time.Time
}

// phonePair is the pairing of one step. Its calls come from serve's
// goroutines, and from the program's; what the step shows changes through
// told, which runs on the program's goroutine.
type phonePair struct {
	// phone is the phone being paired, by ID, and hub the relay's Address
	// its code goes through, addr its address for kakel.
	phone, hub string
	addr       netip.Addr
	// sign puts the browser's key, and the PIN's hash where pin isn't "",
	// in the roster in one change. It runs on serve's goroutine.
	sign func(ctx context.Context, b network.PhoneBrowser, pin string) error
	// told has the step show what changed.
	told func()
	// now is the time, for a test.
	now func() time.Time

	mu sync.Mutex
	// open says the step is open; shut, nothing pairs and the secret is
	// wiped.
	open   bool
	secret [16]byte
	made   time.Time
	// askPIN says the phone asks for a PIN, and chosen that a browser chose
	// one at this step: the browsers after it pair with that one.
	askPIN, chosen bool
	// wrong counts the wrong secrets since it was made, and wrongs all of
	// them at the step.
	wrong, wrongs int
	// signing counts the browsers being signed in now, and paired those
	// that did. signMu signs one at a time.
	signing int
	paired  []pairedBrowser
	signMu  sync.Mutex
	// failed is why the last browser couldn't be signed in, "" for none.
	failed string
	// renew renews the secret every pairEvery.
	renew *time.Timer
}

// newPhonePair opens a pairing of the phone through the hub at hub, whose
// address for kakel is addr. askPIN says the phone asks for a PIN, which the
// first browser chooses.
func newPhonePair(phone, hub string, addr netip.Addr, askPIN bool, sign func(ctx context.Context, b network.PhoneBrowser, pin string) error, told func()) *phonePair {
	p := &phonePair{phone: phone, hub: hub, addr: addr, askPIN: askPIN, sign: sign, told: told, open: true}
	p.mu.Lock()
	p.newSecretLocked()
	p.mu.Unlock()
	return p
}

func (p *phonePair) clock() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

// newSecretLocked makes a new secret, and has it made anew in pairEvery.
func (p *phonePair) newSecretLocked() {
	if _, err := rand.Read(p.secret[:]); err != nil {
		// No randomness: nothing pairs.
		p.open = false
		clear(p.secret[:])
		return
	}
	p.made, p.wrong = p.clock(), 0
	if p.renew != nil {
		p.renew.Stop()
	}
	p.renew = time.AfterFunc(pairEvery, p.renewed)
}

// renewed makes the secret anew, as pairEvery passed.
func (p *phonePair) renewed() {
	p.mu.Lock()
	if !p.open {
		p.mu.Unlock()
		return
	}
	p.newSecretLocked()
	p.mu.Unlock()
	p.told()
}

// close shuts the step: nothing pairs any more, and the secret is wiped.
func (p *phonePair) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.open = false
	clear(p.secret[:])
	if p.renew != nil {
		p.renew.Stop()
	}
}

// code is the code the step shows: kakel's page at the hub's address, and the
// secret after the #. "" once shut.
func (p *phonePair) code() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.open {
		return ""
	}
	return "http://" + p.addr.String() + "/#" + base64.RawURLEncoding.EncodeToString(p.secret[:])
}

// state is what the step lists: the browsers that paired, whether no more
// may, and why the last one failed.
func (p *phonePair) state() (paired []pairedBrowser, full bool, failed string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]pairedBrowser(nil), p.paired...), len(p.paired) >= pairBrowsers, p.failed
}

// Pairing is serve.PhonePairer's: what a browser of the phone phone, come
// through the hub hub, is asked for now. serve.PhonePairPIN until a browser
// chose the PIN where the phone asks for one, then serve.PhonePair; "" where
// the step isn't open for that phone and hub, or paired as many browsers as
// it takes: the browser is told it is unpaired, and Show the codes again…
// pairs more.
func (p *phonePair) Pairing(phone, hub string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case !p.open || phone != p.phone || hub != p.hub || len(p.paired) >= pairBrowsers:
		return ""
	case p.askPIN && !p.chosen:
		return serve.PhonePairPIN
	}
	return serve.PhonePair
}

// errPairFull says the step paired as many browsers as it takes.
var errPairFull = fmt.Errorf("%d browsers paired at this step already, the most it takes", pairBrowsers)

// refusedAs is a refusal of a pairing, saying word to the browser.
func refusedAs(word string) error { return &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: word}} }

// Pair is serve.PhonePairer's: it takes a, the answer of the browser whose
// key, as its wire bytes, is key, to ask. serve refuses an empty answer
// itself, and gives an answer that is no pairing as one with no secret.
func (p *phonePair) Pair(phone, hub string, key []byte, ask string, a serve.PhonePairing) error {
	pub, err := pairKey(key)
	if err != nil {
		return err
	}
	p.mu.Lock()
	if !p.open || phone != p.phone || hub != p.hub {
		p.mu.Unlock()
		return refusedAs(serve.PhoneUnpaired)
	}
	secret, decErr := base64.RawURLEncoding.DecodeString(a.Secret)
	if decErr != nil || subtle.ConstantTimeCompare(secret, p.secret[:]) != 1 {
		clear(secret)
		p.wrong++
		p.wrongs++
		renewed := p.wrong >= pairWrongMost
		if renewed {
			p.newSecretLocked()
		}
		p.mu.Unlock()
		if renewed {
			p.told()
		}
		return refusedAs(serve.PhoneUnpaired)
	}
	clear(secret)
	p.mu.Unlock()

	// One browser is signed in at a time: the first chooses the PIN, and one
	// that came beside it with a PIN of its own is told to sign in without.
	p.signMu.Lock()
	defer p.signMu.Unlock()
	p.mu.Lock()
	if !p.open {
		p.mu.Unlock()
		return refusedAs(serve.PhoneUnpaired)
	}
	if len(p.paired) >= pairBrowsers {
		p.mu.Unlock()
		return errPairFull
	}
	pin := ""
	switch {
	case p.askPIN && !p.chosen:
		if !serve.PhonePINRight(a.PIN) || netmember.CheckPIN(a.PIN) != nil {
			// Not counted: the page asks for the PIN twice, and comes back.
			p.mu.Unlock()
			return refusedAs(serve.PhonePairPIN)
		}
		pin = a.PIN
	case p.askPIN && (a.PIN != "" || ask == serve.PhonePairPIN):
		// Chosen by a browser that paired as this one waited: refused as
		// asked for the secret alone, it comes back to be asked for that,
		// and for the PIN chosen after. Its own PIN is never taken.
		p.mu.Unlock()
		return refusedAs(serve.PhonePair)
	}
	needPIN := pin != ""
	name := strings.TrimSpace(a.Browser)
	if !network.BrowserNameOK(name) {
		name = "A browser"
	}
	p.signing++
	p.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), pairSignWithin)
	defer cancel()
	at := p.clock()
	err = p.sign(ctx, network.PhoneBrowser{Hub: p.addr, Key: pub, Browser: name, At: at.UnixMilli()}, pin)

	p.mu.Lock()
	p.signing--
	if err != nil {
		p.failed = err.Error()
	} else {
		p.failed = ""
		p.paired = append(p.paired, pairedBrowser{browser: name, at: at})
		p.chosen = p.chosen || needPIN
	}
	p.mu.Unlock()
	p.told()
	if err != nil {
		return fmt.Errorf("couldn't sign the browser into the roster: %w", err)
	}
	return nil
}

// pairKey is the Ed25519 key whose SSH wire bytes are key.
func pairKey(key []byte) (ed25519.PublicKey, error) {
	pub, err := ssh.ParsePublicKey(key)
	if err != nil {
		return nil, err
	}
	c, ok := pub.(ssh.CryptoPublicKey)
	if !ok {
		return nil, errors.New("a phone's browser signs in with an Ed25519 key")
	}
	ed, ok := c.CryptoPublicKey().(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("a phone's browser signs in with an Ed25519 key")
	}
	return ed, nil
}

// pagePairs is serve's PhonePairer for this kakel: the pairing of the step
// open now, if any. Its calls come from serve's goroutines.
type pagePairs struct {
	mu  sync.Mutex
	cur *phonePair
}

// set makes p the pairing open now, nil for none.
func (s *pagePairs) set(p *phonePair) {
	s.mu.Lock()
	s.cur = p
	s.mu.Unlock()
}

func (s *pagePairs) now() *phonePair {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur
}

// Pairing is serve.PhonePairer's.
func (s *pagePairs) Pairing(phone, hub string) string {
	if p := s.now(); p != nil {
		return p.Pairing(phone, hub)
	}
	return ""
}

// Pair is serve.PhonePairer's.
func (s *pagePairs) Pair(phone, hub string, key []byte, ask string, a serve.PhonePairing) error {
	p := s.now()
	if p == nil {
		return refusedAs(serve.PhoneUnpaired)
	}
	return p.Pair(phone, hub, key, ask, a)
}
