package netmember

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ecdh"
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
// "Security, said plainly"). Its user is shown the whole network as it will
// be (Look), says who stays, and that list is signed (UseSheet), exactly.
//
// An admin key alone can lose: somebody with another one signs as well, and
// who comes first holds the version. The sheet can't, by two rules:
//
//   - What it signs is the list, as shown and ticked, and goes on top of the
//     newest version the hubs hold. So each kakel, also an older one, follows
//     it as it follows any, whatever number it holds, and who was let in since
//     the list was shown stays in the history, and is told that they went.
//     What was done since isn't in it, good or bad, and its user is told what
//     to do again (Lost).
//   - A hub has other pushes wait for a few seconds for whoever has the sheet's
//     code (relay.NetworkClient.RostersHeld). So nobody comes in between, however
//     fast. An older relay can't: there it is read once more before it is given
//     the version, and signed anew when something came, a few times. Then it is
//     given it all the same, and takes it, by the rule every hub, relay and
//     kakel has: a version the code signed beats any other at its place
//     (network.ForkRun). Who followed the other one finds out at the next sync.
//
// Where the hubs hold sides that parted, none of them can be followed by all.
// Then it goes on from where they parted, and wins there by that rule too.
//
//  1. Ask every hub and relay at once what it holds (read).
//  2. Find the version to sign after (groundFor).
//  3. Give it to all that answered, at once (give).

