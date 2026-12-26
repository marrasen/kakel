package view

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim/access"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"
)

// sharedID is the shared machine of sharedState.
const sharedTestID = remote.SharedPrefix + "0123456789abcdef0123456789abcdef"

// sharedState is a window of a kakel in a network, as an admin, with
// picard kept on this computer only and nas shared with the others.
func sharedState() app.State {
	st := kakelsState(time.Now())
	st.Network.Shares = true
	st.Saved = []remote.Host{
		{ID: sharedTestID, Name: "nas", Address: "nas.example", User: "marcus"},
		{ID: "a1b2c3d4e5f60718", Name: "picard", Address: "picard.example", User: "marcus"},
	}
	st.Machines = []machines.Info{{ID: sharedTestID, Name: "nas"}, {ID: "a1b2c3d4e5f60718", Name: "picard"}}
	return st
}

// gearNamed is the button a screen reader calls name in the last window.
func gearNamed(name string) *access.Node {
	var found *access.Node
	var walk func(n *access.Node)
	walk = func(n *access.Node) {
		if n.Role == access.RoleButton && n.Name == name {
			found = n
		}
		for _, k := range n.Children {
			walk(k)
		}
	}
	walk(lastWindow.Access().Root)
	return found
}

// A saved server's gear is called "Settings for" it. On a kakel that
// shares machines it opens a menu: the settings, and Share with your
// kakels and Show to your kakels, or for a shared one Keep on this
// kakel only and Forget host key on all kakels. A kakel in a network
// that doesn't share still offers to show; outside a network the gear
// opens the settings, as before.
func TestTheGearOffersToShare(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	st := sharedState()
	publish(st)
	settle()
	if gearNamed("Settings for picard") == nil || gearNamed("Settings for nas") == nil {
		t.Fatal("no gear is called Settings for picard, or for nas")
	}
	picard := win.cards.cards[machines.ID("a1b2c3d4e5f60718")].head
	nas := win.cards.cards[machines.ID(sharedTestID)].head
	labels := func(r *sideRow) []string {
		var out []string
		for _, it := range r.menu.Items() {
			out = append(out, it.Label)
		}
		return out
	}
	picard.chips[chipGear].OnClick(lastUI)
	frames(2)
	if got := labels(picard); !slices.Equal(got, []string{"Settings", "Your computers", "Share with your computers", "Show to your computers"}) {
		t.Fatalf("picard's gear menu is %q", got)
	}
	drainIntents()
	picard.menu.OnPick(2, lastUI)
	if sent := sentIntents(); !slices.Contains(sent, any(app.ShareMachine{Machine: "a1b2c3d4e5f60718"})) {
		t.Errorf("Share with your computers sent %#v", sent)
	}
	settle()
	picard.chips[chipGear].OnClick(lastUI)
	frames(2)
	drainIntents()
	picard.menu.OnPick(3, lastUI)
	if sent := sentIntents(); !slices.Contains(sent, any(app.ShowToKakels{Machine: "a1b2c3d4e5f60718"})) {
		t.Errorf("Show to your computers sent %#v", sent)
	}
	settle()
	nas.chips[chipGear].OnClick(lastUI)
	frames(2)
	if got := labels(nas); !slices.Equal(got, []string{"Settings", "Your computers", "Keep on this computer only", "Forget host key on all computers"}) {
		t.Fatalf("nas's gear menu is %q", got)
	}
	nas.closeMenu(lastUI)
	settle()

	// A kakel that doesn't share: it can still show picard.
	st.Network.Shares = false
	publish(st)
	settle()
	picard.chips[chipGear].OnClick(lastUI)
	frames(2)
	if got := labels(picard); !slices.Equal(got, []string{"Settings", "Your computers", "Show to your computers"}) {
		t.Fatalf("picard's gear menu, not sharing, is %q", got)
	}
	picard.closeMenu(lastUI)
	settle()

	// A kakel outside a network: the gear opens the settings.
	st.Network.In = false
	publish(st)
	settle()
	drainIntents()
	picard.chips[chipGear].OnClick(lastUI)
	if sent := sentIntents(); !slices.Contains(sent, any(app.ShowMachine{Machine: "a1b2c3d4e5f60718"})) {
		t.Errorf("the gear of a kakel that doesn't share sent %#v", sent)
	}
}

