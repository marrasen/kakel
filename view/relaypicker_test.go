package view

import (
	"testing"

	"github.com/marrasen/gunim"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/remote"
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

// A link with a claim, pasted in Connect to Another kakel, keeps the
// claim in Code.
func TestConnectKeepsALinksClaim(t *testing.T) {
	win, _, publish := windowStage(t)
	publish(app.State{Serving: app.Serving{Relays: testRelays}})
	win.connectWindowDialog(lastUI)
	settle()
	d := win.dialog
	lastUI.Focus(fieldsIn(d.Body)[0])
	lastWindow.Input(gi.TextInput{Text: testRelays[0].URL + "#abcd-efgh+jkmn-pqrs-tvwx"})
	settle()
	if in, ok := d.OnAccept(lastUI).(app.ConnectWindow); !ok || in.Code != "ABCD-EFGH+JKMN-PQRS-TVWX" {
		t.Fatalf("Connect sent %+v", in)
	}
}

// A link typed a key at a time stays whole in Address, claim and all, rather than split as soon as part of it reads
// as a link.
func TestConnectLeavesATypedLinkWhole(t *testing.T) {
	win, _, publish := windowStage(t)
	publish(app.State{Serving: app.Serving{Relays: testRelays}})
	win.connectWindowDialog(lastUI)
	settle()
	d := win.dialog
	lastUI.Focus(fieldsIn(d.Body)[0])
	link := testRelays[0].URL + "#ABCD-EFGH+JKMN-PQRS-TVWX"
	for _, r := range link {
		lastWindow.Input(gi.TextInput{Text: string(r)})
		settle()
	}
	if in, ok := d.OnAccept(lastUI).(app.ConnectWindow); !ok || in.Addr != link || in.Code != "" {
		t.Fatalf("Connect sent %+v", in)
	}
	// Nor is it split as a key is taken off it
	lastWindow.Input(gi.KeyPress{Key: gi.KeyBackspace})
	settle()
	if in := d.OnAccept(lastUI).(app.ConnectWindow); in.Addr != link[:len(link)-1] || in.Code != "" {
		t.Fatalf("after Backspace, Connect sent %+v", in)
	}
}

// A link typed a key at a time into the field to add a relay is split as Connect is pressed.
func TestConnectSplitsALinkTypedAsTheRelay(t *testing.T) {
	win, _, publish := windowStage(t)
	publish(app.State{Serving: app.Serving{Relays: testRelays}})
	win.connectWindowDialog(lastUI)
	settle()
	d := win.dialog
	walkNodes(d.Body, func(n gunim.Node) {
		if dd, ok := n.(*widget.Dropdown); ok && dd.Label == "Connect" {
			pickItem(dd, 1)
		}
	})
	pickItem(relayListIn(t, d.Body), len(testRelays))
	for _, f := range fieldsIn(d.Body) {
		if f.Placeholder == relayFormat {
			lastUI.Focus(f)
		}
	}
	for _, r := range "https://other.example.com/k/zz#WXYZ-1234+JKMN-PQRS-TVWX" {
		lastWindow.Input(gi.TextInput{Text: string(r)})
		settle()
	}
	if why := d.Check(); why != "" {
		t.Fatalf("Connect is refused: %s", why)
	}
	in := d.OnAccept(lastUI).(app.ConnectWindow)
	if in.Relay.URL != "https://other.example.com/k/zz" || in.Code != "WXYZ-1234+JKMN-PQRS-TVWX" {
		t.Fatalf("Connect sent %+v", in)
	}
}

// In Connect to Another kakel, Through follows the relay picked
// whenever it changes: turning to a relay, picking one, or pasting a
// link or a URL of one on the list into the field to add one.
func TestConnectThroughFollowsTheRelay(t *testing.T) {
	win, _, publish := windowStage(t)
	publish(app.State{Saved: []remote.Host{{ID: "s1", Name: "jump", Address: "jump.example"}},
		Serving: app.Serving{Relays: twoRelays}})
	win.connectWindowDialog(lastUI)
	settle()
	d := win.dialog
	var how, via *widget.Dropdown
	walkNodes(d.Body, func(n gunim.Node) {
		if dd, ok := n.(*widget.Dropdown); ok {
			switch dd.Label {
			case "Connect":
				how = dd
			case "Through":
				via = dd
			}
		}
	})
	if how == nil || via == nil || how.Selected() != 0 {
		t.Fatal("no Connect or Through drop-down, or not Directly")
	}
	list := relayListIn(t, d.Body)
	pickItem(list, 1)
	pickItem(via, 0)
	// Directly, then through a relay: Through is the relay's, s1.
	pickItem(how, 0)
	pickItem(how, 1)
	if via.Selected() != 1 {
		t.Fatalf("turned to a relay, Through is %d", via.Selected())
	}
	pickItem(list, 0)
	if via.Selected() != 0 {
		t.Fatalf("picked r1, Through is %d", via.Selected())
	}
	// A link for r2 pasted into the field to add a relay picks r2 and
	// its Through.
	pickItem(list, 2)
	relays := fieldsIn(d.Body)
	for _, f := range relays {
		if f.Placeholder == relayFormat {
			lastUI.Focus(f)
		}
	}
	lastWindow.Input(gi.TextInput{Text: twoRelays[1].URL + "#ABCD-EFGH"})
	settle()
	if list.Selected() != 1 || via.Selected() != 1 {
		t.Fatalf("pasted a link for r2, the relay is %d and Through %d", list.Selected(), via.Selected())
	}
	in, ok := d.OnAccept(lastUI).(app.ConnectWindow)
	if !ok || in.Relay != (app.RelayPick{ID: "r2", Via: "s1"}) {
		t.Fatalf("Connect sent %+v", in)
	}
}

// A use's own Through for the relay it last went through wins over the
// relay's default: connecting last went through r2 from this machine,
// though r2's default is s1. Another relay picked offers its default.
func TestConnectOffersItsOwnThrough(t *testing.T) {
	win, _, publish := windowStage(t)
	publish(app.State{Saved: []remote.Host{{ID: "s1", Name: "jump", Address: "jump.example"}},
		Serving: app.Serving{Relays: twoRelays, ConnectRelay: "r2", ConnectVia: ""}})
	win.connectWindowDialog(lastUI)
	settle()
	d := win.dialog
	var via *widget.Dropdown
	walkNodes(d.Body, func(n gunim.Node) {
		if dd, ok := n.(*widget.Dropdown); ok && dd.Label == "Through" {
			via = dd
		}
	})
	list := relayListIn(t, d.Body)
	if list.Selected() != 1 || via.Selected() != 0 {
		t.Fatalf("at first the relay is %d and Through %d", list.Selected(), via.Selected())
	}
	pickItem(list, 0)
	pickItem(list, 1)
	if via.Selected() != 0 {
		t.Fatalf("picked r2 again, Through is %d", via.Selected())
	}
	if in := d.OnAccept(lastUI).(app.ConnectWindow); in.Relay != (app.RelayPick{ID: "r2"}) {
		t.Fatalf("Connect sent %+v", in)
	}
}
