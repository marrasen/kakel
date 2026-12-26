package netmember

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/marrasen/kakel/internal/filelock"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// Who may name a new hub (review/network-from-nothing-plan.md). Every
// roster version this kakel takes from somebody else goes through
// putRun, which knows the certificate of the relay it came from, or
// that it came from none. One that changes the network's hubs is kept only
// when network.SettledHubs says so: the hub it takes off or the recovery code
// said yes, or, for a smaller change, it came from a hub this kakel knows.
// Otherwise it waits for the user: a yes in Settings › Network, or on a
// server with kakel -network-accept-hub. A no is kept too, so the same
// version doesn't ask again, and the roster stays as it is.
//
// What waits is kept in hubs.json in the network's folder, and read from
// there each time: the command on a server is another process.

// hubsFile keeps the versions that wait for a yes, those that got a no,
// and the old hubs told that another took their place.
const hubsFile = "hubs.json"

// mostHubAsks is how many questions wait for a yes at once, one for each
// admin key that signs and each hub it changes, and mostHubNos how many noes
// are remembered.
const (
	mostHubAsks = 16
	mostHubNos  = 64
)

// hubAskAfter is how long a version that only adds a hub, or changes how
// one is reached, waits for a known hub to bring it before the user is
// asked. One that replaces the hub asks at once.
const hubAskAfter = 2 * time.Minute

// hubsKept is hubsFile.
type hubsKept struct {
	Asks []hubAsking `json:"asks,omitempty"`
	// No is the version last said no to, for a change of mind, and Nos the
	// hashes of them all.
	No  *hubAsking `json:"no,omitempty"`
	Nos [][]byte   `json:"nos,omitempty"`
	// Told are the pins of old hubs that said they stand down.
	Told [][]byte `json:"told,omitempty"`
	// Split is another kakel's side of a roster that went two ways, nil
	// for none seen (split.go).
	Split *splitKept `json:"split,omitempty"`
	// Waits are the recoveries that wait for relays that can't be read, the
	// oldest first, so the hour of each goes on after a restart (sync.go).
	Waits []waitKept `json:"waits,omitempty"`
	// Removed are the hubs whose kakel a version this kakel signed took out
	// of the network: it alone tells them, for a while (oldHubs).
	Removed []removedHub `json:"removed,omitempty"`
}

// removedHub is a hub whose kakel a version this kakel signed, Upto, took out
// of the network. It is told, up to that version and no further, until Until,
// or until it answers with anything but that it stands down: it may be a
// thief's, and each call shows it where this kakel is.
type removedHub struct {
	Pin   []byte    `json:"pin"`
	Upto  uint64    `json:"upto"`
	Until time.Time `json:"until"`
}

// hubAsking is a version that waits for a yes, since when.
type hubAsking struct {
	Roster   network.SignedRoster `json:"roster"`
	Since    time.Time            `json:"since"`
	Replaces bool                 `json:"replaces,omitzero"`
	// Hub is the pin of the hub it is about, empty for one it adds. A newer
	// version about the same one, signed with the same key, takes its place.
	Hub []byte `json:"hub,omitempty"`
	// Was are the hashes of the versions it took the place of, the newest
	// last, as the user may be looking at one of them.
	Was [][]byte `json:"was,omitempty"`
}

// sameAs reports whether a asks the same as b: about one hub, by one key.
func (a hubAsking) sameAs(b hubAsking) bool {
	return bytes.Equal(a.Roster.Signer, b.Roster.Signer) && bytes.Equal(a.Hub, b.Hub)
}

// key tells a's question from any other, whatever version it is in.
func (a hubAsking) key() string {
	return hex.EncodeToString(a.Roster.Signer) + " " + hex.EncodeToString(a.Hub)
}

