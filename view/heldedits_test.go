package view

import (
	"go/ast"
	"go/parser"
	"go/token"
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

// heldStage is sharingStageMoving on st. The pane opening at row says
// so to the app, which counts it: st's count goes up by it, as the
// app's does, and the state saying so is published.
func heldStage(t *testing.T, st *app.State, row string) (*sharingPane, func(app.State)) {
	t.Helper()
	p, publish := sharingStageMoving(t, *st, row)
	if p.edits.last != st.Sharing.Edits+1 {
		t.Fatalf("opening at a row counts %d, from %d", p.edits.last, st.Sharing.Edits)
	}
	st.Sharing.Edits = p.edits.last
	publish(*st)
	settle()
	return p, publish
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
			p, publish := heldStage(t, &st, app.SharingRowShare+"s1")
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
	p, publish := heldStage(t, &st, app.SharingRowShare+"s1")
	base := st.Sharing.Edits
	box := boxIn(t, p.page.node, "A code")
	box.SetChecked(true, lastUI)
	box.OnChange(true, lastUI)
	box.SetChecked(false, lastUI)
	box.OnChange(false, lastUI)
	first := s1
	first.Who.Code = true
	st.Sharing.Edits = base + 1
	publish(withShare(st, first))
	boxFrames(t, box, false, "the state with the tick only")
	st.Sharing.Edits = base + 2
	publish(withShare(st, s1))
	boxFrames(t, box, false, "the state with the untick")

	box.SetChecked(true, lastUI)
	box.OnChange(true, lastUI)
	st.Sharing.Edits = base + 3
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
	p, publish := heldStage(t, &st, app.SharingRowShare+"s1")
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
		if s, ok := n.(*widget.Segmented); ok && slices.ContainsFunc(s.Items(), func(it widget.SegmentedItem) bool { return it.Label == choice }) {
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
	p, publish := heldStage(t, &st, app.SharingRowShare+"s1")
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

// sharingFiles are the files that build the Sharing pane and its
// dialogs.
var sharingFiles = []string{"sharingpane.go", "sharepage.go", "sharingsetup.go", "sharepicks.go", "sharelook.go", "relaypicker.go"}

// Every intent the Sharing pane sends is counted, as the app counts it,
// or a control waits for the wrong state: each goes through
// sharingPane.send, or comes back from a callback wrapped to count it.
// A callback set bare there may only return nil.
func TestEverySharingIntentIsCounted(t *testing.T) {
	fs := token.NewFileSet()
	for _, name := range sharingFiles {
		file, err := parser.ParseFile(fs, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			sender := fn.Name.Name == "send" && fn.Recv != nil
			ast.Inspect(fn, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					if sel, ok := n.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Send" && !sender {
						t.Errorf("%s: sent bare, not through sharingPane.send", fs.Position(n.Pos()))
					}
				case *ast.AssignStmt:
					for i, l := range n.Lhs {
						if sel, ok := l.(*ast.SelectorExpr); ok && strings.HasPrefix(sel.Sel.Name, "On") && i < len(n.Rhs) {
							uncounted(t, fs, sel.Sel.Name, n.Rhs[i])
						}
					}
				case *ast.KeyValueExpr:
					if k, ok := n.Key.(*ast.Ident); ok && strings.HasPrefix(k.Name, "On") {
						uncounted(t, fs, k.Name, n.Value)
					}
				}
				return true
			})
		}
	}
}

// uncounted fails where callback on, set to v, can return an intent
// that is not counted: a bare function returning anything but nil,
// unless it counts it itself.
func uncounted(t *testing.T, fs *token.FileSet, on string, v ast.Expr) {
	t.Helper()
	lit, ok := v.(*ast.FuncLit)
	if !ok {
		return
	}
	counts, returns := false, false
	ast.Inspect(lit.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "sent" {
				counts = true
			}
		case *ast.ReturnStmt:
			for _, r := range n.Results {
				if id, ok := r.(*ast.Ident); !ok || id.Name != "nil" {
					returns = true
				}
			}
		}
		return true
	})
	if returns && !counts {
		t.Errorf("%s: %s returns an intent not counted: wrap it in counted, countedDo or heldChange", fs.Position(lit.Pos()), on)
	}
}

