//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/marrasen/kakel/network"
)

// The network relay's doors, after its TLS handshake. It has no /s/
// door, no page and no About: it answers your kakels only.
const (
	netControl = "control"
	netJoin    = "join"
	netAccept  = "accept"
	netRoster  = "roster"
	netRecords = "records"
	netEnrol   = "enrol"
	netKeys    = "keys"
	netCert    = "cert"
	// netRemoved is the one door a device key taken off the roster
	// still opens: it answers with the proof of the removal.
	netRemoved = "removed"
)

// Events the relay writes on a control socket, beside knocks.
const (
	// EventPresence lists the kakels online now, in NetEvent.Online.
	EventPresence = "presence"
	// EventRoster says the newest roster version is NetEvent.Roster.
	EventRoster = "roster"
	// EventRecords says the records' revision is NetEvent.Records.
	EventRecords = "records"
	// EventEnrol says a kakel sent its enrolment for the invite
	// NetEvent.Invite, to the admin that opened it.
	EventEnrol = "enrol"
	// EventRemoved is the last event a kakel taken off the roster gets,
	// before the relay lets its socket go and refuses it: the signed
	// roster versions that take it off, in NetEvent.Rosters, as proof.
	// The relay cannot make one up: the kakel checks them along its own
	// chain, and believes only what an admin signed.
	EventRemoved = "removed"
	// EventLAN says where the relay listens on its own LANs, in
	// NetEvent.LAN, as host:port: a kakel that reaches it at one of
	// those, its certificate matching the pin, is on the relay's LAN,
	// and takes that network as home (see lanAddrs).
	EventLAN = "lan"
	// EventPhones is the phones' status, in NetEvent.Phones: every
	// wgStatusEvery, and at once on a phone's first handshake. Only
	// admin kakels whose control socket said phones=1 get it.
	EventPhones = "phones"
	// EventAway says who came in to the hub from outside last, in NetEvent.Away
	// (SayAway). An older kakel passes it by, and an older hub never sends it.
	EventAway = "away"
)

// NetEvent is one line the relay writes on a control socket: a knock
// (Knock and From: the kakel From wants a stream, to bring to
// accept/<Knock>), or one of the events.
type NetEvent struct {
	Knock string `json:"knock,omitempty"`
	From  string `json:"from,omitempty"`
	// Phone and Addr are a phone's knock: the phone's ID in the roster,
	// and the address in the tunnel it opened, as 10.98.99.2:3773. Only
	// a control socket opened with phones=1 gets one. Addr is PageAddr for
	// a stream of kakel's page on the phone, which only a control socket
	// opened with page=1 too gets.
	Phone string `json:"phone,omitempty"`
	Addr  string `json:"addr,omitempty"`
	// Copies says the kakel From wants the stream for copying files: it is
	// best brought apart from typing (ForCopies).
	Copies bool `json:"copies,omitempty"`
	// Ask, in a phone's knock without Addr, asks at which port the kakel
	// offers what each of these addresses in the tunnel leads to: it
	// answers with c.AnswerPorts and brings no stream. Only a control socket
	// opened with asks=1 gets one.
	Ask     []string `json:"ask,omitempty"`
	Event   string   `json:"event,omitempty"`
	Online  []string `json:"online,omitempty"`
	Roster  uint64   `json:"roster,omitempty"`
	Records uint64   `json:"records,omitempty"`
	Invite  string   `json:"invite,omitempty"`
	// Rosters are EventRemoved's proof.
	Rosters []network.SignedRoster `json:"rosters,omitempty"`
	// LAN are EventLAN's addresses, and HubLAN those the hub answers on
	// over QUIC, with the door key. A kakel too old for QUIC never reads
	// HubLAN.
	LAN    []string `json:"lan,omitempty"`
	HubLAN []string `json:"hublan,omitempty"`
	// Phones is EventPhones' status, one line per phone.
	Phones []PhoneStatus `json:"phones,omitempty"`
	// Away is EventAway's.
	Away *HubAway `json:"away,omitempty"`
}

// RosterPull is what GET roster answers: the versions after the one
// asked for, in order, and the recovery vouch. The relay keeps versions
// before the vouched one too, for kakels that are behind: recovering
// takes the chain from the vouched version on.
type RosterPull struct {
	Rosters []network.SignedRoster `json:"rosters"`
	Vouch   *network.RecoveryVouch `json:"vouch,omitempty"`
	// Top is the newest version the relay holds, also when that isn't one
	// after the version asked for. A relay before 0.12.2-beta.32 doesn't say.
	Top *RosterTop `json:"top,omitempty"`
	// Held says the relay holds other pushes back for a while (holdFor), as
	// the caller proved that it has the recovery code, and asked for it.
	Held bool `json:"held,omitzero"`
	// Told are the devices that read the proof of their removal here, the
	// newest ones: each has dropped its keys, and can't be put back, only
	// invited again. A relay before 0.12.2-beta.32 doesn't say.
	Told []string `json:"told,omitempty"`
}

// RosterTop names a roster version.
type RosterTop struct {
	Version uint64 `json:"version"`
	Hash    []byte `json:"hash"`
}

// RosterPush is what PUT roster takes: versions that follow Base, in
// order, and a vouch to keep, either of them alone. Base is the version
// the pusher holds as the relay's newest: compare and swap. On an empty
// relay Base is 0 and the first version is taken on its own signature.
//
// Claim is the claim token a relay that belongs to no network printed
// (NewNetworkClaim). The first roster pushed to such a relay must carry
// it; after that it is used up. A relay that lost its roster but knows
// its network takes that network's chain back without one.
type RosterPush struct {
	Base    uint64                 `json:"base"`
	Rosters []network.SignedRoster `json:"rosters,omitempty"`
	Vouch   *network.RecoveryVouch `json:"vouch,omitempty"`
	Claim   string                 `json:"claim,omitempty"`
	// Kakel asks, with Claim and nothing pushed, whether the hub waits
	// for that claim and is run by this kakel (SetHubKakel): asked before
	// a roster that names them is signed.
	Kakel *network.Device `json:"kakel,omitempty"`
}

// NetRefused is the relay's answer when it turns a push away: why, the
// newest roster version it holds, and for records the copies it holds
// of those that were not pushed on top of them.
type NetRefused struct {
	Why    string           `json:"why"`
	Newest uint64           `json:"newest"`
	Held   []network.Sealed `json:"held,omitempty"`
}

// RecordPull is what GET records?since=N answers: the newest copy of
// each record and head that changed after revision N, and the revision
// now. A since past the revision now, as from a relay that lost what it
// held, gets everything.
//
// A pull is cut into pages of a few MiB. When More is set, Revision is
// the revision of the last line in this page: ask again from it.
type RecordPull struct {
	Revision uint64               `json:"revision"`
	Records  []network.Sealed     `json:"records"`
	Heads    []network.SignedHead `json:"heads"`
	More     bool                 `json:"more,omitzero"`
}

// PushedRecord is one sealed record pushed, on the revision of the copy
// it was edited from (0 for a new one). The relay takes it only when it
// holds that revision, or nothing.
type PushedRecord struct {
	Base   uint64         `json:"base"`
	Sealed network.Sealed `json:"sealed"`
}

// RecordPush is what POST records takes. It is taken whole or not at
// all.
type RecordPush struct {
	Records []PushedRecord       `json:"records,omitempty"`
	Heads   []network.SignedHead `json:"heads,omitempty"`
}

// InviteOpen is what PUT enrol/<id> takes: an invite's enrolment key,
// whose holder the relay then lets in, and until when.
type InviteOpen struct {
	Key     ed25519.PublicKey `json:"key"`
	Expires int64             `json:"expires"`
}

