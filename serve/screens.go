package serve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/ratelimit"
	uiterm "github.com/marrasen/kakel/ui/term"
)

// PaneSource is a pane as a client is shown it as screens: a
// *uiterm.Terminal, or something that stands in front of one.
type PaneSource interface {
	// Follow shows the pane to f until stop, and CatchUp gives f the
	// screen again: see uiterm.Terminal.Follow.
	Follow(f uiterm.Follower) (stop func())
	CatchUp(f uiterm.Follower)

	// Lane is what the client types on: see uiterm.Terminal.Lane.
	Lane() uiterm.Lane
}

var _ PaneSource = (*uiterm.Terminal)(nil)

// How a pane goes down a screens channel. Output that waits too long, or
// is too much, is thrown away and the screen sent in its place: the
// same mostBehind, lateAfter and lateMost as a session's, in stream.go.
const (
	// screensOnItsWay is how much is sent that the client has not said
	// it took. SSH's own window is two megabytes, which a slow line is
	// long over.
	screensOnItsWay = 128 << 10

	// screensTookEvery is how much the client takes before it says so.
	screensTookEvery = 16 << 10

	// screenEvery is how often at most a screen is sent again: drawing
	// one holds up the terminal it is of.
	screenEvery = 50 * time.Millisecond

	// closedFor is how long what was typed in a pane may go on being
	// typed once the client has closed it.
	closedFor = time.Second

	// mostScreens is how many screens channels one connection may have
	// open at once.
	mostScreens = 64
)

// What a client may make of the sizes of the panes it is shown as
// screens. Each size taken rewraps the terminal's whole history and has
// its program redraw: a client is let have sizes a large page has, and
// no faster than a page settles.
const (
	// mostFitCols and mostFitRows are the largest a client may make one
	// terminal.
	mostFitCols, mostFitRows = 400, 200

	// fitEvery is how often at most one channel's fit is taken: the
	// latest said by then.
	fitEvery = 100 * time.Millisecond

	// A pane may change size fitBurst times at once, as a page loads
	// and lays itself out again, and after that once in fitPaneEvery,
	// whichever clients ask.
	fitBurst     = 3
	fitPaneEvery = time.Second
)

// poke says there is something to do, to whoever waits on ch.
func poke(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// screenStream is one pane as it is sent to a client as screens, and
// what the client types in it.
//
// The terminal hands it what its program writes, and never waits: at
// most one screen and mostBehind of output are held here.
type screenStream struct {
	srv *Server
	c   *Client
	id  string
	// cl is the client's claim to the pane's size, nil when this window
	// sizes no pane for its clients.
	cl *claim

	// ready says there is something to write, or room to.
	ready chan struct{}
	// quit is closed when it is done.
	quit chan struct{}

	mu   sync.Mutex
	src  PaneSource
	stop func()
	// lane is what is typed on for the program there is, and nil while
	// there is none. The next has another, so nothing typed for one is
	// handed to the other.
	lane uiterm.Lane
	// screen is one waiting to be sent, as a frame, and data the output
	// after it.
	screen, data []byte
	// The output that came up to since has been sent once behind is
	// zero: it is how much of data that is.
	behind int
	since  time.Time
	// stale says neither is any use: the screen has to be asked for.
	// large says the screen is one no client is sent, so neither is its
	// output.
	stale, large bool
	// ended says the program has ended, and count how many have been
	// started in another's place. said and told are what the client was
	// last told of those.
	ended, said bool
	count, told uint32
	// onWay is what was sent that the client has not said it took.
	onWay int
	done  bool
	// cut says the pane left the client's scope.
	cut bool

	// fit is the size the client last said fits the pane, fitAt when
	// one was last taken, and fitDue that one is to be.
	fit    cells
	fitAt  time.Time
	fitDue bool
}

func newScreenStream(srv *Server, c *Client, id string) *screenStream {
	return &screenStream{srv: srv, c: c, id: id, ready: make(chan struct{}, 1), quit: make(chan struct{})}
}

// runScreens shows a client pane id as screens, over nch, until one end
// or the other is done, or the pane leaves the client's scope.
func (s *Server) runScreens(ctx context.Context, c *Client, nch ssh.NewChannel, id string) {
	src, err := s.cfg.Screens(c, id)
	if err != nil {
		_ = nch.Reject(ssh.Prohibited, notShared)
		s.onError(fmt.Errorf("serve: show a pane as screens: %w", err))
		return
	}
	st := newScreenStream(s, c, id)
	// Cut off if the pane leaves the client's scope, or refused now if
	// it left while this was opening.
	in, forget := c.attachTyping(id, st.cutOff, st.dropTyped)
	defer forget()
	if !in {
		_ = nch.Reject(ssh.Prohibited, notShared)
		return
	}
	if s.cfg.SizePane != nil {
		// Asking for no size, which counts for nothing until the client
		// says what fits. Made before the client has the channel, so
		// that of two clients the one that opened later claims later.
		st.cl = s.claimPane(c, id, nil, 0, 0)
		defer s.unclaim(st.cl)
	}
	ch, reqs, err := nch.Accept()
	if err != nil {
		s.onError(fmt.Errorf("serve: take a screens channel: %w", err))
		return
	}
	stop := context.AfterFunc(ctx, st.end)
	defer stop()
	st.carry(src, ch, reqs)
}

// cutOff ends the stream for a pane that left the client's scope, which
// the client is told as the channel closes.
func (s *screenStream) cutOff() {
	s.mu.Lock()
	s.cut = true
	s.mu.Unlock()
	s.end()
}

func (s *screenStream) wasCut() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cut
}

