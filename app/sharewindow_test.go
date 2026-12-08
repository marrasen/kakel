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
