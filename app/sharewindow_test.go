package app

import (
	"strconv"
	"strings"
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/kakel/settings"
)

// windowShares are the shares Share this window… could have made.
func windowShares(a *app) []settings.Share {
	var out []settings.Share
	for _, sh := range a.settings.Shares() {
		if len(sh.What.Items) == 1 && sh.Who.Links && sh.What.Items[0].Kind == settings.ItemWindow {
			out = append(out, sh)
		}
	}
	return out
}

// A window shared and then closed turns its share off, as closing the
// window ended its link before. Share this window… on another window
// takes that share again, with all it had, rather than leave one more
// behind that gives nothing. So does one left from the last run of
// kakel, for a window from no layout.
func TestAClosedWindowsShareIsTakenAgain(t *testing.T) {
	r := newLinkRig(t)
	w := r.a.addWindow(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), nil)
	r.a.front(w)
	r.terminal("p6", "sixth")
	l := r.shareOf(w, false)
	r.do(RenameShare{ID: l.ID, Name: "Kept name"})

	r.a.windowClosed(w)
	r.a.publish()
	sh, _ := r.a.settings.Share(l.ID)
	if sh.On || r.a.shares.runs[l.ID] != nil {
		t.Fatalf("its window closed, the share is on %v, served %v", sh.On, r.a.shares.runs[l.ID] != nil)
	}
	if len(sh.What.Items) != 1 || !sh.What.Items[0].Gone {
		t.Fatalf("its window closed, the share gives %+v", sh.What.Items)
	}

	// Shared again from another window: the same share, on, with that
	// window, and still only watching, under its name.
	r.do(ShareThisWindow{Window: r.two.id})
	if got := windowShares(r.a); len(got) != 1 || got[0].ID != l.ID {
		t.Fatalf("the window shares are %+v", got)
	}
	sh, _ = r.a.settings.Share(l.ID)
	if it := sh.What.Items[0]; !sh.On || !it.Live() || it.ID != strconv.Itoa(r.two.id) || !it.Grows {
		t.Fatalf("taken again, the share is on %v, giving %+v", sh.On, sh.What.Items)
	}
	if sh.May.Type || sh.Name != "Kept name" {
		t.Fatalf("taken again, the share lost what it had: %+v", sh)
	}
	if r.a.windowShare(r.two.id) != l.ID {
		t.Fatal("the window's share is not the one taken")
	}

	// As after a restart: the window was of the last run, from no
	// layout, and the share is still on. Taken again too.
	if err := r.a.settings.StartShares(); err != nil {
		t.Fatal(err)
	}
	r.do(ShareThisWindow{Window: r.one.id})
	if got := windowShares(r.a); len(got) != 1 || got[0].ID != l.ID {
		t.Fatalf("after a restart, the window shares are %+v", got)
	}
	sh, _ = r.a.settings.Share(l.ID)
	if it := sh.What.Items[0]; !sh.On || !it.Live() || it.ID != strconv.Itoa(r.one.id) {
		t.Fatalf("after a restart, the share is on %v, giving %+v", sh.On, sh.What.Items)
	}
}

// A window share whose window can come back with its layout waits for
// it: it stays on as the window closes, and is not taken for another.
func TestAWindowShareThatCanComeBackWaits(t *testing.T) {
	r := newLinkRig(t)
	w := r.a.addWindow(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), nil)
	r.a.front(w)
	r.terminal("p6", "sixth")
	l := r.shareOf(w, true)
	// As though the window had been opened from a layout.
	if err := r.a.settings.EditShare(l.ID, func(sh *settings.Share) { sh.What.Items[0].Layout = "work" }); err != nil {
		t.Fatal(err)
	}

	r.a.windowClosed(w)
	r.a.publish()
	sh, _ := r.a.settings.Share(l.ID)
	if it := sh.What.Items[0]; !sh.On || !it.Gone || !it.Lasts() {
		t.Fatalf("its window closed, the share is on %v, giving %+v", sh.On, sh.What.Items)
	}
	r.do(ShareThisWindow{Window: r.two.id})
	got := windowShares(r.a)
	if len(got) != 2 {
		t.Fatalf("the window shares are %+v", got)
	}
	if id := r.a.windowShare(r.two.id); id == "" || id == l.ID {
		t.Fatalf("the second window's share is %q", id)
	}
	if sh, _ := r.a.settings.Share(l.ID); sh.What.Items[0].Layout != "work" || !sh.What.Items[0].Gone {
		t.Fatalf("the waiting share was changed: %+v", sh.What.Items)
	}
}

