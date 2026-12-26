package view

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/access"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/widget"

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

// The kakels of the network stand under YOUR COMPUTERS, after this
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
	if len(groups) < 2 || groups[0] != groupHere+" THIS COMPUTER" || groups[1] != groupKakels+" YOUR COMPUTERS" {
		t.Fatalf("YOUR COMPUTERS is not after this computer: %q", groups)
	}
	desk, nas := win.cards.cards[machines.NetID("d2")], win.cards.cards[machines.NetID("d3")]
	if desk == nil || nas == nil {
		t.Fatalf("no card for each kakel: %v", win.cards.order)
	}
	if desk.info.sub != "laptop or desktop · online" || nas.info.sub != "server · last seen 3 h ago" {
		t.Errorf("the cards say %q and %q", desk.info.sub, nas.info.sub)
	}
	if desk.info.section != sectionKakels {
		t.Errorf("the desktop's card is %+v", desk.info)
	}
	// Each badge shows its role's icon, as People does, not letters.
	if ic, ok := desk.head.badgeIcon(); !ok || ic != icon.Laptop {
		t.Errorf("the desktop's badge shows %v, %v", ic, ok)
	}
	if ic, ok := nas.head.badgeIcon(); !ok || ic != icon.Server {
		t.Errorf("the server's badge shows %v, %v", ic, ok)
	}
	if bs := desk.head.buttonsShown(); bs != [4]bool{chipTerminal: true, chipMore: true} {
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
	// Its words cross-fade with the dot: "online" fades out as "last
	// seen just now" fades in, a little more on every frame.
	sw := desk.head.subSwap
	if sw == nil || desk.head.subWas != "laptop or desktop · online" {
		t.Fatalf("the desktop's words don't fade from the ones before: was %q", desk.head.subWas)
	}
	last := sw.Value()
	if last <= 0.01 || last >= 0.99 {
		t.Errorf("the new words are %v in a few frames after it went away: they jumped rather than faded", last)
	}
	for i := 0; last < 0.999 && i < 120; i++ {
		frames(1)
		if v := sw.Value(); v < last-0.001 {
			t.Fatalf("frame %d: the new words went back from %v to %v", i, last, v)
		}
		last = sw.Value()
	}
	settle()
	if v := desk.head.presence.Value(); v > 0.01 {
		t.Errorf("the desktop's dot is lit %v once it has settled away", v)
	}
	if v := sw.Value(); v < 0.999 {
		t.Errorf("the new words are %v in once settled", v)
	}
	if desk.info.sub != "laptop or desktop · last seen just now" || !desk.head.tags[0].Hidden() {
		t.Errorf("the desktop away says %q, its chip hidden %v", desk.info.sub, desk.head.tags[0].Hidden())
	}
}

// A kakel's ⋯ menu ends with Remove from network…, which asks the app to
// take that device out; one not connected has only that.
func TestRemoveFromNetworkInTheMenu(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	publish(kakelsState(time.Now()))
	settle()
	desk := win.cards.cards[machines.NetID("d2")]
	if desk == nil {
		t.Fatalf("no card for the desktop: %v", win.cards.order)
	}
	win.openMachineMenu(desk.head, lastUI)
	frames(2)
	var labels []string
	for _, it := range desk.head.menu.Items() {
		labels = append(labels, it.Label)
	}
	if !slices.Equal(labels, []string{"Network", "Forward agent", "Remove from network…"}) {
		t.Fatalf("the menu of a kakel not connected is %q", labels)
	}
	drainIntents()
	desk.head.menu.OnPick(2, lastUI)
	frames(2)
	if sent := sentIntents(); !slices.Contains(sent, any(app.NetworkRemove{Device: "d2"})) {
		t.Errorf("Remove from network… sent %#v", sent)
	}
}

