package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"net"
	"slices"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// A network has one relay or more, in order: home first, then picard,
// say. Every kakel keeps its control socket on each, and sends each
// every change; one that was away is caught up when it answers again.
// Only an admin kakel adds or removes a relay, by a roster version it
// signs, so a relay can never add itself, and each relay's pin comes
// only from the signed roster.

// spread gives every relay in the roster but the one at done the
// roster, the keys and the records this kakel holds, each given
// answerWithin: a change made through one relay reaches the others now,
// rather than at the next kakel's sync with them. One that doesn't
// answer is caught up by the next sync with it. With others that wait for
// the turn let in between, unless it runs in the middle of other work
// (alone): then a relay that keeps them waiting is left to that sync.
func (m *Member) spread(ctx context.Context, done string, alone bool) {
	rls, err := m.Relays()
	if err != nil {
		return
	}
	for _, rl := range rls {
		if rl.Address == done {
			continue
		}
		c := m.clientAs(rl, m.Keys.Device)
		_ = part(ctx, answerWithin, !alone, rl.Address, func(ctx context.Context) error {
			_, _, err := m.Sync(ctx, c, 0)
			if err == nil {
				_, err = m.mendKeysOn(ctx, c)
			}
			return err
		})
		c.Close()
	}
}

// AddRelay adds the relay rl after the relays the roster lists, signed
// with admin, this kakel's admin key, and gives it the roster, the keys
// and the records. claim is the token a relay that belongs to no network
// printed: it takes its first network with it.
//
// The new relay is reached first, before anything is signed: a wrong
// address or fingerprint changes nothing. Asked again for a relay the
// roster lists already, with the same fingerprint, it only gives it
// what it lacks, so a claim token typed wrong is typed again.
func (m *Member) AddRelay(ctx context.Context, rl network.Relay, claim string, admin ed25519.PrivateKey) error {
	if m.Info.Role != network.RoleAdmin {
		return ErrNotAdmin
	}
	r, err := m.Roster()
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(r.Relays, func(x network.Relay) bool { return x.Address == rl.Address }); i >= 0 &&
		!bytes.Equal(r.Relays[i].Pin, rl.Pin) {
		return fmt.Errorf("the roster lists the relay at %s already, with the fingerprint %s. Remove it first to add it with another",
			rl.Where(), relay.Fingerprint(r.Relays[i].Pin))
	}
	nc := m.clientAs(rl, m.Keys.Device)
	defer nc.Close()
	theirs, err := nc.Rosters(ctx, 0)
	if err != nil {
		return relayWords(err, rl)
	}
	if len(theirs.Rosters) > 0 {
		// It holds a roster: this network's, as when it was added before,
		// or another's, which it keeps.
		held, err := m.Store.Rosters(0)
		if err != nil {
			return err
		}
		if partedAt(held, theirs.Rosters) < 0 {
			return fmt.Errorf("the relay at %s belongs to another network already", rl.Where())
		}
	}
	if !slices.ContainsFunc(r.Relays, func(x network.Relay) bool { return x.Address == rl.Address }) {
		if err := m.changeRelays(ctx, admin, nil, func(next *network.Roster) bool {
			if slices.ContainsFunc(next.Relays, func(x network.Relay) bool { return x.Address == rl.Address }) {
				return false
			}
			next.Relays = append(next.Relays, network.Relay{Address: rl.Address, Pin: slices.Clone(rl.Pin)})
			return true
		}); err != nil {
			return err
		}
	}
	if len(theirs.Rosters) == 0 {
		held, err := m.Store.Rosters(0)
		if err != nil {
			return err
		}
		push := relay.RosterPush{Rosters: held, Claim: claim}
		if v, ok, err := m.Store.Vouch(); err == nil && ok {
			push.Vouch = &v
		}
		if _, err := nc.PushRosters(ctx, push); err != nil && !holds(ctx, nc, held[len(held)-1]) {
			return fmt.Errorf("the roster lists the relay at %s now, but it didn't take the network: %w. "+
				"Check the claim token it printed, and add it again", rl.Where(), relayWords(err, rl))
		}
	}
	// The rest it lacks: the newest roster, the keys and the records.
	if _, _, err := m.Sync(ctx, nc, 0); err != nil {
		return fmt.Errorf("the relay at %s holds the network, but didn't take all of it yet; it is given the rest on the next sync: %w", rl.Where(), err)
	}
	if _, err := m.MendKeysOn(ctx, nc); err != nil {
		return fmt.Errorf("the relay at %s holds the network, but not its keys yet; they go on the next sync: %w", rl.Where(), err)
	}
	return nil
}

