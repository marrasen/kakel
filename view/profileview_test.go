package view

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/access"
	"github.com/marrasen/gunim/filemanager"
	"github.com/marrasen/gunim/icon"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/logs"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/meter"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// machinePaneOf opens the pane of machine m, or a draft one, in a
// window with st, and is it.
func machinePaneOf(t *testing.T, st app.State, m machines.ID, draft bool) (*Window, *machinePane, func(app.State)) {
	t.Helper()
	win, _, publish := windowStage(t)
	st.Panes = append(st.Panes, app.Pane{ID: "mp", Title: "machine", Kind: app.KindMachine, Machine: m, Draft: draft})
	st.Layout, st.Focus = boxLayout(&app.Box{Pane: "mp"}), "mp"
	publish(st)
	mp := win.machinePanes["mp"]
	if mp == nil {
		t.Fatal("no machine pane")
	}
	again := func(next app.State) {
		next.Panes, next.Layout, next.Focus = st.Panes, st.Layout, st.Focus
		publish(next)
	}
	for len(lastWindow.Client().Intents()) > 0 {
		<-lastWindow.Client().Intents()
	}
	return win, mp, again
}

// titlesOf are the titles of the machine pane's rows.
func titlesOf(mp *machinePane) []string {
	var out []string
	for _, it := range mp.items {
		out = append(out, it.title)
	}
	return out
}

// rowOf is the machine pane's sidebar row with key k, as the sidebar
// shows it.
func rowOf(t *testing.T, mp *machinePane, k string) widget.SideItem {
	t.Helper()
	it, ok := mp.side.Item(widget.Key(k))
	if !ok {
		t.Fatalf("no row %q among %q", k, titlesOf(mp))
	}
	return it
}

// buttonOf is the place of the button with icon ic on row k, or -1.
func buttonOf(t *testing.T, mp *machinePane, k string, ic *icon.Icon) int {
	t.Helper()
	return slices.IndexFunc(rowOf(t, mp, k).Buttons, func(b widget.SideButton) bool { return b.Icon == ic })
}

// pressRow clicks the button with icon ic on row k, and is what it sends.
func pressRow(t *testing.T, mp *machinePane, k string, ic *icon.Icon) gunim.Intent {
	t.Helper()
	i := buttonOf(t, mp, k, ic)
	if i < 0 {
		t.Fatalf("row %q has no %s button", k, ic.Name)
	}
	return mp.side.OnButton(widget.Key(k), i, lastUI)
}

// This computer's pane lists the machine, then its profiles: the shells
// found and those made here, as found and made, none of a server's. The
// star makes one the default, the eye hides or shows one found, and a
// hidden one stays listed, faint.
func TestThisComputersPaneListsItsProfiles(t *testing.T) {
	st := app.State{
		FoundShells:  []app.ShellChoice{{ID: "cmd", Title: "Command Prompt"}, {ID: "pwsh", Title: "PowerShell"}},
		DefaultShell: "pwsh",
		Profiles: []settings.Profile{
			{ID: "profile:nu", Name: "Nushell", Command: []string{"nu"}},
			{ID: "profile:tmux", HostID: "s1", Name: "tmux", Command: []string{"tmux"}},
		},
		Found: []settings.FoundProfile{{ID: "cmd", Hidden: true}},
		Saved: []remote.Host{{ID: "s1", Name: "prod", Address: "prod.example"}},
	}
	_, mp, _ := machinePaneOf(t, st, "", false)
	want := []string{"This computer", "Profiles", "Command Prompt", "PowerShell", "Nushell", "Add Profile", "This machine", "Home", "Add Location", "File favourites", "Add Favourite"}
	if got := titlesOf(mp); !slices.Equal(got, want) {
		t.Fatalf("the rows are %q, want %q", got, want)
	}
	if !rowOf(t, mp, mpProfile+"cmd").Faint || buttonOf(t, mp, mpProfile+"cmd", icon.EyeOff) < 0 {
		t.Fatal("hidden, Command Prompt's row is not faint with its eye shut")
	}
	if in, ok := pressRow(t, mp, mpProfile+"cmd", icon.EyeOff).(app.HideFound); !ok || in.ID != "cmd" || !in.Show {
		t.Fatalf("the eye on hidden Command Prompt sent %#v", in)
	}
	if in := pressRow(t, mp, mpProfile+"profile:nu", icon.Star); in != (app.SetDefaultProfile{ID: "profile:nu"}) {
		t.Fatalf("Nushell's star sends %#v", in)
	}
	if buttonOf(t, mp, mpProfile+"profile:nu", icon.Eye) >= 0 || buttonOf(t, mp, mpProfile+"profile:nu", icon.EyeOff) >= 0 {
		t.Fatal("a profile made here has an eye")
	}
}

