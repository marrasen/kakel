package app

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/agent"
	"github.com/marrasen/kakel/grid"
	"github.com/marrasen/kakel/input"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// A window connected to another opens a terminal and runs a command on
// a server that window reaches, and a command on that window's own
// machine: the other window opens each in a pane of its own, and this
// one watches it.
func TestTerminalsAndCommandsOpenBeyondAWindow(t *testing.T) {
	_, conn, _ := tunnelApp(t)
	a, b := connectedWindows(t)
	a.machines.At("srv").Conn = conn
	win := b.st.Windows[0].Name
	far := machines.FarID(win, "srv")

	b.handle(OpenOn{Machine: far})
	pumpBoth(t, a, b, "the terminal on the server", func() bool { return len(b.st.Panes) == 2 && len(a.st.Panes) == 2 })
	if p := b.st.Panes[1]; p.Machine != win || p.On != "srv" || b.farHost[p.ID] != "srv" {
		t.Fatalf("here the pane is %+v", p)
	}
	if p := a.st.Panes[1]; p.Machine != "srv" {
		t.Fatalf("there the pane is %+v", p)
	}
	// Split beside it, a terminal opens where it runs.
	b.st.Focus = b.st.Panes[1].ID
	b.handle(SplitPane{})
	pumpBoth(t, a, b, "the split on the server", func() bool {
		return len(b.st.Panes) == 3 && len(a.st.Panes) == 3 && b.terminal(b.st.Panes[2].ID) != nil &&
			strings.Contains(b.terminal(b.st.Panes[2].ID).AllText(), "READY")
	})
	if p := b.st.Panes[2]; p.On != "srv" || a.st.Panes[2].Machine != "srv" {
		t.Fatalf("split, the pane is %+v here and %+v there", p, a.st.Panes[2])
	}
	b.handle(ClosePane{Pane: b.st.Panes[2].ID})
	a.handle(ClosePane{Pane: a.st.Panes[2].ID})
	pumpBoth(t, a, b, "the split closed", func() bool { return len(b.st.Panes) == 2 && len(a.st.Panes) == 2 })

	b.handle(RunCommand{Machine: far, Line: "echo ran-far"})
	pumpBoth(t, a, b, "the command on the server", func() bool {
		return len(b.st.Panes) == 3 && b.terminal(b.st.Panes[2].ID) != nil && strings.Contains(b.terminal(b.st.Panes[2].ID).AllText(), "ran-far")
	})
	if p := b.st.Panes[2]; !p.Command || p.On != "srv" || !slices.ContainsFunc(a.st.Panes, func(q Pane) bool { return q.Command && q.Machine == "srv" }) {
		t.Fatalf("the command's pane is %+v here, and there the panes are %+v", p, a.st.Panes)
	}

	b.handle(RunCommand{Machine: win, Line: echoCommand("ran-there")})
	pumpBoth(t, a, b, "the command on the window's machine", func() bool {
		return len(b.st.Panes) == 4 && b.terminal(b.st.Panes[3].ID) != nil && strings.Contains(b.terminal(b.st.Panes[3].ID).AllText(), "ran-there")
	})
	if p := b.st.Panes[3]; !p.Command || p.Machine != win || p.On != "" {
		t.Fatalf("the command's pane is %+v", p)
	}

	// A command that fails there says so here, with its status.
	b.handle(RunCommand{Machine: win, Line: falseCommand()})
	pumpBoth(t, a, b, "the failed command", func() bool {
		if len(b.st.Panes) != 5 {
			return false
		}
		tm := b.terminal(b.st.Panes[4].ID)
		return tm != nil && tm.Asking() == falseCommand()+" finished. Exit 1. Run it again?"
	})
	b.handle(ClosePane{Pane: b.st.Panes[4].ID})
	pumpBoth(t, a, b, "the failed command closed", func() bool { return len(b.st.Panes) == 4 })

	// A machine the other window has no connection to is refused there,
	// saying why in the pane here.
	b.handle(OpenOn{Machine: machines.FarID(win, "nowhere")})
	pumpBoth(t, a, b, "the refusal", func() bool {
		return len(b.st.Panes) == 5 && b.terminal(b.st.Panes[4].ID) != nil &&
			strings.Contains(b.terminal(b.st.Panes[4].ID).AllText(), "knows no machine called nowhere")
	})
	panes := len(a.st.Panes)

	// One it knows but is not connected to is refused as well, rather
	// than connected to, which would ask its questions over there; and
	// a kakel window beyond it is its own to open on.
	idle := a.machines.NewQuick("idle.example", false)
	beyond := a.machines.NewQuick("beyond.example:7777", true)
	for i, key := range []machines.ID{idle, beyond} {
		b.handle(OpenOn{Machine: machines.FarID(win, string(key))})
		pumpBoth(t, a, b, "the refusal of "+string(key), func() bool {
			n := len(b.st.Panes)
			return n == 5+i+1 && b.terminal(b.st.Panes[n-1].ID) != nil &&
				strings.Contains(b.terminal(b.st.Panes[n-1].ID).AllText(), "kakel:")
		})
	}
	if len(a.st.Panes) != panes || len(a.machines.Dialing()) != 0 {
		t.Fatalf("refused, the other window opened %+v and dials %v", a.st.Panes, a.machines.Dialing())
	}
}

