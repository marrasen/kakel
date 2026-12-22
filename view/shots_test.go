package view

import (
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/input"
	"github.com/marrasen/kakel/internal/sessiontest"
	"github.com/marrasen/kakel/keys"
	"github.com/marrasen/kakel/logs"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/meter"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/secrets"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
	"github.com/marrasen/kakel/themes"
	"github.com/marrasen/kakel/ui"
	"github.com/marrasen/kakel/vt"
)

// Screenshots of the Machines cards and a machine's pane, for looking
// at the pixels, which no test can check: run with KAKEL_SHOTS set to a
// folder, and DISPLAY to a private X server, as
//
//	DISPLAY=:57 KAKEL_SHOTS=/tmp/shots go test ./view -run TestShots

// shotsState is a window holding machines in each state: connected,
// connecting, lost, not connected, one with a long name, one through
// another, with terminals and tunnels open.
func shotsState() app.State {
	st := withServers(app.State{Focus: "ps"})
	st.Saved = []remote.Host{
		{ID: "s1", Name: "web", Address: "web.example.com", User: "deploy"},
		{ID: "s2", Name: "db-primary", Address: "10.0.0.12", User: "postgres", Port: 2222},
		{ID: "s3", Name: "build server in the basement", Address: "buildbox-01.internal.corp.example.net", User: "jenkins-runner"},
		{ID: "s4", Name: "nas", Address: "nas.local", User: "admin"},
		{ID: "s5", Name: "pi", Address: "raspberrypi", User: "pi", Via: "s1"},
	}
	now := time.Now()
	st.Machines = []machines.Info{
		{ID: "s1", Name: "web", Since: now.Add(-95 * time.Minute), RTT: 23 * time.Millisecond},
		{ID: "s2", Name: "db-primary", Since: now.Add(-3 * time.Minute), RTT: 140 * time.Millisecond},
		{ID: "s3", Name: "build server in the basement"},
		{ID: "s4", Name: "nas"},
		{ID: "s5", Name: "pi"},
	}
	st.Connected = []machines.ID{"s1", "s2"}
	st.Dialing = []machines.ID{"s3"}
	st.Dropped = []machines.ID{"s4"}
	st.Panes = append(st.Panes,
		app.Pane{ID: "t1", Title: "deploy@web: ~/app", Machine: "s1"},
		app.Pane{ID: "t2", Title: "htop", Machine: "s1"},
		app.Pane{ID: "t3", Title: "psql", Machine: "s2"},
		app.Pane{ID: "t4", Title: "~/src/kakel"},
	)
	m := meter.New()
	m.Moved(30000, 4000, now)
	st.Tunnels = []app.Tunnel{
		{ID: "u1", Machine: "s1", Label: ":8080 → localhost:80", Note: "2 streams", Live: true, Meter: m},
		{ID: "u2", Machine: "s2", Label: "SOCKS :1080", Note: "idle", Live: true, Meter: meter.New()},
	}
	st.Tunnels[0].As = settings.SavedTunnel{Host: "web", HostID: "s1", Kind: "local", Listen: ":8080", Target: "localhost:80", Name: "Web front end"}
	st.Tunnels[1].As = settings.SavedTunnel{Host: "db-primary", HostID: "s2", Kind: "socks", Listen: ":1080"}
	st.SavedTunnels = []settings.SavedTunnel{
		{Host: "web", HostID: "s1", Kind: "local", Listen: ":8080", Target: "localhost:80", Name: "Web front end"},
		{Host: "web", HostID: "s1", Kind: "local", Listen: ":5432", Target: "db.internal:5432"},
		{Host: "web", HostID: "s1", Kind: "socks", Listen: ":1080"},
	}
	l := logs.New(0, nil)
	for _, line := range []string{
		"09:12:03  connecting to web",
		"09:12:03  trying the key ~/.ssh/id_ed25519",
		"09:12:04  \x1b[32mconnected in 410ms\x1b[0m",
		"10:41:57  \x1b[31mping unanswered for 15 s\x1b[0m",
		"10:42:02  answering again, 31 ms",
	} {
		_, _ = l.Write([]byte(line + "\n"))
	}
	st.Accounts = []machines.ID{"s1"}
	st.Logs = map[machines.ID]*logs.Lines{"s1": l}
	st.LogEnds = map[machines.ID]int64{"s1": l.End()}
	st = withDefaults(st)
	// What opens by default, as the user named and picked it.
	st.Defaults[""] = app.MachineDefaults{Shell: "PowerShell", Files: "Home", FilesKey: app.FilesFound + app.FoundHome,
		Shells: []app.ShellEntry{{Action: "terminal", Name: "PowerShell", Default: true}}}
	st.Defaults["s1"] = app.MachineDefaults{Shell: "tmux", Files: "www", FilesKey: app.FilesFavourite + "/srv/www",
		Shells: []app.ShellEntry{{Action: "login", Name: "Login Shell"}, {Action: "shell:profile:tmux", Name: "tmux", Default: true}}}
	st.Favourites = []app.Favourite{{Machine: "s1", Path: "/srv/www"}, {Path: "/home/me/Documents", Color: "blue", Icon: "file-text"},
		{Machine: "s1", Path: "/var/log", Name: "Logs", Color: "orange", Icon: "archive"}}
	st.Locations = []app.Favourite{{Path: "/home/me/src", Name: "Source", Color: "green", Icon: "code"},
		{Machine: "s1", Path: "/etc/nginx", Name: "nginx", Color: "teal", Icon: "server"}}
	return st
}

func TestShots(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	for _, width := range []float32{1400, 1000, 760, 400} {
		win, _, publish := windowStageOf(t, geom.Sz(width, 900))
		publish(shotsState())
		settle()
		w := strconv.Itoa(int(width))
		shot("cards-" + w)
		if width != 1000 {
			continue
		}
		// The pointer on each card's chip: what a click would do.
		for _, m := range []machines.ID{"s1", "s3", "s4", "s5"} {
			box, ok := lastUI.Bounds(win.cards.cards[m].head.conn.sw)
			if !ok {
				t.Fatalf("no chip on %s", m)
			}
			lastWindow.Input(gi.PointerMove{Pos: box.Center()})
			settle()
			shot("chip-" + string(m))
		}
		// Disconnect asks, with web's terminals and pi through it.
		lastWindow.Input(gi.PointerMove{Pos: geom.Pt(5, 5)})
		box, _ := lastUI.Bounds(win.cards.cards["s1"].head.conn.sw)
		lastWindow.Input(gi.PointerDown{Pos: box.Center(), Button: gi.ButtonPrimary})
		lastWindow.Input(gi.PointerUp{Pos: box.Center(), Button: gi.ButtonPrimary})
		settle()
		shot("disconnect-ask")
	}
	for _, c := range []struct {
		m        machines.ID
		row, out string
	}{
		{"s1", "", "pane-s1"},
		{"", "", "pane-local"},
		{"s3", "", "pane-s3"},
		{"s1", app.MachineRowLog, "pane-s1-log"},
		{"s1", app.MachineRowAddTunnel, "pane-s1-addtunnel"},
		{"s1", tunnelKey("local", ":8080", "localhost:80"), "pane-s1-tunnel"},
		{"s1", app.MachineRowAddSOCKS, "pane-s1-addsocks"},
		{"s1", app.MachineRowLog, "pane-s1-log-narrow"},
		{"", mpFolder + app.FilesLocation + "/home/me/src", "pane-local-location"},
		{"s1", mpFolder + app.FilesFavourite + "/var/log", "pane-s1-favourite"},
		{"s1", mpAddLoc, "pane-s1-addlocation"},
	} {
		size := geom.Sz(1300, 860)
		if strings.HasSuffix(c.out, "-narrow") {
			size = geom.Sz(700, 420)
		}
		win, _, publish := windowStageOf(t, size)
		st := shotsState()
		st.Panes = append(st.Panes, app.Pane{ID: "mp", Title: "machine", Kind: app.KindMachine, Machine: c.m, Row: c.row, RowAt: 1})
		st.Layout, st.Focus = boxLayout(&app.Box{Pane: "mp"}), "mp"
		publish(st)
		settle()
		shot(c.out)
		if c.out != "pane-s1" {
			continue
		}
		// Picking a row further down: the selection glides down, and
		// the page comes up from below as the one before fades.
		mp := win.machinePanes["mp"]
		mp.pick(tunnelKey("local", ":8080", "localhost:80"), lastUI)
		for i := 1; i <= 4; i++ {
			frames(3)
			shot("motion-" + strconv.Itoa(i))
		}
	}
}

// TestShotsMachineRowChanges writes frames of a machine pane's rows
// changing in place: a tunnel stopping, its icon fading from green to
// red, as the log's problems are seen and its badge shrinks out; then the
// tunnel closed, its graph shrinking out and its row fading to faint.
func TestShotsMachineRowChanges(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	win, _, publish := windowStageOf(t, geom.Sz(1300, 860))
	st := shotsState()
	st.Panes = append(st.Panes, app.Pane{ID: "mp", Title: "machine", Kind: app.KindMachine, Machine: "s1", RowAt: 1})
	st.Layout, st.Focus = boxLayout(&app.Box{Pane: "mp"}), "mp"
	publish(st)
	settle()
	shot("rows-0")
	st.Tunnels = slices.Clone(st.Tunnels)
	st.Tunnels[0].Live = false
	if win.logSeen == nil {
		win.logSeen = map[machines.ID]int64{}
	}
	win.logSeen["s1"] = st.LogEnds["s1"]
	publish(st)
	for i := 1; i <= 4; i++ {
		frames(3)
		shot("rows-stop-" + strconv.Itoa(i))
	}
	settle()
	shot("rows-stopped")
	st.Tunnels = st.Tunnels[1:]
	publish(st)
	for i := 1; i <= 4; i++ {
		frames(3)
		shot("rows-close-" + strconv.Itoa(i))
	}
	settle()
	shot("rows-closed")
}

