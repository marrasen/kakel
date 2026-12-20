package network

import (
	"bytes"
	"errors"
	"io/fs"
	"slices"

	"github.com/marrasen/kakel/internal/newfile"
)

// A run is roster versions that follow each other, as a hub hands them over.
//
// What the recovery code signs settles all that came before it: the user had
// the whole network before them as they used the sheet. So a version that
// would be refused, or wait for a yes, doesn't bar the way to a later one that
// the code signed. The run is taken up to that one in one step, so nobody ever
// acts on what is in between (Store.PutRun).

// OpenRun verifies run, the versions after cur, in order. It returns those
// that check, with why the next one doesn't, and how many of them a version
// signed with the recovery code settles: all up to the last one it signed.
func OpenRun(cur *Roster, run []SignedRoster) (opened []*Roster, settled int, err error) {
	for i, sr := range run {
		next, err := Verify(cur, sr)
		if err != nil {
			return opened, settled, err
		}
		if cur.IsRecoveryKey(sr.Signer) {
			settled = i + 1
		}
		opened = append(opened, next)
		cur = next
	}
	return opened, settled, nil
}

// ForkRun settles two runs after parent: held is what is kept now, and run
// another. run wins as Fork says, when its first version is signed with
// parent's recovery key, and also when a later one is signed with the recovery
// key that counts there: the sheet was used on that side, and on this one it
// wasn't (CheckDrop). It returns run as OpenRun does. Otherwise held stays, and
// it says ErrRosterFork or ErrDropsCode.
func ForkRun(parent *Roster, held, run []SignedRoster) (opened []*Roster, settled int, err error) {
	if len(held) == 0 || len(run) == 0 {
		return nil, 0, ErrRosterFork
	}
	opened, settled, err = OpenRun(parent, run)
	if settled == 0 {
		if err == nil || len(opened) > 0 {
			err = ErrRosterFork
		}
		return nil, 0, err
	}
	if err := CheckDrop(parent, held); err != nil {
		return nil, 0, err
	}
	return opened, settled, nil
}

// PutRun keeps the versions rs, in order, and returns how many of them it
// took. Those held already are passed over. gate, when not nil, is asked about
// each that the recovery code doesn't settle, and it stops at the first that
// isn't taken, with why. Those the code settles are kept in one step, so
// nobody reads the store with only some of them in it: not another process
// either, nor after a crash.
//
// Where rs went another way than the versions held, it takes their place only
// as ForkRun allows.
func (s *Store) PutRun(rs []SignedRoster, gate HubGate) (took int, err error) {
	if len(rs) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	err = s.held(func() error { took, err = s.putRun(rs, gate); return err })
	on := s.onRoster
	s.mu.Unlock()
	if took > 0 && on != nil {
		on()
	}
	return took, err
}

func (s *Store) putRun(rs []SignedRoster, gate HubGate) (took int, err error) {
	parent, held, rest, err := s.parting(rs)
	if err != nil || len(rest) == 0 {
		return 0, err
	}
	var settled int
	var opened []*Roster
	if len(held) > 0 {
		if opened, settled, err = ForkRun(parent, held, rest); err != nil {
			return 0, err
		}
	} else {
		opened, settled, _ = OpenRun(parent, rest)
	}
	if err := s.sweepRosters(parent.Version + uint64(len(held))); err != nil {
		return 0, err
	}
	top := parent
	if settled > 0 {
		// From the top down, both ways: a kakel that stops half way holds a
		// chain still, and the new versions count once the lowest is there.
		for j := len(held); j > 0; j-- {
			if err := newfile.Remove(s.path(dirRoster, rosterName(parent.Version+uint64(j)))); err != nil {
				return 0, errors.New("network: drop a roster version that lost: " + err.Error())
			}
		}
		for i := settled - 1; i >= 0; i-- {
			was := parent
			if i > 0 {
				was = opened[i-1]
			}
			if err := s.write(dirRoster, rosterName(opened[i].Version), rest[i].withYes(was, opened[i])); err != nil {
				_ = s.sweepRosters(parent.Version)
				return 0, err
			}
		}
		took, top = settled, opened[settled-1]
	}
	if _, _, err := s.chain(); err != nil {
		return took, err
	}
	for _, sr := range rest[settled:] {
		if err := s.appendRoster(top, sr, gate); err != nil {
			return took, err
		}
		top = s.chained[s.top].roster
		took++
	}
	return took, nil
}