// ask has a wait for a yes. One signer has one question about each hub: a
// newer version says it in other words, and waits since the first did, while
// that one still could be taken. Otherwise a stolen computer could sign
// version after version, and have each start the wait anew, or push what
// another kakel asks off the list. Past the limit, a question of the signer
// with the most goes.
func (k *hubsKept) ask(cur *network.Roster, a hubAsking) {
	if i := slices.IndexFunc(k.Asks, a.sameAs); i >= 0 {
		if _, err := network.Verify(cur, k.Asks[i].Roster); err == nil {
			a.Since = k.Asks[i].Since
		}
		sum := sha256.Sum256(k.Asks[i].Roster.Data)
		a.Was = append(slices.Clone(k.Asks[i].Was), sum[:])
		a.Was = a.Was[max(0, len(a.Was)-mostHubNos):]
		k.Asks[i] = a
		return
	}
	k.Asks = append(k.Asks, a)
	if len(k.Asks) <= mostHubAsks {
		return
	}
	// Those that can't be taken any more first.
	if i := slices.IndexFunc(k.Asks, func(x hubAsking) bool { _, err := network.Verify(cur, x.Roster); return err != nil }); i >= 0 {
		k.Asks = slices.Delete(k.Asks, i, i+1)
		return
	}
	by := map[string]int{}
	for _, x := range k.Asks {
		by[string(x.Roster.Signer)]++
	}
	most := 0
	for i, x := range k.Asks {
		if by[string(x.Roster.Signer)] > by[string(k.Asks[most].Roster.Signer)] {
			most = i
		}
	}
	k.Asks = slices.Delete(k.Asks, most, most+1)
}

// hubsMu guards hubsFile in this process: on Windows a file can't be
// replaced while somebody reads it, and the file is read every few seconds.
// kakel -network-accept-hub is another process, and each of the two reads,
// changes and writes the file. So one that changes it holds hubsLock too.
// Who only reads needs no lock, as a write is whole.
var hubsMu sync.RWMutex

// hubsLock is locked by the process that changes hubsFile. The system lets
// go of it when that process ends, however it ends.
const hubsLock = "hubs.lock"

// hubsLockWait is how long a change waits for the lock. None holds it for
// longer than one small write takes.
const hubsLockWait = 10 * time.Second

// lockHubs takes hubsLock; the func it returns lets go of it.
func (m *Member) lockHubs() (func(), error) { return m.lockOf(hubsLock, hubsFile) }

// lockOf takes lock, the lock of file; the func it returns lets go of it.
// Where there are no such locks it goes on without.
func (m *Member) lockOf(lock, file string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(m.Dir, lock), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("lock %s: %w", file, err)
	}
	by := time.Now().Add(hubsLockWait)
	for pause := time.Millisecond; ; pause = min(2*pause, 20*time.Millisecond) {
		ok, err := filelock.Try(f)
		switch {
		case ok || errors.Is(err, filelock.ErrUnsupported):
			return func() {
				_ = filelock.Unlock(f)
				_ = f.Close()
			}, nil
		case err != nil || !time.Now().Before(by):
			_ = f.Close()
			if err == nil {
				err = network.ErrBusy
			}
			return nil, fmt.Errorf("lock %s: %w", file, err)
		}
		// Not all at one moment, so none waits for ever.
		time.Sleep(pause/2 + rand.N(pause))
	}
}

// sweepHubs removes what a process that was stopped in the middle of a write
// left, with the lock held, so that nobody else is writing one.
func (m *Member) sweepHubs() { m.sweepOf(hubsFile) }

// sweepOf is sweepHubs for file.
func (m *Member) sweepOf(file string) {
	left, _ := filepath.Glob(filepath.Join(m.Dir, "."+file+".*"))
	for _, p := range left {
		_ = os.Remove(p)
	}
}

func (m *Member) readHubs() hubsKept {
	hubsMu.RLock()
	defer hubsMu.RUnlock()
	k, err := m.readHubsLocked()
	if err != nil {
		log.Printf("network: %v", err)
	}
	return k
}

