package app

import (
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// pickRun is one run of kakel on the settings file at path: a program
// as openingApp makes it, reading that file, serving from dir.
func pickRun(t *testing.T, path, dir string) (*app, *atomic.Int32) {
	t.Helper()
	a, opened := openingApp(t)
	s, err := settings.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	a.settings = s
	a.st.Layouts = s.Layouts()
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	t.Cleanup(func() {
		_ = a.stopSharing()
		a.stopSharesServer()
	})
	return a, opened
}

// startRun starts a run as kakel starts: the shares readied, then the
// layouts kept to open at start opened, and waits for every pane of
// theirs to start.
func startRun(t *testing.T, a *app, opened *atomic.Int32, windows int) {
	t.Helper()
	a.startShares()
	a.startInTray()
	waitFor(t, a, "the layouts' panes", func() bool {
		if int(opened.Load()) != windows || len(a.liveWins()) != windows {
			return false
		}
		for _, w := range a.liveWins() {
			if len(a.panesIn(w)) == 0 || len(waitingIn(a, w)) > 0 {
				return false
			}
		}
		return true
	})
}

// quitRun ends a run as quitting does: every pane closed, kakel gone,
// and no longer listening for agents.
func quitRun(a *app) {
	a.gone = true
	a.leaveAgents()
	a.stopSharesServer()
	a.closeAll()
}

// pickedShare keeps a share on a port of this computer for every known
// key, giving items, and turns it on.
func pickedShare(t *testing.T, a *app, name string, items ...settings.ShareItem) string {
	t.Helper()
	a.handle(AddShare{Name: name})
	shares := a.settings.Shares()
	id := shares[len(shares)-1].ID
	port := 0
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) {
		sh.Where = settings.ShareWhere{OnPort: true, Port: &port}
		sh.Who = settings.ShareWho{AllPeople: true}
		sh.What.Items = items
	}})
	a.handle(TurnShare{ID: id, On: true})
	if a.shares.runs[id] == nil {
		t.Fatalf("share %s did not start: %+v", name, a.st.Notices)
	}
	return id
}

func paneItem(id string) settings.ShareItem {
	return settings.ShareItem{Kind: settings.ItemPane, ID: id}
}

// The done-when of issue #270, run through a restart: a window saved
// as a layout opened at start, two of its panes shared, one of them
// with the agent, and a pane from no layout shared too. kakel quits and
// starts again with that layout: the share is on, with those two panes,
// without being touched, and the agent has its pane again with what it
// allowed. The pane from no layout is said as not open since kakel
// restarted, and Remove takes it out.
func TestPicksLastARestartWithALayoutOpenedAtStart(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	shell := settings.SavedPane{Kind: settings.LayoutTerminal, Command: plainShell()}

	// The first run.
	a, opened := pickRun(t, path, dir)
	l := keep(t, a, alone("Work", shell, shell))
	if err := a.settings.PutLayoutAtStart(l.ID, true); err != nil {
		t.Fatal(err)
	}
	startRun(t, a, opened, 1)
	w := layoutWindow(a)
	work := a.panesIn(w)
	if w.fromLayout != l.ID || len(work) != 2 {
		t.Fatalf("the layout's window is from %q and holds %+v", w.fromLayout, work)
	}
	for i, p := range work {
		if got := a.fromSlot[p.ID]; got != (paneSlot{layout: l.ID, slot: "p" + itoa(i+1)}) {
			t.Fatalf("started, pane %s stands for %+v", p.ID, got)
		}
	}
	if err := a.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	loose := a.st.Panes[len(a.st.Panes)-1]
	if a.slotOf(loose.ID) != (paneSlot{}) {
		t.Fatalf("a pane from no layout stands for %+v", a.slotOf(loose.ID))
	}
	id := pickedShare(t, a, "Pairing", paneItem(work[0].ID), paneItem(work[1].ID), paneItem(loose.ID))
	sh, _ := a.settings.Share(id)
	if it := sh.What.Items[1]; it.Layout != l.ID || it.Slot != "p2" || it.Title == "" {
		t.Fatalf("a pane picked from the layout is kept as %+v", it)
	}
	if it := sh.What.Items[2]; it.Layout != "" || it.Lasts() {
		t.Fatalf("the pane from no layout is kept as %+v", it)
	}
	notes := a.pickNotes(sh)
	if n, _ := a.paneWin(loose.ID); len(notes.Unkept) != 1 || notes.Unkept[0].N != n {
		t.Fatalf("the share offers to save %+v, want window %d", notes.Unkept, n)
	}
	a.handle(SharePane{Pane: work[1].ID})
	a.handle(SetAgentMay{Pane: work[1].ID, May: settings.AgentMay{OpenMore: true}})
	if items := a.settings.AgentShare().What.Items; len(items) != 1 || items[0].Slot != "p2" {
		t.Fatalf("the agent share keeps %+v", items)
	}
	quitRun(a)
	if items := a.settings.AgentShare().What.Items; len(items) != 1 {
		t.Fatalf("quitting, the agent share kept %+v", items)
	}

	// The next run: nothing is touched.
	b, opened := pickRun(t, path, dir)
	startRun(t, b, opened, 1)
	w = layoutWindow(b)
	work = b.panesIn(w)
	if len(work) != 2 {
		t.Fatalf("the layout's window holds %+v", work)
	}
	waitFor(t, b, "the share's panes found again", func() bool {
		sh, _ := b.settings.Share(id)
		return sh.What.Items[0].Live() && sh.What.Items[1].Live()
	})
	sh, _ = b.settings.Share(id)
	if !sh.On || b.shares.runs[id] == nil {
		t.Fatalf("after the restart the share is on %v, served %v: %+v", sh.On, b.shares.runs[id] != nil, b.st.Notices)
	}
	if sh.What.Items[0].ID != work[0].ID || sh.What.Items[1].ID != work[1].ID {
		t.Fatalf("the share has %+v, the layout's panes are %s and %s", sh.What.Items, work[0].ID, work[1].ID)
	}
	sc, ok := b.savedShareScope(id)
	if !ok || sc == nil || !slices.Equal(sc.Panes, []string{work[0].ID, work[1].ID}) {
		t.Fatalf("the share reaches %+v", sc)
	}
	gone := sh.What.Items[2]
	if !gone.Gone {
		t.Fatalf("the pane from no layout is %+v", gone)
	}
	notes = b.pickNotes(sh)
	if len(notes.Gone) != 1 || notes.Gone[0].Item.Title != loose.Title || notes.Empty || len(notes.Unkept) != 0 {
		t.Fatalf("the share's page says %+v", notes)
	}
	ag := b.agents.shares[settings.AgentID]
	if ag == nil || !ag.on || ag.panes[work[1].ID] == nil || !ag.panes[work[1].ID].may.OpenMore {
		t.Fatalf("the agent share is %+v", ag)
	}
	if items := b.settings.AgentShare().What.Items; len(items) != 1 || items[0].ID != work[1].ID || items[0].Gone {
		t.Fatalf("the agent share keeps %+v", items)
	}

	b.handle(RemovePick{ID: id, Item: gone})
	sh, _ = b.settings.Share(id)
	if len(sh.What.Items) != 2 || len(b.pickNotes(sh).Gone) != 0 {
		t.Fatalf("after Remove the share gives %+v", sh.What.Items)
	}
}

