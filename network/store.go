package network

import (
	"bytes"
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/kakel/internal/newfile"
)

// Store errors.
var (
	ErrOlder = errors.New("network: the store holds a newer copy")
)

// Store is a kakel's local copy of its network, kept on disk so it
// works when no relay answers.
//
// It checks the roster chain itself: the first version comes in by
// StartRoster, as a roster the kakel already trusts, and every version
// after by PutRoster, which verifies it against the newest held. Records
// it checks only for going back: open them with OpenRecord before
// putting them here. Every file is written whole with internal/newfile under a
// name nothing else has, and the copy it replaces is removed after. So
// a kakel that stops half way leaves the old copy or the new one,
// never half of one.
//
// The layout under the directory:
//
//	roster/<version>.json      every roster version since the first trusted, and those
//	                           before it PutEarlier filled in, as signed
//	records/<id>~<seq>.json    the newest sealed copy of each record
//	heads/<writer>~<seq>.json  the newest signed head of each writer
//	keys/<epoch>~<seq>.json    the data key of an epoch, wrapped for this kakel
//	vouch/vouch~<seq>.json     the recovery code's vouch (RecoveryCode.Vouch)
//	outbox/<seq>.json          sealed edits not yet sent to every relay
//	outsent/<relay>~<seq>.json for each relay, the revision of each record
//	                           in the outbox it took already (OutboxFor)
//	invites/<id>.json          invites this kakel made, until they are answered or run out
//	invites/<id>.used          what came for it, once something did (Enrol)
//	lock, lock.next            who writes now, and what changed (storelock.go)
//
// Several processes may have one store open: each write is checked and made
// with the store's lock held. A kakel from before there was one doesn't take
// it. It cannot damage the store, but may lose a write to another.
type Store struct {
	dir string
	mu  sync.Mutex
	seq uint64
	// folders are what the folders whose files are named by a sequence
	// number hold, by folder (folder).
	folders map[string]*folder
	// hold is the store's lock while this store holds it, and stuck says the
	// last read that wanted it waited for nothing.
	hold  *holding
	stuck bool
	// chained are the roster versions the last chain read, by version, so
	// the next one checks only what changed on disk.
	chained map[uint64]chainedRoster
	// top is the newest version that chain held, 0 for none, and topAt
	// when it was read: what Roster answers with (newestRoster).
	top   uint64
	topAt time.Time
	// onRoster is what OnRoster set, nil for nothing.
	onRoster func()
}

// OnRoster has f called each time PutRoster has kept a version, before it
// returns: what a new roster forbids can end at once, however long what
// brought it goes on. f may read the store. A nil f calls nothing.
func (s *Store) OnRoster(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onRoster = f
}

// chainedRoster is a roster version read from the store and checked: raw is
// its file, as it was read, and after the hash of the version it was
// verified against, nil for the first of the chain, which is only opened.
type chainedRoster struct {
	raw    []byte
	after  []byte
	signed SignedRoster
	roster *Roster
}

// wholeChainEvery is how often Roster reads every version again, though
// the newest is the same, to find one that was damaged on disk.
const wholeChainEvery = time.Minute

// The store's folders.
const (
	dirRoster  = "roster"
	dirRecords = "records"
	dirHeads   = "heads"
	dirKeys    = "keys"
	dirOutbox  = "outbox"
	dirInvites = "invites"
	dirVouch   = "vouch"
	dirOutSent = "outsent"
)

// OpenStore opens the store in dir, making its folders when missing.
func OpenStore(dir string) (*Store, error) {
	s := &Store{dir: dir, folders: map[string]*folder{}}
	for _, d := range []string{dirRoster, dirRecords, dirHeads, dirKeys, dirOutbox, dirInvites, dirVouch, dirOutSent} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return nil, fmt.Errorf("network: make the store: %w", err)
		}
	}
	for _, d := range []string{dirRecords, dirHeads, dirKeys, dirOutbox, dirVouch, dirOutSent} {
		names, err := s.names(d)
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			if _, seq, ok := splitSeq(n); ok {
				s.seq = max(s.seq, seq)
			}
		}
	}
	// What a kakel that stopped in the middle of PutRun left.
	if vs, err := s.rosterVersions(); err == nil && len(vs) > 0 {
		if all, err := s.allRosterVersions(); err == nil && len(all) > len(vs) {
			s.mu.Lock()
			err := s.held(func() error {
				if vs, err = s.rosterVersions(); err != nil {
					return err
				}
				return s.sweepRosters(vs[len(vs)-1])
			})
			s.mu.Unlock()
			if err != nil {
				return nil, fmt.Errorf("network: tidy the store: %w", err)
			}
		}
	}
	return s, nil
}

// names lists the files in one of the store's folders, leaving out the
// hidden ones newfile writes on the way.
func (s *Store) names(d string) ([]string, error) {
	es, err := s.list(d)
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.name
	}
	return out, err
}

