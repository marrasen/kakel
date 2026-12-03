package serve

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/session"
	uiterm "github.com/marrasen/kakel/ui/term"
)

// yieldEvery is how much of a pane's screens and output is read between
// yields, and yieldEach what each thing read counts for besides its
// bytes.
const (
	yieldEvery = 64 << 10
	yieldEach  = 256

	// largeScreen is how large a screen is for only one such to be held
	// at a time, from when it is read until its pane is read again: all
	// the panes open may have one, and a page has no room for that.
	largeScreen = 1 << 20
)

// ErrCannotScreens is what Screens says of a window of an older build,
// which shows no pane as screens.
var ErrCannotScreens = errors.New("serve: that kakel is too old to show a pane as screens")

// ErrNotShared is what Screens says of a pane the other window does not
// show this one, and what a ScreenPane's Wait says once the pane has
// left what this one may see.
var ErrNotShared = errors.New("serve: that pane is not shared with you")

// ScreenPane is a pane of the other window shown as screens: a session
// for a terminal to be on.
//
// It hands over screens as well as output, so a terminal on it has the
// size of the other window's, changed at the very place in the output
// that one's was. It goes on through the program ending and another
// being started in its place, and ends when the pane is shown no more,
// or the connection goes. A terminal it has ended under takes the one
// opened after, with Restart.
type ScreenPane struct {
	ch    ssh.Channel
	over  chan struct{}
	yield func()
	large chan struct{}
	// said is what the other end said on the error stream, closed once
	// that has ended: only a pane cut off says anything.
	said     chan string
	saidOnce sync.Once
	saidWhy  string

	// What is left of the frame being read, how much has been read since
	// the last yield and since the other end was told, and what is left
	// of a screen for Read. Only reading touches them.
	left, since, taken int
	draw               []byte

	mu    sync.Mutex
	ended bool
	// count is which program it is, as frameProgram counts, and next the
	// count that is to be once the terminal has heard of it.
	count, next uint32
	// holds says a large screen of the pane's is held, and closed that
	// the pane is.
	holds, closed bool
	// fit is the size to ask for, fitNew that it has not been yet, and
	// fitting that it is being.
	fit             cells
	fitNew, fitting bool

	// writeMu has one frame written at a time.
	writeMu sync.Mutex
	closing sync.Once
}

var _ session.ScreenReader = (*ScreenPane)(nil)

// Screens shows pane id of the other window, by the ID its Open gave
// it, as screens. A window of an older build says ErrCannotScreens, and
// one that does not show this one the pane ErrNotShared.
func (w *Window) Screens(ctx context.Context, id string) (*ScreenPane, error) {
	if w.isClosed() {
		return nil, errors.New("serve: that kakel is disconnected")
	}
	if w.other.Protocol < screensProtocol {
		return nil, ErrCannotScreens
	}
	type opening struct {
		ch   ssh.Channel
		reqs <-chan *ssh.Request
		err  error
	}
	got := make(chan opening, 1)
	go func() {
		ch, reqs, err := w.client.OpenChannel(chanScreens, ssh.Marshal(openScreens{ID: id}))
		got <- opening{ch, reqs, err}
	}()
	var o opening
	select {
	case o = <-got:
	case <-ctx.Done():
		go func() {
			// Closed as it comes, nobody being left to read it.
			if o := <-got; o.err == nil {
				go ssh.DiscardRequests(o.reqs)
				_ = o.ch.Close()
			}
		}()
		return nil, ctx.Err()
	}
	var no *ssh.OpenChannelError
	switch {
	case errors.As(o.err, &no) && no.Reason == ssh.Prohibited:
		return nil, fmt.Errorf("%w: %s", ErrNotShared, Line(no.Message))
	case o.err != nil:
		return nil, fmt.Errorf("serve: show a pane of %s: %w", w.addr, o.err)
	}
	p := &ScreenPane{ch: o.ch, over: make(chan struct{}), yield: w.yield, large: w.large, said: make(chan string, 1)}
	go func() {
		// Ends as the channel does.
		ssh.DiscardRequests(o.reqs)
		close(p.over)
	}()
	go func() {
		var said strings.Builder
		_, _ = io.Copy(&capped{b: &said, room: saidRoom}, o.ch.Stderr())
		p.said <- strings.TrimSpace(said.String())
	}()
	return p, nil
}

