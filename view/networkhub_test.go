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
			words, _ := lastUI.Bounds(r.tip)
			dot, _ := lastUI.Bounds(r.dot)
			if c := dot.Center().Y; c < name.Min.Y || c > words.Max.Y {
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

// A hub with no fingerprint has a head of one line, its icon and dot
// centred on its name; when its fingerprint becomes known, the line
// under the name opens over frames, the icon and dot gliding down to
// the middle of the two lines, rather than jumping (#535).
func TestAHubWithNoFingerprintHasAHeadOfOneLine(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	print := "SHA256:mSpdUgWJFCZfN7RyHDwUnfZY1Sv2zgT3YPtyhmjZgjk"
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true,
		Relays: []app.NetRelay{{Address: "home.example.net:7443", Fingerprint: print, Reached: true},
			{Address: "picard.example.net:7443", Reached: true}}}
	publish(st)
	settle()
	l := win.settings.network.relays
	lastUI.Reveal(l.node)
	settle()
	row := func(addr string) *relayRow {
		r, ok := widget.RowOf[*relayRow](l.list, widget.Key(addr))
		if !ok {
			t.Fatalf("no row for %s", addr)
		}
		return r
	}
	// off is how far the icon and the dot sit from the middle of the
	// name, and tall how much taller the words are than the name.
	measure := func(r *relayRow) (iconOff, dotOff, tall float32) {
		name, _ := lastUI.Bounds(r.addr)
		words, _ := lastUI.Bounds(r.tip)
		ic, _ := lastUI.Bounds(r.icon)
		dot, _ := lastUI.Bounds(r.dot)
		mid := name.Center().Y
		return ic.Center().Y - mid, dot.Center().Y - mid, words.Size().H - name.Size().H
	}
	near := func(v float32) bool { return v > -1 && v < 1 }
	picard := row("picard.example.net:7443")
	if i, d, h := measure(picard); !near(i) || !near(d) || !near(h) {
		t.Errorf("with no fingerprint, the icon is %v and the dot %v off the name's middle, the words %v taller than the name", i, d, h)
	}
	if picard.tip.Text != "picard.example.net:7443" {
		t.Errorf("with no fingerprint, the tooltip says %q", picard.tip.Text)
	}
	// The hub with a fingerprint has two lines, the icon and dot
	// between them.
	_, homeDot, homeTall := measure(row("home.example.net:7443"))
	if homeTall < 8 || homeDot < 4 {
		t.Errorf("with a fingerprint, the words are %v taller than the name and the dot %v below its middle", homeTall, homeDot)
	}
	// The fingerprint becomes known: the dot glides down, never back,
	// and shows midway.
	st.Network.Relays[1].Fingerprint = print
	publish(st)
	// The dot glides on its own, so the words' own height is watched
	// too: a fold that jumped open would still move the dot.
	var last float32
	var mid, wordsMid bool
	for range movingFrames {
		frames(1)
		_, d, h := measure(picard)
		if d < last-0.5 {
			t.Fatalf("the dot went back up from %v to %v", last, d)
		}
		if d > 1 && d < homeDot-1 {
			mid = true
		}
		if h > 1 && h < homeTall-1 {
			wordsMid = true
		}
		last = d
	}
	settle()
	if !mid {
		t.Error("the dot never showed midway: the fingerprint's line jumped in")
	}
	if !wordsMid {
		t.Error("the words never showed midway: the fingerprint's line jumped in")
	}
	if _, d, h := measure(picard); d < homeDot-0.5 || h < homeTall-0.5 {
		t.Errorf("with its fingerprint known, picard's dot is %v off and its words %v taller, want %v and %v as home's", d, h, homeDot, homeTall)
	}
	// And it goes again: back to one line, over frames.
	st.Network.Relays[1].Fingerprint = ""
	publish(st)
	mid, wordsMid = false, false
	for range movingFrames {
		frames(1)
		_, d, h := measure(picard)
		if d > 1 && d < homeDot-1 {
			mid = true
		}
		if h > 1 && h < homeTall-1 {
			wordsMid = true
			// The old fingerprint stays while its line folds away.
			if picard.about.Text != print {
				t.Fatalf("folding away, the fingerprint's line says %q", picard.about.Text)
			}
		}
	}
	settle()
	if !mid {
		t.Error("the dot never showed midway: the fingerprint's line went at once")
	}
	if !wordsMid {
		t.Error("the words never showed midway: the fingerprint's line went at once")
	}
	if i, d, h := measure(picard); !near(i) || !near(d) || !near(h) {
		t.Errorf("with the fingerprint gone, the icon is %v and the dot %v off the name's middle, the words %v taller", i, d, h)
	}
}
