package netmember

import (
	"log"
	"slices"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// The list of what removed computers could read, synced (#577,
// network/secretchange.go). The app hands its own copy of the list in
// (SettleSecretsList); each settling joins it with every copy held and come,
// writes the list joined where it differs from the copy held, sealed with the
// newest secrets key, and says it in the report, with what each item on it is
// here.

// SettleSecretsList is SettleSecrets, with mine, the list as this computer
// knows it, joined in: its ticks and its removals, and those it was handed
// before.
func (m *Member) SettleSecretsList(u Unlocked, f SecretsFile, mine network.SecretChange) (SecretsReport, error) {
	m.secretsMu.Lock()
	defer m.secretsMu.Unlock()
	m.secretsList = network.JoinChange(m.secretsList, mine)
	return m.settleSecretsLocked(u, f)
}

// ListReport is what a settling found of the list.
type ListReport struct {
	// List is the list joined, nil where the network has none and none was
	// handed in.
	List *network.SecretChange
	// Waits says that a copy of it waits for a key: what is in List is what
	// opened here, and nothing was written.
	Waits bool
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

// settleList joins the copies of sr, the record of the list, with the list the
// app handed in, and writes what comes of it.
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
			joined = network.JoinChange(joined, *c.ver.Change)
		case c.is == copyLeft:
			// Written by a kakel removed since, whose key may be in a
			// thief's hands: it takes no tick away, and adds none.
			log.Printf("network: a copy of the list of what removed computers could read was written by a kakel removed since: it is not taken")
		case c.is == copyOpen || c.is == copyJunk:
			log.Printf("network: a copy of the synced secret %s isn't the list it is named for: it is not taken", id)
		}
	}
	for _, c := range sr.came {
		came = append(came, c.sl)
	}
	empty := joined.List == nil && len(joined.Ended) == 0
	if !empty {
		st.rep.List.List = &joined
	}
	st.rep.List.Waits = waits
	if waits || empty && sr.held == nil {
		// Row 14: nothing is written until the key comes.
		return nil
	}
	end := network.NewChangeVersion(joined, st.m.Info.Device, st.m.Info.DeviceName, st.now)
	if err := end.Fits(); err != nil {
		log.Printf("network: the list of what removed computers could read is too large to sync, and stays on this computer: %v", err)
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

// listItems says in the report what each item on the list is here, once the
// records are settled: those in waiting wait for a key.
func (st *settling) listItems(waiting map[string]bool) {
	c := st.rep.List.List
	if c == nil || c.List == nil {
		return
	}
	for _, id := range c.List.Items {
		end, ok := st.final[id]
		_, waits := waiting[id]
		switch {
		case !ok || waits:
			st.rep.List.Unknown = append(st.rep.List.Unknown, id)
		case end.Gone && end.Item == nil:
			st.rep.List.Gone = append(st.rep.List.Gone, id)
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