// Stop Sharing Window turns off every share that gives the window, and
// says so of them all.
func TestStopSharingWindowNamesEveryShare(t *testing.T) {
	r := newLinkRig(t)
	l := r.share(true)
	r.do(AddShare{Name: "Pairing"})
	shares := r.a.settings.Shares()
	other := shares[len(shares)-1].ID
	port := 0
	r.do(EditShare{ID: other, Edit: func(sh *settings.Share) {
		sh.Where = settings.ShareWhere{OnPort: true, Port: &port}
		sh.Who = settings.ShareWho{AllPeople: true}
		sh.What.Items = []settings.ShareItem{{Kind: settings.ItemWindow, ID: strconv.Itoa(r.one.id)}}
	}})
	r.do(TurnShare{ID: other, On: true})
	r.do(StopSharingWindow{Window: r.one.id})
	for _, id := range []string{l.ID, other} {
		if sh, _ := r.a.settings.Share(id); sh.On {
			t.Errorf("%s is still on", sh.Name)
		}
	}
	n := r.a.st.Notices[len(r.a.st.Notices)-1]
	if n.Title != "Sharing stopped" || !strings.HasSuffix(n.Body, " are off. Turn them on again in Sharing.") || !strings.Contains(n.Body, `"Pairing"`) {
		t.Fatalf("the notice is %+v", n)
	}
}

// handShare sets up, as in the Sharing pane, a share of window w alone
// through the rig's relay, letting in by one-time link and by the code,
// with Ask off, and turns it on.
func (r *linkRig) handShare(name string, w *ownWin) string {
	r.t.Helper()
	r.keysHere()
	if len(r.a.settings.Relays()) == 0 {
		r.do(AddRelay{URL: r.url})
	}
	r.do(AddShare{Name: name})
	shares := r.a.settings.Shares()
	id := shares[len(shares)-1].ID
	relay := r.a.settings.Relays()[0].ID
	r.do(EditShare{ID: id, Edit: func(sh *settings.Share) {
		sh.Where = settings.ShareWhere{OnRelay: true, Relay: relay}
		sh.Who = settings.ShareWho{Links: true, Code: true}
		sh.What.Items = []settings.ShareItem{{Kind: settings.ItemWindow, ID: strconv.Itoa(w.id), Grows: true}}
	}})
	r.do(TurnShare{ID: id, On: true})
	if sh, _ := r.a.settings.Share(id); !sh.On {
		r.t.Fatalf("%s did not turn on: %+v", name, r.a.st.Notices)
	}
	return id
}

// A share set up by hand for one window, with links on, is never taken
// by Share this window…: its code, and whoever it lets in unasked, would
// reach a window they were never given. Its window closing leaves it on
// and waiting, as before there was Share this window….
func TestAShareSetUpByHandIsNeverTaken(t *testing.T) {
	r := newLinkRig(t)
	w := r.a.addWindow(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), nil)
	r.a.front(w)
	r.terminal("p6", "sixth")
	id := r.handShare("Pairing with Bob", w)
	if sh, _ := r.a.settings.Share(id); sh.ForWindow {
		t.Fatal("a share set up by hand is marked as made by Share this window…")
	}

	r.a.windowClosed(w)
	r.a.publish()
	sh, _ := r.a.settings.Share(id)
	if !sh.On || len(sh.What.Items) != 1 || !sh.What.Items[0].Gone {
		t.Fatalf("its window closed, the hand-made share is on %v, giving %+v", sh.On, sh.What.Items)
	}

	r.do(ShareThisWindow{Window: r.two.id})
	sh, _ = r.a.settings.Share(id)
	if it := sh.What.Items[0]; it.ID != strconv.Itoa(w.id) || !it.Gone || sh.Name != "Pairing with Bob" {
		t.Fatalf("Share this window… took the hand-made share: %+v", sh)
	}
	made := r.a.windowShare(r.two.id)
	if made == "" || made == id {
		t.Fatalf("the second window's share is %q", made)
	}
	if sh, _ := r.a.settings.Share(made); !sh.ForWindow || sh.Who.Code {
		t.Fatalf("Share this window… made %+v", sh)
	}
}

