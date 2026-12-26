//go:build !js

package phoneconn

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/session"
)

// The tests' hub, and the computers behind it, each a real serve.Server on
// this machine's loopback. The hub's list and how it closes a stream are
// the test's to say.

// longest is how long a test waits for what is to come.
const longest = 20 * time.Second

// hub is a hub the page asks, with computers behind it.
type hub struct {
	t  *testing.T
	mu sync.Mutex
	// list is what the hub answers, and listErr an answer it fails with.
	list    []Listed
	listErr error
	// asked counts the lists asked for, and reached the streams asked for,
	// by device.
	asked   int
	reached map[string]int
	// close is the reason the hub closes a stream to a device with, ""
	// for none; reach is how a device is reached instead of its server's.
	close map[string]string
	reach map[string]func(ctx context.Context) (net.Conn, error)
	comps map[string]*computer
}

func newHub(t *testing.T) *hub {
	return &hub{t: t, reached: map[string]int{}, close: map[string]string{},
		reach: map[string]func(ctx context.Context) (net.Conn, error){}, comps: map[string]*computer{}}
}

// Computers implements Net.
func (h *hub) Computers(context.Context) ([]Listed, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked++
	if h.listErr != nil {
		return nil, h.listErr
	}
	return append([]Listed(nil), h.list...), nil
}

// Reach implements Net.
func (h *hub) Reach(ctx context.Context, device string) (net.Conn, error) {
	h.mu.Lock()
	h.reached[device]++
	why, reach, c := h.close[device], h.reach[device], h.comps[device]
	h.mu.Unlock()
	switch {
	case why != "":
		return closedStream(why), nil
	case reach != nil:
		return reach(ctx)
	case c == nil:
		return nil, errors.New("no such computer")
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", c.addr())
}

// set has the hub list the computers ids, each online and new enough
// unless change says otherwise.
func (h *hub) set(change func(l *Listed), ids ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.list = nil
	for _, id := range ids {
		l := Listed{ID: id, Online: true, Page: true, Seen: time.Now()}
		if change != nil {
			change(&l)
		}
		h.list = append(h.list, l)
	}
}

func (h *hub) counts() (asked int, reached map[string]int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string]int{}
	for k, v := range h.reached {
		out[k] = v
	}
	return h.asked, out
}

// closedStream is a stream the hub closed with PageRefused and why.
func closedStream(why string) net.Conn {
	a, b := net.Pipe()
	go func() {
		// What the page writes is read and dropped, as a WebSocket's
		// would be, and then it ends with the reason.
		_ = b.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		_, _ = io.Copy(io.Discard, b)
		_ = b.Close()
	}()
	return &refusedConn{Conn: a, why: why}
}

type refusedConn struct {
	net.Conn
	why string
}

func (c *refusedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if err != nil {
		return n, &ClosedError{Reason: c.why}
	}
	return n, err
}

// computer is one of the user's computers: a kakel that serves.
type computer struct {
	t    *testing.T
	id   string
	host ssh.Signer
	mu   sync.Mutex
	name string
	run  string
	open []serve.Open
	srv  *serve.Server
	// sizes has each size a pane is set to, as "pane colsxrows".
	sizes chan string
}

// newComputer serves a computer named name, that lets key in.
func newComputer(t *testing.T, h *hub, id, name string, key ssh.PublicKey) *computer {
	t.Helper()
	host, err := serve.HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatal(err)
	}
	c := &computer{t: t, id: id, host: host, name: name, run: "run-1", sizes: make(chan string, 64),
		open: []serve.Open{{ID: "p1", Host: "Local", Kind: "terminal", Label: "~", Shell: true, State: "opened", Phone: "phone-pixel"}}}
	c.start(key)
	h.mu.Lock()
	h.comps[id] = c
	h.mu.Unlock()
	return c
}

// start serves c, as kakel there starts.
func (c *computer) start(key ssh.PublicKey) {
	c.t.Helper()
	allowed, err := serve.ParseAllowed(ssh.MarshalAuthorizedKey(key), "the test")
	if err != nil {
		c.t.Fatal(err)
	}
	attach := func(want serve.Attached, cols, rows int) (session.Session, error) { return newPipeSession(), nil }
	srv, err := serve.Listen(serve.Config{
		Addr: "127.0.0.1:0", HostKey: c.host, Allowed: allowed, OnError: func(error) {},
		Opens:  c.snapshot,
		Attach: attach, Watch: attach,
		SizePane: func(pane string, cols, rows int) {
			select {
			case c.sizes <- fmt.Sprintf("%s %dx%d", pane, cols, rows):
			default:
			}
		},
	})
	if err != nil {
		c.t.Fatal(err)
	}
	c.mu.Lock()
	c.srv = srv
	c.mu.Unlock()
	c.t.Cleanup(func() { _ = srv.Close() })
}