// A profile picked shows its settings: saved untouched, it is the
// profile it was, its own shell tick left unset; with the tick changed,
// that is kept.
func TestAProfileSavedFromItsPaneIsAsItWas(t *testing.T) {
	nu := settings.Profile{ID: "profile:nu", Name: "Nushell", Command: []string{"sh", "-l"}, Env: []string{"FOO=bar"}}
	_, mp, _ := machinePaneOf(t, app.State{Profiles: []settings.Profile{nu}, ShellSetup: true}, "", false)
	mp.pick(mpProfile+nu.ID, lastUI)
	save, teach := findButton(t, mp.side.Page(), "Save"), findCheckbox(t, mp.side.Page())
	in, ok := save.OnClick(lastUI).(app.SaveProfile)
	if !ok || in.Profile.ID != nu.ID || in.Profile.Name != nu.Name || !slices.Equal(in.Profile.Command, nu.Command) ||
		!slices.Equal(in.Profile.Env, nu.Env) || in.Profile.Setup != nil {
		t.Fatalf("saved untouched, the profile is %+v", in.Profile)
	}
	teach.SetChecked(false, lastUI)
	if in, _ := save.OnClick(lastUI).(app.SaveProfile); in.Profile.Setup == nil || *in.Profile.Setup {
		t.Fatalf("with its tick off, the profile is %+v", in.Profile)
	}
}

// A server's pane lists its own shell first, then its profiles; one
// added there is the server's, its folder a path there.
func TestAProfileIsAddedOnItsServer(t *testing.T) {
	st := app.State{Saved: []remote.Host{{ID: "s1", Name: "prod", Address: "prod.example"}},
		Profiles:     []settings.Profile{{ID: "profile:htop", HostID: "s1", Name: "htop", Command: []string{"htop"}}},
		ServerShells: map[string]string{"s1": "profile:htop"}}
	_, mp, _ := machinePaneOf(t, st, "s1", false)
	if got, want := titlesOf(mp), []string{"prod", "Connection log", "Profiles", "Login Shell", "htop", "Add Profile", "This machine", "Home", "Add Location", "File favourites", "Add Favourite", "Tunnels", "SOCKS proxies"}; !slices.Equal(got, want) {
		t.Fatalf("the rows are %q, want %q", got, want)
	}
	mp.pick(mpAdd, lastUI)
	fields := fieldsIn(mp.side.Page())
	if len(fields) < 3 {
		t.Fatalf("adding, the fields are %d", len(fields))
	}
	name, line, dir := fields[0], fields[1], fields[2]
	name.SetText("tmux", nil)
	line.SetText("kakel-test-not-here new -A -s main", nil)
	dir.SetText("src", nil)
	save := findButton(t, mp.side.Page(), "Save")
	if _, ok := save.OnClick(lastUI).(app.SaveProfile); ok {
		t.Fatal("a folder on a server not from / or ~ was taken")
	}
	dir.SetText("~/src", nil)
	in, ok := save.OnClick(lastUI).(app.SaveProfile)
	if !ok || in.Profile.HostID != "s1" || in.Profile.Folder != "~/src" || in.Profile.Command[0] != "kakel-test-not-here" {
		t.Fatalf("the profile saved is %+v", in.Profile)
	}
}

// A server whose own shell is hidden stars its first profile, which is
// what its New Terminal runs, and a hidden row's star takes no click.
func TestAHiddenLoginShellPassesItsStar(t *testing.T) {
	st := app.State{Saved: []remote.Host{{ID: "s1", Name: "prod", Address: "prod.example"}},
		Profiles: []settings.Profile{{ID: "profile:htop", HostID: "s1", Name: "htop", Command: []string{"htop"}}},
		Found:    []settings.FoundProfile{{HostID: "s1", ID: app.LoginShell, Hidden: true}}}
	_, mp, _ := machinePaneOf(t, st, "s1", false)
	if star := rowOf(t, mp, mpProfile+"profile:htop").Buttons[0]; star.Ink.Key() != widget.Accent.Key() {
		t.Fatal("its own shell hidden, the server's first profile has no star")
	}
	if star := rowOf(t, mp, mpProfile+app.LoginShell).Buttons[0]; star.Ink.Key() == widget.Accent.Key() || !star.Disabled {
		t.Fatalf("the hidden login shell's star is %+v", star)
	}
}

// The Files section lists the home folder and the drives, which kakel
// finds, a hidden one faint with its eye shut, then the favourites by
// their folder's name; a favourite is saved, renamed, from its row.
func TestThisComputersFilesAreListedUnderItsProfiles(t *testing.T) {
	dir := t.TempDir()
	st := app.State{
		Drives:     []app.FoundDrive{{ID: "drive:/", Name: "Computer", Path: "/"}},
		Found:      []settings.FoundProfile{{ID: "drive:/", Hidden: true}},
		Favourites: []app.Favourite{{Path: dir}, {Machine: "s1", Path: "/srv"}},
	}
	_, mp, _ := machinePaneOf(t, st, "", false)
	got := titlesOf(mp)
	want := []string{"This machine", "Home", "Computer", "Add Location", "File favourites", filepath.Base(dir), "Add Favourite"}
	if len(got) < len(want) || !slices.Equal(got[len(got)-len(want):], want) {
		t.Fatalf("the rows are %q, want them to end %q", got, want)
	}
	drive := mpFolder + "found:drive:/"
	if buttonOf(t, mp, drive, icon.EyeOff) < 0 || !rowOf(t, mp, drive).Faint {
		t.Fatal("hidden, the drive's row is not faint with its eye shut")
	}
	if in, ok := pressRow(t, mp, drive, icon.EyeOff).(app.HideFound); !ok || in.ID != "drive:/" || !in.Show {
		t.Fatalf("the hidden drive's eye sent %#v", in)
	}
	mp.pick(mpFolder+"fav:"+dir, lastUI)
	fields := fieldsIn(mp.side.Page())
	save := findButton(t, mp.side.Page(), "Save")
	if !save.Disabled {
		t.Fatal("untouched, the favourite can be saved")
	}
	fields[0].SetText("Work", nil)
	fields[0].OnChange("Work", lastUI)
	in, ok := save.OnClick(lastUI).(app.SaveFavourite)
	if !ok || in.Was != dir || in.Path != dir || in.Name != "Work" || in.Machine != "" {
		t.Fatalf("renamed, the favourite saved is %#v", in)
	}
}