// TestShotsNameComesLater writes frames of the row of a kakel connected to
// this one, taking the name that came a moment after it.
func TestShotsNameComesLater(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	_, _, publish := windowStageOf(t, geom.Sz(760, 500))
	st := withServers(app.State{Focus: "ps"})
	st.Serving = app.Serving{On: true, Clients: []app.ServedClient{{ID: "r1", Name: "Kakel 5a3ff085", From: "your network"}}}
	publish(st)
	settle()
	shot("name-0")
	st.Serving.Clients = []app.ServedClient{{ID: "r1", Name: "robin-desktop", From: "your network"}}
	publish(st)
	for i := 1; i <= 4; i++ {
		frames(3)
		shot("name-" + strconv.Itoa(i))
	}
	settle()
	shot("name-5")
}

// TestShotsHubAway writes frames of the cards of your kakels as the hub goes
// out of reach and comes back, in a wide window and a narrow one, with one
// kakel still reached over the LAN, and the same for a network with a relay
// and one with both.
func TestShotsHubAway(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	was := localWho
	localWho = func() string { return "robin@robin-laptop" }
	t.Cleanup(func() { localWho = was })
	for _, size := range []struct {
		name string
		w    float32
	}{{"wide", 1100}, {"narrow", 420}} {
		shot := func(name string) {
			gunimtest.WritePNG(t, filepath.Join(dir, "away-"+size.name+"-"+name+".png"), gunimtest.Pixels(t, lastWindow))
		}
		_, _, publish := windowStageOf(t, geom.Sz(size.w, 860))
		now := time.Now()
		st := kakelsState(now)
		st.Network.Devices[1].Name, st.Network.Devices[2].Name = "robin-desktop", "robin-nas"
		st.Network.Devices = append(st.Network.Devices, app.NetDevice{ID: "d5", Name: "robin-attic", Role: "server",
			Machine: machines.NetID("d5"), Online: true, Path: "direct", Via: "192.168.1.5:24873", RTT: time.Millisecond})
		st.Windows = []app.RemoteWindow{{Name: machines.NetID("d5")}}
		st.Network.Shown = []app.NetShown{{Kakel: "d2", KakelName: "robin-desktop", ID: machines.ShownID("d2", "r1"), Name: "printer", Address: "192.168.1.9"}}
		st.Network.Sync, st.Network.SyncTone = "Synced", "synced"
		on := slices.Clone(st.Network.Devices)
		publish(st)
		settle()
		shot("0-reached")
		off := slices.Clone(on)
		off[1].Online, off[1].Seen = false, now
		st.Network.Devices, st.Network.Away = off, "the hub"
		st.Network.Sync, st.Network.SyncTone = "The hub can't be reached: working from this kakel's copy", "away"
		publish(st)
		for i := 1; i <= 4; i++ {
			frames(3)
			shot("1-going-" + strconv.Itoa(i))
		}
		settle()
		shot("2-hub")
		st.Network.Away, st.Network.Sync = "the hubs", "The hubs can't be reached: working from this kakel's copy"
		publish(st)
		settle()
		shot("3-hubs")
		st.Network.Devices, st.Network.Away, st.Network.Sync, st.Network.SyncTone = on, "", "Synced", "synced"
		publish(st)
		for i := 1; i <= 3; i++ {
			frames(3)
			shot("5-back-" + strconv.Itoa(i))
		}
		settle()
		shot("6-back")
	}
}

// TestShotsTabSwitch writes frames of a switch from the Machines pane to
// a machine's, to see the one go and the other come.
func TestShotsTabSwitch(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	_, _, publish := windowStageOf(t, geom.Sz(1000, 700))
	st := shotsState()
	publish(st)
	settle()
	next := st
	next.Panes = append(slices.Clone(st.Panes), app.Pane{ID: "mp", Title: "web", Kind: app.KindMachine, Machine: "s1"})
	next.Layout, next.Focus = boxLayout(&app.Box{Pane: "mp"}), "mp"
	publish(next)
	for i := 1; i <= 4; i++ {
		frames(2)
		gunimtest.WritePNG(t, filepath.Join(dir, "switch-"+strconv.Itoa(i)+".png"), gunimtest.Pixels(t, lastWindow))
	}
}