// Limits on the network relay, by device.
const (
	// mostInvites is how many invites may be open at once, and
	// mostInvitesBy how many of them one kakel may open.
	mostInvites   = 256
	mostInvitesBy = 16
	// longestInvite is the longest an invite stays open on the relay.
	longestInvite = time.Hour
	// mostLive is how many requests and streams one key may hold at once,
	// of its own. What a kakel brings or answers for phones is not among
	// them, so no phone keeps its kakel from its control socket, the
	// roster, the records, the keys or a join: the relay asked for each,
	// and holds them to WGKnocksPerKakel, WGKakelConns and WGMaxConns. Nor
	// is what it brings for another kakel's join (mostBrought).
	mostLive = 64
	// mostBrought is how many streams one kakel may have brought for the
	// joins of others: those it has apart from mostLive, so no kakel that
	// joins it again and again keeps it from the relay. A kakel's joins
	// are in its own mostLive, so it takes four of them to fill this.
	mostBrought = 256
	// mostEvents is how many events may wait for a control socket; one
	// further behind is let go, to come back and read afresh.
	mostEvents = 64
	// mostPaced is how many keys the relay paces at once.
	mostPaced = 10000
	// mostHeavy is how many large requests (pushes and pulls) the relay
	// works on at once, from all kakels together.
	mostHeavy = 16
	// mostHeavyPer is how many of those one key holds at once, so no
	// kakel takes them all: a stolen one would otherwise keep its own
	// removal from being pushed.
	mostHeavyPer = 2
	// mostJump is how far past its base a record pushed may go, and the
	// highest revision a record the relay doesn't hold may come at: far
	// enough that a relay which missed revisions takes the newest, short
	// of the highest revision (network.MaxRevision), so nobody jams a
	// record. Getting there would take 2^33 pushes.
	mostJump = 1 << 20
	// pushBodyWithin is how long a push has to send its body.
	pushBodyWithin = 30 * time.Second
	// mostConns is how many connections the relay holds at once.
	mostConns = 4096
	// mostPushed is how many records one push may carry.
	mostPushed = 1000
)

// Body limits, door by door.
const (
	// mostRosterPush is for all the versions a relay may hold, and the sheet's
	// after them: one that was off is given them at once, as only with the
	// sheet's do those before it count.
	mostRosterPush = mostRosterBytes + 8<<20
	mostRecordPush = 8 << 20
	mostEnrolment  = 64 << 10
	mostInviteOpen = 4 << 10
)

// mostPullBytes is about how much one page of a records pull holds.
const mostPullBytes = 8 << 20

// netPace is how often one key may ask the relay for anything that is
// not a stream. A phone's knock answered isn't counted, as the relay asked
// for it, and other answers to knocks are counted apart (refusePaced).
var netPace = pace{burst: 100, every: 100 * time.Millisecond}

// refusePaced follows a key in what its answers to knocks are paced under,
// apart from what it asks for itself.
const refusePaced = " accept"

// NetworkServer is a network relay: the TLS listener only your kakels
// get into. It holds the roster and the sealed records, tells your
// kakels who is online and what changed, and splices a stream from one
// to another. It checks the signatures and order of what it is given
// so it can refuse rubbish, but it holds no key that could add a
// device: every kakel checks the roster itself.
type NetworkServer struct {
	// Log is told what happened, a line at a time. A nil one is quiet.
	Log func(format string, args ...any)
	// early holds what was said before Log was attached, for SetLog.
	early []string
	// awayEvery is how often the addresses of the kakels' connections are
	// looked at, 0 for the constant's: a test's own, so that no other test's
	// server reads what it set.
	awayEvery time.Duration

	dir string
	// cur is the certificate the roster pins, next one made for it to
	// pin in its place, and old the one it pinned before, still
	// answering for a while (networkcert.go). Under mu.
	cur  relayCert
	next *relayCert
	old  *oldCert
	// splice holds the knocks and tickets: today's relay, keyed by
	// device rather than code.
	splice *Server

	// heavy holds a place for each large request being worked on, and
	// heavyBy counts them by key; heavyMu guards heavyBy.
	heavy   chan struct{}
	heavyMu sync.Mutex
	heavyBy map[string]int

	mu       sync.Mutex
	rosters  *rosters
	records  *records
	owner    *networkOwner
	controls map[string]*control
	invites  map[string]*netInvite
	// spent are invites gone before they ran out, by ID: their key may
	// still ask why, until the invite would have run out.
	spent map[string]spentInvite
	// keys are the data keys, wrapped, by epoch (KeysFile).
	keys   []WrappedKeys
	live   map[*liveConn]struct{}
	paced  map[string]time.Time
	srv    *http.Server
	closed bool
	// bound is where Serve listens, for lanAddrs.
	bound []net.Addr
	// awaySaid is who came in from outside last, as the kakels are told (SayAway).
	awaySaid *HubAway
	// hubHosts are the relay's public names, -network-host (SetHubHosts).
	hubHosts []string
	// homeAddrs are home's own addresses on the internet (SetHomeAddrs).
	homeAddrs []netip.Addr
	// heldClaim is the hash of a claim token held in memory only
	// (ClaimHere), nil when there is none.
	heldClaim []byte
	// hubKakel is the kakel that runs the hub (SetHubKakel), nil for a
	// relay on its own.
	hubKakel *network.Device
	// gather is how a hub with no network yet gathers, hooks what a hub
	// tells its kakel, founding says the push under way is the hub's own
	// kakel's, which needs no claim, and saying who pushes to have the
	// hub's yes (hubnew.go), nil for a plain push.
	gather   *gathering
	hooks    HubHooks
	founding bool
	saying   *caller
	// hold has pushes wait while the recovery sheet is used, nil for none,
	// and heldBy counts those waiting by key (nethold.go).
	hold   *pushHold
	heldBy map[string]int
	// pullBytes is mostPullBytes, smaller in a test.
	pullBytes int
	// wg is the relay's WireGuard for phones, nil when it runs none
	// (wg.go).
	wg *relayWG
	// wgServe, when a test sets it, decides the phones' TCP connections
	// in place of wgTCP.
	wgServe func(*WGRequest)
	// phones is the phones' status last read, for EventPhones to a
	// control socket as it opens.
	phones []PhoneStatus
	// probes are the wgprobe callers' probes, by device ID (wgprobe.go).
	probes wgProbes
	// lastSeen is when each kakel's control socket last left, by device
	// ID, for the phones' offline page (wgpage.go).
	lastSeen map[string]time.Time
	// pageSaid is whether each kakel's control socket said page=1 as it
	// last opened, by device ID: kakel's page on a phone says so of one
	// that is offline too (wgkakel.go).
	pageSaid map[string]bool
	// clients are the web clients for kakel's page (pagebundle.go).
	clients pageClients
	// quiet are the kakels whose connections are all quiet, by device ID: they
	// are told as offline (hubserve.go).
	quiet map[string]bool
	// fromAway4 and fromAway6 are the last kakel or phone that came in from an
	// address out on the internet over UDP, over IPv4 and IPv6, nil for none
	// (hubaway.go).
	fromAway4, fromAway6 atomic.Pointer[AwayIn]
	// fromAwayBy is the last kakel over IPv4 that said which address it called.
	fromAwayBy atomic.Pointer[AwayIn]
	// awayCount is how many came in so.
	awayCount atomic.Uint64
}

// control is a kakel's control socket: its place for knocks, and the
// events waiting to be written to it.
type control struct {
	h      *host
	events chan []byte
	out    bool
	// phones says the kakel opened it as control?phones=1: it takes
	// phone streams, and, an admin, EventPhones.
	phones bool
	// asks says the kakel opened it with asks=1: it answers at which
	// ports it offers what its addresses lead to (NetEvent.Ask).
	asks bool
	// page says the kakel opened it with page=1, beside phones=1: it takes
	// the knocks of kakel's page on a phone, with the address PageAddr.
	page bool
	// proof says the proof that it was removed is the last it is sent, as
	// set before it is turned out.
	proof bool
}

// netInvite is an invite open on the relay.
type netInvite struct {
	key     ed25519.PublicKey
	expires time.Time
	// opener is the admin device that opened it.
	opener string
	// sealed is the enrolment sent for it, nil until one is.
	sealed []byte
}

// spentInvite is an invite gone before it ran out: its key, when it
// would have run out, and why it went (InviteUsed or InviteClosed).
type spentInvite struct {
	key     ed25519.PublicKey
	expires time.Time
	why     string
}

// What a key of an invite gone before it ran out is told, as
// NetRefused.Why with http.StatusGone.
const (
	InviteUsed   = "used"
	InviteClosed = "closed"
	// InviteWithdrawn says that the kakel joining took its enrolment back. The
	// kakel that opened the invite is told so too.
	InviteWithdrawn = "withdrawn"
)

// liveConn is a request or stream a key holds open, so it can be cut
// when the key is no longer let in.
type liveConn struct {
	key  ed25519.PublicKey
	conn net.Conn
	// name is the TLS server name it came in naming: which of the
	// relay's certificates it was answered with.
	name string
	// control says it is a control socket, which writes a removed
	// kakel's proof before it is let go.
	control bool
	// phone says it answers a phone's knock: it is not one of the key's
	// own mostLive.
	phone bool
	// join says it answers another kakel's join: it is one of mostBrought.
	join bool
	// recovery says the recovery code's key came in: it is replaced as it is
	// used, and the one using it still has to read the answer.
	recovery bool
}

// broughtFull says a kakel has mostBrought streams.
const broughtFull = "the kakels connected to that one take all the places it has at the hub; close some windows on it, or try again"

