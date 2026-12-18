package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// The recovery sheet always wins (review/network-from-nothing-plan.md,
// "Security, said plainly"). An admin key alone can lose: somebody with
// another one signs as well, and who comes first holds the version. So what
// is signed with the sheet goes on from the version its user was shown, and
// not on top of whatever was pushed since: by the rule every hub, relay and
// kakel has (network.Fork), it beats all that follows that version, however
// much of it there is, and whatever comes while it is signed.
//
//  1. Ask every hub and relay at once what it holds (read).
//  2. Find the version to go on from, and the one to sign after: the same,
//     or the one where sides of the network parted (groundFor).
//  3. Give it to all that answered, at once (give).

// clan are the computers a removal takes off, and their admin keys: what
// they signed is undone with them.
type clan struct {
	ids  map[string]bool
	keys map[string]bool
}

func newClan(ids ...string) *clan {
	c := &clan{ids: map[string]bool{}, keys: map[string]bool{}}
	for _, id := range ids {
		c.ids[id] = true
	}
	return c
}

// knows takes the admin keys r says the clan's computers have.
func (c *clan) knows(r *network.Roster) {
	for _, d := range r.Devices {
		if c.ids[d.ID] && len(d.Admin) > 0 {
			c.keys[string(d.Admin)] = true
		}
	}
}

// signed reports whether one of the clan signed sr.
func (c *clan) signed(sr network.SignedRoster) bool { return c.keys[string(sr.Signer)] }

// grows takes who the version sr, opened as next after was, let in, when one
// of the clan signed it.
func (c *clan) grows(was, next *network.Roster, sr network.SignedRoster) {
	if c.signed(sr) {
		for _, d := range next.Devices {
			if _, before := was.Device(d.ID); !before {
				c.ids[d.ID] = true
			}
		}
		for _, a := range next.Admins {
			if !was.IsAdminKey(a) {
				c.keys[string(a)] = true
			}
		}
	}
	c.knows(next)
}

// ground is what a version signed with the recovery code goes on from.
type ground struct {
	// top is the version whose content it has, and base the one it follows:
	// top too, or the one where the sides of a split parted.
	top, base *network.Roster
	// epoch is the highest data key number seen on any side.
	epoch uint64
	// apart is why the version settles no split: errNoSplit when there is
	// none that this kakel can read.
	apart error
	// read are the hubs and relays asked, with what they hold.
	read []wider
}

// next is the version to edit and sign.
func (g *ground) next() network.Roster {
	n := g.top.Next()
	n.Version, n.Prev = g.base.Version+1, g.base.Hash()
	return n
}

// readGrace is how long the others have to answer once a hub has.
const readGrace = 2 * time.Second

// readWithin is how long reading what a hub holds may take in all. Over a
// line of 4 Mbit/s that is enough for one that is full.
const readWithin = 2 * time.Minute

// giveWithin is how long a hub has to take what the sheet signed. One that
// somebody filled writes all it holds again, which a small computer does
// slowly, and the answer must not be lost for that.
const giveWithin = 30 * time.Second

// readSilent is how long a hub may be silent meanwhile. A test shortens it.
var readSilent = answerWithin

