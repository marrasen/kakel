package netmember

import (
	"errors"
	"log"
	"maps"
	"slices"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// The list of what removed computers could read, synced (#577,
// network/secretchange.go). The app hands its own copy of the list in
// (SettleSecretsList). Each settling puts it together with every copy held and
// come, as far as each counts (SecretChange.Taken, settling.listTaken), with
// the newest key each removed computer held, as this computer's own signed
// roster versions say, and with every item whose record this computer saw
// sealed with a key one of them held (secretsNotes.Epoch). It writes that where
// it differs from the copy held, sealed with the newest secrets key, and says
// it in the report.

// SettleSecretsList is SettleSecrets, with mine, the list as this computer
// knows it, put together with what it handed before.
func (m *Member) SettleSecretsList(u Unlocked, f SecretsFile, mine network.SecretChange) (SecretsReport, error) {
	m.secretsMu.Lock()
	defer m.secretsMu.Unlock()
	m.secretsList = network.JoinChange(m.secretsList, mine)
	return m.settleSecretsLocked(u, f)
}

// ListReport is what a settling found of the list.
type ListReport struct {
	// List is the list put together, nil where there is none.
	List *network.SecretChange
	// Waits says that a copy of it waits for a key: what is in List is what
	// opened here, and nothing was written.
	Waits bool
	// TooLarge says that it doesn't fit one record, and what changed here
	// stays here.
	TooLarge bool
	// Earlier are the removals on it, by key, that this computer's roster
	// versions don't go back to, as it was recovered from a newer sheet:
	// whatever name they have came from another computer.
	Earlier []string
	// Gone are the items on it that hold no removal open: their records
	// are gone for good, removed over 30 days ago or joined into another,
	// or this computer holds no record of them, so they aren't among the
	// synced records. Unknown are those whose record waits for a key here.
	Gone, Unknown []string
}

// takeList takes the record of the list out of st.recs: it is settled apart
// from the items.
func (st *settling) takeList() *secretRec {
	id := network.SecretChangeID(st.r.Network)
	sr := st.recs[id]
	delete(st.recs, id)
	return sr
}

// noteEpochs notes, for each record of an item, the oldest secrets key a copy
// of it was seen sealed with: one made in this settling is sealed with the
// newest, but one split from another, as an item of its own made of what a
// removed computer wrote, holds what that one held, and has its key. Notes
// of records no longer held go, but not of those that wait.
func (st *settling) noteEpochs(waiting map[string]bool, splitFrom map[string]string) {
	notes := map[string]uint64{}
	note := func(id string, e uint64) {
		if e == 0 {
			return
		}
		if was, ok := notes[id]; !ok || e < was {
			notes[id] = e
		}
	}
	for id, sr := range st.recs {
		if e, ok := st.notes.Epoch[id]; ok {
			note(id, e)
		}
		for _, c := range sr.copies() {
			if c.is == copyOpen || c.is == copyLeft {
				note(id, c.epoch)
			}
		}
	}
	for id := range st.final {
		if e, ok := st.notes.Epoch[id]; ok {
			note(id, e)
		}
		if from, ok := splitFrom[id]; ok {
			if e, ok := notes[from]; ok {
				note(id, e)
			}
		}
		if _, ok := notes[id]; !ok {
			note(id, st.newest.Epoch)
		}
	}
	for id := range waiting {
		if e, ok := st.notes.Epoch[id]; ok {
			note(id, e)
		}
	}
	st.notes.Epoch = notes
}

// removedHere is what this computer's own signed roster versions say of the
// computers removed: each that a version named and the roster doesn't now,
// with the newest secrets key a version let it open, 0 for none. top is the
// newest key any version has.
func (st *settling) removedHere() (gone map[string]uint64, top uint64) {
	if st.gone != nil {
		return st.gone, st.top
	}
	st.gone = map[string]uint64{}
	hist, err := st.m.Store.History()
	if err != nil {
		log.Printf("network: read the roster versions, for what a removed computer could read: %v", err)
		return st.gone, 0
	}
	in := map[string]bool{}
	for _, d := range st.r.Devices {
		in[d.ID] = true
	}
	// Recovered from a newer sheet, the versions here begin after it: a
	// computer removed before isn't named in any.
	if len(hist) == 0 || hist[0].Version > 1 {
		st.firstKey = max(st.r.Epoch, 1)
		for _, v := range hist {
			if v.Network == st.r.Network && v.Secrets != nil {
				st.firstKey = max(v.Secrets.Epoch, 1)
				break
			}
		}
	}
	for _, v := range append(hist, st.r) {
		if v.Network != st.r.Network {
			continue
		}
		for _, d := range v.Devices {
			if !in[d.ID] {
				st.gone[d.ID] = max(st.gone[d.ID], 0)
			}
		}
		if v.Secrets == nil {
			continue
		}
		st.top = max(st.top, v.Secrets.Epoch)
		for _, rd := range v.Secrets.Readers {
			if !in[rd.Device] {
				st.gone[rd.Device] = max(st.gone[rd.Device], v.Secrets.Epoch)
			}
		}
	}
	return st.gone, st.top
}

// heldEpochs are, for each removal of rs not known to hold a key yet, the
// newest secrets key it held: as this computer's roster versions say, or,
// for one that no version here names, as after a recovery from the sheet, a
// key before the newest, as it may have held any of them. So the list may
// hold more than it could read, never less. It is said once: what it held
// doesn't grow with keys made after.
func (st *settling) heldEpochs(rs []network.ChangeRemoved) map[string]uint64 {
	out := map[string]uint64{}
	gone, top := st.removedHere()
	for _, r := range rs {
		if r.Device == "" || r.Epoch > 0 {
			continue
		}
		if e, ok := gone[r.Device]; ok {
			out[r.Device] = e
		} else if top > 0 {
			out[r.Device] = max(top-1, 1)
		}
	}
	return out
}

// listTaken is what counts of a copy of the list sealed with the key seal. A
// removal counts only where this computer's own roster versions name the
// computer as once in and out now, and what it held is what they say, not
// the copy: so a computer still in, as one stolen, can't put on the list one
// that was never in, nor say what it held. One that the versions here don't
// name yet waits: the copy is read again at each settling.
//
// But where the versions here don't go back to the first, as on a computer
// recovered from a newer sheet, a removal of a computer not in now that they
// don't name is taken as one from before them: dropped, it would go off
// every other computer's list too, and back, at each settling. What it held
// is as the copy says, up to the newest key of the first version here, as
// it was out before that. A thief could put one on the list so: it is done
// once ticked off.
func (st *settling) listTaken(c network.SecretChange, seal uint64) network.SecretChange {
	c = c.Taken(seal)
	gone, _ := st.removedHere()
	names := st.m.Names()
	in := map[string]bool{}
	for _, d := range st.r.Devices {
		in[d.ID] = true
	}
	rs := c.Removed[:0:0]
	for _, r := range c.Removed {
		e, ok := gone[r.Device]
		switch {
		case ok:
			r.Epoch = e
		case st.firstKey > 0 && !in[r.Device]:
			r.Epoch = min(r.Epoch, st.firstKey)
			if st.earlier == nil {
				st.earlier = map[string]bool{}
			}
			st.earlier[r.Key()] = true
		default:
			continue
		}
		if n := names[r.Device]; n != "" {
			r.Name = n
		}
		rs = append(rs, r)
	}
	c.Removed = rs
	return c.Tidy()
}

// listGone reports whether the item id doesn't hold a removal open here: its
// record is gone for good, or this computer holds no record of it, nor one
// that waits for a key, so it isn't among the synced records.
func (st *settling) listGone(id string) bool {
	if !network.ValidID(id) {
		return false
	}
	end, ok := st.final[id]
	if _, waits := st.waiting[id]; waits {
		return false
	}
	return !ok || end.Gone && end.Item == nil
}

// settleList puts the copies of sr, the record of the list, together with the
// list the app handed in, and writes what comes of it.
func (st *settling) settleList(sr *secretRec) error {
	id := network.SecretChangeID(st.r.Network)
	if sr == nil {
		sr = &secretRec{}
	}
	joined := st.m.secretsList
	waits := false
	var came []network.Sealed
	for _, c := range sr.copies() {
		switch {
		case c.is == copyWaits:
			waits = true
		case c.is == copyOpen && c.ver.IsChange():
			joined = network.JoinChange(joined, st.listTaken(*c.ver.Change, c.epoch))
		case c.is == copyLeft:
			// Written by a kakel removed since, whose key may be in a
			// thief's hands: nothing of it is taken.
			log.Printf("network: a copy of the list of what removed computers could read was written by a kakel removed since: it is not taken")
		case c.is == copyOpen || c.is == copyJunk:
			log.Printf("network: a copy of the synced secret %s isn't the list it is named for: it is not taken", id)
		}
	}
	for _, c := range sr.came {
		came = append(came, c.sl)
	}
	// The newest key each removed computer held, and every item one of them
	// could read, as this computer knows.
	add := network.SecretChange{Removed: joined.Removed}
	for dev, e := range st.heldEpochs(joined.Removed) {
		add.Removed = append(add.Removed, network.ChangeRemoved{Device: dev, Epoch: e})
	}
	for _, rec := range slices.Sorted(maps.Keys(st.notes.Epoch)) {
		add.Items = append(add.Items, network.ChangeItem{ID: rec, Epoch: st.notes.Epoch[rec]})
	}
	// Kept, the list holds only items a removal could read, the epochs
	// above being of every record, and none whose record is gone for good.
	joined = network.JoinChange(joined, add).Tidy()
	joined.Items = slices.DeleteFunc(joined.Items, func(it network.ChangeItem) bool {
		end, ok := st.final[it.ID]
		return ok && end.Gone && end.Item == nil
	})
	if waits || joined.Empty() && sr.held == nil {
		// Row 14: nothing is written until the key comes.
		st.m.secretsList = joined
		st.reportList(joined, waits)
		return nil
	}
	// Each tick made here is written with the newest key: a removal it is
	// for was before it.
	joined = joined.Stamped(st.newest.Epoch)
	st.m.secretsList = joined
	st.reportList(joined, false)
	end, err := st.listFits(joined.Synced())
	if err != nil {
		st.rep.List.TooLarge = true
		log.Printf("network: the list of what removed computers could read is too large to sync, and what changed on this computer stays here: %v", err)
		return nil
	}
	if err := st.writeAs(id, end, sr, nil, network.SameChange); err != nil {
		return err
	}
	if len(came) > 0 {
		return st.m.Store.SettledBeside(id, came)
	}
	return nil
}

// reportList says c in the report.
func (st *settling) reportList(c network.SecretChange, waits bool) {
	st.rep.List.Waits = waits
	if !c.Empty() {
		st.rep.List.List = &c
	}
	st.rep.List.Earlier = nil
	for _, r := range c.Removed {
		if st.earlier[r.Key()] {
			st.rep.List.Earlier = append(st.rep.List.Earlier, r.Key())
		}
	}
}

// listFits is the version of c to write: where it doesn't fit one record a
// hub takes, the items that hold nothing open go first, as no record here
// has them: made up, or of records gone. Then the removals that are done,
// the oldest first, with the items that matter to no other, until it fits.
// A removal that isn't done is never dropped: then it doesn't fit, and says
// so.
func (st *settling) listFits(c network.SecretChange) (network.SecretVersion, error) {
	for {
		end := network.NewChangeVersion(c, st.m.Info.Device, st.m.Info.DeviceName, st.now)
		err := end.Fits()
		if err == nil || !errors.Is(err, network.ErrSecretTooLarge) {
			return end, err
		}
		if slices.ContainsFunc(c.Items, func(it network.ChangeItem) bool { return st.listGone(it.ID) }) {
			log.Printf("network: the list of what removed computers could read is near its limit: the items no record here has are dropped from it")
			c.Items = slices.DeleteFunc(slices.Clone(c.Items), func(it network.ChangeItem) bool { return st.listGone(it.ID) })
			continue
		}
		undone := c.Undone(st.listGone)
		i := slices.IndexFunc(network.ByWhen(c.Removed), func(r network.ChangeRemoved) bool {
			return !slices.ContainsFunc(undone, func(u network.ChangeRemoved) bool { return u.Key() == r.Key() })
		})
		if i < 0 {
			return end, err
		}
		drop := network.ByWhen(c.Removed)[i].Key()
		log.Printf("network: the list of what removed computers could read is near its limit: a removal done long ago is dropped from it")
		c.Removed = slices.DeleteFunc(slices.Clone(c.Removed), func(r network.ChangeRemoved) bool { return r.Key() == drop })
		c = c.Tidy()
	}
}

// listItems says in the report what each item on the list is here, once the
// records are settled: those in waiting wait for a key.
func (st *settling) listItems(waiting map[string]bool) {
	c := st.rep.List.List
	if c == nil {
		return
	}
	for _, it := range c.Items {
		_, waits := waiting[it.ID]
		switch {
		case waits:
			st.rep.List.Unknown = append(st.rep.List.Unknown, it.ID)
		case st.listGone(it.ID):
			st.rep.List.Gone = append(st.rep.List.Gone, it.ID)
		}
	}
}

// recordsOf are the records of the items of the vault file, by item ID, as
// change leaves them, and those of the items kept here that were synced in
// net.
func recordsOf(change secrets.SyncChange, view secrets.SyncView, net string) map[string]string {
	out := map[string]string{}
	for _, mk := range change.State.Marks {
		if !mk.Gone() && !slices.Contains(change.Remove, mk.Item) {
			out[mk.Item] = mk.Record
		}
	}
	for _, k := range view.Kept {
		if k.Network == net && k.Record != "" {
			out[k.Item] = k.Record
		}
	}
	return out
}