// liveLocked counts the requests and streams key holds now: its own, and
// those it brought for other kakels' joins.
func (s *NetworkServer) liveLocked(key ed25519.PublicKey) (own, brought int) {
	for lc := range s.live {
		switch {
		case lc.phone || !lc.key.Equal(key):
		case lc.join:
			brought++
		default:
			own++
		}
	}
	return own, brought
}

// caller is who a request comes from: a device in the roster, the
// holder of an open invite, the holder of the recovery code, or, on an
// empty relay that waits for its claim token or knows its network,
// anybody.
type caller struct {
	key      ed25519.PublicKey
	device   network.Device
	invite   string
	stranger bool
	// recovery says the key is the newest roster's recovery key: a
	// fresh kakel taking the network back with the recovery code.
	recovery bool
}

func (c caller) isDevice() bool { return c.device.ID != "" }
func (c caller) isAdmin() bool  { return c.device.Role == network.RoleAdmin }

// NewNetworkServer opens the network relay kept in dir: its key, made
// the first time, and the roster and records it holds.
func NewNetworkServer(dir string) (*NetworkServer, error) {
	cert, pin, err := networkCert(networkKeyPath(dir))
	if err != nil {
		return nil, err
	}
	rs, err := readRosters(filepath.Join(dir, RosterFile))
	if err != nil {
		return nil, err
	}
	owner, err := readOwner(dir)
	if err != nil {
		return nil, err
	}
	if owner == nil && rs.newest() != nil {
		// A relay that took its roster before it kept an owner file.
		owner = ownerFor(rs.opened)
		if err := writeOwner(dir, owner); err != nil {
			return nil, err
		}
	}
	recs, err := readRecords(filepath.Join(dir, RecordsFile))
	if err != nil {
		return nil, err
	}
	keys, err := readKeys(filepath.Join(dir, KeysFile))
	if err != nil {
		return nil, err
	}
	next, old, err := readCerts(dir, time.Now())
	if err != nil {
		return nil, err
	}
	s := &NetworkServer{dir: dir, cur: newRelayCert(cert, pin), next: next, old: old, splice: NewServer(""),
		heavy: make(chan struct{}, mostHeavy), heavyBy: map[string]int{}, pullBytes: mostPullBytes,
		rosters: rs, records: recs, owner: owner, keys: keys,
		controls: map[string]*control{}, invites: map[string]*netInvite{}, spent: map[string]spentInvite{},
		live: map[*liveConn]struct{}{}, paced: map[string]time.Time{}, lastSeen: map[string]time.Time{},
		pageSaid: map[string]bool{}}
	// A relay that stopped after keeping a roster that pins its next
	// certificate, but before moving to it, moves now: else it would
	// answer on a certificate the roster no longer pins, and find no
	// entry of its own there for WireGuard.
	// No log is attached yet, so what it says waits for SetLog.
	s.Log = func(format string, args ...any) { s.early = append(s.early, fmt.Sprintf(format, args...)) }
	s.followPinLocked(rs.newest(), time.Now())
	s.Log = nil
	return s, nil
}

// SetLog attaches log, and tells it first what the relay said while it
// opened, before any log was attached. Call it before serving.
func (s *NetworkServer) SetLog(log func(format string, args ...any)) {
	s.Log = log
	if log != nil {
		for _, line := range s.early {
			log("%s", line)
		}
	}
	s.early = nil
}

// Owned reports whether the relay belongs to a network: it took a
// roster once. A relay that does not takes its first roster only with a
// claim token (NewNetworkClaim).
func (s *NetworkServer) Owned() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.owner != nil
}

// Pin is the SHA-256 of the relay's certificate, which the roster and
// invites carry.
func (s *NetworkServer) Pin() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return bytes.Clone(s.cur.pin)
}

// logf says what happened, when anybody is listening.
func (s *NetworkServer) logf(format string, args ...any) {
	if s.Log != nil {
		s.Log(format, args...)
	}
}

// connKey keeps a request's connection in its context.
type connKey struct{}

// Serve answers on ln until it is closed or Close is called. It may be
// called for several listeners.
func (s *NetworkServer) Serve(ln net.Listener) error {
	cfg := serverTLS(s.certFor, s.lets)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = ln.Close()
		return http.ErrServerClosed
	}
	if s.srv == nil {
		s.srv = s.server()
	}
	srv := s.srv
	at := ln.Addr()
	s.bound = append(s.bound, at)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if i := slices.Index(s.bound, at); i >= 0 {
			s.bound = slices.Delete(s.bound, i, i+1)
		}
	}()
	return srv.Serve(&mutedListener{Listener: ln, cfg: cfg})
}

// server is the HTTP server that answers on every listener.
func (s *NetworkServer) server() *http.Server {
	return &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute,
		MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0),
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, connKey{}, c)
		}}
}

// Close stops serving and closes every stream, and the records log. A
// Serve after it returns at once.
func (s *NetworkServer) Close() error {
	s.mu.Lock()
	s.closed = true
	srv := s.srv
	for lc := range s.live {
		_ = lc.conn.Close()
	}
	wg := s.wg
	s.mu.Unlock()
	if wg != nil {
		wg.close()
	}
	var err error
	if srv != nil {
		err = srv.Close()
	}
	s.mu.Lock()
	s.records.close()
	s.mu.Unlock()
	return err
}

// lets reports whether key may make a TLS connection now: a key let in,
// or a device key taken off the roster, which may only ask why
// (netRemoved).
func (s *NetworkServer) lets(key ed25519.PublicKey) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if _, ok := s.whoLocked(key, now); ok {
		return true
	}
	if _, ok := s.spentLocked(key, now); ok {
		return true
	}
	_, gone := s.removedLocked(key)
	return gone
}

// spendLocked forgets the invite id, kept so its key can learn why:
// used once an enrolment came for it, closed otherwise.
func (s *NetworkServer) spendLocked(id string, now time.Time) { s.spendAsLocked(id, "", now) }

// spendAsLocked is spendLocked with why given, "" to tell it by the enrolment.
func (s *NetworkServer) spendAsLocked(id, why string, now time.Time) {
	inv := s.invites[id]
	if inv == nil {
		return
	}
	delete(s.invites, id)
	for sid, sp := range s.spent {
		if !now.Before(sp.expires) {
			delete(s.spent, sid)
		}
	}
	if len(s.spent) >= mostInvites || !now.Before(inv.expires) {
		return
	}
	if why == "" {
		why = InviteClosed
		if inv.sealed != nil {
			why = InviteUsed
		}
	}
	s.spent[id] = spentInvite{key: inv.key, expires: inv.expires, why: why}
}

// spentLocked is why key's invite went before it ran out, and false
// when key is no such invite's.
func (s *NetworkServer) spentLocked(key ed25519.PublicKey, now time.Time) (string, bool) {
	sp, ok := s.spent[network.DeviceID(key)]
	if !ok || !now.Before(sp.expires) || !sp.key.Equal(key) {
		return "", false
	}
	return sp.why, true
}

// removedLocked is the device ID of key when a roster version held
// lists it as a device and the newest does not: an admin took it out. One
// that only versions dropped since listed counts too (leaveOut).
func (s *NetworkServer) removedLocked(key ed25519.PublicKey) (string, bool) {
	rs := s.rosters
	newest := rs.newest()
	if newest == nil {
		return "", false
	}
	if _, in := newest.DeviceByKey(key); in {
		return "", false
	}
	for i := len(rs.opened) - 2; i >= 0; i-- {
		if d, ok := rs.opened[i].DeviceByKey(key); ok {
			return d.ID, true
		}
	}
	id := network.DeviceID(key)
	if _, left := rs.leftOutProof(id); left {
		return id, true
	}
	return "", false
}

// whoLocked is who key is now, and false when it is let in no more.
func (s *NetworkServer) whoLocked(key ed25519.PublicKey, now time.Time) (caller, bool) {
	newest := s.rosters.newest()
	if g := s.gather; g != nil {
		if g.Copy != nil {
			// The copy handed over says who this is.
			return caller{key: key, stranger: true}, true
		}
		if r := g.Roster(); r != nil {
			if d, ok := r.DeviceByKey(key); ok && network.ReadsData(d) {
				return caller{key: key, device: d}, true
			}
		}
		return caller{}, false
	}
	if newest == nil {
		// An empty relay lets a stranger push the first roster, only
		// when it waits for its claim token or knows its network.
		if s.owner != nil || claimOpen(s.dir) || s.heldClaim != nil {
			return caller{key: key, stranger: true}, true
		}
		return caller{}, false
	}
	if d, ok := newest.DeviceByKey(key); ok {
		// Only roles that read the data open a door: a role this relay
		// doesn't know (a phone, one day) opens none, not even as an
		// invite's key.
		if !network.ReadsData(d) {
			return caller{}, false
		}
		return caller{key: key, device: d}, true
	}
	if newest.IsRecoveryKey(key) {
		return caller{key: key, recovery: true}, true
	}
	id := network.DeviceID(key)
	if inv, ok := s.invites[id]; ok && now.Before(inv.expires) && inv.key.Equal(key) {
		return caller{key: key, invite: id}, true
	}
	return caller{}, false
}