// end stops the pane: once it has returned, nothing its program writes
// is taken, and nothing the client typed that it was not given is
// typed. It may be called more than once.
func (s *screenStream) end() {
	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		return
	}
	s.done = true
	s.screen, s.data = nil, nil
	stop, lane := s.stop, s.lane
	s.mu.Unlock()
	close(s.quit)
	if lane != nil {
		lane.Close()
	}
	if stop != nil {
		// Not under mu: the terminal holds its own lock as it calls
		// here, and takes it to forget the follower.
		stop()
	}
}

// Screen implements uiterm.Follower, as the next four do.
func (s *screenStream) Screen(cols, rows int, p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return
	}
	s.screen, s.data, s.behind, s.stale = nil, nil, 0, false
	s.large = !goodScreen(cols, rows) || len(p) > mostScreen
	if s.large {
		// More than a client takes: it is shown nothing more until the
		// pane is smaller.
		return
	}
	s.screen = screenFrame(cols, rows, p)
	poke(s.ready)
}

func (s *screenStream) Write(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done || s.stale || s.large {
		return
	}
	if len(s.data)+len(p) > mostBehind || s.lateLocked() {
		s.staleLocked()
		return
	}
	s.data = append(s.data, p...)
	if s.behind == 0 {
		s.behind, s.since = len(s.data), time.Now()
	}
	poke(s.ready)
}

// lateLocked reports whether there is much output, and some of it has
// waited long.
func (s *screenStream) lateLocked() bool {
	return len(s.data) > lateMost && s.behind > 0 && time.Since(s.since) > lateAfter
}

func (s *screenStream) Stale() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.done {
		s.staleLocked()
	}
}

func (s *screenStream) staleLocked() {
	s.screen, s.data, s.behind, s.stale = nil, nil, 0, true
	poke(s.ready)
}

func (s *screenStream) Ended() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended = true
	if s.lane != nil {
		s.lane.Close()
		s.lane = nil
	}
	poke(s.ready)
}

func (s *screenStream) Started() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended = false
	s.count++
	s.openLaneLocked()
	poke(s.ready)
}

// openLaneLocked opens the lane for a program that runs.
func (s *screenStream) openLaneLocked() {
	if s.lane == nil && !s.ended && !s.done {
		s.lane = s.src.Lane()
	}
}

// carry sends the pane down ch, and types what comes back, until either
// end is done.
func (s *screenStream) carry(src PaneSource, ch ssh.Channel, reqs <-chan *ssh.Request) {
	s.mu.Lock()
	s.src = src
	s.mu.Unlock()
	stop := src.Follow(s)
	s.mu.Lock()
	s.stop = stop
	s.openLaneLocked()
	done := s.done
	s.mu.Unlock()
	if done {
		// Ended before there was anything to stop.
		stop()
	}
	var all sync.WaitGroup
	all.Go(func() {
		s.hear(reqs)
		// The client has closed the pane. What it typed just before is
		// still to be typed, but not a paste that would take long.
		if s.pause(closedFor) {
			s.end()
		}
	})
	all.Go(func() {
		s.send(ch)
		if s.wasCut() {
			// Said on the error stream, as a session cut off says it, so
			// the client can tell it from the pane closing.
			if _, err := io.WriteString(ch.Stderr(), "kakel: "+errNotShared.Error()+"\r\n"); err != nil && !Ended(err) {
				s.srv.onError(fmt.Errorf("serve: say why a pane was cut off: %w", err))
			}
		}
		// Not waited for: a client that takes nothing would hold it up,
		// and its connection ends it.
		_ = ch.Close()
	})
	all.Go(func() {
		err := s.receive(ch)
		s.end()
		if errors.Is(err, errFrame) {
			s.srv.onError(fmt.Errorf("serve: a client's screens channel: %w", err))
			_ = ch.Close()
		}
	})
	all.Wait()
}

