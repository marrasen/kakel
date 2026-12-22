package view

import (
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
)

// Add a hub… takes a server's hub line whole: the fingerprint and the
// claim token fold away as it is pasted, and come back for a relay's
// address. Add sends the line.
func TestAddAHubTakesTheLineWhole(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true,
		Relays: []app.NetRelay{{Address: "home.example.net:7443", Reached: true}}}
	publish(st)
	settle()
	l := win.settings.network.relays
	if l.add.Label != "Add a hub…" {
		t.Errorf("the button says %q", l.add.Label)
	}
	l.add.OnClick(lastUI)
	settle()
	paste := func(s string) {
		l.addr.SetText(s, lastUI)
		l.addr.OnChange(s, lastUI)
		settle()
	}
	paste(hubLineForShots)
	if l.apart.Open() {
		t.Error("with a hub's line pasted, the fingerprint and the token still show")
	}
	if in, ok := l.commit.OnClick(lastUI).(app.NetworkRelayAdd); !ok || in.Relay != hubLineForShots {
		t.Errorf("Add sends %+v", in)
	}
	paste("picard.example.net:7443")
	if !l.apart.Open() {
		t.Error("for a relay's address, the fingerprint and the token don't show")
	}
}

// Each hub row keeps its dot beside its name, and its buttons in it,
// above the next row's name, however wide the window and long the name
// (#529).
func TestHubRowsKeepTheirDotAndButtons(t *testing.T) {
	long := "a-hub-with-a-very-long-name.somewhere.far.away.example.net:7443"
	for _, width := range []float32{1400, 1000, 560} {
		win, _, publish := windowStageOf(t, geom.Sz(width, 900))
		st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
			Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
		st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true,
			Relays: []app.NetRelay{{Address: "home.example.net:7443", Fingerprint: "SHA256:mSpdUgWJFCZfN7RyHDwUnfZY1Sv2zgT3YPtyhmjZgjk", Reached: true},
				{Address: long, Fingerprint: "SHA256:cW+WhP8D9Jeb5mxnguxKUplx6qjS+L3l7dRf/xE1RWc"},
				{Address: "picard.example.net:7443", Reached: true}}}
		publish(st)
		settle()
		l := win.settings.network.relays
		lastUI.Reveal(l.node)
		settle()
		var rows []*relayRow
		for _, rl := range st.Network.Relays {
			r, ok := widget.RowOf[*relayRow](l.list, widget.Key(rl.Address))
			if !ok {
				t.Fatalf("at %v, no row for %s", width, rl.Address)
			}
			rows = append(rows, r)
		}
		for i, r := range rows {
			name, _ := lastUI.Bounds(r.addr)
			about, _ := lastUI.Bounds(r.about)
			dot, _ := lastUI.Bounds(r.dot)
			if c := dot.Center().Y; c < name.Min.Y || c > about.Max.Y {
				t.Errorf("at %v, row %d's dot %v is not beside its name %v", width, i, dot, name)
			}
			if name.Size().H > 30 {
				t.Errorf("at %v, row %d's name takes %v: more than one line", width, i, name.Size().H)
			}
			remove, _ := lastUI.Bounds(r.remove)
			if remove.Min.Y < name.Max.Y {
				t.Errorf("at %v, row %d's Remove %v is not under its name %v", width, i, remove, name)
			}
			// Remove stands in its own row, with the row's room under
			// it, and the next row's name below that row.
			row, _ := lastUI.Bounds(r.node)
			if room := row.Max.Y - remove.Max.Y; room < relayButtons.Get(lastUI.Theme()).Bottom {
				t.Errorf("at %v, row %d's Remove %v has %v under it in its row %v", width, i, remove, room, row)
			}
			if i+1 < len(rows) {
				next, _ := lastUI.Bounds(rows[i+1].addr)
				if next.Min.Y < row.Max.Y {
					t.Errorf("at %v, row %d reaches down to %v, past the next row's name %v", width, i, row.Max.Y, next)
				}
			}
		}
		if rows[1].tip.Text != long+"\n"+rows[1].about.Text {
			t.Errorf("the long hub's tooltip says %q", rows[1].tip.Text)
		}
	}
}
