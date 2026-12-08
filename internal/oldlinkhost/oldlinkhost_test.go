package oldlinkhost

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/internal/sessiontest"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/themes"
	"github.com/marrasen/kakel/ui"
	uiterm "github.com/marrasen/kakel/ui/term"
)

// rig is a link's host and a guest of it, over TCP on this machine.
type rig struct {
	t     *testing.T
	srv   *Server
	h     *Host
	ln    net.Listener
	asks  chan Request
	allow chan bool

	mu     sync.Mutex
	status Status
	panes  map[string]*uiterm.Terminal
	typed  map[string]*sessiontest.Printed
	files  []serve.FileEvent
}

func newRig(t *testing.T, times Times, ids ...string) *rig {
	t.Helper()
	return newRigOn(t, servers.of(t), times, ids...)
}

// servers keeps one links server for each test.
var servers = serversOf{m: map[*testing.T]*Server{}}

type serversOf struct {
	mu sync.Mutex
	m  map[*testing.T]*Server
}

func (s *serversOf) of(t *testing.T) *Server {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m[t] == nil {
		s.m[t] = new(Server)
	}
	return s.m[t]
}

func newRigOn(t *testing.T, srv *Server, times Times, ids ...string) *rig {
	t.Helper()
	r := &rig{t: t, srv: srv, asks: make(chan Request, 4), allow: make(chan bool, 4),
		panes: map[string]*uiterm.Terminal{}, typed: map[string]*sessiontest.Printed{}}
	pal, err := themes.Built()[0].Palette()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		prog := sessiontest.NewPrinted([]byte("this is " + id + "\r\n$ "))
		term, err := uiterm.New(uiterm.Config{Session: prog, Size: ui.Size{Cols: 80, Rows: 24}, Palette: &pal})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = term.Close() })
		r.panes[id], r.typed[id] = term, prog
	}
	r.h, err = r.srv.New(Config{Times: times, Window: 1,
		Ask: func(ctx context.Context, q Request) bool {
			r.asks <- q
			select {
			case ok := <-r.allow:
				return ok
			case <-ctx.Done():
				return false
			}
		},
		Open: func(id string) (serve.PaneSource, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			if p := r.panes[id]; p != nil {
				return p, nil
			}
			return nil, guestconn.ErrNotShared
		},
		OnChange: func(st Status) {
			r.mu.Lock()
			r.status = st
			r.mu.Unlock()
		},
		OnFiles: func(e serve.FileEvent) {
			r.mu.Lock()
			r.files = append(r.files, e)
			r.mu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	r.ln, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.h.Serve(r.ln); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.h.End(guestconn.ReasonStopped) })
	r.publish(func(*guestconn.State) {})
	return r
}

// publish shows the window's panes, as change has it.
func (r *rig) publish(change func(*guestconn.State)) {
	r.t.Helper()
	st := guestconn.State{HostName: "Anna", CanType: true, GuestSizes: true, Theme: []byte(`{}`)}
	for id := range r.panes {
		st.Panes = append(st.Panes, guestconn.Pane{ID: id, Title: id, Kind: guestconn.KindTerminal, Cols: 80, Rows: 24})
	}
	st.Panes = append(st.Panes, guestconn.Pane{ID: "files", Title: "Files", Kind: guestconn.KindFiles})
	change(&st)
	if err := r.h.Publish(st); err != nil {
		r.t.Fatal(err)
	}
}

// dial is a guest with key, through the link.
func (r *rig) dial(key guestconn.Key) (*guestconn.Session, error) {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := guestconn.Dial(ctx, func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", r.ln.Addr().String())
	}, guestconn.Options{Secret: r.h.Secret(), Key: key})
	if err == nil {
		r.t.Cleanup(func() { _ = s.Close() })
	}
	return s, err
}

func newKey(t *testing.T) guestconn.Key {
	k, err := guestconn.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// until waits for ok.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never: %s", what)
		}
	}
}

func (r *rig) now() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

// in has a guest join, be allowed, and be in.
func (r *rig) in(key guestconn.Key) *guestconn.Session {
	r.t.Helper()
	s, err := r.dial(key)
	if err != nil {
		r.t.Fatal(err)
	}
	if s.View().Phase != guestconn.PhaseJoin {
		r.t.Fatalf("a new guest is at phase %d", s.View().Phase)
	}
	if err := s.Join(context.Background(), "Bob", "Firefox on Linux"); err != nil {
		r.t.Fatal(err)
	}
	q := <-r.asks
	if q.Name != "Bob" || q.About != "Firefox on Linux" || q.From == "" {
		r.t.Errorf("the host was asked about %+v", q)
	}
	r.allow <- true
	until(r.t, "the guest to be in", func() bool { return s.View().Phase == guestconn.PhaseIn && r.now().Phase == guestconn.PhaseIn })
	return s
}

