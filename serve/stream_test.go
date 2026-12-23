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

// gated floods as flooding does, a read at a time as the test lets it.
// A flood read as fast as it comes can run ahead of what sends it: on a
// busy machine all of it is thrown away before anything is sent, and the
// screen is asked for again and again while there is room, which is right
// and leaves nothing to check the pacing by.
type gated struct {
	*flooding
	reads chan struct{}
}

func (g *gated) Read(p []byte) (int, error) {
	select {
	case <-g.reads:
	case <-g.done:
		return 0, io.EOF
	}
	return g.flooding.Read(p)
}

// let lets n more reads through, without waiting for them: a reader
// that has thrown away what it read waits for the screen before it
// reads again.
func (g *gated) let(n int) {
	for range n {
		g.reads <- struct{}{}
	}
}

// A client that says it took nothing is sent no more than may be on its
// way, and the output that waits meanwhile is thrown away for the
// screen, which is asked for once there is room to send it.
func TestAPacedClientIsSentNoMoreThanItTakes(t *testing.T) {
	flood := &gated{flooding: newFlooding(), reads: make(chan struct{}, 64)}
	defer flood.Close()
	s := newStream(flood)
	s.pace()
	var out recording
	go func() { _ = s.run(&out) }()
	defer s.stop()
	// state waits until what was read is sent as far as there is room,
	// and has arrived.
	state := func(what string, ok func() bool) {
		t.Helper()
		within(t, what, 20*time.Second, func() bool {
			s.mu.Lock()
			defer s.mu.Unlock()
			return ok() && int64(out.n()) == s.sent
		})
	}

	// Two reads, each sent as far as there is room before the next: the
	// line fills, with output still waiting.
	flood.let(1)
	state("the first read to be sent", func() bool { return len(s.waiting) == 0 && s.onWay > 0 })
	flood.let(1)
	state("the line to fill", func() bool { return s.roomLocked() == 0 && len(s.waiting) > 0 })
	if got := out.n(); got != leastOnItsWay {
		t.Fatalf("%d bytes were sent to a client that took none, want %d", got, leastOnItsWay)
	}

	// More than may wait: thrown away, and the screen not asked for, as
	// there is no room to send it.
	flood.let(mostBehind/(32<<10) + 2)
	state("the output to be thrown away", func() bool { return s.stale })
	if got := out.n(); got != leastOnItsWay {
		t.Fatalf("%d bytes were sent to a client that took none, want %d", got, leastOnItsWay)
	}
	// Nothing happens now until the client takes something, so this
	// waits for time: it shows that nothing is asked for meanwhile.
	time.Sleep(2 * lateAfter)
	if n := flood.catches.Load(); n != 0 {
		t.Fatalf("the screen was asked for %d times with no room to send it", n)
	}
	s.taken(out.n())
	within(t, "the screen being asked for", 20*time.Second, func() bool { return flood.catches.Load() > 0 })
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
	within(t, "the first", 20*time.Second, func() bool { return out.n() > 0 })
	// most is the highest that how much may be on its way has been. A trip
	// shorter than any before lowers it, at times below what is on its way:
	// what went before then is not called back.
	most := 0
	look := func() (onWay, room int) {
		s.mu.Lock()
		defer s.mu.Unlock()
		most = max(most, s.mostLocked())
		return s.onWay, s.roomLocked()
	}
	for range 20 {
		was := out.n()
		look()
		s.taken(tookEvery)
		within(t, "more being sent", 20*time.Second, func() bool {
			// With no room yet, the client goes on taking, as it does.
			if _, room := look(); room == 0 {
				s.taken(tookEvery)
			}
			return out.n() > was
		})
		if onWay, _ := look(); onWay > most {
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
	// The client goes on saying what it took: some may be on its way yet.
	took := 0
	within(t, "the stream to end", 5*time.Second, func() bool {
		if n := out.n(); n > took {
			s.taken(n - took)
			took = n
		}
		select {
		case err := <-ran:
			if err != nil {
				t.Fatal(err)
			}
			return true
		default:
			return false
		}
	})
	out.mu.Lock()
	defer out.mu.Unlock()
	if n := bytes.Count(out.got, []byte(endingScreen)); n != 1 {
		t.Fatalf("the screen left was sent %d times", n)
	}
	if !bytes.HasSuffix(out.got, []byte(endingScreen)) {
		t.Fatal("the screen left was not the last thing sent")
	}
}
