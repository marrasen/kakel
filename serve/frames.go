package serve

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// What goes down a screens channel, chanScreens, each way: frames. A
// byte says what each is, four more how long its body is, and the body
// follows. Every kind has a most, which is checked before anything is
// made to hold it.
//
// From the served window:
const (
	// frameScreen is the columns and the rows of the pane, two bytes
	// each, and the whole screen at that size, as vt.Terminal.Replay
	// writes it. Everything before it is past.
	frameScreen = 'S'

	// frameData is what the program wrote.
	frameData = 'D'

	// frameProgram is one byte: 0 once the program has ended, and 1
	// while one runs. Four more count those started in another's place
	// since the channel was opened.
	frameProgram = 'P'
)

// From the client:
const (
	// frameTyped is what it typed. It begins with the count of
	// frameProgram as the client had it, in four bytes: what was typed
	// for a program that ended is not for the next.
	frameTyped = 'T'

	// frameFit is the columns and the rows, two bytes each, that the
	// pane has room for at the client, for the served window to size the
	// program to while the client sets the size. Both zero give the size
	// back. Only the latest counts.
	frameFit = 'Z'
)

// The most of each, and how long the fixed ones are.
const (
	frameHead  = 5
	fitLen     = 4
	countLen   = 4
	programLen = 1 + countLen

	mostTyped  = 64 << 10
	mostScreen = 16 << 20
	mostData   = 32 << 10

	// mostScreenCols and mostScreenRows are the largest screen a pane
	// has: more than the largest there are, and what a page can hold.
	mostScreenCols, mostScreenRows = 1000, 500
)

// frameMosts is the most of each kind of frame a reader takes.
type frameMosts map[byte]int

var (
	screensToClient = frameMosts{frameScreen: mostScreen + 4, frameData: mostData, frameProgram: programLen}
	screensToHost   = frameMosts{frameTyped: countLen + mostTyped, frameFit: fitLen}
)

// errFrame is a far end that says something it has no business saying
// on a screens channel.
var errFrame = errors.New("serve: the other end said something this kakel does not know")

// cells is the size of a terminal, in columns and rows.
type cells struct{ cols, rows int }

// goodScreen reports whether a screen of cols by rows is one to hold.
func goodScreen(cols, rows int) bool {
	return cols > 0 && rows > 0 && cols <= mostScreenCols && rows <= mostScreenRows
}

// readHead reads the start of a frame: its kind, and how long its body
// is.
func readHead(r io.Reader, of frameMosts) (kind byte, n int, err error) {
	var head [frameHead]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, 0, err
	}
	most, known := of[head[0]]
	size := binary.BigEndian.Uint32(head[1:])
	if !known || uint64(size) > uint64(most) {
		return 0, 0, fmt.Errorf("%w: %q of %d bytes", errFrame, head[0], size)
	}
	return head[0], int(size), nil
}

// readFrame reads a whole frame, its body into buf, which it grows as
// the body comes rather than by what the frame says it is.
func readFrame(r io.Reader, of frameMosts, buf []byte) (kind byte, body []byte, err error) {
	kind, n, err := readHead(r, of)
	if err != nil {
		return 0, buf[:0], err
	}
	body = buf[:0]
	for len(body) < n {
		next := min(n-len(body), 64<<10)
		have := len(body)
		body = append(body, make([]byte, next)...)
		if _, err := io.ReadFull(r, body[have:]); err != nil {
			return 0, body[:0], err
		}
	}
	return kind, body, nil
}

// frame is a frame, whole.
func frame(kind byte, parts ...[]byte) []byte {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	b := make([]byte, frameHead, frameHead+n)
	b[0] = kind
	binary.BigEndian.PutUint32(b[1:], uint32(n))
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}

// screenFrame is the screen p, of cols by rows.
func screenFrame(cols, rows int, p []byte) []byte {
	var size [4]byte
	binary.BigEndian.PutUint16(size[:], uint16(cols))
	binary.BigEndian.PutUint16(size[2:], uint16(rows))
	return frame(frameScreen, size[:], p)
}

// programFrame says whether the program runs, and which it is.
func programFrame(runs bool, count uint32) []byte {
	b := []byte{0}
	if runs {
		b[0] = 1
	}
	return frame(frameProgram, binary.BigEndian.AppendUint32(b, count))
}

// typedFrame is what was typed for program count.
func typedFrame(count uint32, text []byte) []byte {
	return frame(frameTyped, binary.BigEndian.AppendUint32(nil, count), text)
}

// splitTyped reads the body of a typedFrame. One too short says
// nothing.
func splitTyped(body []byte) (count uint32, text []byte) {
	if len(body) < countLen {
		return 0, nil
	}
	return binary.BigEndian.Uint32(body), body[countLen:]
}

// fitFrame asks for the pane to be c.
func fitFrame(c cells) []byte {
	var b [fitLen]byte
	binary.BigEndian.PutUint16(b[:], uint16(c.cols))
	binary.BigEndian.PutUint16(b[2:], uint16(c.rows))
	return frame(frameFit, b[:])
}

// readFit reads the body of a fitFrame: a size to hold, or none, and
// whether it is either.
func readFit(body []byte) (cells, bool) {
	if len(body) != fitLen {
		return cells{}, false
	}
	c := cells{cols: int(binary.BigEndian.Uint16(body)), rows: int(binary.BigEndian.Uint16(body[2:]))}
	return c, c == cells{} || goodScreen(c.cols, c.rows)
}
