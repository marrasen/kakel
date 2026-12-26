package serve

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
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
//     came in through the CodeDoor made for that share and that code.
//
// A caller may name the share it signs in to in the SSH user name, as
// ShareUser makes it. A known person of several shares has to, to sign
// in to any but the first that lists them. A connection through a
// CodeDoor signs in to the door's own share and no other, whatever it
// names: a person of that share as that person, any other key by the
// code. Remote access, through a CodeDoor or not, is by a user name that
// names no share. A ShareDoor, as a share's streams through a relay come
// through, is for its own share as well, and takes neither the code nor
// remote access.
//
// Each sign-in is a seat, for one key in one share: the same key may
// hold a seat in each of several shares. A seat outlives its connection:
// a caller whose connection drops keeps its place for the share's
// AwayFor, and comes back to it by signing in as BackTo(share) with a
// key the seat knows. The key it signed in with is one, unless that was
// a link's, and so is any key it handed over with Window.Keep. Plain
// BackUser comes back too, while the key knows a seat in one share
// only. It comes back to the same share, and so the same scope, and is
// not asked about again. Signing in again as usual with a key a seat
// knows takes that seat too. A client learns the share it is in with
// Window.Share, to name it when it comes back.
//
// The host ends a seat for good with Server.Kick, and every seat with
// Server.KickAll: nothing brings a kicked seat back.
//
// A share holds at most MostSeats seats by a code or a link, away or
// not; its people do not count against that. Sign-ins by a code are
// slowed down once there are many of them, from one address or in all.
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
	// access, even if it is among the allowed keys too. When several
	// shares list it, it signs in to the one it names, or else the first.
	People *Allowed

	// Code lets in any key that comes through a CodeDoor made for this
	// share and its CodeVersion: knowing the code is what lets it in.
	// Turning it off sends away every seat that came in by it.
	Code bool

	// CodeVersion tells one code from the next: it changes whenever the
	// code does. A new version sends away every seat that came in by the
	// code before, and the doors made for it let nobody in after.
	CodeVersion uint64

	// Ask has the user asked about each caller that signs in, however
	// it signed in. Coming back to a seat already let in is not asked.
	Ask bool

	// AwayFor is how long a seat is kept for a caller whose connection
	// was lost: AwayFor when zero, and until the share ends when below
	// zero.
	AwayFor time.Duration

	// MostSeats is how many seats by a code or a link it holds at once,
	// away or not: the constant MostSeats when zero. Nobody more signs in
	// by either until one ends. Its People are not counted, nor held to
	// it: there is a seat for each of them.
	MostSeats int

	// Named has whoever signs in by a link say who they are, with
	// Window.Join, before they are asked about or let in: as a guest of
	// a window shared by a link does. They wait meanwhile, told
	// WaitName. A kakel too old to say is sent away, told GoingUpdate.
	// People sign in by their own key, which says who they are, and
	// callers by the code are asked about as they come: Connect to
	// Another kakel signs in by the code and never says a name.
	Named bool

	// Lasting lets a caller come back as KeptUser: with a key it kept
	// past the page it signed in from, as a browser keeps one for its
	// other tabs. Without it, only BackUser and BackTo bring a seat back.
	Lasting bool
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
	// MostSeats is how many seats by a code or a link a share holds at
	// once.
	MostSeats = 16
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
// seat, when the key knows a seat in one share only. Only seats are
// looked at for it: a key not one of a live seat's gets in nowhere, even
// one allowed in otherwise. BackTo names the share as well.
const BackUser = "kakel-back"

// KeptUser is BackUser for a caller whose key was kept past the page it
// signed in from, as a browser keeps one for its other tabs: it comes
// back only to a share that is Lasting.
const KeptUser = "kakel-back-kept"

// The user names that name a share: each is its prefix and the share's
// ID after it. No login name has a "/" in it, and kakel's own are
// WindowUser and BackUser, so none of them is read as one of these.
const (
	shareUserPrefix = "kakel-share/"
	backUserPrefix  = BackUser + "/"
)

// ShareUser is the user name to sign in to the share named id as: by a
// key in its People, a link to it, or its code. Signing in with it is
// to that share or nowhere.
func ShareUser(id string) string { return shareUserPrefix + id }

// BackTo is the user name to come back to the seat in the share named
// id as.
func BackTo(id string) string { return backUserPrefix + id }

// userShare reads a user name: the share it names, "" for none, and
// whether it is to come back.
func userShare(user string) (share string, back bool, err error) {
	switch {
	case user == BackUser, user == KeptUser:
		return "", true, nil
	case strings.HasPrefix(user, backUserPrefix):
		share, back = strings.TrimPrefix(user, backUserPrefix), true
	case strings.HasPrefix(user, shareUserPrefix):
		share = strings.TrimPrefix(user, shareUserPrefix)
	default:
		return "", false, nil
	}
	if share == "" {
		return "", false, errors.New("serve: that user name names no share")
	}
	return share, back, nil
}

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

