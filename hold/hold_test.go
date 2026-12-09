//go:build unix

package hold

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/vt"
)

// holding runs a holder in a folder of its own for the test, and returns a client of it.
func holding(t *testing.T) Client {
	t.Helper()
	t.Setenv("SHELL", "/bin/sh")
	// Short, for the socket's path
	dir, err := os.MkdirTemp("", "hold")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, dir) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("the holder: %v", err)
		}
	})
	c := Client{Dir: dir}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		conn, _, err := c.dial()
		if err == nil {
			_ = conn.Close()
			return c
		}
		if time.Now().After(end) {
			t.Fatalf("the holder does not answer: %v", err)
		}
	}
}

// reading reads p on a goroutine of its own, and returns what it has read so far, and whether it has ended.
func reading(p *Pane) func() (string, bool) {
	var mu sync.Mutex
	var out bytes.Buffer
	over := false
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := p.Read(buf)
			mu.Lock()
			out.Write(buf[:n])
			if err != nil {
				over = true
			}
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return func() (string, bool) {
		mu.Lock()
		defer mu.Unlock()
		return out.String(), over
	}
}

// await waits for read to have read something that matches re, and returns the first match.
func await(t *testing.T, read func() (string, bool), re string) []string {
	t.Helper()
	m := regexp.MustCompile(re)
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		got, _ := read()
		if found := m.FindStringSubmatch(got); found != nil {
			return found
		}
		if time.Now().After(end) {
			t.Fatalf("waited for %q in:\n%q", re, got)
		}
	}
}