// A share whose every pick was from no layout stays on after a restart,
// and says it has nothing left; picking a pane from no layout offers to
// save its window as a layout, and saving it makes the pick last.
func TestAShareWithNothingLeftStaysOnAndSavingKeepsIt(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	a, _ := pickRun(t, path, dir)
	if err := a.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	p := a.st.Panes[0]
	id := pickedShare(t, a, "Loose", paneItem(p.ID))
	quitRun(a)

	b, _ := pickRun(t, path, dir)
	b.startShares()
	sh, _ := b.settings.Share(id)
	if !sh.On || b.shares.runs[id] == nil {
		t.Fatalf("a share with nothing left is on %v, served %v", sh.On, b.shares.runs[id] != nil)
	}
	if notes := b.pickNotes(sh); !notes.Empty || len(notes.Gone) != 1 {
		t.Fatalf("the share's page says %+v", notes)
	}
	if slices.ContainsFunc(b.st.Notices, func(n Notice) bool { return n.Title == "Loose is off" }) {
		t.Fatal("the share was said to be off")
	}

	// Picked again, from no layout: offered to save; saved, it lasts.
	if err := b.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	q := b.st.Panes[len(b.st.Panes)-1]
	b.handle(EditShare{ID: id, Edit: func(sh *settings.Share) { sh.What.Items = append(sh.What.Items, paneItem(q.ID)) }})
	sh, _ = b.settings.Share(id)
	notes := b.pickNotes(sh)
	n, _ := b.paneWin(q.ID)
	if notes.Empty || len(notes.Unkept) != 1 || notes.Unkept[0].N != n {
		t.Fatalf("picked, the share's page says %+v", notes)
	}
	kept, _, _, err := b.saveLayout(SaveLayout{Window: n, Name: "Kept"})
	if err != nil {
		t.Fatal(err)
	}
	sh, _ = b.settings.Share(id)
	if it := sh.What.Items[1]; it.Layout != kept.ID || it.Slot == "" || !it.Lasts() {
		t.Fatalf("saved as a layout, the pick is %+v", it)
	}
	if notes := b.pickNotes(sh); len(notes.Unkept) != 0 {
		t.Fatalf("saved, the share still offers %+v", notes.Unkept)
	}
}

// A layout open twice: the share has the window that opened first, and
// its page says so. A window picked whole is found again by its layout.
func TestALayoutOpenTwiceGivesTheFirstWindow(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	shell := settings.SavedPane{Kind: settings.LayoutTerminal, Command: plainShell()}
	a, opened := pickRun(t, path, dir)
	l := keep(t, a, alone("Work", shell))
	if err := a.settings.PutLayoutAtStart(l.ID, true); err != nil {
		t.Fatal(err)
	}
	startRun(t, a, opened, 1)
	w := layoutWindow(a)
	p := a.panesIn(w)[0]
	id := pickedShare(t, a, "Pairing", paneItem(p.ID))
	whole := pickedShare(t, a, "Whole", settings.ShareItem{Kind: settings.ItemWindow, ID: itoa(w.id), Grows: true})
	if sh, _ := a.settings.Share(whole); sh.What.Items[0].Layout != l.ID {
		t.Fatalf("the window picked is kept as %+v", sh.What.Items[0])
	}
	quitRun(a)

	b, opened := pickRun(t, path, dir)
	startRun(t, b, opened, 1)
	first := layoutWindow(b)
	firstPane := b.panesIn(first)[0]
	waitFor(t, b, "the pane found again", func() bool {
		sh, _ := b.settings.Share(id)
		return sh.What.Items[0].Live()
	})
	if sh, _ := b.settings.Share(whole); sh.What.Items[0].ID != itoa(first.id) || sh.What.Items[0].Gone {
		t.Fatalf("the window picked is %+v, the layout's window is %d", sh.What.Items[0], first.id)
	}
	second := opens(t, b, opened, l.ID)
	waitFor(t, b, "the second window's pane", func() bool { return len(waitingIn(b, second)) == 0 })
	sh, _ := b.settings.Share(id)
	if sh.What.Items[0].ID != firstPane.ID {
		t.Fatalf("the share has %+v, want the first window's %s", sh.What.Items[0], firstPane.ID)
	}
	if notes := b.pickNotes(sh); !slices.Equal(notes.Twice, []string{"Work"}) {
		t.Fatalf("the share's page says %+v", notes)
	}
	if sh, _ := b.settings.Share(whole); sh.What.Items[0].ID != itoa(first.id) {
		t.Fatalf("the window picked moved to %+v", sh.What.Items[0])
	}
}

// scopePanes are the panes share id reaches as saved, or nil.
func scopePanes(t *testing.T, a *app, id string) []string {
	t.Helper()
	sc, ok := a.savedShareScope(id)
	if !ok {
		t.Fatalf("share %s is not served", id)
	}
	if sc == nil {
		t.Fatalf("share %s gives everything", id)
	}
	return sc.Panes
}

// A pick not open since kakel restarted names a pane of the last run.
// A new pane given the same id in this run is never shared by it.
func TestAGonePickNeverReachesANewPaneOfItsID(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	a, _ := pickRun(t, path, dir)
	if err := a.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	was := a.st.Panes[0]
	id := pickedShare(t, a, "Loose", paneItem(was.ID))
	quitRun(a)

	b, _ := pickRun(t, path, dir)
	b.startShares()
	if err := b.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	now := b.st.Panes[0]
	if now.ID != was.ID {
		t.Fatalf("the new pane is %s, the one picked last run %s: the test needs them alike", now.ID, was.ID)
	}
	b.findPicks()
	sh, _ := b.settings.Share(id)
	if it := sh.What.Items[0]; !it.Gone || b.bound(it) {
		t.Fatalf("the pick of the last run is %+v", it)
	}
	if got := scopePanes(t, b, id); len(got) != 0 {
		t.Fatalf("the share reaches %v", got)
	}
}