// ground is what a version signed with the recovery code goes on from.
type ground struct {
	// base is the version it follows: the newest, or the one where sides
	// parted. chain are the versions up to it, from the first this kakel holds
	// on, and held is how many of them it holds.
	base  *network.Roster
	chain []network.SignedRoster
	held  int
	// epoch is the highest data key number seen on any side.
	epoch uint64
	// apart is why the version settles no split: errNoSplit when there is
	// none that this kakel can read.
	apart error
	// read are the hubs and relays asked, with what they hold.
	read []wider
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
// the version v on, or for all of it when theirs isn't the version held. With
// code, the recovery code's key, they are asked with that first, and hold other
// pushes back meanwhile; also one that refuses this kakel, as somebody took it
// off, answers that. It waits for every hub, and for the
// rest, with the hubs that go says leave the network, only a moment longer. One may
// be silent for readSilent: a hub that somebody filled takes a while to say
// what it holds over a slow line, and is heard out up to readWithin.
func (m *Member) read(ctx context.Context, rls []network.Relay, v *network.Roster, held []network.SignedRoster, code ed25519.PrivateKey, goes func(network.Relay) bool) []wider {
	ctx, cancel := context.WithTimeout(ctx, readWithin)
	defer cancel()
	at := slices.IndexFunc(held, func(sr network.SignedRoster) bool { n, err := sr.Version(); return err == nil && n == v.Version })
	answers := make(chan wider, len(rls))
	first := slices.DeleteFunc(askedFirst(rls), func(rl network.Relay) bool { return goes != nil && goes(rl) })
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
				ask := c.Rosters
				if code != nil && key.Equal(code) {
					ask = c.RostersHeld
				}
				p, err := ask(ctx, v.Version-1)
				if err == nil && v.Version > 1 && (len(p.Rosters) == 0 || at < 0 || !bytes.Equal(p.Rosters[0].Data, held[at].Data)) {
					p, err = ask(ctx, 0)
				}
				return p, err
			}
			p, err := relay.RosterPull{}, error(nil)
			if code != nil {
				p, err = pull(code)
			}
			if code == nil || err != nil && ctx.Err() == nil {
				// One where the code was replaced, or not made yet, may know
				// this kakel.
				p, err = pull(m.keys().Device)
			}
			answers <- wider{rl: rl, pull: p, err: err, at: time.Now()}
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

// ErrSheetUsed says the recovery sheet was used elsewhere since the user was
// shown the list, so that one counts no more. It is the only thing that has
// the user look again.
var ErrSheetUsed = errors.New("the recovery sheet was used on another computer since you looked, and a new sheet replaced it. " +
	"Look at the list again, and use the new sheet")

// heldWithin is how long what a hub said counts as its newest without asking
// again, when it holds other pushes back: well within what it gives.
const heldWithin = 3 * time.Second

// freshen asks those of read that may have taken another version since for
// what is new, and reports whether there was any.
func (m *Member) freshen(ctx context.Context, read []wider, code ed25519.PrivateKey, v *network.Roster, held []network.SignedRoster) bool {
	ctx, cancel := context.WithTimeout(ctx, readWithin)
	defer cancel()
	fresh := make([]bool, len(read))
	var wg sync.WaitGroup
	for i, w := range read {
		n := len(w.pull.Rosters)
		if w.err != nil || n == 0 || w.pull.Held && time.Since(w.at) < heldWithin {
			continue
		}
		last := w.pull.Rosters[n-1]
		top, err := last.Version()
		if err != nil {
			continue
		}
		wg.Go(func() {
			each, cancel := context.WithTimeout(ctx, readSilent)
			defer cancel()
			c := m.clientAs(w.rl, code)
			defer c.Close()
			p, err := c.RostersHeld(each, top-1)
			if err != nil {
				return
			}
			if len(p.Rosters) > 0 && bytes.Equal(p.Rosters[0].Data, last.Data) {
				more := p.Rosters[1:]
				p.Rosters = append(slices.Clone(w.pull.Rosters), more...)
				read[i].pull, read[i].at, fresh[i] = p, time.Now(), len(more) > 0
				return
			}
			// It went another way meanwhile.
			if again := m.read(ctx, []network.Relay{w.rl}, v, held, code, nil); len(again) == 1 && again[0].err == nil {
				read[i], fresh[i] = again[0], true
			}
		})
	}
	wg.Wait()
	return slices.Contains(fresh, true)
}

// groundFor finds the ground for next, which has the content of the list made
// of top, signed with the recovery code's key code, from what was read. goes
// says which hubs leave the network: they have no say, when others answer.
func (m *Member) groundFor(read []wider, code ed25519.PrivateKey, top, next *network.Roster, goes func(network.Relay) bool) (*ground, error) {
	pub := code.Public().(ed25519.PublicKey)
	held, _, err := m.chain()
	if err != nil {
		return nil, err
	}
	if !top.IsRecoveryKey(pub) {
		return nil, errNotItsCode
	}
	g := &ground{apart: errNoSplit, read: read}
	byCode := func(sr network.SignedRoster) bool { return bytes.Equal(sr.Signer, pub) }
	spent := func(w wider) bool {
		return w.err == nil && slices.ContainsFunc(w.pull.Rosters, func(sr network.SignedRoster) bool {
			return byCode(sr) && !slices.ContainsFunc(held, func(h network.SignedRoster) bool { return bytes.Equal(h.Data, sr.Data) })
		})
	}
	for _, w := range g.read {
		if spent(w) {
			// The sheet was used, and this kakel may not have heard.
			if _, _, err := m.keepPulled(w.pull, w.rl.Pin); err != nil {
				log.Printf("network: take what the recovery sheet signed elsewhere from %s: %v", w.rl.Where(), err)
			}
		}
	}
	held, rs, err := m.chain()
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(rs, func(r *network.Roster) bool { return bytes.Equal(r.Hash(), top.Hash()) })
	if at < 0 || slices.ContainsFunc(held[at+1:], byCode) {
		return nil, ErrSheetUsed
	}
	// No version that a recovery code signed can be dropped, so what this
	// one follows is no earlier than the last.
	low := at
	for low > 0 && !rs[low-1].IsRecoveryKey(held[low].Signer) {
		low--
	}
	for _, r := range rs {
		if r.Epoch < network.MaxRevision/2 {
			g.epoch = max(g.epoch, r.Epoch)
		}
	}
	// The longest way seen, which goes on from what is held, and where the
	// first other one left it.
	best, opened, cut := held, rs, -1
	others := slices.ContainsFunc(read, func(w wider) bool { return w.err == nil && !goes(w.rl) })
	for _, w := range read {
		if w.err != nil || len(w.pull.Rosters) == 0 {
			continue
		}
		for _, sr := range w.pull.Rosters {
			if r, err := openSigned(sr); err == nil && r.Epoch < network.MaxRevision/2 {
				g.epoch = max(g.epoch, r.Epoch)
			}
		}
		k := partedAt(held, w.pull.Rosters)
		if k < low || spent(w) || others && goes(w.rl) {
			continue
		}
		i := slices.IndexFunc(w.pull.Rosters, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, held[k].Data) })
		more, _, _ := network.OpenRun(rs[k], w.pull.Rosters[i+1:])
		if len(more) == 0 {
			continue
		}
		run := w.pull.Rosters[i+1:][:len(more)]
		if k < len(held)-1 {
			_ = m.sawOther(w.pull.Rosters, network.ErrRosterFork)
		}
		// Those of best and of run after held[k] that are the same.
		n := 0
		for n < len(run) && k+1+n < len(best) && bytes.Equal(run[n].Data, best[k+1+n].Data) {
			n++
		}
		switch {
		case n == len(run):
		case k+1+n == len(best):
			best = append(slices.Clone(best), run[n:]...)
			opened = append(slices.Clone(opened), more[n:]...)
		case cut < 0 || k+n < cut:
			cut = k + n
		}
	}
	base := len(best) - 1
	if cut >= 0 {
		base = cut
	}
	if sp := m.readHubs().Split; sp != nil {
		if _, parted := sp.seen(held); parted {
			where, err := sp.where(held)
			if g.apart = err; err != nil {
				log.Printf("network: the recovery sheet settles only this kakel's side: %v", err)
			} else if i := slices.IndexFunc(rs, func(r *network.Roster) bool { return bytes.Equal(r.Hash(), where.Hash()) }); i >= low {
				base = min(base, i)
			}
		}
	}
	// Somebody may have signed one that nothing can follow, as where a data
	// key's number is the last there is. Then the one before it is followed.
	for base > low && !follows(opened[base], next) {
		base--
	}
	g.base, g.chain, g.held = opened[base], best[:base+1], min(base+1, len(held))
	return g, nil
}

