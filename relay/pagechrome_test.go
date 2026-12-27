//go:build !js

package relay

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/internal/clientbuild"
	"github.com/marrasen/kakel/internal/sessiontest"
	"github.com/marrasen/kakel/internal/webtest"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/session"
	"github.com/marrasen/kakel/ui"
	uiterm "github.com/marrasen/kakel/ui/term"
)

// kakel's page on a phone, in Chrome, through a real hub: the web client the
// hub serves at its own address, reaching two computers by their own
// connections through the phone's WireGuard tunnel. Chrome goes through a
// proxy into that tunnel, so the page has the hub's own address.
//
// It reaches both, and has their names. A computer whose kakel is too old
// fails alone. One that goes away is tried again, not while the page is out
// of sight, and at once as it comes back into sight. A page whose browser
// keeps nothing works the same.
func TestKakelsPageInChrome(t *testing.T) {
	if _, err := webtest.FindChrome(); err != nil {
		t.Skipf("the page is not tried in a browser here: %v", err)
	}
	files, err := clientbuild.Build(clientbuild.Demo)
	if err != nil {
		t.Fatal(err)
	}
	packed, err := clientbuild.Packed(files)
	if err != nil {
		t.Fatal(err)
	}
	n := newKakelNet(t)
	// The hub's own web client is the real one, asked for first below.
	n.zipped = n.signedBundle(t, packed)
	desk := newPageComputer(t, "desktop")
	desk.gate.pin = "2468"
	n.desk.mu.Lock()
	n.desk.answer = desk.answer
	n.desk.mu.Unlock()
	server := newPageComputer(t, "server")
	serverKakel := n.kakelSaying(n.server, true, "", "&page=1")
	serverKakel.mu.Lock()
	serverKakel.answer = server.answer
	serverKakel.mu.Unlock()
	// The laptop's kakel is on the hub, too old for the page.
	n.push(func(r *network.Roster) {
		r.Phones[0].Kakel.Devices = append(r.Phones[0].Kakel.Devices, n.laptop.dev.ID)
	})

	b, _ := browser(t, n.ph)
	ids := map[string]string{"desktop": n.desktop.dev.ID, "server": n.server.dev.ID, "laptop": n.laptop.dev.ID}
	p := b.Open(t, pageURL("/"), 420, 800, 1, "")
	reach(t, p, ids, desk, server)
	pageFrames(t, p, "phone-reached", 8)
	p.Await("the computers' names", phoneIs(ids["desktop"], "open", "desktop")+" && "+phoneIs(ids["server"], "open", "server"), longPage)
	p.Await("the laptop too old", phoneIs(ids["laptop"], "too old", ""), longPage)
	// With a pane attached and a big screen read, flooded both, the page
	// still gives the sign of life each computer asks for every 300 ms.
	streamed := func() (got struct {
		Read, Screens int
		Failed        string
	}) {
		p.Eval("kakelPhone.streamed()", &got)
		return got
	}
	goneBefore := len(desk.gone())
	p.Eval(fmt.Sprintf("kakelPhone.stream(%q), true", ids["desktop"]), nil)
	p.Await("the pane read", "kakelPhone.streamed().screens > 0 || kakelPhone.streamed().failed !== ''", longPage)
	first := streamed()
	time.Sleep(4 * time.Second)
	last := streamed()
	if last.Failed != "" {
		t.Fatalf("the pane couldn't be read: %s", last.Failed)
	}
	if last.Read <= first.Read || last.Screens <= first.Screens {
		t.Errorf("the pane stopped coming: %+v, then %+v", first, last)
	}
	if gone := desk.gone(); len(gone) != goneBefore {
		t.Errorf("reading the pane, the desktop sent the page away: %q", gone[goneBefore:])
	}
	p.Await("the desktop still open", phoneIs(ids["desktop"], "open", "desktop"), longPage)
	t.Logf("read %d bytes and %d screens in 4 seconds", last.Read-first.Read, last.Screens-first.Screens)

	var kept bool
	p.Eval("kakelPhone.view().kept", &kept)
	if !kept {
		t.Error("the browser's key isn't kept, with its storage there")
	}

	// The server goes away, and comes back while the page is out of sight:
	// nothing tries it then, and it is reached as the page is back.
	server.stop()
	serverKakel.stop()
	pageFrames(t, p, "phone-gone", 8)
	p.Await("the server gone", phoneIs(ids["server"], "offline", "server")+" || "+phoneIs(ids["server"], "lost", "server"), longPage)
	p.Await("the desktop still there", phoneIs(ids["desktop"], "open", "desktop"), longPage)
	sight(p, false)
	p.Await("out of sight", "!kakelPhone.view().inSight", longPage)
	server.start()
	serverKakel = n.kakelSaying(n.server, true, "", "&page=1")
	serverKakel.mu.Lock()
	serverKakel.answer = server.answer
	serverKakel.mu.Unlock()
	before := server.count()
	time.Sleep(3 * time.Second)
	if got := server.count(); got != before {
		t.Errorf("out of sight, the page reached the server %d times", got-before)
	}
	start := time.Now()
	sight(p, true)
	p.Await("the server back", phoneIs(ids["server"], "open", "server"), longPage)
	pageFrames(t, p, "phone-back", 8)
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("back in sight, the server took %v", took)
	}

	// A browser that keeps nothing: the page makes a key of its own, which
	// lasts while it is open, and reaches the computers with it.
	q := b.Open(t, pageURL("/"), 420, 800, 1, refuseStorage)
	reach(t, q, ids, desk, server)
	q.Eval("kakelPhone.view().kept", &kept)
	if kept {
		t.Error("with storage refused, the key is said to be kept")
	}
	for _, page := range []*webtest.Page{p, q} {
		scriptErrors(t, page)
		for _, e := range page.Errors() {
			// The browser says it ignores what only HTTPS has; nothing
			// else is an error.
			if !strings.Contains(e, "Cross-Origin-Opener-Policy header has been ignored") {
				t.Errorf("the page failed: %s", e)
			}
		}
	}
}