// TestShotsKakels writes the Machines pane with YOUR COMPUTERS, and frames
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
		win, _, publish := windowStageOf(t, geom.Sz(width, 700))
		st := kakelsState(now)
		publish(st)
		settle()
		if width != 1100 {
			shot("narrow")
			continue
		}
		shot("cards")
		// The ⋯ menu of the desktop ends with Remove from network….
		head := win.cards.cards[machines.NetID("d2")].head
		win.openMachineMenu(head, lastUI)
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			for range 3 {
				head.popup.Tick()
			}
			img, err := head.popup.Offscreen().Pixels()
			if err != nil {
				t.Skipf("no pixels of the menu: %v", err)
			}
			gunimtest.WritePNG(t, filepath.Join(dir, "kakels-menu-"+frameName(i)+".png"), img)
		}
		settle()
		shot("menu")
		win.cards.cards[machines.NetID("d2")].head.closeMenu(lastUI)
		settle()
		// It asks first, and says plainly what the desktop could read.
		st.Asks = []app.Ask{{ID: 1, Title: "Remove desktop-win from Home?",
			Text: "Until now desktop-win could read your network's shared settings: the machines, their addresses, users, folders and host keys. " +
				"It could open windows with Everything on your computers, and sign in to the shared machines that know its key. " +
				"It may have copied any of that, and keeps what it copied: removing it can't take that back.\n\n" +
				"Once removed, the hub refuses it, your computers hang up on it, and what changes after is sealed with a new key it never gets. " +
				"Its admin key can't change who is in the network any more.",
			Facts: []app.AskFact{{Label: "Device key", Name: "SHA256:9fQx2Lm…", Note: "desktop-win, a laptop or desktop"}},
			Yes:   "Remove", No: "Cancel", Danger: true}}
		publish(st)
		moving("ask")
		st.Asks = nil
		publish(st)
		settle()
		// Removed: its card shrinks out.
		removed := st
		removed.Network.Devices = slices.Delete(slices.Clone(st.Network.Devices), 1, 2)
		publish(removed)
		moving("removed")
		publish(st)
		settle()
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
		// The path changes: the chip crossfades to the new one.
		st.Network.Devices[2].Via = "relay.a-rather-long-hostname.example.org:7443"
		publish(st)
		moving("path")
		// Reached again on the LAN: the chip fades to direct.
		st.Network.Devices[2].Path, st.Network.Devices[2].Via, st.Network.Devices[2].RTT = "direct", "192.168.1.20:41234", time.Millisecond
		publish(st)
		moving("direct")
	}
	// The pane narrows past the room for the long path chip: it fades
	// out.
	_, _, publish := windowStageOf(t, geom.Sz(700, 700))
	st := kakelsState(now)
	st.Network.Devices[2].Online = true
	st.Connected = []machines.ID{machines.NetID("d3")}
	st.Machines = []machines.Info{{ID: machines.NetID("d3"), Name: "nas", Window: true, Since: now.Add(-2 * time.Minute), RTT: 15 * time.Millisecond}}
	st.Network.Devices[2].Path, st.Network.Devices[2].Via = "relay", "relay.a-rather-long-hostname-for-a-relay.example.org:7443"
	publish(st)
	settle()
	shot("wide")
	lastWindow.Offscreen().Resize(geom.Sz(500, 700))
	moving("narrowing")
}

