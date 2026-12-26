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
)

// staysAsk is the question that removes a computer, as it opens.
func staysAsk() app.Ask {
	return app.Ask{ID: 41, Title: "Remove robin-laptop from Home?", Yes: "Remove", No: "Cancel", Danger: true, Wide: true, Stays: true,
		Text: "Until now robin-laptop could read your network's shared settings: the machines, their addresses, users, folders and host keys. " +
			"It could open windows with Everything on your computers, and sign in to the shared machines that know its key. " +
			"It may have copied any of that, and keeps what it copied: removing it can't take that back.\n\n" +
			"Once removed, the hub refuses it, your computers hang up on it, and what changes after is sealed with a new key it never gets. " +
			"Its key is taken off the shared machines this kakel reaches, and a forwarded SSH agent no longer answers it. " +
			"Its admin key can't change who is in the network any more.",
		Facts: []app.AskFact{{Label: "Device key", Name: "SHA256:8dKq1m…", Note: "robin-laptop, a laptop or desktop"}},
		Ticks: []string{"Give Robin's phone new codes here"}, Ticked: []bool{true},
		List: app.AskPart{Open: true, Text: "robin-laptop let these into Home. They stay, unless you tick them. If somebody else had robin-laptop, remove those you don't know.",
			Rows: []app.AskRow{{ID: "mini", Label: "Remove robin-mini too", Detail: "Let in at 18:40."}, {ID: "nas", Label: "Remove robin-nas too"}}},
		Later: app.AskPart{Prompt: "Recovery sheet"}}
}

// staysSheet is q with the list that the sheet signs open, of n computers.
func staysSheet(q app.Ask, n int) app.Ask {
	rows := []app.AskRow{
		{ID: "laptop", Label: "robin-laptop, laptop or desktop", Detail: "Removed from the network.", Head: "Look at these first", Fixed: true},
		{ID: "mini", Label: "robin-mini, laptop or desktop", Detail: "The robin-mini in the network now. Let in by robin-laptop at 18:40.", Ticked: true},
		{ID: "key", Label: "An unknown admin key", Detail: "It belongs to none of your computers, and whoever has it can change the network. Added by robin-laptop at 18:42."},
		{ID: "desk", Label: "robin-desktop (this computer)", Head: "Also in the network", Ticked: true, Fixed: true},
		{ID: "nas", Label: "robin-nas, server", Ticked: true},
	}
	for i := len(rows); i < n+2; i++ {
		rows = append(rows, app.AskRow{ID: fmt.Sprint("box", i), Label: fmt.Sprintf("robin-box-%d, server", i-4), Ticked: true})
	}
	rows = append(rows, app.AskRow{ID: "hub", Label: "The hub on robin-nas", Ticked: true, With: "nas"},
		app.AskRow{ID: "phone", Label: "Robin's phone, a phone", Ticked: true},
		app.AskRow{ID: "cabin", Label: "robin-cabin, server", Head: "Not in the network now",
			Detail: "Removed by robin-laptop at 18:45. Leave it unticked if it was lost or stolen. Tick it only to put it back: if it stays away then, it needs a new invite."},
		app.AskRow{ID: "mini-was", Label: "robin-mini, laptop or desktop",
			Detail: "Not the robin-mini in the network now. Removed by robin-desktop at 17:10. Leave it unticked if it was lost or stolen. Tick it only to put it back: if it stays away then, it needs a new invite."})
	q.Problem = "The hub at home.example.net, UDP port 24873 was given other changes of the network before this one, so an admin key doesn't remove the computer now. The recovery sheet does."
	q.List.Open = false
	q.Later = app.AskPart{Open: true, Prompt: "Recovery sheet", Rows: rows,
		Text: "Somebody may be working against this, with robin-laptop or another computer of yours. " +
			"Your recovery sheet removes robin-laptop whatever others do, as long as one hub answers. A new sheet replaces it, shown once.\n\n" +
			"After this, your network is exactly this list. Ticked stays, and the rest is removed: untick what isn't yours."}
	return q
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
	q.List.Open = false
	q.Later.Open, q.Later.Text = true, "Somebody may be working against this, with robin-laptop or another computer of yours."
	publish(staysState(q))
	was, most, moved := high(more.later.fold), float32(0), 0
	for range 120 {
		frames(1)
		now := high(more.later.fold)
		if now != was {
			moved++
			most = max(most, now-was)
		}
		was = now
	}
	if moved < 5 || most > was/2 {
		t.Errorf("the field came in %d steps, the largest %v of %v", moved, most, was)
	}
	if win.ask != d || d.OK().Disabled || high(d.Body) == shut {
		t.Error("the question didn't grow, or takes no answer")
	}
	if lastUI.Focused() != gunim.Node(more.later.field) {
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

// In the smallest window the list is in view as it opens, over the rest of the
// question, and the field for the sheet as that opens, though the user had
// scrolled down.
func TestWhatIsTickedIsInViewInASmallWindow(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 640))
	q := staysAsk()
	publish(staysState(q))
	settle()
	more := win.askMore
	inView := func(what string, n gunim.Node) {
		t.Helper()
		r, ok := lastUI.Bounds(n)
		body, _ := lastUI.Bounds(win.ask)
		ok1, _ := lastUI.Bounds(win.ask.OK())
		if !ok || r.Empty() || r.Min.Y < body.Min.Y+40 || r.Max.Y > ok1.Min.Y {
			t.Errorf("%s is at %v, with the button at %v", what, r, ok1)
		}
	}
	for _, r := range more.list.rows {
		inView("a row", r.box)
	}
	lastUI.Reveal(more.ticks[0])
	settle()
	publish(staysState(staysSheet(q, 40)))
	settle()
	inView("the field", more.later.field)
	inView("what is wrong", more.problem)
}