// pageFrames keeps pictures of the page, n of them 80 ms apart and one
// more, as it moves, where KAKEL_SHOTS names a folder.
func pageFrames(t *testing.T, p *webtest.Page, name string, n int) {
	t.Helper()
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		return
	}
	for i := range n + 1 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-%02d.png", name, i)), p.PNG(), 0o600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(80 * time.Millisecond)
	}
}

// longPage is how long the page in Chrome may take for what is to come.
const longPage = 60 * time.Second

// refuseStorage has a page's localStorage refused, as a browser with its
// site data blocked does.
const refuseStorage = `Object.defineProperty(window, "localStorage", {configurable: true, get() { throw new DOMException("The operation is insecure.", "SecurityError"); }});`

// reach has the page p reach the desktop and the server: they don't know its
// key, and refuse it, until they are told it, and then the page tries them
// again as it comes into sight.
func reach(t *testing.T, p *webtest.Page, ids map[string]string, comps ...*pageComputer) {
	t.Helper()
	p.Await("the page's key", "window.kakelPhone && kakelPhone.key() !== ''", longPage)
	p.Await("the computers refusing a key they don't know",
		phoneIs(ids["desktop"], "unpaired", "")+" && "+phoneIs(ids["server"], "unpaired", ""), longPage)
	var key string
	p.Eval("kakelPhone.key()", &key)
	for _, c := range comps {
		c.allow(key)
	}
	sight(p, false)
	sight(p, true)
	// The desktop asks for the PIN too.
	p.Await("the desktop asking for the PIN", phoneIs(ids["desktop"], "asks for the PIN", "")+" && "+phoneIs(ids["server"], "open", ""), longPage)
	p.Eval(`kakelPhone.pin("1111"), true`, nil)
	p.Await("the desktop saying the PIN is wrong", phoneIs(ids["desktop"], "asks for the PIN", "")+` && kakelPhone.view().computers.some(c => c.wrong)`, longPage)
	p.Eval(`kakelPhone.pin("2468"), true`, nil)
	p.Await("the computers open", phoneIs(ids["desktop"], "open", "")+" && "+phoneIs(ids["server"], "open", ""), longPage)
}

