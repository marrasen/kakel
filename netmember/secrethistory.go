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
var (
	historyBytes = network.MostHistoryBytes
	historyPages = network.MostHistoryPages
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
}

// takePages takes the pages of histories out of st.recs, by the record whose
// history each is: a record is a page where a copy that opens is one, and its
// ID is the one its record and number make. A copy that isn't a page, of a
// record that is, is junk, and written over. pagesWait says that a page may
// wait for a key: no page is written in this settling then, as one that waits
// can't be told from a page of any record.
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
		for _, c := range sr.copies() {
			switch {
			case c.is == copyWaits:
				wait = true
			case (c.is == copyOpen || c.is == copyLeft) && !(c.ver.Page() && c.ver.Of == of && c.ver.N == n):
				c.is = copyJunk
				log.Printf("network: a copy of the synced secret %s isn't the page of a history it is named for: it is not taken", id)
			}
		}
		delete(st.recs, id)
		h := out[of]
		if h == nil {
			h = &histOf{pages: map[int]*pageRec{}}
			out[of] = h
		}
		h.pages[n] = &pageRec{id: id, of: of, n: n, sr: sr}
	}
	for _, h := range out {
		var sets [][]network.SecretEarlier
		for _, p := range h.pages {
			for _, c := range p.sr.copies() {
				switch c.is {
				case copyOpen:
					sets = append(sets, c.ver.History)
				case copyLeft:
					// A kakel removed since adds what it kept, and forgets
					// nothing: its key, stolen, still signs (row 48).
					sets = append(sets, slices.DeleteFunc(slices.Clone(c.ver.History), func(e network.SecretEarlier) bool { return e.Gone }))
				}
			}
		}
		h.set = network.JoinHistory(sets...)
	}
	return out, wait
}

// historyPlan is what a settling does with the histories: by record, the set
// each ends at, and the items of the file whose values stay here.
type historyPlan struct {
	sets map[string][]network.SecretEarlier
	// here are the IDs of the file's items with earlier values that stay on
	// this computer: past the limits, or too large for a page by itself.
	here map[string]bool
}

// keptForgot are the IDs of the earlier values each item kept on this
// computer only had forgotten as it was kept, by the record it was in
// network.
func keptForgot(view secrets.SyncView, network string) map[string][]string {
	out := map[string][]string{}
	for _, k := range view.Kept {
		if k.Network == network && k.Record != "" && len(k.Forgot) > 0 {
			out[k.Record] = append(out[k.Record], k.Forgot...)
		}
	}
	return out
}

