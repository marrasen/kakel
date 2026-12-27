package phoneview

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/access"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"

	"github.com/marrasen/kakel/guestlook"
	"github.com/marrasen/kakel/guestview"
	"github.com/marrasen/kakel/internal/sessiontest"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/phoneconn"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/session"
	"github.com/marrasen/kakel/themes"
	"github.com/marrasen/kakel/ui"
)

// The tests' phone: the page in a window of its own, the size of a phone,
// with its connections to computers that are each a real serve.Server on
// this machine's loopback, through a hub that is the test's.

// longest is how long a test waits for what is to come.
const longest = 20 * time.Second

// hub is the hub the page asks: its list, and a stream to each computer.
type hub struct {
	mu    sync.Mutex
	list  []phoneconn.Listed
	comps map[string]*computer
	// scale is the text size the person asks the browser for, 1 if 0.
	scale float32
	// away is how long the page may be out of sight before it hangs up,
	// a minute if 0.
	away time.Duration
}

func (h *hub) Computers(context.Context) ([]phoneconn.Listed, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]phoneconn.Listed(nil), h.list...), nil
}

func (h *hub) Reach(ctx context.Context, device string) (net.Conn, error) {
	h.mu.Lock()
	c := h.comps[device]
	var l phoneconn.Listed
	for _, x := range h.list {
		if x.ID == device {
			l = x
		}
	}
	h.mu.Unlock()
	if c == nil || !l.Online {
		return nil, &phoneconn.ClosedError{Reason: phoneconn.ClosedOffline}
	}
	return c.bring(ctx)
}

// online has the hub say the computer id is on it, or not.
func (h *hub) online(id string, on bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.list {
		if h.list[i].ID == id {
			h.list[i].Online = on
			if !on {
				h.list[i].Seen = time.Date(2026, 5, 4, 18, 40, 0, 0, time.Local)
			}
		}
	}
}

// computer is one of Robin's computers, as kakel there serves the phone.
type computer struct {
	t    *testing.T
	id   string
	host ssh.Signer
	mu   sync.Mutex
	name string
	open []serve.Open
	// progs are the programs of its terminals, by ID.
	progs map[string]*sessiontest.Echo
	n     int
	srv   *serve.Server
	door  *serve.PhoneDoor
	// keys are the browsers it knows, took those that gave the PIN, and
	// pin the PIN, "" for none; left is how many wrong PINs it takes yet
	// before the lock, ten as it starts, and from five left each brings a
	// wait.
	keys map[string]bool
	took map[string]bool
	pin  string
	left int
	wait time.Time
	// waitFor is how long the wait after a wrong PIN is, 3 s if 0.
	waitFor time.Duration
	secret  string
	choose  bool
	// fail has the next pairing fail, as the computer couldn't save it.
	fail bool
	// slow holds each connection back that long before it is answered.
	slow time.Duration
	// stall holds each taking over of a terminal until it is closed, and
	// then fails it, as kakel there stopped under it; stalled counts those
	// held.
	stall   chan struct{}
	stalled int
}

// newComputer serves a computer named name, with terminals titled titles.
func (h *hub) newComputer(t *testing.T, id, name string, titles ...string) *computer {
	t.Helper()
	host, err := serve.HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatal(err)
	}
	c := &computer{t: t, id: id, host: host, name: name, progs: map[string]*sessiontest.Echo{},
		keys: map[string]bool{}, took: map[string]bool{}, left: 10}
	for _, title := range titles {
		c.add(title, "")
	}
	c.start()
	h.mu.Lock()
	h.comps[id] = c
	h.list = append(h.list, phoneconn.Listed{ID: id, Online: true, Page: true, Seen: time.Now()})
	h.mu.Unlock()
	return c
}

// add starts a terminal titled title on c, in the window of phone, "" for
// none.
func (c *computer) add(title, phone string) serve.Open {
	c.n++
	o := serve.Open{ID: fmt.Sprintf("p%d", c.n), Host: "Local", Kind: serve.OpenTerminal, Label: title, Shell: true, State: "opened", Phone: phone}
	c.open = append(c.open, o)
	c.progs[o.ID] = sessiontest.NewEcho("this is "+title+" on "+c.name+"\r\n", "$ ")
	return o
}

