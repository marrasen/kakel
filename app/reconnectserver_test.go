package app

import (
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/internal/sshtest"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/screen"
)

// quickTunnelApp is the program side connected to the test server by a quick connection whose password was typed with
// its address, with a tunnel to an echo server open over it that connects automatically where auto says.
func quickTunnelApp(t *testing.T, auto bool) (a *app, s *sshtest.Server, name machines.ID) {
	t.Helper()
	testhome.New(t)
	t.Setenv("SSH_AUTH_SOCK", "")
	s = sshtest.New(t)
	host, port := s.Host()
	w := gunimtest.New(t, geom.Sz(400, 300), nil)
	a = newApp(w.Client(), screen.NewShells())
	a.ctx = t.Context()
	set, err := settingsIn(t)
	if err != nil {
		t.Fatal(err)
	}
	a.settings = set
	t.Cleanup(func() {
		a.stopRejoins()
		for id := range a.tunnels {
			_ = a.closeTunnel(id)
		}
		for _, id := range a.machines.Connected() {
			_ = a.machines.Get(id).Conn.Close()
		}
	})
	a.handle(ConnectTo{Target: "tester:" + sshtest.Password + "@" + net.JoinHostPort(host, strconv.Itoa(port)), Only: true, InPlace: true})
	waitFor(t, a, "the connection", func() bool {
		for _, q := range a.st.Asks {
			a.handle(AskAnswered{ID: q.ID, Yes: true})
		}
		return len(a.machines.Connected()) == 1
	})
	name = a.machines.Connected()[0]
	a.handle(AddTunnel{Machine: name, Auto: auto, Tunnel: remote.Tunnel{Kind: remote.LocalForward, Listen: "127.0.0.1:0", Target: echoServer(t)}})
	if !auto {
		a.handle(OpenSavedTunnel{Saved: a.st.SavedTunnels[0]})
	}
	if len(a.st.Tunnels) != 1 || !a.st.Tunnels[0].Live {
		t.Fatalf("the tunnels are %+v; notices %+v", a.st.Tunnels, a.st.Notices)
	}
	return a, s, name
}

// A server's connection that drops is made again by itself, with nothing asked, and its tunnel opens again in its row
// and carries again.
func TestATunnelsServerThatDroppedComesBackByItself(t *testing.T) {
	a, s, name := quickTunnelApp(t, true)
	id := a.st.Tunnels[0].ID
	a.handle(ShowTunnel{ID: id})
	pane := a.st.Tunnels[0].Pane
	for range 2 {
		s.CloseClients()
		waitFor(t, a, "the tunnel to wait", func() bool { return a.st.Tunnels[0].Reconnecting })
		if row := a.st.Tunnels[0]; row.Live || row.Note != "reconnecting" {
			t.Fatalf("waiting, the row is %+v", row)
		}
		waitFor(t, a, "the tunnel to open again", func() bool {
			if len(a.st.Asks) > 0 {
				t.Fatalf("it asks %+v", a.st.Asks)
			}
			return a.st.Tunnels[0].Live
		})
		if row := a.st.Tunnels[0]; len(a.st.Tunnels) != 1 || row.ID != id || row.Pane != pane || row.Reconnecting {
			t.Fatalf("open again, the rows are %+v", a.st.Tunnels)
		}
		if a.rejoins[name] != nil || a.machines.Get(name).Dropped {
			t.Fatal("connected, it is still taken as lost")
		}
		c, err := net.Dial("tcp", a.tunnels[id].Forwarder().Addr())
		if err != nil {
			t.Fatal(err)
		}
		if got := say(t, c, "hello"); got != "HELLO" {
			t.Fatalf("through the tunnel came %q", got)
		}
		_ = c.Close()
	}
	a.remove(pane)
}

// A server whose tunnels are opened by hand is not connected to again.
func TestAServerWithTunnelsOpenedByHandStaysDropped(t *testing.T) {
	a, s, name := quickTunnelApp(t, false)
	s.CloseClients()
	waitFor(t, a, "the drop", func() bool { return a.machines.Get(name).Dropped })
	if row := a.st.Tunnels[0]; row.Live || row.Reconnecting || row.Note != "stopped" || a.rejoins[name] != nil {
		t.Fatalf("dropped, the row is %+v and the rejoin %+v", row, a.rejoins[name])
	}
}

