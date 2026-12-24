package view

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/access"
	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/secrets"
)

// sentOf are the intents of type T sent since the last look.
func sentOf[T any]() []T {
	var out []T
	for _, in := range sentIntents() {
		if x, ok := in.(T); ok {
			out = append(out, x)
		}
	}
	return out
}

// ssOn is syncing as it stands on a desktop with the laptop in step.
func ssOn() app.SecretsSync {
	return app.SecretsSync{Shown: true, On: true, Syncs: true, Line: ssInStep, Tone: "good", Others: []string{ssLaptop},
		Kakels: []app.SecretsKakel{{Name: ssLaptop, Says: ssHasThem, Tone: "good"}, {Name: "cabin", Says: ssServer, Server: true}}}
}

// The switch and its line fold in under the header as the kakel joins a
// network, frame by frame, and fold away as it leaves.
func TestTheSwitchFoldsInUnderTheHeaderAndAway(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	items := ssItems(false, nil)
	none := ssSecrets(app.SecretsSync{}, items)()
	none.Secrets.Sync.Shown = false
	publish(none)
	settle()
	fold := win.secrets.strip.fold
	if fold.Open() {
		t.Fatal("the switch shows on a kakel in no network")
	}
	st := ssSecrets(app.SecretsSync{Line: ssOff}, items)()
	publish(st)
	var seen []float32
	for range 30 {
		frames(1)
		seen = append(seen, fold.Shown())
	}
	if !slices.ContainsFunc(seen, func(v float32) bool { return v > 0.05 && v < 0.95 }) || seen[len(seen)-1] < 0.99 {
		t.Errorf("it doesn't fold in: %v", seen)
	}
	if got := win.secrets.strip.sw.line.says.Text; got != ssOff {
		t.Errorf("its line says %q", got)
	}
	publish(none)
	seen = seen[:0]
	for range 30 {
		frames(1)
		seen = append(seen, fold.Shown())
	}
	if !slices.ContainsFunc(seen, func(v float32) bool { return v > 0.05 && v < 0.95 }) || seen[len(seen)-1] > 0.01 {
		t.Errorf("it doesn't fold away: %v", seen)
	}
}

// A click on the switch turns syncing on, and one on it when on turns it off.
func TestTheSwitchTurnsSyncingOnAndOff(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	publish(ssSecrets(app.SecretsSync{Line: ssOff}, ssItems(false, nil))())
	settle()
	sentIntents()
	ssClick(win.secrets.strip.sw.sw)
	if len(sentOf[app.SecretsSyncOn]()) != 1 {
		t.Fatal("the click didn't turn it on")
	}
	publish(ssSecrets(ssOn(), ssItems(true, nil))())
	settle()
	sentIntents()
	ssClick(win.secrets.strip.sw.sw)
	if len(sentOf[app.SecretsSyncOff]()) != 1 {
		t.Fatal("the click didn't turn it off")
	}
}

// While the secrets are locked the switch can't be clicked, and its line
// says why.
func TestLockedTheSwitchWaitsAndSaysSo(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	st := ssSecrets(app.SecretsSync{On: true, Syncs: true, Locked: true, Line: "Locked. Unlock to get what changed on robin-laptop."}, nil)()
	st.Secrets.Open = false
	publish(st)
	settle()
	if s := win.secrets.strip.sw; !s.sw.Disabled || !s.sw.Checked() || !strings.HasPrefix(s.line.says.Text, "Locked.") {
		t.Errorf("locked, the switch is disabled %v, on %v, and says %q", s.sw.Disabled, s.sw.Checked(), s.line.says.Text)
	}
}

