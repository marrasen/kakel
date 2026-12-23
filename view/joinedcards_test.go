package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/settings"
)

// shareKey is the key of the share the tests join.
const shareKey = "relay.example.com/abc"

// joinedAnna is Anna's share, joined: this kakel may type and look at
// her folder, and sets the size; her first terminal is open here as j1,
// her second not.
func joinedAnna() app.JoinedShare {
	return app.JoinedShare{
		Key: shareKey, Host: "Anna", Relay: "relay.example.com", Stands: app.JoinedIn,
		CanType: true, Files: guestconn.FilesLook, Folder: "~/src/kakel", Since: time.Now().Add(-time.Minute),
		Panes: []app.JoinedPane{{ID: "p1", Title: "make test", Here: "j1", HostIn: true}, {ID: "p2", Title: "logs"}},
	}
}

// joinedStage is a window with the Machines pane in front and Anna's
// share joined, as j says, its pane j1 beside a terminal of this
// computer's.
func joinedStage(t *testing.T, j app.JoinedShare) (*Window, func(app.JoinedShare)) {
	t.Helper()
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	state := func(j app.JoinedShare) app.State {
		st := withServers(app.State{Focus: "ps", Panes: []app.Pane{
			{ID: "t1", Title: "bash", Kind: app.KindTerminal},
			{ID: "j1", Title: "make test", Kind: app.KindTerminal, Joined: shareKey, From: "Anna"},
		}})
		st.Joined = []app.JoinedShare{j}
		return withDefaults(st)
	}
	publish(state(j))
	settle()
	return win, func(j app.JoinedShare) { publish(state(j)); settle() }
}

// rowKeys are the keys of the rows on card c.
func rowKeys(c *serverCard) []string {
	var out []string
	for _, r := range c.items {
		out = append(out, r.key)
	}
	return out
}

// A share joined has a card of its own under SHARED WITH YOU, between
// this computer and the machines connected: who shares it and through
// what, what this kakel may do there, the host's panes, open here or to
// open in a tab, and the folder. Its panes are not this computer's.
func TestASharedWithYouCard(t *testing.T) {
	win, _ := joinedStage(t, joinedAnna())
	c, ok := win.cards.cards[shareCardID(shareKey)]
	if !ok {
		t.Fatalf("no card for the share: %v", win.cards.order)
	}
	if c.info.section != sectionShared || c.info.name != "Anna" || c.info.sub != "through relay.example.com" || c.info.badge != "AN" {
		t.Errorf("the card says %+v", c.info)
	}
	var groups []string
	for _, g := range win.cards.groups {
		groups = append(groups, g.key+" "+g.title)
	}
	if len(groups) < 2 || groups[0] != groupHere+" THIS COMPUTER" || groups[1] != groupShared+" SHARED WITH YOU" {
		t.Errorf("SHARED WITH YOU is not shown after this computer: %q", groups)
	}
	if here := rowKeys(win.cards.cards[machines.Local]); slices.Contains(here, "j1") || !slices.Contains(here, "t1") {
		t.Errorf("this computer's rows are %q", here)
	}
	want := []string{"j1", "share:" + shareKey + ":pane:p2", "share:" + shareKey + ":folder"}
	if got := rowKeys(c); !slices.Equal(got, want) {
		t.Fatalf("the share's rows are %q, want %q", got, want)
	}
	if r := c.items[1]; r.click != (app.OpenShared{Share: shareKey, Pane: "p2"}) || r.said != "open in a tab" {
		t.Errorf("the row to open p2 sends %#v, saying %q", r.click, r.said)
	}
	if r := c.items[2]; r.click != (app.OpenSharedFolder{Share: shareKey}) || r.said != "look only" || r.title.Text != "~/src/kakel" {
		t.Errorf("the folder's row sends %#v, saying %q", r.click, r.said)
	}
	var tags []string
	for _, b := range c.head.tags {
		if !b.Hidden() {
			tags = append(tags, b.Text)
		}
	}
	if !slices.Equal(tags, []string{"Can type", "Files: look", "Size: you"}) {
		t.Errorf("the tags say %q", tags)
	}
	if bs := c.head.buttonsShown(); bs != [4]bool{chipMore: true} {
		t.Errorf("the buttons shown are %v", bs)
	}
	if got := win.titleOf(app.Pane{ID: "j1", Title: "make test", Kind: app.KindTerminal, Joined: shareKey, From: "Anna"}); got != "make test on Anna" {
		t.Errorf("the pane is called %q", got)
	}
}

