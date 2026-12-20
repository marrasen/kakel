package serve

import (
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// stuckChannel is a control channel whose writes never come back, which
// is a client that stopped reading and left its window's buffers full.
type stuckChannel struct {
	ssh.Channel
	until chan struct{}
}

func (c stuckChannel) Write(p []byte) (int, error) {
	<-c.until
	return len(p), nil
}

func (c stuckChannel) CloseWrite() error { return nil }

// Read never comes back either, which is the same client seen from the
// other side: the window is waiting to hear it read the line.
func (c stuckChannel) Read([]byte) (int, error) {
	<-c.until
	return 0, io.EOF
}

// A client that stopped reading does not hold up a window that is
// closing.
//
// The snapshots have their own goroutine per client for exactly this
// reason. The last word said before a connection closes has to be
// written where the closing happens, so it carries its own bound
// instead.
func TestAClientThatStoppedReadingDoesNotHoldUpAWindowClosing(t *testing.T) {
	until := make(chan struct{})
	defer close(until)
	s := &Server{}
	s.watching = []*watcher{newWatcher(nil, stuckChannel{until: until})}

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.going(nil, GoingStopped)
	}()

	select {
	case <-done:
	case <-time.After(sayGoingIn + 5*time.Second):
		t.Fatal("saying why the window is going waited on a client that had stopped reading")
	}
}

// And a client that is reading is written to.
func TestAClientReadingIsToldWhyTheWindowIsGoing(t *testing.T) {
	said := make(chan []byte, 1)
	s := &Server{}
	s.watching = []*watcher{newWatcher(nil, tellingChannel{said: said})}

	s.going(nil, GoingStopped)

	select {
	case line := <-said:
		want := `{"window":"","open":null,"going":"stopped"}` + "\n"
		if string(line) != want {
			t.Errorf("it wrote %q, want %q", line, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was written")
	}
}

// tellingChannel keeps what was written to it.
type tellingChannel struct {
	ssh.Channel
	said chan []byte
}

func (c tellingChannel) Write(p []byte) (int, error) {
	c.said <- append([]byte(nil), p...)
	return len(p), nil
}

func (c tellingChannel) CloseWrite() error { return nil }

// Let go of straight away, which is a client that read the line.
func (c tellingChannel) Read([]byte) (int, error) { return 0, io.EOF }

// readingChannel records what a window did to say goodbye: the line, the
// end-of-file after it, and the read that waits for the client to let
// go.
type readingChannel struct {
	ssh.Channel
	said       chan []byte
	closedWrit chan struct{}
	read       chan struct{}
	letGo      chan struct{}
}

func newReadingChannel() *readingChannel {
	return &readingChannel{
		said:       make(chan []byte, 1),
		closedWrit: make(chan struct{}),
		read:       make(chan struct{}),
		letGo:      make(chan struct{}),
	}
}

func (c *readingChannel) Write(p []byte) (int, error) {
	c.said <- append([]byte(nil), p...)
	return len(p), nil
}

func (c *readingChannel) CloseWrite() error {
	close(c.closedWrit)
	return nil
}

func (c *readingChannel) Read([]byte) (int, error) {
	close(c.read)
	<-c.letGo
	return 0, io.EOF
}

// The window waits for the client to read its last word before the
// connection goes.
//
// A write comes back once the channel has taken the bytes, which says
// nothing about whether they have been read, and the connection is torn
// down as soon as going returns. A line still in flight then is one the
// client never sees: its read fails with the socket error this whole
// mechanism exists to replace, and a window that stopped sharing is
// reported as a connection that dropped.
func TestAWindowWaitsForItsLastWordToBeRead(t *testing.T) {
	ch := newReadingChannel()
	s := &Server{}
	s.watching = []*watcher{newWatcher(nil, ch)}

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.going(nil, GoingStopped)
	}()

	// The line, then the end-of-file after it, in that order and on the
	// same channel, so the client reads one before the other.
	select {
	case <-ch.said:
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was written")
	}
	select {
	case <-ch.closedWrit:
	case <-time.After(5 * time.Second):
		t.Fatal("the write half was never closed, so the client is left waiting for more")
	}

	// And it is still waiting on the client at this point, rather than
	// having returned to let the connection be closed under it.
	select {
	case <-ch.read:
	case <-time.After(5 * time.Second):
		t.Fatal("the window never read back, so it cannot know the line landed")
	}
	select {
	case <-done:
		t.Fatal("the window stopped waiting before the client let go of its end")
	case <-time.After(20 * time.Millisecond):
	}

	close(ch.letGo)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the window went on waiting after the client let go")
	}
}

