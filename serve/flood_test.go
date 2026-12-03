package serve

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/sessiontest"
	"github.com/marrasen/kakel/internal/slowlink"
	"github.com/marrasen/kakel/session"
)

// flooding is a program that writes as fast as it is read, for ever: a
// log nobody can keep up with. It catches up at once, as a pane does,
// since what it writes next is all there is to see.
type flooding struct {
	done    chan struct{}
	once    sync.Once
	catches atomic.Int64
	line    []byte
}

func newFlooding() *flooding {
	return &flooding{done: make(chan struct{}),
		line: []byte(strings.Repeat("a line of a log that never stops ", 3) + "\r\n")}
}

func (f *flooding) Read(p []byte) (int, error) {
	select {
	case <-f.done:
		return 0, io.EOF
	default:
	}
	n := 0
	for n+len(f.line) <= len(p) {
		n += copy(p[n:], f.line)
	}
	return n, nil
}

func (f *flooding) CatchUp() bool               { f.catches.Add(1); return true }
func (f *flooding) Write(p []byte) (int, error) { return len(p), nil }
func (f *flooding) Resize(int, int) error       { return nil }
func (f *flooding) Wait() error                 { <-f.done; return nil }
func (f *flooding) Close() error                { f.once.Do(func() { close(f.done) }); return nil }

