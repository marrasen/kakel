package view

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
)

// kakelsState is a window whose network holds this laptop, a desktop
// online and a server last seen 3 hours ago.
func kakelsState(now time.Time) app.State {
	st := withServers(app.State{Focus: "ps", Panes: []app.Pane{{ID: "t1", Title: "bash", Kind: app.KindTerminal}}})
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Relay: "home.example.net:7443", Reached: true,
		Devices: []app.NetDevice{
			{ID: "d1", Name: "laptop", Role: "admin", This: true, Online: true},
			{ID: "d2", Name: "desktop-win", Role: "admin", Online: true, Machine: machines.NetID("d2"), LetIn: true},
			{ID: "d3", Name: "nas", Role: "server", Machine: machines.NetID("d3"), Seen: now.Add(-3*time.Hour - time.Minute)},
		}}
	return withDefaults(st)
}

// The kakels of the network stand under YOUR KAKELS, after this
// computer and before the folders: each with its role, online or when it
// was last seen, Open Window, and a chip saying the path while it is
// online. A kakel going away fades its dot rather than switching it.
func TestYourKakelsCards(t *testing.T) {
	now := time.Now()
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	st := kakelsState(now)
	publish(st)
	settle()
	var groups []string
	for _, g := range win.cards.groups {
		groups = append(groups, g.key+" "+g.title)
	}
	if len(groups) < 2 || groups[0] != groupHere+" THIS COMPUTER" || groups[1] != groupKakels+" YOUR KAKELS" {
		t.Fatalf("YOUR KAKELS is not after this computer: %q", groups)
	}
	desk, nas := win.cards.cards[machines.NetID("d2")], win.cards.cards[machines.NetID("d3")]
	if desk == nil || nas == nil {
		t.Fatalf("no card for each kakel: %v", win.cards.order)
	}
	if desk.info.sub != "laptop or desktop · online" || nas.info.sub != "server · last seen 3 h ago" {
		t.Errorf("the cards say %q and %q", desk.info.sub, nas.info.sub)
	}
	if desk.info.section != sectionKakels || desk.info.badge != "DW" {
		t.Errorf("the desktop's card is %+v", desk.info)
	}
	if bs := desk.head.buttonsShown(); bs != [4]bool{chipTerminal: true} {
		t.Errorf("a kakel not connected shows the buttons %v", bs)
	}
	if got := desk.head.chips[chipTerminal].Label; got != "Open Window" {
		t.Errorf("the first button says %q", got)
	}
	if path := desk.head.tags[0]; path.Hidden() || path.Text != "via home.example.net" {
		t.Errorf("the desktop's path chip says %q, hidden %v", path.Text, path.Hidden())
	}
	if !nas.head.tags[0].Hidden() {
		t.Errorf("the server, away, has a path chip: %q", nas.head.tags[0].Text)
	}
	if v := desk.head.presence.Value(); v < 0.99 {
		t.Errorf("the desktop's dot is lit %v while it is online", v)
	}
	if v := nas.head.presence.Value(); v > 0.01 {
		t.Errorf("the server's dot is lit %v while it is away", v)
	}

	// Open Window opens a window on it by its device ID.
	drainIntents()
	desk.head.chips[chipTerminal].OnClick(lastUI)
	if sent := sentIntents(); !slices.Contains(sent, any(app.OpenKakel{Device: "d2"})) {
		t.Errorf("Open Window sent %#v", sent)
	}

	// The desktop goes away: its dot fades, and its chip goes.
	st.Network.Devices[1].Online, st.Network.Devices[1].Seen = false, now
	publish(st)
	if v := desk.head.presence.Value(); v <= 0.01 || v >= 0.99 {
		t.Errorf("the desktop's dot is lit %v a few frames after it went away: it switched rather than faded", v)
	}
	settle()
	if v := desk.head.presence.Value(); v > 0.01 {
		t.Errorf("the desktop's dot is lit %v once it has settled away", v)
	}
	if desk.info.sub != "laptop or desktop · last seen just now" || !desk.head.tags[0].Hidden() {
		t.Errorf("the desktop away says %q, its chip hidden %v", desk.info.sub, desk.head.tags[0].Hidden())
	}
}

// TestShotsKakels writes the Machines pane with YOUR KAKELS, and frames
// of a kakel going away and another coming online: run with KAKEL_SHOTS
// and DISPLAY set, as TestShots is.
func TestShotsKakels(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "kakels-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			shot(name + "-" + frameName(i))
		}
		settle()
		shot(name)
	}
	now := time.Now()
	for _, width := range []float32{1100, 420} {
		_, _, publish := windowStageOf(t, geom.Sz(width, 700))
		st := kakelsState(now)
		publish(st)
		settle()
		if width != 1100 {
			shot("narrow")
			continue
		}
		shot("cards")
		// The desktop goes away, and the server comes online.
		st.Network.Devices[1].Online, st.Network.Devices[1].Seen = false, now
		st.Network.Devices[2].Online = true
		publish(st)
		moving("presence")
		// A window open on the server, through the relay.
		st.Connected = []machines.ID{machines.NetID("d3")}
		st.Machines = []machines.Info{{ID: machines.NetID("d3"), Name: "nas", Window: true, Since: now.Add(-2 * time.Minute), RTT: 15 * time.Millisecond}}
		st.Network.Devices[2].Path, st.Network.Devices[2].Via = "relay", "home.example.net:7443"
		st.Panes = append(st.Panes, app.Pane{ID: "t2", Title: "marcus@nas: ~", Kind: app.KindTerminal, Machine: machines.NetID("d3")})
		publish(st)
		moving("connected")
	}
}