// list is names, with what the system says of each.
func (s *Store) list(d string) ([]entry, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, d))
	if err != nil {
		return nil, fmt.Errorf("network: read the store: %w", err)
	}
	var out []entry
	for _, e := range entries {
		n := e.Name()
		if e.Type().IsRegular() && !strings.HasPrefix(n, ".") && strings.HasSuffix(n, ".json") {
			out = append(out, entry{strings.TrimSuffix(n, ".json"), e})
		}
	}
	return out, nil
}

// splitSeq reads "<key>~<seq>" or "<seq>".
func splitSeq(name string) (key string, seq uint64, ok bool) {
	key, num, found := strings.Cut(name, "~")
	if !found {
		key, num = "", name
	}
	seq, err := strconv.ParseUint(num, 10, 64)
	return key, seq, err == nil
}

func (s *Store) path(d, name string) string { return filepath.Join(s.dir, d, name+".json") }

func (s *Store) read(d, name string, v any) error {
	raw, err := os.ReadFile(s.path(d, name))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("network: %s/%s in the store: %w", d, name, err)
	}
	return nil
}

func (s *Store) write(d, name string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("network: encode %s/%s: %w", d, name, err)
	}
	return newfile.Write(s.path(d, name), raw, 0o600)
}

// rosterName writes a version so names sort in version order.
func rosterName(v uint64) string { return fmt.Sprintf("%020d", v) }

// rosterVersions lists the roster versions held, lowest first. What comes
// after a gap isn't held: PutRun writes the lowest last, so it was cut short.
func (s *Store) rosterVersions() ([]uint64, error) {
	vs, err := s.allRosterVersions()
	for i := 1; i < len(vs); i++ {
		if vs[i] != vs[i-1]+1 {
			return vs[:i], err
		}
	}
	return vs, err
}

// allRosterVersions lists the versions there are files of.
func (s *Store) allRosterVersions() ([]uint64, error) {
	names, err := s.names(dirRoster)
	if err != nil {
		return nil, err
	}
	var vs []uint64
	for _, n := range names {
		if v, err := strconv.ParseUint(n, 10, 64); err == nil {
			vs = append(vs, v)
		}
	}
	slices.Sort(vs)
	return vs, nil
}

// ErrNoRoster says the store holds no roster yet: start it with
// StartRoster.
var ErrNoRoster = errors.New("network: the store holds no roster yet")

// errUnsound says a version in the store doesn't follow the one before it.
// Another process may just be putting others in their place, so it is read
// once more with the lock held (reading).
var errUnsound = errors.New("network: the roster in the store is damaged")

// chain reads every roster version held, lowest first, and verifies
// each against the one before. The lowest is the one StartRoster took.
//
// Every file is read every time. One with the same bytes as last time,
// after the same version as last time, was verified then and isn't
// verified again. What it returns is kept for the next time: the callers
// only read it, and those in this file hand out copies, but Chain.
func (s *Store) chain() (signed []SignedRoster, rosters []*Roster, err error) {
	// Another process may take versions away that lost a fork.
	err = s.reading(func() error { signed, rosters, err = s.readChain(); return err })
	return signed, rosters, err
}

// chainAgain is chain for who asks at every change: it costs little however
// many versions there are, as the files are read again only when another
// version is the newest, or after wholeChainEvery (newestRoster). Each version
// names the one before by its hash, so the same newest has the same before it.
func (s *Store) chainAgain() (signed []SignedRoster, rosters []*Roster, err error) {
	if _, ok := s.newestRoster(); !ok {
		return s.chain()
	}
	low := s.top
	for _, ok := s.chained[low-1]; ok; _, ok = s.chained[low-1] {
		low--
	}
	// Another process may have filled in one before the first.
	if _, err := os.Lstat(s.path(dirRoster, rosterName(low-1))); !errors.Is(err, fs.ErrNotExist) {
		return s.chain()
	}
	for v := low; v <= s.top; v++ {
		signed, rosters = append(signed, s.chained[v].signed), append(rosters, s.chained[v].roster)
	}
	return signed, rosters, nil
}

