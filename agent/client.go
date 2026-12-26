package agent

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

// ErrGone says the window is not answering any more: it has closed, or
// the connection to it has.
var ErrGone = errors.New("agent: that window is no longer answering")

// Client is an agent's end of the connection to a window.
//
// One at a time: a client is written to and read from by whatever is
// asking, and an answer belongs to the request before it. The lock is
// what makes that true when two questions are asked at once.
type Client struct {
	conn net.Conn
	in   *bufio.Reader
	out  *json.Encoder

	// asking is held for the whole of one question and its answer, so
	// an answer belongs to the question before it.
	asking sync.Mutex

	// patience is how long an ordinary question has to be answered.
	patience time.Duration

	// shut is its own lock, and a small one. Closing must not wait for
	// a question to be answered: a wait can be minutes long, and the
	// thing that wants to close is often what would end it.
	shut   sync.Mutex
	closed bool

	// proven says the window proved it knows the proof key in the port
	// file, as a window reached by a code of today's shape must.
	proven bool
}

// ErrNotKakel says the program listening on the port in the port file
// could not prove it is the kakel that wrote the file, so it was not
// given the code.
var ErrNotKakel = errors.New("something other than kakel is listening on the agent port; start kakel and try again")

// Dial reaches the window a code names.
//
// The port file in kakel's settings directory says where kakel
// listens; a code of the older shape carries its port instead. For a
// code found by the port file, the window has to prove it knows the
// proof key in the file before Dial returns, so the code is never sent
// to a program that took the port of a kakel that has stopped.
func Dial(code string) (*Client, error) {
	port, key, err := findBy(code)
	if err != nil {
		return nil, err
	}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 5*time.Second)
	if err != nil {
		if key != nil {
			// The port file is left from a kakel that has stopped.
			return nil, fmt.Errorf("agent: kakel is not listening for agents on port %d: start kakel and try again: %w", port, err)
		}
		return nil, fmt.Errorf("agent: no kakel window is listening on port %d: %w", port, err)
	}
	c := clientOn(conn)
	greeting := ask{Do: "hello", Protocol: hello}
	if key != nil {
		var nonce [32]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return nil, errors.Join(fmt.Errorf("agent: no randomness for a nonce: %w", err), c.Close())
		}
		greeting.Nonce = hex.EncodeToString(nonce[:])
	}
	got, err := c.say(greeting)
	if err != nil {
		if key != nil {
			log.Printf("agent: %s on port %d did not answer as kakel: %v", conn.RemoteAddr(), port, err)
			return nil, errors.Join(fmt.Errorf("agent: %w", ErrNotKakel), c.Close())
		}
		return nil, errors.Join(
			fmt.Errorf("agent: %s is not a kakel window this can talk to: %w",
				conn.RemoteAddr(), err),
			c.Close())
	}
	if key != nil && !proves(key, greeting.Nonce, got.Proof) {
		log.Printf("agent: the program on port %d could not prove it is the kakel that wrote the port file; the code was not sent", port)
		return nil, errors.Join(fmt.Errorf("agent: %w", ErrNotKakel), c.Close())
	}
	c.proven = key != nil
	return c, nil
}

func clientOn(conn net.Conn) *Client {
	return &Client{
		conn:     conn,
		in:       bufio.NewReaderSize(conn, 4096),
		out:      json.NewEncoder(conn),
		patience: promptly,
	}
}

// NewClient is an agent's end of conn, a connection to a window made
// already, such as a channel to another of the user's kakels. That
// window proves nothing here: whoever made conn knows who it leads to.
// conn has to keep deadlines, and is closed when the window does not
// answer as one.
func NewClient(conn net.Conn) (*Client, error) {
	c := clientOn(conn)
	c.patience = farPatience
	if _, err := c.say(ask{Do: "hello", Protocol: hello}); err != nil {
		return nil, errors.Join(fmt.Errorf("agent: %w", err), c.Close())
	}
	return c, nil
}

// Proven says the window proved it is the kakel that wrote the port
// file. A connection made for a code of the older shape is not, and
// must not be given a code of today's shape.
func (c *Client) Proven() bool { return c.proven }

// NeedsProof says a code is of today's shape, found by the port file,
// and so may be given only to a window that has proved itself.
func NeedsProof(code string) bool {
	parts := strings.Split(strings.TrimSpace(code), "-")
	return len(parts) == 2 && parts[0] == codePrefix
}

// Port is the port the window this client reached listens on.
func (c *Client) Port() int {
	if a, ok := c.conn.RemoteAddr().(*net.TCPAddr); ok {
		return a.Port
	}
	return 0
}

