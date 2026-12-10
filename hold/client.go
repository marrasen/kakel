package hold

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/marrasen/kakel/vt"
)

// answerWait is the longest the holder may take to answer a request.
const answerWait = 10 * time.Second

// Client reaches the holder in Dir, and starts one from Exe when none answers there.
type Client struct {
	Dir string
	Exe string
	// version is the newest version this client speaks, Version where 0.
	version int
}

// speaks is the newest version c speaks.
func (c Client) speaks() int {
	if c.version > 0 {
		return c.version
	}
	return Version
}

// dial says hello to the holder, and returns the connection and the version both speak.
func (c Client) dial() (net.Conn, int, error) {
	conn, hi, err := c.hello()
	return conn, hi.Version, err
}

// hello says hello to the holder, and returns the connection and its hello, with the version both speak.
func (c Client) hello() (net.Conn, hello, error) {
	conn, err := net.DialTimeout("unix", SocketIn(c.Dir), answerWait)
	if err != nil {
		return nil, hello{}, err
	}
	var hi hello
	err = conn.SetDeadline(time.Now().Add(answerWait))
	if err == nil {
		err = writeJSON(conn, frameHello, hello{Version: c.speaks()})
	}
	if err == nil {
		err = readJSON(conn, frameHello, &hi)
	}
	if err == nil && (hi.Version < 1 || hi.Version > c.speaks()) {
		err = fmt.Errorf("hold: the holder speaks version %d, and this kakel 1 to %d", hi.Version, c.speaks())
	}
	if err != nil {
		return nil, hello{}, errors.Join(err, conn.Close())
	}
	return conn, hi, nil
}

// updateWait is the longest a holder may take to hand its shells over to the program it updates to.
const updateWait = 30 * time.Second

// Update has the holder run Exe in place of the program it runs, which takes on every shell, when the two differ and
// the holder can. It reports whether it did. A holder that could not keeps its shells as they were.
func (c Client) Update(ctx context.Context) (bool, error) {
	if c.Exe == "" {
		return false, nil
	}
	mine, err := exeIdentity(c.Exe)
	if err != nil {
		return false, err
	}
	for tries := 1; ; tries++ {
		updated, err := c.update(ctx, mine)
		if err == nil || err.Error() != errShellEnded.Error() || tries == 3 {
			return updated, err
		}
	}
}

// update is Update once, with mine naming Exe.
func (c Client) update(ctx context.Context, mine string) (bool, error) {
	conn, hi, err := c.hello()
	if err != nil {
		return false, err
	}
	if hi.Version < 2 || hi.Exe == "" || hi.Exe == mine {
		return false, conn.Close()
	}
	var rep reply
	err = conn.SetDeadline(time.Now().Add(updateWait))
	if err == nil {
		err = writeJSON(conn, frameRequest, request{Op: opUpdate, Exe: c.Exe})
	}
	if err == nil {
		err = readJSON(conn, frameReply, &rep)
	}
	_ = conn.Close()
	switch {
	case err == nil && rep.Err != "":
		return false, errors.New(rep.Err)
	case err == nil:
		return false, errors.New("hold: the holder answered as it went on with the program it runs")
	case !errors.Is(err, io.EOF):
		return false, err
	}
	// Gone with the program it ran: back with this one, or back with that one when this one could not take over
	was := hi.Exe
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	end := time.After(answerWait)
	for {
		conn, hi, err := c.hello()
		if err == nil {
			err = conn.Close()
			switch {
			case hi.Exe == mine && hi.Note != "":
				return true, errors.Join(err, errors.New("hold: "+hi.Note))
			case hi.Exe == mine:
				return true, err
			case hi.Exe == was && hi.Note != "":
				return false, errors.Join(err, errors.New("hold: "+hi.Note))
			}
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-end:
			if err == nil {
				err = errors.New("it runs another program")
			}
			return false, fmt.Errorf("hold: the holder is not back running %s: %w", c.Exe, err)
		case <-tick.C:
		}
	}
}

