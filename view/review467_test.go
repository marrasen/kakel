package view

import (
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
)

// Review of #467. A join waits six minutes after its invite ran out, and up to a
// day where the hub can't be asked. The page says all that time that the invite is
// good, and to pick the words.
func TestReview467AnInviteThatRanOutIsNotCalledGood(t *testing.T) {
	st := waitingOf("anchor lemon quiet stone")
	st.Network.Join.Until = time.Now().Add(-3 * time.Hour)
	tab, _ := stepsWindow(t, st)
	if said := openTexts(tab.pages); strings.Contains(said, "The invite is good until") {
		t.Errorf("three hours after the invite ran out:\n%s", said)
	}
}

// Review of #467. The question comes up by itself. A click meant for what was under
// it, a few frames after it came, picks a set of words: the right one in one of
// three.
func TestReview467AClickAsTheQuestionComesPicksNothing(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 800))
	st := joinOf("")
	publish(st)
	settle()
	st.Asks = []app.Ask{wordsAsk()}
	// Where the middle set stands at rest.
	publish(st)
	settle()
	at := pickAt(t, win, wordsAsk().Words[1])
	st.Asks = nil
	publish(st)
	settle()
	drain()
	q := wordsAsk()
	q.ID = 8
	st.Asks = []app.Ask{q}
	publish(st)
	frames(4) // some 70 ms
	lastWindow.Input(gi.PointerMove{Pos: at})
	lastWindow.Input(gi.PointerDown{Pos: at, Button: gi.ButtonPrimary})
	frames(1)
	lastWindow.Input(gi.PointerUp{Pos: at, Button: gi.ButtonPrimary})
	frames(2)
	for _, in := range stepIntents() {
		if a, ok := in.(app.AskAnswered); ok && a.Yes {
			t.Errorf("a click 70 ms after the question came answers %+v", a)
		}
	}
}

func pickAt(t *testing.T, win *Window, words string) geom.Point {
	t.Helper()
	var at geom.Point
	var found bool
	walkNodes(win.ask.Body, func(n gunim.Node) {
		if b, ok := n.(*widget.Button); ok && b.Label == words {
			if r, ok := lastUI.Bounds(b); ok {
				at, found = r.Center(), true
			}
		}
	})
	if !found {
		t.Fatalf("no button %q", words)
	}
	return at
}