// CodeDoor marks the connections ln accepts as having come by the code
// of the share named share, at its CodeVersion version: over them, any
// key may sign in to that share, while it has Code on at that version.
// They sign in to no other share at all, however the key is known or
// whatever share the user name names: a person of this share signs in
// as that person, a link's key only to this share, and a person of
// another share by the code, as any key. Remote access, by a user name
// naming no share, signs in over them as it would anyway.
func CodeDoor(ln net.Listener, share string, version uint64) net.Listener {
	return codeDoor{ln, codeWay{share: share, version: version}}
}

// ShareDoor marks the connections ln accepts as having come to the
// share named share and nothing else, as a share's streams through a
// relay do: whoever has the share's address there has no more than that.
// Over them a key signs in to that share as one of its people, by one of
// its links, or back to its seat in it, and to nothing else. Its code is
// not taken, which needs a CodeDoor, and remote access is not reached
// either, even with a key allowed it. With share "" it lets nobody in.
func ShareDoor(ln net.Listener, share string) net.Listener {
	return codeDoor{ln, codeWay{share: share, alone: true}}
}

// LinkDoor is a ShareDoor for a share whose callers come by its links,
// as a window shared by a link is. Over it, and nowhere else, a kakel
// too old to speak serve, opening a link, is told to update: its first
// line is listened for before this end says its own.
func LinkDoor(ln net.Listener, share string) net.Listener {
	return codeDoor{ln, codeWay{share: share, alone: true, links: true}}
}

type codeDoor struct {
	net.Listener
	way codeWay
}

func (d codeDoor) Accept() (net.Conn, error) {
	nc, err := d.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return byCode{nc, d.way}, nil
}

// codeWay is the share, and the version of its code, a connection came
// by. Its share is "" for a connection that came by no code. alone says
// it came through a ShareDoor: to the share, and by no code. links says
// it came through a LinkDoor.
type codeWay struct {
	share   string
	version uint64
	alone   bool
	links   bool
}

// byCode is a connection that came through a CodeDoor or a ShareDoor.
type byCode struct {
	net.Conn
	way codeWay
}

// codeWayOf is the code nc came by.
func codeWayOf(nc net.Conn) codeWay {
	if b, ok := nc.(byCode); ok {
		return b.way
	}
	return codeWay{}
}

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
	// version is the CodeVersion of the code it came in by, ViaCode.
	version uint64
	// signed is the key it signed in with, which brings it back, ""
	// for a link's, which does not.
	signed string
	// keys are more keys that bring it back, handed over with Keep.
	keys []string
	// lasting are keys that bring it back from past the page it signed
	// in from, handed over with KeepLasting: only while its share is
	// Lasting, and forgotten as it stops being.
	lasting []string
	// allowed says it may reach the share's scope: asked and allowed,
	// or never to be asked.
	allowed bool
	// over says it has ended, and nothing brings it back.
	over bool
	// limits are what it may still do, for a guest by a link or a
	// code, nil for a person: see limits.go. Set as it is made.
	limits *seatLimits
	// client is its connection, nil while it is away.
	client *Client
	// way is the Way its client came in by last, nil for a listener the
	// server started with: Way.End ends it.
	way *Way
	// arriving counts the callers let past the door to come back to it
	// that have not taken it yet. Its time away does not end it while
	// one is on its way: lapsed says the time ran out meanwhile, and it
	// ends once the last of them has failed to take it.
	arriving int
	lapsed   bool
	// named says the caller has said who it is, guest and about: from
	// the start, but for a share that is Named.
	named        bool
	guest, about string
	// link is the key, as wire bytes, of the link a caller to a Named
	// share came by, until it says who it is: only that spends the link.
	// Until then the seat ends quietly, as its caller leaves or takes too
	// long, and the link is good still.
	link string
	// away ends it once it has been away too long. asking ends the
	// question, and askEnd takes nobody answering for no. A timer that
	// fires once another has taken its place does nothing.
	away, askEnd *time.Timer
	asking       context.CancelFunc
}

// knows reports whether key, as wire bytes, brings s back.
func (st *seat) knows(key string) bool {
	return key != "" && (key == st.signed || slices.Contains(st.keys, key) || slices.Contains(st.lasting, key))
}

// mostKeys is how many keys a seat keeps beside the one it signed in
// with: a tab or two, and a kakel.
const mostKeys = 4

