package view

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/serve"
)

// grouped is the Machines pane's rows for st, put under their windows, as the window makes them.
func grouped(st app.State) []sideItem {
	rows := sidebarRows(st.AllPanes, st.Tunnels, app.Share{}, st.Windows, nil, nil)
	rows = windowGroups(rows, st, func(m machines.ID) string { return string(m) })
	return windowNotes(rows, st.AllPanes, st.Window)
}

// keysOf are the rows' keys, each a step in for each step of depth.
func keysOf(rows []sideItem) []string {
	var out []string
	for _, r := range rows {
		out = append(out, strings.Repeat("  ", r.depth)+r.key)
	}
	return out
}

// With every tab in one window, a card lists them as before, with no row for the window.
func TestOneWindowPutsNoWindowOnTheCards(t *testing.T) {
	st := app.State{Window: 1, AllPanes: []app.Pane{
		{ID: "p1", Title: "one", Window: 1},
		{ID: "p2", Title: "two", Window: 1, Machine: "srv"},
	}}
	want := []string{"machine:", "p1", "machine:srv", "p2"}
	if got := keysOf(grouped(st)); !slices.Equal(got, want) {
		t.Fatalf("the rows are\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// With tabs in two windows, each card lists its tabs under the window they are in, this one first, and a tunnel after.
func TestTheCardsGroupTabsByTheirWindow(t *testing.T) {
	st := app.State{Window: 2, AllPanes: []app.Pane{
		{ID: "p1", Title: "one", Window: 1},
		{ID: "p2", Title: "two", Window: 2},
		{ID: "p3", Title: "three", Window: 1},
		{ID: "s1", Title: "srv", Window: 1, Machine: "srv"},
	}, Tunnels: []app.Tunnel{{ID: "t1", Machine: "srv", Live: true}}}
	rows := grouped(st)
	want := []string{
		"machine:",
		"group:machine::here:2", "  p2",
		"group:machine::here:1", "  p1", "  p3",
		"machine:srv",
		"group:machine:srv:here:1", "  s1",
		"tunnel:t1",
	}
	if got := keysOf(rows); !slices.Equal(got, want) {
		t.Fatalf("the rows are\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, r := range rows {
		switch {
		case r.key == "group:machine::here:2" && (r.text != "This window" || r.kind != "window" || r.click != app.ShowWindow{Window: 2}):
			t.Fatalf("this window's row is %+v", r)
		case r.key == "group:machine::here:1" && (r.text != "Window 1" || r.click != app.ShowWindow{Window: 1}):
			t.Fatalf("the other window's row is %+v", r)
		case r.key == "p1" && r.note != "":
			// The window's row says where it is.
			t.Fatalf("a tab under its window says %q", r.note)
		}
	}
}

// The tabs of a window a kakel of the user's own keeps stand under that window, with its own picture, whether they
// are shown here or not; a tab here in no window there stands under its window here.
func TestTabsKeptThereGroupUnderTheirWindowThere(t *testing.T) {
	st := app.State{Window: 1,
		AllPanes: []app.Pane{
			{ID: "p1", Title: "kept", Window: 2, Machine: "desk"},
			{ID: "p2", Title: "loose", Window: 1, Machine: "desk"},
		},
		Windows: []app.RemoteWindow{{Name: "desk",
			Open: []serve.Open{{ID: "o2", Label: "top"}, {ID: "o3", Label: "logs"}},
			Windows: []app.ServerWindow{
				{Window: 7, Title: "Window 1", Tabs: []string{"o1", "o2"}, Panes: []string{"p1"}},
				{Window: 9, Title: "build", Tabs: []string{"o3"}},
			}}},
	}
	rows := grouped(st)
	want := []string{
		"machine:",
		"machine:desk",
		"group:machine:desk:kept:desk:7", "  p1", "  window:desk:o2",
		"group:machine:desk:kept:desk:9", "  window:desk:o3",
		"group:machine:desk:here:1", "  p2",
	}
	if got := keysOf(rows); !slices.Equal(got, want) {
		t.Fatalf("the rows are\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	at := func(key string) sideItem {
		i := slices.IndexFunc(rows, func(r sideItem) bool { return r.key == key })
		return rows[i]
	}
	if r := at("group:machine:desk:kept:desk:7"); r.text != "Window 1" || r.kind != "keptwindow" || r.note != "kept on desk" ||
		r.click != (app.OpenServerWindow{Machine: "desk", Window: 7}) {
		t.Fatalf("the window kept there is %+v", r)
	}
	if r := at("p1"); r.note != "another window" {
		// Under the window there, it still says it is in another window here.
		t.Fatalf("a tab kept there, in another window here, says %q", r.note)
	}
}

// A tab moved to another window slides to its new place on the card, under that window's row growing in.
func TestATabMovedToAnotherWindowSlides(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1100, 600))
	terms := []app.Pane{{ID: "t1", Title: "one", Kind: app.KindTerminal}, {ID: "t2", Title: "two", Kind: app.KindTerminal}}
	all := func(second int) []app.Pane {
		return []app.Pane{{ID: "ps", Kind: app.KindServers, Window: 1}, {ID: "t1", Title: "one", Window: 1}, {ID: "t2", Title: "two", Window: second}}
	}
	publish(withServers(app.State{Window: 1, Focus: "ps", Panes: terms, AllPanes: all(1)}))
	settle()
	row := func(key string) *sideRow {
		t.Helper()
		r, ok := win.cards.row(widget.Key(key))
		if !ok {
			t.Fatalf("no row %s in %v", key, win.cards.keys())
		}
		return r
	}
	if _, ok := win.cards.row("group:machine::here:1"); ok {
		t.Fatal("with one window, the card has a row for it")
	}
	two := row("t2")
	publish(withServers(app.State{Window: 1, Focus: "ps", Panes: terms, AllPanes: all(2)}))
	lastWindow.Frame(time.Second / 60)
	head := row("group:machine::here:2")
	if head.grown() >= 1 || two.slide.Value() == 0 && two.indent.Value() == float32(depthStep) {
		t.Fatalf("the second window's row stood whole at once (grown %v), or the tab jumped (slide %v, indent %v)",
			head.grown(), two.slide.Value(), two.indent.Value())
	}
	settle()
	if head.grown() != 1 || two.slide.Value() != 0 || two.indent.Value() != float32(depthStep) {
		t.Fatalf("settled, the window's row has grown %v and the tab stands %v off its place, %v in",
			head.grown(), two.slide.Value(), two.indent.Value())
	}
}

// TestShotsWindowGroups writes the Machines pane with a kakel of the user's own keeping a window, then a tab moved to
// another window here, settled and as it moves, with KAKEL_SHOTS naming the folder.
func TestShotsWindowGroups(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	_, _, publish := windowStageOf(t, geom.Sz(1000, 640))
	state := func(second int) app.State {
		st := withServers(app.State{Window: 1, Focus: "ps", Panes: []app.Pane{
			{ID: "t1", Title: "~/src/kakel", Kind: app.KindTerminal},
			{ID: "t2", Title: "htop", Kind: app.KindTerminal},
			{ID: "k1", Title: "marcusj@one-of-nine: ~", Kind: app.KindTerminal, Machine: "nine"},
		}})
		st.AllPanes = []app.Pane{{ID: "ps", Kind: app.KindServers, Window: 1},
			{ID: "t1", Title: "~/src/kakel", Kind: app.KindTerminal, Window: 1},
			{ID: "t2", Title: "htop", Kind: app.KindTerminal, Window: second},
			{ID: "k1", Title: "marcusj@one-of-nine: ~", Kind: app.KindTerminal, Machine: "nine", Window: 1}}
		st.Machines = []machines.Info{{ID: "nine", Name: "One of Nine", Since: time.Now().Add(-time.Hour)}}
		st.Windows = []app.RemoteWindow{{Name: "nine", Addr: "localhost:2222",
			Open: []serve.Open{{ID: "o2", Label: "marcusj@one-of-nine: ~/src", Cols: 80, Rows: 24}, {ID: "o3", Label: "tail -f build.log", Cols: 80, Rows: 24}},
			Windows: []app.ServerWindow{
				{Window: 1, Title: "Window 1", Here: true, Tabs: []string{"o1", "o2"}, Panes: []string{"k1"}},
				{Window: 2, Title: "build", Tabs: []string{"o3"}},
			}}}
		return st
	}
	publish(state(1))
	settle()
	shot("groups-one-window")
	publish(state(2))
	for i := 1; i <= 4; i++ {
		frames(3)
		shot("groups-moving-" + strconv.Itoa(i))
	}
	settle()
	shot("groups-two-windows")
}
