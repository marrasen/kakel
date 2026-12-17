package view

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/settings"
)

// railStage is a wide Machines pane with folderState's folders, and its rail.
func railStage(t *testing.T) (win *Window, r *machineRail, publish func(app.State)) {
	t.Helper()
	win, _, publish = windowStageOf(t, geom.Sz(1400, 900))
	publish(folderState())
	settle()
	drain()
	return win, win.serversView.rail, publish
}

// railRow is a place over the rail's row key, down of its height from its top.
func railRow(t *testing.T, r *machineRail, key string, down float32) geom.Point {
	t.Helper()
	b, ok := lastUI.Bounds(r.tree)
	i := slices.Index(r.keys, widget.Key(key))
	if !ok || i < 0 {
		t.Fatalf("the rail has no %s among %q", key, r.keys)
	}
	h := widget.TreeRowHeight.Get(lastUI.Theme())
	return geom.Pt(b.Min.X+70, b.Min.Y+h*(float32(i)+down))
}

func railClick(at geom.Point, button gi.Button, clicks int) {
	lastWindow.Input(gi.PointerMove{Pos: at, Time: time.Now()})
	lastWindow.Input(gi.PointerDown{Pos: at, Button: button, Clicks: clicks, Time: time.Now()})
	lastWindow.Input(gi.PointerUp{Pos: at, Button: button, Time: time.Now()})
	frames(2)
}

func typeText(s string) {
	lastWindow.Input(gi.TextInput{Text: s})
	frames(2)
}

func labels(items []widget.MenuItem) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Label)
	}
	return out
}

// pickLine picks the line called label of the rail's menu, with the keyboard.
func pickLine(t *testing.T, r *machineRail, label string) {
	t.Helper()
	frames(20)
	i := slices.Index(labels(r.menu.Items()), label)
	if i < 0 || !r.menu.Focusable() {
		t.Fatalf("the menu open, %v, has %q", r.menu.Focusable(), labels(r.menu.Items()))
	}
	pressKey(gi.KeyHome, 0)
	for range 10 {
		// Down past those that cannot be picked
		pressKey(gi.KeyEnter, 0)
		if !r.menu.Focusable() {
			return
		}
	}
}

// A right click on a folder opens its menu, and on any other row or the room under them one that makes a folder.
func TestTheRailHasMenus(t *testing.T) {
	_, r, _ := railStage(t)
	folder := []string{"New Folder Inside", "Rename", "Move to…", "Move Up", "Move Down", "Remove Folder"}
	for _, c := range []struct {
		key  string
		down float32
		want []string
	}{
		{"folder:w", 0.5, folder}, {"folder:a", 0.5, folder},
		{railAll, 0.5, []string{"New Folder"}}, {railUnfiled, 3, []string{"New Folder"}},
	} {
		railClick(railRow(t, r, c.key, c.down), gi.ButtonSecondary, 1)
		if got := labels(r.menu.Items()); !r.menu.Focusable() || !slices.Equal(got, c.want) {
			t.Errorf("a right click at %s opened %v with %q", c.key, r.menu.Focusable(), got)
		}
		pressKey(gi.KeyEscape, 0)
		frames(20)
		if r.menu.Focusable() || lastUI.Focused() != gunim.Node(r.tree) {
			t.Errorf("Escape left the menu open %v, the keyboard on %T", r.menu.Focusable(), lastUI.Focused())
		}
	}
	// The Menu key opens that of the row the cursor is on.
	r.tree.SetCursor("folder:h", lastUI)
	pressKey(gi.KeyMenu, 0)
	if got := labels(r.menu.Items()); !r.menu.Focusable() || !slices.Equal(got, folder) {
		t.Errorf("the Menu key opened %v with %q", r.menu.Focusable(), got)
	}
}

