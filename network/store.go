package network

import (
	"bytes"
	"encoding/json"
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
// It keeps what it is given and checks only that nothing goes back:
// check rosters with Verify and records with OpenRecord before putting
// them here. Every file is written whole with internal/newfile under a
// name nothing else has, and the copy it replaces is removed after. So
// a kakel that stops half way leaves the old copy or the new one,
// never half of one.
//
// The layout under the directory:
//
//	roster/<version>.json    every roster version, as signed
//	records/<id>~<seq>.json  the newest sealed copy of each record
//	heads/<writer>~<seq>.json  the newest signed head of each writer
//	keys/<epoch>.json        the data key of an epoch, wrapped for this kakel
//	outbox/<seq>.json        sealed edits not yet sent to a relay
//	invites/<id>.json        invites this kakel made; <id>.used once used
//
// One process writes a store at a time. A second one cannot damage it,
// but may lose a write to the first.
type Store struct {
	dir string
	mu  sync.Mutex
	seq uint64
}

// The store's folders.
const (
	dirRoster  = "roster"
	dirRecords = "records"
	dirHeads   = "heads"
	dirKeys    = "keys"
	dirOutbox  = "outbox"
	dirInvites = "invites"
)

// OpenStore opens the store in dir, making its folders when missing.
func OpenStore(dir string) (*Store, error) {
	s := &Store{dir: dir}
	for _, d := range []string{dirRoster, dirRecords, dirHeads, dirKeys, dirOutbox, dirInvites} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return nil, fmt.Errorf("network: make the store: %w", err)
		}
	}
	for _, d := range []string{dirRecords, dirHeads, dirOutbox} {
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

// Roster returns the newest roster version held, and false when there
// is none.
func (s *Store) Roster() (SignedRoster, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	vs, err := s.rosterVersions()
	if err != nil || len(vs) == 0 {
		return SignedRoster{}, false, err
	}
	var sr SignedRoster
	if err := s.read(dirRoster, rosterName(vs[len(vs)-1]), &sr); err != nil {
		return SignedRoster{}, false, err
	}
	return sr, true, nil
}

// Rosters returns the versions held after the version given, in order:
// what a kakel that is behind needs, for Advance.
func (s *Store) Rosters(after uint64) ([]SignedRoster, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	vs, err := s.rosterVersions()
	if err != nil {
		return nil, err
	}
	var out []SignedRoster
	for _, v := range vs {
		if v <= after {
			continue
		}
		var sr SignedRoster
		if err := s.read(dirRoster, rosterName(v), &sr); err != nil {
			return nil, err
		}
		out = append(out, sr)
	}
	return out, nil
}

// PutRoster keeps a roster version checked with Verify. A version older
// than the newest held is refused with ErrOlder, and another roster at a
// version held with ErrRosterFork. The same one again is fine.
func (s *Store) PutRoster(sr SignedRoster) error {
	r, err := sr.open()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	vs, err := s.rosterVersions()
	if err != nil {
		return err
	}
	if len(vs) > 0 && r.Version < vs[len(vs)-1] {
		return ErrOlder
	}
	err = s.write(dirRoster, rosterName(r.Version), sr)
	if errors.Is(err, fs.ErrExist) {
		var held SignedRoster
		if rerr := s.read(dirRoster, rosterName(r.Version), &held); rerr != nil {
			return rerr
		}
		if bytes.Equal(held.Data, sr.Data) {
			return nil
		}
		return ErrRosterFork
	}
	return err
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
// lower revision than the copy held is refused with ErrOlder. The same
// revision is let through: a tie decided by Newer, or one sealed again
// under a new epoch.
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
		if sl.Revision < held.Revision {
			return ErrOlder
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

// PutWrappedKey keeps an epoch's data key, wrapped for this kakel's box
// key. An epoch's key never changes, so a second, different one is
// refused.
func (s *Store) PutWrappedKey(epoch uint64, wrapped []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := strconv.FormatUint(epoch, 10)
	err := s.write(dirKeys, name, wrapped)
	if errors.Is(err, fs.ErrExist) {
		var held []byte
		if rerr := s.read(dirKeys, name, &held); rerr != nil {
			return rerr
		}
		if bytes.Equal(held, wrapped) {
			return nil
		}
		return fmt.Errorf("network: epoch %d has another key already", epoch)
	}
	return err
}

// WrappedKeys returns every wrapped data key held, by epoch.
func (s *Store) WrappedKeys() (map[uint64][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	names, err := s.names(dirKeys)
	if err != nil {
		return nil, err
	}
	out := map[uint64][]byte{}
	for _, n := range names {
		epoch, err := strconv.ParseUint(n, 10, 64)
		if err != nil {
			continue
		}
		var w []byte
		if err := s.read(dirKeys, n, &w); err != nil {
			return nil, err
		}
		out[epoch] = w
	}
	return out, nil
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

// Sent takes an edit out of the outbox once a relay has it: every entry
// for its ID at its revision or lower.
func (s *Store) Sent(sl Sealed) error {
	s.mu.Lock()
	defer s.mu.Unlock()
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

// AddInvite keeps an invite this kakel made, so an enrolment made with
// it can be opened and the invite used once.
func (s *Store) AddInvite(i Invite) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.write(dirInvites, i.ID(), i)
}

// UseInvite hands back the invite with the ID given and marks it used.
// It refuses an invite that is unknown, expired, or used already: the
// mark is a file only one call can make, so two enrolments racing for
// one invite get one yes.
func (s *Store) UseInvite(id string, now time.Time) (Invite, error) {
	if !ValidID(id) {
		return Invite{}, ErrMalformed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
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
	err := newfile.Write(filepath.Join(s.dir, dirInvites, id+".used"), []byte(now.UTC().Format(time.RFC3339)), 0o600)
	if errors.Is(err, fs.ErrExist) {
		return Invite{}, ErrInviteUsed
	}
	if err != nil {
		return Invite{}, err
	}
	return i, nil
}