// TestShotsTunnelTraffic writes an open tunnel's page as bytes go
// through it, to see its graph.
func TestShotsTunnelTraffic(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	win, _, publish := windowStageOf(t, geom.Sz(1300, 860))
	st := shotsState()
	m := st.Tunnels[0].Meter
	st.SavedTunnels[0].Auto = true
	account := logs.New(0, nil)
	for _, line := range []string{"opened :8080 → localhost:80 over web", "watching what goes through it",
		"→ 78 bytes", "GET / HTTP/1.1", "Host: localhost:8080", "User-Agent: curl/8.5.0", "Accept: */*", "",
		"← 120 bytes", "HTTP/1.1 200 OK", "Content-Type: text/html", "Content-Length: 44", "", "<html><body>Hello from web</body></html>"} {
		_, _ = account.Write([]byte(line + "\n"))
	}
	st.Tunnels[0].Account, st.Tunnels[0].Watching = account, true
	st.Panes = append(st.Panes, app.Pane{ID: "mp", Title: "machine", Kind: app.KindMachine, Machine: "s1",
		Row: tunnelKey("local", ":8080", "localhost:80"), RowAt: 1})
	st.Layout, st.Focus = boxLayout(&app.Box{Pane: "mp"}), "mp"
	publish(st)
	// Five seconds of traffic, rising and falling, as frames go by.
	for i := range 300 {
		m.Moved(2000+int(math.Abs(math.Sin(float64(i)/20))*40000), 800, time.Now())
		lastWindow.Frame(time.Second / 60)
		time.Sleep(time.Second / 60)
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	shot("pane-s1-tunnel-traffic")
	// A drag over the log's lines selects them, a frame at a time.
	box, ok := lastUI.Bounds(win.machinePanes["mp"].tunnelLog)
	if !ok {
		t.Fatal("no log on the tunnel's page")
	}
	from, to := box.Min.Add(geom.Pt(60, 40)), box.Min.Add(geom.Pt(220, 150))
	lastWindow.Input(gi.PointerDown{Pos: from, Button: gi.ButtonPrimary, Clicks: 1})
	for i := 1; i <= 4; i++ {
		lastWindow.Input(gi.PointerMove{Pos: from.Add(to.Sub(from).Mul(float32(i) / 4))})
		frames(1)
		shot("pane-s1-tunnel-select-" + strconv.Itoa(i))
	}
	lastWindow.Input(gi.PointerUp{Pos: to, Button: gi.ButtonPrimary})
}

// TestShotsShortcuts writes the shortcut editor at rest, listening,
// asking before it takes a key, and part way through a key flying from
// one row to another.
func TestShotsShortcuts(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "shortcuts-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	win, _, publish := windowStageOf(t, geom.Sz(1100, 760))
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1", SettingsTab: app.SettingsTabShortcuts, SettingsAsked: 1}
	publish(st)
	settle()
	shot("rest")
	// The tab sliding in, from the one before it.
	win.settings.tabs.SetSelected(0, lastUI)
	settle()
	win.settings.tabs.SetSelected(3, lastUI)
	lastWindow.Frame(time.Second / 60)
	lastWindow.Frame(time.Second / 30)
	shot("tab-sliding")
	settle()
	p := win.shortcuts
	p.side.OnActivate(p.groupItems()[2].key, lastUI)
	settle()
	shot("group")
	p.side.OnActivate(groupAll, lastUI)
	settle()
	row := func(id string) *shortcutRow {
		for _, l := range p.lines {
			if l.id == id {
				n, ok := p.list.Row(l.key)
				if !ok {
					t.Fatalf("%s isn't built", id)
				}
				return n.(*shortcutRow)
			}
		}
		t.Fatalf("no line for %s", id)
		return nil
	}
	first := row("conn.terminal")
	lastUI.FocusFirst(first.add)
	settle()
	lastWindow.Input(gi.KeyPress{Key: gi.KeyDown})
	frames(3)
	shot("selection-gliding")
	settle()
	shot("selected")
	second, ok := p.list.Row(p.under.selected)
	if !ok {
		t.Fatal("nothing is lit")
	}
	r := second.(*shortcutRow)
	lastWindow.Input(gi.KeyPress{Key: gi.KeyEnter})
	frames(3)
	shot("listen-opening")
	settle()
	shot("listening")
	lastWindow.Input(gi.KeyPress{Key: gi.KeyLeftControl, Mods: gi.ModControl})
	lastWindow.Input(gi.KeyPress{Key: gi.KeyLeftShift, Mods: gi.ModControl | gi.ModShift})
	settle()
	shot("holding")
	lastWindow.Input(gi.KeyRelease{Key: gi.KeyLeftShift})
	lastWindow.Input(gi.KeyRelease{Key: gi.KeyLeftControl})
	lastWindow.Input(gi.KeyPress{Key: gi.KeyQ, Typed: true})
	settle()
	shot("refused")
	lastWindow.Input(gi.KeyRelease{Key: gi.KeyQ})
	lastWindow.Input(gi.KeyPress{Key: gi.KeyT, Mods: gi.ModControl | gi.ModShift})
	settle()
	shot("asking")
	lastWindow.Input(gi.PointerMove{Pos: geom.Pt(300, 420)})
	settle()
	shot("hover")
	// Replace: as the program would, the file changes and comes back.
	v := first.chips[ui.Chord{Key: input.KeyT, Mods: input.ModCtrl | input.ModShift}]
	if v == nil {
		t.Fatal("no chip to take")
	}
	chord := ui.Chord{Key: input.KeyT, Mods: input.ModCtrl | input.ModShift}
	r.act.OnClick(lastUI)
	st.Shortcuts = []keys.Change{{Chord: chord, Command: r.line.id, Written: chord.String()}}
	st.ShortcutsRead++
	publish(st)
	shot("flying-1")
	frames(4)
	shot("flying-2")
	frames(4)
	shot("flying-3")
	settle()
	shot("replaced")
	_, _, publish = windowStageOf(t, geom.Sz(640, 500))
	publish(st)
	settle()
	shot("narrow")
}

// TestShotsProfileEnded writes a profile's page, and frames of its When it ends menu opening.
func TestShotsProfileEnded(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	win, _, publish := windowStageOf(t, geom.Sz(1300, 860))
	st := shotsState()
	st.Profiles = []settings.Profile{{ID: "profile:fish", Name: "Fish", Command: []string{"/usr/bin/fish", "-l"}, Ended: settings.EndAskFailed}}
	st.Panes = append(st.Panes, app.Pane{ID: "mp", Title: "machine", Kind: app.KindMachine, Machine: "", Row: mpProfile + "profile:fish", RowAt: 1})
	st.Layout, st.Focus = boxLayout(&app.Box{Pane: "mp"}), "mp"
	publish(st)
	settle()
	shot("profile-ended")
	mp := win.machinePanes["mp"]
	var menu *widget.Dropdown
	walkNodes(mp.side.Page(), func(n gunim.Node) {
		if d, ok := n.(*widget.Dropdown); ok && d.Label == "When it ends" {
			menu = d
		}
	})
	if menu == nil {
		t.Fatal("no When it ends menu on the profile's page")
	}
	box, ok := lastUI.Bounds(menu)
	if !ok {
		t.Fatal("the When it ends menu is not on screen")
	}
	lastWindow.Input(gi.PointerDown{Pos: box.Center(), Button: gi.ButtonPrimary})
	lastWindow.Input(gi.PointerUp{Pos: box.Center(), Button: gi.ButtonPrimary})
	for i := 1; i <= 3; i++ {
		frames(3)
		shot("profile-ended-open-" + strconv.Itoa(i))
	}
	settle()
	shot("profile-ended-open")
}

func TestShotsWordStops(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "wordstops-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	win, _, publish := windowStageOf(t, geom.Sz(1100, 1300))
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1", SettingsTab: "General", SettingsAsked: 1, WordStops: widget.WordStops.Default()}
	publish(st)
	settle()
	shot("rest")
	f := win.settings.wordStops.field
	lastUI.Focus(f)
	f.SetText("/home/me/my_file.txt", lastUI)
	settle()
	lastWindow.Input(gi.KeyPress{Key: gi.KeyEnd})
	settle()
	lastWindow.Input(gi.KeyPress{Key: gi.KeyLeft, Mods: gi.ModControl})
	frames(2)
	shot("caret-gliding")
	settle()
	shot("caret-stopped")
	st.WordStops = "/"
	publish(st)
	settle()
	shot("saved")
}

// sharingShotState is a Sharing pane's state to take pictures of:
// remote access on, a share with Anna in it, and one off.
func sharingShotState(on app.Serving) app.State {
	port := 4711
	ev := app.ShareState{Share: settings.Share{ID: settings.EverythingID, Name: settings.EverythingName, On: on.On,
		Where: settings.ShareWhere{OnPort: true, OnRelay: true, Relay: "r1"}, Who: settings.ShareWho{AllPeople: true}, What: settings.ShareWhat{Everything: true}},
		Live: on.On, Addr: on.Addr, Code: on.Code, RelayHost: on.RelayHost, Reached: on.Reached}
	if on.On {
		ev.In = []app.Guest{{ID: "c1", Name: "marcus@laptop", From: "10.0.0.7", Since: time.Now().Add(-12 * time.Minute)}}
	}
	pair := app.ShareState{Share: settings.Share{ID: "s1", Name: "Pair work", On: true,
		Where: settings.ShareWhere{OnRelay: true, Relay: "r1"},
		Who:   settings.ShareWho{People: []string{"SHA256:anna"}, Links: true, Code: true, Ask: true},
		What:  settings.ShareWhat{Items: []settings.ShareItem{{Kind: settings.ItemWindow, ID: "1", Grows: true}}},
		May:   settings.ShareMay{Type: true}},
		Live: true, Code: "QW7P-3XKD", RelayHost: "relay.example.com", Reached: true,
		In: []app.Guest{{ID: "g1", Name: "Anna Berg", From: "relay", Via: serve.ViaPerson, Since: time.Now().Add(-3 * time.Minute)}}}
	demo := app.ShareState{Share: settings.Share{ID: "s2", Name: "Demo for Kim",
		Where: settings.ShareWhere{OnPort: true, Port: &port, Reach: settings.ReachHere},
		Who:   settings.ShareWho{Links: true}, May: settings.ShareMay{Files: settings.FilesLook}}}
	return app.State{Serving: on,
		Sharing: app.Sharing{Shares: []app.ShareState{ev, pair, demo},
			People: []app.Person{
				{Name: "marcus@laptop", Fingerprint: "SHA256:0Yx3c8V1Qm5pW2aT7rK9", Type: "ssh-ed25519", Remote: true, Shares: []string{settings.EverythingID}},
				{Name: "Anna Berg", Fingerprint: "SHA256:anna", Type: "ssh-ed25519", Shares: []string{"s1"}}},
			Windows: []app.PickWindow{{N: 1, Title: "kakel", Panes: []app.PickPane{{ID: "p1", Title: "bash", Kind: app.KindTerminal}, {ID: "p2", Title: "Files", Kind: app.KindFileManager}}}}}}
}

// TestShotsSharing writes the Sharing pane: the overview, remote access
// off and on, a share's page, the people, Relays and Tunnels with ssh,
// wide and narrow; and, moving, a page sliding in, the relay list
// opening, Add a relay… folding open and a guest's row growing in. Then
// Connect to Another kakel, and the cards that name another kakel.
// The pictures' guests come in by the ways serve names: a person in a
// share by their key, not "remote access" from a value serve never sends.
func TestSharingShotGuestsComeByServesWays(t *testing.T) {
	for _, sh := range sharingShotState(app.Serving{On: true}).Sharing.Shares {
		for _, g := range sh.In {
			switch g.Via {
			case "", serve.ViaPerson, serve.ViaLink, serve.ViaCode:
			default:
				t.Errorf("%s in %s came by %q, which serve never says", g.Name, sh.Name, g.Via)
			}
			if sh.ID != settings.EverythingID && viaSaid(g.Via) == viaSaid("") {
				t.Errorf("%s in %s reads as come in by a key let into %s", g.Name, sh.Name, settings.EverythingShare)
			}
		}
	}
}

// TestShotsShareNames writes a share whose name is made up, on its
// page, as the name follows what it gives: the title, the list's row,
// the empty Name field's faint name and the chip of the share on each
// fade to the new name.
func TestShotsShareNames(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "share-names-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	win, _, publish := windowStageOf(t, geom.Sz(1100, 800))
	st := sharingShotState(app.Serving{})
	made := app.ShareState{Share: settings.Share{ID: "s3", Name: "Share 3",
		Where: settings.ShareWhere{OnRelay: true, Relay: "r1"}, Who: settings.ShareWho{Links: true, Ask: true}},
		NameMade: true, MadeName: "Share 3", Live: true}
	// The one share on, so its chip says its name.
	for i := range st.Sharing.Shares {
		st.Sharing.Shares[i].Live = false
	}
	st.Sharing.Shares = append(st.Sharing.Shares, made)
	with := func(st app.State) app.State {
		st.Panes = []app.Pane{{ID: "sp", Kind: app.KindSharing, Title: "Sharing", Row: app.SharingRowShare + "s3", RowAt: 1}}
		st.Layout, st.Focus = boxLayout(&app.Box{Pane: "sp"}), "sp"
		return st
	}
	publish(with(st))
	settle()
	if win.sharePane == nil {
		t.Fatal("no Sharing pane")
	}
	win.sharePane.pick(app.SharingRowShare+"s3", lastUI)
	settle()
	shot("before")
	name := `Window "log"`
	st.Sharing.Shares[3].Name, st.Sharing.Shares[3].MadeName = name, name
	st.Sharing.Shares[3].What.Items = []settings.ShareItem{{Kind: settings.ItemWindow, ID: "1"}}
	publish(with(st))
	for i := 1; i <= 4; i++ {
		frames(2)
		shot("moving-" + strconv.Itoa(i))
	}
	settle()
	shot("after")
}

// TestShotsNewLinkWaits writes a share's page as New Link waits for the
// relay: the bar folding open under the button, moving, and folding shut
// as the link is made and shows.
func TestShotsNewLinkWaits(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "new-link-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	win, _, publish := windowStageOf(t, geom.Sz(1100, 800))
	st := sharingShotState(app.Serving{})
	with := func(st app.State) app.State {
		st.Panes = []app.Pane{{ID: "sp", Kind: app.KindSharing, Title: "Sharing", Row: app.SharingRowShare + "s1", RowAt: 1}}
		st.Layout, st.Focus = boxLayout(&app.Box{Pane: "sp"}), "sp"
		return st
	}
	publish(with(st))
	settle()
	if win.sharePane == nil {
		t.Fatal("no Sharing pane")
	}
	win.sharePane.pick(app.SharingRowShare+"s1", lastUI)
	settle()
	shot("0-before")
	st.Sharing.Shares[1].MakingLink = true
	publish(with(st))
	for i := 1; i <= 6; i++ {
		frames(3)
		shot("1-waiting-" + strconv.Itoa(i))
	}
	st.Sharing.Shares[1].MakingLink = false
	st.Sharing.Shares[1].Link = "https://relay.example.com/s/n5rrt6baz6h5nvyklcfuwuxxay#k=abc"
	st.Sharing.Shares[1].LinkUntil = time.Now().Add(15 * time.Minute)
	publish(with(st))
	for i := 1; i <= 4; i++ {
		frames(3)
		shot("2-made-" + strconv.Itoa(i))
	}
	settle()
	shot("3-after")
}

// movingFrames is how many frames, each a picture, a change is filmed
// for in the Sharing pane's films: every frame of a move, so a GIF made
// of them shows the whole of it.
const movingFrames = 24

// frameName is frame i's number, two digits, so the files sort in order.
func frameName(i int) string {
	if i < 10 {
		return "0" + strconv.Itoa(i)
	}
	return strconv.Itoa(i)
}

func TestShotsSharing(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	off := app.Serving{Port: 2222, Host: "desk", RelayURL: "https://relay.example.com/k/one", RelayID: "r1", Relays: twoRelays, RelayOn: true, AtStart: settings.ServeAsk,
		Keys: []serve.AllowedKey{{Name: "marcus@laptop", Type: "ssh-ed25519", Fingerprint: "SHA256:0Yx3c8V1Qm5pW2aT7rK9"}}, Allowed: []string{"marcus@laptop"}}
	on := off
	on.On, on.Addr, on.Fingerprint = true, "0.0.0.0:2222", "SHA256:q8mB1cYz7WJf0aK3xN5tR2vL9dPhG4sE6uT1oIyXwZc"
	on.Relayed, on.Reached, on.RelayOn, on.RelayHost, on.Code = true, true, true, "relay.example.com", "7KQ2-M9XD"
	on.Clients = []app.ServedClient{{Name: "marcus@laptop", From: "10.0.0.7:51322"}}
	on.Link = "https://relay.example.com/k/one#7KQ2-M9XD"
	for _, size := range []geom.Size{geom.Sz(1400, 1000), geom.Sz(1100, 900), geom.Sz(480, 900)} {
		shot := func(name string) {
			gunimtest.WritePNG(t, filepath.Join(dir, "sharing-"+strconv.Itoa(int(size.W))+"-"+name+".png"), gunimtest.Pixels(t, lastWindow))
		}
		moving := func(name string) {
			for i := 1; i <= movingFrames; i++ {
				frames(1)
				shot(name + "-" + frameName(i))
			}
			settle()
			shot(name)
		}
		win, _, publish := windowStageOf(t, size)
		with := func(st app.State, row string) app.State {
			st.Panes = []app.Pane{{ID: "sp", Kind: app.KindSharing, Title: "Sharing", Row: row, RowAt: 1}}
			st.Layout, st.Focus = boxLayout(&app.Box{Pane: "sp"}), "sp"
			return st
		}
		st := sharingShotState(on)
		publish(with(st, app.SharingRowOverview))
		settle()
		p := win.sharePane
		if p == nil {
			t.Fatal("no Sharing pane")
		}
		shot("overview")
		p.pick(app.SharingRowShare+"s1", lastUI)
		moving("share")
		// The name changed: Save folds in beside it.
		walkNodes(p.page.node, func(n gunim.Node) {
			if f, ok := n.(*widget.TextField); ok && f.Text() == "Pair work" {
				f.SetText("Pair work with Anna", lastUI)
				f.OnChange(f.Text(), lastUI)
			}
		})
		moving("name-save")
		// New Link: the link made folds in under One-time links, with
		// Copy and when it runs out; opened, it folds away.
		st.Sharing.Shares[1].Link = "https://relay.example.com/s/Hq3vX9cTzL2mB7nK/#q8mB1cYz7WJf0aK3xN5tR2vL9dPhG4sE6uT1oIyXwZcAbCdEf"
		st.Sharing.Shares[1].LinkUntil = time.Now().Add(15 * time.Minute)
		publish(with(st, app.SharingRowOverview))
		moving("link-made")
		st.Sharing.Shares[1].Link, st.Sharing.Shares[1].LinkUntil = "", time.Time{}
		publish(with(st, app.SharingRowOverview))
		moving("link-spent")
		// Somebody else comes in: their row grows in under the share.
		st.Sharing.Shares[1].In = append(st.Sharing.Shares[1].In, app.Guest{ID: "g2", Name: "Kim Lind", From: "relay", Via: serve.ViaLink, Waiting: true, Since: time.Now()})
		publish(with(st, app.SharingRowOverview))
		moving("guest-in")
		p.pick(app.SharingRowShare+"s2", lastUI)
		settle()
		shot("share-off")
		// This computer ticked where a folder would be let go: the box
		// stays ticked while kakel asks, naming it; Cancel unticks it.
		st.Sharing.Shares[2].AgentLoses = []string{`the folder "/home/me/Demo"`}
		publish(with(st, app.SharingRowShare+"s2"))
		settle()
		here := boxIn(t, p.page.node, "This computer")
		here.SetChecked(true, lastUI)
		here.OnChange(true, lastUI)
		moving("ask-agent")
		win.dialog.OnDismiss(lastUI)
		win.dialog.Close(lastUI)
		moving("ask-cancel")
		st.Sharing.Shares[2].AgentLoses = nil
		// This computer ticked: the share is an agent's now, and its
		// page turns into the agent's; a port ticked turns it back.
		agentSt := st
		agentSt.Sharing.Shares = slices.Clone(st.Sharing.Shares)
		agentSt.Sharing.Shares[2].Where = settings.ShareWhere{Here: true}
		agentSt.Agents = []app.Share{{ID: "s2", Name: "Demo for Kim"}}
		publish(with(agentSt, app.SharingRowShare+"s2"))
		moving("to-agent")
		publish(with(st, app.SharingRowShare+"s2"))
		moving("from-agent")
		p.pick(app.SharingRowShare+settings.EverythingID, lastUI)
		moving("remote-on")
		// One-time links ticked: the warning and Ask me each time fold
		// in beside New Link.
		st.Sharing.Shares[0].Who.Links, st.Sharing.Shares[0].Who.Ask = true, true
		publish(with(st, app.SharingRowShare+settings.EverythingID))
		moving("remote-links")
		// A link made: it folds in under New Link.
		st.Sharing.Shares[0].Link = "https://relay.example.com/s/Zr8pQ2wLm4Xc9KvT/#q8mB1cYz7WJf0aK3xN5tR2vL9dPhG4sE6uT1oIyXwZc"
		st.Sharing.Shares[0].LinkUntil = time.Now().Add(15 * time.Minute)
		publish(with(st, app.SharingRowShare+settings.EverythingID))
		moving("remote-link-made")
		st.Sharing.Shares[0].Link, st.Sharing.Shares[0].LinkUntil = "", time.Time{}
		st.Sharing.Shares[0].Who.Links, st.Sharing.Shares[0].Who.Ask = false, false
		publish(with(st, app.SharingRowOverview))
		settle()
		p.pick(app.SharingRowPerson+"SHA256:anna", lastUI)
		settle()
		shot("person")
		p.pick(app.SharingRowAddPerson, lastUI)
		settle()
		shot("add-person")
		p.pick(app.SharingRowRelays, lastUI)
		settle()
		shot("relays")
		p.pick(app.SharingRowSSH, lastUI)
		settle()
		shot("ssh")

		// Remote access off: the relay picked from the list, moving.
		st = sharingShotState(off)
		publish(with(st, app.SharingRowOverview))
		p.pick(app.SharingRowShare+settings.EverythingID, lastUI)
		settle()
		shot("remote-off")
		relays := relayListIn(t, p.page.node)
		lastUI.Focus(relays)
		lastWindow.Input(gi.KeyPress{Key: gi.KeySpace})
		lastWindow.Input(gi.KeyRelease{Key: gi.KeySpace})
		moving("relay-list")
		lastWindow.Input(gi.KeyPress{Key: gi.KeyEscape})
		settle()
		relays.SetSelected(len(twoRelays), lastUI)
		relays.OnChange(len(twoRelays), lastUI)
		moving("relay-add")

		win.connectWindowDialog(lastUI)
		settle()
		shot("connect")
		win.dialog.Close(lastUI)
		settle()
		// The cards and rows that name another kakel.
		cards := shotsState()
		cards.Saved = append(cards.Saved, remote.Host{ID: "k1", Name: "office", Address: "office.local", Window: true})
		cards.Serving = on
		publish(cards)
		settle()
		shot("cards")
	}
}

// TestShotsSharingMoves writes frames of the Sharing pane changing under
// a share's page scrolled down: somebody joining, their row growing in
// indented under the share in the list and under In now on the page,
// and leaving; a person let in, their chip growing in; and a page
// switched to, sliding in.
func TestShotsSharingMoves(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "sharing-moves-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i++ {
			frames(1)
			shot(name + "-" + frameName(i))
		}
		settle()
		shot(name)
	}
	win, _, publish := windowStageOf(t, geom.Sz(1100, 900))
	with := func(st app.State) app.State {
		st.Panes = []app.Pane{{ID: "sp", Kind: app.KindSharing, Title: "Sharing", Row: app.SharingRowShare + "s1", RowAt: 1}}
		st.Layout, st.Focus = boxLayout(&app.Box{Pane: "sp"}), "sp"
		return st
	}
	st := sharingShotState(app.Serving{})
	st.Sharing.People = append(st.Sharing.People, app.Person{Name: "Kim Lind", Fingerprint: "SHA256:kim", Type: "ssh-ed25519"})
	publish(with(st))
	settle()
	p := win.sharePane
	if p == nil {
		t.Fatal("no Sharing pane")
	}
	lastWindow.Input(gi.Scroll{Pos: geom.Pt(700, 500), Delta: geom.Pt(0, -600)})
	settle()
	shot("scrolled")
	// Demo for Kim picked, under Pair work, so a guest joins above the
	// row picked, and its fill must keep to it.
	p.pick(app.SharingRowShare+"s2", lastUI)
	settle()
	st.Sharing.Shares[1].In = append(slices.Clone(st.Sharing.Shares[1].In),
		app.Guest{ID: "g2", Name: "Kim Lind", From: "203.0.113.7", Via: serve.ViaLink, Since: time.Now()})
	publish(with(st))
	moving("join")
	st.Sharing.Shares[1].In = st.Sharing.Shares[1].In[:1]
	publish(with(st))
	moving("leave")
	p.pick(app.SharingRowShare+"s1", lastUI)
	settle()
	lastWindow.Input(gi.Scroll{Pos: geom.Pt(700, 500), Delta: geom.Pt(0, 2000)})
	settle()
	st.Sharing.Shares[1].Who.People = []string{"SHA256:anna", "SHA256:kim"}
	publish(with(st))
	moving("add-person")
	// Come back from another tab ticked, then One-time links off and on:
	// its tick folds away with them, and back.
	// Each a new list, as the program publishes one.
	edit := func(f func(*settings.ShareWho)) {
		st.Sharing.Shares = slices.Clone(st.Sharing.Shares)
		f(&st.Sharing.Shares[slices.IndexFunc(st.Sharing.Shares, func(s app.ShareState) bool { return s.ID == "s1" })].Who)
		publish(with(st))
	}
	lastWindow.Input(gi.Scroll{Pos: geom.Pt(700, 500), Delta: geom.Pt(0, -250)})
	settle()
	edit(func(w *settings.ShareWho) { w.Lasting = true })
	moving("come-back")
	edit(func(w *settings.ShareWho) { w.Links = false })
	moving("links-off")
	edit(func(w *settings.ShareWho) { w.Links = true })
	moving("links-on")
	p.pick(app.SharingRowRelays, lastUI)
	moving("switch")

	// A badge and the overview's sentences change words: Demo for Kim
	// goes from Off to on with Kim in.
	p.pick(app.SharingRowOverview, lastUI)
	settle()
	st.Sharing.Shares[2].On, st.Sharing.Shares[2].Live = true, true
	st.Sharing.Shares[2].In = []app.Guest{{ID: "g3", Name: "Kim Lind", From: "203.0.113.7", Via: serve.ViaLink, Since: time.Now()}}
	publish(with(st))
	moving("badge")

	// Narrow and back: the page shown stays over the list, Escape slides
	// it off, a row picked slides its page in, and wide again both
	// glide back beside each other.
	narrowMoves(p.side, geom.Sz(1100, 900), moving, func() {
		// Past the Shares heading, to Everything.
		p.side.List().Handle(gi.KeyPress{Key: gi.KeyDown}, lastUI)
		p.side.List().Handle(gi.KeyPress{Key: gi.KeyDown}, lastUI)
		p.side.List().Handle(gi.KeyPress{Key: gi.KeyEnter}, lastUI)
	})
	// Narrow again with Everything's page shown: each section's lead
	// goes above its choices, which fade out beside it and in under it.
	lastWindow.Offscreen().Resize(geom.Sz(480, 900))
	moving("narrow-page")
}

