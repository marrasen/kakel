//go:build !js

package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/marrasen/kakel/network"
)

// A new hub (review/network-from-nothing-plan.md, "A new hub, without
// the old one's keys"):
//
//   - A hub gathering (Gather) shows a certificate of its kakel's own
//     device key, and has two doors: GET roster, with the versions its
//     kakel holds, and POST swap, which hands it newer ones.
//   - A kakel that finds another certificate than the pinned one at its
//     hub's address asks who is there (AskHub), and nothing else.
//   - A hub that goes on running, and is to hand over or go, is given the
//     version that says so (POST move). It checks and keeps it as it does
//     any, and answers with its yes to that very version, again each time
//     it is asked: so there is no yes to a version it doesn't hold. From
//     then on it takes no change, and gives the new hub's kakel its
//     WireGuard key (GET move), until that says it runs (DELETE move).
//   - POST told hands an old hub that woke up the roster versions it
//     missed, so it stands down.
//   - A hub recovering (Gathering.Copy) shows a certificate of the recovery
//     code's key. It holds nothing, and gives nothing to anybody. It has one
//     door, POST copy, on which a kakel that is left hands it its copy of the
//     network, in parts.
const (
	netSwap = "swap"
	netMove = "move"
	netTold = "told"
	netCopy = "copy"
)

// RosterSwap is what POST swap and POST told take: roster versions, in
// order.
type RosterSwap struct {
	Rosters []network.SignedRoster `json:"rosters"`
}

// HubTold is the answer to them: Stood says the hub stands down, as the
// roster its kakel holds names it no more.
type HubTold struct {
	Stood bool `json:"stood,omitzero"`
}

// HubTook is what POST move, which takes a RosterPush, answers once the
// hub keeps the versions pushed: its yes to the last of them, nil when that
// one needs none from it.
type HubTook struct {
	Yes *network.HubYes `json:"yes,omitzero"`
}

// HubHanded is what GET move answers: the old hub's WireGuard private
// key, which phones know the hub by.
type HubHanded struct {
	WireGuard []byte `json:"wireguard,omitempty"`
}

// Gathering is a hub that starts on the roster its kakel holds, and has
// none of its own yet.
type Gathering struct {
	// Key is the kakel's device key: the hub shows a certificate of it.
	Key ed25519.PrivateKey
	// After are the roster versions the kakel holds after one.
	After func(after uint64) []network.SignedRoster
	// Roster is the newest the kakel holds: who may come in.
	Roster func() *network.Roster
	// Heard is told who came in, and Swap takes the versions a kakel
	// hands over, in order.
	Heard func(device string)
	Swap  func(ctx context.Context, device string, rosters []network.SignedRoster)
	// Copy, when set, is for a hub recovering the network, whose Key is the
	// recovery code's: it is given each part of a copy that whoever has key
	// hands over, and checks it. The rest above isn't used.
	Copy func(ctx context.Context, key ed25519.PublicKey, part HubCopy) (HubCopyTook, error)
}

// HubCopy is a part of a kakel's copy of the network. The first has roster
// versions alone, from the one the recovery code vouched for on: they say who
// the kakel is. More of those follow until Chain, and then the rest, some at a
// time.
type HubCopy struct {
	network.Copy
	// Chain says that Rosters ends with the newest version, and Earlier are
	// versions before the vouched one, the newest first.
	Chain   bool                   `json:"chain,omitzero"`
	Earlier []network.SignedRoster `json:"earlier,omitempty"`
	// Sum names the whole copy (network.Copy.Sum), and Last says that this is
	// the last part of it.
	Sum  []byte `json:"sum,omitempty"`
	Last bool   `json:"last,omitzero"`
	// Replaced is sent in place of a copy by a kakel that knows a newer
	// recovery code than the one whose key the hub shows. Rosters is then the
	// one version in which that code replaced itself.
	Replaced bool `json:"replaced,omitzero"`
}

// HubCopyTook is the answer: Have says the hub has that whole copy already.
type HubCopyTook struct {
	Have bool `json:"have,omitzero"`
}

