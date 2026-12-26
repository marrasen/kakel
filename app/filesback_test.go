package app

import (
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/filemanager"

	"github.com/marrasen/kakel/machines"
)

// filePaneOf opens a file manager pane on name's files, and returns its ID and its files.
func filePaneOf(t *testing.T, a *app, name machines.ID, wait func(what string, ok func() bool)) (string, *fmFS) {
	t.Helper()
	a.files = newFakeFiles(t)
	a.handle(OpenFilesOn{Machine: name})
	wait("the files to open", func() bool { return len(a.fmPanes) == 1 && a.fmFiles[name] != nil })
	for id := range a.fmPanes {
		return id, a.fmFiles[name]
	}
	return "", nil
}

// pressF5 asks file manager pane id to read its folder again, as F5 in it does.
func pressF5(a *app, id string) {
	a.toFilePane(gunim.Envelope{From: gunim.ID(FilePaneViews(id) + "/browser"), Intent: filemanager.Command{Name: filemanager.CmdRefresh}})
}

// A server connected to again for its tunnels has the files in a pane open again too.
func TestAFilePaneComesBackAfterItsServerDrops(t *testing.T) {
	a, s, name := quickTunnelApp(t, true)
	_, fm := filePaneOf(t, a, name, func(what string, ok func() bool) { t.Helper(); waitFor(t, a, what, ok) })
	for range 2 {
		s.CloseClients()
		waitFor(t, a, "the files to go", func() bool { return !fm.live() })
		waitFor(t, a, "the files to come back", func() bool {
			if len(a.st.Asks) > 0 {
				t.Fatalf("it asks %+v", a.st.Asks)
			}
			return fm.live()
		})
		if _, err := fm.ReadDir(t.Context(), "/"); err != nil {
			t.Fatal(err)
		}
	}
}

// staysGone runs a for a while, and fails should the server name be connected to with nobody asking for it.
func staysGone(t *testing.T, a *app, name machines.ID) {
	t.Helper()
	// Longer than the first waits of a connection made again
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
		select {
		case f := <-a.events:
			f()
		case <-time.After(10 * time.Millisecond):
		}
		if m := a.machines.Get(name); m.Conn != nil || m.Dialing != nil || a.rejoins[name] != nil {
			t.Fatal("kakel connects to the server by itself")
		}
	}
}

// A server that drops with only its files in a pane is not connected to until the user presses F5, which the pane says.
func TestFilesAloneNeverHaveAServerConnectedTo(t *testing.T) {
	a, s, name := quickTunnelApp(t, false)
	id, fm := filePaneOf(t, a, name, func(what string, ok func() bool) { t.Helper(); waitFor(t, a, what, ok) })
	s.CloseClients()
	waitFor(t, a, "the connection to go", func() bool { return !fm.live() && a.machines.Get(name).Conn == nil })
	staysGone(t, a, name)
	if _, err := fm.Stat("/"); err == nil || !strings.Contains(err.Error(), "Press F5") {
		t.Fatalf("the files say %v", err)
	}
	pressF5(a, id)
	waitFor(t, a, "the files to come back", fm.live)
}

// Disconnected on purpose, the files stay gone, the pane says that F5 connects, and F5 does.
func TestF5ConnectsAFilePaneAgain(t *testing.T) {
	a, _, name := quickTunnelApp(t, false)
	id, fm := filePaneOf(t, a, name, func(what string, ok func() bool) { t.Helper(); waitFor(t, a, what, ok) })
	a.handle(Disconnect{Machine: name})
	waitFor(t, a, "the files to go", func() bool { return !fm.live() })
	if _, err := fm.Stat("/"); err == nil || !strings.Contains(err.Error(), "Press F5") || a.rejoins[name] != nil {
		t.Fatalf("disconnected, the files say %v and the rejoin is %+v", err, a.rejoins[name])
	}
	pressF5(a, id)
	waitFor(t, a, "the pane to say it connects", func() bool { return fm.coming.Load() || fm.live() })
	waitFor(t, a, "the files to come back", fm.live)
	if fm.dialing || fm.opening {
		t.Fatalf("back, it is still taken as dialing %v, opening %v", fm.dialing, fm.opening)
	}
}

// A server with its files in a pane that stops answering has its connection closed, so the pane says so and F5 connects.
func TestAFilePanesServerThatStopsAnsweringIsLetGoOf(t *testing.T) {
	wasWait := pingWait
	pingWait = 0
	t.Cleanup(func() { pingWait = wasWait })
	a, _, name := quickTunnelApp(t, false)
	id, fm := filePaneOf(t, a, name, func(what string, ok func() bool) { t.Helper(); waitFor(t, a, what, ok) })
	a.unanswered(name, a.machines.Get(name).Conn)
	waitFor(t, a, "the connection to go", func() bool { return !fm.live() && a.machines.Get(name).Conn == nil })
	staysGone(t, a, name)
	pressF5(a, id)
	waitFor(t, a, "the files to come back", fm.live)
}