func (s *Store) readChain() ([]SignedRoster, []*Roster, error) {
	old := s.chained
	// An error leaves nothing to go by: the next one checks it all.
	s.chained, s.top = nil, 0
	vs, err := s.rosterVersions()
	if err != nil {
		return nil, nil, err
	}
	var signed []SignedRoster
	var rosters []*Roster
	chained := make(map[uint64]chainedRoster, len(vs))
	for i, v := range vs {
		raw, err := os.ReadFile(s.path(dirRoster, rosterName(v)))
		if err != nil {
			return nil, nil, err
		}
		var after []byte
		if i > 0 {
			after = rosters[i-1].hash
		}
		c, ok := old[v]
		if !ok || !bytes.Equal(c.raw, raw) || !bytes.Equal(c.after, after) {
			c = chainedRoster{raw: raw, after: after}
			if err := json.Unmarshal(raw, &c.signed); err != nil {
				return nil, nil, fmt.Errorf("network: %s/%s in the store: %w", dirRoster, rosterName(v), err)
			}
			if i == 0 {
				c.roster, err = c.signed.open()
			} else {
				c.roster, err = Verify(rosters[i-1], c.signed)
			}
			if err == nil && c.roster.Version != v {
				err = ErrMalformed
			}
			if err != nil {
				return nil, nil, fmt.Errorf("%w: version %d: %w", errUnsound, v, err)
			}
		}
		chained[v] = c
		signed = append(signed, c.signed)
		rosters = append(rosters, c.roster)
	}
	s.chained = chained
	if len(vs) > 0 {
		s.top, s.topAt = vs[len(vs)-1], time.Now()
	}
	return signed, rosters, nil
}

// newestRoster is the newest roster version held, as chain last checked
// it, and false when chain has to be asked: the newest file isn't the one
// it read, byte for byte, there is a version after it, or chain was last
// asked wholeChainEvery ago. So it costs the same however many versions
// there are, and a version that arrived a moment ago is never missed, as
// each one's file is named by its height and a fork ends on another file.
func (s *Store) newestRoster() (chainedRoster, bool) {
	c, ok := s.chained[s.top]
	if s.top == 0 || !ok || time.Since(s.topAt) >= wholeChainEvery {
		return chainedRoster{}, false
	}
	if _, err := os.Lstat(s.path(dirRoster, rosterName(s.top+1))); !errors.Is(err, fs.ErrNotExist) {
		return chainedRoster{}, false
	}
	raw, err := os.ReadFile(s.path(dirRoster, rosterName(s.top)))
	if err != nil || !bytes.Equal(raw, c.raw) {
		return chainedRoster{}, false
	}
	return c, true
}

// Roster returns the newest roster version held, checked along the
// chain from the first, or nil when the store holds none. What it returns
// is the caller's own.
func (s *Store) Roster() (*Roster, SignedRoster, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.newestRoster(); ok {
		return c.roster.clone(), c.signed.clone(), nil
	}
	signed, rosters, err := s.chain()
	if err != nil || len(rosters) == 0 {
		return nil, SignedRoster{}, err
	}
	return rosters[len(rosters)-1].clone(), signed[len(signed)-1].clone(), nil
}

// RosterOf returns the newest roster version held of epoch, to unwrap
// that epoch's data key with, and false when the chain held has none.
func (s *Store) RosterOf(epoch uint64) (*Roster, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, rosters, err := s.chain()
	if err != nil {
		return nil, false, err
	}
	for i := len(rosters) - 1; i >= 0; i-- {
		if rosters[i].Epoch == epoch {
			return rosters[i].clone(), true, nil
		}
	}
	return nil, false, nil
}

// History returns every roster version held, checked along the chain,
// lowest first. A record written by a device that has left opens only
// with a version that still lists it.
func (s *Store) History() ([]*Roster, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, rosters, err := s.chain()
	for i, r := range rosters {
		rosters[i] = r.clone()
	}
	return rosters, err
}

// Chain returns every roster version held, lowest first, signed and opened.
// They are the store's own, so that asking costs little however many there
// are: the caller only reads them.
func (s *Store) Chain() ([]SignedRoster, []*Roster, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.chainAgain()
}

// Rosters returns the versions held after the version given, in order:
// what a kakel that is behind needs, for Advance.
func (s *Store) Rosters(after uint64) ([]SignedRoster, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	signed, rosters, err := s.chain()
	if err != nil {
		return nil, err
	}
	var out []SignedRoster
	for i, r := range rosters {
		if r.Version > after {
			out = append(out, signed[i].clone())
		}
	}
	return out, nil
}