// The switch is on while in the share, and off leaves it; once it ended
// the switch is off, the card says so, and on joins again where that may
// get back in.
func TestTheShareSwitchLeavesAndJoinsAgain(t *testing.T) {
	win, publish := joinedStage(t, joinedAnna())
	c := win.cards.cards[shareCardID(shareKey)]
	sw := c.head.conn
	if sw == nil || !sw.sw.Checked() || sw.sw.Label != "" {
		t.Fatalf("the switch is %+v", sw)
	}
	drain()
	if in := sw.act(lastUI); in != (app.LeaveShare{Share: shareKey}) {
		t.Fatalf("off sends %#v", in)
	}
	over := joinedAnna()
	over.Stands, over.Title, over.Retry = app.JoinedOver, "You left Anna's share.", true
	over.Panes[0].Here = ""
	publish(over)
	frames(30)
	if sw.sw.Checked() {
		t.Error("the switch is on after the share ended")
	}
	if !strings.Contains(c.info.sub, "You left Anna's share") {
		t.Errorf("the card says %q", c.info.sub)
	}
	for _, b := range c.head.tags[tagFiles:] {
		if !b.Hidden() {
			t.Errorf("%q still shows", b.Text)
		}
	}
	// What stays open here stays listed; nothing more is offered.
	if keys := rowKeys(c); !slices.Equal(keys, []string{"j1"}) {
		t.Errorf("an ended share offers %q", keys)
	}
	sw.acted = time.Time{}
	if in := sw.act(lastUI); in != (app.RejoinShare{Share: shareKey}) {
		t.Fatalf("on sends %#v", in)
	}
}

// The card's ⋯ menu arranges like the host, follows the host, opens the
// folder, and leaves; once ended it joins again, opens the share in a
// browser where the host runs another version, and removes the card.
func TestTheShareMenu(t *testing.T) {
	win, publish := joinedStage(t, joinedAnna())
	head := win.cards.cards[shareCardID(shareKey)].head
	labels := func() []string {
		var out []string
		for _, it := range head.menu.Items() {
			out = append(out, it.Label)
		}
		return out
	}
	win.openMachineMenu(head, lastUI)
	frames(2)
	want := []string{"Anna's share", "Arrange like Anna", "Follow Anna", "Open Folder", "Leave Anna's Share"}
	if got := labels(); !slices.Equal(got, want) {
		t.Fatalf("the menu is %q", got)
	}
	head.closeMenu(lastUI)
	over := joinedAnna()
	over.Stands, over.Retry, over.Browser = app.JoinedOver, true, true
	publish(over)
	win.openMachineMenu(head, lastUI)
	frames(2)
	want = []string{"Anna's share", "Open in Browser", "Join Again", "Remove"}
	if got := labels(); !slices.Equal(got, want) {
		t.Fatalf("the ended share's menu is %q", got)
	}
	head.closeMenu(lastUI)
}

// paneMenu is the lines of the bar's Pane menu.
func paneMenu(win *Window) []menuItem {
	for _, m := range win.layout {
		if m.title == "Pane" {
			return m.items
		}
	}
	return nil
}

// With a pane of a share in front, the Pane menu starts with the share's
// lines: Share with an Agent, Arrange like the host, Follow the host,
// who sets the size, Close Pane, which the host keeps, and Leave.
func TestThePaneMenuOfASharedPane(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(900, 600))
	j := joinedAnna()
	j.HostSizes = true
	st := app.State{Focus: "j1", Panes: []app.Pane{{ID: "j1", Title: "make test", Kind: app.KindTerminal, Joined: shareKey, From: "Anna"}},
		Layout: boxLayout(&app.Box{Pane: "j1"}), Joined: []app.JoinedShare{j}}
	publish(st)
	settle()
	var got []string
	for _, it := range paneMenu(win)[:7] {
		got = append(got, it.title+"|"+it.hint)
	}
	want := []string{"Anna's share|", settings.AgentName + "|", "Arrange like Anna|", "Follow Anna|", "Size: Anna sets it|", "Close Pane|Anna keeps it", "Leave Anna's Share|"}
	if !slices.Equal(got, want) {
		t.Fatalf("the Pane menu starts %q", got)
	}
	if paneMenu(win)[3].on {
		t.Error("Follow is ticked")
	}
	j.Follows = true
	st.Joined = []app.JoinedShare{j}
	publish(st)
	settle()
	if !paneMenu(win)[3].on {
		t.Error("Follow is not ticked as it follows")
	}
	drain()
	win.run(paneMenu(win)[6].id, lastUI)
	if in := nextIntent(t); in != (app.LeaveShare{Share: shareKey}) {
		t.Fatalf("Leave sends %#v", in)
	}
	win.run(paneMenu(win)[2].id, lastUI)
	if in := nextIntent(t); in != (app.ArrangeLikeHost{Share: shareKey}) {
		t.Fatalf("Arrange sends %#v", in)
	}
	win.run(paneMenu(win)[3].id, lastUI)
	if in := nextIntent(t); in != (app.FollowHost{Share: shareKey, On: false}) {
		t.Fatalf("Follow sends %#v", in)
	}
	win.run(paneMenu(win)[1].id, lastUI)
	if in := nextIntent(t); in != (app.NewAgentShare{Pane: "j1"}) {
		t.Fatalf("Share with an Agent sends %#v", in)
	}
	// Another pane in front: none of the share's lines.
	st.Focus, st.Panes = "t1", append(st.Panes, app.Pane{ID: "t1", Title: "bash", Kind: app.KindTerminal})
	st.Layout = boxLayout(&app.Box{Pane: "t1"})
	publish(st)
	settle()
	if slices.ContainsFunc(paneMenu(win), func(it menuItem) bool { return strings.HasPrefix(it.id, joinedPrefix) }) {
		t.Error("the Pane menu has the share's lines for another pane")
	}
}