// restart stops kakel there, and starts it again in a new run, with its
// terminals as new panes of the same titles, as kakel -serve brings them
// back.
func (c *computer) restart(key ssh.PublicKey) {
	c.t.Helper()
	c.stop()
	c.mu.Lock()
	c.run = "run-2"
	for i := range c.open {
		c.open[i].ID += "-again"
	}
	c.mu.Unlock()
	c.start(key)
}

// stop stops kakel there.
func (c *computer) stop() {
	c.mu.Lock()
	srv := c.srv
	c.mu.Unlock()
	_ = srv.Close()
}

func (c *computer) addr() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.srv.Addr()
}

func (c *computer) snapshot() serve.Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return serve.Snapshot{Window: c.name, Run: c.run, Open: append([]serve.Open(nil), c.open...)}
}

// rename has c call itself name, and say so.
func (c *computer) rename(name string) {
	c.mu.Lock()
	c.name = name
	srv := c.srv
	c.mu.Unlock()
	srv.Publish(c.snapshot())
}

// awaitSize waits for a pane of c to be set to want.
func (c *computer) awaitSize(t *testing.T, want string) {
	t.Helper()
	deadline := time.After(longest)
	var got []string
	for {
		select {
		case s := <-c.sizes:
			if s == want {
				return
			}
			got = append(got, s)
		case <-deadline:
			t.Fatalf("%s: no pane was set to %q, only %q", c.id, want, got)
		}
	}
}

// pipeSession is a program that writes nothing, and reads what it is sent.
type pipeSession struct {
	r    *io.PipeReader
	w    *io.PipeWriter
	once sync.Once
	done chan struct{}
}

func newPipeSession() *pipeSession {
	r, w := io.Pipe()
	return &pipeSession{r: r, w: w, done: make(chan struct{})}
}

func (s *pipeSession) Read(p []byte) (int, error)  { return s.r.Read(p) }
func (s *pipeSession) Write(p []byte) (int, error) { return len(p), nil }
func (s *pipeSession) Resize(int, int) error       { return nil }
func (s *pipeSession) Wait() error                 { <-s.done; return nil }
func (s *pipeSession) Close() error {
	s.once.Do(func() { close(s.done); _ = s.w.Close() })
	return nil
}

// memStore is what a browser keeps, in memory; refuse has it refuse.
type memStore struct {
	mu     sync.Mutex
	kept   map[string]string
	refuse bool
}

func newMemStore() *memStore { return &memStore{kept: map[string]string{}} }

func (s *memStore) Load(key string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.kept[key]
	return v, ok
}

func (s *memStore) Save(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refuse {
		return errors.New("QuotaExceededError")
	}
	s.kept[key] = value
	return nil
}

// browserKey is a key for the browser, made here.
func browserKey(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// page is a Conns as a page runs it, in sight, with quick timings.
type page struct {
	*Conns
	t    *testing.T
	logs *logs
}

// logs is what the page logged.
type logs struct {
	mu    sync.Mutex
	lines []string
}

func (l *logs) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *logs) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

// openPage runs a page over h, with cfg's settings beside quick timings.
func openPage(t *testing.T, h *hub, cfg Config) *page {
	t.Helper()
	l := &logs{}
	cfg.Net = h
	if cfg.Hub == "" {
		cfg.Hub = "10.98.100.1"
	}
	cfg.Logf = l.logf
	if cfg.Poll == 0 {
		cfg.Poll = 200 * time.Millisecond
	}
	if cfg.First == 0 {
		cfg.First = 50 * time.Millisecond
	}
	if cfg.Longest == 0 {
		cfg.Longest = 400 * time.Millisecond
	}
	if cfg.Patience == 0 {
		cfg.Patience = 3 * time.Second
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = c.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	c.Sight(true)
	return &page{Conns: c, t: t, logs: l}
}

// await waits until the page's view passes ok, which says what it waits
// for while it doesn't.
func (p *page) await(ok func(v View) string) View {
	p.t.Helper()
	deadline := time.Now().Add(longest)
	for {
		v := p.View()
		why := ok(v)
		if why == "" {
			return v
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("%s\nthe page has %s\nit logged:\n%s", why, describe(v), p.logs.all())
		}
		select {
		case <-p.Changed():
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// awaitKinds waits until the computers stand as want says, by ID.
func (p *page) awaitKinds(want map[string]Kind) View {
	p.t.Helper()
	return p.await(func(v View) string {
		for id, k := range want {
			c, ok := of(v, id)
			if !ok || c.State.Kind != k {
				return fmt.Sprintf("waiting for %s to be %s", id, k)
			}
		}
		return ""
	})
}

// of is the computer id of v.
func of(v View, id string) (Computer, bool) {
	for _, c := range v.Computers {
		if c.ID == id {
			return c, true
		}
	}
	return Computer{}, false
}

func describe(v View) string {
	var b strings.Builder
	fmt.Fprintf(&b, "in sight %v, hub %+v:", v.InSight, v.Hub)
	for _, c := range v.Computers {
		fmt.Fprintf(&b, " [%s %q %s]", c.ID, c.Name, c.State.Kind)
	}
	return b.String()
}