func (c *computer) start() {
	c.t.Helper()
	nobody, err := ssh.NewPublicKey(ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)).Public())
	if err != nil {
		c.t.Fatal(err)
	}
	allowed, err := serve.ParseAllowed(ssh.MarshalAuthorizedKey(nobody), "the test")
	if err != nil {
		c.t.Fatal(err)
	}
	attach := func(want serve.Attached, cols, rows int) (session.Session, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		p := c.progs[want.ID]
		if p == nil {
			return nil, errors.New("no such terminal")
		}
		if st := c.stall; st != nil {
			c.stalled++
			c.mu.Unlock()
			<-st
			c.mu.Lock()
			return nil, errors.New("kakel there stopped")
		}
		// Taken over at the size asked, as kakel's own computer does.
		_ = p.Resize(cols, rows)
		return sessiontest.Hold(p), nil
	}
	var srv *serve.Server
	srv, err = serve.Listen(serve.Config{
		Addr: "127.0.0.1:0", HostKey: c.host, Allowed: allowed, OnError: func(error) {},
		Opens:  c.snapshot,
		Attach: attach,
		Open: func(cols, rows int) (session.Session, serve.Attached, error) {
			c.mu.Lock()
			o := c.add("~", "phone-pixel")
			p := c.progs[o.ID]
			c.mu.Unlock()
			_ = p.Resize(cols, rows)
			go srv.Publish(c.snapshot())
			return sessiontest.Hold(p), serve.Attached{ID: o.ID, Host: o.Host, Kind: o.Kind}, nil
		},
		Phones: c, PhonePairs: c,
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

func (c *computer) snapshot() serve.Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return serve.Snapshot{Window: c.name, Run: "run-1", Open: append([]serve.Open(nil), c.open...)}
}

func (c *computer) bring(ctx context.Context) (net.Conn, error) {
	c.mu.Lock()
	door, slow := c.door, c.slow
	c.mu.Unlock()
	if slow > 0 {
		select {
		case <-time.After(slow):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer func() { _ = ln.Close() }()
	a, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		return nil, err
	}
	b, err := ln.Accept()
	if err != nil {
		_ = a.Close()
		return nil, err
	}
	go func() { _ = door.Bring(ctx, b, "phone-pixel", "the hub") }()
	return a, nil
}

// stop stops kakel there.
func (c *computer) stop() {
	c.mu.Lock()
	srv := c.srv
	c.mu.Unlock()
	_ = srv.Close()
}

// set changes c.
func (c *computer) set(do func(c *computer)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	do(c)
}

// prog is the program of the terminal id.
func (c *computer) prog(id string) *sessiontest.Echo {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.progs[id]
}

// Ask implements serve.PhoneGate.
func (c *computer) Ask(phone, hub string, key []byte) (string, serve.PhoneSays, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case !c.keys[string(key)]:
		return "", serve.PhoneSays{}, &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhoneUnpaired}}
	case c.left == 0:
		return "", serve.PhoneSays{}, &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhoneLocked}}
	case time.Now().Before(c.wait):
		return "", serve.PhoneSays{}, &serve.PhoneRefusedError{Says: c.waits()}
	case c.pin == "" || c.took[string(key)]:
		return "pixel", serve.PhoneSays{}, nil
	}
	return "pixel", serve.PhoneSays{Word: serve.PhonePIN, N: c.left}, nil
}

// waits is the wait on now. c.mu is held.
func (c *computer) waits() serve.PhoneSays {
	return serve.PhoneSays{Word: serve.PhoneWait, N: c.left, Wait: int((time.Until(c.wait) + time.Second - 1) / time.Second)}
}

// PIN implements serve.PhoneGate, as kakel counts: from five tries left
// before the lock each wrong PIN brings a wait, and in it no PIN is tried;
// the tenth locks.
func (c *computer) PIN(phone, hub string, key []byte, pin string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case time.Now().Before(c.wait):
		return &serve.PhoneRefusedError{Says: c.waits()}
	case pin == c.pin:
		c.took[string(key)] = true
		return nil
	case pin != "":
		c.left--
	}
	says := serve.PhoneSays{Word: serve.PhonePIN, N: c.left}
	switch {
	case c.left <= 0:
		c.left = 0
		return &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhoneLocked}}
	case c.left <= 5 && pin != "":
		wait := c.waitFor
		if wait == 0 {
			wait = 3 * time.Second
		}
		c.wait = time.Now().Add(wait)
		says.Wait = int((wait + time.Second - 1) / time.Second)
	}
	return &serve.PhoneRefusedError{Says: says}
}

// Pairing implements serve.PhonePairer.
func (c *computer) Pairing(phone, hub string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.secret == "":
		return ""
	case c.choose:
		return serve.PhonePairPIN
	}
	return serve.PhonePair
}

// Pair implements serve.PhonePairer: a secret pairs once.
func (c *computer) Pair(phone, hub string, key []byte, ask string, got serve.PhonePairing) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.secret == "" || got.Secret != c.secret {
		return &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhoneUnpaired}}
	}
	if ask == serve.PhonePairPIN && !serve.PhonePINRight(got.PIN) {
		return &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhonePairPIN}}
	}
	if c.fail {
		c.fail = false
		return &serve.PhoneRefusedError{Says: serve.PhoneSays{Word: serve.PhoneFailed}}
	}
	c.keys[string(key)], c.took[string(key)] = true, true
	if ask == serve.PhonePairPIN {
		c.pin = got.PIN
	}
	c.secret = ""
	return nil
}

