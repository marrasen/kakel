package netmember

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/marrasen/kakel/internal/newfile"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// The ways to a hub (review/network-from-nothing-plan.md, "Which way
// first"): the roster says its public hosts and port, and whether it has
// TCP; this kakel adds where the hub answers at home (heard from the hub
// itself, or from an invite), addresses given by hand, and which way won
// last. They are kept in ways.json in the network's folder, for the next
// start.

// waysFile keeps them.
const waysFile = "ways.json"

// hubWays is ways.json.
type hubWays struct {
	// LAN are, by relay Address, where its hub answers at home, ip:port.
	LAN map[string][]string `json:"lan,omitempty"`
	// At are, by relay Address, the hub's addresses given by hand
	// (SetHubAt), host:port.
	At map[string][]string `json:"at,omitempty"`
	// TCPFirst are the relays over whose TCP the last connection was
	// made: TCP goes first with them next time.
	TCPFirst map[string]bool `json:"tcpFirst,omitempty"`
	// Away are, by relay Address, when this kakel last reached the hub
	// over UDP at a public IPv4 address from a network that isn't home,
	// in Unix seconds: the port forward is known to work from outside.
	// Away6 are the same over IPv6, which has a firewall of its own.
	Away  map[string]int64 `json:"away,omitempty"`
	Away6 map[string]int64 `json:"away6,omitempty"`
	// Said are, by relay Address, who came in to the hub from outside last, as it
	// told this kakel (relay.EventAway).
	Said map[string]relay.HubAway `json:"said,omitempty"`
	// SaidAt are, by relay Address, when the visit in Said was shown first, by this
	// kakel's clock, in Unix seconds: the hub's clock may be ahead.
	SaidAt map[string]int64 `json:"saidAt,omitempty"`
}

// waysBook holds the ways of each network this kakel is in, by its
// folder: a Member is opened again and again, the ways stay.
var waysBook = struct {
	sync.Mutex
	by map[string]*hubWays
}{by: map[string]*hubWays{}}

// hubPool holds this kakel's QUIC connections to its hubs, shared by
// every client.
var hubPool = &relay.HubPool{}

// HubPool is the pool of this kakel's QUIC connections, for the app to
// tell when the computer moved to another network (HubPool.Moved).
func HubPool() *relay.HubPool { return hubPool }

// waysLocked are the ways kept in dir, read the first time.
func waysLocked(dir string) *hubWays {
	if w := waysBook.by[dir]; w != nil {
		return w
	}
	w := &hubWays{}
	if b, err := os.ReadFile(filepath.Join(dir, waysFile)); err == nil {
		_ = json.Unmarshal(b, w)
	}
	waysBook.by[dir] = w
	return w
}

// saveWaysLocked keeps w in dir. A folder not made yet keeps nothing.
func saveWaysLocked(dir string, w *hubWays) {
	b, err := json.Marshal(w)
	if err != nil {
		return
	}
	// One not kept is found again: nothing is lost but a second.
	_ = newfile.Write(filepath.Join(dir, waysFile), b, 0o600)
}

// SetHubLAN keeps where the hub of the relay at address answers at home,
// as the hub said it (relay.EventLAN), for the next try. It reports
// whether they changed.
func (m *Member) SetHubLAN(address string, lan []string) bool {
	if len(lan) > network.MostInviteLAN {
		lan = lan[:network.MostInviteLAN]
	}
	waysBook.Lock()
	defer waysBook.Unlock()
	w := waysLocked(m.Dir)
	if slices.Equal(w.LAN[address], lan) {
		return false
	}
	if w.LAN == nil {
		w.LAN = map[string][]string{}
	}
	if len(lan) == 0 {
		delete(w.LAN, address)
	} else {
		w.LAN[address] = slices.Clone(lan)
	}
	saveWaysLocked(m.Dir, w)
	return true
}

// HubLAN is where the hub of the relay at address answered at home last.
func (m *Member) HubLAN(address string) []string {
	waysBook.Lock()
	defer waysBook.Unlock()
	return slices.Clone(waysLocked(m.Dir).LAN[address])
}

