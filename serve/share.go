package serve

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"time"

	"golang.org/x/crypto/ssh"
)

// Signing in to a share.
//
// A share is a way into this window besides the allowed keys, each with
// its own scope, which Config.ScopeFor gives from the client's Share.
// Three kinds of caller sign in to one:
//
//   - a known person, by a key in the share's People;
//   - whoever opens a one-time link, by the key the link makes, which
//     lets in one caller and nobody after;
//   - whoever has the code, by any key at all, over a connection that
//     came in through a CodeDoor.
//
// Each sign-in is a seat. A seat outlives its connection: a caller whose
// connection drops keeps its place for the share's AwayFor, and comes
// back to it by signing in as BackUser with a key the seat knows. The
// key it signed in with is one, unless that was a link's, and so is any
// key it handed over with Window.Keep. It comes back to the same share,
// and so the same scope, and is not asked about again.
//
// A share that asks lets a caller in with nothing to reach and Waiting
// set, since signing in has to be over in handshakeWindow and a person
// may take longer to answer. Config.Ask is asked; yes widens the scope
// to the share's, no ends the connection with GoingRefused. Nobody
// answering in AskFor is a no too, said as GoingUnanswered.

// Share is one way into this window and who may take it.
type Share struct {
	// ID names it, for ScopeFor to tell what a client of it may reach.
	ID string

	// People are the keys of the people who sign in to it by their own
	// key. A key here signs in to this share rather than as remote
	// access, even if it is among the allowed keys too. When two shares
	// list it, the first does.
	People *Allowed

	// Code lets in any key that comes through a CodeDoor: knowing the
	// code is what lets it in. The first share with Code does.
	Code bool

	// Ask has the user asked about each caller that signs in, however
	// it signed in. Coming back to a seat already let in is not asked.
	Ask bool

	// AwayFor is how long a seat is kept for a caller whose connection
	// was lost: AwayFor when zero, and until the share ends when below
	// zero.
	AwayFor time.Duration
}

// How long things last when nobody says.
const (
	// AskFor is how long the user is asked before nobody answering is
	// taken for no.
	AskFor = 10 * time.Minute
	// AskAwayFor is how long a seat being asked about is kept for a
	// caller whose connection was lost.
	AskAwayFor = 2 * time.Minute
	// AwayFor is how long a seat let in is kept for a caller whose
	// connection was lost.
	AwayFor = 30 * time.Minute
)

// Via is how a client signed in to a share.
type Via string

const (
	// ViaPerson is by a key in the share's People.
	ViaPerson Via = "person"
	// ViaLink is by a one-time link.
	ViaLink Via = "link"
	// ViaCode is by the code, through a CodeDoor.
	ViaCode Via = "code"
)

// BackUser is the user name a caller signs in as to come back to its
// seat. Only seats are looked at for it: a key not one of a live seat's
// gets in nowhere, even one allowed in otherwise.
const BackUser = "kakel-back"

// Why a share's client is sent away, beside GoingStopped and GoingKicked.
const (
	// GoingRefused says the user said no.
	GoingRefused = "refused"
	// GoingUnanswered says nobody answered in time.
	GoingUnanswered = "unanswered"
	// GoingReplaced says the same caller came back on another
	// connection, which has the seat now.
	GoingReplaced = "replaced"
)

// CodeDoor marks the connections ln accepts as having come by the code:
// over them, any key may sign in to a share with Code. Others are
// signed in to as they would be anyway.
func CodeDoor(ln net.Listener) net.Listener { return codeDoor{ln} }

type codeDoor struct{ net.Listener }

func (d codeDoor) Accept() (net.Conn, error) {
	nc, err := d.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return byCode{nc}, nil
}

// byCode is a connection that came through a CodeDoor.
type byCode struct{ net.Conn }

// link is a one-time link made by NewLink.
type link struct {
	share string
	until time.Time
	used  bool
}

