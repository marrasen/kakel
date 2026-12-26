package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
)

// stepField is the field of the step shown with placeholder.
func stepField(tab *networkTab, placeholder string) *widget.TextField {
	var found *widget.TextField
	walkNodes(tab.steps.page.node, func(n gunim.Node) {
		if f, ok := n.(*widget.TextField); ok && f.Placeholder == placeholder {
			found = f
		}
	})
	return found
}

// typeStep types text in the field placeholder of the step shown.
func typeStep(tab *networkTab, placeholder, text string) {
	f := stepField(tab, placeholder)
	f.SetText(text, lastUI)
	f.OnChange(text, lastUI)
}

// pickHub picks where the computers meet, as a click there does.
func pickHub(tab *networkTab, hub string) {
	walkNodes(tab.steps.page.node, func(n gunim.Node) {
		if g, ok := n.(*widget.RadioGroup); ok {
			for i, h := range stepHubs {
				if h == hub {
					g.SetSelected(i, lastUI)
					g.OnChange(i, lastUI)
				}
			}
		}
	})
}

// openSection opens the section title on the page shown.
func openSection(t *testing.T, tab *networkTab, title string) {
	t.Helper()
	found := false
	walkNodes(tab.pages, func(n gunim.Node) {
		if s, ok := n.(*widget.Section); ok && s.Title == title {
			s.SetOpen(true, lastUI)
			found = true
		}
	})
	if !found {
		t.Fatalf("there is no section %q", title)
	}
}

// stepsWindow shows st, and returns the Network tab.
func stepsWindow(t *testing.T, st app.State) (*networkTab, func(app.State)) {
	t.Helper()
	win, _, publish := windowStageOf(t, geom.Sz(1000, 1080))
	publish(st)
	settle()
	drain()
	return win.settings.network, publish
}

// stepIntents are the intents sent since they were last taken.
func stepIntents() (out []any) {
	for len(lastWindow.Client().Intents()) > 0 {
		out = append(out, (<-lastWindow.Client().Intents()).Intent)
	}
	return out
}

// focusedName is what a screen reader calls what the keyboard is at.
func focusedName() string {
	if f := lastWindow.Access().Focus; f != nil {
		return f.Name
	}
	return ""
}

// tabTo goes with Tab to the control called name, and fails when it isn't come
// to.
func tabTo(t *testing.T, name string) {
	t.Helper()
	var by []string
	for range 60 {
		at := focusedName()
		if at == name {
			return
		}
		by = append(by, at)
		pressKey(gi.KeyTab, 0)
	}
	t.Fatalf("Tab doesn't come to %q: %q", name, by)
}