// SetHubAt keeps addresses of the hub of the relay at address given by
// hand, host:port, tried beside the roster's own: the hub's new address,
// as the card that says it can't be reached asks for, or
// kakel -serve -hub-at. None takes them away. A wrong one does no harm,
// as the hub's certificate decides.
func (m *Member) SetHubAt(address string, at []string) {
	waysBook.Lock()
	defer waysBook.Unlock()
	w := waysLocked(m.Dir)
	if w.At == nil {
		w.At = map[string][]string{}
	}
	if len(at) == 0 {
		delete(w.At, address)
	} else {
		w.At[address] = slices.Clone(at)
	}
	saveWaysLocked(m.Dir, w)
}

// HubAt are the hub's addresses given by hand for the relay at address.
func (m *Member) HubAt(address string) []string {
	waysBook.Lock()
	defer waysBook.Unlock()
	return slices.Clone(waysLocked(m.Dir).At[address])
}

// SetReachedFromAway keeps that this kakel reached the hub of the relay at
// address over UDP, at a public address, from a network that isn't
// home, at when: over IPv6 when v6 says so, else over IPv4.
func (m *Member) SetReachedFromAway(address string, v6 bool, when time.Time) {
	waysBook.Lock()
	defer waysBook.Unlock()
	w := waysLocked(m.Dir)
	at := &w.Away
	if v6 {
		at = &w.Away6
	}
	if *at == nil {
		*at = map[string]int64{}
	}
	(*at)[address] = when.Unix()
	saveWaysLocked(m.Dir, w)
}

// ReachedFromAway is when this kakel last reached the hub of the relay at
// address over UDP from a network that isn't home, over IPv6 when v6
// says so, else over IPv4; zero for never.
func (m *Member) ReachedFromAway(address string, v6 bool) time.Time {
	waysBook.Lock()
	defer waysBook.Unlock()
	w := waysLocked(m.Dir)
	at := w.Away
	if v6 {
		at = w.Away6
	}
	if t := at[address]; t != 0 {
		return time.Unix(t, 0)
	}
	return time.Time{}
}

// clocksApart is how far the hub's clock may have been ahead of this one's: a visit
// the hub put further ahead holds up none after it.
const clocksApart = 5 * time.Minute

// SetHubAway keeps who came in from outside last to the hub of the relay at address, as
// the hub says. It reports whether that is news: a hub that started again may know less
// than it has told, and the last visit doesn't go back in time. The hub says the same
// visit again at each connect, by its own clock, and is compared by that. The time
// shown is noted once, as the visit first comes, and no later than now: the hub's clock
// may be ahead of this one's.
func (m *Member) SetHubAway(address string, w relay.HubAway, now time.Time) bool {
	if w.At <= 0 || w.By != "" && !network.ValidID(w.By) {
		return false
	}
	waysBook.Lock()
	defer waysBook.Unlock()
	ways := waysLocked(m.Dir)
	// One that the hub put far ahead, its clock wrong then, holds up no later visit.
	if was := ways.Said[address]; was == w || w.At < was.At && was.At <= now.Add(clocksApart).Unix() {
		return false
	}
	if ways.Said == nil {
		ways.Said = map[string]relay.HubAway{}
	}
	if ways.SaidAt == nil {
		ways.SaidAt = map[string]int64{}
	}
	ways.Said[address] = w
	ways.SaidAt[address] = min(w.At, now.Unix())
	saveWaysLocked(m.Dir, ways)
	return true
}

// HubAway is who came in from outside last to the hub of the relay at address, at the
// time shown, and false while it has told of nobody.
func (m *Member) HubAway(address string) (relay.HubAway, bool) {
	waysBook.Lock()
	defer waysBook.Unlock()
	ways := waysLocked(m.Dir)
	w, ok := ways.Said[address]
	if at, shown := ways.SaidAt[address]; shown {
		w.At = at
	}
	return w, ok
}

// wonBy keeps which way won a connection to the relay at address.
func (m *Member) wonBy(address string) func(way string) {
	dir := m.Dir
	return func(way string) {
		waysBook.Lock()
		defer waysBook.Unlock()
		w := waysLocked(dir)
		tcp := way == "tcp"
		if w.TCPFirst[address] == tcp {
			return
		}
		if w.TCPFirst == nil {
			w.TCPFirst = map[string]bool{}
		}
		if tcp {
			w.TCPFirst[address] = true
		} else {
			delete(w.TCPFirst, address)
		}
		saveWaysLocked(dir, w)
	}
}

// relayAt is the roster's entry for the relay at addr, with all its ways;
// one the roster no longer lists is addr with pin.
func (m *Member) relayAt(addr string, pin []byte) network.Relay {
	return m.current(network.Relay{Address: addr, Pin: slices.Clone(pin)})
}

