package view

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"
)

// A click meant for one of a card's buttons never lands on the status switch, which ends the connection, as the
// switch comes there by itself (#560). A card's buttons make room for one that comes, and close up after one that
// goes, and none lies on another.

// comingBack is a window of the given width whose desktop kakel is being connected to again, a tab waiting for it,
// with the state that publishes it connected.
func comingBack(t *testing.T, width float32) (win *Window, publish func(app.State), dialing, connected app.State) {
	now := time.Now()
	win, _, publish = windowStageOf(t, geom.Sz(width, 700))
	id := machines.NetID("d2")
	dialing = kakelsState(now)
	dialing.Panes = append(dialing.Panes, app.Pane{ID: "t2", Title: "bash", Kind: app.KindTerminal, Machine: id, Reconnecting: true})
	dialing.Dialing = []machines.ID{id}
	connected = kakelsState(now)
	connected.Panes = append(connected.Panes, app.Pane{ID: "t2", Title: "bash", Kind: app.KindTerminal, Machine: id})
	connected.Connected = []machines.ID{id}
	connected.Machines = []machines.Info{{ID: id, Name: "desktop-win", Window: true, Since: now}}
	connected.Windows = []app.RemoteWindow{{Name: id}}
	publish(dialing)
	settle()
	return win, publish, dialing, connected
}

// waitOutHold waits out the moment the switch takes no click, by the clock it keeps it by, which runs on while no frame is
// drawn.
func waitOutHold() { time.Sleep(switchSoon + 50*time.Millisecond) }

// disconnects reports whether intents, or a dialog open, would end the connection to the desktop.
func disconnects(win *Window, intents []gunim.Intent) bool {
	for _, in := range intents {
		if d, ok := in.(app.Disconnect); ok && d.Machine == machines.NetID("d2") {
			return true
		}
	}
	return win.dialog != nil
}

// On a compact card the buttons stand right to left, and the Settings and Files buttons that come with the connection
// put the status switch where Open Window stood. The switch moves there as their room opens, and takes no click on its
// way and for a moment after: a click on the spot all that while opens the window, or does nothing, and never
// disconnects.
func TestTheSwitchThatComesWhereOpenWindowStoodTakesNoClickAtFirst(t *testing.T) {
	win, publish, _, connected := comingBack(t, 400)
	if !win.cards.compact {
		t.Fatal("the cards are not compact, so this shows nothing")
	}
	head := win.cards.cards[machines.NetID("d2")].head
	opens, _ := lastUI.Bounds(head.chips[chipTerminal])
	from, _ := lastUI.Bounds(head.conn.sw)
	// Its right half, where the switch comes to stand
	spot := geom.Pt(opens.Max.X-6, opens.Center().Y)
	waitOutHold()
	drainIntents()
	publish(connected)
	places := map[float32]bool{}
	for f := 0; f < 40; f++ {
		at, _ := lastUI.Bounds(head.conn.sw)
		places[at.Min.X] = true
		clickAt(spot)
		if sent := sentIntents(); disconnects(win, sent) {
			t.Fatalf("%d frames after the kakel connected, a click where Open Window stood sent %#v, or asked to disconnect: %v",
				f+3, sent, win.dialog != nil)
		}
		frames(1)
	}
	if len(places) < 5 {
		t.Errorf("the switch stood at %d places on its way, from %v: it jumped", len(places), from.Min.X)
	}
	settle()
	settled, _ := lastUI.Bounds(head.conn.sw)
	if !settled.Contains(spot) {
		t.Fatalf("settled at %v, the switch stands off where Open Window stood, %v, so this shows nothing", settled, spot)
	}
	// Once it has stood there a moment, it is the switch, and a click on it asks to disconnect
	waitOutHold()
	clickAt(spot)
	frames(2)
	if win.dialog == nil {
		t.Error("the switch, settled, takes no click")
	}
}

