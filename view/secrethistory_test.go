package view

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/secrets"
)

// hsAt is when the made-up earlier values were replaced.
var hsAt = time.Date(2026, 12, 12, 14, 3, 0, 0, time.Local)

// hsEarlier are n made-up earlier values of GitHub, the newest first, with
// the first shown where shown is.
func hsEarlier(n int, shown bool) []app.SecretEarlier {
	var out []app.SecretEarlier
	for i := range n {
		from := ssLaptop
		if i%2 == 1 {
			from = ssDesktop
		}
		out = append(out, app.SecretEarlier{ID: fmt.Sprintf("e%03d", i), At: hsAt.Add(-time.Duration(i) * 26 * time.Hour),
			From: from, Name: "GitHub", User: "robin", Kind: secrets.Password, Changed: []secrets.Field{secrets.FieldValue}})
	}
	if shown && n > 0 {
		out[0].Shown, out[0].Value = true, "made-up-old-password"
	}
	return out
}

// hsState is the Secrets pane with GitHub's History as h has it.
func hsState(h *app.SecretHistory) app.State {
	items := ssItems(true, []string{"Office door"})
	for i := range items {
		if items[i].ID == "GitHub" || items[i].ID == "Office door" {
			items[i].Earlier = 3
		}
	}
	st := ssSecrets(ssOn(), items)()
	st.Secrets.History = h
	return st
}

// hsItem is the item id as the pane has it.
func hsItem(win *Window, id string) app.SecretItem {
	for _, it := range win.secrets.st.Items {
		if it.ID == id {
			return it
		}
	}
	return app.SecretItem{}
}

// hsOpen opens History on GitHub, as its menu does, with earlier values as
// given.
func hsOpen(t *testing.T, win *Window, publish func(app.State), earlier []app.SecretEarlier) *historyPage {
	t.Helper()
	publish(hsState(nil))
	settle()
	sentIntents()
	p := win.secrets
	p.openHistory(hsItem(win, "GitHub"), lastUI)
	if asked := sentOf[app.ShowSecretHistory](); len(asked) != 1 || asked[0].ID != "GitHub" {
		t.Fatalf("it asks for %+v", asked)
	}
	publish(hsState(&app.SecretHistory{ID: "GitHub", Name: "GitHub", Kind: secrets.Password, Read: true, Earlier: earlier}))
	return p.history
}

// History is in the row's menu, and slides in from the right, as Recently
// deleted does; Back slides the list in again and says the page went.
func TestHistorySlidesInFromTheRowsMenu(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	publish(hsState(nil))
	settle()
	p := win.secrets
	var labels []string
	for _, m := range p.moreItems(hsItem(win, "GitHub"), true) {
		labels = append(labels, m.Label)
	}
	if !slices.Contains(labels, "History") {
		t.Fatalf("the row's menu is %q", labels)
	}
	h := hsOpen(t, win, publish, hsEarlier(3, false))
	var xs []float32
	for range 20 {
		frames(1)
		if at, ok := lastUI.Bounds(h.node); ok {
			xs = append(xs, at.Min.X)
		}
	}
	if len(xs) < 3 || xs[0] < 20 || !slices.ContainsFunc(xs, func(x float32) bool { return x > 1 }) {
		t.Errorf("History doesn't slide in: %v", xs)
	}
	settle()
	if p.page != "history" || p.pages.Page() != h.node || h.title.Text != "History of GitHub" {
		t.Fatalf("the page is %q, titled %q", p.page, h.title.Text)
	}
	if len(historyRows(h)) != 3 {
		t.Errorf("it lists %d earlier values", len(historyRows(h)))
	}
	r := historyRows(h)[0]
	if r.when.Text != "12 December, 14:03, on robin-laptop" && !strings.HasPrefix(r.when.Text, "12 December") {
		t.Errorf("the first row says %q", r.when.Text)
	}
	sentIntents()
	p.back(lastUI)
	settle()
	if len(sentOf[app.CloseSecretHistory]()) != 1 {
		t.Error("Back doesn't say the page went")
	}
	if p.pages.Page() != gunim.Node(p.col) {
		t.Error("Back doesn't bring the list back")
	}
}

// historyRows are the rows h lists and has built, in order, but those
// shrinking out.
func historyRows(h *historyPage) []*historyRow {
	var out []*historyRow
	for _, k := range h.keys {
		if n, ok := h.list.Row(k); ok {
			if r, ok := n.(*historyRow); ok {
				out = append(out, r)
			}
		}
	}
	return out
}

// heightsOf is n's height on each of the next frames.
func rowHeights(n gunim.Node, count int) []float32 {
	var hs []float32
	for range count {
		frames(1)
		if at, ok := lastUI.Bounds(n); ok {
			hs = append(hs, at.Size().H)
		} else {
			hs = append(hs, 0)
		}
	}
	return hs
}