// whereIs says where the relay at addr is, for a person, as the newest
// roster has it (network.Relay.Where): a hub's Address is made up.
func (m *Member) whereIs(addr string) string {
	if r, err := m.Roster(); err == nil {
		for _, rl := range r.Relays {
			if rl.Address == addr {
				return rl.Where()
			}
		}
	}
	return network.Relay{Address: addr}.Where()
}

// whereAll is whereIs of each of addrs.
func (m *Member) whereAll(addrs []string) []string {
	out := make([]string, len(addrs))
	for i, addr := range addrs {
		out[i] = m.whereIs(addr)
	}
	return out
}

// Current is rl as the newest roster has it, as current.
func (m *Member) Current(rl network.Relay) network.Relay { return m.current(rl) }

// current is rl as the newest roster has it, with the same address and
// pin: a copy kept from before may lack the hub added since. One the
// roster no longer lists is rl.
func (m *Member) current(rl network.Relay) network.Relay {
	if r, err := m.Roster(); err == nil {
		for _, now := range r.Relays {
			if now.Address == rl.Address && bytes.Equal(now.Pin, rl.Pin) {
				return now
			}
		}
	}
	return rl
}

// doorKey is the roster's door key, nil when it has none.
func (m *Member) doorKey() []byte {
	r, err := m.Roster()
	if err != nil {
		return nil
	}
	return r.DoorKey
}

// clientAs is a client of the relay rl as key, over every way it has:
// its hub's addresses at home and outside over UDP, and TCP beside them
// when it has that.
func (m *Member) clientAs(rl network.Relay, key ed25519.PrivateKey) *relay.NetworkClient {
	rl = m.current(rl)
	var c *relay.NetworkClient
	if rl.Hub == nil {
		c = clientFor(rl, key)
	} else {
		waysBook.Lock()
		w := waysLocked(m.Dir)
		lan, at, tcpFirst := slices.Clone(w.LAN[rl.Address]), slices.Clone(w.At[rl.Address]), w.TCPFirst[rl.Address]
		waysBook.Unlock()
		c = hubClient(rl, key, m.doorKey(), append(at, lan...), tcpFirst, m.wonBy(rl.Address))
	}
	// A stream to a kakel that breaks says which one.
	c.Names = func(device string) string { return m.Names()[device] }
	return c
}

// ClientAtHome is a client of the hub of rl at at alone, one of its
// addresses at home, over UDP: no other way is tried beside it, so a
// connection made says the hub answers there. nil for a relay with no
// hub, or a roster with no door key.
func (m *Member) ClientAtHome(rl network.Relay, at string) *relay.NetworkClient {
	rl = m.current(rl)
	door := m.doorKey()
	if rl.Hub == nil || len(door) != network.DoorKeySize {
		return nil
	}
	c := clientFor(rl, m.keys().Device)
	c.Hub = &relay.HubWay{Addr: at, Door: slices.Clone(door), Pool: hubPool}
	return c
}

// hubClient is a client of the relay rl as key: over its hub, with the
// door key door, at more beside the roster's hosts, and over TCP too when
// it has that. A relay with no hub, or no door key known, is reached over
// TCP alone, as before hubs.
func hubClient(rl network.Relay, key ed25519.PrivateKey, door []byte, more []string, tcpFirst bool, won func(string)) *relay.NetworkClient {
	c := clientFor(rl, key)
	if rl.Hub == nil || len(door) != network.DoorKeySize {
		return c
	}
	var addrs []string
	for _, a := range append(more, rl.HubAddrs()...) {
		if !slices.Contains(addrs, a) {
			addrs = append(addrs, a)
		}
	}
	tcp := rl.TakesTCP()
	if len(addrs) == 0 && rl.HasTCP() {
		return c
	}
	way := &relay.HubWay{Door: slices.Clone(door), Pool: hubPool, TCP: tcp, TCPFirst: tcp && tcpFirst, Won: won, TCPAt: rl.HubTCPAt(),
		// A hub whose TCP was turned off keeps its real Address: TCP
		// there is a last try, for a kakel UDP doesn't take from where
		// it is to learn the roster that turned it on again.
		TCPLast: !tcp && !network.MadeUp(rl.Address)}
	if len(addrs) > 0 {
		way.Addr, way.Addrs = addrs[0], addrs[1:]
	}
	c.Hub = way
	return c
}