// relayShare is a share through a relay, on, with links: New Link and
// Copy work on it.
func relayShare() (app.State, app.ShareState) {
	s1 := app.ShareState{Share: settings.Share{ID: "s1", Name: "Pair work", On: true,
		Where: settings.ShareWhere{OnRelay: true, Relay: "r1"},
		Who:   settings.ShareWho{Links: true}}, Live: true}
	st := app.State{Sharing: app.Sharing{Shares: []app.ShareState{everything, s1}, Edits: 5},
		Serving: app.Serving{Relays: []app.RelayChoice{{ID: "r1", Host: "relay.example"}}}}
	return st, s1
}

// tick ticks box as a click does, and is the change it sends.
func tick(t *testing.T, box *widget.Checkbox, on bool) app.EditShare {
	t.Helper()
	box.SetChecked(on, lastUI)
	in, ok := box.OnChange(on, lastUI).(app.EditShare)
	if !ok {
		t.Fatalf("%q sent %+v", box.Label, in)
	}
	return in
}

// A box ticked while another change the pane sent is still on its way
// to the app, New Link or Copy, waits for the state that has the tick,
// not the one that has only the change before it: the app counts both
// (#297).
func TestATickWaitsBehindAnEarlierChange(t *testing.T) {
	for _, button := range []string{"New Link", "Copy"} {
		t.Run(button, func(t *testing.T) {
			st, s1 := relayShare()
			p, publish := heldStage(t, &st, app.SharingRowShare+"s1")
			base := st.Sharing.Edits
			if in := buttonIn(t, p.page.node, button).OnClick(lastUI); in == nil {
				t.Fatalf("%s sent nothing", button)
			}
			box := boxIn(t, p.page.node, "A port here")
			in := tick(t, box, true)
			// The app has the first change only.
			st.Sharing.Edits = base + 1
			publish(withShare(st, s1))
			boxFrames(t, box, true, "a state with the change before the tick only")
			in.Edit(&s1.Share)
			st.Sharing.Edits = base + 2
			publish(withShare(st, s1))
			boxFrames(t, box, true, "the state with the tick")
		})
	}
}

// A tick the app refused, sent behind another change, waits for the
// state that counts it, and then moves back to unticked, as it springs.
func TestARefusedTickBehindAnotherGoesBack(t *testing.T) {
	st, s1 := relayShare()
	p, publish := heldStage(t, &st, app.SharingRowShare+"s1")
	base := st.Sharing.Edits
	buttonIn(t, p.page.node, "New Link").OnClick(lastUI)
	box := boxIn(t, p.page.node, "A code")
	tick(t, box, true)
	st.Sharing.Edits = base + 1
	publish(withShare(st, s1))
	boxFrames(t, box, true, "a state with New Link only")
	// The app could not give it a code: the state that counts the tick
	// says no code.
	st.Sharing.Edits = base + 2
	publish(withShare(st, s1))
	settle()
	if box.Checked() {
		t.Fatal("the refused tick stays ticked")
	}
	t.Run("springs", func(t *testing.T) {
		// Ticked and refused again, the box moves back over frames: it
		// is set as it shows, not jumped.
		tick(t, box, true)
		settle()
		r, ok := lastUI.Bounds(box)
		if !ok {
			t.Fatal("the box is not drawn")
		}
		// Scrolled up to the middle of the window, to see.
		lastWindow.Input(gi.Scroll{Pos: geom.Pt(600, 400), Delta: geom.Pt(0, -(r.Min.Y - 300))})
		settle()
		if r, ok = lastUI.Bounds(box); !ok {
			t.Fatal("the box is not drawn")
		}
		st.Sharing.Edits = base + 3
		publish(withShare(st, s1))
		var looks []string
		for range 12 {
			frames(1)
			looks = append(looks, boxLook(t, r))
		}
		// A jump looks two ways, before and after; a spring, more.
		if n := len(slices.Compact(slices.Clone(looks))); n < 3 {
			t.Fatalf("the box looks %d ways as it unticks: it jumped", n)
		}
		if box.Checked() {
			t.Fatal("the refused tick stays ticked")
		}
	})
}