// readHubsLocked is readHubs with hubsMu held. A file that can't be read is
// an error, as what is written over it would be lost; a damaged one starts
// anew.
func (m *Member) readHubsLocked() (hubsKept, error) {
	var k hubsKept
	b, err := readShared(filepath.Join(m.Dir, hubsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return k, nil
	}
	if err != nil {
		return k, fmt.Errorf("read %s: %w", hubsFile, err)
	}
	if err := json.Unmarshal(b, &k); err != nil {
		log.Printf("network: %s is damaged, and starts anew: %v", hubsFile, err)
		return hubsKept{}, nil
	}
	return k, nil
}

// changeHubs changes hubsFile with f, which reports whether it did.
func (m *Member) changeHubs(f func(k *hubsKept) bool) error {
	hubsMu.Lock()
	defer hubsMu.Unlock()
	free, err := m.lockHubs()
	if err != nil {
		return err
	}
	defer free()
	k, err := m.readHubsLocked()
	if err != nil {
		return err
	}
	if !f(&k) {
		return nil
	}
	b, err := json.Marshal(k)
	if err != nil {
		return err
	}
	m.sweepHubs()
	return writeWhole(filepath.Join(m.Dir, hubsFile), b)
}

// hubAsksError says a roster version isn't taken yet: it names a hub, and
// nobody this kakel trusts for that said yes.
type hubAsksError struct{ replaces, said bool }

func (e *hubAsksError) Error() string {
	switch {
	case e.said:
		return "a roster that changes a hub of this network was turned down on this kakel, and stays out"
	case e.replaces:
		return "a roster changes a hub of this network, or takes it off, and neither that hub nor the recovery code said yes: it waits for a yes on this kakel"
	}
	return "a roster changes the network's hubs, and didn't come from a hub this kakel knows: it waits for one to bring it, or for a yes on this kakel"
}

// hubWaits reports whether err says a version waits for a yes, or got a no.
func hubWaits(err error) bool {
	var h *hubAsksError
	return errors.As(err, &h)
}

// putRun keeps roster versions from somebody else, in order, checked along the
// chain held, and for who may name a hub. from is the pin of the relay it
// came from, nil when another kakel handed it over, or a hub this kakel
// doesn't know. Versions this kakel signed itself need no such check.
//
// Where a later one of rs is signed with the recovery code, those before it
// are asked about no more (network.Store.PutRun). It returns how many it took.
func (m *Member) putRun(rs []network.SignedRoster, from []byte) (int, error) {
	return m.Store.PutRun(rs, func(cur, next *network.Roster, sr network.SignedRoster) error {
		// No yes helps here: no hub of now takes it either.
		if err := network.CheckOwn(cur, next, sr); err != nil {
			return err
		}
		if network.SettledHubs(cur, next, sr, from) {
			return nil
		}
		e := &hubAsksError{replaces: network.HubChangeOf(cur, next) == network.HubReplaced}
		if err := m.changeHubs(func(k *hubsKept) bool {
			if slices.ContainsFunc(k.Nos, func(h []byte) bool { return bytes.Equal(h, next.Hash()) }) {
				e.said = true
				return false
			}
			if slices.ContainsFunc(k.Asks, func(a hubAsking) bool { return bytes.Equal(a.Roster.Data, sr.Data) }) {
				return false
			}
			a := hubAsking{Roster: sr, Since: Now(), Replaces: e.replaces}
			if old := biggest(network.HubEdits(cur, next)).Old; old != nil {
				a.Hub = old.Pin
			}
			k.ask(cur, a)
			return true
		}); err != nil {
			log.Printf("network: keep that a roster waits for a yes: %v", err)
		}
		return e
	})
}

// knownPin is the certificate of a relay the roster names, for versions
// that came from one of them, whichever it was.
func (m *Member) knownPin() []byte {
	if r, err := m.Roster(); err == nil && len(r.Relays) > 0 {
		return r.Relays[0].Pin
	}
	return nil
}

// HubAsk is a roster version that names another hub, and waits for a yes.
type HubAsk struct {
	// Device is the kakel that says it is the hub, "" when the roster
	// names none, and Name what it is called.
	Device, Name string
	// Where is where the hub is, for a person.
	Where string
	// By is the kakel whose admin key signed the version, "" when the
	// roster ties the key to none.
	By string
	// Replaces says it takes the hub's place; otherwise it adds one. Drops
	// says it takes the hub at Where off with none in its place, and Moves
	// that the same hub is reached another way, at Where from now on.
	Replaces, Drops, Moves bool
	// Stays says it moves nowhere: something else is said of it, as its key
	// for phones.
	Stays bool
	// Hash names the version for AnswerHub, and Key the question: a newer
	// version of it, by the same kakel and about the same hub, has that too.
	Hash  []byte
	Key   string
	Since time.Time
}

// openSigned opens a version on its own signature: for reading what it
// says, not for trusting it.
func openSigned(sr network.SignedRoster) (*network.Roster, error) {
	sum := sha256.Sum256(sr.Data)
	return network.Trust(sr, sum[:])
}

// biggest is the edit to ask about: the biggest change, and one to a hub
// before one to a plain relay.
func biggest(edits []network.HubEdit) network.HubEdit {
	var top network.HubEdit
	for i, e := range edits {
		if i == 0 || e.Change > top.Change || e.Change == top.Change && e.Hub() && !top.Hub() {
			top = e
		}
	}
	return top
}

// hubAsk is a as a question, and false when it no longer follows cur, or
// an admin of cur didn't sign it.
func (m *Member) hubAsk(cur *network.Roster, a hubAsking) (HubAsk, bool) {
	next, err := network.Verify(cur, a.Roster)
	if err != nil {
		return HubAsk{}, false
	}
	out := HubAsk{Hash: next.Hash(), Key: a.key(), Since: a.Since}
	names := m.Names()
	if e := biggest(network.HubEdits(cur, next)); e.Old != nil || e.New != nil {
		rl := e.New
		switch {
		case e.Kind == network.HubDropped:
			rl, out.Drops = e.Old, true
		case e.Kind == network.HubElsewhere:
			out.Moves, out.Stays = true, e.Old.Where() == e.New.Where()
		default:
			out.Replaces = e.Change == network.HubReplaced
		}
		out.Where = rl.Where()
		if rl.Hub != nil {
			out.Device = rl.Hub.Device
			out.Name = names[out.Device]
		}
	}
	for _, d := range cur.Devices {
		if len(d.Admin) > 0 && bytes.Equal(d.Admin, a.Roster.Signer) {
			out.By = names[d.ID]
		}
	}
	return out, true
}

// HubAsks is the version that names another hub and waits for a yes on
// this kakel, the oldest first; false when none does.
func (m *Member) HubAsks() (HubAsk, bool) {
	k := m.readHubs()
	if len(k.Asks) == 0 {
		return HubAsk{}, false
	}
	cur, err := m.Roster()
	if err != nil {
		return HubAsk{}, false
	}
	for _, a := range k.Asks {
		if !a.Replaces && Now().Sub(a.Since) < hubAskAfter {
			continue
		}
		if q, ok := m.hubAsk(cur, a); ok {
			return q, true
		}
	}
	return HubAsk{}, false
}

// HubTurnedDown is the version last said no to, while it still could be
// taken: for a change of mind.
func (m *Member) HubTurnedDown() (HubAsk, bool) {
	k := m.readHubs()
	if k.No == nil {
		return HubAsk{}, false
	}
	cur, err := m.Roster()
	if err != nil {
		return HubAsk{}, false
	}
	return m.hubAsk(cur, *k.No)
}

// ErrNoHubAsk says the question answered isn't waiting any more.
var ErrNoHubAsk = errors.New("that question isn't waiting any more: the network changed meanwhile")

// AnswerHub answers HubAsks' question about the version with hash: yes
// takes it, as an admin of the network signed it, and no keeps the roster
// as it is. Yes also takes one turned down before. No also answers a newer
// version that took the place of this one, as it asks the same; yes is only
// for what the user read.
func (m *Member) AnswerHub(hash []byte, yes bool) error {
	k := m.readHubs()
	is := func(a hubAsking) bool {
		sum := sha256.Sum256(a.Roster.Data)
		return bytes.Equal(sum[:], hash) || !yes && slices.ContainsFunc(a.Was, func(h []byte) bool { return bytes.Equal(h, hash) })
	}
	var ask *hubAsking
	if i := slices.IndexFunc(k.Asks, is); i >= 0 {
		ask = &k.Asks[i]
	} else if k.No != nil && is(*k.No) {
		ask = k.No
	}
	if ask == nil {
		return ErrNoHubAsk
	}
	if yes {
		// The user is who says yes here: the signatures are checked as
		// always.
		if err := m.Store.PutRoster(ask.Roster); err != nil && !errors.Is(err, network.ErrOlder) {
			if errors.Is(err, network.ErrRosterFork) {
				return ErrNoHubAsk
			}
			return err
		}
	}
	said := *ask
	return m.changeHubs(func(k *hubsKept) bool {
		if i := slices.IndexFunc(k.Asks, is); i >= 0 && !yes {
			// One newer still than the one read a moment ago.
			said = k.Asks[i]
			sum := sha256.Sum256(said.Roster.Data)
			hash = sum[:]
		}
		k.Asks = slices.DeleteFunc(k.Asks, is)
		if yes {
			k.No = nil
			k.Nos = slices.DeleteFunc(k.Nos, func(h []byte) bool { return bytes.Equal(h, hash) })
			return true
		}
		k.No = &said
		if !slices.ContainsFunc(k.Nos, func(h []byte) bool { return bytes.Equal(h, hash) }) {
			k.Nos = append(k.Nos, slices.Clone(hash))
		}
		if len(k.Nos) > mostHubNos {
			k.Nos = k.Nos[len(k.Nos)-mostHubNos:]
		}
		return true
	})
}

// Question is q in words: "robin-laptop says it is Home's new hub. Did
// you do this?"
func (q HubAsk) Question(network string) string {
	first := network + " has"
	if network == "" {
		network, first = "the network", "The network has"
	}
	who := q.Name
	if who == "" && q.Device != "" {
		who = "kakel " + shortID(q.Device)
	}
	switch {
	case q.Drops && who != "":
		return fmt.Sprintf("%s is to be no hub of %s any more. Did you do this?", who, network)
	case q.Drops:
		return fmt.Sprintf("The hub at %s is to be no hub of %s any more. Did you do this?", q.Where, network)
	case q.Replaces && who != "":
		return fmt.Sprintf("%s says it is %s's new hub. Did you do this?", who, network)
	case q.Replaces:
		return fmt.Sprintf("The computer at %s says it is %s's new hub. Did you do this?", q.Where, network)
	case q.Stays && who != "":
		return fmt.Sprintf("Something else is to be said of %s as a hub of %s, as its key for phones. Did you do this?", who, network)
	case q.Moves && who != "":
		return fmt.Sprintf("%s is to be reached at %s as a hub of %s. Did you do this?", who, q.Where, network)
	case q.Moves:
		return fmt.Sprintf("A hub of %s is to be reached at %s. Did you do this?", network, q.Where)
	case who != "":
		return fmt.Sprintf("%s says it is a hub of %s, at %s. Did you do this?", who, network, q.Where)
	}
	// The network's name stays as the user wrote it, also first.
	return fmt.Sprintf("%s another hub now, at %s. Did you do this?", first, q.Where)
}

// takeHanded takes roster versions another kakel, or a hub nothing
// vouches for yet, handed over, in order, and stops at the first that
// waits or doesn't check. Those held already are passed over.
func (m *Member) takeHanded(ctx context.Context, rs []network.SignedRoster) error {
	held, err := m.Store.Rosters(0)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, sr := range held {
		have[string(sr.Data)] = true
	}
	fresh, refused := m.hubFirst(ctx, slices.DeleteFunc(slices.Clone(rs), func(sr network.SignedRoster) bool { return have[string(sr.Data)] }))
	if refused != nil {
		return refused
	}
	if _, err := m.takeRun(ctx, fresh, nil, false); err != nil {
		m.sawOther(rs, err)
		return err
	}
	return nil
}

// hubFirstWithin is how long the hubs have to answer before a version handed
// over is taken without them.
const hubFirstWithin = 3 * time.Second

// hubFirst gives the versions of rs that an admin key alone signed, and that
// would be taken from here, to the hubs, all at once, and returns what is left
// to take: nothing of them when one says no, with why. What another took
// comes with the next sync.
//
// A stolen computer could else give this kakel one version at home, and the
// hub another. Neither follows the other, so this kakel would be cut off from
// a hub that is alive. The hub takes one version of each number, and whoever
// asks it first holds that one. A relay that is no hub is asked only where the
// network has no hub: a stolen computer may have added any number of them.
// With none that answers it is as before: kakels at home go on without a hub.
func (m *Member) hubFirst(ctx context.Context, rs []network.SignedRoster) ([]network.SignedRoster, error) {
	// plain are the first of rs that follow r.
	plain := func(r *network.Roster) (out []network.SignedRoster) {
		for _, sr := range rs {
			next, err := network.Verify(r, sr)
			if err != nil && len(out) == 0 {
				continue
			}
			// The hub's yes settles it only when it is that hub's.
			if err != nil || r.IsRecoveryKey(sr.Signer) || network.Consented(r, next, sr.Yes) ||
				network.CheckOwn(r, next, sr) != nil || !network.SettledHubs(r, next, sr, nil) {
				break
			}
			r, out = next, append(out, sr)
		}
		return out
	}
	r, err := m.Roster()
	if err != nil || len(plain(r)) == 0 || m.codeSettles(r, rs) {
		return rs, nil
	}
	ctx, cancel := context.WithTimeout(ctx, hubFirstWithin)
	defer cancel()
	// What the hubs hold already is taken first: it may be these.
	var answer []network.Relay
	for _, w := range m.readWider(ctx, askedFirst(r.Relays), r.Version) {
		if w.err != nil {
			continue
		}
		if _, _, err := m.keepPulled(w.pull, w.rl.Pin); err == nil {
			answer = append(answer, w.rl)
		} else {
			// It went another way: it has no say in what follows here.
			log.Printf("network: the hub at %s isn't asked about a roster handed over: %v", w.rl.Where(), err)
		}
	}
	if r, err = m.Roster(); err != nil {
		return rs, nil
	}
	ask := plain(r)
	if len(ask) == 0 || len(answer) == 0 {
		return rs, nil
	}
	said := make([]error, len(answer))
	var wg sync.WaitGroup
	for i, rl := range answer {
		c := m.clientAs(rl, m.keys().Device)
		wg.Go(func() {
			defer c.Close()
			_, err := c.PushRosters(ctx, relay.RosterPush{Base: r.Version, Rosters: ask})
			var ref *relay.NetRefusedError
			if errors.As(err, &ref) && ref.Newest < r.Version {
				// It is only behind, which is no No: it gets what it lacks
				// first. One that holds nothing gets it at the next sync.
				var lacks []network.SignedRoster
				if lacks, err = m.Store.Rosters(ref.Newest); err == nil && ref.Newest > 0 {
					_, err = c.PushRosters(ctx, relay.RosterPush{Base: ref.Newest, Rosters: append(lacks, ask...)})
				}
			}
			said[i] = err
		})
	}
	wg.Wait()
	var no error
	for i, err := range said {
		var ref *relay.NetRefusedError
		if no == nil && errors.As(err, &ref) {
			no = fmt.Errorf("a roster handed over isn't taken, as the hub at %s doesn't take it: %w", answer[i].Where(), err)
		}
	}
	if no == nil {
		return rs, nil
	}
	at := slices.IndexFunc(rs, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, ask[0].Data) })
	left := slices.Delete(slices.Clone(rs), at, at+len(ask))
	if slices.ContainsFunc(left, func(sr network.SignedRoster) bool { return r.IsRecoveryKey(sr.Signer) }) {
		// What the sheet signed counts all the same.
		log.Printf("network: %v", no)
		return left, nil
	}
	return nil, no
}

