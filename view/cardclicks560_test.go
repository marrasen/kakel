package view

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
)

// A click meant for one of a card's buttons never lands on the status switch, which ends the connection, as the
// switch comes there by itself (#560).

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
// put the status switch where Open Window stood. The switch glides there, and takes no click on its way and for a
// moment after: a click on the spot all that while opens the window, or does nothing, and never disconnects.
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
	drainIntents()
	publish(connected)
	to, _ := lastUI.Bounds(head.conn.sw)
	if to.Min.X == from.Min.X {
		t.Fatal("the switch stays where it stood, so this shows nothing")
	}
	// Where it ends up, once settled
	end := func() geom.Rect {
		for range 120 {
			frames(1)
		}
		r, _ := lastUI.Bounds(head.conn.sw)
		return r
	}
	moving := 0
	for f := 0; f < 40; f++ {
		at, _ := lastUI.Bounds(head.conn.sw)
		if at.Min.X != from.Min.X {
			moving++
		}
		clickAt(spot)
		if sent := sentIntents(); disconnects(win, sent) {
			t.Fatalf("%d frames after the kakel connected, a click where Open Window stood sent %#v, or asked to disconnect: %v",
				f+3, sent, win.dialog != nil)
		}
		frames(1)
	}
	if moving == 0 {
		t.Error("the switch jumped to its new place")
	}
	settled := end()
	if !settled.Contains(spot) {
		t.Fatalf("settled at %v, the switch stands off where Open Window stood, %v, so this shows nothing", settled, spot)
	}
	// Once it has stood there a moment, it is the switch, and a click on it asks to disconnect
	for range 60 {
		frames(1)
	}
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
	sw := win.cards.cards[machines.NetID("d2")].head.conn.sw
	at, _ := lastUI.Bounds(sw)
	drainIntents()
	publish(dialing)
	clickAt(at.Center())
	if sent := sentIntents(); disconnects(win, sent) {
		t.Fatalf("a click as the try began cancelled it: %#v", sent)
	}
	settle()
	at, _ = lastUI.Bounds(sw)
	clickAt(at.Center())
	if sent := sentIntents(); !disconnects(win, sent) {
		t.Errorf("a click on the switch long after the try began sent %#v, not Disconnect", sent)
	}
}

// Screenshots of a compact kakel card coming back, frame by frame, with KAKEL_SHOTS set to a folder, under a private
// X server, as
//
//	Xvfb :93 & DISPLAY=:93 KAKEL_SHOTS=/tmp/shots go test ./view -run TestShotsACardComingBack
func TestShotsACardComingBack(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "comeback-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	_, publish, _, connected := comingBack(t, 400)
	shot("connecting")
	publish(connected)
	for i := 1; i <= movingFrames; i += 3 {
		shot(frameName(i))
		frames(3)
	}
	settle()
	shot("connected")
}

// The switch's words widen it as the round trip changes, and leave its switch where it stands: a click on it then is
// meant for it, and is taken.
func TestTheSwitchTakesAClickAsOnlyItsWordsChange(t *testing.T) {
	win, publish, _, connected := comingBack(t, 1100)
	connected.Machines[0].RTT = 9 * time.Millisecond
	publish(connected)
	settle()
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