// A layout removed, and another saved under its name, never gives a
// share the new layout's panes: picks of the removed one lose its name
// as it goes, and the new one has an ID of its own.
func TestALayoutRemovedAndAnotherSavedUnderItsNameGivesNothing(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	shell := settings.SavedPane{Kind: settings.LayoutTerminal, Command: plainShell()}
	a, opened := pickRun(t, path, dir)
	l := keep(t, a, alone("Work", shell))
	if err := a.settings.PutLayoutAtStart(l.ID, true); err != nil {
		t.Fatal(err)
	}
	startRun(t, a, opened, 1)
	id := pickedShare(t, a, "Pairing", paneItem(a.panesIn(layoutWindow(a))[0].ID))
	quitRun(a)

	// The next run: Work is removed before it opens, and a shell window
	// saved as Work, to open at start.
	b, _ := pickRun(t, path, dir)
	if err := b.settings.PutLayoutAtStart(l.ID, false); err != nil {
		t.Fatal(err)
	}
	b.st.Layouts = b.settings.Layouts()
	b.startShares()
	b.handle(RemoveLayout{ID: l.ID})
	sh, _ := b.settings.Share(id)
	if it := sh.What.Items[0]; !it.Gone || b.nameStands(it) {
		t.Fatalf("with its layout removed, the pick is %+v", it)
	}
	if err := b.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	n, _ := b.paneWin(b.st.Panes[0].ID)
	other, _, _, err := b.saveLayout(SaveLayout{Window: n, Name: "Work"})
	if err != nil {
		t.Fatal(err)
	}
	if other.ID == l.ID {
		t.Fatalf("the new Work has the removed one's ID %q", other.ID)
	}
	if err := b.settings.PutLayoutAtStart(other.ID, true); err != nil {
		t.Fatal(err)
	}
	quitRun(b)

	// The run after: the new Work opens at start, and is not shared.
	c, opened := pickRun(t, path, dir)
	startRun(t, c, opened, 1)
	c.findPicks()
	sh, _ = c.settings.Share(id)
	if it := sh.What.Items[0]; !it.Gone || c.bound(it) {
		t.Fatalf("with another Work open, the pick is %+v", it)
	}
	if got := scopePanes(t, c, id); len(got) != 0 {
		t.Fatalf("the share reaches %v", got)
	}
}

// A window saved again after its panes changed keeps each pane's
// lasting name, so the share finds the pane it picked after a restart,
// not the one now first; and a layout saved over from another window
// leaves the share's picks of it with no name, never the new panes.
func TestALayoutSavedAgainOrOverKeepsPicksToTheirPanes(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	named := func(title string) settings.SavedPane {
		return settings.SavedPane{Kind: settings.LayoutTerminal, Command: plainShell(), Title: title}
	}
	a, opened := pickRun(t, path, dir)
	l := keep(t, a, alone("Work", named("first"), named("second"), named("third")))
	if err := a.settings.PutLayoutAtStart(l.ID, true); err != nil {
		t.Fatal(err)
	}
	startRun(t, a, opened, 1)
	w := layoutWindow(a)
	work := a.panesIn(w)
	id := pickedShare(t, a, "Pairing", paneItem(work[2].ID))

	// The first closes, and the window is saved again: twice, so the
	// names given at random are kept on the second save.
	a.handle(ClosePane{Pane: work[0].ID})
	var slot string
	for range 2 {
		if _, _, _, err := a.saveLayout(SaveLayout{Window: w.id, Name: "Work", Replace: true}); err != nil {
			t.Fatal(err)
		}
		sh, _ := a.settings.Share(id)
		it := sh.What.Items[0]
		if !settings.LastingSlot(it.Slot) || it.Layout != l.ID || it.ID != work[2].ID || (slot != "" && it.Slot != slot) {
			t.Fatalf("saved again, the pick is %+v, was slot %q", it, slot)
		}
		slot = it.Slot
	}
	quitRun(a)

	b, opened := pickRun(t, path, dir)
	startRun(t, b, opened, 1)
	waitFor(t, b, "the pane found again", func() bool {
		sh, _ := b.settings.Share(id)
		return b.bound(sh.What.Items[0])
	})
	sh, _ := b.settings.Share(id)
	if got := b.titleOf(sh.What.Items[0].ID); got != "third" {
		t.Fatalf("the share has %q", got)
	}

	// Another window saved over Work: the pick, open, is from no layout
	// now, and after a restart it is not open, and has no name.
	ol := keep(t, b, alone("Other", named("other")))
	ow := opens(t, b, opened, ol.ID)
	waitFor(t, b, "the other window's pane", func() bool { return len(waitingIn(b, ow)) == 0 })
	if _, _, _, err := b.saveLayout(SaveLayout{Window: ow.id, Name: "Work", Replace: true}); err != nil {
		t.Fatal(err)
	}
	sh, _ = b.settings.Share(id)
	if it := sh.What.Items[0]; !b.bound(it) || it.Lasts() {
		t.Fatalf("with Work saved over, the pick is %+v", it)
	}
	quitRun(b)

	c, opened := pickRun(t, path, dir)
	startRun(t, c, opened, 1)
	c.findPicks()
	sh, _ = c.settings.Share(id)
	if it := sh.What.Items[0]; !it.Gone || it.Lasts() {
		t.Fatalf("after the restart, the pick is %+v", it)
	}
	if got := scopePanes(t, c, id); len(got) != 0 {
		t.Fatalf("the share reaches %v", got)
	}
}

// A picked pane that closes is not open, said so with Remove, and
// reaches nothing; its layout opened again gives it back, by its slot,
// and the page says it came back.
func TestAPickedPaneClosedComesBackWithItsLayout(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	shell := settings.SavedPane{Kind: settings.LayoutTerminal, Command: plainShell()}
	a, opened := pickRun(t, path, dir)
	l := keep(t, a, alone("Work", shell, shell))
	w := opens(t, a, opened, l.ID)
	waitFor(t, a, "the layout's panes", func() bool { return len(waitingIn(a, w)) == 0 })
	work := a.panesIn(w)
	id := pickedShare(t, a, "Pairing", paneItem(work[1].ID))

	a.handle(ClosePane{Pane: work[1].ID})
	sh, _ := a.settings.Share(id)
	if it := sh.What.Items[0]; !it.Gone || it.Slot != "p2" {
		t.Fatalf("closed, the pick is %+v", it)
	}
	notes := a.pickNotes(sh)
	if len(notes.Gone) != 1 || !notes.Gone[0].Closed || notes.Gone[0].Layout != "Work" || !notes.Empty {
		t.Fatalf("closed, the share's page says %+v", notes)
	}
	if got := scopePanes(t, a, id); len(got) != 0 {
		t.Fatalf("closed, the share reaches %v", got)
	}

	again := opens(t, a, opened, l.ID)
	waitFor(t, a, "the pane found again", func() bool {
		sh, _ := a.settings.Share(id)
		return a.bound(sh.What.Items[0])
	})
	sh, _ = a.settings.Share(id)
	if n, _ := a.paneWin(sh.What.Items[0].ID); n != again.id || a.slotOf(sh.What.Items[0].ID).slot != "p2" {
		t.Fatalf("the share has %+v in window %d, want window %d's p2", sh.What.Items[0], n, again.id)
	}
	if notes := a.pickNotes(sh); len(notes.Back) != 1 || len(notes.Gone) != 0 {
		t.Fatalf("found again, the share's page says %+v", notes)
	}
	if got := scopePanes(t, a, id); !slices.Equal(got, []string{sh.What.Items[0].ID}) {
		t.Fatalf("found again, the share reaches %v", got)
	}
}

