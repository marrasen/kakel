package app

import (
	"strings"
	"testing"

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

// A server that drops with its files in a pane is connected to again by itself, and its files open again.
func TestAFilePaneComesBackAfterItsServerDrops(t *testing.T) {
	a, s, name := quickTunnelApp(t, false)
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

// A server with its files in a pane that stops answering is connected to again, with no tunnel to need it.
func TestAFilePanesServerThatStopsAnsweringIsConnectedToAgain(t *testing.T) {
	wasWait := pingWait
	pingWait = 0
	t.Cleanup(func() { pingWait = wasWait })
	a, _, name := quickTunnelApp(t, false)
	_, fm := filePaneOf(t, a, name, func(what string, ok func() bool) { t.Helper(); waitFor(t, a, what, ok) })
	conn := a.machines.Get(name).Conn
	a.unanswered(name, conn)
	waitFor(t, a, "the files over another connection", func() bool {
		c := a.machines.Get(name).Conn
		return c != nil && c != conn && fm.live()
	})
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

// F5 while the next try is a while off connects at once, and closing the pane stops the tries.
func TestAWaitingFilePane(t *testing.T) {
	slowRejoins(t)
	a, s, name := quickTunnelApp(t, false)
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
	a.closePane(id)
	waitFor(t, a, "the tries to stop with the pane", func() bool { return a.rejoins[name] == nil })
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