// Mirrors says that another terminal runs the program and answers what
// it asks: see session.Mirrors.
func (p *ScreenPane) Mirrors() bool { return true }

// Ended reports whether the pane's program has ended, as of what has
// been read.
func (p *ScreenPane) Ended() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ended
}

// ReadScreen implements session.ScreenReader.
func (p *ScreenPane) ReadScreen(b []byte) (int, *session.Screen, error) {
	p.mu.Lock()
	p.count = p.next
	p.mu.Unlock()
	// What it was given is drawn.
	p.letGo()
	for {
		// Whatever was read before has been drawn, as it is asked for
		// more.
		p.rest()
		if p.left > 0 && len(b) > 0 {
			break
		}
		kind, n, err := readHead(p.ch, screensToClient)
		if err != nil {
			return 0, nil, p.fault(err)
		}
		p.read(frameHead)
		switch kind {
		case frameData:
			p.left = n
		case frameScreen:
			return p.screen(n)
		case frameProgram:
			var body [programLen]byte
			if n != len(body) {
				return 0, nil, p.fault(errFrame)
			}
			if _, err := io.ReadFull(p.ch, body[:]); err != nil {
				return 0, nil, p.fault(err)
			}
			p.read(n)
			p.mu.Lock()
			p.ended = body[0] == 0
			p.next = binary.BigEndian.Uint32(body[1:])
			started := p.next != p.count
			p.mu.Unlock()
			if started {
				// The terminal throws away what it has not written yet,
				// which a write of the next count would send.
				return 0, &session.Screen{Started: true}, nil
			}
		}
	}
	n, err := p.ch.Read(b[:min(len(b), p.left)])
	p.left -= n
	p.read(n)
	if err != nil {
		err = p.fault(err)
	}
	return n, nil, err
}

// read counts n bytes read. Each time counts for what it takes besides,
// so that many small things yield as much does.
func (p *ScreenPane) read(n int) {
	p.taken += n
	p.since += n + yieldEach
}

// rest lets whatever shares the thread have it, and the other end know
// what has been taken, when it is time for either.
func (p *ScreenPane) rest() {
	if p.taken >= screensTookEvery {
		word := tookSaid{Bytes: uint32(p.taken)}
		p.taken = 0
		// A connection that went says so when it is read next.
		_, _ = p.ch.SendRequest(reqTook, false, ssh.Marshal(word))
	}
	if p.since >= yieldEvery {
		p.since = 0
		p.yield()
	}
}

// screen reads the rest of a screen of n bytes.
func (p *ScreenPane) screen(n int) (int, *session.Screen, error) {
	if n < 4 {
		return 0, nil, p.fault(errFrame)
	}
	if n > largeScreen && !p.hold() {
		return 0, nil, io.EOF
	}
	body := make([]byte, 0, min(n, 16<<10))
	for len(body) < n {
		have := len(body)
		body = append(body, make([]byte, min(n-have, 16<<10))...)
		got, err := io.ReadFull(p.ch, body[have:])
		if err != nil {
			return 0, nil, p.fault(err)
		}
		p.read(got)
		p.rest()
	}
	scr := &session.Screen{
		Cols: int(binary.BigEndian.Uint16(body)),
		Rows: int(binary.BigEndian.Uint16(body[2:])),
		Draw: body[4:],
	}
	if !goodScreen(scr.Cols, scr.Rows) {
		return 0, nil, p.fault(errFrame)
	}
	// Making a screen takes its time, however little draws it.
	p.since = yieldEvery
	return 0, scr, nil
}

// hold waits until no other pane's large screen is held, and reports
// false for a pane closed meanwhile.
func (p *ScreenPane) hold() bool {
	select {
	case p.large <- struct{}{}:
	case <-p.over:
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		<-p.large
		return false
	}
	p.holds = true
	return true
}

