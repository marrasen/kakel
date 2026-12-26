package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/tunnel"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/internal/sshtest"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// passwordOnly answers the test server's password, and trusts it.
type passwordOnly struct{}

func (passwordOnly) Passphrase(context.Context, remote.LockedKey) (string, error) {
	return "", errDeclined
}
func (passwordOnly) Password(context.Context, string, string) (string, error) {
	return sshtest.Password, nil
}
func (passwordOnly) Question(context.Context, remote.Question) ([]string, error) {
	return nil, errDeclined
}
func (passwordOnly) TrustHostKey(context.Context, remote.HostKey) (bool, error) { return true, nil }
func (passwordOnly) Notice(context.Context, remote.Notice)                      {}

// tunnelApp is the program side, connected to the test server as
// "srv", with an echo server for tunnels to reach.
func tunnelApp(t *testing.T) (a *app, conn *remote.Conn, echo string) {
	t.Helper()
	s := sshtest.New(t)
	host, port := s.Host()
	conn, err := remote.Connect(t.Context(), remote.Config{
		Host: host, Port: port, User: "tester", Ask: passwordOnly{},
		HostKeyCallback: ssh.FixedHostKey(s.HostKey()), NoAgent: true, NoIdentities: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	w := gunimtest.New(t, geom.Sz(400, 300), nil)
	a = newApp(w.Client(), screen.NewShells())
	a.ctx = t.Context()
	a.machines.At("srv").Conn = conn
	t.Cleanup(func() {
		for id := range a.tunnels {
			_ = a.closeTunnel(id)
		}
	})
	return a, conn, echoServer(t)
}

// echoServer sends back what it is sent, in upper case.
func echoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				buf := make([]byte, 256)
				for {
					n, err := c.Read(buf)
					if n > 0 {
						_, _ = c.Write([]byte(strings.ToUpper(string(buf[:n]))))
					}
					if err != nil {
						return
					}
				}
			}()
		}
	}()
	return ln.Addr().String()
}

// waitFor runs what the app's goroutines send it until ok, as its loop
// would, and fails after twenty seconds, as a machine building
// other tests' programs meanwhile is slow.
func waitFor(t *testing.T, a *app, what string, ok func() bool) {
	t.Helper()
	defer stuckAfter(what, 30*time.Second)()
	deadline := time.After(20 * time.Second)
	for !ok() {
		select {
		case f := <-a.events:
			f()
		case <-time.After(10 * time.Millisecond):
		case <-deadline:
			t.Fatalf("waited twenty seconds for %s", what)
		}
	}
}

// stuckAfter ends the test run when a wait is still going after d, and
// prints every goroutine's stack. A check that blocks never gets back
// to the wait's own deadline, and the run would hang until go test's
// timeout. Calling what it returns calls this off.
func stuckAfter(what string, d time.Duration) (stop func() bool) {
	return time.AfterFunc(d, func() {
		stacks := make([]byte, 1<<20)
		stacks = stacks[:runtime.Stack(stacks, true)]
		panic(fmt.Sprintf("the wait for %s is stuck after %s\n\n%s", what, d, stacks))
	}).Stop
}

// say writes what down c and reads the answer.
func say(t *testing.T, c net.Conn, what string) string {
	t.Helper()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write([]byte(what)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(what))
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatal(err)
	}
	return string(buf)
}

func TestATunnelCarriesBytesAndItsRowSaysSo(t *testing.T) {
	a, _, echo := tunnelApp(t)
	a.handle(OpenTunnel{Machine: "srv", Tunnel: remote.Tunnel{Kind: remote.LocalForward, Listen: "127.0.0.1:0", Target: echo}})
	if len(a.st.Tunnels) != 1 {
		t.Fatalf("after opening one, the rows are %+v", a.st.Tunnels)
	}
	row := a.st.Tunnels[0]
	if !row.Live || row.Machine != "srv" || !strings.HasPrefix(row.Label, ":") || !strings.HasSuffix(row.Label, echo) {
		t.Fatalf("the row is %+v", row)
	}
	c, err := net.Dial("tcp", a.tunnels[row.ID].Forwarder().Addr())
	if err != nil {
		t.Fatal(err)
	}
	if got := say(t, c, "hello"); got != "HELLO" {
		t.Fatalf("through the tunnel came %q", got)
	}
	waitFor(t, a, "the row to count the stream", func() bool {
		return strings.HasPrefix(a.st.Tunnels[0].Note, "1 stream · ")
	})
	_ = c.Close()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.HasPrefix(a.st.Tunnels[0].Note, "idle · ") {
		if time.Now().After(deadline) {
			t.Fatalf("five seconds after the stream closed, the row says %q and the tunnel counts %d streams; notices %+v", a.st.Tunnels[0].Note, a.tunnels[row.ID].Forwarder().Streams(), a.st.Notices)
		}
		select {
		case f := <-a.events:
			f()
		case <-time.After(10 * time.Millisecond):
		}
	}

	addr := a.tunnels[row.ID].Forwarder().Addr()
	a.handle(CloseTunnel{ID: row.ID})
	if len(a.st.Tunnels) != 0 || len(a.tunnels) != 0 {
		t.Fatalf("closed, the tunnel is still listed: %+v", a.st.Tunnels)
	}
	if c, err := net.Dial("tcp", addr); err == nil {
		_ = c.Close()
		t.Fatalf("closed, the tunnel still accepts on %s", addr)
	}
}