// New Folder Inside adds a row in the folder, after those there, with its name to type; Enter makes it, refusing a name
// taken, and the row stays until the program has it.
func TestANewFolderIsNamedInItsRow(t *testing.T) {
	win, r, publish := railStage(t)
	railClick(railRow(t, r, "folder:w", 0.5), gi.ButtonSecondary, 1)
	pickLine(t, r, "New Folder Inside")
	frames(20)
	if r.fresh == nil || r.tree.Renaming() != r.fresh.key() {
		t.Fatalf("being made is %+v, being named %q", r.fresh, r.tree.Renaming())
	}
	key := r.fresh.key()
	if i := slices.Index(r.keys, key); i != slices.Index(r.keys, "folder:a")+1 || r.items[key].Depth != r.items["folder:a"].Depth {
		t.Fatalf("its row stands at %d of %q", i, r.keys)
	}
	drain()
	typeText("customer a")
	pressKey(gi.KeyEnter, 0)
	if in := nextIntentOr(); in != nil || r.tree.Renaming() != key {
		t.Fatalf("a name taken there sent %#v", in)
	}
	typeText(" two")
	pressKey(gi.KeyEnter, 0)
	in, ok := nextIntentOr().(app.NewMachineFolder)
	if !ok || in.Name != "customer a two" || in.Parent != "w" || widget.Key(railFolder+in.ID) != key {
		t.Fatalf("Enter sent %#v", in)
	}
	if !slices.Contains(r.keys, key) || r.items[key].Text != "customer a two" {
		t.Fatalf("asked for, its row is %+v", r.items[key])
	}
	st := folderState()
	st.MachineFolders.Folders = append(st.MachineFolders.Folders, settings.MachineFolder{ID: in.ID, Name: in.Name, Parent: "w"})
	publish(st)
	frames(5)
	if r.fresh != nil || !slices.Contains(r.keys, key) || win.cards.heads[string(key)] == nil {
		t.Fatalf("made, the rail has %q", r.keys)
	}
}

// Escape, or a click elsewhere with no name typed, takes the new row away, shrinking, and makes no folder.
func TestANewFolderGivenUpLeavesNothing(t *testing.T) {
	for _, how := range []string{"escape", "click"} {
		_, r, _ := railStage(t)
		lastUI.Focus(r.tree)
		r.tree.SetCursor(railAll, lastUI)
		pressKey(gi.KeyN, 0)
		if r.fresh == nil || r.fresh.parent != "" {
			t.Fatalf("N on All machines makes %+v", r.fresh)
		}
		key := r.fresh.key()
		if slices.Index(r.keys, key) != slices.Index(r.keys, "folder:h")+1 {
			t.Fatalf("its row stands among %q", r.keys)
		}
		drain()
		if how == "escape" {
			typeText("half a na")
			pressKey(gi.KeyEscape, 0)
		} else {
			railClick(railRow(t, r, railUnfiled, 8), gi.ButtonPrimary, 1)
		}
		frames(20)
		for in := nextIntentOr(); in != nil; in = nextIntentOr() {
			if _, made := in.(app.NewMachineFolder); made {
				t.Fatalf("%s: it sent %#v", how, in)
			}
		}
		if r.fresh != nil || slices.Contains(r.keys, key) || r.tree.Renaming() != "" {
			t.Fatalf("%s: the rail has %q", how, r.keys)
		}
	}
}

// A folder the program did not make has its row go again.
func TestANewFolderNotMadeGoes(t *testing.T) {
	_, r, _ := railStage(t)
	r.newFolder("", lastUI)
	frames(2)
	f := r.fresh
	typeText("x")
	pressKey(gi.KeyEnter, 0)
	r.dropFresh(f, lastUI)
	if r.fresh != nil || slices.Contains(r.keys, f.key()) {
		t.Fatalf("the rail has %q", r.keys)
	}
}

// A double click on a folder, or F2, renames it in its row, which shows the new name at once.
func TestAFolderIsRenamedInItsRow(t *testing.T) {
	_, r, _ := railStage(t)
	at := railRow(t, r, "folder:h", 0.5)
	railClick(at, gi.ButtonPrimary, 1)
	railClick(at, gi.ButtonPrimary, 2)
	if r.tree.Renaming() != "folder:h" {
		t.Fatalf("a double click renames %q", r.tree.Renaming())
	}
	frames(5)
	drain()
	typeText("Cellar")
	pressKey(gi.KeyEnter, 0)
	if in := nextIntentOr(); in != (app.RenameMachineFolder{ID: "h", Name: "Cellar"}) {
		t.Fatalf("it sent %#v", in)
	}
	if r.items["folder:h"].Text != "Cellar" {
		t.Fatalf("its row says %q", r.items["folder:h"].Text)
	}
	r.tree.SetCursor(railConnected, lastUI)
	pressKey(gi.KeyF2, 0)
	if r.tree.Renaming() != "" {
		t.Fatal("F2 renames Connected")
	}
}

