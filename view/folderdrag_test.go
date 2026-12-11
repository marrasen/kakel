package view

import (
	"slices"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/settings"
)

// What a drop does, by what is dragged and where to: a server into a folder, out of one, or where it is; a folder
// into another, to the top level, into itself, or where it is.
func TestWhatADropIntoAFolderDoes(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1400, 900))
	st := folderState()
	// Another customer a, at the top level, and Old, in Home.
	st.MachineFolders.Folders = append(slices.Clone(st.MachineFolders.Folders),
		settings.MachineFolder{ID: "x", Name: "customer a"}, settings.MachineFolder{ID: "o", Name: "Old", Parent: "h"})
	publish(st)
	settle()
	for _, c := range []struct {
		data       any
		to, text   string
		refused    bool
		mine       bool
		wantFolder string
	}{
		{machineDrag{"s5"}, "h", "Move to Home", false, true, "h"},
		{machineDrag{"s1"}, "", "Move out of Work › Customer A", false, true, ""},
		{machineDrag{"s1"}, "a", "In Work › Customer A already", true, true, ""},
		{machineDrag{"s5"}, "", "Not in a folder already", true, true, ""},
		{machineDrag{"nope"}, "h", "", false, false, ""},
		{folderDrag{"h"}, "a", "Move to Work › Customer A", false, true, "a"},
		{folderDrag{"o"}, "", "Move to Top Level", false, true, ""},
		{folderDrag{"w"}, "a", "A folder cannot contain itself", true, true, ""},
		{folderDrag{"w"}, "w", "A folder cannot contain itself", true, true, ""},
		{folderDrag{"a"}, "w", "In Work already", true, true, ""},
		{folderDrag{"h"}, "", "At the top level already", true, true, ""},
		{folderDrag{"x"}, "w", "Work has a folder called Customer A already", true, true, ""},
		{folderDrag{"a"}, "", "A folder called customer a is at the top level already", true, true, ""},
		{"text", "h", "", false, false, ""},
	} {
		hint, in, mine := win.dropInto(c.data, c.to)
		if mine != c.mine {
			t.Errorf("%v into %q: mine %v", c.data, c.to, mine)
			continue
		}
		if !mine {
			continue
		}
		if hint.Text != c.text || (hint.Effect == widget.DropRefused) != c.refused || (in == nil) != c.refused {
			t.Errorf("%v into %q: %+v, %#v", c.data, c.to, hint, in)
		}
	}
}

// drag presses on from, moves past the slop, and carries the drag to to, a frame at a time.
func drag(from, to geom.Point) {
	lastWindow.Input(gi.PointerMove{Pos: from, Time: time.Now()})
	lastWindow.Input(gi.PointerDown{Pos: from, Button: gi.ButtonPrimary, Clicks: 1, Time: time.Now()})
	lastWindow.Input(gi.PointerMove{Pos: from.Add(geom.Pt(12, 4)), Time: time.Now()})
	frames(1)
	lastWindow.Input(gi.PointerMove{Pos: to, Time: time.Now()})
}

// centre is the middle of n, in the window's space.
func centre(t *testing.T, n gunim.Node) geom.Point {
	t.Helper()
	b, ok := lastUI.Bounds(n)
	if !ok {
		t.Fatalf("%T is not laid out", n)
	}
	return b.Center()
}

// A card dragged onto a folder's heading dims while it is away, the folder's group rings, a frame at a time, and the
// drop files the server there.
func TestACardDraggedOntoAFolder(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1400, 900))
	publish(folderState())
	settle()
	drain()
	pi, home := win.cards.cards["s5"], win.cards.heads["folder:h"]
	at := centre(t, pi.head)
	drag(geom.Pt(at.X-40, at.Y), centre(t, home))
	ring := 0.0
	for f := range 20 {
		frames(1)
		v := float64(min(home.drop.Value(), 1))
		if f == 0 && v >= 1 {
			t.Fatal("Home rang at once, with no fade")
		}
		if v < ring-0.001 {
			t.Fatalf("frame %d: Home's ring fell from %v to %v", f, ring, v)
		}
		ring = v
	}
	if ring < 0.99 || pi.away.Value() < 0.99 {
		t.Fatalf("Home rings %v and pi is away %v", ring, pi.away.Value())
	}
	if v := win.cards.heads["folder:w"].drop.Value(); v != 0 {
		t.Fatalf("Work rings %v", v)
	}
	lastWindow.Input(gi.PointerUp{Pos: centre(t, home), Button: gi.ButtonPrimary, Time: time.Now()})
	in := nextIntentPast(t)
	if f, ok := in.(app.FileMachines); !ok || f.Folder != "h" || !slices.Equal(f.Machines, []machines.ID{"s5"}) {
		t.Fatalf("the drop sent %#v", in)
	}
	settle()
	if home.drop.Value() > 0.01 || pi.away.Value() > 0.01 {
		t.Fatalf("after the drop Home rings %v and pi is away %v", home.drop.Value(), pi.away.Value())
	}
}

// A folder dragged into a folder inside it rings nothing, and its drop sends nothing; a press let go where it was
// pressed still shuts the folder.
func TestAFolderDraggedIntoItselfIsRefused(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1400, 900))
	publish(folderState())
	settle()
	drain()
	work, a := win.cards.heads["folder:w"], win.cards.heads["folder:a"]
	drag(centre(t, work), centre(t, a))
	frames(20)
	if a.drop.Value() != 0 || work.drop.Value() != 0 {
		t.Fatalf("Customer A rings %v and Work %v", a.drop.Value(), work.drop.Value())
	}
	if work.away.Value() < 0.99 {
		t.Fatalf("Work is away %v while dragged", work.away.Value())
	}
	lastWindow.Input(gi.PointerUp{Pos: centre(t, a), Button: gi.ButtonPrimary, Time: time.Now()})
	settle()
	for len(lastWindow.Client().Intents()) > 0 {
		in := (<-lastWindow.Client().Intents()).Intent
		switch in.(type) {
		case app.MoveMachineFolder, app.ShutMachineFolder:
			t.Fatalf("the refused drop sent %#v", in)
		}
	}
	click(centre(t, work), gi.ButtonPrimary)
	if in := nextIntentPast(t); in != (app.ShutMachineFolder{ID: "w", Shut: true}) {
		t.Fatalf("a click on Work sent %#v", in)
	}
}

// A card dragged onto a folder's row on the rail files the server there.
func TestACardDraggedOntoTheRail(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1400, 900))
	publish(folderState())
	settle()
	drain()
	rail := win.serversView.rail
	tree, ok := lastUI.Bounds(rail.tree)
	if !ok {
		t.Fatal("the rail is not laid out")
	}
	rowH := widget.TreeRowHeight.Get(lastUI.Theme())
	row := func(key widget.Key) geom.Point {
		return geom.Pt(tree.Min.X+60, tree.Min.Y+rowH*float32(slices.Index(rail.keys, key))+rowH/2)
	}
	at := centre(t, win.cards.cards["s5"].head)
	drag(geom.Pt(at.X-40, at.Y), row("folder:w"))
	frames(20)
	lastWindow.Input(gi.PointerUp{Pos: row("folder:w"), Button: gi.ButtonPrimary, Time: time.Now()})
	in := nextIntentPast(t)
	if f, ok := in.(app.FileMachines); !ok || f.Folder != "w" || !slices.Equal(f.Machines, []machines.ID{"s5"}) {
		t.Fatalf("the drop on Work's row sent %#v", in)
	}
}