// narrowMoves films side pages going narrow from size to 480 wide, back
// to the list by Escape, a row picked, and wide again; pick picks a row.
func narrowMoves(side *widget.SidePages, size geom.Size, moving func(string), pick func()) {
	lastWindow.Offscreen().Resize(geom.Sz(480, size.H))
	moving("narrow")
	lastUI.Focus(side.List())
	lastWindow.Input(gi.KeyPress{Key: gi.KeyEscape})
	moving("narrow-back")
	pick()
	moving("narrow-open")
	lastWindow.Offscreen().Resize(size)
	moving("wide")
}

// TestShotsMachineNarrow writes frames of the Machines pane going narrow
// and wide again, as the Sharing pane's are in TestShotsSharingMoves.
func TestShotsMachineNarrow(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "machine-moves-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= 4; i++ {
			frames(2)
			shot(name + "-" + strconv.Itoa(i))
		}
		settle()
		shot(name)
	}
	win, _, publish := windowStageOf(t, geom.Sz(1100, 860))
	st := shotsState()
	st.Panes = append(st.Panes, app.Pane{ID: "mp", Title: "machine", Kind: app.KindMachine, Machine: "s1", RowAt: 1})
	st.Layout, st.Focus = boxLayout(&app.Box{Pane: "mp"}), "mp"
	publish(st)
	settle()
	shot("wide-0")
	mp := win.machinePanes["mp"]
	if mp == nil {
		t.Fatal("no machine pane")
	}
	narrowMoves(mp.side, geom.Sz(1100, 860), moving, func() {
		mp.side.List().Handle(gi.KeyPress{Key: gi.KeyDown}, lastUI)
		mp.side.List().Handle(gi.KeyPress{Key: gi.KeyEnter}, lastUI)
	})
}