// A folder added is picked once it is saved, so its form is the saved
// one, not the one it was typed in.
func TestAFolderAddedIsPickedOnceSaved(t *testing.T) {
	dir := t.TempDir()
	_, mp, again := machinePaneOf(t, app.State{}, "", false)
	mp.pick(mpAddDir, lastUI)
	fields := fieldsIn(mp.side.Page())
	fields[1].SetText(dir, nil)
	in, ok := findButton(t, mp.side.Page(), "Save").OnClick(lastUI).(app.SaveFavourite)
	if !ok || in.Path != dir || in.Was != "" {
		t.Fatalf("Save sent %#v", in)
	}
	again(app.State{Favourites: []app.Favourite{{Path: dir}}})
	if mp.sel != mpFolder+"fav:"+dir {
		t.Fatalf("saved, the row picked is %q", mp.sel)
	}
}

// A server's pane lists what is kept for it, each kind under its
// heading: the commands run on it, the copies to or from it, and the
// tunnels through it, and none of another machine's. Each runs again
// from its row.
func TestAServersKeptThingsAreListedInItsPane(t *testing.T) {
	cmd := settings.SavedCommand{Line: "make test", Dir: "/src", Host: "prod", HostID: "s1"}
	cp := settings.SavedCopy{To: "prod", ToID: "s1", At: "/tmp", Into: "/srv", Names: []string{"site.zip"}}
	tun := settings.SavedTunnel{Host: "prod", HostID: "s1", Kind: "local", Listen: "localhost:5432", Target: "db:5432"}
	st := app.State{Saved: []remote.Host{{ID: "s1", Name: "prod", Address: "prod.example"}},
		SavedCommands: []settings.SavedCommand{cmd, {Line: "ls"}, {Line: "uptime", Host: "prod\x00far", HostID: "s1"}},
		SavedCopies:   []settings.SavedCopy{cp, {From: "prod", At: "/a", Into: "/b", Names: []string{"old.txt"}}},
		SavedTunnels:  []settings.SavedTunnel{tun}}
	_, mp, _ := machinePaneOf(t, st, "s1", false)
	got := titlesOf(mp)
	// A command beyond prod, kept under prod's ID through it, is not
	// prod's; a copy kept before IDs is, by its name.
	want := []string{"Tunnels", "localhost:5432 → db:5432", "SOCKS proxies", "Commands", "make test", "Copies", "Copy site.zip", "Copy old.txt"}
	if len(got) < len(want) || !slices.Equal(got[len(got)-len(want):], want) {
		t.Fatalf("the rows are %q, want them to end %q", got, want)
	}
	for k, wantIn := range map[string]gunim.Intent{
		mpSaved + fmt.Sprintf("cmd:%#v", cmd):       app.RunSavedCommand{Saved: cmd},
		tunnelKey(tun.Kind, tun.Listen, tun.Target): app.OpenSavedTunnel{Saved: tun},
	} {
		mp.pick(k, lastUI)
		label := "Run"
		if strings.HasPrefix(k, mpTunnel) {
			label = "Open"
		}
		if in := findButton(t, mp.side.Page(), label).OnClick(lastUI); !reflect.DeepEqual(in, wantIn) {
			t.Fatalf("%s sent %#v, want %#v", label, in, wantIn)
		}
	}
	mp.pick(mpSaved+fmt.Sprintf("copy:%#v", cp), lastUI)
	if in, ok := findButton(t, mp.side.Page(), "Run").OnClick(lastUI).(app.RunSavedCopy); !ok || in.Saved.Into != "/srv" {
		t.Fatalf("Run on the copy sent %#v", in)
	}
}

// A kakel window's pane has its settings and its files, no profiles; a new
// server's has its settings alone, says what is typed, and is saved
// from the pane it was typed in.
func TestANewServersPaneSavesIntoItself(t *testing.T) {
	_, mp, _ := machinePaneOf(t, app.State{Saved: []remote.Host{{ID: "w1", Name: "desk", Address: "desk.example", Window: true}}}, "w1", false)
	if got := titlesOf(mp); !slices.Equal(got, []string{"desk", "Connection log", "This machine", "Home", "Add Location", "File favourites", "Add Favourite", "Tunnels", "SOCKS proxies"}) {
		t.Fatalf("a window's rows are %q", got)
	}
	_, mp, _ = machinePaneOf(t, app.State{}, "", true)
	if got := titlesOf(mp); !slices.Equal(got, []string{"New server"}) {
		t.Fatalf("a new server's rows are %q", got)
	}
	fields := fieldsIn(mp.side.Page())
	fields[0].SetText("box", nil)
	fields[0].OnChange("box", lastUI)
	if in, ok := nextIntent(t).(app.DraftTyped); !ok || in.Pane != "mp" || !in.Typed {
		t.Fatalf("typing a name sent %#v", in)
	}
	fields[1].SetText("box.example", nil)
	in, ok := findButton(t, mp.side.Page(), "Save").OnClick(lastUI).(app.SaveServer)
	if !ok || in.Pane != "mp" || in.Host.Name != "box" || in.Host.Address != "box.example" || in.Connect {
		t.Fatalf("Save sent %#v", in)
	}
	if in, _ := findButton(t, mp.side.Page(), "Save and Connect").OnClick(lastUI).(app.SaveServer); !in.Connect {
		t.Fatalf("Save and Connect sent %#v", in)
	}
}