// read asks the hubs and relays rls, all at once, for what they hold from
// the version v on, or for all of it when theirs isn't the version held. One
// that refuses this kakel, as somebody took it off, is asked with code, the
// recovery code's key, nil for none. It waits for every hub, and for the
// rest, with the hubs that the kakels out run, only a moment longer. One may
// be silent for readSilent: a hub that somebody filled takes a while to say
// what it holds over a slow line, and is heard out up to readWithin.
func (m *Member) read(ctx context.Context, rls []network.Relay, v *network.Roster, held []network.SignedRoster, code ed25519.PrivateKey, out *clan) []wider {
	ctx, cancel := context.WithTimeout(ctx, readWithin)
	defer cancel()
	at := slices.IndexFunc(held, func(sr network.SignedRoster) bool { n, err := sr.Version(); return err == nil && n == v.Version })
	answers := make(chan wider, len(rls))
	first := slices.DeleteFunc(askedFirst(rls), func(rl network.Relay) bool { return rl.Hub != nil && out.ids[rl.Hub.Device] })
	isHub := func(rl network.Relay) bool {
		return slices.ContainsFunc(first, func(x network.Relay) bool { return bytes.Equal(x.Pin, rl.Pin) })
	}
	for _, rl := range rls {
		go func() {
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			silent := time.AfterFunc(readSilent, cancel)
			defer silent.Stop()
			ctx = relay.WithFurther(ctx, func() { silent.Reset(readSilent) })
			pull := func(key ed25519.PrivateKey) (relay.RosterPull, error) {
				c := m.clientAs(rl, key)
				defer c.Close()
				p, err := c.Rosters(ctx, v.Version-1)
				if err == nil && v.Version > 1 && (len(p.Rosters) == 0 || at < 0 || !bytes.Equal(p.Rosters[0].Data, held[at].Data)) {
					p, err = c.Rosters(ctx, 0)
				}
				return p, err
			}
			p, err := pull(m.Keys.Device)
			if err != nil && ctx.Err() == nil && code != nil {
				// A hub hangs up on a kakel it doesn't know without a word.
				if q, qerr := pull(code); qerr == nil {
					p, err = q, nil
				}
			}
			answers <- wider{rl, p, err}
		}()
	}
	var read []wider
	var grace <-chan time.Time
	for left := len(first); len(read) < len(rls); {
		select {
		case w := <-answers:
			read = append(read, w)
			if isHub(w.rl) {
				left--
			}
			heard := slices.ContainsFunc(read, func(w wider) bool { return w.err == nil })
			if grace == nil && left <= 0 && heard {
				grace = time.After(readGrace)
			}
		case <-grace:
			return read
		case <-ctx.Done():
			return read
		}
	}
	return read
}

// errNotItsCode says the recovery code given isn't the network's.
var errNotItsCode = errors.New("that recovery code is not this network's, or was replaced by a newer one")

// groundFor finds the ground for a version signed with the recovery code's key
// code: since is the hash of the version the user was shown, nil for the one
// held, and shown what they saw of a split (SplitSide.Shown). What the
// computers of out signed after since is left out, whoever took it. When
// somebody else took off or let in anybody the user wasn't shown, it is
// ErrSplitChanged.
func (m *Member) groundFor(ctx context.Context, rls []network.Relay, code ed25519.PrivateKey, since []byte, shown string, out *clan) (*ground, error) {
	pub := code.Public().(ed25519.PublicKey)
	held, rs, err := m.chain()
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = newClan()
	}
	from := len(rs) - 1
	if i := slices.IndexFunc(rs, func(r *network.Roster) bool { return bytes.Equal(r.Hash(), since) }); i >= 0 {
		from = i
	}
	mark := rs[from].Hash()
	g := &ground{apart: errNoSplit, read: m.read(ctx, rls, rs[from], held, code, out)}
	for _, r := range rs[:from+1] {
		out.knows(r)
	}
	for _, w := range g.read {
		if w.err != nil || len(w.pull.Rosters) == 0 {
			continue
		}
		k := partedAt(held, w.pull.Rosters)
		at := slices.IndexFunc(w.pull.Rosters, func(sr network.SignedRoster) bool { return k >= 0 && bytes.Equal(sr.Data, held[k].Data) })
		if k < len(held)-1 {
			if at < len(w.pull.Rosters)-1 {
				_ = m.sawOther(w.pull.Rosters, network.ErrRosterFork)
			}
		} else {
			m.follow(w.pull.Rosters[at+1:], rs[k], w.rl.Pin, out)
		}
		for _, sr := range w.pull.Rosters {
			if r, err := openSigned(sr); err == nil && r.Epoch < network.MaxRevision/2 {
				g.epoch = max(g.epoch, r.Epoch)
			}
		}
	}
	if held, rs, err = m.chain(); err != nil {
		return nil, err
	}
	if from = slices.IndexFunc(rs, func(r *network.Roster) bool { return bytes.Equal(r.Hash(), mark) }); from < 0 {
		// The recovery code was used meanwhile.
		return nil, ErrSplitChanged
	}
	// What is signed after it by others than those to go counts.
	last := from
	for i := from + 1; i < len(rs); i++ {
		if !out.signed(held[i]) {
			last = i
		}
		out.grows(rs[i-1], rs[i], held[i])
	}
	if last > from && len(out.ids) > 0 {
		var l splitKept
		l.lists(rs[from], held[from+1:last+1])
		if len(l.Removed)+len(l.Added) > 0 {
			return nil, ErrSplitChanged
		}
	}
	g.top, g.base = rs[last], rs[last]
	for _, r := range rs {
		if r.Epoch < network.MaxRevision/2 {
			g.epoch = max(g.epoch, r.Epoch)
		}
	}
	if !g.top.IsRecoveryKey(pub) {
		return nil, errNotItsCode
	}
	sp := m.readHubs().Split
	if sp == nil {
		return g, nil
	}
	now, parted := sp.seen(held)
	if !parted && !now.Unread {
		return g, nil
	}
	if !now.but(sp, func(key []byte) bool { return out.keys[string(key)] }).covers(shown) {
		return nil, ErrSplitChanged
	}
	switch at, err := sp.where(held); {
	case err != nil:
		g.apart = err
		log.Printf("network: the recovery sheet settles only this kakel's side: %v", err)
	case !at.IsRecoveryKey(pub):
		return nil, errOtherCode
	default:
		g.apart = nil
		if at.Version < g.base.Version {
			g.base = at
		}
	}
	return g, nil
}