// hear takes the client's word of what it took. It comes beside what is
// typed, which may be long in going, and not behind it.
func (s *screenStream) hear(reqs <-chan *ssh.Request) {
	for req := range reqs {
		ok := false
		if req.Type == reqTook {
			var word tookSaid
			ok = ssh.Unmarshal(req.Payload, &word) == nil && s.took(int(word.Bytes))
			if !ok {
				// More than it was sent, which would let it be sent
				// without end.
				s.srv.onError(fmt.Errorf("serve: a client said it took what it was not sent"))
				s.end()
			}
		}
		if req.WantReply {
			_ = req.Reply(ok, nil)
		}
	}
}

// took notes that the client took n of what was sent, and reports
// whether that much was. A client says so for no less than
// screensTookEvery, so it says no more than goes with what it is sent.
func (s *screenStream) took(n int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n < screensTookEvery || n > s.onWay {
		return false
	}
	s.onWay -= n
	poke(s.ready)
	return true
}

// piece is the frame to send next, and nil when there is none. asks
// says the screen has to be asked for first.
func (s *screenStream) piece() (b []byte, asks bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.done:
		return nil, false
	case s.stale, s.screen == nil && s.lateLocked():
		s.staleLocked()
		return nil, true
	case s.told != s.count:
		// Started again: before what the new program writes, whether or
		// not the client was told of an end.
		s.told, s.said = s.count, false
		return programFrame(true, s.count), false
	case s.screen != nil:
		b, s.screen = s.screen, nil
		return b, false
	case len(s.data) > 0:
		n := min(len(s.data), pieceMost)
		b = frame(frameData, s.data[:n])
		s.behind = max(0, s.behind-n)
		if s.data = s.data[n:]; len(s.data) == 0 {
			s.data = nil
		}
		return b, false
	case s.ended && !s.said:
		// After all that it wrote.
		s.said = true
		return programFrame(false, s.count), false
	}
	return nil, false
}

// send writes what there is to the client until the pane is done.
func (s *screenStream) send(ch io.Writer) {
	var sent time.Time
	for {
		// Room first, so that what is sent then is the latest there is.
		if !s.room(frameHead + pieceMost) {
			return
		}
		b, asks := s.piece()
		switch {
		case asks:
			if !s.pause(screenEvery - time.Since(sent)) {
				return
			}
			// Draws it into s.screen, unless the pane was done
			// meanwhile.
			s.src.CatchUp(s)
			sent = time.Now()
		case b == nil:
			select {
			case <-s.quit:
				return
			case <-s.ready:
			}
		case !s.put(ch, b):
			return
		}
	}
}

// room waits until n may be sent, and reports whether the pane is still
// to be shown.
func (s *screenStream) room(n int) bool {
	for {
		s.mu.Lock()
		done, ok := s.done, s.onWay+n <= screensOnItsWay
		s.mu.Unlock()
		if done || ok {
			return !done
		}
		select {
		case <-s.quit:
			return false
		case <-s.ready:
		}
	}
}

// put writes p a piece at a time, as there is room for them, and no
// more of it once the pane is done. It reports whether all of it went.
func (s *screenStream) put(ch io.Writer, p []byte) bool {
	for len(p) > 0 {
		n := min(len(p), pieceMost)
		if !s.room(n) {
			return false
		}
		s.mu.Lock()
		s.onWay += n
		s.mu.Unlock()
		if _, err := ch.Write(p[:n]); err != nil {
			return false
		}
		p = p[n:]
	}
	return true
}

// pause waits for d, and reports whether it was not cut short.
func (s *screenStream) pause(d time.Duration) bool {
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-s.quit:
		return false
	}
}

