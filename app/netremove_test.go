package app

import (
	"testing"

	"github.com/marrasen/kakel/machines"
)

// A desktop removed from the network lets go of the server it had a
// window on: its shell there ends, saying why, with nothing to
// reconnect to, and the server lets go of the desktop.
func TestARemovedKakelEndsItsShellsOnTheOthers(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	server, _ := device(desk, "server")
	id := machines.NetID(server.ID)
	pane := ""
	if err := desk.openThen(id, Placement{}, func(p string, err error) {
		if err != nil {
			t.Errorf("open a shell on the server: %v", err)
		}
		pane = p
	}); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the shell on the server", func() bool { return pane != "" || t.Failed() }, srv, desk)
	if t.Failed() {
		t.FailNow()
	}
	why := "This kakel was removed from " + netName(desk.net.info) + ", so it may not reach " + desk.machines.Name(id) + " any more."
	desk.netRemoved(desk.net.m)
	waitAll(t, "the shell on the server to end, saying why", func() bool {
		tm := desk.terminal(pane)
		return tm != nil && desk.paneNamed(pane).Ended && tm.Asking() == why
	}, srv, desk)
	// The window is let go of at once; its entry goes as its end is
	// heard, which may come after the pane says why.
	waitAll(t, "the window on the server to close", func() bool { return desk.machines.Get(id).Window == nil }, srv, desk)
	waitAll(t, "the server to let go of the desktop", func() bool { return len(srv.serving.clients) == 0 }, srv, desk)
}

// A pane on a kakel that ended before that kakel was removed, offering
// Reconnect, says the kakel was removed in its place, as Reconnect
// would only fail now.
func TestAPaneEndedBeforeARemovalSaysSo(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	server, _ := device(desk, "server")
	id := machines.NetID(server.ID)
	pane := ""
	if err := desk.openThen(id, Placement{}, func(p string, err error) {
		if err != nil {
			t.Errorf("open a shell on the server: %v", err)
		}
		pane = p
	}); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the shell on the server", func() bool { return pane != "" || t.Failed() }, srv, desk)
	if t.Failed() {
		t.FailNow()
	}
	if err := desk.disconnect(id); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the shell on the server to end", func() bool {
		tm := desk.terminal(pane)
		return tm != nil && desk.paneNamed(pane).Ended && tm.Asking() != ""
	}, srv, desk)
	why := "Server was removed from " + netName(desk.net.info) + "."
	desk.netLetGo(server.ID, why)
	waitAll(t, "the ended shell to say the server was removed", func() bool {
		tm := desk.terminal(pane)
		return tm != nil && tm.Asking() == why
	}, srv, desk)
}