// follows reports whether next's content can follow cur at all: the rules that
// hold for the recovery code too (network.Verify).
func follows(cur, next *network.Roster) bool {
	if cur.Secrets != nil && cur.Secrets.Epoch >= network.MaxRevision/2 && next.Secrets != nil {
		return false
	}
	if cur.Epoch >= network.MaxRevision/2 || len(cur.DoorKey) > 0 && len(next.DoorKey) > 0 && !bytes.Equal(cur.DoorKey, next.DoorKey) {
		return false
	}
	return !slices.ContainsFunc(next.Devices, func(d network.Device) bool {
		old, in := cur.Device(d.ID)
		return in && old.Role != d.Role
	})
}

// chain is every version held, signed and opened, only to be read
// (network.Store.Chain).
func (m *Member) chain() ([]network.SignedRoster, []*network.Roster, error) {
	held, rs, err := m.Store.Chain()
	if err == nil && len(held) == 0 {
		err = network.ErrNoRoster
	}
	return held, rs, err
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
	upTo := g.chain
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
			first, then := m.keys().Device, code
			if w.pull.Held {
				// It has everybody else wait.
				first, then = code, m.keys().Device
			}
			done, err := with(first)
			if !done && (relay.KeyRefused(err) || w.pull.Held) {
				done, err = with(then)
			}
			if !done {
				// The code is replaced as this is taken, so a relay may hang
				// up on it before it answers, and knows this kakel again.
				c := m.clientAs(w.rl, m.keys().Device)
				defer c.Close()
				done, _ = askHolds(ctx, c, sr)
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

// SheetUse is what using the recovery sheet takes.
type SheetUse struct {
	// Look is the list its user was shown, with whom they keep, and Code the
	// sheet's.
	Look SheetLook
	Code network.RecoveryCode
	// Device is the kakel it is about, "" for none: its line comes first in
	// Removal.Gone.
	Device string
	// PhoneKeys are RemoveRequest's.
	PhoneKeys map[string][]byte
	// Hub takes the place of the hub at Old, when it has a pin: this kakel
	// becomes the hub, and nobody else has to answer. With Old alone, that
	// hub goes off, also when no hub or relay answers.
	Old string
	Hub network.Relay
	// Join is this kakel, while it recovers the network and isn't in it yet:
	// the list signed has it too. With it, Hub may go beside the others, when
	// Old is "", and Door is the door key of a network that had none.
	Join *network.Device
	Door []byte
	// Heals asks for a network that went two ways to be settled, and does
	// nothing when it can't be.
	Heals bool
	// Vaults are this kakel's vault keys, when its secrets are open: they open
	// what the code can't, as keys from before it. None is needed.
	Vaults []*ecdh.PrivateKey
	// LetIn is this kakel's vault key, to let it in to the synced secrets: who
	// has the sheet may open them anyway.
	LetIn *network.VaultKey
	// Admin is this kakel's own admin key, as its secrets have it, nil when they
	// are locked. Its line gets that back, when somebody put another in it.
	Admin ed25519.PublicKey
	// IfNobody is LetIn for when none of those let in is left in the list, or this
	// kakel is let in with a vault key that isn't this one.
	IfNobody *network.VaultKey
	// EndSecrets is, on a server, its user's word to go on without the synced
	// secrets (ErrSecretsServer): syncing is off then, each computer keeps the
	// items it has, and what only those removed had is lost.
	EndSecrets bool
	// Nobody is its user's word to go on where nobody who may open the synced
	// secrets is left in the list, and neither LetIn nor IfNobody is given
	// (ErrSecretsNobody): only the new recovery sheet opens them then.
	Nobody bool
	// Leaves has the new code left to show (NewCode), as Hub and Heals do,
	// beside Removal.Code.
	Leaves bool

	// me is the device ID of this kakel.
	me string
}

// codeTries is how many times what the sheet signs is made anew, as a hub
// parted just then, or an older relay took another version meanwhile.
const codeTries = 5

// UseSheet signs the list of use with the recovery code, which is replaced.
func (m *Member) UseSheet(ctx context.Context, use SheetUse) (out Removal, err error) {
	top := use.Look.Top
	if top == nil {
		return out, errors.New("there is no list to sign")
	}
	if (use.Heals || len(use.Hub.Pin) > 0) && (m.Info.Role != network.RoleAdmin || !m.Joined()) {
		return out, ErrHubNotAdmin
	}
	use.me = m.Info.Device
	// What is signed goes by the list as it is ticked, and not by what was said of
	// this computer before the last tick.
	use.Look.Rows = slices.Clone(use.Look.Rows)
	use.Look.Ticked()
	code := use.Code.AdminKey()
	m.settleRotation()
	// Read before the versions under which they counted go.
	old, err := m.Store.Keyring(m.keys().Box)
	if err != nil {
		return out, err
	}
	server := m.Info.Role != network.RoleAdmin
	// Only what the list shown has counts: what somebody turned on after it was
	// made isn't in what is signed, so nobody can keep the sheet from winning.
	if server && top.Secrets != nil && !use.EndSecrets {
		return out, ErrSecretsServer
	}
	puts := len(use.Hub.Pin) > 0
	rls := slices.DeleteFunc(slices.Clone(top.Relays), func(x network.Relay) bool { return use.Old != "" && x.Address == use.Old })
	goes := func(network.Relay) bool { return false }
	var read []wider
	// left are those that were told of their removal, so dropped their keys:
	// their lines would be nobody's.
	var left []string
	// comes says that the list its user saw lets this computer in to the secrets,
	// and nobody that it leaves nobody who opens them.
	comes, nobody := use.Look.ownComes(), false
	start := func() *removing {
		return &removing{req: RemoveRequest{Device: use.Device, Code: &use.Code, PhoneKeys: use.PhoneKeys}, before: top, old: old, leaves: use.Leaves}
	}
	for try := 1; ; try++ {
		t := start()
		edited := top.Next()
		if err := use.edit(&edited, t); err != nil {
			return out, err
		}
		if try == 1 {
			if nobody = edited.Secrets != nil && len(edited.SecretsReaders()) == 0; nobody && !use.Nobody {
				return out, ErrSecretsNobody
			}
			held, _, err := m.chain()
			if err != nil {
				return out, err
			}
			if !top.IsRecoveryKey(code.Public().(ed25519.PublicKey)) {
				return out, errNotItsCode
			}
			goes = func(rl network.Relay) bool { return edited.RelayByPin(rl.Pin) == nil }
			read = m.read(ctx, rls, top, held, code, goes)
			left = use.Look.told(staying(read, goes))
		}
		g, err := m.groundFor(read, code, top, &edited, goes)
		if err != nil {
			return out, err
		}
		now, err := m.Store.Rosters(0)
		if err != nil {
			return out, err
		}
		if left = append(left, use.Look.took(staying(read, goes), g.chain, now)...); len(left) > 0 {
			edited, t = top.Next(), start()
			if err := use.edit(&edited, t); err != nil {
				return out, err
			}
			if edited.Secrets != nil && len(edited.SecretsReaders()) == 0 && !nobody {
				t.problem("Those who could open your synced passwords, notes and SSH keys were told of their removal before. This computer's secrets are locked, so only the new recovery sheet opens them now.")
			} else if use.Look.ownComes() && !comes {
				t.problem("Those who could open your synced passwords, notes and SSH keys were told of their removal before, so the recovery sheet let this computer in to them.")
			}
		}
		if use.Heals && g.apart != nil {
			return out, g.apart
		}
		next := edited
		next.Version, next.Prev = g.base.Version+1, g.base.Hash()
		// No number that a key of another side has: records sealed with that
		// one could be mistaken for the new one's.
		next.Epoch = max(next.Epoch, g.epoch)
		if len(next.DoorKey) == 0 {
			// It never changes once there is one.
			next.DoorKey = slices.Clone(g.base.DoorKey)
		}
		t.run = g.chain[g.held-1:]
		if !server {
			if t.secrets, t.secretsAbove, err = m.sheetSecrets(g, read, append(slices.Clone(use.Vaults), use.Code.BoxKey())); err != nil {
				return out, err
			}
		}
		sr, push, err := m.signOff(next, code, g.base.Version, t)
		if err != nil {
			return out, err
		}
		if try < codeTries {
			held, _, err := m.chain()
			if err != nil {
				return out, err
			}
			if m.freshen(ctx, read, code, top, held) {
				m.dropRotation()
				continue
			}
		}
		if m.Told().Recovering {
			m.noteGiven(g.read)
		}
		took, unsure, err := m.give(ctx, g, sr, push.Vouch, code)
		if puts || use.Heals || use.Old != "" && !sent(g.read) {
			// It stands here, and each is given it as it answers.
			if len(took) == 0 && len(rls) > 0 {
				log.Printf("network: no other hub holds the new roster yet, and each is given it later: %v", err)
			}
			lost := m.lostSince(use.Look, t.after, g.read)
			lost.Left = left
			out = m.tookOff(ctx, nil, sr, push.Vouch, t)
			out.Lost = lost
			if i := slices.IndexFunc(top.Relays, func(x network.Relay) bool { return x.Address == use.Old }); puts && i >= 0 {
				m.phoneHubMoved(top.Relays[i], use.Hub)
			}
			m.relaysGone(top, t.after)
			return out, nil
		}
		// One that goes with the computer removed, or is somebody else's, may
		// say anything: what counts is one that stays, and a hub of those.
		stay := slices.DeleteFunc(slices.Clone(took), func(rl network.Relay) bool { return t.after.RelayByPin(rl.Pin) == nil })
		if i := slices.IndexFunc(stay, func(rl network.Relay) bool { return rl.Hub != nil }); i > 0 {
			stay[0], stay[i] = stay[i], stay[0]
		}
		switch {
		case len(took) == 0 && unsure:
			return out, fmt.Errorf("%w (%v)", ErrUnsure, err)
		case len(took) == 0:
			// Nobody was given anything, or all said no.
			m.dropRotation()
			if sent(g.read) && try < codeTries {
				held, _, herr := m.chain()
				if herr != nil {
					return out, herr
				}
				read = m.read(ctx, rls, top, held, code, goes)
				continue
			}
			if err == nil {
				err = errors.New("none of the network's hubs answers")
			}
			return out, err
		case len(stay) == 0:
			t.problem("Only the hub of the computer removed answers. Your other computers hear of the removal as they meet this one, or as another hub answers.")
			stay = took
		}
		lost := m.lostSince(use.Look, t.after, g.read)
		lost.Left = left
		c := m.ClientOf(stay[0])
		defer c.Close()
		out = m.tookOff(ctx, c, sr, push.Vouch, t)
		out.Lost = lost
		m.relaysGone(top, t.after)
		return out, nil
	}
}

// sheetSecrets are the secrets keys that with, the recovery code's box key among
// them, opens in all that was read and held, so that they go along with the new
// one: a laptop that doesn't sync opens them for this alone, and keeps none.
// above is network.SecretsAbove for that.
func (m *Member) sheetSecrets(g *ground, read []wider, with []*ecdh.PrivateKey) (ring network.SecretsRing, above uint64, err error) {
	_, rs, err := m.chain()
	if err != nil {
		return nil, 0, err
	}
	rs = slices.Clone(rs)
	open := func(srs []network.SignedRoster) {
		for _, sr := range srs {
			if r, err := openSigned(sr); err == nil && r.Network == m.Info.Network {
				rs = append(rs, r)
			}
		}
	}
	open(g.chain[g.held:])
	for _, w := range read {
		if w.err == nil {
			open(w.pull.Rosters)
		}
	}
	// What can't open the newest, opens those before it.
	slices.SortStableFunc(rs, func(a, b *network.Roster) int { return cmp.Compare(a.Version, b.Version) })
	ring = network.SecretsKeysOf(rs, with...)
	if s := g.base.Secrets; s != nil && !slices.ContainsFunc(ring.Of(s.Epoch), func(k network.SecretsKey) bool { return bytes.Equal(k.Check(), s.KeyCheck) }) {
		log.Printf("network: the recovery sheet doesn't open the key %d to the synced secrets, as an older kakel replaced the sheet, or somebody wrote a wrong one: "+
			"the computers that can open it keep what it opens", s.Epoch)
	}
	return ring, network.SecretsAbove(g.base.Secrets, rs), nil
}

// noteGiven keeps who is given what a recovery signed, to ask them after a
// crash, and nobody else, as one that never answers would hold it up for ever.
func (m *Member) noteGiven(read []wider) {
	rot, ok := m.readRotation()
	if !ok {
		return
	}
	rot.Given = nil
	for _, w := range read {
		if w.err == nil {
			rot.Given = append(rot.Given, w.rl.Pin)
		}
	}
	if err := m.saveRotation(rot); err != nil {
		log.Printf("network: recover: keep who is given what was signed: %v", err)
	}
}

// staying are those of read that the sheet leaves in the network: what another
// says it told somebody may be a thief's word.
func staying(read []wider, goes func(rl network.Relay) bool) []wider {
	return slices.DeleteFunc(slices.Clone(read), func(w wider) bool { return goes(w.rl) })
}

// sent reports whether any of read answered, and so was given a version.
func sent(read []wider) bool {
	return slices.ContainsFunc(read, func(w wider) bool { return w.err == nil })
}

// edit makes next, the version after the list's, what its user said: whom
// they keep, and nothing else. It notes in t who goes.
func (use SheetUse) edit(next *network.Roster, t *removing) error {
	if next.Secrets != nil {
		// First, so that a computer put back isn't let in by the line it had.
		var not []string
		for _, r := range next.Secrets.Readers {
			// Those whose rows say so (SheetRow.SecretsEnd), and who goes.
			if w := use.Look.Row(r.Device); w == nil || !w.Secrets {
				not = append(not, r.Device)
			}
		}
		next.DropSecretsReaders(not...)
	}
	switch {
	case len(use.Hub.Pin) == 0:
	case use.Join != nil && use.Old == "":
		next.Relays = append(next.Relays, use.Hub)
	default:
		if err := putHub(next, use.Old, use.Hub); err != nil {
			return err
		}
	}
	if len(next.DoorKey) == 0 {
		next.DoorKey = slices.Clone(use.Door)
	}
	if j := use.Join; j != nil {
		next.Devices = append(next.Devices, *j)
		next.Admins = append(next.Admins, slices.Clone(j.Admin))
	}
	for _, w := range use.Look.Rows {
		if w.Of != "" && w.Keep {
			// The key goes with the laptop or desktop it came with, and an
			// address with the computer it goes to.
			of := use.Look.Row(w.Of)
			w.Keep = of != nil && of.Keep
		}
		if w.In == w.Keep || w.Invite && w.Kind == SheetHub {
			continue
		}
		switch w.Kind {
		case SheetKakel:
			if w.Keep {
				if w.Invite {
					continue
				}
				next.Devices = append(next.Devices, w.Device)
				if a := w.Device.Admin; len(a) > 0 && !next.IsAdminKey(a) {
					next.Admins = append(next.Admins, slices.Clone(a))
				}
				t.back = append(t.back, w.Device)
			} else if d, ok := next.Drop(w.ID); ok {
				t.gone = append(t.gone, d)
				if w.ID == use.Device {
					t.gone[0], t.gone[len(t.gone)-1] = d, t.gone[0]
				}
			}
		case SheetPhone:
			if !w.Keep {
				next.Phones = slices.DeleteFunc(next.Phones, func(p network.Phone) bool { return p.ID == w.ID })
				t.phones = append(t.phones, w.ID)
				continue
			}
			if slices.ContainsFunc(next.Phones, func(p network.Phone) bool { return p.Addr == w.Phone.Addr }) || wgKeyUsed(next, w.Phone.WireGuard) != "" {
				t.problem("Phone %s can't be put back, as another one has its address or its key. Add it again.", network.IDPrefix(w.ID))
				continue
			}
			next.Phones = append(next.Phones, w.Phone)
		case SheetHub:
			if !w.Keep && !(len(use.Hub.Pin) > 0 && w.ID == use.Old) {
				dropRelays(next, func(x network.Relay) bool { return x.Address == w.ID })
			}
		case SheetAddr:
			at := func(a network.PhoneAddr) bool { return addrKey(a) == addrKey(w.Addr) }
			if !w.Keep {
				// One that is put back as it was is among next's already.
				if back := use.Look.backAt(w.Addr); back == nil {
					next.PhoneAddrs = slices.DeleteFunc(next.PhoneAddrs, at)
				}
				continue
			}
			if back := use.Look.backAt(w.Addr); back == nil || back.ID != w.ID {
				t.problem("%s can be put back in one way only, so kakel took the newest.", w.Addr.Addr)
				continue
			}
			next.PhoneAddrs = append(slices.DeleteFunc(next.PhoneAddrs, at), w.Addr)
		case SheetNames:
			next.PhoneNames = w.Keep
		case SheetKey:
			if !w.Keep {
				next.Admins = slices.DeleteFunc(next.Admins, func(a ed25519.PublicKey) bool { return bytes.Equal(a, w.Key) })
			}
		}
	}
	// The hub one runs goes with it: without this, a kakel removed would
	// go on as the network's hub.
	dropRelays(next, func(x network.Relay) bool {
		return x.Hub != nil && slices.ContainsFunc(t.gone, func(d network.Device) bool { return d.ID == x.Hub.Device })
	})
	if len(next.Relays) == 0 {
		return ErrIsHub
	}
	// Also those of who is put back.
	next.DropUnknown()
	use.ownAdmins(next, t)
	if use.EndSecrets {
		next.Secrets = nil
	}
	letIn := use.LetIn
	if letIn == nil && len(next.SecretsReaders()) == 0 {
		letIn = use.IfNobody
	}
	if letIn == nil && use.Join == nil && use.IfNobody != nil {
		// Let in with a vault key that its secrets don't have any more, as a store put
		// back has it: the list says that it may open them, and so it can.
		if rd, in := next.Secrets.Reader(use.me); in && !bytes.Equal(rd.Vault.Key, use.IfNobody.Key) {
			letIn = use.IfNobody
		}
	}
	if letIn != nil && next.Secrets != nil {
		id := use.me
		if use.Join != nil {
			id = use.Join.ID
		}
		// The key is made as it is signed.
		next.Secrets.Readers = append(slices.DeleteFunc(next.Secrets.Readers, func(r network.SecretsReader) bool { return r.Device == id }),
			network.SecretsReader{Device: id, Vault: *letIn})
	}
	t.named = use.named(next)
	return giveKeys(next, t)
}

// named are those that the list says may open the secrets of next: what its user
// agreed to, whatever next says.
func (use SheetUse) named(next *network.Roster) (out []network.SecretsReader) {
	for _, w := range use.Look.Rows {
		if rd, in := use.Look.Top.Secrets.Reader(w.ID); in && w.Kind == SheetKakel && w.Keep && w.Secrets {
			out = append(out, rd)
		}
	}
	me := use.me
	if use.Join != nil {
		me = use.Join.ID
	}
	for _, vk := range []*network.VaultKey{use.LetIn, use.IfNobody} {
		if vk != nil {
			out = append(out, network.SecretsReader{Device: me, Vault: *vk})
		}
	}
	return out
}

// ownAdmins puts right the admin keys in the lines of those who stay. Somebody
// with an admin key may write theirs into another's line, and as it goes with
// their own computer, that line would name a key that is none: nobody could sign
// such a list, and the sheet would never remove them.
func (use SheetUse) ownAdmins(next *network.Roster, t *removing) {
	for i := range next.Devices {
		d := &next.Devices[i]
		if d.ID == use.me && d.Role == network.RoleAdmin && len(use.Admin) > 0 && !bytes.Equal(d.Admin, use.Admin) {
			was := d.Admin
			if d.Admin = slices.Clone(use.Admin); !next.IsAdminKey(d.Admin) {
				next.Admins = append(next.Admins, slices.Clone(d.Admin))
			}
			if len(was) > 0 && !slices.ContainsFunc(next.Devices, func(o network.Device) bool { return bytes.Equal(o.Admin, was) }) {
				next.Admins = slices.DeleteFunc(next.Admins, func(a ed25519.PublicKey) bool { return bytes.Equal(a, was) })
			}
		}
		if len(d.Admin) > 0 && !next.IsAdminKey(d.Admin) {
			d.Admin = nil
			t.problem("Kakel %s had the admin key of a computer that was removed, so it has none now. To change the network from it, remove it and invite it again.", network.IDPrefix(d.ID))
		}
	}
}

// backAt is the row that puts the address a back as it was, nil for none. Of
// several ticked for one address the last counts.
func (l *SheetLook) backAt(a network.PhoneAddr) *SheetRow {
	for i := range slices.Backward(l.Rows) {
		w := &l.Rows[i]
		if w.Kind != SheetAddr || w.In || !w.Keep || addrKey(w.Addr) != addrKey(a) {
			continue
		}
		if of := l.Row(w.Of); w.Of == "" || of != nil && of.Keep {
			return w
		}
	}
	return nil
}

// dropRelays takes the relays that goes says off next, with what they carried
// for phones.
func dropRelays(next *network.Roster, goes func(network.Relay) bool) {
	for _, x := range next.Relays {
		if goes(x) && x.WireGuard != nil {
			next.PhoneAddrs = PhoneAddrsWithout(next.PhoneAddrs, x.WireGuard.Key)
		}
	}
	next.Relays = slices.DeleteFunc(next.Relays, goes)
}

// giveKeys gives the phones of next the keys asked for, and notes them in t.
func giveKeys(next *network.Roster, t *removing) error {
	for i, p := range next.Phones {
		if k, ok := t.req.PhoneKeys[p.ID]; ok && !bytes.Equal(p.WireGuard, k) {
			if who := wgKeyUsed(next, k); who != "" {
				return fmt.Errorf("that WireGuard key is %s's already", who)
			}
			next.Phones[i].WireGuard = slices.Clone(k)
			t.rekeyed = append(t.rekeyed, p.ID)
		}
	}
	return nil
}

// Lost is what was done to the network between the list its user was shown
// and the signing, and isn't in it any more.
type Lost struct {
	// News are the changes that a kakel of the network made, or an admin key
	// its user kept: to do again, if they were the user's own.
	News []News
	// Undone are the IDs of the kakels that went, and whose changes went with
	// them, "" for an admin key that belonged to none: nothing to do again.
	Undone []string
	// Left are the IDs of the kakels that were to stay, or to be put back, and
	// that were told of their removal before the sheet was used. Each dropped
	// its keys then, so it has to be invited again.
	Left []string
	// More says there were more changes than News has.
	More bool
	// Unknown are SheetLook's.
	Unknown []string
}

// mostLost is how many changes Lost names.
const mostLost = 64

// lostSince is what the hubs in read, and this kakel itself, hold after the
// list look was made of, that after, what the sheet signed, hasn't. What the
// list said already isn't in it.
func (m *Member) lostSince(look SheetLook, after *network.Roster, read []wider) (out Lost) {
	out.Unknown = look.Unknown
	held, rs, err := m.chain()
	if err != nil {
		return out
	}
	at := slices.IndexFunc(rs, func(r *network.Roster) bool { return bytes.Equal(r.Hash(), look.Top.Hash()) })
	if at < 0 {
		return out
	}
	shown := map[string]bool{}
	for _, w := range look.Rows {
		if !w.In || w.Off.Known {
			shown[w.ID] = true
		}
	}
	said := map[string]bool{}
	follow := func(was *network.Roster, more []network.SignedRoster, before bool) {
		for _, sr := range more {
			next, err := network.Verify(was, sr)
			if err != nil || bytes.Equal(next.Hash(), after.Hash()) {
				return
			}
			for _, n := range news(was, next, was, sr.Signer, nil) {
				what, gone := n.undone(after, shown)
				if !gone || said[what] {
					continue
				}
				said[what], n.Before = true, before
				// A change of somebody who goes is undone for good.
				if _, stays := after.Device(n.By); !stays && !n.ByCode && !after.IsAdminKey(sr.Signer) {
					if !slices.Contains(out.Undone, n.By) {
						out.Undone = append(out.Undone, n.By)
					}
					continue
				}
				if len(out.News) >= mostLost {
					out.More = true
					continue
				}
				out.News = append(out.News, n)
			}
			was = next
		}
	}
	follow(rs[at], held[at+1:], false)
	for _, w := range read {
		if w.err != nil {
			continue
		}
		k := partedAt(held[:at+1], w.pull.Rosters)
		if k < 0 {
			continue
		}
		i := slices.IndexFunc(w.pull.Rosters, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, held[k].Data) })
		follow(rs[k], w.pull.Rosters[i+1:], k < at)
	}
	return out
}

