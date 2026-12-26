package agentsock

import (
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh/agent"
)

// pipePath is a pipe of the test's own.
func pipePath(t *testing.T) string {
	return Path(t.TempDir()) + "-" + strings.ReplaceAll(t.Name(), "/", "-")
}

// dialSoon dials path, again while the pipe is busy letting the last
// program go.
func dialSoon(t *testing.T, path string) io.ReadWriteCloser {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		c, err := dial(path)
		if err == nil {
			return c
		}
		if time.Now().After(deadline) {
			t.Fatalf("dial %s: %v", path, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A program that opens the pipe and closes it before it is accepted
// doesn't end the listener: the next program is accepted.
func TestAProgramGoneBeforeAcceptIsLetGo(t *testing.T) {
	quick(t)
	path := pipePath(t)
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	gone, err := dial(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = gone.Close()
	type result struct {
		c   net.Conn
		err error
	}
	got := make(chan result, 1)
	go func() {
		c, err := ln.Accept()
		got <- result{c, err}
	}()
	c := dialSoon(t, path)
	defer func() { _ = c.Close() }()
	var r result
	select {
	case r = <-got:
	case <-time.After(10 * time.Second):
		t.Fatal("Accept never took the second program")
	}
	if r.err != nil {
		t.Fatalf("Accept after a program gone: %v", r.err)
	}
	defer func() { _ = r.c.Close() }()
	if _, err := r.c.Write([]byte("hi")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2)
	if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "hi" {
		t.Fatalf("read %q, %v; want hi", buf, err)
	}
}

// Through the socket's server: programs that open and close at once
// leave it answering the next.
func TestTheSocketOutlivesProgramsGoneAtOnce(t *testing.T) {
	quick(t)
	_, open := laptop(t)
	path := pipePath(t)
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	s := Serve(ln, open, nil)
	defer func() { _ = s.Close() }()
	for range 20 {
		if c, err := dial(path); err == nil {
			_ = c.Close()
		}
	}
	c := dialSoon(t, path)
	defer func() { _ = c.Close() }()
	keys, err := agent.NewClient(c).List()
	if err != nil || len(keys) != 1 {
		t.Fatalf("List = %v, %v; want the laptop's key", keys, err)
	}
}

// Close with Accept waiting and no program ends at once, and the pipe
// can be listened on again straight after: by the server, and by a
// listener nobody accepted on.
func TestCloseWithNoProgramEndsAtOnce(t *testing.T) {
	quick(t)
	_, open := laptop(t)
	path := pipePath(t)
	for round := range 3 {
		ln, err := Listen(path)
		if err != nil {
			t.Fatalf("round %d: listen: %v", round, err)
		}
		s := Serve(ln, open, nil)
		time.Sleep(50 * time.Millisecond)
		closed := make(chan error, 1)
		go func() { closed <- s.Close() }()
		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			t.Fatalf("round %d: Close hung with Accept waiting", round)
		}
	}
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	ln, err = Listen(path)
	if err != nil {
		t.Fatalf("listen after a Close with no Accept: %v", err)
	}
	_ = ln.Close()
	if _, err := ln.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Accept after Close = %v, want net.ErrClosed", err)
	}
}