// The files of a machine reached through a kakel wait for that kakel's connection.
func TestFilesBeyondAKakelWaitForItsConnection(t *testing.T) {
	a, _ := agentApp(t)
	far := machines.FarID("desk", "web")
	fm := newFMFS(serverFS+string(far), nil)
	a.fmFiles = map[machines.ID]*fmFS{far: fm}
	a.rejoins["desk"] = &rejoin{name: "desk"}
	a.tellFilePanes(far)
	if !fm.coming.Load() {
		t.Fatal("with its kakel reconnecting, the files are not said to come back")
	}
	a.rejoins["desk"].stuck = true
	a.tellFilePanes("desk")
	if fm.coming.Load() {
		t.Fatal("with its kakel stuck, the files are said to come back")
	}
	delete(a.rejoins, "desk")
}

// F5 while the next try for the tunnels is a while off connects at once, and closing the tunnel stops the tries, the pane
// saying so.
func TestAWaitingFilePane(t *testing.T) {
	slowRejoins(t)
	a, s, name := quickTunnelApp(t, true)
	id, fm := filePaneOf(t, a, name, func(what string, ok func() bool) { t.Helper(); waitFor(t, a, what, ok) })
	drop := func() {
		t.Helper()
		s.CloseClients()
		waitFor(t, a, "the pane to say it reconnects", func() bool { return a.rejoins[name] != nil && fm.coming.Load() })
		if _, err := fm.Stat("/"); err == nil || !strings.Contains(err.Error(), "Reconnecting") {
			t.Fatalf("waiting, the files say %v", err)
		}
	}
	drop()
	pressF5(a, id)
	waitFor(t, a, "the files to come back", fm.live)
	if a.rejoins[name] != nil {
		t.Fatal("connected again, it still tries to")
	}
	drop()
	a.handle(CloseTunnel{ID: a.st.Tunnels[0].ID})
	if _, err := fm.Stat("/"); a.rejoins[name] != nil || err == nil || !strings.Contains(err.Error(), "Press F5") {
		t.Fatalf("with the tunnel closed, the files say %v and the rejoin is %+v", err, a.rejoins[name])
	}
}

// The files of a kakel of the user's own come back with its connection.
func TestAFilePaneComesBackAfterItsKakelDrops(t *testing.T) {
	a, b := connectedWindows(t)
	bound(t, a, b)
	name := b.st.Windows[0].Name
	_, fm := filePaneOf(t, b, name, func(what string, ok func() bool) { t.Helper(); pumpBoth(t, a, b, what, ok) })
	dropAll(a)
	pumpBoth(t, a, b, "the files to go", func() bool { return !fm.live() })
	pumpBoth(t, a, b, "the files to come back", fm.live)
}

// Files that end over a connection that stands are let go of, and F5 opens them again.
func TestFilesThatEndOnTheirOwnOpenAgainWithF5(t *testing.T) {
	a, _, name := quickTunnelApp(t, false)
	id, fm := filePaneOf(t, a, name, func(what string, ok func() bool) { t.Helper(); waitFor(t, a, what, ok) })
	conn := a.machines.Get(name).Conn
	if err := a.machines.Get(name).Files.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "the files to go", func() bool { return !fm.live() })
	pressF5(a, id)
	waitFor(t, a, "the files to come back", fm.live)
	if a.machines.Get(name).Conn != conn {
		t.Fatal("they came back over another connection")
	}
}

// F5 connects again to a kakel by the way it was connected to, after Disconnect too.
func TestF5ConnectsAKakelsFilePaneAgain(t *testing.T) {
	a, b := connectedWindows(t)
	bound(t, a, b)
	name := b.st.Windows[0].Name
	id, fm := filePaneOf(t, b, name, func(what string, ok func() bool) { t.Helper(); pumpBoth(t, a, b, what, ok) })
	w := b.machines.Get(name).Window
	if err := b.disconnect(name); err != nil {
		t.Fatal(err)
	}
	pumpBoth(t, a, b, "the files to go", func() bool { return !fm.live() && b.machines.Get(name).Window == nil })
	if fm.way.KeyFile != w.KeyFile || fm.way.Addr != w.Addr || fm.way.Via != w.Via {
		t.Fatalf("the way back is %+v, not that of %+v", fm.way, w)
	}
	pressF5(b, id)
	pumpBoth(t, a, b, "the files to come back", fm.live)
}

// F5 connects again to a kakel of the network, which is in no list of servers.
func TestF5ConnectsANetworkKakelsFilePaneAgain(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	server, _ := device(desk, "server")
	kakel := machines.NetID(server.ID)
	id, fm := filePaneOf(t, desk, kakel, func(what string, ok func() bool) { t.Helper(); waitAll(t, what, ok, srv, desk) })
	must(t, desk.disconnect(kakel))
	waitAll(t, "the files to go", func() bool { return !fm.live() && desk.machines.Get(kakel).Window == nil }, srv, desk)
	pressF5(desk, id)
	waitAll(t, "the files to come back", fm.live, srv, desk)
}