// undone reports whether what n says isn't so in after, and the user wasn't
// shown it, and names it.
func (n News) undone(after *network.Roster, shown map[string]bool) (what string, gone bool) {
	switch n.Kind {
	case NewsLetIn, NewsKeys:
		_, in := after.Device(n.Device.ID)
		return "in " + n.Device.ID, !in && !shown[n.Device.ID]
	case NewsRemoved:
		_, in := after.Device(n.Device.ID)
		return "off " + n.Device.ID, in && !shown[n.Device.ID]
	case NewsLine:
		d, in := after.Device(n.Device.ID)
		return "line " + n.Device.ID, in && !sameJSON(d, n.Device)
	case NewsAdminKey:
		return "key " + string(n.Key), !after.IsAdminKey(n.Key)
	case NewsAdminKeyOff:
		return "no key " + string(n.Key), after.IsAdminKey(n.Key)
	case NewsAddrs, NewsAddrsChanged, NewsAddrsOff:
		what = fmt.Sprint("addresses ", n.Kind)
		for _, a := range n.Addrs {
			now, in := addrOf(after, addrKey(a))
			if n.Kind == NewsAddrsOff {
				gone = gone || in && !shown[addrRowID(a)]
			} else {
				gone = gone || !in || !samePhoneAddr(now, a)
			}
			what += " " + addrKey(a)
		}
		return what, gone
	case NewsNames, NewsNamesOff:
		return fmt.Sprint("names ", n.Kind), after.PhoneNames != (n.Kind == NewsNames)
	case NewsSheet:
		return "sheet", false
	case NewsSecrets:
		rd, in := after.Secrets.Reader(n.Device.ID)
		_, stays := after.Device(n.Device.ID)
		return "secrets " + n.Device.ID + string(n.Vault), stays && (!in || !bytes.Equal(rd.Vault.Key, n.Vault))
	case NewsSecretsOff:
		_, in := after.Secrets.Reader(n.Device.ID)
		return "no secrets " + n.Device.ID, in
	case NewsOther:
		return "other", true
	case NewsPhoneUse, NewsPhoneBrowsers, NewsPhoneBrowsersOff, NewsPhonePIN, NewsPhonePINOff, NewsKakelHub, NewsKakelHubOff:
		return n.kakelUndone(after)
	case NewsPhones, NewsPhonesOff, NewsPhoneKeys:
		for _, id := range n.Phones {
			_, in := after.Phone(id)
			if in == (n.Kind != NewsPhones) && !shown[id] {
				gone = true
			}
		}
		return fmt.Sprint("phones ", n.Kind, n.Phones), gone
	default:
		now := after.RelayByPin(n.Hub.Pin)
		switch n.Edit {
		case network.HubDropped:
			gone = now != nil
		case network.HubElsewhere:
			gone = now != nil && network.RelayChange(*now, n.Hub) != network.HubSame
		default:
			gone = now == nil || network.RelayChange(*now, n.Hub) != network.HubSame
		}
		return fmt.Sprint("hub ", n.Edit, string(n.Hub.Pin)), gone
	}
}
