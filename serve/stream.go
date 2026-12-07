package serve

import (
	"errors"
	"io"
	"sync"
	"time"

	"github.com/marrasen/kakel/session"
)

// How a pane's output goes to a client: see review/stream-model.md, which
// has the numbers behind each of these.
//
// The output goes as the program wrote it, byte for byte, and never more
// of it at once than the client has room for. A client that says what it
// took (reqTook) is sent no more than a little over what it took in one
// trip there and back, so a pane that floods holds no more of the line
// than that: what another pane or the control channel sends waits behind
// that much and no more. Output that has waited too long is thrown away,
// and the screen as it stands is sent in its place, so a client that fell
// behind sees where the pane is now and not what it missed.
const (
	// tookEvery is how much a client takes before it says so.
	tookEvery = 8 << 10

	// leastOnItsWay and mostOnItsWay bound how much is sent that the
	// client has not said it took. Between them it is what the client
	// took at its fastest lately, for as long as the shortest trip there
	// and back took, and spareTrip more. The shortest ever: a trip made
	// while the line is full counts the wait behind what fills it, and
	// would let more on its way each time it was measured.
	leastOnItsWay = 32 << 10
	mostOnItsWay  = 4 << 20
	spareTrip     = 100 * time.Millisecond

	// rateEvery is how long each measure of how fast the client takes is
	// taken over, and ratesKept how many of the last are kept.
	rateEvery = 100 * time.Millisecond
	ratesKept = 10

	// mostBehind is how much output is held for a client that does not
	// take it as fast as it comes. Past it, what is held is thrown away
	// and the screen is sent in its place.
	mostBehind = 1 << 20

	// Output that has waited lateAfter, when there is more than lateMost
	// of it, is thrown away the same: on a slow line the screen is there
	// sooner than what led to it.
	lateAfter = 250 * time.Millisecond
	lateMost  = 64 << 10

	// pieceMost is how much goes into one write to the channel.
	pieceMost = 16 << 10
)

// sendHow is how a session's output is sent.
type sendHow int

const (
	// sendPaced paces it for a client that says what it took: the way.
	sendPaced sendHow = iota
	// sendUnpaced sends it as to a client of an older build, which says
	// nothing: SSH's window holds it up, and what waits long is still
	// thrown away. Only streambench_test.go, which builds with a tag,
	// asks for it.
	sendUnpaced //nolint:unused // used under the streambench tag
	// sendRaw copies it as serve did before it paced anything.
	sendRaw
)

// catcher is a session that can throw away the output it holds and give
// the screen as it stands in its place: one on a pane here. While the
// program runs, CatchUp has the screen read next and gives nil. Once the
// program has ended it gives the screen the program left, to be sent
// last: nothing read after it is newer.
type catcher interface {
	CatchUp() []byte
}

// stream carries one session's output down its channel.
type stream struct {
	sess session.Session
	// catchUp asks the session for the screen, nil for one that cannot
	// give it: its output is then held up rather than thrown away.
	catchUp func() []byte

	mu   sync.Mutex
	cond *sync.Cond

	// waiting is output read and not yet sent. behind is how much of it
	// was there at since, and has been waiting since then.
	waiting []byte
	behind  int
	since   time.Time
	// stale says what is waiting is thrown away, and the screen is to be
	// asked for once there is room to send it. Nothing is read meanwhile.
	stale bool
	// last says the screen an ended program left is waiting: anything
	// read after it is older, and is not sent.
	last bool
	// ended says the session has nothing more to read, and why.
	ended   bool
	readErr error
	// done says the channel is gone: nothing more is sent.
	done bool

	// paced says the client says what it took.
	paced bool
	// onWay is what was sent that the client has not said it took, sent
	// how much was sent altogether, and took how much it took.
	onWay      int
	sent, took int64
	// marks are when each write went, by how much had been sent with it,
	// for how long the client takes to say it took it.
	marks []mark
	// The measure being taken: since when, and how much was taken in
	// it. rates are the last measures of how fast the client took, and
	// trip the shortest it took to say it took something.
	rateFrom time.Time
	rateGot  int64
	rates    []float64
	trip     time.Duration
}

type mark struct {
	sent int64
	at   time.Time
}

func newStream(sess session.Session) *stream {
	s := &stream{sess: sess}
	s.cond = sync.NewCond(&s.mu)
	if c, ok := sess.(catcher); ok {
		s.catchUp = c.CatchUp
	}
	return s
}

// pace says the client will say what it takes.
func (s *stream) pace() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paced = true
	s.cond.Broadcast()
}

// taken notes that the client took n more bytes.
func (s *stream) taken(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.paced {
		return
	}
	n = min(n, s.onWay)
	s.onWay -= n
	s.took += int64(n)
	now := time.Now()
	var trip time.Duration
	for len(s.marks) > 0 && s.marks[0].sent <= s.took {
		trip = now.Sub(s.marks[0].at)
		s.marks = s.marks[1:]
	}
	if s.rateFrom.IsZero() {
		s.rateFrom = now
	}
	s.rateGot += int64(n)
	if trip > 0 && (s.trip == 0 || trip < s.trip) {
		s.trip = trip
	}
	if d := now.Sub(s.rateFrom); d >= rateEvery {
		if len(s.rates) == ratesKept {
			s.rates = s.rates[1:]
		}
		s.rates = append(s.rates, float64(s.rateGot)/d.Seconds())
		s.rateFrom, s.rateGot = now, 0
	}
	s.cond.Broadcast()
}