// boxLook is the pixels in r, as text to tell frames apart.
func boxLook(t *testing.T, r geom.Rect) string {
	t.Helper()
	img := gunimtest.Pixels(t, lastWindow)
	var b strings.Builder
	for y := int(r.Min.Y); y < int(r.Max.Y) && y < img.Rect.Dy(); y++ {
		for x := int(r.Min.X); x < int(r.Min.X)+28 && x < img.Rect.Dx(); x++ {
			c := img.RGBAAt(x, y)
			b.WriteByte(c.R)
			b.WriteByte(c.G)
			b.WriteByte(c.B)
		}
	}
	return b.String()
}

// The pane counts what it sends as the app does, no more: after a run of
// changes, ticks among other changes and intents the app does not
// count, the state that counts them all sets every control again, and
// so does each state after it.
func TestEveryControlTakesTheStateOnceAllAreHad(t *testing.T) {
	st, s1 := relayShare()
	p, publish := heldStage(t, &st, app.SharingRowShare+"s1")
	base := st.Sharing.Edits
	code, ask := boxIn(t, p.page.node, "A code"), boxIn(t, p.page.node, "Ask me each time")
	buttonIn(t, p.page.node, "New Link").OnClick(lastUI) // base+1
	tick(t, code, true)                                  // base+2
	p.send(app.StartServing{}, lastUI)                   // not counted
	buttonIn(t, p.page.node, "Copy").OnClick(lastUI)     // base+3
	tick(t, ask, true)                                   // base+4
	p.send(app.SetServeDefaults{}, lastUI)               // not counted
	st.Sharing.Edits = base + 3
	publish(withShare(st, s1))
	boxFrames(t, ask, true, "a state with all but Ask me each time")
	// The app had them all, and made neither: both go back.
	st.Sharing.Edits = base + 4
	publish(withShare(st, s1))
	settle()
	if code.Checked() || ask.Checked() {
		t.Fatalf("the state that counts every change left A code %v, Ask me each time %v", code.Checked(), ask.Checked())
	}
	// Somebody else's change, in a state that counts no more of this
	// pane's: every control takes it.
	s1.Who.Code, s1.Who.Ask = true, true
	publish(withShare(st, s1))
	settle()
	if !code.Checked() || !ask.Checked() {
		t.Fatalf("a later state left A code %v, Ask me each time %v", code.Checked(), ask.Checked())
	}
}

// Pick chosen, a state from before it does not set what they may do as
// for Everything: the page follows the choice as it shows.
func TestPickedMayFollowsTheChoice(t *testing.T) {
	st, s1 := pairWork()
	s1.What.Everything = true
	st = withShare(st, s1)
	st.Sharing.Edits = 3
	p, publish := heldStage(t, &st, app.SharingRowShare+"s1")
	what, may := segmentedIn(t, p.page.node, "Pick"), segmentedIn(t, p.page.node, "Watch")
	if !may.Disabled {
		t.Fatal("a share of everything lets them pick what they may do")
	}
	what.SetSelected(1, lastUI)
	what.OnChange(1, lastUI)
	publish(st)
	settle()
	if may.Disabled {
		t.Fatal("Pick shows, and what they may do is off for a state from before it")
	}
}

// The switch at the head of a share's page, turned off, stays off
// through a state the app sent before it had the change, as the boxes
// under it do, and on through the state that has it.
func TestTheHeadSwitchNeverGoesBack(t *testing.T) {
	s1 := app.ShareState{Share: settings.Share{ID: "s1", Name: "Pair work", On: true}, Live: true}
	st := app.State{Sharing: app.Sharing{Shares: []app.ShareState{everything, s1}, Edits: 5}}
	p, publish := heldStage(t, &st, app.SharingRowShare+"s1")
	sw := p.head.on
	if !sw.Checked() {
		t.Fatal("the switch is off before the click")
	}
	sw.SetChecked(false, lastUI)
	in, ok := sw.OnChange(false, lastUI).(app.TurnShare)
	if !ok || in.On {
		t.Fatalf("the click sent %+v", in)
	}
	still := func(when string) {
		t.Helper()
		for i := range 60 {
			lastWindow.Frame(time.Second / 60)
			if sw.Checked() {
				t.Fatalf("%s, frame %d: the switch went back on", when, i)
			}
		}
	}
	stale := s1
	stale.Name = "Pair work 2"
	publish(withShare(st, stale))
	still("a state from before the change")
	done := stale
	done.On, done.Live = false, false
	st.Sharing.Edits++
	publish(withShare(st, done))
	still("the state with the change")
}