// The permissions a share's sign-in carries from the key's proof to the
// connection.
const (
	shareExt   = "kakel-share"
	viaExt     = "kakel-via"
	backExt    = "kakel-back"
	versionExt = "kakel-code-version"
	claimExt   = "kakel-claim"
	borrowExt  = "kakel-borrow"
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
			s.spentLinkLocked(k)
		}
	}
	if s.links == nil {
		s.links = map[string]*link{}
	}
	s.links[string(key.PublicKey().Marshal())] = &link{share: id, until: now.Add(lasts)}
	return secret, nil
}

// LinkWaiting reports whether the link with secret is still waiting
// to be opened: made, not yet used, not let go and not run out.
func (s *Server) LinkWaiting(secret LinkSecret) bool {
	key, err := secret.Key()
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.links[string(key.PublicKey().Marshal())]
	return l != nil && !l.used && time.Now().Before(l.until)
}

// SetShares replaces the shares. A seat of a share that has gone ends,
// its client told GoingStopped; their links go with them. So does a
// person's whose key the share no longer lists, and one that came by a
// code that is now off or changed, told GoingKicked. The seats end
// before it returns; whoever was in them is told and hung up on after,
// off the caller's goroutine.
func (s *Server) SetShares(shares []Share) {
	shares = slices.Clone(shares)
	var ends []goingAway
	s.mu.Lock()
	s.shares = shares
	for st := range s.seats {
		why := ""
		sh := s.shareLocked(st.share)
		if sh == nil || !sh.Lasting {
			// No longer let back from past a page: the keys kept for
			// that bring back nothing, even should it be again.
			st.lasting = nil
		}
		switch {
		case sh == nil:
			why = GoingStopped
		case st.via == ViaPerson && !listed(sh.People, st.signed):
			why = GoingKicked
		case st.via == ViaCode && (!sh.Code || sh.CodeVersion != st.version):
			why = GoingKicked
		default:
			continue
		}
		// Ended under the same lock the shares change under, so nobody
		// comes back to it in between.
		ends = append(ends, s.sendingAwayLocked(s.endSeatLocked(st, why), why))
	}
	for k, l := range s.links {
		if s.shareLocked(l.share) == nil {
			s.spentLinkLocked(k)
		}
	}
	for id, k := range s.kicked {
		if sh := s.shareLocked(id); sh == nil || !sh.Code || sh.CodeVersion != k.version {
			delete(s.kicked, id)
		}
	}
	s.mu.Unlock()
	s.sendAllAway(ends)
}

// spentLinkLocked lets go of the link whose key has wire bytes key, and
// keeps its key among those never to be kept: whoever has the link has
// the key, so a seat coming back by it would be anybody's with the link.
func (s *Server) spentLinkLocked(key string) {
	delete(s.links, key)
	if s.spentLinks == nil {
		s.spentLinks = map[string]struct{}{}
	}
	s.spentLinks[key] = struct{}{}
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
	// version is the CodeVersion of the code, for a door ViaCode.
	version uint64
	// claim says the key is let in once the one-time claim follows it; see Config.Claim.
	claim bool
	// borrow says the key is let in only to borrow the keys this kakel
	// lends: see SetBorrowers.
	borrow bool
}

func (d door) perms(key ssh.PublicKey) *ssh.Permissions {
	ext := map[string]string{whoExt: d.name, keyExt: string(key.Marshal())}
	if d.share != "" {
		ext[shareExt], ext[viaExt] = d.share, string(d.via)
		ext[versionExt] = strconv.FormatUint(d.version, 10)
		if d.back {
			ext[backExt] = "1"
		}
	}
	if d.claim {
		ext[claimExt] = "1"
	}
	if d.borrow {
		ext[borrowExt] = "1"
	}
	return &ssh.Permissions{Extensions: ext}
}

func doorOf(perms *ssh.Permissions) door {
	ext := perms.Extensions
	version, _ := strconv.ParseUint(ext[versionExt], 10, 64)
	return door{name: ext[whoExt], share: ext[shareExt], via: Via(ext[viaExt]), back: ext[backExt] != "", version: version,
		claim: ext[claimExt] != "", borrow: ext[borrowExt] != ""}
}