// What a hub recovering takes at once. Anybody with the door key may send it a
// first part, and is let send more only once that showed that they are, or
// were, in the network.
const (
	// copyPart is how large a part of a copy is, about. Over a line of
	// 1 Mbit/s one takes ten seconds. copyParts is how many entries it has.
	copyPart  = 1 << 20
	copyParts = 1000
	// mostFirstCopy is how large the body of a first part may be, with one
	// roster version of the largest size, and mostCopyBody any other.
	mostFirstCopy = 3 << 19
	mostCopyBody  = 4 << 20
	// mostFirstCopies and mostCopying are how many of each are read at once.
	mostFirstCopies = 16
	mostCopying     = 8
	// mostKnown is how many keys are remembered as the network's.
	mostKnown = 256
	// firstCopyWithin is how long a first part has to come.
	firstCopyWithin = 10 * time.Second
)

// gathering is a Gathering under way.
type gathering struct {
	Gathering
	cert relayCert
	// copies are the parts of copies being read.
	copies copying
}

// copying are the parts of copies that a hub recovering reads now, the oldest
// first. known are the keys whose first part was taken.
type copying struct {
	mu    sync.Mutex
	reads []*copyRead
	known map[string]bool
}

// copyRead is one of them: whose it is, and what ends it.
type copyRead struct {
	key   string
	known bool
	cut   func()
}

// start gives the part that key sends a place, and reports how much it may
// hold, 0 for no place. One key has one: a new one ends the one before. Those
// nobody knows yet never keep others out, however slow they are: when all their
// places are taken, the oldest goes. The body has to come within a time.
func (c *copying) start(key string, ctl *http.ResponseController) (rd *copyRead, most int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rd = &copyRead{key: key, known: c.known[key], cut: func() { _ = ctl.SetReadDeadline(time.Unix(1, 0)) }}
	end := func(i int) {
		c.reads[i].cut()
		c.reads = slices.Delete(c.reads, i, i+1)
	}
	if i := slices.IndexFunc(c.reads, func(x *copyRead) bool { return x.key == key }); i >= 0 {
		end(i)
	}
	same := func(x *copyRead) bool { return x.known == rd.known }
	n := 0
	for _, x := range c.reads {
		if same(x) {
			n++
		}
	}
	most, within := int64(mostFirstCopy), firstCopyWithin
	if rd.known {
		if n >= mostCopying {
			return nil, 0
		}
		most, within = mostCopyBody, pushBodyWithin
	} else if n >= mostFirstCopies {
		end(slices.IndexFunc(c.reads, same))
	}
	_ = ctl.SetReadDeadline(time.Now().Add(within))
	c.reads = append(c.reads, rd)
	return rd, most
}

// read gives the place of rd back, as its body is here, or won't come.
func (c *copying) read(rd *copyRead) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if i := slices.Index(c.reads, rd); i >= 0 {
		c.reads = slices.Delete(c.reads, i, i+1)
	}
}

// took notes that key is, or was, one of the network's.
func (c *copying) took(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.known == nil {
		c.known = map[string]bool{}
	}
	for k := range c.known {
		if len(c.known) < mostKnown {
			break
		}
		// It is told again with its next part of roster versions, and those that
		// HandCopy makes fit a stranger's place too.
		delete(c.known, k)
	}
	c.known[key] = true
}

// HubHooks are what a hub tells the kakel that runs it. Each may be nil.
type HubHooks struct {
	// Told is handed roster versions by a kakel, for the hub's own kakel
	// to check and take as any other: it reports whether the hub stands
	// down after.
	Told func(ctx context.Context, rosters []network.SignedRoster) (stood bool)
	// Asked is told that a kakel takes the hub's place, or takes it off the
	// network, as the hub has kept that.
	Asked func(device string)
	// Moved is called once the new hub runs: this one has nothing left to
	// hand over.
	Moved func()
}

// SetHubHooks sets what the hub tells its kakel. Call it before serving.
func (s *NetworkServer) SetHubHooks(h HubHooks) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hooks = h
}

// Gather has the hub, which belongs to no network yet, gather: until
// Found gives it its network, it only swaps roster versions with the
// laptops, desktops and servers g's roster names. Call it before
// StartHub.
func (s *NetworkServer) Gather(g Gathering) error {
	if s.Owned() {
		return errors.New("the hub belongs to a network already")
	}
	cert, err := keyCert(g.Key)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(cert.Certificate[0])
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gather = &gathering{Gathering: g, cert: newRelayCert(cert, sum[:])}
	return nil
}