// With a layout open twice, a pick is found in the window that opened
// first, and waits while that window's pane is still starting, rather
// than taking the later window's.
func TestAPickWaitsForTheFirstWindowsPane(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	shell := settings.SavedPane{Kind: settings.LayoutTerminal, Command: plainShell()}
	a, opened := pickRun(t, path, dir)
	l := keep(t, a, alone("Work", shell))
	first := opens(t, a, opened, l.ID)
	waitFor(t, a, "the first window's pane", func() bool { return len(waitingIn(a, first)) == 0 })
	second := opens(t, a, opened, l.ID)
	waitFor(t, a, "the second window's pane", func() bool { return len(waitingIn(a, second)) == 0 })
	early, late := a.panesIn(first)[0].ID, a.panesIn(second)[0].ID
	id := pickedShare(t, a, "Pairing")
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) {
		sh.What.Items = []settings.ShareItem{{Kind: settings.ItemPane, ID: "p99", Layout: l.ID, Slot: "p1", Gone: true}}
	}})

	// The first window's pane still starting: the pick waits.
	a.slots[early] = &slot{layout: l.ID, name: "p1", filled: first.filled}
	a.findPicks()
	if sh, _ := a.settings.Share(id); !sh.What.Items[0].Gone {
		t.Fatalf("while the first window's pane starts, the pick is %+v", sh.What.Items[0])
	}
	delete(a.slots, early)
	a.findPicks()
	sh, _ := a.settings.Share(id)
	if it := sh.What.Items[0]; it.ID != early || it.Gone {
		t.Fatalf("the pick is %+v, want the first window's %s, not %s", it, early, late)
	}
	if notes := a.pickNotes(sh); !slices.Equal(notes.Twice, []string{"Work"}) || !notes.TwiceFirst {
		t.Fatalf("the share's page says %+v", notes)
	}

	// Picked in the later window instead, the page says so.
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) { sh.What.Items = []settings.ShareItem{paneItem(late)} }})
	sh, _ = a.settings.Share(id)
	if notes := a.pickNotes(sh); !slices.Equal(notes.Twice, []string{"Work"}) || notes.TwiceFirst {
		t.Fatalf("picked in the later window, the share's page says %+v", notes)
	}
}

// agentPanes are the panes agent share key has in this run, and what
// each allows, by pane id.
func agentPanes(a *app, key string) map[string]settings.AgentMay {
	out := map[string]settings.AgentMay{}
	if sh := a.agents.shares[key]; sh != nil {
		for id, h := range sh.panes {
			out[id] = h.may
		}
	}
	return out
}