// parting is where rs leaves the versions held: the last version both have,
// those held after it, and those of rs after it. rest is empty when there is
// nothing in rs that isn't held.
func (s *Store) parting(rs []SignedRoster) (parent *Roster, held, rest []SignedRoster, err error) {
	signed, rosters, err := s.chain()
	if err != nil {
		return nil, nil, nil, err
	}
	if len(rosters) == 0 {
		return nil, nil, nil, ErrNoRoster
	}
	first := rosters[0].Version
	for i, sr := range rs {
		r, err := sr.open()
		if err != nil {
			return nil, nil, nil, err
		}
		if r.Version < first {
			continue
		}
		at := int(r.Version - first)
		switch {
		case at < len(signed) && bytes.Equal(signed[at].Data, sr.Data):
			if sr.Yes != nil && signed[at].Yes == nil {
				// Held without the old hub's yes.
				if err := s.putRoster(sr, r, nil); err != nil && !errors.Is(err, ErrOlder) {
					return nil, nil, nil, err
				}
			}
			continue
		case at > len(signed):
			return nil, nil, nil, ErrRosterGap
		case at == 0:
			// Nothing comes before the first version held to settle it with.
			return nil, nil, nil, ErrRosterFork
		}
		return rosters[at-1], signed[at:], rs[i:], nil
	}
	return nil, nil, nil, nil
}

// sweepRosters takes away the versions above top+1: what PutRun wrote before
// it was cut short, or failed. None of them was ever read.
func (s *Store) sweepRosters(top uint64) error {
	vs, err := s.allRosterVersions()
	if err != nil {
		return err
	}
	for _, v := range slices.Backward(vs) {
		if v <= top+1 {
			break
		}
		if err := newfile.Remove(s.path(dirRoster, rosterName(v))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// RecoveryFork reports whether PutRun would have rs, or the first of them,
// take the place of versions held: they went another way after the version
// parent, and the recovery code signed one of them. run are those it settles,
// the one it signed last, nil for no fork. One that CheckDrop refuses already
// is none: a longer chain only refuses it more.
//
// CheckDrop protects only a kakel that holds the whole chain. So before
// putting such a version, fetch the newest versions from every relay in
// the roster and put those that follow the chain held (#351): PutRun
// then checks the fork against the longest chain known.
func (s *Store) RecoveryFork(rs ...SignedRoster) (parent uint64, run []SignedRoster, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(rs) == 1 {
		// The common case, and it reads no file.
		r, err := rs[0].open()
		if err != nil {
			return 0, nil, err
		}
		if _, ok := s.newestRoster(); ok && (r.Version > s.top || s.holds(r, rs[0])) {
			return 0, nil, nil
		}
	}
	var at *Roster
	var held, rest []SignedRoster
	err = s.reading(func() error { at, held, rest, err = s.partingRead(rs); return err })
	if err != nil || len(held) == 0 || len(rest) == 0 {
		return 0, nil, err
	}
	_, settled, err := ForkRun(at, held, rest)
	if err != nil {
		return at.Version, nil, nil
	}
	return at.Version, rest[:settled], nil
}

// partingRead is parting for one that doesn't write.
func (s *Store) partingRead(rs []SignedRoster) (parent *Roster, held, rest []SignedRoster, err error) {
	plain := make([]SignedRoster, len(rs))
	for i, sr := range rs {
		sr.Yes = nil
		plain[i] = sr
	}
	parent, held, rest, err = s.parting(plain)
	if n := len(rest); n > 0 {
		rest = rs[len(rs)-n:]
	}
	if errors.Is(err, ErrRosterGap) || errors.Is(err, ErrNoRoster) || errors.Is(err, ErrRosterFork) {
		err = nil
	}
	return parent, held, rest, err
}
