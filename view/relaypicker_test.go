package view

import (
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/gunim"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
)

// testRelays is a relay list of one, as the dialogs are shown with.
var testRelays = []app.RelayChoice{{ID: "r1", Host: "relay.example.com", Default: true, URL: "https://relay.example.com/k/0123456789abcdef"}}

// twoRelays is a relay list of two on one machine, the second reached
// through a saved server.
var twoRelays = []app.RelayChoice{
	{ID: "r1", Host: "relay.example.com", Default: true, URL: "https://relay.example.com/k/one"},
	{ID: "r2", Host: "relay.example.com", Via: "s1", URL: "https://relay.example.com/k/two"},
}

// relayListIn is the relay drop-down in n.
func relayListIn(t *testing.T, n gunim.Node) *widget.Dropdown {
	t.Helper()
	var out *widget.Dropdown
	walkNodes(n, func(n gunim.Node) {
		if d, ok := n.(*widget.Dropdown); ok && d.Label == "Relay" {
			out = d
		}
	})
	if out == nil {
		t.Fatal("no relay drop-down")
	}
	return out
}

// pickItem picks item i of d as the user does, OnChange and all.
func pickItem(d *widget.Dropdown, i int) {
	d.SetSelected(i, lastUI)
	if d.OnChange != nil {
		d.OnChange(i, lastUI)
	}
	settle()
}

// The relays are offered by their machines, the same one twice told
// apart, then "Add a relay…"; the one remote access uses is chosen.
func TestRemoteAccessPicksARelayFromTheList(t *testing.T) {
	win, _, publish := windowStage(t)
	st := app.State{Serving: app.Serving{Allowed: []string{"laptop"}, RelayOn: true, NoPort: true, Relays: twoRelays, RelayID: "r2", RelayVia: "s1"}}
	publish(st)
	win.servingDialog(st.Serving, lastUI)
	settle()
	d := win.dialog
	list := relayListIn(t, d.Body)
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
	if in, ok := d.OnAccept(lastUI).(app.StartServing); !ok || in.Pick.ID != "r2" || in.Pick.URL != "" || !in.Relay {
		t.Fatalf("Turn On sent %+v", in)
	}

	// Add a relay… opens a field to paste one into, and nothing goes
	// until it holds a relay's URL.
	pickItem(list, 2)
	url := fieldsIn(d.Body)
	var field *widget.TextField
	for _, f := range url {
		if f.Placeholder == relayFormat {
			field = f
		}
	}
	if field == nil || !lastUI.HasFocus(field) {
		t.Fatal("Add a relay… gives no field to paste into")
	}
	if why := d.Check(); !strings.Contains(why, "Paste the relay's URL") {
		t.Fatalf("with no URL, Turn On says %q", why)
	}
	lastWindow.Input(gi.TextInput{Text: "new.example.com/k/abc"})
	if why := d.Check(); why != "" {
		t.Fatalf("with a URL, Turn On says %q", why)
	}
	if in := d.OnAccept(lastUI).(app.StartServing); in.Pick.ID != "" || in.Pick.URL != "new.example.com/k/abc" {
		t.Fatalf("Turn On sent %+v", in)
	}
}

// With no relay on the list, the field to add one is open at once.
func TestWithNoRelaysOneIsAdded(t *testing.T) {
	win, _, publish := windowStage(t)
	st := app.State{Serving: app.Serving{Allowed: []string{"laptop"}, RelayOn: true}}
	publish(st)
	win.servingDialog(st.Serving, lastUI)
	settle()
	list := relayListIn(t, win.dialog.Body)
	if len(list.Items()) != 1 || list.Selected() != 0 {
		t.Fatalf("with no relays it offers %+v", list.Items())
	}
	var open bool
	walkNodes(win.dialog.Body, func(n gunim.Node) {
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

// A link pasted in Connect to Another kakel picks the relay on the list
// it names, or adds the relay it names when none is.
func TestConnectPicksTheRelayALinkNames(t *testing.T) {
	win, _, publish := windowStage(t)
	publish(app.State{Serving: app.Serving{Relays: testRelays}})
	win.connectWindowDialog(lastUI)
	settle()
	d := win.dialog
	addr := fieldsIn(d.Body)[0]
	lastUI.Focus(addr)
	lastWindow.Input(gi.TextInput{Text: testRelays[0].URL + "#abcd-efgh"})
	settle()
	in, ok := d.OnAccept(lastUI).(app.ConnectWindow)
	if !ok || in.Relay.ID != "r1" || in.Relay.URL != "" || in.Code != "ABCD-EFGH" || in.Addr != "" {
		t.Fatalf("Connect sent %+v", in)
	}
	// Pasted whole into the field to add a relay, it is split there too.
	pickItem(relayListIn(t, d.Body), len(testRelays))
	lastWindow.Input(gi.TextInput{Text: "https://other.example.com/k/zz#WXYZ-1234"})
	settle()
	if in := d.OnAccept(lastUI).(app.ConnectWindow); in.Relay.ID != "" || in.Relay.URL != "https://other.example.com/k/zz" || in.Code != "WXYZ-1234" {
		t.Fatalf("Connect sent %+v", in)
	}
	// A link for a relay on the list, pasted over it, picks that one.
	for _, f := range fieldsIn(d.Body) {
		if f.Placeholder == relayFormat {
			f.Select(0, len([]rune(f.Text())))
		}
	}
	lastWindow.Input(gi.TextInput{Text: testRelays[0].URL + "#WXYZ-1234"})
	settle()
	if relayListIn(t, d.Body).Selected() != 0 {
		t.Fatal("the relay on the list is not picked")
	}
}

// Settings › Sharing keeps the relay picked for links at once.
func TestSettingsKeepsTheLinkRelayPicked(t *testing.T) {
	win, _, publish := windowStage(t)
	st := app.State{Panes: []app.Pane{{ID: "s", Title: "Settings", Kind: app.KindSettings}}, Layout: boxLayout(&app.Box{Pane: "s"}), Focus: "s"}
	st.Serving.Relays, st.LinkSetup = twoRelays, app.LinkSetup{Name: "Anna", RelayID: "r1"}
	publish(st)
	p := win.settings
	if p == nil {
		t.Fatal("no Settings pane")
	}
	if p.linkRelays.list.Selected() != 0 {
		t.Fatalf("the relay shown is %d", p.linkRelays.list.Selected())
	}
	sentIntents()
	pickItem(p.linkRelays.list, 1)
	want := app.SetLinkSetup{Name: "Anna", Relay: app.RelayPick{ID: "r2", Via: "s1"}}
	if got := sentIntents(); !slices.Contains(got, gunim.Intent(want)) {
		t.Fatalf("picking sent %+v", got)
	}
	// Picking Add a relay… keeps nothing until a relay is saved.
	pickItem(p.linkRelays.list, 2)
	if got := sentIntents(); len(got) != 0 {
		t.Fatalf("Add a relay… sent %+v", got)
	}
	p.linkRelays.url.SetText("nonsense", lastUI)
	p.linkSave.OnClick(lastUI)
	if got := sentIntents(); len(got) != 0 || p.linkNote.Text == "" {
		t.Fatalf("a relay that is none sent %+v, saying %q", got, p.linkNote.Text)
	}
}