// codeReaches are the panes, by id in this run, that agent share key's
// code reaches, sorted.
func codeReaches(t *testing.T, a *app, key, code string) []string {
	t.Helper()
	_, got := dial(t, a, code)
	names := map[string]string{}
	if sh := a.agents.shares[key]; sh != nil {
		for id, h := range sh.panes {
			names[h.name()] = id
		}
	}
	out := make([]string, 0, len(got.Panes))
	for _, p := range got.Panes {
		id, ok := names[p.ID]
		if !ok {
			id = "not the share's: " + p.ID
		}
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// savedAgentPanes are the panes agent share key keeps in the settings,
// by slot, and what each allows; a Gone one is "gone:" and its slot.
func savedAgentPanes(t *testing.T, a *app, key string) map[string]settings.AgentMay {
	t.Helper()
	sh, ok := a.settings.Share(key)
	if !ok {
		t.Fatalf("agent share %s is gone", key)
	}
	out := map[string]settings.AgentMay{}
	for _, it := range sh.What.Items {
		name := it.Slot
		if it.Gone {
			name = "gone:" + name
		}
		out[name] = *it.Agent
	}
	return out
}

// Two agent shares, each with panes of its own from a layout opened at
// start and one pane in both with different options, one share on and
// one off. After a restart each share has its own panes again, with
// what each allowed there, and its own code; the one off is still off.
// Pausing one, then the other, leaves the other's panes and both codes
// as they were.
func TestTwoAgentSharesKeepTheirOwnPicksAcrossARestart(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	shell := settings.SavedPane{Kind: settings.LayoutTerminal, Command: plainShell()}

	a, opened := pickRun(t, path, dir)
	l := keep(t, a, alone("Work", shell, shell, shell))
	if err := a.settings.PutLayoutAtStart(l.ID, true); err != nil {
		t.Fatal(err)
	}
	startRun(t, a, opened, 1)
	work := a.panesIn(layoutWindow(a))
	if len(work) != 3 {
		t.Fatalf("the layout's window holds %+v", work)
	}
	open := settings.AgentMay{OpenMore: true}

	// The first agent share: the first two panes, the second allowed to
	// open more.
	a.handle(SharePane{Pane: work[0].ID})
	one := a.firstAgent().ID
	a.handle(SharePane{Share: one, Pane: work[1].ID})
	a.handle(SetAgentMay{Share: one, Pane: work[1].ID, May: open})
	// The second: the last two, the middle one read only.
	saved, err := a.settings.AddAgentShare()
	if err != nil {
		t.Fatal(err)
	}
	two := saved.ID
	a.handle(TurnShare{ID: two, On: true})
	a.handle(SharePane{Share: two, Pane: work[1].ID})
	a.handle(SharePane{Share: two, Pane: work[2].ID})
	a.handle(TurnShare{ID: two, On: false})
	shA, _ := a.st.AgentShare(one)
	shB, _ := a.st.AgentShare(two)
	if !shA.On || shB.On || shA.Code == "" || shB.Code == "" || shA.Code == shB.Code {
		t.Fatalf("before quitting the shares are %+v and %+v", shA, shB)
	}
	codeA, codeB := shA.Code, shB.Code
	slot := func(i int) string { return a.slotOf(work[i].ID).slot }
	wantA := map[string]settings.AgentMay{slot(0): startMay, slot(1): open}
	wantB := map[string]settings.AgentMay{slot(1): startMay, slot(2): startMay}
	quitRun(a)
	if got := savedAgentPanes(t, a, one); !maps.Equal(got, wantA) {
		t.Fatalf("quitting, the first share kept %+v, want %+v", got, wantA)
	}
	if got := savedAgentPanes(t, a, two); !maps.Equal(got, wantB) {
		t.Fatalf("quitting, the second share kept %+v, want %+v", got, wantB)
	}

	// The next run: nothing is touched.
	b, opened := pickRun(t, path, dir)
	startRun(t, b, opened, 1)
	work = b.panesIn(layoutWindow(b))
	if len(work) != 3 {
		t.Fatalf("the layout's window holds %+v", work)
	}
	byID := func(i int) string { return work[i].ID }
	liveA := map[string]settings.AgentMay{byID(0): startMay, byID(1): open}
	liveB := map[string]settings.AgentMay{byID(1): startMay, byID(2): startMay}
	waitFor(t, b, "each agent share's panes found again", func() bool {
		return maps.Equal(agentPanes(b, one), liveA) && maps.Equal(agentPanes(b, two), liveB)
	})
	shA, _ = b.st.AgentShare(one)
	shB, _ = b.st.AgentShare(two)
	if !shA.On || shB.On || shA.Code != codeA || shB.Code != codeB {
		t.Fatalf("after the restart the shares are %+v and %+v", shA, shB)
	}
	if got := savedAgentPanes(t, b, one); !maps.Equal(got, wantA) {
		t.Fatalf("after the restart the first share keeps %+v, want %+v", got, wantA)
	}
	if got := savedAgentPanes(t, b, two); !maps.Equal(got, wantB) {
		t.Fatalf("after the restart the second share keeps %+v, want %+v", got, wantB)
	}
	if got := codeReaches(t, b, one, codeA); !slices.Equal(got, slices.Sorted(maps.Keys(liveA))) {
		t.Fatalf("after the restart the first code reaches %v, want %v", got, slices.Sorted(maps.Keys(liveA)))
	}

	// The second on, the first paused: the second has its panes, by its
	// code, and the first keeps its own.
	b.handle(TurnShare{ID: two, On: true})
	b.handle(TurnShare{ID: one, On: false})
	if !maps.Equal(agentPanes(b, one), liveA) || !maps.Equal(savedAgentPanes(t, b, one), wantA) {
		t.Fatalf("paused, the first share has %+v, keeps %+v", agentPanes(b, one), savedAgentPanes(t, b, one))
	}
	if !maps.Equal(agentPanes(b, two), liveB) || !maps.Equal(savedAgentPanes(t, b, two), wantB) {
		t.Fatalf("with the first paused, the second has %+v, keeps %+v", agentPanes(b, two), savedAgentPanes(t, b, two))
	}
	shB, _ = b.st.AgentShare(two)
	if !shB.On || shB.Code != codeB {
		t.Fatalf("on again the second share is %+v", shB)
	}
	if got := codeReaches(t, b, two, codeB); !slices.Equal(got, slices.Sorted(maps.Keys(liveB))) {
		t.Fatalf("on again the second code reaches %v, want %v", got, slices.Sorted(maps.Keys(liveB)))
	}

	// The second paused too, then the first on again: its panes and
	// code are as they were, and the second keeps its own.
	b.handle(TurnShare{ID: two, On: false})
	b.handle(TurnShare{ID: one, On: true})
	shA, _ = b.st.AgentShare(one)
	shB, _ = b.st.AgentShare(two)
	if !shA.On || shA.Code != codeA || shB.On || shB.Code != codeB {
		t.Fatalf("after pausing in turn the shares are %+v and %+v", shA, shB)
	}
	if !maps.Equal(agentPanes(b, one), liveA) || !maps.Equal(agentPanes(b, two), liveB) ||
		!maps.Equal(savedAgentPanes(t, b, one), wantA) || !maps.Equal(savedAgentPanes(t, b, two), wantB) {
		t.Fatalf("after pausing in turn the shares have %+v and %+v", agentPanes(b, one), agentPanes(b, two))
	}
	if got := codeReaches(t, b, one, codeA); !slices.Equal(got, slices.Sorted(maps.Keys(liveA))) {
		t.Fatalf("on again the first code reaches %v, want %v", got, slices.Sorted(maps.Keys(liveA)))
	}
}

// The issue's own case, as the user does it: a layout opened at start,
// two of its panes in one agent share made with Share with Agent…, the
// third in another, quit, start again. Each share has its own panes,
// both still on, each with its own code reaching its own panes.
func TestTwoAgentSharesFromShareWithAgentLastARestart(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	shell := settings.SavedPane{Kind: settings.LayoutTerminal, Command: plainShell()}
	a, opened := pickRun(t, path, dir)
	l := keep(t, a, alone("Work", shell, shell, shell))
	if err := a.settings.PutLayoutAtStart(l.ID, true); err != nil {
		t.Fatal(err)
	}
	startRun(t, a, opened, 1)
	work := a.panesIn(layoutWindow(a))
	if len(work) != 3 {
		t.Fatalf("the layout's window holds %+v", work)
	}
	a.handle(NewAgentShare{Pane: work[0].ID})
	keys := a.agentKeys()
	one := keys[len(keys)-1]
	a.handle(SharePane{Share: one, Pane: work[1].ID})
	a.handle(NewAgentShare{Pane: work[2].ID})
	keys = a.agentKeys()
	two := keys[len(keys)-1]
	if one == two {
		t.Fatalf("one share only: %v", keys)
	}
	shA, _ := a.st.AgentShare(one)
	shB, _ := a.st.AgentShare(two)
	if !shA.On || !shB.On || shA.Code == "" || shB.Code == "" {
		t.Fatalf("before quitting the shares are %+v and %+v", shA, shB)
	}
	codeA, codeB := shA.Code, shB.Code
	quitRun(a)

	b, opened := pickRun(t, path, dir)
	startRun(t, b, opened, 1)
	work = b.panesIn(layoutWindow(b))
	if len(work) != 3 {
		t.Fatalf("the layout's window holds %+v", work)
	}
	wantA := []string{work[0].ID, work[1].ID}
	wantB := []string{work[2].ID}
	slices.Sort(wantA)
	waitFor(t, b, "each share's panes found again", func() bool {
		return len(agentPanes(b, one)) == 2 && len(agentPanes(b, two)) == 1
	})
	gotA := slices.Sorted(maps.Keys(agentPanes(b, one)))
	gotB := slices.Sorted(maps.Keys(agentPanes(b, two)))
	if !slices.Equal(gotA, wantA) || !slices.Equal(gotB, wantB) {
		t.Fatalf("the first share has %v, want %v; the second %v, want %v", gotA, wantA, gotB, wantB)
	}
	shA, _ = b.st.AgentShare(one)
	shB, _ = b.st.AgentShare(two)
	if !shA.On || !shB.On || shA.Code != codeA || shB.Code != codeB {
		t.Fatalf("after the restart the shares are %+v and %+v", shA, shB)
	}
	if got := codeReaches(t, b, one, codeA); !slices.Equal(got, wantA) {
		t.Fatalf("the first code reaches %v, want %v", got, wantA)
	}
	if got := codeReaches(t, b, two, codeB); !slices.Equal(got, wantB) {
		t.Fatalf("the second code reaches %v, want %v", got, wantB)
	}
}

// A picked pane, and a picked window, of a layout open twice close.
// Another layout opening must not give the share the other window of
// the layout, or its pane, open all along and never picked. The layout
// opened again gives them its new window and pane.
func TestAClosedPickNeverTakesACopyOpenAllAlong(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	shell := settings.SavedPane{Kind: settings.LayoutTerminal, Command: plainShell()}
	a, opened := pickRun(t, path, dir)
	l := keep(t, a, alone("Work", shell))
	other := keep(t, a, alone("Other", shell))
	first := opens(t, a, opened, l.ID)
	waitFor(t, a, "the first window's pane", func() bool { return len(waitingIn(a, first)) == 0 })
	second := opens(t, a, opened, l.ID)
	waitFor(t, a, "the second window's pane", func() bool { return len(waitingIn(a, second)) == 0 })
	pane := pickedShare(t, a, "Pairing", paneItem(a.panesIn(first)[0].ID))
	whole := pickedShare(t, a, "Whole", settings.ShareItem{Kind: settings.ItemWindow, ID: itoa(first.id)})

	a.handle(ClosePane{Pane: a.panesIn(first)[0].ID})
	a.windowClosed(first)
	for _, id := range []string{pane, whole} {
		if sh, _ := a.settings.Share(id); !sh.What.Items[0].Gone {
			t.Fatalf("closed, the pick is %+v", sh.What.Items[0])
		}
	}
	third := opens(t, a, opened, other.ID)
	waitFor(t, a, "the other layout's pane", func() bool { return len(waitingIn(a, third)) == 0 })
	for _, id := range []string{pane, whole} {
		if sh, _ := a.settings.Share(id); a.bound(sh.What.Items[0]) {
			t.Errorf("another layout opened, and a closed pick has %+v; the window open all along is %d, its pane %s",
				sh.What.Items[0], second.id, a.panesIn(second)[0].ID)
		}
	}
	if t.Failed() {
		return
	}

	again := opens(t, a, opened, l.ID)
	waitFor(t, a, "the new window's pane", func() bool { return len(waitingIn(a, again)) == 0 })
	waitFor(t, a, "the picks found in the new window", func() bool {
		p, _ := a.settings.Share(pane)
		w, _ := a.settings.Share(whole)
		return p.What.Items[0].ID == a.panesIn(again)[0].ID && a.bound(p.What.Items[0]) &&
			w.What.Items[0].ID == itoa(again.id) && a.bound(w.What.Items[0])
	})
}

// The same for an agent share: its pane closes while the layout's other
// window has the same pane, open all along. Another layout opening
// hands it nothing; the layout opened again hands it the new pane.
func TestAnAgentsClosedPaneNeverTakesACopyOpenAllAlong(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	shell := settings.SavedPane{Kind: settings.LayoutTerminal, Command: plainShell()}
	a, opened := pickRun(t, path, dir)
	l := keep(t, a, alone("Work", shell))
	other := keep(t, a, alone("Other", shell))
	first := opens(t, a, opened, l.ID)
	waitFor(t, a, "the first window's pane", func() bool { return len(waitingIn(a, first)) == 0 })
	second := opens(t, a, opened, l.ID)
	waitFor(t, a, "the second window's pane", func() bool { return len(waitingIn(a, second)) == 0 })
	early := a.panesIn(first)[0].ID
	a.handle(NewAgentShare{Pane: early})
	keys := a.agentKeys()
	key := keys[len(keys)-1]
	a.handle(ClosePane{Pane: early})
	if got := agentPanes(a, key); len(got) != 0 {
		t.Fatalf("closed, the agent has %v", got)
	}
	third := opens(t, a, opened, other.ID)
	waitFor(t, a, "the other layout's pane", func() bool { return len(waitingIn(a, third)) == 0 })
	if got := agentPanes(a, key); len(got) != 0 {
		t.Fatalf("another layout opened, and the agent has %v; the pane open all along is %s", got, a.panesIn(second)[0].ID)
	}

	again := opens(t, a, opened, l.ID)
	waitFor(t, a, "the new window's pane", func() bool { return len(waitingIn(a, again)) == 0 })
	want := a.panesIn(again)[0].ID
	waitFor(t, a, "the agent handed the new pane", func() bool {
		got := agentPanes(a, key)
		_, ok := got[want]
		return len(got) == 1 && ok
	})
}

// An agent share with two panes of one slot, in two copies of its
// layout, both closed, and a third copy open all along: each copy opened
// again gives the agent one more, and the third copy's pane never.
func TestAnAgentsTwoClosedPanesOfOneSlotEachComeBack(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	shell := settings.SavedPane{Kind: settings.LayoutTerminal, Command: plainShell()}
	a, opened := pickRun(t, path, dir)
	l := keep(t, a, alone("Work", shell))
	var ws []*ownWin
	for range 3 {
		w := opens(t, a, opened, l.ID)
		waitFor(t, a, "a copy's pane", func() bool { return len(waitingIn(a, w)) == 0 })
		ws = append(ws, w)
	}
	first, second := a.panesIn(ws[0])[0].ID, a.panesIn(ws[1])[0].ID
	allAlong := a.panesIn(ws[2])[0].ID
	a.handle(NewAgentShare{Pane: first})
	keys := a.agentKeys()
	key := keys[len(keys)-1]
	a.handle(SharePane{Share: key, Pane: second})
	if got := agentPanes(a, key); len(got) != 2 {
		t.Fatalf("the agent has %v", got)
	}
	a.handle(ClosePane{Pane: first})
	a.handle(ClosePane{Pane: second})

	var want []string
	for n := range 2 {
		w := opens(t, a, opened, l.ID)
		waitFor(t, a, "the new copy's pane", func() bool { return len(waitingIn(a, w)) == 0 })
		want = append(want, a.panesIn(w)[0].ID)
		waitFor(t, a, "the agent handed the new copy's pane", func() bool {
			got := agentPanes(a, key)
			_, ok := got[want[n]]
			return len(got) == n+1 && ok
		})
		if _, ok := agentPanes(a, key)[allAlong]; ok {
			t.Fatalf("copy %d opened, and the agent has the pane open all along: %v", n+1, agentPanes(a, key))
		}
	}
}

// Two picks of the same slot, in two copies of the layout, both closed.
// A third copy is open all along. The layout opened again: one pick has
// the new pane; the other must not take the third copy's.
func TestTwoClosedPicksOfOneSlotNeverTakeACopyOpenAllAlong(t *testing.T) {
	for _, windows := range []bool{false, true} {
		path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
		shell := settings.SavedPane{Kind: settings.LayoutTerminal, Command: plainShell()}
		a, opened := pickRun(t, path, dir)
		l := keep(t, a, alone("Work", shell))
		var ws []*ownWin
		for range 3 {
			w := opens(t, a, opened, l.ID)
			waitFor(t, a, "a copy's pane", func() bool { return len(waitingIn(a, w)) == 0 })
			ws = append(ws, w)
		}
		var items []settings.ShareItem
		if windows {
			items = []settings.ShareItem{{Kind: settings.ItemWindow, ID: itoa(ws[0].id)}, {Kind: settings.ItemWindow, ID: itoa(ws[1].id)}}
		} else {
			items = []settings.ShareItem{paneItem(a.panesIn(ws[0])[0].ID), paneItem(a.panesIn(ws[1])[0].ID)}
		}
		id := pickedShare(t, a, "Two", items...)
		allAlong, allAlongWin := a.panesIn(ws[2])[0].ID, itoa(ws[2].id)
		if windows {
			a.windowClosed(ws[0])
			a.windowClosed(ws[1])
		} else {
			a.handle(ClosePane{Pane: a.panesIn(ws[0])[0].ID})
			a.handle(ClosePane{Pane: a.panesIn(ws[1])[0].ID})
		}
		again := opens(t, a, opened, l.ID)
		waitFor(t, a, "the new copy's pane", func() bool { return len(waitingIn(a, again)) == 0 })
		waitFor(t, a, "a pick found in the new copy", func() bool {
			sh, _ := a.settings.Share(id)
			for _, it := range sh.What.Items {
				if a.bound(it) {
					return true
				}
			}
			return false
		})
		sh, _ := a.settings.Share(id)
		for _, it := range sh.What.Items {
			if a.bound(it) && (it.ID == allAlong && !windows || it.ID == allAlongWin && windows) {
				t.Errorf("windows=%v: a closed pick took the copy open all along: %+v (items %+v)", windows, it, sh.What.Items)
			}
		}
	}
}

// Copy B of the layout is open, its pane failed to start. Copy A's pane
// is picked, then closed. Retry starts B's pane, open all along as a
// waiting pane: the share must not take it.
func TestARetriedPaneOpenAllAlongNeverTakesAClosedPick(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	a, opened := pickRun(t, path, dir)
	srv := servers(t, a, "two")
	refused(t, a, "bad")
	l := keep(t, a, alone("Work", settings.SavedPane{Kind: settings.LayoutTerminal, Host: "bad", HostID: "bad", Profile: LoginShell}))
	asked := 0
	before := opened.Load()
	a.handle(OpenLayout{ID: l.ID})
	waitFor(t, a, "B's window", func() bool { return opened.Load() == before+1 && len(a.panesIn(layoutWindow(a))) > 0 })
	b := layoutWindow(a)
	waitFor(t, a, "B's pane to fail", func() bool {
		answering(a, &asked)
		w := waitingIn(a, b)
		return len(w) == 1 && a.st.Waits[w[0].ID].Failed != ""
	})
	host, port := srv["two"].Host()
	if err := a.book.Put(remote.Host{Name: "bad", Address: host, Port: port, User: "tester"}, "bad"); err != nil {
		t.Fatal(err)
	}
	a.st.Notices = nil
	aw := opens(t, a, opened, l.ID)
	waitFor(t, a, "A's pane to start", func() bool { answering(a, &asked); return len(waitingIn(a, aw)) == 0 })
	picked := a.panesIn(aw)[0].ID
	id := pickedShare(t, a, "One", paneItem(picked))
	a.handle(ClosePane{Pane: picked})
	if sh, _ := a.settings.Share(id); !sh.What.Items[0].Gone {
		t.Fatalf("closed, the pick is %+v", sh.What.Items[0])
	}
	a.handle(RetryWaiting{Pane: waitingIn(a, b)[0].ID})
	waitFor(t, a, "B's pane to start", func() bool { answering(a, &asked); return len(waitingIn(a, b)) == 0 })
	waitFor(t, a, "settle", func() bool { return true })
	if sh, _ := a.settings.Share(id); a.bound(sh.What.Items[0]) {
		t.Fatalf("B's retried pane %s, open all along as a waiting pane, went to the share: %+v", a.panesIn(b)[0].ID, sh.What.Items[0])
	}
}

// A picked pane closes, its layout is removed, and Undo puts the layout
// back. Opened again, the layout gives the share its pane back: Undo
// undid the remove, so nothing of the share is lost. The same for an
// agent share.
func TestUndoOfARemovedLayoutKeepsAClosedPick(t *testing.T) {
	for _, agent := range []bool{false, true} {
		path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
		shell := settings.SavedPane{Kind: settings.LayoutTerminal, Command: plainShell()}
		a, opened := pickRun(t, path, dir)
		l := keep(t, a, alone("Work", shell))
		w := opens(t, a, opened, l.ID)
		waitFor(t, a, "the pane", func() bool { return len(waitingIn(a, w)) == 0 })
		p := a.panesIn(w)[0].ID
		var id, key string
		if agent {
			a.handle(NewAgentShare{Pane: p})
			keys := a.agentKeys()
			key = keys[len(keys)-1]
		} else {
			id = pickedShare(t, a, "Pairing", paneItem(p))
		}
		a.handle(ClosePane{Pane: p})
		a.st.Notices = nil
		a.handle(RemoveLayout{ID: l.ID})
		undo := a.st.Notices[len(a.st.Notices)-1].On.(RestoreLayout)
		a.st.Notices = nil
		a.handle(undo)
		again := opens(t, a, opened, l.ID)
		waitFor(t, a, "the new pane", func() bool { return len(waitingIn(a, again)) == 0 })
		want := a.panesIn(again)[0].ID
		ok := false
		for range 50 {
			waitFor(t, a, "settle", func() bool { return true })
			if agent {
				_, ok = agentPanes(a, key)[want]
			} else {
				sh, _ := a.settings.Share(id)
				ok = sh.What.Items[0].ID == want && a.bound(sh.What.Items[0])
			}
			if ok {
				break
			}
		}
		if !ok {
			if agent {
				sh, _ := a.settings.Share(key)
				t.Errorf("agent: after Undo and the layout opened again, the agent has %v, saved %+v; want %s", agentPanes(a, key), sh.What.Items, want)
			} else {
				sh, _ := a.settings.Share(id)
				t.Errorf("after Undo and the layout opened again, the pick is %+v; want %s", sh.What.Items[0], want)
			}
		}
	}
}

// Work open as copies A and B, its slots named to last. A's second pane
// is picked, then A closes. B, unchanged, is saved over Work. Opened
// again, Work still has that slot, and its new copy gives the pick back.
func TestSavingAnotherCopyOverALayoutKeepsAClosedPick(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	shell := settings.SavedPane{Kind: settings.LayoutTerminal, Command: plainShell()}
	a, opened := pickRun(t, path, dir)
	l := keep(t, a, alone("Work", shell, shell))
	first := opens(t, a, opened, l.ID)
	waitFor(t, a, "A's panes", func() bool { return len(waitingIn(a, first)) == 0 })
	if _, _, _, err := a.saveLayout(SaveLayout{Window: first.id, Name: "Work", Replace: true}); err != nil {
		t.Fatal(err)
	}
	second := opens(t, a, opened, l.ID)
	waitFor(t, a, "B's panes", func() bool { return len(waitingIn(a, second)) == 0 })
	picked := a.panesIn(first)[1].ID
	slot := a.slotOf(picked).slot
	id := pickedShare(t, a, "Pairing", paneItem(picked))
	a.windowClosed(first)
	if _, _, _, err := a.saveLayout(SaveLayout{Window: second.id, Name: "Work", Replace: true}); err != nil {
		t.Fatal(err)
	}
	now, _ := a.layoutNamed(l.ID)
	if _, ok := now.Panes[slot]; !ok {
		t.Fatalf("saved over from B, Work has no slot %s: %v", slot, now.Panes)
	}
	again := opens(t, a, opened, l.ID)
	waitFor(t, a, "the new copy's panes", func() bool { return len(waitingIn(a, again)) == 0 })
	waitFor(t, a, "settle", func() bool { return true })
	sh, _ := a.settings.Share(id)
	if it := sh.What.Items[0]; !a.bound(it) || a.slotOf(it.ID).slot != slot {
		t.Fatalf("Work saved over from its other copy, then opened again: the pick is %+v, want the new copy's %s", it, slot)
	}
}

// A window pick of Work closes. Home opens, after, and its window is
// saved over Work. That window was never a copy of Work opened after
// the pick closed: the pick must not take it.
func TestAWindowSavedOverALayoutIsNoNewCopyOfIt(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	shell := settings.SavedPane{Kind: settings.LayoutTerminal, Command: plainShell()}
	a, opened := pickRun(t, path, dir)
	l := keep(t, a, alone("Work", shell))
	home := keep(t, a, alone("Home", shell))
	other := keep(t, a, alone("Other", shell))
	first := opens(t, a, opened, l.ID)
	waitFor(t, a, "Work's pane", func() bool { return len(waitingIn(a, first)) == 0 })
	whole := pickedShare(t, a, "Whole", settings.ShareItem{Kind: settings.ItemWindow, ID: itoa(first.id)})
	a.windowClosed(first)
	h := opens(t, a, opened, home.ID)
	waitFor(t, a, "Home's pane", func() bool { return len(waitingIn(a, h)) == 0 })
	if _, _, _, err := a.saveLayout(SaveLayout{Window: h.id, Name: "Work", Replace: true}); err != nil {
		t.Fatal(err)
	}
	o := opens(t, a, opened, other.ID)
	waitFor(t, a, "Other's pane", func() bool { return len(waitingIn(a, o)) == 0 })
	waitFor(t, a, "settle", func() bool { return true })
	if sh, _ := a.settings.Share(whole); a.bound(sh.What.Items[0]) {
		t.Errorf("Home's window saved over Work, then Other opened: the closed Work window pick has %+v (Home's window is %d)", sh.What.Items[0], h.id)
	}
}

// The same at start: a window pick of Work gone since kakel started. A
// new window, opened from no layout, is saved over Work; another layout
// opens. The pick must not take the window saved over.
func TestAWindowSavedOverALayoutIsNoCopyForAPickGoneAtStart(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	shell := settings.SavedPane{Kind: settings.LayoutTerminal, Command: plainShell()}
	a, opened := pickRun(t, path, dir)
	l := keep(t, a, alone("Work", shell))
	home := keep(t, a, alone("Home", shell))
	other := keep(t, a, alone("Other", shell))
	first := opens(t, a, opened, l.ID)
	waitFor(t, a, "Work's pane", func() bool { return len(waitingIn(a, first)) == 0 })
	whole := pickedShare(t, a, "Whole", settings.ShareItem{Kind: settings.ItemWindow, ID: itoa(first.id)})
	h := opens(t, a, opened, home.ID)
	waitFor(t, a, "Home's pane", func() bool { return len(waitingIn(a, h)) == 0 })
	// As after a restart: Work's window gone since start, no closed record.
	a.windowClosed(first)
	delete(a.picks.closed, closedKey(whole, func() settings.ShareItem { sh, _ := a.settings.Share(whole); return sh.What.Items[0] }()))
	h.filled = 0 // as a window not filled in this run
	if _, _, _, err := a.saveLayout(SaveLayout{Window: h.id, Name: "Work", Replace: true}); err != nil {
		t.Fatal(err)
	}
	o := opens(t, a, opened, other.ID)
	waitFor(t, a, "Other's pane", func() bool { return len(waitingIn(a, o)) == 0 })
	waitFor(t, a, "settle", func() bool { return true })
	if sh, _ := a.settings.Share(whole); a.bound(sh.What.Items[0]) {
		t.Errorf("a window saved over Work, then Other opened: the Work window pick gone since start has %+v (the saved window is %d)", sh.What.Items[0], h.id)
	}
}

// A share Share this window… made, for a window from no layout, is off
// after a restart: its window can never come back, as if it had closed.
// The mark lasts through the file. A share set up the same way by hand
// is left on, as above.
func TestAWindowShareOfNoLayoutIsOffAfterARestart(t *testing.T) {
	path, dir := filepath.Join(testhome.Dir(t), "settings.json"), testhome.Dir(t)
	a, _ := pickRun(t, path, dir)
	if err := a.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	win := a.panesIn(a.cur)
	if len(win) == 0 {
		t.Fatal("no window open")
	}
	n, _ := a.paneWin(win[0].ID)
	mark := func(forWindow bool) string {
		sh, err := a.settings.AddShare("", "")
		if err != nil {
			t.Fatal(err)
		}
		if err := a.settings.EditShare(sh.ID, func(sh *settings.Share) {
			sh.Where = settings.ShareWhere{OnRelay: true, Relay: "nowhere"}
			sh.Who = settings.ShareWho{Links: true, Ask: true}
			sh.What.Items = []settings.ShareItem{{Kind: settings.ItemWindow, ID: strconv.Itoa(n), Grows: true}}
			sh.On, sh.ForWindow = true, forWindow
		}); err != nil {
			t.Fatal(err)
		}
		return sh.ID
	}
	made, byHand := mark(true), mark(false)
	quitRun(a)

	b, _ := pickRun(t, path, dir)
	if sh, _ := b.settings.Share(made); !sh.ForWindow || !sh.On {
		t.Fatalf("read back, the window share is %+v", sh)
	}
	b.offDeadWindowShares()
	if sh, _ := b.settings.Share(made); !sh.On {
		t.Fatal("before the shares start, the window share is already off")
	}
	b.keep("the shares as kakel starts", b.settings.StartShares())
	b.offDeadWindowShares()
	if sh, _ := b.settings.Share(made); sh.On || !sh.What.Items[0].Gone {
		t.Fatalf("after a restart, the window share is on %v, giving %+v", sh.On, sh.What.Items)
	}
	if sh, _ := b.settings.Share(byHand); !sh.On {
		t.Fatal("after a restart, the share set up by hand is off")
	}
}