// between reports whether some of hs lie between lo and hi, neither: a
// fold that moves passes through them, one that pops doesn't.
func between(hs []float32, lo, hi float32) bool {
	return slices.ContainsFunc(hs, func(h float32) bool { return h > lo+0.5 && h < hi-0.5 })
}

// Show folds the value open under its row, and Hide folds it away again, frame
// by frame; Show and Hide take turns, each folding as the other comes. Show,
// Copy and Put Back send what they say.
func TestAShownEarlierValueFoldsOpenAndAway(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	h := hsOpen(t, win, publish, hsEarlier(3, false))
	settle()
	r := historyRows(h)[0]
	sentIntents()
	ssClick(r.showAt)
	if got := sentOf[app.ShowEarlierValue](); len(got) != 1 || got[0].Earlier != "e000" || got[0].Hide {
		t.Fatalf("Show sends %+v", got)
	}
	closed, _ := lastUI.Bounds(r)
	publish(hsState(&app.SecretHistory{ID: "GitHub", Name: "GitHub", Kind: secrets.Password, Read: true, Earlier: hsEarlier(3, true)}))
	hs := rowHeights(r, 30)
	open := hs[len(hs)-1]
	if open < closed.Size().H+10 || !between(hs, closed.Size().H, open) {
		t.Errorf("the value doesn't fold open: %v from %v", hs, closed.Size().H)
	}
	if r.value.Text != "made-up-old-password" {
		t.Errorf("it shows %q", r.value.Text)
	}
	if hide, ok := lastUI.Bounds(r.hideAt); !ok || hide.Size().W < 10 {
		t.Error("Hide hasn't come")
	}
	sentIntents()
	ssClick(r.hideAt)
	if got := sentOf[app.ShowEarlierValue](); len(got) != 1 || !got[0].Hide {
		t.Fatalf("Hide sends %+v", got)
	}
	publish(hsState(&app.SecretHistory{ID: "GitHub", Name: "GitHub", Kind: secrets.Password, Read: true, Earlier: hsEarlier(3, false)}))
	hs = rowHeights(r, 30)
	if !between(hs, closed.Size().H, open) || hs[len(hs)-1] > closed.Size().H+0.5 {
		t.Errorf("the value doesn't fold away: %v", hs)
	}
	settle()
	sentIntents()
	ssClick(r.copyB)
	if c := sentOf[app.CopyEarlierValue](); len(c) != 1 || c[0].Earlier != "e000" {
		t.Errorf("Copy sends %+v", c)
	}
	settle()
	ssClick(r.put)
	if b := sentOf[app.PutEarlierBack](); len(b) != 1 || b[0].Earlier != "e000" {
		t.Errorf("Put Back sends %+v", b)
	}
}

// A new earlier value grows in at the top, and the rows under it glide down;
// forgotten, the rows shrink out.
func TestEarlierValuesGrowInAndShrinkOut(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	h := hsOpen(t, win, publish, hsEarlier(2, false))
	settle()
	second := historyRows(h)[0]
	was, _ := lastUI.Bounds(second)
	more := append([]app.SecretEarlier{{ID: "new", At: hsAt.Add(time.Hour), From: ssLaptop, Name: "GitHub", Kind: secrets.Password}}, hsEarlier(2, false)...)
	publish(hsState(&app.SecretHistory{ID: "GitHub", Name: "GitHub", Kind: secrets.Password, Read: true, Earlier: more}))
	var ys []float32
	for range 30 {
		frames(1)
		if at, ok := lastUI.Bounds(second); ok {
			ys = append(ys, at.Min.Y)
		}
	}
	if len(ys) == 0 || ys[len(ys)-1] < was.Min.Y+10 || !between(ys, was.Min.Y, ys[len(ys)-1]) {
		t.Errorf("the rows under the new one don't glide down: %v from %v", ys, was.Min.Y)
	}
	settle()
	publish(hsState(&app.SecretHistory{ID: "GitHub", Name: "GitHub", Kind: secrets.Password, Read: true}))
	// The rows collapse in the list as the words for none fold in: they stay
	// a while, as the room they take closes.
	var nones []float32
	stay := 0
	for range 40 {
		frames(1)
		if _, ok := lastUI.Bounds(second); ok {
			stay++
		}
		if at, ok := lastUI.Bounds(h.noneAt); ok {
			nones = append(nones, at.Size().H)
		}
	}
	if stay < 5 || len(nones) == 0 || !between(nones, 0, nones[len(nones)-1]) {
		t.Errorf("forgotten, the rows don't shrink out: they stay %d frames, the words for none grow %v", stay, nones)
	}
	settle()
	if f := lastUI.Focused(); f != gunim.Node(h.back) {
		t.Errorf("forgotten, the keyboard is on %T, not Back", f)
	}
	if len(historyRows(h)) != 0 {
		t.Errorf("forgotten, %d rows are left", len(historyRows(h)))
	}
	if !strings.Contains(h.bar.label.Text, "No earlier values") {
		t.Errorf("the bar says %q", h.bar.label.Text)
	}
}