// phone is the page, in a window the size of a phone.
type phone struct {
	t     *testing.T
	hub   *hub
	key   ssh.Signer
	win   *gunim.Window
	conns *phoneconn.Conns
	// shells are the page's terminals, by State.Term.Key.
	shells *screen.Shells
	mu     sync.Mutex
	st     State
	terms  []bool
	logs   []string
	back   chan struct{}
	done   chan struct{}
	// secrets takes a secret come to the address while the page is open.
	secrets chan string
	// dropped says the secret was taken off the address.
	dropped bool
	name    string
}

// newHub is a hub with no computers yet.
func newHub() *hub { return &hub{comps: map[string]*computer{}} }

// browserKey is a browser's key.
func browserKey(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// allow has the computers know the browser's key, with the PIN pin.
func (p *phone) allow(pin string, comps ...*computer) {
	for _, c := range comps {
		c.set(func(c *computer) {
			c.keys[string(p.key.PublicKey().Marshal())] = true
			c.pin = pin
		})
	}
}

// open opens the page, dark or light, with secret in its address.
func (h *hub) open(t *testing.T, key ssh.Signer, dark bool, secret string, size geom.Size) *phone {
	t.Helper()
	th := themeOf(t, dark)
	p := &phone{t: t, hub: h, key: key, shells: screen.NewShells(), back: make(chan struct{}, 1), done: make(chan struct{}), secrets: make(chan string, 1), name: shotName(t, dark)}
	conns, err := phoneconn.New(phoneconn.Config{Net: h, Hub: "hub.example", Key: key, Browser: "Firefox",
		Logf: p.logf, Poll: 200 * time.Millisecond, First: 100 * time.Millisecond, Longest: time.Second, Away: h.away})
	if err != nil {
		t.Fatal(err)
	}
	p.conns = conns
	conns.Sight(true)
	wth := guestview.Own(th.Theme, true)
	if h.scale != 0 {
		wth = theme.ScaleText(wth, h.scale)
	}
	p.win = gunimtest.NewWith(t, gunim.WindowOptions{Size: size, Theme: wth})
	p.win.PaintWhenLooked(false)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		defer close(p.done)
		err := Run(ctx, p.win, Config{
			Conns: conns, Shells: p.shells, Theme: th, Touch: true, Secret: secret,
			DropSecret: func() { p.mu.Lock(); p.dropped = true; p.mu.Unlock() },
			Back:       p.back,
			Secrets:    p.secrets,
			OnTerminal: func(open bool) { p.mu.Lock(); p.terms = append(p.terms, open); p.mu.Unlock() },
			Logf:       p.logf,
			OnState:    func(st State) { p.mu.Lock(); p.st = st; p.mu.Unlock() },
		})
		if err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() {
		cancel()
		for {
			select {
			case <-p.done:
				return
			default:
				p.win.Frame(time.Second / 60)
			}
		}
	})
	p.frames(3)
	return p
}

// themeOf is kakel's first dark theme, or its first light one.
func themeOf(t *testing.T, dark bool) look.Themed {
	t.Helper()
	for _, b := range themes.Built() {
		th, err := look.Of(b)
		if err != nil {
			t.Fatal(err)
		}
		if isDark(th) == dark {
			return th
		}
	}
	t.Fatal("no such theme")
	return look.Themed{}
}

func isDark(th look.Themed) bool { return guestlook.Theme{Look: th}.Dark() }

func shotName(t *testing.T, dark bool) string {
	n := strings.TrimPrefix(t.Name(), "Test")
	if i := strings.IndexByte(n, '/'); i >= 0 {
		n = n[:i]
	}
	if dark {
		return n + "-dark"
	}
	return n + "-light"
}

func (p *phone) logf(format string, args ...any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.logs = append(p.logs, fmt.Sprintf(format, args...))
}

// state is what the page shows now.
func (p *phone) state() State {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.st
}

// frames draws n frames.
func (p *phone) frames(n int) {
	for range n {
		p.win.Frame(time.Second / 60)
	}
}

// settle draws until nothing moves.
func (p *phone) settle() { p.frames(90) }

// await draws frames until the page shows what ok says, or fails.
func (p *phone) await(what string, ok func(st State) bool) State {
	defer func() {
		if p.t.Failed() {
			p.mu.Lock()
			p.t.Log(strings.Join(p.logs, "\n"))
			p.mu.Unlock()
		}
	}()
	p.t.Helper()
	for end := time.Now().Add(longest); time.Now().Before(end); {
		if st := p.state(); ok(st) {
			return st
		}
		p.frames(1)
		time.Sleep(5 * time.Millisecond)
	}
	p.t.Fatalf("waiting for %s: the page shows %+v", what, p.state())
	return State{}
}