// Disconnected on purpose, a server stays so, and while it is tried again Disconnect, closing its tunnel, and the
// tunnel no longer connecting automatically each stop the tries.
func TestWhatStopsConnectingToAServerAgain(t *testing.T) {
	slowRejoins(t)
	t.Run("disconnected while connected", func(t *testing.T) {
		a, _, name := quickTunnelApp(t, true)
		a.handle(Disconnect{Machine: name})
		waitFor(t, a, "the connection to close", func() bool { return a.machines.Get(name).Conn == nil })
		if a.rejoins[name] != nil || len(a.st.Tunnels) != 0 {
			t.Fatalf("let go of, it is tried again, with %+v", a.st.Tunnels)
		}
	})
	for what, stop := range map[string]func(a *app, name machines.ID){
		"disconnect": func(a *app, name machines.ID) { a.handle(Disconnect{Machine: name}) },
		"clear":      func(a *app, name machines.ID) { a.handle(ClearMachine{ID: name}) },
		"close":      func(a *app, _ machines.ID) { a.handle(CloseTunnel{ID: a.st.Tunnels[0].ID}) },
		"by hand": func(a *app, name machines.ID) {
			a.handle(EditTunnel{Was: a.st.SavedTunnels[0], Machine: name, Tunnel: a.st.Tunnels[0].opened})
		},
	} {
		t.Run(what, func(t *testing.T) {
			a, s, name := quickTunnelApp(t, true)
			s.CloseClients()
			waitFor(t, a, "the tries", func() bool { return a.rejoins[name] != nil })
			a.handle(ClearFinished{})
			if len(a.st.Tunnels) != 1 || a.rejoins[name] == nil {
				t.Fatal("clearing what finished stopped the tries")
			}
			stop(a, name)
			if a.rejoins[name] != nil {
				t.Fatal("it is still tried")
			}
			if len(a.st.Tunnels) > 0 && (a.st.Tunnels[0].Reconnecting || a.st.Tunnels[0].Note != "stopped") {
				t.Fatalf("the row is %+v", a.st.Tunnels[0])
			}
		})
	}
}

// A sign-in only the user can answer stops the tries, saying so, and the tunnel opens once the user connects.
func TestAServerWhoseSignInAsksIsNotTriedFurther(t *testing.T) {
	a, s, name := quickTunnelApp(t, true)
	a.machines.SetQuickPassword(name, "")
	s.CloseClients()
	waitFor(t, a, "the tries to stop", func() bool {
		return len(a.st.Notices) > 0 && strings.HasPrefix(a.st.Notices[len(a.st.Notices)-1].Title, "Couldn't reconnect to ")
	})
	if row := a.st.Tunnels[0]; row.Reconnecting || row.Note != "stopped" || a.rejoins[name] != nil || len(a.st.Asks) != 0 {
		t.Fatalf("stopped, the row is %+v, with %+v asked", row, a.st.Asks)
	}
	a.machines.SetQuickPassword(name, sshtest.Password)
	a.handle(ConnectMachine{Machine: name})
	waitFor(t, a, "the tunnel", func() bool { return a.st.Tunnels[0].Live })
}

// A connection that goes silent, as when a VPN goes, is closed and made again.
func TestAServerThatStopsAnsweringIsConnectedToAgain(t *testing.T) {
	wasWait := pingWait
	pingWait = 0
	t.Cleanup(func() { pingWait = wasWait })
	a, _, name := quickTunnelApp(t, true)
	conn := a.machines.Get(name).Conn
	a.machines.At(name).Silent = true
	// No answer comes within pingWait
	a.unanswered(name, conn)
	waitFor(t, a, "another connection", func() bool {
		c := a.machines.Get(name).Conn
		return c != nil && c != conn && a.st.Tunnels[0].Live
	})
	if a.machines.Get(name).Silent {
		t.Fatal("the new connection is shown as not answering")
	}
}