// serveGather answers while the hub gathers.
func (s *NetworkServer) serveGather(w http.ResponseWriter, r *http.Request, g *gathering, c caller) {
	if g.Copy != nil {
		s.serveCopy(w, r, g, c)
		return
	}
	device := c.device.ID
	switch {
	case r.URL.Path == "/"+netRoster && r.Method == http.MethodGet:
		after, _ := strconv.ParseUint(r.URL.Query().Get("after"), 10, 64)
		out := RosterPull{Rosters: g.After(after)}
		if g.Heard != nil {
			g.Heard(device)
		}
		answerJSON(w, http.StatusOK, out)
	case r.URL.Path == "/"+netSwap && r.Method == http.MethodPost:
		var p RosterSwap
		if !readBody(w, r, mostRosterPush, &p) {
			return
		}
		g.Swap(r.Context(), device, p.Rosters)
		answerJSON(w, http.StatusOK, HubTold{})
	default:
		http.Error(w, "this hub is starting anew, and only swaps rosters yet", http.StatusServiceUnavailable)
	}
}

// serveCopy takes a part of a copy of the network, while the hub recovers.
func (s *NetworkServer) serveCopy(w http.ResponseWriter, r *http.Request, g *gathering, c caller) {
	if r.URL.Path != "/"+netCopy || r.Method != http.MethodPost {
		http.Error(w, "this hub is being recovered, and only takes copies of the network yet", http.StatusServiceUnavailable)
		return
	}
	rd, most := g.copies.start(string(c.key), http.NewResponseController(w))
	if rd == nil {
		http.Error(w, "this hub takes other copies now; try again in a moment", http.StatusServiceUnavailable)
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, most))
	g.copies.read(rd)
	if err != nil {
		http.Error(w, "the part is too large, or was cut short", http.StatusRequestEntityTooLarge)
		return
	}
	var p HubCopy
	if err := network.UnmarshalCopy(b, &p, copyParts); err != nil {
		http.Error(w, "that is no part of a copy: "+err.Error(), http.StatusBadRequest)
		return
	}
	took, err := g.Copy(r.Context(), c.key, p)
	if err != nil {
		// Who isn't one of the network's learns no more than that.
		answerJSON(w, http.StatusForbidden, NetRefused{Why: err.Error()})
		return
	}
	if len(p.Rosters) > 0 && !p.Replaced {
		g.copies.took(string(c.key))
	}
	answerJSON(w, http.StatusOK, took)
}

// Found gives the hub its network: held, the versions its own kakel
// holds, with the recovery code's vouch when it has one. One founded
// already takes what it lacks of them. After it the hub shows its own
// certificate, which the newest of held has to pin, and serves.
func (s *NetworkServer) Found(held []network.SignedRoster, vouch *network.RecoveryVouch, kakel ed25519.PublicKey) error {
	chain, err := openChain(held)
	if err != nil {
		return err
	}
	defer s.syncPhones("")
	s.mu.Lock()
	defer s.mu.Unlock()
	newest := chain[len(chain)-1]
	if newest.RelayByPin(s.cur.pin) == nil {
		return errors.New("the roster doesn't name this hub")
	}
	if len(s.rosters.signed) == 0 {
		_, sum, err := newClaim()
		if err != nil {
			return err
		}
		// The hub's own kakel needs no token.
		was := s.heldClaim
		s.heldClaim = sum
		if status, why := s.foundLocked(caller{key: kakel}, RosterPush{Rosters: held, Vouch: vouch}); status != http.StatusOK {
			s.heldClaim = was
			return errors.New(why)
		}
	} else {
		k := -1
		for i, o := range s.rosters.signed {
			if j := slices.IndexFunc(held, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, o.Data) }); j >= 0 {
				k, held = i, held[j:]
			}
		}
		if k < 0 {
			return errors.New("the hub holds another network's roster")
		}
		if len(held) > 1 {
			p := RosterPush{Base: s.rosters.opened[k].Version, Rosters: held[1:], Vouch: vouch}
			if status, why := s.pushRostersLocked(caller{key: kakel}, p); status != http.StatusOK {
				return errors.New(why)
			}
		}
	}
	if g := s.gather; g != nil {
		s.gather = nil
		// Those who came while it gathered come again, and find the hub's
		// own certificate.
		for lc := range s.live {
			if lc.conn != nil && lc.name == g.cert.name {
				_ = lc.conn.Close()
			}
		}
		if s.wg != nil && s.wg.hub != nil {
			for _, hc := range s.wg.hub.all() {
				go func() { _ = hc.c.CloseWithError(hubBye, "the hub is ready") }()
			}
		}
	}
	return nil
}

// foundLocked takes the first chain with no claim asked for.
func (s *NetworkServer) foundLocked(c caller, p RosterPush) (int, string) {
	s.founding = true
	defer func() { s.founding = false }()
	return s.pushRostersLocked(c, p)
}

// keepsOutLocked is why the hub or relay doesn't take next, which is sr
// opened and follows cur, and "" when it does: a copied admin key alone
// changes no hub, this one or another (network.Keeps).
//
// Given the version at the move door (saying), the hub's taking it is its
// yes, which is put beside sr. It says that to being taken off, as in a
// planned move, whoever of the laptops and desktops asks. To a version that
// keeps it, it says yes when its own kakel asks, as one whose keys are
// replaced, and to any other when what that says of it is true
// (untrueLocked). It says that to a plain push too, as an older kakel knows
// no other door for a change of how a relay is reached.
func (s *NetworkServer) keepsOutLocked(cur, next *network.Roster, sr *network.SignedRoster) string {
	if !network.Consented(cur, next, sr.Yes) {
		sr.Yes = nil
	}
	byCode := cur.IsRecoveryKey(sr.Signer)
	mine := s.ownedPinLocked(cur)
	asked := sr.Yes == nil && mine != nil &&
		slices.ContainsFunc(network.DroppedHubs(cur, next), func(rl network.Relay) bool { return bytes.Equal(rl.Pin, mine.Pin) })
	now := (*network.Relay)(nil)
	if mine != nil {
		now = next.RelayByPin(mine.Pin)
	}
	switch {
	case asked && (s.saying != nil || now != nil && !byCode):
		why := ""
		if now != nil && !(s.saying != nil && mine.Hub != nil && mine.Hub.Device != "" && s.saying.device.ID == mine.Hub.Device) {
			why = s.untrueLocked(next, mine, now)
		}
		if why == "" {
			yes, err := s.yesLocked(cur, next, mine.Pin)
			if err != nil {
				return "this hub can't say yes to that: " + err.Error()
			}
			sr.Yes = yes
		} else if !byCode {
			return why
		}
	case asked && !byCode:
		return "that roster takes this hub off the network, and neither this hub nor the recovery code said yes"
	case !byCode && mine != nil && mine.Hub == nil && now != nil && now.Hub != nil:
		// A plain relay that is to run a hub: small, and still its own to say.
		if why := s.untrueLocked(next, mine, now); why != "" {
			return why
		}
	}
	switch err := network.Keeps(cur, next, *sr); {
	case errors.Is(err, network.ErrHubUnasked):
		return "that roster changes another hub of the network, or takes it off, and neither that hub nor the recovery code said yes. " +
			"If that hub is gone for good, do this with the recovery sheet"
	case err != nil:
		return err.Error()
	}
	return ""
}

// untrueLocked is what is wrong with now, what next says of this hub in
// place of mine, and "" when all of it is true: it runs on the port and with
// the key for phones named, and keeps every name it had. One thing said
// wrong before, and left as it was, is no reason to refuse the rest. A name
// more does no harm, as each is tried, and the certificate decides; taking
// one off might cut off who uses it.
func (s *NetworkServer) untrueLocked(next *network.Roster, mine, now *network.Relay) string {
	if s.wg == nil || s.wg.hub == nil {
		return "that roster changes what is said of this relay as a hub, and it runs none"
	}
	port := int(s.wg.bound.Port())
	was := network.Hub{Port: port}
	if mine.Hub != nil {
		was = *mine.Hub
	}
	same := *mine
	same.WireGuard = now.WireGuard
	if now.Hub != nil {
		h := was
		h.Port, h.Hosts, h.TCP = now.Hub.Port, now.Hub.Hosts, now.Hub.TCP
		same.Hub = &h
	}
	left := false
	if was.Device != "" {
		_, in := next.Device(was.Device)
		left = !in
	}
	if now.Hub == nil || left || network.RelayChange(same, *now) != network.HubSame {
		return "that roster says this hub is another computer's, or no hub, or goes by another name in the roster, and the recovery code didn't sign it"
	}
	if now.Hub.Port != was.Port && now.Hub.Port != port {
		return fmt.Sprintf("that roster says this hub is on UDP port %d, and it runs on %d", now.Hub.Port, port)
	}
	for _, h := range was.Hosts {
		if !slices.Contains(now.Hub.Hosts, h) {
			return fmt.Sprintf("that roster takes the name %s off this hub: only the computer that runs it does that", h)
		}
	}
	old, wg := mine.WireGuard, now.WireGuard
	switch {
	case wg == nil && old == nil:
	case wg == nil:
		return "that roster takes the key for phones off this hub, and phones use it"
	case old == nil || !bytes.Equal(wg.Key, old.Key) || wg.Port != old.Port:
		if !bytes.Equal(wg.Key, s.wg.pub[:]) || wg.Port != port {
			return "that roster names another key or port for phones than this hub has"
		}
	}
	return ""
}

// yesLocked is the hub's yes to next, with its certificate that cur pins.
func (s *NetworkServer) yesLocked(cur, next *network.Roster, pin []byte) (*network.HubYes, error) {
	certs := []relayCert{s.cur}
	if s.old != nil {
		certs = append(certs, s.old.relayCert)
	}
	if s.next != nil {
		certs = append(certs, *s.next)
	}
	for _, c := range certs {
		if key, ok := c.cert.PrivateKey.(ed25519.PrivateKey); ok && bytes.Equal(c.pin, pin) {
			return network.SayYes(cur, next, c.cert.Certificate[0], key)
		}
	}
	return nil, errors.New("its certificate can't sign")
}

// ownedPinLocked is the relay of r that names this one, by one of its
// certificates.
func (s *NetworkServer) ownedPinLocked(r *network.Roster) *network.Relay {
	if rl := r.RelayByPin(s.cur.pin); rl != nil {
		return rl
	}
	if s.next != nil {
		if rl := r.RelayByPin(s.next.pin); rl != nil {
			return rl
		}
	}
	if s.old != nil {
		return r.RelayByPin(s.old.pin)
	}
	return nil
}

// replacedLocked reports whether the newest roster the hub holds names
// others and not it: it takes no change any more.
func (s *NetworkServer) replacedLocked() bool {
	newest := s.rosters.newest()
	if newest == nil || s.ownedPinLocked(newest) != nil {
		return false
	}
	return slices.ContainsFunc(s.rosters.opened, func(r *network.Roster) bool { return s.ownedPinLocked(r) != nil })
}

// movedLocked are the relays the hub gave its place to, as it said yes to
// the version that names them: what it holds is for the new hub to read,
// and it waits for that one to say it did. Nil while it is the hub, and for
// one replaced any other way, as with the recovery sheet: that new hub
// never comes to read, so there is nothing to wait for.
func (s *NetworkServer) movedLocked() []network.Relay {
	if !s.replacedLocked() {
		return nil
	}
	for i := len(s.rosters.opened) - 2; i >= 0; i-- {
		was := s.rosters.opened[i]
		if s.ownedPinLocked(was) == nil {
			continue
		}
		next := s.rosters.opened[i+1]
		if !network.Consented(was, next, s.rosters.signed[i+1].Yes) {
			return nil
		}
		return network.NewHubs(was, next)
	}
	return nil
}

// HandedOver reports whether the hub gave its place to another, and only
// waits for that one to have read what it holds.
func (s *NetworkServer) HandedOver() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.movedLocked() != nil
}

// movedWords is why a hub that moved takes no change.
const movedWords = "the hub moved to another computer: this one takes no changes any more"

// serveMove is the old hub's part in a move. Only a laptop or desktop of
// the network opens it, and the WireGuard key goes only to the kakel the
// roster names as the new hub's.
func (s *NetworkServer) serveMove(w http.ResponseWriter, r *http.Request, c caller) {
	if !c.isAdmin() {
		http.Error(w, "only a laptop or desktop moves the hub to itself", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodPost {
		var p RosterPush
		if !readBody(w, r, mostRosterPush, &p) {
			return
		}
		s.mu.Lock()
		got, drops, status, why := s.moveLocked(c, p)
		hook, newest := s.hooks.Asked, uint64(0)
		if n := s.rosters.newest(); n != nil {
			newest = n.Version
		}
		s.mu.Unlock()
		if why != "" {
			answerJSON(w, status, NetRefused{Why: why, Newest: newest})
			return
		}
		s.syncPhones("")
		if drops {
			s.logf("network relay: %s takes this hub's place, or takes it off the network, and the hub said yes", c.device.ID)
			if hook != nil {
				hook(c.device.ID)
			}
		}
		answerJSON(w, http.StatusOK, got)
		return
	}
	s.mu.Lock()
	fits := slices.ContainsFunc(s.movedLocked(), func(rl network.Relay) bool {
		return rl.Hub != nil && rl.Hub.Device == c.device.ID
	})
	hook := s.hooks.Moved
	s.mu.Unlock()
	if !fits {
		answerJSON(w, http.StatusForbidden, NetRefused{Why: "the hub didn't move to this kakel"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		var out HubHanded
		if s.wireGuard() != nil {
			priv, _, err := wireGuardKey(filepath.Join(s.dir, WireGuardKeyFile), s.logf)
			if err != nil {
				s.logf("network relay: hand the WireGuard key over: %v", err)
				answerJSON(w, http.StatusInternalServerError, NetRefused{Why: "the old hub couldn't read its WireGuard key"})
				return
			}
			out.WireGuard = priv[:]
		}
		answerJSON(w, http.StatusOK, out)
	case http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
		s.logf("network relay: the new hub runs: this one is done")
		if hook != nil {
			// The answer goes out first.
			time.AfterFunc(movedAfter, hook)
		}
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		http.Error(w, "move takes GET, POST and DELETE", http.StatusMethodNotAllowed)
	}
}

// movedAfter is how long the answer to the new hub has to go out before
// the old one stops.
const movedAfter = 500 * time.Millisecond

// moveLocked takes the versions p pushes, and then says the hub's yes to the
// last of them, or why not. Asked again for a version it keeps, it says the
// same yes. drops says that the hub is off the network by it.
func (s *NetworkServer) moveLocked(c caller, p RosterPush) (got HubTook, drops bool, status int, why string) {
	if len(p.Rosters) == 0 || s.rosters.newest() == nil {
		return got, false, http.StatusBadRequest, "nothing to say yes to"
	}
	last := p.Rosters[len(p.Rosters)-1].Data
	kept := func() int {
		return slices.IndexFunc(s.rosters.signed, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, last) })
	}
	if kept() < 0 {
		if s.ownedPinLocked(s.rosters.newest()) == nil {
			return got, false, http.StatusForbidden, movedWords
		}
		s.saying = &c
		status, why = s.pushRostersLocked(c, p)
		s.saying = nil
		if status != http.StatusOK {
			return got, false, status, why
		}
	}
	i := kept()
	if i < 0 {
		return got, false, http.StatusConflict, "the hub holds another version by now"
	}
	got.Yes = s.rosters.signed[i].Yes
	return got, got.Yes != nil && s.ownedPinLocked(s.rosters.opened[i]) == nil, http.StatusOK, ""
}

// serveTold takes the roster versions a kakel hands an old hub. They
// count only as any: the hub's own kakel checks them, and a relay with no
// kakel keeps them as it keeps a push.
func (s *NetworkServer) serveTold(w http.ResponseWriter, r *http.Request, c caller) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "told takes POST", http.StatusMethodNotAllowed)
		return
	}
	var p RosterSwap
	if !readBody(w, r, mostRosterPush, &p) {
		return
	}
	s.mu.Lock()
	hook := s.hooks.Told
	s.mu.Unlock()
	if hook != nil {
		answerJSON(w, http.StatusOK, HubTold{Stood: hook(r.Context(), p.Rosters)})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if base, rest := s.lacksLocked(p.Rosters); len(rest) > 0 {
		if status, why := s.pushRostersLocked(c, RosterPush{Base: base, Rosters: rest}); status != http.StatusOK {
			answerJSON(w, status, NetRefused{Why: why, Newest: s.rosters.newest().Version})
			return
		}
	}
	answerJSON(w, http.StatusOK, HubTold{Stood: s.ownedPinLocked(s.rosters.newest()) == nil})
}

// lacksLocked are the versions of given after the newest the relay holds
// too, and that one.
func (s *NetworkServer) lacksLocked(given []network.SignedRoster) (uint64, []network.SignedRoster) {
	for i, o := range slices.Backward(s.rosters.signed) {
		if j := slices.IndexFunc(given, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, o.Data) }); j >= 0 {
			return s.rosters.opened[i].Version, given[j+1:]
		}
	}
	return 0, nil
}

// KeepWireGuardKey writes the WireGuard private key an old hub handed
// over into dir, for the new hub to start with: phones go on with the
// codes they have.
func KeepWireGuardKey(dir string, key []byte) error {
	if len(key) != 32 {
		return errors.New("that is no WireGuard key")
	}
	return writeWhole(filepath.Join(dir, WireGuardKeyFile), []byte(base64.StdEncoding.EncodeToString(key)+"\n"))
}

// KeepDoorKey writes the network's door key into dir, for a new hub to
// start with: a kakel that was away knocks with it.
func KeepDoorKey(dir string, key []byte) error {
	if _, err := newHubDoor(key); err != nil {
		return err
	}
	return writeWhole(filepath.Join(dir, DoorKeyFile), []byte(base64.StdEncoding.EncodeToString(key)+"\n"))
}

// MoveHub gives the hub the version p pushes, which takes it off, and
// returns its yes to it, nil when that needs none: the hub keeps the version
// then. It may be called again for the same one, as when the answer was
// lost.
func (c *NetworkClient) MoveHub(ctx context.Context, p RosterPush) (*network.HubYes, error) {
	var out HubTook
	if _, err := c.do(ctx, http.MethodPost, netMove, p, &out); err != nil {
		return nil, err
	}
	return out.Yes, nil
}

// HandedHub is what the old hub hands the kakel it moved to.
func (c *NetworkClient) HandedHub(ctx context.Context) (HubHanded, error) {
	var out HubHanded
	_, err := c.do(ctx, http.MethodGet, netMove, nil, &out)
	return out, err
}

// HubMoved tells the old hub that the new one runs.
func (c *NetworkClient) HubMoved(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodDelete, netMove, nil, nil)
	return err
}

// TellHub hands an old hub the roster versions it missed, and reports
// whether it stands down.
func (c *NetworkClient) TellHub(ctx context.Context, rosters []network.SignedRoster) (bool, error) {
	var out HubTold
	_, err := c.do(ctx, http.MethodPost, netTold, RosterSwap{Rosters: rosters}, &out)
	return out.Stood, err
}

// SwapRosters hands a hub that gathers roster versions.
func (c *NetworkClient) SwapRosters(ctx context.Context, rosters []network.SignedRoster) error {
	_, err := c.do(ctx, http.MethodPost, netSwap, RosterSwap{Rosters: rosters}, nil)
	return err
}

// CopyInParts is whole as HandCopy sends it. Its vouch is for one of its
// versions.
func CopyInParts(whole network.Copy) []HubCopy {
	out := []HubCopy{{}}
	size, n := 0, 0
	// room makes room for one entry more, of so many bytes.
	room := func(bytes int) *HubCopy {
		if n > 0 && (n >= copyParts/2 || size+bytes > copyPart) {
			out, size, n = append(out, HubCopy{}), 0, 0
		}
		size, n = size+bytes, n+1
		return &out[len(out)-1]
	}
	next := func() {
		if n > 0 {
			out, size, n = append(out, HubCopy{}), 0, 0
		}
	}
	at := max(0, slices.IndexFunc(whole.Rosters, func(sr network.SignedRoster) bool {
		v, err := sr.Version()
		return err == nil && v == whole.Vouch.Version
	}))
	for _, sr := range whole.Rosters[at:] {
		p := room(len(sr.Data) + len(sr.Signer) + len(sr.Sig))
		p.Rosters = append(p.Rosters, sr)
	}
	out[0].Vouch, out[len(out)-1].Chain = whole.Vouch, true
	next()
	for _, sr := range slices.Backward(whole.Rosters[:at]) {
		p := room(len(sr.Data) + len(sr.Signer) + len(sr.Sig))
		p.Earlier = append(p.Earlier, sr)
	}
	next()
	for _, e := range slices.Sorted(maps.Keys(whole.Keys)) {
		p := room(len(whole.Keys[e]))
		if p.Keys == nil {
			p.Keys = map[uint64][]byte{}
		}
		p.Keys[e] = whole.Keys[e]
	}
	for _, v := range slices.Sorted(maps.Keys(whole.Heard)) {
		p := room(32)
		if p.Heard == nil {
			p.Heard = map[uint64]int64{}
		}
		p.Heard[v] = whole.Heard[v]
	}
	for _, sh := range whole.Heads {
		p := room(len(sh.Data) + len(sh.Sig))
		p.Heads = append(p.Heads, sh)
	}
	for _, sl := range whole.Records {
		p := room(len(sl.Box))
		p.Records = append(p.Records, sl)
	}
	if n == 0 && len(out) > 1 {
		out = out[:len(out)-1]
	}
	sum := whole.Sum()
	for i := range out {
		out[i].Sum = sum
	}
	out[len(out)-1].Last = true
	return out
}

// HandCopy hands a hub that recovers the network this kakel's whole copy of
// it. One that it has already is not sent again.
func (c *NetworkClient) HandCopy(ctx context.Context, whole network.Copy) error {
	for _, part := range CopyInParts(whole) {
		var took HubCopyTook
		if _, err := c.do(ctx, http.MethodPost, netCopy, part, &took); err != nil {
			return err
		}
		if took.Have {
			return nil
		}
	}
	return nil
}