// A card's header reads as a group named for its kakel, holding Open
// Window, so a screen reader keeps the buttons in it. A tag with no room
// left as the card narrows fades out, not at once.
func TestAKakelCardIsAGroupAndItsTagFades(t *testing.T) {
	now := time.Now()
	win, _, publish := windowStageOf(t, geom.Sz(700, 700))
	st := kakelsState(now)
	st.Network.Devices[2].Online = true
	st.Connected = []machines.ID{machines.NetID("d3")}
	st.Machines = []machines.Info{{ID: machines.NetID("d3"), Name: "nas", Window: true, Since: now.Add(-2 * time.Minute), RTT: 15 * time.Millisecond}}
	st.Network.Devices[2].Path, st.Network.Devices[2].Via = "relay", "relay.a-rather-long-hostname-for-a-relay.example.org:7443"
	st.Panes = append(st.Panes, app.Pane{ID: "t2", Title: "marcus@nas: ~", Kind: app.KindTerminal, Machine: machines.NetID("d3")})
	publish(st)
	settle()

	var card *access.Node
	var walk func(n *access.Node, in *access.Node)
	opens := false
	walk = func(n, in *access.Node) {
		if n.Role == access.RoleGroup && n.Name == "desktop-win" {
			card, in = n, n
		}
		if in != nil && n.Role == access.RoleButton && n.Name == "Open Window" {
			opens = true
		}
		for _, k := range n.Children {
			walk(k, in)
		}
	}
	walk(lastWindow.Access().Root, nil)
	if card == nil || !opens {
		t.Fatalf("the desktop's card reads as %+v, holding Open Window %v", card, opens)
	}

	// A new path crossfades on the chip, its width gliding.
	desk := win.cards.cards[machines.NetID("d2")].head.tags[0]
	st.Network.Devices[1].Via = "a-much-longer-relay.example.com:7443"
	publish(st)
	frames(3)
	if desk.Text != "via a-much-longer-relay.example.com" || desk.SizeMoved().W == 0 {
		t.Errorf("the desktop's path chip says %q, its width moving %v: it popped rather than faded", desk.Text, desk.SizeMoved().W)
	}
	settle()

	nas := win.cards.cards[machines.NetID("d3")]
	if v := nas.head.tagFades[0].Value(); v < 0.99 {
		t.Fatalf("the server's path chip shows %v with room for it", v)
	}
	lastWindow.Offscreen().Resize(geom.Sz(500, 700))
	frames(4)
	if v := nas.head.tagFades[0].Value(); v <= 0.01 || v >= 0.99 {
		t.Errorf("the path chip is at %v a few frames after its room went: it popped rather than faded", v)
	}
	settle()
	if v := nas.head.tagFades[0].Value(); v > 0.01 || win.cards.compact {
		t.Errorf("the path chip is at %v once settled with no room, compact %v", v, win.cards.compact)
	}
}

// The path chip says how a kakel connected to is reached, with the round
// trip: "via home.example.net, 15 ms" through the relay, "direct, 1 ms"
// on the LAN. A change fades its words and colour, not at once.
func TestThePathChipSaysDirectOrVia(t *testing.T) {
	now := time.Now()
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	st := kakelsState(now)
	st.Network.Devices[2].Online = true
	st.Connected = []machines.ID{machines.NetID("d3")}
	st.Network.Devices[2].Path, st.Network.Devices[2].Via, st.Network.Devices[2].RTT = "relay", "home.example.net:7443", 15*time.Millisecond
	publish(st)
	settle()
	chip := win.cards.cards[machines.NetID("d3")].head.tags[0]
	if chip.Text != "via home.example.net, 15 ms" {
		t.Fatalf("through the relay the chip says %q", chip.Text)
	}
	st.Network.Devices[2].Path, st.Network.Devices[2].Via, st.Network.Devices[2].RTT = "direct", "192.168.1.20:41234", 400*time.Microsecond
	publish(st)
	frames(3)
	if chip.Text != "direct, 1 ms" || chip.SizeMoved().W == 0 {
		t.Errorf("on the LAN the chip says %q, its width moving %v: it popped rather than faded", chip.Text, chip.SizeMoved().W)
	}
	settle()
	if got := pathWords(app.NetDevice{Online: true}, "picard.example.net"); got != "via picard.example.net" {
		t.Errorf("online, not connected, the chip says %q", got)
	}
}