// The keyboard alone does all the steps: each has the keyboard in its first
// control as it comes, Tab comes to every one, by a name of its own, and Enter
// goes on.
func TestTheStepsByKeyboard(t *testing.T) {
	st := stepsOf(app.StepName)
	tab, publish := stepsWindow(t, st)
	ids := []string{app.StepName, app.StepHub, app.StepRouter, app.StepAddress, app.StepPassphrase, app.StepShare, app.StepRecovery}
	// sent is the one intent that goes on, and at the step it leads to.
	sent := func(at string) any {
		t.Helper()
		settle()
		var out any
		for _, in := range stepIntents() {
			switch in.(type) {
			case app.NetworkStepsGo, app.NetworkStepsCreate, app.NetworkCodeSaved, app.NetworkRouterOpen, app.NetworkNameGuide:
				out = in
			}
		}
		if out == nil {
			t.Fatalf("nothing is sent before %s", at)
		}
		if at != "" {
			n := *st.Network.Steps
			if d, ok := out.(app.NetworkStepsGo); ok {
				n.Draft = d.Draft
			}
			stepsAt(&n, at, ids...)
			st.Network.Steps = &n
			publish(st)
			settle()
		}
		return out
	}
	focused := func(name string) {
		t.Helper()
		if got := focusedName(); got != name {
			t.Fatalf("at %s the keyboard is at %q, not %q", st.Network.Steps.At, got, name)
		}
	}

	focused("Name, as Home")
	typeKeys("Cabin")
	pressKey(gi.KeyEnter, 0)
	if in := sent(app.StepHub).(app.NetworkStepsGo); in.Draft.Name != "Cabin" {
		t.Errorf("the name sent is %q", in.Draft.Name)
	}

	focused("This computer")
	for _, name := range []string{"Start kakel when I sign in", "Keep this computer awake", "Back", "Next"} {
		tabTo(t, name)
	}
	pressKey(gi.KeyEnter, 0)
	sent(app.StepRouter)

	focused("Address, as 192.0.2.44")
	// Enter does nothing before there is an address.
	pressKey(gi.KeyEnter, 0)
	if in := stepIntents(); len(in) != 0 {
		t.Errorf("with no address, Enter sends %+v", in)
	}
	typeKeys("192.0.2.44")
	for _, name := range []string{"Copy", "What is a port forward?", "Back", "Next", "Skip", "Open the router's page"} {
		tabTo(t, name)
	}
	pressKey(gi.KeyEnter, 0)
	sent("")
	tabTo(t, "Next")
	pressKey(gi.KeyEnter, 0)
	if in := sent(app.StepAddress).(app.NetworkStepsGo); in.Draft.WAN != "192.0.2.44" || in.Skip || in.Back {
		t.Errorf("Next sends %+v", in)
	}

	focused("Name, as home.example.com")
	tabTo(t, "How to get a name")
	pressKey(gi.KeyEnter, 0)
	sent("")
	tabTo(t, "I have no name, use the address 192.0.2.44")
	pressSpace()
	tabTo(t, "Next")
	pressKey(gi.KeyEnter, 0)
	if in := sent(app.StepPassphrase).(app.NetworkStepsGo); !in.Draft.NoName {
		t.Errorf("with no name, Next sends %+v", in)
	}

	focused("Passphrase")
	typeKeys("four small boats")
	tabTo(t, "Passphrase again")
	typeKeys("four small boots")
	pressKey(gi.KeyEnter, 0)
	if in := stepIntents(); len(in) != 0 {
		t.Errorf("with two that aren't the same, Enter sends %+v", in)
	}
	for range len("oots") {
		pressKey(gi.KeyBackspace, 0)
	}
	typeKeys("oats")
	pressKey(gi.KeyEnter, 0)
	sent(app.StepShare)

	focused("Let my other computers use this one")
	tabTo(t, "web")
	pressSpace()
	tabTo(t, "Create")
	pressKey(gi.KeyEnter, 0)
	in := sent("").(app.NetworkStepsCreate)
	if in.Passphrase != "four small boats" || !in.Draft.Use || !slices.Equal(in.Draft.Unshared, []string{"m1"}) || in.Draft.Name != "Cabin" {
		t.Errorf("Create sends %+v", in.Draft)
	}

	st.Network.In, st.Network.Name = true, "Cabin"
	st.Network.Sheet = &app.NetSheet{Lines: paperOf(testCode).Lines(), Text: paperOf(testCode).Text(), First: true}
	n := *st.Network.Steps
	stepsAt(&n, app.StepRecovery, ids...)
	st.Network.Steps = &n
	publish(st)
	settle()
	if tab.steps.pass != "" || tab.steps.again != "" {
		t.Error("the passphrase is kept in the page after it was used")
	}
	tabTo(t, "I have it on paper")
	pressSpace()
	tabTo(t, "Next")
	pressKey(gi.KeyEnter, 0)
	if _, ok := sent("").(app.NetworkCodeSaved); !ok {
		t.Error("Next after the sheet doesn't say that it is on paper")
	}

	st.Network.Sheet = nil
	n = *st.Network.Steps
	stepsAt(&n, app.StepReady, ids...)
	st.Network.Steps = &n
	publish(st)
	settle()
	focused("Add a computer…")
	for _, name := range []string{"Add a phone…", "Close"} {
		tabTo(t, name)
	}
}

// What is typed is kept once typing rests, and at once for a choice; Back hands
// it over too.
func TestTheStepsNoteWhatIsTyped(t *testing.T) {
	tab, _ := stepsWindow(t, stepsOf(app.StepName))
	typeStep(tab, "Name, as Home", "Cabin")
	frames(5)
	if in := stepIntents(); len(in) != 0 {
		t.Errorf("noted as it is typed: %+v", in)
	}
	settle()
	in := stepIntents()
	if len(in) != 1 || in[0].(app.NetworkStepsNote).Draft.Name != "Cabin" {
		t.Errorf("typing rested, it sends %+v", in)
	}
}

