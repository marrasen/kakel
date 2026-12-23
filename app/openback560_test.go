package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/machines"
)

// Open Window clicked as a kakel comes back by itself (#560): just before the connection is made again, as it is
// made, and just after. The tab that waited comes to the front each time, and the connection made stays.

// clickedAsItComesBack starts the server desk has a tab on again, and has desk handle Open Window on the server's card
// the first time when says so: before the try gets through, as it does, or once the tab shows the server again.
func clickedAsItComesBack(t *testing.T, when string) {
	_, srv, desk, id := deskKeeping(t)
	device, _ := id.NetDevice()
	pane := runsOn(desk, id)[0]
	waitAll(t, "the pane bound", func() bool { return len(desk.machines.Get(id).Window.Bound) == 1 }, srv, desk)
	srv.publish()
	endKakel(t, srv)
	waitAll(t, "the pane to wait", func() bool { return desk.paneNamed(pane).Reconnecting }, srv, desk)
	// The user is in another tab
	must(t, desk.open("", Placement{}))
	if desk.st.Focus == pane {
		t.Fatal("the keyboard is in the tab that waits, so this shows nothing")
	}
	srv = startServerAgain(t, srv)
	must(t, srv.open("", Placement{}))
	srv.publish()
	clicked := false
	var on *machines.Window
	click := func() {
		clicked = true
		on = desk.machines.Get(id).Window
		desk.handle(OpenKakel{Device: device})
	}
	waitAll(t, "the moment to click", func() bool {
		if clicked {
			return true
		}
		r := desk.rejoins[id]
		switch when {
		case "before":
			if r != nil && r.trying && desk.machines.Get(id).Dialing != nil && desk.machines.Get(id).Window == nil {
				click()
			}
		case "as":
			if desk.machines.Get(id).Window != nil {
				click()
			}
		case "after":
			if p := desk.paneNamed(pane); desk.machines.Get(id).Window != nil && !p.Reconnecting && !p.Ended {
				click()
			}
		}
		return clicked
	}, srv, desk)
	waitAll(t, "the pane to show a tab there again", func() bool {
		p := desk.paneNamed(pane)
		return desk.machines.Get(id).Window != nil && !p.Reconnecting && !p.Ended && desk.rejoins[id] == nil &&
			desk.kakelAsked[id] == nil
	}, srv, desk)
	if on == nil {
		on = desk.machines.Get(id).Window
	}
	moment(t, time.Second, srv, desk)
	if now := desk.machines.Get(id).Window; now != on {
		t.Errorf("Open Window clicked %s the connection came back ended the connection it found", when)
	}
	if p := desk.paneNamed(pane); p.Ended || p.Reconnecting {
		t.Errorf("Open Window clicked %s the connection came back left the tab that waited %+v", when, p)
	}
	if got := runsOn(desk, id); !slices.Equal(got, []string{pane}) {
		t.Errorf("Open Window clicked %s the connection came back left the tabs %v on it, want %s alone", when, got, pane)
	}
	if desk.st.Focus != pane {
		t.Errorf("Open Window clicked %s the connection came back left the keyboard in %s, not in the tab that waited, %s",
			when, desk.st.Focus, pane)
	}
	for _, n := range desk.st.Notices {
		if strings.HasPrefix(n.Title, "Couldn't") || strings.HasPrefix(n.Title, "Disconnected") {
			t.Errorf("Open Window clicked %s the connection came back said %q: %s", when, n.Title, n.Body)
		}
	}
}

func TestOpenWindowJustBeforeAKakelComesBackShowsTheTabThatWaited(t *testing.T) {
	clickedAsItComesBack(t, "before")
}

func TestOpenWindowAsAKakelComesBackShowsTheTabThatWaited(t *testing.T) {
	clickedAsItComesBack(t, "as")
}

func TestOpenWindowJustAfterAKakelComesBackShowsTheTabThatWaited(t *testing.T) {
	clickedAsItComesBack(t, "after")
}

// openedAsItComesBack is clickedAsItComesBack for a kakel kept from the last run, with no tab here yet: Open Window
// opens one, in front, on the connection made by itself.
func openedAsItComesBack(t *testing.T, when string) {
	slowRejoins(t)
	_, srv, desk, id := deskKeeping(t)
	device, _ := id.NetDevice()
	endKakel(t, desk)
	endKakel(t, srv)
	desk = startAgain(t, desk)
	desk.reconnectAtStart()
	must(t, desk.open("", Placement{}))
	waitAll(t, "the first try to fail", func() bool { r := desk.rejoins[id]; return r != nil && !r.trying && r.tries > 0 }, desk)
	srv = startServerAgain(t, srv)
	clicked := false
	var on *machines.Window
	waitAll(t, "the moment to click", func() bool {
		r := desk.rejoins[id]
		ready := false
		switch when {
		case "before":
			ready = r != nil && r.trying && desk.machines.Get(id).Dialing != nil && desk.machines.Get(id).Window == nil
		case "as":
			ready = desk.machines.Get(id).Window != nil
		case "after":
			ready = desk.machines.Get(id).Window != nil && len(runsOn(desk, id)) == 1
		}
		if ready {
			clicked, on = true, desk.machines.Get(id).Window
			desk.handle(OpenKakel{Device: device})
		}
		return clicked
	}, srv, desk)
	waitAll(t, "its tab", func() bool { return len(runsOn(desk, id)) >= 1 && desk.kakelAsked[id] == nil }, srv, desk)
	if on == nil {
		on = desk.machines.Get(id).Window
	}
	moment(t, time.Second, srv, desk)
	if now := desk.machines.Get(id).Window; now != on {
		t.Errorf("Open Window clicked %s the kakel came back ended the connection it found", when)
	}
	tabs := runsOn(desk, id)
	if len(tabs) != 1 {
		t.Fatalf("Open Window clicked %s the kakel came back left the tabs %v on it, want one", when, tabs)
	}
	if desk.st.Focus != tabs[0] {
		t.Errorf("Open Window clicked %s the kakel came back opened %s behind %s", when, tabs[0], desk.st.Focus)
	}
	noFailures(t, desk)
}

func TestOpenWindowJustBeforeAKeptKakelComesBackOpensItsTab(t *testing.T) {
	openedAsItComesBack(t, "before")
}

func TestOpenWindowAsAKeptKakelComesBackOpensItsTab(t *testing.T) {
	openedAsItComesBack(t, "as")
}

func TestOpenWindowJustAfterAKeptKakelComesBackOpensItsTab(t *testing.T) {
	openedAsItComesBack(t, "after")
}
