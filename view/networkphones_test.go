package view

import (
	"maps"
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
)

// Add a phone opens with "phone" filled in and selected, shows one code
// at a time, goes to the next with its step, and leaves the phone in the
// list. A server's list has no button to add one.
func TestAddAPhonePage(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := phonesState()
	publish(st)
	settle()
	tab := win.settings.network
	if !tab.phones.adds.Open() || !tab.phones.none.Open() {
		t.Fatal("an admin kakel with no phone shows no button, or no word that there is none")
	}

	codes := func() []string {
		var out []string
		walkNodes(tab.pages, func(n gunim.Node) {
			if q, ok := n.(*widget.QRCode); ok {
				out = append(out, q.Text)
			}
		})
		return out
	}
	show := func(add app.NetPhoneAdd) {
		st.Network.PhoneAdd = &add
		publish(st)
		settle()
	}
	add := app.NetPhoneAdd{Seq: 1, Steps: []app.NetPhoneStep{{Label: "Name"}, {Label: "home", Code: true}, {Label: "Start page"}},
		Relays: []app.NetPhoneRelay{{Address: "home.example.net:7443", Name: "home", AskHost: true}}}
	show(add)
	var name *widget.TextField
	walkNodes(tab.pages, func(n gunim.Node) {
		if f, ok := n.(*widget.TextField); ok && name == nil {
			name = f
		}
	})
	if from, to := name.Selection(); name.Text() != "phone" || from != 0 || to != 5 {
		t.Fatalf("the name field holds %q, selected %d to %d", name.Text(), from, to)
	}
	if lastUI.Focused() != gunim.Node(name) {
		t.Fatalf("the keyboard is at %T, not the name", lastUI.Focused())
	}
	if len(codes()) != 0 {
		t.Fatal("a code shows before the phone is named")
	}
	add.Step, add.At, add.Name, add.Code = 1, 1, "pixel", app.NetPhoneCode{Text: testPhoneCode("home"), Relay: "home", Tunnel: "home"}
	show(add)
	if got := codes(); !slices.Equal(got, []string{testPhoneCode("home").Text()}) {
		t.Fatalf("%d codes show at the first relay's step, not its one", len(got))
	}
	add.Step, add.At, add.Code = 2, 2, app.NetPhoneCode{Start: true, Text: app.HidePhoneText("http://10.98.99.1")}
	show(add)
	if got := codes(); !slices.Equal(got, []string{"http://10.98.99.1"}) {
		t.Fatalf("the last step shows %d codes", len(got))
	}
	st.Network.PhoneAdd, st.Network.Phones = nil, []app.NetPhone{{ID: "f1", Name: "pixel", Here: true, Known: true}}
	publish(st)
	// The row grows in a moment after the page.
	frames(60)
	settle()
	if len(codes()) != 0 || tab.phones.none.Open() || tab.phones.list.Children() == nil {
		t.Fatal("after Done the phone is not in the list, or a code still shows")
	}
	st.Network.Admin, st.Network.Role = false, "server"
	publish(st)
	settle()
	if tab.phones.adds.Open() {
		t.Fatal("a server shows Add a phone…")
	}
}

