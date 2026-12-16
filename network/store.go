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
	"maps"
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
//	invites/<id>.json          invites this kakel made; <id>.used once used (Enrol)
//
// One process writes a store at a time. A second one cannot damage it,
// but may lose a write to the first.
type Store struct {
	dir string
	mu  sync.Mutex
	seq uint64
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
	s := &Store{dir: dir}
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
			if _, seq, ok := splitSeq(n); ok && seq > s.seq {
				s.seq = seq
			}
		}
	}
	return s, nil
}

// names lists the files in one of the store's folders, leaving out the
// hidden ones newfile writes on the way.
func (s *Store) names(d string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, d))
	if err != nil {
		return nil, fmt.Errorf("network: read the store: %w", err)
	}
	var out []string
	for _, e := range entries {
		n := e.Name()
		if e.Type().IsRegular() && !strings.HasPrefix(n, ".") && strings.HasSuffix(n, ".json") {
			out = append(out, strings.TrimSuffix(n, ".json"))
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

// writeNext writes v as "<key>~<seq>" with the next sequence number,
// moving past numbers another process took, and removes the older
// copies of key. key is empty for the outbox, whose entries are all
// kept.
func (s *Store) writeNext(d, key string, v any) error {
	for range 100 {
		s.seq++
		name := strconv.FormatUint(s.seq, 10)
		if key != "" {
			name = key + "~" + name
		}
		err := s.write(d, name, v)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		if key != "" {
			return s.dropOlder(d, key, s.seq)
		}
		return nil
	}
	return fmt.Errorf("network: no free name in %s", d)
}

// newest finds the newest copy of key in d.
func (s *Store) newest(d, key string) (name string, ok bool, err error) {
	names, err := s.names(d)
	if err != nil {
		return "", false, err
	}
	var best uint64
	for _, n := range names {
		if k, seq, good := splitSeq(n); good && k == key && (!ok || seq > best) {
			name, best, ok = n, seq, true
		}
	}
	return name, ok, nil
}

// dropOlder removes the copies of key older than seq.
func (s *Store) dropOlder(d, key string, seq uint64) error {
	names, err := s.names(d)
	if err != nil {
		return err
	}
	var errs []error
	for _, n := range names {
		if k, q, ok := splitSeq(n); ok && k == key && q < seq {
			if err := os.Remove(s.path(d, n)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// newestEach reads the newest copy of every key in d.
func newestEach[T any](s *Store, d string) ([]T, error) {
	names, err := s.names(d)
	if err != nil {
		return nil, err
	}
	best := map[string]uint64{}
	for _, n := range names {
		if k, seq, ok := splitSeq(n); ok && k != "" && seq >= best[k] {
			best[k] = seq
		}
	}
	keys := slices.Sorted(func(yield func(string) bool) {
		for k := range best {
			if !yield(k) {
				return
			}
		}
	})
	out := make([]T, 0, len(keys))
	for _, k := range keys {
		var v T
		if err := s.read(d, k+"~"+strconv.FormatUint(best[k], 10), &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// rosterName writes a version so names sort in version order.
func rosterName(v uint64) string { return fmt.Sprintf("%020d", v) }

// rosterVersions lists the roster versions held, lowest first.
func (s *Store) rosterVersions() ([]uint64, error) {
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

// chain reads every roster version held, lowest first, and verifies
// each against the one before. The lowest is the one StartRoster took.
//
// Every file is read every time. One with the same bytes as last time,
// after the same version as last time, was verified then and isn't
// verified again. What it returns is kept for the next time: the callers
// in this file only read it, and hand out copies.
func (s *Store) chain() ([]SignedRoster, []*Roster, error) {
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
				return nil, nil, fmt.Errorf("network: roster version %d in the store: %w", v, err)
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
func (s *Store) PutRoster(sr SignedRoster) error {
	r, err := sr.open()
	if err != nil {
		return err
	}
	s.mu.Lock()
	err = s.putRoster(sr, r)
	on := s.onRoster
	s.mu.Unlock()
	if err == nil && on != nil {
		on()
	}
	return err
}

// putRoster is PutRoster with mu held, for sr opened as r.
func (s *Store) putRoster(sr SignedRoster, r *Roster) error {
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
		if _, err := Verify(top, sr); err != nil {
			return err
		}
		return s.write(dirRoster, rosterName(r.Version), sr)
	case r.Version < first.Version:
		return ErrOlder
	}
	i := int(r.Version - first.Version)
	if bytes.Equal(signed[i].Data, sr.Data) {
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
	if _, err := Fork(rosters[i-1], signed[i:], sr); err != nil {
		return err
	}
	// Drop the loser and what followed it, from the top down, so a
	// kakel that stops half way still holds a chain.
	for j := len(rosters) - 1; j >= i; j-- {
		if err := os.Remove(s.path(dirRoster, rosterName(rosters[j].Version))); err != nil {
			return fmt.Errorf("network: drop a roster version that lost: %w", err)
		}
	}
	return s.write(dirRoster, rosterName(r.Version), sr)
}

// RecoveryFork reports whether sr is another version at a height held,
// above the first, signed by the recovery key of the version before it:
// one PutRoster would settle by Fork, dropping the versions held from
// that height up. parent is the version before it.
//
// CheckDrop protects only a kakel that holds the whole chain. So before
// putting such a version, fetch the newest versions from every relay in
// the roster and put those that follow the chain held (#351): PutRoster
// then checks the fork against the longest chain known.
func (s *Store) RecoveryFork(sr SignedRoster) (parent uint64, fork bool, err error) {
	r, err := sr.open()
	if err != nil {
		return 0, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	signed, rosters, err := s.chain()
	if err != nil || len(rosters) == 0 {
		return 0, false, err
	}
	first, top := rosters[0], rosters[len(rosters)-1]
	if r.Version <= first.Version || r.Version > top.Version {
		return 0, false, nil
	}
	i := int(r.Version - first.Version)
	if bytes.Equal(signed[i].Data, sr.Data) {
		return 0, false, nil
	}
	p := rosters[i-1]
	return p.Version, p.IsRecoveryKey(sr.Signer), nil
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
func (s *Store) Vouch() (RecoveryVouch, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.vouch()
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
func (s *Store) Record(id string) (Sealed, bool, error) {
	if !ValidID(id) {
		return Sealed{}, false, ErrMalformed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	name, ok, err := s.newest(dirRecords, id)
	if err != nil || !ok {
		return Sealed{}, false, err
	}
	var sl Sealed
	return sl, true, s.read(dirRecords, name, &sl)
}

// Records returns the copy held of every record, by ID.
func (s *Store) Records() ([]Sealed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return newestEach[Sealed](s, dirRecords)
}

// PutRecord keeps a record that won over the copy held (see Newer). A
// lower revision than the copy held is refused with ErrOlder, and
// another kind than the copy held has with ErrMoved. The same revision
// is let through: a tie decided by Newer, or one sealed again under a
// new epoch.
func (s *Store) PutRecord(sl Sealed) error {
	if !ValidID(sl.ID) {
		return ErrMalformed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	name, ok, err := s.newest(dirRecords, sl.ID)
	if err != nil {
		return err
	}
	if ok {
		var held Sealed
		if err := s.read(dirRecords, name, &held); err != nil {
			return err
		}
		if sl.Kind != held.Kind {
			return ErrMoved
		}
		if sl.Revision < held.Revision {
			return ErrOlder
		}
	}
	return s.writeNext(dirRecords, sl.ID, sl)
}

// GiveWay keeps sl as the copy held even at a lower revision than the
// copy held has: the relay's copy, after this kakel's own edits, never
// sent, lost a clash to it (see LaterEdit). Another kind than the copy
// held has is refused with ErrMoved.
func (s *Store) GiveWay(sl Sealed) error {
	if !ValidID(sl.ID) {
		return ErrMalformed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	name, ok, err := s.newest(dirRecords, sl.ID)
	if err != nil {
		return err
	}
	if ok {
		var held Sealed
		if err := s.read(dirRecords, name, &held); err != nil {
			return err
		}
		if sl.Kind != held.Kind {
			return ErrMoved
		}
	}
	return s.writeNext(dirRecords, sl.ID, sl)
}

// Heads returns the newest signed head held of each writer.
func (s *Store) Heads() ([]SignedHead, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return newestEach[SignedHead](s, dirHeads)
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
	name, ok, err := s.newest(dirHeads, h.Writer)
	if err != nil {
		return err
	}
	if ok {
		var held SignedHead
		if err := s.read(dirHeads, name, &held); err != nil {
			return err
		}
		if old, err := decodeHead(held.Data); err == nil && h.Seq <= old.Seq {
			return ErrHeadOld
		}
	}
	return s.writeNext(dirHeads, h.Writer, sh)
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
}

// WrappedKeys returns the newest wrapped data key held for each epoch.
func (s *Store) WrappedKeys() (map[uint64][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wrappedKeys()
}

func (s *Store) wrappedKeys() (map[uint64][]byte, error) {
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
	_, rosters, err := s.chain()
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
	return s.writeNext(dirOutbox, "", sl)
}

// Outbox returns the edits waiting, oldest first.
func (s *Store) Outbox() ([]Sealed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	names, err := s.outboxNames()
	if err != nil {
		return nil, err
	}
	out := make([]Sealed, 0, len(names))
	for _, n := range names {
		var sl Sealed
		if err := s.read(dirOutbox, n, &sl); err != nil {
			return nil, err
		}
		out = append(out, sl)
	}
	return out, nil
}

func (s *Store) outboxNames() ([]string, error) {
	names, err := s.names(dirOutbox)
	if err != nil {
		return nil, err
	}
	seqOf := func(n string) uint64 { _, q, _ := splitSeq(n); return q }
	names = slices.DeleteFunc(names, func(n string) bool { _, _, ok := splitSeq(n); return !ok })
	slices.SortFunc(names, func(a, b string) int {
		qa, qb := seqOf(a), seqOf(b)
		switch {
		case qa < qb:
			return -1
		case qa > qb:
			return 1
		}
		return 0
	})
	return names, nil
}

// Settle keeps sl, this kakel's edit that won a clash, signed again one
// revision above the relay's copy, as the copy held, even at a lower
// revision than the copy held has. It puts sl in the outbox in place of
// every edit of its record waiting, so the one left waiting is one
// revision above the copy it goes on. Another kind than the copy held
// has is refused with ErrMoved.
func (s *Store) Settle(sl Sealed) error {
	if !ValidID(sl.ID) {
		return ErrMalformed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	name, ok, err := s.newest(dirRecords, sl.ID)
	if err != nil {
		return err
	}
	if ok {
		var held Sealed
		if err := s.read(dirRecords, name, &held); err != nil {
			return err
		}
		if sl.Kind != held.Kind {
			return ErrMoved
		}
	}
	if err := s.writeNext(dirRecords, sl.ID, sl); err != nil {
		return err
	}
	// The new edit goes in first: a crash after leaves the old ones as
	// well, never none.
	if err := s.writeNext(dirOutbox, "", sl); err != nil {
		return err
	}
	keep := strconv.FormatUint(s.seq, 10)
	names, err := s.outboxNames()
	if err != nil {
		return err
	}
	var errs []error
	for _, n := range names {
		if n == keep {
			continue
		}
		var q Sealed
		if err := s.read(dirOutbox, n, &q); err != nil {
			return err
		}
		if q.ID == sl.ID {
			if err := os.Remove(s.path(dirOutbox, n)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// Sent takes an edit out of the outbox for every relay: every entry
// for its ID at its revision or lower.
func (s *Store) Sent(sl Sealed) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sentLocked(sl)
}

func (s *Store) sentLocked(sl Sealed) error {
	names, err := s.outboxNames()
	if err != nil {
		return err
	}
	var errs []error
	for _, n := range names {
		var q Sealed
		if err := s.read(dirOutbox, n, &q); err != nil {
			return err
		}
		if q.ID == sl.ID && q.Revision <= sl.Revision {
			if err := os.Remove(s.path(dirOutbox, n)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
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

// sentTo is what the relay at addr took of the outbox: the revision of
// each record, by ID.
func (s *Store) sentTo(addr string) (map[string]uint64, error) {
	took := map[string]uint64{}
	name, ok, err := s.newest(dirOutSent, sentName(addr))
	if err != nil || !ok {
		return took, err
	}
	if err := s.read(dirOutSent, name, &took); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return took, err
	}
	return took, nil
}

// OutboxFor returns the edits waiting for the relay at addr, oldest
// first: those it has not taken yet.
func (s *Store) OutboxFor(addr string) ([]Sealed, error) {
	out, err := s.Outbox()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	took, err := s.sentTo(addr)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(out, func(sl Sealed) bool { return took[sl.ID] >= sl.Revision }), nil
}

// SentTo notes that the relay at addr took sl. Once every relay the
// newest roster lists has it, the record's entries at its revision or
// lower leave the outbox.
func (s *Store) SentTo(addr string, sl Sealed) error {
	r, _, err := s.Roster()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	took, err := s.sentTo(addr)
	if err != nil {
		return err
	}
	if took[sl.ID] < sl.Revision {
		took[sl.ID] = sl.Revision
		if err := s.writeNext(dirOutSent, sentName(addr), took); err != nil {
			return err
		}
	}
	return s.tidyLocked(r)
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
	return s.tidyLocked(r)
}

func (s *Store) tidyLocked(r *Roster) error {
	if r == nil || len(r.Relays) == 0 {
		return nil
	}
	names, err := s.outboxNames()
	if err != nil {
		return err
	}
	var errs []error
	took := make([]map[string]uint64, len(r.Relays))
	for i, rl := range r.Relays {
		if took[i], err = s.sentTo(rl.Address); err != nil {
			return err
		}
	}
	left := map[string]bool{}
	for _, n := range names {
		var q Sealed
		if err := s.read(dirOutbox, n, &q); err != nil {
			return err
		}
		all := true
		for _, t := range took {
			all = all && t[q.ID] >= q.Revision
		}
		if !all {
			left[q.ID] = true
			continue
		}
		if err := os.Remove(s.path(dirOutbox, n)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	// What a relay took of a record that waits for nobody any more says
	// nothing: forgotten, so the files stay small.
	files, err := s.names(dirOutSent)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, f := range files {
		key, _, ok := splitSeq(f)
		if !ok || key == "" {
			continue
		}
		if newest, _, err := s.newest(dirOutSent, key); err != nil || newest != f {
			// An older copy, which writeNext takes away.
			continue
		}
		t := map[string]uint64{}
		if err := s.read(dirOutSent, f, &t); err != nil {
			continue
		}
		n := len(t)
		maps.DeleteFunc(t, func(id string, _ uint64) bool { return !left[id] })
		switch {
		case len(t) == 0:
			if err := os.Remove(s.path(dirOutSent, f)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
		case len(t) != n:
			if err := s.writeNext(dirOutSent, key, t); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// AddInvite keeps an invite this kakel made, so an enrolment made with
// it can be opened and the invite used once.
func (s *Store) AddInvite(i Invite) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.write(dirInvites, i.ID(), i)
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
	err = newfile.Write(s.usedPath(id), []byte(now.UTC().Format(time.RFC3339)), 0o600)
	if errors.Is(err, fs.ErrExist) {
		return Enrolment{}, ErrInviteUsed
	}
	if err != nil {
		return Enrolment{}, err
	}
	return e, nil
}