// As a computer is unticked, what the sheet does with the synced secrets on this one
// changes. Its row says so in its place: the rows stay, and the new words come in a
// little each frame.
func TestWhatARowSaysChangesInItsPlace(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	q := staysSheet(staysAsk(), 3)
	const at = 3
	notes := []string{"It may not open your synced passwords, notes and SSH keys.",
		"Your recovery sheet lets it open your synced passwords, notes and SSH keys, as no other computer that stays may open them."}
	says := func(note string) app.State {
		q.Later.Rows = slices.Clone(q.Later.Rows)
		q.Later.Rows[at].Note = note
		return staysState(q)
	}
	publish(says(notes[0]))
	settle()
	part := win.askMore.later
	row, rows := part.rows[at], part.rowsF
	if row.note == nil || row.note.Text != notes[0] {
		t.Fatal("the row doesn't say it")
	}
	high := func() float32 { r, _ := lastUI.Bounds(row.box); return r.Size().H }
	was, start, moved := high(), high(), 0
	lastUI.Focus(part.rows[4].box)
	publish(says(notes[1]))
	for range 60 {
		frames(1)
		if now := high(); now != was {
			was, moved = now, moved+1
		}
	}
	if part.rowsF != rows || part.rows[at] != row || row.note.Text != notes[1] {
		t.Error("other rows took the place of those there were")
	}
	if lastUI.Focused() != gunim.Node(part.rows[4].box) {
		t.Error("the keyboard left the row that was ticked")
	}
	if was <= start || moved < 5 {
		t.Errorf("the row grew from %v to %v in %d steps", start, was, moved)
	}
}

// So it is in a window with room for nearly all of it.
func TestWhatIsWrongIsInViewInALargeWindow(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1400, 900))
	publish(staysState(staysAsk()))
	settle()
	q := staysSheet(staysAsk(), 3)
	q.Later.Rows, q.Later.Wait = nil, true
	publish(staysState(q))
	settle()
	publish(staysState(staysSheet(staysAsk(), 3)))
	settle()
	r, _ := lastUI.Bounds(win.askMore.problem)
	if d, _ := lastUI.Bounds(win.ask.Body); r.Empty() || r.Min.Y < 60 {
		t.Errorf("what is wrong is at %v, in a body at %v", r, d)
	}
}