// The keys of a heading work on the rail: Alt with the arrows moves a folder, Delete removes it, and neither does a
// thing while a name is typed.
func TestTheRailsKeys(t *testing.T) {
	win, r, _ := railStage(t)
	lastUI.Focus(r.tree)
	r.tree.SetCursor("folder:h", lastUI)
	pressKey(gi.KeyUp, gi.ModAlt)
	if in := nextIntentOr(); in != (app.MoveMachineFolder{ID: "h", Before: "w"}) {
		t.Fatalf("Alt+Up sent %#v", in)
	}
	if !slices.IsSortedFunc([]widget.Key{"folder:h", "folder:w", "folder:a"}, func(x, y widget.Key) int { return slices.Index(r.keys, x) - slices.Index(r.keys, y) }) {
		t.Fatalf("moved, the rows are %q", r.keys)
	}
	if cur, _ := r.tree.Cursor(); cur != "folder:h" {
		t.Fatalf("the cursor is on %s", cur)
	}
	r.tree.SetCursor("folder:a", lastUI)
	pressKey(gi.KeyLeft, gi.ModAlt)
	if in, ok := nextIntentOr().(app.MoveMachineFolder); !ok || in.ID != "a" || in.Parent != "" {
		t.Fatalf("Alt+Left sent %#v", in)
	}
	pressKey(gi.KeyF2, 0)
	drain()
	pressKey(gi.KeyUp, gi.ModAlt)
	pressKey(gi.KeyDelete, 0)
	if in := nextIntentOr(); in != nil {
		t.Fatalf("while a name is typed, a key sent %#v", in)
	}
	pressKey(gi.KeyEscape, 0)
	frames(20)
	drain()
	pressKey(gi.KeyDelete, 0)
	if in := nextIntentOr(); in != (app.RemoveMachineFolder{ID: "a"}) {
		t.Fatalf("Delete sent %#v", in)
	}
	if _, ok := win.folderUndos["a"]; !ok {
		t.Fatal("Undo is not offered")
	}
	pressKey(gi.KeyM, 0)
	if got := labels(r.menu.Items()); !r.menu.Focusable() || got[0] != "Top Level" {
		t.Fatalf("M opened %v with %q", r.menu.Focusable(), got)
	}
}

// What a drop on the rail does, between rows and on them: a folder goes into one, or before or after one, and a machine
// only into one.
func TestWhatADropOnTheRailDoes(t *testing.T) {
	win, _, _ := railStage(t)
	const into, before, after = widget.TreeInto, widget.TreeBefore, widget.TreeAfter
	move := func(id, parent, before string) gunim.Intent {
		return app.MoveMachineFolder{ID: id, Parent: parent, Before: before}
	}
	for _, c := range []struct {
		drag string
		key  widget.Key
		spot widget.TreeSpot
		want gunim.Intent
		text string
	}{
		{"h", "folder:w", into, move("h", "w", ""), "Move to Work"},
		{"h", "folder:w", before, move("h", "", "w"), "Move before Work"},
		{"h", "folder:a", before, move("h", "w", "a"), "Move before Customer A"},
		{"h", "folder:a", after, move("h", "w", ""), "Move to the end of Work"},
		{"h", "folder:h", before, nil, "Here already"},
		{"h", "folder:w", after, nil, "Here already"},
		{"h", "", into, nil, "Here already"},
		{"w", "", into, move("w", "", ""), "Move to the end"},
		{"w", railUnfiled, before, move("w", "", ""), "Move to the end"},
		{"w", "folder:h", after, move("w", "", ""), "Move to the end"},
		{"w", "folder:h", before, nil, "Here already"},
		{"w", "folder:a", before, nil, "A folder cannot contain itself"},
		{"a", "folder:h", before, move("a", "", "h"), "Move before Home"},
		{"a", railAll, into, nil, ""},
		{"a", railJumps, before, nil, ""},
	} {
		hint, in, mine := win.dropOnRail(folderDrag{id: c.drag}, c.key, c.spot)
		if in != c.want || hint.Text != c.text || mine != (c.text != "") {
			t.Errorf("%s at %v of %q: %q, %#v", c.drag, c.spot, c.key, hint.Text, in)
		}
	}
	if _, in, _ := win.dropOnRail(machineDrag{m: "s5"}, "folder:h", before); in != nil {
		t.Errorf("a machine dropped before a folder sends %#v", in)
	}
	if _, in, _ := win.dropOnRail(machineDrag{m: "s5"}, "folder:h", into); in == nil {
		t.Error("a machine does not go into a folder")
	}
}