// A screen reader is told once that the phone reached a relay, as the tick
// comes: on that relay's page, and after the page went on to the next.
func TestAPhoneReachingARelayIsSpoken(t *testing.T) {
	_, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := phonesState()
	steps := func(name, home, picard bool) []app.NetPhoneStep {
		return []app.NetPhoneStep{{Label: "Name", Done: name}, {Label: "home", Reaches: "home", Done: home, Code: true}, {Label: "picard", Reaches: "picard", Done: picard, Code: true}, {Label: "Start page"}}
	}
	said := func(want ...string) {
		t.Helper()
		var got []string
		for _, s := range lastWindow.Offscreen().Announced() {
			if strings.Contains(s, "reached") {
				got = append(got, s)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("a screen reader is told %q, want %q", got, want)
		}
	}
	show := func(step int, relay string, reached bool, s []app.NetPhoneStep) {
		st.Network.PhoneAdd = &app.NetPhoneAdd{Seq: 1, Step: step, At: step, Name: "pixel", Steps: s,
			Code: app.NetPhoneCode{Text: testPhoneCode(relay), Relay: relay, Tunnel: relay, Reached: reached}}
		publish(st)
		settle()
	}
	show(0, "", false, steps(false, false, false))
	show(1, "home", false, steps(true, false, false))
	said()
	show(1, "home", true, steps(true, true, false))
	said("pixel reached home")
	show(2, "picard", false, steps(true, true, false))
	said("pixel reached home")
	show(3, "picard", false, steps(true, true, false))
	show(3, "picard", false, steps(true, true, true))
	said("pixel reached home", "pixel reached picard")
}

// The words of a code page stand beside the code where there is room, and
// under it in a narrow pane, getting there over several frames. The
// numbered lines start at one x either way.
func TestPhoneCodeInANarrowPane(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := phonesState()
	publish(st)
	settle()
	st.Network.PhoneAdd = &app.NetPhoneAdd{Seq: 1, Step: 1, At: 1, Name: "pixel", Steps: []app.NetPhoneStep{{Label: "Name"}, {Label: "home", Code: true}, {Label: "Start page"}},
		Code: app.NetPhoneCode{Text: testPhoneCode("home"), Relay: "home", Tunnel: "home"}}
	publish(st)
	settle()
	var code *widget.QRCode
	var does []*widget.RichText
	walkNodes(win.settings.network.pages, func(n gunim.Node) {
		switch n := n.(type) {
		case *widget.QRCode:
			code = n
		case *widget.RichText:
			does = append(does, n)
		}
	})
	if code == nil || len(does) != 3 {
		t.Fatalf("the page has the code %v and %d lines", code, len(does))
	}
	at := func(n gunim.Node) geom.Rect {
		t.Helper()
		b, ok := lastUI.Bounds(n)
		if !ok {
			t.Fatalf("%T is nowhere", n)
		}
		return b
	}
	oneX := func() {
		t.Helper()
		for _, d := range does[1:] {
			if at(d).Min.X != at(does[0]).Min.X {
				t.Fatalf("the numbered lines start at %v and %v", at(does[0]).Min.X, at(d).Min.X)
			}
		}
	}
	oneX()
	if at(does[0]).Min.X < at(code).Max.X {
		t.Fatal("in a wide pane the words are not beside the code")
	}
	lastWindow.Offscreen().Resize(geom.Sz(380, 900))
	frames(3)
	tall := []float32{at(win.settings.network.pages).Size().H}
	for range 60 {
		frames(1)
		if h := at(win.settings.network.pages).Size().H; h != tall[len(tall)-1] {
			tall = append(tall, h)
		}
	}
	if len(tall) < 5 {
		t.Fatalf("the page got to its narrow height at once: %v", tall)
	}
	oneX()
	if at(does[0]).Min.Y < at(code).Max.Y || at(does[0]).Size().W < 200 {
		t.Fatalf("in a narrow pane the words are at %v, the code at %v", at(does[0]), at(code))
	}
}

// What a phone's row says: how it came in last, and what to do about one
// whose codes are lost, whose adding was cut short or whose name isn't
// here.
func TestPhoneRowWords(t *testing.T) {
	now := time.Now()
	in := func(ago time.Duration) app.NetPhone {
		return app.NetPhone{ID: "f1", Name: "pixel", Known: true, Here: true, Status: true, Through: "Home", Handshake: now.Add(-ago), Endpoint: "203.0.113.9:4021"}
	}
	with := func(p app.NetPhone, edit func(*app.NetPhone)) app.NetPhone { edit(&p); return p }
	never := with(in(0), func(p *app.NetPhone) { p.Handshake, p.Through = time.Time{}, "" })
	for _, c := range []struct {
		p           app.NetPhone
		about, note string
		on          bool
	}{
		{in(2 * time.Second), "through Home · handshake just now", "", true},
		{in(14 * time.Second), "through Home · handshake 10 s ago", "", true},
		{in(2*time.Minute + 5*time.Second), "through Home · handshake 2 min ago", "", true},
		{in(phoneFresh + time.Second), "Home · 3 min ago", "", false},
		{in(73 * time.Hour), "Home · 3 days ago", "", false},
		{never, "never connected", "", false},
		{with(never, func(p *app.NetPhone) { p.Unheard = []string{"picard"} }), "waiting for picard to say when it connected", "", false},
		{with(never, func(p *app.NetPhone) { p.NewKey = true }), "hasn't used its new key yet", "", false},
		{with(never, func(p *app.NetPhone) { p.Lost, p.Here = true, false }), "never connected", "codes lost: give it a new key", false},
		{with(in(0), func(p *app.NetPhone) { p.Lost, p.Here = true, false }), "through Home · handshake just now", "codes lost: give it a new key", true},
		{with(never, func(p *app.NetPhone) { p.Known = false }), "never connected", "hasn't reached this kakel yet", false},
		{with(never, func(p *app.NetPhone) { p.CutShort = true }), "never connected", "unless you choose Show the codes again…", false},
		{app.NetPhone{Known: true, KeptBy: "desktop"}, "Its key is in desktop's secrets", "", false},
	} {
		note, _ := phoneNoteWords(c.p)
		if got := phoneStatusWords(c.p, now); got != c.about || (note == "") != (c.note == "") || !strings.Contains(note, c.note) || phoneOn(c.p, now) != c.on {
			t.Errorf("%+v: %q, note %q, on %v", c.p, got, note, phoneOn(c.p, now))
		}
	}
}

// A phone with kakel on it says what it may use first, by the hub it came
// in through, as drawn; and says on its row that it is locked, unpaired, has
// a WireGuard code from before its hub showed kakel, or may use a computer
// whose kakel is too old.
func TestPhoneRowSaysWhatItUses(t *testing.T) {
	now := time.Now()
	p := app.NetPhone{ID: "f1", Name: "pixel", Known: true, Here: true, Status: true, Through: "home", Handshake: now.Add(-2*time.Minute - 5*time.Second), Uses: "all your computers"}
	if got := phoneUsesWords(p, now); got != "all your computers · via home · 2 min ago" {
		t.Errorf("%q", got)
	}
	p.Uses, p.Handshake, p.Through = "laptop and nas", time.Time{}, ""
	if got := phoneUsesWords(p, now); got != "laptop and nas · never connected" {
		t.Errorf("%q", got)
	}
	p.Kakel = true
	for _, c := range []struct {
		edit func(*app.NetPhone)
		says string
	}{
		{func(p *app.NetPhone) { p.Locked = true }, "Choose Unlock from its menu"},
		{func(p *app.NetPhone) { p.Unpaired = true }, "kakel isn't paired with its browser yet"},
		{func(p *app.NetPhone) { p.OldCode = []string{"home"} }, "doesn't lead to kakel through home yet"},
		{func(p *app.NetPhone) { p.Old = []string{"nas"} }, "kakel on nas is too old to be used from the phone"},
	} {
		q := p
		c.edit(&q)
		if note, _ := phoneNoteWords(q); !strings.Contains(note, c.says) {
			t.Errorf("%+v: %q", q, note)
		}
	}
}

// The row's words and its dot fade from one state to the next, its line of
// trouble grows in, and the tooltip says where the phone comes from.
func TestPhoneRowFades(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := phonesState()
	p := app.NetPhone{ID: "f1", Name: "pixel", Known: true, Here: true, Status: true}
	st.Network.Phones = []app.NetPhone{p}
	publish(st)
	settle()
	var row *phoneRow
	walkNodes(win.settings.network.phones.list, func(n gunim.Node) {
		if r, ok := n.(*phoneRow); ok {
			row = r
		}
	})
	if row == nil {
		t.Fatal("no row for pixel")
	}
	lastUI.Reveal(row)
	settle()
	shows := func() string { return string(gunimtest.Pixels(t, lastWindow).Pix) }
	moves := func(what string, edit func(*app.NetPhone)) {
		t.Helper()
		edit(&p)
		st.Network.Phones = []app.NetPhone{p}
		was := shows()
		publish(st)
		seen := map[string]bool{was: true}
		for range 20 {
			frames(1)
			seen[shows()] = true
		}
		settle()
		if len(seen) < 4 {
			t.Errorf("%s: %d pictures on the way, so it popped", what, len(seen))
		}
	}
	moves("connected", func(p *app.NetPhone) {
		p.Through, p.Handshake, p.Endpoint = "home", time.Now(), "203.0.113.9:4021"
	})
	if row.tip.Text != "From 203.0.113.9:4021" || row.dot.Label != "connected" {
		t.Fatalf("the tooltip says %q, the dot %q", row.tip.Text, row.dot.Label)
	}
	high, _ := lastUI.Bounds(row)
	moves("codes lost", func(p *app.NetPhone) { p.Here, p.Lost = false, true })
	if now, _ := lastUI.Bounds(row); now.Size().H <= high.Size().H {
		t.Fatal("the line of trouble has no room")
	}
	moves("gone quiet", func(p *app.NetPhone) { p.Handshake = time.Now().Add(-72 * time.Hour) })
	if row.dot.Label != "not connected" {
		t.Fatalf("the dot says %q after three days", row.dot.Label)
	}
}

// A phone's menu: what it can use, its codes only where its key is and
// elsewhere where that is, and Unlock only while it is locked. A server
// has no menu.
func TestPhoneMenu(t *testing.T) {
	admin := app.NetworkState{Admin: true}
	p := app.NetPhone{ID: "f1", Name: "pixel", Known: true, Here: true, KeptBy: "laptop"}
	elsewhere, lost := p, p
	elsewhere.Here = false
	lost.Here, lost.Lost = false, true
	for _, c := range []struct {
		p    app.NetPhone
		says string
		dead bool
	}{{p, "Show the codes again…", false}, {elsewhere, "pixel's codes are on laptop", true}, {lost, "pixel's codes are lost", true}} {
		items, does := phoneMenu(c.p, admin)
		if len(items) != 5 || len(does) != 5 || items[0].Label != "What it can use…" || items[2].Label != c.says || items[2].Disabled != c.dead || items[3].Disabled || !items[4].Danger {
			t.Errorf("%+v: %+v", c.p, items)
		}
		if does[0] != (app.NetworkPhoneUse{ID: "f1"}) || does[1] != (app.NetworkPhoneRename{ID: "f1"}) || does[2] != (app.NetworkPhoneCodes{ID: "f1"}) ||
			does[3] != (app.NetworkPhoneNewKey{ID: "f1"}) || does[4] != (app.NetworkPhoneRemove{ID: "f1"}) {
			t.Errorf("the items do %+v", does)
		}
	}
	locked := p
	locked.Locked = true
	items, does := phoneMenu(locked, admin)
	if len(items) != 6 || items[4].Label != "Unlock" || does[4] != (app.NetworkPhoneUnlock{ID: "f1"}) {
		t.Errorf("a locked phone's menu: %+v", items)
	}
	if items, _ := phoneMenu(p, app.NetworkState{}); items != nil {
		t.Error("a server has a menu")
	}
	if items, _ := phoneMenu(p, app.NetworkState{Admin: true, Busy: "Removing tablet…"}); slices.ContainsFunc(items, func(it widget.MenuItem) bool { return !it.Disabled }) {
		t.Error("the menu can be used while something runs")
	}
}

// The words under a code: what the relay carries, live, and nothing said
// of whose the relay is, which kakel can't know.
func TestPhoneCodeWords(t *testing.T) {
	c := app.NetPhoneCode{Relay: "picard", Carries: []string{"SSH on nas"}, SSH: true}
	want := "Through picard, pixel opens SSH on nas. Whoever controls picard could open the same. SSH stays safe, as it asks for a sign-in of its own."
	if got := phoneCarriesWords("pixel", c); got != want {
		t.Errorf("%q\nnot\n%q", got, want)
	}
	c.Carries, c.SSH = nil, false
	if got := phoneCarriesWords("pixel", c); got != "The phone has no program to open through picard yet." {
		t.Errorf("%q", got)
	}
	for _, relay := range []string{"home", "picard"} {
		got := phoneKeepWords("pixel", app.NetPhoneCode{Relay: relay})
		if !strings.Contains(got, capitalWord(relay)+" is the computer that lets the phone in") || strings.Contains(got, "your own box") {
			t.Errorf("%s: %q", relay, got)
		}
	}
}

// What the phone is for sits in Other programs on the step Computers,
// open with None: a tick for each port and a field for one more. Next
// sends the choice, those ticked and the port typed, and the name's step
// after it has Back.
func TestAddAPhoneAsksWhatItIsFor(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := phonesState()
	steps := []app.NetPhoneStep{{Label: "Computers"}, {Label: "Name"}, {Label: "home", Code: true}, {Label: "Start page"}}
	st.Network.PhoneAdd = &app.NetPhoneAdd{Seq: 1, Title: "Add a phone", Steps: steps,
		Use: &app.NetPhoneUse{Use: app.NetUseNone, PIN: true, Computers: []app.NetPhoneComputer{{ID: "d1", Name: "laptop", Here: true}}},
		For: &app.NetPhoneFor{Ports: []app.NetPhoneForPort{
			{Kakel: "d1", Port: "T3 Code", Label: "T3 Code on laptop", Where: "127.0.0.1:3773"},
			{Kakel: "d2", Port: "SSH", Label: "SSH on cabin", Where: "127.0.0.1:22", SSH: true}}}}
	publish(st)
	settle()
	tab := win.settings.network
	var boxes []*widget.Checkbox
	var field *widget.TextField
	var section *widget.Section
	buttons := map[string]*widget.Button{}
	look := func() {
		boxes, field, section, buttons = nil, nil, nil, map[string]*widget.Button{}
		walkNodes(tab.pages, func(n gunim.Node) {
			switch w := n.(type) {
			case *widget.Section:
				if section == nil && w.Title == "Other programs, such as T3 Code" {
					section = w
				}
			case *widget.Checkbox:
				// The ports' ticks, not the PIN's nor the computers'.
				if strings.HasPrefix(w.Detail, "At ") {
					boxes = append(boxes, w)
				}
			case *widget.TextField:
				if field == nil {
					field = w
				}
			case *widget.Button:
				buttons[w.Label] = w
			}
		})
	}
	look()
	if section == nil || !section.Open() {
		t.Fatal("Other programs is shut with None")
	}
	if len(boxes) != 2 || boxes[0].Label != "T3 Code on laptop" || boxes[1].Detail != "At 127.0.0.1:22 there. The phone needs an SSH app for it." {
		t.Fatalf("the ticks are %d", len(boxes))
	}
	if boxes[0].Checked() || boxes[1].Checked() {
		t.Fatal("a port is ticked before it is picked")
	}
	lastUI.Focus(boxes[0])
	labels := map[string]bool{}
	var nothing *widget.Fold
	walkNodes(tab.pages, func(n gunim.Node) {
		switch w := n.(type) {
		case *widget.Label:
			labels[w.Text] = true
		case *widget.Fold:
			walkNodes(w, func(n gunim.Node) {
				if l, ok := n.(*widget.Label); ok && strings.HasPrefix(l.Text, "With nothing picked, the phone still gets into your network.") {
					nothing = w
				}
			})
		}
	})
	if !slices.ContainsFunc(slices.Collect(maps.Keys(labels)), func(l string) bool {
		return strings.Contains(l, "Your other computers and all your phones can open the program too.")
	}) {
		t.Fatal("it doesn't say who gets the port typed")
	}
	if nothing == nil || !nothing.Open() {
		t.Fatal("it doesn't say that nothing picked opens nothing")
	}
	// Picking a port by the keyboard folds that line away, over some
	// frames, and unpicking it brings it back.
	tall := func() float32 { b, _ := lastUI.Bounds(nothing); return b.Size().H }
	high := tall()
	space := func() {
		lastWindow.Input(gi.KeyPress{Key: gi.KeySpace, Time: time.Now()})
		lastWindow.Input(gi.KeyRelease{Key: gi.KeySpace, Time: time.Now()})
	}
	space()
	seen := map[float32]bool{}
	for range 30 {
		frames(1)
		seen[tall()] = true
	}
	if !boxes[0].Checked() || nothing.Open() || tall() >= high || len(seen) < 4 {
		t.Fatalf("ticked %v, the line open %v, %v high from %v, by %d heights", boxes[0].Checked(), nothing.Open(), tall(), high, len(seen))
	}
	space()
	settle()
	if boxes[0].Checked() || !nothing.Open() {
		t.Fatal("the line doesn't come back")
	}
	boxes[1].SetChecked(true, lastUI)
	field.SetText("8080", lastUI)
	next := buttons["Next"]
	if next == nil {
		t.Fatal("there is no Next")
	}
	got, ok := next.OnClick(lastUI).(app.NetworkPhoneFor)
	if !ok || got.Use != app.NetUseNone || !got.PIN || !slices.Equal(got.Picked, []app.NetPhonePick{{Kakel: "d2", Port: "SSH"}}) || got.Other != "8080" {
		t.Fatalf("Next sends %+v", got)
	}
	steps[0].Done = true
	st.Network.PhoneAdd = &app.NetPhoneAdd{Seq: 1, Title: "Add a phone", Steps: steps, At: 1}
	publish(st)
	settle()
	look()
	if b := buttons["Back"]; b == nil || b.OnClick(lastUI) != (app.NetworkPhoneForBack{}) {
		t.Fatal("the name's step has no Back")
	}
	if field == nil || field.Text() != "phone" {
		t.Fatal("the name's step doesn't ask the name")
	}
}
