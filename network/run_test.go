package network

import (
	"errors"
	"os"
	"slices"
	"testing"
)

// runStore is a store that holds n's first version and those given.
func runStore(t *testing.T, n *nw, held ...SignedRoster) *Store {
	t.Helper()
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartRoster(n.v1, n.r1); err != nil {
		t.Fatal(err)
	}
	for _, sr := range held {
		if err := s.PutRoster(sr); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

var errNotThis = errors.New("not this one")

// A kakel that is behind passes over a version it refuses when the recovery
// code signed a later one, and never holds the refused one as its newest.
func TestARunTheCodeSettlesIsKeptInOneStep(t *testing.T) {
	n := newNet(t)
	bad, r2 := next(t, n.r1, n.adminA, nil)
	byCode, r3 := next(t, r2, n.code.AdminKey(), nil)
	after, _ := next(t, r3, n.adminA, nil)
	s := runStore(t, n)
	gate := func(_, next *Roster, _ SignedRoster) error {
		if next.Version == 2 || next.Version == 4 {
			return errNotThis
		}
		return nil
	}
	var seen []uint64
	s.OnRoster(func() {
		r, _, err := s.Roster()
		if err != nil {
			t.Error(err)
			return
		}
		seen = append(seen, r.Version)
	})
	if took, err := s.PutRun([]SignedRoster{n.v1, bad}, gate); took != 0 || !errors.Is(err, errNotThis) {
		t.Fatalf("the refused one alone: %d, %v", took, err)
	}
	took, err := s.PutRun([]SignedRoster{n.v1, bad, byCode, after}, gate)
	if took != 2 || !errors.Is(err, errNotThis) {
		t.Fatalf("took %d, %v, not the 2 that the code settles and no more", took, err)
	}
	if !slices.Equal(seen, []uint64{3}) {
		t.Errorf("the store was read with version %v as its newest, not only 3", seen)
	}
	if took, err := s.PutRun([]SignedRoster{bad, byCode}, gate); took != 0 || err != nil {
		t.Errorf("the same again: %d, %v", took, err)
	}
}

// Where two sides parted, the one on which the code was used wins whole, also
// when its first versions are an admin's. The other way round never.
func TestTheSideWithTheCodeWins(t *testing.T) {
	n := newNet(t)
	ours2, r2 := next(t, n.r1, n.adminA, nil)
	ours3, _ := next(t, r2, n.adminA, nil)
	their2, q2 := next(t, n.r1, n.adminB, func(r *Roster) { r.Relays[0].Pin[0]++ })
	their3, q3 := next(t, q2, n.code.AdminKey(), nil)
	their4, _ := next(t, q3, n.adminB, nil)
	s := runStore(t, n, ours2, ours3)
	if _, err := s.PutRun([]SignedRoster{their2}, nil); !errors.Is(err, ErrRosterFork) {
		t.Fatalf("a side that only an admin signed: %v", err)
	}
	parent, run, err := s.RecoveryFork(n.v1, their2, their3, their4)
	if err != nil || parent != 1 || len(run) != 2 {
		t.Fatalf("the fork is %d after %d, %v", len(run), parent, err)
	}
	if took, err := s.PutRun([]SignedRoster{n.v1, their2, their3, their4}, nil); took != 3 || err != nil {
		t.Fatalf("took %d, %v", took, err)
	}
	if _, err := s.PutRun([]SignedRoster{ours2, ours3}, nil); !errors.Is(err, ErrRosterFork) {
		t.Errorf("the side that lost comes back: %v", err)
	}
	if r, _, err := s.Roster(); err != nil || r.Version != 4 {
		t.Errorf("holds %v, %v", r, err)
	}
}

// What a kakel that stopped in the middle left above a gap counts for
// nothing, and doesn't come back.
func TestARunCutShortCountsForNothing(t *testing.T) {
	n := newNet(t)
	v2, r2 := next(t, n.r1, n.adminA, nil)
	v3, r3 := next(t, r2, n.code.AdminKey(), nil)
	v4, _ := next(t, r3, n.adminA, nil)
	s := runStore(t, n, v2, v3, v4)
	if err := os.Remove(s.path(dirRoster, rosterName(2))); err != nil {
		t.Fatal(err)
	}
	s, err := OpenStore(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	if r, _, err := s.Roster(); err != nil || r.Version != 1 {
		t.Fatalf("holds %v, %v", r, err)
	}
	if err := s.PutRoster(v2); err != nil {
		t.Fatal(err)
	}
	if r, _, err := s.Roster(); err != nil || r.Version != 2 {
		t.Errorf("then holds %v, %v", r, err)
	}
}