// paneMenuLine is the Pane menu's line titled title as the bar draws it,
// and false where there is none.
func paneMenuLine(win *Window, title string) (widget.MenuItem, bool) {
	for _, it := range win.barMenu("Pane", paneMenu(win), nil).Items {
		if strings.ReplaceAll(it.Label, "&", "") == title {
			return it, true
		}
	}
	return widget.MenuItem{}, false
}

// While a share's connection is lost, the Pane menu's Arrange like and
// Follow are dimmed, as on the card's menu: they ask the host. A
// watch-only share's pane offers no Share with an Agent.
func TestThePaneMenuOfAShareNotConnected(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(900, 600))
	j := joinedAnna()
	st := app.State{Focus: "j1", Panes: []app.Pane{{ID: "j1", Title: "make test", Kind: app.KindTerminal, Joined: shareKey, From: "Anna"}},
		Layout: boxLayout(&app.Box{Pane: "j1"}), Joined: []app.JoinedShare{j}}
	publish(st)
	settle()
	for _, title := range []string{"Arrange like Anna", "Follow Anna"} {
		if it, ok := paneMenuLine(win, title); !ok || it.Disabled {
			t.Errorf("connected, %q is %+v", title, it)
		}
	}
	j.Stands = app.JoinedLost
	st.Joined = []app.JoinedShare{j}
	publish(st)
	settle()
	for _, title := range []string{"Arrange like Anna", "Follow Anna"} {
		if it, ok := paneMenuLine(win, title); !ok || !it.Disabled {
			t.Errorf("connection lost, %q is %+v", title, it)
		}
	}
	if _, ok := paneMenuLine(win, settings.AgentName); !ok {
		t.Error("a share to type in offers no Share with an Agent")
	}
	j.Stands, j.CanType = app.JoinedIn, false
	st.Joined = []app.JoinedShare{j}
	publish(st)
	settle()
	if _, ok := paneMenuLine(win, settings.AgentName); ok {
		t.Error("a watch-only share offers Share with an Agent")
	}
}