// TestShotsWindowShared writes a window shared by Share this window…:
// the share's chip coming, the rings and the guest's name on the tab
// coming, two guests, the guest moving, on a light ground, and with an
// agent too, wide and narrow.
func TestShotsWindowShared(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	for _, size := range []geom.Size{geom.Sz(1100, 760), geom.Sz(480, 760)} {
		shot := func(name string) {
			gunimtest.WritePNG(t, filepath.Join(dir, "windowshared-"+strconv.Itoa(int(size.W))+"-"+name+".png"), gunimtest.Pixels(t, lastWindow))
		}
		win, sh, publish := windowStageOf(t, size)
		quiet := screen.Hooks{Output: func() {}, Title: func(string) {}, Exit: func() {}, Clipboard: func(string) {}}
		for id, text := range map[string]string{"p1": "anna@desk:~/src$ make test\r\nok   app    4.2s\r\nok   view   8.1s\r\nanna@desk:~/src$ ", "p2": "anna@desk:~$ tail -f log\r\n10:04 up\r\n10:05 ready\r\n"} {
			sh.Set(id, screen.Open(sessiontest.NewPrinted([]byte(text)), vt.DefaultPalette(), quiet))
			t.Cleanup(func() { _ = sh.Get(id).T.Close() })
		}
		st := app.State{Panes: []app.Pane{{ID: "p1", Title: "make test"}, {ID: "p2", Title: "log"}}, Focus: "p1", Marks: look.MarksOf(vt.DefaultPalette()),
			Layout:  boxLayout(&app.Box{ID: "s", Share: 0.5, A: &app.Box{Pane: "p1"}, B: &app.Box{Pane: "p2"}}),
			Serving: app.Serving{Relays: testRelays}}
		publish(st)
		settle()
		shot("before")

		// The share on: its chip comes, a guest asking.
		share := liveShare("s1", `Window "make test"`, win.winID, app.Guest{ID: "g1", Name: "Bob", From: "203.0.113.7", Waiting: true})
		st.Sharing.Shares = []app.ShareState{share}
		publish(st)
		for i := 1; i <= 4; i++ {
			frames(3)
			shot("chip-coming-" + strconv.Itoa(i))
		}
		settle()
		shot("chip-asking")

		// In: the rings, the name on the tab and Bob's row in the
		// sidebar.
		share.In[0].Waiting, share.In[0].Windows = false, []int{win.winID}
		st.Sharing.Shares = []app.ShareState{share}
		st.Guests = in("Bob", "p1", "p2")
		publish(st)
		for i := 1; i <= 5; i++ {
			frames(2)
			shot("badge-coming-" + strconv.Itoa(i))
		}
		settle()
		shot("in")
		st.Guests = map[string]app.PaneGuests{"p1": {Sees: true, In: []string{"Bob", "Maria"}}, "p2": {Sees: true}}
		publish(st)
		frames(5)
		shot("two-in-coming")
		settle()
		shot("two-in")
		st.Guests = in("Bob", "p2", "p1")
		publish(st)
		frames(6)
		shot("moved-panes")
		settle()
		shot("moved")

		// Stop Sharing Window while the share gives another window too:
		// asked first, naming it; Cancel puts the question away.
		also := share
		also.What.Items = append(slices.Clone(share.What.Items), settings.ShareItem{Kind: settings.ItemWindow, ID: strconv.Itoa(win.winID + 1)})
		st.Sharing.Shares = []app.ShareState{also}
		st.Sharing.Windows = []app.PickWindow{{N: win.winID + 1, Title: "Window 2: htop"}}
		publish(st)
		settle()
		win.run("share.stop", lastUI)
		for i := 1; i <= 4; i++ {
			frames(3)
			shot("stop-asking-" + strconv.Itoa(i))
		}
		settle()
		shot("stop-asked")
		win.dialog.Close(lastUI)
		for i := 1; i <= 3; i++ {
			frames(3)
			shot("stop-cancel-" + strconv.Itoa(i))
		}
		settle()
		st.Sharing.Shares, st.Sharing.Windows = []app.ShareState{share}, nil
		publish(st)
		settle()

		// On a light ground.
		light, ok := themes.Named(themes.Built(), "Paper")
		if !ok {
			t.Fatal("there is no light theme")
		}
		made, err := look.Of(light)
		if err != nil {
			t.Fatal(err)
		}
		lastWindow.RegisterTheme(made.Theme)
		if err := lastWindow.Client().SetTheme(made.Name); err != nil {
			t.Fatal(err)
		}
		win.onStage.Use(made.Content)
		for _, id := range []string{"p1", "p2"} {
			sh.Get(id).SetPalette(made.Palette)
		}
		publish(st)
		settle()
		shot("light")
		lastWindow.RegisterTheme(theme.Make("plain"))
		if err := lastWindow.Client().SetTheme("plain"); err != nil {
			t.Fatal(err)
		}
		win.onStage.Use(widget.Dark())
		for _, id := range []string{"p1", "p2"} {
			sh.Get(id).SetPalette(vt.DefaultPalette())
		}

		// With an agent in it too, two rings and no text under either.
		st.Agents = []app.Share{{ID: settings.AgentID, On: true, Panes: []app.SharedPane{{Pane: "p1"}, {Pane: "p2"}}}}
		publish(st)
		settle()
		shot("with-agent")
		st.Agents = nil

		// Off: the rings, the name and the chip go.
		st.Guests, st.Sharing.Shares = nil, nil
		publish(st)
		for i := 1; i <= 4; i++ {
			frames(3)
			shot("going-" + strconv.Itoa(i))
		}
		settle()
		shot("off")
	}
}

