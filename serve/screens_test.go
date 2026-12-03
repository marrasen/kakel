package serve

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/slowlink"
	"github.com/marrasen/kakel/ui"
	uiterm "github.com/marrasen/kakel/ui/term"
)

// played is a program a test plays: what it writes is sent down out,
// and what is typed to it is kept.
type played struct {
	out  chan []byte
	left []byte
	gone chan struct{}
	once sync.Once

	mu   sync.Mutex
	took []byte
}

func newPlayed() *played { return &played{out: make(chan []byte, 64), gone: make(chan struct{})} }

func (p *played) Read(b []byte) (int, error) {
	if len(p.left) == 0 {
		select {
		case p.left = <-p.out:
		case <-p.gone:
			select {
			case p.left = <-p.out:
			default:
				return 0, io.EOF
			}
		}
	}
	n := copy(b, p.left)
	p.left = p.left[n:]
	return n, nil
}

func (p *played) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.took = append(p.took, b...)
	return len(b), nil
}

func (p *played) typed() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return string(p.took)
}

func (p *played) Resize(int, int) error { return nil }
func (p *played) Wait() error           { <-p.gone; return nil }
func (p *played) Close() error          { p.once.Do(func() { close(p.gone) }); return nil }

// playedTerminal is a terminal of cols by rows with a program of the
// test's.
func playedTerminal(t *testing.T, cols, rows int) (*uiterm.Terminal, *played) {
	t.Helper()
	p := newPlayed()
	term, err := uiterm.New(uiterm.Config{Session: p, Size: ui.Size{Cols: cols, Rows: rows}})
	if err != nil {
		t.Fatal(err)
	}
	term.Layout(ui.Size{Cols: cols, Rows: rows})
	t.Cleanup(func() { _ = term.Close() })
	return term, p
}

// play has the program write, and waits for the terminal to have it.
// The title says it has.
func play(t *testing.T, term *uiterm.Terminal, p *played, text, title string) {
	t.Helper()
	p.out <- fmt.Appendf(nil, "%s\x1b]2;%s\x07", text, title)
	within(t, "the terminal takes "+title, 10*time.Second, func() bool { return term.Title() == title })
}

// shownOn is a terminal drawing pane, as a client draws it.
func shownOn(t *testing.T, pane *ScreenPane) *uiterm.Terminal {
	t.Helper()
	term, err := uiterm.New(uiterm.Config{Session: pane, Size: ui.Size{Cols: 80, Rows: 24}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = term.Close() })
	return term
}

// keeper is a pane that only keeps what it is typed, and is followed
// by whoever the test has write to it.
type keeper struct {
	mu   sync.Mutex
	sent []byte
	f    uiterm.Follower
}

func (p *keeper) Follow(f uiterm.Follower) func() {
	p.mu.Lock()
	p.f = f
	p.mu.Unlock()
	f.Screen(80, 24, []byte("screen"))
	return func() {}
}
func (p *keeper) CatchUp(f uiterm.Follower) { f.Screen(80, 24, []byte("again")) }
func (p *keeper) Lane() uiterm.Lane         { return keeperLane{p} }

// keeperLane takes all that is typed at once.
type keeperLane struct{ p *keeper }

func (l keeperLane) Type(b []byte) int {
	l.p.mu.Lock()
	defer l.p.mu.Unlock()
	l.p.sent = append(l.p.sent, b...)
	return len(b)
}
func (l keeperLane) Room() <-chan struct{} { return nil }
func (l keeperLane) Drop()                 {}
func (l keeperLane) Close()                {}

// follower is who follows it, once somebody does.
func (p *keeper) follower(t *testing.T) (f uiterm.Follower) {
	t.Helper()
	within(t, "somebody follows", 10*time.Second, func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		f = p.f
		return f != nil
	})
	return f
}

func (p *keeper) got() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return string(p.sent)
}

// screensRig is a window showing panes as screens to clients, each held
// to the scope scope gives it, and the sizes it was asked to set.
type screensRig struct {
	srv     *Server
	wins    []*Window
	clients []*Client
	sizes   *sizesSet
	// asked counts the calls to Screens.
	asked atomic.Int32
}