// The next step slides in from the right as the one before leaves, and Back
// brings that one in from the left: nothing pops.
func TestTheStepsSlide(t *testing.T) {
	st := stepsOf(app.StepName)
	tab, publish := stepsWindow(t, st)
	at := func() float32 {
		r, ok := lastUI.Bounds(tab.steps.page.node)
		if !ok {
			return 0
		}
		return r.Min.X
	}
	rest := at()
	move := func(to string) {
		n := *st.Network.Steps
		stepsAt(&n, to, app.StepName, app.StepHub, app.StepRouter, app.StepAddress, app.StepPassphrase, app.StepShare, app.StepRecovery)
		st.Network.Steps = &n
		publish(st)
	}
	// seen is the furthest from its place the page coming in was drawn.
	seen := func() (right, left float32) {
		for range 60 {
			frames(1)
			if x := at(); x != 0 {
				right, left = max(right, x-rest), max(left, rest-x)
			}
		}
		return right, left
	}
	move(app.StepHub)
	if right, left := seen(); right < 5 || left > 5 {
		t.Errorf("Next brings its page in from %g right, %g left", right, left)
	}
	move(app.StepName)
	if right, left := seen(); left < 5 || right > 5 {
		t.Errorf("Back brings its page in from %g right, %g left", right, left)
	}
	if x := at(); x != rest {
		t.Errorf("the page rests at %g, was at %g", x, rest)
	}
}

// What a choice brings folds in and out over several frames.
func TestWhatAHubBringsFoldsIn(t *testing.T) {
	tab, _ := stepsWindow(t, stepsOf(app.StepHub))
	high := func() float32 { r, _ := lastUI.Bounds(tab.steps.page.node); return r.Max.Y - r.Min.Y }
	was := high()
	pickHub(tab, app.HubElse)
	frames(4)
	half := high()
	settle()
	if all := high(); half <= was-120 || half >= all || all <= was {
		t.Errorf("the page was %g high, then %g, and %g at rest", was, half, all)
	}
}

// The words that only a Windows computer says aren't said on another one, and
// nothing promises to sync passwords.
func TestTheStepsSayNothingOfWindowsElsewhere(t *testing.T) {
	for _, windows := range []bool{false, true} {
		for _, at := range []string{app.StepHub, app.StepShare} {
			st := stepsOf(at)
			st.Network.Steps.Windows = windows
			tab, _ := stepsWindow(t, st)
			says := textsIn(tab.steps.page.node)
			if at == app.StepShare && windows != strings.Contains(says, "Windows") {
				t.Errorf("on Windows %v, at %s: %s", windows, at, says)
			}
			if !windows && strings.Contains(says, "Windows") {
				t.Errorf("at %s on another computer: %s", at, says)
			}
			if strings.Contains(says, "sync") || strings.Contains(says, "same on all") {
				t.Errorf("at %s a sync is promised: %s", at, says)
			}
		}
	}
}

// The command for another computer has its name once that is whole, and Next
// waits for the line it prints.
func TestAHubOnAnotherComputer(t *testing.T) {
	st := stepsOf(app.StepHub)
	st.Network.Steps.Draft.Hub = app.HubElse
	tab, _ := stepsWindow(t, st)
	next := func() *widget.Button { return buttonIn(t, tab.steps.page.node, "Next") }
	if !next().Disabled {
		t.Error("with no line, Next goes on")
	}
	for _, c := range [][2]string{{"nas", "kakel -serve -hub 24873 -install"},
		{"nas.example.com", "kakel -serve -hub 24873 -hub-name nas.example.com -install"}} {
		host, want := c[0], c[1]
		typeStep(tab, "Name, as home.example.com", host)
		settle()
		if says := textsIn(tab.steps.page.node); !strings.Contains(says, want) {
			t.Errorf("for %s the command isn't %q", host, want)
		}
		// Without -hub-name, the page says how to get it, and what it is for.
		if says, bare := strings.Contains(openTexts(tab.steps.page.node), "gets -hub-name with it"), !strings.Contains(want, "-hub-name"); says != bare {
			t.Errorf("for %s, the page tells of -hub-name: %v, want %v", host, says, bare)
		}
	}
	typeStep(tab, "The line, kakelhub1.…", "kakelhub1.x")
	settle()
	if next().Disabled {
		t.Error("with a line, Next waits")
	}
	typeStep(tab, "The line, kakelhub1.…", "")
	typeStep(tab, "The hub's address, as home.example.com:7443", "nas.example.com:7443")
	settle()
	if next().Disabled {
		t.Error("with an older relay, Next waits")
	}
}