// findButton is the button labelled label under n.
func findButton(t *testing.T, n gunim.Node, label string) *widget.Button {
	t.Helper()
	var found *widget.Button
	walkNodes(n, func(n gunim.Node) {
		if b, ok := n.(*widget.Button); ok && b.Label == label && found == nil {
			found = b
		}
	})
	if found == nil {
		t.Fatalf("no button %q", label)
	}
	return found
}

// findCheckbox is the first tick box under n.
func findCheckbox(t *testing.T, n gunim.Node) *widget.Checkbox {
	t.Helper()
	var found *widget.Checkbox
	walkNodes(n, func(n gunim.Node) {
		if c, ok := n.(*widget.Checkbox); ok && found == nil {
			found = c
		}
	})
	if found == nil {
		t.Fatal("no tick box")
	}
	return found
}

// fieldsIn are the text fields under n, in order.
func fieldsIn(n gunim.Node) []*widget.TextField {
	var out []*widget.TextField
	walkNodes(n, func(n gunim.Node) {
		if f, ok := n.(*widget.TextField); ok {
			out = append(out, f)
		}
	})
	return out
}

// walkNodes calls do with n and every node under it.
func walkNodes(n gunim.Node, do func(gunim.Node)) {
	if n == nil {
		return
	}
	do(n)
	if c, ok := n.(gunim.Composite); ok {
		for _, k := range c.Children() {
			walkNodes(k, do)
		}
	}
}

// A server's profiles are chips on its palette line after its
// terminal, the one it runs first, and lines of their own; either
// opens the profile.
func TestAServersProfilesOpenFromThePalette(t *testing.T) {
	win, _, publish := windowStage(t)
	publish(app.State{Saved: []remote.Host{{ID: "s1", Name: "prod", Address: "prod.example"}},
		Machines: []machines.Info{{ID: "s1", Name: "prod"}},
		Profiles: []settings.Profile{
			{ID: "profile:tmux", HostID: "s1", Name: "tmux", Command: []string{"tmux"}},
			{ID: "profile:htop", HostID: "s1", Name: "htop", Command: []string{"htop"}},
		},
		ServerShells: map[string]string{"s1": "profile:htop"},
		Defaults: map[machines.ID]app.MachineDefaults{"s1": {Shell: "htop", Files: "Home", Shells: []app.ShellEntry{
			{Action: "login", Name: "Login Shell"}, {Action: "shell:profile:tmux", Name: "tmux"},
			{Action: "shell:profile:htop", Name: "htop", Default: true}}}}})
	at := slices.Index(win.paletteIDs, "machine:s1")
	if at < 0 || !slices.Equal(win.palette.Items[at].Chips, []string{"Login Shell", "tmux", "htop", "Home", "Connect", "Settings", "Remove"}) {
		t.Fatalf("prod's line is %+v", win.palette.Items[max(at, 0)])
	}
	line := slices.IndexFunc(win.palette.Items, func(it widget.PaletteItem) bool { return it.Title == "tmux" })
	if line < 0 || win.palette.Items[line].Detail != "prod" {
		t.Fatal("the palette has no line for tmux on prod")
	}
	for len(lastWindow.Client().Intents()) > 0 {
		<-lastWindow.Client().Intents()
	}
	win.palette.OnChip(at, 1, lastUI)
	if in, ok := nextIntent(t).(app.OpenShellNamed); !ok || in.ID != "profile:tmux" {
		t.Fatalf("prod's tmux chip sent %#v", in)
	}
	if !win.runItem(win.paletteIDs[line], lastUI) {
		t.Fatalf("tmux's line names %q, which runs nothing", win.paletteIDs[line])
	}
	if in, ok := nextIntent(t).(app.OpenShellNamed); !ok || in.ID != "profile:tmux" {
		t.Fatalf("tmux's line sent %#v", in)
	}
}

// A server's pane lists the tunnels saved for it, by its ID or, saved
// before servers had IDs, by its name; another server's are not there.
// One open is listed once, as open, saved or not.
func TestAServersTunnelsAreListedInItsPane(t *testing.T) {
	byName := settings.SavedTunnel{Host: "prod", Kind: "remote", Listen: ":8080", Target: "127.0.0.1:80"}
	open := settings.SavedTunnel{Host: "prod", HostID: "s1", Kind: "local", Listen: ":9000", Target: "db:5432"}
	st := app.State{Saved: []remote.Host{{ID: "s1", Name: "prod", Address: "prod.example"}},
		Machines: []machines.Info{{ID: "s1", Name: "prod"}},
		SavedTunnels: []settings.SavedTunnel{byName, open,
			{Host: "other", Kind: "local", Listen: ":9001", Target: "db:5432"},
			{Host: "prod", HostID: "s1", Kind: "socks", Listen: ":1080"}},
		Tunnels: []app.Tunnel{{ID: "t1", Machine: "s1", Live: true, As: open}}}
	_, mp, _ := machinePaneOf(t, st, "s1", false)
	got := titlesOf(mp)
	want := []string{"Tunnels", ":9000 → db:5432", ":8080 → 127.0.0.1:80", "SOCKS proxies", ":1080"}
	if !slices.Equal(got[len(got)-len(want):], want) {
		t.Fatalf("the rows are %q, want them to end %q", got, want)
	}
	it, ok := mp.item(tunnelKey("local", ":9000", "db:5432"))
	if !ok || it.tunnel.saved == nil || !it.tunnel.live() {
		t.Fatalf("the open tunnel's row is %+v", it)
	}
}