// serveScreens serves panes as screens to n clients, over line when it
// is not nil.
func serveScreens(t *testing.T, n int, panes map[string]PaneSource, scope func(i int) *Scope, line *slowlink.Line) *screensRig {
	t.Helper()
	return serveScreensWith(t, nil, n, panes, scope, line)
}

// serveScreensWith is serveScreens, with its Config as change has it.
func serveScreensWith(t *testing.T, change func(*Config), n int, panes map[string]PaneSource, scope func(i int) *Scope,
	line *slowlink.Line) *screensRig {
	t.Helper()
	r := &screensRig{sizes: &sizesSet{}}
	var keys []ssh.Signer
	var lines []string
	for i := range n {
		k, l := aKey(t, fmt.Sprintf("client%d@test", i))
		keys = append(keys, k)
		lines = append(lines, l)
	}
	host, err := HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatal(err)
	}
	allowed, err := ParseAllowed([]byte(strings.Join(lines, "\n")), "the test")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	joined := make(chan *Client, n)
	cfg := Config{
		HostKey: host, Allowed: allowed, OnError: func(error) {},
		Opens:    func() Snapshot { return viewPanes },
		SizePane: r.sizes.set,
		Screens: func(c *Client, id string) (PaneSource, error) {
			r.asked.Add(1)
			mu.Lock()
			defer mu.Unlock()
			if p := panes[id]; p != nil {
				return p, nil
			}
			return nil, errors.New("no such pane")
		},
		ScopeFor: func(c *Client) *Scope {
			for i, k := range keys {
				if string(k.PublicKey().Marshal()) == c.key && scope != nil {
					return scope(i)
				}
			}
			return nil
		},
		OnJoin: func(c *Client) { joined <- c },
	}
	var reach func(context.Context) (net.Conn, error)
	if line != nil {
		ln := slowlink.Listen(*line)
		cfg.Listeners = []net.Listener{ln}
		reach = func(context.Context) (net.Conn, error) { return ln.Dial() }
	} else {
		cfg.Addr = "127.0.0.1:0"
	}
	if change != nil {
		change(&cfg)
	}
	r.srv, err = Listen(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.srv.Close() })
	for i := range n {
		addr := "phone"
		if line == nil {
			addr = r.srv.Addr()
		}
		w, err := Dial(context.Background(), DialConfig{Addr: addr, Keys: []ssh.Signer{keys[i]},
			HostKey: ssh.FixedHostKey(host.PublicKey()), Reach: reach})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = w.Close() })
		select {
		case c := <-joined:
			r.clients = append(r.clients, c)
		case <-time.After(5 * time.Second):
			t.Fatal("the client never joined")
		}
		<-w.Listed()
		r.wins = append(r.wins, w)
	}
	return r
}