// How the hub stands for those outside home, worst first.
func TestHowTheHubStands(t *testing.T) {
	now := time.Date(2026, 12, 20, 16, 0, 0, 0, time.Local)
	for _, c := range []struct {
		h    app.NetHubHere
		want string
	}{
		{app.NetHubHere{Away: true, Named: true}, hubOff},
		{app.NetHubHere{Runs: true, Blocked: true, Away: true, Named: true}, hubBlocked},
		{app.NetHubHere{Runs: true, Away: true, Named: true}, hubReached},
		{app.NetHubHere{Runs: true, Away6: true, Named: true}, hubSix},
		{app.NetHubHere{Runs: true}, hubHome},
		{app.NetHubHere{Runs: true, Named: true}, hubNobody},
	} {
		if got := hubStands(&c.h); got != c.want {
			t.Errorf("%+v stands %s, want %s", c.h, got, c.want)
		}
	}
	for _, c := range []struct {
		at   time.Time
		by   string
		want string
	}{
		{time.Date(2026, 12, 20, 14, 2, 0, 0, time.Local), "robin-laptop", "Reached from outside: robin-laptop, today at 14:02"},
		{time.Date(2026, 12, 19, 14, 2, 0, 0, time.Local), "robin-laptop", "Reached from outside: robin-laptop, yesterday at 14:02"},
		{time.Date(2026, 11, 3, 9, 5, 0, 0, time.Local), "", "Reached from outside, 3 November 2026 at 09:05"},
		{time.Time{}, "", "Reached from outside"},
	} {
		if got := reachedWords(&app.NetHubHere{AwayAt: c.at, AwayBy: c.by}, now); got != c.want {
			t.Errorf("it says %q, want %q", got, c.want)
		}
	}
	six := app.NetHubHere{Runs: true, Named: true, Away6: true, AwayBy: "robin-laptop", AwayAt: now}
	if got := reachedWords(&six, now); got != "Reached from outside over IPv6 only: robin-laptop, today at 16:00" {
		t.Errorf("it says %q", got)
	}
}

// pressSpace presses Space and lets it go: a box is ticked as it is let go.
func pressSpace() {
	pressKey(gi.KeySpace, 0)
	lastWindow.Input(gi.KeyRelease{Key: gi.KeySpace})
	settle()
}

// With Everything on, the tick in the step Share is on and can't be changed, and
// a line says why. Off again, what was picked is there, and Create hands it over.
func TestTheStepShareWithEverythingOn(t *testing.T) {
	st := stepsOf(app.StepShare)
	st.Network.Steps.Draft.Use = false
	st.Network.Steps.Everything = true
	tab, publish := stepsWindow(t, st)
	var use *widget.Checkbox
	walkNodes(tab.steps.page.node, func(n gunim.Node) {
		if c, ok := n.(*widget.Checkbox); ok && c.Label == "Let my other computers use this one" {
			use = c
		}
	})
	settle()
	says := func() bool { return strings.Contains(openTexts(tab.steps.page.node), "Everything is on already") }
	if !use.Checked() || !use.Disabled || !says() {
		t.Errorf("checked %v, disabled %v: %s", use.Checked(), use.Disabled, openTexts(tab.steps.page.node))
	}
	high := func() float32 { r, _ := lastUI.Bounds(tab.steps.page.node); return r.Max.Y - r.Min.Y }
	was := high()
	off := *st.Network.Steps
	off.Everything = false
	st.Network.Steps = &off
	publish(st)
	frames(4)
	half := high()
	settle()
	if use.Checked() || use.Disabled || says() {
		t.Errorf("off: checked %v, disabled %v: %s", use.Checked(), use.Disabled, openTexts(tab.steps.page.node))
	}
	if all := high(); half >= was || half <= all {
		t.Errorf("the line doesn't fold away: the page was %g high, then %g, and %g at rest", was, half, all)
	}
	if d := tab.steps.sent(); d.Use {
		t.Error("what was picked is lost")
	}
}