// seat is one sign-in to a share, kept while its caller is away. All of
// it is s.mu's but share, via and name, which never change.
type seat struct {
	share string
	via   Via
	name  string
	// signed is the key it signed in with, which brings it back, ""
	// for a link's, which does not.
	signed string
	// keys are more keys that bring it back, handed over with Keep.
	keys []string
	// allowed says it may reach the share's scope: asked and allowed,
	// or never to be asked.
	allowed bool
	// over says it has ended, and nothing brings it back.
	over bool
	// client is its connection, nil while it is away.
	client *Client
	// away ends it once it has been away too long. asking ends the
	// question, and askEnd takes nobody answering for no.
	away, askEnd *time.Timer
	asking       context.CancelFunc
}

// knows reports whether key, as wire bytes, brings s back.
func (st *seat) knows(key string) bool {
	return key != "" && (key == st.signed || slices.Contains(st.keys, key))
}

// mostKeys is how many keys a seat keeps beside the one it signed in
// with: a tab or two, and a kakel.
const mostKeys = 4

// The permissions a share's sign-in carries from the key's proof to the
// connection.
const (
	shareExt = "kakel-share"
	viaExt   = "kakel-via"
	backExt  = "kakel-back"
)

// NewLink makes a one-time link to the share named id, good until it is
// used or for lasts, LinkFor when zero.
func (s *Server) NewLink(id string, lasts time.Duration) (LinkSecret, error) {
	if lasts <= 0 {
		lasts = LinkFor
	}
	secret, err := newLinkSecret(s.cfg.HostKey.PublicKey())
	if err != nil {
		return LinkSecret{}, err
	}
	key, err := secret.Key()
	if err != nil {
		return LinkSecret{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return LinkSecret{}, errors.New("serve: this kakel is no longer served")
	}
	if s.shareLocked(id) == nil {
		return LinkSecret{}, fmt.Errorf("serve: there is no share %q", id)
	}
	now := time.Now()
	for k, l := range s.links {
		if l.used || now.After(l.until) {
			delete(s.links, k)
		}
	}
	if s.links == nil {
		s.links = map[string]*link{}
	}
	s.links[string(key.PublicKey().Marshal())] = &link{share: id, until: now.Add(lasts)}
	return secret, nil
}

// SetShares replaces the shares. A seat of a share that has gone ends,
// its client told GoingStopped, and so does a person's whose key the
// share no longer lists, told GoingKicked; their links go with them.
func (s *Server) SetShares(shares []Share) {
	shares = slices.Clone(shares)
	s.mu.Lock()
	s.shares = shares
	type ending struct {
		st  *seat
		why string
	}
	var ends []ending
	for st := range s.seats {
		sh := s.shareLocked(st.share)
		switch {
		case sh == nil:
			ends = append(ends, ending{st, GoingStopped})
		case st.via == ViaPerson && !listed(sh.People, st.signed):
			ends = append(ends, ending{st, GoingKicked})
		}
	}
	for k, l := range s.links {
		if s.shareLocked(l.share) == nil {
			delete(s.links, k)
		}
	}
	s.mu.Unlock()
	for _, e := range ends {
		s.endSeat(e.st, e.why)
	}
}

// listed reports whether the key with wire bytes key is among a.
func listed(a *Allowed, key string) bool {
	if a == nil {
		return false
	}
	for _, k := range a.keys {
		if string(k.Marshal()) == key {
			return true
		}
	}
	return false
}

// shareLocked is the share named id, nil for none.
func (s *Server) shareLocked(id string) *Share {
	for i := range s.shares {
		if s.shares[i].ID == id {
			return &s.shares[i]
		}
	}
	return nil
}

// door is how a key may sign in now: to remote access, when share is
// empty, or to a share.
type door struct {
	name  string
	share string
	via   Via
	back  bool
}

func (d door) perms(key ssh.PublicKey) *ssh.Permissions {
	ext := map[string]string{whoExt: d.name, keyExt: string(key.Marshal())}
	if d.share != "" {
		ext[shareExt], ext[viaExt] = d.share, string(d.via)
		if d.back {
			ext[backExt] = "1"
		}
	}
	return &ssh.Permissions{Extensions: ext}
}

func doorOf(perms *ssh.Permissions) door {
	ext := perms.Extensions
	return door{name: ext[whoExt], share: ext[shareExt], via: Via(ext[viaExt]), back: ext[backExt] != ""}
}

// doorFor is the way in key has now for a caller signing in as user,
// over a connection that came by the code or not. It spends nothing:
// a link is only spent once its key has been proved.
func (s *Server) doorFor(key ssh.PublicKey, user string, code bool) (door, error) {
	wire := string(key.Marshal())
	s.mu.Lock()
	defer s.mu.Unlock()
	if user == BackUser {
		for st := range s.seats {
			if !st.over && st.knows(wire) {
				return door{name: st.name, share: st.share, via: st.via, back: true}, nil
			}
		}
		return door{}, fmt.Errorf("serve: %s has no place to come back to", Fingerprint(key))
	}
	if l := s.links[wire]; l != nil {
		switch {
		case l.used:
			return door{}, errors.New("serve: that link has been used")
		case time.Now().After(l.until):
			return door{}, errors.New("serve: that link has run out")
		}
		return door{share: l.share, via: ViaLink}, nil
	}
	for _, sh := range s.shares {
		if name, ok := sh.People.Who(key); ok {
			return door{name: name, share: sh.ID, via: ViaPerson}, nil
		}
	}
	if name, ok := s.allowed.Load().Who(key); ok {
		return door{name: name}, nil
	}
	if code {
		for _, sh := range s.shares {
			if sh.Code {
				return door{name: Fingerprint(key), share: sh.ID, via: ViaCode}, nil
			}
		}
	}
	return door{}, fmt.Errorf("serve: %s is not allowed to connect", Fingerprint(key))
}

// spendLink spends the link key signs in by, reporting whether it was
// still there to spend. Of two callers that prove it at once, one does.
func (s *Server) spendLink(key ssh.PublicKey) bool {
	wire := key.Marshal()
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.links[string(wire)]
	if l == nil || l.used || time.Now().After(l.until) {
		return false
	}
	l.used = true
	return true
}

// seatLocked gives c a seat by the door it came in at: the one it comes
// back to, or a new one. It reports false when there is none for it
// now: its share or its seat has ended since it was let past the door.
// old is a client c takes the seat from, to send away.
func (s *Server) seatLocked(c *Client, d door) (old *Client, ok bool) {
	sh := s.shareLocked(d.share)
	if sh == nil {
		return nil, false
	}
	if d.back {
		for st := range s.seats {
			if st.over || st.share != d.share || !st.knows(c.key) {
				continue
			}
			old, st.client = st.client, c
			if st.away != nil {
				st.away.Stop()
				st.away = nil
			}
			c.seat, c.back = st, true
			if !st.allowed {
				c.held.scope, c.held.waiting = &Scope{}, true
			}
			return old, true
		}
		// Ended, as its time away ran out while it came back.
		return nil, false
	}
	if d.via == ViaPerson && !listed(sh.People, c.key) {
		return nil, false
	}
	st := &seat{share: d.share, via: d.via, name: d.name, client: c, allowed: !sh.Ask}
	if d.via != ViaLink {
		st.signed = c.key
	}
	if s.seats == nil {
		s.seats = map[*seat]struct{}{}
	}
	s.seats[st] = struct{}{}
	c.seat = st
	if sh.Ask {
		c.held.scope, c.held.waiting = &Scope{}, true
		ctx, cancel := context.WithCancel(context.Background())
		st.asking = cancel
		askFor := s.cfg.AskFor
		if askFor <= 0 {
			askFor = AskFor
		}
		st.askEnd = time.AfterFunc(askFor, func() { s.endSeat(st, GoingUnanswered) })
		go s.ask(ctx, st, c)
	}
	return nil, true
}

// ask asks the user about the caller in st, which c brought, and does as
// they say.
func (s *Server) ask(ctx context.Context, st *seat, c *Client) {
	allow := s.cfg.Ask != nil && s.cfg.Ask(ctx, c)
	s.answered(st, allow)
}

// answered lets st in, or ends it, as the user said. An answer to a seat
// that has ended meanwhile, or been answered, changes nothing.
func (s *Server) answered(st *seat, allow bool) {
	s.mu.Lock()
	if st.over || st.allowed {
		s.mu.Unlock()
		return
	}
	if !allow {
		s.mu.Unlock()
		s.endSeat(st, GoingRefused)
		return
	}
	st.allowed = true
	s.stopAskingLocked(st)
	c := st.client
	if c == nil {
		// Away: kept from now as long as a seat let in is.
		s.awayLocked(st)
	}
	s.mu.Unlock()
	if c != nil {
		s.letIn(c)
	}
}

// stopAskingLocked ends the question about st.
func (s *Server) stopAskingLocked(st *seat) {
	if st.askEnd != nil {
		st.askEnd.Stop()
		st.askEnd = nil
	}
	if st.asking != nil {
		st.asking()
		st.asking = nil
	}
}

// letIn widens c, which waited, to its share's scope, and tells it what
// it reaches now.
func (s *Server) letIn(c *Client) {
	sc := s.shareScope(c)
	c.held.mu.Lock()
	if !c.held.waiting {
		c.held.mu.Unlock()
		return
	}
	c.held.scope, c.held.waiting = sc, false
	c.held.mu.Unlock()
	s.sayAgain(c)
}

// shareScope is the scope a client of a share is held to once it is in:
// as ScopeFor says, nil for everything, and nothing at all without a
// ScopeFor to say.
func (s *Server) shareScope(c *Client) *Scope {
	if s.cfg.ScopeFor == nil {
		return &Scope{Panes: []string{}}
	}
	sc := s.cfg.ScopeFor(c)
	if sc == nil {
		return nil
	}
	return &Scope{Panes: slices.Clone(sc.Panes), Type: sc.Type}
}

// sayAgain tells c's control channels what it reaches now.
func (s *Server) sayAgain(c *Client) {
	for _, w := range s.watchers() {
		if w.client == c {
			s.sayFirst(w)
		}
	}
}

// awayLocked begins st's time away, or carries it on from now with the
// time a seat in its state has.
func (s *Server) awayLocked(st *seat) {
	if st.away != nil {
		st.away.Stop()
		st.away = nil
	}
	d := s.cfg.AskAwayFor
	if d <= 0 {
		d = AskAwayFor
	}
	if st.allowed {
		d = AwayFor
		if sh := s.shareLocked(st.share); sh != nil && sh.AwayFor != 0 {
			d = sh.AwayFor
		}
	}
	if d < 0 {
		// Kept until the share ends.
		return
	}
	st.away = time.AfterFunc(d, func() {
		s.mu.Lock()
		gone := st.client == nil
		s.mu.Unlock()
		if gone {
			s.endSeat(st, "")
		}
	})
}

// leftSeat is c's connection gone: its seat begins its time away.
func (s *Server) leftSeat(c *Client) {
	st := c.seat
	if st == nil {
		return
	}
	s.mu.Lock()
	if st.over || st.client != c {
		s.mu.Unlock()
		return
	}
	st.client = nil
	if st.signed == "" && len(st.keys) == 0 {
		// A link's, with no key handed over: nothing can bring it back,
		// so it is not kept, and any question about it is withdrawn.
		s.mu.Unlock()
		s.endSeat(st, "")
		return
	}
	s.awayLocked(st)
	s.mu.Unlock()
}

// endSeat ends st, sends its client away with why, and forgets every
// key that would bring it back.
func (s *Server) endSeat(st *seat, why string) {
	s.mu.Lock()
	if st.over {
		s.mu.Unlock()
		return
	}
	st.over = true
	delete(s.seats, st)
	s.stopAskingLocked(st)
	if st.away != nil {
		st.away.Stop()
		st.away = nil
	}
	c := st.client
	st.client = nil
	s.mu.Unlock()
	if c != nil {
		if why != "" {
			s.GoingTo(c, why)
		}
		_ = c.Close()
	}
}

// endSeats ends every seat, for a server that is closing: their
// questions stop standing, and their time away stops counting.
func (s *Server) endSeats() {
	s.mu.Lock()
	seats := make([]*seat, 0, len(s.seats))
	for st := range s.seats {
		seats = append(seats, st)
	}
	s.mu.Unlock()
	for _, st := range seats {
		s.endSeat(st, "")
	}
}

// keepData is what a key handed over with Keep signs: proof that whoever
// hands it over holds it, made for this connection and no other.
func keepData(session []byte) []byte {
	return append([]byte("kakel keep key v1\x00"), session...)
}

// keep takes a key c hands over to come back to its seat with.
func (s *Server) keep(c *Client, payload []byte) error {
	st := c.seat
	if st == nil {
		return errors.New("only a share's seat is kept")
	}
	var said keepKey
	if err := ssh.Unmarshal(payload, &said); err != nil {
		return errors.New("that request could not be read")
	}
	key, err := ssh.ParsePublicKey(said.Key)
	if err != nil {
		return errors.New("that is not a key")
	}
	if _, ok := key.(*ssh.Certificate); ok {
		return errors.New("a certificate is not a key this kakel knows")
	}
	var sig ssh.Signature
	if err := ssh.Unmarshal(said.Sig, &sig); err != nil {
		return errors.New("that signature could not be read")
	}
	if err := key.Verify(keepData(c.conn.SessionID()), &sig); err != nil {
		return errors.New("the key did not sign for this connection")
	}
	wire := string(key.Marshal())
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case st.over || st.client != c:
		return errors.New("this seat has ended")
	case st.knows(wire):
		return nil
	case s.links[wire] != nil:
		return errors.New("a link's key is not kept")
	case len(st.keys) >= mostKeys:
		st.keys = st.keys[1:]
	}
	st.keys = append(st.keys, wire)
	c.held.mu.Lock()
	c.held.kept = key
	c.held.mu.Unlock()
	return nil
}