// The switch takes no click a moment after its state changed by itself: a click to connect a kakel whose
// connection was lost, landing as a try to connect again begins, would cancel that try.
func TestTheSwitchTakesNoClickAsItsStateChangesByItself(t *testing.T) {
	win, publish, dialing, _ := comingBack(t, 1100)
	lost := dialing
	lost.Dialing, lost.Dropped = nil, dialing.Dialing
	publish(lost)
	settle()
	waitOutHold()
	sw := win.cards.cards[machines.NetID("d2")].head.conn.sw
	at, _ := lastUI.Bounds(sw)
	drainIntents()
	publish(dialing)
	clickAt(at.Center())
	if sent := sentIntents(); disconnects(win, sent) {
		t.Fatalf("a click as the try began cancelled it: %#v", sent)
	}
	settle()
	waitOutHold()
	at, _ = lastUI.Bounds(sw)
	clickAt(at.Center())
	if sent := sentIntents(); !disconnects(win, sent) {
		t.Errorf("a click on the switch long after the try began sent %#v, not Disconnect", sent)
	}
}

// The switch's words widen it as the round trip changes, and leave its switch where it stands: a click on it then is
// meant for it, and is taken.
func TestTheSwitchTakesAClickAsOnlyItsWordsChange(t *testing.T) {
	win, publish, _, connected := comingBack(t, 1100)
	connected.Machines[0].RTT = 9 * time.Millisecond
	publish(connected)
	settle()
	waitOutHold()
	sw := win.cards.cards[machines.NetID("d2")].head.conn.sw
	was := sw.Label
	connected.Machines[0].RTT = 1500 * time.Millisecond
	publish(connected)
	if sw.Label == was {
		t.Fatalf("the switch says %q still, so this shows nothing", was)
	}
	at, _ := lastUI.Bounds(sw)
	drainIntents()
	clickAt(geom.Pt(at.Max.X-12, at.Center().Y))
	frames(2)
	if win.dialog == nil {
		t.Errorf("a click on the switch as its words changed from %q to %q was refused", was, sw.Label)
	}
}

// The user connects, thinks better of it, and clicks again: the change the first click made is theirs, and the second
// cancels the try as soon as a double click is past.
func TestTheUserCanCancelTheirOwnConnectAtOnce(t *testing.T) {
	win, publish, dialing, _ := comingBack(t, 1100)
	off := dialing
	off.Dialing = nil
	publish(off)
	settle()
	waitOutHold()
	sw := win.cards.cards[machines.NetID("d2")].head.conn.sw
	at, _ := lastUI.Bounds(sw)
	drainIntents()
	clickAt(at.Center())
	if sent := sentIntents(); !slices.Contains(sent, gunim.Intent(app.ConnectMachine{Machine: machines.NetID("d2")})) {
		t.Fatalf("Connect sent %#v", sent)
	}
	publish(dialing)
	time.Sleep(actGap + 50*time.Millisecond)
	frames(3)
	at, _ = lastUI.Bounds(sw)
	clickAt(at.Center())
	if sent := sentIntents(); !disconnects(win, sent) {
		t.Errorf("a click to cancel %v after the user's own Connect sent %#v", actGap+50*time.Millisecond, sent)
	}
}

// cues records the cues a window plays.
type cues struct{ played []gunim.Cue }

func (c *cues) PlayCue(cue gunim.Cue, _ float32) { c.played = append(c.played, cue) }

// A click the switch holds back plays no sound, presses nothing and moves no focus: the window draws on as it would
// have with no click at all.
func TestAClickTheSwitchHoldsBackPlaysNoSoundAndPressesNothing(t *testing.T) {
	drawn := func(press bool) (string, []gunim.Cue) {
		win, publish, dialing, _ := comingBack(t, 1100)
		heard := &cues{}
		lastWindow.SetCues(heard)
		lost := dialing
		lost.Dialing, lost.Dropped = nil, dialing.Dialing
		publish(lost)
		settle()
		sw := win.cards.cards[machines.NetID("d2")].head.conn.sw
		at, _ := lastUI.Bounds(sw)
		// The pointer comes to rest on the switch, as it does for a click
		lastWindow.Input(gi.PointerMove{Pos: at.Center(), Time: time.Now()})
		frames(1)
		publish(dialing)
		if press {
			clickAt(at.Center())
		}
		frames(6)
		// The shapes drawn, as the switch's knob and chip are
		var shapes []string
		for _, op := range lastWindow.Offscreen().Ops() {
			if r, ok := op.(*paint.RRectOp); ok {
				shapes = append(shapes, fmt.Sprintf("%+v", *r))
			}
		}
		return strings.Join(shapes, "\n"), heard.played
	}
	still, _ := drawn(false)
	again, _ := drawn(false)
	if again != still {
		t.Fatal("drawn twice alike, the window draws otherwise, so this shows nothing")
	}
	pressed, played := drawn(true)
	if len(played) > 0 {
		t.Errorf("a click held back played %v", played)
	}
	if pressed != still {
		t.Error("a click held back drew the switch pressed")
	}
}