// screens opens pane id as screens on the i'th client.
func (r *screensRig) screens(t *testing.T, i int, id string) *ScreenPane {
	t.Helper()
	p, err := r.wins[i].Screens(context.Background(), id)
	if err != nil {
		t.Fatalf("screens of %s: %v", id, err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

// A pane is shown as its screen and what its program writes after, and
// what is typed reaches the program.
func TestAPaneIsShownAsScreens(t *testing.T) {
	term, p := playedTerminal(t, 40, 10)
	r := serveScreens(t, 1, map[string]PaneSource{"p1": term}, nil, nil)
	play(t, term, p, "before\r\n", "one")
	pane := r.screens(t, 0, "p1")
	there := shownOn(t, pane)
	within(t, "the screen", 10*time.Second, func() bool { return there.Title() == "one" })
	play(t, term, p, "after\r\n", "two")
	within(t, "what followed", 10*time.Second, func() bool { return there.Title() == "two" })
	if a, b := term.Text(), there.Text(); a != b {
		t.Errorf("the host has\n%s\nand the client\n%s", a, b)
	}
	if _, err := pane.Write([]byte("typed")); err != nil {
		t.Fatal(err)
	}
	within(t, "the program to be typed to", 10*time.Second, func() bool { return p.typed() == "typed" })
}

// A pane goes on through its program ending and another being started.
func TestScreensGoOnThroughARestart(t *testing.T) {
	term, p := playedTerminal(t, 40, 10)
	r := serveScreens(t, 1, map[string]PaneSource{"p1": term}, nil, nil)
	pane := r.screens(t, 0, "p1")
	there := shownOn(t, pane)
	play(t, term, p, "first\r\n", "one")
	within(t, "the first", 10*time.Second, func() bool { return there.Title() == "one" })
	_ = p.Close()
	within(t, "it ended", 10*time.Second, pane.Ended)
	_, _ = pane.Write([]byte("to nobody"))
	term.Say("the program has gone")
	within(t, "what the window said", 10*time.Second, func() bool { return strings.Contains(there.Text(), "has gone") })

	again := newPlayed()
	if err := term.Restart(again); err != nil {
		t.Fatal(err)
	}
	within(t, "it started", 10*time.Second, func() bool { return !pane.Ended() })
	play(t, term, again, "second", "two")
	within(t, "the second", 10*time.Second, func() bool { return there.Title() == "two" })
	if a, b := term.Text(), there.Text(); a != b {
		t.Errorf("the host has\n%s\nand the client\n%s", a, b)
	}
	_, _ = pane.Write([]byte("typed"))
	within(t, "typing in the second", 10*time.Second, func() bool { return strings.HasSuffix(again.typed(), "typed") })
	if got := again.typed(); strings.Contains(got, "nobody") {
		t.Errorf("the second program was typed %q", got)
	}
	// One opened on a pane whose program has ended hears so.
	_ = again.Close()
	within(t, "it ended again", 10*time.Second, pane.Ended)
	late := r.screens(t, 0, "p1")
	seen := shownOn(t, late)
	within(t, "it shows what it left", 10*time.Second, func() bool { return late.Ended() && strings.Contains(seen.Text(), "second") })
}

// A program that ended and was started again before the client was
// told of either still counts: what is typed for the one is not for the
// other.
func TestAProgramStartedMeanwhileCountsOnScreens(t *testing.T) {
	src := &keeper{}
	r := serveScreens(t, 1, map[string]PaneSource{"p1": src}, nil, nil)
	pane := r.screens(t, 0, "p1")
	f := src.follower(t)
	f.Ended()
	f.Started()
	// Not read yet, so not known of.
	_, _ = pane.Write([]byte("old"))
	go func() { _, _ = io.Copy(io.Discard, pane) }()
	within(t, "the client to know", 10*time.Second, func() bool { return pane.begun() == 1 })
	_, _ = pane.Write([]byte("new"))
	within(t, "it types", 10*time.Second, func() bool { return src.got() != "" })
	if got := src.got(); got != "new" {
		t.Errorf("%q was typed", got)
	}
}

// What a client types reaches the pane only while its scope lets it
// type: switched to watch, not one more key goes, and switched back,
// they go again.
func TestScreensTypeOnlyWhileTheClientMay(t *testing.T) {
	src := &keeper{}
	r := serveScreens(t, 1, map[string]PaneSource{"p1": src}, func(int) *Scope {
		return &Scope{Panes: []string{"p1"}}
	}, nil)
	pane := r.screens(t, 0, "p1")
	go func() { _, _ = io.Copy(io.Discard, pane) }()
	// A client's own program, which minds nothing it is told, and types
	// all the while.
	stop := make(chan struct{})
	var typing sync.WaitGroup
	typing.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				if _, err := pane.Write([]byte(".")); err != nil {
					return
				}
				time.Sleep(time.Millisecond)
			}
		}
	})
	time.Sleep(50 * time.Millisecond)
	if got := src.got(); got != "" {
		t.Fatalf("%d bytes were typed by a client that only watches", len(got))
	}
	c := r.clients[0]
	for range 10 {
		r.srv.SetScope(c, &Scope{Panes: []string{"p1"}, Type: true})
		was := len(src.got())
		within(t, "the client to type", 10*time.Second, func() bool { return len(src.got()) > was })
		r.srv.SetScope(c, &Scope{Panes: []string{"p1"}})
		was = len(src.got())
		time.Sleep(30 * time.Millisecond)
		if got := len(src.got()); got != was {
			t.Fatalf("%d bytes were typed once it only watched", got-was)
		}
	}
	close(stop)
	typing.Wait()
}