// Forward agent in a kakel's menu is ticked while it is on, and picking
// it turns it the other way.
func TestForwardAgentInTheMenu(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	st := kakelsState(time.Now())
	publish(st)
	settle()
	desk := win.cards.cards[machines.NetID("d2")]
	win.openMachineMenu(desk.head, lastUI)
	frames(2)
	if it := desk.head.menu.Items()[1]; it.Label != "Forward agent" || it.Checked {
		t.Fatalf("off, the item is %+v", it)
	}
	drainIntents()
	desk.head.menu.OnPick(1, lastUI)
	frames(2)
	if sent := sentIntents(); !slices.Contains(sent, any(app.NetworkForwardAgent{Device: "d2", On: true})) {
		t.Fatalf("Forward agent sent %#v", sent)
	}
	st.Network.Devices[1].ForwardAgent = true
	publish(st)
	settle()
	win.openMachineMenu(desk.head, lastUI)
	frames(2)
	if it := desk.head.menu.Items()[1]; !it.Checked {
		t.Fatalf("on, the item is %+v", it)
	}
	drainIntents()
	desk.head.menu.OnPick(1, lastUI)
	frames(2)
	if sent := sentIntents(); !slices.Contains(sent, any(app.NetworkForwardAgent{Device: "d2", On: false})) {
		t.Fatalf("Forward agent, on, sent %#v", sent)
	}
}

// TestShotsForwardAgent writes a kakel's menu opening with Forward agent
// ticked: run with KAKEL_SHOTS and DISPLAY set, as TestShots is.
func TestShotsForwardAgent(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	st := kakelsState(time.Now())
	st.Network.Devices[1].ForwardAgent = true
	publish(st)
	settle()
	head := win.cards.cards[machines.NetID("d2")].head
	win.openMachineMenu(head, lastUI)
	for i := 1; i <= movingFrames; i += 3 {
		frames(3)
		for range 3 {
			head.popup.Tick()
		}
		img, err := head.popup.Offscreen().Pixels()
		if err != nil {
			t.Skipf("no pixels of the menu: %v", err)
		}
		gunimtest.WritePNG(t, filepath.Join(dir, "forward-menu-"+frameName(i)+".png"), img)
	}
	settle()
	img, err := head.popup.Offscreen().Pixels()
	if err != nil {
		t.Skipf("no pixels of the menu: %v", err)
	}
	gunimtest.WritePNG(t, filepath.Join(dir, "forward-menu.png"), img)
	gunimtest.WritePNG(t, filepath.Join(dir, "forward-cards.png"), gunimtest.Pixels(t, lastWindow))
}

// A card with no way of its own falls back to the relay this kakel
// reaches first: a hub is called by its public name there, never by
// where it is ("home.example.net, UDP port 51820") nor its made-up name.
func TestACardFallsBackToTheHubsName(t *testing.T) {
	hub := app.NetRelay{Address: "hub-0a12b83c.invalid:1", Where: "home.example.net, UDP port 51820", Called: "home.example.net"}
	plain := app.NetRelay{Address: "picard.example.net:7443", Where: "picard.example.net:7443", Called: "picard.example.net:7443"}
	for _, c := range []struct {
		n    app.NetworkState
		want string
	}{
		{app.NetworkState{Relays: []app.NetRelay{plain, func() app.NetRelay { h := hub; h.Reached = true; return h }()}}, "via home.example.net"},
		{app.NetworkState{Relays: []app.NetRelay{hub, plain}, Relay: hub.Where}, "via home.example.net"},
		{app.NetworkState{Relays: []app.NetRelay{func() app.NetRelay { p := plain; p.Reached = true; return p }(), hub}}, "via picard.example.net"},
	} {
		d := app.NetDevice{Online: true}
		if got := pathWords(d, relayHostOf(firstReached(c.n))); got != c.want {
			t.Errorf("the chip says %q, want %q", got, c.want)
		}
	}
}

