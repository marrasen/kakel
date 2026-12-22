package secrets

import (
	"errors"
	"slices"
	"strings"
)

// What a vault keeps of the passwords and notes it syncs with the user's other
// computers (review/secrets-versions.md, "The vault file"). The file is the
// truth on each computer: the items are in it as ever, and beside them, sealed
// with the rest, for each network and device, which version of which synced
// record each item was last the same as. netmember compares the two at each
// unlock, and after each edit.
//
// A file with any of it has version 2, so an older kakel refuses the file
// rather than drop the marks as it saves.

// SyncMark says that an item is a synced record's.
type SyncMark struct {
	// Item is the vault item's ID.
	Item string `json:"item"`
	// Record is the synced record's ID, and Version the ID of the version the
	// item was last the same as. From is what that version was made from, the
	// newest few, for a stop before the store had it.
	Record  string   `json:"record"`
	Version string   `json:"version"`
	From    []string `json:"from,omitempty"`
	// Sum is the item's sum as that version had it (netmember).
	Sum string `json:"sum"`
	// Removed is when Remove was clicked, in Unix milliseconds, 0 for never:
	// the item is gone from the vault, and its removal is to be sent.
	Removed int64 `json:"removed,omitempty"`
	// Let says that the item was kept on this computer only, and was let
	// sync again while it was Version: another computer that shares the file
	// lets it go too (netmember).
	Let bool `json:"let,omitempty"`
}

// SyncState is all that a vault keeps of the syncing of one network, on one
// device.
type SyncState struct {
	Network string     `json:"network"`
	Device  string     `json:"device"`
	Marks   []SyncMark `json:"marks,omitempty"`
}

// SyncView is what SyncedView reads, at one moment.
type SyncView struct {
	// Items are the items, with their values, but for the vault key.
	Items []Export
	// State is the network's and device's, and Started false when there was
	// none: it is the first time.
	State   SyncState
	Started bool
	// Others are the states of the same network on other devices: another
	// computer that shares the file, or this one before it left the network
	// and was let in again, under another device ID.
	Others []SyncState
	// Saves is the file's count of saves then, for ApplySync.
	Saves uint64
}

// ErrVaultChanged says that the vault was saved again since it was read:
// read it again, and decide anew.
var ErrVaultChanged = errors.New("secrets: the secrets were changed meanwhile")

// syncedVersion is the file's version while it has a SyncState.
const syncedVersion = 2

// SyncedView reads the items and the state of network and device together.
func (v *Vault) SyncedView(network, device string) (SyncView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return SyncView{}, ErrLocked
	}
	v.refresh()
	out := SyncView{Saves: v.saves, State: SyncState{Network: network, Device: device}}
	for _, e := range v.items {
		if e.Kind != VaultKey {
			e.Logins = slices.Clone(e.Logins)
			out.Items = append(out.Items, Export(e))
		}
	}
	for _, st := range v.synced {
		switch {
		case st.Network == network && st.Device == device:
			out.State, out.Started = st.clone(), true
		case st.Network == network:
			out.Others = append(out.Others, st.clone())
		}
	}
	return out, nil
}

// SyncChange is what ApplySync writes, in one save.
type SyncChange struct {
	// State is the network's and device's new state, in place of the one
	// there was.
	State SyncState
	// Put are items to put in, each in place of the one with its ID, or
	// added. Their kinds are what syncs, never the vault key.
	Put []Export
	// Remove are the IDs of items to take out.
	Remove []string
	// KeepHere are the IDs of items to keep on this computer only, and LetGo
	// those to sync again.
	KeepHere, LetGo []string
}

// ApplySync writes c, when the file is as it was when saves was read
// (SyncedView): else it fails with ErrVaultChanged, and writes nothing.
func (v *Vault) ApplySync(saves uint64, c SyncChange) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return ErrLocked
	}
	v.refresh()
	if v.saves != saves {
		return ErrVaultChanged
	}
	for _, e := range c.Put {
		if e.Kind == VaultKey || e.Kind == "" || strings.TrimSpace(e.Name) == "" || e.ID == "" {
			return errors.New("secrets: a synced item that can't be kept here")
		}
	}
	wasItems, wasSynced := slices.Clone(v.items), slices.Clone(v.synced)
	for _, e := range c.Put {
		at := slices.IndexFunc(v.items, func(x entry) bool { return x.ID == e.ID })
		if at >= 0 && v.items[at].Kind == VaultKey {
			v.items = wasItems
			return errVaultKey
		}
		e.Logins = slices.Clone(e.Logins)
		if at < 0 {
			v.items = append(v.items, entry(e))
		} else {
			v.items[at] = entry(e)
		}
	}
	v.items = slices.DeleteFunc(v.items, func(x entry) bool { return x.Kind != VaultKey && slices.Contains(c.Remove, x.ID) })
	for i := range v.items {
		if slices.Contains(c.KeepHere, v.items[i].ID) && v.items[i].Kind != VaultKey {
			v.items[i].KeepHere = true
		}
		if slices.Contains(c.LetGo, v.items[i].ID) {
			v.items[i].KeepHere = false
		}
	}
	at := slices.IndexFunc(v.synced, func(s SyncState) bool {
		return s.Network == c.State.Network && s.Device == c.State.Device
	})
	if at < 0 {
		v.synced = append(v.synced, c.State.clone())
	} else {
		v.synced[at] = c.State.clone()
	}
	if err := v.save(); err != nil {
		v.items, v.synced = wasItems, wasSynced
		return err
	}
	return nil
}

// StopSyncing forgets the state of network on device: its items stay, as this
// computer's own.
func (v *Vault) StopSyncing(network, device string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return ErrLocked
	}
	v.refresh()
	was := slices.Clone(v.synced)
	v.synced = slices.DeleteFunc(v.synced, func(s SyncState) bool { return s.Network == network && s.Device == device })
	if len(v.synced) == len(was) {
		return nil
	}
	if err := v.save(); err != nil {
		v.synced = was
		return err
	}
	return nil
}

func (s SyncState) clone() SyncState {
	s.Marks = slices.Clone(s.Marks)
	for i := range s.Marks {
		s.Marks[i].From = slices.Clone(s.Marks[i].From)
	}
	return s
}