// What a client says fits a pane sizes it, as the claims of sizes.go
// decide; typing takes the pane back; closing gives the size back.
func TestFitsSizeThePaneAndAreGivenBack(t *testing.T) {
	a, b := &keeper{}, &keeper{}
	r := serveScreens(t, 2, map[string]PaneSource{"p1": a, "p2": b}, nil, nil)
	first := r.screens(t, 0, "p1")
	second := r.screens(t, 1, "p1")
	go func() { _, _ = io.Copy(io.Discard, first) }()
	go func() { _, _ = io.Copy(io.Discard, second) }()
	first.Fit(100, 30)
	r.sizes.waitSized(t, "p1 100x30")
	// The newer claim wins.
	second.Fit(90, 20)
	r.sizes.waitSized(t, "p1 90x20")
	// Typing takes it back.
	_, _ = first.Write([]byte("x"))
	r.sizes.waitSized(t, "p1 100x30")
	// Zero gives it up, to the other.
	first.Fit(0, 0)
	r.sizes.waitSized(t, "p1 90x20")
	// Closing the last gives it back to the window.
	_ = first.Close()
	_ = second.Close()
	r.sizes.waitSized(t, "p1 0x0")

	// No larger than mostFitCols by mostFitRows.
	other := r.screens(t, 0, "p2")
	other.Fit(mostScreenCols, mostScreenRows)
	r.sizes.waitSized(t, fmt.Sprintf("p2 %dx%d", mostFitCols, mostFitRows))
}

// With SmallestSize, a pane two clients size is the smallest of them each
// way, and the other's alone once one gives it up.
func TestTheSmallestSizeOfSeveral(t *testing.T) {
	r := serveScreensWith(t, func(c *Config) { c.SmallestSize = true }, 2, map[string]PaneSource{"p1": &keeper{}}, nil, nil)
	first := r.screens(t, 0, "p1")
	second := r.screens(t, 1, "p1")
	go func() { _, _ = io.Copy(io.Discard, first) }()
	go func() { _, _ = io.Copy(io.Discard, second) }()
	second.Fit(80, 40)
	r.sizes.waitSized(t, "p1 80x40")
	first.Fit(120, 30)
	r.sizes.waitSized(t, "p1 80x30")
	// Typing changes nothing.
	_, _ = first.Write([]byte("x"))
	time.Sleep(100 * time.Millisecond)
	r.sizes.waitSized(t, "p1 80x30")
	_ = second.Close()
	r.sizes.waitSized(t, "p1 120x30")
}

// A client that only watches sizes the pane it is shown, where it may
// set sizes: the client's size wins, whoever types. Once the host sets
// the size it sizes nothing.
func TestAWatchersFitSizesThePane(t *testing.T) {
	r := serveScreens(t, 1, map[string]PaneSource{"p1": &keeper{}}, func(int) *Scope {
		return &Scope{Panes: []string{"p1"}}
	}, nil)
	pane := r.screens(t, 0, "p1")
	go func() { _, _ = io.Copy(io.Discard, pane) }()
	pane.Fit(100, 30)
	r.sizes.waitSized(t, "p1 100x30")
	// Its scope changed, still watching, its size stays.
	r.srv.SetScope(r.clients[0], &Scope{Panes: []string{"p1", "p2"}})
	time.Sleep(100 * time.Millisecond)
	r.sizes.waitSized(t, "p1 100x30")
	// The host sizes it: the watcher's size counts no more.
	r.srv.SetSizeBy(r.clients[0], SizeByHost)
	r.sizes.waitSized(t, "p1 0x0")
}

