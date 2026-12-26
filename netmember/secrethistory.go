package netmember

import (
	"bytes"
	"encoding/json"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// The earlier values of the synced secrets (#517, review/secret-history.md):
// in the vault file each item has them, and in the sync the history of record
// R is in pages of its own, records of kind secret whose IDs are made from R
// and the page's number (network.SecretPageID). A settling joins every copy of
// R's pages, the file's earlier values and the IDs the file forgot, as one set
// (network.JoinHistory), writes the pages that set fills, and puts what is left
// of it in the file. Pages are written before the records, so a record never
// goes out ahead of the values it replaced.

// historyBytes and historyPages are the limits of a network's history,
// network.MostHistoryBytes and MostHistoryPages, but where a test puts others.
// historyStep is the most of new values one settling adds: computers that add
// at the same moment, each counting the history as it was, go past the limits
// by that much each, at most, and the next settling anywhere adds nothing
// more. stubBytes is the room past historyBytes that the IDs of values that
// stay on their computer may take (network.StaysHere), so that Forget History
// reaches them; stubPages is that room in pages.
var (
	historyBytes = network.MostHistoryBytes
	historyPages = network.MostHistoryPages
	historyStep  = 2 << 20
	stubBytes    = 1 << 20
	stubPages    = 8
)

// pageRec is a page of a history, with its copies that open as one: held,
// come, and those a kakel removed since wrote (copyLeft).
type pageRec struct {
	id, of string
	n      int
	sr     *secretRec
}

// histOf is what a settling knows of the history of one record.
type histOf struct {
	// pages are its pages, by number.
	pages map[int]*pageRec
	// set is every value and tombstone they hold, joined.
	set []network.SecretEarlier
	// left are the IDs of values in set that only copies a kakel removed
	// since wrote hold: the vault file's own value by such an ID goes over
	// it, as a removed kakel may add values, never change one.
	left map[string]bool
	// waits says that a copy of one of its pages waits for a key.
	waits bool
}

// takePages takes the pages of histories out of st.recs, by the record whose
// history each is: a record is a page where a copy that opens is one, and its
// ID is the one its record and number make. A copy that isn't a page, of a
// record that is, is junk, and written over. The bool says that a copy of a
// page taken waits for a key (histOf.waits).
func (st *settling) takePages() (map[string]*histOf, bool) {
	out := map[string]*histOf{}
	wait := false
	for _, id := range slices.Sorted(maps.Keys(st.recs)) {
		sr := st.recs[id]
		var of string
		n := -1
		for _, c := range sr.copies() {
			if (c.is == copyOpen || c.is == copyLeft) && c.ver.Page() && network.SecretPageID(c.ver.Of, c.ver.N) == id {
				of, n = c.ver.Of, c.ver.N
				break
			}
		}
		if of == "" {
			continue
		}
		h := out[of]
		if h == nil {
			h = &histOf{pages: map[int]*pageRec{}, left: map[string]bool{}}
			out[of] = h
		}
		for _, c := range sr.copies() {
			switch {
			case c.is == copyWaits:
				wait, h.waits = true, true
			case (c.is == copyOpen || c.is == copyLeft) && !(c.ver.Page() && c.ver.Of == of && c.ver.N == n):
				c.is = copyJunk
				log.Printf("network: a copy of the synced secret %s isn't the page of a history it is named for: it is not taken", id)
			}
		}
		delete(st.recs, id)
		h.pages[n] = &pageRec{id: id, of: of, n: n, sr: sr}
	}
	for of, h := range out {
		var sets [][]network.SecretEarlier
		var left []network.SecretEarlier
		for _, k := range slices.Sorted(maps.Keys(h.pages)) {
			for _, c := range h.pages[k].sr.copies() {
				switch c.is {
				case copyOpen:
					sets = append(sets, c.ver.History)
				case copyLeft:
					left = append(left, c.ver.History...)
				}
			}
		}
		set, clashes := network.JoinHistoryClashes(sets...)
		if clashes > 0 {
			log.Printf("network: the history of the synced secret %s has %d earlier values by an ID another has with other content: of each, the one first by its bytes is kept", of, clashes)
		}
		// A kakel removed since adds what it kept, and forgets nothing, nor
		// changes anything: its key, stolen, still signs (row 48).
		known := map[string]bool{}
		for _, e := range set {
			known[e.ID] = true
		}
		var adds []network.SecretEarlier
		for _, e := range left {
			if !e.Gone && !known[e.ID] {
				adds = append(adds, e)
				h.left[e.ID] = true
			}
		}
		h.set = network.JoinHistory(set, adds)
	}
	return out, wait
}

// pagesWait are the records whose pages wait for a key, of those settled
// (ids): one with a copy of a page that waits (histOf.waits), or a page ID
// that a record whose copies all wait has. Such a record waits with its
// pages, as row 14 says: it never goes out ahead of the values it replaced,
// and nothing is settled of it until they open.
func (st *settling) pagesWait(hist map[string]*histOf, ids []string) map[string]bool {
	out := map[string]bool{}
	var unknown []string
	for id, sr := range st.recs {
		if len(sr.copies()) > 0 && !slices.ContainsFunc(sr.copies(), func(c *secretCopy) bool { return c.is != copyWaits }) {
			unknown = append(unknown, id)
		}
	}
	for _, id := range ids {
		h := hist[id]
		if h != nil && h.waits {
			out[id] = true
			continue
		}
		if len(unknown) == 0 {
			continue
		}
		n := len(unknown)
		if h != nil {
			n += len(h.pages)
		}
		for k := range n {
			if slices.Contains(unknown, network.SecretPageID(id, k)) {
				out[id] = true
				break
			}
		}
	}
	return out
}

// historyPlan is what a settling does with the histories: by record, the set
// each ends at, the records whose file items have earlier values that stay
// here, and what removed items keep here.
type historyPlan struct {
	sets map[string][]network.SecretEarlier
	// here are the records whose items have earlier values that stay on this
	// computer: past the limits, or too large for a page by themselves.
	here map[string]bool
	// removed is what the state keeps of removed items' own history
	// (secrets.SyncState.Removed).
	removed []secrets.RemovedHistory
	// forgotten are the IDs of earlier values forgotten anywhere.
	forgotten map[string]bool
}

// keptForgot are the IDs of the earlier values each item kept on this
// computer only has forgotten, by the record it was in network: also one
// removed here since, which may have gone before the settling said so.
func keptForgot(view secrets.SyncView, network string) map[string][]string {
	out := map[string][]string{}
	for _, k := range view.Kept {
		if k.Network == network && k.Record != "" && len(k.Forgot) > 0 {
			out[k.Record] = append(out[k.Record], k.Forgot...)
		}
	}
	for _, g := range view.Gone {
		if g.Network == network && g.Record != "" && len(g.Forgot) > 0 {
			out[g.Record] = append(out[g.Record], g.Forgot...)
		}
	}
	return out
}

// setSize is what set comes to in pages, and how many pages it fills.
func setSize(set []network.SecretEarlier) (int, int) {
	n := 0
	for _, e := range set {
		n += network.EarlierSize(e)
	}
	return n, len(network.HistoryPages(set))
}

// tombstones are those of set.
func tombstones(set []network.SecretEarlier) []network.SecretEarlier {
	return slices.DeleteFunc(slices.Clone(set), func(e network.SecretEarlier) bool { return !e.Gone })
}

// planHistory joins, for each record settled, its pages, the earlier values
// and forgotten IDs of the file's item that is it (by record, items), and
// those split off it in this settling (apart). A marker's history goes with
// its item, but for its tombstones, which stay for good: an item that comes
// back (row 13) never brings back what was forgotten. New values of the file
// are taken while the network's history keeps within its limits, and each
// settling's step; those past the limits stay in the file, and go as their
// IDs alone (network.StaysHere).
//
// What is forgotten anywhere is forgotten in every record where it is, by its
// ID: an item kept on this computer only forgets so, in the record it was,
// what its pages hold of what it has forgotten (kept), those from before it
// was kept. No ID goes where it isn't.
//
// removed is what removed items kept here of their own, by record: kept
// while the item is in Recently deleted, taken back as it comes back, and
// gone with the marker. orphan says of a record that nothing here has it:
// no copy, no mark.
func (st *settling) planHistory(hist map[string]*histOf, items map[string]secrets.Export, apart map[string][]network.SecretEarlier,
	kept map[string][]string, removed map[string]secrets.RemovedHistory, orphan func(id string) bool) historyPlan {
	plan := historyPlan{sets: map[string][]network.SecretEarlier{}, here: map[string]bool{}}
	// forgotten are the IDs forgotten anywhere: in any record's pages, by
	// any item of the file, or by one kept here. An earlier value has one ID
	// wherever it is, and an item that became another record, by Let sync or
	// a join, takes its history there: forgotten in one, it is in all.
	forgotten := map[string]bool{}
	plan.forgotten = forgotten
	for _, h := range hist {
		for _, e := range h.set {
			if e.Gone {
				forgotten[e.ID] = true
			}
		}
	}
	for _, it := range items {
		for _, f := range it.Forgot {
			forgotten[f] = true
		}
	}
	for _, f := range kept {
		for _, id := range f {
			forgotten[id] = true
		}
	}
	bytesNow, pagesNow, step := 0, 0, 0
	sizeOf := map[string][2]int{}
	for id, h := range hist {
		b, n := setSize(h.set)
		sizeOf[id] = [2]int{b, n}
		bytesNow += b
		pagesNow += n
	}
	for _, id := range slices.Sorted(maps.Keys(removed)) {
		if _, ok := st.final[id]; !ok {
			// It waits: kept as it is.
			plan.removed = append(plan.removed, removed[id])
		}
	}
	// A record not settled here, as it waits or hasn't come yet, has its
	// pages wait with it, as they are.
	for _, id := range slices.Sorted(maps.Keys(st.final)) {
		end := st.final[id]
		var synced []network.SecretEarlier
		h := hist[id]
		if h != nil {
			synced = h.set
		}
		rm, wasRemoved := removed[id]
		var forgot []network.SecretEarlier
		for _, f := range rm.Forgot {
			if network.ValidEarlierID(f) {
				forgot = append(forgot, network.Tombstone(f, st.now))
			}
		}
		if end.Marker() {
			// Row 41: the history goes with the item, for good, but what
			// was forgotten stays forgotten.
			if h != nil || len(forgot) > 0 {
				set := tombstones(network.JoinHistory(synced, forgot))
				plan.sets[id] = set
				b, n := setSize(set)
				bytesNow += b - sizeOf[id][0]
				pagesNow += n - sizeOf[id][1]
			}
			continue
		}
		set := network.JoinHistory(synced, apart[id], forgot)
		if end.Gone && wasRemoved {
			// In Recently deleted: what stayed here waits here, but what
			// the pages hold now.
			inSet := map[string]bool{}
			for _, e := range set {
				inSet[e.ID] = !e.Here
			}
			keep := secrets.RemovedHistory{Record: id}
			for _, e := range rm.History {
				if !inSet[e.ID] {
					keep.History = append(keep.History, e)
				}
			}
			if len(keep.History) > 0 {
				plan.removed = append(plan.removed, keep)
			}
		}
		if it, ok := items[id]; ok {
			byID := map[string]int{}
			for i, e := range set {
				byID[e.ID] = i
			}
			var fresh, stubs, gone []network.SecretEarlier
			for _, f := range it.Forgot {
				if network.ValidEarlierID(f) {
					gone = append(gone, network.Tombstone(f, st.now))
				}
			}
			for _, e := range it.History {
				se := earlierToSync(e)
				if at, known := byID[e.ID]; known {
					if h != nil && h.left[e.ID] && !se.Here && !set[at].Gone {
						// Only a removed kakel wrote it: this one's own
						// value goes over it.
						set[at] = se
					} else if set[at].Here && !se.Here {
						// Its ID went alone, as it stayed here: it goes
						// once there is room.
						fresh = append(fresh, se)
					}
					continue
				}
				if se.Here || network.EarlierFits(se) != nil {
					plan.here[id] = plan.here[id] || !se.Here
					stubs = append(stubs, network.StaysHere(se))
					continue
				}
				fresh = append(fresh, se)
			}
			var took []network.SecretEarlier
			for _, e := range fresh {
				n := network.EarlierSize(e)
				if step+n > historyStep && step > 0 {
					// The next settling takes it.
					continue
				}
				if bytesNow+n > historyBytes {
					plan.here[id] = true
					stubs = append(stubs, network.StaysHere(e))
					continue
				}
				bytesNow += n
				step += n
				took = append(took, e)
			}
			// The pages it fills, counted as they will be.
			for {
				_, n := setSize(network.JoinHistory(set, took, gone))
				if pagesNow-sizeOf[id][1]+n <= historyPages || len(took) == 0 {
					break
				}
				last := took[len(took)-1]
				took = took[:len(took)-1]
				bytesNow -= network.EarlierSize(last)
				plan.here[id] = true
				stubs = append(stubs, network.StaysHere(last))
			}
			set = network.JoinHistory(set, took, gone)
			for _, e := range stubs {
				n := network.EarlierSize(e)
				if bytesNow+n > historyBytes+stubBytes {
					continue
				}
				bytesNow += n
				set = network.JoinHistory(set, []network.SecretEarlier{e})
			}
		}
		// What is forgotten anywhere is forgotten here too, where it is,
		// by its ID: the file's item's own as well.
		var gone []network.SecretEarlier
		for _, e := range set {
			if !e.Gone && forgotten[e.ID] {
				gone = append(gone, network.Tombstone(e.ID, st.now))
			}
		}
		if it, ok := items[id]; ok {
			for _, e := range it.History {
				if forgotten[e.ID] {
					gone = append(gone, network.Tombstone(e.ID, st.now))
				}
			}
		}
		set = network.JoinHistory(set, gone)
		if len(set) == 0 && h == nil {
			continue
		}
		// What its pages fill, within the room the IDs that stay here have.
		for {
			_, n := setSize(set)
			if pagesNow-sizeOf[id][1]+n <= historyPages+stubPages {
				pagesNow += n - sizeOf[id][1]
				break
			}
			at := slices.IndexFunc(set, func(e network.SecretEarlier) bool { return e.Here })
			if at < 0 {
				pagesNow += n - sizeOf[id][1]
				break
			}
			set = slices.Delete(slices.Clone(set), at, at+1)
		}
		plan.sets[id] = set
	}
	// Pages of no record here, written before a record that a stop then
	// kept from the store (its item became a record anew): what is
	// forgotten anywhere is forgotten in them too, and nothing else changes.
	// They are written as their set fills them, as any record's are, where
	// they aren't so already: a computer that had one of them only wrote
	// the tombstone in a page of its own, and the page that holds the value
	// is written over too.
	for _, id := range slices.Sorted(maps.Keys(hist)) {
		h := hist[id]
		if _, settled := st.final[id]; settled || !orphan(id) || h.waits {
			continue
		}
		var gone []network.SecretEarlier
		for _, e := range h.set {
			if !e.Gone && forgotten[e.ID] {
				gone = append(gone, network.Tombstone(e.ID, st.now))
			}
		}
		plan.sets[id] = network.JoinHistory(h.set, gone)
	}
	return plan
}

// writePages writes the pages each record's set fills, where a copy held or
// come isn't that page already, and empties those it no longer fills. Each
// copy come that is settled so is noted, as for items. A record at a page's ID
// that isn't a page, and doesn't wait for a key, is junk, and written over.
func (st *settling) writePages(hist map[string]*histOf, plan historyPlan) error {
	for _, id := range slices.Sorted(maps.Keys(plan.sets)) {
		pages := network.HistoryPages(plan.sets[id])
		n := len(pages)
		if h := hist[id]; h != nil {
			for k := range h.pages {
				n = max(n, k+1)
			}
		}
		if st.unopened(id, n) {
			// A page of it can't be opened here yet, as it waits for a key:
			// none of its pages is written until it opens.
			continue
		}
		for k := range n {
			var set []network.SecretEarlier
			if k < len(pages) {
				set = pages[k]
			}
			pid := network.SecretPageID(id, k)
			p := &pageRec{id: pid, of: id, n: k, sr: &secretRec{}}
			if h := hist[id]; h != nil && h.pages[k] != nil {
				p = h.pages[k]
			} else if sr := st.recs[pid]; sr != nil {
				// Not a page, at a page's ID: no kakel writes such a
				// record, so it is junk, and the page goes over it.
				log.Printf("network: the synced secret %s is at the ID of a page of a history, and isn't one: the page is written over it", pid)
				for _, c := range sr.copies() {
					c.is = copyJunk
				}
				delete(st.recs, pid)
				delete(st.final, pid)
				p.sr = sr
			}
			if p.sr.held == nil && len(set) == 0 && len(p.sr.came) == 0 {
				continue
			}
			page := network.NewSecretPage(id, k, set, st.m.Info.Device, st.m.Info.DeviceName, st.now)
			if err := st.writeAs(pid, page, p.sr, nil, network.SamePage); err != nil {
				return err
			}
			var sls []network.Sealed
			for _, c := range p.sr.came {
				sls = append(sls, c.sl)
			}
			if len(sls) > 0 {
				if err := st.m.Store.SettledBeside(pid, sls); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// unopened reports whether any of the first n pages of the history of id is
// a record here whose copies all wait for a key, so that it can't be told
// whether it is that page.
func (st *settling) unopened(id string, n int) bool {
	for k := range n {
		sr := st.recs[network.SecretPageID(id, k)]
		if sr != nil && len(sr.copies()) > 0 && !slices.ContainsFunc(sr.copies(), func(c *secretCopy) bool { return c.is != copyWaits }) {
			return true
		}
	}
	return false
}

// historyFor is the earlier values the file's item of a record has, by the
// plan: what its set holds that isn't a tombstone, and the file's own that
// stay here or wait for room. One whose value stays on another computer is
// its ID alone (secrets.Earlier.Elsewhere); where the value is this file's
// own, it is kept. nil where the plan says nothing of the record, as it
// waits: then the item keeps what it has.
func historyFor(plan historyPlan, id string, it secrets.Export, has bool) ([]secrets.Earlier, bool) {
	set, ok := plan.sets[id]
	if !ok {
		if has {
			return it.History, true
		}
		return nil, true
	}
	gone := map[string]bool{}
	for _, e := range set {
		if e.Gone {
			gone[e.ID] = true
		}
	}
	own := map[string]secrets.Earlier{}
	if has {
		for _, e := range it.History {
			if !e.Elsewhere {
				own[e.ID] = e
			}
		}
	}
	var out []secrets.Earlier
	seen := map[string]bool{}
	for _, e := range set {
		switch {
		case e.Gone:
			continue
		case e.Here:
			if o, ok := own[e.ID]; ok {
				out = append(out, o)
			} else {
				out = append(out, earlierFromSync(e))
			}
		default:
			out = append(out, earlierFromSync(e))
		}
		seen[e.ID] = true
	}
	if has {
		// What stays here, past the limits or too large, or waits for the
		// next settling: kept as it is.
		for _, e := range it.History {
			if !seen[e.ID] && !gone[e.ID] && !slices.Contains(it.Forgot, e.ID) {
				out = append(out, e)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b secrets.Earlier) int {
		if c := a.At.Compare(b.At); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, true
}

// sameHistory reports whether two lists of earlier values say the same.
func sameHistory(a, b []secrets.Earlier) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	ra, err1 := json.Marshal(a)
	rb, err2 := json.Marshal(b)
	same := err1 == nil && err2 == nil && bytes.Equal(ra, rb)
	clear(ra)
	clear(rb)
	return same
}

// earlierToSync is the file's earlier value e as a page holds it. The key file
// a passphrase opened is a path on this computer, and isn't sent. One whose
// value stays on another computer is its ID alone.
func earlierToSync(e secrets.Earlier) network.SecretEarlier {
	if e.Elsewhere {
		return network.SecretEarlier{ID: e.ID, At: millis(e.At), By: e.By, From: e.From, Here: true}
	}
	it := &network.SecretItem{Kind: string(e.Kind), Name: e.Name, User: e.User, Value: e.Value, URL: e.URL,
		Notes: e.Notes, Logins: nonEmpty(slices.Clone(e.Logins)), Key: bytes.Clone(e.Key)}
	if len(it.Key) == 0 {
		it.Key = nil
	}
	out := network.SecretEarlier{ID: e.ID, At: millis(e.At), By: e.By, From: e.From, Item: it}
	for _, f := range e.Changed {
		out.Changed = append(out.Changed, string(f))
	}
	return out
}

// earlierFromSync is the page's earlier value e as the file holds it.
func earlierFromSync(e network.SecretEarlier) secrets.Earlier {
	out := secrets.Earlier{ID: e.ID, From: e.From, By: e.By, Elsewhere: e.Here}
	if e.At > 0 {
		out.At = time.UnixMilli(e.At).UTC()
	}
	if it := e.Item; it != nil {
		out.Kind, out.Name, out.User, out.Value, out.URL, out.Notes = secrets.Kind(it.Kind), it.Name, it.User, it.Value, it.URL, it.Notes
		out.Logins, out.Key = slices.Clone(it.Logins), bytes.Clone(it.Key)
		if len(out.Key) == 0 {
			out.Key = nil
		}
		for _, f := range e.Changed {
			out.Changed = append(out.Changed, secrets.Field(f))
		}
	}
	return out
}