// A server no longer in the list is not tried again.
func TestAServerTakenOffTheListIsNotTriedAgain(t *testing.T) {
	slowRejoins(t)
	a, _, name := quickTunnelApp(t, true)
	const gone = machines.ID("nowhere")
	a.machines.At(gone).Log = a.machines.Get(name).Log
	r := &rejoin{server: true, name: gone}
	a.rejoins[gone] = r
	a.tryRejoin(gone, r)
	if a.rejoins[gone] != nil {
		t.Fatal("it is still tried")
	}
}

// A server tried again before it lasted goes on at the pace it had, rather than at once each time.
func TestAServerThatKeepsDroppingIsTriedLessOften(t *testing.T) {
	slowRejoins(t)
	a, s, name := quickTunnelApp(t, true)
	a.rejoinTries[name] = 5
	s.CloseClients()
	waitFor(t, a, "the tries", func() bool { return a.rejoins[name] != nil })
	if got := a.rejoins[name].tries; got != 6 {
		t.Fatalf("after 5 tries and a drop at once, the next is number %d", got)
	}
	a.stopRejoins()
	a.st.Tunnels[0].Reconnecting = true
	a.reconnectServer(name, time.Hour)
	if got := a.rejoins[name].tries; got != 1 {
		t.Fatalf("after an hour connected, the next try is number %d", got)
	}
}

// The user's own connect takes the place of a try on its way.
func TestConnectingWhileAServerIsTriedAsksNothing(t *testing.T) {
	slowRejoins(t)
	a, s, name := quickTunnelApp(t, true)
	s.CloseClients()
	waitFor(t, a, "the tries", func() bool { return a.rejoins[name] != nil })
	a.tryRejoin(name, a.rejoins[name])
	if a.machines.Get(name).Dialing == nil {
		t.Fatal("no try is on its way")
	}
	a.handle(ConnectTo{Target: a.machines.Name(name), As: name, Only: true, InPlace: true})
	waitFor(t, a, "the tunnel", func() bool {
		if len(a.st.Asks) > 0 {
			t.Fatalf("it asks %+v", a.st.Asks)
		}
		return a.st.Tunnels[0].Live
	})
}

// A tunnel to a machine beyond a kakel opens over that machine as the kakel connects, not over the kakel's own.
func TestAnAutomaticTunnelBeyondAKakelOpensOverItsMachine(t *testing.T) {
	a, b := connectedWindows(t)
	name := b.st.Windows[0].Name
	set, err := settingsIn(t)
	if err != nil {
		t.Fatal(err)
	}
	b.settings = set
	far := machines.FarID(name, "inner")
	tun := remote.Tunnel{Kind: remote.LocalForward, Listen: "127.0.0.1:0", Target: "localhost:80"}
	b.handle(AddTunnel{Machine: far, Tunnel: tun, Auto: true})
	if len(b.st.Tunnels) != 1 {
		t.Fatalf("added, the tunnels are %+v; notices %+v", b.st.Tunnels, b.st.Notices)
	}
	if err := b.closeTunnel(b.st.Tunnels[0].ID); err != nil {
		t.Fatal(err)
	}
	b.openAutoTunnels(name)
	if len(b.st.Tunnels) != 1 || b.st.Tunnels[0].Machine != far {
		t.Fatalf("as the kakel connects, the tunnels are %+v; notices %+v", b.st.Tunnels, b.st.Notices)
	}
	// As the kakel drops and comes back, so does it, in its row
	id := b.st.Tunnels[0].ID
	dropAll(a)
	pumpBoth(t, a, b, "the tunnel to wait", func() bool { return b.st.Tunnels[0].Reconnecting })
	pumpBoth(t, a, b, "the tunnel to open again", func() bool { return b.st.Tunnels[0].Live })
	if len(b.st.Tunnels) != 1 || b.st.Tunnels[0].ID != id || b.st.Tunnels[0].Machine != far {
		t.Fatalf("back, the tunnels are %+v", b.st.Tunnels)
	}
	_ = b.closeTunnel(id)
}