// RosterAt is when this kakel came to hold the version v, as its file says:
// the zero time when it holds none.
func (s *Store) RosterAt(v uint64) time.Time {
	fi, err := os.Stat(s.path(dirRoster, rosterName(v)))
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

// StartRoster puts the first roster in an empty store: one the kakel
// already trusts, as Trust, Recover or Sign handed it back. trusted is
// that roster, and sr its signed form. Once a roster is held, a second
// call with the same one is fine and any other is refused.
func (s *Store) StartRoster(sr SignedRoster, trusted *Roster) error {
	sum := sha256.Sum256(sr.Data)
	if trusted == nil || !bytes.Equal(trusted.hash, sum[:]) {
		return ErrUntrusted
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held(func() error {
		signed, _, err := s.chain()
		if err != nil {
			return err
		}
		if len(signed) > 0 {
			if len(signed) == 1 && bytes.Equal(signed[0].Data, sr.Data) {
				return nil
			}
			return errors.New("network: the store holds a roster already")
		}
		return s.write(dirRoster, rosterName(trusted.Version), sr)
	})
}

// PutRoster keeps a roster version. One exactly above the newest held
// must pass Verify against it; one further up is refused with
// ErrRosterGap, as the versions between are needed first. The same
// version again is fine at the top, and refused with ErrOlder below it.
//
// Another version at a height held is refused with ErrRosterFork,
// unless it wins by Fork: signed by the recovery key, and dropping no
// version the recovery key signed (see CheckDrop). Then it replaces the
// version held and drops every version above it, which followed the
// loser.
func (s *Store) PutRoster(sr SignedRoster) error { return s.PutRosterIf(sr, nil) }

// PutRosterIf is PutRoster, asking gate, when not nil, about a version on
// top of the newest held before it is kept. One that wins a fork isn't
// asked about: the recovery code signed it, which settles it.
func (s *Store) PutRosterIf(sr SignedRoster, gate HubGate) error {
	r, err := sr.open()
	if err != nil {
		return err
	}
	s.mu.Lock()
	err = s.held(func() error { return s.putRoster(sr, r, gate) })
	on := s.onRoster
	s.mu.Unlock()
	if err == nil && on != nil {
		on()
	}
	return err
}

// putRoster is PutRoster with mu and the store's lock held, for sr opened as r.
func (s *Store) putRoster(sr SignedRoster, r *Roster, gate HubGate) error {
	if c, ok := s.newestRoster(); ok {
		switch {
		case r.Version == s.top+1:
			return s.appendRoster(c.roster, sr, gate)
		case !s.holds(r, sr):
		case r.Version == s.top:
			return nil
		default:
			return ErrOlder
		}
	}
	signed, rosters, err := s.chain()
	if err != nil {
		return err
	}
	if len(rosters) == 0 {
		return ErrNoRoster
	}
	first, top := rosters[0], rosters[len(rosters)-1]
	switch {
	case r.Version > top.Version+1:
		return ErrRosterGap
	case r.Version == top.Version+1:
		next, err := Verify(top, sr)
		if err != nil {
			return err
		}
		if gate != nil {
			if err := gate(top, next, sr); err != nil {
				return err
			}
		}
		return s.write(dirRoster, rosterName(r.Version), sr.withYes(top, next))
	case r.Version < first.Version:
		return ErrOlder
	}
	i := int(r.Version - first.Version)
	if bytes.Equal(signed[i].Data, sr.Data) {
		if i > 0 && signed[i].Yes == nil && Consented(rosters[i-1], rosters[i], sr.Yes) {
			// Held without the old hub's yes: those it is handed to need it.
			raw, err := json.Marshal(sr)
			if err != nil {
				return fmt.Errorf("network: encode a roster version: %w", err)
			}
			if err := newfile.Replace(s.path(dirRoster, rosterName(r.Version)), raw, 0o600); err != nil {
				return err
			}
			// Read again: the versions after it are the same (chain).
			s.top = 0
		}
		if i == len(signed)-1 {
			return nil
		}
		return ErrOlder
	}
	if i == 0 {
		// The first version held has nothing before it to settle a
		// fork with.
		return ErrRosterFork
	}
	won, err := Fork(rosters[i-1], signed[i:], sr)
	if err != nil {
		return err
	}
	// Drop the loser and what followed it, from the top down, so a
	// kakel that stops half way still holds a chain.
	for j := len(rosters) - 1; j >= i; j-- {
		if err := newfile.Remove(s.path(dirRoster, rosterName(rosters[j].Version))); err != nil {
			return fmt.Errorf("network: drop a roster version that lost: %w", err)
		}
	}
	return s.write(dirRoster, rosterName(r.Version), sr.withYes(rosters[i-1], won))
}

// holds reports whether sr, opened as r, is held as it is, as the last chain
// read it. One with a hub's yes that the version held lacks isn't.
func (s *Store) holds(r *Roster, sr SignedRoster) bool {
	c, ok := s.chained[r.Version]
	return ok && bytes.Equal(c.signed.Data, sr.Data) && (sr.Yes == nil || c.signed.Yes != nil)
}

// appendRoster keeps sr, which is to follow top, the newest held. It reads no
// other file: somebody who signs without pause has a kakel take thousands of
// versions at once, and each would cost as much as all before it.
func (s *Store) appendRoster(top *Roster, sr SignedRoster, gate HubGate) error {
	next, err := Verify(top, sr)
	if err != nil {
		return err
	}
	if gate != nil {
		if err := gate(top, next, sr); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(sr.withYes(top, next))
	if err != nil {
		return fmt.Errorf("network: encode a roster version: %w", err)
	}
	c := chainedRoster{raw: raw, after: top.hash, roster: next}
	if err := json.Unmarshal(raw, &c.signed); err != nil {
		return fmt.Errorf("network: read a roster version back: %w", err)
	}
	if err := newfile.Write(s.path(dirRoster, rosterName(next.Version)), raw, 0o600); err != nil {
		return err
	}
	s.chained[next.Version], s.top = c, next.Version
	return nil
}

// PutEarlier keeps the version just before the first held. A kakel
// that joined late starts its chain at the version its invite trusted;
// a relay that lost its roster takes the chain back only from the
// network's first version, or from the one the recovery code vouched
// for, so sync fills the versions before in from the relay. sr must be
// the version the first held names as Prev, and the first held must
// follow it (Verify): anything else is refused with ErrUntrusted, and
// the chain held stays as it was.
func (s *Store) PutEarlier(sr SignedRoster) error {
	r, err := sr.open()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held(func() error { return s.putEarlier(sr, r) })
}

func (s *Store) putEarlier(sr SignedRoster, r *Roster) error {
	if _, held := s.chained[r.Version]; held {
		if _, ok := s.newestRoster(); ok {
			return ErrUntrusted
		}
	}
	signed, rosters, err := s.chain()
	if err != nil {
		return err
	}
	if len(rosters) == 0 {
		return ErrNoRoster
	}
	first := rosters[0]
	if first.Version <= 1 || r.Version != first.Version-1 || !bytes.Equal(r.hash, first.Prev) {
		return ErrUntrusted
	}
	if _, err := Verify(r, signed[0]); err != nil {
		return fmt.Errorf("%w: %w", ErrUntrusted, err)
	}
	if sr.Yes != nil && len(sr.Yes.Cert)+len(sr.Yes.Sig) > 2*mostYesCert {
		sr.Yes = nil
	}
	return s.write(dirRoster, rosterName(r.Version), sr)
}

// RecoveryVouch is the recovery code's signature over one roster
// version's hash, kept so a kakel that recovers can start from it.
type RecoveryVouch struct {
	Version uint64 `json:"version"`
	Sig     []byte `json:"sig"`
}

// PutVouch keeps the recovery code's vouch for the roster version
// given, after checking it was made with that version's recovery key
// over its hash. The version must be held; one that is not is refused
// with ErrUntrusted. A vouch for an older version than the one held is
// refused with ErrOlder.
func (s *Store) PutVouch(version uint64, sig []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held(func() error { return s.putVouch(version, sig) })
}

func (s *Store) putVouch(version uint64, sig []byte) error {
	_, rosters, err := s.chain()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(rosters, func(r *Roster) bool { return r.Version == version })
	if i < 0 {
		return ErrUntrusted
	}
	r := rosters[i]
	if CheckVouch(r, sig) != nil {
		return ErrForged
	}
	held, ok, err := s.vouch()
	if err != nil {
		return err
	}
	if ok && version < held.Version {
		return ErrOlder
	}
	return s.writeNext(dirVouch, "vouch", RecoveryVouch{Version: version, Sig: sig})
}

// Vouch returns the vouch held, and false when there is none.
func (s *Store) Vouch() (v RecoveryVouch, ok bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.reading(func() error { v, ok, err = s.vouch(); return err })
	return v, ok, err
}

func (s *Store) vouch() (RecoveryVouch, bool, error) {
	name, ok, err := s.newest(dirVouch, "vouch")
	if err != nil || !ok {
		return RecoveryVouch{}, false, err
	}
	var v RecoveryVouch
	return v, true, s.read(dirVouch, name, &v)
}

// Record returns the copy held of a record, and false when none is.
func (s *Store) Record(id string) (sl Sealed, ok bool, err error) {
	if !ValidID(id) {
		return Sealed{}, false, ErrMalformed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.reading(func() error { sl, ok, err = s.heldRecord(id); return err })
	return sl.clone(), ok, err
}

// Records returns the copy held of every record, by ID.
func (s *Store) Records() (out []Sealed, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.reading(func() error {
		out, err = newestEach(s, dirRecords, func(f *folder) map[string]Sealed { return f.sealed }, Sealed.clone)
		return err
	})
	return out, err
}

// RecordsOf returns the copy held of every record of kind, by ID.
func (s *Store) RecordsOf(kind string) (out []Sealed, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.reading(func() error { out, err = s.recordsOf(kind); return err })
	return out, err
}

func (s *Store) recordsOf(kind string) ([]Sealed, error) {
	f, err := s.folder(dirRecords)
	if err != nil {
		return nil, err
	}
	var out []Sealed
	for key, seqs := range f.seqs {
		sl, err := fromFile(s, dirRecords, f, seqName(key, seqs[len(seqs)-1]), f.sealed)
		if err != nil {
			return nil, err
		}
		if sl.Kind == kind {
			out = append(out, sl.clone())
		}
	}
	slices.SortFunc(out, func(a, b Sealed) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

// PutRecord keeps a record that won over the copy held (see Newer). A
// lower revision than the copy held is refused with ErrOlder, and
// another kind than the copy held has with ErrMoved. The same revision
// is let through: a tie decided by Newer, or one sealed again under a
// new epoch.
func (s *Store) PutRecord(sl Sealed) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held(func() error { return s.putRecord(sl) })
}

// Edit makes an edit of the record id: next gets the copy held, false for
// none, and returns the one to keep over it, which goes in the outbox too.
// No other process changes the record meanwhile, so two edits made at once
// are each made on the other's, never over it. next must not use the store.
func (s *Store) Edit(id string, next func(held Sealed, ok bool) (Sealed, error)) (Sealed, error) {
	if !ValidID(id) {
		return Sealed{}, ErrMalformed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var sl Sealed
	err := s.held(func() error {
		held, ok, err := s.heldRecord(id)
		if err != nil {
			return err
		}
		if sl, err = next(held.clone(), ok); err != nil {
			return err
		}
		if err := s.putRecord(sl); err != nil {
			return err
		}
		return s.writeNext(dirOutbox, "", sl)
	})
	if err != nil {
		return Sealed{}, err
	}
	return sl, nil
}

func (s *Store) putRecord(sl Sealed) error {
	if err := s.mayPut(sl); err != nil {
		return err
	}
	return s.writeNext(dirRecords, sl.ID, sl)
}

// mayPut says why PutRecord refuses sl, nil when it doesn't.
func (s *Store) mayPut(sl Sealed) error {
	if !ValidID(sl.ID) {
		return ErrMalformed
	}
	held, ok, err := s.heldRecord(sl.ID)
	if err != nil || !ok {
		return err
	}
	if sl.Kind != held.Kind {
		return ErrMoved
	}
	if sl.Revision < held.Revision {
		return ErrOlder
	}
	return nil
}

// GiveWay keeps sl as the copy held even at a lower revision than the
// copy held has: the relay's copy, after this kakel's own edits, never
// sent, lost a clash to it (see LaterEdit). The record's edits leave the
// outbox. over is the signature of the copy held when that was decided,
// empty for none: when another is held by now, as another process made an
// edit, nothing is changed, and it fails with ErrChanged. Another kind than
// the copy held has is refused with ErrMoved.
func (s *Store) GiveWay(sl Sealed, over []byte) error {
	return s.settle(sl, over, func() error {
		return s.dropEdits(sl.ID, func(uint64, Sealed) bool { return true })
	})
}

// settle keeps sl as the copy held over the one with the signature over,
// whatever their revisions, and then runs also.
func (s *Store) settle(sl Sealed, over []byte, also func() error) error {
	if !ValidID(sl.ID) {
		return ErrMalformed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held(func() error {
		held, ok, err := s.heldRecord(sl.ID)
		if err != nil {
			return err
		}
		if ok && sl.Kind != held.Kind {
			return ErrMoved
		}
		if err := s.isStill(sl.ID, over); err != nil {
			return err
		}
		if err := s.writeNext(dirRecords, sl.ID, sl); err != nil {
			return err
		}
		return also()
	})
}

// Heads returns the newest signed head held of each writer.
func (s *Store) Heads() (out []SignedHead, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.reading(func() error {
		out, err = newestEach(s, dirHeads, func(f *folder) map[string]SignedHead { return f.heads }, SignedHead.clone)
		return err
	})
	return out, err
}

// PutHead keeps a writer's head, checked with OpenHead. One with a Seq
// not above the head held is refused with ErrHeadOld.
func (s *Store) PutHead(sh SignedHead) error {
	h, err := decodeHead(sh.Data)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Most heads a relay hands over are held already.
	var held uint64
	err = s.reading(func() error { held, err = s.heldHeadSeq(h.Writer); return err })
	if err == nil && h.Seq <= held {
		return ErrHeadOld
	}
	return s.held(func() error {
		held, err := s.heldHeadSeq(h.Writer)
		if err != nil {
			return err
		}
		if h.Seq <= held {
			return ErrHeadOld
		}
		if err := s.writeNext(dirHeads, h.Writer, sh); err != nil {
			return err
		}
		if name, ok, err := s.newest(dirHeads, h.Writer); err == nil && ok {
			s.folders[dirHeads].headSeqs[name] = h.Seq
		}
		return nil
	})
}

// PutWrappedKey keeps the data key of r's epoch, wrapped for this
// kakel's box key, once it unwraps with box and matches r's KeyCheck
// (see UnwrapDataKey); one that does not is refused. A key held for
// the epoch that matches stays; one that does not, from before the
// check or damaged on disk, is replaced.
func (s *Store) PutWrappedKey(r *Roster, wrapped []byte, box *ecdh.PrivateKey) error {
	if _, err := UnwrapDataKey(r, wrapped, box); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held(func() error {
		epoch := strconv.FormatUint(r.Epoch, 10)
		name, ok, err := s.newest(dirKeys, epoch)
		if err != nil {
			return err
		}
		if ok {
			var held []byte
			if err := s.read(dirKeys, name, &held); err == nil {
				if _, err := UnwrapDataKey(r, held, box); err == nil {
					return nil
				}
			}
		}
		return s.writeNext(dirKeys, epoch, wrapped)
	})
}

// WrappedKeys returns the newest wrapped data key held for each epoch.
func (s *Store) WrappedKeys() (map[uint64][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wrappedKeys()
}

func (s *Store) wrappedKeys() (out map[uint64][]byte, err error) {
	err = s.reading(func() error { out, err = s.readWrappedKeys(); return err })
	return out, err
}

func (s *Store) readWrappedKeys() (map[uint64][]byte, error) {
	names, err := s.names(dirKeys)
	if err != nil {
		return nil, err
	}
	best := map[uint64]uint64{}
	for _, n := range names {
		k, seq, ok := splitSeq(n)
		if !ok {
			continue
		}
		epoch, err := strconv.ParseUint(k, 10, 64)
		if err != nil {
			continue
		}
		if old, held := best[epoch]; !held || seq > old {
			best[epoch] = seq
		}
	}
	out := map[uint64][]byte{}
	for epoch, seq := range best {
		var w []byte
		if err := s.read(dirKeys, strconv.FormatUint(epoch, 10)+"~"+strconv.FormatUint(seq, 10), &w); err != nil {
			return nil, err
		}
		out[epoch] = w
	}
	return out, nil
}

// Keyring unwraps the data keys held with this kakel's box key. Each
// must match the KeyCheck of its epoch in the roster chain held; a key
// for an epoch the chain does not reach back to, or one that does not
// match, is left out.
func (s *Store) Keyring(box *ecdh.PrivateKey) (Keyring, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, rosters, err := s.chainAgain()
	if err != nil {
		return nil, err
	}
	if len(rosters) == 0 {
		return nil, ErrNoRoster
	}
	checks := map[uint64][]byte{}
	for _, r := range rosters {
		checks[r.Epoch] = r.KeyCheck
	}
	wrapped, err := s.wrappedKeys()
	if err != nil {
		return nil, err
	}
	network := rosters[0].Network
	keys := Keyring{}
	for epoch, w := range wrapped {
		check, ok := checks[epoch]
		if !ok {
			continue
		}
		if k, err := unwrap(network, epoch, check, w, box); err == nil {
			keys[epoch] = k
		}
	}
	return keys, nil
}

// Queue puts an edit in the outbox, to send when a relay answers.
func (s *Store) Queue(sl Sealed) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held(func() error { return s.writeNext(dirOutbox, "", sl) })
}

// Settle keeps sl, this kakel's edit that won a clash, signed again one
// revision above the relay's copy, as the copy held, even at a lower
// revision than the copy held has. It puts sl in the outbox in place of
// every edit of its record waiting, so the one left waiting is one
// revision above the copy it goes on. over is as GiveWay's. Another kind
// than the copy held has is refused with ErrMoved.
func (s *Store) Settle(sl Sealed, over []byte) error {
	return s.settle(sl, over, func() error {
		// The new edit goes in first: a crash after leaves the old ones as
		// well, never none.
		if err := s.writeNext(dirOutbox, "", sl); err != nil {
			return err
		}
		keep := s.seq
		return s.dropEdits(sl.ID, func(seq uint64, _ Sealed) bool { return seq != keep })
	})
}

// Each relay in the roster gets every edit: the outbox holds an edit
// until every relay the newest roster lists took it, and notes which
// relays took which revision of each record meanwhile. A relay that was
// away is sent what it missed when it answers again, while the others
// are not sent it twice.

// sentName is the file in outsent of the relay at addr.
func sentName(addr string) string {
	sum := sha256.Sum256([]byte(addr))
	return hex.EncodeToString(sum[:16])
}

// Tidy takes out of the outbox each edit every relay of the newest
// roster took, and forgets what relays took of records no longer in
// it. A relay taken off the roster is waited for no more.
func (s *Store) Tidy() error {
	r, _, err := s.Roster()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held(func() error { return s.tidyLocked(r) })
}

// AddInvite keeps an invite this kakel made, so an enrolment made with
// it can be opened and the invite used once.
func (s *Store) AddInvite(i Invite) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.write(dirInvites, i.ID(), i)
}

// usedInvite is the mark of a used invite: the enrolment that used it, sealed as it
// came, for the user to be asked about again when kakel ended before they answered.
type usedInvite struct {
	At     time.Time `json:"at"`
	Sealed []byte    `json:"sealed"`
}

// HeldInvite is an invite this kakel made that nobody has answered yet. Used says
// that an enrolment came for it (EnrolAgain).
type HeldInvite struct {
	Invite
	Used bool
}

// Invites are the invites held that are good still. Those that ran out go, and
// those that an older kakel left behind once they were used.
func (s *Store) Invites(now time.Time) ([]HeldInvite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids, err := s.names(dirInvites)
	if err != nil {
		return nil, err
	}
	var out []HeldInvite
	var errs []error
	for _, id := range ids {
		i, err := s.invite(id, now)
		if errors.Is(err, ErrInviteUsed) {
			if i, _, err = s.enrolled(id, now); err == nil {
				out = append(out, HeldInvite{Invite: i, Used: true})
				continue
			}
		}
		switch {
		case err == nil:
			out = append(out, HeldInvite{Invite: i})
		case errors.Is(err, ErrInviteUsed), errors.Is(err, ErrInviteExpired):
			errs = append(errs, s.forgetInvite(id))
		default:
			errs = append(errs, err)
		}
	}
	return out, errors.Join(errs...)
}

// ForgetInvite takes an invite away, with its secret, once it is answered, closed or
// run out.
func (s *Store) ForgetInvite(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !ValidID(id) {
		return ErrMalformed
	}
	return s.forgetInvite(id)
}

func (s *Store) forgetInvite(id string) error {
	// The invite first: without it the mark opens nothing.
	for _, p := range []string{s.path(dirInvites, id), s.usedPath(id)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("network: forget an invite: %w", err)
		}
	}
	return nil
}

// EnrolAgain opens once more the enrolment that used the invite id (Enrol), for a
// question that nobody answered before kakel ended. It hands back the enrolment as
// it came too. Another enrolment for the same invite is never taken.
func (s *Store) EnrolAgain(id string, now time.Time) (Enrolment, []byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !ValidID(id) {
		return Enrolment{}, nil, ErrMalformed
	}
	i, sealed, err := s.enrolled(id, now)
	if err != nil {
		return Enrolment{}, nil, err
	}
	e, err := i.OpenEnrolment(sealed, now)
	return e, sealed, err
}

// UsedInvite is the invite id once an enrolment came for it, until that is answered.
func (s *Store) UsedInvite(id string, now time.Time) (Invite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !ValidID(id) {
		return Invite{}, ErrMalformed
	}
	i, _, err := s.enrolled(id, now)
	return i, err
}

// enrolled is the invite id, with the enrolment that used it.
func (s *Store) enrolled(id string, now time.Time) (Invite, []byte, error) {
	var i Invite
	if err := s.read(dirInvites, id, &i); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Invite{}, nil, ErrNotInvite
		}
		return Invite{}, nil, err
	}
	if i.Expired(now) {
		return Invite{}, nil, ErrInviteExpired
	}
	raw, err := os.ReadFile(s.usedPath(id))
	if err != nil {
		return Invite{}, nil, err
	}
	var u usedInvite
	if json.Unmarshal(raw, &u) != nil || len(u.Sealed) == 0 {
		// The mark of an older kakel, which says only when.
		return Invite{}, nil, ErrInviteUsed
	}
	return i, u.Sealed, nil
}

// Invite hands back the invite with the ID given, without using it. It
// refuses an invite that is unknown, expired, or used already.
func (s *Store) Invite(id string, now time.Time) (Invite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.invite(id, now)
}

func (s *Store) invite(id string, now time.Time) (Invite, error) {
	if !ValidID(id) {
		return Invite{}, ErrMalformed
	}
	var i Invite
	if err := s.read(dirInvites, id, &i); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Invite{}, ErrNotInvite
		}
		return Invite{}, err
	}
	if i.Expired(now) {
		return Invite{}, ErrInviteExpired
	}
	if _, err := os.Stat(s.usedPath(id)); err == nil {
		return Invite{}, ErrInviteUsed
	}
	return i, nil
}

func (s *Store) usedPath(id string) string { return filepath.Join(s.dir, dirInvites, id+".used") }

// Enrol opens an enrolment made with the invite of the ID given (see
// Invite.OpenEnrolment), and only then marks the invite used. So an
// enrolment the relay damaged or made up does not burn the invite. The
// mark is a file only one call can make, so two enrolments racing for
// one invite get one yes.
func (s *Store) Enrol(id string, sealed []byte, now time.Time) (Enrolment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.invite(id, now)
	if err != nil {
		return Enrolment{}, err
	}
	e, err := i.OpenEnrolment(sealed, now)
	if err != nil {
		return Enrolment{}, err
	}
	mark, err := json.Marshal(usedInvite{At: now.UTC(), Sealed: sealed})
	if err != nil {
		return Enrolment{}, err
	}
	err = newfile.Write(s.usedPath(id), mark, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return Enrolment{}, ErrInviteUsed
	}
	if err != nil {
		return Enrolment{}, err
	}
	return e, nil
}