// chain is every version held, signed and opened.
func (m *Member) chain() ([]network.SignedRoster, []*network.Roster, error) {
	held, err := m.Store.Rosters(0)
	if err != nil {
		return nil, nil, err
	}
	if len(held) == 0 {
		return nil, nil, network.ErrNoRoster
	}
	rs := make([]*network.Roster, len(held))
	for i, sr := range held {
		if rs[i], err = openSigned(sr); err != nil {
			return nil, nil, err
		}
	}
	return held, rs, nil
}

// follow takes the versions more, which go on from the newest held, top, up
// to the last that somebody else than those to go signed: what they signed
// after it would only be dropped again, and there may be no end of it.
func (m *Member) follow(more []network.SignedRoster, top *network.Roster, from []byte, out *clan) {
	seen := newClan()
	for id := range out.ids {
		seen.ids[id] = true
	}
	for k := range out.keys {
		seen.keys[k] = true
	}
	last, was := -1, top
	for i, sr := range more {
		next, err := network.Verify(was, sr)
		if err != nil {
			break
		}
		if !seen.signed(sr) {
			last = i
		}
		seen.grows(was, next, sr)
		was = next
	}
	for _, sr := range more[:last+1] {
		if err := m.putRoster(sr, from); err != nil && !errors.Is(err, network.ErrOlder) {
			log.Printf("network: not all that a hub holds is taken before the recovery sheet signs: %v", err)
			return
		}
	}
}

// give pushes sr, which follows g.base, with the recovery code's vouch, to
// every hub and relay that answered, at once, each with what it lacks before
// it. It returns those that hold it now, and what the others said. unsure is
// that one was given it and didn't say whether it took it.
func (m *Member) give(ctx context.Context, g *ground, sr network.SignedRoster, vouch *network.RecoveryVouch, code ed25519.PrivateKey) (took []network.Relay, unsure bool, err error) {
	held, err := m.Store.Rosters(0)
	if err != nil {
		return nil, false, err
	}
	var upTo []network.SignedRoster
	for i, h := range held {
		if r, err := openSigned(h); err == nil && bytes.Equal(r.Hash(), g.base.Hash()) {
			upTo = held[:i+1]
		}
	}
	ctx, cancel := context.WithTimeout(ctx, giveWithin)
	defer cancel()
	said, lost := make([]error, len(g.read)), make([]bool, len(g.read))
	var wg sync.WaitGroup
	for i, w := range g.read {
		if w.err != nil {
			said[i] = w.err
			continue
		}
		p := relay.RosterPush{Vouch: vouch}
		k := partedAt(upTo, w.pull.Rosters)
		if k < 0 && partedAt(held, w.pull.Rosters) >= 0 {
			// What was read begins after the base: it holds that too.
			k = len(upTo) - 1
		}
		if k < 0 && len(w.pull.Rosters) > 0 {
			said[i] = fmt.Errorf("%s holds another network's roster, or none this kakel knows a version of", w.rl.Where())
			continue
		}
		if k >= 0 {
			p.Base, _ = upTo[k].Version()
		}
		p.Rosters = append(slices.Clone(upTo[k+1:]), sr)
		wg.Go(func() {
			with := func(key ed25519.PrivateKey) (done bool, err error) {
				c := m.clientAs(w.rl, key)
				defer c.Close()
				if err = pushRoster(c, ctx, p); err == nil {
					return true, nil
				}
				did, _ := askHolds(ctx, c, sr)
				return did, err
			}
			done, err := with(m.Keys.Device)
			if !done && relay.KeyRefused(err) {
				if done, err = with(code); !done {
					// The code is replaced as this is taken, so the hub hangs
					// up on it before it answers, and knows this kakel again.
					c := m.clientAs(w.rl, m.Keys.Device)
					defer c.Close()
					done, _ = askHolds(ctx, c, sr)
				}
			}
			if !done {
				var ref *relay.NetRefusedError
				said[i], lost[i] = err, !errors.As(err, &ref)
			}
		})
	}
	wg.Wait()
	var errs []error
	for i, w := range g.read {
		if said[i] == nil {
			took = append(took, w.rl)
		} else {
			errs = append(errs, relayWords(said[i], w.rl))
		}
	}
	return took, slices.Contains(lost, true), errors.Join(errs...)
}

