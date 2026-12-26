package secrets

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
)

// What a vault keeps of the passwords, notes and SSH keys it syncs with the user's other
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
	// Joined says that the item is gone from the vault, joined with another
	// the same (JoinSameKeys), and that the join is to be sent: the record
	// ends as joined, not removed, into the record Into.
	Joined bool   `json:"joined,omitempty"`
	Into   string `json:"into,omitempty"`
}

// Gone reports whether the item is gone from the vault on purpose, removed or
// joined, and the record is to end so.
func (mk SyncMark) Gone() bool { return mk.Removed != 0 || mk.Joined }

// SyncState is all that a vault keeps of the syncing of one network, on one
// device.
type SyncState struct {
	Network string     `json:"network"`
	Device  string     `json:"device"`
	Marks   []SyncMark `json:"marks,omitempty"`
	// Removed are the earlier values of removed items that the network's
	// history doesn't hold, by record: those that stayed on this computer,
	// past its limits. They wait here for Restore, and go with the marker.
	Removed []RemovedHistory `json:"removed,omitempty"`
}

// RemovedHistory is what a removed item had of its own of its history: the
// earlier values that stayed on this computer, and the IDs it forgot.
type RemovedHistory struct {
	Record  string    `json:"record"`
	History []Earlier `json:"history,omitempty"`
	Forgot  []string  `json:"forgot,omitempty"`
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
	// Here says that this vault keeps items on this computer only
	// (KeepHereAt). Kept says which synced record each item kept here was,
	// by its ID there, of every network, and Gone are the records of those
	// removed here: none of what they hold, which the sync never sees.
	Here bool
	Kept []Kept
	Gone []HereGone
	// HereUnread says that the file of the items kept here doesn't read, so
	// Kept and Gone are unknown: a record that isn't in the vault file may
	// be one kept here, and isn't to be put in it meanwhile.
	HereUnread bool
}

// ErrMoveStands says that ApplySync moved what it was to between the vault
// file and this computer's own, and wrote the vault file, but the file of the
// items kept here wasn't written after it. The move stands: that file is
// settled by the vault file at its next read (settleMoves).
var ErrMoveStands = errors.New("secrets: the move is made, and the file of the secrets kept on this computer only is settled at the next read")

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
	done, err := v.lockFiles()
	if err != nil {
		return SyncView{}, err
	}
	defer done()
	v.refresh()
	out := SyncView{Saves: v.saves, State: SyncState{Network: network, Device: device}}
	for _, e := range v.items {
		if e.Kind != VaultKey {
			e.Logins = slices.Clone(e.Logins)
			out.Items = append(out.Items, Export(e))
		}
	}
	out.Here = v.herePath != ""
	out.HereUnread = v.hereErr != nil
	for _, e := range v.here {
		k := e.Was
		k.Item, k.From, k.Forgot = e.ID, slices.Clone(k.From), slices.Clone(e.Forgot)
		out.Kept = append(out.Kept, k)
	}
	out.Gone = slices.Clone(v.hereGone)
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
	// KeepHere are items to move out of the vault file, into this
	// computer's own (here.go), and LetGo the IDs of items kept here to move
	// into the vault file, as they are.
	KeepHere []Keep
	LetGo    []string
	// Bare are the IDs, among LetGo, of items whose earlier values are
	// forgotten as they move: those made while the item was kept here don't
	// go, and those from before are forgotten on the others too, by their
	// IDs. What was forgotten, while it was kept or before, stays forgotten
	// either way: the IDs go with it, and no value.
	Bare []string
	// RemoveHere are the IDs of items kept here to remove: those that were a
	// synced record are noted in Gone. Unhide are records whose notes in
	// Gone go.
	RemoveHere, Unhide []string
	// JoinHere are earlier values of items joined on another computer with
	// an item kept here, the same SSH key with the same passphrase: they go
	// in that item's History, and never leave this computer. Written before
	// the vault file, like a move: a stop between loses none.
	JoinHere []JoinHere
	// Joined are the items among Remove that go as they were joined into
	// another, by the ID of that one (JoinedInto).
	Joined map[string]string
}

// JoinHere is what an item kept here, by its ID Into, takes of a copy joined
// with it (SyncChange.JoinHere).
type JoinHere struct {
	Into    string
	History []Earlier
	Forgot  []string
}

