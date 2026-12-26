package settings

import (
	"fmt"
	"maps"
	"slices"
)

// MoveMachineID moves everything kept for the saved server from to the
// ID to, in one save: its folder and card size, profiles and their
// order, the shell its new terminal runs, where its files open, the
// shells found there, saved commands, tunnels, copies, favourites and
// locations, layouts, the relays and links reached through it, the
// kakels to reconnect, and the question not asked before disconnecting
// it. A machine shared with the user's kakels takes a new ID, and kept
// on this computer only takes another, and nothing that named it is lost
// on the way.
//
// It changes values and map keys only, never a field, so an older
// kakel reads the file as before.
func (s *Settings) MoveMachineID(from, to string) error {
	if from == "" || to == "" || from == to {
		return fmt.Errorf("settings: move machine %q to %q: both need an ID", from, to)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rereadLocked(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsaveable, err)
	}
	before := s.have
	f := s.have
	id := func(v *string) {
		if *v == from {
			*v = to
		}
	}
	key := func(m map[string]string) map[string]string {
		if _, ok := m[from]; !ok {
			return m
		}
		m = maps.Clone(m)
		m[to] = m[from]
		delete(m, from)
		return m
	}
	keys := func(m map[string][]string) map[string][]string {
		if _, ok := m[from]; !ok {
			return m
		}
		m = maps.Clone(m)
		m[to] = m[from]
		delete(m, from)
		return m
	}
	list := func(l []string) []string {
		if !slices.Contains(l, from) {
			return l
		}
		l = slices.Clone(l)
		for i := range l {
			id(&l[i])
		}
		return l
	}

	f.MachineFolders = f.MachineFolders.Clone()
	f.MachineFolders.In = key(f.MachineFolders.In)
	f.MachineFolders.Size = key(f.MachineFolders.Size)
	f.ServerShells = key(f.ServerShells)
	f.FilesDefault = key(f.FilesDefault)
	f.ProfileOrder = keys(f.ProfileOrder)
	f.LocationOrder = keys(f.LocationOrder)
	f.NoDisconnectAsk = list(f.NoDisconnectAsk)
	f.Reconnect = list(f.Reconnect)
	f.MachineWindows = keys(f.MachineWindows)
	id(&f.ConnectVia)
	id(&f.ShareLinkVia)
	if f.AgentHost != nil && *f.AgentHost == from {
		f.AgentHost = &to
	}

	f.Profiles = slices.Clone(f.Profiles)
	for i := range f.Profiles {
		id(&f.Profiles[i].HostID)
	}
	f.Found = slices.Clone(f.Found)
	for i := range f.Found {
		id(&f.Found[i].HostID)
	}
	f.Commands = slices.Clone(f.Commands)
	for i := range f.Commands {
		id(&f.Commands[i].HostID)
	}
	f.Tunnels = slices.Clone(f.Tunnels)
	for i := range f.Tunnels {
		id(&f.Tunnels[i].HostID)
	}
	f.Copies = slices.Clone(f.Copies)
	for i := range f.Copies {
		id(&f.Copies[i].FromID)
		id(&f.Copies[i].ToID)
	}
	f.Favourites = slices.Clone(f.Favourites)
	for i := range f.Favourites {
		id(&f.Favourites[i].Machine)
	}
	f.Locations = slices.Clone(f.Locations)
	for i := range f.Locations {
		id(&f.Locations[i].Machine)
	}
	f.Relays = slices.Clone(f.Relays)
	for i := range f.Relays {
		id(&f.Relays[i].Via)
	}
	layouts := slices.Clone(f.Layouts)
	for i := range layouts {
		changed := false
		for _, p := range layouts[i].Panes {
			if p.HostID == from {
				changed = true
			}
		}
		if !changed {
			continue
		}
		panes := maps.Clone(layouts[i].Panes)
		for slot, p := range panes {
			if p.HostID == from {
				p.HostID = to
				panes[slot] = p
			}
		}
		layouts[i].Panes = panes
	}
	f.Layouts = layouts

	s.have = f
	if err := s.saveLocked(); err != nil {
		s.have = before
		return err
	}
	return nil
}
