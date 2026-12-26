//go:build !js

package relay

import (
	"bytes"
	"path/filepath"
	"slices"

	"github.com/marrasen/kakel/network"
)

// HubLook is what the folder of a hub says of it, read and never written:
// another kakel, or this one, may run the hub there meanwhile, and opening
// it (NewNetworkServer) trims its records.
type HubLook struct {
	// Network is the network the hub belongs to, "" for none yet, and Pin
	// its certificate's, nil before it made one.
	Network string
	Pin     []byte
	// Moved says the newest roster it holds names another hub in its
	// place, which is still to read what this one holds.
	Moved bool

	held []*network.Roster
}

// Holds reports whether the hub holds the roster version with hash.
func (l HubLook) Holds(hash []byte) bool {
	return slices.ContainsFunc(l.held, func(r *network.Roster) bool { return bytes.Equal(r.Hash(), hash) })
}

// LookHub looks into the hub's folder dir. One with no hub in it gives an
// empty look.
func LookHub(dir string) (HubLook, error) {
	var l HubLook
	owner, err := readOwner(dir)
	if err != nil {
		return l, err
	}
	rs, err := readRosters(filepath.Join(dir, RosterFile))
	if err != nil {
		return l, err
	}
	switch {
	case owner != nil:
		l.Network = owner.Network
	case rs.newest() != nil:
		l.Network = rs.newest().Network
	}
	cur, ok, err := readCert(networkKeyPath(dir))
	if err != nil || !ok {
		return l, err
	}
	// A server that is never started, only asked what it would say.
	s := &NetworkServer{cur: cur, rosters: rs}
	if next, ok, err := readCert(filepath.Join(dir, NetworkNextKeyFile)); err != nil {
		return l, err
	} else if ok {
		s.next = &next
	}
	l.Pin, l.held, l.Moved = cur.pin, rs.opened, s.movedLocked() != nil
	if n := rs.newest(); n != nil && s.next != nil && n.RelayByPin(cur.pin) == nil && n.RelayByPin(s.next.pin) != nil {
		// It moves to that one as it starts.
		l.Pin = s.next.pin
	}
	return l, nil
}

// Look is LookHub of a hub that runs here.
func (s *NetworkServer) Look() HubLook {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := HubLook{Pin: bytes.Clone(s.cur.pin), held: s.rosters.opened, Moved: s.movedLocked() != nil}
	if s.owner != nil {
		l.Network = s.owner.Network
	}
	return l
}
