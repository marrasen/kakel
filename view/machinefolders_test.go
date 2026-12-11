package view

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/settings"
)

// folderState is shotsState with web and db-primary in Work › Customer A, the build server in Work, nas in Home and
// set small, and pi in no folder.
func folderState() app.State {
	st := shotsState()
	st.MachineFolders = settings.MachineFolders{
		Folders: []settings.MachineFolder{{ID: "w", Name: "Work"}, {ID: "a", Name: "Customer A", Parent: "w"}, {ID: "h", Name: "Home"}},
		In:      map[string]string{"s1": "a", "s2": "a", "s3": "w", "s4": "h"},
		Size:    map[string]string{"s4": settings.SizeSmall},
	}
	return st
}

// outlineStage is what outline is given for folderState: web and db-primary connected, db-primary busy, and a quick
// connection not saved.
func outlineStage() outlineIn {
	st := folderState()
	return outlineIn{scope: railAll, folders: st.MachineFolders, saved: st.Saved,
		ms: []machines.ID{machines.Local, "s1", "s2", "s3", "s4", "s5", "q1"},
		info: map[machines.ID]cardInfo{
			machines.Local: {section: sectionHere, state: cardLocal},
			"s1":           {section: sectionConnected, state: cardConnected},
			"s2":           {section: sectionConnected, state: cardConnected},
			"s3":           {section: sectionSaved},
			"s4":           {section: sectionSaved},
			"s5":           {section: sectionSaved},
			"q1":           {section: sectionConnected, state: cardConnected},
		},
		busy: map[machines.ID]bool{"s2": true},
	}
}

// outlineOf spells each group of in's outline as its key, its depth, its small cards, its cards, and whether it is
// shut.
func outlineOf(in outlineIn) []string {
	var out []string
	for _, g := range outline(in) {
		s := fmt.Sprintf("%s/%d small=%v cards=%v", g.key, g.depth, g.small, g.cards)
		if !g.open {
			s += " shut"
		}
		out = append(out, s)
	}
	return out
}

func sameOutline(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s, the outline is\n  %s\nnot\n  %s", what, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// Every machine stands in its group: this computer, each folder with the folders in it after its own cards, the
// servers in no folder, then those not saved. A jump host with nothing open on it stands small, as does one set
// small.
func TestTheOutlineOfEveryMachine(t *testing.T) {
	sameOutline(t, "with every machine", outlineOf(outlineStage()), []string{
		"sec:here/0 small=[] cards=[]",
		"folder:w/0 small=[] cards=[s3]",
		"folder:a/1 small=[s1] cards=[s2]",
		"folder:h/0 small=[s4] cards=[]",
		"sec:unfiled/0 small=[] cards=[s5]",
		"sec:quick/0 small=[] cards=[q1]",
	})
	in := outlineStage()
	in.folders.Size = map[string]string{"s1": settings.SizeFull}
	in.busy = map[machines.ID]bool{"s4": true}
	sameOutline(t, "web set full size and nas busy", outlineOf(in)[2:4], []string{
		"folder:a/1 small=[] cards=[s1 s2]",
		"folder:h/0 small=[] cards=[s4]",
	})
}

// A folder shut shows its heading and nothing under it. A search opens it, and leaves out what has nothing found.
func TestAShutFolderAndASearch(t *testing.T) {
	in := outlineStage()
	in.folders.Shut = []string{"w"}
	got := outlineOf(in)
	sameOutline(t, "Work shut", got[1:3], []string{"folder:w/0 small=[] cards=[] shut", "folder:h/0 small=[s4] cards=[]"})
	in.every = true
	if got := outlineOf(in); !strings.HasPrefix(got[2], "folder:a/1") {
		t.Errorf("for the rail, Work shut still lists Customer A: %q", got)
	}
	in.every = false
	in.found = map[machines.ID]bool{"s2": true}
	sameOutline(t, "searching for db-primary", outlineOf(in), []string{
		"folder:w/0 small=[] cards=[]",
		"folder:a/1 small=[] cards=[s2]",
	})
}

// Picked on the rail, a folder shows itself and the folders in it, under its path. Connected and Jump hosts show
// their machines full size. A folder gone shows every machine.
func TestTheRailsPicks(t *testing.T) {
	in := outlineStage()
	in.scope = railFolder + "w"
	sameOutline(t, "Work picked", outlineOf(in), []string{
		"folder:w/0 small=[] cards=[s3]",
		"folder:a/1 small=[s1] cards=[s2]",
	})
	in.scope = railFolder + "a"
	if g := outline(in); len(g) != 1 || g[0].title != "Work › Customer A" {
		t.Errorf("Customer A picked shows %+v", g)
	}
	in.scope = railConnected
	sameOutline(t, "Connected picked", outlineOf(in), []string{"sec:connected/0 small=[] cards=[s1 s2 q1]"})
	in.scope = railJumps
	sameOutline(t, "Jump hosts picked", outlineOf(in), []string{"sec:jumps/0 small=[] cards=[s1 s4]"})
	in.scope = railUnfiled
	sameOutline(t, "Not in a folder picked", outlineOf(in), []string{"sec:unfiled/0 small=[] cards=[s5]"})
	in.scope = railFolder + "gone"
	if got := outlineOf(in); len(got) != 6 {
		t.Errorf("a folder gone shows %q, not every machine", got)
	}
}

// A folder's heading counts what is in it at any depth, and how many of those are on.
func TestAFolderCountsWhatIsInIt(t *testing.T) {
	in := outlineStage()
	in.info["s3"] = cardInfo{section: sectionSaved, hopOnly: true}
	for _, g := range outline(in) {
		switch g.folder {
		case "w":
			if g.count != 3 || g.on != 3 {
				t.Errorf("Work counts %d, %d on", g.count, g.on)
			}
		case "h":
			if g.count != 1 || g.on != 0 || folderDetail(g.count, g.on) != "1 machine" {
				t.Errorf("Home counts %d, %d on", g.count, g.on)
			}
		}
	}
	if got := folderDetail(3, 2); got != "3 machines · 2 on" {
		t.Errorf("Work says %q", got)
	}
}

// In the window, the folders have headings and their cards stand under them, set in. nas stands small, and a click
// on Work's heading asks to shut it.
func TestTheMachinesPaneShowsFolders(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1400, 900))
	publish(folderState())
	settle()
	drain()
	for _, key := range []string{groupHere, "folder:w", "folder:a", "folder:h", groupUnfiled} {
		if win.cards.heads[key] == nil {
			t.Fatalf("no heading for %s, only %v", key, slices.Sorted(maps.Keys(win.cards.heads)))
		}
	}
	if !win.cards.cards["s4"].info.small || win.cards.cards["s3"].info.small {
		t.Errorf("nas is small %v, the build server %v", win.cards.cards["s4"].info.small, win.cards.cards["s3"].info.small)
	}
	work, _ := lastUI.Bounds(win.cards.heads["folder:w"])
	a, _ := lastUI.Bounds(win.cards.heads["folder:a"])
	db, _ := lastUI.Bounds(win.cards.cards["s2"])
	if !(work.Min.Y < a.Min.Y && a.Min.Y < db.Min.Y && a.Min.X > work.Min.X) {
		t.Errorf("Work stands at %v, Customer A at %v, db-primary at %v", work, a, db)
	}
	click(geom.Pt(work.Min.X+60, work.Center().Y), gi.ButtonPrimary)
	if in := nextIntentPast(t); in != (app.ShutMachineFolder{ID: "w", Shut: true}) {
		t.Fatalf("a click on Work sent %#v", in)
	}
}