// Use gives the window a code and gets back the share it names, with the
// panes in it.
func (c *Client) Use(code string) (Share, error) {
	got, err := c.say(ask{Do: "use", Code: code})
	if err != nil {
		return Share{}, err
	}
	if got.Share == nil {
		return Share{}, errors.New("agent: the window named no share")
	}
	return *got.Share, nil
}

// Panes is what this agent has been handed.
func (c *Client) Panes() ([]Pane, error) {
	got, err := c.say(ask{Do: "panes"})
	if err != nil {
		return nil, err
	}
	return got.Panes, nil
}

// Read is what is on a pane now, as the last lines of it. Zero lines is
// the screen; more than it holds reaches into what has scrolled off.
func (c *Client) Read(id string, lines int) (Look, error) {
	got, err := c.say(ask{Do: "read", Pane: id, Lines: lines})
	if err != nil {
		return Look{}, err
	}
	if got.Look == nil {
		return Look{}, errors.New("agent: the window sent no screen")
	}
	return *got.Look, nil
}

// Output is what the last command in a pane printed, at most most lines
// of it. A window that cannot tell where that output began says so.
func (c *Client) Output(id string, most int) (Look, error) {
	got, err := c.say(ask{Do: "output", Pane: id, Lines: most})
	if err != nil {
		return Look{}, err
	}
	if got.Look == nil {
		return Look{}, errors.New("agent: the window sent no screen")
	}
	return *got.Look, nil
}

// Secret asks the user to type something into a pane and waits for them
// to, up to wait. It reports whether they typed it, and never what.
func (c *Client) Secret(id, what string, wait time.Duration) (bool, error) {
	got, err := c.say(ask{
		Do: "secret", Pane: id, Text: what, WaitMS: int(wait.Milliseconds()),
	})
	if err != nil {
		return false, err
	}
	return got.Typed, nil
}

// Restart starts a pane's program again and gives back the pane, which
// is the pane it was.
func (c *Client) Restart(id string) (Pane, error) {
	got, err := c.say(ask{Do: "restart", Pane: id})
	if err != nil {
		return Pane{}, err
	}
	if got.Pane == nil {
		return Pane{}, errors.New("agent: the window named no pane")
	}
	return *got.Pane, nil
}

// Open opens another pane where a pane is and gives back the new one,
// handed over as it opened.
func (c *Client) Open(id string) (Pane, error) {
	got, err := c.say(ask{Do: "open", Pane: id})
	if err != nil {
		return Pane{}, err
	}
	if got.Pane == nil {
		return Pane{}, errors.New("agent: the window named no pane")
	}
	return *got.Pane, nil
}

// Send types text into a pane and then presses the named keys. Either
// may be empty, and a name the window does not know is refused with the
// names it has.
func (c *Client) Send(id, text string, keys []string) error {
	_, err := c.say(ask{Do: "send", Pane: id, Text: text, Keys: keys})
	return err
}

// Wait watches a pane until it says what was asked for, goes quiet, or
// the time runs out. It says how the waiting ended. Lines is how much of
// the pane to give back, as for Read.
func (c *Client) Wait(id string, lines int, until Until) (Look, Ending, error) {
	got, err := c.say(ask{Do: "wait", Pane: id, Lines: lines, Until: wait(until)})
	if err != nil {
		return Look{}, Ending{}, err
	}
	if got.Look == nil {
		return Look{}, Ending{}, errors.New("agent: the window sent no screen")
	}
	return *got.Look, Ending{GaveUp: got.Waited, Because: got.Because}, nil
}

// why says which ending this was, keeping what went wrong and what
// closing the connection said along with it.
//
// A window that ran out of time is not the same as one that hung up, and
// the two ask the user for different things: wait, or go and look at the
// window, against it has gone. Both are ErrGone, because the connection
// is finished with either way.
//
// The deadline is asked about as well as the error, because readLine
// reads a timeout as the conversation ending -- which is the right
// answer on the window's side of it and not here.
func why(err, closed error, bound time.Duration, by time.Time) error {
	end := error(ErrGone)
	if errors.Is(err, os.ErrDeadlineExceeded) || !time.Now().Before(by) {
		end = fmt.Errorf("%w: it did not answer within %v", ErrGone, bound)
	}
	if errors.Is(err, errGone) {
		// The conversation ending, which end already says, and says in
		// the words of this side of it.
		err = nil
	}
	return errors.Join(end, err, closed)
}