// rawConn is the TCP connection under a request's, to cut it with.
func rawConn(r *http.Request) net.Conn {
	c, _ := r.Context().Value(connKey{}).(net.Conn)
	if tc, ok := c.(*tls.Conn); ok {
		if mc, ok := tc.NetConn().(*mutedConn); ok {
			return mc.Conn
		}
		return tc.NetConn()
	}
	return c
}

// ServeHTTP answers one request on the network relay's doors.
func (s *NetworkServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	holdToTime(w, r)
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		http.NotFound(w, r)
		return
	}
	key, _ := r.TLS.PeerCertificates[0].PublicKey.(ed25519.PublicKey)
	now := time.Now()
	s.mu.Lock()
	c, ok := s.whoLocked(key, now)
	if !ok {
		// A kakel taken off the roster, maybe while it was off, learns
		// why on one door, with the versions that prove it, and nothing
		// else.
		if why, spent := s.spentLocked(key, now); spent {
			// The key of an invite used or closed learns which, on any
			// door, and nothing else.
			s.mu.Unlock()
			w.Header().Set("Connection", "close")
			answerJSON(w, http.StatusGone, NetRefused{Why: why})
			return
		}
		id, gone := s.removedLocked(key)
		if gone && r.URL.Path == "/"+netRemoved && r.Method == http.MethodGet && s.pacedLocked(hex.EncodeToString(key), now) {
			held, _ := strconv.ParseUint(r.URL.Query().Get("after"), 10, 64)
			proof := s.removalLocked(id, held)
			s.mu.Unlock()
			w.Header().Set("Connection", "close")
			answerJSON(w, http.StatusOK, RosterPull{Rosters: proof})
			if len(proof) > 0 {
				s.told(id)
			}
			return
		}
		s.mu.Unlock()
		w.Header().Set("Connection", "close")
		http.Error(w, "this key is not one of this network's", http.StatusForbidden)
		return
	}
	door, arg, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	// A phone's knock being answered, with its stream or a refusal.
	asked, forPhone := false, false
	if door == netAccept && c.isDevice() {
		asked, forPhone = s.splice.ticketFor(arg, c.device.ID)
	}
	// And one another kakel's join waits for.
	forJoin := asked && !forPhone
	keyHex := hex.EncodeToString(key)
	own, brought := s.liveLocked(key)
	if forJoin && brought >= mostBrought {
		s.mu.Unlock()
		http.Error(w, broughtFull, http.StatusServiceUnavailable)
		return
	}
	if own >= mostLive && !asked {
		s.mu.Unlock()
		http.Error(w, fmt.Sprintf("one kakel may hold %d requests to the hub at once", mostLive), http.StatusServiceUnavailable)
		return
	}
	stream := door == netControl || door == netJoin || (door == netAccept && r.Method != http.MethodDelete)
	if door == netAccept {
		// A refusal that came too late, after a phone's knock was given up
		// on, can't be told from any other: none uses up the pace of what
		// the kakel asks for itself.
		keyHex += refusePaced
	}
	if !stream && !forPhone && !s.pacedLocked(keyHex, now) {
		s.mu.Unlock()
		http.Error(w, "too much asked of the hub at once; wait a moment", http.StatusTooManyRequests)
		return
	}
	lc := &liveConn{key: key, conn: rawConn(r), name: r.TLS.ServerName, control: door == netControl, phone: forPhone, join: forJoin, recovery: c.recovery}
	s.live[lc] = struct{}{}
	gather := s.gather
	if c.isDevice() {
		s.noteCertLocked(c.device.ID, r.TLS.ServerName, now)
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.live, lc)
		s.mu.Unlock()
	}()

	if gather != nil {
		s.serveGather(w, r, gather, c)
		return
	}
	// What a caller who is not a device may do: read the roster, and on
	// an empty relay push the first; send the enrolment for its invite.
	// The holder of the recovery code also pushes a roster, and reads the
	// wrapped keys and the records, to take the network back: the code opens
	// them, and its user has to see who is who before they sign who stays.
	if !c.isDevice() {
		switch {
		case door == netRoster && (r.Method == http.MethodGet || (c.stranger || c.recovery) && r.Method == http.MethodPut):
		case door == netRecords && c.recovery && r.Method == http.MethodGet:
		case door == netKeys && c.recovery && (r.Method == http.MethodGet || r.Method == http.MethodPut):
		case door == netEnrol && c.invite != "" && arg == c.invite && (r.Method == http.MethodPost || r.Method == http.MethodDelete):
		default:
			http.Error(w, "only a kakel in the network may do that", http.StatusForbidden)
			return
		}
	}
	if stream && !upgrading(r) {
		http.Error(w, noUpgrade, http.StatusUpgradeRequired)
		return
	}
	if pushes(door, r.Method) && !s.waitHold(w, r, c) {
		return
	}
	if door == netRoster || door == netRecords || door == netTold || door == netBundle && r.Method == http.MethodPut {
		who := hex.EncodeToString(c.key)
		if !s.heavyStart(w, who) {
			return
		}
		defer s.heavyDone(who)
	}
	switch door {
	case netControl:
		s.serveControl(w, r, c)
	case netJoin:
		s.serveJoin(w, r, c, arg)
	case netAccept:
		s.serveAccept(w, r, c, arg)
	case netRoster:
		s.serveRoster(w, r, c)
	case netRecords:
		s.serveRecords(w, r)
	case netEnrol:
		s.serveEnrol(w, r, c, arg)
	case netKeys:
		s.serveKeys(w, r, c)
	case netCert:
		s.serveCert(w, r, c)
	case netMove:
		s.serveMove(w, r, c)
	case netTold:
		s.serveTold(w, r, c)
	case netWireGuard:
		s.serveWireGuard(w, r, c)
	case netWGTest:
		s.serveWGTest(w, r, c)
	case netWGProbe:
		s.serveWGProbe(w, r, c)
	case netBundle:
		s.serveBundle(w, r, c, arg)
	default:
		http.NotFound(w, r)
	}
}

// heavyStart holds a place for a large request, a push or a pull, and
// says no when the relay works on as many as it takes, or who already
// holds mostHeavyPer of them.
func (s *NetworkServer) heavyStart(w http.ResponseWriter, who string) bool {
	s.heavyMu.Lock()
	if s.heavyBy[who] >= mostHeavyPer {
		s.heavyMu.Unlock()
		http.Error(w, "this kakel has pushes and pulls under way already; try again in a moment", http.StatusTooManyRequests)
		return false
	}
	s.heavyBy[who]++
	s.heavyMu.Unlock()
	select {
	case s.heavy <- struct{}{}:
		return true
	default:
		s.heavyUncount(who)
		http.Error(w, "the hub is busy with other pushes and pulls; try again in a moment", http.StatusServiceUnavailable)
		return false
	}
}

// heavyDone gives back the place heavyStart held for who.
func (s *NetworkServer) heavyDone(who string) {
	<-s.heavy
	s.heavyUncount(who)
}

// heavyUncount takes one off who's count of places held.
func (s *NetworkServer) heavyUncount(who string) {
	s.heavyMu.Lock()
	if s.heavyBy[who]--; s.heavyBy[who] <= 0 {
		delete(s.heavyBy, who)
	}
	s.heavyMu.Unlock()
}

// pacedLocked reports whether the key hex may ask for something now,
// and counts it when it may.
func (s *NetworkServer) pacedLocked(hex string, now time.Time) bool {
	at, ok := netPace.ok(s.paced[hex], now)
	if !ok {
		return false
	}
	if len(s.paced) >= mostPaced {
		for k, t := range s.paced {
			if t.Before(now) {
				delete(s.paced, k)
			}
		}
	}
	if len(s.paced) < mostPaced {
		s.paced[hex] = at
	}
	return true
}