// Wide, the rail lists the folders, and picking one shows only what is in it, and keeps the pick.
func TestTheRailPicksAFolder(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1400, 900))
	publish(folderState())
	settle()
	drain()
	rail := win.serversView.rail
	if !slices.Contains(rail.keys, "folder:a") || rail.items["folder:a"].Depth <= rail.items["folder:w"].Depth {
		t.Fatalf("the rail lists %q", rail.keys)
	}
	win.pickRail(railFolder+"a", lastUI)
	if in := nextIntentPast(t); in != (app.PickMachinesView{Picked: railFolder + "a"}) {
		t.Fatalf("the pick sent %#v", in)
	}
	settle()
	if got := slices.Sorted(maps.Keys(win.cards.cards)); !slices.Equal(got, []machines.ID{"s1", "s2"}) {
		t.Fatalf("Customer A picked, the cards are %q", got)
	}
}

// Up and Down reach a heading from the cards under it and over it, however many cards stand across.
func TestTheArrowsReachTheHeadings(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1400, 900))
	publish(folderState())
	settle()
	a := win.cards.heads["folder:a"]
	lastUI.Focus(a)
	pressKey(gi.KeyDown, 0)
	if got := lastUI.Focused(); got != win.cards.cards["s1"].head {
		t.Fatalf("Down from Customer A went to %T, not web", got)
	}
	lastUI.Focus(win.cards.cards["s2"].head)
	pressKey(gi.KeyUp, 0)
	if got := lastUI.Focused(); got != a {
		t.Fatalf("Up from db-primary went to %T, not Customer A", got)
	}
}

// Picking a shut folder on the rail opens it, and a publish leaves the rail's cursor where the arrows put it.
func TestTheRailOpensAShutFolderAndKeepsItsCursor(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1400, 900))
	st := folderState()
	st.MachineFolders.Shut = []string{"h"}
	publish(st)
	settle()
	drain()
	rail := win.serversView.rail
	rail.tree.SetCursor("folder:w", lastUI)
	publish(st)
	frames(2)
	if cur, _ := rail.tree.Cursor(); cur != "folder:w" {
		t.Errorf("a publish put the rail's cursor on %s", cur)
	}
	win.pickRail(railFolder+"h", lastUI)
	if in := nextIntentPast(t); in != (app.ShutMachineFolder{ID: "h", Shut: false}) {
		t.Fatalf("picking Home sent %#v", in)
	}
}