// A client that says size after size has the pane sized no faster than
// a page settles, and the latest it said is taken in the end.
func TestFitsArePaced(t *testing.T) {
	r := serveScreens(t, 1, map[string]PaneSource{"p1": &keeper{}}, nil, nil)
	pane := r.screens(t, 0, "p1")
	go func() { _, _ = io.Copy(io.Discard, pane) }()
	start := time.Now()
	for i := range 100 {
		pane.Fit(50+i, 20)
		time.Sleep(5 * time.Millisecond)
	}
	took := time.Since(start)
	r.sizes.waitSized(t, "p1 149x20")
	most := fitBurst + int(took/fitPaneEvery) + 2
	if got := r.sizes.said(); len(got) > most {
		t.Errorf("the pane was sized %d times in %v: %v", len(got), took, got)
	}
}

// A pane that floods a slow line holds up neither another pane's typing
// and output nor the control channel.
func TestAFloodingPaneHoldsUpNothingElseOnScreens(t *testing.T) {
	const bound = time.Second
	flood := &keeper{}
	term, p := playedTerminal(t, 80, 24)
	// 4 Mbit/s, 150 ms there and back: what may be on its way of the
	// flood is a quarter of a second of it.
	r := serveScreens(t, 1, map[string]PaneSource{"p1": flood, "p2": term}, nil,
		&slowlink.Line{Rate: 500_000, Delay: 75 * time.Millisecond})
	w := r.wins[0]
	fl := r.screens(t, 0, "p1")
	go func() { _, _ = io.Copy(io.Discard, fl) }()
	f := flood.follower(t)
	stop := make(chan struct{})
	var flooding sync.WaitGroup
	flooding.Go(func() {
		line := bytes.Repeat([]byte("a line of a flood that nobody reads\r\n"), 100)
		for {
			select {
			case <-stop:
				return
			default:
				f.Write(line)
				time.Sleep(time.Millisecond)
			}
		}
	})
	defer func() { close(stop); flooding.Wait() }()

	pane := r.screens(t, 0, "p2")
	there := shownOn(t, pane)
	// Long enough for the flood to fill all it may of the line.
	time.Sleep(2 * time.Second)
	var worst time.Duration
	for i := range 5 {
		word := fmt.Sprintf("ping-%d", i)
		if _, err := pane.Write([]byte(word)); err != nil {
			t.Fatal(err)
		}
		worst = max(worst, within(t, "a key", bound, func() bool { return strings.HasSuffix(p.typed(), word) }))
		p.out <- []byte("\r\npong-" + word)
		worst = max(worst, within(t, "an answer", bound, func() bool { return strings.Contains(there.Text(), "pong-"+word) }))
		focus := fmt.Sprintf("pane-%d", i)
		r.srv.SetFocus(focus)
		worst = max(worst, within(t, "the control channel", bound, func() bool { return w.HostIn() == focus }))
	}
	t.Logf("slowest answer behind the flood: %v", worst)
}

// A client that reads nothing is sent no more than screensOnItsWay, and
// more as it says it took it. One that says it took more than it was
// sent is cut off.
func TestLittleIsOnItsWayOnScreens(t *testing.T) {
	src := &keeper{}
	r := serveScreens(t, 1, map[string]PaneSource{"p1": src}, nil, nil)
	ch, reqs, err := r.wins[0].client.OpenChannel(chanScreens, ssh.Marshal(openScreens{ID: "p1"}))
	if err != nil {
		t.Fatal(err)
	}
	go ssh.DiscardRequests(reqs)
	f := src.follower(t)
	var mu sync.Mutex
	got := 0
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		buf := make([]byte, 32<<10)
		for {
			n, err := ch.Read(buf)
			mu.Lock()
			got += n
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	read := func() int { mu.Lock(); defer mu.Unlock(); return got }
	for range 200 {
		f.Write(make([]byte, 16<<10))
		time.Sleep(time.Millisecond)
	}
	if n := read(); n == 0 || n > screensOnItsWay {
		t.Errorf("%d bytes came to a client that says it has taken none", n)
	}
	was := read()
	if _, err := ch.SendRequest(reqTook, false, ssh.Marshal(tookSaid{Bytes: uint32(was)})); err != nil {
		t.Fatal(err)
	}
	f.Write(make([]byte, 16<<10))
	within(t, "more to come", 10*time.Second, func() bool { return read() > was })
	if _, err := ch.SendRequest(reqTook, false, ssh.Marshal(tookSaid{Bytes: 1 << 30})); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("a client that said it took what it was not sent is still sent the pane")
	}
}