// While this computer asks, its line turns, and the four words fold in under
// it, to pick on the other computer.
func TestWhileItAsksTheWordsShowUnderTheLine(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	publish(ssSecrets(app.SecretsSync{On: true, Line: "Waiting for your yes on robin-desktop. Pick these words there:", Tone: "busy",
		Words: "anchor lemon quiet stone"}, ssItems(false, nil))())
	settle()
	s := win.secrets.strip.sw
	if !s.wordsFold.Open() || s.words.Text != "anchor lemon quiet stone" {
		t.Errorf("the words are open %v: %q", s.wordsFold.Open(), s.words.Text)
	}
	if s.line.marks.Page() != gunim.Node(s.line.spin) {
		t.Error("the line doesn't turn while it waits")
	}
	if !accessSays("anchor lemon quiet stone") {
		t.Error("a screen reader doesn't get the words")
	}
}

// accessSays reports whether a screen reader gets text, in a node of the last
// window's.
func accessSays(text string) bool {
	var walk func(n *access.Node) bool
	walk = func(n *access.Node) bool {
		if strings.Contains(n.Name, text) || strings.Contains(n.Value, text) {
			return true
		}
		return slices.ContainsFunc(n.Children, walk)
	}
	return walk(lastWindow.Access().Root)
}

// Show on "kept twice" lists only the items kept twice, and its line says
// so. Show folds away as Close folds in, frame by frame: no button renames
// itself. Close lists them all again, and the line goes.
func TestShowListsOnlyTheItemsKeptTwice(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	sy := ssOn()
	sy.News = []app.SecretsNews{{Kind: app.NewsTwice, Text: "31 added here, 2 kept twice", Button: "Show"}}
	sy.Twice = []string{"GitHub", "GitHub (robin-laptop)", "Router at home", "Router at home (robin-laptop)"}
	items := ssItems(true, nil, "GitHub (robin-laptop)", "Router at home (robin-laptop)")
	publish(ssSecrets(sy, items)())
	settle()
	twice := win.secrets.strip.news[1]
	if !twice.fold.Open() || twice.says.Text != "31 added here, 2 kept twice" {
		t.Fatalf("the line is open %v: %q", twice.fold.Open(), twice.says.Text)
	}
	ssClick(twice.button)
	settle()
	if got := win.secrets.act.label.Text; !strings.HasPrefix(got, "4 of 28 secrets") {
		t.Errorf("Show lists %q", got)
	}
	if twice.says.Text != "The list shows only the 2 kept twice. Remove the ones you don't need." || twice.button.Label != "Show" ||
		twice.buttonAt.Open() || !twice.closeAt.Open() {
		t.Errorf("the line says %q, with %q open %v and Close open %v", twice.says.Text, twice.button.Label, twice.buttonAt.Open(), twice.closeAt.Open())
	}
	sentIntents()
	ssClick(twice.close)
	var shown []float32
	for range 20 {
		frames(1)
		shown = append(shown, twice.closeAt.Shown())
	}
	if !slices.ContainsFunc(shown, func(v float32) bool { return v > 0.05 && v < 0.95 }) {
		t.Errorf("Close doesn't fold away over frames: %v", shown)
	}
	settle()
	if got := win.secrets.act.label.Text; !strings.HasPrefix(got, "28 secrets") {
		t.Errorf("Close lists %q", got)
	}
	if seen := sentOf[app.SecretsNewsSeen](); len(seen) != 1 || seen[0].Kind != app.NewsTwice {
		t.Errorf("Close sends %+v", seen)
	}
}