// ApplySync writes c, when the file is as it was when saves was read
// (SyncedView): else it fails with ErrVaultChanged, and writes nothing.
//
// An item moved between the vault file and this computer's own is written in
// three steps: the file of the items kept here first, saying that the item is
// on its way; then the vault file; then the file of the items kept here again,
// as it ends. A stop between leaves the item where the vault file says it is
// (settleMoves): never in neither, and a kept value never in the vault file.
func (v *Vault) ApplySync(saves uint64, c SyncChange) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return ErrLocked
	}
	done, err := v.lockFiles()
	if err != nil {
		return err
	}
	defer done()
	v.refresh()
	if v.saves != saves {
		return ErrVaultChanged
	}
	for _, e := range c.Put {
		if e.Kind == VaultKey || e.Kind == "" || strings.TrimSpace(e.Name) == "" || e.ID == "" {
			return errors.New("secrets: a synced item that can't be kept here")
		}
	}
	moves := len(c.KeepHere) > 0 || len(c.LetGo) > 0 || len(c.JoinHere) > 0
	here := moves || len(c.RemoveHere) > 0 || len(c.Unhide) > 0
	if here {
		if err := v.hereUsable(); err != nil {
			return err
		}
	}
	wasItems, wasSynced := slices.Clone(v.items), slices.Clone(v.synced)
	wasHere, wasGone := cloneHere(v.here), slices.Clone(v.hereGone)
	undo := func() {
		v.items, v.synced, v.here, v.hereGone = wasItems, wasSynced, wasHere, wasGone
	}
	inVault := func(id string) int {
		return slices.IndexFunc(v.items, func(x entry) bool { return x.ID == id })
	}
	for _, k := range c.KeepHere {
		at := inVault(k.Item)
		switch {
		case at < 0 || v.items[at].Kind == VaultKey:
			undo()
			return ErrNoSuchItem
		case !KeptHereKind(v.items[at].Kind):
			undo()
			return errors.New("secrets: only a password, a note or an SSH key is kept on this computer only")
		case k.To == "" || inVault(k.To) >= 0 || v.hereAt(k.To) >= 0:
			undo()
			return errors.New("secrets: an item kept on this computer only needs an ID of its own")
		}
		e := v.items[at]
		e.ID, e.Logins = k.To, slices.Clone(e.Logins)
		was := k.Was
		was.Item, was.From, was.Forgot = "", slices.Clone(was.From), nil
		v.here = append(v.here, hereEntry{entry: e, Was: was, Moving: k.Item})
	}
	for _, id := range c.LetGo {
		h := v.hereAt(id)
		switch {
		case h < 0:
			undo()
			return ErrNoSuchItem
		case inVault(id) >= 0:
			undo()
			return errors.New("secrets: the secrets have an item by that ID already")
		}
		v.here[h].Leaving = true
	}
	for _, j := range c.JoinHere {
		h := v.hereAt(j.Into)
		if h < 0 {
			undo()
			return ErrNoSuchItem
		}
		// A note that a value stays on another computer means nothing in
		// an item that never syncs.
		from := slices.DeleteFunc(slices.Clone(j.History), func(e Earlier) bool { return e.Elsewhere })
		v.here[h].History, v.here[h].Forgot = JoinEarlier(v.here[h].History, v.here[h].Forgot, from, j.Forgot)
	}
	if moves {
		// Said first: a stop after this leaves the item where the vault
		// file says it is.
		if err := v.saveHere(); err != nil {
			undo()
			return err
		}
	}
	// The vault file.
	put := slices.Clone(c.Put)
	state := c.State.clone()
	for i, e := range put {
		if v.hereAt(e.ID) < 0 || slices.Contains(c.LetGo, e.ID) {
			continue
		}
		// An ID an item kept here has: the item put in the vault file
		// gets one of its own, and its mark goes with it.
		id, err := newID()
		if err != nil {
			undo()
			return err
		}
		for j := range state.Marks {
			if state.Marks[j].Item == e.ID {
				state.Marks[j].Item = id
			}
		}
		put[i].ID = id
	}
	for _, k := range c.KeepHere {
		v.items = slices.DeleteFunc(v.items, func(x entry) bool { return x.ID == k.Item && x.Kind != VaultKey })
	}
	for _, id := range c.LetGo {
		e := v.here[v.hereAt(id)].entry
		// What was forgotten while it was kept stays forgotten: the IDs go,
		// and no value, so the record's pages of before don't bring it back.
		e.Here, e.Logins, e.Forgot = false, slices.Clone(e.Logins), slices.Clone(e.Forgot)
		if slices.Contains(c.Bare, id) {
			// Forgotten, as the question said: those from before it was
			// kept as well, on the others too, by their IDs.
			for _, h := range e.History {
				if !slices.Contains(e.Forgot, h.ID) {
					e.Forgot = append(e.Forgot, h.ID)
				}
			}
			e.History = nil
		}
		v.items = append(v.items, e)
	}
	for _, e := range put {
		at := inVault(e.ID)
		if at >= 0 && v.items[at].Kind == VaultKey {
			undo()
			return errVaultKey
		}
		e.Logins = slices.Clone(e.Logins)
		e.Here = false
		if at >= 0 {
			// What was forgotten here stays forgotten, whatever comes.
			e.Forgot = joinForgot(v.items[at].Forgot, e.Forgot)
			e.History = slices.DeleteFunc(slices.Clone(e.History), func(h Earlier) bool { return slices.Contains(e.Forgot, h.ID) })
		}
		// An SSH key's public key is worked out here, from its key: never
		// taken from the record.
		if at < 0 {
			v.items = append(v.items, withPublic(entry(e)))
		} else {
			v.items[at] = withPublic(entry(e))
		}
	}
	v.items = slices.DeleteFunc(v.items, func(x entry) bool { return x.Kind != VaultKey && slices.Contains(c.Remove, x.ID) })
	at := slices.IndexFunc(v.synced, func(s SyncState) bool {
		return s.Network == state.Network && s.Device == state.Device
	})
	if at < 0 {
		v.synced = append(v.synced, state)
	} else {
		v.synced[at] = state
	}
	wasJoins, wasJoined := slices.Clone(v.joins), maps.Clone(v.joined)
	for from, to := range c.Joined {
		v.noteJoined(from, to)
	}
	if err := v.save(); err != nil {
		undo()
		v.joins, v.joined = wasJoins, wasJoined
		if moves {
			// Put back as it was. Where that fails too, the next read
			// settles it by what the vault file says.
			if err := v.saveHere(); err != nil {
				log.Printf("secrets: write the secrets kept on this computer only: %v", err)
			}
		}
		return err
	}
	if !here {
		return nil
	}
	// The items kept here, as they end.
	for i := range v.here {
		v.here[i].Moving = ""
	}
	v.here = slices.DeleteFunc(v.here, func(e hereEntry) bool { return slices.Contains(c.LetGo, e.ID) })
	v.dropHere(c.RemoveHere)
	v.hereGone = slices.DeleteFunc(v.hereGone, func(g HereGone) bool { return slices.Contains(c.Unhide, g.Record) })
	if err := v.saveHere(); err != nil {
		// The vault file is written: what is on disk is read again, and a
		// move is settled by the vault file (settleMoves).
		log.Printf("secrets: write the secrets kept on this computer only: %v", err)
		v.loadHere()
		if moves && len(c.RemoveHere) == 0 && len(c.Unhide) == 0 {
			return fmt.Errorf("%w: %w", ErrMoveStands, err)
		}
		return err
	}
	return nil
}