// A client that falls far behind is not sent all it missed: the screen
// as it stands comes in its place, and it is the host's.
func TestASlowClientGetsTheScreen(t *testing.T) {
	term, p := playedTerminal(t, 80, 24)
	r := serveScreens(t, 1, map[string]PaneSource{"p1": term}, nil,
		&slowlink.Line{Rate: 1 << 20, Delay: 20 * time.Millisecond})
	pane := r.screens(t, 0, "p1")
	// Read nothing while far more than the line could carry is written.
	const total = 8 << 20
	line := bytes.Repeat([]byte("a line of some length, over and over\r\n"), 400)
	for range total / len(line) {
		p.out <- line
	}
	play(t, term, p, "\r\nthe end", "end")
	there := shownOn(t, pane)
	took := within(t, "it catches up", 10*time.Second, func() bool { return there.Title() == "end" })
	t.Logf("caught up in %v", took)
	if a, b := term.Text(), there.Text(); a != b {
		t.Errorf("the host has\n%s\nand the client\n%s", a, b)
	}
}

// A pane that leaves the client's scope is cut off, and the client told
// so; nor is it shown again.
func TestAPaneLeavingTheScopeIsCutOff(t *testing.T) {
	src := &keeper{}
	r := serveScreens(t, 1, map[string]PaneSource{"p1": src, "p2": &keeper{}}, func(int) *Scope {
		return &Scope{Panes: []string{"p1", "p2"}, Type: true}
	}, nil)
	pane := r.screens(t, 0, "p1")
	all := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, pane)
		all <- err
	}()
	f := src.follower(t)
	r.srv.SetScope(r.clients[0], &Scope{Panes: []string{"p2"}, Type: true})
	select {
	case <-all:
	case <-time.After(10 * time.Second):
		t.Fatal("the pane was never cut off")
	}
	if err := pane.Wait(); !errors.Is(err, ErrNotShared) {
		t.Errorf("the client was told %v", err)
	}
	// Nothing it types goes, and nothing more is taken from the pane.
	_, _ = pane.Write([]byte("typed after"))
	f.Write([]byte("written after"))
	time.Sleep(50 * time.Millisecond)
	if got := src.got(); got != "" {
		t.Errorf("%q was typed", got)
	}
	if _, err := r.wins[0].Screens(context.Background(), "p1"); !errors.Is(err, ErrNotShared) {
		t.Errorf("a pane that left is shown again: %v", err)
	}
	r.screens(t, 0, "p2")
}