// countedChannel is a stuck channel that counts the writes begun on it.
type countedChannel struct {
	stuckChannel
	began *atomic.Int32
}

func (c countedChannel) Write(p []byte) (int, error) {
	c.began.Add(1)
	return c.stuckChannel.Write(p)
}

// Ending a way, or a share, with several guests who stopped reading
// returns at once: each is told why and hung up on off the caller's
// goroutine, several at a time, so the window that ends it never
// waits on them, one after another or at all. Their seats are over
// before it returns.
func TestEndingAWayWithSlowGuestsReturnsAtOnce(t *testing.T) {
	until := make(chan struct{})
	defer close(until)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{seats: map[*seat]struct{}{}}
	way := &Way{s: s, ln: ln}
	const guests = 6
	var began atomic.Int32
	var seats []*seat
	for i := range guests {
		c := &Client{Name: fmt.Sprintf("guest %d", i), way: way}
		s.clients = append(s.clients, c)
		s.watching = append(s.watching, newWatcher(c, countedChannel{stuckChannel{until: until}, &began}))
		if i%2 == 0 {
			st := &seat{share: "s1", way: way, client: c}
			c.seat = st
			s.seats[st] = struct{}{}
			seats = append(seats, st)
		}
	}
	start := time.Now()
	if err := way.End(); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > sayGoingIn/2 {
		t.Fatalf("ending the way took %v with %d slow guests, want it back at once", took, guests)
	}
	for _, st := range seats {
		if !st.over {
			t.Fatal("a seat was not over when End returned")
		}
	}
	// Each is told, all of them within one wait, not one after another.
	deadline := time.Now().Add(sayGoingIn)
	for began.Load() < guests && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := began.Load(); n < guests {
		t.Fatalf("%d of %d guests told why within %v", n, guests, sayGoingIn)
	}

	// SetShares sends a share's guests away the same way.
	s2 := &Server{seats: map[*seat]struct{}{}}
	var told atomic.Int32
	for i := range guests {
		c := &Client{Name: fmt.Sprintf("guest %d", i)}
		st := &seat{share: "s1", client: c}
		c.seat = st
		s2.seats[st] = struct{}{}
		s2.clients = append(s2.clients, c)
		s2.watching = append(s2.watching, newWatcher(c, countedChannel{stuckChannel{until: until}, &told}))
	}
	start = time.Now()
	s2.SetShares(nil)
	if took := time.Since(start); took > sayGoingIn/2 {
		t.Fatalf("ending a share took %v with %d slow guests, want it back at once", took, guests)
	}
	if len(s2.seats) != 0 {
		t.Fatalf("%d seats left when SetShares returned", len(s2.seats))
	}
}

// A client sent away before it listens is told why once it does: the
// answer to a caller can come before its control channel has.
func TestAClientSentAwayBeforeItListensIsToldWhy(t *testing.T) {
	said := make(chan []byte, 1)
	s, c := &Server{}, &Client{}
	told := make(chan struct{})
	go func() {
		defer close(told)
		s.tell(c, GoingRefused)
	}()
	// It is being told, and nothing of it listens yet.
	waitFor(t, "the telling to begin", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return c.told != nil && c.listens != nil
	})
	if !s.addWatcher(newWatcher(c, tellingChannel{said: said})) {
		t.Fatal("the server takes no one who listens")
	}
	<-told
	select {
	case line := <-said:
		if want := `{"window":"","open":null,"going":"refused"}` + "\n"; string(line) != want {
			t.Errorf("it was told %q, want %q", line, want)
		}
	default:
		t.Error("it was told nothing")
	}
}
