package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// everything is remote access as the Sharing pane lists it.
var everything = app.ShareState{Share: settings.Share{ID: settings.EverythingID, Name: "Everything"}}

// sharingStage is a window holding the Sharing pane alone, showing row.
// Its publish keeps the pane on that row.
func sharingStage(t *testing.T, st app.State, row string) (*sharingPane, func(app.State)) {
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
	return p, func(st app.State) { publish(with(st)); settle() }
}

// switchIn is the switch or box labelled label in n.
func switchIn(t *testing.T, n gunim.Node, label string) func(bool, *gunim.UI) gunim.Intent {
	t.Helper()
	var out func(bool, *gunim.UI) gunim.Intent
	walkNodes(n, func(n gunim.Node) {
		switch s := n.(type) {
		case *widget.Switch:
			if s.Label == label {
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
	on := switchIn(t, page, "On")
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
	switchIn(t, p.page.node, "On a port of this computer")(false, lastUI)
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
	if at < 0 || at+1 >= len(items) || items[at+1].Key != "in:s1:g7" || items[at+1].Title != "Anna Berg" {
		t.Fatalf("the list is %+v", items)
	}
	if text, _ := shareBadge(s1); text != "Anna in" {
		t.Fatalf("the share's badge says %q", text)
	}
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
	if strings.Contains(all, "listens on this machine only") {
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