// openTexts are the words of the labels under n that are in no closed fold.
func openTexts(n gunim.Node) string {
	if f, ok := n.(*widget.Fold); ok && !f.Open() {
		return ""
	}
	if l, ok := n.(*widget.Label); ok {
		return l.Text + "\n"
	}
	if r, ok := n.(*widget.RichText); ok {
		var b strings.Builder
		for _, s := range r.Spans {
			b.WriteString(s.Text)
		}
		return b.String() + "\n"
	}
	var b strings.Builder
	if c, ok := n.(gunim.Composite); ok {
		for _, k := range c.Children() {
			b.WriteString(openTexts(k))
		}
	}
	return b.String()
}

// hubPage is the Network page of the computer that is the hub, which stands as h.
func hubPage(h app.NetHubHere) app.State {
	st := stepsOf(app.StepReady)
	h.Port, h.At = 24873, "10.0.0.20"
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true, Reached: true, Hub: &h,
		Relays: []app.NetRelay{{Address: "hub-3fa29c01.invalid:1", Where: "home.example.com, UDP port 24873", Reached: true, Hub: app.NetHubIn, HubUDP: 24873}}}
	return st
}

// The way to the router's steps and the home's name is on the hub's page however
// the hub stands, and so is what may be wrong with the name: a provider changes
// the address, or the home gets a name, long after the first visit from outside.
func TestTheRoutersStepsStayInReach(t *testing.T) {
	const change, setUp = "Change router and address…", "Set up away from home…"
	doubt := app.NetPhoneLine{Text: "home.example.com leads elsewhere.", Tone: "unsure"}
	for _, c := range []struct {
		what   string
		h      app.NetHubHere
		button string
		can    bool
	}{
		{"nobody yet", app.NetHubHere{Runs: true, Named: true, Doubt: doubt}, change, true},
		{"reached", app.NetHubHere{Runs: true, Named: true, Away: true, Doubt: doubt}, change, true},
		{"reached over IPv6", app.NetHubHere{Runs: true, Named: true, Away6: true, Doubt: doubt}, change, true},
		{"blocked", app.NetHubHere{Runs: true, Named: true, Blocked: true, Doubt: doubt}, change, true},
		{"off", app.NetHubHere{Named: true}, change, false},
		{"home only", app.NetHubHere{Runs: true}, setUp, true},
		{"home only, blocked", app.NetHubHere{Runs: true, Blocked: true}, setUp, true},
	} {
		st := hubPage(c.h)
		tab, _ := stepsWindow(t, st)
		settle()
		var shown []string
		var b *widget.Button
		var walk func(n gunim.Node)
		walk = func(n gunim.Node) {
			if f, ok := n.(*widget.Fold); ok && !f.Open() {
				return
			}
			if x, ok := n.(*widget.Button); ok && (x.Label == change || x.Label == setUp) {
				b, shown = x, append(shown, x.Label)
			}
			if k, ok := n.(gunim.Composite); ok {
				for _, k := range k.Children() {
					walk(k)
				}
			}
		}
		walk(tab.pages)
		if !slices.Equal(shown, []string{c.button}) {
			t.Errorf("%s: the buttons are %q, want %q", c.what, shown, c.button)
			continue
		}
		if b.Disabled == c.can || b.Disabled && b.Why == "" {
			t.Errorf("%s: disabled %v, %q", c.what, b.Disabled, b.Why)
		}
		if c.can {
			if in, ok := b.OnClick(lastUI).(app.NetworkStepsOpen); !ok || !in.Away {
				t.Errorf("%s: it opens something else", c.what)
			}
		}
		if says := strings.Contains(openTexts(tab.pages), c.h.Doubt.Text); !says {
			t.Errorf("%s: the page doesn't say what is wrong with the name", c.what)
		}
	}
}