// Forget History… asks first: that it can't be undone, and that it reaches
// every computer, also those off. Forget sends it.
func TestForgetHistoryAsksFirst(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	h := hsOpen(t, win, publish, hsEarlier(3, false))
	settle()
	ssClick(h.forget)
	settle()
	d := win.dialog
	if d == nil {
		t.Fatal("no question")
	}
	body := d.Body.(*widget.Label).Text
	if d.Title != "Forget the history of GitHub?" || !d.Danger || !strings.Contains(body, "can't be undone") ||
		!strings.Contains(body, "all your other laptops and desktops") || !strings.Contains(body, "off or locked") ||
		!strings.Contains(body, "3 earlier values") {
		t.Fatalf("it asks %q: %q", d.Title, body)
	}
	sentIntents()
	lastUI.Send(d, d.OnAccept(lastUI))
	if got := sentOf[app.ForgetSecretHistory](); len(got) != 1 || got[0].ID != "GitHub" {
		t.Errorf("Forget sends %+v", got)
	}
}

// The page goes, back to the list, as its item goes: removed, or the
// secrets locked.
func TestHistoryGoesWithItsItem(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	hsOpen(t, win, publish, hsEarlier(3, false))
	settle()
	publish(hsState(nil))
	settle()
	if win.secrets.page != "" {
		t.Errorf("its item gone, the page %q stays", win.secrets.page)
	}
}

// Sync with my laptops and desktops of a kept item with earlier values asks,
// with the tick off: unticked, they are forgotten here; ticked, they go.
func TestLetSyncAsksAboutTheEarlierValues(t *testing.T) {
	for _, tick := range []bool{false, true} {
		win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
		publish(hsState(nil))
		settle()
		it := hsItem(win, "Office door")
		win.letSyncDialog(it, lastUI)
		settle()
		d := win.dialog
		var box *widget.Checkbox
		var says []string
		walkNodes(d.Body, func(n gunim.Node) {
			switch n := n.(type) {
			case *widget.Checkbox:
				box = n
			case *widget.Label:
				says = append(says, n.Text)
			}
		})
		if d.Title != "Sync Office door again?" || box == nil || box.Checked() ||
			!strings.Contains(strings.Join(says, " "), "3 earlier values") || !strings.Contains(strings.Join(says, " "), "forgotten, here and on your other laptops and desktops") {
			t.Fatalf("it asks %q", says)
		}
		if tick {
			box.SetChecked(true, lastUI)
			box.OnChange(true, lastUI)
		}
		sentIntents()
		lastUI.Send(d, d.OnAccept(lastUI))
		if got := sentOf[app.LetSecretSync](); len(got) != 1 || got[0].History != tick {
			t.Errorf("ticked %v, it sends %+v", tick, got)
		}
	}
}

// The export says that earlier values aren't in it, where any item has one.
func TestTheExportSaysEarlierValuesStay(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	publish(hsState(nil))
	settle()
	win.exportForm(lastUI)
	settle()
	var says []string
	walkNodes(win.dialog.Body, func(n gunim.Node) {
		if l, ok := n.(*widget.Label); ok {
			says = append(says, l.Text)
		}
	})
	if !strings.Contains(strings.Join(says, " "), "Earlier values under History aren't exported") {
		t.Errorf("the export says %q", says)
	}
}

// A long history scrolls: the rows past the window's foot are reached with
// the wheel.
func TestALongHistoryScrolls(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 560))
	h := hsOpen(t, win, publish, hsEarlier(60, false))
	settle()
	if h.list.Built() >= 60 {
		t.Errorf("all %d rows are built, not those in view", h.list.Built())
	}
	at, _ := lastUI.Bounds(h.list)
	for range 4 {
		lastWindow.Input(gi.Scroll{Pos: geom.Pt(at.Center().X, 300), Delta: geom.Pt(0, -3000), Time: time.Now()})
		settle()
	}
	if _, ok := h.list.Row(h.keys[len(h.keys)-1]); !ok {
		t.Error("scrolled down, the last row isn't there")
	}
	if _, ok := h.list.Row(h.keys[0]); ok {
		t.Error("scrolled down, the first row is still built")
	}
}