// doorFor is the way in key has now for a caller signing in as user,
// over a connection that came by code, or by none. It spends nothing:
// a link is only spent once its key has been proved.
func (s *Server) doorFor(key ssh.PublicKey, user string, code codeWay) (door, error) {
	wire := string(key.Marshal())
	named, back, err := userShare(user)
	if err != nil {
		return door{}, err
	}
	if code.alone && code.share == "" {
		// A share's door that names no share leads nowhere.
		return door{}, errors.New("serve: that door is to no share")
	}
	// only is the one share this sign-in may be to, "" for any: the one
	// named, and through a code door, the door's own.
	only := named
	if code.share != "" {
		if named != "" && named != code.share {
			return door{}, errors.New("serve: that door is to another share")
		}
		only = code.share
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, spent := s.spentLinks[wire]
	if back && (s.links[wire] == nil && !spent) {
		st, err := s.backSeatLocked(wire, only)
		if err != nil {
			return door{}, fmt.Errorf("serve: %s %w", Fingerprint(key), err)
		}
		// A key kept past its page is known as one by the seat, however
		// it signs in: a caller need not say so for it to count.
		if (user == KeptUser || slices.Contains(st.lasting, wire)) && !s.lastingLocked(st.share) {
			return door{}, fmt.Errorf("serve: %s was kept past its page, which its share does not let", Fingerprint(key))
		}
		return door{name: st.name, share: st.share, via: st.via, back: true, version: st.version}, nil
	}
	// A link's key brings nothing back, so coming back with one is
	// signing in by it: a guest offers its own key to come back with,
	// and the link's after it, in one sign-in.
	if spent {
		return door{}, &goneError{why: GoingUsed}
	}
	if l := s.links[wire]; l != nil {
		switch {
		case l.used:
			return door{}, &goneError{why: GoingUsed}
		case time.Now().After(l.until):
			return door{}, &goneError{why: GoingExpired}
		case only != "" && l.share != only:
			return door{}, errors.New("serve: that link is to another share")
		}
		return s.roomLocked(door{share: l.share, via: ViaLink}, wire)
	}
	for _, sh := range s.shares {
		if only != "" && sh.ID != only {
			continue
		}
		if name, ok := sh.People.Who(key); ok {
			return s.roomLocked(door{name: name, share: sh.ID, via: ViaPerson}, wire)
		}
	}
	if name, ok := s.allowed.Load().Who(key); ok {
		if named != "" || code.alone {
			// The owner's own keys reach everything without a share,
			// and take no seat in one, by its code or otherwise.
			return door{}, errors.New("serve: that key reaches this kakel without a share")
		}
		return door{name: name}, nil
	}
	if name, ok := s.borrowers.Load().Who(key); ok && named == "" && !code.alone && code.share == "" {
		return door{name: name, borrow: true}, nil
	}
	if code.share != "" && !code.alone {
		// The door's own share, and no other, at the door's own code.
		sh := s.shareLocked(code.share)
		switch {
		case sh == nil || !sh.Code:
			return door{}, errors.New("serve: that code lets nobody in now")
		case sh.CodeVersion != code.version:
			return door{}, errors.New("serve: that code has been changed")
		case s.kickedLocked(sh.ID, sh.CodeVersion, wire):
			return door{}, errors.New("serve: you were disconnected; ask for a new code")
		}
		return s.roomLocked(door{name: Fingerprint(key), share: sh.ID, via: ViaCode, version: code.version}, wire)
	}
	if named != "" {
		return door{}, fmt.Errorf("serve: %s is not let in to that share", Fingerprint(key))
	}
	if s.claim != "" && !code.alone && code.share == "" {
		// Past the door once the one-time claim follows the key
		return door{claim: true}, nil
	}
	return door{}, fmt.Errorf("serve: %s is not allowed to connect", Fingerprint(key))
}

// backSeatLocked is the seat key, as wire bytes, comes back to: its seat
// in the share named only, or, when only is "", its one seat. The error
// says why there is none, after the key's name.
func (s *Server) backSeatLocked(wire, only string) (*seat, error) {
	var found *seat
	for st := range s.seats {
		if st.over || !st.knows(wire) || only != "" && st.share != only {
			continue
		}
		if found != nil {
			if only == "" {
				return nil, errors.New("has places in more than one share, and has to name the one to come back to")
			}
			return nil, errors.New("brings back more than one place")
		}
		found = st
	}
	if found == nil {
		if why := s.endedWhy[wire]; why != "" {
			return nil, &goneError{why: why}
		}
		return nil, errors.New("has no place to come back to")
	}
	return found, nil
}

// lastingLocked reports whether the share named id is Lasting.
func (s *Server) lastingLocked(id string) bool {
	for _, sh := range s.shares {
		if sh.ID == id {
			return sh.Lasting
		}
	}
	return false
}

// seatInLocked is the seat in the share named share that key, as wire
// bytes, brings back, nil for none. No key brings back two in one share:
// what signs in or keeps a key makes sure of that. Should two ever know
// it, neither is given.
func (s *Server) seatInLocked(share, wire string) (*seat, error) {
	var found *seat
	for st := range s.seats {
		if st.over || st.share != share || !st.knows(wire) {
			continue
		}
		if found != nil {
			return nil, errors.New("serve: that key brings back more than one place")
		}
		found = st
	}
	return found, nil
}

// roomLocked is d, if a caller signing in with key wire may have a seat
// by it: the seat in d's share that knows the key already, or a new one.
// A person always has room; a code or a link has while the share's
// seats by either are fewer than its most.
func (s *Server) roomLocked(d door, wire string) (door, error) {
	st, err := s.seatInLocked(d.share, wire)
	switch {
	case err != nil:
		return door{}, err
	case st != nil:
		// Takes its own seat over.
		return d, nil
	}
	sh := s.shareLocked(d.share)
	if sh == nil {
		return door{}, errors.New("serve: that share has ended")
	}
	if d.via != ViaPerson && s.cappedSeatsLocked(d.share) >= mostSeats(sh) {
		return door{}, errors.New("serve: that share is full")
	}
	return d, nil
}

// cappedSeatsLocked is how many seats the share named id holds by a code
// or a link: those its MostSeats counts.
func (s *Server) cappedSeatsLocked(id string) int {
	n := 0
	for st := range s.seats {
		if st.share == id && !st.over && st.via != ViaPerson {
			n++
		}
	}
	return n
}

// mostSeats is how many seats sh holds at once.
func mostSeats(sh *Share) int {
	if sh.MostSeats > 0 {
		return sh.MostSeats
	}
	return MostSeats
}

// spendLink spends the link key signs in by, reporting whether it was
// still there to spend. Of two callers that prove it at once, one does.
// A link to a Named share is not spent here, as its caller signs in,
// but as it says who it is: see spendLinkLocked.
func (s *Server) spendLink(key ssh.PublicKey) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.spendLinkLocked(string(key.Marshal())) == ""
}