// readBody reads a JSON body of at most most bytes into v, and says
// why not when it cannot.
//
// The body has pushBodyWithin to arrive, so a request that never sends it
// gives its place back.
func readBody(w http.ResponseWriter, r *http.Request, most int64, v any) bool {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(pushBodyWithin))
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, most))
	if err != nil {
		http.Error(w, "the request is too large, or was cut short", http.StatusRequestEntityTooLarge)
		return false
	}
	if err := json.Unmarshal(b, v); err != nil {
		http.Error(w, "the request is not what this door takes: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

// answerJSON writes v as the answer, with status.
func answerJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// serveControl holds a kakel's control socket: who is online, what
// changed, and the knocks of kakels that want it. A kakel has one; a
// new one replaces the one before.
func (s *NetworkServer) serveControl(w http.ResponseWriter, r *http.Request, c caller) {
	id := c.device.ID
	phones := r.URL.Query().Get("phones") == "1"
	// Only a kakel that said phones=1 is knocked for phones: an older
	// one would hand a phone's bytes to serve.
	most := 0
	if phones {
		most = WGKnocksPerKakel
	}
	ctl := &control{h: newHost(id, id, "", mostWaiting, most), events: make(chan []byte, mostEvents), phones: phones,
		asks: phones && r.URL.Query().Get("asks") == "1", page: phones && r.URL.Query().Get("page") == "1"}
	s.mu.Lock()
	if old := s.controls[id]; old != nil {
		s.turnOutLocked(old, registeredAgain)
	}
	s.controls[id] = ctl
	s.pageSaid[id] = ctl.page
	s.sendLocked(ctl, NetEvent{Event: EventRoster, Roster: s.rosters.newest().Version})
	s.sendLocked(ctl, NetEvent{Event: EventRecords, Records: s.records.seq})
	if lan, udp := s.lanLocked(); len(lan)+len(udp) > 0 {
		s.sendLocked(ctl, NetEvent{Event: EventLAN, LAN: lan, HubLAN: udp})
	}
	if ctl.phones && s.phones != nil && s.adminLocked(id) {
		s.sendLocked(ctl, NetEvent{Event: EventPhones, Phones: s.phones})
	}
	if s.awaySaid != nil {
		s.sendLocked(ctl, NetEvent{Event: EventAway, Away: s.awayForLocked(id)})
	}
	s.presenceLocked()
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.controls[id] == ctl {
			delete(s.controls, id)
			s.presenceLocked()
			s.lastSeen[id] = time.Now()
		}
		close(ctl.h.gone)
		s.mu.Unlock()
	}()

	ws, err := accept(w, r)
	if err != nil {
		return
	}
	defer func() { _ = ws.CloseNow() }()
	s.logf("hub: %s online", id)
	ctx := ws.CloseRead(r.Context())
	go keepUp(ctx, ws, nil)
	write := func(line []byte) bool {
		wctx, cancel := context.WithTimeout(ctx, pingWait)
		defer cancel()
		return ws.Write(wctx, websocket.MessageText, line) == nil
	}
	for {
		select {
		case <-ctx.Done():
			s.logf("hub: %s away", id)
			return
		case <-ctl.h.out:
			// What was queued goes first: a removed kakel's proof that it
			// was removed among it.
			for drained := false; !drained; {
				select {
				case line := <-ctl.events:
					if !write(line) {
						return
					}
				default:
					drained = true
				}
			}
			if ctl.proof {
				s.told(id)
			}
			go func() { _ = ws.Close(websocket.StatusNormalClosure, ctl.h.why) }()
			s.logf("hub: %s let go: %s", id, ctl.h.why)
			return
		case line := <-ctl.h.knocks:
			if !write(line) {
				return
			}
		case line := <-ctl.h.phoneKnocks:
			if !write(line) {
				return
			}
		case line := <-ctl.events:
			if !write(line) {
				return
			}
		}
	}
}

// turnOutLocked lets a control socket go, once.
func (s *NetworkServer) turnOutLocked(ctl *control, why string) {
	if !ctl.out {
		ctl.out = true
		ctl.h.turnOut(why)
	}
}

// sendLocked queues an event for a control socket. One too far behind
// is let go: it comes back, and reads what it missed.
func (s *NetworkServer) sendLocked(ctl *control, e NetEvent) {
	line, _ := json.Marshal(e)
	select {
	case ctl.events <- line:
	default:
		s.turnOutLocked(ctl, "too far behind")
	}
}

// broadcastLocked queues an event for every control socket.
func (s *NetworkServer) broadcastLocked(e NetEvent) {
	for _, ctl := range s.controls {
		s.sendLocked(ctl, e)
	}
}

// setQuiet notes whether the kakel id is quiet, and tells every control socket
// who is online when that changed.
func (s *NetworkServer) setQuiet(id string, quiet bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.quiet[id] == quiet {
		return
	}
	if quiet {
		if s.quiet == nil {
			s.quiet = map[string]bool{}
		}
		s.quiet[id] = true
		s.logf("hub: %s didn't answer its beat: it is told as offline until it is heard", id)
	} else {
		delete(s.quiet, id)
		s.logf("hub: %s is heard again", id)
	}
	if s.controls[id] != nil {
		s.presenceLocked()
	}
}

// presenceLocked tells every control socket who is online.
func (s *NetworkServer) presenceLocked() {
	online := make([]string, 0, len(s.controls))
	for id := range s.controls {
		if !s.quiet[id] {
			online = append(online, id)
		}
	}
	slices.Sort(online)
	s.broadcastLocked(NetEvent{Event: EventPresence, Online: online})
}

// serveJoin splices a stream from the caller to the kakel it names,
// once that kakel brings one to accept/<ticket>.
func (s *NetworkServer) serveJoin(w http.ResponseWriter, r *http.Request, c caller, to string) {
	from := c.device.ID
	if !network.ValidID(to) || to == from {
		http.Error(w, "join/ takes another kakel's device ID", http.StatusBadRequest)
		return
	}
	if s.splice.missing(s.splice.misses, from, time.Now()) {
		http.Error(w, "too many kakels not on the hub were asked for; wait a minute", http.StatusTooManyRequests)
		return
	}
	s.mu.Lock()
	ctl, full := s.controls[to], false
	if d, ok := s.rosters.newest().Device(to); ok {
		_, brought := s.liveLocked(d.DeviceKey)
		full = brought >= mostBrought
	}
	s.mu.Unlock()
	if ctl != nil && full {
		http.Error(w, broughtFull, http.StatusServiceUnavailable)
		return
	}
	if ctl == nil {
		s.splice.missed(s.splice.misses, from, time.Now())
		http.Error(w, "that kakel is not on the hub now", http.StatusNotFound)
		return
	}
	copies := r.URL.Query().Get("copies") == "1"
	far, done, err := s.splice.ask(r.Context(), ctl.h, from, copies)
	if err == errLeft {
		// It may have come back meanwhile, as a laptop does that was carried
		// to another network: it is asked where it is now.
		s.mu.Lock()
		now := s.controls[to]
		s.mu.Unlock()
		if now != nil && now != ctl {
			far, done, err = s.splice.ask(r.Context(), now.h, from, copies)
		}
	}
	switch err {
	case nil:
	case errBusy:
		http.Error(w, joinRefused, http.StatusServiceUnavailable)
		return
	case errLeft:
		http.Error(w, "that kakel left the hub", http.StatusBadGateway)
		return
	default:
		http.Error(w, "that kakel did not answer", http.StatusGatewayTimeout)
		return
	}
	defer done()
	near, err := accept(w, r)
	if err != nil {
		_ = far.Close(websocket.StatusGoingAway, "the kakel connecting left")
		return
	}
	s.logf("hub: %s joined %s", from, to)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	join(cancel, carried(ctx, near), carried(ctx, far))
}

// joinRefused is what a kakel connecting to another is told when that one
// took no stream: it refused, as with Everything off, or as many as may
// wait for it already.
const joinRefused = "too many are connecting to that kakel at once; try again"

// ErrJoinRefused says the other kakel took no stream.
var ErrJoinRefused = errors.New("hub: that kakel takes no connections now")

// refusedJoin is joinRefused as the relay said it, and ErrJoinRefused.
type refusedJoin struct{ error }

func (e refusedJoin) Is(target error) bool { return target == ErrJoinRefused }

func (e refusedJoin) Unwrap() error { return e.error }

// AcceptRefusal is the body of DELETE accept/<ticket>: why the kakel
// brings no stream, said to the phone and in the relay's log. To a knock
// that only asked (NetEvent.Ask) it is the answer: Ports has, for each of
// the addresses asked about that the phone may open now, the port this
// kakel offers it at. One at 443 speaks HTTPS.
type AcceptRefusal struct {
	Why   string            `json:"why,omitempty"`
	Ports map[string]uint16 `json:"ports,omitempty"`
}

// mostRefusal is the most of a refusal's body the relay reads: room for
// network.MostPhoneAddrs addresses, each up to 27 bytes with its quotes,
// port and comma.
const mostRefusal = 4096

// shortWhy is a refusal's reason as the relay keeps it: one line, of at
// most 200 bytes, so a kakel can't fill the relay's log.
func shortWhy(why string) string {
	why = strings.Join(strings.Fields(why), " ")
	if len(why) > 200 {
		why = strings.ToValidUTF8(why[:200], "") + "…"
	}
	return why
}

// serveAccept takes the stream a kakel brings for a knock, and holds it
// while it is joined; DELETE says no stream is coming.
func (s *NetworkServer) serveAccept(w http.ResponseWriter, r *http.Request, c caller, ticket string) {
	t := s.splice.takeTicket(ticket, c.device.ID)
	if t == nil {
		http.Error(w, "no kakel is waiting for that", http.StatusNotFound)
		return
	}
	if r.Method == http.MethodDelete {
		// Why, when the kakel says: for the phone's page and the log.
		var no AcceptRefusal
		if r.ContentLength != 0 {
			b, _ := io.ReadAll(io.LimitReader(r.Body, mostRefusal))
			if json.Unmarshal(b, &no) == nil {
				t.why, t.ports = shortWhy(no.Why), no.Ports
			}
		}
		close(t.refused)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ws, err := accept(w, r)
	if err != nil {
		// Said, so the relay's log doesn't read as if the kakel said no.
		t.why, t.lost = shortWhy(err.Error()), true
		close(t.refused)
		return
	}
	t.brought <- ws
	<-t.done
	_ = ws.CloseNow()
}

// serveRoster hands out the roster versions after ?after=N (GET), or
// takes new ones (PUT). With ?hold=1 the recovery code's key has others'
// pushes wait a while (nethold.go).
func (s *NetworkServer) serveRoster(w http.ResponseWriter, r *http.Request, c caller) {
	switch r.Method {
	case http.MethodGet:
		after, _ := strconv.ParseUint(r.URL.Query().Get("after"), 10, 64)
		s.mu.Lock()
		rs := s.rosters
		out := RosterPull{Rosters: []network.SignedRoster{}, Vouch: rs.vouch, Told: rs.told}
		for i, ro := range rs.opened {
			if ro.Version > after {
				out.Rosters = append(out.Rosters, rs.signed[i])
			}
		}
		if n := rs.newest(); n != nil {
			out.Top = &RosterTop{Version: n.Version, Hash: n.Hash()}
			if c.recovery && r.URL.Query().Get("hold") == "1" {
				s.holdLocked(time.Now())
				out.Held = true
			}
		}
		s.mu.Unlock()
		answerJSON(w, http.StatusOK, out)
	case http.MethodPut:
		var p RosterPush
		if !readBody(w, r, mostRosterPush, &p) {
			return
		}
		s.mu.Lock()
		status, why := s.pushRostersLocked(c, p)
		newest := uint64(0)
		if n := s.rosters.newest(); n != nil {
			newest = n.Version
		}
		s.mu.Unlock()
		if status != http.StatusOK {
			answerJSON(w, status, NetRefused{Why: why, Newest: newest})
			return
		}
		// The phones follow the roster taken, before the kakel hears it
		// was: one that left is cut off by then.
		s.syncPhones("")
		answerJSON(w, http.StatusOK, NetRefused{Newest: newest})
	default:
		w.Header().Set("Allow", "GET, PUT")
		http.Error(w, "roster takes GET and PUT", http.StatusMethodNotAllowed)
	}
}

// refusedStatus is the status a roster the network package refused is
// answered with: 400 for one that is not a roster at all, 409 for one
// that does not follow what the relay holds.
func refusedStatus(err error) int {
	if errors.Is(err, network.ErrMalformed) || errors.Is(err, network.ErrForged) {
		return http.StatusBadRequest
	}
	return http.StatusConflict
}

// pushRostersLocked takes the versions and vouch pushed, or says why
// not. An empty relay takes the first chain pushed to it, from a kakel
// it lists: with the claim token when it belongs to no network yet, or
// its own network's chain when it lost its roster (networkOwner).
// Otherwise the versions must follow Base: when the relay holds versions after Base,
// the push is a fork, taken only as network.ForkRun allows, which calls
// network.CheckDrop before anything is replaced. What the recovery code signed
// settles the versions before it: none of them is kept out then for what it
// does to a hub. Every version is kept,
// unless roster.json grows too large; then the oldest go, but never the
// vouched one or those after it. With one the recovery code signed comes the
// new code's vouch for it, so it always has room.
func (s *NetworkServer) pushRostersLocked(c caller, p RosterPush) (int, string) {
	if s.heldLocked(c) {
		// It came past waitHold before the hold, its body held back.
		return http.StatusServiceUnavailable, heldWords
	}
	if p.Kakel != nil && len(p.Rosters) == 0 && p.Vouch == nil {
		return s.claimAskedLocked(p)
	}
	if len(p.Rosters) == 0 && p.Vouch == nil {
		return http.StatusBadRequest, "nothing pushed"
	}
	old := s.rosters
	var signed []network.SignedRoster
	var opened []*network.Roster
	// gone are the versions that a fork drops, lost the same as signed, and
	// before the one they followed.
	var before *network.Roster
	var gone []*network.Roster
	var lost []network.SignedRoster
	if old.newest() == nil {
		if p.Base != 0 {
			return http.StatusConflict, "the hub holds no roster"
		}
		if len(p.Rosters) == 0 {
			return http.StatusConflict, "the hub holds no roster to vouch for"
		}
		chain, err := openChain(p.Rosters)
		if err != nil {
			return refusedStatus(err), err.Error()
		}
		if _, ok := chain[len(chain)-1].DeviceByKey(c.key); !ok {
			return http.StatusForbidden, "the first roster on a hub is pushed by a kakel it lists"
		}
		if s.owner != nil {
			if why := s.owner.takesBack(chain, p.Vouch); why != "" {
				return http.StatusForbidden, why
			}
		} else if !s.founding && !claimFits(s.dir, p.Claim) && !s.heldClaimFitsLocked(p.Claim) {
			return http.StatusForbidden, s.claimRefusedLocked()
		} else if why := s.otherKakelLocked(chain[len(chain)-1].Device); why != "" {
			return http.StatusForbidden, why
		}
		signed, opened = slices.Clone(p.Rosters), chain
	} else {
		k := old.at(p.Base)
		if k < 0 {
			return http.StatusConflict, fmt.Sprintf("the hub holds no roster version %d to follow", p.Base)
		}
		rest := p.Rosters
		// Versions the relay holds already are skipped.
		for len(rest) > 0 && k+1 < len(old.signed) && bytes.Equal(old.signed[k+1].Data, rest[0].Data) {
			k++
			rest = rest[1:]
		}
		signed, opened = slices.Clone(old.signed[:k+1]), slices.Clone(old.opened[:k+1])
		if len(rest) > 0 {
			var more []*network.Roster
			var settled int
			var err error
			if held := old.signed[k+1:]; len(held) > 0 {
				more, settled, err = network.ForkRun(old.opened[k], held, rest)
			} else {
				more, settled, err = network.OpenRun(old.opened[k], rest)
			}
			if err == nil && len(more) < len(rest) {
				_, err = network.Verify(more[len(more)-1], rest[len(more)])
			}
			if err != nil {
				return refusedStatus(err), err.Error()
			}
			for i, sr := range rest {
				was := opened[len(opened)-1]
				if i >= settled-1 {
					if why := s.keepsOutLocked(was, more[i], &sr); why != "" {
						return http.StatusForbidden, why
					}
				} else if !network.Consented(was, more[i], sr.Yes) {
					sr.Yes = nil
				}
				signed, opened = append(signed, sr), append(opened, more[i])
			}
			before, gone, lost = old.opened[k], old.opened[k+1:], old.signed[k+1:]
		} else if k+1 < len(old.signed) {
			// A run the relay holds, and more after it: nothing new.
			signed, opened = slices.Clone(old.signed), slices.Clone(old.opened)
		}
	}
	next := &rosters{signed: signed, opened: opened, vouch: old.vouch, left: old.left, told: old.told, dropped: old.dropped}
	next.leaveOut(before, gone, lost)
	// A vouch for a version a fork dropped no longer holds.
	if v := next.vouch; v != nil {
		if i := next.at(v.Version); i < 0 || network.CheckVouch(next.opened[i], v.Sig) != nil {
			next.vouch = nil
		}
	}
	if v := p.Vouch; v != nil {
		i := next.at(v.Version)
		if i < 0 {
			return http.StatusConflict, fmt.Sprintf("the hub holds no roster version %d to keep a vouch for", v.Version)
		}
		if err := network.CheckVouch(next.opened[i], v.Sig); err != nil {
			return http.StatusBadRequest, "the vouch is not the recovery code's for that version"
		}
		if next.vouch != nil && v.Version < next.vouch.Version {
			return http.StatusConflict, "the hub keeps a vouch for a newer version"
		}
		next.vouch = &network.RecoveryVouch{Version: v.Version, Sig: slices.Clone(v.Sig)}
	}
	body, err := next.fit(mostRosterBytes)
	if errors.Is(err, errFull) {
		return http.StatusInsufficientStorage, errFull.Error()
	}
	if err != nil {
		return http.StatusInternalServerError, err.Error()
	}
	if err := writeWhole(filepath.Join(s.dir, RosterFile), body); err != nil {
		s.logf("hub: keep the roster: %v", err)
		return http.StatusInternalServerError, "the hub could not keep the roster"
	}
	next.size = len(body)
	s.rosters = next
	if c.recovery || len(gone) > 0 {
		s.holdEndsLocked()
	}
	was := old.newest()
	now := next.newest()
	s.keepOwnerLocked(next.opened)
	if was == nil || !bytes.Equal(was.Hash(), now.Hash()) {
		s.logf("hub: roster version %d", now.Version)
		if was != nil && (now.Epoch < was.Epoch || now.Epoch == was.Epoch && !bytes.Equal(now.KeyCheck, was.KeyCheck)) {
			// A fork went back before an epoch, or has another data key
			// with its number: records sealed under the epochs it dropped
			// can no longer be opened, nor sealed again at their revision.
			above := now.Epoch
			if !slices.ContainsFunc(old.opened, func(r *network.Roster) bool {
				return r.Epoch == now.Epoch && bytes.Equal(r.KeyCheck, now.KeyCheck)
			}) {
				above--
			}
			if err := s.records.dropAbove(above); err != nil {
				s.logf("hub: drop records of a dropped epoch: %v", err)
			}
		}
		s.broadcastLocked(NetEvent{Event: EventRoster, Roster: now.Version})
		s.dropUnallowedLocked()
		if was != nil && now.Version <= was.Version {
			// A kakel from before 0.12.2-beta.32 asks only for versions after
			// its own number, and reads them all as it comes back.
			for _, ctl := range s.controls {
				s.turnOutLocked(ctl, "the recovery sheet settled the network")
			}
		}
		s.followPinLocked(now, time.Now())
		s.followDoorLocked(now)
	}
	return http.StatusOK, ""
}

// keepOwnerLocked writes network_owner for the chain the relay now
// holds: the first time, which uses up the claim token, and when the
// recovery key or the newest version changes.
func (s *NetworkServer) keepOwnerLocked(chain []*network.Roster) {
	o := s.owner
	newest := chain[len(chain)-1]
	switch {
	case o == nil:
		o = ownerFor(chain)
	case !bytes.Equal(o.RecoveryKey, newest.RecoveryKey) || o.Newest != newest.Version || !bytes.Equal(o.NewestHash, newest.Hash()):
		o = &networkOwner{Network: o.Network, Genesis: o.Genesis, RecoveryKey: bytes.Clone(newest.RecoveryKey),
			Newest: newest.Version, NewestHash: newest.Hash()}
	default:
		return
	}
	// Taken as the owner even when it cannot be written: a restart reads
	// it from the roster again.
	s.owner, s.heldClaim = o, nil
	if err := writeOwner(s.dir, o); err != nil {
		s.logf("hub: keep %s: %v", NetworkOwnerFile, err)
	}
}

// dropUnallowedLocked cuts every request and stream of a key no longer
// let in: a device removed from the roster, an invite closed or run
// out, or anybody on a relay that was empty.
func (s *NetworkServer) dropUnallowedLocked() {
	now := time.Now()
	if newest := s.rosters.newest(); newest != nil {
		// An invite an admin taken off opened closes with it.
		for id, inv := range s.invites {
			if d, ok := newest.Device(inv.opener); !ok || d.Role != network.RoleAdmin {
				s.spendLocked(id, now)
			}
		}
	}
	for lc := range s.live {
		if _, ok := s.whoLocked(lc.key, now); !ok && lc.conn != nil {
			if lc.control || lc.recovery {
				// It writes the proof of the removal, or reads that its push
				// was taken, then closes; cut all the same if it hasn't within a moment.
				time.AfterFunc(proofWithin, func() { _ = lc.conn.Close() })
				continue
			}
			_ = lc.conn.Close()
		}
	}
	s.cutHubLocked(now)
	newest := s.rosters.newest()
	for id, ctl := range s.controls {
		if newest == nil {
			break
		}
		if _, ok := newest.Device(id); !ok {
			if proof := s.removalLocked(id, 0); len(proof) > 0 && !ctl.out {
				s.sendLocked(ctl, NetEvent{Event: EventRemoved, Rosters: proof})
				ctl.proof = !ctl.out
			}
			s.turnOutLocked(ctl, "removed from the network")
		}
	}
	if len(s.controls) > 0 {
		s.presenceLocked()
	}
}

// lanLocked are where the relay answers on its LANs: over TCP, and over
// QUIC.
func (s *NetworkServer) lanLocked() (tcp, udp []string) {
	for _, at := range s.bound {
		if _, ok := at.(*net.UDPAddr); ok {
			udp = append(udp, lanAddrs(at)...)
		} else {
			tcp = append(tcp, lanAddrs(at)...)
		}
	}
	return tcp, udp
}

// Bounds on the proof a removed kakel is sent: the versions from a few
// before the last that listed it, up to the newest. One that says which
// version it holds is sent those after it, up to mostProofFrom bytes.
const (
	proofBefore   = 16
	mostProof     = 256 << 10
	mostProofFrom = 2 << 20
	// proofWithin is how long a removed kakel's control socket has to
	// take its proof before it is cut.
	proofWithin = 2 * time.Second
)

// removalLocked is the proof that the device id was taken off the
// roster: the versions from proofBefore before the newest that lists it
// up to the newest, fewer when they grow past mostProof, but never
// fewer than those after the last that lists it. For one that holds
// version held, as a kakel that waits to join holds its invite's, they
// begin after held, while they come to no more than mostProofFrom: it
// checks them from there. A kakel skips the ones it holds. For one that
// only versions dropped since listed it is the one the recovery code
// signed in their place, and for one that holds held, the versions that
// let it in too (letInProof). Nil when there is none.
func (s *NetworkServer) removalLocked(id string, held uint64) []network.SignedRoster {
	rs := s.rosters
	last := -1
	for i, r := range rs.opened {
		if _, ok := r.Device(id); ok {
			last = i
		}
	}
	if last < 0 {
		if held > 0 {
			if proof := rs.letInProof(id, held); proof != nil {
				return proof
			}
		}
		proof, _ := rs.leftOutProof(id)
		return proof
	}
	if last == len(rs.opened)-1 {
		return nil
	}
	// The proof ends at the version that dropped it: a removed kakel
	// learns nothing of the network after it left.
	end := last + 2
	if k := rs.at(held); held > 0 && k >= 0 && k <= last {
		if proof := rs.signed[k+1 : end]; proofSize(proof) <= mostProofFrom {
			return slices.Clone(proof)
		}
	}
	from := max(0, last-proofBefore)
	size := 0
	for i := end - 1; i >= from; i-- {
		size += len(rs.signed[i].Data) + len(rs.signed[i].Sig) + len(rs.signed[i].Signer)
		if size > mostProof && i <= last {
			from = i + 1
			break
		}
	}
	return slices.Clone(rs.signed[from:end])
}

// serveRecords hands out what changed since ?since=N (GET), or takes
// sealed records and heads (POST).
func (s *NetworkServer) serveRecords(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		since, _ := strconv.ParseUint(r.URL.Query().Get("since"), 10, 64)
		s.mu.Lock()
		rs := s.records
		if since > rs.seq {
			since = 0
		}
		out := RecordPull{Revision: rs.seq, Records: []network.Sealed{}, Heads: []network.SignedHead{}}
		size := 0
		for l := range rs.after(since) {
			if size >= s.pullBytes {
				out.More = true
				break
			}
			if l.Record != nil {
				out.Records = append(out.Records, *l.Record)
			}
			if l.Head != nil {
				out.Heads = append(out.Heads, *l.Head)
			}
			size += l.size()
			out.Revision = l.Seq
		}
		if !out.More {
			out.Revision = rs.seq
		}
		s.mu.Unlock()
		answerJSON(w, http.StatusOK, out)
	case http.MethodPost:
		var p RecordPush
		if !readBody(w, r, mostRecordPush, &p) {
			return
		}
		s.mu.Lock()
		if s.replacedLocked() {
			newest := s.rosters.newest().Version
			s.mu.Unlock()
			answerJSON(w, http.StatusForbidden, NetRefused{Why: movedWords, Newest: newest})
			return
		}
		status, refused := s.pushRecordsLocked(p)
		s.mu.Unlock()
		answerJSON(w, status, refused)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "records takes GET and POST", http.StatusMethodNotAllowed)
	}
}