// The whole way in: the guest says who it is, waits, is let in, and is
// told the window: its host, panes, layout, theme and where the host is.
func TestAGuestJoinsWaitsAndIsLetIn(t *testing.T) {
	r := newRig(t, Times{}, "p1", "p2")
	s, err := r.dial(newKey(t))
	if err != nil {
		t.Fatal(err)
	}
	if r.now().Phase != guestconn.PhaseJoin {
		t.Errorf("the host stands at %d before the guest said who it is", r.now().Phase)
	}
	done := make(chan error, 1)
	go func() { done <- s.Join(context.Background(), "Bob", "a phone") }()
	q := <-r.asks
	until(t, "the guest to wait", func() bool { return s.View().Phase == guestconn.PhaseWaiting })
	until(t, "the host to say it asks", func() bool { return r.now().Phase == guestconn.PhaseWaiting && r.now().Guest.Name == "Bob" })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	r.publish(func(st *guestconn.State) { st.HostIn = "p2" })
	r.allow <- true
	_ = q
	until(t, "the window", func() bool {
		st := s.View().State
		return s.View().Phase == guestconn.PhaseIn && st.HostName == "Anna" && len(st.Panes) == 3 && st.HostIn == "p2" && st.CanType
	})
	if st := r.now(); st.Phase != guestconn.PhaseIn || !st.Here {
		t.Errorf("the host stands at %+v", st)
	}
}

// Refused, the guest is told so, and the link is over.
func TestAGuestRefused(t *testing.T) {
	r := newRig(t, Times{}, "p1")
	s, err := r.dial(newKey(t))
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Join(context.Background(), "Bob", "") }()
	<-r.asks
	r.allow <- false
	<-s.Done()
	if !errors.Is(s.Err(), guestconn.ErrRefused) {
		t.Errorf("the guest was told %v", s.Err())
	}
	until(t, "the host to be over", func() bool { return r.now().Phase == guestconn.PhaseOver })
	if r.now().Reason != guestconn.ReasonRefused {
		t.Errorf("the host's link is over for %q", r.now().Reason)
	}
	if _, err := r.dial(newKey(t)); !errors.Is(err, guestconn.ErrUsed) {
		t.Errorf("the link opened again said %v", err)
	}
}

// A link nobody opens in time is over.
func TestALinkNobodyOpensExpires(t *testing.T) {
	r := newRig(t, Times{LinkFor: 200 * time.Millisecond}, "p1")
	until(t, "the link to expire", func() bool { return r.now().Phase == guestconn.PhaseOver })
	if r.now().Reason != guestconn.ReasonExpired {
		t.Errorf("over for %q", r.now().Reason)
	}
	if _, err := r.dial(newKey(t)); !errors.Is(err, guestconn.ErrExpired) && !errors.Is(err, guestconn.ErrDenied) && !errors.Is(err, guestconn.ErrUsed) {
		t.Errorf("an expired link said %v", err)
	}
}

// Away and back: the same key comes back in, not asked again; the host
// sees it away meanwhile.
func TestAGuestAwayComesBack(t *testing.T) {
	r := newRig(t, Times{}, "p1")
	key := newKey(t)
	s := r.in(key)
	_ = s.Close()
	until(t, "the host to see the guest away", func() bool { st := r.now(); return !st.Here && !st.AwaySince.IsZero() })
	back, err := r.dial(key)
	if err != nil {
		t.Fatal(err)
	}
	if back.View().Phase != guestconn.PhaseIn {
		t.Fatalf("back at phase %d", back.View().Phase)
	}
	until(t, "the host to see the guest back", func() bool { return r.now().Here })
	select {
	case q := <-r.asks:
		t.Errorf("asked again about %v", q)
	default:
	}
}

// Leaving is for good.
func TestAGuestLeaves(t *testing.T) {
	r := newRig(t, Times{}, "p1")
	key := newKey(t)
	s := r.in(key)
	s.Leave()
	if !errors.Is(s.Err(), &guestconn.EndedError{Reason: guestconn.ReasonLeft}) {
		t.Errorf("leaving said %v", s.Err())
	}
	until(t, "the host to be over", func() bool { return r.now().Phase == guestconn.PhaseOver })
	if r.now().Reason != guestconn.ReasonLeft {
		t.Errorf("over for %q", r.now().Reason)
	}
	if _, err := r.dial(key); err == nil {
		t.Error("a guest that left came back")
	}
}

// Ending the link tells the guest why.
func TestEndingTellsTheGuest(t *testing.T) {
	r := newRig(t, Times{}, "p1")
	s := r.in(newKey(t))
	r.h.End(guestconn.ReasonWindowClosed)
	<-s.Done()
	if !errors.Is(s.Err(), &guestconn.EndedError{Reason: guestconn.ReasonWindowClosed}) {
		t.Errorf("the guest was told %v", s.Err())
	}
}