// given waits for the program of the terminal open, prog, to have been
// given the size the page's screen has, and says it. The size goes to the
// computer as the page lays the terminal out, and comes to the program a
// moment later.
func (p *phone) given(prog *sessiontest.Echo) (cols, rows int) {
	p.t.Helper()
	var want ui.Size
	for end := time.Now().Add(longest); time.Now().Before(end); {
		if st := p.state(); st.Term != nil {
			if sh := p.shells.Get(st.Term.Key); sh != nil {
				want = sh.T.Size()
				if c, r := prog.Size(); c == want.Cols && r == want.Rows {
					return c, r
				}
			}
		}
		p.frames(1)
		time.Sleep(5 * time.Millisecond)
	}
	c, r := prog.Size()
	p.t.Fatalf("the page's screen is %dx%d, and its program was given %dx%d", want.Cols, want.Rows, c, r)
	return 0, 0
}

// press presses a key.
func (p *phone) press(k gi.Key) {
	p.win.Input(gi.KeyPress{Key: k, Time: time.Now()})
	p.frames(2)
}

// typing types text.
func (p *phone) typing(text string) {
	p.win.Input(gi.TextInput{Text: text, Time: time.Now()})
	p.frames(2)
}

// find is the first thing on the page the screen reader would read as
// named name, or one whose name has it, and whether there is one.
func (p *phone) find(name string) (*access.Node, bool) { return findIn(p.win, name) }

// findIn is find in the window w.
func findIn(w *gunim.Window, name string) (*access.Node, bool) {
	var found *access.Node
	var walk func(n *access.Node)
	walk = func(n *access.Node) {
		if found != nil || n == nil {
			return
		}
		if n.Name == name || (len(name) > 3 && strings.Contains(n.Name, name)) {
			found = n
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	if t := w.Access(); t != nil {
		walk(t.Root)
	}
	return found, found != nil
}

// tap taps with a finger what is named name.
func (p *phone) tap(name string) {
	p.t.Helper()
	var n *access.Node
	for end := time.Now().Add(longest); ; {
		var ok bool
		if n, ok = p.find(name); ok {
			break
		}
		if time.Now().After(end) {
			p.shot("not-found")
			p.t.Fatalf("nothing named %q on the page:\n%s", name, p.dump())
		}
		p.frames(1)
	}
	at := n.Bounds.Center()
	p.win.Input(gi.PointerDown{Pos: at, Button: gi.ButtonPrimary, Clicks: 1, Touch: true, Time: time.Now()})
	p.frames(2)
	p.win.Input(gi.PointerUp{Pos: at, Button: gi.ButtonPrimary, Touch: true, Time: time.Now()})
	p.frames(2)
}

// typePIN types pin on the PIN's keys, as a finger does.
func (p *phone) typePIN(pin string) {
	p.t.Helper()
	for _, d := range pin {
		p.tap(string(d))
	}
}

// shot writes what the page shows to the folder KAKEL_SHOTS names.
func (p *phone) shot(name string) {
	p.t.Helper()
	if dir := os.Getenv("KAKEL_SHOTS"); dir != "" {
		gunimtest.WritePNG(p.t, filepath.Join(dir, p.name+"-"+name+".png"), gunimtest.Pixels(p.t, p.win))
	}
}

// moving writes frames of a change as it moves, every few.
func (p *phone) moving(name string, n int) {
	for i := range n {
		if i%3 == 0 {
			p.shot(fmt.Sprintf("%s-%02d", name, i))
		}
		p.frames(1)
	}
}

// logged checks that nothing logged has a secret in it.
func (p *phone) logged(secrets ...string) {
	p.t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, l := range p.logs {
		for _, s := range secrets {
			if s != "" && strings.Contains(l, s) {
				p.t.Errorf("logged %q, with a secret in it", l)
			}
		}
	}
}

// dump is what the screen reader reads of the page, for a test that
// fails to find something.
func (p *phone) dump() string { return dumpOf(p.win) }

// dumpOf is dump of the window w.
func dumpOf(w *gunim.Window) string {
	var b strings.Builder
	var walk func(n *access.Node, depth int)
	walk = func(n *access.Node, depth int) {
		if n == nil {
			return
		}
		focus := ""
		if n.Focused {
			focus = " (focused)"
		}
		fmt.Fprintf(&b, "%s%v %q %v%s\n", strings.Repeat("  ", depth), n.Role, n.Name, n.Bounds, focus)
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	if t := w.Access(); t != nil {
		walk(t.Root, 0)
	}
	return b.String()
}