// A share Share this window… made is the user's own once they change
// who it lets in or what it gives: from then on it is never taken for
// another window. Changing what guests may do keeps it as it was.
func TestAWindowShareChangedByHandIsTheUsersOwn(t *testing.T) {
	r := newLinkRig(t)
	w := r.a.addWindow(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), nil)
	r.a.front(w)
	r.terminal("p6", "sixth")
	l := r.shareOf(w, false)
	if sh, _ := r.a.settings.Share(l.ID); !sh.ForWindow {
		t.Fatal("changing what guests may do lost the mark")
	}
	r.do(EditShare{ID: l.ID, Edit: func(sh *settings.Share) { sh.Who.Code = true }})
	if sh, _ := r.a.settings.Share(l.ID); sh.ForWindow {
		t.Fatal("with the code on, the share is still Share this window…'s")
	}

	r.a.windowClosed(w)
	r.a.publish()
	if sh, _ := r.a.settings.Share(l.ID); !sh.On {
		t.Fatal("its window closed, the share changed by hand turned off")
	}
	r.do(ShareThisWindow{Window: r.two.id})
	if made := r.a.windowShare(r.two.id); made == "" || made == l.ID {
		t.Fatalf("the second window's share is %q", made)
	}
}

// A share taken for another window has nobody in it, so a made-up name
// frozen for the old window follows the new one.
func TestATakenShareNamesItsNewWindow(t *testing.T) {
	r := newLinkRig(t)
	w := r.a.addWindow(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), nil)
	r.a.front(w)
	r.terminal("p6", "sixth")
	l := r.shareOf(w, true)
	r.a.freezeShareName(l.ID)
	sh, _ := r.a.settings.Share(l.ID)
	if made, frozen := r.a.settings.ShareNameMade(l.ID); !made || !frozen || !strings.Contains(sh.Name, "sixth") {
		t.Fatalf("frozen, the share is %q, made %v frozen %v", sh.Name, made, frozen)
	}

	r.a.windowClosed(w)
	r.a.publish()
	r.do(ShareThisWindow{Window: r.two.id})
	if r.a.windowShare(r.two.id) != l.ID {
		t.Fatal("the share was not taken")
	}
	sh, _ = r.a.settings.Share(l.ID)
	if !strings.Contains(sh.Name, "ELSEWHERE") {
		t.Fatalf("taken for window ELSEWHERE, the share is called %q", sh.Name)
	}
	if made, frozen := r.a.settings.ShareNameMade(l.ID); !made || frozen {
		t.Fatalf("taken, its name is made %v, frozen %v", made, frozen)
	}
}

// A share Share this window… made, whose window closed, is never taken
// for another window while a guest is at it, waiting or in: turned on
// again by hand with a guest come, it keeps giving what it gave, and
// the other window gets a share of its own.
func TestAShareSomeoneIsInIsNeverTaken(t *testing.T) {
	r := newLinkRig(t)
	w := r.a.addWindow(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), nil)
	r.a.front(w)
	r.terminal("p6", "sixth")
	l := r.shareOf(w, true)
	r.a.windowClosed(w)
	r.a.publish()

	r.do(TurnShare{ID: l.ID, On: true})
	r.until("the share's links on the relay", func() bool {
		run := r.a.shares.runs[l.ID]
		return run != nil && run.links.reached
	})
	r.visit(newLinkTo(t, r, l.ID))
	r.until("the guest at the share", func() bool { return r.a.someoneAt(l.ID) })

	r.do(ShareThisWindow{Window: r.two.id})
	sh, _ := r.a.settings.Share(l.ID)
	if it := sh.What.Items[0]; it.ID != strconv.Itoa(w.id) || !it.Gone {
		t.Fatalf("with a guest in, the share was taken for another window: %+v", sh.What.Items)
	}
	if made := r.a.windowShare(r.two.id); made == "" || made == l.ID {
		t.Fatalf("the second window's share is %q", made)
	}
}

// Share this window… never turns on a share of the window set up by
// hand: one with a code and no asking would let the code in unasked.
// The window gets a share of its own, with links and asking.
func TestShareThisWindowLeavesAHandMadeShareOfItAlone(t *testing.T) {
	r := newLinkRig(t)
	w := r.a.addWindow(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), nil)
	r.a.front(w)
	r.terminal("p6", "sixth")
	id := r.handShare("Pairing with Bob", w)
	r.do(TurnShare{ID: id, On: false})

	r.do(ShareThisWindow{Window: w.id})
	if sh, _ := r.a.settings.Share(id); sh.On {
		t.Fatalf("Share this window… turned on the hand-made share: %+v", sh)
	}
	made := r.a.windowShare(w.id)
	if made == "" || made == id {
		t.Fatalf("the window's share is %q", made)
	}
	if sh, _ := r.a.settings.Share(made); !sh.ForWindow || sh.Who.Code || !sh.Who.Ask {
		t.Fatalf("Share this window… made %+v", sh)
	}
}