// A tunnel through a window reaches what a server beyond it reaches,
// and what the window's own machine does; letting go of the window
// takes them along.
func TestATunnelGoesThroughAWindow(t *testing.T) {
	_, conn, echo := tunnelApp(t)
	a, b := connectedWindows(t)
	a.machines.At("srv").Conn = conn
	win := b.st.Windows[0].Name
	ping := func(id string) {
		t.Helper()
		c, err := net.Dial("tcp", b.tunnels[id].Forwarder().Addr())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		done := make(chan error, 1)
		go func() {
			if _, err := c.Write([]byte("ping")); err != nil {
				done <- err
				return
			}
			buf := make([]byte, 4)
			_, err := io.ReadFull(c, buf)
			if err == nil && !strings.EqualFold(string(buf), "ping") {
				err = fmt.Errorf("read back %q", buf)
			}
			done <- err
		}()
		pumpBoth(t, a, b, "the echo", func() bool {
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
				return true
			default:
				return false
			}
		})
	}
	for _, on := range []machines.ID{machines.FarID(win, "srv"), win} {
		if err := b.openTunnel(OpenTunnel{Machine: on, Tunnel: remote.Tunnel{Kind: remote.LocalForward, Listen: "127.0.0.1:0", Target: echo}}); err != nil {
			t.Fatal(err)
		}
		ping(b.st.Tunnels[len(b.st.Tunnels)-1].ID)
	}
	if err := b.openTunnel(OpenTunnel{Machine: win, Tunnel: remote.Tunnel{Kind: remote.RemoteForward, Listen: "127.0.0.1:0", Target: echo}, Sure: true}); err == nil {
		t.Fatal("a window listened for a tunnel from here")
	}
	// The window they go through shows them, whose, and from where.
	pumpBoth(t, a, b, "the tunnels shown there", func() bool {
		b.publish()
		a.publish()
		carried := a.st.Serving.Tunnels
		return len(carried) == 2 && carried[0].On == "srv" && carried[1].On == "this computer" &&
			carried[0].Label == b.st.Tunnels[0].Label && carried[0].Client != ""
	})
	if err := b.disconnectWindow(win); err != nil {
		t.Fatal(err)
	}
	pumpBoth(t, a, b, "the window to go", func() bool { return b.machines.Get(win).Window == nil })
	if len(b.st.Tunnels) != 0 || len(b.tunnels) != 0 {
		t.Fatalf("let go of, the window leaves tunnels %+v", b.st.Tunnels)
	}
	pumpBoth(t, a, b, "the tunnels gone there", func() bool { return len(a.st.Serving.Tunnels) == 0 })
}

