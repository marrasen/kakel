package serve

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// kakel on the phone (review/phone-kakel-plan.md, "Reaching a computer"). A
// phone's browser reaches this kakel through a hub, whose stream carries one
// serve connection. It comes in by a door of its own, a PhoneDoor, which lets
// in only the keys Config.Phones says are that phone's browsers' for that hub.
// No other door reads those keys, and this door reads no other list: not
// Allowed, a share's people, a link, a code, the one-time claim, the
// borrowers, nor the network's kakels.
//
// Signing in is the browser's key, and then, where the computer wants it, one
// secret, asked for by keyboard-interactive: the PIN, or the pairing secret.
// Nothing opens, lists or answers before it is right. What is asked for, and
// why a sign-in was refused, is said in words a program reads (PhoneSays):
// the challenge's name is phoneChallenge and its instruction what it asks,
// and a refusal is a banner, phoneBanner and the word.

// The words of a phone's sign-in, for both ends.
const (
	// PhonePIN asks for the PIN, or refuses a wrong one: N is how many
	// wrong ones may still be tried before the phone is locked. Refusing,
	// Wait is the seconds before the next may be tried, 0 for none.
	PhonePIN = "pin"
	// PhonePair asks for the pairing secret, where no PIN is to be chosen:
	// the phone asks for none, or a browser chose it already. As a
	// refusal, it says the answer was empty, and nothing was tried.
	PhonePair = "pair"
	// PhonePairPIN asks for the pairing secret and a PIN chosen. As a
	// refusal, it says the secret was right and the PIN missing, or not
	// six digits: nothing was counted.
	PhonePairPIN = "pair-pin"
	// PhoneWait refuses for now, with no PIN tried: Wait is the seconds
	// until one may be, and N the tries left before the lock.
	PhoneWait = "wait"
	// PhoneLocked refuses until a laptop or desktop unlocks the phone, or
	// gives it a new PIN.
	PhoneLocked = "locked"
	// PhoneUnpaired refuses a browser this computer doesn't know, or a phone
	// with no PIN chosen where one is asked for: it pairs again.
	PhoneUnpaired = "unpaired"
	// PhoneFailed refuses a pairing whose secret was right, where the
	// computer couldn't save the browser: nothing was counted, and trying
	// again may work.
	PhoneFailed = "failed"
)

// phoneChallenge names the keyboard-interactive challenge of a phone's
// sign-in, and phoneBanner begins the banner of a refusal.
const (
	phoneChallenge = "kakel-phone"
	phoneBanner    = "kakel-phone: "
)

// mostPhoneSecret is the longest secret a phone's sign-in reads: past it the
// answer is wrong without being looked at.
const mostPhoneSecret = 256

// PhoneSays is what a computer says to a phone's browser as it signs in: a
// word of those above, and its numbers, for PhonePIN and PhoneWait. The
// zero PhoneSays asks for nothing more.
type PhoneSays struct {
	Word string
	// N is the tries left before the lock, and Wait the seconds of a wait.
	N, Wait int
}

// String is s as it goes on the wire: the word, and its numbers where it
// has them: "pin 9", "pin 5 3" for a wrong PIN with a wait, "wait 5 2".
func (s PhoneSays) String() string {
	switch {
	case s.Word == PhoneWait, s.Word == PhonePIN && s.Wait > 0:
		return s.Word + " " + strconv.Itoa(s.N) + " " + strconv.Itoa(s.Wait)
	case s.Word == PhonePIN:
		return s.Word + " " + strconv.Itoa(s.N)
	}
	return s.Word
}