// overSlowLine serves cfg over a line as slow as l, and has a window
// reach it.
func overSlowLine(t *testing.T, cfg Config, l slowlink.Line) (*Server, *Window) {
	t.Helper()
	mine, line := aKey(t, "marcus@phone")
	host, err := HostKey(t.TempDir() + "/host_key")
	if err != nil {
		t.Fatal(err)
	}
	keys, err := ParseAllowed([]byte(line), "the test")
	if err != nil {
		t.Fatal(err)
	}
	ln := slowlink.Listen(l)
	cfg.Listeners, cfg.HostKey, cfg.Allowed, cfg.OnError = []net.Listener{ln}, host, keys, func(error) {}
	s, err := Listen(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	w, err := Dial(context.Background(), DialConfig{
		Addr: "phone", Keys: []ssh.Signer{mine},
		HostKey: ssh.FixedHostKey(host.PublicKey()),
		Reach:   func(context.Context) (net.Conn, error) { return ln.Dial() },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return s, w
}

// heard reads a session into a string a test can wait on.
type heard struct {
	mu  sync.Mutex
	got strings.Builder
}

func hear(s session.Session) *heard {
	h := &heard{}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := s.Read(buf)
			h.mu.Lock()
			h.got.Write(buf[:n])
			h.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return h
}

func (h *heard) has(s string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Contains(h.got.String(), s)
}

// within waits for ok, and says how long it took, or fails past most.
func within(t *testing.T, what string, most time.Duration, ok func() bool) time.Duration {
	t.Helper()
	start := time.Now()
	for !ok() {
		if time.Since(start) > most {
			t.Fatalf("%s took over %v", what, most)
		}
		time.Sleep(time.Millisecond)
	}
	return time.Since(start)
}

// A pane that floods a slow line holds up neither another pane's echo
// nor the control channel: each answers within floodBound, where the
// flood left to SSH's window alone holds them up by what that window
// holds, 2 MB, which is sixteen seconds of this line.
func TestAFloodHoldsUpNothingElse(t *testing.T) {
	// 1 Mbit/s, 150 ms there and back, and 4 MB held on the way, as a
	// relay and a phone network may.
	const floodBound = time.Second
	l := slowlink.Line{Rate: 125_000, Delay: 75 * time.Millisecond}
	flood := newFlooding()
	t.Cleanup(func() { _ = flood.Close() })
	s, w := overSlowLine(t, Config{Attach: func(want Attached, cols, rows int) (session.Session, error) {
		if want.ID == "flood" {
			return flood, nil
		}
		return newEchoSession(cols, rows), nil
	}}, l)

	fl, err := w.Attach(Open{ID: "flood"}, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer fl.Close()
	go func() { _, _ = io.Copy(io.Discard, fl) }()
	echo, err := w.Attach(Open{ID: "echo"}, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	got := hear(echo)
	within(t, "the echo pane starting", 5*time.Second, func() bool { return got.has("started at") })

	// Long enough for the flood to fill all it may of the line.
	time.Sleep(2 * time.Second)
	var worst time.Duration
	for i := range 5 {
		word := fmt.Sprintf("ping-%d", i)
		if _, err := echo.Write([]byte(word)); err != nil {
			t.Fatal(err)
		}
		worst = max(worst, within(t, "an echo", floodBound, func() bool { return got.has(word) }))

		pane := fmt.Sprintf("pane-%d", i)
		s.SetFocus(pane)
		worst = max(worst, within(t, "the control channel", floodBound, func() bool { return w.HostIn() == pane }))
	}
	t.Logf("slowest answer behind the flood: %v; the flood caught up %d times", worst, flood.catches.Load())
}

// Output nobody can throw away arrives whole at a client of this build,
// which says what it took, and at one of an older build, which says
// nothing and is sent as SSH's window lets it: neither is held at what
// may be on its way.
func TestLongOutputArrivesWholeOldClientOrNew(t *testing.T) {
	long := []byte(strings.Repeat("0123456789abcdef", 1<<16)) // 1 MB
	l := slowlink.Line{Rate: 20 << 20, Delay: 5 * time.Millisecond}
	attach := func(Attached, int, int) (session.Session, error) {
		return &closedOnce{Session: sessiontest.NewPrinted(append([]byte(nil), long...))}, nil
	}

	t.Run("this build", func(t *testing.T) {
		_, w := overSlowLine(t, Config{Attach: attach}, l)
		sess, err := w.Attach(Open{ID: "p"}, 80, 24)
		if err != nil {
			t.Fatal(err)
		}
		defer sess.Close()
		readWhole(t, sess, len(long))
	})

	t.Run("an older build", func(t *testing.T) {
		mine, line := aKey(t, "old@laptop")
		host, err := HostKey(t.TempDir() + "/host_key")
		if err != nil {
			t.Fatal(err)
		}
		keys, err := ParseAllowed([]byte(line), "the test")
		if err != nil {
			t.Fatal(err)
		}
		ln := slowlink.Listen(l)
		s, err := Listen(Config{Listeners: []net.Listener{ln}, HostKey: host, Allowed: keys,
			OnError: func(error) {}, Attach: attach})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		nc, err := ln.Dial()
		if err != nil {
			t.Fatal(err)
		}
		// No version of kakel's: a client from before there was one.
		cc, chans, reqs, err := ssh.NewClientConn(nc, "old", &ssh.ClientConfig{
			User: WindowUser, Auth: []ssh.AuthMethod{ssh.PublicKeys(mine)},
			HostKeyCallback: ssh.FixedHostKey(host.PublicKey()),
		})
		if err != nil {
			t.Fatal(err)
		}
		client := ssh.NewClient(cc, chans, reqs)
		t.Cleanup(func() { _ = client.Close() })
		ch, creqs, err := client.OpenChannel(SessionChannel, ssh.Marshal(openSession{Cols: 80, Rows: 24, Attach: "p"}))
		if err != nil {
			t.Fatal(err)
		}
		go ssh.DiscardRequests(creqs)
		defer ch.Close()
		readWhole(t, readOnly{ch}, len(long))
	})
}

// closedOnce is a session closed once, however often it is asked.
type closedOnce struct {
	session.Session
	once sync.Once
}

func (c *closedOnce) Close() error {
	c.once.Do(func() { _ = c.Session.Close() })
	return nil
}

// readOnly is a channel read as a session.
type readOnly struct{ ch ssh.Channel }

func (r readOnly) Read(p []byte) (int, error) { return r.ch.Read(p) }

func readWhole(t *testing.T, r io.Reader, want int) {
	t.Helper()
	got := make(chan int, 1)
	go func() {
		n, _ := io.CopyN(io.Discard, r, int64(want))
		got <- int(n)
	}()
	select {
	case n := <-got:
		if n != want {
			t.Fatalf("%d bytes of %d arrived", n, want)
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("the output never arrived whole")
	}
}
