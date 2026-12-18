package view

import (
	"fmt"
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
	"github.com/marrasen/kakel/look"
)

// hubAsks are the questions about hubs, with texts as long as they get.
var hubAsks = []app.Ask{
	{ID: 1, Title: "Take robin-desktop off as a hub?", Yes: "Remove", No: "Keep it", Icon: "server", Wide: true,
		Text: "Your kakels reach each other through the other relays and hubs then. It doesn't answer, so it can't say yes to this. " +
			"With the recovery sheet's code, nobody is asked anything, and you get a new sheet. Without it, each laptop and desktop asks you for a Yes, " +
			"and on each server you type kakel -network-accept-hub.",
		Prompts: []string{"Recovery code, if you have it"}, Secret: []bool{true}},
	{ID: 2, Title: "A new hub for Home?", Icon: "network", Yes: "Yes, I did", No: "No", Careful: true, Wide: true,
		Text: "robin-laptop says it is Home's new hub. Did you do this?\n\nIf you didn't, say No: somebody may have one of your computers, " +
			"and wants the others to meet at theirs. This computer then keeps to the old hub.",
		Facts: []app.AskFact{{Label: "Hub", Name: "home.example.net, UDP port 24873"}, {Label: "Signed by", Name: "robin-laptop"}}},
	{ID: 3, Title: "Take a hub off Home?", Icon: "network", Yes: "Yes, I did", No: "No", Careful: true, Wide: true,
		Text: "robin-desktop is to be no hub of Home any more. Did you do this?\n\nIf you didn't, say No: somebody may have one of your computers, " +
			"and wants to cut the others off. This computer then keeps to the old hub.",
		Facts: []app.AskFact{{Label: "Hub", Name: "home.example.net, UDP port 24873"}, {Label: "Signed by", Name: "robin-laptop"}}},
}

// The text of a wide question starts at the left edge of the question, over
// the labels, and runs to the right one.
func TestAWideQuestionsTextRunsAcross(t *testing.T) {
	for _, q := range hubAsks {
		p, _, ui := promptStage(t, q, look.Themed{})
		var text *widget.Label
		walkNodes(p.dialog.Body, func(n gunim.Node) {
			if l, ok := n.(*widget.Label); ok && l.Text == q.Text {
				text = l
			}
		})
		if text == nil {
			t.Fatalf("%s: its text isn't shown", q.Title)
		}
		form, _ := ui.Bounds(formOf(p.dialog.Body))
		if r, ok := ui.Bounds(text); !ok || r.Min.X > form.Min.X+1 || r.Size().W < 0.8*form.Size().W || r.Max.Y > form.Min.Y {
			t.Errorf("%s: the text is at %v, and the form at %v", q.Title, r, form)
		}
	}
}

// What is typed goes to its field at once, as in any question.
func TestAWideQuestionsFieldHasTheKeyboard(t *testing.T) {
	_, w, _ := promptStage(t, hubAsks[0], look.Themed{})
	w.Input(gi.TextInput{Text: "a code"})
	w.Input(gi.KeyPress{Key: gi.KeyEnter})
	w.Frame(time.Second / 60)
	if in, ok := next(t, w).(app.AskAnswered); !ok || !in.Yes || !slices.Equal(in.Answers, []string{"a code"}) {
		t.Fatalf("Enter answered %#v", in)
	}
}

// TestShotsHubAsks films the questions about hubs as they open. Run with
// KAKEL_SHOTS set to a folder, under a private X server.
func TestShotsHubAsks(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := phonesState()
	lightShots(t, win)
	publish(st)
	settle()
	for _, q := range hubAsks {
		st.Asks = []app.Ask{q}
		publish(st)
		for j := 1; j <= movingFrames; j += 4 {
			frames(4)
			gunimtest.WritePNG(t, filepath.Join(dir, fmt.Sprintf("ask%d-%s.png", q.ID, frameName(j))), gunimtest.Pixels(t, lastWindow))
		}
		settle()
		gunimtest.WritePNG(t, filepath.Join(dir, fmt.Sprintf("ask%d.png", q.ID)), gunimtest.Pixels(t, lastWindow))
		st.Asks = nil
		publish(st)
		settle()
	}
}