// The + under Tunnels shows the fields, and Save saves the tunnel over
// the machine, to open by itself as Connect automatically says.
func TestATunnelIsAddedFromThePlus(t *testing.T) {
	st := app.State{Saved: []remote.Host{{ID: "s1", Name: "prod", Address: "prod.example"}},
		Machines: []machines.Info{{ID: "s1", Name: "prod"}}, Connected: []machines.ID{"s1"}}
	_, mp, _ := machinePaneOf(t, st, "s1", false)
	mp.pick(mpAddTunnel, lastUI)
	fields := fieldsIn(mp.side.Page())
	fields[0].SetText(" web admin ", lastUI)
	fields[1].SetText("8080", lastUI)
	fields[2].SetText("localhost:80", lastUI)
	in := findButton(t, mp.side.Page(), "Save").OnClick(lastUI)
	want := app.AddTunnel{Machine: "s1", Tunnel: remote.Tunnel{Kind: remote.LocalForward, Listen: ":8080", Target: "localhost:80"},
		Name: "web admin"}
	if !reflect.DeepEqual(in, want) {
		t.Fatalf("Save sent %#v, want %#v", in, want)
	}
	findCheckbox(t, mp.side.Page()).SetChecked(true, lastUI)
	want.Auto = true
	if in := findButton(t, mp.side.Page(), "Save").OnClick(lastUI); !reflect.DeepEqual(in, want) {
		t.Fatalf("Save, to connect automatically, sent %#v", in)
	}
}

// An open tunnel's page keeps its ports and direction disabled, and
// leaves its name to change. Its row, and the page's heading, say the
// name. Closed, the ports can be changed again.
func TestAnOpenTunnelKeepsItsPortsAndTakesAName(t *testing.T) {
	as := settings.SavedTunnel{Host: "prod", HostID: "s1", Kind: "local", Listen: ":9000", Target: "db:5432", Name: "Database"}
	st := app.State{Saved: []remote.Host{{ID: "s1", Name: "prod", Address: "prod.example"}},
		Machines: []machines.Info{{ID: "s1", Name: "prod"}}, Connected: []machines.ID{"s1"},
		SavedTunnels: []settings.SavedTunnel{as},
		Tunnels:      []app.Tunnel{{ID: "t1", Machine: "s1", Live: true, As: as, Label: ":9000 → db:5432"}}}
	_, mp, again := machinePaneOf(t, st, "s1", false)
	key := tunnelKey("local", ":9000", "db:5432")
	if got := rowOf(t, mp, key).Title; got != "Database" {
		t.Fatalf("the open tunnel's row says %q", got)
	}
	mp.pick(key, lastUI)
	fields := fieldsIn(mp.side.Page())
	if len(fields) != 3 || fields[0].Disabled || !fields[1].Disabled || !fields[2].Disabled {
		t.Fatalf("open, the fields' Disabled are %v", disabledOf(fields))
	}
	if d := findDropdown(t, mp.side.Page(), "Direction"); !d.Disabled {
		t.Fatal("open, the direction can be changed")
	}
	save := findButton(t, mp.side.Page(), "Save")
	if !save.Disabled {
		t.Fatal("with nothing changed, Save is enabled")
	}
	// As typed: each change checks the fields again.
	fields[0].SetText("Primary database", lastUI)
	fields[0].OnChange("Primary database", lastUI)
	if save.Disabled {
		t.Fatal("renamed, Save is disabled")
	}
	want := app.EditTunnel{Was: as, Machine: "s1", Tunnel: remote.Tunnel{Kind: remote.LocalForward, Listen: ":9000", Target: "db:5432"},
		Name: "Primary database"}
	if in := save.OnClick(lastUI); !reflect.DeepEqual(in, want) {
		t.Fatalf("Save sent %#v, want %#v", in, want)
	}
	// Closed, its ports can be changed.
	st.Tunnels = nil
	again(st)
	mp.pick(key, lastUI)
	if fields := fieldsIn(mp.side.Page()); len(fields) != 3 || fields[1].Disabled || fields[2].Disabled {
		t.Fatalf("closed, the fields' Disabled are %v", disabledOf(fields))
	}
}

// An open tunnel not saved takes a name as it is saved.
func TestAnOpenTunnelIsNamedAsItIsSaved(t *testing.T) {
	as := settings.SavedTunnel{Host: "prod", HostID: "s1", Kind: "local", Listen: ":9000", Target: "db:5432"}
	st := app.State{Saved: []remote.Host{{ID: "s1", Name: "prod", Address: "prod.example"}},
		Machines: []machines.Info{{ID: "s1", Name: "prod"}}, Connected: []machines.ID{"s1"},
		Tunnels: []app.Tunnel{{ID: "t1", Machine: "s1", Live: true, As: as}}}
	_, mp, _ := machinePaneOf(t, st, "s1", false)
	mp.pick(tunnelKey("local", ":9000", "db:5432"), lastUI)
	fieldsIn(mp.side.Page())[0].SetText("Database ", lastUI)
	want := as
	want.Name = "Database"
	if in := findButton(t, mp.side.Page(), "Save").OnClick(lastUI); in != (app.SaveTunnel{Saved: want}) {
		t.Fatalf("Save sent %#v", in)
	}
}