// machinePage is a window showing the machine page of the desktop kakel, being connected to again, and nas off.
func machinePage(t *testing.T) (win *Window, publish func(app.State), st app.State) {
	win, _, publish = windowStageOf(t, geom.Sz(1100, 700))
	st = kakelsState(time.Now())
	st.Panes = append(st.Panes, app.Pane{ID: "mp", Title: "desktop-win", Machine: machines.NetID("d2"), Kind: app.KindMachine})
	st.Layout = boxLayout(&app.Box{Pane: "mp"})
	st.Focus = "mp"
	st.Dialing = []machines.ID{machines.NetID("d2")}
	publish(st)
	settle()
	return win, publish, st
}

// A machine's page whose switch changed state takes no click at first, and takes one once a moment has passed, by the
// clock, also with no frame drawn meanwhile, as in a window that sleeps.
func TestAMachinePagesSwitchHoldsByTheClockWhileTheWindowSleeps(t *testing.T) {
	win, publish, st := machinePage(t)
	waitOutHold()
	sw := win.machinePanes["mp"].conn.sw
	st.Dialing, st.Dropped = nil, []machines.ID{machines.NetID("d2")}
	publish(st)
	at, _ := lastUI.Bounds(sw)
	drainIntents()
	clickAt(at.Center())
	if sent := sentIntents(); len(sent) > 0 {
		t.Fatalf("a click as the connection was lost sent %#v", sent)
	}
	waitOutHold()
	clickAt(at.Center())
	if sent := sentIntents(); !slices.Contains(sent, gunim.Intent(app.ConnectMachine{Machine: machines.NetID("d2")})) {
		t.Errorf("a click a moment later, with no frame drawn meanwhile, sent %#v", sent)
	}
}

// A machine's page that turns to another machine's shows that one's switch, which nothing has changed: it takes a
// click at once.
func TestAMachinePageTurnedToAnotherMachineTakesAClickAtOnce(t *testing.T) {
	win, publish, st := machinePage(t)
	waitOutHold()
	st.Panes[len(st.Panes)-1].Machine = machines.NetID("d3")
	publish(st)
	sw := win.machinePanes["mp"].conn.sw
	at, _ := lastUI.Bounds(sw)
	drainIntents()
	clickAt(at.Center())
	if sent := sentIntents(); !slices.Contains(sent, gunim.Intent(app.ConnectMachine{Machine: machines.NetID("d3")})) {
		t.Errorf("a click on nas's switch as its page came sent %#v", sent)
	}
}

// cardOverlaps says where two boxes of any card lie on each other, in the frame drawn now: its buttons, its switch and its
// tags.
func cardOverlaps(win *Window) []string {
	var out []string
	for m, card := range win.cards.cards {
		head := card.head
		if head == nil || head.card == nil {
			continue
		}
		type box struct {
			name string
			r    geom.Rect
		}
		var boxes []box
		for i, c := range head.chips {
			if r, ok := lastUI.Bounds(c); ok && r.Size().W > 0.5 && r.Size().H > 0.5 {
				boxes = append(boxes, box{fmt.Sprintf("button %d", i), r})
			}
		}
		if head.conn != nil {
			if r, ok := lastUI.Bounds(head.conn.sw); ok && r.Size().W > 0.5 {
				boxes = append(boxes, box{"switch", r})
			}
		}
		for i, tag := range head.tags {
			if r, ok := lastUI.Bounds(tag); ok && r.Size().W > 0.5 && i < len(head.tagFades) && head.tagFades[i].Value() > 0.05 {
				boxes = append(boxes, box{fmt.Sprintf("tag %d", i), r})
			}
		}
		for i := range boxes {
			for j := i + 1; j < len(boxes); j++ {
				a, b := boxes[i].r, boxes[j].r
				x := min(a.Max.X, b.Max.X) - max(a.Min.X, b.Min.X)
				y := min(a.Max.Y, b.Max.Y) - max(a.Min.Y, b.Min.Y)
				if x > 0.5 && y > 0.5 {
					out = append(out, fmt.Sprintf("%s: %s %v and %s %v by %.1f px", m, boxes[i].name, a, boxes[j].name, b, x))
				}
			}
		}
	}
	return out
}

