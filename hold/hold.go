// Package hold keeps kakel's shells in a process of their own, the holder, so that they outlive kakel: kakel -hold.
//
// kakel talks to the holder over a Unix socket in its private folder. Each connection starts with a hello, which
// settles the version both speak, and then makes one request. A request to start a shell or attach to one goes on as
// that shell's stream: the holder sends its screen, as serve does to a client of another version, then what the shell
// writes, and its end; kakel sends what is typed, the size, and the end of the shell.
package hold

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/marrasen/kakel/vt"
)

// Version is the newest version of the protocol this holder and client speak. A holder serves every version from 1
// up to its own, so an older holder serves a newer kakel at the older one's version. Version 2 adds the update.
const Version = 2

// AdoptsFlag is what kakel -hold is asked, to say with SayAdopts which holders' shells it takes on.
const AdoptsFlag = "-adopts"

// handoverVersion is the newest version of the shells handed over on an update that this holder writes and reads.
const handoverVersion = 1

// adoptsSaid starts what SayAdopts writes.
const adoptsSaid = "kakel-hold-adopts"

// SayAdopts writes the newest version of the shells handed over on an update that this kakel takes on.
func SayAdopts(w io.Writer) error {
	_, err := fmt.Fprintf(w, "%s %d\n", adoptsSaid, handoverVersion)
	return err
}

// errShellEnded is an update given up as a shell ended while it was handed over.
var errShellEnded = errors.New("hold: a shell ended as the holder was updated; try again")

// Frames, each a byte that says what it is, four that say how long its body is, and the body.
const (
	// frameHello is the version the sender speaks, as a hello: the holder answers with the version both speak.
	frameHello = 'H'
	// frameRequest is a request, and frameReply the holder's answer to it.
	frameRequest = 'Q'
	frameReply   = 'R'
	// frameScreen is the columns and the rows, two bytes each, and what draws the screen and its scrollback at that
	// size on an emulator that is new, as vt.Terminal.ReplayAll writes it.
	frameScreen = 'S'
	// frameData is what the shell wrote.
	frameData = 'D'
	// frameExit is how the shell ended, as an Exit.
	frameExit = 'X'
	// frameTyped is what was typed, for the shell.
	frameTyped = 'T'
	// frameSize is the columns and the rows, two bytes each, to size the shell to.
	frameSize = 'Z'
	// frameEnd ends the shell, and the holder forgets it.
	frameEnd = 'E'
)

const (
	frameHead = 5
	// mostFrame is the longest frame read: a screen with its scrollback.
	mostFrame = 64 << 20
	// mostData is the most of the shell's output, or of what is typed, in one frame.
	mostData = 32 << 10
)

// Ops a request makes.
const (
	opList   = "list"
	opStart  = "start"
	opAttach = "attach"
	opEnd    = "end"
	opUpdate = "update"
)

// Shell is a shell the holder keeps.
type Shell struct {
	ID      string    `json:"id"`
	Command []string  `json:"command,omitempty"`
	Dir     string    `json:"dir,omitempty"`
	Title   string    `json:"title,omitempty"`
	Started time.Time `json:"started"`
	Ended   bool      `json:"ended,omitempty"`
}

// Start is a shell for the holder to start: its command, which is the login shell when empty, its folder, and what
// it adds to the holder's environment.
type Start struct {
	Command    []string `json:"command,omitempty"`
	Dir        string   `json:"dir,omitempty"`
	Env        []string `json:"env,omitempty"`
	Scrollback int      `json:"scrollback,omitempty"`
	// Login starts the login shell as one, when Command is empty: see session.LocalConfig.Login. A holder from before
	// it ignores it and starts the shell as it always did.
	Login bool `json:"login,omitempty"`
}

// Exit is how a shell ended: its exit status, or why there is none.
type Exit struct {
	Code int    `json:"code"`
	Err  string `json:"err,omitempty"`
}

// error is the Exit as Wait returns it: nil for a shell that exited with 0.
func (e Exit) error() error {
	switch {
	case e.Err != "":
		return errors.New(e.Err)
	case e.Code != 0:
		return &ExitError{Code: e.Code}
	}
	return nil
}

// ExitError is a shell that exited with a status other than 0.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