// Reached over IPv6 only, the page says what that does not show, and the words
// and the mark change over several frames as IPv4 comes in.
func TestReachedOverIPv6SaysWhatItDoesNotShow(t *testing.T) {
	st := hubPage(app.NetHubHere{Runs: true, Named: true, Away6: true, AwayBy: "robin-laptop", AwayAt: time.Now()})
	tab, publish := stepsWindow(t, st)
	settle()
	says := openTexts(tab.pages)
	for _, want := range []string{"Reached from outside over IPv6 only", "networks without IPv6 may not reach the hub", "Your router must forward"} {
		if !strings.Contains(says, want) {
			t.Errorf("%q isn't said: %s", want, says)
		}
	}
	if strings.Contains(says, "Nobody has come in") {
		t.Error("it says that nobody came in")
	}
	var means *widget.Fold
	walkNodes(tab.pages, func(n gunim.Node) {
		if f, ok := n.(*widget.Fold); ok && f.Open() && strings.Contains(openTexts(f), "networks without IPv6") {
			means = f
		}
	})
	h := *st.Network.Hub
	h.Away, h.Away6 = true, false
	st.Network.Hub = &h
	publish(st)
	frames(4)
	if s := means.Shown(); s <= 0 || s >= 1 {
		t.Errorf("the words about IPv6 stand at %g on the way out", s)
	}
	settle()
	if says := openTexts(tab.pages); strings.Contains(says, "IPv6") || !strings.Contains(says, "Your router forwards") {
		t.Errorf("reached over IPv4: %s", says)
	}
}

// On a computer that doesn't run the hub, the line says who came in there from
// outside, as the hub told it. Told of nobody, as by an older hub, or while the hub
// doesn't answer, it says what it said before.
func TestTheHubsLineOnTheOtherComputers(t *testing.T) {
	at := time.Now()
	hub := app.NetRelay{Where: "home.example.net:51820", Hub: app.NetHubIn, Reached: true, AwayBy: "cabin", AwayAt: at}
	for _, c := range []struct {
		name string
		edit func(*app.NetRelay)
		want string
	}{
		{"reached", func(r *app.NetRelay) { r.Away = true }, "Reached from outside: cabin, today at " + at.Format("15:04")},
		{"over IPv6 only", func(r *app.NetRelay) { r.Away6 = true }, "Reached from outside over IPv6 only: cabin, today at " + at.Format("15:04")},
		{"told of nobody", func(*app.NetRelay) {}, ""},
		{"the hub doesn't answer", func(r *app.NetRelay) { r.Away, r.Reached = true, false }, ""},
	} {
		rl := hub
		c.edit(&rl)
		want := c.want
		if want == "" {
			want, _ = relaysWords([]app.NetRelay{rl})
		}
		l := newStateLine()
		showStanding(l, app.NetworkState{In: true, Relays: []app.NetRelay{rl}})
		if l.says.Text != want {
			t.Errorf("%s: it says %q, want %q", c.name, l.says.Text, want)
		}
	}
}

// The hub on another computer can't be reached: the line names that computer, as
// the guide says, and Make this computer the hub folds in right under it (#475).
func TestTheLineNamesTheHubThatCantBeReached(t *testing.T) {
	rl := app.NetRelay{Where: "home.example.net:51820", Hub: app.NetHubIn}
	n := app.NetworkState{In: true, Admin: true, Relays: []app.NetRelay{rl}, HubElse: &app.NetHubElse{Name: "robin-desktop"}}
	l := newStateLine()
	showStanding(l, n)
	if want := "robin-desktop is the hub, and can't be reached now"; l.says.Text != want {
		t.Errorf("it says %q, want %q", l.says.Text, want)
	}
	h := newHubElseSection()
	h.show(n, nil)
	if !h.top.Open() {
		t.Error("Make this computer the hub isn't under the line")
	}
	n.HubElse.Reached = true
	showStanding(l, n)
	h.show(n, nil)
	if h.top.Open() || strings.Contains(l.says.Text, "robin-desktop") {
		t.Errorf("reached, it says %q, and the way on is open: %v", l.says.Text, h.top.Open())
	}
}

// The hub in the office isn't told to be at home: what it can't test from
// inside is said of the network the hub is on (#577, 9).
func TestThePortForwardWordsDontSayHome(t *testing.T) {
	for _, full := range []bool{true, false} {
		h := newHubStanding(full)
		for _, stands := range []string{hubNobody, hubSix} {
			if s := h.meansOf(stands); strings.Contains(s, "home") {
				t.Errorf("full %v, %s: %q", full, stands, s)
			}
		}
	}
}

