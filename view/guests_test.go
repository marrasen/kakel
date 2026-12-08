package view

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/internal/sessiontest"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/settings"
	"github.com/marrasen/kakel/vt"
)

// guestStage is a window of two terminals, whose guests are as guests
// says.
func guestStage(t *testing.T, guests map[string]app.PaneGuests) (win *Window, st app.State, publish func(app.State)) {
	t.Helper()
	// Panes 375 wide: narrow enough that a screen larger than one fits
	// its width, and leaves room below for whose size it is.
	win, sh, publish := windowStageOf(t, geom.Sz(750, 700))
	quiet := screen.Hooks{Output: func() {}, Title: func(string) {}, Exit: func() {}, Clipboard: func(string) {}}
	for _, id := range []string{"p1", "p2"} {
		sh.Set(id, screen.Open(sessiontest.New(), vt.DefaultPalette(), quiet))
		t.Cleanup(func() { _ = sh.Get(id).T.Close() })
	}
	st = app.State{Panes: []app.Pane{{ID: "p1", Title: "one"}, {ID: "p2", Title: "two"}},
		Focus: "p1", Marks: look.MarksOf(vt.DefaultPalette()),
		Layout: boxLayout(&app.Box{ID: "s", Share: 0.5, A: &app.Box{Pane: "p1"}, B: &app.Box{Pane: "p2"}}), Guests: guests,
		Serving: app.Serving{Relays: testRelays}}
	publish(st)
	settle()
	return win, st, publish
}

// in is a guest of a share in pane id, who sees the others too.
func in(name, id string, sees ...string) map[string]app.PaneGuests {
	out := map[string]app.PaneGuests{id: {Sees: true, In: []string{name}}}
	for _, s := range sees {
		if s != id {
			out[s] = app.PaneGuests{Sees: true}
		}
	}
	return out
}

// sentIntents are the intents the window has sent, taken away.
func sentIntents() []gunim.Intent {
	var out []gunim.Intent
	for len(lastWindow.Client().Intents()) > 0 {
		out = append(out, (<-lastWindow.Client().Intents()).Intent)
	}
	return out
}

// guestRings counts the rings drawn round panes in the guest's colour,
// and how strong the strongest is.
func guestRings() (n int, most uint8) {
	c := look.Guest.Get(lastUI.Theme())
	for _, op := range lastWindow.Offscreen().Ops() {
		if r, ok := op.(*paint.RRectOp); ok && r.Stroke.Width == markWidth && r.Stroke.Color.R == c.R && r.Stroke.Color.G == c.G && r.Stroke.Color.B == c.B {
			n++
			most = max(most, r.Stroke.Color.A)
		}
	}
	return n, most
}

// Each pane a guest of a share sees has a ring, which fades in and out,
// and the one the guest is in has a brighter one, and the guest's name
// on its tab.
func TestAPaneSaysWhichGuestIsInIt(t *testing.T) {
	win, st, publish := guestStage(t, nil)
	if n, _ := guestRings(); n != 0 {
		t.Fatal("with no guest the panes are ringed")
	}
	st.Guests = in("Bob", "p1", "p2")
	publish(st)
	_, early := guestRings()
	settle()
	n, late := guestRings()
	if n != 2 || early >= late {
		t.Errorf("there are %d rings, as strong as %d at first and %d after", n, early, late)
	}
	named := func(id string) string { return win.tabFace(id).Badge }
	// drawn is how wide pane id's tab is: its badge has room in it.
	drawn := func(id string) float32 {
		r, _ := win.dock.TabRect(id)
		return r.Size().W
	}
	if named("p1") != "Bob" || named("p2") != "" {
		t.Errorf("p1's tab has %q, and p2's %q", named("p1"), named("p2"))
	}
	with, without := drawn("p1"), drawn("p2")
	// Elsewhere, the name goes along.
	st.Guests = in("Bob", "p2", "p1")
	publish(st)
	settle()
	if named("p1") != "" || named("p2") != "Bob" {
		t.Error("the name stayed where the guest was")
	}
	if drawn("p1") >= with || drawn("p2") <= without {
		t.Errorf("the tabs went from %v and %v to %v and %v", with, without, drawn("p1"), drawn("p2"))
	}
	// Two are both named.
	st.Guests = map[string]app.PaneGuests{"p2": {Sees: true, In: []string{"Bob", "Eve"}}}
	publish(st)
	if got := named("p2"); !strings.Contains(got, "Bob") || got == "Bob" {
		t.Errorf("with two in it, p2's tab has %q", got)
	}
	st.Guests = nil
	publish(st)
	settle()
	if n, _ := guestRings(); n != 0 || win.glowing || named("p2") != "" {
		t.Error("with nobody there the panes are ringed, or named")
	}
}