// cardStates are the states a kakel of the network's card, a saved kakel's by its address and a server's are in, each
// with its own mix of buttons.
func cardStates(now time.Time) map[string]app.State {
	desk, win, srv := machines.NetID("d2"), machines.ID("w1"), machines.ID("s1")
	base := func() app.State {
		st := kakelsState(now)
		st.Saved = []remote.Host{{ID: "w1", Name: "office", Address: "office.example", Window: true},
			{ID: "s1", Name: "prod", Address: "prod.example"}}
		return st
	}
	all := []machines.ID{desk, win, srv}
	out := map[string]app.State{"off": base()}
	st := base()
	st.Dialing = all
	out["connecting"] = st
	st = base()
	st.Dropped = all
	out["lost"] = st
	st = base()
	st.Connected = all
	for _, m := range all {
		st.Machines = append(st.Machines, machines.Info{ID: m, Name: string(m), Window: m != srv, Since: now, RTT: 12 * time.Millisecond})
	}
	st.Windows = []app.RemoteWindow{{Name: desk}, {Name: win}}
	st.Panes = append(st.Panes, app.Pane{ID: "t2", Title: "bash", Kind: app.KindTerminal, Machine: desk})
	out["connected"] = st
	return out
}

// No two boxes of a card lie on each other on any frame, as its buttons come and go with every change of state, on a
// narrow card, one of middle width and a wide one.
func TestNoTwoBoxesOfACardLieOnEachOtherAsItsButtonsComeAndGo(t *testing.T) {
	states := cardStates(time.Now())
	names := []string{"off", "connecting", "lost", "connected"}
	for _, width := range []float32{400, 700, 1100} {
		for _, from := range names {
			for _, to := range names {
				if from == to {
					continue
				}
				win, _, publish := windowStageOf(t, geom.Sz(width, 900))
				publish(states[from])
				settle()
				publish(states[to])
				for f := 0; f < 90; f++ {
					if got := cardOverlaps(win); len(got) > 0 {
						t.Fatalf("width %v, %s to %s, frame %d: %v", width, from, to, f, got)
					}
					frames(1)
				}
			}
		}
	}
}

// On a card of middle width, Open Window folds its words away over frames as the Files button comes, rather than
// losing them at once.
func TestOpenWindowFoldsItsWordsAwayOverFrames(t *testing.T) {
	win, publish, _, connected := comingBack(t, 1100)
	head := win.cards.cards[machines.NetID("d2")].head
	opens := head.chips[chipTerminal]
	was, _ := lastUI.Bounds(opens)
	publish(connected)
	widths := map[float32]bool{}
	for range 30 {
		r, _ := lastUI.Bounds(opens)
		widths[r.Size().W] = true
		frames(1)
	}
	settle()
	now, _ := lastUI.Bounds(opens)
	if now.Size().W >= was.Size().W {
		t.Fatalf("Open Window is %v wide, as it was, %v, so this shows nothing", now.Size().W, was.Size().W)
	}
	if len(widths) < 4 {
		t.Errorf("Open Window went from %v to %v wide by %d widths: it lost its words at once", was.Size().W, now.Size().W, len(widths))
	}
	if opens.Label != "Open Window" || opens.Tooltip != "Open Window" {
		t.Errorf("folded, Open Window is called %q, and says %q under the pointer", opens.Label, opens.Tooltip)
	}
}