// spendLinkLocked spends the link whose key has wire bytes wire, "" when
// it did, and otherwise why it could not: GoingUsed for a link used or
// let go, GoingExpired for one run out.
func (s *Server) spendLinkLocked(wire string) string {
	l := s.links[wire]
	switch {
	case l == nil || l.used:
		return GoingUsed
	case time.Now().After(l.until):
		return GoingExpired
	}
	l.used = true
	return ""
}

// spentAtSignIn reports whether a link to the share named id is spent as
// its caller signs in: but for a Named share's, whose callers spend it
// as they say who they are.
func (s *Server) spentAtSignIn(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	sh := s.shareLocked(id)
	return sh == nil || !sh.Named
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
	// The way in is checked again here, under the lock SetShares takes:
	// what let the key past the door may have gone since.
	switch {
	case d.via == ViaPerson && !d.back && !listed(sh.People, c.key):
		return nil, false
	case d.via == ViaCode && (!sh.Code || sh.CodeVersion != d.version):
		return nil, false
	}
	known, err := s.seatInLocked(d.share, c.key)
	switch {
	case err != nil:
		return nil, false
	case known != nil:
		// Back, or signing in again with a key its seat knows: either
		// way, it takes that seat over.
		return s.takeSeatLocked(known, c), true
	case d.back:
		// Its seat ended as it came back: its time away ran out, or the
		// host kicked it.
		return nil, false
	case d.via != ViaPerson && s.cappedSeatsLocked(d.share) >= mostSeats(sh):
		return nil, false
	}
	unnamed := sh.Named && d.via == ViaLink
	st := &seat{share: d.share, via: d.via, name: d.name, client: c, way: c.way, allowed: !sh.Ask && !unnamed,
		version: d.version, named: !unnamed}
	if limited(d.via) {
		st.limits = newSeatLimits()
	}
	if d.via != ViaLink {
		st.signed = c.key
	} else if unnamed {
		st.link = c.key
	}
	if s.seats == nil {
		s.seats = map[*seat]struct{}{}
	}
	s.seats[st] = struct{}{}
	c.seat = st
	if !st.allowed {
		c.held.scope, c.held.waiting, c.held.unnamed = &Scope{}, true, !st.named
		s.askEndLocked(st, s.askFor())
	}
	if sh.Ask && st.named {
		s.beginAskLocked(st, c)
	}
	return nil, true
}

// askFor is how long the user has to answer, and a caller to say who it
// is.
func (s *Server) askFor() time.Duration {
	if s.cfg.AskFor > 0 {
		return s.cfg.AskFor
	}
	return AskFor
}

// beginAskLocked asks the user about the caller in st, which c brought.
func (s *Server) beginAskLocked(st *seat, c *Client) {
	ctx, cancel := context.WithCancel(context.Background())
	st.asking = cancel
	go s.ask(ctx, st, c)
}

