//go:build streambench

// The measures behind review/stream-model.md: how a pane's output fares
// over a slow line and on a phone, sent as guest sends it and as serve
// does. Run them with
//
//	go test -tags streambench -run TestStreamModels -v -timeout 60m ./serve/
//
// and STREAMBENCH=name to run only the cases whose name holds it. They
// take a quarter of an hour, so they are kept out of go test ./... .
package serve

import (
	"context"
	"fmt"
	"net"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/guest"
	"github.com/marrasen/kakel/internal/slowlink"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/session"
	"github.com/marrasen/kakel/ui"
	uiterm "github.com/marrasen/kakel/ui/term"
)

// profile is a line and a client at the end of it.
type profile struct {
	name       string
	line       slowlink.Line
	cols, rows int
	// takes is how many bytes a second the client draws, 0 for as fast
	// as they come.
	takes int
}

var profiles = []profile{
	{name: "slow line", line: slowlink.Line{Rate: 125_000, Delay: 75 * time.Millisecond}, cols: 120, rows: 40},
	{name: "phone", line: slowlink.Line{Rate: 250_000, Delay: 75 * time.Millisecond}, cols: 50, rows: 25, takes: 100_000},
}

// model is a way of sending a pane.
type model struct {
	name string
	// connect makes a host with panes and a client connected to it over
	// a line.
	connect func(t *testing.T, p profile, panes map[string]*hostPane) clientEnd
}

// clientEnd is the client: it opens panes, and says how much it was sent.
type clientEnd struct {
	open func(id string) (session.Session, error)
	conn *slowlink.Conn
}

var models = []model{
	{name: "guest", connect: connectGuest},
	{name: "serve before", connect: func(t *testing.T, p profile, panes map[string]*hostPane) clientEnd {
		return connectServe(t, p, panes, sendRaw)
	}},
	{name: "serve, old client", connect: func(t *testing.T, p profile, panes map[string]*hostPane) clientEnd {
		return connectServe(t, p, panes, sendUnpaced)
	}},
	{name: "serve paced", connect: func(t *testing.T, p profile, panes map[string]*hostPane) clientEnd {
		return connectServe(t, p, panes, sendPaced)
	}},
}

// hostPane is a terminal on the host with a program the test plays.
type hostPane struct {
	term *uiterm.Terminal
	prog *benchProgram
}

func newHostPane(t *testing.T, cols, rows int, echo bool) *hostPane {
	prog := &benchProgram{out: make(chan []byte, 4), gone: make(chan struct{}), echo: echo}
	term, err := uiterm.New(uiterm.Config{Session: prog, Size: ui.Size{Cols: cols, Rows: rows}})
	if err != nil {
		t.Fatal(err)
	}
	term.Layout(ui.Size{Cols: cols, Rows: rows})
	t.Cleanup(func() { _ = term.Close() })
	return &hostPane{term: term, prog: prog}
}

// benchProgram is a program whose output the test writes, and which
// says back what is typed, with echo.
type benchProgram struct {
	out  chan []byte
	left []byte
	gone chan struct{}
	once sync.Once
	echo bool
}

func (p *benchProgram) Read(b []byte) (int, error) {
	if len(p.left) == 0 {
		select {
		case p.left = <-p.out:
		case <-p.gone:
			return 0, os.ErrClosed
		}
	}
	n := copy(b, p.left)
	p.left = p.left[n:]
	return n, nil
}

func (p *benchProgram) Write(b []byte) (int, error) {
	if p.echo {
		select {
		case p.out <- append([]byte(nil), b...):
		case <-p.gone:
		}
	}
	return len(b), nil
}

func (p *benchProgram) say(b []byte) {
	select {
	case p.out <- b:
	case <-p.gone:
	}
}

func (p *benchProgram) Resize(int, int) error { return nil }
func (p *benchProgram) Wait() error           { <-p.gone; return nil }
func (p *benchProgram) Close() error          { p.once.Do(func() { close(p.gone) }); return nil }