// Screenshots of a kakel card coming back, frame by frame, narrow and wide, with KAKEL_SHOTS set to a folder, under a
// private X server, as
//
//	Xvfb :93 & DISPLAY=:93 KAKEL_SHOTS=/tmp/shots go test ./view -run TestShotsACardComingBack
func TestShotsACardComingBack(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	for _, width := range []float32{400, 1100} {
		name := fmt.Sprintf("comeback-%v-", width)
		shot := func(n string) {
			gunimtest.WritePNG(t, filepath.Join(dir, name+n+".png"), gunimtest.Pixels(t, lastWindow))
		}
		_, publish, dialing, connected := comingBack(t, width)
		shot("connecting")
		publish(connected)
		for i := 1; i <= movingFrames; i += 3 {
			shot(frameName(i))
			frames(3)
		}
		settle()
		shot("connected")
		publish(dialing)
		for i := 1; i <= movingFrames; i += 3 {
			shot("back-" + frameName(i))
			frames(3)
		}
	}
}

// pressOn presses the switch at at, by mouse or by finger.
func pressOn(at geom.Point, touch bool) {
	lastWindow.Input(gi.PointerDown{Pos: at, Button: gi.ButtonPrimary, Clicks: 1, Touch: touch, Time: time.Now()})
}

// letGoAt lets go of the pointer at at, by mouse or by finger.
func letGoAt(at geom.Point, touch bool) {
	lastWindow.Input(gi.PointerUp{Pos: at, Button: gi.ButtonPrimary, Touch: touch, Time: time.Now()})
}

// switchShapes are the rounded shapes drawn now in the box at, as a switch's knob and chip are.
func switchShapes(at geom.Rect) string {
	var shapes []string
	for _, op := range lastWindow.Offscreen().Ops() {
		if r, ok := op.(*paint.RRectOp); ok && r.Transform.C == at.Min.X && r.Transform.F == at.Min.Y {
			shapes = append(shapes, fmt.Sprintf("%+v", *r))
		}
	}
	return strings.Join(shapes, "\n")
}

// A click means what the switch said as it was pressed. A press that began before the state changed by itself, let go
// of after, does nothing: from off, lost or connected, by mouse or finger, let go of where it was pressed or dragged
// away and back. It plays no sound, and leaves the switch drawn as with no press at all.
func TestAPressMadeBeforeTheStateChangedByItselfDoesNothingAsItIsLetGo(t *testing.T) {
	d2 := machines.NetID("d2")
	// to is what each state changes to by itself: a try begins, or the connection drops.
	type change struct{ from, to app.State }
	changes := func(dialing, connected app.State) map[string]change {
		lost := dialing
		lost.Dialing, lost.Dropped = nil, dialing.Dialing
		off := dialing
		off.Dialing = nil
		return map[string]change{"off": {off, dialing}, "lost": {lost, dialing}, "connected": {connected, lost}}
	}
	run := func(name string, touch, press, drag bool) (string, []gunim.Intent, []gunim.Cue, bool) {
		win, publish, dialing, connected := comingBack(t, 1100)
		c := changes(dialing, connected)[name]
		publish(c.from)
		settle()
		waitOutHold()
		heard := &cues{}
		lastWindow.SetCues(heard)
		at, _ := lastUI.Bounds(win.cards.cards[d2].head.conn.sw)
		if !touch {
			lastWindow.Input(gi.PointerMove{Pos: at.Center(), Time: time.Now()})
		}
		frames(2)
		drainIntents()
		if press {
			pressOn(at.Center(), touch)
		}
		frames(2)
		publish(c.to)
		frames(2)
		if press {
			if drag {
				lastWindow.Input(gi.PointerMove{Pos: at.Center().Add(geom.Pt(0, 200)), Touch: touch, Time: time.Now()})
				frames(2)
				lastWindow.Input(gi.PointerMove{Pos: at.Center(), Touch: touch, Time: time.Now()})
				frames(2)
			}
			letGoAt(at.Center(), touch)
		} else {
			frames(4)
		}
		frames(60)
		at, _ = lastUI.Bounds(win.cards.cards[d2].head.conn.sw)
		return switchShapes(at), sentIntents(), heard.played, win.dialog != nil
	}
	for _, name := range []string{"off", "lost", "connected"} {
		for _, touch := range []bool{false, true} {
			still, _, _, _ := run(name, touch, false, false)
			for _, drag := range []bool{false, true} {
				what := fmt.Sprintf("from %s, touch %v, dragged %v", name, touch, drag)
				drawn, sent, played, asked := run(name, touch, true, drag)
				if len(sent) > 0 || asked {
					t.Errorf("%s: the press let go of after the change sent %#v, asked to disconnect: %v", what, sent, asked)
				}
				if len(played) > 0 {
					t.Errorf("%s: the press let go of after the change played %v", what, played)
				}
				if drawn != still {
					t.Errorf("%s: the switch is drawn otherwise than with no press: left pressed", what)
				}
			}
		}
	}
}