// The connection log a window keeps for a server beyond it shows here,
// and follows what is written to it; one it keeps none of is refused.
func TestAFarMachinesLogShowsThroughItsWindow(t *testing.T) {
	_, conn, _ := tunnelApp(t)
	a, b := connectedWindows(t)
	a.machines.At("srv").Conn = conn
	logLine(a.account("srv"), "", "first line of srv")
	win := b.st.Windows[0].Name
	far := machines.FarID(win, "srv")
	// Asked twice before it lands, as a double click does: one pane.
	b.handle(ShowLog{Machine: far})
	b.handle(ShowLog{Machine: far})
	// A log's pane is read as its shell, which terminal leaves out.
	shows := func(pane, text string) func() bool {
		return func() bool {
			sh := b.shells.Get(pane)
			return sh != nil && strings.Contains(sh.T.AllText(), text)
		}
	}
	pumpBoth(t, a, b, "the log's pane", func() bool { return len(b.st.Panes) == 2 && len(b.farLogs) == 0 })
	log := b.st.Panes[1]
	if log.Kind != KindLog || log.Machine != win || log.On != "srv" {
		t.Fatalf("the log's pane is %+v", log)
	}
	pumpBoth(t, a, b, "the line so far", shows(log.ID, "first line of srv"))
	logLine(a.machines.Get("srv").Log, "", "a line written since")
	pumpBoth(t, a, b, "the line since", shows(log.ID, "a line written since"))
	// Asked again, it goes to the pane it has.
	b.handle(ShowLog{Machine: far})
	if len(b.st.Panes) != 2 || b.st.Focus != log.ID {
		t.Fatalf("asked again, the panes are %+v", b.st.Panes)
	}

	// Its window gone, the log's pane closes, as a log's does whose
	// reading has ended: there is no program in it to start again.
	defer func() {
		if err := b.disconnectWindow(win); err != nil {
			t.Fatal(err)
		}
		pumpBoth(t, a, b, "the log's pane to close", func() bool { return !b.has(log.ID) })
	}()

	// One it keeps no log of is refused, saying why.
	b.handle(ShowLog{Machine: machines.FarID(win, "nowhere")})
	pumpBoth(t, a, b, "the refusal", func() bool {
		return slices.ContainsFunc(b.st.Notices, func(n Notice) bool { return strings.Contains(n.Body, "keeps no connection log") })
	})
	if len(b.st.Panes) != 2 {
		t.Fatalf("refused, the panes are %+v", b.st.Panes)
	}
}

// A window asks another to close its connection to a server beyond it:
// that window says who asked, and what was open on the server ends
// here too. One it is not connected to is refused, saying why.
func TestAWindowDisconnectsAServerBeyondAnother(t *testing.T) {
	_, conn, _ := tunnelApp(t)
	a, b := connectedWindows(t)
	a.machines.At("srv").Conn = conn
	win := b.st.Windows[0].Name
	far := machines.FarID(win, "srv")
	b.handle(OpenOn{Machine: far})
	pumpBoth(t, a, b, "the terminal on the server", func() bool { return len(b.st.Panes) == 2 && len(a.st.Panes) == 2 })

	b.handle(Disconnect{Machine: far})
	pumpBoth(t, a, b, "the server let go of", func() bool {
		// Closed: the connection was made by another app here, which
		// hears it close; this one only holds it.
		return conn.Closed() && b.st.Panes[1].Ended &&
			slices.ContainsFunc(b.st.Notices, func(n Notice) bool { return n.Title == "Disconnected srv through "+b.machines.Name(win) })
	})
	if !slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return strings.HasSuffix(n.Title, " disconnected srv") }) {
		t.Fatalf("the other window said %+v", a.st.Notices)
	}
	if a.machines.Get("srv").Dropped {
		t.Fatal("let go of on purpose, the server is kept as dropped")
	}

	a.machines.At("srv").Conn = nil
	b.handle(Disconnect{Machine: far})
	pumpBoth(t, a, b, "the refusal", func() bool {
		return slices.ContainsFunc(b.st.Notices, func(n Notice) bool {
			return n.Title == "Couldn't disconnect srv through "+b.machines.Name(win) && strings.Contains(n.Body, "srv")
		})
	})
}