// promptly is how long a window has to answer an ordinary question.
// Long enough that a window busy drawing is not given up on, short
// enough that an agent gets an answer rather than a hang.
const promptly = 30 * time.Second

// answerWithin is how long this question may take.
//
// A wait is the one question meant to be slow: it takes as long as it
// was asked to take, so it gets that plus the time a window needs to
// notice and reply. Everything else gets promptly.
func (c *Client) answerWithin(want ask) time.Duration {
	// A client built without one -- a zero value, or a test -- still
	// gets a bound, because a deadline of now is a question that fails
	// before it is asked.
	patience := c.patience
	if patience <= 0 {
		patience = promptly
	}
	// A secret waits for a person to type.
	if want.Do == "secret" {
		asked := time.Duration(want.WaitMS) * time.Millisecond
		if asked <= 0 || asked > LongestCall {
			asked = LongestCall
		}
		return asked + patience
	}
	// The window gives a pane a minute to open, and a restart 30 seconds.
	if want.Do == "open" || want.Do == "restart" {
		return time.Minute + patience
	}
	if want.Do != "wait" {
		return patience
	}
	asked := time.Duration(want.Until.TimeoutMS) * time.Millisecond
	if asked <= 0 || asked > longestWait {
		asked = longestWait
	}
	return asked + patience
}

// Until says what a wait is waiting for. Whichever happens first.
type Until struct {
	// Contains ends the wait as soon as the screen holds this text.
	Contains string

	// SinceKeys waits for Contains to arrive rather than matching what
	// the pane already held.
	//
	// The text an agent waits for is often a word it just typed, and a
	// terminal echoes what is typed: "echo done" puts "done" on the
	// screen before the command has run at all. A wait that matched
	// that would end at once and prove nothing.
	//
	// Off by default, because sending keys and waiting are two calls
	// and anything short has finished before the second one arrives:
	// a wait that insisted on seeing the text land would miss it and
	// sit there until the time ran out. A caller that does both in one
	// go -- a list of steps -- asks for this, because for it there is
	// no gap to miss.
	SinceKeys bool

	// QuietMS ends it once the pane has said nothing for this long.
	// Zero asks the window for its own idea of long enough.
	QuietMS int

	// TimeoutMS gives up after this long and says what is on the screen
	// anyway. Zero asks the window for its own.
	TimeoutMS int
}

// Close hangs up. The panes go on running, and the user still has them.
//
// It does not wait for a question still being answered. Closing the
// connection is what ends one: the read it is parked in fails, and the
// question comes back saying the window stopped answering.
func (c *Client) Close() error {
	c.shut.Lock()
	defer c.shut.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	if err := c.conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		return fmt.Errorf("agent: close: %w", err)
	}
	return nil
}

// isClosed reports whether this has been hung up on.
func (c *Client) isClosed() bool {
	c.shut.Lock()
	defer c.shut.Unlock()
	return c.closed
}

// Gone reports whether this connection is finished with, either because
// it was closed or because the window stopped answering.
func (c *Client) Gone() bool { return c.isClosed() }

// say asks one thing and waits for the answer to it.
//
// A connection that breaks is closed here, so the next question says
// the window has gone rather than handing back whatever the network
// last complained about. Reading that twice is how an agent ends up
// with a socket error where an explanation belongs.
func (c *Client) say(want ask) (said, error) {
	c.asking.Lock()
	defer c.asking.Unlock()
	if c.isClosed() {
		return said{}, ErrGone
	}
	// A window that accepts, greets and then says nothing would park
	// this for ever, and the process running an agent has nothing that
	// could close the connection from the side. The bound covers the
	// question as well as the answer: a window that has stopped reading
	// blocks the write.
	bound := c.answerWithin(want)
	by := time.Now().Add(bound)
	if err := c.conn.SetDeadline(by); err != nil {
		return said{}, errors.Join(ErrGone, err, c.Close())
	}
	if err := c.out.Encode(want); err != nil {
		return said{}, why(err, c.Close(), bound, by)
	}
	// The answer may be a whole scrollback, so it is read against the
	// larger of the two limits.
	line, err := readLine(c.in, longestAnswer)
	if err != nil {
		return said{}, why(err, c.Close(), bound, by)
	}
	if err := c.conn.SetDeadline(time.Time{}); err != nil {
		return said{}, errors.Join(ErrGone, err, c.Close())
	}
	var got said
	if err := json.Unmarshal(line, &got); err != nil {
		return said{}, fmt.Errorf("agent: the window said something unreadable: %w", err)
	}
	if got.Error != "" {
		return said{}, errors.New(got.Error)
	}
	return got, nil
}
