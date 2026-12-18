package view

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"

	"github.com/marrasen/kakel/app"
)

// staysAsk is the question that removes a computer, as it opens.
func staysAsk() app.Ask {
	return app.Ask{ID: 41, Title: "Remove robin-laptop from Home?", Yes: "Remove", No: "Cancel", Danger: true, Wide: true, Stays: true,
		Text: "Until now robin-laptop could read your network's shared settings: the machines, their addresses, users, folders and host keys. " +
			"It may have copied any of that, and keeps what it copied: removing it can't take that back.\n\n" +
			"Robin-laptop let others into the network, or added a hub. If somebody else had robin-laptop, they may be theirs: those ticked go with it.",
		Facts: []app.AskFact{{Label: "Device key", Name: "SHA256:8dKq1m…", Note: "robin-laptop, a laptop or desktop"}},
		Ticks: []string{"Remove robin-mini too, here since 18:40"}, Ticked: []bool{true},
		Later: app.AskLater{Prompt: "Recovery sheet"}}
}

// staysState is a window with the question q open.
func staysState(q app.Ask) app.State {
	return app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1, Asks: []app.Ask{q}}
}

// A yes leaves the question open, and it says what is being done. What went
// wrong, and the field for the sheet, fold open in it, a little each frame,
// with the keyboard in the field. The same question is answered again.
func TestAQuestionThatStaysFoldsOpen(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	q := staysAsk()
	publish(staysState(q))
	settle()
	d, more := win.ask, win.askMore
	if d == nil || more == nil {
		t.Fatal("the question isn't open")
	}
	high := func(n gunim.Node) float32 { r, _ := lastUI.Bounds(n); return r.Size().H }
	shut := high(d.Body)
	q.Busy = "Removing robin-laptop…"
	publish(staysState(q))
	settle()
	if win.ask != d || !d.OK().Disabled {
		t.Fatal("while it is removed, the question went, or takes another yes")
	}
	q.Busy, q.Problem = "", "The hub was given other changes of the network before this one."
	q.Later.Open, q.Later.Text = true, "Somebody may be working against this, with robin-laptop or another computer of yours."
	publish(staysState(q))
	was, most, moved := high(more.laterF), float32(0), 0
	for range 120 {
		frames(1)
		now := high(more.laterF)
		if now != was {
			moved++
			most = max(most, now-was)
		}
		was = now
	}
	if moved < 5 || most > was/2 {
		t.Errorf("the field came in %d steps, the largest %v of %v", moved, most, was)
	}
	if win.ask != d || d.OK().Disabled || high(d.Body) <= shut {
		t.Error("the question didn't grow, or takes no answer")
	}
	if lastUI.Focused() != gunim.Node(more.field) {
		t.Errorf("the keyboard is on %T", lastUI.Focused())
	}
	typeText("K7QF-2MXA")
	pressKey(gi.KeyEnter, 0)
	for {
		select {
		case env := <-lastWindow.Client().Intents():
			if a, ok := env.Intent.(app.AskAnswered); ok {
				if !a.Yes || a.Later != "K7QF-2MXA" || len(a.Answers) != 1 || a.Answers[0] != "yes" {
					t.Errorf("answered %+v", a)
				}
				if win.ask != d {
					t.Error("the yes closed it")
				}
				return
			}
		default:
			t.Fatal("Enter answers nothing")
		}
	}
}

// While the last answer is carried out, another question, as the one that
// unlocks the secrets for it, shows in its place, and it comes back after.
func TestABusyQuestionLeavesRoomForAnother(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	q := staysAsk()
	q.Busy = "Unlock your secrets…"
	st := staysState(q)
	publish(st)
	settle()
	if win.askID != q.ID {
		t.Fatal("the question isn't open")
	}
	st.Asks = append(st.Asks, app.Ask{ID: 42, Title: "Unlock your secrets", Prompts: []string{"Passphrase"}, Secret: []bool{true}, Yes: "Unlock"})
	publish(st)
	settle()
	if win.askID != 42 {
		t.Fatalf("question %d shows", win.askID)
	}
	st.Asks = st.Asks[:1]
	publish(st)
	settle()
	publish(st)
	settle()
	if win.askID != q.ID || win.ask == nil {
		t.Fatalf("question %d shows after it", win.askID)
	}
}

// TestShotsStays writes the question that removes a computer, with frames of
// each change. Run with KAKEL_SHOTS and DISPLAY set, as TestShots is.
func TestShotsStays(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "stays-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			shot(name + "-" + frameName(i))
		}
		settle()
		shot(name)
	}
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	lightShots(t, win)
	q := staysAsk()
	publish(staysState(q))
	moving("opens")
	q.Busy = "Removing robin-laptop…"
	publish(staysState(q))
	moving("busy")
	q.Busy, q.Problem = "", "The hub or relay at home.example.net, UDP port 24873 was given other changes of the network before this one, so an admin key doesn't remove the computer now. The recovery sheet does."
	q.Later.Open, q.Later.Text = true, "Somebody may be working against this, with robin-laptop or another computer of yours. "+
		"Your recovery sheet removes robin-laptop whatever they do, as long as one hub answers. A new sheet replaces it, shown once.\n\n"+
		"Since you opened this, an admin key removed robin-cabin, and let in a laptop or desktop. The sheet undoes what robin-laptop did of it."
	publish(staysState(q))
	moving("sheet")
	q.Problem = "There is no recovery code in that: copy the whole sheet, or type its code."
	publish(staysState(q))
	moving("refused")
	st := staysState(q)
	st.Asks = nil
	publish(st)
	moving("gone")
}