// Recently deleted slides in over the list, from the right, as the list goes
// left; Put Back puts back the one picked; Back slides the list in again.
func TestRecentlyDeletedSlidesInAndPutsBack(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	sy := ssOn()
	sy.Listed = 1
	sy.Deleted = []app.DeletedItem{{Record: "r1", Name: "Old router", From: ssLaptop}}
	publish(ssSecrets(sy, ssItems(true, nil))())
	settle()
	sentIntents()
	ssClick(win.secrets.recent)
	if len(sentOf[app.ShowRecentlyDeleted]()) != 1 {
		t.Error("it doesn't ask for the list")
	}
	var xs []float32
	for range 20 {
		frames(1)
		if at, ok := lastUI.Bounds(win.secrets.deleted.table); ok {
			xs = append(xs, at.Min.X)
		}
	}
	if len(xs) == 0 || !slices.ContainsFunc(xs, func(x float32) bool { return x > 1 }) {
		t.Errorf("the page doesn't slide in: %v", xs)
	}
	settle()
	if win.secrets.page != "deleted" || win.secrets.pages.Page() != win.secrets.deleted.node {
		t.Fatal("the page isn't shown")
	}
	ssClick(win.secrets.deleted.put)
	if back := sentOf[app.PutSecretBack](); len(back) != 1 || back[0].Record != "r1" {
		t.Errorf("Put Back sends %+v", back)
	}
	win.secrets.back(lastUI)
	settle()
	if win.secrets.pages.Page() != gunim.Node(win.secrets.col) {
		t.Error("Back doesn't bring the list back")
	}
}

// Keep on this computer only asks first. It says that the others' copies stay
// as they are, and, ticked, that they are removed; the tick removes them.
// Ticked, Enter cancels: only OK itself removes the others' copies.
func TestKeepOnThisComputerOnlyAsksAndTheTickRemovesTheOthersCopies(t *testing.T) {
	for _, tick := range []bool{false, true} {
		win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
		items := ssItems(true, nil)
		publish(ssSecrets(ssOn(), items)())
		settle()
		it := items[slices.IndexFunc(items, func(it app.SecretItem) bool { return it.ID == "GitHub" })]
		win.keepHereDialog(it, []string{ssLaptop}, lastUI)
		settle()
		d := win.dialog
		if d == nil || d.Title != "Keep GitHub on this computer only?" {
			t.Fatalf("the question is %+v", d)
		}
		col := d.Body.(*widget.Flex)
		text := col.Children()[0].(*widget.Label).Text
		if !strings.Contains(text, "robin-laptop has a copy.") {
			t.Errorf("it says %q", text)
		}
		copies := col.Children()[1].(*widget.Label)
		if copies.Text != "Its copy on robin-laptop stays as it is now. From then on, nothing else keeps it unless you export it." {
			t.Errorf("of the copy it says %q", copies.Text)
		}
		box := col.Children()[2].(*widget.Checkbox)
		if box.Label != "Remove the copy on robin-laptop" {
			t.Errorf("the tick says %q", box.Label)
		}
		box.SetChecked(tick, lastUI)
		box.OnChange(tick, lastUI)
		if tick && copies.Text != "Its copy on robin-laptop is removed. From then on, nothing else keeps it unless you export it." {
			t.Errorf("ticked, of the copy it says %q", copies.Text)
		}
		// Ticked, OK is no longer the default: it fades to the danger look.
		want := widget.ButtonPrimary
		if tick {
			want = widget.ButtonDanger
		}
		frames(1)
		if d.OK().Kind != want {
			t.Errorf("ticked %v, OK is %v", tick, d.OK().Kind)
		}
		if tick {
			if !d.OK().Step(0) {
				t.Error("OK doesn't fade to its new look")
			}
		}
		sentIntents()
		if tick {
			lastUI.Focus(box)
			pressKey(gi.KeyEnter, 0)
			settle()
			sent := sentIntents()
			closed := slices.ContainsFunc(sent, func(in gunim.Intent) bool { _, ok := in.(app.DialogClosed); return ok })
			if slices.ContainsFunc(sent, func(in gunim.Intent) bool { _, ok := in.(app.KeepSecretHere); return ok }) || !closed {
				t.Fatalf("ticked, Enter sends %+v", sent)
			}
			win.keepHereDialog(it, []string{ssLaptop}, lastUI)
			settle()
			d = win.dialog
			col = d.Body.(*widget.Flex)
			col.Children()[2].(*widget.Checkbox).SetChecked(true, lastUI)
		}
		lastUI.Send(d, d.OnAccept(lastUI))
		frames(2)
		if kept := sentOf[app.KeepSecretHere](); len(kept) != 1 || kept[0].ID != "GitHub" || kept[0].OthersKeep == tick {
			t.Errorf("ticked %v, it sends %+v", tick, kept)
		}
	}
}

