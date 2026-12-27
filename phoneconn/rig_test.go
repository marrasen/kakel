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
	return c.bring(ctx)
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

// computer is one of the user's computers: a kakel that serves, which the
// phone's browser comes into by its PhoneDoor, as through a hub.
type computer struct {
	t    *testing.T
	id   string
	host ssh.Signer
	gate *gate
	// pairer pairs browsers while it is set to.
	pairer *pairer
	mu     sync.Mutex
	name   string
	run    string
	open   []serve.Open
	srv    *serve.Server
	door   *serve.PhoneDoor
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
	g := newGate(key)
	c := &computer{t: t, id: id, host: host, name: name, run: "run-1", sizes: make(chan string, 64), gate: g, pairer: &pairer{gate: g},
		open: []serve.Open{{ID: "p1", Host: "Local", Kind: serve.OpenTerminal, Label: "~", Shell: true, State: "opened", Phone: "phone-pixel"}}}
	c.start()
	h.mu.Lock()
	h.comps[id] = c
	h.mu.Unlock()
	return c
}

// start serves c, as kakel there starts.
func (c *computer) start() {
	c.t.Helper()
	// Only the phones' door is used: Allowed is a key nobody has.
	other, err := ssh.NewPublicKey(ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)).Public())
	if err != nil {
		c.t.Fatal(err)
	}
	allowed, err := serve.ParseAllowed(ssh.MarshalAuthorizedKey(other), "the test")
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
		Phones: c.gate, PhonePairs: c.pairer,
	})
	if err != nil {
		c.t.Fatal(err)
	}
	door := serve.NewPhoneDoor(c.host)
	if _, err := srv.Serve(door); err != nil {
		c.t.Fatal(err)
	}
	c.mu.Lock()
	c.srv, c.door = srv, door
	c.mu.Unlock()
	c.t.Cleanup(func() { _ = srv.Close() })
}

// bring is a stream into c's PhoneDoor, as the hub's from pixel.
func (c *computer) bring(ctx context.Context) (net.Conn, error) {
	c.mu.Lock()
	door := c.door
	c.mu.Unlock()
	a, b, err := tcpPair()
	if err != nil {
		return nil, err
	}
	go func() { _ = door.Bring(ctx, b, "pixel-id", "10.98.100.1") }()
	return a, nil
}

// tcpPair is both ends of a connection on 127.0.0.1: SSH's version exchange
// can't run over net.Pipe, where each write waits for its read.
func tcpPair() (net.Conn, net.Conn, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = ln.Close() }()
	a, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		return nil, nil, err
	}
	b, err := ln.Accept()
	if err != nil {
		_ = a.Close()
		return nil, nil, err
	}
	return a, b, nil
}

// restart stops kakel there, and starts it again in a new run, with its
// terminals as new panes of the same titles, as kakel -serve brings them
// back.
func (c *computer) restart() {
	c.t.Helper()
	c.stop()
	c.mu.Lock()
	c.run = "run-2"
	for i := range c.open {
		c.open[i].ID += "-again"
	}
	c.mu.Unlock()
	c.start()
}

// stop stops kakel there.
func (c *computer) stop() {
	c.mu.Lock()
	srv := c.srv
	c.mu.Unlock()
	_ = srv.Close()
}

// conns is how many of the phone's browsers are in now.
func (c *computer) conns() int {
	c.mu.Lock()
	srv := c.srv
	c.mu.Unlock()
	n := 0
	for _, cl := range srv.Clients() {
		if cl.Phone.ID != "" {
			n++
		}
	}
	return n
}

// gate is a computer's serve.PhoneGate: the keys it knows, and a PIN it
// asks for of a key that didn't give it since it last forgot.
type gate struct {
	mu   sync.Mutex
	keys map[string]bool
	pin  string
	left int
	// took are the keys that gave the PIN; pins every PIN tried, "" too.
	took map[string]bool
	pins []string
	// wait is the wait after each wrong PIN, none for 0, and until the end
	// of the wait on now: a PIN given in it isn't tried.
	wait  time.Duration
	until time.Time
}

// waits is what g says of a wait on now, false for none. g.mu is held.
func (g *gate) waits() (serve.PhoneSays, bool) {
	left := time.Until(g.until)
	if left <= 0 {
		return serve.PhoneSays{}, false
	}
	return serve.PhoneSays{Word: serve.PhoneWait, N: g.left, Wait: int((left + time.Second - 1) / time.Second)}, true
}

func newGate(key ssh.PublicKey) *gate {
	return &gate{keys: map[string]bool{string(key.Marshal()): true}, left: 5, took: map[string]bool{}}
}

// set changes g.
func (g *gate) set(do func(g *gate)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	do(g)
}

// tried is every PIN tried, "" too.
func (g *gate) tried() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.pins...)
}

func (g *gate) Ask(phone, hub string, key []byte) (string, serve.PhoneSays, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case !g.keys[string(key)]:
		return "", serve.PhoneSays{}, &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhoneUnpaired}}
	case g.left == 0:
		return "", serve.PhoneSays{}, &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhoneLocked}}
	case g.pin == "" || g.took[string(key)]:
		return "pixel", serve.PhoneSays{}, nil
	}
	if w, ok := g.waits(); ok {
		return "", serve.PhoneSays{}, &serve.PhoneRefusedError{Says: w}
	}
	return "pixel", serve.PhoneSays{Word: serve.PhonePIN, N: g.left}, nil
}

func (g *gate) PIN(phone, hub string, key []byte, pin string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if w, ok := g.waits(); ok {
		return &serve.PhoneRefusedError{Says: w}
	}
	g.pins = append(g.pins, pin)
	switch {
	case pin == g.pin:
		g.took[string(key)] = true
		return nil
	case pin != "":
		g.left--
	}
	if g.left == 0 {
		return &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhoneLocked}}
	}
	says := serve.PhoneSays{Word: serve.PhonePIN, N: g.left}
	if pin != "" && g.wait > 0 {
		g.until = time.Now().Add(g.wait)
		says.Wait = int((g.wait + time.Second - 1) / time.Second)
	}
	return &serve.PhoneRefusedError{Says: says}
}

func (c *computer) snapshot() serve.Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return serve.Snapshot{Window: c.name, Run: c.run, Open: append([]serve.Open(nil), c.open...)}
}

// pairer is a computer's serve.PhonePairer: while secret is set, a key the
// gate doesn't know pairs with it, and a PIN chosen where choose says so.
type pairer struct {
	gate   *gate
	mu     sync.Mutex
	secret string
	choose bool
	// got is every answer taken.
	got []serve.PhonePairing
}

func (p *pairer) set(secret string, choose bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.secret, p.choose = secret, choose
}

func (p *pairer) answers() []serve.PhonePairing {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]serve.PhonePairing(nil), p.got...)
}

func (p *pairer) Pairing(phone, hub string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.secret == "":
		return ""
	case p.choose:
		return serve.PhonePairPIN
	}
	return serve.PhonePair
}

func (p *pairer) Pair(phone, hub string, key []byte, ask string, got serve.PhonePairing) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.got = append(p.got, got)
	if p.secret == "" || got.Secret != p.secret {
		return &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhoneUnpaired}}
	}
	if ask == serve.PhonePairPIN && !serve.PhonePINRight(got.PIN) {
		return &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhonePairPIN}}
	}
	p.gate.set(func(g *gate) {
		g.keys[string(key)] = true
		g.took[string(key)] = true
		if ask == serve.PhonePairPIN {
			g.pin = got.PIN
		}
	})
	return nil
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