func connectServe(t *testing.T, p profile, panes map[string]*hostPane, how sendHow) clientEnd {
	t.Helper()
	mine, line := aKey(t, "bench@phone")
	host, err := HostKey(t.TempDir() + "/host_key")
	if err != nil {
		t.Fatal(err)
	}
	keys, err := ParseAllowed([]byte(line), "the bench")
	if err != nil {
		t.Fatal(err)
	}
	ln := slowlink.Listen(p.line)
	attach := func(want Attached, cols, rows int) (session.Session, error) {
		hp := panes[want.ID]
		if hp == nil {
			return nil, errNotShared
		}
		return screen.Watch(hp.term, func(int, int) {}, func() {})
	}
	s, err := Listen(Config{Listeners: []net.Listener{ln}, HostKey: host, Allowed: keys,
		OnError: func(error) {}, Attach: attach})
	if err != nil {
		t.Fatal(err)
	}
	s.sending = how
	t.Cleanup(func() { _ = s.Close() })
	var conn *slowlink.Conn
	w, err := Dial(context.Background(), DialConfig{
		Addr: "bench", Keys: []ssh.Signer{mine}, HostKey: ssh.FixedHostKey(host.PublicKey()),
		Reach: func(context.Context) (net.Conn, error) {
			c, err := ln.Dial()
			conn = c
			return c, err
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if how != sendPaced {
		// A client of an older build says nothing of what it took.
		w.other.Protocol = pacedProtocol - 1
	}
	t.Cleanup(func() { _ = w.Close() })
	return clientEnd{conn: conn, open: func(id string) (session.Session, error) {
		return w.Attach(Open{ID: id}, p.cols, p.rows)
	}}
}

func connectGuest(t *testing.T, p profile, panes map[string]*hostPane) clientEnd {
	t.Helper()
	h, err := guest.NewHost(guest.HostConfig{
		Ask: func(context.Context, guest.Request) bool { return true },
		Open: func(id string) (guest.PaneSource, error) {
			if hp := panes[id]; hp != nil {
				return hp.term, nil
			}
			return nil, errNotShared
		},
		OnError: func(error) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	ln := slowlink.Listen(p.line)
	go func() { _ = h.Serve(ln) }()
	t.Cleanup(func() { h.End(guest.ReasonStopped) })
	st := guest.State{HostName: "bench", CanType: true}
	for id := range panes {
		st.Panes = append(st.Panes, guest.Pane{ID: id, Title: id, Kind: guest.KindTerminal, Cols: p.cols, Rows: p.rows})
	}
	if err := h.Publish(st); err != nil {
		t.Fatal(err)
	}
	conn, err := ln.Dial()
	if err != nil {
		t.Fatal(err)
	}
	k, err := guest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	gs, err := guest.Dial(context.Background(), conn, guest.Options{Secret: h.Secret(), Key: k})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gs.Close() })
	if err := gs.Join(context.Background(), "bench", "a phone"); err != nil {
		t.Fatal(err)
	}
	benchWait(t, "the guest is let in", 30*time.Second, func() bool { return gs.View().Phase == guest.PhaseIn })
	return clientEnd{conn: conn, open: func(id string) (session.Session, error) {
		return gs.Pane(context.Background(), id)
	}}
}

func benchWait(t *testing.T, what string, most time.Duration, ok func() bool) bool {
	t.Helper()
	for end := time.Now().Add(most); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Logf("never: %s", what)
			return false
		}
	}
	return true
}

// gated is a client's side of a session that draws no faster than it
// takes, and that can be paused, as a phone in a pocket is.
type gated struct {
	session.Session
	takes  int
	owed   time.Duration
	paused atomic.Bool
	resume chan struct{}
}

func (g *gated) wait() {
	for g.paused.Load() {
		<-g.resume
	}
	if g.owed > 0 {
		time.Sleep(g.owed)
		g.owed = 0
	}
}

func (g *gated) owe(n int) {
	if g.takes > 0 {
		g.owed = time.Duration(float64(n) / float64(g.takes) * float64(time.Second))
	}
}

func (g *gated) Read(p []byte) (int, error) {
	g.wait()
	n, err := g.Session.Read(p)
	g.owe(n)
	return n, err
}

func (g *gated) pause() { g.paused.Store(true) }
func (g *gated) unpause() {
	g.paused.Store(false)
	select {
	case g.resume <- struct{}{}:
	default:
	}
}

// gatedScreens is gated for a session that hands over screens.
type gatedScreens struct {
	*gated
	sr session.ScreenReader
}

func (g gatedScreens) ReadScreen(b []byte) (int, *session.Screen, error) {
	g.wait()
	n, scr, err := g.sr.ReadScreen(b)
	if scr != nil {
		n += len(scr.Draw)
	}
	g.owe(n)
	if scr != nil {
		n -= len(scr.Draw)
	}
	return n, scr, err
}

// clientPane is a pane drawn at the client.
type clientPane struct {
	term *uiterm.Terminal
	gate *gated
	sess session.Session
}

func openClient(t *testing.T, c clientEnd, p profile, id string) *clientPane {
	t.Helper()
	sess, err := c.open(id)
	if err != nil {
		t.Fatal(err)
	}
	g := &gated{Session: sess, takes: p.takes, resume: make(chan struct{}, 1)}
	var wrapped session.Session = g
	if sr, ok := sess.(session.ScreenReader); ok {
		wrapped = gatedScreens{gated: g, sr: sr}
	}
	term, err := uiterm.New(uiterm.Config{Session: wrapped, Size: ui.Size{Cols: p.cols, Rows: p.rows}})
	if err != nil {
		t.Fatal(err)
	}
	term.Layout(ui.Size{Cols: p.cols, Rows: p.rows})
	t.Cleanup(func() { _ = term.Close() })
	return &clientPane{term: term, gate: g, sess: sess}
}

// What the programs write.

var seqRe = regexp.MustCompile(`seq=(\d+)`)

// lastSeq is the highest seq= on a screen.
func lastSeq(text string) int {
	best := -1
	for _, m := range seqRe.FindAllStringSubmatch(text, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil {
			best = max(best, n)
		}
	}
	return best
}

func logLine(seq int) []byte {
	return fmt.Appendf(nil, "2026-12-03T12:%02d:%02d.%03d \x1b[32mINFO\x1b[0m seq=%06d request handled in %dms path=/api/v1/items/%d\r\n",
		seq/60000%60, seq/1000%60, seq%1000, seq, seq%97, seq*7%10007)
}

// workload writes to a pane until it is done.
type workload struct {
	name  string
	write func(hp *hostPane, cols, rows int)
}

var workloads = []workload{
	{name: "idle shell", write: func(hp *hostPane, cols, rows int) {
		hp.prog.say([]byte("\x1b[1;34m~/src/kakel\x1b[0m $ "))
		time.Sleep(5 * time.Second)
	}},
	{name: "ls -R of a big tree", write: func(hp *hostPane, cols, rows int) {
		for i := range 60000 {
			var b []byte
			if i%40 == 0 {
				b = fmt.Appendf(nil, "\r\n\x1b[1;34m./src/pkg/dir%04d\x1b[0m:\r\n", i/40)
			}
			b = fmt.Appendf(b, "file_%05d.go  ", i)
			if i%4 == 3 {
				b = append(b, "\r\n"...)
			}
			hp.prog.say(b)
		}
	}},
	{name: "full-screen scrolling (vim)", write: func(hp *hostPane, cols, rows int) {
		hp.prog.say([]byte("\x1b[?1049h\x1b[H\x1b[2J"))
		tick := time.NewTicker(time.Second / 60)
		defer tick.Stop()
		for i := range 600 {
			<-tick.C
			hp.prog.say(fmt.Appendf(nil, "\x1b[1;%dr\x1b[%d;1H\n\x1b[K\x1b[33m%4d\x1b[0m func handle%d(w http.ResponseWriter, r *http.Request) { // %s\x1b[r\x1b[%d;1H\x1b[7m main.go  line %d of 9000 \x1b[0m\x1b[K\x1b[%d;6H",
				rows-1, rows-1, i, i, strings.Repeat("x", i%40), rows, i, rows-1))
		}
	}},
	{name: "full-screen redraws (htop)", write: func(hp *hostPane, cols, rows int) {
		tick := time.NewTicker(time.Second / 2)
		defer tick.Stop()
		for i := range 20 {
			<-tick.C
			var b []byte
			b = append(b, "\x1b[H"...)
			for r := range rows {
				b = fmt.Appendf(b, "\x1b[%d;1H\x1b[32m%5d\x1b[0m \x1b[1mrdp\x1b[0m  20 0 \x1b[36m%5.1f\x1b[0m %4.1f ", r+1, 1000+r, float64((i*r)%1000)/10, float64(r%50)/10)
				line := fmt.Sprintf("/usr/bin/program-%d --flag=%d", r, i)
				b = append(b, line[:min(len(line), max(0, cols-35))]...)
				b = append(b, "\x1b[K"...)
			}
			hp.prog.say(b)
		}
	}},
	{name: "log flood", write: func(hp *hostPane, cols, rows int) {
		end := time.Now().Add(6 * time.Second)
		for i := 0; time.Now().Before(end); i++ {
			hp.prog.say(logLine(i))
		}
	}},
}

var results struct {
	mu   sync.Mutex
	rows [][]string
}

func record(cells ...string) {
	results.mu.Lock()
	defer results.mu.Unlock()
	results.rows = append(results.rows, cells)
}

func runs(name string) bool {
	only := os.Getenv("STREAMBENCH")
	return only == "" || strings.Contains(name, only)
}

func kb(n int64) string {
	if n < 10_000 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.0f KB", float64(n)/1000)
}

func secs(d time.Duration) string {
	if d < 0 {
		return "never (60 s)"
	}
	return fmt.Sprintf("%.2f s", d.Seconds())
}

// settle waits for the client's screen to be the host's, and says how
// long it took, or -1 when it never was in most.
func settle(host, client *uiterm.Terminal, most time.Duration) time.Duration {
	start := time.Now()
	for time.Since(start) < most {
		if host.Text() == client.Text() {
			return time.Since(start)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return -1
}

func TestStreamModels(t *testing.T) {
	for _, p := range profiles {
		for _, w := range workloads {
			for _, m := range models {
				name := p.name + "/" + w.name + "/" + m.name
				if !runs(name) {
					continue
				}
				t.Run(name, func(t *testing.T) { measureWorkload(t, p, w, m) })
			}
		}
		for _, m := range models {
			if name := p.name + "/pause/" + m.name; runs(name) {
				t.Run(name, func(t *testing.T) { measurePause(t, p, m) })
			}
			if name := p.name + "/late joiner/" + m.name; runs(name) {
				t.Run(name, func(t *testing.T) { measureJoiner(t, p, m) })
			}
			if name := p.name + "/flood beside/" + m.name; runs(name) {
				t.Run(name, func(t *testing.T) { measureBeside(t, p, m) })
			}
		}
	}
	results.mu.Lock()
	defer results.mu.Unlock()
	var out strings.Builder
	for _, r := range results.rows {
		out.WriteString("| " + strings.Join(r, " | ") + " |\n")
	}
	t.Logf("\n%s", out.String())
}

// measureWorkload runs w in a pane and says how much was sent, and how
// long after the program stopped the client had what the host has.
func measureWorkload(t *testing.T, p profile, w workload, m model) {
	hp := newHostPane(t, p.cols, p.rows, true)
	c := m.connect(t, p, map[string]*hostPane{"p": hp})
	cp := openClient(t, c, p, "p")
	benchWait(t, "the first screen", 30*time.Second, func() bool { return settle(hp.term, cp.term, time.Second) >= 0 })
	before := c.conn.Received()
	start := time.Now()
	var echo []time.Duration
	done := make(chan struct{})
	go func() { defer close(done); w.write(hp, p.cols, p.rows) }()
	if w.name == "idle shell" {
		// Somebody types, a key at a time.
		for i := range 10 {
			key := string(rune('a' + i))
			typed := time.Now()
			_, _ = cp.sess.Write([]byte(key))
			if benchWait(t, "the echo", 10*time.Second, func() bool {
				return strings.Contains(cp.term.Text(), "$ abcdefghij"[:3+i])
			}) {
				echo = append(echo, time.Since(typed))
			}
			time.Sleep(300 * time.Millisecond)
		}
	}
	<-done
	wrote := time.Since(start)
	lag := settle(hp.term, cp.term, 60*time.Second)
	sent := c.conn.Received() - before
	extra := ""
	if len(echo) > 0 {
		slices.Sort(echo)
		extra = "echo median " + secs(echo[len(echo)/2]) + ", worst " + secs(echo[len(echo)-1])
	}
	t.Logf("%s: sent %s in %v, client alike %v after the program stopped %s", m.name, kb(sent), wrote.Round(time.Millisecond), secs(lag), extra)
	record(p.name, w.name, m.name, kb(sent), secs(lag), extra)
}

// steadyLog writes a log at rate bytes a second until stop, and says
// the last seq written.
func steadyLog(hp *hostPane, rate int, stop <-chan struct{}, last *atomic.Int64) {
	line := len(logLine(0))
	every := time.Duration(float64(line) / float64(rate) * float64(time.Second) * 10)
	tick := time.NewTicker(every)
	defer tick.Stop()
	for seq := 0; ; {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		var b []byte
		for range 10 {
			b = append(b, logLine(seq)...)
			seq++
		}
		hp.prog.say(b)
		last.Store(int64(seq - 1))
	}
}

// measurePause has the client stop drawing for ten seconds of a steady
// log, and says how long it took to show the host's screen again, and
// how much was sent to do it.
func measurePause(t *testing.T, p profile, m model) {
	hp := newHostPane(t, p.cols, p.rows, false)
	c := m.connect(t, p, map[string]*hostPane{"p": hp})
	cp := openClient(t, c, p, "p")
	stop := make(chan struct{})
	defer close(stop)
	var last atomic.Int64
	go steadyLog(hp, 60_000, stop, &last)
	time.Sleep(3 * time.Second)
	cp.gate.pause()
	time.Sleep(10 * time.Second)
	target := int(last.Load())
	before := c.conn.Received()
	start := time.Now()
	cp.gate.unpause()
	ok := benchWait(t, "catching up", 60*time.Second, func() bool { return lastSeq(cp.term.Text()) >= target })
	took := time.Since(start)
	if !ok {
		took = -1
	}
	sent := c.conn.Received() - before
	t.Logf("%s: caught up in %s, %s sent after the pause", m.name, secs(took), kb(sent))
	record(p.name, "10 s pause in a 60 KB/s log", m.name, kb(sent), secs(took), "")
}

// measureJoiner opens the pane at a client while a log runs, and says
// how long until it showed what the host does, and how much it was sent
// by then.
func measureJoiner(t *testing.T, p profile, m model) {
	hp := newHostPane(t, p.cols, p.rows, false)
	c := m.connect(t, p, map[string]*hostPane{"p": hp})
	stop := make(chan struct{})
	defer close(stop)
	var last atomic.Int64
	go steadyLog(hp, 60_000, stop, &last)
	time.Sleep(3 * time.Second)
	target := int(last.Load())
	before := c.conn.Received()
	start := time.Now()
	cp := openClient(t, c, p, "p")
	var first time.Duration = -1
	ok := benchWait(t, "the joiner sees now", 60*time.Second, func() bool {
		s := lastSeq(cp.term.Text())
		if first < 0 && s >= 0 {
			first = time.Since(start)
		}
		return s >= target
	})
	took := time.Since(start)
	if !ok {
		took = -1
	}
	sent := c.conn.Received() - before
	t.Logf("%s: first lines in %s, now in %s, %s sent", m.name, secs(first), secs(took), kb(sent))
	record(p.name, "late joiner, 60 KB/s log", m.name, kb(sent), secs(took), "first lines in "+secs(first))
}

// measureBeside floods one pane and types in another, and says how long
// each key took to come back, and how long the control channel took.
func measureBeside(t *testing.T, p profile, m model) {
	flood := newHostPane(t, p.cols, p.rows, false)
	echo := newHostPane(t, p.cols, p.rows, true)
	c := m.connect(t, p, map[string]*hostPane{"flood": flood, "echo": echo})
	ep := openClient(t, c, p, "echo")
	_ = openClient(t, c, p, "flood")
	echo.prog.say([]byte("$ "))
	benchWait(t, "the prompt", 30*time.Second, func() bool { return strings.Contains(ep.term.Text(), "$") })
	stop := make(chan struct{})
	go func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			flood.prog.say(logLine(i))
		}
	}()
	defer close(stop)
	time.Sleep(3 * time.Second)
	var echoes []time.Duration
	typed := ""
	for i := range 6 {
		key := string(rune('a' + i))
		typed += key
		at := time.Now()
		_, _ = ep.sess.Write([]byte(key))
		if benchWait(t, "the echo", 60*time.Second, func() bool { return strings.Contains(ep.term.Text(), "$ "+typed) }) {
			echoes = append(echoes, time.Since(at))
		} else {
			echoes = append(echoes, time.Minute)
		}
		time.Sleep(200 * time.Millisecond)
	}
	sort.Slice(echoes, func(i, j int) bool { return echoes[i] < echoes[j] })
	t.Logf("%s: echo beside a flood, median %s, worst %s", m.name, secs(echoes[len(echoes)/2]), secs(echoes[len(echoes)-1]))
	record(p.name, "echo beside a flood", m.name, "", "median "+secs(echoes[len(echoes)/2]), "worst "+secs(echoes[len(echoes)-1]))
}