// The last page says which machines wait to be shared, and why, and the line
// folds away once they are.
func TestTheLastPageSaysWhatIsSharedLater(t *testing.T) {
	st := stepsOf(app.StepReady)
	st.Network.In, st.Network.Name = true, "Home"
	st.Network.ShareWaits = []app.NetStepMachine{{ID: "m1", Name: "web"}}
	tab, publish := stepsWindow(t, st)
	const says = "web isn't shared with your other computers yet"
	if got := openTexts(tab.steps.page.node); !strings.Contains(got, says) {
		t.Errorf("the last page says %s", got)
	}
	st.Network.ShareWaits = nil
	publish(st)
	settle()
	if got := openTexts(tab.steps.page.node); strings.Contains(got, says) {
		t.Error("the line stays once web is shared")
	}
	if got := shareWaitsLine([]app.NetStepMachine{{Name: "a"}, {Name: "b"}, {Name: "c"}}).Text; !strings.HasPrefix(got, "a, b and c aren't shared") {
		t.Errorf("of three: %s", got)
	}
}

// With a hub elsewhere that has a name, the router's step says where the name
// leads, and one click says that the router shows that address. Skipping isn't
// said to leave the network at home. A hub without a name has none of it.
func TestTheRoutersStepWithANamedHubElsewhere(t *testing.T) {
	st := stepsOf(app.StepRouter)
	s := st.Network.Steps
	s.ToThis, s.Draft.Hub, s.HubHost, s.NameOf, s.NameAt = false, app.HubElse, "home.example.com", "home.example.com", "8.8.4.4"
	s.Name = app.NetPhoneLine{Text: "home.example.com leads to 8.8.4.4.", Tone: "good"}
	tab, _ := stepsWindow(t, st)
	says := openTexts(tab.steps.page.node)
	if !strings.Contains(says, "home.example.com leads to 8.8.4.4.") || strings.Contains(says, "at home only") {
		t.Errorf("the page says %s", says)
	}
	b := buttonIn(t, tab.steps.page.node, "My router shows 8.8.4.4")
	if next := buttonIn(t, tab.steps.page.node, "Next"); !next.Disabled {
		t.Error("Next goes on with nothing said of the router")
	}
	b.OnClick(lastUI)
	settle()
	if next := buttonIn(t, tab.steps.page.node, "Next"); next.Disabled || tab.steps.draft.WAN != "8.8.4.4" ||
		stepField(tab, "Address, as 192.0.2.44").Text() != "8.8.4.4" {
		t.Errorf("after the click, Next waits: %v, and the address is %q", next.Disabled, tab.steps.draft.WAN)
	}

	st = stepsOf(app.StepRouter)
	st.Network.Steps.ToThis, st.Network.Steps.Draft.Hub = false, app.HubElse
	tab, _ = stepsWindow(t, st)
	if says := openTexts(tab.steps.page.node); !strings.Contains(says, "at home only") || strings.Contains(says, "leads to 8.8") {
		t.Errorf("with no name, the page says %s", says)
	}
}

// A machine whose keys wait for a sign-in has the button for it, which folds
// away once they are there.
func TestSignInForTheKeys(t *testing.T) {
	win, st, publish := networkStage(t, geom.Sz(1000, 1400))
	st.Network = app.NetworkState{In: true, Name: "Home", Role: "admin", Admin: true}
	st.Network.Keys.Machines = []app.NetKeysMachine{{ID: "net/m1", Name: "web", State: "asks", Says: "Sign in once"}}
	publish(st)
	settle()
	var row *keysMachineRow
	walkNodes(win.settings.network.pages, func(n gunim.Node) {
		if r, ok := n.(*keysMachineRow); ok {
			row = r
		}
	})
	if row == nil || !row.signInIn.Open() {
		t.Fatal("there is no Sign in…")
	}
	if in, ok := row.signIn.OnClick(lastUI).(app.NetworkKeysSignIn); !ok || in.Machine != "net/m1" {
		t.Errorf("Sign in… sends %+v", in)
	}
	st.Network.Keys.Machines = []app.NetKeysMachine{{ID: "net/m1", Name: "web", State: "written", Says: "Your keys are on it"}}
	publish(st)
	settle()
	if row.signInIn.Open() {
		t.Error("Sign in… stays once the keys are there")
	}
}