// planHistory joins, for each record settled, its pages, the earlier values
// and forgotten IDs of the file's item that is it (by record, items), and
// those split off it in this settling (apart). A marker's history is gone
// with its item. New values of the file are taken while the network's
// history keeps within its limits; the rest stay in the file.
//
// An item kept on this computer only forgets, in the record it was, what its
// pages still hold of what it had forgotten as it was kept (kept): a
// forgetting whose tombstones hadn't gone yet reaches the others all the
// same. What it forgets once kept is its own, and no other ID goes.
func (st *settling) planHistory(hist map[string]*histOf, items map[string]secrets.Export, apart map[string][]network.SecretEarlier, kept map[string][]string) historyPlan {
	plan := historyPlan{sets: map[string][]network.SecretEarlier{}, here: map[string]bool{}}
	bytesNow, pagesNow := 0, 0
	for _, h := range hist {
		for _, p := range h.pages {
			if p.sr.held != nil && p.sr.held.is == copyOpen {
				bytesNow += network.PageSize(p.sr.held.ver)
				pagesNow++
			}
		}
	}
	// A record not settled here, as it waits or hasn't come yet, has its
	// pages wait with it, as they are.
	for _, id := range slices.Sorted(maps.Keys(st.final)) {
		end := st.final[id]
		if end.Marker() {
			// Row 41: the history goes with the item, for good.
			if hist[id] != nil {
				plan.sets[id] = nil
			}
			continue
		}
		var synced []network.SecretEarlier
		if h := hist[id]; h != nil {
			synced = h.set
		}
		set := network.JoinHistory(synced, apart[id])
		it, ok := items[id]
		if ok {
			known := map[string]bool{}
			for _, e := range set {
				known[e.ID] = true
			}
			var fresh, gone []network.SecretEarlier
			for _, f := range it.Forgot {
				if network.ValidEarlierID(f) {
					gone = append(gone, network.Tombstone(f, st.now))
				}
			}
			for _, e := range it.History {
				if known[e.ID] {
					continue
				}
				se := earlierToSync(e)
				if network.EarlierFits(se) != nil {
					plan.here[it.ID] = true
					continue
				}
				fresh = append(fresh, se)
			}
			var took []network.SecretEarlier
			for _, e := range fresh {
				n := len(e.ID) + 64
				if raw, err := json.Marshal(e); err == nil {
					n = len(raw)
				}
				if bytesNow+n > historyBytes || pagesNow >= historyPages {
					plan.here[it.ID] = true
					continue
				}
				bytesNow += n
				took = append(took, e)
			}
			set = network.JoinHistory(set, took, gone)
		}
		if f := kept[id]; len(f) > 0 {
			var gone []network.SecretEarlier
			for _, e := range set {
				if !e.Gone && slices.Contains(f, e.ID) {
					gone = append(gone, network.Tombstone(e.ID, st.now))
				}
			}
			set = network.JoinHistory(set, gone)
		}
		if len(set) == 0 && hist[id] == nil {
			continue
		}
		plan.sets[id] = set
	}
	return plan
}

// writePages writes the pages each record's set fills, where a copy held or
// come isn't that page already, and empties those it no longer fills. Each
// copy come that is settled so is noted, as for items.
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
// a record here that isn't known as a page: one whose copies all wait for a
// key.
func (st *settling) unopened(id string, n int) bool {
	for k := range n {
		if st.recs[network.SecretPageID(id, k)] != nil {
			return true
		}
	}
	return false
}

// historyFor is the earlier values the file's item of a record has, by the
// plan: what its set holds that isn't a tombstone, and the file's own that
// stay here. nil where the plan says nothing of the record, as it waits:
// then the item keeps what it has.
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
	var out []secrets.Earlier
	seen := map[string]bool{}
	for _, e := range set {
		if !e.Gone {
			out = append(out, earlierFromSync(e))
			seen[e.ID] = true
		}
	}
	if has {
		// What stays here, past the limits or too large: kept as it is.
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
// a passphrase opened is a path on this computer, and isn't sent.
func earlierToSync(e secrets.Earlier) network.SecretEarlier {
	it := &network.SecretItem{Kind: string(e.Kind), Name: e.Name, User: e.User, Value: e.Value, URL: e.URL,
		Notes: e.Notes, Logins: nonEmpty(slices.Clone(e.Logins)), Key: bytes.Clone(e.Key)}
	if len(it.Key) == 0 {
		it.Key = nil
	}
	return network.SecretEarlier{ID: e.ID, At: millis(e.At), By: e.By, From: e.From, Item: it}
}

// earlierFromSync is the page's earlier value e as the file holds it.
func earlierFromSync(e network.SecretEarlier) secrets.Earlier {
	out := secrets.Earlier{ID: e.ID, From: e.From, By: e.By}
	if e.At > 0 {
		out.At = time.UnixMilli(e.At).UTC()
	}
	if it := e.Item; it != nil {
		out.Kind, out.Name, out.User, out.Value, out.URL, out.Notes = secrets.Kind(it.Kind), it.Name, it.User, it.Value, it.URL, it.Notes
		out.Logins, out.Key = slices.Clone(it.Logins), bytes.Clone(it.Key)
		if len(out.Key) == 0 {
			out.Key = nil
		}
	}
	return out
}