// askEndLocked takes nobody answering about st in d for no.
func (s *Server) askEndLocked(st *seat, d time.Duration) {
	if st.askEnd != nil {
		st.askEnd.Stop()
	}
	// Checked and ended in one hold of the lock, as the time away is.
	var t *time.Timer
	t = time.AfterFunc(d, func() {
		s.mu.Lock()
		if st.askEnd != t || st.allowed {
			// Answered as this fired.
			s.mu.Unlock()
			return
		}
		why := GoingUnanswered
		if st.link != "" {
			// Never said who it is: the link is good still, and the
			// caller is not told it is over, only hung up on.
			why = ""
		}
		c := s.endSeatLocked(st, GoingUnanswered)
		s.mu.Unlock()
		s.sendAway(c, why)
	})
	// Set under the lock the timer takes, so it sees itself here.
	st.askEnd = t
}

// takeSeatLocked gives c the seat st, the seat's client before it
// returned to be sent away. c waits as long as the seat is not let in.
func (s *Server) takeSeatLocked(st *seat, c *Client) (old *Client) {
	old, st.client, st.way = st.client, c, c.way
	if st.away != nil {
		st.away.Stop()
		st.away = nil
	}
	st.lapsed = false
	c.seat, c.back = st, true
	c.said.mu.Lock()
	c.said.guest, c.said.about = st.guest, st.about
	c.said.mu.Unlock()
	if !st.allowed {
		c.held.scope, c.held.waiting, c.held.unnamed = &Scope{}, true, !st.named
	}
	return old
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
		c := s.endSeatLocked(st, GoingRefused)
		s.mu.Unlock()
		s.sendAway(c, GoingRefused)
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
		s.letIn(c, true)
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
// it reaches now. asked says the user allowed it: see OnLetIn.
func (s *Server) letIn(c *Client, asked bool) {
	sc := s.shareScope(c)
	c.held.mu.Lock()
	if !c.held.waiting {
		c.held.mu.Unlock()
		return
	}
	c.held.scope, c.held.waiting = sc, false
	c.held.mu.Unlock()
	s.keepFolders(c)
	s.sayAgain(c)
	if s.cfg.OnLetIn != nil {
		s.cfg.OnLetIn(c, asked)
	}
}

// shareScope is the scope a client of a share is held to once it is in:
// as ScopeFor says, nil for everything, and nothing at all without a
// ScopeFor to say.
func (s *Server) shareScope(c *Client) *Scope {
	if s.cfg.ScopeFor == nil {
		return &Scope{Panes: []string{}}
	}
	return s.cfg.ScopeFor(c).clone()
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
	// Checked and ended in one hold of the lock, so a caller coming back
	// either finds the seat, and this sees it back and does nothing, or
	// finds it ended. A timer stopped too late to stop it is not the
	// seat's away any more, and does nothing either.
	st.lapsed = false
	var t *time.Timer
	t = time.AfterFunc(d, func() {
		s.mu.Lock()
		if st.away != t || st.client != nil {
			s.mu.Unlock()
			return
		}
		if st.arriving > 0 {
			// A caller let past the door is taking it now.
			st.lapsed = true
			s.mu.Unlock()
			return
		}
		c := s.endSeatLocked(st, GoingAway)
		s.mu.Unlock()
		s.sendAway(c, "")
	})
	// Set under the lock the timer takes, so it sees itself here.
	st.away = t
}

// claimSeat holds the seat a caller coming back by d with key wire has
// just been let past the door to, so its time away running out does not
// end it before the caller takes it. It reports false when the seat has
// ended since. Whatever comes of the caller, unclaimSeat lets go of it.
func (s *Server) claimSeat(d door, wire string) (*seat, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.seatInLocked(d.share, wire)
	if err != nil || st == nil {
		return nil, false
	}
	st.arriving++
	return st, true
}

// unclaimSeat lets go of st, claimed by a caller that has taken it now or
// never will. A seat whose time away ran out meanwhile, and that nobody
// took, ends.
func (s *Server) unclaimSeat(st *seat) {
	if st == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st.arriving--
	if st.arriving == 0 && st.lapsed && st.client == nil {
		s.endSeatLocked(st, GoingAway)
	}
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
		why := GoingStopped
		if st.link != "" {
			// Quietly, with the link still good.
			why = GoingAway
		}
		s.endSeatLocked(st, why)
		s.mu.Unlock()
		return
	}
	s.awayLocked(st)
	s.mu.Unlock()
}

// endSeat ends st, sends its client away with why, and forgets every
// key that would bring it back.
func (s *Server) endSeat(st *seat, why string) {
	s.mu.Lock()
	c := s.endSeatLocked(st, why)
	s.mu.Unlock()
	s.sendAway(c, why)
}