// phoneIs is a script true while the page has the computer id in the state
// kind, and named name unless name is "".
func phoneIs(id, kind, name string) string {
	s := fmt.Sprintf(`kakelPhone.view().computers.some(c => c.id === %q && c.kind === %q`, id, kind)
	if name != "" {
		s += fmt.Sprintf(` && c.name === %q`, name)
	}
	return "(" + s + "))"
}

// sight has the page go out of sight, or come back into it, as the browser
// says it: its visibility, and the event.
func sight(p *webtest.Page, shown bool) {
	state := "hidden"
	if shown {
		state = "visible"
	}
	p.Eval(fmt.Sprintf(`Object.defineProperty(document, "visibilityState", {configurable: true, get() { return %q; }});
		document.dispatchEvent(new Event("visibilitychange")); true`, state), nil)
}

// pageComputer is a computer's kakel as the page reaches it: a real serve
// server, that the page comes into by its PhoneDoor, as kakel's own does.
type pageComputer struct {
	t    *testing.T
	name string
	host ssh.Signer
	gate *pageGate
	mu   sync.Mutex
	srv  *serve.Server
	door *serve.PhoneDoor
	// streams counts the streams brought, and left says how each
	// connection that ended went.
	streams int
	left    []string
	// echo has the terminals' programs echo what is typed, as a shell
	// does, in place of a flood; opened are its terminals then, and
	// progs their programs.
	echo   bool
	opened []serve.Open
	progs  map[string]*sessiontest.Echo
}

// snapshot is the terminals open there.
func (c *pageComputer) snapshot() serve.Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.echo {
		return serve.Snapshot{Window: c.name, Run: "run-1", Open: []serve.Open{
			{ID: "p1", Host: "Local", Kind: serve.OpenTerminal, Label: "~", Shell: true, State: "opened"}}}
	}
	return serve.Snapshot{Window: c.name, Run: "run-1", Open: append([]serve.Open(nil), c.opened...)}
}

// attach is a pane's program: a flood, or with echo the terminal's own.
func (c *pageComputer) attach(want serve.Attached, _, _ int) (session.Session, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.echo {
		return newFlood(), nil
	}
	if p := c.progs[want.ID]; p != nil {
		return sessiontest.Hold(p), nil
	}
	return nil, errors.New("no such terminal")
}

// open opens a new terminal there, in the phone's window, with echo.
func (c *pageComputer) open(int, int) (session.Session, serve.Attached, error) {
	c.mu.Lock()
	if !c.echo {
		c.mu.Unlock()
		return nil, serve.Attached{}, errors.New("nothing opens here")
	}
	o := c.addLocked("~", "pixel-id")
	p, srv := c.progs[o.ID], c.srv
	c.mu.Unlock()
	go srv.Publish(c.snapshot())
	return sessiontest.Hold(p), serve.Attached{ID: o.ID, Host: o.Host, Kind: o.Kind}, nil
}

// addLocked starts a terminal titled title, in the window of phone, ""
// for none.
func (c *pageComputer) addLocked(title, phone string) serve.Open {
	if c.progs == nil {
		c.progs = map[string]*sessiontest.Echo{}
	}
	o := serve.Open{ID: fmt.Sprintf("p%d", len(c.opened)+1), Host: "Local", Kind: serve.OpenTerminal, Label: title, Shell: true, State: "opened", Phone: phone}
	c.opened = append(c.opened, o)
	c.progs[o.ID] = sessiontest.NewEcho("this is "+title+" on "+c.name+"\r\n", "$ ")
	return o
}

// prog is the program of the terminal id.
func (c *pageComputer) prog(id string) *sessiontest.Echo {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.progs[id]
}

// gone is how each connection that ended went.
func (c *pageComputer) gone() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.left...)
}

// floodSession is a program that writes coloured lines without end, and
// reads what it is sent.
type floodSession struct {
	once sync.Once
	done chan struct{}
	n    int
}

func newFlood() *floodSession { return &floodSession{done: make(chan struct{})} }

