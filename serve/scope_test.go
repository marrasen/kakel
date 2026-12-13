package serve

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/session"
	"golang.org/x/crypto/ssh"
)

// typedInto is an echo pane that remembers what reached it.
type typedInto struct {
	*echoSession
	mu  sync.Mutex
	got strings.Builder
}

func (s *typedInto) Write(p []byte) (int, error) {
	s.mu.Lock()
	s.got.Write(p)
	s.mu.Unlock()
	return s.echoSession.Write(p)
}

func (s *typedInto) typed() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.got.String()
}

// scoped is a window serving three panes, p1 and p2 in one window of its
// own and p3 in another, to a client held to a scope, and what the
// window was asked for.
type scoped struct {
	srv *Server
	w   *Window
	// client is the client as the server knows it.
	client *Client

	mu    sync.Mutex
	panes map[string][]*typedInto
	// asked counts every call the window got that a scoped client must
	// never cause, by name.
	asked map[string]int
}

func (sc *scoped) pane(t *testing.T, id string) *typedInto {
	t.Helper()
	sc.mu.Lock()
	defer sc.mu.Unlock()
	got := sc.panes[id]
	if len(got) == 0 {
		t.Fatalf("pane %s was never attached to", id)
	}
	return got[len(got)-1]
}

func (sc *scoped) ask(what string) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.asked[what]++
}

func (sc *scoped) askedFor() map[string]int {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	out := map[string]int{}
	for k, v := range sc.asked {
		out[k] = v
	}
	return out
}

// serveScoped starts a window serving p1, p2 and p3, every feature on,
// to a client held to first.
func serveScoped(t *testing.T, first *Scope) *scoped {
	t.Helper()
	sc := &scoped{panes: map[string][]*typedInto{}, asked: map[string]int{}}
	snap := Snapshot{Window: "kakel", Run: "r1", Open: []Open{
		{ID: "p1", Host: "Local", Kind: "terminal", Label: "one", Shell: true, Cols: 80, Rows: 24},
		{ID: "p2", Host: "Local", Kind: "terminal", Label: "two", Shell: true, Cols: 80, Rows: 24},
		{ID: "p3", Host: "Local", Kind: "terminal", Label: "secret", Shell: true, Cols: 80, Rows: 24},
	}, Machines: []Machine{{Key: "m1", Name: "server"}}, Folders: map[string][]string{"m1": {"/home"}}}
	joined := make(chan *Client, 1)
	refuse := errors.New("asked")
	srv, w := takenOverServing(t, Config{
		Opens: func() Snapshot { return snap },
		Attach: func(want Attached, cols, rows int) (session.Session, error) {
			sc.mu.Lock()
			defer sc.mu.Unlock()
			p := &typedInto{echoSession: newEchoSession(cols, rows)}
			sc.panes[want.ID] = append(sc.panes[want.ID], p)
			return p, nil
		},
		Open: func(c, r int) (session.Session, Attached, error) {
			sc.ask("Open")
			return newEchoSession(c, r), Attached{ID: "new"}, nil
		},
		OpenOn: func(host, command, dir string, c, r int) (session.Session, Attached, error) {
			sc.ask("OpenOn")
			return newEchoSession(c, r), Attached{ID: "new"}, nil
		},
		OpenIn: func(host, command, dir string, c, r int) (session.Session, Attached, error) {
			sc.ask("OpenIn")
			return newEchoSession(c, r), Attached{ID: "new"}, nil
		},
		CloseOpened: func(Attached) error { sc.ask("CloseOpened"); return nil },
		StartAgain:  func(Attached, bool) error { sc.ask("StartAgain"); return nil },
		Disconnect:  func(*Client, string) error { sc.ask("Disconnect"); return nil },
		Tunnels:     func(*Client, []TunnelNote) { sc.ask("Tunnels") },
		Dial: func(context.Context, string, string) (net.Conn, error) {
			sc.ask("Dial")
			return nil, refuse
		},
		DialAs: func(context.Context, *Client, string) (net.Conn, error) {
			sc.ask("DialAs")
			return nil, refuse
		},
		Log: func(string) (session.Session, error) {
			sc.ask("Log")
			return newEchoSession(80, 24), nil
		},
		Files: func(context.Context, string, io.ReadWriteCloser) error {
			sc.ask("Files")
			return nil
		},
		Image:    func([]byte) error { sc.ask("Image"); return nil },
		ScopeFor: func(*Client) *Scope { return first },
		OnJoin:   func(c *Client) { joined <- c },
	})
	sc.srv, sc.w = srv, w
	select {
	case sc.client = <-joined:
	case <-time.After(5 * time.Second):
		t.Fatal("the client never joined")
	}
	select {
	case <-w.Listed():
	case <-time.After(5 * time.Second):
		t.Fatal("never listed")
	}
	return sc
}