// Share is the share c signed in to, "" for a client of remote access.
func (c *Client) Share() string {
	if c == nil || c.seat == nil {
		return ""
	}
	return c.seat.share
}

// Via is how c signed in to its share, "" for a client of remote access.
func (c *Client) Via() Via {
	if c == nil || c.seat == nil {
		return ""
	}
	return c.seat.via
}

// Back reports whether c came back to a seat it had before.
func (c *Client) Back() bool { return c != nil && c.back }

// Waiting reports whether c waits for the user to let it in.
func (c *Client) Waiting() bool {
	if c == nil {
		return false
	}
	c.held.mu.Lock()
	defer c.held.mu.Unlock()
	return c.held.waiting
}

// Key is the key to know c by again, to remember it as a person: the
// last it handed over with Keep, or else the one it signed in with. It
// is nil for a client that signed in by a link and handed nothing over,
// as the link's key is anybody's who has the link.
func (c *Client) Key() ssh.PublicKey {
	if c == nil {
		return nil
	}
	c.held.mu.Lock()
	kept := c.held.kept
	c.held.mu.Unlock()
	if kept != nil {
		return kept
	}
	if c.seat != nil && c.seat.via == ViaLink && !c.back {
		// The link's own key, anybody's who has the link. One that came
		// back signed in with a key it handed over.
		return nil
	}
	key, err := ssh.ParsePublicKey([]byte(c.key))
	if err != nil {
		return nil
	}
	return key
}