// TestShotsShareGuestRow writes a share's guest's row in the Machines
// pane, under this computer, growing in as they are let in to this
// window and shrinking out as they leave.
func TestShotsShareGuestRow(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "guestrow-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= 4; i++ {
			frames(2)
			shot(name + "-" + strconv.Itoa(i))
		}
		settle()
		shot(name)
	}
	win, _, publish := windowStageOf(t, geom.Sz(900, 500))
	st := withServers(app.State{Panes: []app.Pane{{ID: "p1", Title: "make test"}, {ID: "p2", Title: "log"}}, Focus: "p1",
		Layout: boxLayout(&app.Box{ID: "s", Share: 0.5, A: &app.Box{Pane: "p1"}, B: &app.Box{Pane: "p2"}})})
	publish(st)
	settle()
	shot("before")
	share := liveShare("s1", `Window "make test"`, win.winID, app.Guest{ID: "g1", Name: "Bob", From: "203.0.113.7", Windows: []int{win.winID}})
	st.Sharing.Shares = []app.ShareState{share}
	publish(st)
	moving("in")
	share.In = append(share.In, app.Guest{ID: "g2", Name: "Maria", From: "198.51.100.4", Windows: []int{win.winID}})
	st.Sharing.Shares = []app.ShareState{share}
	publish(st)
	moving("two")
	share.In = share.In[1:]
	st.Sharing.Shares = []app.ShareState{share}
	publish(st)
	moving("left")
	st.Sharing.Shares = nil
	publish(st)
	moving("off")
}

