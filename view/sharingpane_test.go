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

	"github.com/marrasen/kakel/agenthost"
	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// everything is remote access as the Sharing pane lists it.
var everything = app.ShareState{Share: settings.Share{ID: settings.EverythingID, Name: settings.EverythingName}}

// agentPageRow is the Sharing pane's row of the first agent share.
const agentPageRow = app.SharingRowShare + settings.AgentID

// agentState is a state with one agent share, sh, as the first: on
// when it has a code, its row among the shares; and offer the windows
// offered to it.
func agentState(sh app.Share, offer ...app.AgentWindow) app.State {
	sh.ID, sh.Name, sh.On = settings.AgentID, settings.AgentName, sh.Code != ""
	row := app.ShareState{Share: settings.Share{ID: sh.ID, Name: sh.Name, Where: settings.ShareWhere{Here: true}}, Live: sh.On}
	return app.State{Agents: []app.Share{sh}, AgentOffer: offer, Sharing: app.Sharing{Shares: []app.ShareState{row}}}
}

// sharingStage is a window holding the Sharing pane alone, showing row.
// Its publish keeps the pane on that row, and settles.
func sharingStage(t *testing.T, st app.State, row string) (*sharingPane, func(app.State)) {
	t.Helper()
	p, publish := sharingStageMoving(t, st, row)
	return p, func(st app.State) { publish(st); settle() }
}

// sharingStageMoving is sharingStage whose publish does not settle, to
// see what moves.
func sharingStageMoving(t *testing.T, st app.State, row string) (*sharingPane, func(app.State)) {
	t.Helper()
	win, _, publish := windowStage(t)
	with := func(st app.State) app.State {
		st.Panes = append(st.Panes, app.Pane{ID: "sp", Title: "Sharing", Kind: app.KindSharing, Row: row, RowAt: 1})
		st.Layout, st.Focus = boxLayout(&app.Box{Pane: "sp"}), "sp"
		return st
	}
	publish(with(st))
	settle()
	p := win.sharePane
	if p == nil {
		t.Fatal("no Sharing pane")
	}
	return p, func(st app.State) { publish(with(st)) }
}

// switchIn is the switch or box labelled label in n: by its words, or a
// switch with none by its tooltip, which a screen reader reads.
func switchIn(t *testing.T, n gunim.Node, label string) func(bool, *gunim.UI) gunim.Intent {
	t.Helper()
	var out func(bool, *gunim.UI) gunim.Intent
	walkNodes(n, func(n gunim.Node) {
		switch s := n.(type) {
		case *widget.Switch:
			if s.Label == label || s.Label == "" && s.Tooltip == label {
				out = s.OnChange
			}
		case *widget.Checkbox:
			if s.Label == label {
				out = s.OnChange
			}
		}
	})
	if out == nil {
		t.Fatalf("no switch %q", label)
	}
	return out
}

// buttonIn is the button labelled label in n.
func buttonIn(t *testing.T, n gunim.Node, label string) *widget.Button {
	t.Helper()
	var out *widget.Button
	walkNodes(n, func(n gunim.Node) {
		if b, ok := n.(*widget.Button); ok && b.Label == label {
			out = b
		}
	})
	if out == nil {
		t.Fatalf("no button %q", label)
	}
	return out
}

// The remote access page offers the relays by their machines, the same
// one twice told apart, then "Add a relay…", with the one remote access
// uses chosen; On serves through it, or through a relay pasted in.
func TestRemoteAccessPicksARelayFromTheList(t *testing.T) {
	st := app.State{Serving: app.Serving{Allowed: []string{"laptop"}, RelayOn: true, NoPort: true, Relays: twoRelays, RelayID: "r2", RelayVia: "s1"},
		Sharing: app.Sharing{Shares: []app.ShareState{everything}}}
	p, _ := sharingStage(t, st, app.SharingRowShare+settings.EverythingID)
	page := p.page.node
	list := relayListIn(t, page)
	var labels []string
	for _, it := range list.Items() {
		labels = append(labels, it.Label)
	}
	if want := []string{"relay.example.com", "relay.example.com (2)", "Add a relay…"}; !slices.Equal(labels, want) {
		t.Fatalf("the relays offered are %q", labels)
	}
	if list.Selected() != 1 {
		t.Fatalf("the relay chosen is %d", list.Selected())
	}
	on := switchIn(t, page, "Turn "+settings.EverythingName+" on or off")
	if in, ok := on(true, lastUI).(app.StartServing); !ok || in.Pick.ID != "r2" || in.Pick.URL != "" || !in.Relay || !in.NoPort {
		t.Fatalf("On sent %+v", in)
	}

	// Add a relay… opens a field to paste one into, and On does nothing
	// until it holds a relay's URL.
	pickItem(list, 2)
	var field *widget.TextField
	for _, f := range fieldsIn(page) {
		if f.Placeholder == relayFormat {
			field = f
		}
	}
	if field == nil || !lastUI.HasFocus(field) {
		t.Fatal("Add a relay… gives no field to paste into")
	}
	if in := on(true, lastUI); in != nil {
		t.Fatalf("with no URL, On sent %+v", in)
	}
	lastWindow.Input(gi.TextInput{Text: "new.example.com/k/abc"})
	if in, ok := on(true, lastUI).(app.StartServing); !ok || in.Pick.ID != "" || in.Pick.URL != "new.example.com/k/abc" {
		t.Fatalf("On sent %+v", in)
	}
}

// With no relay on the list, the field to add one is open at once.
func TestWithNoRelaysOneIsAdded(t *testing.T) {
	st := app.State{Serving: app.Serving{Allowed: []string{"laptop"}, RelayOn: true}, Sharing: app.Sharing{Shares: []app.ShareState{everything}}}
	p, _ := sharingStage(t, st, app.SharingRowShare+settings.EverythingID)
	list := relayListIn(t, p.page.node)
	if len(list.Items()) != 1 || list.Selected() != 0 {
		t.Fatalf("with no relays it offers %+v", list.Items())
	}
	var open bool
	walkNodes(p.page.node, func(n gunim.Node) {
		if f, ok := n.(*widget.Fold); ok && f.Open() {
			walkNodes(f, func(n gunim.Node) {
				if tf, ok := n.(*widget.TextField); ok && tf.Placeholder == relayFormat {
					open = true
				}
			})
		}
	})
	if !open {
		t.Fatal("the field to add a relay is shut")
	}
}