// sealedShape says why s is not a sealed record the relay keeps, or "".
// The relay cannot open it: the kakels check the rest.
func sealedShape(s network.Sealed, epoch uint64) string {
	switch {
	case !network.ValidID(s.ID):
		return "a record's ID"
	case s.Kind == "" || len(s.Kind) > 64:
		return "a record's kind"
	case s.Revision == 0 || s.Revision > network.MaxRevision:
		return "a record's revision"
	case s.Epoch == 0 || s.Epoch > epoch:
		return "a record sealed under an epoch the roster has not reached"
	case len(s.Nonce) != 24:
		return "a record's nonce"
	case len(s.Box) == 0 || len(s.Box) > mostRecordBytes:
		return "a record's size"
	}
	return ""
}

// pushRecordsLocked takes the records and heads pushed, all or none.
// Each record is signed by a device that may seal it
// (network.CheckSealed), and goes on top of the copy it names as its
// base: when the relay holds another revision, nothing is taken and the
// copies held are handed back. A head is taken when its writer signed it and it is newer
// than the one held.
func (s *NetworkServer) pushRecordsLocked(p RecordPush) (int, NetRefused) {
	newest := s.rosters.newest()
	refuse := func(status int, why string) (int, NetRefused) {
		return status, NetRefused{Why: why, Newest: newest.Version}
	}
	if len(p.Records) > mostPushed {
		return refuse(http.StatusRequestEntityTooLarge, fmt.Sprintf("one push carries up to %d records", mostPushed))
	}
	rs := s.records
	var lines []logLine
	var held []network.Sealed
	seen := map[string]bool{}
	count, live := len(rs.held), rs.live
	for _, pr := range p.Records {
		sl := pr.Sealed
		if why := sealedShape(sl, newest.Epoch); why != "" {
			return refuse(http.StatusBadRequest, "not a record the hub keeps: "+why)
		}
		// Only a device that may seal a record pushes it, so none can
		// jam another's record with junk at a high revision.
		if err := network.CheckSealed(newest, sl); err != nil {
			return refuse(http.StatusForbidden, "a record's sealer: "+err.Error())
		}
		if seen[sl.ID] {
			return refuse(http.StatusBadRequest, "a record pushed twice at once")
		}
		seen[sl.ID] = true
		l := logLine{Record: &sl}
		if old, ok := rs.held[sl.ID]; ok {
			o := old.Record
			switch {
			case o.Revision != pr.Base:
				held = append(held, *o)
				continue
			case sl.Kind != o.Kind:
				return refuse(http.StatusBadRequest, "a record's kind cannot change")
			case sl.Revision < pr.Base, sl.Revision == pr.Base && sl.Epoch <= o.Epoch:
				return refuse(http.StatusBadRequest, "a record pushed is not newer than its base")
			case sl.Revision > pr.Base+mostJump:
				// A bounded step over a copy held: nobody pushes a
				// record to the highest revision to keep its writer
				// from ever writing it again, yet a relay that missed
				// some revisions still takes the newest.
				return refuse(http.StatusBadRequest, fmt.Sprintf("a record pushed may be at most %d revisions past its base", mostJump))
			}
			live -= old.size()
		} else {
			if sl.Revision > mostJump {
				// Nor to a copy the relay doesn't hold, as while
				// kakels fill a wiped relay again.
				return refuse(http.StatusBadRequest, fmt.Sprintf("a record the hub doesn't hold may be at most at revision %d", mostJump))
			}
			count++
		}
		live += l.size()
		lines = append(lines, l)
	}
	if len(held) > 0 {
		st, r := refuse(http.StatusConflict, "the hub holds other revisions of some records; merge and push again")
		r.Held = held
		return st, r
	}
	for _, sh := range p.Heads {
		h, err := network.OpenHead(newest, sh)
		if err != nil {
			return refuse(http.StatusBadRequest, "a head: "+err.Error())
		}
		if old, ok := rs.heads[h.Writer]; ok {
			if old.HeadSeq >= h.Seq {
				continue
			}
			live -= old.size()
		}
		l := logLine{Head: &sh, Writer: h.Writer, HeadSeq: h.Seq}
		live += l.size()
		lines = append(lines, l)
	}
	if count > mostRecords || live > mostLiveBytes {
		return refuse(http.StatusInsufficientStorage, errFull.Error())
	}
	if len(lines) == 0 {
		return http.StatusOK, NetRefused{Newest: newest.Version}
	}
	if err := rs.add(lines); err != nil {
		s.logf("hub: keep records: %v", err)
		return refuse(http.StatusInternalServerError, "the hub could not keep the records")
	}
	s.broadcastLocked(NetEvent{Event: EventRecords, Records: rs.seq})
	return http.StatusOK, NetRefused{Newest: newest.Version}
}