// A shell kakel left is the same shell when kakel comes back: its screen, its scrollback and its variables.
func TestKakelGoneAndBackFindsTheSameShell(t *testing.T) {
	c := holding(t)
	p, err := c.Start(Start{Command: []string{"/bin/sh"}}, 40, 10, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	read := reading(p)
	if _, err := p.Write([]byte("X=kept-$$; seq 1 50; echo ready $X\n")); err != nil {
		t.Fatal(err)
	}
	x := await(t, read, `ready (kept-\d+)`)[1]
	// kakel goes, as when it is killed
	p.Detach()
	shells, err := c.List()
	if err != nil || len(shells) != 1 || shells[0].ID != p.ID() || shells[0].Ended {
		t.Fatalf("listed %+v, %v", shells, err)
	}

	again, err := c.Attach(p.ID(), 40, 10, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	read = reading(again)
	await(t, read, `ready `+x)
	term := vt.New(again.Cols, again.Rows, vt.DefaultPalette(), vt.DefaultScrollback, vt.Callbacks{})
	got, _ := read()
	_, _ = term.Write([]byte(got))
	if term.History() < 30 {
		t.Errorf("%d lines of scrollback came back, want the seq's", term.History())
	}
	if _, err := again.Write([]byte("echo again $X\n")); err != nil {
		t.Fatal(err)
	}
	await(t, read, `again `+x)
}

// A shell that exits while kakel is away is listed as ended, and says how it ended when kakel attaches.
func TestAShellThatEndsWhileKakelIsAwayShowsEnded(t *testing.T) {
	c := holding(t)
	p, err := c.Start(Start{Command: []string{"/bin/sh"}}, 40, 10, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	read := reading(p)
	if _, err := p.Write([]byte("echo bye; sleep 0.3; exit 3\n")); err != nil {
		t.Fatal(err)
	}
	await(t, read, `bye\r?\n`)
	p.Detach()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		shells, err := c.List()
		if err != nil {
			t.Fatal(err)
		}
		if len(shells) == 1 && shells[0].Ended {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("listed %+v", shells)
		}
	}
	again, err := c.Attach(p.ID(), 40, 10, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(again); err != nil {
		t.Fatal(err)
	}
	var exit *ExitError
	if err := again.Wait(); !errors.As(err, &exit) || exit.Code != 3 {
		t.Errorf("Wait = %v, want exit status 3", err)
	}
	// Closed, it is forgotten
	if err := again.Close(); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if shells, err := c.List(); err != nil || len(shells) == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the ended shell is still listed after Close")
		}
	}
}

// A kakel killed outright leaves its shell to the holder, as one that lets go does.
func TestAKakelKilledLeavesItsShell(t *testing.T) {
	c := holding(t)
	p, err := c.Start(Start{Command: []string{"/bin/sh"}}, 40, 10, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	read := reading(p)
	if _, err := p.Write([]byte("X=kept-$$; echo ready $X\n")); err != nil {
		t.Fatal(err)
	}
	x := await(t, read, `ready (kept-\d+)`)[1]
	// Its socket closed with nothing said, as the kernel does for a killed process
	if err := p.conn.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := c.Attach(p.ID(), 40, 10, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	read = reading(again)
	await(t, read, `ready `+x)
	if _, err := again.Write([]byte("echo again $X\n")); err != nil {
		t.Fatal(err)
	}
	await(t, read, `again `+x)
}

// Close ends a shell that takes nothing typed, while a write to it is stuck.
func TestCloseEndsAShellWhileTypingIsStuck(t *testing.T) {
	c := holding(t)
	p, err := c.Start(Start{Command: []string{"/bin/sh"}}, 40, 10, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	read := reading(p)
	if _, err := p.Write([]byte("echo asleep; sleep 30\n")); err != nil {
		t.Fatal(err)
	}
	await(t, read, `asleep\r?\n`)
	// More than the terminal and the socket take in
	go func() { _, _ = p.Write(bytes.Repeat([]byte("x"), 8<<20)) }()
	time.Sleep(300 * time.Millisecond)
	closed := make(chan error, 1)
	go func() { closed <- p.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close hangs while typing is stuck")
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if shells, err := c.List(); err != nil || len(shells) == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the shell is still listed after Close")
		}
	}
}

// Close ends the shell.
func TestCloseEndsTheShell(t *testing.T) {
	c := holding(t)
	p, err := c.Start(Start{Command: []string{"/bin/sh"}}, 40, 10, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if shells, err := c.List(); err != nil || len(shells) == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the shell is still listed after Close")
		}
	}
}

// The socket and its folder are the user's alone, and a second holder in the folder leaves it to the first.
func TestTheHolderIsTheUsersAlone(t *testing.T) {
	c := holding(t)
	for path, want := range map[string]os.FileMode{c.Dir: 0o700, SocketIn(c.Dir): 0o600} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode().Perm(); got != want {
			t.Errorf("%s is %v, want %v", filepath.Base(path), got, want)
		}
	}
	if err := Serve(t.Context(), c.Dir); err != nil {
		t.Errorf("a second holder: %v", err)
	}
	if conn, _, err := c.dial(); err != nil {
		t.Errorf("the first holder went: %v", err)
	} else {
		_ = conn.Close()
	}
}

// The holder speaks the version both know: a newer kakel's, at the holder's own, and none to one that knows none.
func TestTheHolderSpeaksTheVersionBothKnow(t *testing.T) {
	c := holding(t)
	for said, want := range map[int]int{Version + 1: Version, Version: Version, 0: 0} {
		conn, err := net.Dial("unix", SocketIn(c.Dir))
		if err != nil {
			t.Fatal(err)
		}
		var hi hello
		if err := writeJSON(conn, frameHello, hello{Version: said}); err != nil {
			t.Fatal(err)
		}
		if err := readJSON(conn, frameHello, &hi); err != nil {
			t.Fatal(err)
		}
		_ = conn.Close()
		if hi.Version != want {
			t.Errorf("to a kakel of version %d the holder speaks %d, want %d", said, hi.Version, want)
		}
	}
}

// A holder older than kakel serves it at the holder's version.
func TestAHolderOlderThanKakelServesIt(t *testing.T) {
	c := holding(t)
	c.version = Version + 1
	conn, speak, err := c.dial()
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if speak != Version {
		t.Errorf("speaks %d, want %d", speak, Version)
	}
	p, err := c.Start(Start{Command: []string{"/bin/sh"}}, 40, 10, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	read := reading(p)
	if _, err := p.Write([]byte("echo $((40+2))\n")); err != nil {
		t.Fatal(err)
	}
	await(t, read, `42`)
}

// fakeHolder answers on a socket in a folder of its own with talk, for each caller.
func fakeHolder(t *testing.T, talk func(net.Conn)) Client {
	t.Helper()
	dir, err := os.MkdirTemp("", "hold")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ln, err := net.Listen("unix", SocketIn(dir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				talk(conn)
			}()
		}
	}()
	return Client{Dir: dir}
}

// A holder of version 1 serves a newer kakel: what it leaves out is taken as nothing, and what it says that kakel does
// not know is passed over.
func TestAnOlderHolderServes(t *testing.T) {
	c := fakeHolder(t, func(conn net.Conn) {
		var hi hello
		var req request
		if readJSON(conn, frameHello, &hi) != nil || writeFrame(conn, frameHello, []byte(`{"version":1}`)) != nil ||
			readJSON(conn, frameRequest, &req) != nil {
			return
		}
		switch req.Op {
		case opList:
			_ = writeFrame(conn, frameReply, []byte(`{"shells":[{"id":"a1","started":"2026-12-09T10:00:00Z"}]}`))
		case opAttach:
			_ = writeFrame(conn, frameReply, []byte(`{"id":"a1"}`))
			_ = writeFrame(conn, frameScreen, append(sizeBody(20, 5), "\x1b[H\x1b[2J$ "...))
			_ = writeFrame(conn, 'Y', []byte("something newer"))
			_ = writeFrame(conn, frameData, []byte("hello"))
			_ = writeFrame(conn, frameExit, []byte(`{"code":0}`))
		}
	})
	c.version = 2
	conn, speak, err := c.dial()
	if err != nil || speak != 1 {
		t.Fatalf("dial speaks %d, %v", speak, err)
	}
	_ = conn.Close()
	shells, err := c.List()
	if err != nil || len(shells) != 1 || shells[0].ID != "a1" || shells[0].Ended {
		t.Fatalf("listed %+v, %v", shells, err)
	}
	p, err := c.Attach("a1", 20, 5, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(p)
	if err != nil || !strings.HasSuffix(string(got), "$ hello") || p.Cols != 20 || p.Rows != 5 {
		t.Errorf("read %q at %dx%d, %v", got, p.Cols, p.Rows, err)
	}
	if err := p.Wait(); err != nil {
		t.Errorf("Wait = %v", err)
	}
}

// A holder that answers a version this kakel does not know is refused, and says so.
func TestAHolderOfAnUnknownVersionIsRefused(t *testing.T) {
	c := fakeHolder(t, func(conn net.Conn) {
		var hi hello
		if readJSON(conn, frameHello, &hi) == nil {
			_ = writeJSON(conn, frameHello, hello{Version: Version + 1})
		}
	})
	if _, err := c.List(); err == nil || !strings.Contains(err.Error(), "version") {
		t.Errorf("List = %v", err)
	}
	// One that answers is not started again
	if err := c.Ensure(t.Context()); err == nil || !strings.Contains(err.Error(), "version") {
		t.Errorf("Ensure = %v", err)
	}
}

// A holder that keeps nothing, and has nobody connected, ends.
func TestAnIdleHolderEnds(t *testing.T) {
	was := idleWait
	idleWait = 100 * time.Millisecond
	t.Cleanup(func() { idleWait = was })
	dir, err := os.MkdirTemp("", "hold")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	done := make(chan error, 1)
	go func() { done <- Serve(t.Context(), dir) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the idle holder did not end")
	}
	if _, err := os.Stat(SocketIn(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("its socket is left: %v", err)
	}
}