// Remove says where the item goes: on the others too, and under Recently
// deleted, for one that syncs; here alone for one kept on this computer only;
// as before where nothing syncs.
func TestRemoveSaysWhereItIsRemoved(t *testing.T) {
	synced := app.SecretItem{ID: "a", Name: "Old router", Synced: true}
	here := app.SecretItem{ID: "b", Name: "Office door", Here: true}
	for _, c := range []struct {
		items []app.SecretItem
		sy    app.SecretsSync
		want  string
	}{
		{[]app.SecretItem{synced}, ssOn(), "It is removed on robin-laptop too. You can put it back for 30 days, under Recently deleted."},
		{[]app.SecretItem{synced, {ID: "c", Name: "Bank", Synced: true}}, ssOn(), "They are removed on robin-laptop too. You can put them back for 30 days, under Recently deleted."},
		{[]app.SecretItem{here}, ssOn(), "It is on this computer only, and removed here alone. This can't be undone."},
		{[]app.SecretItem{{ID: "d", Name: "Bank"}}, app.SecretsSync{}, ""},
	} {
		if got := removeWords(c.items, c.sy); got != c.want {
			t.Errorf("for %+v: %q, want %q", c.items, got, c.want)
		}
	}
}

// The row's menu has Keep on this computer only for an item that syncs, and
// Sync again for one kept here, while the secrets sync; neither where they
// don't.
func TestTheRowsMenuKeepsHereOrSyncsAgain(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	items := ssItems(true, []string{"Office door"})
	publish(ssSecrets(ssOn(), items)())
	settle()
	p := win.secrets
	labels := func(id string) []string {
		it := items[slices.IndexFunc(items, func(it app.SecretItem) bool { return it.ID == id })]
		var out []string
		for _, m := range p.moreItems(it, true) {
			out = append(out, m.Label)
		}
		return out
	}
	if l := labels("GitHub"); !slices.Contains(l, "Keep on this computer only…") || slices.Contains(l, "Sync with my laptops and desktops") {
		t.Errorf("a synced item's menu: %q", l)
	}
	if l := labels("Office door"); !slices.Contains(l, "Sync with my laptops and desktops") {
		t.Errorf("a kept item's menu: %q", l)
	}
	publish(ssSecrets(app.SecretsSync{Shown: true, Line: ssOff}, ssItems(false, nil))())
	settle()
	if l := labels("GitHub"); slices.Contains(l, "Keep on this computer only…") {
		t.Errorf("not syncing, the menu has %q", l)
	}
}

// A row marked with Space keeps its mark as it is kept on this computer
// only, which gives it a row of its own (#557).
func TestAMarkStaysOnARowWhoseWhereChanges(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	publish(ssSecrets(ssOn(), ssItems(true, nil))())
	settle()
	win.secrets.table.SetMarked([]widget.Key{"GitHub", "Bank"})
	publish(ssSecrets(ssOn(), ssItems(true, []string{"GitHub"}))())
	settle()
	marked := win.secrets.table.Marked()
	if len(marked) != 2 || !slices.Contains(marked, widget.Key("GitHub\x00here")) {
		t.Errorf("marked are %q", marked)
	}
}

// giveAsk is the question that gives the secrets to a computer the desktop
// didn't let in.
func giveAsk() app.Ask {
	return app.Ask{ID: 7, Title: "Give robin-laptop your secrets?", Yes: "Allow", No: "Refuse", Careful: true,
		Text:  "It gets your 26 passwords, notes and SSH keys. Which four words does robin-laptop show? If it shows others, choose Refuse: somebody else may be asking in its name.",
		Words: []string{"window maple seven harbour", "anchor lemon quiet stone", "paper river candle north"}}
}

