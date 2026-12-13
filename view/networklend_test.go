package view

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
)

// A carry tick clicked stays ticked while the key is on its way, frame
// by frame, though the key is not carried until the carry is done: the
// row says what was asked while it is busy. Taken out, it stays unticked
// the same way. With KAKEL_SHOTS set, under a private X server, it
// writes the frames.
func TestACarryTickHoldsWhileTheKeyIsCarried(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	win, _, publish := windowStageOf(t, geom.Sz(1000, 2300))
	fileKey := app.NetCarryKey{Fingerprint: "SHA256:Zt3Kp8wQ1nR5vX7cB2mL9yH4jF6dS0aG1eU3oI8tY2q", Type: "ssh-rsa", Comment: "github",
		File: "~/.ssh/id_github"}
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true, Reached: true, Roster: 2,
		Devices: []app.NetDevice{{ID: "d1", Name: "laptop", Role: "admin", This: true, Online: true},
			{ID: "d3", Name: "nas", Role: "server", Online: true}}}
	carry := func(k app.NetCarryKey) {
		st.Network.Keys = app.NetKeys{Carry: []app.NetCarryKakel{{Device: "d3", Name: "nas", Keys: []app.NetCarryKey{k}}}}
		publish(st)
	}
	carry(fileKey)
	settle()
	var box *widget.Checkbox
	walkNodes(win.settings.network.node, func(n gunim.Node) {
		if c, ok := n.(*widget.Checkbox); ok && c.Label == "Carry github to nas" {
			box = c
		}
	})
	if box == nil {
		t.Fatal("no tick to carry github to nas")
	}
	shot := 0
	frame := func(name string) {
		lastWindow.Frame(time.Second / 60)
		if dir != "" {
			shot++
			gunimtest.WritePNG(t, filepath.Join(dir, "carrytick-"+name+"-"+frameName(shot)+".png"), gunimtest.Pixels(t, lastWindow))
		}
	}
	// Each frame from the click to the end: the tick shows want.
	watch := func(name string, want bool, steps func(i int)) {
		t.Helper()
		for i := range 60 {
			steps(i)
			frame(name)
			if box.Checked() != want {
				t.Fatalf("%s, frame %d: the tick flicked to %v", name, i, box.Checked())
			}
		}
	}

	drainIntents()
	at := centre(t, box)
	lastWindow.Input(gi.PointerMove{Pos: at})
	lastWindow.Input(gi.PointerDown{Pos: at, Button: gi.ButtonPrimary, Clicks: 1})
	lastWindow.Input(gi.PointerUp{Pos: at, Button: gi.ButtonPrimary})
	if in, ok := nextIntent(t).(app.NetworkCarry); !ok || !in.On || in.Device != "d3" {
		t.Fatalf("the click sent %#v", in)
	}
	busy := fileKey
	busy.Busy, busy.Want = true, true
	done := fileKey
	done.Carried = true
	watch("carrying", true, func(i int) {
		switch i {
		case 2:
			carry(busy) // the app says it is carrying it
		case 20:
			carry(busy) // something else on the page changed
		case 40:
			carry(done) // carried
		}
	})
	if box.Disabled {
		t.Fatal("the tick stayed disabled once the key was carried")
	}

	// Taken out: the click unticks it, and it stays so while busy.
	drainIntents()
	lastWindow.Input(gi.PointerMove{Pos: at})
	lastWindow.Input(gi.PointerDown{Pos: at, Button: gi.ButtonPrimary, Clicks: 1})
	lastWindow.Input(gi.PointerUp{Pos: at, Button: gi.ButtonPrimary})
	if in, ok := nextIntent(t).(app.NetworkCarry); !ok || in.On {
		t.Fatalf("the click sent %#v", in)
	}
	out := done
	out.Busy, out.Want = true, false
	watch("taking-out", false, func(i int) {
		switch i {
		case 2:
			carry(out)
		case 40:
			carry(fileKey)
		}
	})
}
