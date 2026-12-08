package view

import (
	"os"
	"path/filepath"
	"slices"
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

// boxFrames runs the window a second, failing on any frame where box is
// not on, as it should stay.
func boxFrames(t *testing.T, box *widget.Checkbox, on bool, when string) {
	t.Helper()
	for i := range 60 {
		lastWindow.Frame(time.Second / 60)
		if box.Checked() != on {
			t.Fatalf("%s, frame %d: %q went back to %v", when, i, box.Label, box.Checked())
		}
	}
}

// A box ticked on a share's page goes straight to ticked, on a busy
// machine too, where a state the app sent before it had the change
// reaches the page after the click (#294). It does not untick for that
// state, and ticks on through the state that has the change.
func TestATickedBoxNeverGoesBack(t *testing.T) {
	for _, label := range []string{"A code", "A relay", "A port here", "One-time links", "Ask me each time"} {
		t.Run(label, func(t *testing.T) {
			s1 := app.ShareState{Share: settings.Share{ID: "s1", Name: "Pair work"}}
			st := app.State{Sharing: app.Sharing{Shares: []app.ShareState{everything, s1}, Edits: 5},
				Serving: app.Serving{Relays: []app.RelayChoice{{ID: "r1", Host: "relay.example"}}}}
			p, publish := sharingStageMoving(t, st, app.SharingRowShare+"s1")
			box := boxIn(t, p.page.node, label)
			if box.Checked() {
				t.Fatal("ticked before the click")
			}
			box.SetChecked(true, lastUI)
			in, ok := box.OnChange(true, lastUI).(app.EditShare)
			if !ok {
				t.Fatalf("the click sent %+v", in)
			}
			// A state from before the app had the change: somebody's
			// name, say, changed in it.
			stale := s1
			stale.Name = "Pair work 2"
			publish(withShare(st, stale))
			boxFrames(t, box, true, "a state from before the change")
			// The app has the change.
			done := stale
			in.Edit(&done.Share)
			done.Code = "ABCD-EFGH"
			st.Sharing.Edits++
			publish(withShare(st, done))
			boxFrames(t, box, true, "the state with the change")
		})
	}
}

// Ticked and unticked again before the app had either, the box stays
// unticked through the state that has only the first change. A change
// the app did not make, as it could not, unticks it: the state that
// counts it has the last word.
func TestABoxWaitsForItsLastChange(t *testing.T) {
	s1 := app.ShareState{Share: settings.Share{ID: "s1", Name: "Pair work"}}
	st := app.State{Sharing: app.Sharing{Shares: []app.ShareState{everything, s1}, Edits: 5}}
	p, publish := sharingStageMoving(t, st, app.SharingRowShare+"s1")
	box := boxIn(t, p.page.node, "A code")
	box.SetChecked(true, lastUI)
	box.OnChange(true, lastUI)
	box.SetChecked(false, lastUI)
	box.OnChange(false, lastUI)
	first := s1
	first.Who.Code = true
	st.Sharing.Edits = 6
	publish(withShare(st, first))
	boxFrames(t, box, false, "the state with the tick only")
	st.Sharing.Edits = 7
	publish(withShare(st, s1))
	boxFrames(t, box, false, "the state with the untick")

	box.SetChecked(true, lastUI)
	box.OnChange(true, lastUI)
	st.Sharing.Edits = 8
	publish(withShare(st, s1))
	settle()
	if box.Checked() {
		t.Fatal("the app did not make the change, and the box stays ticked")
	}
}

// A window or pane ticked among what a share gives does not untick for
// a state from before the app had it either.
func TestATickedPickNeverGoesBack(t *testing.T) {
	st, s1 := pairWork()
	s1.What.Everything = true
	st = withShare(st, s1)
	st.Sharing.Edits = 3
	p, publish := sharingStageMoving(t, st, app.SharingRowShare+"s1")
	settle()
	what := segmentedIn(t, p.page.node, "Pick")
	if what.Selected() != 0 {
		t.Fatal("a share of everything shows Pick")
	}
	what.SetSelected(1, lastUI)
	if in := what.OnChange(1, lastUI); in == nil {
		t.Fatal("Pick sent nothing")
	}
	publish(st)
	for i := range 60 {
		lastWindow.Frame(time.Second / 60)
		if what.Selected() != 1 {
			t.Fatalf("frame %d: Pick went back to Everything for a state from before it", i)
		}
	}
	s1.What.Everything = false
	st.Sharing.Edits++
	st = withShare(st, s1)
	publish(st)
	settle()
	box := boxIn(t, p.page.node, "make test")
	box.SetChecked(true, lastUI)
	in := box.OnChange(true, lastUI).(app.EditShare)
	publish(st)
	boxFrames(t, box, true, "a state from before the pick")
	in.Edit(&s1.Share)
	st.Sharing.Edits++
	publish(withShare(st, s1))
	boxFrames(t, box, true, "the state with the pick")
}

// segmentedIn is the choice of several in n that offers choice.
func segmentedIn(t *testing.T, n gunim.Node, choice string) *widget.Segmented {
	t.Helper()
	var out *widget.Segmented
	walkNodes(n, func(n gunim.Node) {
		if s, ok := n.(*widget.Segmented); ok && slices.Contains(s.Items, choice) {
			out = s
		}
	})
	if out == nil {
		t.Fatalf("no choice of %q", choice)
	}
	return out
}

// TestShotsCodeTick films "A code" clicked on a share's page while a
// state from before the click comes in, then the state with the code:
// the box ticks once and the code folds open, with no flicker. Run with
// KAKEL_SHOTS set to a folder, under a private X server, as
//
//	DISPLAY=:160 KAKEL_SHOTS=/tmp/shots go test ./view -run TestShotsCodeTick
func TestShotsCodeTick(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	st := sharingShotState(app.Serving{Relays: twoRelays})
	pair := st.Sharing.Shares[1]
	pair.Who.Code, pair.Code = false, ""
	st = withShare(st, pair)
	st.Sharing.Edits = 5
	p, publish := sharingStageMoving(t, st, app.SharingRowShare+"s1")
	settle()
	box := boxIn(t, p.page.node, "A code")
	r, ok := lastUI.Bounds(box)
	if !ok {
		t.Fatal("the box is not drawn")
	}
	lastWindow.Input(gi.Scroll{Pos: geom.Pt(600, 400), Delta: geom.Pt(0, -(r.Min.Y - 300))})
	settle()
	if r, ok = lastUI.Bounds(box); !ok {
		t.Fatal("the box is not drawn")
	}
	n := 0
	shot := func() {
		n++
		gunimtest.WritePNG(t, filepath.Join(dir, "code-tick-"+frameName(n)+".png"), gunimtest.Pixels(t, lastWindow))
	}
	shot()
	clickAt(geom.Pt(r.Min.X+8, r.Center().Y))
	var in app.EditShare
	for len(lastWindow.Client().Intents()) > 0 {
		if e, ok := (<-lastWindow.Client().Intents()).Intent.(app.EditShare); ok {
			in = e
		}
	}
	if in.Edit == nil {
		t.Fatal("the click sent no change")
	}
	for range 6 {
		frames(1)
		shot()
	}
	// The state from before the click, then the one with the change.
	publish(st)
	for range 12 {
		frames(1)
		shot()
	}
	in.Edit(&pair.Share)
	pair.Code = "QW7P-3XKD"
	st.Sharing.Edits++
	publish(withShare(st, pair))
	for range movingFrames {
		frames(1)
		shot()
		if !box.Checked() {
			t.Fatalf("frame %d: the box unticked", n)
		}
	}
}