// asAgentBoth runs f as an agent's calls come, running both windows'
// sides until it is done: an agent working through b works in a too.
func asAgentBoth(t *testing.T, a, b *app, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	pumpBoth(t, a, b, "the agent's calls", func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
}

// An agent handed a pane that runs on a server beyond a window reads
// it, types into it, is told where it runs, and opens another there;
// one handed a pane on the window's own machine opens one there.
func TestAnAgentWorksInPanesThroughAWindow(t *testing.T) {
	_, conn, _ := tunnelApp(t)
	a, b := connectedWindows(t)
	a.machines.At("srv").Conn = conn
	win := b.st.Windows[0].Name
	b.handle(OpenOn{Machine: machines.FarID(win, "srv")})
	pumpBoth(t, a, b, "the terminal on the server", func() bool { return len(b.st.Panes) == 2 && len(a.st.Panes) == 2 })
	onWin, onFar := b.st.Panes[0].ID, b.st.Panes[1].ID
	pumpBoth(t, a, b, "the server's shell", func() bool { return strings.Contains(b.terminal(onFar).AllText(), "READY") })
	b.handle(SharePane{Pane: onWin})
	b.handle(SharePane{Pane: onFar})
	for _, p := range []string{onWin, onFar} {
		b.handle(SetAgentMay{Pane: p, May: settings.AgentMay{OpenMore: true, Restart: true}})
	}
	t.Cleanup(func() { b.dropAgents() })
	var c *agent.Client
	var sh agent.Share
	var err error
	asAgentBoth(t, a, b, func() {
		if c, err = agent.Dial(b.firstAgent().Code); err == nil {
			sh, err = c.Use(b.firstAgent().Code)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	byLabel := map[string]agent.Pane{}
	for _, p := range sh.Panes {
		byLabel[p.Label] = p
	}
	name := b.machines.Name(win)
	far, ok := byLabel["srv on srv through "+name]
	if !ok {
		t.Fatalf("the agent is told of %+v", sh.Panes)
	}

	// It types into the server's shell, which echoes, and reads it back.
	asAgentBoth(t, a, b, func() { err = c.Send(far.ID, "hello-far", []string{"Enter"}) })
	if err != nil {
		t.Fatal(err)
	}
	var look agent.Look
	pumpBoth(t, a, b, "the echo", func() bool { return strings.Contains(b.terminal(onFar).AllText(), "hello-far") })
	asAgentBoth(t, a, b, func() { look, err = c.Read(far.ID, 0) })
	if err != nil || !strings.Contains(look.Screen, "hello-far") {
		t.Fatalf("it read %q, %v", look.Screen, err)
	}

	// Ended, it starts again there, on the server.
	asAgentBoth(t, a, b, func() { err = c.Send(far.ID, "bye\n", nil) })
	if err != nil {
		t.Fatal(err)
	}
	pumpBoth(t, a, b, "the server's shell to end", func() bool { return b.terminal(onFar).Exited() })
	// The pane there that this one shows.
	thereID := ""
	for fid, pane := range b.machines.Get(win).Window.Bound {
		if pane == onFar {
			thereID = fid
		}
	}
	restarts := a.restarts[thereID]
	var again agent.Pane
	asAgentBoth(t, a, b, func() { again, err = c.Restart(far.ID) })
	if err != nil || again.Ended {
		t.Fatalf("restarted, it is %+v, %v", again, err)
	}
	// Started again in the same pane there, on the server.
	pumpBoth(t, a, b, "the server's shell again", func() bool {
		return !b.terminal(onFar).Exited() && a.restarts[thereID] > restarts
	})
	if thereID == "" || a.machineOf(thereID) != "srv" {
		t.Fatalf("this pane shows %q there, on %q", thereID, a.machineOf(thereID))
	}

	// It asks the user to type something there, and hears that they did.
	answered := make(chan bool, 1)
	go func() {
		ok, err := c.Secret(far.ID, "the sudo password", 10*time.Second)
		answered <- ok && err == nil
	}()
	pumpBoth(t, a, b, "the ask on the pane", func() bool { return b.terminal(onFar).AskedForASecret() })
	_, _ = b.terminal(onFar).HandleKey(input.Event{Kind: input.Text, Rune: 'Q', NormalText: true})
	_, _ = b.terminal(onFar).HandleKey(input.Event{Kind: input.KeyPress, Key: input.KeyEnter})
	var typed bool
	pumpBoth(t, a, b, "the answer", func() bool {
		select {
		case typed = <-answered:
			return true
		default:
			return false
		}
	})
	if !typed {
		t.Fatal("the user typed, and the agent was told they did not")
	}
	pumpBoth(t, a, b, "what was typed, on the server", func() bool { return strings.Contains(a.terminal(a.st.Panes[1].ID).AllText(), "Q") })

	// Another pane there, on the server, and on the window's machine.
	var opened agent.Pane
	asAgentBoth(t, a, b, func() { opened, err = c.Open(far.ID) })
	if err != nil || opened.Label != "srv 2 on srv through "+name {
		t.Fatalf("opened %+v, %v", opened, err)
	}
	if p := b.st.Panes[len(b.st.Panes)-1]; p.On != "srv" {
		t.Fatalf("the new pane is %+v here", p)
	}
	// The window takes the channel for it before it opens the shell, so
	// the pane can be here a moment before it is there.
	pumpBoth(t, a, b, "the new pane on the window", func() bool {
		return slices.ContainsFunc(a.st.Panes, func(q Pane) bool { return q.Machine == "srv" && q.ID != a.st.Panes[1].ID })
	})
	// The window's own pane is the other one shared. Its name is the
	// title its shell gave, once that has come: cmd.exe names itself by
	// its path, as it starts.
	i := slices.IndexFunc(sh.Panes, func(p agent.Pane) bool { return p.ID != far.ID && strings.HasSuffix(p.Label, " on "+name) })
	if i < 0 {
		t.Fatalf("the agent is told of %+v", sh.Panes)
	}
	own := sh.Panes[i]
	// What a command it typed on the window's machine printed.
	// Worked out by the shell, so only its output says out-42: a POSIX
	// shell's arithmetic, or cmd.exe's on Windows.
	sum := "echo out-$((6*7))"
	if runtime.GOOS == "windows" {
		sum = "set /a x=6*7 >nul & call echo out-%x%"
	}
	asAgentBoth(t, a, b, func() { err = c.Send(own.ID, sum, []string{"Enter"}) })
	if err != nil {
		t.Fatal(err)
	}
	// What the pane held, should the output not come: a watchdog may end
	// the test before a failure is reported.
	var seen atomic.Value
	late := time.AfterFunc(9*time.Second, func() {
		fmt.Fprintf(os.Stderr, "the window's pane holds %q\n", seen.Load())
	})
	pumpBoth(t, a, b, "the command's output", func() bool {
		text := b.terminal(onWin).AllText()
		seen.Store(text)
		return strings.Contains(text, "out-42")
	})
	late.Stop()
	asAgentBoth(t, a, b, func() { look, err = c.Output(own.ID, 0) })
	if err != nil || !strings.Contains(look.Screen, "out-42") {
		t.Fatalf("its output read %q, %v", look.Screen, err)
	}
	there := len(a.st.Panes)
	asAgentBoth(t, a, b, func() { opened, err = c.Open(own.ID) })
	if err != nil || opened.Label != name+" on "+name {
		t.Fatalf("opened on the window %+v, %v", opened, err)
	}
	if p := b.st.Panes[len(b.st.Panes)-1]; p.Machine != win || p.On != "" {
		t.Fatalf("the new pane is %+v here", p)
	}
	pumpBoth(t, a, b, "the new pane on the window's machine", func() bool { return len(a.st.Panes) > there })
	if len(a.st.Panes) != there+1 || a.st.Panes[there].Machine != machines.Local {
		t.Fatalf("the window's panes are %+v", a.st.Panes)
	}

	// The window let go of the server: an agent's restart is refused
	// there, as it would be here, rather than dialled.
	asAgentBoth(t, a, b, func() { err = c.Send(far.ID, "bye\n", nil) })
	if err != nil {
		t.Fatal(err)
	}
	pumpBoth(t, a, b, "the server's shell to end again", func() bool { return b.terminal(onFar).Exited() })
	a.machines.At("srv").Conn = nil
	asAgentBoth(t, a, b, func() { _, err = c.Restart(far.ID) })
	if err == nil {
		t.Fatal("restarted on a server the window has let go of")
	}
	if !slices.ContainsFunc(b.st.Notices, func(n Notice) bool { return strings.Contains(n.Body, "Reconnect to srv from that kakel first") }) || len(a.machines.Dialing()) != 0 {
		t.Fatalf("refused, it said %v, with notices %+v, and the window dials %v", err, b.st.Notices, a.machines.Dialing())
	}

	// Nor is a window of an older build, which asks with dial set.
	old := make(chan error, 1)
	go func() { old <- a.startAgainFor(serve.Attached{ID: thereID, Kind: "Terminal"}, true) }()
	var oldErr error
	pumpBoth(t, a, b, "the older window's restart", func() bool {
		select {
		case oldErr = <-old:
			return true
		default:
			return false
		}
	})
	if oldErr == nil || !strings.Contains(oldErr.Error(), "Reconnect to srv from that kakel first") || len(a.machines.Dialing()) != 0 {
		t.Fatalf("asked to dial by an older window, it said %v, and dials %v", oldErr, a.machines.Dialing())
	}

	// Nor does the user's own Reconnect dial there: it says to reconnect
	// from that window.
	notices := len(b.st.Notices)
	if err := b.startAgain(onFar); err != nil {
		t.Fatal(err)
	}
	pumpBoth(t, a, b, "the refusal of the user's reconnect", func() bool {
		return len(b.st.Notices) > notices && strings.Contains(b.st.Notices[len(b.st.Notices)-1].Body, "Reconnect to srv from that kakel first")
	})
	if len(a.machines.Dialing()) != 0 || !b.terminal(onFar).Exited() {
		t.Fatalf("the window dials %v, and the pane ended %v", a.machines.Dialing(), b.terminal(onFar).Exited())
	}
}

// A program another window ran that gave no exit status, as one killed
// by a signal, is said as having stopped, as that window says it; one
// that gave a status says that status.
func TestAnEndingFromAnotherWindowReadsAsItsOwn(t *testing.T) {
	if status, known := exitStatus(&serve.SignalError{Signal: "KILL"}, true); known {
		t.Fatalf("stopped by a signal, it reads as status %d", status)
	}
	if status, known := exitStatus(&serve.ExitError{Status: 3}, true); !known || status != 3 {
		t.Fatalf("with status 3, it reads as %d, %v", status, known)
	}
}

// The favourites a window saved on a server it is connected to reach
// the window connected to it, to offer under that server's heading.
func TestAWindowsSavedFoldersReachTheOther(t *testing.T) {
	_, conn, _ := tunnelApp(t)
	a, b := connectedWindows(t)
	book, err := remote.LoadBook(filepath.Join(testhome.Dir(t), "servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := book.Put(remote.Host{Name: "srv", Address: "srv.example"}, ""); err != nil {
		t.Fatal(err)
	}
	idsAsNames(t, book)
	a.book = book
	a.settings = mustSettings(t)
	if err := a.settings.PutFavourites([]settings.Favourite{{Machine: "srv", Path: "/var/log"}, {Path: "/here"}, {Machine: "srv", Path: "/srv/app"}}); err != nil {
		t.Fatal(err)
	}
	a.showFavourites()
	a.machines.At("srv").Conn = conn
	a.publish()
	pumpBoth(t, a, b, "the folders", func() bool {
		return len(b.st.Windows) == 1 && slices.Equal(b.st.Windows[0].Folders["srv"], []string{"/var/log", "/srv/app"})
	})
}

// A localhost link in a pane on a server beyond a window opens here,
// through a tunnel that window carries to the server.
func TestALocalhostLinkBeyondAWindowOpensThroughIt(t *testing.T) {
	_, conn, echo := tunnelApp(t)
	a, b := connectedWindows(t)
	a.machines.At("srv").Conn = conn
	win := b.st.Windows[0].Name
	far := machines.FarID(win, "srv")
	b.handle(OpenOn{Machine: far})
	pumpBoth(t, a, b, "the terminal on the server", func() bool { return len(b.st.Panes) == 2 })
	onFar := b.st.Panes[1].ID
	opened := make(chan string, 1)
	was := openInBrowser
	openInBrowser = func(at string) error { opened <- at; return nil }
	t.Cleanup(func() { openInBrowser = was })
	_, port, _ := strings.Cut(echo, ":")
	// As the pane's own link hook follows it, a click on the link.
	b.withLinks(screen.Hooks{}, onFar, win).Link("http://localhost:" + port + "/app")
	var got string
	pumpBoth(t, a, b, "the browser", func() bool {
		select {
		case got = <-opened:
			return true
		default:
			return false
		}
	})
	if len(b.st.Tunnels) != 1 || b.st.Tunnels[0].Machine != far || strings.Contains(got, ":"+port+"/") || !strings.HasSuffix(got, "/app") {
		t.Fatalf("opened %q over tunnels %+v", got, b.st.Tunnels)
	}
}

// What a connected window says of its tunnels is shown kept short: so
// many rows, each one line of plain words.
func TestATunnelsNoteIsShownPlainAndShort(t *testing.T) {
	a := &app{}
	c := &serve.Client{Name: "laptop", Addr: "10.0.0.2:5000"}
	a.serving.clients = []*serve.Client{c}
	notes := []serve.TunnelNote{{Host: "srv", Label: ":8080 →\n\x1b[31mdb:5432"}}
	for range mostCarried + 10 {
		notes = append(notes, serve.TunnelNote{Label: strings.Repeat("x", 500)})
	}
	a.clientsTunnels(c, notes)
	got := a.serving.carried[c]
	if len(got) != mostCarried || strings.ContainsAny(got[0].Label, "\n\x1b") || len([]rune(got[1].Label)) > 121 {
		t.Fatalf("kept %d, the first %q, the second %d long", len(got), got[0].Label, len([]rune(got[1].Label)))
	}
}

// Ctrl+click on a path in a pane on a server beyond a window looks for
// it on that server and opens it from there, as for a server of this
// window's own; not on the window's machine.
func TestAPathBeyondAWindowIsFoundOnItsServer(t *testing.T) {
	_, conn, _ := tunnelApp(t)
	a, b := connectedWindows(t)
	a.machines.At("srv").Conn = conn
	win := b.st.Windows[0].Name
	far := machines.FarID(win, "srv")
	b.handle(OpenOn{Machine: far})
	pumpBoth(t, a, b, "the terminal on the server", func() bool { return len(b.st.Panes) == 2 })
	onFar := b.st.Panes[1].ID
	// A short folder, so the path is one line of the screen: Windows's
	// test folders are long enough to wrap.
	short, err := os.MkdirTemp("", "k")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	file := filepath.Join(short, "notes.txt")
	if err := os.WriteFile(file, []byte("one\ntwo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The server's shell says back what it is sent: the path, on a line
	// of its own.
	term := b.terminal(onFar)
	term.Paste("\n" + file + "\n")
	var row int
	pumpBoth(t, a, b, "the path on the screen", func() bool {
		for i, line := range strings.Split(term.Text(), "\n") {
			if strings.HasPrefix(line, file) {
				row = i
				return true
			}
		}
		return false
	})
	click := func() {
		b.shells.Get(onFar).Drawn(func(*grid.Grid) {})
		_, _ = term.HandleMouse(input.MouseEvent{Kind: input.MousePress, Button: input.MouseLeft, Col: 2, Row: row, Mods: input.ModCtrl})
		_, _ = term.HandleMouse(input.MouseEvent{Kind: input.MouseRelease, Button: input.MouseLeft, Col: 2, Row: row, Mods: input.ModCtrl})
	}
	// Clicked until the path is known: the first look opens the files.
	pumpBoth(t, a, b, "the viewer", func() bool {
		click()
		for _, v := range b.st.Views {
			if v.Path == onServer(file) && strings.Count(string(v.Data), "\n") >= 2 {
				if v.machine != machines.FarID(win, "srv") {
					t.Fatalf("the file was read on %q, want srv through the window", v.machine)
				}
				return true
			}
		}
		return false
	})
	// Started again on the window's own machine, as a window of an older
	// build does, its paths are looked for there.
	b.onWindowsOwn(onFar)
	if got := *b.linksAt[onFar].Load(); got != win {
		t.Fatalf("moved, its paths are looked for on %q", got)
	}
}