func (f *floodSession) Read(p []byte) (int, error) {
	select {
	case <-f.done:
		return 0, io.EOF
	default:
	}
	n := 0
	for n < len(p)-200 {
		f.n++
		n += copy(p[n:], fmt.Sprintf("\x1b[3%dm%08d the quick brown fox jumps over the lazy dog, again and again and again\x1b[0m\r\n", f.n%8, f.n))
	}
	return n, nil
}
func (f *floodSession) Write(p []byte) (int, error) { return len(p), nil }
func (f *floodSession) Resize(int, int) error       { return nil }
func (f *floodSession) Wait() error                 { <-f.done; return nil }
func (f *floodSession) Close() error                { f.once.Do(func() { close(f.done) }); return nil }

func newPageComputer(t *testing.T, name string) *pageComputer {
	t.Helper()
	host, err := serve.HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatal(err)
	}
	c := &pageComputer{t: t, name: name, host: host, gate: &pageGate{keys: map[string]bool{}, took: map[string]bool{}}}
	c.start()
	return c
}

// start serves c, as kakel there starts.
func (c *pageComputer) start() {
	c.t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	// Only the phones' door is used: Allowed is a key nobody has.
	other, err := serve.HostKey(filepath.Join(c.t.TempDir(), "nobody"))
	if err != nil {
		c.t.Fatal(err)
	}
	allowed, err := serve.ParseAllowed(ssh.MarshalAuthorizedKey(other.PublicKey()), "the test")
	if err != nil {
		c.t.Fatal(err)
	}
	srv, err := serve.Listen(serve.Config{
		Addr: "127.0.0.1:0", HostKey: c.host, Allowed: allowed, OnError: func(error) {},
		Opens:  c.snapshot,
		Phones: c.gate, PhonePairs: c.gate,
		// A sign of life is asked for often, so a page that doesn't give
		// one in time is sent away within the test.
		PhoneAliveEvery: 300 * time.Millisecond, PhoneAliveWithin: 700 * time.Millisecond,
		Attach: c.attach, Watch: c.attach, Open: c.open,
		Screens: func(*serve.Client, string) (serve.PaneSource, error) {
			term, err := uiterm.New(uiterm.Config{Session: newFlood(), Size: ui.Size{Cols: 200, Rows: 60}})
			if err != nil {
				return nil, err
			}
			term.Layout(ui.Size{Cols: 200, Rows: 60})
			return term, nil
		},
		OnGone: func(_ *serve.Client, why error) {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.left = append(c.left, fmt.Sprint(why))
		},
	})
	if err != nil {
		c.t.Fatal(err)
	}
	door := serve.NewPhoneDoor(c.host)
	if _, err := srv.Serve(door); err != nil {
		c.t.Fatal(err)
	}
	c.srv, c.door = srv, door
	c.t.Cleanup(func() { _ = srv.Close() })
}

// stop stops kakel there.
func (c *pageComputer) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.srv.Close()
}

// allow lets the page's key in, an authorized_keys line, as pairing does.
func (c *pageComputer) allow(key string) {
	c.t.Helper()
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(key))
	if err != nil {
		c.t.Fatal(err)
	}
	c.gate.mu.Lock()
	defer c.gate.mu.Unlock()
	c.gate.keys[string(pub.Marshal())] = true
}

func (c *pageComputer) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.streams
}

// pageGate is a computer's serve.PhoneGate: the keys it knows, and the PIN
// it asks for, "" for none.
type pageGate struct {
	mu   sync.Mutex
	keys map[string]bool
	pin  string
	took map[string]bool
	// counted has wrong PINs counted, as kakel does, with left tries
	// left before the lock: from five left each wrong one brings a wait of
	// three seconds, in which no PIN is tried, and none left locks. Unset,
	// every wrong PIN leaves ten.
	counted bool
	left    int
	wait    time.Time
	// secret pairs a browser while it is set, choose with a PIN chosen.
	secret string
	choose bool
}