// RemoveRelay takes the relay at addr off the roster, signed with admin,
// this kakel's admin key. The last relay stays: without one, the kakels
// can't reach each other away from home.
//
// What it carried for phones goes with it, in the same version: its
// WireGuard key leaves every address, and then the relays that carry new
// ones. Added back, it carries nothing until it is ticked again.
func (m *Member) RemoveRelay(ctx context.Context, addr string, admin ed25519.PrivateKey) error {
	if m.Info.Role != network.RoleAdmin {
		return ErrNotAdmin
	}
	r, err := m.Roster()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(r.Relays, func(x network.Relay) bool { return x.Address == addr }) {
		return nil
	}
	if len(r.Relays) == 1 {
		return errors.New("this is the network's only relay: add another before removing it")
	}
	// The relays that stay take the change first; when none of them
	// answers, the relay going takes it, and hands it to the kakels on it.
	through := slices.DeleteFunc(slices.Clone(r.Relays), func(x network.Relay) bool { return x.Address == addr })
	through = append(through, r.Relays[slices.IndexFunc(r.Relays, func(x network.Relay) bool { return x.Address == addr })])
	var key []byte
	gone := false
	if err := m.changeRelays(ctx, admin, through, func(next *network.Roster) bool {
		key, gone = nil, false
		was := len(next.Relays)
		for _, x := range next.Relays {
			if x.Address == addr && x.WireGuard != nil {
				key = x.WireGuard.Key
			}
		}
		next.Relays = slices.DeleteFunc(next.Relays, func(x network.Relay) bool { return x.Address == addr })
		// Never the last: another admin may have removed the others.
		if gone = len(next.Relays) != was && len(next.Relays) > 0; gone {
			next.PhoneAddrs = PhoneAddrsWithout(next.PhoneAddrs, key)
		}
		return gone
	}); err != nil || !gone {
		return err
	}
	if err := m.phoneRelayGone(key, addr); err != nil {
		// The relay is gone all the same, and its key is taken out as it
		// is added back.
		log.Printf("network: take the relay at %s off those that carry new phone addresses: %v", network.Relay{Address: addr}.Where(), err)
	}
	return nil
}

// changeRelays signs the roster version after the newest with edit made
// to its relays, and pushes it to the first relay that answers among
// through (every relay in the roster when nil). When another admin
// pushed a version first, it signs again on top of that one, a few
// times. edit reports whether it changed anything; nothing is pushed
// when it did not. The other relays are given the version too.
func (m *Member) changeRelays(ctx context.Context, admin ed25519.PrivateKey, through []network.Relay, edit func(next *network.Roster) bool) error {
	_, err := m.changeRoster(ctx, admin, through, func(next *network.Roster) (bool, error) { return edit(next), nil })
	return err
}

// unsureError is an error after which the change it came of may be in the
// network all the same.
type unsureError struct{ error }

func (e unsureError) Unwrap() error { return e.error }

// MayStand reports whether the change that failed with err may be in the
// network all the same: a relay was sent it, and said neither yes nor no,
// or took it and this kakel couldn't keep it. Any other error came before
// a relay was sent anything, or is its no: nothing changed.
func MayStand(err error) bool {
	var u unsureError
	return errors.As(err, &u) || errors.Is(err, ErrUnsure)
}

// changeRoster is changeRelays for any edit, which may refuse with an
// error on the newest roster: then nothing is signed, and changeRoster
// returns that error. It returns the roster version it signed, nil when
// edit changed nothing.
func (m *Member) changeRoster(ctx context.Context, admin ed25519.PrivateKey, through []network.Relay,
	edit func(next *network.Roster) (bool, error)) (*network.Roster, error) {
	return m.changeRosterSaying(ctx, admin, through, edit, nil)
}

// changeRosterSaying is changeRoster, with each version that is signed told to
// signed, unless that is nil, before any relay is given it. An error of signed's is
// the end of it, with nothing changed.
func (m *Member) changeRosterSaying(ctx context.Context, admin ed25519.PrivateKey, through []network.Relay,
	edit func(next *network.Roster) (bool, error), signed func(after *network.Roster) error) (*network.Roster, error) {
	if len(through) == 0 {
		var err error
		if through, err = m.Relays(); err != nil {
			return nil, err
		}
	}
	c, err := m.answeringOf(ctx, through)
	if err != nil {
		return nil, err
	}
	defer func() { c.Close() }()
	var stands *network.Roster
	for try := 1; ; try++ {
		if try > 1 {
			// What the relay said it holds instead.
			each, cancel := context.WithTimeout(ctx, answerWithin)
			_, err := m.pullWith(each, c)
			cancel()
			if err != nil {
				return nil, err
			}
		}
		r, err := m.Roster()
		if err != nil {
			return nil, err
		}
		if !r.IsAdminKey(admin.Public().(ed25519.PublicKey)) {
			return nil, errors.New("the admin key in your secrets is not one the roster names")
		}
		next := r.Next()
		if changed, err := edit(&next); err != nil || !changed {
			return nil, err
		}
		sr, after, err := network.Sign(next, admin)
		if err != nil {
			return nil, err
		}
		if signed != nil {
			if err := signed(after); err != nil {
				return nil, err
			}
		}
		if gone := network.DroppedHubs(r, after); len(gone) == 1 {
			// The hub it takes off says yes first, if it is alive, so that
			// no kakel has to ask.
			yes, again, no := m.yesOf(ctx, gone[0], relay.RosterPush{Base: r.Version, Rosters: []network.SignedRoster{sr}})
			if again && try < approveTries {
				continue
			}
			if no != nil {
				return nil, no
			}
			if yes != nil {
				sr.Yes = yes
				if err := m.Store.PutRoster(sr); err != nil {
					return nil, unsureError{fmt.Errorf("the hub took the change, but this kakel couldn't keep it: %w", err)}
				}
				m.spread(ctx, "", false)
				return after, nil
			}
		}
		took, err := m.pushAround(ctx, c, through, relay.RosterPush{Base: r.Version, Rosters: []network.SignedRoster{sr}})
		if took != nil && took != c {
			c.Close()
			c = took
		}
		if err == nil || asksHolds(ctx, c, sr) {
			if err := m.Store.PutRoster(sr); err != nil {
				return nil, unsureError{fmt.Errorf("the relay took the change, but this kakel couldn't keep it: %w", err)}
			}
			stands = after
			break
		}
		var ref *relay.NetRefusedError
		if !errors.As(err, &ref) || !ref.Conflict() || try >= approveTries {
			words := relayWords(err, m.relayAt(c.Addr, c.Pin))
			if ref == nil {
				// Neither a yes nor a no: the relay may have taken it.
				return nil, unsureError{words}
			}
			return nil, words
		}
	}
	m.spread(ctx, c.Addr, false)
	return stands, nil
}