// serveEnrol is the invite mailbox. An admin opens an invite with its
// enrolment key (PUT enrol/<id>), and the relay lets that key's holder
// in to send its sealed enrolment once (POST), which the admin reads
// (GET) and closes (DELETE). The invite's key may take it all back too
// (DELETE), and the admin reads that it did.
func (s *NetworkServer) serveEnrol(w http.ResponseWriter, r *http.Request, c caller, id string) {
	now := time.Now()
	if r.Method == http.MethodDelete && c.invite == id && id != "" {
		s.mu.Lock()
		s.spendAsLocked(id, InviteWithdrawn, now)
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost && !c.isAdmin() {
		http.Error(w, "only an admin kakel opens and reads invites", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodPost && c.invite != id {
		http.Error(w, "only the invite's own key sends its enrolment", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodPut:
		var o InviteOpen
		if !readBody(w, r, mostInviteOpen, &o) {
			return
		}
		exp := time.Unix(o.Expires, 0)
		switch {
		case len(o.Key) != ed25519.PublicKeySize || network.DeviceID(o.Key) != id:
			http.Error(w, "enrol/<id> takes the invite's enrolment key, whose ID is id", http.StatusBadRequest)
			return
		case !exp.After(now) || exp.Sub(now) > longestInvite:
			http.Error(w, "an invite stays open on the hub for up to an hour", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.pruneInvitesLocked(now)
		if _, ok := s.invites[id]; ok {
			http.Error(w, "that invite is open already", http.StatusConflict)
			return
		}
		by := 0
		for _, inv := range s.invites {
			if inv.opener == c.device.ID {
				by++
			}
		}
		if len(s.invites) >= mostInvites || by >= mostInvitesBy {
			http.Error(w, "the hub has as many invites open as it takes; close some", http.StatusServiceUnavailable)
			return
		}
		s.invites[id] = &netInvite{key: slices.Clone(o.Key), expires: exp, opener: c.device.ID}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodPost:
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, mostEnrolment))
		if err != nil || len(b) == 0 {
			http.Error(w, "an enrolment is up to 64 KiB", http.StatusRequestEntityTooLarge)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.pruneInvitesLocked(now)
		inv := s.invites[id]
		switch {
		case inv == nil:
			http.Error(w, "that invite is not open", http.StatusNotFound)
			return
		case inv.sealed != nil:
			http.Error(w, "that invite has been used already", http.StatusConflict)
			return
		}
		inv.sealed = b
		if ctl := s.controls[inv.opener]; ctl != nil {
			s.sendLocked(ctl, NetEvent{Event: EventEnrol, Invite: id})
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodGet:
		s.mu.Lock()
		s.pruneInvitesLocked(now)
		inv := s.invites[id]
		var sealed []byte
		if inv != nil {
			sealed = inv.sealed
		}
		sp := s.spent[id]
		s.mu.Unlock()
		if inv == nil && sp.why == InviteWithdrawn {
			answerJSON(w, http.StatusGone, NetRefused{Why: sp.why})
			return
		}
		if inv == nil {
			http.Error(w, "that invite is not open", http.StatusNotFound)
			return
		}
		if sealed == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(sealed)
	case http.MethodDelete:
		s.mu.Lock()
		s.spendLocked(id, now)
		s.dropUnallowedLocked()
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, PUT, POST, DELETE")
		http.Error(w, "enrol takes GET, PUT, POST and DELETE", http.StatusMethodNotAllowed)
	}
}

// pruneInvitesLocked drops the invites that ran out.
func (s *NetworkServer) pruneInvitesLocked(now time.Time) {
	for id, inv := range s.invites {
		if !now.Before(inv.expires) {
			delete(s.invites, id)
		}
	}
}