// A pane is shown as screens, typed in while the guest may type, and not
// while it may only watch.
func TestAPaneIsShownAndTypedIn(t *testing.T) {
	r := newRig(t, Times{}, "p1")
	s := r.in(newKey(t))
	p, err := s.Pane(context.Background(), "p1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	buf := make([]byte, 4096)
	_, scr, err := p.ReadScreen(buf)
	if err != nil || scr == nil || scr.Cols != 80 || !strings.Contains(string(scr.Draw), "this is p1") {
		t.Fatalf("the first screen is %+v, %v", scr, err)
	}
	go func() {
		for {
			if _, _, err := p.ReadScreen(buf); err != nil {
				return
			}
		}
	}()
	if _, err := p.Write([]byte("ls\r")); err != nil {
		t.Fatal(err)
	}
	until(t, "the typing", func() bool { return r.typed["p1"].Sent() == "ls\r" })
	until(t, "the host to hear where the guest typed", func() bool {
		st := r.now()
		return st.TypedIn == "p1" && time.Since(st.TypedAt) < time.Minute
	})
	r.publish(func(st *guestconn.State) { st.CanType = false })
	until(t, "the guest to be told it watches", func() bool { return !s.View().State.CanType })
	_, _ = p.Write([]byte("rm\r"))
	time.Sleep(200 * time.Millisecond)
	if got := r.typed["p1"].Sent(); got != "ls\r" {
		t.Errorf("a watcher typed: %q", got)
	}
	if _, err := s.Pane(context.Background(), "files"); err == nil {
		t.Error("a Files pane was shown as screens")
	}
	if _, err := s.Pane(context.Background(), "p9"); err == nil {
		t.Error("a pane not in the window was shown")
	}
}

// A guest that sets the size has the host told it, as Sizes, and gives
// it back when it closes the pane.
func TestTheGuestsSizeReachesTheHost(t *testing.T) {
	r := newRig(t, Times{}, "p1")
	s := r.in(newKey(t))
	s.Shown([]string{"p1"})
	p, err := s.Pane(context.Background(), "p1")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.Copy(io.Discard, p) }()
	p.Fit(100, 30)
	until(t, "the size", func() bool { return r.now().Sizes["p1"] == guestconn.Cells{Cols: 100, Rows: 30} })
	_ = p.Close()
	until(t, "the size given back", func() bool { _, ok := r.now().Sizes["p1"]; return !ok })
}

// The guest follows the host, or is in a pane it picked, and the host
// hears which.
func TestTheHostHearsWhereTheGuestIs(t *testing.T) {
	r := newRig(t, Times{}, "p1", "p2")
	r.publish(func(st *guestconn.State) { st.HostIn = "p1" })
	s := r.in(newKey(t))
	s.Focus("p2")
	until(t, "the guest in p2", func() bool { st := r.now(); return st.Focus == "p2" && !st.Follows })
	s.Follow()
	until(t, "the guest following", func() bool { st := r.now(); return st.Follows && st.Focus == "p1" })
	// The host in a pane that is no terminal: the guest is in none.
	r.publish(func(st *guestconn.State) { st.HostIn = "files" })
	until(t, "the guest in no pane", func() bool { st := r.now(); return st.Follows && st.Focus == "" })
}

// The shared folder: looked at, and what the guest does there heard.
func TestTheSharedFolder(t *testing.T) {
	r := newRig(t, Times{}, "p1")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := r.h.SetFiles(dir, guestconn.FilesLook); err != nil {
		t.Fatal(err)
	}
	r.publish(func(st *guestconn.State) { st.Files, st.Folder, st.Folders = guestconn.FilesLook, "Share", 1 })
	s := r.in(newKey(t))
	c, err := s.Files(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	f, err := c.Open("/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(f)
	_ = f.Close()
	if string(got) != "hello" {
		t.Errorf("read %q", got)
	}
	if _, err := c.Create("/b.txt"); err == nil {
		t.Error("a guest that may only look wrote a file")
	}
	if _, err := c.Stat("/../"); err == nil {
		if fi, _ := c.ReadDir("/.."); len(fi) > 1 {
			t.Error("the guest reached above the folder")
		}
	}
	if err := r.h.SetFiles("", guestconn.FilesNone); err != nil {
		t.Fatal(err)
	}
	r.publish(func(st *guestconn.State) {})
	until(t, "the folder to go", func() bool {
		_, err := c.ReadDir("/")
		return err != nil
	})
}

// A second guest with the link finds it used; one with a pane outside
// the window finds nothing.
func TestOneGuestALink(t *testing.T) {
	r := newRig(t, Times{}, "p1")
	r.in(newKey(t))
	if _, err := r.dial(newKey(t)); !errors.Is(err, guestconn.ErrUsed) {
		t.Errorf("a second guest was told %v", err)
	}
}

// Links come and go: a second while the first stands, and a third after
// both ended, on a links server started again.
func TestLinksComeAndGo(t *testing.T) {
	a := newRig(t, Times{}, "p1")
	b := newRig(t, Times{}, "p1")
	a.in(newKey(t))
	b.in(newKey(t))
	a.h.End(guestconn.ReasonStopped)
	b.h.End(guestconn.ReasonStopped)
	c := newRig(t, Times{}, "p1")
	c.in(newKey(t))
}