// Turning the port off on the remote access page keeps how it is
// reached in the Everything share, at once.
func TestRemoteAccessKeepsWhereAtOnce(t *testing.T) {
	st := app.State{Serving: app.Serving{Relays: testRelays, RelayID: "r1"}, Sharing: app.Sharing{Shares: []app.ShareState{everything}}}
	p, _ := sharingStage(t, st, app.SharingRowShare+settings.EverythingID)
	sentIntents()
	switchIn(t, p.page.node, "A port here")(false, lastUI)
	var got *app.EditShare
	for _, in := range sentIntents() {
		if e, ok := in.(app.EditShare); ok {
			got = &e
		}
	}
	if got == nil || got.ID != settings.EverythingID {
		t.Fatalf("turning the port off sent %+v", got)
	}
}

// The list puts the people in a share under it, and the X on a row
// puts that person out.
func TestTheListShowsWhoIsInAndPutsThemOut(t *testing.T) {
	s1 := app.ShareState{Share: settings.Share{ID: "s1", Name: "Pair work", On: true}, Live: true,
		In: []app.Guest{{ID: "g7", Name: "Anna Berg", From: "10.0.0.2", Since: time.Now()}}}
	p, _ := sharingStage(t, app.State{Sharing: app.Sharing{Shares: []app.ShareState{everything, s1}}}, app.SharingRowOverview)
	items := p.items()
	at := slices.IndexFunc(items, func(it widget.SideItem) bool { return it.Key == widget.Key(app.SharingRowShare+"s1") })
	if at < 0 || at+1 >= len(items) || items[at+1].Key != "in:s1:g7" || items[at+1].Title != "Anna Berg" || items[at+1].Indent != 1 {
		t.Fatalf("the list is %+v", items)
	}
	// Someone in reads the same, in the same colour, on every share,
	// Everything too; amber is only for someone waiting.
	text, ink := shareBadge(s1)
	all, allInk := shareBadge(app.ShareState{Share: everything.Share, Live: true, In: s1.In})
	if text != "On · 1 in" || all != text || ink.Key() != allInk.Key() || ink.Key() == look.Guest.Key() {
		t.Fatalf("the share's badge says %q in %s, Everything's %q in %s", text, ink.Key(), all, allInk.Key())
	}
	s1.In[0].Waiting = true
	if text, ink := shareBadge(s1); text != "1 waiting" || ink.Key() != look.Guest.Key() {
		t.Fatalf("with someone waiting the badge says %q in %s", text, ink.Key())
	}
	// With someone in already, it says so too.
	both := s1
	both.In = append(slices.Clone(s1.In), app.Guest{ID: "g8", Name: "Kim Lind"})
	if text, _ := shareBadge(both); text != "1 in · 1 waiting" {
		t.Fatalf("with one in and one waiting the badge says %q", text)
	}
	s1.In[0].Waiting = false
	if in := p.actions["in:s1:g7"][0](lastUI); in != (app.KickGuest{ID: "g7"}) {
		t.Fatalf("the X sent %+v", in)
	}
}