// A saved share joined from Connect to Another kakel has the card a
// window link's share has, under SHARED WITH YOU, in place of its
// machine's card under CONNECTED: the machine's panes are the share's,
// and the host's panes not open here open in a tab.
func TestASavedShareJoinedHasAShareCard(t *testing.T) {
	const key, m = "kakel@10.0.0.5:2222", machines.ID("q1")
	j := app.JoinedShare{
		Key: key, Host: "10.0.0.5:2222", Relay: "10.0.0.5:2222", Direct: true, Machine: m, Stands: app.JoinedIn,
		Since: time.Now().Add(-time.Minute), Retry: true,
		Panes: []app.JoinedPane{{ID: "p1", Title: "make test", Here: "w1", HostIn: true}, {ID: "p2", Title: "logs"}},
	}
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	st := withServers(app.State{Focus: "w1", Panes: []app.Pane{
		{ID: "t1", Title: "bash", Kind: app.KindTerminal},
		{ID: "w1", Title: "make test", Kind: app.KindTerminal, Machine: m},
		// The log of connecting to it, which has no other card to be on.
		{ID: "l1", Title: "Connecting to 10.0.0.5", Kind: app.KindLog, Machine: m},
	}})
	st.Windows = []app.RemoteWindow{{Name: m, Addr: "10.0.0.5:2222"}}
	st.Joined = []app.JoinedShare{j}
	publish(withDefaults(st))
	settle()
	if _, ok := win.cards.cards[m]; ok {
		t.Fatalf("the share's machine has a card of its own: %v", win.cards.order)
	}
	c, ok := win.cards.cards[shareCardID(key)]
	if !ok {
		t.Fatalf("no card for the share: %v", win.cards.order)
	}
	if c.info.section != sectionShared || c.info.sub != "at 10.0.0.5:2222" {
		t.Errorf("the card says %+v", c.info)
	}
	want := []string{"w1", "share:" + key + ":pane:p2", "l1"}
	if got := rowKeys(c); !slices.Equal(got, want) {
		t.Fatalf("the share's rows are %q, want %q", got, want)
	}
	if here := rowKeys(win.cards.cards[machines.Local]); slices.Contains(here, "w1") {
		t.Errorf("this computer's rows are %q", here)
	}
	// The Pane menu's share lines go by the share a pane is of.
	if got := shareOfPane(st.Panes[1], st.Joined); got != key {
		t.Errorf("the machine's pane is of %q, want the share", got)
	}
	if got := shareOfPane(app.Pane{ID: "w2", Machine: m, On: "far"}, st.Joined); got != "" {
		t.Errorf("a pane on a machine beyond the share's is of %q", got)
	}
	if bs := c.head.buttonsShown(); bs != [4]bool{chipMore: true} {
		t.Errorf("a share of some panes shows the buttons %v", bs)
	}
	// A share of Everything has Terminal and Files, as the machine's card
	// had, and they open on the machine. They grow into their room as
	// they fade in.
	j.Whole = true
	st.Joined = []app.JoinedShare{j}
	publish(withDefaults(st))
	frames(2)
	if bs := c.head.buttonsShown(); bs != [4]bool{chipMore: true, chipTerminal: true, chipFiles: true} {
		t.Fatalf("a share of Everything shows the buttons %v", bs)
	}
	if v := c.head.rooms[chipTerminal].Value(); v <= 0 || v >= 1 {
		t.Errorf("Terminal's room is %v open two frames in, not opening", v)
	}
	faded := false
	for range 60 {
		frames(1)
		v := c.head.chipFades[chipTerminal].Value()
		faded = faded || v > 0.01 && v < 0.99
	}
	if !faded {
		t.Error("Terminal came in with no fade")
	}
	settle()
	if v := c.head.chipFades[chipFiles].Value(); v < 0.99 {
		t.Errorf("Files settled at %v", v)
	}
	if got := c.head.target(); got != m {
		t.Errorf("Terminal and Files open on %q, want the share's machine %q", got, m)
	}
}

// A saved share that gives some of the host's folders has them as a row
// of its card, as a window link's share has its folder, until a Files
// pane of them is open on the share's machine: then that pane is the
// row.
func TestASavedSharesFoldersAreARow(t *testing.T) {
	const key, m = "kakel@10.0.0.5:2222", machines.ID("q1")
	j := app.JoinedShare{
		Key: key, Host: "10.0.0.5:2222", Relay: "10.0.0.5:2222", Direct: true, Machine: m, Stands: app.JoinedIn,
		Since: time.Now().Add(-time.Minute), Retry: true, Files: guestconn.FilesLook, Folder: "2 folders",
		Panes: []app.JoinedPane{{ID: "p1", Title: "make test", Here: "w1", HostIn: true}},
	}
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	st := withServers(app.State{Focus: "w1", Panes: []app.Pane{
		{ID: "t1", Title: "bash", Kind: app.KindTerminal},
		{ID: "w1", Title: "make test", Kind: app.KindTerminal, Machine: m},
	}})
	st.Windows = []app.RemoteWindow{{Name: m, Addr: "10.0.0.5:2222"}}
	st.Joined = []app.JoinedShare{j}
	publish(withDefaults(st))
	settle()
	c := win.cards.cards[shareCardID(key)]
	if c == nil {
		t.Fatalf("no card for the share: %v", win.cards.order)
	}
	want := []string{"w1", "share:" + key + ":folder"}
	if got := rowKeys(c); !slices.Equal(got, want) {
		t.Fatalf("the share's rows are %q, want %q", got, want)
	}
	st.Panes = append(st.Panes, app.Pane{ID: "f1", Title: "2 folders", Kind: app.KindFileManager, Machine: m})
	publish(withDefaults(st))
	settle()
	want = []string{"w1", "f1"}
	if got := rowKeys(c); !slices.Equal(got, want) {
		t.Fatalf("with the folders open, the share's rows are %q, want %q", got, want)
	}
}
