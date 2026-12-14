package app

import (
	"bytes"
	"context"
	"io"
	"log"
	"net"
	"net/netip"
	"slices"
	"sync"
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

// takesPhones says this kakel's control sockets say phones=1, so the
// relays knock it for phones. Only the end-to-end tests turn it off, to
// play an older kakel.
var takesPhones = func() bool { return true }

// phoneWhy is why this kakel refused a phone's knock: what the relay
// says to the phone and logs, and what the Window Log says.
type phoneWhy string

// The reasons, one per check.
const (
	// Check 1: the phone is in the roster, with an entry readers take.
	phoneNotIn phoneWhy = "that phone isn't in the network"
	// Check 2: the relay that knocked is in the roster with its
	// WireGuard key, and that key is in the entry's Via.
	phoneRelayUnknown phoneWhy = "the relay that knocked isn't in this kakel's roster"
	phoneRelayNoWG    phoneWhy = "the relay that knocked has no WireGuard key in the network"
	phoneNotVia       phoneWhy = "the relay that knocked may not carry that address"
	// Check 3: the address is mapped, to this kakel.
	phoneNotMapped phoneWhy = "nothing on this kakel is mapped at that address"
	// Check 4: this kakel offers the port now, and it isn't SOCKS.
	phoneNotOffered phoneWhy = "this kakel doesn't offer that port now"
	phoneSOCKS      phoneWhy = "that port is a SOCKS proxy, which phones can't reach"
	// Check 5: Everything is on here.
	phoneEverythingOff phoneWhy = "Everything is off on this kakel"
)

// phoneCheck runs a phone knock's five checks against r, the roster
// this kakel holds now: the phone phone opened addr, and the relay whose
// certificate pin is pin knocked. self is this kakel's device ID, own
// the ports it offers, and on whether Everything is on. It returns the
// port to dial, or why not.
func phoneCheck(r *network.Roster, self string, pin []byte, own []netmember.Port, on bool, phone, addr string) (netmember.Port, phoneWhy) {
	if r == nil {
		return netmember.Port{}, phoneNotIn
	}
	// 1. The phone, as readers take it: a phone just removed, or with
	// an entry this kakel doesn't understand, is refused.
	if !slices.ContainsFunc(r.LivePhones(), func(p network.Phone) bool { return p.ID == phone }) {
		return netmember.Port{}, phoneNotIn
	}
	// 2, first half: the relay, by the pin this kakel reached it with.
	// After its certificate is replaced, a socket still open on the old
	// pin finds no relay here, until it opens again on the new one.
	i := slices.IndexFunc(r.Relays, func(rl network.Relay) bool { return len(pin) > 0 && bytes.Equal(rl.Pin, pin) })
	if i < 0 {
		return netmember.Port{}, phoneRelayUnknown
	}
	rw := r.Relays[i].WireGuard
	if !rw.LiveWG() {
		return netmember.Port{}, phoneRelayNoWG
	}
	// 3. The address, mapped to this kakel.
	at, err := netip.ParseAddrPort(addr)
	if err != nil {
		return netmember.Port{}, phoneNotMapped
	}
	at = netip.AddrPortFrom(at.Addr().Unmap().WithZone(""), at.Port())
	addrs := r.LivePhoneAddrs()
	j := slices.IndexFunc(addrs, func(a network.PhoneAddr) bool {
		return netip.AddrPortFrom(a.Addr.Addr().Unmap().WithZone(""), a.Addr.Port()) == at
	})
	if j < 0 || addrs[j].Device != self {
		return netmember.Port{}, phoneNotMapped
	}
	entry := addrs[j]
	// 2, second half: the entry names this relay to carry it. So a
	// relay that may not carry an address can't reach it here, whatever
	// the relay's own code does.
	if !entry.Carries(rw.Key) {
		return netmember.Port{}, phoneNotVia
	}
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

// phoneLogEvery is how often the Window Log says one phone's refusal at
// one address, for one reason: a browser retrying six connections at
// once makes one line, not dozens.
const phoneLogEvery = time.Minute

// phoneLogs keeps when each phone, address and reason was last said.
type phoneLogs struct {
	mu   sync.Mutex
	last map[phoneLogKey]time.Time
}

type phoneLogKey struct{ phone, addr, why string }

// say reports whether a line for phone, addr and why is due now, and
// notes it said when it is.
func (l *phoneLogs) say(phone, addr, why string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last == nil {
		l.last = map[phoneLogKey]time.Time{}
	}
	k := phoneLogKey{phone, addr, why}
	if t, ok := l.last[k]; ok && now.Sub(t) < phoneLogEvery {
		return false
	}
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
// and its ID's start.
func phoneCalled(m *netmember.Member, id string) string {
	short := network.IDPrefix(id) + "…"
	if name := m.Phones()[id].Name; name != "" {
		return name + " (" + short + ")"
	}
	return "phone " + short
}

// phoneDialWithin is how long the port a phone opened has to answer.
const phoneDialWithin = 10 * time.Second

// phoneTo takes a phone's knock from the relay c: the phone phone opened
// addr. It runs the five checks (phoneCheck), dials the port, and brings
// the stream; or refuses, saying why to the relay, which tells the phone
// and logs it, and in the Window Log, at most once a minute for each
// phone, address and reason. It blocks until the stream ends: run it on
// a goroutine.
func (a *app) phoneTo(ctx context.Context, m *netmember.Member, c *relay.NetworkClient, ticket, phone, addr string) {
	refuse := func(why string) {
		if phoneLog.say(phone, addr, why, time.Now()) {
			log.Printf("network: refused %s's stream to %s, knocked by the relay at %s: %s (like ones are left out for a minute)",
				phoneCalled(m, phone), addr, c.Addr, why)
		}
		rctx, cancel := context.WithTimeout(ctx, phoneDialWithin)
		defer cancel()
		if err := c.Refuse(rctx, ticket, why); err != nil && ctx.Err() == nil {
			log.Printf("network: tell the relay at %s that %s's stream is refused: %v", c.Addr, phoneCalled(m, phone), err)
		}
	}
	r, err := m.Roster()
	if err != nil {
		refuse(string(phoneNotIn))
		return
	}
	var own []netmember.Port
	if o := a.net.ports.own.Load(); o != nil {
		own = *o
	}
	port, why := phoneCheck(r, m.Info.Device, c.Pin, own, a.net.door.Open(), phone, addr)
	if why != "" {
		refuse(string(why))
		return
	}
	who := phoneCalled(m, phone)
	dctx, cancel := context.WithTimeout(ctx, phoneDialWithin)
	conn, err := a.dialOffered(dctx, port.Name, "", who, true)
	cancel()
	if err != nil {
		// The Window Log says it with the port's address, which the
		// relay is not told: the roster keeps it sealed.
		if phoneLog.say(phone, addr, "dial", time.Now()) {
			log.Printf("network: %s's stream to %s: %v (like ones are left out for a minute)", who, addr, err)
		}
		rctx, cancel := context.WithTimeout(ctx, phoneDialWithin)
		defer cancel()
		_ = c.Refuse(rctx, ticket, port.Name+" doesn't answer on its kakel")
		return
	}
	stream, err := c.Accept(ctx, ticket, who)
	if err != nil {
		_ = conn.Close()
		if ctx.Err() == nil && phoneLog.say(phone, addr, "accept", time.Now()) {
			log.Printf("network: %s's stream to %s through the relay at %s: %v", who, port.Name, c.Addr, err)
		}
		return
	}
	pipe(conn, stream)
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