// disabledOf is whether each field is disabled.
func disabledOf(fields []*widget.TextField) []bool {
	out := make([]bool, len(fields))
	for i, f := range fields {
		out[i] = f.Disabled
	}
	return out
}

// findDropdown is the drop-down labelled label under n.
func findDropdown(t *testing.T, n gunim.Node, label string) *widget.Dropdown {
	t.Helper()
	var found *widget.Dropdown
	walkNodes(n, func(n gunim.Node) {
		if d, ok := n.(*widget.Dropdown); ok && d.Label == label && found == nil {
			found = d
		}
	})
	if found == nil {
		t.Fatalf("no drop-down %q", label)
	}
	return found
}

// The log's row counts the problems in it not looked at yet; looking
// clears the count.
func TestTheLogsRowCountsProblemsNotSeen(t *testing.T) {
	l := logs.New(0, nil)
	_, _ = l.Write([]byte("09:00:00  \x1b[31mcould not connect\x1b[0m\n"))
	st := app.State{Saved: []remote.Host{{ID: "s1", Name: "prod", Address: "prod.example"}},
		Machines: []machines.Info{{ID: "s1", Name: "prod"}}, Logs: map[machines.ID]*logs.Lines{"s1": l}}
	_, mp, again := machinePaneOf(t, st, "s1", false)
	if b := rowOf(t, mp, mpLog).Badge; b != "1 problem" {
		t.Fatalf("the log's row says %q", b)
	}
	// Shown to its newest line, the log is read.
	mp.pick(mpLog, lastUI)
	settle()
	again(st)
	if b := rowOf(t, mp, mpLog).Badge; b != "" {
		t.Fatalf("looked at, the log's row still says %q", b)
	}
}

// A tunnel's page says what it is doing in place: traffic changing its
// note does not build the page again.
func TestATunnelsPageStaysAsItsTrafficChanges(t *testing.T) {
	as := settings.SavedTunnel{Host: "prod", HostID: "s1", Kind: "local", Listen: ":9000", Target: "db:5432"}
	st := app.State{Saved: []remote.Host{{ID: "s1", Name: "prod", Address: "prod.example"}},
		Machines: []machines.Info{{ID: "s1", Name: "prod"}}, Connected: []machines.ID{"s1"},
		Tunnels: []app.Tunnel{{ID: "t1", Machine: "s1", Live: true, As: as, Note: "1 stream"}}}
	_, mp, again := machinePaneOf(t, st, "s1", false)
	mp.pick(tunnelKey("local", ":9000", "db:5432"), lastUI)
	page := mp.side.Page()
	st.Tunnels = []app.Tunnel{{ID: "t1", Machine: "s1", Live: true, As: as, Note: "2 streams, 4 KB"}}
	again(st)
	if mp.side.Page() != page {
		t.Fatal("the tunnel's page was built again as its traffic changed")
	}
	if mp.tunnelNow.Text != "Open · 2 streams, 4 KB" {
		t.Fatalf("the page says it is %q", mp.tunnelNow.Text)
	}
}

// A tunnel's page built again, as an open tunnel taken off the saved
// list is, fades in over the one it replaces: each says what the
// tunnel is doing on a line of its own, as a line can be on one page
// only.
func TestAnOpenTunnelTakenOffTheListKeepsBothPagesWhole(t *testing.T) {
	as := settings.SavedTunnel{Host: "prod", HostID: "s1", Kind: "local", Listen: ":9000", Target: "db:5432"}
	st := app.State{Saved: []remote.Host{{ID: "s1", Name: "prod", Address: "prod.example"}},
		Machines: []machines.Info{{ID: "s1", Name: "prod"}}, Connected: []machines.ID{"s1"},
		Tunnels:      []app.Tunnel{{ID: "t1", Machine: "s1", Live: true, As: as, Note: "1 stream"}},
		SavedTunnels: []settings.SavedTunnel{as}}
	_, mp, again := machinePaneOf(t, st, "s1", false)
	mp.pick(tunnelKey("local", ":9000", "db:5432"), lastUI)
	// Shown in full, so it has a fade to go out with.
	frames := func() {
		for range 60 {
			lastWindow.Frame(time.Second / 60)
		}
	}
	frames()
	page := mp.side.Page()
	st.SavedTunnels = nil
	again(st)
	if mp.side.Page() == page {
		t.Fatal("taken off the list, the tunnel's page was not built again")
	}
	// Drawn through the fade, with both pages laid out.
	frames()
	if mp.tunnelNow.Text != "Open · 1 stream" {
		t.Fatalf("the new page says it is %q", mp.tunnelNow.Text)
	}
}

// Beyond a kakel window that is connected, a machine takes tunnels:
// the + form's Open is there to press.
func TestAMachineBeyondAWindowTakesTunnels(t *testing.T) {
	far := machines.FarID("desk", "k1")
	st := app.State{Windows: []app.RemoteWindow{{Name: "desk"}},
		Machines: []machines.Info{{ID: "desk", Name: "desk"}, {ID: far, Name: "db"}}}
	_, mp, _ := machinePaneOf(t, st, far, false)
	mp.pick(mpAddTunnel, lastUI)
	fields := fieldsIn(mp.side.Page())
	for i, s := range []string{"8080", "localhost:80"} {
		// As typed: each change checks the fields again.
		fields[i+1].SetText(s, lastUI)
		fields[i+1].OnChange(s, lastUI)
	}
	if findButton(t, mp.side.Page(), "Save").Disabled {
		t.Fatalf("beyond a connected window, Save is greyed out; card %+v, problem in %T", mp.card, mp.side.Page())
	}
}