// removeHere removes the items kept here with the IDs ids, and writes their
// file. The caller holds the lock.
func (v *Vault) removeHere(ids []string) error {
	was, wasGone := cloneHere(v.here), slices.Clone(v.hereGone)
	v.dropHere(ids)
	if err := v.saveHere(); err != nil {
		v.here, v.hereGone = was, wasGone
		return err
	}
	v.noteHere()
	return nil
}

// dropHere takes the items kept here with the IDs ids out, and notes in Gone
// the synced record each was, if any: the others keep theirs, and it isn't
// put in the vault file here. The caller holds the lock.
func (v *Vault) dropHere(ids []string) {
	now := max(v.now().UnixMilli(), 1)
	v.here = slices.DeleteFunc(v.here, func(e hereEntry) bool {
		if !slices.Contains(ids, e.ID) {
			return false
		}
		if e.Was.Record != "" {
			v.hereGone = slices.DeleteFunc(v.hereGone, func(g HereGone) bool { return g.Record == e.Was.Record })
			v.hereGone = append(v.hereGone, HereGone{Network: e.Was.Network, Record: e.Was.Record, Version: e.Was.Version, At: now,
				Forgot: slices.Clone(e.Forgot)})
		}
		return true
	})
}

// StopSyncing forgets the state of network on device: its items stay, as this
// computer's own.
func (v *Vault) StopSyncing(network, device string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return ErrLocked
	}
	done, err := v.lockFiles()
	if err != nil {
		return err
	}
	defer done()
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

// Clone is a copy of s that shares nothing with it.
func (s SyncState) Clone() SyncState { return s.clone() }

func (s SyncState) clone() SyncState {
	s.Marks = slices.Clone(s.Marks)
	for i := range s.Marks {
		s.Marks[i].From = slices.Clone(s.Marks[i].From)
	}
	s.Removed = slices.Clone(s.Removed)
	for i, r := range s.Removed {
		s.Removed[i].History, s.Removed[i].Forgot = cloneHistory(r.History), slices.Clone(r.Forgot)
	}
	return s
}