// TestShotsAsking writes a terminal while an agent asks for something to
// be typed into it: the chip growing in at the end of the cursor's row,
// gliding as the row moves, gliding off text that comes under it, and
// shrinking away as the ask ends.
func TestShotsAsking(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "asking-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	out := "\x1b[1;32mrdp@devbox\x1b[0m:\x1b[1;34m~/infra\x1b[0m$ ssh admin@proxy-host\r\n" +
		"Last login: Fri Nov 28 16:02:11 2026 from 10.0.0.5\r\n" +
		"\x1b[1;32madmin@proxy-host\x1b[0m:\x1b[1;34m~\x1b[0m$ ./npm/reset-admin.sh\r\n" +
		"Nginx Proxy Manager: setting the admin password\r\n" +
		"Password (1 of 2): \r\n" +
		"Password (2 of 2): "
	win, sh, publish := windowStageOf(t, geom.Sz(1240, 360))
	quiet := screen.Hooks{Output: func() {}, Title: func(string) {}, Exit: func() {}, Clipboard: func(string) {}}
	s := screen.Open(sessiontest.NewPrinted([]byte(out)), vt.DefaultPalette(), quiet)
	t.Cleanup(func() { _ = s.T.Close() })
	sh.Set("p1", s)
	st := app.State{Panes: []app.Pane{{ID: "p1", Title: "admin@proxy-host: ~"}}, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1"}
	publish(st)
	for end := time.Now().Add(5 * time.Second); !strings.Contains(s.T.Text(), "2 of 2") && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	win.OutputArrived(lastUI)
	settle()
	shot("before")
	st.Panes[0].Asking = "NPM-lösenordet (2 av 2, proxy-host)"
	publish(st)
	for i := 1; i <= 3; i++ {
		frames(2)
		shot("in-" + strconv.Itoa(i))
	}
	settle()
	shot("shown")
	// The program writes on: the cursor's row moves, and the chip with it.
	s.T.Say("(typing goes to the program, as always)")
	win.OutputArrived(lastUI)
	for i := 1; i <= 3; i++ {
		frames(2)
		shot("glide-" + strconv.Itoa(i))
	}
	settle()
	shot("glided")
	// Text comes at the right end of the cursor's row, as a prompt's
	// right side does: the chip glides to a row where it covers none.
	s.T.Say("\x1b7\x1b[1B\x1b[999C\x1b[37D\x1b[7m proxy-host · 16:04 · 3 jobs running \x1b[0m\x1b8")
	win.OutputArrived(lastUI)
	for i := 1; i <= 3; i++ {
		frames(2)
		shot("off-text-" + strconv.Itoa(i))
	}
	settle()
	shot("off-text")
	st.Panes[0].Asking = ""
	publish(st)
	for i := 1; i <= 3; i++ {
		frames(2)
		shot("out-" + strconv.Itoa(i))
	}
	settle()
	shot("gone")
}

// TestShotsAskingBehind writes frames of an agent asking in a pane in a
// tab behind: the window's rings going out, the tab's badge growing in,
// and the badge going once the ask is over.
func TestShotsAskingBehind(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "behind-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	_, sh, publish := windowStageOf(t, geom.Sz(900, 300))
	quiet := screen.Hooks{Output: func() {}, Title: func(string) {}, Exit: func() {}, Clipboard: func(string) {}}
	for _, id := range []string{"p1", "p2"} {
		s := screen.Open(sessiontest.NewPrinted([]byte("$ ")), vt.DefaultPalette(), quiet)
		t.Cleanup(func() { _ = s.T.Close() })
		sh.Set(id, s)
	}
	st := app.State{
		Panes:  []app.Pane{{ID: "p1", Title: "rdp@devbox: ~"}, {ID: "p2", Title: "admin@proxy-host: ~"}},
		Layout: tabsLayout("p1", "p1", "p2"),
		Focus:  "p1",
		Rings:  app.Alerts{Bell: true},
	}
	publish(st)
	settle()
	shot("before")
	st.Panes[1].Asking = "the sudo password"
	st.Pings.Asks = 1
	publish(st)
	for i := 1; i <= 4; i++ {
		frames(3)
		shot("in-" + strconv.Itoa(i))
	}
	settle()
	shot("shown")
	st.Panes[1].Asking = ""
	publish(st)
	for i := 1; i <= 2; i++ {
		frames(2)
		shot("out-" + strconv.Itoa(i))
	}
	settle()
	shot("gone")
}

// TestShotsReconnecting writes a pane whose connection dropped: the chip saying it reconnects growing in, and
// shrinking away as the pane shows its shell again.
func TestShotsReconnecting(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "reconnecting-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	out := "\x1b[1;32mme@buildbox\x1b[0m:\x1b[1;34m~/src\x1b[0m$ make test\r\n" +
		"ok  \tkakel/app\t41.2s\r\n" +
		"\x1b[1;32mme@buildbox\x1b[0m:\x1b[1;34m~/src\x1b[0m$ "
	win, sh, publish := windowStageOf(t, geom.Sz(1000, 300))
	quiet := screen.Hooks{Output: func() {}, Title: func(string) {}, Exit: func() {}, Clipboard: func(string) {}}
	s := screen.Open(sessiontest.NewPrinted([]byte(out)), vt.DefaultPalette(), quiet)
	t.Cleanup(func() { _ = s.T.Close() })
	sh.Set("p1", s)
	st := app.State{Panes: []app.Pane{{ID: "p1", Title: "bash on buildbox"}}, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1"}
	publish(st)
	for end := time.Now().Add(5 * time.Second); !strings.Contains(s.T.Text(), "41.2s") && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	win.OutputArrived(lastUI)
	settle()
	shot("before")
	st.Panes[0].Reconnecting = true
	publish(st)
	for i := 1; i <= 3; i++ {
		frames(2)
		shot("in-" + strconv.Itoa(i))
	}
	settle()
	shot("shown")
	st.Panes[0].Reconnecting = false
	publish(st)
	for i := 1; i <= 3; i++ {
		frames(2)
		shot("out-" + strconv.Itoa(i))
	}
	settle()
	shot("gone")
}

// TestShotsAgentShare writes Share with Agent's page, wide and narrow,
// and frames of it moving: the page sliding in from the overview, a
// pane ticked, its badge and permissions growing in, and a permission
// changed, its badge saying so, a pane the agent opened, and the panes
// unticked.
func TestShotsAgentShare(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	for _, size := range []geom.Size{geom.Sz(1400, 900), geom.Sz(480, 900)} {
		shot := func(name string) {
			gunimtest.WritePNG(t, filepath.Join(dir, "agent-"+strconv.Itoa(int(size.W))+"-"+name+".png"), gunimtest.Pixels(t, lastWindow))
		}
		moving := func(name string) {
			for i := 1; i <= 4; i++ {
				frames(2)
				shot(name + "-" + strconv.Itoa(i))
			}
			settle()
			shot(name)
		}
		win, _, publish := windowStageOf(t, size)
		with := func(st app.State) app.State {
			st.Panes = []app.Pane{{ID: "sp", Kind: app.KindSharing, Title: "Sharing", Row: app.SharingRowOverview, RowAt: 1}}
			st.Layout, st.Focus = boxLayout(&app.Box{Pane: "sp"}), "sp"
			return st
		}
		st := sharingShotState(app.Serving{})
		st.Agents = []app.Share{{ID: settings.AgentID, Name: settings.AgentName, On: true, Host: "Claude Code", Code: "gt2-7mpxq2rdk4w9zt3e",
			Panes: []app.SharedPane{{Pane: "p1", May: settings.AgentMay{ReadOnly: true}}}}}
		st.AgentOffer = []app.AgentWindow{
			{N: 1, Title: "make test", Panes: []app.AgentOffer{{ID: "p1", Title: "make test"}, {ID: "p2", Title: "vim notes.md"}}},
			{N: 2, Title: "deploy@web: ~/app", Panes: []app.AgentOffer{
				{ID: "p3", Title: "deploy@web: ~/app", Machine: "s1"},
				{ID: "p4", Title: "tail -f /var/log/nginx/access.log on a server with a long name", Machine: "s1"},
				{ID: "p5", Title: "htop", Machine: "k1", Cannot: "You can only watch this pane"}}}}
		agentRow := func(sh app.Share) app.ShareState {
			return app.ShareState{Share: settings.Share{ID: sh.ID, Name: sh.Name, Where: settings.ShareWhere{Here: true}}, Live: sh.On}
		}
		rows := func(st app.State) app.State {
			out := st.Sharing.Shares[:3:3]
			for _, sh := range st.Agents {
				out = append(out, agentRow(sh))
			}
			st.Sharing.Shares = out
			return st
		}
		st = withServers(st)
		st.Saved = append(st.Saved, remote.Host{ID: "s1", Name: "web", Address: "web.example.com"}, remote.Host{ID: "k1", Name: "office", Address: "office.local", Window: true})
		// The panes say the machine they are on by its name.
		st.Machines = append(st.Machines, machines.Info{ID: "s1", Name: "web"}, machines.Info{ID: "k1", Name: "office", Window: true})
		ag := &st.Agents[0]
		// On, with no pane yet.
		panes := ag.Panes
		ag.Panes = nil
		publish(with(rows(st)))
		settle()
		p := win.sharePane
		if p == nil {
			t.Fatal("no Sharing pane")
		}
		shot("overview")
		p.pick(app.SharingRowShare+settings.AgentID, lastUI)
		moving("open")
		// A pane ticked: its badge and its permissions grow in.
		ag.Panes = panes
		publish(with(rows(st)))
		moving("tick")
		ag.Panes = append(ag.Panes, app.SharedPane{Pane: "p3", May: settings.AgentMay{ReadOnly: true}})
		publish(with(rows(st)))
		moving("tick2")
		// A permission changed: the box ticks, the badge says so.
		ag.Panes[1].May = settings.AgentMay{OpenMore: true}
		publish(with(rows(st)))
		moving("permission")
		// The agent opens a pane from the first: its boxes show what
		// that one allows, and cannot be set.
		ag.Panes = append(ag.Panes, app.SharedPane{Pane: "p2", May: ag.Panes[0].May, From: "p1"})
		publish(with(rows(st)))
		moving("opened")
		// Turned off: the code folds away, the panes and their boxes
		// stay, and the row goes faint.
		ag.On = false
		publish(with(rows(st)))
		moving("off")
		// A pane ticked while off: it grows in, and the share stays off.
		ag.Panes = append(ag.Panes, app.SharedPane{Pane: "p4", May: settings.AgentMay{ReadOnly: true}})
		publish(with(rows(st)))
		moving("off-tick")
		// On again: the same code comes back.
		ag.On = true
		publish(with(rows(st)))
		moving("on-again")
		// The network's other kakels: they grow in, one is ticked, which
		// opens under it, and an agent works there.
		ks := []app.ShareKakel{{ID: "d1", Name: "mini"}, {ID: "d2", Name: "nas"}, {ID: "d3", Name: "build server in the basement"}}
		ag.Kakels = ks
		publish(with(rows(st)))
		moving("kakels")
		ks = slices.Clone(ks)
		ks[1].On, ks[1].State = true, app.KakelConnecting
		ag.Kakels = ks
		publish(with(rows(st)))
		moving("kakel-tick")
		ks = slices.Clone(ks)
		ks[1].State, ks[1].Working = app.KakelReady, 1
		ks[2].On, ks[2].State, ks[2].Why = true, app.KakelLost, "kakel there is too old"
		ag.Kakels = ks
		publish(with(rows(st)))
		moving("kakel-works")
		// Share with Agent again: a second agent share grows in under
		// Shares, and its page slides in.
		st.Agents = append(st.Agents, app.Share{ID: "s3", Name: settings.AgentName + " 2", On: true, Host: "Claude Code", Code: "gt2-k4w9zt3e7mpxq2rd",
			Panes: []app.SharedPane{{Pane: "p4", May: settings.AgentMay{ReadOnly: true}}}})
		publish(with(rows(st)))
		moving("second")
		p.pick(app.SharingRowShare+"s3", lastUI)
		moving("second-open")
		// The last panes unticked: the share stays on, with no pane.
		st.Agents[1].Panes = nil
		publish(with(rows(st)))
		moving("untick")
		// Removed: its row shrinks out, and the page goes back to the
		// overview.
		st.Agents = st.Agents[:1]
		publish(with(rows(st)))
		moving("removed")
	}
}

// TestShotsShareFolders writes a share's page with the folders it
// gives, wide and narrow, and, moving, a folder growing in, its choice
// moving to Change, and a folder shrinking out.
func TestShotsShareFolders(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	look := &settings.ShareMay{Files: settings.FilesLook}
	for _, size := range []geom.Size{geom.Sz(1100, 1500), geom.Sz(480, 1900)} {
		shot := func(name string) {
			gunimtest.WritePNG(t, filepath.Join(dir, "folders-"+strconv.Itoa(int(size.W))+"-"+name+".png"), gunimtest.Pixels(t, lastWindow))
		}
		moving := func(name string) {
			for i := 1; i <= movingFrames; i++ {
				frames(1)
				shot(name + "-" + frameName(i))
			}
			settle()
			shot(name)
		}
		_, _, publish := windowStageOf(t, size)
		st := sharingShotState(app.Serving{})
		with := func(st app.State) app.State {
			st.Panes = []app.Pane{{ID: "sp", Kind: app.KindSharing, Title: "Sharing", Row: app.SharingRowShare + "s1", RowAt: 1}}
			st.Layout, st.Focus = boxLayout(&app.Box{Pane: "sp"}), "sp"
			return st
		}
		pair := &st.Sharing.Shares[1]
		pair.What.Items = append(pair.What.Items, settings.ShareItem{Kind: settings.ItemFolder, Path: "/home/marcus/src/kakel", May: look})
		publish(with(st))
		settle()
		shot("one")
		pair.What.Items = append(slices.Clone(pair.What.Items), settings.ShareItem{Kind: settings.ItemFolder, Path: "/home/marcus/Pictures/Holiday 2026", May: look})
		publish(with(st))
		moving("added")
		pair.What.Items = slices.Clone(pair.What.Items)
		pair.What.Items[2].May = &settings.ShareMay{Files: settings.FilesChange}
		publish(with(st))
		moving("change")
		pair.What.Items = slices.Delete(slices.Clone(pair.What.Items), 1, 2)
		publish(with(st))
		moving("removed")
	}
}

// TestShotsSharingPicks writes frames of a share's page after kakel
// restarted: a pane found again, one not open since with Remove, a
// window to save as a layout, and a layout open twice; the line on the
// layout open twice cross-fading to new words; Remove shrinking its row
// out; a row's words cross-fading as its pane closes; the share with
// nothing left saying so, on and then off; the pane coming back; and
// the agent's page with a pane not open since.
func TestShotsSharingPicks(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "sharing-picks-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i++ {
			frames(1)
			shot(name + "-" + frameName(i))
		}
		settle()
		shot(name)
	}
	win, _, publish := windowStageOf(t, geom.Sz(1100, 900))
	with := func(st app.State, row string) app.State {
		st.Panes = []app.Pane{{ID: "sp", Kind: app.KindSharing, Title: "Sharing", Row: row, RowAt: 1}}
		st.Layout, st.Focus = boxLayout(&app.Box{Pane: "sp"}), "sp"
		return st
	}
	st := sharingShotState(app.Serving{})
	st.Layouts = []settings.SavedLayout{{ID: "l1", Name: "Work"}}
	lost := settings.ShareItem{Kind: settings.ItemPane, ID: "p7", Title: "make test", Gone: true}
	waiting := settings.ShareItem{Kind: settings.ItemPane, ID: "p3", Title: "logs", Layout: "l1", Slot: "b", Gone: true}
	pair := &st.Sharing.Shares[1]
	pair.What.Items = []settings.ShareItem{{Kind: settings.ItemPane, ID: "p1", Layout: "l1", Slot: "a"}, lost, waiting}
	pair.Picks = app.PickNotes{Gone: []app.GonePick{{Item: lost}, {Item: waiting, Layout: "Work"}}, Twice: []string{"Work"}, TwiceFirst: true,
		Unkept: []app.PickWindow{{N: 2, Title: "Window 2: htop"}}}
	publish(with(st, app.SharingRowShare+"s1"))
	settle()
	p := win.sharePane
	if p == nil {
		t.Fatal("no Sharing pane")
	}
	lastWindow.Input(gi.Scroll{Pos: geom.Pt(700, 500), Delta: geom.Pt(0, -700)})
	settle()
	shot("restarted")
	// The pane picked in the window opened later: the words cross-fade.
	pair.Picks.TwiceFirst = false
	publish(with(st, ""))
	moving("twice")
	// A second layout open twice: the line names both.
	pair.Picks.Twice = []string{"Work", "Notes"}
	publish(with(st, ""))
	moving("twice-two")
	pair.Picks.Twice = []string{"Work"}
	// The rows' titles change: each fades to its new one.
	renamed := waiting
	renamed.Title = "logs (tail -f)"
	pair.Picks.Gone = []app.GonePick{{Item: lost}, {Item: renamed, Layout: "Work"}}
	pair.Picks.Unkept = []app.PickWindow{{N: 2, Title: "Window 2: vim"}}
	publish(with(st, ""))
	moving("titles")
	// Remove: its row shrinks out.
	pair.What.Items = slices.Delete(slices.Clone(pair.What.Items), 1, 2)
	pair.Picks.Gone = []app.GonePick{{Item: waiting, Layout: "Work"}}
	publish(with(st, ""))
	moving("remove")
	// It closed in this run: its row's words cross-fade.
	pair.Picks.Gone = []app.GonePick{{Item: waiting, Layout: "Work", Closed: true}}
	publish(with(st, ""))
	moving("closed")
	// The window saved as a layout: its offer shrinks out, and so does
	// the line on the layout open twice as the second window closes.
	pair.Picks.Unkept, pair.Picks.Twice = nil, nil
	publish(with(st, ""))
	moving("saved")
	// Nothing left: the line saying so grows in.
	pair.What.Items = []settings.ShareItem{waiting}
	pair.Picks.Empty = true
	publish(with(st, ""))
	moving("empty")
	// Turned off: the line's words cross-fade.
	pair.On = false
	publish(with(st, ""))
	moving("empty-off")
	pair.On = true
	// The layout opens: the pane is found, the lines go, and the page
	// says it came back.
	found := waiting
	found.Gone, found.ID = false, "p12"
	pair.What.Items = []settings.ShareItem{found}
	pair.Picks = app.PickNotes{Back: []string{"logs"}}
	publish(with(st, ""))
	moving("found")

	// The agent's page, with a pane not open since kakel restarted.
	st.Agents = []app.Share{{ID: settings.AgentID, Name: settings.AgentName, On: true, Host: "Claude Code", Code: "gt2-7mpxq2rdk4w9zt3e"}}
	st.AgentOffer = []app.AgentWindow{{N: 1, Title: "kakel", Panes: []app.AgentOffer{{ID: "p1", Title: "bash"}}}}
	st.Sharing.Shares = append(st.Sharing.Shares, app.ShareState{
		Share: settings.Share{ID: settings.AgentID, Name: settings.AgentName, Where: settings.ShareWhere{Here: true}, On: true},
		Live:  true,
		Picks: app.PickNotes{Gone: []app.GonePick{{Item: settings.ShareItem{Kind: settings.ItemPane, ID: "p4", Title: "claude", Layout: "l1", Slot: "c", Gone: true}, Layout: "Work"}}}})
	publish(with(st, app.SharingRowShare+settings.AgentID))
	p.pick(app.SharingRowShare+settings.AgentID, lastUI)
	moving("agent")
}

// TestShotsStopSharingAsk writes Stop Sharing Window's question for a
// share that gives a folder too: the dialog fading and growing in, and
// out again as it closes.
func TestShotsStopSharingAsk(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "stopask-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= 4; i++ {
			frames(2)
			shot(name + "-" + strconv.Itoa(i))
		}
		settle()
		shot(name)
	}
	win, _, publish := windowStageOf(t, geom.Sz(900, 500))
	st := withServers(app.State{Panes: []app.Pane{{ID: "p1", Title: "make test"}}, Focus: "p1",
		Layout: boxLayout(&app.Box{Pane: "p1"})})
	share := liveShare("s1", "Pairing", win.winID)
	share.What.Items = append(share.What.Items, settings.ShareItem{Kind: settings.ItemFolder, Path: "/home/marcus/Reports"})
	st.Sharing.Shares = []app.ShareState{share}
	publish(st)
	settle()
	shot("before")
	win.run("share.stop", lastUI)
	moving("asked")
	if win.dialog == nil {
		t.Fatal("nothing was asked")
	}
	win.dialog.Close(lastUI)
	moving("answered")
}

// TestShotsFolders writes the Machines pane with folders at each width, then frames of Work shutting, of Customer A
// picked on the rail, and of nas growing to full size.
func TestShotsFolders(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string, act func()) {
		act()
		for i := 1; i <= 4; i++ {
			frames(3)
			shot(name + "-" + strconv.Itoa(i))
		}
		settle()
		shot(name + "-done")
	}
	for _, width := range []float32{1400, 1000, 760, 400} {
		_, _, publish := windowStageOf(t, geom.Sz(width, 900))
		publish(folderState())
		settle()
		shot("folders-" + strconv.Itoa(int(width)))
	}
	win, _, publish := windowStageOf(t, geom.Sz(1400, 900))
	st := folderState()
	publish(st)
	settle()
	moving("folders-shut", func() {
		st.MachineFolders.Shut = []string{"w"}
		publish(st)
	})
	st.MachineFolders.Shut = nil
	publish(st)
	settle()
	moving("folders-pick", func() { win.pickRail(railFolder+"a", lastUI) })
	moving("folders-all", func() { win.pickRail(railAll, lastUI) })
	moving("folders-grow", func() {
		st.MachineFolders.Size = nil
		publish(st)
	})
	lastUI.Focus(win.cards.heads["folder:w"])
	win.openFolderMenu(win.cards.heads["folder:w"], lastUI)
	settle()
	shot("folders-menu")
}

// TestShotsFolderDrag writes frames of pi's card dragged onto Home, and of Work dragged into Customer A, which it
// refuses.
func TestShotsFolderDrag(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	win, _, publish := windowStageOf(t, geom.Sz(1400, 900))
	st := folderState()
	publish(st)
	settle()
	at := centre(t, win.cards.cards["s5"].head)
	home := centre(t, win.cards.heads["folder:h"])
	drag(geom.Pt(at.X-40, at.Y), geom.Pt(home.X-300, home.Y))
	for i := 1; i <= 4; i++ {
		frames(3)
		shot("drag-card-" + strconv.Itoa(i))
	}
	lastWindow.Input(gi.PointerUp{Pos: geom.Pt(home.X-300, home.Y), Button: gi.ButtonPrimary})
	st.MachineFolders.In = maps.Clone(st.MachineFolders.In)
	st.MachineFolders.In["s5"] = "h"
	publish(st)
	for i := 1; i <= 4; i++ {
		frames(3)
		shot("drag-card-drop-" + strconv.Itoa(i))
	}
	settle()
	shot("drag-card-done")
	work, a := centre(t, win.cards.heads["folder:w"]), centre(t, win.cards.heads["folder:a"])
	drag(geom.Pt(work.X-400, work.Y), geom.Pt(a.X-300, a.Y+60))
	frames(20)
	shot("drag-folder-refused")
	lastWindow.Input(gi.PointerUp{Pos: geom.Pt(a.X-300, a.Y+60), Button: gi.ButtonPrimary})
	settle()
}

// TestShotsSecretsKeptHere writes the secrets pane with an item kept on this
// computer only, and frames of the line saying their file doesn't read
// folding in under the header, and away again.
func TestShotsSecretsKeptHere(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	_, _, publish := windowStageOf(t, geom.Sz(1100, 600))
	st := shotsState()
	st.Panes = append(st.Panes, app.Pane{ID: "sp", Title: "Secrets", Kind: app.KindSecrets})
	st.Layout, st.Focus = boxLayout(&app.Box{Pane: "sp"}), "sp"
	st.Secrets = app.Secrets{Exists: true, Open: true,
		Items: []app.SecretItem{{ID: "1", Name: "GitHub", User: "robin", Kind: secrets.Password, Here: true},
			{ID: "2", Name: "Mail", User: "robin@example.com", Kind: secrets.Password},
			{ID: "3", Name: "Door code", Kind: secrets.Note, Here: true}}}
	publish(st)
	settle()
	shot("secrets-here")
	st.Secrets.HereTrouble = "Can't read the secrets kept on this computer only: see the Window Log"
	publish(st)
	for i := 1; i <= 4; i++ {
		frames(3)
		shot("secrets-trouble-" + strconv.Itoa(i))
	}
	settle()
	shot("secrets-trouble")
	// The words change, and the OK folds in beside them.
	st.Secrets.HereTrouble, st.Secrets.HereDismiss = "2 secrets kept on this computer only are missing: their file, secrets-here.json, was not found", true
	publish(st)
	for i := 1; i <= 4; i++ {
		frames(3)
		shot("secrets-missing-" + strconv.Itoa(i))
	}
	settle()
	shot("secrets-missing")
	st.Secrets.HereTrouble, st.Secrets.HereDismiss = "", false
	publish(st)
	for i := 1; i <= 3; i++ {
		frames(3)
		shot("secrets-trouble-goes-" + strconv.Itoa(i))
	}
	settle()
	// GitHub is let sync, in place: its row shrinks out as the new one
	// grows in.
	st.Secrets.Items[0].Here = false
	publish(st)
	for i := 1; i <= 5; i++ {
		frames(2)
		shot("secrets-where-" + strconv.Itoa(i))
	}
	settle()
	shot("secrets-where")
}