// liveShare is a share on now, of window win, with guests in it.
func liveShare(id, name string, win int, guests ...app.Guest) app.ShareState {
	return app.ShareState{Live: true, In: guests, Share: settings.Share{ID: id, Name: name, On: true,
		What: settings.ShareWhat{Items: []settings.ShareItem{{Kind: settings.ItemWindow, ID: strconv.Itoa(win)}}}}}
}

// A chip grows in, and one that says something else comes as the one
// before goes, so nothing on the bar jumps.
func TestBarChipsComeAndGoOverFrames(t *testing.T) {
	win, st, publish := guestStage(t, nil)
	var widths []float32
	measure := func(n int) {
		for range n {
			lastWindow.Frame(time.Second / 60)
			widths = append(widths, win.chips.wide)
		}
	}
	steps := func(what string) {
		t.Helper()
		for i := 1; i < len(widths); i++ {
			if d := widths[i] - widths[i-1]; d > 40 || d < -40 {
				t.Errorf("%s, the chips went from %v to %v wide in a frame", what, widths[i-1], widths[i])
			}
		}
		widths = nil
	}
	st.Sharing.Shares = []app.ShareState{liveShare("s1", `Window "one"`, win.winID)}
	if err := lastWindow.Client().Publish(app.WindowTopic, st); err != nil {
		t.Fatal(err)
	}
	measure(60)
	if last := widths[len(widths)-1]; last < 40 {
		t.Fatalf("the chip is %v wide", last)
	}
	steps("coming")
	st.Sharing.Shares = []app.ShareState{liveShare("s1", `Window "one" for Bartholomew`, win.winID)}
	if err := lastWindow.Client().Publish(app.WindowTopic, st); err != nil {
		t.Fatal(err)
	}
	measure(60)
	steps("saying something else")
	st.Sharing.Shares = nil
	if err := lastWindow.Client().Publish(app.WindowTopic, st); err != nil {
		t.Fatal(err)
	}
	measure(60)
	if last := widths[len(widths)-1]; last != 0 {
		t.Errorf("gone, the chips are %v wide", last)
	}
	steps("going")
	publish(st)
}

// On a bar with little room the chip of a share somebody asks to join
// stays, cut, where the rest make way.
func TestAGuestWhoAsksIsSaidOnANarrowBar(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(480, 400))
	st := splitTabs()
	st.Layout = boxLayout(&app.Box{ID: "s1", Share: 0.5, A: &app.Box{Pane: "p1"}, B: &app.Box{Pane: "p2"}})
	st.Serving = app.Serving{On: true}
	st.Sharing.Shares = []app.ShareState{liveShare("s1", "Bartholomew of the Long Name", win.winID, app.Guest{ID: "g1", Name: "Bob", Waiting: true})}
	publish(st)
	settle()
	if !win.chips.limited {
		t.Fatal("the bar has room enough")
	}
	shown := map[string]float32{}
	for _, s := range win.chips.order {
		shown[s.text] = s.on.Value()
		if s.must && (s.box.Size().W < 40 || s.box.Max.X > win.chips.room+2*chipLeast) {
			t.Errorf("the chip is at %v, of %v", s.box, win.chips.room)
		}
	}
	if win.chips.on.Value() < 0.99 || shown["Bartholomew of the Long Name"] < 0.99 || shown[settings.EverythingName] > 0.01 {
		t.Errorf("the chips show %v, the bar %v", shown, win.chips.on.Value())
	}
}

// However fast the chips change, the one that says something now is
// there.
func TestAChipThatComesIsNeverLeftOut(t *testing.T) {
	b := newChipBar()
	for i := range 3 * mostChips {
		text := strings.Repeat("x", i+1)
		b.show([]chip{{text: text}, {text: "stays"}})
		var got []string
		for _, c := range b.shown() {
			got = append(got, c.text)
		}
		if !slices.Equal(got, []string{text, "stays"}) {
			t.Fatalf("after %d changes the bar has %q", i, got)
		}
	}
}

// Share This Window asks for a share of this window. Stop Sharing Window
// asks for this window's shares to be turned off, and is there to choose
// while one is on.
func TestShareAndStopSharingWindow(t *testing.T) {
	win, st, publish := guestStage(t, nil)
	sentIntents()
	win.run("share.link", lastUI)
	if got := sentIntents(); !slices.Contains(got, gunim.Intent(app.ShareThisWindow{Window: win.winID})) {
		t.Errorf("Share This Window sent %+v", got)
	}
	if win.applies("share.stop") {
		t.Error("a window not shared can be stopped being")
	}
	st.Sharing.Shares = []app.ShareState{liveShare("s1", "Pairing", win.winID+1)}
	publish(st)
	if win.applies("share.stop") {
		t.Error("a share of another window stops this one")
	}
	st.Sharing.Shares = []app.ShareState{liveShare("s1", "Pairing", win.winID)}
	publish(st)
	if !win.applies("share.stop") {
		t.Error("a window shared cannot be stopped being")
	}
	win.run("share.stop", lastUI)
	if got := sentIntents(); !slices.Contains(got, gunim.Intent(app.StopSharingWindow{Window: win.winID})) {
		t.Errorf("Stop Sharing Window sent %+v", got)
	}
}