// A button that grows into a card's bottom row says its words only once all of its room is open, as Open Window does,
// not cut short as "F…", "Fi…" on its way.
func TestFilesSaysItsWordsOnlyOnceItsRoomIsOpen(t *testing.T) {
	states := cardStates(time.Now())
	win, _, publish := windowStageOf(t, geom.Sz(520, 900))
	publish(states["off"])
	settle()
	head := win.cards.cards[machines.NetID("d2")].head
	if win.cards.compact {
		t.Fatal("the cards are compact, so this shows nothing")
	}
	files := head.chips[chipFiles]
	publish(states["connected"])
	grew := 0
	for range 60 {
		if open := head.rooms[chipFiles].Value(); open > 0.001 && open < 0.99 {
			grew++
			if !files.LabelFolded() {
				t.Fatalf("Files says its words with %.2f of its room open", open)
			}
		}
		frames(1)
	}
	settle()
	if grew < 4 {
		t.Fatalf("Files grew in over %d frames, so this shows nothing", grew)
	}
	if files.LabelFolded() {
		t.Error("Files, all there, doesn't say its words")
	}
}

// The status switch's words fade as it goes bare for want of room, its chip narrowing over frames, and don't vanish in
// one frame.
func TestTheSwitchsWordsFadeAsItGoesBare(t *testing.T) {
	states := cardStates(time.Now())
	win, _, publish := windowStageOf(t, geom.Sz(520, 900))
	publish(states["lost"])
	settle()
	sw := win.cards.cards[machines.NetID("d2")].head.conn.sw
	if sw.Bare {
		t.Fatal("the switch is bare before, so this shows nothing")
	}
	publish(states["connected"])
	widths := map[float32]bool{}
	for range 60 {
		r, _ := lastUI.Bounds(sw)
		widths[r.Size().W] = true
		frames(1)
	}
	settle()
	if !sw.Bare {
		t.Fatal("the switch isn't bare after, so this shows nothing")
	}
	if len(widths) < 5 {
		t.Errorf("the switch went bare by %d widths: its words vanished at once", len(widths))
	}
}

// A window narrowed so that the Machines pane's rail slides away leaves its cards as cards: they don't turn into lines
// for the frames the rail is on its way, and back.
func TestCardsStayCardsAsTheRailSlidesAway(t *testing.T) {
	states := cardStates(time.Now())
	win, _, publish := windowStageOf(t, geom.Sz(800, 900))
	publish(states["connected"])
	settle()
	if !win.cards.wide || win.cards.compact {
		t.Fatal("the pane has no rail, or its cards are lines, so this shows nothing")
	}
	lastWindow.Offscreen().Resize(geom.Sz(600, 900))
	for f := range 40 {
		frames(1)
		if win.cards.compact {
			t.Fatalf("%d frames after the window narrowed to 600, the cards are lines", f+1)
		}
	}
	if win.cards.wide {
		t.Fatal("the rail is still there, so this shows nothing")
	}
}