// yesOf gives the hub rl the version push ends with, which changes it or
// takes it off, and returns its yes; nil when it doesn't answer, or won't,
// and then no says why not in words. again says the hub holds versions this
// kakel lacked, which it has now: the change is to be signed anew.
func (m *Member) yesOf(ctx context.Context, rl network.Relay, push relay.RosterPush) (yes *network.HubYes, again bool, no error) {
	c := m.clientAs(rl, m.Keys.Device)
	defer c.Close()
	ask := func() error {
		each, cancel := context.WithTimeout(ctx, answerWithin)
		defer cancel()
		var err error
		yes, err = c.MoveHub(each, push)
		return err
	}
	err := ask()
	var ref *relay.NetRefusedError
	var op *net.OpError
	if err != nil && !errors.As(err, &ref) && !(errors.As(err, &op) && op.Op == "dial") && c.Hub != nil && ctx.Err() == nil {
		// It may have taken it, and its answer was lost.
		err = ask()
	}
	if errors.As(err, &ref) && ref.Conflict() {
		each, cancel := context.WithTimeout(ctx, answerWithin)
		defer cancel()
		took, perr := m.pullWith(each, c)
		return nil, took && perr == nil, nil
	}
	if err != nil {
		log.Printf("network: the hub at %s didn't say yes to the change of it: %v", rl.Where(), err)
	}
	if ref != nil {
		return nil, false, relayWords(err, rl)
	}
	return yes, false, nil
}

// asksHolds is holds within answerWithin.
func asksHolds(ctx context.Context, c *relay.NetworkClient, sr network.SignedRoster) bool {
	ctx, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
	return holds(ctx, c, sr)
}

// pushAround pushes a version to the relay c reaches, and, when c hasn't
// answered in pushNextAfter, to the others of rls too. It is the same
// signed version wherever it goes, so a relay that takes it late, or twice,
// holds nothing else. It returns the client of the relay that took it, or
// nil and what c said, or another that may have taken it.
func (m *Member) pushAround(ctx context.Context, c *relay.NetworkClient, rls []network.Relay, push relay.RosterPush) (*relay.NetworkClient, error) {
	var others []network.Relay
	for _, rl := range rls {
		if rl.Address != c.Addr {
			others = append(others, rl)
		}
	}
	if len(others) == 0 {
		_, err := c.PushRosters(ctx, push)
		if err != nil {
			return nil, err
		}
		return c, nil
	}
	ctx, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
	type answer struct {
		c   *relay.NetworkClient
		err error
	}
	// Room for all: one that answers once this is over waits for nobody.
	answers := make(chan answer, 1+len(others))
	give := func(c *relay.NetworkClient) {
		_, err := c.PushRosters(ctx, push)
		answers <- answer{c, err}
	}
	go give(c)
	var first, lost error
	out := 1
	late := time.NewTimer(pushNextAfter)
	defer late.Stop()
	for out > 0 {
		select {
		case <-late.C:
			for _, rl := range others {
				out++
				go give(m.clientAs(rl, m.Keys.Device))
			}
		case a := <-answers:
			out--
			if a.err == nil {
				for range out {
					go func() {
						if a := <-answers; a.c != c {
							a.c.Close()
						}
					}()
				}
				return a.c, nil
			}
			if a.c == c {
				first = a.err
				continue
			}
			a.c.Close()
			var ref *relay.NetRefusedError
			var op *net.OpError
			if !errors.As(a.err, &ref) && !(errors.As(a.err, &op) && op.Op == "dial") {
				// It was sent the version, and never said no.
				lost = a.err
			}
		}
	}
	if lost != nil {
		return nil, lost
	}
	return nil, first
}
