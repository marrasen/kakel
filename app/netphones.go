package app

import (
	"bytes"
	"context"
	"io"
	"log"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// Phones' streams (review/phones-plan.md, "Relay → kakel"). A phone with
// the stock WireGuard app opens an address of the roster's map, as
// 10.98.99.2:3773; the relay that carries it knocks this kakel's control
// socket with the phone's ID and that address. This kakel believes none
// of it on the relay's word: it runs its own five checks against the
// roster it holds now, and only then dials the port it offers, as it
// does for its network's kakels (portTo). A compromised relay can make
// up a knock, but only for an address this kakel offers, whose entry
// names that relay to carry it, while Everything is on.

// phoneWhy is why this kakel refused a phone's knock: what the relay
// says to the phone and logs, and what the Window Log says.
type phoneWhy string

// The reasons, one per check. The relay knows the ones it has a page
// for by their words (relay.Refuse…).
const (
	// Check 1: the phone is in the roster, with an entry readers take.
	phoneNotIn phoneWhy = relay.RefusePhoneNotIn
	// Check 2: the relay that knocked is in the roster with its
	// WireGuard key, and that key is in the entry's Via.
	phoneRelayUnknown phoneWhy = "the hub that knocked isn't in this kakel's roster"
	phoneRelayNoWG    phoneWhy = "the hub that knocked has no WireGuard key in the network"
	phoneNotVia       phoneWhy = "the hub that knocked may not carry that address"
	// Check 3: the address is mapped, to this kakel.
	phoneNotMapped phoneWhy = "nothing on this kakel is mapped at that address"
	// Check 4: this kakel offers the port now, and it isn't SOCKS.
	phoneNotOffered phoneWhy = relay.RefuseNotOffered
	phoneSOCKS      phoneWhy = "that port is a SOCKS proxy, which phones can't reach"
	// Check 5: Everything is on here.
	phoneEverythingOff phoneWhy = relay.RefuseEverythingOff
	// Before any check: this kakel works on as many knocks as it takes.
	phoneBusy phoneWhy = relay.RefuseBusy
)

// byRoster reports whether a newer roster may undo why.
func (why phoneWhy) byRoster() bool {
	switch why {
	case phoneNotIn, phoneRelayUnknown, phoneRelayNoWG, phoneNotVia, phoneNotMapped:
		return true
	}
	return false
}

// phoneCheck runs a phone knock's five checks against r, the roster
// this kakel holds now: the phone phone opened addr, and the relay whose
// certificate pin is pin knocked. self is this kakel's device ID, own
// the ports it offers, and on whether Everything is on. It returns the
// port to dial, or why not.
func phoneCheck(r *network.Roster, self string, pin []byte, own []netmember.Port, on bool, phone, addr string) (netmember.Port, phoneWhy) {
	if r == nil {
		return netmember.Port{}, phoneNotIn
	}
	// After a relay's certificate is replaced, a socket still open on the
	// old pin finds no relay here, until it opens again on the new one.
	entry, why := phoneEntry(r, self, phoneRelayBy(r, pin, nil), phone, addr)
	if why != "" {
		return netmember.Port{}, why
	}
	return phoneOffered(entry, own, on)
}

// phoneOffered runs checks 4 and 5 for the map's entry entry: own are the
// ports this kakel offers, and on says whether Everything is on. It
// returns the port to dial, or why not.
func phoneOffered(entry network.PhoneAddr, own []netmember.Port, on bool) (netmember.Port, phoneWhy) {
	// 4. The port, offered now, and no SOCKS proxy: that would hand a
	// relay all this kakel reaches.
	k := slices.IndexFunc(own, func(p netmember.Port) bool { return p.Name == entry.Port })
	if k < 0 {
		return netmember.Port{}, phoneNotOffered
	}
	if own[k].SOCKS {
		return netmember.Port{}, phoneSOCKS
	}
	// 5. Everything on: phones' streams follow the ports' rule.
	if !on {
		return netmember.Port{}, phoneEverythingOff
	}
	return own[k], ""
}

// phoneRelayBy is the relay of r with the certificate pin pin, or else the
// WireGuard key wg, nil for none. A stream open before the relay got a new
// certificate, or a new key, finds it by the other.
func phoneRelayBy(r *network.Roster, pin, wg []byte) *network.Relay {
	for i, rl := range r.Relays {
		if len(pin) > 0 && bytes.Equal(rl.Pin, pin) {
			return &r.Relays[i]
		}
	}
	for i, rl := range r.Relays {
		if len(wg) > 0 && rl.WireGuard != nil && bytes.Equal(rl.WireGuard.Key, wg) {
			return &r.Relays[i]
		}
	}
	return nil
}

// phoneEntry runs the checks the roster r alone answers, 1 to 3, for the
// phone phone at the address addr through the relay rl, nil for one r
// doesn't have. It returns the map's entry, or why not. A knock passes
// them, and each open stream again as a new roster arrives.
func phoneEntry(r *network.Roster, self string, rl *network.Relay, phone, addr string) (network.PhoneAddr, phoneWhy) {
	m, why := phoneMapFor(r, self, rl, phone)
	if why != "" {
		return network.PhoneAddr{}, why
	}
	return m.entry(addr)
}

// phoneMap is the roster's live map for one phone through one relay that
// passed the checks no address is needed for.
type phoneMap struct {
	self string
	// relay is the relay's WireGuard key.
	relay []byte
	by    map[netip.AddrPort]network.PhoneAddr
}

// phoneMapFor runs check 1 and the first half of check 2 for the phone
// phone through the relay rl, and returns the map for the rest, or why
// not.
func phoneMapFor(r *network.Roster, self string, rl *network.Relay, phone string) (phoneMap, phoneWhy) {
	// 1. The phone, as readers take it: a phone just removed, or with
	// an entry this kakel doesn't understand, is refused.
	if !slices.ContainsFunc(r.LivePhones(), func(p network.Phone) bool { return p.ID == phone }) {
		return phoneMap{}, phoneNotIn
	}
	// 2, first half: the relay.
	if rl == nil {
		return phoneMap{}, phoneRelayUnknown
	}
	if !rl.WireGuard.LiveWG() {
		return phoneMap{}, phoneRelayNoWG
	}
	m := phoneMap{self: self, relay: rl.WireGuard.Key, by: map[netip.AddrPort]network.PhoneAddr{}}
	for _, a := range r.LivePhoneAddrs() {
		at := netip.AddrPortFrom(a.Addr.Addr().Unmap().WithZone(""), a.Addr.Port())
		// The first entry at an address is the one that counts.
		if _, ok := m.by[at]; !ok {
			m.by[at] = a
		}
	}
	return m, ""
}

// entry runs check 3 and the second half of check 2 for the address addr,
// and returns the map's entry, or why not.
func (m phoneMap) entry(addr string) (network.PhoneAddr, phoneWhy) {
	none := network.PhoneAddr{}
	// 3. The address, mapped to this kakel.
	at, err := netip.ParseAddrPort(addr)
	// A zone is refused: the relay reads addresses from WireGuard
	// packets, which carry none, and a zone is any text, which would
	// reach the log lines below unquoted.
	if err != nil || at.Addr().Zone() != "" {
		return none, phoneNotMapped
	}
	a, ok := m.by[netip.AddrPortFrom(at.Addr().Unmap(), at.Port())]
	if !ok || a.Device != m.self {
		return none, phoneNotMapped
	}
	// 2, second half: the entry names this relay to carry it. So a
	// relay that may not carry an address can't reach it here, whatever
	// the relay's own code does.
	if !a.Carries(m.relay) {
		return none, phoneNotVia
	}
	return a, ""
}

// phoneLogEvery is how often the Window Log says one refusal: a browser
// retrying six connections at once makes one line, not dozens.
const phoneLogEvery = time.Minute

// phoneLogMost is the most phone lines the Window Log takes a minute,
// whatever they are about: a relay making up knocks can't fill it.
const phoneLogMost = 30

// phoneLogs keeps when each line was last said, and how many were said
// this minute.
type phoneLogs struct {
	mu   sync.Mutex
	last map[phoneLogKey]time.Time
	// since is when this minute began, n the lines said in it, and held
	// whether the line saying more were held back was said.
	since time.Time
	n     int
	held  bool
}

// phoneLogKey is what one line a minute is kept for. A refusal of a
// phone this kakel knows, at an address it maps, is kept for the phone,
// the address and the reason; one before that, whose phone and address
// only the relay says, for the relay and the reason (phoneLogFor).
type phoneLogKey struct{ who, addr, why string }

// phoneLogFor is the key a refusal for why is kept under: the phone
// phone opening addr, knocked by the relay at relayAddr.
func phoneLogFor(relayAddr, phone, addr, why string) phoneLogKey {
	switch phoneWhy(why) {
	case phoneNotIn, phoneRelayUnknown, phoneRelayNoWG, phoneNotMapped, phoneBusy:
		// The phone and the address are the relay's word: a relay
		// making up phones gets one line, not one a knock.
		return phoneLogKey{who: "relay " + relayAddr, why: why}
	}
	return phoneLogKey{who: phone, addr: addr, why: why}
}

// say reports whether the line for k is due now, and notes it said when
// it is. Past phoneLogMost lines in a minute it says, once, that more
// are held back, and nothing more until the minute is out.
func (l *phoneLogs) say(k phoneLogKey, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last == nil {
		l.last = map[phoneLogKey]time.Time{}
	}
	if t, ok := l.last[k]; ok && now.Sub(t) < phoneLogEvery {
		return false
	}
	if now.Sub(l.since) >= phoneLogEvery {
		l.since, l.n, l.held = now, 0, false
	}
	if l.n >= phoneLogMost {
		if !l.held {
			l.held = true
			log.Printf("network: more phones' streams were refused this minute; the Window Log leaves them out until %s", l.since.Add(phoneLogEvery).Format("15:04:05"))
		}
		return false
	}
	l.n++
	if len(l.last) >= 1024 {
		for x, t := range l.last {
			if now.Sub(t) >= phoneLogEvery {
				delete(l.last, x)
			}
		}
		if len(l.last) >= 1024 {
			clear(l.last)
		}
	}
	l.last[k] = now
	return true
}

// phoneLog are the Window Log's phone lines kept to one a minute.
var phoneLog phoneLogs

// phoneCalled is what the log calls the phone id: its name, as pixel,
// and its ID's start. An ID not in the roster is the relay's word, and
// quoted, so it can't break the line.
func phoneCalled(m *netmember.Member, id string) string {
	short := network.IDPrefix(id)
	if !plainWord(short) {
		short = strconv.Quote(short)
	}
	short += "…"
	if name := m.Phones()[id].Name; name != "" {
		return name + " (" + short + ")"
	}
	return "phone " + short
}

// plainWord reports whether s is letters, digits, - and _ only.
func plainWord(s string) bool {
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// phoneAddrSaid is addr as the log says it: an address the relay sent
// that doesn't read as one is quoted, so it can't break the line.
func phoneAddrSaid(addr string) string {
	if at, err := netip.ParseAddrPort(addr); err == nil && at.Addr().Zone() == "" {
		return at.String()
	}
	if len(addr) > 64 {
		addr = addr[:64]
	}
	return strconv.Quote(addr)
}

// phoneDialWithin is how long the port a phone opened has to answer, from
// the knock.
// The relay waits relay.WGAnswerLimit (8 s) for this kakel: 6 s leaves
// it the time to bring the stream, or to say why not, so the phone's
// page says the port doesn't answer rather than its kakel. The relay in
// turn gives up 2 s before it must let the phone's connection go
// (relay.WGHoldLimit, 10 s), which is its time to send a page.
const phoneDialWithin = 6 * time.Second

// Limits on what one relay can have this kakel do for phones: each knock
// is a goroutine, a roster read and a dial, and a relay could send them
// without end. They are counted for each relay apart, so one that sends
// too many keeps nobody out through another.
const (
	// phoneKnocksMost is how many phones' knocks from one relay this kakel
	// works on at once: as many as a relay lets wait.
	phoneKnocksMost = relay.WGKnocksPerKakel
	// phoneRefusalsMost is how many more of one relay's it tells that it
	// is busy at once. Past that a knock is dropped without a word.
	phoneRefusalsMost = 8
	// phoneStreamsMost is how many phones' streams one relay may have open
	// here, those being brought counted: as many as a relay carries to one
	// kakel.
	phoneStreamsMost = relay.WGKakelConns
)

// phoneAnswerWithin is how long this kakel works on a phone's knock, from
// the knock to the stream brought: as long as the relay waits for it. One
// that takes the stream and never finishes gets its place back by then.
const phoneAnswerWithin = relay.WGAnswerLimit

// phoneRosterWaits is how much longer than knockWaits a knock that the
// roster held forbids waits for the sync its relay told of before it: it
// may bring the phone, or its address. One the roster held allows doesn't
// wait: should the sync forbid it, its stream ends then (follow).
const phoneRosterWaits = 3 * time.Second

// phoneStreams are the phones' streams this kakel carries, by the port
// each reaches, so they end when Everything goes off, the port is no
// longer offered, or a new roster no longer allows them, as a new one
// would be refused; and the knocks it works on now.
type phoneStreams struct {
	mu sync.Mutex
	// on says Everything takes phones' streams now (check 5).
	on bool
	by map[string]map[*phoneStream]struct{}
	// over are streams that ended a moment ago, the last phoneOverMost. A
	// relay that took a roster before this kakel ends the streams it no
	// longer allows first: the Window Log says why here too, once this
	// kakel has that roster.
	over []phoneOver
	// loads are what each relay has this kakel do for phones now, by its
	// address in the roster, under loadsMu.
	loadsMu sync.Mutex
	loads   map[string]phoneLoad
}

// phoneLoad is what one relay has this kakel do for phones now: the knocks
// worked on, those being told this kakel is busy, and the streams open.
type phoneLoad struct{ knocks, refusals, streams int }

// phoneOver is a stream that ended, and when.
type phoneOver struct {
	ps *phoneStream
	at time.Time
}

// phoneOverFor is how long after a stream ended a new roster may say why,
// and phoneOverMost how many are kept for that.
const (
	phoneOverFor  = 5 * time.Second
	phoneOverMost = 64
)

// phoneStream is one phone's stream: who and where it opened, the port
// it reaches and at what address, and both its ends.
type phoneStream struct {
	who, addr string
	port      netmember.Port
	conn      net.Conn
	stream    net.Conn
	// phone is the phone's ID, and pin and wg the certificate pin and the
	// WireGuard key of the relay that brought it, as last seen in a
	// roster.
	phone   string
	pin, wg []byte
}

// allowed says why the roster r no longer allows ps on the kakel self, ""
// while it does: checks 1 to 3 again, and that its address leads to the
// port it reaches. What else changed in r is nothing to it: a relay's new
// certificate or key, and where it stands, leave it open.
func (ps *phoneStream) allowed(r *network.Roster, self string) phoneWhy {
	if r == nil {
		return phoneNotIn
	}
	rl := phoneRelayBy(r, ps.pin, ps.wg)
	entry, why := phoneEntry(r, self, rl, ps.phone, ps.addr)
	if why == "" && entry.Port != ps.port.Name {
		why = phoneNotMapped
	}
	if why == "" {
		ps.pin, ps.wg = rl.Pin, rl.WireGuard.Key
	}
	return why
}

// said says in the Window Log that ps ended, and why.
func (ps *phoneStream) said(why string) {
	log.Printf("network: ended %s's stream to %s (%s): %s", ps.who, ps.addr, ps.port.Name, why)
}

// end closes both ends of ps, saying why in the Window Log. The port's
// end goes first and at once. The relay's end waits up to 5 s for the
// relay to answer, and this relay may be the one no longer trusted, so
// nothing waits for it.
func (ps *phoneStream) end(why string) {
	ps.said(why)
	_ = ps.conn.Close()
	go func() { _ = ps.stream.Close() }()
}

// load changes what the relay at addr has this kakel do with change, which
// reports whether it did, and returns what that said.
func (s *phoneStreams) load(addr string, change func(l *phoneLoad) bool) bool {
	s.loadsMu.Lock()
	defer s.loadsMu.Unlock()
	l := s.loads[addr]
	ok := change(&l)
	if l == (phoneLoad{}) {
		delete(s.loads, addr)
		return ok
	}
	if s.loads == nil {
		s.loads = map[string]phoneLoad{}
	}
	s.loads[addr] = l
	return ok
}

// takeKnock reports whether another knock from the relay at addr may be
// worked on now; each one taken is given back with giveKnock.
func (s *phoneStreams) takeKnock(addr string) bool {
	return s.load(addr, func(l *phoneLoad) bool {
		if l.knocks >= phoneKnocksMost || l.knocks+l.streams >= phoneStreamsMost {
			return false
		}
		l.knocks++
		return true
	})
}

// giveKnock gives a knock's place back. With open, it became a stream,
// which takes one of those until giveStream.
func (s *phoneStreams) giveKnock(addr string, open bool) {
	s.load(addr, func(l *phoneLoad) bool {
		l.knocks--
		if open {
			l.streams++
		}
		return true
	})
}

func (s *phoneStreams) giveStream(addr string) {
	s.load(addr, func(l *phoneLoad) bool { l.streams--; return true })
}

// takeRefusal reports whether the relay at addr may be told now that this
// kakel is busy; each one taken is given back with giveRefusal.
func (s *phoneStreams) takeRefusal(addr string) bool {
	return s.load(addr, func(l *phoneLoad) bool {
		if l.refusals >= phoneRefusalsMost {
			return false
		}
		l.refusals++
		return true
	})
}

func (s *phoneStreams) giveRefusal(addr string) {
	s.load(addr, func(l *phoneLoad) bool { l.refusals--; return true })
}

// isOn reports whether Everything takes phones' streams now.
func (s *phoneStreams) isOn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.on
}

// setOn has Everything take phones' streams, or not; off, every stream
// it carries ends, each saying why.
func (s *phoneStreams) setOn(on bool, why string) {
	s.mu.Lock()
	s.on = on
	var ending []*phoneStream
	if !on {
		for _, set := range s.by {
			for ps := range set {
				ending = append(ending, ps)
			}
		}
		s.by = nil
	}
	s.mu.Unlock()
	for _, ps := range ending {
		ps.end(why)
	}
}

// add keeps ps, while Everything is on and own, what this kakel offers
// now, still offers its port at the address it was dialled at, and the
// newest roster, which roster reads, still allows it on the kakel self.
// Else it reports false, and ps is the caller's to close: that went while
// the stream was being brought.
//
// The roster is read with mu held: one kept later than that is given to
// follow after, which then finds ps here.
func (s *phoneStreams) add(ps *phoneStream, own *atomic.Pointer[[]netmember.Port], self string, roster func() (*network.Roster, error)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, err := roster(); err != nil || ps.allowed(r, self) != "" {
		return false
	}
	var ports []netmember.Port
	if o := own.Load(); o != nil {
		ports = *o
	}
	if !s.on || !stillOffered(ports, ps.port) {
		return false
	}
	if s.by == nil {
		s.by = map[string]map[*phoneStream]struct{}{}
	}
	if s.by[ps.port.Name] == nil {
		s.by[ps.port.Name] = map[*phoneStream]struct{}{}
	}
	s.by[ps.port.Name][ps] = struct{}{}
	return true
}

// drop forgets ps, once it has ended.
func (s *phoneStreams) drop(ps *phoneStream) {
	s.mu.Lock()
	defer s.mu.Unlock()
	set := s.by[ps.port.Name]
	if _, open := set[ps]; !open {
		// This kakel ended it, and said why.
		return
	}
	delete(set, ps)
	if len(set) == 0 {
		delete(s.by, ps.port.Name)
	}
	s.over = append(s.over, phoneOver{ps, time.Now()})
	if n := len(s.over) - phoneOverMost; n > 0 {
		s.over = slices.Delete(s.over, 0, n)
	}
}

// keep ends the streams to a port own no longer offers, or offers at
// another address, or as a SOCKS proxy.
func (s *phoneStreams) keep(own []netmember.Port) {
	s.mu.Lock()
	var ending []*phoneStream
	for name, set := range s.by {
		for ps := range set {
			if !stillOffered(own, ps.port) {
				ending = append(ending, ps)
				delete(set, ps)
			}
		}
		if len(set) == 0 {
			delete(s.by, name)
		}
	}
	s.mu.Unlock()
	for _, ps := range ending {
		ps.end("this kakel no longer shares " + ps.port.Name + " as it did")
	}
}

// follow ends the streams the newest roster, which roster reads, no longer
// allows on the kakel self: the phone or the relay left, the relay may no
// longer carry the address, or the address is gone or leads elsewhere.
// Those it still allows are not touched. The roster is read here, not
// handed over: one that waited its turn may be older than a stream.
func (s *phoneStreams) follow(self string, roster func() (*network.Roster, error)) {
	type ended struct {
		ps  *phoneStream
		why phoneWhy
	}
	s.mu.Lock()
	s.over = slices.DeleteFunc(s.over, func(o phoneOver) bool { return time.Since(o.at) > phoneOverFor })
	if len(s.by) == 0 && len(s.over) == 0 {
		s.mu.Unlock()
		return
	}
	r, err := roster()
	if err != nil {
		s.mu.Unlock()
		log.Printf("network: look again at the phones' open streams: %v", err)
		return
	}
	var ending []ended
	for name, set := range s.by {
		for ps := range set {
			if why := ps.allowed(r, self); why != "" {
				ending = append(ending, ended{ps, why})
				delete(set, ps)
			}
		}
		if len(set) == 0 {
			delete(s.by, name)
		}
	}
	var over []ended
	s.over = slices.DeleteFunc(s.over, func(o phoneOver) bool {
		why := o.ps.allowed(r, self)
		if why != "" {
			over = append(over, ended{o.ps, why})
		}
		return why != ""
	})
	s.mu.Unlock()
	// A page opens many streams, which end by themselves too: of those
	// already over, one line for a phone at an address is enough.
	said := map[[2]string]bool{}
	for _, e := range ending {
		e.ps.end(string(e.why))
		said[[2]string{e.ps.phone, e.ps.addr}] = true
	}
	for _, e := range over {
		if k := [2]string{e.ps.phone, e.ps.addr}; !said[k] {
			said[k] = true
			log.Printf("network: %s's stream to %s (%s) had just ended, and a new one is refused: %s", e.ps.who, e.ps.addr, e.ps.port.Name, e.why)
		}
	}
}

// stillOffered reports whether own offers p as it was: by its name, at
// its address, and not as a SOCKS proxy.
func stillOffered(own []netmember.Port, p netmember.Port) bool {
	return slices.ContainsFunc(own, func(q netmember.Port) bool {
		return q.Name == p.Name && q.Addr == p.Addr && !q.SOCKS
	})
}

// netOwnStore keeps own as what this kakel offers, for serve's and the
// phones' goroutines, and ends the phones' streams to a port it no
// longer offers.
func (a *app) netOwnStore(own *[]netmember.Port) {
	a.net.ports.own.Store(own)
	var ports []netmember.Port
	if own != nil {
		ports = *own
	}
	a.net.phones.keep(ports)
}

// phoneKnocked takes a phone's knock from the relay c, as phoneTo does, on
// a goroutine of its own, while this kakel works on fewer of that relay's
// than phoneKnocksMost. Past that it refuses, or, with phoneRefusalsMost
// of those under way, drops it: the relay sends knocks one after another
// on this goroutine, which starts no more goroutines than the limits say.
// behind closes once what the relay told of before the knock is handled.
func (a *app) phoneKnocked(ctx context.Context, m *netmember.Member, c *relay.NetworkClient, ticket, phone, addr string, behind <-chan struct{}) {
	if addr == relay.PageAddr {
		// The phone's page, at the computer's door of its own.
		a.pageKnocked(ctx, m, pageHub{knock: c, addr: c.Addr, pin: c.Pin}, ticket, phone, behind)
		return
	}
	s := &a.net.phones
	if !s.takeKnock(c.Addr) {
		if s.takeRefusal(c.Addr) {
			go func() {
				defer s.giveRefusal(c.Addr)
				phoneRefuse(ctx, m, c, ticket, phone, addr, string(phoneBusy))
			}()
		}
		return
	}
	go func() {
		ps := a.phoneKnock(ctx, m, c, ticket, phone, addr, behind)
		s.giveKnock(c.Addr, ps != nil)
		if ps != nil {
			defer s.giveStream(c.Addr)
			a.phoneCarry(ps)
		}
	}()
}

// phoneTo takes a phone's knock from the relay c: the phone phone opened
// addr. It runs the five checks (phoneCheck), dials the port, and
// carries the stream; or refuses, saying why to the relay, which tells
// the phone and logs it, and in the Window Log, at most once a minute
// for each phone, address and reason. It blocks until the stream ends:
// run it on a goroutine.
func (a *app) phoneTo(ctx context.Context, m *netmember.Member, c *relay.NetworkClient, ticket, phone, addr string) {
	behind := make(chan struct{})
	close(behind)
	if ps := a.phoneKnock(ctx, m, c, ticket, phone, addr, behind); ps != nil {
		a.phoneCarry(ps)
	}
}

// phonePortsAt is, for each of the tunnel's addresses addrs, the port own
// offers what it leads to at, for the phone phone through the relay with
// the certificate pin pin. Each passes the checks a knock at it would
// (phoneCheck): a relay hears nothing of an address it may not carry, and
// one refused now is left out, so the relay takes its port as not known.
func phonePortsAt(r *network.Roster, self string, pin []byte, own []netmember.Port, on bool, phone string, addrs []string) map[string]uint16 {
	if r == nil {
		return nil
	}
	m, why := phoneMapFor(r, self, phoneRelayBy(r, pin, nil), phone)
	if why != "" {
		return nil
	}
	out := map[string]uint16{}
	for _, addr := range addrs[:min(len(addrs), network.MostPhoneAddrs)] {
		entry, why := m.entry(addr)
		if why != "" {
			continue
		}
		if port, why := phoneOffered(entry, own, on); why == "" {
			if n := port.Number(); n != 0 {
				out[addr] = uint16(n)
			}
		}
	}
	return out
}

// clientWhere says where the relay c reaches is, for a person: a hub's
// c.Addr is made up (network.Relay.Where).
func clientWhere(m *netmember.Member, c *relay.NetworkClient) string {
	return m.Current(network.Relay{Address: c.Addr, Pin: c.Pin}).Where()
}

// phoneAsked answers the relay c, which asks for its start page at
// which port this kakel offers what each of the addresses addrs leads to.
// It dials nothing. The question takes a knock's place, as phoneKnocked
// says, and is answered on a goroutine of its own.
func (a *app) phoneAsked(ctx context.Context, m *netmember.Member, c *relay.NetworkClient, ticket, phone string, addrs []string, behind <-chan struct{}) {
	// failed says in the Window Log, once a minute, that the relay got no
	// answer: the start page then has http links.
	failed := func(why string) {
		if ctx.Err() == nil && phoneLog.say(phoneLogKey{who: "relay " + c.Addr, why: "https"}, time.Now()) {
			log.Printf("network: tell the hub at %s which ports speak HTTPS: %s (like ones are left out for a minute)", clientWhere(m, c), why)
		}
	}
	s := &a.net.phones
	if !s.takeKnock(c.Addr) {
		if s.takeRefusal(c.Addr) {
			go func() {
				defer s.giveRefusal(c.Addr)
				failed(string(phoneBusy))
				actx, cancel := context.WithTimeout(ctx, phoneDialWithin)
				defer cancel()
				_ = c.Refuse(actx, ticket, string(phoneBusy))
			}()
		}
		return
	}
	go func() {
		defer s.giveKnock(c.Addr, false)
		actx, cancel := context.WithTimeout(ctx, phoneDialWithin)
		defer cancel()
		waitClosed(actx, behind, knockWaits)
		a.phoneAnswer(actx, m, c, ticket, phone, addrs, failed)
	}()
}

// phoneAnswer answers phoneAsked's question, or has failed say why not.
func (a *app) phoneAnswer(actx context.Context, m *netmember.Member, c *relay.NetworkClient, ticket, phone string, addrs []string, failed func(why string)) {
	r, err := m.Roster()
	if err != nil {
		failed(err.Error())
		_ = c.Refuse(actx, ticket, "this kakel can't read its roster")
		return
	}
	var own []netmember.Port
	if o := a.net.ports.own.Load(); o != nil {
		own = *o
	}
	if err := c.AnswerPorts(actx, ticket, phonePortsAt(r, m.Told().Device, c.Pin, own, a.net.phones.isOn(), phone, addrs)); err != nil {
		failed(err.Error())
	}
}

// phoneRefuse refuses the knock with ticket, saying why to the relay c
// and in the Window Log, once a minute (phoneLogFor).
func phoneRefuse(ctx context.Context, m *netmember.Member, c *relay.NetworkClient, ticket, phone, addr, why string) {
	if phoneLog.say(phoneLogFor(c.Addr, phone, addr, why), time.Now()) {
		log.Printf("network: refused %s's stream to %s, knocked by the hub at %s: %s (like ones are left out for a minute)",
			phoneCalled(m, phone), phoneAddrSaid(addr), clientWhere(m, c), why)
	}
	rctx, cancel := context.WithTimeout(ctx, phoneDialWithin)
	defer cancel()
	if err := c.Refuse(rctx, ticket, why); err != nil && ctx.Err() == nil &&
		phoneLog.say(phoneLogKey{who: "relay " + c.Addr, why: "refuse"}, time.Now()) {
		log.Printf("network: tell the hub at %s that %s's stream is refused: %v (like ones are left out for a minute)", clientWhere(m, c), phoneCalled(m, phone), err)
	}
}

// phoneKnock runs a knock's checks, dials the port and brings the
// stream, which it hands back, kept in a.net.phones; or refuses it, and
// is nil. Everything it does fits in phoneAnswerWithin.
//
// A sync the relay told of before the knock, which another relay may hold
// up, is waited for only a moment. The checks are always against the newest
// roster this kakel holds, so a phone it knows to be gone never gets in,
// and the stream of one the sync then forbids ends (phoneStreams.follow).
func (a *app) phoneKnock(ctx context.Context, m *netmember.Member, c *relay.NetworkClient, ticket, phone, addr string, behind <-chan struct{}) *phoneStream {
	began := time.Now()
	kctx, done := context.WithTimeout(ctx, phoneAnswerWithin)
	defer done()
	check := func() (netmember.Port, phoneWhy) {
		r, err := m.Roster()
		if err != nil {
			return netmember.Port{}, phoneNotIn
		}
		var own []netmember.Port
		if o := a.net.ports.own.Load(); o != nil {
			own = *o
		}
		return phoneCheck(r, m.Told().Device, c.Pin, own, a.net.phones.isOn(), phone, addr)
	}
	synced := waitClosed(kctx, behind, knockWaits)
	port, why := check()
	if !synced && why.byRoster() {
		waitClosed(kctx, behind, phoneRosterWaits)
		port, why = check()
	}
	if why != "" {
		phoneRefuse(kctx, m, c, ticket, phone, addr, string(why))
		return nil
	}
	who := phoneCalled(m, phone)
	dctx, cancel := context.WithDeadline(kctx, began.Add(phoneDialWithin))
	conn, err := a.dialOffered(dctx, port.Name, "", who, true)
	cancel()
	if err != nil {
		// The Window Log says it with the port's address, which the
		// relay is not told: the roster keeps it sealed.
		if phoneLog.say(phoneLogKey{who: phone, addr: addr, why: "dial"}, time.Now()) {
			log.Printf("network: %s's stream to %s: %v (like ones are left out for a minute)", who, addr, err)
		}
		_ = c.Refuse(kctx, ticket, port.Name+" doesn't answer on its kakel")
		return nil
	}
	stream, err := c.Accept(kctx, ticket, who)
	if err != nil {
		_ = conn.Close()
		if ctx.Err() == nil && phoneLog.say(phoneLogKey{who: phone, addr: addr, why: "accept"}, time.Now()) {
			log.Printf("network: %s's stream to %s through the hub at %s: %v (like ones are left out for a minute)", who, port.Name, clientWhere(m, c), err)
		}
		return nil
	}
	ps := &phoneStream{who: who, addr: addr, port: port, conn: conn, stream: stream, phone: phone, pin: c.Pin}
	if !a.net.phones.add(ps, &a.net.ports.own, m.Told().Device, m.Roster) {
		// Everything went off, the port went, or a roster that doesn't
		// allow it came, while it was brought.
		ps.end("it was no longer allowed once it was open")
		return nil
	}
	return ps
}

// phoneCarry copies ps's ends into each other until either ends, or
// a.net.phones ends it.
func (a *app) phoneCarry(ps *phoneStream) {
	defer a.net.phones.drop(ps)
	pipe(ps.conn, ps.stream)
}

// pipe copies a and b into each other until either ends, and closes
// both.
func pipe(a, b net.Conn) {
	var once sync.Once
	end := func() {
		once.Do(func() {
			_ = a.Close()
			_ = b.Close()
		})
	}
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(a, b)
		end()
		close(done)
	}()
	_, _ = io.Copy(b, a)
	end()
	<-done
}
