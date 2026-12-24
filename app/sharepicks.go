package app

import (
	"log"
	"slices"
	"strconv"

	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// Picks that last.
//
// A share picks windows and panes by the ids this run of kakel gives
// them, and the next run counts them again from p1. So each pick also
// keeps the name that lasts: the layout a window was opened from, and
// the layout and slot a pane was (settings.ShareItem's Layout and Slot).
// A pane keeps its layout and slot for as long as it lives (fromSlot),
// and a window its layout and the layout's Rev (ownWin.fromLayout and
// fromRev).
//
// A name stands only while the layout holds it: the layout is on the
// list, and has that slot, or for a window still has the Rev it was
// opened or saved with. Layout IDs and slot names are given at random,
// so a layout removed and another saved under its name, or a window
// saved again after its panes were moved, never gives a share a pane it
// was not picked as. Each time the layouts change, the picks open now
// are named again by their names as they stand. Those not open keep
// their names: while the layout is gone, or lacks the slot, they match
// nothing, and Undo or a save that brings the slot back makes them
// match again.
//
// As kakel starts, settings.StartShares marks every pick Gone, and a
// pick whose window or pane closes is marked Gone too. When a layout
// opens, its window and then each pane as it starts are found by those
// names, and the share has them again, as it was: on stays on. A pick
// from no layout cannot be found, and its share's page says so, with
// Remove. With a layout open twice, the share has the window that
// opened first, and its page says so.

// paneSlot is the layout and the slot in it a pane stands for.
type paneSlot struct{ layout, slot string }

// RemovePick takes Item, a window or pane not open now, out of the
// share with ID.
type RemovePick struct {
	ID   string
	Item settings.ShareItem
}

// PickNotes is what a share's page says about its windows and panes.
type PickNotes struct {
	// Gone are its windows and panes not open now.
	Gone []GonePick
	// Back are what its windows and panes found again, after they
	// closed in this run, are called.
	Back []string
	// Unkept are the windows holding its windows and panes from no
	// layout, which a restart loses: saved as a layout, they last.
	Unkept []PickWindow
	// Twice are the names of the layouts it has panes or a window of
	// that are open in more than one window, in the order of the list.
	// TwiceFirst says it has all of them in the window that opened
	// first, as it has after a restart.
	Twice      []string
	TwiceFirst bool
	// Empty says it has nothing left in it to give, while it has picks
	// not open now.
	Empty bool
}

// GonePick is a window or pane of a share not open now. Closed says it
// closed in this run; otherwise it was not open since kakel restarted.
// Layout is the name of the layout it comes back with, or "".
type GonePick struct {
	Item   settings.ShareItem
	Closed bool
	Layout string
}

// sharePicks is what this run knows of shares' picks beyond the
// settings: those that closed, and those found again after they did.
type sharePicks struct {
	// closed are the picks whose window or pane closed in this run, by
	// share, lasting name and the id it had (closedKey), each with when
	// it closed (app.fills then): it is found again only in a copy of
	// its layout opened after, never in one open all along that it was
	// not.
	closed map[string]int
	// back are the picks found again after they closed, by share, then
	// by kind and id.
	back map[string]map[string]bool
	// handed counts, by closedKey, the agent shares' Gone picks handed
	// a pane again: each one so counted, and no other, gives way to the
	// pane it found, as the share's items are kept next.
	handed map[string]int
}

// copyFilled is when the copy of a layout that window or pane id, of
// kind, is in was opened: app.fills as the layout filled the window,
// or 0 for none. A pane's is its copy's, not when the pane itself
// started, which for one on a server is after the dial, and for one
// that failed after Retry.
func (a *app) copyFilled(kind, id string) int {
	if kind == settings.ItemWindow {
		if w := a.liveWin(id); w != nil {
			return w.filled
		}
		return 0
	}
	if s := a.slots[id]; s != nil {
		return s.filled
	}
	return a.paneFills[id]
}

// closedKey names a share's pick, closed in this run, by its lasting
// name and the id it had: two picks of one slot, in two copies of its
// layout, are two.
func closedKey(share string, it settings.ShareItem) string {
	return share + "\x00" + it.Kind + "\x00" + it.Layout + "\x00" + it.Slot + "\x00" + it.ID
}

// liveKey names a share's pick by its kind and id in this run.
func liveKey(it settings.ShareItem) string { return it.Kind + "\x00" + it.ID }

// layoutNamed is the layout with id, as the list holds it now.
func (a *app) layoutNamed(id string) (settings.SavedLayout, bool) {
	if id == "" {
		return settings.SavedLayout{}, false
	}
	i := slices.IndexFunc(a.st.Layouts, func(l settings.SavedLayout) bool { return l.ID == id })
	if i < 0 {
		return settings.SavedLayout{}, false
	}
	return a.st.Layouts[i], true
}

// stands reports whether s names a slot of a layout on the list now.
func (a *app) stands(s paneSlot) bool {
	l, ok := a.layoutNamed(s.layout)
	if !ok || s.slot == "" {
		return false
	}
	_, ok = l.Panes[s.slot]
	return ok
}

// rawSlot is the layout and slot pane id was opened from, or saved
// into, whether or not the layout still holds it. A pane still waiting
// to start stands for its slot.
func (a *app) rawSlot(id string) paneSlot {
	if s := a.slots[id]; s != nil {
		if s.link.layout != "" {
			return paneSlot{layout: s.link.layout, slot: s.link.slot}
		}
		return paneSlot{layout: s.layout, slot: s.name}
	}
	return a.fromSlot[id]
}

// slotOf is the layout and slot pane id stands for, or empty for a pane
// from no layout, or from a slot its layout no longer holds.
func (a *app) slotOf(id string) paneSlot {
	if s := a.rawSlot(id); a.stands(s) {
		return s
	}
	return paneSlot{}
}

// winLayout is the layout window w stands for: the one it was opened
// from or last saved as, while the layout is on the list with the Rev
// it had then. "" for none.
func (a *app) winLayout(w *ownWin) string {
	if l, ok := a.layoutNamed(w.fromLayout); ok && l.Rev == w.fromRev {
		return l.ID
	}
	return ""
}

// livePane reports whether id is a pane open now, and not one waiting
// to start.
func (a *app) livePane(id string) bool {
	if a.slots[id] != nil {
		return false
	}
	return slices.ContainsFunc(a.st.Panes, func(p Pane) bool { return p.ID == id })
}

// liveWin is kakel's own window numbered as item id, or nil.
func (a *app) liveWin(id string) *ownWin {
	n, err := strconv.Atoi(id)
	if err != nil {
		return nil
	}
	if w := a.winByID(n); w != nil && !w.gone {
		return w
	}
	return nil
}

// winRank is where window n stands among those open, in the order they
// opened, or -1.
func (a *app) winRank(n int) int {
	return slices.IndexFunc(a.liveWins(), func(w *ownWin) bool { return w.id == n })
}

// pickWindowTitle is how a window is named among what to pick: what it
// is called, and the pane in front in it.
func (a *app) pickWindowTitle(w *ownWin) string {
	title := w.called
	if title == "" {
		title = "Window " + strconv.Itoa(w.id)
	}
	if f := a.focusIn(w); f != "" {
		if t := a.titleOf(f); t != "" {
			title += ": " + t
		}
	}
	return title
}

// bound reports whether item it names a window or pane open now.
func (a *app) bound(it settings.ShareItem) bool {
	if !it.Live() {
		return false
	}
	if it.Kind == settings.ItemWindow {
		return a.liveWin(it.ID) != nil
	}
	return a.livePane(it.ID)
}

// nameStands reports whether the lasting name of item it, not open
// now, still names something a layout opens: its layout is on the list,
// and has its slot.
func (a *app) nameStands(it settings.ShareItem) bool {
	if !it.Lasts() {
		return false
	}
	if it.Kind == settings.ItemWindow {
		_, ok := a.layoutNamed(it.Layout)
		return ok
	}
	return a.stands(paneSlot{layout: it.Layout, slot: it.Slot})
}

// stampPicks names items again, as the layouts are now: each window and
// pane open now by its layout, and a pane's slot, or none, and what it
// is called. One not open keeps its name: while its layout is off the
// list, or no longer has its slot, the name stands for nothing
// (nameStands), and it matches nothing. Layout ids and slot names are
// random and never given again, so the name stands once more only if
// Undo puts its layout back. It reports whether any changed.
func (a *app) stampPicks(items []settings.ShareItem) bool {
	differs := false
	for i, it := range items {
		was := it
		switch {
		case !it.Picked(), !a.bound(it):
			continue
		case it.Kind == settings.ItemWindow:
			w := a.liveWin(it.ID)
			items[i].Layout, items[i].Slot, items[i].Title = a.winLayout(w), "", a.pickWindowTitle(w)
		default:
			s := a.slotOf(it.ID)
			items[i].Layout, items[i].Slot, items[i].Title = s.layout, s.slot, a.titleOf(it.ID)
		}
		differs = differs || items[i] != was
	}
	return differs
}

// keptPicks are agent share id's items: now, the panes it has, each
// with its lasting name, then those of was not open now, as Gone, but
// for each one handed a pane again (sharePicks.handed). Two picks of one
// slot are two: one found again leaves the other to wait. Off is a
// pause, so they are kept whether the share is on or off. As kakel
// quits, closing every pane, they stay as they were, to be found again
// in the next run.
func (a *app) keptPicks(id string, was, now []settings.ShareItem) []settings.ShareItem {
	if a.gone {
		return was
	}
	a.stampPicks(now)
	for _, it := range was {
		if !it.Gone {
			continue
		}
		if k := closedKey(id, it); a.picks.handed[k] > 0 {
			a.picks.handed[k]--
			if a.picks.handed[k] == 0 {
				delete(a.picks.handed, k)
			}
			continue
		}
		now = append(now, it)
	}
	return now
}

// layoutsChanged takes the layouts as the settings hold them now, and
// names every share's picks open now again by them.
func (a *app) layoutsChanged() {
	if a.settings == nil {
		return
	}
	a.st.Layouts = a.settings.Layouts()
	for _, sh := range a.settings.Shares() {
		if !a.stampPicks(slices.Clone(sh.What.Items)) {
			continue
		}
		a.keep("the share's picks", a.settings.EditShare(sh.ID, func(sh *settings.Share) {
			a.stampPicks(sh.What.Items)
		}))
	}
	a.showServing()
}

// pickClosed marks the picks of window or pane id, of kind, Gone, as it
// closes: shown with Remove, and found again only by its lasting name,
// as its layout opens again. Quitting leaves them as they are, for the
// next run to find.
func (a *app) pickClosed(kind, id string) {
	if a.settings == nil || a.gone {
		return
	}
	var off []settings.Share
	for _, sh := range a.settings.Shares() {
		if !slices.ContainsFunc(sh.What.Items, func(it settings.ShareItem) bool {
			return it.Kind == kind && it.Live() && it.ID == id
		}) {
			continue
		}
		a.keep("the share's picks", a.settings.EditShare(sh.ID, func(s *settings.Share) {
			for i, it := range s.What.Items {
				if it.Kind != kind || !it.Live() || it.ID != id {
					continue
				}
				s.What.Items[i].Gone = true
				if a.picks.closed == nil {
					a.picks.closed = map[string]int{}
				}
				a.picks.closed[closedKey(s.ID, s.What.Items[i])] = a.fills
				delete(a.picks.back[s.ID], liveKey(it))
			}
		}))
		log.Printf("share %q gives %s no more: it closed", sh.Name, kind+" "+id)
		// A share of a window alone, made by Share this window…, whose
		// window closed for good is turned off, as closing the window
		// ended its link before there were shares. Off is a pause: it
		// keeps all it has, and Share this window… takes it again. One
		// whose window comes back with its layout waits for it, on.
		if now, ok := a.settings.Share(sh.ID); ok && now.On && madeForAWindow(now) && givesNothingEver(now) {
			off = append(off, now)
		}
	}
	for _, sh := range off {
		if err := a.turnShare(sh.ID, false); err != nil {
			a.failed("Couldn't turn "+strconv.Quote(sh.Name)+" off", reason(err))
			continue
		}
		log.Printf("share %q is off: what it gave closed", sh.Name)
	}
	if len(off) > 0 {
		a.showServing()
	}
}

// agentPick is a pane an agent share, by its saved id, has again, with
// what it allowed.
type agentPick struct {
	share, id string
	may       settings.AgentMay
	// pick is the Gone pick that found it, by closedKey.
	pick string
}

// findPicks finds the windows and panes shares lost, as kakel restarted
// or as they closed, among those open now, by their lasting names: the
// one in the window that opened first. Each agent share is handed its
// own panes again, each with what it allowed, on or off.
func (a *app) findPicks() {
	if a.settings == nil {
		return
	}
	var agentGets []agentPick
	found := false
	for _, sh := range a.settings.Shares() {
		items := slices.Clone(sh.What.Items)
		changed := false
		for i, it := range items {
			if !it.Lasts() || a.bound(it) {
				continue
			}
			since, closed := a.picks.closed[closedKey(sh.ID, it)]
			if !closed {
				since = 0
			}
			id := a.lastingNamed(it, items, since)
			if id == "" {
				continue
			}
			if sh.ForAgent() {
				// An agent share holds its panes itself, and keeps them
				// as it is handed them, the pick giving way to the pane.
				// Here the pane is only marked as its, for another pick
				// of the same slot not to find it too.
				if it.Agent != nil {
					agentGets = append(agentGets, agentPick{share: sh.ID, id: id, may: *it.Agent, pick: closedKey(sh.ID, it)})
				}
				items[i].ID, items[i].Gone = id, false
				continue
			}
			items[i].ID, items[i].Gone = id, false
			changed = true
			if closed {
				delete(a.picks.closed, closedKey(sh.ID, it))
				if a.picks.back == nil {
					a.picks.back = map[string]map[string]bool{}
				}
				if a.picks.back[sh.ID] == nil {
					a.picks.back[sh.ID] = map[string]bool{}
				}
				a.picks.back[sh.ID][liveKey(items[i])] = true
			}
			log.Printf("share %q has %s again", sh.Name, a.pickWords(items[i]))
		}
		if changed {
			found = true
			a.keep("the share's picks", a.settings.EditShare(sh.ID, func(s *settings.Share) {
				s.What.Items = items
			}))
		}
	}
	if a.handAgentPicks(agentGets) {
		found = true
	}
	if found {
		a.keepScopes()
		a.showServing()
	}
}

// lastingNamed is the id of the window or pane open now that item it
// names by its lasting name, and that no other of items has, or "". Of
// several, it is the one in the window that opened first; while that
// window's pane is still starting, it is "", to wait for it.
//
// The rule: a window or pane matches a pick only if the copy of the
// layout it is in was filled after the pick closed. Closed is when the
// pick closed in this run (app.fills then), or 0 for one gone since
// kakel started, which closed before any copy this run filled. Copies
// a layout fills count from 1, and a window or pane no layout filled
// this run, or saved into a layout it was not filled from, counts 0.
// So one open all along was never picked, even of its layout, whether
// it was still dialling, failed and was retried, was moved to another
// window, or was saved over the layout since.
func (a *app) lastingNamed(it settings.ShareItem, items []settings.ShareItem, closed int) string {
	if !a.nameStands(it) {
		return ""
	}
	taken := func(id string) bool {
		return a.copyFilled(it.Kind, id) <= closed ||
			slices.ContainsFunc(items, func(o settings.ShareItem) bool { return o.Kind == it.Kind && o.Live() && o.ID == id })
	}
	if it.Kind == settings.ItemWindow {
		for _, w := range a.liveWins() {
			if id := strconv.Itoa(w.id); a.winLayout(w) == it.Layout && !taken(id) {
				return id
			}
		}
		return ""
	}
	want := paneSlot{layout: it.Layout, slot: it.Slot}
	best, bestRank := "", -1
	for _, p := range a.st.Panes {
		if a.slotOf(p.ID) != want || taken(p.ID) {
			continue
		}
		if s := a.slots[p.ID]; s != nil && s.failed {
			// It will not start until Retry: the next window's has it.
			continue
		}
		n, _ := a.paneWin(p.ID)
		if r := a.winRank(n); best == "" || r < bestRank {
			best, bestRank = p.ID, r
		}
	}
	if best == "" || !a.livePane(best) {
		return ""
	}
	return best
}

// pickWords names item it for the Window Log.
func (a *app) pickWords(it settings.ShareItem) string {
	if it.Kind == settings.ItemWindow {
		return "window " + it.ID
	}
	return a.paneForLogID(it.ID)
}

// paneForLogID names pane id for the Window Log.
func (a *app) paneForLogID(id string) string {
	if i := slices.IndexFunc(a.st.Panes, func(p Pane) bool { return p.ID == id }); i >= 0 {
		return a.paneForLog(a.st.Panes[i])
	}
	return "pane " + id
}

// removePick takes a window or pane not open now out of a share.
func (a *app) removePick(in RemovePick) error {
	if a.settings == nil {
		return errNoSettings
	}
	return a.settings.EditShare(in.ID, func(sh *settings.Share) {
		sh.What.Items = slices.DeleteFunc(sh.What.Items, func(it settings.ShareItem) bool {
			return it.Gone && it.Kind == in.Item.Kind && it.ID == in.Item.ID && it.Layout == in.Item.Layout && it.Slot == in.Item.Slot
		})
	})
}

// pickNotes is what share sh's page says about its windows and panes.
func (a *app) pickNotes(sh settings.Share) PickNotes {
	var out PickNotes
	if sh.What.Everything {
		return out
	}
	gives := false
	unkept := map[int]bool{}
	// twice are the layouts open more than once it has something of, and
	// whether all it has of each is in the window that opened first.
	twice := map[string]bool{}
	note := func(layout string, first bool) {
		if was, ok := twice[layout]; ok {
			first = first && was
		}
		twice[layout] = first
	}
	for _, it := range sh.What.Items {
		switch {
		case !it.Picked():
			gives = true
		case !a.bound(it):
			if it.Gone {
				g := GonePick{Item: it}
				_, g.Closed = a.picks.closed[closedKey(sh.ID, it)]
				if l, ok := a.layoutNamed(it.Layout); ok && a.nameStands(it) {
					g.Layout = l.Name
				}
				out.Gone = append(out.Gone, g)
			}
		default:
			gives = true
			if a.picks.back[sh.ID][liveKey(it)] {
				out.Back = append(out.Back, it.Title)
			}
			if it.Kind == settings.ItemWindow {
				w := a.liveWin(it.ID)
				l := a.winLayout(w)
				if l == "" {
					unkept[w.id] = true
				} else if wins := a.layoutWins(l); len(wins) > 1 {
					note(l, wins[0] == w)
				}
				continue
			}
			s := a.slotOf(it.ID)
			n, _ := a.paneWin(it.ID)
			if s.layout == "" {
				unkept[n] = true
			} else if ranks := a.slotRanks(s); len(ranks) > 1 {
				note(s.layout, a.winRank(n) == slices.Min(ranks))
			}
		}
	}
	out.Empty = !gives && len(out.Gone) > 0
	for _, w := range a.shownWins() {
		if unkept[w.id] {
			out.Unkept = append(out.Unkept, PickWindow{N: w.id, Title: a.pickWindowTitle(w)})
		}
	}
	out.TwiceFirst = true
	for _, l := range a.st.Layouts {
		if first, ok := twice[l.ID]; ok {
			out.Twice = append(out.Twice, l.Name)
			out.TwiceFirst = out.TwiceFirst && first
		}
	}
	return out
}

// layoutWins are the windows open now that stand for layout id, in the
// order they opened.
func (a *app) layoutWins(id string) []*ownWin {
	var out []*ownWin
	for _, w := range a.liveWins() {
		if a.winLayout(w) == id {
			out = append(out, w)
		}
	}
	return out
}

// slotRanks are where the windows stand, in the order they opened, of
// the panes open now, or waiting to start, that stand for slot s.
func (a *app) slotRanks(s paneSlot) []int {
	var out []int
	for _, p := range a.st.Panes {
		if a.slotOf(p.ID) == s {
			n, _ := a.paneWin(p.ID)
			out = append(out, a.winRank(n))
		}
	}
	return out
}

// sharingNotes is s with what each share's page says about its windows
// and panes as they are now, each agent share's too.
func (a *app) sharingNotes(s Sharing) Sharing {
	if a.settings == nil {
		return s
	}
	s.Shares = slices.Clone(s.Shares)
	for i, sh := range s.Shares {
		if now, ok := a.settings.Share(sh.ID); ok {
			s.Shares[i].Picks = a.pickNotes(now)
		}
		if len(sh.In) == 0 || sh.ID == settings.EverythingID {
			continue
		}
		in := slices.Clone(sh.In)
		for j, g := range in {
			if c := a.shareClient(g.ID); c != nil && !c.Waiting() {
				in[j].Windows = a.windowsSeen(c)
			}
		}
		s.Shares[i].In = in
	}
	return s
}

// shareClient is the guest of a share named id to KickGuest, or nil.
func (a *app) shareClient(id string) *serve.Client {
	for _, c := range a.shares.clients {
		if a.shares.ids[c] == id {
			return c
		}
	}
	return nil
}

// handAgentPicks hands each agent share the panes it got again, each
// with what it allowed, and reports whether any took one. A share that
// is off takes them too, as off is a pause: on again, it gives them.
func (a *app) handAgentPicks(got []agentPick) bool {
	took := false
	touched := map[*share]bool{}
	for _, g := range got {
		sh, err := a.agentShare(g.share)
		if err != nil {
			continue
		}
		if a.terminal(g.id) == nil || a.agentCannot(g.id) != "" || sh.panes[g.id] != nil {
			continue
		}
		// The pick gives way to the pane as the share's items are kept,
		// and is closed no more.
		if a.picks.handed == nil {
			a.picks.handed = map[string]int{}
		}
		a.picks.handed[g.pick]++
		delete(a.picks.closed, g.pick)
		a.handInto(sh, g.id).may = g.may
		log.Printf("%s has %s again", a.agentName(sh), a.paneForLogID(g.id))
		touched[sh], took = true, true
	}
	for sh := range touched {
		a.keepAgentPanes(sh)
	}
	if took {
		a.showShare()
	}
	return took
}