// A scoped client is shown only the panes of its scope, and Screens is
// not even asked for the others; an unscoped one any Screens gives.
func TestScreensAreOfTheScopeAlone(t *testing.T) {
	panes := map[string]PaneSource{"p1": &keeper{}, "p2": &keeper{}, "p3": &keeper{}}
	r := serveScreens(t, 2, panes, func(i int) *Scope {
		if i == 0 {
			return &Scope{Panes: []string{"p1"}, Type: true}
		}
		return nil
	}, nil)
	r.screens(t, 0, "p1")
	asked := r.asked.Load()
	for _, id := range []string{"p2", "p3", "nothing"} {
		if _, err := r.wins[0].Screens(context.Background(), id); !errors.Is(err, ErrNotShared) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if got := r.asked.Load(); got != asked {
		t.Errorf("Screens was asked %d times for panes outside the scope", got-asked)
	}
	for _, id := range []string{"p1", "p2", "p3"} {
		r.screens(t, 1, id)
	}
	if _, err := r.wins[1].Screens(context.Background(), "nothing"); !errors.Is(err, ErrNotShared) {
		t.Errorf("a pane Screens refused: %v", err)
	}
}

// A window with no Screens shows no pane as screens.
func TestNoScreensShowsNone(t *testing.T) {
	_, w := takenOverServing(t, Config{Opens: func() Snapshot { return viewPanes }})
	if _, err := w.Screens(context.Background(), "p1"); !errors.Is(err, ErrNotShared) {
		t.Errorf("a window with no Screens said %v", err)
	}
}

// A caller waiting to be let in is shown nothing, until it is.
func TestAWaitingClientIsShownNoScreens(t *testing.T) {
	var asked atomic.Int32
	rig := serveShares(t, []Share{{ID: "s1", Ask: true}}, Config{
		Screens: func(*Client, string) (PaneSource, error) {
			asked.Add(1)
			return &keeper{}, nil
		},
	})
	w, _ := rig.link(t, "s1")
	a := rig.question(t)
	waitFor(t, "the caller to be told it waits", w.Waiting)
	if _, err := w.Screens(context.Background(), "p1"); !errors.Is(err, ErrNotShared) {
		t.Fatalf("a caller waiting was shown a pane: %v", err)
	}
	if asked.Load() != 0 {
		t.Fatal("Screens was asked for a caller waiting")
	}
	a.answer <- true
	waitFor(t, "the caller to be let in", func() bool { return !w.Waiting() })
	p, err := w.Screens(context.Background(), "p1")
	if err != nil {
		t.Fatalf("a caller let in was not shown its pane: %v", err)
	}
	_ = p.Close()
}

// A window of an older build is not asked.
func TestAnOlderHostShowsNoScreens(t *testing.T) {
	host, err := HostKey(filepath.Join(t.TempDir(), "host_key"))
	if err != nil {
		t.Fatal(err)
	}
	mine, _ := aKey(t, "")
	w, err := Dial(context.Background(), DialConfig{Addr: olderHost(t, host), Keys: []ssh.Signer{mine},
		HostKey: ssh.FixedHostKey(host.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	if _, err := w.Screens(context.Background(), "p1"); !errors.Is(err, ErrCannotScreens) {
		t.Errorf("an older host said %v", err)
	}
	r := serveScreens(t, 1, map[string]PaneSource{"p1": &keeper{}}, nil, nil)
	r.wins[0].other.Protocol = screensProtocol - 1
	if _, err := r.wins[0].Screens(context.Background(), "p1"); !errors.Is(err, ErrCannotScreens) {
		t.Errorf("a host of protocol %d said %v", screensProtocol-1, err)
	}
}

// Reading much output yields now and then, as a web page needs.
func TestReadingScreensYields(t *testing.T) {
	src := &keeper{}
	r := serveScreens(t, 1, map[string]PaneSource{"p1": src}, nil, nil)
	var yields atomic.Int32
	r.wins[0].yield = func() { yields.Add(1) }
	pane := r.screens(t, 0, "p1")
	f := src.follower(t)
	go func() { _, _ = io.Copy(io.Discard, pane) }()
	within(t, "a yield", 10*time.Second, func() bool {
		f.Write(bytes.Repeat([]byte("y"), 1<<10))
		return yields.Load() > 0
	})
}

// A bad frame from a client ends its pane, and nothing it said is
// taken.
func TestABadFrameEndsThePane(t *testing.T) {
	src := &keeper{}
	r := serveScreens(t, 1, map[string]PaneSource{"p1": src}, nil, nil)
	ch, reqs, err := r.wins[0].client.OpenChannel(chanScreens, ssh.Marshal(openScreens{ID: "p1"}))
	if err != nil {
		t.Fatal(err)
	}
	go ssh.DiscardRequests(reqs)
	ended := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, ch); close(ended) }()
	// A typed frame of more than it may be, said in its head.
	head := frame(frameTyped)
	head[1], head[2] = 0x7f, 0xff
	if _, err := ch.Write(head); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("a bad frame left the pane open")
	}
	if got := src.got(); got != "" {
		t.Errorf("%q was typed", got)
	}
}