// ExitStatus is the status, as session.Status reads it.
func (e *ExitError) ExitStatus() int { return e.Code }

// hello is what each end says first.
type hello struct {
	Version int `json:"version"`
	PID     int `json:"pid,omitempty"`
	// Exe names the program the holder runs, as exeIdentity does, and Note says what went wrong as it was last
	// updated.
	Exe  string `json:"exe,omitempty"`
	Note string `json:"note,omitempty"`
}

// request is what kakel asks of the holder. Cols and Rows size the shell to attach to, Palette is the colours its
// screen is drawn in, and Exe the program to update the holder to.
type request struct {
	Op      string      `json:"op"`
	Exe     string      `json:"exe,omitempty"`
	ID      string      `json:"id,omitempty"`
	Start   *Start      `json:"start,omitempty"`
	Cols    int         `json:"cols,omitempty"`
	Rows    int         `json:"rows,omitempty"`
	Palette *vt.Palette `json:"palette,omitempty"`
}

// reply is the holder's answer: the error, or what was asked for.
type reply struct {
	Err    string  `json:"err,omitempty"`
	ID     string  `json:"id,omitempty"`
	Shells []Shell `json:"shells,omitempty"`
}

// SocketIn is the holder's socket in dir.
func SocketIn(dir string) string { return filepath.Join(dir, "sock") }

// mostSocket is the longest path a Unix socket may have on Linux and macOS alike.
const mostSocket = 103

// checkSocket says when the socket in dir has a path too long to be one.
func checkSocket(dir string) error {
	if sock := SocketIn(dir); len(sock) > mostSocket {
		return fmt.Errorf("hold: the path %s is too long for a socket, at most %d bytes", sock, mostSocket)
	}
	return nil
}

// PIDIn is the file in dir the holder writes its process ID to.
func PIDIn(dir string) string { return filepath.Join(dir, "pid") }

// writeFrame writes one frame of kind with body.
func writeFrame(w io.Writer, kind byte, body []byte) error {
	buf := make([]byte, frameHead+len(body))
	buf[0] = kind
	binary.BigEndian.PutUint32(buf[1:], uint32(len(body)))
	copy(buf[frameHead:], body)
	_, err := w.Write(buf)
	return err
}

// writeJSON writes v as a frame of kind.
func writeJSON(w io.Writer, kind byte, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeFrame(w, kind, body)
}

// readHead reads the start of a frame: its kind, and how long its body is.
func readHead(r io.Reader) (kind byte, n int, err error) {
	var head [frameHead]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, 0, err
	}
	size := binary.BigEndian.Uint32(head[1:])
	if size > mostFrame {
		return 0, 0, fmt.Errorf("hold: a frame %q of %d bytes", head[0], size)
	}
	return head[0], int(size), nil
}

// readFrame reads a whole frame.
func readFrame(r io.Reader) (kind byte, body []byte, err error) {
	kind, n, err := readHead(r)
	if err != nil {
		return 0, nil, err
	}
	body = make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return 0, nil, err
	}
	return kind, body, nil
}

// readJSON reads a frame of kind into v.
func readJSON(r io.Reader, kind byte, v any) error {
	got, body, err := readFrame(r)
	if err != nil {
		return err
	}
	if got != kind {
		return fmt.Errorf("hold: a frame %q where %q was due", got, kind)
	}
	return json.Unmarshal(body, v)
}

// sizeBody is cols and rows, two bytes each.
func sizeBody(cols, rows int) []byte {
	var b [4]byte
	binary.BigEndian.PutUint16(b[:], uint16(cols))
	binary.BigEndian.PutUint16(b[2:], uint16(rows))
	return b[:]
}

// readSize reads cols and rows from a body of four bytes.
func readSize(b []byte) (cols, rows int, err error) {
	if len(b) < 4 {
		return 0, 0, errors.New("hold: a size that is too short")
	}
	return int(binary.BigEndian.Uint16(b)), int(binary.BigEndian.Uint16(b[2:])), nil
}

// goodSize reports whether cols by rows is a size to give a shell.
func goodSize(cols, rows int) bool { return cols > 0 && rows > 0 && cols <= 1000 && rows <= 500 }