// endSeatLocked ends st and forgets every key that would bring it back.
// It returns the client in it, for sendAway once the lock is let go, nil
// for none or for a seat that had ended already.
func (s *Server) endSeatLocked(st *seat, why string) *Client {
	if st.over {
		return nil
	}
	if st.link == "" || why != GoingAway && why != GoingUnanswered {
		s.endedKeysLocked(st, why)
	}
	// One whose caller never said who it is, gone or too long about it,
	// ends quietly: nothing is said of it, and its keys get in again by
	// the link, which is good still.
	st.over = true
	delete(s.seats, st)
	s.stopAskingLocked(st)
	if st.away != nil {
		st.away.Stop()
		st.away = nil
	}
	c := st.client
	st.client = nil
	return c
}

// sendAway tells c why it goes, when there is a why, and hangs up on it.
func (s *Server) sendAway(c *Client, why string) {
	if c == nil {
		return
	}
	s.tell(c, why)
	_ = c.Close()
}

// sendingAwayLocked notes why c is sent away, the first reason decided
// for it winning, and returns it to send away. c may be nil.
func (s *Server) sendingAwayLocked(c *Client, why string) goingAway {
	if c != nil && c.going == "" {
		c.going = why
	}
	return goingAway{c, why}
}

// tell tells c why it goes: the reason first decided for it, or why when
// none was. It tells each client once. When another is telling it
// already, it waits for that to end, up to sayGoingIn, so a hang-up
// after it never cuts the line off.
func (s *Server) tell(c *Client, why string) {
	s.mu.Lock()
	s.sendingAwayLocked(c, why)
	why, wait := c.going, c.told
	var done chan struct{}
	if why != "" && wait == nil {
		done = make(chan struct{})
		c.told = done
	}
	s.mu.Unlock()
	switch {
	case done != nil:
		s.waitToListen(c)
		s.GoingTo(c, why)
		close(done)
	case wait != nil:
		select {
		case <-wait:
		case <-time.After(sayGoingIn):
		}
	}
}

// tellAllGoing tells every client watching why it goes, for a server
// that is closing: each client already being sent away its own reason,
// and the rest why. It returns once each line has landed, or after
// sayGoingIn, so the connections closed next do not cut one off.
func (s *Server) tellAllGoing(why string) {
	type own struct {
		c    *Client
		why  string
		done chan struct{}
	}
	var tell []own
	var wait []chan struct{}
	seen := map[*Client]bool{}
	s.mu.Lock()
	for _, w := range s.watching {
		c := w.client
		if c == nil || c.going == "" || seen[c] {
			continue
		}
		seen[c] = true
		if c.told == nil {
			c.told = make(chan struct{})
			tell = append(tell, own{c, c.going, c.told})
		}
		wait = append(wait, c.told)
	}
	s.mu.Unlock()
	for _, o := range tell {
		go func() {
			s.GoingTo(o.c, o.why)
			close(o.done)
		}()
	}
	s.Going(why)
	limit := time.After(sayGoingIn)
	for _, ch := range wait {
		select {
		case <-ch:
		case <-limit:
			return
		}
	}
}

// goingAway is a client to send away, and why.
type goingAway struct {
	c   *Client
	why string
}

// awayAtOnce is how many clients sendAllAway tells why they go at once.
// Each may take up to sayGoingIn, so a share of many slow guests ends in
// a few of those, not one for each guest.
const awayAtOnce = 8

// sendAllAway sends each of out away, as sendAway does, off the caller's
// goroutine, awayAtOnce at a time. Their seats ended before, under the
// lock, so nobody comes back to them while they are told; what is left
// is the last word and the hang-up, which a client that stopped reading
// may hold up for sayGoingIn. It returns at once, so the app's goroutine
// that ends a share or a way never waits on a guest.
func (s *Server) sendAllAway(out []goingAway) {
	if len(out) == 0 {
		return
	}
	go func() {
		at := make(chan struct{}, awayAtOnce)
		for _, g := range out {
			at <- struct{}{}
			go func() {
				defer func() { <-at }()
				s.sendAway(g.c, g.why)
			}()
		}
	}()
}

// Kick sends c away, told GoingKicked, and ends its seat for good, if
// it has one: no key the seat knew brings it back. One that came by a
// code does not get in by it again until the code changes. A newer
// connection that took the seat from c is sent away too.
func (s *Server) Kick(c *Client) error {
	if c == nil {
		return nil
	}
	var other *Client
	s.mu.Lock()
	if st := c.seat; st != nil {
		s.kickLocked(st)
		// Ended before the connection is, so it never begins a time away.
		if now := s.endSeatLocked(st, GoingKicked); now != c {
			other = s.sendingAwayLocked(now, GoingKicked).c
		}
		s.sendingAwayLocked(c, GoingKicked)
	}
	s.mu.Unlock()
	s.sendAway(other, GoingKicked)
	return s.hangUp(c, GoingKicked)
}