// With the hub out of reach, the cards say so, and when each kakel was last
// seen, by the clock: nobody knows who is online. The words fade from the
// ones before. One connected to on the LAN is online all the same, and once
// the hub is back, each says again how it is.
func TestTheCardsSayThatTheHubCantBeReached(t *testing.T) {
	now := time.Now()
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	st := kakelsState(now)
	st.Network.Devices = append(st.Network.Devices,
		app.NetDevice{ID: "d4", Name: "cabin", Role: "server", Machine: machines.NetID("d4")},
		app.NetDevice{ID: "d5", Name: "attic", Role: "server", Machine: machines.NetID("d5"), Online: true, Path: "direct", Via: "192.168.1.5:24873"})
	publish(st)
	settle()
	desk := win.cards.cards[machines.NetID("d2")]
	devices := slices.Clone(st.Network.Devices)
	off := slices.Clone(devices)
	off[1].Online, off[1].Seen = false, now
	st.Network.Devices, st.Network.Away = off, "the hub"
	publish(st)
	if sw := desk.head.subSwap; sw == nil || sw.Value() <= 0.01 || sw.Value() >= 0.99 {
		t.Errorf("the words jumped rather than faded")
	}
	settle()
	for id, want := range map[string]string{
		"d2": "Can't reach the hub, last seen " + now.Format("15:04"),
		"d3": "Can't reach the hub, last seen " + clockAt(off[2].Seen, now),
		"d4": "Can't reach the hub, not seen yet",
		"d5": "server · online",
	} {
		if got := win.cards.cards[machines.NetID(id)].info.sub; got != want {
			t.Errorf("the card of %s says %q, want %q", id, got, want)
		}
	}
	// A screen reader hears it with the card's name.
	if got := desk.head.Access().Description; !strings.HasPrefix(got, "Can't reach the hub, last seen ") {
		t.Errorf("a screen reader hears %q", got)
	}
	st.Network.Devices, st.Network.Away = devices, ""
	publish(st)
	settle()
	if got := desk.info.sub; got != "laptop or desktop · online" {
		t.Errorf("the hub back, the card says %q", got)
	}
}

// The palette lists the kakels of the network that no machine line has,
// each opening a window on it, from its line and from its chip, as the
// card's Open Window does. This kakel has none.
func TestThePaletteOpensWindowsOnTheKakels(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	publish(kakelsState(time.Now()))
	settle()
	at := func(title string) int {
		return slices.IndexFunc(win.palette.Items, func(it widget.PaletteItem) bool { return it.Title == title })
	}
	if at("laptop") >= 0 {
		t.Fatal("the palette lists this kakel")
	}
	desk, nas := at("desktop-win"), at("nas")
	if desk < 0 || nas < 0 {
		t.Fatal("the palette lists no line for each kakel")
	}
	if it := win.palette.Items[desk]; !slices.Equal(it.Chips, []string{"Open Window"}) || it.Detail != "your kakel, in your network" {
		t.Fatalf("the desktop's line is %+v", it)
	}
	if it := win.palette.Items[nas]; it.Detail != "your server, in your network" || !slices.Contains(it.Also, "open window") {
		t.Fatalf("the server's line is %+v", it)
	}
	drain()
	win.palette.OnPick(desk, lastUI)
	frames(1)
	if in := nextIntentOr(); in != (app.OpenKakel{Device: "d2"}) {
		t.Fatalf("its line sent %#v", in)
	}
	drain()
	win.palette.OnChip(nas, 0, lastUI)
	frames(1)
	if in := nextIntentOr(); in != (app.OpenKakel{Device: "d3"}) {
		t.Fatalf("its chip sent %#v", in)
	}
	// A kakel added later has its line once it is there.
	st := kakelsState(time.Now())
	st.Network.Devices = append(st.Network.Devices, app.NetDevice{ID: "d4", Name: "office", Role: "admin", Machine: machines.NetID("d4")})
	publish(st)
	settle()
	if at("office") < 0 {
		t.Fatal("a kakel let in later has no line")
	}
	// Connected, a kakel has one line, a machine's, and its first chip
	// still opens a window on it.
	st.Connected = []machines.ID{machines.NetID("d2")}
	publish(st)
	settle()
	lines := 0
	for _, id := range win.paletteIDs {
		if id == kakelOpenPrefix+"d2" || id == "machine:"+string(machines.NetID("d2")) {
			lines++
		}
	}
	desk = slices.Index(win.paletteIDs, "machine:"+string(machines.NetID("d2")))
	if lines != 1 || desk < 0 || len(win.palette.Items[desk].Chips) < 2 || win.palette.Items[desk].Chips[0] != "Open Window" {
		t.Fatalf("connected, the desktop has %d lines, its own %+v", lines, win.palette.Items[max(desk, 0)])
	}
	drain()
	win.palette.OnChip(desk, 0, lastUI)
	frames(1)
	if in := nextIntentOr(); in != (app.OpenKakel{Device: "d2"}) {
		t.Fatalf("its Open Window chip, connected, sent %#v", in)
	}
}