func (g *pageGate) Ask(phone, hub string, key []byte) (string, serve.PhoneSays, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case !g.keys[string(key)]:
		return "", serve.PhoneSays{}, &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhoneUnpaired}}
	case g.pin == "" || g.took[string(key)]:
		return "pixel", serve.PhoneSays{}, nil
	case g.counted && g.left <= 0:
		return "", serve.PhoneSays{}, &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhoneLocked}}
	case g.counted && time.Now().Before(g.wait):
		return "", serve.PhoneSays{}, &serve.PhoneRefusedError{Says: g.waits()}
	case g.counted:
		return "pixel", serve.PhoneSays{Word: serve.PhonePIN, N: g.left}, nil
	}
	return "pixel", serve.PhoneSays{Word: serve.PhonePIN, N: 10}, nil
}

// waits is the wait on now. g.mu is held.
func (g *pageGate) waits() serve.PhoneSays {
	return serve.PhoneSays{Word: serve.PhoneWait, N: g.left, Wait: int((time.Until(g.wait) + time.Second - 1) / time.Second)}
}

func (g *pageGate) PIN(phone, hub string, key []byte, pin string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.counted && time.Now().Before(g.wait) {
		return &serve.PhoneRefusedError{Says: g.waits()}
	}
	if pin != "" && pin == g.pin {
		g.took[string(key)] = true
		return nil
	}
	if !g.counted {
		return &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhonePIN, N: 10}}
	}
	if pin != "" {
		g.left--
	}
	says := serve.PhoneSays{Word: serve.PhonePIN, N: g.left}
	switch {
	case g.left <= 0:
		g.left = 0
		return &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhoneLocked}}
	case g.left <= 5 && pin != "":
		g.wait = time.Now().Add(3 * time.Second)
		says.Wait = 3
	}
	return &serve.PhoneRefusedError{Says: says}
}

// Pairing implements serve.PhonePairer.
func (g *pageGate) Pairing(phone, hub string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case g.secret == "":
		return ""
	case g.choose:
		return serve.PhonePairPIN
	}
	return serve.PhonePair
}

// Pair implements serve.PhonePairer: the secret pairs one browser.
func (g *pageGate) Pair(phone, hub string, key []byte, ask string, got serve.PhonePairing) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.secret == "" || got.Secret != g.secret {
		return &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhoneUnpaired}}
	}
	if ask == serve.PhonePairPIN && !serve.PhonePINRight(got.PIN) {
		return &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhonePairPIN}}
	}
	g.keys[string(key)], g.took[string(key)] = true, true
	if ask == serve.PhonePairPIN {
		// A new PIN, and so no wrong ones counted, nor a lock.
		g.pin, g.left, g.wait = got.PIN, 10, time.Time{}
	}
	g.secret = ""
	return nil
}

// answer takes a knock for the page, and brings its stream to the server.
func (c *pageComputer) answer(nc *NetworkClient, ticket, _, addr string) {
	ctx := context.Background()
	if addr != PageAddr {
		_ = nc.Refuse(ctx, ticket, "not a page's knock")
		return
	}
	c.mu.Lock()
	door := c.door
	c.streams++
	c.mu.Unlock()
	stream, err := nc.Accept(ctx, ticket, "phone")
	if err != nil {
		return
	}
	_ = door.Bring(ctx, stream, "pixel-id", "the hub")
}

// splice copies between a and b until either ends, and closes both.
func splice(a, b io.ReadWriteCloser) {
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(a, b); done <- struct{}{} }()
	go func() { _, _ = io.Copy(b, a); done <- struct{}{} }()
	<-done
	_ = a.Close()
	_ = b.Close()
}

// tunnel carries the CONNECT r through the phone ph's tunnel.
func tunnel(w http.ResponseWriter, r *http.Request, ph *wgphone.Phone) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	far, err := ph.DialContext(ctx, "tcp", r.Host)
	cancel()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	near, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		_ = far.Close()
		return
	}
	_, _ = rw.WriteString("HTTP/1.1 200 Connection established\r\n\r\n")
	_ = rw.Flush()
	splice(bufferedConn{Conn: near, r: rw.Reader}, far)
}

// bufferedConn is a hijacked connection, read through what was buffered of
// it first.
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }
