package netmember

import (
	"log"
	"maps"
	"slices"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// The list of what removed computers could read, synced (#577,
// network/secretchange.go). The app hands its own copy of the list in
// (SettleSecretsList). Each settling puts it together with every copy held and
// come, as far as each counts (SecretChange.Taken), with the newest key each
// removed computer held, as the roster versions say, and with every item whose
// record this computer saw sealed with a key one of them held (secretsNotes.
// Epoch). It writes that where it differs from the copy held, sealed with the
// newest secrets key, and says it in the report.

// listClosedAfter is how long a removal is done before it is closed, and the
// items that matter to no other are dropped: one that comes later than that
// is not listed again.
const listClosedAfter = 30 * 24 * time.Hour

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
	// Gone are the items on it whose records are gone for good: removed
	// over 30 days ago, or joined into another. Unknown are those this
	// computer holds no record of yet, or one that waits for a key.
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
// newest. Notes of records no longer held go, but not of those that wait.
func (st *settling) noteEpochs(waiting map[string]bool) {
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

// heldEpochs are, for each device of rs, the newest secrets key a roster
// version held let it open: what it could read.
func (st *settling) heldEpochs(rs []network.ChangeRemoved) map[string]uint64 {
	out := map[string]uint64{}
	var want []string
	for _, r := range rs {
		if r.Device != "" {
			want = append(want, r.Device)
		}
	}
	if len(want) == 0 {
		return out
	}
	hist, err := st.m.Store.History()
	if err != nil {
		log.Printf("network: read the roster versions, for what a removed computer could read: %v", err)
		return out
	}
	var top uint64
	for _, v := range append(hist, st.r) {
		if v.Secrets == nil || v.Network != st.r.Network {
			continue
		}
		top = max(top, v.Secrets.Epoch)
		for _, rd := range v.Secrets.Readers {
			if slices.Contains(want, rd.Device) {
				out[rd.Device] = max(out[rd.Device], v.Secrets.Epoch)
			}
		}
	}
	// One that no version held here names, as after a recovery from the
	// sheet: it held a key before the newest, and it may have been any of
	// them. So the list may hold more than it could read, never less.
	for _, d := range want {
		if _, ok := out[d]; !ok && top > 0 {
			out[d] = max(top-1, 1)
		}
	}
	return out
}

// listTaken is what counts of a copy of the list sealed with the key seal: a
// removal of a computer that the roster still lets in isn't one, as a stolen
// computer may have written it.
func (st *settling) listTaken(c network.SecretChange, seal uint64) network.SecretChange {
	c = c.Taken(seal)
	in := map[string]bool{}
	for _, d := range st.r.Devices {
		in[d.ID] = true
	}
	c.Removed = slices.DeleteFunc(slices.Clone(c.Removed), func(r network.ChangeRemoved) bool { return r.Device != "" && in[r.Device] })
	return c.Tidy()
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
	var held []network.ChangeRemoved
	for dev, e := range st.heldEpochs(joined.Removed) {
		held = append(held, network.ChangeRemoved{Device: dev, Epoch: e})
	}
	add := network.SecretChange{Removed: joined.Removed}
	for _, r := range held {
		if _, ok := joined.Removal(r.Key()); ok {
			add.Removed = append(add.Removed, r)
		}
	}
	for _, rec := range slices.Sorted(maps.Keys(st.notes.Epoch)) {
		add.Items = append(add.Items, network.ChangeItem{ID: rec, Epoch: st.notes.Epoch[rec]})
	}
	// Kept, the list holds only items an open removal could read: the
	// epochs above are of every record.
	joined = network.JoinChange(joined, add).Tidy()
	if !waits {
		joined = st.closeDone(joined)
	}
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
	end := network.NewChangeVersion(joined.Synced(), st.m.Info.Device, st.m.Info.DeviceName, st.now)
	if err := end.Fits(); err != nil {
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
}

// closeDone closes each removal of c that has been done for listClosedAfter,
// as counted here: a clock set wrong counts at most mostJump at a time, as
// for an item removed (settling.age). What it counts as gone is only what
// this computer holds no item of; one it lacks holds it open.
func (st *settling) closeDone(c network.SecretChange) network.SecretChange {
	gone := func(id string) bool {
		end, ok := st.final[id]
		return ok && end.Gone && end.Item == nil
	}
	undone := map[string]bool{}
	for _, r := range c.Undone(gone) {
		undone[r.Key()] = true
	}
	doneFor := map[string]int64{}
	for _, r := range c.Open() {
		if undone[r.Key()] || !r.Closable() {
			continue
		}
		age, seen := st.notes.DoneFor[r.Key()]
		if seen {
			age += st.dt
		}
		if age >= listClosedAfter.Milliseconds() {
			c.Close(r.Key(), st.newest.Epoch)
			continue
		}
		doneFor[r.Key()] = age
	}
	st.notes.DoneFor = doneFor
	return c
}

// listItems says in the report what each item on the list is here, once the
// records are settled: those in waiting wait for a key.
func (st *settling) listItems(waiting map[string]bool) {
	c := st.rep.List.List
	if c == nil {
		return
	}
	for _, it := range c.Items {
		end, ok := st.final[it.ID]
		_, waits := waiting[it.ID]
		switch {
		case !network.ValidID(it.ID):
		case !ok || waits:
			st.rep.List.Unknown = append(st.rep.List.Unknown, it.ID)
		case end.Gone && end.Item == nil:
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