// ask makes req of the holder, and returns its reply with the connection, which is the shell's stream after a start
// or an attach.
func (c Client) ask(req request) (net.Conn, reply, error) {
	conn, _, err := c.dial()
	if err != nil {
		return nil, reply{}, err
	}
	var rep reply
	err = writeJSON(conn, frameRequest, req)
	if err == nil {
		err = readJSON(conn, frameReply, &rep)
	}
	if err == nil && rep.Err != "" {
		err = errors.New(rep.Err)
	}
	if err != nil {
		return nil, reply{}, errors.Join(err, conn.Close())
	}
	return conn, rep, nil
}

// Ensure starts a holder when none listens, and waits for it to answer.
func (c Client) Ensure(ctx context.Context) error {
	if err := checkSocket(c.Dir); err != nil {
		return err
	}
	conn, _, err := c.dial()
	if err == nil {
		return conn.Close()
	}
	if !noneListens(err) {
		return err
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	end := time.After(answerWait)
	var gone <-chan error
	for tries := 0; ; {
		select {
		case why := <-gone:
			// One that exits cleanly found a holder that was ending, and is started again
			if why != nil {
				return fmt.Errorf("hold: the holder started ended: %w; its log is %s", why, filepath.Join(c.Dir, "log"))
			}
			gone = nil
		default:
		}
		if gone == nil && noneListens(err) && tries < 5 {
			tries++
			if gone, err = spawn(c.Exe, c.Dir); err != nil {
				return fmt.Errorf("hold: start the holder: %w", err)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-end:
			return fmt.Errorf("hold: the holder started does not answer at %s: %w", SocketIn(c.Dir), err)
		case <-tick.C:
		}
		if conn, _, err = c.dial(); err == nil {
			return conn.Close()
		}
	}
}

// noneListens reports whether err, from a dial, says no holder listens.
func noneListens(err error) bool {
	return errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED)
}

// List is the shells the holder keeps, in the order they started.
func (c Client) List() ([]Shell, error) {
	conn, rep, err := c.ask(request{Op: opList})
	if err != nil {
		return nil, err
	}
	return rep.Shells, conn.Close()
}

// Start has the holder start a shell sized cols by rows, its screen in the colours of pal, and attaches to it.
func (c Client) Start(st Start, cols, rows int, pal vt.Palette) (*Pane, error) {
	return c.open(request{Op: opStart, Start: &st, Cols: cols, Rows: rows, Palette: &pal})
}

// Attach attaches to shell id, sized cols by rows, its screen in the colours of pal. The first Read of the Pane
// gives what draws its screen and scrollback.
func (c Client) Attach(id string, cols, rows int, pal vt.Palette) (*Pane, error) {
	return c.open(request{Op: opAttach, ID: id, Cols: cols, Rows: rows, Palette: &pal})
}

// End ends shell id, and the holder forgets it.
func (c Client) End(id string) error {
	conn, _, err := c.ask(request{Op: opEnd, ID: id})
	if err != nil {
		return err
	}
	return conn.Close()
}

// open makes req, a start or an attach, and reads the screen that follows the reply.
func (c Client) open(req request) (*Pane, error) {
	conn, rep, err := c.ask(req)
	if err != nil {
		return nil, err
	}
	r := bufio.NewReaderSize(conn, 64<<10)
	kind, body, err := readFrame(r)
	if err == nil && kind != frameScreen {
		err = fmt.Errorf("hold: a frame %q where the screen was due", kind)
	}
	var cols, rows int
	if err == nil {
		cols, rows, err = readSize(body)
	}
	if err == nil {
		err = conn.SetDeadline(time.Time{})
	}
	if err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return &Pane{id: rep.ID, c: c, conn: conn, r: r, pending: body[4:], Cols: cols, Rows: rows, done: make(chan struct{})}, nil
}

// Pane is a shell the holder keeps, as a session.Session: its first Read gives what draws its screen and
// scrollback, at Cols by Rows, and then what it writes. Close ends the shell; Detach leaves it to the holder.
type Pane struct {
	id         string
	Cols, Rows int
	c          Client

	conn net.Conn
	// Read alone touches these.
	r       *bufio.Reader
	pending []byte
	left    int

	wmu      sync.Mutex
	detached atomic.Bool
	closing  atomic.Bool
	closed   sync.Once

	done    chan struct{}
	endOnce sync.Once
	exit    Exit
}

// ID is the shell's ID at the holder.
func (p *Pane) ID() string { return p.id }

func (p *Pane) Read(b []byte) (int, error) {
	for {
		if len(p.pending) > 0 {
			n := copy(b, p.pending)
			p.pending = p.pending[n:]
			return n, nil
		}
		if p.left > 0 {
			n, err := p.r.Read(b[:min(len(b), p.left)])
			p.left -= n
			if err != nil {
				return n, p.lost(err)
			}
			return n, nil
		}
		kind, n, err := readHead(p.r)
		if err != nil {
			return 0, p.lost(err)
		}
		switch kind {
		case frameData:
			p.left = n
		case frameExit:
			body := make([]byte, n)
			var exit Exit
			if _, err := io.ReadFull(p.r, body); err != nil {
				return 0, p.lost(err)
			}
			if err := json.Unmarshal(body, &exit); err != nil {
				exit = Exit{Err: "hold: " + err.Error()}
			}
			p.ended(exit)
			return 0, io.EOF
		default:
			// Something a newer holder says, which this kakel does not know
			if _, err := io.CopyN(io.Discard, p.r, int64(n)); err != nil {
				return 0, p.lost(err)
			}
		}
	}
}

// lost ends the pane with the connection lost: kakel left it, or the holder went.
func (p *Pane) lost(err error) error {
	switch {
	case p.detached.Load():
		p.ended(Exit{Err: "left to kakel's shell holder"})
		return io.EOF
	case p.closing.Load():
		p.ended(Exit{})
		return io.EOF
	}
	p.ended(Exit{Err: "kakel's shell holder went: " + err.Error()})
	return io.EOF
}

// ended records how the shell ended, once.
func (p *Pane) ended(e Exit) {
	p.endOnce.Do(func() {
		p.exit = e
		close(p.done)
	})
}

// send sends one frame for the shell.
func (p *Pane) send(kind byte, body []byte) error {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	return writeFrame(p.conn, kind, body)
}

func (p *Pane) Write(b []byte) (int, error) {
	total := 0
	for total < len(b) {
		n := min(len(b)-total, mostData)
		if err := p.send(frameTyped, b[total:total+n]); err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// Resize sizes the shell.
func (p *Pane) Resize(cols, rows int) error {
	if !goodSize(cols, rows) {
		return nil
	}
	return p.send(frameSize, sizeBody(cols, rows))
}

// Close ends the shell, and the holder forgets it. After Detach it only lets go of the connection.
func (p *Pane) Close() error {
	var err error
	p.closed.Do(func() {
		p.closing.Store(true)
		// Closed first, so a write stuck on it ends
		if cerr := p.conn.Close(); !errors.Is(cerr, net.ErrClosed) {
			err = cerr
		}
		if !p.detached.Load() {
			err = errors.Join(err, p.c.End(p.id))
		}
		p.ended(Exit{})
	})
	return err
}

// Detach lets go of the shell, which the holder keeps.
func (p *Pane) Detach() {
	if p.detached.Swap(true) {
		return
	}
	_ = p.conn.Close()
	p.ended(Exit{Err: "left to kakel's shell holder"})
}

// Done is closed once the pane has ended: its shell ended, it was closed or let go, or the holder went.
func (p *Pane) Done() <-chan struct{} { return p.done }

// Wait waits for the shell to end, and returns how it did: nil for an exit status of 0.
func (p *Pane) Wait() error {
	<-p.done
	return p.exit.error()
}