// The question that gives the secrets to a computer the desktop didn't let in
// has a button for each set of words, which a screen reader reads, and none
// picked as it opens: Refuse has the keyboard, so Enter and Escape refuse,
// and the set picked is the answer.
func TestTheGiveQuestionAnswersWithTheWordsPicked(t *testing.T) {
	for how, c := range map[string]struct {
		keys []gi.KeyPress
		want app.AskAnswered
	}{
		"Enter":  {[]gi.KeyPress{{Key: gi.KeyEnter}}, app.AskAnswered{ID: 7}},
		"Escape": {[]gi.KeyPress{{Key: gi.KeyEscape}}, app.AskAnswered{ID: 7}},
		"Tab, Tab, Enter": {[]gi.KeyPress{{Key: gi.KeyTab}, {Key: gi.KeyTab}, {Key: gi.KeyEnter}},
			app.AskAnswered{ID: 7, Yes: true, Answers: []string{"anchor lemon quiet stone"}}},
	} {
		t.Run(how, func(t *testing.T) {
			_, _, publish := windowStageOf(t, geom.Sz(1000, 760))
			st := ssSecrets(ssOn(), ssItems(true, nil))()
			st.Asks = []app.Ask{giveAsk()}
			publish(st)
			settle()
			drain()
			for _, words := range giveAsk().Words {
				if gearNamed(words) == nil {
					t.Errorf("a screen reader doesn't get %q", words)
				}
			}
			if got := focusedName(); got != "Refuse" {
				t.Fatalf("the keyboard is at %q", got)
			}
			for _, k := range c.keys {
				lastWindow.Input(k)
				frames(1)
				lastWindow.Input(gi.KeyRelease{Key: k.Key})
				frames(1)
			}
			settle()
			got := stepIntents()
			i := slices.IndexFunc(got, func(in any) bool { _, ok := in.(app.AskAnswered); return ok })
			if i < 0 || !reflect.DeepEqual(got[i], c.want) {
				t.Errorf("it answers %+v", got)
			}
		})
	}
}

// Settings › Network lists the other kakels under Passwords, notes and SSH keys, each
// with what it says; the line under the switch stays out while they say it.
func TestTheNetworkPageListsEachKakelUnderPasswordsAndNotes(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 960))
	publish(ssNetwork(ssOn(), true)())
	settle()
	s := win.settings.network.secretsSync
	if s == nil || !s.fold.Open() {
		t.Fatal("the section isn't shown")
	}
	lap, ok1 := widget.RowOf[*syncKakelRow](s.list, ssLaptop)
	cabin, ok2 := widget.RowOf[*syncKakelRow](s.list, "cabin")
	if !ok1 || !ok2 || lap.about.Text != ssHasThem || cabin.about.Text != ssServer || lap.icon.Icon == cabin.icon.Icon {
		t.Fatal("the rows don't say how each stands")
	}
	if s.sw.line.fold.Open() {
		t.Error("the line says again what the rows say")
	}
}

// The network's admin key says in Secrets what it is, and removing it asks
// first, saying what that means (#475).
func TestTheAdminKeySaysWhatItIs(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	items := ssItems(true, nil)
	admin := app.SecretItem{ID: "admin", Name: "Network admin key: Home", Kind: secrets.NetworkAdminKey, Here: true}
	items = append(items, admin)
	publish(ssSecrets(ssOn(), items)())
	settle()
	row := win.secrets.table.Row(secretKey(admin))
	if len(row.Cells) < 3 || row.Cells[1] != "Adds and removes your computers" || row.Cells[2] != "admin key" {
		t.Errorf("its row says %q", row.Cells)
	}
	win.confirmRemoveSecret(admin, lastUI)
	settle()
	if win.dialog == nil {
		t.Fatal("removing it asks nothing")
	}
	body := win.dialog.Body.(*widget.Label).Text
	if !strings.Contains(body, "this computer adds and removes your computers") || !strings.Contains(body, "the network goes on") || !win.dialog.Danger {
		t.Errorf("it asks %q", body)
	}
}