func TestATunnelOpenToTheNetworkIsAskedAboutFirst(t *testing.T) {
	a, _, echo := tunnelApp(t)
	// Answered no: a yes would listen on every address of this machine,
	// and Windows asks its user whether the tests may.
	a.handle(OpenTunnel{Machine: "srv", Tunnel: remote.Tunnel{Kind: remote.LocalForward, Listen: "0.0.0.0:0", Target: echo}})
	waitFor(t, a, "the question", func() bool { return len(a.st.Asks) == 1 })
	q := a.st.Asks[0]
	if !q.Danger || q.Yes != "Open" {
		t.Fatalf("the question is %+v, want a danger button saying Open", q)
	}
	a.handle(AskAnswered{ID: q.ID})
	waitFor(t, a, "the question to go", func() bool { return len(a.st.Asks) == 0 })
	if len(a.st.Tunnels) != 0 {
		t.Fatalf("answered no, a tunnel opened: %+v", a.st.Tunnels)
	}

	// A remote one is asked about too, since the server picks where it
	// listens. The test server only notes the port, so this one is
	// answered yes.
	a.handle(OpenTunnel{Machine: "srv", Tunnel: remote.Tunnel{Kind: remote.RemoteForward, Listen: "0.0.0.0:0", Target: echo}})
	waitFor(t, a, "the second question", func() bool { return len(a.st.Asks) == 1 })
	if len(a.st.Tunnels) != 0 {
		t.Fatalf("before the answer, a tunnel opened: %+v", a.st.Tunnels)
	}
	a.handle(AskAnswered{ID: a.st.Asks[0].ID, Yes: true})
	waitFor(t, a, "the tunnel", func() bool { return len(a.st.Tunnels) == 1 })
}

func TestATunnelStopsWithItsConnectionAndStaysUntilCleared(t *testing.T) {
	a, conn, echo := tunnelApp(t)
	a.handle(OpenTunnel{Machine: "srv", Tunnel: remote.Tunnel{Kind: remote.LocalForward, Listen: "127.0.0.1:0", Target: echo}})
	id := a.st.Tunnels[0].ID
	_ = conn.Close()
	if err := a.tunnelsDiedOn("srv", false); err != nil {
		t.Fatalf("closing the tunnels said %v", err)
	}
	if row := a.st.Tunnels[0]; row.Live || row.Note != "stopped" {
		t.Fatalf("with its connection gone, the row is %+v", row)
	}
	a.handle(ShowTunnel{ID: id})
	pane := a.st.Tunnels[0].Pane
	if pane == "" || a.st.Focus != pane {
		t.Fatalf("shown, the stopped tunnel has pane %q and the focus is on %q", pane, a.st.Focus)
	}
	a.handle(CloseTunnel{ID: id})
	if len(a.st.Tunnels) != 0 {
		t.Fatalf("cleared, the row stays: %+v", a.st.Tunnels)
	}
	a.remove(pane)
}

func TestATunnelGoesWithAConnectionLetGoOfOnPurpose(t *testing.T) {
	a, conn, echo := tunnelApp(t)
	a.handle(OpenTunnel{Machine: "srv", Tunnel: remote.Tunnel{Kind: remote.LocalForward, Listen: "127.0.0.1:0", Target: echo}})
	addr := a.tunnels[a.st.Tunnels[0].ID].Forwarder().Addr()
	_ = conn.Close()
	if err := a.tunnelsDiedOn("srv", true); err != nil {
		t.Fatalf("closing the tunnels said %v", err)
	}
	if len(a.st.Tunnels) != 0 || len(a.tunnels) != 0 {
		t.Fatalf("let go of, the tunnel is still listed: %+v", a.st.Tunnels)
	}
	if c, err := net.Dial("tcp", addr); err == nil {
		_ = c.Close()
		t.Fatalf("let go of, the tunnel still accepts on %s", addr)
	}
}