// A Disconnect the user cancelled in its dialog isn't what they asked for: the connection dropping by itself after it
// holds the switch, as any change the user didn't make. One they said yes to is theirs, and holds nothing.
func TestADisconnectCancelledInItsDialogIsNotTheUsersOwn(t *testing.T) {
	for _, yes := range []bool{false, true} {
		win, publish, dialing, connected := comingBack(t, 1100)
		publish(connected)
		settle()
		waitOutHold()
		conn := win.cards.cards[machines.NetID("d2")].head.conn
		at, _ := lastUI.Bounds(conn.sw)
		clickAt(at.Center())
		frames(10)
		if win.dialog == nil {
			t.Fatal("no dialog asked to disconnect, so this shows nothing")
		}
		gone := dialing
		gone.Dialing = nil
		if yes {
			win.dialog.OnAccept(lastUI)
		} else {
			press(gi.KeyEscape, 0)
			gone.Dropped = dialing.Dialing
		}
		settle()
		drainIntents()
		publish(gone)
		if conn.held() == yes {
			t.Errorf("said yes %v: the switch is held %v as the connection ends", yes, conn.held())
		}
	}
}

// Space held down on the switch as its state changes by itself, let up after, does nothing either: from off, lost or
// connected, no intent, no dialog, no sound, and the switch is drawn as with no press.
func TestSpaceHeldOnTheSwitchAsTheStateChangesByItselfDoesNothingAsItComesUp(t *testing.T) {
	d2 := machines.NetID("d2")
	run := func(name string, press bool) (string, []gunim.Intent, []gunim.Cue, bool) {
		win, publish, dialing, connected := comingBack(t, 1100)
		lost := dialing
		lost.Dialing, lost.Dropped = nil, dialing.Dialing
		off := dialing
		off.Dialing = nil
		from, to := map[string]app.State{"off": off, "lost": lost, "connected": connected}[name], dialing
		if name == "connected" {
			to = lost
		}
		publish(from)
		settle()
		waitOutHold()
		sw := win.cards.cards[d2].head.conn.sw
		lastUI.Focus(sw)
		frames(10)
		heard := &cues{}
		lastWindow.SetCues(heard)
		drainIntents()
		if press {
			lastWindow.Input(gi.KeyPress{Key: gi.KeySpace})
		}
		frames(2)
		publish(to)
		frames(2)
		if press {
			lastWindow.Input(gi.KeyRelease{Key: gi.KeySpace})
		}
		frames(60)
		at, _ := lastUI.Bounds(sw)
		return switchShapes(at), sentIntents(), heard.played, win.dialog != nil
	}
	for _, name := range []string{"off", "lost", "connected"} {
		still, _, _, _ := run(name, false)
		drawn, sent, played, asked := run(name, true)
		if len(sent) > 0 || asked {
			t.Errorf("from %s: Space let up after the change sent %#v, asked to disconnect: %v", name, sent, asked)
		}
		if len(played) > 0 {
			t.Errorf("from %s: Space let up after the change played %v", name, played)
		}
		if drawn != still {
			t.Errorf("from %s: the switch is drawn otherwise than with no press: left pressed", name)
		}
	}
}

// As the window narrows and the Machines pane's rail slides away, a card's buttons and its switch keep to the words they
// will have once it has gone: none folds away and back, and the switch widens over frames into the room it gets.
func TestWordsStayAsTheRailSlidesAway(t *testing.T) {
	for _, p := range [][2]float32{{800, 600}, {760, 560}, {1000, 600}} {
		states := cardStates(time.Now())
		win, _, publish := windowStageOf(t, geom.Sz(p[0], 480))
		publish(states["connected"])
		settle()
		lastWindow.Offscreen().Resize(geom.Sz(p[1], 480))
		frames(80)
		// How the cards stand once the rail has gone.
		type look struct {
			folded [4]bool
			bare   bool
		}
		looks := func() map[machines.ID]look {
			out := map[machines.ID]look{}
			for m, card := range win.cards.cards {
				h := card.head
				if h == nil || h.conn == nil {
					continue
				}
				var l look
				for i, c := range h.chips {
					l.folded[i] = c.LabelFolded()
				}
				// Where the switch is going: bare, or saying its words
				l.bare = h.connWords != nil && h.connWords.Target() < 0.5
				out[m] = l
			}
			return out
		}
		settled := looks()
		win, _, publish = windowStageOf(t, geom.Sz(p[0], 480))
		publish(states["connected"])
		settle()
		lastWindow.Offscreen().Resize(geom.Sz(p[1], 480))
		widths := map[float32]bool{}
		for f := range 40 {
			frames(1)
			for m, l := range looks() {
				if l != settled[m] {
					t.Fatalf("%v, frame %d: %s's words stand %+v, not as they will, %+v", p, f, m, l, settled[m])
				}
			}
			r, _ := lastUI.Bounds(win.cards.cards[machines.NetID("d2")].head.conn.sw)
			widths[r.Size().W] = true
		}
		if len(widths) > 1 && len(widths) < 4 {
			t.Errorf("%v: the switch took %d widths as the rail slid: it jumped", p, len(widths))
		}
	}
}