// mostLocked is how much may be on its way.
func (s *stream) mostLocked() int {
	var rate float64
	for _, r := range s.rates {
		rate = max(rate, r)
	}
	return min(max(int(rate*(s.trip+spareTrip).Seconds()), leastOnItsWay), mostOnItsWay)
}

// roomLocked is how much may be sent now.
func (s *stream) roomLocked() int {
	if !s.paced {
		return pieceMost
	}
	return min(pieceMost, max(0, s.mostLocked()-s.onWay))
}

// read reads the session until it ends, holding what it reads for run.
func (s *stream) read() {
	buf := make([]byte, 32<<10)
	for {
		// What is read while stale would be thrown away. Left in the
		// session instead, it is there to be caught up on, and the end
		// is not read before the screen is asked for.
		s.mu.Lock()
		for s.stale && !s.done {
			s.cond.Wait()
		}
		s.mu.Unlock()
		n, err := s.sess.Read(buf)
		s.mu.Lock()
		if n > 0 {
			s.holdLocked(buf[:n])
		}
		if err != nil {
			s.ended, s.readErr = true, err
		}
		s.cond.Broadcast()
		// A session that cannot catch up is held up instead, as SSH's
		// window held it before.
		for s.catchUp == nil && len(s.waiting) >= mostBehind && !s.done {
			s.cond.Wait()
		}
		gone := s.done
		s.mu.Unlock()
		if err != nil || gone {
			return
		}
	}
}

// holdLocked holds p to be sent, or throws away what is held when it is
// too much or too late.
func (s *stream) holdLocked(p []byte) {
	if s.stale || s.last {
		return
	}
	s.waiting = append(s.waiting, p...)
	if s.behind == 0 {
		s.behind, s.since = len(s.waiting), time.Now()
	}
	if s.catchUp != nil && (len(s.waiting) > mostBehind || s.lateLocked()) {
		s.waiting, s.behind, s.stale = nil, 0, true
	}
}

// lateLocked reports whether there is much output, and some of it has
// waited long.
func (s *stream) lateLocked() bool {
	return len(s.waiting) > lateMost && s.behind > 0 && time.Since(s.since) > lateAfter
}

// run sends the session's output down ch until it ends, or ch does. Its
// error is ch's, or the session's other than its end.
func (s *stream) run(ch io.Writer) error {
	go s.read()
	for {
		s.mu.Lock()
		for !s.ready() {
			s.cond.Wait()
		}
		switch {
		case s.done:
			s.mu.Unlock()
			return nil
		case !s.stale && !s.last && s.catchUp != nil && s.lateLocked():
			// Gone late while it waited for room.
			s.waiting, s.behind, s.stale = nil, 0, true
			s.mu.Unlock()
			continue
		case s.stale && s.roomLocked() > 0:
			// Before asking: what is read once it is asked is the screen,
			// or newer.
			s.stale = false
			s.cond.Broadcast()
			s.mu.Unlock()
			if last := s.catchUp(); last != nil {
				// The program has ended: the screen it left is the last
				// thing sent. It stands for anything read meanwhile,
				// which is older, or the session's reader's own copy of
				// it, which would only draw it twice.
				s.mu.Lock()
				s.waiting = last
				s.behind, s.since = len(s.waiting), time.Now()
				s.last = true
				s.mu.Unlock()
			}
			continue
		case len(s.waiting) == 0 && !s.stale:
			// Ended, with everything sent.
			err := s.readErr
			s.mu.Unlock()
			if errors.Is(err, io.EOF) {
				err = nil
			}
			return err
		}
		n := min(len(s.waiting), s.roomLocked())
		p := append([]byte(nil), s.waiting[:n]...)
		if s.waiting = s.waiting[n:]; len(s.waiting) == 0 {
			s.waiting = nil
		}
		s.behind = max(0, s.behind-n)
		if s.behind == 0 && len(s.waiting) > 0 {
			s.behind, s.since = len(s.waiting), time.Now()
		}
		s.onWay += n
		s.sent += int64(n)
		if s.paced {
			s.marks = append(s.marks, mark{sent: s.sent, at: time.Now()})
		}
		s.cond.Broadcast()
		s.mu.Unlock()
		if _, err := ch.Write(p); err != nil {
			s.stop()
			return err
		}
	}
}

// ready reports whether run has something to do now. mu is held.
func (s *stream) ready() bool {
	switch {
	case s.done:
		return true
	case s.stale, len(s.waiting) > 0:
		return s.roomLocked() > 0
	}
	return s.ended
}

// stop ends the stream, for a channel that has gone or a client that
// hung up: what is waiting is not sent.
func (s *stream) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done = true
	s.waiting = nil
	s.cond.Broadcast()
}