// ParsePhoneSays reads what String wrote, and false for anything else.
func ParsePhoneSays(line string) (PhoneSays, bool) {
	word, rest, has := strings.Cut(line, " ")
	nums := strings.Split(rest, " ")
	switch word {
	case PhonePIN, PhoneWait:
		if !has || len(nums) > 2 || word == PhoneWait && len(nums) != 2 {
			return PhoneSays{}, false
		}
		var n [2]int
		for i, num := range nums {
			v, err := strconv.Atoi(num)
			if err != nil || v < 0 || strconv.Itoa(v) != num {
				return PhoneSays{}, false
			}
			n[i] = v
		}
		if word == PhonePIN && len(nums) == 2 && n[1] == 0 {
			// A wait of none is written without it.
			return PhoneSays{}, false
		}
		return PhoneSays{Word: word, N: n[0], Wait: n[1]}, true
	case PhonePair, PhonePairPIN, PhoneLocked, PhoneUnpaired, PhoneFailed:
		if has {
			return PhoneSays{}, false
		}
		return PhoneSays{Word: word}, true
	}
	return PhoneSays{}, false
}

// PhoneRefusedError is a phone's sign-in refused, and what the computer said
// of it. A PhoneGate refuses with one, and Dial returns one.
type PhoneRefusedError struct{ Says PhoneSays }

func (e *PhoneRefusedError) Error() string {
	switch e.Says.Word {
	case PhonePIN:
		s := "serve: wrong PIN, " + counted(e.Says.N, "try", "tries") + " left before the phone is locked"
		if e.Says.Wait > 0 {
			s += ": wait " + counted(e.Says.Wait, "second", "seconds") + " for the next"
		}
		return s
	case PhoneWait:
		return "serve: wait " + counted(e.Says.Wait, "second", "seconds") + " after a wrong PIN, " + counted(e.Says.N, "try", "tries") + " left before the phone is locked"
	case PhoneLocked:
		return "serve: too many wrong PINs: the phone is locked until a laptop or desktop unlocks it"
	case PhoneUnpaired:
		return "serve: this browser isn't paired with this computer"
	case PhoneFailed:
		return "serve: the computer couldn't save the browser: try again"
	case PhonePair:
		return "serve: the pairing secret is missing"
	case PhonePairPIN:
		return "serve: the pairing secret is right, and a PIN of six digits is to be chosen with it"
	}
	return "serve: the phone's sign-in was refused"
}

// PhonePairing is what a browser answers PhonePair and PhonePairPIN with, as
// JSON of at most MostPhonePairing bytes (review/phone-kakel-plan.md, "What
// passes between the page, the hub and a computer"). An empty answer is none:
// it tries nothing.
type PhonePairing struct {
	// Secret is the secret from the code's address.
	Secret string `json:"secret"`
	// PIN is the PIN chosen, six digits, for PhonePairPIN alone.
	PIN string `json:"pin,omitempty"`
	// Browser names the browser, as Firefox, only to show the user.
	Browser string `json:"browser,omitempty"`
}

// MostPhonePairing is the longest answer a pairing reads.
const MostPhonePairing = 256

// Encode is p as the browser answers it. A browser's name that would make
// it too long is left out.
func (p PhonePairing) Encode() string {
	b, _ := json.Marshal(p)
	if len(b) > MostPhonePairing && p.Browser != "" {
		p.Browser = ""
		b, _ = json.Marshal(p)
	}
	return string(b)
}

// ParsePhonePairing reads what Encode wrote, false for anything else.
func ParsePhonePairing(answer string) (PhonePairing, bool) {
	var p PhonePairing
	if len(answer) > MostPhonePairing || json.Unmarshal([]byte(answer), &p) != nil || p.Secret == "" {
		return PhonePairing{}, false
	}
	return p, true
}