// Dragged narrower a little a frame, past where the rail goes, the window passes widths where two columns of cards
// would fit without it: the words of the one card that stands never fold away for columns that don't come.
func TestWordsStayAsTheWindowIsDraggedPastWhereTheRailGoes(t *testing.T) {
	for _, p := range [][2]int{{800, 600}, {760, 560}, {1000, 600}} {
		states := cardStates(time.Now())
		win, _, publish := windowStageOf(t, geom.Sz(float32(p[0]), 480))
		publish(states["connected"])
		settle()
		h := win.cards.cards[machines.NetID("d2")].head
		look := func() (out [5]bool) {
			for i, c := range h.chips {
				out[i] = c.LabelFolded()
			}
			out[4] = h.connWords != nil && h.connWords.Target() < 0.5
			return out
		}
		changes, was := map[int]int{}, look()
		for w := p[0]; w > p[1]; w -= 4 {
			lastWindow.Offscreen().Resize(geom.Sz(float32(w-4), 480))
			frames(1)
			now := look()
			for i := range now {
				if now[i] != was[i] {
					changes[i]++
				}
			}
			was = now
		}
		for i, n := range changes {
			if n > 1 {
				t.Errorf("%v: part %d of the card's words went and came %d times as the window was dragged", p, i, n)
			}
		}
	}
}

// A window narrowed in one step folds a card's words over frames: the switch's words go as it narrows, not in a frame.
func TestWordsFoldOverFramesAsTheWindowNarrowsInOneStep(t *testing.T) {
	states := cardStates(time.Now())
	win, _, publish := windowStageOf(t, geom.Sz(600, 480))
	publish(states["connected"])
	settle()
	sw := win.cards.cards[machines.NetID("d2")].head.conn.sw
	was, _ := lastUI.Bounds(sw)
	lastWindow.Offscreen().Resize(geom.Sz(520, 480))
	widths := map[float32]bool{}
	for range 40 {
		frames(1)
		r, _ := lastUI.Bounds(sw)
		widths[r.Size().W] = true
	}
	now, _ := lastUI.Bounds(sw)
	if now.Size().W >= was.Size().W {
		t.Fatalf("the switch is %v wide at 520, as at 600, %v, so this shows nothing", now.Size().W, was.Size().W)
	}
	if len(widths) < 4 {
		t.Errorf("the switch narrowed by %d widths: its words went at once", len(widths))
	}
}

// A button growing into a card's bottom row draws inside its room, its icon too: a clipping layer the size of the room
// holds it on every frame it grows.
func TestAButtonGrowingInDrawsInsideItsRoom(t *testing.T) {
	states := cardStates(time.Now())
	win, _, publish := windowStageOf(t, geom.Sz(520, 900))
	publish(states["off"])
	settle()
	head := win.cards.cards[machines.NetID("d2")].head
	publish(states["connected"])
	grew := 0
	for f := range 60 {
		frames(1)
		room := head.rooms[chipFiles].Value()
		box := head.chipRects[chipFiles]
		if room >= 0.999 || box.Size().W < 0.5 || head.chipFades[chipFiles].Value() <= 0.01 {
			continue
		}
		grew++
		held := false
		for _, op := range lastWindow.Offscreen().Ops() {
			if l, ok := op.(*paint.LayerOp); ok && l.Opts.Clip && l.Opts.Bounds == box {
				held = true
			}
		}
		if !held {
			t.Fatalf("frame %d: Files, %.2f of its room open, %v, is drawn with nothing holding it inside", f, room, box)
		}
	}
	if grew < 4 {
		t.Fatalf("Files grew in over %d frames, so this shows nothing", grew)
	}
}