// letGo lets go of the pane's large screen, where one is held.
func (p *ScreenPane) letGo() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.holds {
		p.holds = false
		<-p.large
	}
}

// fault is err as a terminal is told it: a pane that is shown no more
// has ended, however it was cut off, and a far end that makes no sense
// has not.
func (p *ScreenPane) fault(err error) error {
	p.letGo()
	if errors.Is(err, errFrame) {
		_ = p.Close()
		return err
	}
	return io.EOF
}

// Read reads the output and the screens as one stream, for a caller
// that minds no sizes.
func (p *ScreenPane) Read(b []byte) (int, error) {
	for len(p.draw) == 0 {
		n, scr, err := p.ReadScreen(b)
		if scr == nil || err != nil {
			return n, err
		}
		p.draw = scr.Draw
	}
	n := copy(b, p.draw)
	p.draw = p.draw[n:]
	return n, nil
}

// Write types b in the pane, which the other window drops while this
// one may only watch.
//
// It is for the program there is as Write is called. Once that has
// ended, the rest of b is for nobody, and Write is done with it.
func (p *ScreenPane) Write(b []byte) (int, error) {
	const most = 16 << 10
	count := p.begun()
	for rest := b; len(rest) > 0; {
		if p.Ended() || p.begun() != count {
			return len(b), nil
		}
		n := uiterm.CutTyped(rest, most)
		if err := p.put(typedFrame(count, rest[:n])); err != nil {
			return len(b) - len(rest), err
		}
		rest = rest[n:]
	}
	return len(b), nil
}

// begun is which program the pane shows, as frameProgram counts.
func (p *ScreenPane) begun() uint32 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.count
}

// put writes one frame.
func (p *ScreenPane) put(frame []byte) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	_, err := p.ch.Write(frame)
	return err
}

// Resize does nothing: the size is the other window's, as the screens
// say.
func (p *ScreenPane) Resize(int, int) error { return nil }

// Fit asks the other window to size the pane's program to cols by rows,
// what the pane has room for here, or to its own size again for zero.
// It does while this one sets the size, may type, and shows the pane.
// Only the latest is sent. Fit does not wait for what is typed: with
// nothing being written it writes at once, in turn with what comes
// after, and otherwise once that is written.
func (p *ScreenPane) Fit(cols, rows int) {
	c := cells{cols: cols, rows: rows}
	if c != (cells{}) && !goodScreen(cols, rows) {
		c = cells{cols: min(max(cols, 1), mostScreenCols), rows: min(max(rows, 1), mostScreenRows)}
	}
	p.mu.Lock()
	p.fit, p.fitNew = c, true
	going := p.fitting
	p.fitting = true
	p.mu.Unlock()
	switch {
	case going:
	case p.writeMu.TryLock():
		p.writeMu.Unlock()
		p.sendFit()
	default:
		// Typed on the same channel may be held up, and this with it.
		go p.sendFit()
	}
}

// sendFit sends the size last asked for, until there is none newer.
func (p *ScreenPane) sendFit() {
	for {
		p.mu.Lock()
		c, send := p.fit, p.fitNew && !p.closed
		p.fitNew, p.fitting = false, send
		p.mu.Unlock()
		if !send {
			return
		}
		if p.put(fitFrame(c)) != nil {
			p.mu.Lock()
			p.fitting = false
			p.mu.Unlock()
			return
		}
	}
}

// Wait waits for the pane to be shown no more. How its program ended is
// the other window's to know: it says ErrNotShared for a pane that left
// what this one may see, and nil otherwise.
func (p *ScreenPane) Wait() error {
	<-p.over
	p.saidOnce.Do(func() { p.saidWhy = <-p.said })
	if p.saidWhy != "" {
		return fmt.Errorf("%w: %s", ErrNotShared, Line(p.saidWhy))
	}
	return nil
}

// Close stops showing the pane.
func (p *ScreenPane) Close() error {
	p.closing.Do(func() {
		_ = p.ch.Close()
		p.mu.Lock()
		p.closed = true
		p.mu.Unlock()
		p.letGo()
	})
	return nil
}