// A profile's row moves among the profiles, by Alt and an arrow as by a
// drag, and the order goes to the program; the star stays where it is.
func TestAProfileIsMovedAmongTheProfiles(t *testing.T) {
	st := app.State{Saved: []remote.Host{{ID: "s1", Name: "prod", Address: "prod.example"}},
		Profiles: []settings.Profile{
			{ID: "profile:tmux", HostID: "s1", Name: "tmux", Command: []string{"tmux"}},
			{ID: "profile:htop", HostID: "s1", Name: "htop", Command: []string{"htop"}},
		},
		ServerShells: map[string]string{"s1": "profile:htop"}}
	_, mp, _ := machinePaneOf(t, st, "s1", false)
	if got := titlesOf(mp)[3:6]; !slices.Equal(got, []string{"Login Shell", "tmux", "htop"}) {
		t.Fatalf("the profiles stand as %q, the default not first", got)
	}
	lastUI.Focus(mp.side.List())
	frames(1)
	row, _ := mp.side.List().Row(widget.Key(mpProfile + "profile:tmux"))
	box, _ := lastUI.Bounds(row)
	lastWindow.Input(gi.PointerDown{Pos: box.Center(), Button: gi.ButtonPrimary})
	lastWindow.Input(gi.PointerUp{Pos: box.Center(), Button: gi.ButtonPrimary})
	frames(2)
	drainIntents()
	lastWindow.Input(gi.KeyPress{Key: gi.KeyDown, Mods: gi.ModAlt})
	frames(1)
	in, ok := nextIntent(t).(app.ReorderProfiles)
	if !ok || in.Machine != "s1" || !slices.Equal(in.IDs, []string{app.LoginShell, "profile:htop", "profile:tmux"}) {
		t.Fatalf("Alt+Down on tmux sent %#v", in)
	}
	// Past the last profile, it goes no further: Add Profile stays put.
	lastWindow.Input(gi.KeyPress{Key: gi.KeyDown, Mods: gi.ModAlt})
	frames(1)
	for len(lastWindow.Client().Intents()) > 0 {
		if in := (<-lastWindow.Client().Intents()).Intent; !isStageSized(in) {
			t.Fatalf("Alt+Down past the last profile sent %#v", in)
		}
	}
}

// isStageSized reports whether in only says where the window's stage
// and tabs are, as it does as they move.
func isStageSized(in gunim.Intent) bool {
	_, ok := in.(app.StageSized)
	return ok
}

// drainIntents empties what the window has sent so far.
func drainIntents() {
	for len(lastWindow.Client().Intents()) > 0 {
		<-lastWindow.Client().Intents()
	}
}

// A saved tunnel's row stays the one picked as it opens, and its page
// then shows its traffic as a graph, and Close.
func TestATunnelStaysPickedAsItOpens(t *testing.T) {
	as := settings.SavedTunnel{Host: "prod", HostID: "s1", Kind: "local", Listen: ":9000", Target: "db:5432"}
	st := app.State{Saved: []remote.Host{{ID: "s1", Name: "prod", Address: "prod.example"}},
		Machines: []machines.Info{{ID: "s1", Name: "prod"}}, Connected: []machines.ID{"s1"},
		SavedTunnels: []settings.SavedTunnel{as}}
	_, mp, again := machinePaneOf(t, st, "s1", false)
	key := tunnelKey("local", ":9000", "db:5432")
	mp.pick(key, lastUI)
	findButton(t, mp.side.Page(), "Open")
	st.Tunnels = []app.Tunnel{{ID: "t1", Machine: "s1", Live: true, As: as, Meter: meter.New()}}
	again(st)
	if mp.sel != key {
		t.Fatalf("opened, the row picked is %q", mp.sel)
	}
	findButton(t, mp.side.Page(), "Close")
	graphs := 0
	walkNodes(mp.side.Page(), func(n gunim.Node) {
		if _, ok := n.(*widget.LiveGraph); ok {
			graphs++
		}
	})
	if graphs != 1 {
		t.Fatalf("the open tunnel's page has %d graphs of its traffic", graphs)
	}
}