// Each row under Your kakels in Settings › Network has the menu of the
// kakel's card in Machines: Open Window, Forward agent and Remove from
// network…. This kakel's row has none.
func TestTheKakelRowsInSettingsHaveTheCardsMenu(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1100, 800))
	st := kakelsState(time.Now())
	st.Panes = append(st.Panes, app.Pane{ID: "p1", Kind: app.KindSettings, Title: "Settings"})
	st.Layout, st.Focus, st.SettingsTab, st.SettingsAsked = boxLayout(&app.Box{Pane: "p1"}), "p1", app.SettingsTabNetwork, 1
	st.Network.Admin = true
	st.Network.Devices[1].ForwardAgent = true
	publish(st)
	settle()
	rows := map[string]*kakelRow{}
	walkNodes(win.settings.network.node, func(n gunim.Node) {
		if r, ok := n.(*kakelRow); ok {
			rows[r.name.Text] = r
		}
	})
	me, desk, nas := rows["laptop · this computer"], rows["desktop-win"], rows["nas"]
	if me == nil || desk == nil || nas == nil {
		t.Fatalf("the rows are %v", slices.Collect(maps.Keys(rows)))
	}
	if !me.more.Disabled {
		t.Fatal("this kakel's row has a menu")
	}
	var labels []string
	for _, it := range desk.more.Items() {
		labels = append(labels, it.Label)
	}
	if !slices.Equal(labels, []string{"Open Window", "Forward agent", "Remove from network…"}) || desk.more.Disabled {
		t.Fatalf("the desktop's menu is %q", labels)
	}
	if !desk.more.Items()[1].Checked || nas.more.Items()[1].Checked {
		t.Fatal("Forward agent is not ticked where it is on")
	}
	if desk.more.Tooltip != "More for desktop-win" {
		t.Fatalf("the menu is called %q", desk.more.Tooltip)
	}
	for i, want := range []gunim.Intent{app.OpenKakel{Device: "d3"}, app.NetworkForwardAgent{Device: "d3", On: true}, app.NetworkRemove{Device: "d3"}} {
		if got := nas.more.OnPick(i, lastUI); got != want {
			t.Errorf("item %d sent %#v", i, got)
		}
	}
	// While the network is busy, nothing is removed.
	st.Network.Busy = "Adding a hub…"
	publish(st)
	settle()
	if !nas.more.Items()[2].Disabled {
		t.Fatal("Remove from network… is there while the network is busy")
	}
}

// Sharing says of a server that it can't open windows here, not that it
// wasn't let in: it is in the network all the same.
func TestSharingSaysWhatAServerMayDo(t *testing.T) {
	if got := kakelMay(app.NetDevice{Role: "server"}); got != "a server: it can't open windows here" {
		t.Errorf("a server: %q", got)
	}
	if got := kakelMay(app.NetDevice{Role: "admin", LetIn: true}); !strings.HasSuffix(got, ", by your network") {
		t.Errorf("a laptop: %q", got)
	}
}