// listedIDs is what the client was last told is open.
func listedIDs(w *Window) string {
	var ids []string
	for _, o := range w.Opens() {
		ids = append(ids, o.ID)
	}
	return strings.Join(ids, ",")
}

// waitListed waits for the client to be told want is open.
func waitListed(t *testing.T, w *Window, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for listedIDs(w) != want {
		if time.Now().After(deadline) {
			t.Fatalf("listed %q, want %q", listedIDs(w), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAScopedClientSeesOnlyItsPanes(t *testing.T) {
	sc := serveScoped(t, &Scope{Panes: []string{"p1", "p2"}, Type: true})
	if got := listedIDs(sc.w); got != "p1,p2" {
		t.Fatalf("listed %q, want p1,p2", got)
	}
	if len(sc.w.Machines()) != 0 || len(sc.w.Folders()) != 0 {
		t.Fatalf("a scoped client saw machines %v and folders %v", sc.w.Machines(), sc.w.Folders())
	}
	if sc.w.WatchOnly() {
		t.Fatal("a client that may type was told it may only watch")
	}
	if sc.w.Run() != "r1" {
		t.Fatalf("run %q, want r1", sc.w.Run())
	}
	// Never told it reaches everything: not at first, and not when what
	// is open changes.
	if sc.w.Whole() {
		t.Fatal("a scoped client was told it reaches everything")
	}
	sc.srv.Publish(Snapshot{Window: "kakel", Run: "r1", Open: []Open{
		{ID: "p1", Host: "Local", Kind: "terminal", Label: "one", Shell: true, Cols: 80, Rows: 24},
	}})
	waitListed(t, sc.w, "p1")
	if sc.w.Whole() {
		t.Fatal("published to, a scoped client was told it reaches everything")
	}
}

func TestAnUnscopedClientSeesEverything(t *testing.T) {
	sc := serveScoped(t, nil)
	if got := listedIDs(sc.w); got != "p1,p2,p3" {
		t.Fatalf("listed %q, want p1,p2,p3", got)
	}
	if len(sc.w.Machines()) != 1 || len(sc.w.Folders()) != 1 {
		t.Fatalf("machines %v and folders %v, want one of each", sc.w.Machines(), sc.w.Folders())
	}
	if sc.w.WatchOnly() {
		t.Fatal("an unscoped client was told it may only watch")
	}
	if sc.client.Scope() != nil {
		t.Fatalf("scope %+v, want none", sc.client.Scope())
	}
	if !sc.w.Whole() {
		t.Fatal("an unscoped client was not told it reaches everything")
	}
	// Today's remote access: a new shell, and the rest, still work.
	s, err := sc.w.Open(80, 24, nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	read(t, s, "started at 80x24")
	if err := sc.w.StartAgain(Attached{ID: "p1"}); err != nil {
		t.Fatalf("start again: %v", err)
	}
	// And it cannot be scoped after the fact.
	if sc.srv.SetScope(sc.client, &Scope{Panes: []string{"p1"}}) {
		t.Fatal("an unscoped client was given a scope")
	}
	if got := listedIDs(sc.w); got != "p1,p2,p3" {
		t.Fatalf("listed %q after a refused scope, want p1,p2,p3", got)
	}
	sc.srv.Publish(Snapshot{Window: "kakel", Run: "r1", Open: []Open{
		{ID: "p1", Host: "Local", Kind: "terminal", Label: "one", Shell: true, Cols: 80, Rows: 24},
	}})
	waitListed(t, sc.w, "p1")
	if !sc.w.Whole() {
		t.Fatal("published to, an unscoped client was not told it reaches everything")
	}
}

func TestAScopedClientIsRefusedEverythingElse(t *testing.T) {
	sc := serveScoped(t, &Scope{Panes: []string{"p1", "p2"}, Type: true})
	w := sc.w

	// The pane outside, asked for straight by ID, both ways.
	outside := Open{ID: "p3", Host: "Local", Kind: "terminal"}
	refused := func(what string, err error) {
		t.Helper()
		if err == nil {
			t.Errorf("%s: not refused", what)
		}
	}
	_, err := w.Attach(outside, 80, 24)
	refused("attach to p3", err)
	_, err = w.AttachIn(outside, 80, 24)
	refused("attach in to p3", err)

	_, err = w.Open(80, 24, nil)
	refused("open", err)
	_, err = w.OpenOn("m1", "", "", 80, 24, nil)
	refused("open on", err)
	_, err = w.OpenIn("", "", "/home", 80, 24, nil)
	refused("open in", err)
	_, err = w.Files()
	refused("files", err)
	_, err = w.FilesOn("m1")
	refused("files on", err)
	_, err = w.OpenLog("m1")
	refused("log", err)
	refused("image", w.SendImage([]byte("\x89PNG")))
	refused("start again", w.StartAgain(Attached{ID: "p1", Host: "Local", Kind: "terminal"}))
	refused("start again connected", w.StartAgainConnected(Attached{ID: "p1", Host: "Local", Kind: "terminal"}))
	refused("disconnect", w.DisconnectOn("m1"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = w.DialOn(ctx, "m1", "127.0.0.1:22")
	refused("dial", err)
	_, err = w.DialPort(ctx, "T3 Code", "")
	refused("a port", err)
	// Plain ssh's tunnel, direct-tcpip.
	_, err = w.client.Dial("tcp", "127.0.0.1:22")
	refused("direct-tcpip", err)
	_ = w.TellTunnels([]TunnelNote{{Label: "a tunnel"}})
	// A channel nobody has made yet.
	_, _, err = w.client.OpenChannel("later@gridterm", nil)
	refused("a channel added later", err)

	// What the refusals say.
	var rej *ssh.OpenChannelError
	_, err = w.client.Dial("tcp", "127.0.0.1:22")
	if !errors.As(err, &rej) || rej.Reason != ssh.Prohibited || rej.Message != notShared {
		t.Errorf("direct-tcpip refused with %v, want %q, prohibited", err, notShared)
	}

	// An attach in scope still works, and asks to close nothing there.
	o1, _ := w.OpenNamed("p1")
	s1, err := w.Attach(o1, 80, 24)
	if err != nil {
		t.Fatalf("attach p1: %v", err)
	}
	read(t, s1, "started at 80x24")
	if closer, ok := s1.(interface{ CloseThere() error }); !ok {
		t.Fatal("the attach has no CloseThere")
	} else if closer.CloseThere() == nil {
		t.Error("close there: an attach closed the pane over there")
	}

	// Give the requests that want no answer time to land.
	time.Sleep(200 * time.Millisecond)
	if got := sc.askedFor(); len(got) != 0 {
		t.Fatalf("the window was asked for %v by a scoped client", got)
	}
	sc.mu.Lock()
	_, reached := sc.panes["p3"]
	sc.mu.Unlock()
	if reached {
		t.Fatal("the window's Attach was called for p3")
	}
}

func TestAScopedClientTypesOnlyWithType(t *testing.T) {
	for _, mayType := range []bool{true, false} {
		name := "watch"
		if mayType {
			name = "type"
		}
		t.Run(name, func(t *testing.T) {
			sc := serveScoped(t, &Scope{Panes: []string{"p1"}, Type: mayType})
			if sc.w.WatchOnly() == mayType {
				t.Fatalf("type=%v, but told watch only=%v", mayType, sc.w.WatchOnly())
			}
			o1, _ := sc.w.OpenNamed("p1")
			// Asks for a size other than the pane's 80x24.
			s1, err := sc.w.Attach(o1, 100, 30)
			if err != nil {
				t.Fatalf("attach p1: %v", err)
			}
			if mayType {
				read(t, s1, "started at 100x30")
			} else {
				// Watching does not resize the pane: it is attached at
				// the size it is.
				read(t, s1, "started at 80x24")
			}
			if err := s1.Resize(120, 40); err != nil {
				t.Fatalf("resize: %v", err)
			}
			if _, err := s1.Write([]byte("hello\r")); err != nil {
				t.Fatalf("write: %v", err)
			}
			if _, err := s1.Write([]byte("marker\r")); err != nil {
				t.Fatalf("write: %v", err)
			}
			p := sc.pane(t, "p1")
			if mayType {
				read(t, s1, "marker")
			} else {
				time.Sleep(300 * time.Millisecond)
			}
			if got := p.typed(); mayType != strings.Contains(got, "hello") {
				t.Fatalf("type=%v but the pane got %q", mayType, got)
			}
			// A watcher sizes it too, once it asks: the client's size
			// wins, where it sets sizes.
			waitFor(t, "the pane at the size asked", func() bool {
				return slices.Contains(p.seenSizes(), [2]int{120, 40})
			})
		})
	}
}

func TestAScopeChangesWhileTheClientIsIn(t *testing.T) {
	sc := serveScoped(t, &Scope{Panes: []string{"p1", "p2"}, Type: true})
	o1, _ := sc.w.OpenNamed("p1")
	s1, err := sc.w.Attach(o1, 80, 24)
	if err != nil {
		t.Fatalf("attach p1: %v", err)
	}
	read(t, s1, "started at 80x24")
	o2, _ := sc.w.OpenNamed("p2")
	s2, err := sc.w.Attach(o2, 80, 24)
	if err != nil {
		t.Fatalf("attach p2: %v", err)
	}
	read(t, s2, "started at 80x24")

	// p1 leaves and p3 comes in: the list says so at once, and the
	// attach to p1 is cut off.
	if !sc.srv.SetScope(sc.client, &Scope{Panes: []string{"p2", "p3"}, Type: true}) {
		t.Fatal("the scope was not changed")
	}
	waitListed(t, sc.w, "p2,p3")
	ended := make(chan error, 1)
	go func() {
		_, _ = io.Copy(io.Discard, s1)
		ended <- s1.Wait()
	}()
	select {
	case err := <-ended:
		if err == nil {
			t.Fatal("the cut off pane ended as if its program had finished")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the attach to p1 was not cut off")
	}
	if _, err := sc.w.Attach(o1, 80, 24); err == nil {
		t.Fatal("attached to p1 after it left the scope")
	}

	// p2, still in, is untouched.
	if _, err := s2.Write([]byte("still\r")); err != nil {
		t.Fatalf("write p2: %v", err)
	}
	read(t, s2, "still")

	// p3, new in the scope, can be attached to.
	o3, _ := sc.w.OpenNamed("p3")
	s3, err := sc.w.Attach(o3, 80, 24)
	if err != nil {
		t.Fatalf("attach p3: %v", err)
	}
	read(t, s3, "started at 80x24")

	// Turned to Watch: the client is told, and its keys stop at once.
	sc.srv.SetScope(sc.client, &Scope{Panes: []string{"p2", "p3"}})
	deadline := time.Now().Add(5 * time.Second)
	for !sc.w.WatchOnly() {
		if time.Now().After(deadline) {
			t.Fatal("never told it may only watch")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := s3.Write([]byte("dropped\r")); err != nil {
		t.Fatalf("write p3: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	if got := sc.pane(t, "p3").typed(); strings.Contains(got, "dropped") {
		t.Fatalf("a watcher's keys reached p3: %q", got)
	}

	// Everything out: an empty list, and nothing to attach to.
	sc.srv.SetScope(sc.client, &Scope{})
	waitListed(t, sc.w, "")
	if _, err := sc.w.Attach(o2, 80, 24); err == nil {
		t.Fatal("attached to p2 with nothing in scope")
	}
	// A scoped client cannot be made unscoped.
	if sc.srv.SetScope(sc.client, nil) {
		t.Fatal("a scoped client was let reach everything")
	}
}

// An attach let through the gate whose pane leaves the scope before it
// is recorded is refused, not carried.
func TestAnAttachRacingAScopeChangeIsRefused(t *testing.T) {
	c := &Client{}
	c.held.scope = &Scope{Panes: []string{"p1"}}
	var cut atomic.Int32
	in, forget := c.attach("p1", func() { cut.Add(1) })
	if !in {
		t.Fatal("p1 in scope was refused")
	}
	defer forget()
	srv := &Server{}
	srv.SetScope(c, &Scope{Panes: []string{"p2"}})
	if cut.Load() != 1 {
		t.Fatalf("cut %d times, want once", cut.Load())
	}
	if in, _ := c.attach("p1", func() {}); in {
		t.Fatal("p1 out of scope was let in")
	}
}