// receive types what the client sends, and sizes the pane as it says,
// until it has sent all it will.
func (s *screenStream) receive(ch io.Reader) error {
	var buf []byte
	for {
		kind, body, err := readFrame(ch, screensToHost, buf)
		if err != nil {
			return err
		}
		// Read no faster than its connection may type.
		s.c.typedFrame(len(body))
		buf = body
		if kind == frameFit {
			c, ok := readFit(body)
			if !ok {
				return fmt.Errorf("%w: a pane %dx%d", errFrame, c.cols, c.rows)
			}
			s.fits(c)
			continue
		}
		s.typed(splitTyped(body))
	}
}

// fits notes the size the client says fits the pane, which is taken
// now, or once fitEvery has gone since the last: the latest said by
// then.
func (s *screenStream) fits(c cells) {
	if s.cl == nil {
		// This window sizes no pane for its clients.
		return
	}
	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		return
	}
	s.fit = cells{cols: min(c.cols, mostFitCols), rows: min(c.rows, mostFitRows)}
	due := s.fitDue
	s.fitDue = true
	wait := fitEvery - time.Since(s.fitAt)
	s.mu.Unlock()
	switch {
	case due:
	case wait <= 0:
		s.fitNow()
	default:
		time.AfterFunc(wait, s.fitNow)
	}
}

// fitNow takes the size the client last said, as the pane's pace lets
// it, or later when it does not yet.
func (s *screenStream) fitNow() {
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	if done {
		return
	}
	if wait := s.srv.fitPace(s.id); wait > 0 {
		time.AfterFunc(wait, s.fitNow)
		return
	}
	s.mu.Lock()
	c, done := s.fit, s.done
	s.fitDue, s.fitAt = false, time.Now()
	s.mu.Unlock()
	if !done {
		// Counted, or not, as sizes.go decides: whether the client may
		// type, sets sizes, and shows the pane.
		s.srv.resized(s.cl, c.cols, c.rows)
	}
}

// fitPace takes a change of size for pane id, and says how long until
// one may be taken when none may now.
func (s *Server) fitPace(id string) time.Duration {
	z := &s.sizes
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.paces == nil {
		z.paces = map[string]*ratelimit.Limit{}
	}
	p := z.paces[id]
	if p == nil {
		// Those that are full again are as good as new, and go.
		for other, have := range z.paces {
			if have.Left() >= fitBurst {
				delete(z.paces, other)
			}
		}
		p = ratelimit.New(fitBurst, 1/fitPaneEvery.Seconds())
		z.paces[id] = p
	}
	if wait := p.Due(1); wait > 0 {
		return wait
	}
	p.Try(1)
	return 0
}

// typed types p, when the client may, and waits for the program to take
// what was typed before when there is too much of it: SSH's window
// holds the client up then, and nobody else.
//
// What the client may not type is dropped, and is no mistake of the
// client's: it may have been let until just now, or have typed for a
// program that ended since, count.
func (s *screenStream) typed(count uint32, p []byte) {
	for len(p) > 0 {
		n, lane := s.typeSome(count, p)
		if lane == nil {
			return
		}
		if p = p[n:]; len(p) == 0 {
			return
		}
		select {
		case <-s.quit:
			return
		case <-lane.Room():
		}
	}
}

// typeSome types as much of p as there is room for, on lane, which is
// nil when it may not be typed. It is asked whether the client may type
// on every call, so a scope changed to watch stops the keys at once.
func (s *screenStream) typeSome(count uint32, p []byte) (n int, lane uiterm.Lane) {
	held := &s.c.held
	held.typeMu.RLock()
	if s.c.mayType() {
		s.mu.Lock()
		if !s.done && count == s.count {
			lane = s.lane
		}
		s.mu.Unlock()
	}
	if lane != nil {
		// A lane whose program ended just now takes nothing.
		n = lane.Type(p)
	}
	held.typeMu.RUnlock()
	if n > 0 && s.cl != nil {
		// Typing takes the pane's size for the client: see sizing.
		s.srv.typed(s.cl)
	}
	return n, lane
}

// dropTyped throws away what the client typed that the program has not
// been given, as it may type no more.
func (s *screenStream) dropTyped() {
	s.mu.Lock()
	lane := s.lane
	s.mu.Unlock()
	if lane != nil {
		lane.Drop()
	}
}
