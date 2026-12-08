package serve

import (
	"bytes"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/sessiontest"
)

// recording is a channel's write end that keeps what it is sent.
type recording struct {
	mu  sync.Mutex
	got []byte
}

func (r *recording) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, p...)
	return len(p), nil
}

func (r *recording) n() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.got)
}

// A client that says it took nothing is sent no more than may be on its
// way, and the output that waits meanwhile is thrown away for the
// screen, which is asked for once there is room to send it.
func TestAPacedClientIsSentNoMoreThanItTakes(t *testing.T) {
	flood := newFlooding()
	defer flood.Close()
	s := newStream(flood)
	s.pace()
	var out recording
	go func() { _ = s.run(&out) }()
	defer s.stop()

	// Wait for the state the test is about: all that may be on its way
	// sent, and the output that waits thrown away. Under load the reader
	// can be far ahead before anything is sent, and the screen is then
	// asked for while there is room: that is right, and is not counted.
	var asked int64
	within(t, "the line to fill and the output to be thrown away", 20*time.Second, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		asked = flood.catches.Load()
		return s.stale && s.roomLocked() == 0
	})
	if got := out.n(); got == 0 || got > leastOnItsWay {
		t.Fatalf("%d bytes were sent to a client that took none, want 1 to %d", got, leastOnItsWay)
	}
	// Nothing happens now until the client takes something, so this
	// waits for time: it shows that nothing is asked for meanwhile.
	time.Sleep(2 * lateAfter)
	if n := flood.catches.Load() - asked; n != 0 {
		t.Fatalf("the screen was asked for %d times with no room to send it", n)
	}
	s.taken(out.n())
	within(t, "the screen being asked for", 20*time.Second, func() bool { return flood.catches.Load() > asked })
}

// What the client took makes room for as much more, and no more.
func TestWhatIsTakenMakesRoom(t *testing.T) {
	flood := newFlooding()
	defer flood.Close()
	s := newStream(flood)
	s.pace()
	var out recording
	go func() { _ = s.run(&out) }()
	defer s.stop()
	within(t, "the first", time.Second, func() bool { return out.n() > 0 })
	for range 20 {
		was := out.n()
		s.taken(tookEvery)
		within(t, "more being sent", time.Second, func() bool { return out.n() > was })
		s.mu.Lock()
		onWay, most := s.onWay, s.mostLocked()
		s.mu.Unlock()
		if onWay > most {
			t.Fatalf("%d bytes on their way, over the %d that may be", onWay, most)
		}
	}
}

// How much may be on its way follows the client: what it took at its
// fastest lately, for its shortest trip and spareTrip more, between
// leastOnItsWay and mostOnItsWay.
func TestWhatMayBeOnItsWayFollowsTheClient(t *testing.T) {
	s := newStream(sessiontest.New())
	for _, c := range []struct {
		rates []float64
		trip  time.Duration
		want  int
	}{
		{nil, 0, leastOnItsWay},
		{[]float64{1000}, time.Second, leastOnItsWay},
		{[]float64{1_000_000, 500_000}, 50 * time.Millisecond, 150_000},
		{[]float64{1e9}, time.Second, mostOnItsWay},
	} {
		s.rates, s.trip = c.rates, c.trip
		if got := s.mostLocked(); got != c.want {
			t.Errorf("%v in %v: %d may be on its way, want %d", c.rates, c.trip, got, c.want)
		}
	}
}

// Output of a session that cannot give its screen is never thrown away:
// it arrives whole and in order, however slowly the client takes it.
func TestOutputWithNoScreenArrivesWhole(t *testing.T) {
	long := bytes.Repeat([]byte("0123456789abcdef"), 3*mostBehind/16)
	s := newStream(&closedOnce{Session: sessiontest.NewPrinted(append([]byte(nil), long...))})
	s.pace()
	var out recording
	go func() { _ = s.run(&out) }()
	defer s.stop()
	took := 0
	within(t, "all of it", 20*time.Second, func() bool {
		if n := out.n(); n > took {
			s.taken(n - took)
			took = n
		}
		return took == len(long)
	})
	out.mu.Lock()
	defer out.mu.Unlock()
	if !bytes.Equal(out.got, long) {
		t.Fatal("what arrived is not what was written")
	}
}

// endingFlood floods until it ends, then gives the screen it left: once
// to its reader, as a watched pane far behind does, and each time
// CatchUp asks.
type endingFlood struct {
	*flooding
	ended    atomic.Bool
	gaveRead atomic.Bool
}

const endingScreen = "THE SCREEN LEFT"

func (f *endingFlood) Read(p []byte) (int, error) {
	if !f.ended.Load() {
		return f.flooding.Read(p)
	}
	if !f.gaveRead.Swap(true) {
		return copy(p, endingScreen), nil
	}
	return 0, io.EOF
}

func (f *endingFlood) CatchUp() []byte {
	if f.ended.Load() {
		return []byte(endingScreen)
	}
	return nil
}

// A program that ends while its output is thrown away has the screen it
// left sent once, last, though both the stream and the session's reader
// are given it.
func TestTheScreenLeftIsSentOnce(t *testing.T) {
	flood := &endingFlood{flooding: newFlooding()}
	defer flood.Close()
	s := newStream(flood)
	s.pace()
	var out recording
	ran := make(chan error, 1)
	go func() { ran <- s.run(&out) }()
	defer s.stop()
	within(t, "the output to be thrown away", 5*time.Second, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.stale
	})
	flood.ended.Store(true)
	s.taken(out.n())
	select {
	case err := <-ran:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stream never ended")
	}
	out.mu.Lock()
	defer out.mu.Unlock()
	if n := bytes.Count(out.got, []byte(endingScreen)); n != 1 {
		t.Fatalf("the screen left was sent %d times", n)
	}
	if !bytes.HasSuffix(out.got, []byte(endingScreen)) {
		t.Fatal("the screen left was not the last thing sent")
	}
}
