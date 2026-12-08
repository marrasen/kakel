package app

import (
	"path/filepath"
	"testing"

	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// Two picks of the same slot, in two copies of the layout, both closed.
// A third copy is open all along. The layout opened again: one pick has
// the new pane; the other must not take the third copy's.
func TestReview277bSameSlotTwoClosedPicks(t *testing.T) {
	for _, windows := range []bool{false, true} {
		path, dir := filepath.Join(t.TempDir(), "settings.json"), t.TempDir()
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
func TestReview277bRetriedPaneOpenAllAlong(t *testing.T) {
	path, dir := filepath.Join(t.TempDir(), "settings.json"), t.TempDir()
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