// kickedCode are the keys sent away from a share while its code was at
// version: they get in by it again only once it changes.
type kickedCode struct {
	version uint64
	keys    map[string]struct{}
}

// kickLocked keeps the keys of st, a seat being kicked, out of its
// share's code while the code stays as it is. A person is kept out by
// being taken off the share's People, and a link is spent already.
func (s *Server) kickLocked(st *seat) {
	if st.over || st.via != ViaCode {
		return
	}
	k, ok := s.kicked[st.share]
	if !ok || k.version != st.version {
		k = kickedCode{version: st.version, keys: map[string]struct{}{}}
	}
	for _, key := range append(append([]string{st.signed}, st.keys...), st.lasting...) {
		if key != "" {
			k.keys[key] = struct{}{}
		}
	}
	if s.kicked == nil {
		s.kicked = map[string]kickedCode{}
	}
	s.kicked[st.share] = k
}

// kickedLocked reports whether the key with wire bytes wire was sent
// away from share while its code was at version.
func (s *Server) kickedLocked(share string, version uint64, wire string) bool {
	k, ok := s.kicked[share]
	if !ok || k.version != version {
		return false
	}
	_, out := k.keys[wire]
	return out
}

// hasSeatIn reports whether the key with wire bytes wire brings back a
// seat in share.
func (s *Server) hasSeatIn(share, wire string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.seatInLocked(share, wire)
	return err == nil && st != nil
}

// KickAll sends every client away, told GoingKicked, and ends every
// seat for good, those of callers away too.
func (s *Server) KickAll() error {
	s.mu.Lock()
	clients := slices.Clone(s.clients)
	for st := range s.seats {
		s.kickLocked(st)
		if c := s.endSeatLocked(st, GoingKicked); c != nil && !slices.Contains(clients, c) {
			clients = append(clients, c)
		}
	}
	s.mu.Unlock()
	var errs []error
	for _, c := range clients {
		errs = append(errs, s.hangUp(c, GoingKicked))
	}
	return errors.Join(errs...)
}

// hangUp tells c why it goes and hangs up on it, saying what went wrong
// beside a connection that had ended already.
func (s *Server) hangUp(c *Client, why string) error {
	s.tell(c, why)
	if err := c.Close(); err != nil && !Ended(err) {
		return err
	}
	return nil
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
		s.endSeat(st, GoingStopped)
	}
}

// keepData is what a key handed over with Keep signs: proof that whoever
// hands it over holds it, made for this connection and no other.
func keepData(session []byte) []byte {
	return append([]byte("kakel keep key v1\x00"), session...)
}

// keep takes a key c hands over to come back to its seat with: past the
// page it signed in from, when lasting.
func (s *Server) keep(c *Client, payload []byte, lasting bool) error {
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
	if st.over || st.client != c {
		return errors.New("this seat has ended")
	}
	if lasting && !s.lastingLocked(st.share) {
		return errors.New("this share keeps no key past its page")
	}
	switch {
	case lasting && slices.Contains(st.lasting, wire), !lasting && st.knows(wire):
		return nil
	case lasting && st.knows(wire):
		// The page's own: it stays the page's.
		return errors.New("that key is kept for the page already")
	}
	if _, spent := s.spentLinks[wire]; spent || s.links[wire] != nil {
		return errors.New("a link's key is not kept")
	}
	if other, err := s.seatInLocked(st.share, wire); err != nil || other != nil {
		// One key brings back one seat in a share, or coming back by it
		// would be to either.
		return errors.New("that key brings back another place in this share already")
	}
	if lasting {
		// Kept past the page, and only that: it is never the one the
		// caller is known by, which a page keeps for itself.
		if len(st.lasting) >= mostKeys {
			st.lasting = st.lasting[1:]
		}
		st.lasting = append(st.lasting, wire)
		return nil
	}
	if len(st.keys) >= mostKeys {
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

// KeyToRemember is the key to make c one of a share's people by: the one it
// signed in with, whatever it hands over with Keep meanwhile, as that brings
// it back to this seat alone. One that came by a link, or came back, has only
// Key.
func (c *Client) KeyToRemember() ssh.PublicKey {
	if c == nil || c.back || c.seat == nil || c.seat.via == ViaLink {
		return c.Key()
	}
	key, err := ssh.ParsePublicKey([]byte(c.key))
	if err != nil {
		return nil
	}
	return key
}