func TestWatchingATunnelWritesItsTrafficDown(t *testing.T) {
	a, _, echo := tunnelApp(t)
	a.handle(OpenTunnel{Machine: "srv", Tunnel: remote.Tunnel{Kind: remote.LocalForward, Listen: "127.0.0.1:0", Target: echo}})
	id := a.st.Tunnels[0].ID
	open := a.tunnels[id]
	c, err := net.Dial("tcp", open.Forwarder().Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	say(t, c, "quiet")
	before := open.Account().Held()
	a.handle(WatchTunnel{ID: id, On: true})
	if !a.st.Tunnels[0].Watching {
		t.Fatal("watching, the row says it is not")
	}
	say(t, c, "loud")
	// The line saying watching began, then a chunk each way, a line
	// each: its heading, and what it held.
	if got := open.Account().Held() - before; got != 5 {
		t.Fatalf("watching, %d entries were written, want 5", got)
	}
	held := open.Account().Held()
	a.handle(WatchTunnel{ID: id})
	say(t, c, "quiet again")
	if got := open.Account().Held() - held; got != 1 {
		t.Fatalf("after stopping, %d entries were written, want only the one saying so", got)
	}
}

func TestOpeningASavedTunnelLeavesTheListInItsOrder(t *testing.T) {
	a, _, echo := tunnelApp(t)
	set, err := settings.Load(testhome.Dir(t) + "/settings.json")
	if err != nil {
		t.Fatal(err)
	}
	a.settings = set
	first := tunnel.Saved("srv", "", remote.Tunnel{Kind: remote.LocalForward, Listen: "127.0.0.1:0", Target: echo})
	second := tunnel.Saved("srv", "", remote.Tunnel{Kind: remote.LocalForward, Listen: "127.0.0.1:0", Target: "127.0.0.1:1"})
	for _, s := range []settings.SavedTunnel{second, first} {
		if err := set.KeepTunnel(s, mostSavedTunnels); err != nil {
			t.Fatal(err)
		}
	}
	a.handle(OpenSavedTunnel{Saved: second})
	if len(a.st.Tunnels) != 1 {
		t.Fatalf("opened, the tunnels are %+v", a.st.Tunnels)
	}
	if got := set.Tunnels(); len(got) != 2 || !got[0].Same(first) {
		t.Fatalf("opened, the saved list is %+v", got)
	}
}

// A tunnel added is saved. Left to be opened by hand, it waits; to
// connect automatically, it opens at once with its machine connected,
// and again as the machine connects.
func TestATunnelAddedOpensAsItSays(t *testing.T) {
	a, _, echo := tunnelApp(t)
	set, err := settingsIn(t)
	if err != nil {
		t.Fatal(err)
	}
	a.settings = set
	byHand := remote.Tunnel{Kind: remote.LocalForward, Listen: "127.0.0.1:0", Target: echo}
	a.handle(AddTunnel{Machine: "srv", Tunnel: byHand})
	if len(a.st.SavedTunnels) != 1 || a.st.SavedTunnels[0].Auto || len(a.st.Tunnels) != 0 {
		t.Fatalf("added by hand: saved %+v, open %+v; notices %+v", a.st.SavedTunnels, a.st.Tunnels, a.st.Notices)
	}
	a.handle(EditTunnel{Was: a.st.SavedTunnels[0], Machine: "srv", Tunnel: byHand, Auto: true})
	if len(a.st.SavedTunnels) != 1 || !a.st.SavedTunnels[0].Auto || len(a.st.Tunnels) != 0 {
		t.Fatalf("made automatic: saved %+v, open %+v", a.st.SavedTunnels, a.st.Tunnels)
	}
	// As srv connects, it opens.
	a.openAutoTunnels("srv")
	if len(a.st.Tunnels) != 1 || !a.st.Tunnels[0].Live {
		t.Fatalf("srv connected, the tunnels open are %+v; notices %+v", a.st.Tunnels, a.st.Notices)
	}
	// Connecting again opens no second one.
	a.openAutoTunnels("srv")
	if len(a.st.Tunnels) != 1 {
		t.Fatalf("connected again, the tunnels open are %+v", a.st.Tunnels)
	}
}

// An open tunnel edited to reach elsewhere is saved so, and opens again
// as it is now.
func TestAnOpenTunnelEditedOpensAgain(t *testing.T) {
	a, _, echo := tunnelApp(t)
	set, err := settingsIn(t)
	if err != nil {
		t.Fatal(err)
	}
	a.settings = set
	was := remote.Tunnel{Kind: remote.LocalForward, Listen: "127.0.0.1:0", Target: echo}
	a.handle(AddTunnel{Machine: "srv", Tunnel: was, Auto: true})
	if len(a.st.Tunnels) != 1 || !a.st.Tunnels[0].Live {
		t.Fatalf("added to connect automatically, the tunnels open are %+v; notices %+v", a.st.Tunnels, a.st.Notices)
	}
	other := echoServer(t)
	now := was
	now.Target = other
	a.handle(EditTunnel{Was: a.st.SavedTunnels[0], Machine: "srv", Tunnel: now, Auto: true})
	if len(a.st.SavedTunnels) != 1 || a.st.SavedTunnels[0].Target != other {
		t.Fatalf("edited, the saved tunnels are %+v", a.st.SavedTunnels)
	}
	live := slices.IndexFunc(a.st.Tunnels, func(t Tunnel) bool { return t.Live })
	if live < 0 || a.st.Tunnels[live].As.Target != other {
		t.Fatalf("edited, the tunnels open are %+v", a.st.Tunnels)
	}
}

// A tunnel's name is saved, and shown on it while it is open. Renamed
// while open, it takes the new name in place, without opening again.
func TestATunnelIsCalledByItsName(t *testing.T) {
	a, _, echo := tunnelApp(t)
	set, err := settingsIn(t)
	if err != nil {
		t.Fatal(err)
	}
	a.settings = set
	tun := remote.Tunnel{Kind: remote.LocalForward, Listen: "127.0.0.1:0", Target: echo}
	a.handle(AddTunnel{Machine: "srv", Tunnel: tun, Auto: true, Name: "Echo"})
	if len(a.st.SavedTunnels) != 1 || a.st.SavedTunnels[0].Name != "Echo" {
		t.Fatalf("added, the saved tunnels are %+v", a.st.SavedTunnels)
	}
	if len(a.st.Tunnels) != 1 || a.st.Tunnels[0].Called() != "Echo" {
		t.Fatalf("opened, the tunnels are %+v; notices %+v", a.st.Tunnels, a.st.Notices)
	}
	id := a.st.Tunnels[0].ID
	a.handle(EditTunnel{Was: a.st.SavedTunnels[0], Machine: "srv", Tunnel: tun, Auto: true, Name: "Echo server"})
	if got := set.Tunnels(); len(got) != 1 || got[0].Name != "Echo server" {
		t.Fatalf("renamed, the saved list is %+v", got)
	}
	if len(a.st.Tunnels) != 1 || a.st.Tunnels[0].ID != id || a.st.Tunnels[0].Called() != "Echo server" {
		t.Fatalf("renamed while open, the tunnels are %+v", a.st.Tunnels)
	}
	// Renamed to nothing, it is called by its ports.
	a.handle(EditTunnel{Was: a.st.SavedTunnels[0], Machine: "srv", Tunnel: tun, Auto: true})
	if got := a.st.Tunnels[0]; got.Called() != got.Label {
		t.Fatalf("with no name, the tunnel is called %q, not %q", got.Called(), got.Label)
	}
}

// A tunnel asked to be saved that could not be is not opened.
func TestATunnelThatCannotBeSavedIsNotOpened(t *testing.T) {
	a, _, echo := tunnelApp(t)
	a.settings = settings.Unusable(errors.New("the settings file is unreadable"))
	a.handle(OpenTunnel{Machine: "srv", Tunnel: remote.Tunnel{Kind: remote.LocalForward, Listen: "127.0.0.1:0", Target: echo}, Keep: true})
	if len(a.st.Tunnels) != 0 {
		t.Fatalf("the tunnel opened: %+v", a.st.Tunnels)
	}
	if n := a.st.Notices; len(n) != 1 || n[0].Title != "Couldn't open the tunnel" || !strings.Contains(n[0].Body, "unreadable") {
		t.Fatalf("the notices are %+v", n)
	}
}