// PhonePINRight reports whether pin is a PIN a phone may choose: six digits.
func PhonePINRight(pin string) bool {
	if len(pin) != 6 {
		return false
	}
	for _, r := range pin {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// phoneRefused is the error a refusal of a phone's sign-in is, sending the
// banner a program reads first.
func phoneRefused(err error) error {
	if r, ok := errors.AsType[*PhoneRefusedError](err); ok {
		return &ssh.BannerError{Err: err, Message: phoneBanner + r.Says.String()}
	}
	return err
}

// PhoneGate decides who of the phones' browsers that come by a PhoneDoor is
// let in. serve asks it and keeps nothing of its own. Its calls come from the
// server's goroutines, and must not call back into the server.
type PhoneGate interface {
	// Ask is what the browser whose key is key, as its wire bytes, of the
	// phone phone, come through the hub hub, must give after its key to sign
	// in now, and what the phone is called: the zero PhoneSays for nothing
	// more, PhonePIN with the tries left for the PIN. A *PhoneRefusedError
	// refuses with its word, as PhoneUnpaired for a key the phone doesn't
	// have for that hub; any other error refuses, and its words go to the
	// log alone. The server asks again as it lets the browser in, and
	// whenever RecheckPhones asks: a browser in is sent away as soon as Ask
	// asks it for anything.
	Ask(phone, hub string, key []byte) (name string, ask PhoneSays, err error)
	// PIN tries pin for that browser, as Ask asked for it. Right, it is nil,
	// and Ask asks nothing more of the browser after. Wrong, or not tried,
	// a *PhoneRefusedError says what now.
	PIN(phone, hub string, key []byte, pin string) error
}

// PhonePairer is the pairing secret's end of a phone's sign-in, as a one-time
// claim's is spendClaim (claim.go). Its calls come from the server's
// goroutines.
type PhonePairer interface {
	// Pairing is what a key the phone phone doesn't have, come through the
	// hub hub, is asked for now: PhonePairPIN where a PIN is to be chosen,
	// PhonePair where none is, and "" where the phone isn't being paired
	// there now. The browser is then unpaired. Where it says PhonePairPIN,
	// a key the phone has already is asked for it too, as after Forgot the
	// PIN?, and answered without the secret as it would have been.
	Pairing(phone, hub string) string
	// Pair takes p from the browser whose key is key, as Pairing asked for
	// ask. Right, it keeps key as a browser of that phone for that hub, and
	// the PIN chosen, so that Ask knows it and asks nothing more, before it
	// returns nil. A wrong secret is refused with PhoneUnpaired, and
	// counted; a right one with no PIN where one is asked for, or one that
	// isn't six digits (PhonePINRight), with PhonePairPIN, and not counted;
	// a right one the computer couldn't save with PhoneFailed, not counted.
	// An answer that is no PhonePairing comes as one with no secret.
	Pair(phone, hub string, key []byte, ask string, p PhonePairing) error
}

// PhoneDoor is the way in for the browsers of phones: a listener, for Serve,
// of the streams Bring hands it.
type PhoneDoor struct {
	key   ssh.Signer
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

// NewPhoneDoor is a door whose connections are shown key as this kakel's
// host key.
func NewPhoneDoor(key ssh.Signer) *PhoneDoor {
	return &PhoneDoor{key: key, conns: make(chan net.Conn), done: make(chan struct{})}
}

// ErrDoorClosed says a PhoneDoor took no more connections.
var ErrDoorClosed = errors.New("serve: that door is closed")

// Bring hands nc, the stream of a browser of the phone phone, that came
// through the hub hub, to the server that accepts on d, and waits until it
// does, ctx ends, or d closes. It closes nc unless it was taken.
func (d *PhoneDoor) Bring(ctx context.Context, nc net.Conn, phone, hub string) error {
	pc := &phoneConn{Conn: nc, key: d.key, phone: phone, hub: hub}
	select {
	case d.conns <- pc:
		return nil
	case <-d.done:
		_ = nc.Close()
		return ErrDoorClosed
	case <-ctx.Done():
		_ = nc.Close()
		return ctx.Err()
	}
}

// Accept takes the next stream brought.
func (d *PhoneDoor) Accept() (net.Conn, error) {
	select {
	case c := <-d.conns:
		return c, nil
	case <-d.done:
		return nil, net.ErrClosed
	}
}

// Close closes the door: Bring takes nothing more.
func (d *PhoneDoor) Close() error {
	d.once.Do(func() { close(d.done) })
	return nil
}

// Addr names the door.
func (d *PhoneDoor) Addr() net.Addr { return phoneAddr("the phones' door") }

type phoneAddr string

func (phoneAddr) Network() string  { return "kakel" }
func (a phoneAddr) String() string { return string(a) }

// phoneConn is a browser's stream that came by a PhoneDoor.
type phoneConn struct {
	net.Conn
	key        ssh.Signer
	phone, hub string
}

// phoneHandshakesAtOnce is how many of the phones' browsers may be part way
// through signing in at once, apart from everybody else's handshakesAtOnce:
// a hub can't keep the user's other computers out.
const phoneHandshakesAtOnce = 4

// PhoneHub is the hub the browser c came through, as its PhoneDoor was told,
// "" for a client that is no phone's.
func (c *Client) PhoneHub() string {
	if c == nil {
		return ""
	}
	return c.phoneHub
}

// phoneAuth fills cfg in for the browser's stream pc: its key, and then the
// secret Ask asks for. A key is taken only once it is proved, and the gate is
// asked then: offering a key says nothing of whether it is known.
func (s *Server) phoneAuth(pc *phoneConn, cfg *ssh.ServerConfig) {
	gate, pairs := s.cfg.Phones, s.cfg.PhonePairs
	refuse := func(err error) error {
		if s.cfg.OnPhoneRefused != nil {
			s.cfg.OnPhoneRefused(pc.phone, pc.hub, err)
		}
		return phoneRefused(err)
	}
	cfg.PublicKeyCallback = func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if _, ok := key.(*ssh.Certificate); ok {
			return nil, errors.New("serve: a certificate is not a key this kakel knows")
		}
		if meta.User() != WindowUser {
			return nil, errors.New("serve: a phone's browser signs in as kakel's own")
		}
		if gate == nil {
			return nil, errors.New("serve: this kakel lets no phone in")
		}
		return &ssh.Permissions{Extensions: map[string]string{keyExt: string(key.Marshal())}}, nil
	}
	cfg.VerifiedPublicKeyCallback = func(meta ssh.ConnMetadata, key ssh.PublicKey, perms *ssh.Permissions, _ string) (*ssh.Permissions, error) {
		wire := key.Marshal()
		if perms == nil || perms.Extensions[keyExt] != string(wire) {
			return nil, errors.New("serve: the key that signed was never approved")
		}
		name, ask, err := gate.Ask(pc.phone, pc.hub, wire)
		pairing := ""
		if pairs != nil {
			pairing = pairs.Pairing(pc.phone, pc.hub)
		}
		// again says a browser paired already is asked to pair again, as
		// after Forgot the PIN?: while a pairing step is open and its PIN
		// is still to be chosen, it is asked for pair-pin too, where it is
		// locked, waits, is asked for its PIN, or would be let in. With the
		// secret it pairs again, with the PIN chosen; without it, it is
		// answered as it would have been.
		again := false
		r, refused := errors.AsType[*PhoneRefusedError](err)
		switch {
		case refused && r.Says.Word == PhoneUnpaired && (pairing == PhonePair || pairing == PhonePairPIN):
			name, ask, err = "", PhoneSays{Word: pairing}, nil
		case pairing == PhonePairPIN && (err == nil || refused && (r.Says.Word == PhoneWait || r.Says.Word == PhoneLocked)):
			name, ask, err, again = "", PhoneSays{Word: PhonePairPIN}, nil, true
		}
		if err != nil {
			return nil, refuse(err)
		}
		if ask == (PhoneSays{}) {
			return door{name: name}.perms(key), nil
		}
		if ask.Word != PhonePIN && ask.Word != PhonePair && ask.Word != PhonePairPIN {
			return nil, fmt.Errorf("serve: the phone's sign-in asks for %q, which this kakel doesn't know", ask.Word)
		}
		// The key is proved: the secret follows it.
		return nil, &ssh.PartialSuccessError{Next: ssh.ServerAuthCallbacks{
			KeyboardInteractiveCallback: func(_ ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
				answers, err := challenge(phoneChallenge, ask.String(), []string{ask.Word}, []bool{false})
				if err != nil {
					return nil, err
				}
				secret := ""
				if len(answers) == 1 && len(answers[0]) <= mostPhoneSecret {
					secret = answers[0]
				}
				p, isPairing := ParsePhonePairing(secret)
				switch {
				case again && !isPairing:
					err = s.phoneAsBefore(gate, pc, wire, secret)
				case ask.Word == PhonePIN:
					err = gate.PIN(pc.phone, pc.hub, wire, secret)
				case secret == "":
					// No answer: nothing tried, while the person chooses.
					err = &PhoneRefusedError{Says: PhoneSays{Word: ask.Word}}
				default:
					err = pairs.Pair(pc.phone, pc.hub, wire, ask.Word, p)
				}
				if err != nil {
					return nil, refuse(err)
				}
				// Right: nothing more is asked now, or the browser isn't
				// let in.
				name, now, err := gate.Ask(pc.phone, pc.hub, wire)
				if err == nil && now != (PhoneSays{}) {
					err = &PhoneRefusedError{Says: now}
				}
				if err != nil {
					return nil, refuse(err)
				}
				return door{name: name}.perms(key), nil
			},
		}}
	}
}

// phoneAsBefore answers a browser paired already that was asked to pair
// again, and answered without the secret, as it would have been answered:
// six digits are tried as the PIN where the PIN is asked for, and "" gets
// what it would have got, nil where it is in.
func (s *Server) phoneAsBefore(gate PhoneGate, pc *phoneConn, wire []byte, answer string) error {
	_, ask, err := gate.Ask(pc.phone, pc.hub, wire)
	switch {
	case err != nil:
		return err
	case ask == (PhoneSays{}):
		return nil
	case ask.Word == PhonePIN && answer != "":
		return gate.PIN(pc.phone, pc.hub, wire, answer)
	}
	return &PhoneRefusedError{Says: ask}
}

// phoneStill is why the browser c may not be in now, nil while it may: the
// gate asks nothing more of it.
func (s *Server) phoneStill(c *Client) error {
	if s.cfg.Phones == nil {
		return errors.New("serve: this kakel lets no phone in")
	}
	_, ask, err := s.cfg.Phones.Ask(c.Phone.ID, c.phoneHub, []byte(c.key))
	if err == nil && ask != (PhoneSays{}) {
		err = &PhoneRefusedError{Says: ask}
	}
	return err
}

// PhoneEnded is a phone's browser RecheckPhones sent away, and why.
type PhoneEnded struct {
	Client *Client
	Why    error
}

// RecheckPhones asks the gate again about every phone's browser that is in,
// and sends away, told GoingKicked, each it no longer lets in as it is, as a
// new roster or a lock may. It returns those, with the gate's reason. They are
// told and hung up on off the caller's goroutine, within a moment, as Way.End
// does: one that stopped reading must not hold the caller up.
//
// A browser signing in while it runs is asked again after it, before it is
// let in.
func (s *Server) RecheckPhones() []PhoneEnded {
	s.mu.Lock()
	s.phoneGen++
	var phones []*Client
	for _, c := range s.clients {
		// One sent away already goes for its own reason.
		if c.Phone.ID != "" && c.going == "" {
			phones = append(phones, c)
		}
	}
	s.mu.Unlock()
	var out []PhoneEnded
	var away []goingAway
	for _, c := range phones {
		if err := s.phoneStill(c); err != nil {
			out = append(out, PhoneEnded{Client: c, Why: err})
			s.mu.Lock()
			away = append(away, s.sendingAwayLocked(c, GoingKicked))
			s.mu.Unlock()
		}
	}
	s.sendAllAway(away)
	return out
}

// phoneIn asks the gate about c one last time and lets it in, as add does,
// unless a RecheckPhones began since: then it asks again. It reports what add
// does, or false with why the gate refused.
func (s *Server) phoneIn(c *Client, d door) (old *Client, ok bool, err error) {
	for range 4 {
		s.mu.Lock()
		gen := s.phoneGen
		s.mu.Unlock()
		if err := s.phoneStill(c); err != nil {
			return nil, false, err
		}
		c.phoneGen = gen
		if old, ok = s.add(c, d); ok {
			return old, true, nil
		}
		s.mu.Lock()
		moved := s.phoneGen != gen
		s.mu.Unlock()
		if !moved {
			return nil, false, nil
		}
	}
	return nil, false, errors.New("serve: the phone's settings kept changing as it signed in")
}

// phoneOnly is the answer a phone's browser gets for what it may not open or
// ask here.
const phoneOnly = "a phone's browser doesn't do that here"

// phoneChannels and phoneRequests are what a phone's browser may open and
// ask: what the user's own other computer may, as the phone acts as you. Not
// the network's own (its roster, keys lent or carried, agent shares, offered
// ports), not this kakel's SSH agent, and not a share's. What isn't here is
// refused, so a channel or request added later is closed to phones until it
// is opened to them on purpose.
var (
	phoneChannels = map[string]bool{
		chanControl: true, SessionChannel: true, AttachInChannel: true, SessionOnChannel: true,
		SessionInChannel: true, SessionWindowChannel: true, chanFiles: true, chanScreens: true,
		chanClipboard: true, chanLog: true, chanDirect: true, chanDial: true,
	}
	phoneRequests = map[string]bool{
		reqTunnels: true, reqDisconnect: true, reqStartAgain: true, reqStartAgainConnected: true,
	}
)

// phoneAliveEvery is how often a phone's browser is asked for a sign of life,
// and phoneAliveWithin how long it has to give one: a phone that lost its
// network leaves a connection nobody else ends.
const (
	phoneAliveEvery  = 30 * time.Second
	phoneAliveWithin = 30 * time.Second
)

// reqAlive asks for a sign of life. It is OpenSSH's, which every SSH client
// answers, yes or no, as Dial's does.
const reqAlive = "keepalive@openssh.com"

// phoneAlive asks the phone's browser c for a sign of life now and then
// while ctx lasts, and sends it away when it gives none in time.
func (s *Server) phoneAlive(ctx context.Context, c *Client) {
	every := cmp.Or(s.cfg.PhoneAliveEvery, phoneAliveEvery)
	within := cmp.Or(s.cfg.PhoneAliveWithin, phoneAliveWithin)
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		answered := make(chan error, 1)
		go func() {
			_, _, err := c.conn.SendRequest(reqAlive, true, nil)
			answered <- err
		}()
		wait := time.NewTimer(within)
		select {
		case <-ctx.Done():
			wait.Stop()
			return
		case err := <-answered:
			wait.Stop()
			if err != nil {
				return
			}
			c.alive.mu.Lock()
			c.alive.heard = time.Now()
			c.alive.mu.Unlock()
		case <-wait.C:
			// Gone silent: its time since it was last heard from counts
			// as out of sight (PhoneHeard).
			c.alive.mu.Lock()
			c.alive.silent = true
			c.alive.mu.Unlock()
			s.mu.Lock()
			s.sendingAwayLocked(c, GoingKicked)
			s.mu.Unlock()
			_ = c.Close()
			return
		}
	}
}

// PhoneHeard is when the phone's browser c last gave a sign of life, and
// whether it was sent away for giving none in time. It is zero for any other
// client.
func (c *Client) PhoneHeard() (heard time.Time, silent bool) {
	c.alive.mu.Lock()
	defer c.alive.mu.Unlock()
	return c.alive.heard, c.alive.silent
}

// counted is n of a thing, one or many.
func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