// SayReplaced tells a hub that recovers the network with an old recovery
// sheet that there is a newer one: by is the version that the old one signed to
// replace itself.
func (c *NetworkClient) SayReplaced(ctx context.Context, by network.SignedRoster) error {
	_, err := c.do(ctx, http.MethodPost, netCopy, HubCopy{Copy: network.Copy{Rosters: []network.SignedRoster{by}}, Replaced: true}, nil)
	return err
}

// HubShown is a certificate a hub with the network's door key showed at
// At, host:port: its pin, and its key.
type HubShown struct {
	At  string
	Pin []byte
	Key ed25519.PublicKey
}

// errShown ends a handshake once the certificate was seen.
var errShown = errors.New("seen")

// peekWithin is how long PeekHubs waits for each address.
const peekWithin = 5 * time.Second

// PeekHubs sees which certificates the hubs at each of ats show to the
// door key door, one for each address that answers with one. The caller's
// key is not shown: the handshake ends at the certificate. A certificate
// means nothing until a roster names it, or its key. Each hub comes as it
// answers, as a dead address next to it takes all of peekWithin, and the
// channel closes after the last. The caller reads them all, or ends ctx.
func PeekHubs(ctx context.Context, ats []string, doorKey []byte) <-chan HubShown {
	return peekHubs(ctx, ats, doorKey, false)
}

// PeekEveryHub is PeekHubs that tells of a certificate at each address that
// shows it: a copy of a hub, as one restored from a disk, shows the same.
func PeekEveryHub(ctx context.Context, ats []string, doorKey []byte) <-chan HubShown {
	return peekHubs(ctx, ats, doorKey, true)
}

func peekHubs(ctx context.Context, ats []string, doorKey []byte, every bool) <-chan HubShown {
	out := make(chan HubShown)
	door, err := newHubDoor(doorKey)
	if err != nil {
		close(out)
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, peekWithin)
	var mu sync.Mutex
	var pins [][]byte
	peek := func(a *net.UDPAddr) {
		got, ok := peekHub(ctx, a, door)
		if !ok {
			return
		}
		mu.Lock()
		again := slices.ContainsFunc(pins, func(p []byte) bool { return bytes.Equal(p, got.Pin) })
		pins = append(pins, got.Pin)
		mu.Unlock()
		if again && !every {
			return
		}
		select {
		case out <- got:
		case <-ctx.Done():
		}
	}
	var wg sync.WaitGroup
	for _, at := range ats {
		wg.Go(func() {
			addrs, err := hubAddrs(ctx, at)
			if err != nil {
				return
			}
			var each sync.WaitGroup
			for _, a := range addrs {
				each.Go(func() { peek(a) })
			}
			each.Wait()
		})
	}
	go func() {
		wg.Wait()
		cancel()
		close(out)
	}()
	return out
}

func peekHub(ctx context.Context, at *net.UDPAddr, door *hubDoor) (HubShown, bool) {
	seen := make(chan *x509.Certificate, 1)
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS13,
		NextProtos: []string{hubProto},
		// Nothing is trusted here: the certificate is only looked at.
		InsecureSkipVerify: true, //nolint:gosec // looked at, and the handshake ends
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) > 0 {
				select {
				case seen <- cs.PeerCertificates[0]:
				default:
				}
			}
			return errShown
		},
	}
	c, _, err := dialHubAs(ctx, at, door, cfg, laneTyping)
	if err == nil {
		_ = c.CloseWithError(hubBye, "")
	}
	select {
	case crt := <-seen:
		key, ok := crt.PublicKey.(ed25519.PublicKey)
		sum := sha256.Sum256(crt.Raw)
		return HubShown{At: at.String(), Pin: sum[:], Key: key}, ok
	default:
		return HubShown{}, false
	}
}

// Client is a client of the hub shown, as key: what it answers is checked
// by the caller, as nothing vouches for the hub yet.
func (h HubShown) Client(key ed25519.PrivateKey, door []byte) *NetworkClient {
	return &NetworkClient{Addr: network.HubAddress(), Pin: bytes.Clone(h.Pin), Key: key,
		Hub: &HubWay{Addr: h.At, Door: bytes.Clone(door)}}
}

// String names it for a log.
func (h HubShown) String() string { return fmt.Sprintf("%s (%s)", h.At, Fingerprint(h.Pin)) }