// An open tunnel's page has its traffic in it: a switch that watches it,
// and what it wrote, both ways.
func TestATunnelsTrafficIsOnItsPage(t *testing.T) {
	as := settings.SavedTunnel{Host: "prod", HostID: "s1", Kind: "local", Listen: ":9000", Target: "db:5432"}
	account := logs.New(0, nil)
	for _, line := range []string{"opened :9000 → db:5432 over prod", "→ 5 bytes", "hello", "← 5 bytes", "HELLO"} {
		_, _ = account.Write([]byte(line + "\n"))
	}
	st := app.State{Saved: []remote.Host{{ID: "s1", Name: "prod", Address: "prod.example"}},
		Machines: []machines.Info{{ID: "s1", Name: "prod"}}, Connected: []machines.ID{"s1"},
		SavedTunnels: []settings.SavedTunnel{as},
		Tunnels:      []app.Tunnel{{ID: "t1", Machine: "s1", Live: true, As: as, Meter: meter.New(), Account: account}}}
	_, mp, _ := machinePaneOf(t, st, "s1", false)
	mp.pick(tunnelKey("local", ":9000", "db:5432"), lastUI)
	var watch *widget.Switch
	walkNodes(mp.side.Page(), func(n gunim.Node) {
		if s, ok := n.(*widget.Switch); ok {
			watch = s
		}
	})
	if watch == nil {
		t.Fatal("the tunnel's page has no switch to watch its traffic")
	}
	if in := watch.OnChange(true, lastUI); in != (app.WatchTunnel{ID: "t1", On: true}) {
		t.Fatalf("watching sends %#v", in)
	}
	if mp.tunnelLog == nil || mp.tunnelLog.End() != 5 {
		t.Fatalf("the tunnel's page shows its account to %v", mp.tunnelLog)
	}
}

// A folder's star makes it where Files opens; the default's is lit, and
// a hidden one's cannot be pressed.
func TestAFolderIsMadeWhereFilesOpens(t *testing.T) {
	st := app.State{Saved: []remote.Host{{ID: "s1", Name: "prod", Address: "prod.example"}},
		Favourites: []app.Favourite{{Machine: "s1", Path: "/srv/www"}},
		Defaults:   map[machines.ID]app.MachineDefaults{"s1": {Files: "Home", FilesKey: app.FilesFound + app.FoundHome}}}
	_, mp, _ := machinePaneOf(t, st, "s1", false)
	if star := rowOf(t, mp, mpFolder+"found:"+app.FoundHome).Buttons[0]; star.Ink.Key() != widget.Accent.Key() {
		t.Fatal("Home, the default, has no lit star")
	}
	if in := pressRow(t, mp, mpFolder+"fav:/srv/www", icon.Star); in != (app.SetDefaultFiles{Machine: "s1", Key: app.FilesFavourite + "/srv/www"}) {
		t.Fatalf("www's star sent %#v", in)
	}
}

// A machine's places are its own list: found ones and locations, each
// with its look, dragged among themselves; its favourites are a list of
// their own. A folder's page picks its colour and icon.
func TestAMachinesPlacesAndFavouritesAreTwoLists(t *testing.T) {
	st := app.State{
		Locations:  []app.Favourite{{Path: "/srv/www", Name: "www", Color: "teal", Icon: "code"}},
		Favourites: []app.Favourite{{Path: "/data"}},
	}
	_, mp, _ := machinePaneOf(t, st, "", false)
	got := titlesOf(mp)
	want := []string{"This machine", "Home", "www", "Add Location", "File favourites", "data", "Add Favourite"}
	if len(got) < len(want) || !slices.Equal(got[len(got)-len(want):], want) {
		t.Fatalf("the rows are %q, want them to end %q", got, want)
	}
	www := rowOf(t, mp, mpFolder+app.FilesLocation+"/srv/www")
	if www.Icon != filemanager.FavouriteIcon("code") || www.Ink.Key() != filemanager.FavouriteColor("teal").Key() {
		t.Fatal("the location's row has not its icon in its colour")
	}
	if g := mp.side.List().ReorderGroup(widget.Key(mpFolder + app.FilesLocation + "/srv/www")); g != mpPlaces {
		t.Fatalf("a location drags in %q", g)
	}
	if g := mp.side.List().ReorderGroup(widget.Key(mpFolder + app.FilesFavourite + "/data")); g != "" {
		t.Fatalf("a favourite drags in %q, want not at all here", g)
	}
	keys := mp.side.List().Keys()
	home := slices.Index(keys, widget.Key(mpFolder+app.FilesFound+app.FoundHome))
	keys[home], keys[home+1] = keys[home+1], keys[home]
	if in, ok := mp.side.List().OnReorder(keys, lastUI).(app.ReorderPlaces); !ok ||
		!slices.Equal(in.Keys, []string{app.FilesLocation + "/srv/www", app.FilesFound + app.FoundHome}) {
		t.Fatalf("the drag sent %#v", in)
	}

	// The location's page: its look kept as it is until picked.
	mp.pick(mpFolder+app.FilesLocation+"/srv/www", lastUI)
	save := findButton(t, mp.side.Page(), "Save")
	fields := fieldsIn(mp.side.Page())
	fields[0].SetText("Web", nil)
	fields[0].OnChange("Web", lastUI)
	if in, ok := save.OnClick(lastUI).(app.SaveFavourite); !ok || !in.Location || in.Color != "teal" || in.Icon != "code" || in.Name != "Web" {
		t.Fatalf("renamed, the location saved is %#v", in)
	}
	var colours gunim.AccessActor
	walkNodes(mp.side.Page(), func(n gunim.Node) {
		if a, ok := n.(interface {
			gunim.AccessActor
			Access() access.Info
		}); ok && len(a.Access().Parts) > 0 && a.Access().Parts[0].Name == "Red" {
			colours = a
		}
	})
	if colours == nil {
		t.Fatal("the page has no colours to pick")
	}
	colours.AccessAct(access.Request{Action: access.ActionPress, Part: slices.Index(filemanager.FavouriteColors, "green")}, lastUI)
	if in, ok := save.OnClick(lastUI).(app.SaveFavourite); !ok || in.Color != "green" || in.Icon != "code" {
		t.Fatalf("green picked, the location saved is %#v", in)
	}
}