// The offer to share opens with a box ticked for each machine, and
// answers with each box after the choice.
func TestTheShareOfferTicks(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	st := sharedState()
	st.Asks = []app.Ask{shareOffer()}
	publish(st)
	settle()
	if win.ask == nil {
		t.Fatal("the offer did not open")
	}
	boxes := func() (labels []string, ticked []bool, first geom.Rect) {
		var walk func(n *access.Node)
		walk = func(n *access.Node) {
			if n.Role == access.RoleCheckbox {
				if len(labels) == 0 {
					first = n.Bounds
				}
				labels = append(labels, n.Name)
				ticked = append(ticked, n.State&access.StateChecked != 0)
			}
			for _, k := range n.Children {
				walk(k)
			}
		}
		walk(lastWindow.Access().Root)
		return labels, ticked, first
	}
	labels, ticked, first := boxes()
	if !slices.Equal(labels, shareOffer().Ticks) || !slices.Equal(ticked, []bool{true, true}) {
		t.Fatalf("the offer opened with the boxes %q, ticked %v", labels, ticked)
	}
	click(first.Center(), gi.ButtonPrimary)
	settle()
	if _, ticked, _ = boxes(); !slices.Equal(ticked, []bool{false, true}) {
		t.Fatalf("with the first box clicked, the ticks are %v", ticked)
	}
	share := gearNamed(shareOffer().Yes)
	if share == nil {
		t.Fatal("the offer has no button to share")
	}
	drainIntents()
	click(share.Bounds.Center(), gi.ButtonPrimary)
	in, ok := nextIntent(t).(app.AskAnswered)
	if !ok || in.ID != 7 || !in.Yes || !slices.Equal(in.Answers, []string{"", "yes"}) {
		t.Fatalf("Share Ticked answered %#v", in)
	}
}

// shareOffer is the question a kakel asks once its network is made.
func shareOffer() app.Ask {
	return app.Ask{ID: 7, Title: "Share these with your computers?",
		Text:  "These machines are kept on this computer only. Each one ticked is shared with every kakel in Home, with its folder and profiles. Key files and passwords stay on this kakel.",
		Ticks: []string{"Share picard (marcus@picard.example)", "Share web (web.example)"}, Ticked: []bool{true, true},
		Yes: "Share Ticked", No: "Not Now", Icon: "share-2"}
}

// TestShotsSharedMachines writes the gear menu opening on a machine kept
// here and on a shared one, and the offer to share opening: run with
// KAKEL_SHOTS and DISPLAY set, as TestShots is.
func TestShotsSharedMachines(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "shared-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	// A popup is a window of its own: the open gear menu's takes its
	// next frame once it reports the last one shown, as on a display.
	var open *sideRow
	step := func(n int) {
		for range n {
			if open != nil && open.popup != nil {
				open.popup.Tick()
			}
			frames(1)
		}
	}
	moving := func(name string) {
		for i := 1; i <= 7; i += 2 {
			step(2)
			shot(name + "-" + strconv.Itoa(i))
		}
		step(60)
		shot(name)
	}
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	st := sharedState()
	publish(st)
	settle()
	shot("cards")
	// Clicked as the user does, the pointer on the gear.
	click := func(r *sideRow) {
		box, ok := lastUI.Bounds(r.gear)
		if !ok {
			t.Fatal("the gear is not on screen")
		}
		lastWindow.Input(gi.PointerDown{Pos: box.Center(), Button: gi.ButtonPrimary})
		lastWindow.Input(gi.PointerUp{Pos: box.Center(), Button: gi.ButtonPrimary})
		open = r
	}
	click(win.cards.cards[machines.ID("a1b2c3d4e5f60718")].head)
	moving("share-menu")
	win.cards.cards[machines.ID("a1b2c3d4e5f60718")].head.closeMenu(lastUI)
	settle()
	click(win.cards.cards[machines.ID(sharedTestID)].head)
	moving("keep-menu")
	win.cards.cards[machines.ID(sharedTestID)].head.closeMenu(lastUI)
	open = nil
	settle()
	st.Asks = []app.Ask{shareOffer()}
	publish(st)
	moving("offer")
}

// Removing a shared machine says it goes from every kakel in the
// network; removing one of this kakel's own says nothing of the kind.
func TestRemovingASharedMachineSaysItGoesEverywhere(t *testing.T) {
	w := &Window{netName: "Home"}
	if got, want := w.removeSays(sharedTestID), "It is shared, so it goes from every kakel in Home."; got != want {
		t.Errorf("removing a shared machine says %q, want %q", got, want)
	}
	if got := w.removeSays("a1b2c3d4e5f60718"); got != "" {
		t.Errorf("removing one of this kakel's own says %q, want nothing", got)
	}
	w.connected = []machines.ID{sharedTestID}
	if got := w.removeSays(sharedTestID); !strings.HasPrefix(got, sharedTestID+" is connected.") || !strings.HasSuffix(got, "every kakel in Home.") {
		t.Errorf("removing a connected shared machine says %q", got)
	}
}
