package remote

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Machines shared with the kakels of the user's network sit in the Book
// beside the ones servers.json keeps, and are never written there: the
// network's store keeps them, and a Host gains no field, so an older
// kakel still reads the file. The Book holds them as SetShared last gave
// them, and hands a change to one to the SharedWriter given with them.

// SharedPrefix starts the ID of a machine shared with the user's kakels.
// No ID the Book gives a machine of its own has it: theirs are hex alone.
const SharedPrefix = "shared-"

// KakelViaPrefix starts a Via that names a kakel of the user's network,
// "net:" and its device ID, as the machines package names one.
const KakelViaPrefix = "net:"

// IsShared reports whether id is a machine shared with the user's
// kakels.
func IsShared(id string) bool {
	return len(id) > len(SharedPrefix) && strings.HasPrefix(id, SharedPrefix)
}

// IsKakelVia reports whether via names a kakel of the user's network:
// the kakel itself, not a machine it shows, whose ID starts the same.
func IsKakelVia(via string) bool {
	return len(via) > len(KakelViaPrefix) && strings.HasPrefix(via, KakelViaPrefix) && !strings.Contains(via, "\x00")
}

// ErrNotShared says there is no network to keep a shared machine in.
var ErrNotShared = errors.New("this kakel is in no network, so it can't change a shared machine")

// SharedWriter writes a change to a shared machine to the network's
// store, for the other kakels to take. An error leaves the Book as it
// was.
type SharedWriter interface {
	PutShared(h Host) error
	RemoveShared(h Host) error
}

// SetShared puts hosts in the book as the machines shared with the
// user's kakels, in place of those before, and w as what writes a
// change to one of them. Nil hosts and w take them away, as this kakel
// leaves its network.
func (b *Book) SetShared(hosts []Host, w SharedWriter) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.shared = cloneHosts(hosts)
	sortHosts(b.shared)
	b.sharedTo = w
}

// Shared are the machines shared with the user's kakels, by name.
func (b *Book) Shared() []Host {
	b.mu.Lock()
	defer b.mu.Unlock()
	return cloneHosts(b.shared)
}

// Own are the machines kept on this computer only, the ones servers.json
// holds, by name.
func (b *Book) Own() []Host {
	b.mu.Lock()
	defer b.mu.Unlock()
	return cloneHosts(b.hosts)
}

// SetShown puts hosts in the book as the machines the other kakels of
// the user's network show, in place of those before. Each is reached
// through its kakel, named by its Via. They are found by ID only, are
// listed by Shown and not by Hosts, take no part in the checks on names,
// and the book never writes or changes them. Nil takes them away.
func (b *Book) SetShown(hosts []Host) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.shown = cloneHosts(hosts)
	sortHosts(b.shown)
}

// Shown are the machines the other kakels of the user's network show,
// by name.
func (b *Book) Shown() []Host {
	b.mu.Lock()
	defer b.mu.Unlock()
	return cloneHosts(b.shown)
}

// everyLocked is allLocked and the machines other kakels show, for a
// look-up by ID.
func (b *Book) everyLocked() []Host {
	return append(b.allLocked(), b.shown...)
}

// allLocked is every machine the book holds: this kakel's own, then the
// shared ones. The slice is new; the hosts in it are not copied deep.
func (b *Book) allLocked() []Host {
	return append(slices.Clip(b.hosts), b.shared...)
}

// nameClash says why h can't be called what it is beside have.
func nameClash(have, h Host) error {
	if strings.EqualFold(have.Name, h.Name) {
		return fmt.Errorf("there is already a server called %q", have.Name)
	}
	if CommandName(have.Name) == CommandName(h.Name) {
		return fmt.Errorf("%q is too much like %q to tell apart", h.Name, have.Name)
	}
	return nil
}

// KakelNotShared is why the kakel Name, saved as a server, can't be a shared
// machine: it joins the network itself.
type KakelNotShared struct{ Name string }

func (e KakelNotShared) Error() string {
	return fmt.Sprintf("%q is another kakel: it joins your network itself, not as a shared machine", e.Name)
}

// CheckShared reports why h can't be a machine shared with the user's
// kakels, beside shared, the shared machines: a kakel window is not
// shared this way, and a shared machine is reached only through another
// shared machine or one of the user's kakels, never through one kept on
// a kakel alone, which the other kakels don't have.
func CheckShared(h Host, shared []Host) error {
	if h.Window || h.Code != "" {
		return KakelNotShared{Name: h.Name}
	}
	switch {
	case h.Via == "", IsKakelVia(h.Via):
		return nil
	case IsShared(h.Via) && slices.ContainsFunc(shared, func(o Host) bool { return o.ID == h.Via }):
		return nil
	}
	return fmt.Errorf("%q is shared with your computers, so it can be reached only through a shared machine or one of your computers, not through one kept on this computer only", h.Name)
}

// putSharedLocked saves h in place of the shared machine at i, through
// the writer, once it checks out beside the rest.
func (b *Book) putSharedLocked(h Host, i int) error {
	if b.sharedTo == nil {
		return ErrNotShared
	}
	h.ID = b.shared[i].ID
	for _, have := range b.hosts {
		if err := nameClash(have, h); err != nil {
			return err
		}
	}
	for j, have := range b.shared {
		if j == i {
			continue
		}
		if err := nameClash(have, h); err != nil {
			return err
		}
	}
	shared := slices.Clone(b.shared)
	shared[i] = h
	if err := CheckShared(h, shared); err != nil {
		return err
	}
	if err := checkRoutesBy(append(slices.Clip(b.hosts), shared...), viaHost); err != nil {
		return err
	}
	if err := b.sharedTo.PutShared(h.clone()); err != nil {
		return err
	}
	b.shared = shared
	sortHosts(b.shared)
	return nil
}

// removeSharedLocked takes the shared machine at i away, through the
// writer, unless another machine is reached through it.
func (b *Book) removeSharedLocked(i int) error {
	gone := b.shared[i]
	for _, h := range b.allLocked() {
		if h.Via == gone.ID {
			return fmt.Errorf("%q is reached through %q, so %q has to stay", h.Name, gone.Name, gone.Name)
		}
	}
	if b.sharedTo == nil {
		return ErrNotShared
	}
	if err := b.sharedTo.RemoveShared(gone.clone()); err != nil {
		return err
	}
	b.shared = slices.Delete(slices.Clone(b.shared), i, i+1)
	return nil
}

// viaHost is the machine a Via names among hosts: a saved one, or a kakel
// of the user's network, which stands in as a kakel window by its ID.
func viaHost(hosts []Host, via string) (Host, bool) {
	if IsKakelVia(via) {
		return Host{ID: via, Name: via, Address: via, Window: true}, true
	}
	return withID(hosts, via)
}