// SheetLook is what a removal with the recovery sheet would undo, for its
// user to see before it is signed.
type SheetLook struct {
	// Removed and Added are the kakels taken off and let in since the user
	// was shown the network, by the computers to remove: the sheet undoes it.
	Removed, Added []string
	// Split is the other side of a split, when Parted.
	Split  SplitSide
	Parted bool
	// Silent are the hubs that can't be read now, so what they hold isn't
	// known, and Answered says that some hub or relay could be.
	Silent   []network.Relay
	Answered bool
	// More says that more was changed than is listed.
	More bool
}

// BeforeSheet asks the hubs and relays what they hold, and says what removing
// the kakels ids with the recovery sheet would undo of it. since is the hash
// of the version the user was shown.
func (m *Member) BeforeSheet(ctx context.Context, since []byte, ids ...string) (SheetLook, error) {
	var out SheetLook
	rls, err := m.Relays()
	if err != nil {
		return out, err
	}
	held, rs, err := m.chain()
	if err != nil {
		return out, err
	}
	from := len(rs) - 1
	if i := slices.IndexFunc(rs, func(r *network.Roster) bool { return bytes.Equal(r.Hash(), since) }); i >= 0 {
		from = i
	}
	seen := m.read(ctx, rls, rs[from], held, nil, newClan(ids...))
	heard := func(rl network.Relay) bool {
		return slices.ContainsFunc(seen, func(w wider) bool { return w.err == nil && bytes.Equal(w.rl.Pin, rl.Pin) })
	}
	for _, rl := range askedFirst(rls) {
		if !heard(rl) {
			out.Silent = append(out.Silent, rl)
		}
	}
	var l splitKept
	l.lists(rs[from], held[from+1:])
	for _, w := range seen {
		if w.err != nil {
			continue
		}
		out.Answered = true
		if len(w.pull.Rosters) == 0 {
			continue
		}
		k := partedAt(held, w.pull.Rosters)
		at := slices.IndexFunc(w.pull.Rosters, func(sr network.SignedRoster) bool { return k >= 0 && bytes.Equal(sr.Data, held[k].Data) })
		switch {
		case k < len(held)-1 && at < len(w.pull.Rosters)-1:
			_ = m.sawOther(w.pull.Rosters, network.ErrRosterFork)
		case k == len(held)-1:
			more := w.pull.Rosters[at+1:]
			if n, err := network.Advance(rs[k], more); err == nil && n != nil {
				l.lists(rs[from], slices.Concat(held[from+1:], more))
			} else {
				out.More = true
			}
		}
	}
	called := m.called()
	gone := func(id string) bool { return slices.Contains(ids, id) }
	for _, id := range l.Removed {
		if !gone(id) {
			out.Removed = append(out.Removed, called(id))
		}
	}
	for _, id := range l.Added {
		if !gone(id) {
			out.Added = append(out.Added, called(id))
		}
	}
	out.More = out.More || l.More
	out.Split, out.Parted = m.Split()
	return out, nil
}
