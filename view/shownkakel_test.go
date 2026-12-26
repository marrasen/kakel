package view

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
)

// shownState is kakelsState with the server nas showing backup, and a
// removed kakel, old-laptop, having left a shared machine, web.
func shownState(now time.Time) app.State {
	st := kakelsState(now)
	st.Network.Shares = true
	st.Network.Shown = []app.NetShown{{ID: machines.ShownID("d3", "r1"), Name: "backup", Address: "backup.lan", Kakel: "d3", KakelName: "nas"}}
	st.Network.Left = []app.NetLeft{{ID: app.LeftID("r2"), Name: "web", Address: "web.example", From: "old-laptop"}}
	return st
}

// A machine a kakel shows stands right after that kakel's card under
// YOUR COMPUTERS, saying it is reached through it, and greys out while the
// kakel is away; it fades back as the kakel comes online. What a
// removed kakel left stands grey under LEFT BY REMOVED KAKELS, its menu
// offering Take Over and Delete.
func TestShownAndLeftCards(t *testing.T) {
	now := time.Now()
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	st := shownState(now)
	publish(st)
	settle()
	shown := win.cards.cards[machines.ShownID("d3", "r1")]
	left := win.cards.cards[app.LeftID("r2")]
	if shown == nil || left == nil {
		t.Fatalf("no card for the shown machine or the left one: %v", win.cards.order)
	}
	if i, j := slices.Index(win.cards.order, machines.NetID("d3")), slices.Index(win.cards.order, shown.id); i < 0 || j != i+1 {
		t.Errorf("the shown machine is not right after its kakel: %v", win.cards.order)
	}
	if shown.info.section != sectionKakels || shown.info.sub != "nas is away · backup.lan" || !shown.info.faint {
		t.Errorf("the shown machine's card is %+v", shown.info)
	}
	if shown.faint.Value() != 1 {
		t.Errorf("the shown machine of a kakel away is not grey: %v", shown.faint.Value())
	}
	if left.info.section != sectionLeft || left.info.sub != "from old-laptop, removed · web.example" || !left.info.faint {
		t.Errorf("the left machine's card is %+v", left.info)
	}
	var groups []string
	for _, g := range win.cards.groups {
		groups = append(groups, g.title)
	}
	if !slices.Contains(groups, "LEFT BY REMOVED KAKELS") {
		t.Errorf("no group for what removed kakels left: %q", groups)
	}
	// It has no bottom row of buttons: its card is only as tall as its
	// badge, name and who and where need.
	if box, _ := lastUI.Bounds(left.head); box.Size().H != cardShortHeight {
		t.Errorf("the left machine's header is %v tall, not %v", box.Size().H, float32(cardShortHeight))
	}
	if box, _ := lastUI.Bounds(shown.head); box.Size().H != cardHeadHeight {
		t.Errorf("the shown machine's header is %v tall, not %v", box.Size().H, float32(cardHeadHeight))
	}

	// Its gear says it is edited on nas, and opens a window on nas.
	if bs := shown.head.buttonsShown(); !bs[chipGear] {
		t.Errorf("the shown machine has no gear: %v", bs)
	}
	if tip := shown.head.gear.Tooltip; tip != "Edit on nas: it shares backup" {
		t.Errorf("the shown machine's gear says %q", tip)
	}
	drainIntents()
	shown.head.chips[chipGear].OnClick(lastUI)
	if sent := sentIntents(); !slices.Contains(sent, any(app.OpenKakel{Device: "d3"})) {
		t.Errorf("the shown machine's gear sent %#v", sent)
	}

	// nas comes online: the card fades back, not at once.
	st.Network.Devices[2].Online = true
	publish(st)
	frames(2)
	if v := shown.faint.Value(); v <= 0 || v >= 1 {
		t.Errorf("the card did not fade back: %v two frames on", v)
	}
	settle()
	if shown.info.sub != "through nas · backup.lan" || shown.faint.Value() != 0 {
		t.Errorf("online, the shown machine's card says %q, grey %v", shown.info.sub, shown.faint.Value())
	}

	win.openMachineMenu(left.head, lastUI)
	frames(2)
	var labels []string
	for _, it := range left.head.menu.Items() {
		labels = append(labels, it.Label)
	}
	if !slices.Equal(labels, []string{"Left by a removed kakel", "Take Over", "Delete"}) {
		t.Fatalf("the left machine's menu is %q", labels)
	}
	drainIntents()
	left.head.menu.OnPick(1, lastUI)
	frames(2)
	if sent := sentIntents(); !slices.Contains(sent, any(app.TakeOverLeft{Rec: "r2"})) {
		t.Errorf("Take Over sent %#v", sent)
	}
}

// TestShotsShownKakel writes the Machines pane with a machine a kakel
// shows and one a removed kakel left, and frames of the kakel coming
// online: run with KAKEL_SHOTS and DISPLAY set, as TestShots is.
func TestShotsShownKakel(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "shown-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			shot(name + "-" + frameName(i))
		}
		settle()
		shot(name)
	}
	now := time.Now()
	win, _, publish := windowStageOf(t, geom.Sz(1100, 760))
	st := shownState(now)
	publish(st)
	settle()
	shot("away")
	st.Network.Devices[2].Online = true
	publish(st)
	moving("online")
	head := win.cards.cards[app.LeftID("r2")].head
	win.openMachineMenu(head, lastUI)
	for range 30 {
		frames(1)
		head.popup.Tick()
	}
	img, err := head.popup.Offscreen().Pixels()
	if err != nil {
		t.Skipf("no pixels of the menu: %v", err)
	}
	gunimtest.WritePNG(t, filepath.Join(dir, "shown-left-menu.png"), img)
}