// A share's page has its four steps; its switches save at once, and
// New Link asks for a link.
func TestASharePageSavesAtOnce(t *testing.T) {
	s1 := app.ShareState{Share: settings.Share{ID: "s1", Name: "Pair work", Who: settings.ShareWho{Links: true}}}
	p, _ := sharingStage(t, app.State{Sharing: app.Sharing{Shares: []app.ShareState{everything, s1}}}, app.SharingRowShare+"s1")
	page := p.page.node
	all := strings.Join(texts(page), "\n")
	for _, want := range []string{"Where they reach it", "Who may come in", "What they get", "What they may do"} {
		if !strings.Contains(all, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
	in, ok := switchIn(t, page, "Ask me each time")(true, lastUI).(app.EditShare)
	if !ok || in.ID != "s1" || in.Edit == nil {
		t.Fatalf("Ask sent %+v", in)
	}
	var sh settings.Share
	in.Edit(&sh)
	if !sh.Who.Ask {
		t.Fatal("Ask on does not turn asking on")
	}
	if got := buttonIn(t, page, "New Link").OnClick(lastUI); got != (app.NewShareLink{ID: "s1"}) {
		t.Fatalf("New Link sent %+v", got)
	}
}

// Tunnels with ssh is a page saying this window's commands.
func TestTunnelsWithSSHGivesThisWindowsCommands(t *testing.T) {
	st := app.State{
		Saved:   []remote.Host{{ID: "s1", Name: "DB Server", Address: "db.example"}},
		Serving: app.Serving{On: true, Addr: "0.0.0.0:2299", Anywhere: true, Host: "desk", Fingerprint: "SHA256:abc"},
	}
	p, publish := sharingStage(t, st, app.SharingRowSSH)
	all := strings.Join(texts(p.page.node), "\n")
	for _, want := range []string{
		"ssh -p 2299 -N -L 8080:intranet:80 kakel@desk",
		"ssh -p 2299 -N -L 8080:intranet:80 db-server@desk",
		"ssh -J kakel@desk:2299 user@intranet",
		"SHA256:abc",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("the page does not say %q; it says:\n%s", want, all)
		}
	}
	if strings.Contains(all, "listens on this computer only") {
		t.Error("it says the port is this machine's only, served on all networks")
	}
	if !strings.Contains(all, "has to be connected here already") {
		t.Errorf("with the setting off it says:\n%s", all)
	}
	st.Serving.TunnelsConnect = true
	publish(st)
	if all := strings.Join(texts(p.page.node), "\n"); !strings.Contains(all, "is connected to on the way") {
		t.Errorf("with the setting on it says:\n%s", all)
	}
}

// pairWork is a share on, through a port, with the person Anna let in.
func pairWork() (app.State, app.ShareState) {
	port := 2300
	s1 := app.ShareState{Share: settings.Share{ID: "s1", Name: "Pair work", On: true,
		Where: settings.ShareWhere{OnPort: true, Port: &port},
		Who:   settings.ShareWho{People: []string{"SHA256:anna"}}}, Live: true}
	st := app.State{Sharing: app.Sharing{
		Shares:  []app.ShareState{everything, s1},
		People:  []app.Person{{Name: "Anna Berg", Fingerprint: "SHA256:anna", Shares: []string{"s1"}}},
		Windows: []app.PickWindow{{N: 1, Title: "Window 1: make test", Panes: []app.PickPane{{ID: "p1", Title: "make test", Kind: app.KindTerminal}}}},
	}}
	return st, s1
}

// withShare is st with its share s put in place of the one by its id.
func withShare(st app.State, s app.ShareState) app.State {
	st.Sharing.Shares = slices.Clone(st.Sharing.Shares)
	for i, have := range st.Sharing.Shares {
		if have.ID == s.ID {
			st.Sharing.Shares[i] = s
		}
	}
	return st
}

// Somebody who joins shows under In now by their name and where they
// came from, not as a blank row.
func TestSomebodyJoiningShowsByName(t *testing.T) {
	st, s1 := pairWork()
	p, publish := sharingStage(t, st, app.SharingRowShare+"s1")
	s1.In = []app.Guest{{ID: "g1", Name: "Anna Berg", From: "10.0.0.2", Via: "person", Since: time.Now()}}
	publish(withShare(st, s1))
	var rows []*guestRow
	walkNodes(p.page.node, func(n gunim.Node) {
		if r, ok := n.(*guestRow); ok {
			rows = append(rows, r)
		}
	})
	if len(rows) != 1 || rows[0].name.Text != "Anna Berg" || !strings.Contains(rows[0].sub.Text, "10.0.0.2") {
		t.Fatalf("In now shows %+v", rows)
	}
	if rows[0].off.Label != "Disconnect" || rows[0].off.Tooltip != "They can come back while they are among this share's people." {
		t.Errorf("the button is %q, %q", rows[0].off.Label, rows[0].off.Tooltip)
	}
	s1.In = []app.Guest{{ID: "g2", Name: "Someone with a link", From: "10.0.0.3", Via: "link"}}
	publish(withShare(st, s1))
	walkNodes(p.page.node, func(n gunim.Node) {
		if r, ok := n.(*guestRow); ok && r.name.Text == "Someone with a link" && !strings.Contains(r.off.Tooltip, "can't come back") {
			t.Errorf("for a link's guest Disconnect says %q", r.off.Tooltip)
		}
	})
}

// A share's page stays as the state changes under it: a person added,
// somebody joining another share, a window's title, a window opened.
// It is not made again, so it does not fade in again, and stays scrolled
// where it was; what it lists changes in place.
func TestASharePageStaysAsThingsChange(t *testing.T) {
	st, s1 := pairWork()
	p, publish := sharingStage(t, st, app.SharingRowShare+"s1")
	page, node := p.side.Page(), p.page.node
	remove := buttonIn(t, node, "Remove Share…")
	box, ok := lastUI.Bounds(page)
	if !ok {
		t.Fatal("the page is not shown")
	}
	lastWindow.Input(gi.Scroll{Pos: box.Center(), Delta: geom.Pt(0, -400)})
	settle()
	before, _ := lastUI.Bounds(remove)

	st.Sharing.People = append(st.Sharing.People, app.Person{Name: "Bo Ek", Fingerprint: "SHA256:bo"})
	publish(st)
	s2 := app.ShareState{Share: settings.Share{ID: "s2", Name: "Demo", On: true}, Live: true,
		In: []app.Guest{{ID: "g9", Name: "Cleo", From: "10.0.0.9"}}}
	st.Sharing.Shares = append(slices.Clone(st.Sharing.Shares), s2)
	publish(st)
	st.Sharing.Windows = []app.PickWindow{{N: 1, Title: "Window 1: vim notes.md", Panes: []app.PickPane{{ID: "p1", Title: "vim notes.md", Kind: app.KindTerminal}}}}
	publish(st)
	if p.side.Page() != page || p.page.node != node {
		t.Fatal("the page was made again")
	}
	if after, _ := lastUI.Bounds(remove); after != before {
		t.Errorf("the page moved from %v to %v: its scroll did not keep its place", before, after)
	}
	var labels []string
	walkNodes(node, func(n gunim.Node) {
		if b, ok := n.(*widget.Checkbox); ok {
			labels = append(labels, b.Label)
		}
	})
	if !slices.Contains(labels, "vim notes.md") || slices.Contains(labels, "make test") {
		t.Errorf("the panes offered are %q", labels)
	}

	// A window opened grows in, and a person let in comes as a chip.
	st.Sharing.Windows = append(st.Sharing.Windows, app.PickWindow{N: 2, Title: "Window 2: log"})
	s1.Who.People = append(s1.Who.People, "SHA256:bo")
	publish(withShare(st, s1))
	if p.side.Page() != page {
		t.Fatal("the page was made again")
	}
	labels = labels[:0]
	walkNodes(node, func(n gunim.Node) {
		if n, ok := n.(*widget.Checkbox); ok {
			labels = append(labels, n.Label)
		}
	})
	if !slices.Equal(p.chips.order, []string{"SHA256:anna", "SHA256:bo"}) {
		t.Errorf("the people's chips are %q", p.chips.order)
	}
	if _, shown := lastUI.Bounds(p.chips.chips["SHA256:bo"]); !shown {
		t.Error("Bo's chip is not shown")
	}
	if !slices.Contains(labels, "Window 2: log") {
		t.Errorf("the window opened is not offered: %q", labels)
	}
}

// Ticking a pane for the agent opens what the agent may do under it, in
// place.
func TestTheAgentPageOpensAPanesPermissionsInPlace(t *testing.T) {
	st := agentState(app.Share{}, app.AgentWindow{N: 1, Title: "make test", Panes: []app.AgentOffer{{ID: "p1", Title: "make test"}}})
	p, publish := sharingStage(t, st, agentPageRow)
	node := p.page.node
	var more *widget.Fold
	walkNodes(node, func(n gunim.Node) {
		if r, ok := n.(*agentRow); ok {
			more = r.more
		}
	})
	if more == nil || more.Open() {
		t.Fatalf("the pane's permissions are %+v", more)
	}
	copyCode := buttonIn(t, node, "Copy Code")
	if !copyCode.Disabled {
		t.Error("Copy Code is on with no code")
	}
	st.Agents[0].On, st.Agents[0].Code, st.Agents[0].Panes = true, "abcd-efgh", []app.SharedPane{{Pane: "p1"}}
	publish(st)
	if p.page.node != node {
		t.Fatal("the page was made again")
	}
	if !more.Open() {
		t.Error("ticked, the pane's permissions stay shut")
	}
	if copyCode.Disabled {
		t.Error("Copy Code is off with a code")
	}
	copyCode.OnClick(lastUI)
	if got := lastUI.Clipboard(); got != "abcd-efgh" {
		t.Errorf("Copy Code copied %q", got)
	}
}

// agentRows is the agent's page's rows, by their pane's label.
func agentRows(n gunim.Node) map[string]*agentRow {
	out := map[string]*agentRow{}
	walkNodes(n, func(n gunim.Node) {
		if r, ok := n.(*agentRow); ok {
			out[r.box.Label] = r
		}
	})
	return out
}

// A pane the agent opened goes by the pane it came from: its boxes
// are disabled, saying which pane that is.
func TestAnOpenedPanesBoxesAreDisabled(t *testing.T) {
	may := settings.AgentMay{ReadOnly: true, OpenMore: true}
	st := agentState(app.Share{Code: "abcd-efgh",
		Panes: []app.SharedPane{{Pane: "p1", May: may}, {Pane: "p2", May: may, From: "p1"}}},
		app.AgentWindow{N: 1, Title: "make test", Panes: []app.AgentOffer{{ID: "p1", Title: "make test"}, {ID: "p2", Title: "sh"}}})
	p, _ := sharingStage(t, st, agentPageRow)
	rows := agentRows(p.page.node)
	for _, mb := range rows["sh"].mays {
		if !mb.Disabled || !strings.Contains(mb.Why, "make test") {
			t.Errorf("an opened pane's %q is disabled %v, saying %q", mb.Label, mb.Disabled, mb.Why)
		}
	}
	for _, mb := range rows["make test"].mays {
		if mb.Disabled {
			t.Errorf("a ticked pane's %q is disabled", mb.Label)
		}
	}
}

// Unticked, a pane's badge keeps what it last showed as it shrinks
// away: a Read only pane's never turns to Can type.
func TestAnUntickedPanesBadgeKeepsItsLook(t *testing.T) {
	st := agentState(app.Share{Code: "abcd-efgh",
		Panes: []app.SharedPane{{Pane: "p1", May: settings.AgentMay{ReadOnly: true}}}},
		app.AgentWindow{N: 1, Title: "make test", Panes: []app.AgentOffer{{ID: "p1", Title: "make test"}}})
	p, publish := sharingStage(t, st, agentPageRow)
	badge := agentRows(p.page.node)["make test"].badge
	text, ink := badge.Text, badge.Ink
	st.Agents[0].Panes = nil
	publish(st)
	if badge.Text != text || badge.Ink.Key() != ink.Key() {
		t.Errorf("unticked, the badge turned from %q to %q", text, badge.Text)
	}
}

// The agent's page lists the terminals of every window under the
// window's name. A window opened later grows in, in place, and a pane
// this kakel may only watch cannot be ticked.
func TestTheAgentPageGroupsPanesByWindow(t *testing.T) {
	one := app.AgentWindow{N: 1, Title: "make test", Panes: []app.AgentOffer{{ID: "p1", Title: "make test"}}}
	st := agentState(app.Share{}, one)
	p, publish := sharingStage(t, st, agentPageRow)
	node := p.page.node
	two := app.AgentWindow{N: 2, Title: "deploy", Panes: []app.AgentOffer{
		{ID: "p2", Title: "deploy"}, {ID: "p3", Title: "logs", Cannot: "You can only watch this pane"}}}
	st.AgentOffer = []app.AgentWindow{one, two}
	publish(st)
	if p.page.node != node {
		t.Fatal("the page was made again for a window opened")
	}
	groups := map[string][]*agentRow{}
	walkNodes(node, func(n gunim.Node) {
		if g, ok := n.(*agentGroup); ok {
			walkNodes(g.node, func(n gunim.Node) {
				if r, ok := n.(*agentRow); ok {
					groups[g.head.Text] = append(groups[g.head.Text], r)
				}
			})
		}
	})
	if len(groups["make test"]) != 1 || len(groups["deploy"]) != 2 {
		t.Fatalf("the windows list %v", groups)
	}
	if b := groups["deploy"][0].box; b.Disabled {
		t.Error("a pane this kakel may type in cannot be ticked")
	}
	if b := groups["deploy"][1].box; !b.Disabled || b.Why == "" {
		t.Errorf("a pane this kakel may only watch is disabled %v, saying %q", b.Disabled, b.Why)
	}
}

// Remote access's page has Disconnect All, which hangs up on everyone
// connected.
func TestRemoteAccessDisconnectsAll(t *testing.T) {
	everyoneIn := everything
	everyoneIn.In = []app.Guest{{ID: "r0", Name: "laptop", From: "10.0.0.2"}}
	p, _ := sharingStage(t, app.State{Serving: app.Serving{On: true}, Sharing: app.Sharing{Shares: []app.ShareState{everyoneIn}}},
		app.SharingRowShare+settings.EverythingID)
	all := buttonIn(t, p.page.node, "Disconnect All")
	if all.Disabled {
		t.Fatal("Disconnect All is off with somebody connected")
	}
	if in := all.OnClick(lastUI); in != (app.DisconnectClients{}) {
		t.Fatalf("Disconnect All sent %+v", in)
	}
}

// The list has shares, people and setup, and nothing else: a window
// shared by a link is a share like any other, with no row or card of its
// own.
func TestThereAreOnlyShares(t *testing.T) {
	win := app.ShareState{Live: true, Share: settings.Share{ID: "s1", Name: `Window "log"`, On: true,
		Who:  settings.ShareWho{Links: true, Ask: true},
		What: settings.ShareWhat{Items: []settings.ShareItem{{Kind: settings.ItemWindow, ID: "1"}}}}}
	p, _ := sharingStage(t, app.State{Sharing: app.Sharing{Shares: []app.ShareState{everything, win}}}, app.SharingRowOverview)
	for _, it := range p.items() {
		if strings.Contains(strings.ToLower(it.Title), "window links") || it.Key == "links" {
			t.Errorf("the list has %+v", it)
		}
	}
	if !p.anyOn {
		t.Error("with a window shared, Stop all sharing is hidden")
	}
	if all := strings.Join(texts(p.page.node), "\n"); strings.Contains(all, "Window links") || !strings.Contains(all, `Window "log"`) {
		t.Errorf("the overview says:\n%s", all)
	}
}

// Add Key… on remote access's page adds a person with remote access:
// pasted, or a key on this machine.
func TestRemoteAccessAddsAKey(t *testing.T) {
	st := app.State{Serving: app.Serving{}, Sharing: app.Sharing{Shares: []app.ShareState{everything},
		Here: []app.LocalKey{{Name: "me@desk", Path: "/home/me/.ssh/id_ed25519.pub"}}}}
	p, _ := sharingStage(t, st, app.SharingRowShare+settings.EverythingID)
	buttonIn(t, p.page.node, "Add Key…").OnClick(lastUI)
	settle()
	if p.sel != app.SharingRowAddPerson || p.addFor != settings.EverythingID {
		t.Fatalf("Add Key… went to %q for %q", p.sel, p.addFor)
	}
	page := p.page.node
	if all := strings.Join(texts(page), "\n"); !strings.Contains(all, "They may use the Everything share") {
		t.Errorf("the page says:\n%s", all)
	}
	sentIntents()
	var add *widget.Button
	walkNodes(page, func(n gunim.Node) {
		if b, ok := n.(*widget.Button); ok && b.Label == "Add" {
			add = b // the last Add: the key on this machine
		}
	})
	add.OnClick(lastUI)
	want := app.AddPerson{Path: "/home/me/.ssh/id_ed25519.pub", Share: settings.EverythingID}
	if got := sentIntents(); !slices.Contains(got, gunim.Intent(want)) {
		t.Fatalf("Add sent %+v", got)
	}
	if p.sel != app.SharingRowShare+settings.EverythingID {
		t.Errorf("after adding, the pane shows %q", p.sel)
	}
}

// Remote access's page keeps up as it is turned on, a kakel connects,
// and it is turned off, in place.
func TestRemoteAccessKeepsUp(t *testing.T) {
	st := app.State{Serving: app.Serving{Allowed: []string{"laptop"}}, Sharing: app.Sharing{Shares: []app.ShareState{everything}}}
	p, publish := sharingStage(t, st, app.SharingRowShare+settings.EverythingID)
	node := p.page.node
	if all := strings.Join(texts(node), "\n"); !strings.Contains(all, "\nOff\n") {
		t.Fatalf("off, it says:\n%s", all)
	}
	st.Serving = app.Serving{On: true, Addr: "0.0.0.0:7777", Fingerprint: "SHA256:x", Allowed: []string{"laptop"}}
	on := everything
	on.On, on.Live = true, true
	on.In = []app.Guest{{ID: "r0", Name: "laptop", From: "10.0.0.2", Since: time.Now()}}
	st.Sharing.Shares = []app.ShareState{on}
	publish(st)
	if p.page.node != node {
		t.Fatal("the page was made again")
	}
	all := strings.Join(texts(node), "\n")
	for _, want := range []string{"At 0.0.0.0:7777", "SHA256:x", "laptop"} {
		if !strings.Contains(all, want) {
			t.Errorf("on, it does not say %q:\n%s", want, all)
		}
	}
	st.Serving = app.Serving{Allowed: []string{"laptop"}}
	st.Sharing.Shares = []app.ShareState{everything}
	publish(st)
	if all := strings.Join(texts(node), "\n"); !strings.Contains(all, "\nOff\n") || strings.Contains(all, "0.0.0.0:7777") {
		t.Errorf("off again, it says:\n%s", all)
	}
}

// What Tunnels with ssh says of connecting saved servers follows the
// setting.
func TestTunnelsWithSSHSaysWhatTheSettingAllows(t *testing.T) {
	st := app.State{Serving: app.Serving{On: true, Addr: "0.0.0.0:2299", Anywhere: true, Host: "desk"}}
	p, publish := sharingStage(t, st, app.SharingRowSSH)
	node := p.page.node
	if all := strings.Join(texts(node), "\n"); !strings.Contains(all, "has to be connected here already") {
		t.Errorf("with the setting off it says:\n%s", all)
	}
	st.Serving.TunnelsConnect = true
	publish(st)
	if p.page.node != node {
		t.Fatal("the page was made again")
	}
	if all := strings.Join(texts(node), "\n"); !strings.Contains(all, "is connected to on the way") {
		t.Errorf("with the setting on it says:\n%s", all)
	}
}

// Share with Agent on with no pane looks on: its row has a badge and
// full colour, it counts as a way in, and the chip shows.
func TestTheAgentShareOnWithNoPaneLooksOn(t *testing.T) {
	st := agentState(app.Share{Code: "ABC"})
	st.Sharing.Shares = append([]app.ShareState{everything}, st.Sharing.Shares...)
	p, _ := sharingStage(t, st, app.SharingRowOverview)
	items := p.items()
	i := slices.IndexFunc(items, func(it widget.SideItem) bool { return it.Key == agentPageRow })
	if i < 0 || items[i].Faint || items[i].Badge != "On" {
		t.Errorf("the agent's row is %+v", items[i])
	}
	if !p.anyOn || items[0].Sub != "1 way in on · 0 people in" {
		t.Errorf("the head says %q, any on %v", items[0].Sub, p.anyOn)
	}
	if !slices.ContainsFunc(p.w.chips.shown(), func(c chip) bool { return c.text == settings.AgentName }) {
		t.Error("the chip is not shown")
	}
}

// At 480 wide, Remote access's code row keeps its buttons whole: with no
// code yet, the words that stand in for it would leave them cut, so they
// glide under the words, on every frame inside the window.
func TestRemoteAccessCodeButtonsFitNarrow(t *testing.T) {
	st := app.State{Serving: app.Serving{}, Sharing: app.Sharing{Shares: []app.ShareState{everything}}}
	p, _ := sharingStage(t, st, app.SharingRowShare+settings.EverythingID)
	page := p.page.node
	buttons := []*widget.Button{buttonIn(t, page, "Copy Link"), buttonIn(t, page, "New Code"), buttonIn(t, page, "Add Key…")}
	whole := map[*widget.Button]float32{}
	for _, b := range buttons {
		box, _ := lastUI.Bounds(b)
		whole[b] = box.Size().W
	}
	lastWindow.Offscreen().Resize(geom.Sz(480, 600))
	for i := range 60 {
		frames(1)
		for _, b := range buttons {
			box, ok := lastUI.Bounds(b)
			if !p.side.PageOpen() || !ok {
				continue
			}
			// The page has slid in once it stands at the window's edge.
			if pg, _ := lastUI.Bounds(page); pg.Min.X > 0.5 {
				continue
			}
			// Within a pixel of whole, as gunim sets a box at rest on whole pixels.
			if box.Max.X > 480+0.5 || box.Size().W < whole[b]-1 {
				t.Fatalf("frame %d: %q at %v, cut by the window 480 wide", i, b.Label, box)
			}
		}
	}
	settle()
	for _, b := range buttons {
		box, ok := lastUI.Bounds(b)
		if !ok || box.Max.X > 480+0.5 || box.Size().W < whole[b]-1 {
			t.Fatalf("at rest, %q at %v (drawn %v), want it whole, %v wide, inside 480", b.Label, box, ok, whole[b])
		}
	}
}

// A code keeps to one line: its buttons go under it as soon as it would
// not fit beside them whole, not only once it would be squeezed.
func TestACodeStaysWhole(t *testing.T) {
	if !codeBeside(widget.NewLabel("ABCD-1234")).Whole {
		t.Fatal("a code beside its buttons may wrap")
	}
}

// Narrow, a way's Open on the overview shows that way's page, and the
// keyboard goes with it to Back, not left on the Open sliding away.
// Back puts it on the row whose page it was.
func TestOpenOnTheOverviewTakesTheKeyboardNarrow(t *testing.T) {
	st := app.State{Serving: app.Serving{}, Sharing: app.Sharing{Shares: []app.ShareState{everything}}}
	p, _ := sharingStage(t, st, app.SharingRowOverview)
	lastWindow.Offscreen().Resize(geom.Sz(480, 600))
	settle()
	if !p.side.Narrow() || !p.side.PageOpen() {
		t.Fatalf("at 480, narrow %v, page open %v", p.side.Narrow(), p.side.PageOpen())
	}
	open := buttonIn(t, p.page.node, "Open")
	lastUI.Focus(open)
	settle()
	open.OnClick(lastUI)
	settle()
	back, ok := lastUI.Focused().(*widget.IconButton)
	if !ok || back.Tooltip != "Back" {
		t.Fatalf("after Open, the keyboard on %T, want Back", lastUI.Focused())
	}
	row := p.sel
	back.OnClick(lastUI)
	settle()
	if lastUI.Focused() != p.side.List() {
		t.Fatalf("after Back, the keyboard on %T, want the list", lastUI.Focused())
	}
	if k, _ := p.side.List().Cursor(); string(k) != row {
		t.Fatalf("after Back, the list's cursor on %q, want %q, whose page it was", k, row)
	}
}

// At 480 wide, the agent's page keeps its switch and its code's buttons
// whole and inside the window, and the code on one line.
func TestTheAgentPageFitsNarrow(t *testing.T) {
	st := agentState(app.Share{Code: "7MPX-Q2RD"},
		app.AgentWindow{N: 1, Title: "make test", Panes: []app.AgentOffer{{ID: "p1", Title: "make test"}}})
	p, _ := sharingStage(t, st, agentPageRow)
	page := p.page.node
	// The switch is in the head, which stays as the page turns.
	on := p.head.on
	parts := []gunim.Node{on, buttonIn(t, page, "Copy Prompt"), buttonIn(t, page, "Copy Code")}
	whole := map[gunim.Node]float32{}
	for _, n := range parts {
		box, _ := lastUI.Bounds(n)
		whole[n] = box.Size().W
	}
	lastWindow.Offscreen().Resize(geom.Sz(480, 900))
	settle()
	for i, n := range parts {
		box, ok := lastUI.Bounds(n)
		if !ok || box.Max.X > 480+0.5 || box.Size().W < whole[n]-1 {
			t.Errorf("part %d at %v (drawn %v), want it whole, %v wide, inside 480", i, box, ok, whole[n])
		}
	}
}

// A share's page lists the folders it gives under What they get, each
// with what they may do there and a button to stop sharing it; Add
// Folder… asks for another. A folder added grows in, and one taken out
// shrinks out.
func TestASharePageListsItsFolders(t *testing.T) {
	st, s1 := pairWork()
	look := &settings.ShareMay{Files: settings.FilesLook}
	window := settings.ShareItem{Kind: settings.ItemWindow, ID: "1", Grows: true}
	s1.What.Items = []settings.ShareItem{window, {Kind: settings.ItemFolder, Path: "/home/me/Reports", May: look}}
	p, sendShare := sharingStageMoving(t, withShare(st, s1), app.SharingRowShare+"s1")
	publish := func(st app.State) { sendShare(st); settle() }
	page := p.page.node
	rows := func() []*folderRow {
		var out []*folderRow
		walkNodes(page, func(n gunim.Node) {
			if r, ok := n.(*folderRow); ok {
				out = append(out, r)
			}
		})
		return out
	}
	got := rows()
	if len(got) != 1 || got[0].may.Selected() != 1 {
		t.Fatalf("the page lists %d folders, the first at %v", len(got), got)
	}
	if all := strings.Join(texts(page), "\n"); !strings.Contains(all, "/home/me/Reports") {
		t.Errorf("the folder's path is not shown:\n%s", all)
	}
	apply := func(in gunim.Intent) settings.Share {
		t.Helper()
		e, ok := in.(app.EditShare)
		if !ok || e.ID != "s1" || e.Edit == nil {
			t.Fatalf("sent %+v", in)
		}
		sh := s1.Share
		sh.What.Items = slices.Clone(sh.What.Items)
		e.Edit(&sh)
		return sh
	}
	if sh := apply(got[0].may.OnChange(2, lastUI)); sh.What.Items[1].May.Files != settings.FilesChange || sh.What.Items[0] != window {
		t.Errorf("Change made the share give %+v", sh.What.Items)
	}
	if sh := apply(got[0].may.OnChange(0, lastUI)); sh.What.Items[1].May.Files != settings.FilesNone {
		t.Errorf("None made the folder %+v", sh.What.Items[1].May)
	}
	var drop *widget.IconButton
	walkNodes(page, func(n gunim.Node) {
		if b, ok := n.(*widget.IconButton); ok && b.Tooltip == "Stop sharing this folder" {
			drop = b
		}
	})
	if drop == nil {
		t.Fatal("no button to stop sharing the folder")
	}
	if sh := apply(drop.OnClick(lastUI)); !slices.Equal(sh.What.Items, []settings.ShareItem{window}) {
		t.Errorf("stopped, the share gives %+v", sh.What.Items)
	}
	if what := shareFacts(withFolderShare(s1), nil).what; what != "1 window or pane to watch · 1 folder" {
		t.Errorf("the share's card says it gives %q", what)
	}
	if in := buttonIn(t, page, "Add Folder…").OnClick(lastUI); in != (app.ChooseShareFolder{Window: p.w.winID, ID: "s1"}) {
		t.Errorf("Add Folder… sent %+v", in)
	}

	// One added grows in; one taken out shrinks out, in place.
	added := settings.ShareItem{Kind: settings.ItemFolder, Path: "/home/me/Photos", May: look}
	s1.What.Items = append(slices.Clone(s1.What.Items), added)
	publish(withShare(st, s1))
	if p.page.node != page || len(rows()) != 2 {
		t.Fatalf("with a folder added the page lists %d", len(rows()))
	}
	var list *widget.List
	walkNodes(page, func(n gunim.Node) {
		l, ok := n.(*widget.List)
		if !ok {
			return
		}
		walkNodes(l, func(k gunim.Node) {
			if _, ok := k.(*folderRow); ok {
				list = l
			}
		})
	})
	if list == nil {
		t.Fatal("no list of folders")
	}
	two := list.Height()
	s1.What.Items = []settings.ShareItem{window, added}
	sendShare(withShare(st, s1))
	frames(2)
	moving := list.Height()
	settle()
	if got := rows(); len(got) != 1 {
		t.Fatalf("with a folder taken out the page lists %d", len(got))
	}
	if one := list.Height(); moving <= one || moving >= two {
		t.Errorf("two frames after a folder was taken out the list is %v high, not between %v and %v: it did not shrink out", moving, two, one)
	}
}

// withFolderShare is s let in by one-time links, so it says who may
// come in with no people listed.
func withFolderShare(s app.ShareState) app.ShareState {
	s.Who = settings.ShareWho{Links: true}
	return s
}

// boxIn is the checkbox labelled label in n.
func boxIn(t *testing.T, n gunim.Node, label string) *widget.Checkbox {
	t.Helper()
	var out *widget.Checkbox
	walkNodes(n, func(n gunim.Node) {
		if b, ok := n.(*widget.Checkbox); ok && b.Label == label {
			out = b
		}
	})
	if out == nil {
		t.Fatalf("no box %q", label)
	}
	return out
}

// Ticking This computer on a share that would let something go asks
// first, naming it, and the box stays ticked while it asks; Cancel
// unticks it. A share with nothing to lose, off and with no code, is
// made an agent's without asking; where kakel cannot, the box unticks.
func TestThisComputerAsksBeforeLettingGo(t *testing.T) {
	s1 := app.ShareState{Share: settings.Share{ID: "s1", Name: "Pair work", Where: settings.ShareWhere{OnPort: true}},
		AgentLoses: []string{`the pane "Downloads", which is not a terminal`}}
	st := app.State{Sharing: app.Sharing{Shares: []app.ShareState{everything, s1}}}
	p, publish := sharingStage(t, st, app.SharingRowShare+"s1")
	here := boxIn(t, p.page.node, "This computer")
	here.SetChecked(true, lastUI)
	here.OnChange(true, lastUI)
	publish(st)
	d := p.w.dialog
	if d == nil {
		t.Fatal("no question asked before letting the Files pane go")
	}
	if body := strings.Join(texts(d.Body), " "); !strings.Contains(body, `the pane "Downloads", which is not a terminal`) {
		t.Fatalf("the question says %q, not naming the pane it lets go", body)
	}
	if !here.Checked() {
		t.Fatal("the box unticked while kakel asks")
	}
	d.OnDismiss(lastUI)
	if here.Checked() {
		t.Fatal("Cancel left the box ticked")
	}

	p.w.dialog = nil
	s1.AgentLoses = nil
	publish(withShare(st, s1))
	here = boxIn(t, p.page.node, "This computer")
	here.SetChecked(true, lastUI)
	here.OnChange(true, lastUI)
	if p.w.dialog != nil {
		t.Fatal("asked, with nothing to lose")
	}
	// kakel could not make it an agent's: the share comes back as it
	// was, counted as a change done, and the box unticks. The app
	// counted the row shown as the page opened at it first.
	st.Sharing.Edits += 2
	publish(withShare(st, s1))
	if here.Checked() {
		t.Fatal("the share is not an agent's, and This computer stays ticked")
	}
}

// A share's page and its agent's page share one head: as the share
// turns into an agent's, the head stays, its switch in place, and only
// the page under it changes.
func TestTheHeadStaysAsAShareTurnsAgents(t *testing.T) {
	s1 := app.ShareState{Share: settings.Share{ID: "s1", Name: "Pair work", Where: settings.ShareWhere{OnPort: true}}}
	st := app.State{Sharing: app.Sharing{Shares: []app.ShareState{everything, s1}}}
	p, publish := sharingStage(t, st, app.SharingRowShare+"s1")
	head, body, page := p.head, p.body, p.page.node
	if head == nil || body == nil || head.on.Tooltip != "Turn Pair work on or off" {
		t.Fatalf("the share's page has head %v and body %v", head, body)
	}
	s1.Where = settings.ShareWhere{Here: true}
	st.Sharing.Shares = []app.ShareState{everything, s1}
	st.Agents = []app.Share{{ID: "s1", Name: "Pair work"}}
	publish(st)
	if p.head != head || p.body != body || p.page.node == page || body.Page() != p.page.node {
		t.Fatalf("turned an agent's, the head %v (was %v), the body %v (was %v)", p.head, head, p.body, body)
	}
}

// A typed line's Save folds in only once the line says something new,
// and away again once it is kept or put back.
func TestSaveFoldsInOnlyOnceTheLineChanges(t *testing.T) {
	ty := newTyped("", 200, func(string, *gunim.UI) {})
	ty.show("Pair work", nil)
	if ty.fold.Open() {
		t.Fatal("Save shows with nothing changed")
	}
	ty.field.SetText("Pairing", nil)
	ty.changed(nil)
	if !ty.fold.Open() {
		t.Fatal("Save is folded away with the name changed")
	}
	ty.show("Pairing", nil)
	if ty.fold.Open() {
		t.Fatal("Save still shows once the name is kept")
	}
}

// Wide, a code's buttons stand right after its box, a gap from it, not
// at the far end of the page.
func TestACodesButtonsStandRightAfterIt(t *testing.T) {
	st := app.State{Serving: app.Serving{Code: "7KQ2-M9XD"}, Sharing: app.Sharing{Shares: []app.ShareState{everything}}}
	p, _ := sharingStage(t, st, app.SharingRowShare+settings.EverythingID)
	lastWindow.Offscreen().Resize(geom.Sz(1400, 900))
	settle()
	var code *widget.Label
	walkNodes(p.page.node, func(n gunim.Node) {
		if l, ok := n.(*widget.Label); ok && l.Text == "7KQ2-M9XD" {
			code = l
		}
	})
	if code == nil {
		t.Fatal("no code shown")
	}
	box, _ := lastUI.Bounds(code)
	copyLink, _ := lastUI.Bounds(buttonIn(t, p.page.node, "Copy Link"))
	if gap := copyLink.Min.X - box.Max.X; gap < 0 || gap > 60 || copyLink.Min.Y > box.Max.Y {
		t.Fatalf("the code ends at %v and Copy Link starts at %v", box.Max, copyLink.Min)
	}
}

// A dialog asked from a page gives the keyboard back, as it closes, to
// what had it on the page, with no focus ring the dialog showed left
// round it or round the sidebar.
func TestADialogGivesTheKeyboardBack(t *testing.T) {
	st := app.State{Serving: app.Serving{}, Sharing: app.Sharing{Shares: []app.ShareState{everything}}}
	p, publish := sharingStage(t, st, app.SharingRowShare+settings.EverythingID)
	add := buttonIn(t, p.page.node, "Add Key…")
	lastUI.Focus(add)
	settle()
	p.w.askDialog("Remove it?", "It goes.", "Remove", lastUI, func(*gunim.UI) {})
	settle()
	if lastUI.Focused() == add || !lastUI.FocusRingShown() {
		t.Fatalf("the dialog open, the keyboard is on %T, rings %v", lastUI.Focused(), lastUI.FocusRingShown())
	}
	p.w.dialog.OnDismiss(lastUI)
	p.w.dialog.Close(lastUI)
	publish(st)
	settle()
	if lastUI.Focused() != add {
		t.Errorf("the dialog closed, the keyboard is on %T, want Add Key…", lastUI.Focused())
	}
	if lastUI.FocusRingShown() {
		t.Error("the dialog closed, the focus rings still show")
	}
}

// An agent share's page lists the other kakels of the network. Ticked,
// one folds open with how it stands and its own prompt and setup. The
// part grows in and shrinks out, and so does each kakel.
func TestTheAgentPageTicksOtherKakels(t *testing.T) {
	st := agentState(app.Share{Code: "7MPX-Q2RD", Host: "Claude Code"})
	p, publish := sharingStageMoving(t, st, agentPageRow)
	page := p.page.node
	all := func() string { return strings.Join(texts(page), "\n") }
	if strings.Contains(all(), "nas") {
		t.Fatalf("with no network, the page reads:\n%s", all())
	}
	var part *widget.Fold
	var rows []*agentKakelRow
	find := func() {
		part, rows = nil, nil
		walkNodes(page, func(n gunim.Node) {
			switch n := n.(type) {
			case *widget.Fold:
				if strings.Contains(strings.Join(texts(n), "\n"), "Your other computers") && part == nil {
					part = n
				}
			case *agentKakelRow:
				rows = append(rows, n)
			}
		})
	}
	nas := app.ShareKakel{ID: "d1", Name: "nas", Place: agenthost.On("nas", "", "")}
	mini := app.ShareKakel{ID: "d2", Name: "mini", Place: agenthost.On("mini", "/opt/kakel", "linux")}
	st.Agents[0].Kakels = []app.ShareKakel{mini, nas}
	publish(st)
	frames(1)
	find()
	if part == nil || len(rows) != 2 {
		t.Fatalf("the page has %d kakels", len(rows))
	}
	height := func(n gunim.Node) float32 {
		box, _ := lastUI.Bounds(n)
		return box.Size().H
	}
	// grows says n's height moves over the frames to where it ends.
	grows := func(what string, n gunim.Node, change func()) {
		t.Helper()
		from := height(n)
		change()
		mid := false
		var seen []float32
		for range 40 {
			frames(1)
			seen = append(seen, height(n))
		}
		settle()
		end := height(n)
		for _, h := range seen {
			mid = mid || (h > min(from, end)+1 && h < max(from, end)-1)
		}
		if from == end || !mid {
			t.Errorf("%s pops from %v to %v: %v", what, from, end, seen)
		}
	}
	settle()
	st.Agents[0].Kakels = nil
	grows("the kakels leaving", part, func() { publish(st) })
	st.Agents[0].Kakels = []app.ShareKakel{mini, nas}
	grows("the kakels coming", part, func() { publish(st) })
	find()

	if in := rows[0].box.OnChange(true, lastUI); in != (app.SetAgentKakel{Share: settings.AgentID, Kakel: "d2", On: true}) {
		t.Errorf("a tick sends %+v", in)
	}
	settle()
	for _, c := range []struct {
		k    app.ShareKakel
		want string
	}{
		{app.ShareKakel{State: app.KakelConnecting}, "Connecting…"},
		{app.ShareKakel{State: app.KakelReady}, "Connected"},
		{app.ShareKakel{State: app.KakelReady, Working: 2}, "2 agents working"},
		{app.ShareKakel{State: app.KakelOffline}, "Offline"},
		{app.ShareKakel{State: app.KakelLost, Why: "timed out"}, "Connection failed: timed out"},
	} {
		k := mini
		k.On, k.State, k.Why, k.Working = true, c.k.State, c.k.Why, c.k.Working
		st.Agents[0].Kakels = []app.ShareKakel{k, nas}
		// As the app has the tick.
		st.Sharing.Edits = 1 << 20
		publish(st)
		settle()
		if got := rows[0].says.says.Text; got != c.want || !rows[0].box.Checked() {
			t.Errorf("%+v says %q, ticked %v; want %q", c.k, got, rows[0].box.Checked(), c.want)
		}
	}
	if !strings.Contains(p.head.status.says.Text, "On, on this computer and mini · ") {
		t.Errorf("the head says %q", p.head.status.says.Text)
	}
	if in := rows[0].prompt.OnClick(lastUI); in != (app.CopyAgentPrompt{Share: settings.AgentID, Host: "Claude Code", Kakel: "d2"}) {
		t.Errorf("Copy Prompt sends %+v", in)
	}
	buttonIn(t, rows[0].node, "Set Up…").OnClick(lastUI)
	settle()
	if all := strings.Join(texts(p.w.dialog), "\n"); !strings.Contains(all, "'/opt/kakel' -mcp") || !strings.Contains(all, "on mini") {
		t.Errorf("Set Up… says:\n%s", all)
	}
	// Off, the tick stays, and there is nothing to paste.
	st.Agents[0].On = false
	publish(st)
	settle()
	if !rows[0].box.Checked() || !rows[0].prompt.Disabled {
		t.Error("off, the kakel lost its tick, or still has a prompt")
	}
}