// A folder dragged between two others stands there, its row gliding to its place from where it was.
func TestAFolderDraggedBetweenTwo(t *testing.T) {
	_, r, _ := railStage(t)
	to := railRow(t, r, "folder:w", 0.1)
	drag(railRow(t, r, "folder:h", 0.5), to)
	frames(20)
	drain()
	lastWindow.Input(gi.PointerUp{Pos: to, Button: gi.ButtonPrimary, Time: time.Now()})
	frames(2)
	if in := nextIntentOr(); in != (app.MoveMachineFolder{ID: "h", Before: "w"}) {
		t.Fatalf("the drop sent %#v", in)
	}
	if slices.Index(r.keys, "folder:h") > slices.Index(r.keys, "folder:w") {
		t.Fatalf("dropped, the rows are %q", r.keys)
	}
}

// TestShotsRail writes the rail's menus, a folder made and renamed in its row, and one dragged, as they move, for
// looking at.
func TestShotsRail(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "rail-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= 4; i++ {
			frames(3)
			shot(name + "-" + strconv.Itoa(i))
		}
		settle()
		shot(name + "-done")
	}
	win, _, publish := windowStageOf(t, geom.Sz(900, 520))
	publish(folderState())
	settle()
	r := win.serversView.rail
	railClick(railRow(t, r, "folder:w", 0.5), gi.ButtonSecondary, 1)
	moving("menu")
	pickLine(t, r, "New Folder Inside")
	moving("new")
	typeText("Customer A")
	pressKey(gi.KeyEnter, 0)
	moving("taken")
	pressKey(gi.KeyEscape, 0)
	moving("given-up")
	at := railRow(t, r, "folder:h", 0.5)
	railClick(at, gi.ButtonPrimary, 1)
	railClick(at, gi.ButtonPrimary, 2)
	moving("rename")
	pressKey(gi.KeyEscape, 0)
	settle()
	drag(railRow(t, r, "folder:h", 0.5), railRow(t, r, "folder:a", 0.1))
	moving("drag")
	lastWindow.Input(gi.PointerUp{Pos: railRow(t, r, "folder:a", 0.1), Button: gi.ButtonPrimary, Time: time.Now()})
	moving("dropped")
	// Out of its folder, in its place: its row glides out
	r.tree.SetCursor("folder:a", lastUI)
	lastWindow.Input(gi.KeyPress{Key: gi.KeyLeft, Mods: gi.ModAlt, Time: time.Now()})
	moving("out")
}

// typeKey presses a key that types s, as a keyboard does: the press, then its text.
func typeKey(k gi.Key, s string) {
	lastWindow.Input(gi.KeyPress{Key: k, Typed: true, Time: time.Now()})
	lastWindow.Input(gi.TextInput{Text: s})
	frames(2)
}

// N makes a folder with nothing typed in its name yet.
func TestNTypesNoLetterInTheName(t *testing.T) {
	_, r, _ := railStage(t)
	lastUI.Focus(r.tree)
	r.tree.SetCursor("folder:w", lastUI)
	typeKey(gi.KeyN, "n")
	if r.fresh == nil || r.fresh.parent != "w" {
		t.Fatalf("N makes %+v", r.fresh)
	}
	drain()
	// Held down, it types none either
	for range 3 {
		lastWindow.Input(gi.KeyPress{Key: gi.KeyN, Typed: true, Repeat: true, Time: time.Now()})
		lastWindow.Input(gi.TextInput{Text: "n"})
		frames(2)
	}
	// An n in the name is an n
	typeKey(gi.KeyN, "n")
	typeText("X")
	pressKey(gi.KeyEnter, 0)
	if in, ok := nextIntentOr().(app.NewMachineFolder); !ok || in.Name != "nX" {
		t.Fatalf("it sent %#v", in)
	}
}