// A row ticked is told to the program, and one that goes with it follows it.
// The same rows sent again leave the boxes as the user has them, and others
// grow in as those shrink away.
func TestRowsOfAQuestionAreTicked(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	q := staysSheet(staysAsk(), 3)
	publish(staysState(q))
	settle()
	part := win.askMore.later
	box := func(id string) *widget.Checkbox {
		for _, r := range part.rows {
			if r.ID == id {
				return r.box
			}
		}
		t.Fatalf("no row %s", id)
		return nil
	}
	told := func() (rows []string) {
		for {
			select {
			case env := <-lastWindow.Client().Intents():
				if a, ok := env.Intent.(app.AskAnswered); ok && a.Ticking {
					rows = a.Rows
				}
			default:
				return rows
			}
		}
	}
	told()
	lastUI.Focus(box("nas"))
	pressKey(gi.KeySpace, 0)
	lastWindow.Input(gi.KeyRelease{Key: gi.KeySpace, Time: time.Now()})
	settle()
	if rows := told(); rows == nil || slices.Contains(rows, "nas") || slices.Contains(rows, "hub") || !slices.Contains(rows, "mini") {
		t.Errorf("ticked now: %v", rows)
	}
	if !box("hub").Disabled || box("hub").Checked() {
		t.Error("the hub stays without its computer")
	}
	q.Problem = "There is no recovery code in that."
	publish(staysState(q))
	settle()
	if box("nas").Checked() {
		t.Error("the same rows again ticked it")
	}
	old := part.rowsF
	high := func(n gunim.Node) float32 { r, _ := lastUI.Bounds(n); return r.Size().H }
	was, steps := high(part.hold), 0
	q = staysSheet(staysAsk(), 12)
	publish(staysState(q))
	for range 120 {
		frames(1)
		if now := high(part.hold); now != was {
			was = now
			steps++
		}
	}
	if part.rowsF == old || steps < 5 || !box("nas").Checked() {
		t.Errorf("the new rows came in %d steps", steps)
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
	for size, n := range map[geom.Size]int{geom.Sz(1000, 640): 40, geom.Sz(1000, 641): 3, geom.Sz(1400, 900): 3, geom.Sz(1400, 901): 40} {
		t.Run(fmt.Sprintf("%vx%v", size.W, size.H), func(t *testing.T) {
			pre := fmt.Sprintf("%v-%d-", size.W, n)
			win, _, publish := windowStageOf(t, size)
			lightShots(t, win)
			q := staysAsk()
			publish(staysState(q))
			moving(pre + "opens")
			q.Busy = "Removing robin-laptop…"
			publish(staysState(q))
			moving(pre + "busy")
			q.Busy = ""
			waits := staysSheet(q, n)
			waits.Later.Rows, waits.Later.Wait, waits.Later.Text = nil, true, "kakel asks your hubs who is in the network…"
			publish(staysState(waits))
			moving(pre + "waits")
			q = staysSheet(q, n)
			publish(staysState(q))
			moving(pre + "sheet")
			lastUI.Reveal(win.askMore.later.rows[len(win.askMore.later.rows)-1].box)
			settle()
			shot(pre + "sheet-end")
			q.Problem = "There is no recovery code in that: copy the whole sheet, or type its code."
			publish(staysState(q))
			moving(pre + "refused")
			lastUI.Reveal(win.askMore.later.rows[3].box)
			settle()
			q.Later.Open, q.List.Open, q.Problem = false, true, ""
			publish(staysState(q))
			moving(pre + "back")
			st := staysState(q)
			st.Asks = nil
			publish(st)
			moving(pre + "gone")
		})
	}
}