// A window says how large its panes are laid out, and a terminal's cell,
// and again as it is resized: a guest lays the panes out as large.
func TestAWindowSaysHowLargeItsPanesAre(t *testing.T) {
	win, _, _ := guestStage(t, in("Bob", "p1"))
	said := func() app.StageSized {
		t.Helper()
		var last app.StageSized
		for _, in := range sentIntents() {
			if in, ok := in.(app.StageSized); ok {
				last = in
			}
		}
		return last
	}
	check := func(got app.StageSized) {
		t.Helper()
		d, ok := lastUI.Bounds(win.dock)
		if !ok || got.Dock != d.Size() || got.Dock.W != lastWindow.Offscreen().Size().W {
			t.Errorf("the window said its dock is %v, and it is %v", got.Dock, d.Size())
		}
		if cell := win.terms["p1"].Cells().CellSize(); got.Cell != cell || cell.W <= 0 || cell.H <= 0 {
			t.Errorf("the window said a cell is %v, and it is %v", got.Cell, cell)
		}
	}
	check(said())
	lastWindow.Offscreen().Resize(geom.Sz(700, 500))
	settle()
	got := said()
	if got.Dock.W != 700 {
		t.Fatalf("resized, the window said its dock is %v", got.Dock)
	}
	check(got)
}

// Stop Sharing Window asks first when a share of this window gives
// other windows too, naming them, and stops it only once told to.
func TestStopSharingWindowAsksWhenOtherWindowsStopToo(t *testing.T) {
	win, st, publish := guestStage(t, nil)
	sh := liveShare("s1", "Work", win.winID)
	sh.What.Items = append(sh.What.Items, settings.ShareItem{Kind: settings.ItemWindow, ID: strconv.Itoa(win.winID + 1)},
		settings.ShareItem{Kind: settings.ItemPane, ID: "p9"})
	st.Sharing.Shares = []app.ShareState{sh}
	st.Sharing.Windows = []app.PickWindow{{N: win.winID + 1, Title: "Window 2: htop"}, {N: win.winID + 2, Title: "Window 3: logs", Panes: []app.PickPane{{ID: "p9"}}}}
	publish(st)
	sentIntents()
	win.run("share.stop", lastUI)
	if got := sentIntents(); slices.Contains(got, gunim.Intent(app.StopSharingWindow{Window: win.winID})) {
		t.Fatal("stopped without asking")
	}
	d := win.dialog
	if d == nil {
		t.Fatal("nothing was asked")
	}
	body, _ := d.Body.(*widget.Label)
	if d.Title != "Stop sharing other windows too?" || body == nil ||
		!strings.HasPrefix(body.Text, `"Work" also gives Window 2: htop and Window 3: logs. Stopping turns the whole share off, so those windows stop being shared too.`) {
		t.Fatalf("asked %q: %+v", d.Title, d.Body)
	}
	d.OnAccept(lastUI)
	if got := sentIntents(); !slices.Contains(got, gunim.Intent(app.StopSharingWindow{Window: win.winID})) {
		t.Errorf("told to stop, it sent %+v", got)
	}
}

// A share of this window that gives a folder too asks first as well,
// naming the folder; one that gives only this window and its own panes
// stops at once.
func TestStopSharingWindowAsksWhenAFolderStopsToo(t *testing.T) {
	win, st, publish := guestStage(t, nil)
	sh := liveShare("s1", "Pairing", win.winID)
	sh.What.Items = append(sh.What.Items, settings.ShareItem{Kind: settings.ItemFolder, Path: "/home/me/Reports"})
	st.Sharing.Shares = []app.ShareState{sh}
	publish(st)
	sentIntents()
	win.run("share.stop", lastUI)
	if got := sentIntents(); slices.Contains(got, gunim.Intent(app.StopSharingWindow{Window: win.winID})) {
		t.Fatal("stopped without asking")
	}
	d := win.dialog
	if d == nil {
		t.Fatal("nothing was asked")
	}
	body, _ := d.Body.(*widget.Label)
	if d.Title != "Stop sharing more than this window?" || body == nil ||
		!strings.HasPrefix(body.Text, `"Pairing" also gives folder "Reports". Stopping turns the whole share off, so that stops being shared too.`) {
		t.Fatalf("asked %q: %+v", d.Title, d.Body)
	}
	d.OnAccept(lastUI)
	if got := sentIntents(); !slices.Contains(got, gunim.Intent(app.StopSharingWindow{Window: win.winID})) {
		t.Errorf("told to stop, it sent %+v", got)
	}

	// Only this window: no question.
	if title, text := stopSharingAsk(app.Sharing{Shares: []app.ShareState{liveShare("s1", "Pairing", win.winID)}}, win.winID); title != "" || text != "" {
		t.Errorf("a share of this window alone asks %q: %q", title, text)
	}
}