// A folder not made after all, given up or refused, has the cursor back where it was asked for, so Delete or another N
// is about that folder.
func TestTheCursorGoesBackFromAFolderNotMade(t *testing.T) {
	for _, from := range []widget.Key{"folder:w", "folder:a", railAll} {
		for _, refused := range []bool{false, true} {
			_, r, publish := railStage(t)
			lastUI.Focus(r.tree)
			r.tree.SetCursor(from, lastUI)
			typeKey(gi.KeyN, "n")
			if refused {
				typeText("x")
				pressKey(gi.KeyEnter, 0)
				st := folderState()
				st.FolderRefused = r.fresh.id
				publish(st)
			} else {
				pressKey(gi.KeyEscape, 0)
			}
			frames(20)
			if cur, _ := r.tree.Cursor(); cur != from || r.fresh != nil {
				t.Fatalf("asked for on %s, refused %v, the cursor is on %s", from, refused, cur)
			}
		}
	}
}

// The Machines pane left behind another tab while a folder is named or made leaves no row, and nothing breaks as its
// wait ends.
func TestLeavingThePaneWhileAFolderIsMade(t *testing.T) {
	for _, name := range []string{"", "abc"} {
		_, r, publish := railStage(t)
		lastUI.Focus(r.tree)
		r.tree.SetCursor(railAll, lastUI)
		typeKey(gi.KeyN, "n")
		key := r.fresh.key()
		if name != "" {
			typeText(name)
		}
		st := folderState()
		st.Panes = append(slices.Clone(st.Panes), app.Pane{ID: "f9", Title: "home", Kind: app.KindFileManager})
		st.Layout, st.Focus = boxLayout(&app.Box{Pane: "f9"}), "f9"
		publish(st)
		settle()
		// Past freshWait
		for range 60 {
			lastWindow.Frame(100 * time.Millisecond)
		}
		publish(folderState())
		settle()
		if r.fresh != nil || slices.Contains(r.keys, key) || r.tree.Renaming() != "" {
			t.Fatalf("named %q, back, the rail has %q, being made %+v", name, r.keys, r.fresh)
		}
	}
}

// A folder the program refuses has its row go as it says so, and the next can be made.
func TestARefusedFolderGoesAtOnce(t *testing.T) {
	_, r, publish := railStage(t)
	r.newFolder("", lastUI)
	frames(2)
	typeText("x")
	pressKey(gi.KeyEnter, 0)
	key := r.fresh.key()
	st := folderState()
	st.FolderRefused = r.fresh.id
	publish(st)
	if r.fresh != nil || slices.Contains(r.keys, key) {
		t.Fatalf("refused, the rail has %q", r.keys)
	}
	r.newFolder("", lastUI)
	if r.fresh == nil || r.tree.Renaming() != r.fresh.key() {
		t.Fatal("the next is not made")
	}
}

// Delete held down removes the one folder, and the cursor goes to the row that takes its place.
func TestDeleteHeldRemovesOneFolder(t *testing.T) {
	_, r, publish := railStage(t)
	lastUI.Focus(r.tree)
	r.tree.SetCursor("folder:a", lastUI)
	drain()
	pressKey(gi.KeyDelete, 0)
	if in := nextIntentOr(); in != (app.RemoveMachineFolder{ID: "a"}) {
		t.Fatalf("Delete sent %#v", in)
	}
	st := folderState()
	st.MachineFolders.Folders = slices.DeleteFunc(slices.Clone(st.MachineFolders.Folders), func(d settings.MachineFolder) bool { return d.ID == "a" })
	next := r.keys[slices.Index(r.keys, "folder:a")+1]
	publish(st)
	if cur, _ := r.tree.Cursor(); cur != next {
		t.Fatalf("the cursor went to %s, not %s", cur, next)
	}
	drain()
	lastWindow.Input(gi.KeyPress{Key: gi.KeyDelete, Repeat: true, Time: time.Now()})
	frames(2)
	if in := nextIntentOr(); in != nil {
		t.Fatalf("held on, Delete sent %#v", in)
	}
}