// codeSettles reports whether the recovery code signed one of rs that this
// kakel, which holds r, doesn't hold: that one counts whatever a hub says.
func (m *Member) codeSettles(r *network.Roster, rs []network.SignedRoster) bool {
	if _, run, err := m.Store.RecoveryFork(rs...); err == nil && run != nil {
		return true
	}
	at := slices.IndexFunc(rs, func(sr network.SignedRoster) bool { v, err := sr.Version(); return err == nil && v == r.Version+1 })
	if at < 0 {
		return false
	}
	_, settled, _ := network.OpenRun(r, rs[at:])
	return settled > 0
}

// askedFirst are the hubs of rls, or all of rls when none of them is one.
func askedFirst(rls []network.Relay) []network.Relay {
	if hubs := slices.DeleteFunc(slices.Clone(rls), func(rl network.Relay) bool { return rl.Hub == nil }); len(hubs) > 0 {
		return hubs
	}
	return rls
}

// hubsBefore is rls with the hubs first, each in the order it was in. An
// relay that stalls, and that somebody put first, then keeps this kakel from
// no hub.
func hubsBefore(rls []network.Relay) []network.Relay {
	out := slices.Clone(rls)
	slices.SortStableFunc(out, func(a, b network.Relay) int {
		switch {
		case a.Hub != nil && b.Hub == nil:
			return -1
		case a.Hub == nil && b.Hub != nil:
			return 1
		}
		return 0
	})
	return out
}
