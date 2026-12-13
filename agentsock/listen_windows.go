package agentsock

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// Path is the named pipe the kakel keeping its private files in private
// listens on, named for private so two kakels on one computer never
// share it. Windows OpenSSH reads SSH_AUTH_SOCK naming a pipe.
func Path(private string) string {
	sum := sha256.Sum256([]byte(private))
	return `\\.\pipe\kakel-agent-` + hex.EncodeToString(sum[:8])
}

// tagged is the pipe path p with tag in its name.
func tagged(p, tag string) string { return p + "-" + tag }

// pipeBuffer is the pipe's buffer each way: an agent message is small.
const pipeBuffer = 64 << 10

// Listen listens on the named pipe path, which only this user may open,
// and never from another computer. A pipe another program holds already
// is refused rather than shared.
func Listen(path string) (net.Listener, error) {
	sa, err := ownerOnly()
	if err != nil {
		return nil, err
	}
	l := &pipeListener{path: path, sa: sa}
	h, err := l.instance(true)
	if err != nil {
		return nil, fmt.Errorf("listen for the agent at %s: %w", path, err)
	}
	l.next = h
	return l, nil
}

// ownerOnly is a security descriptor that lets this user alone in.
func ownerOnly() (*windows.SecurityAttributes, error) {
	tok := windows.GetCurrentProcessToken()
	u, err := tok.GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("read who this user is, for the agent pipe: %w", err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + u.User.Sid.String() + ")")
	if err != nil {
		return nil, fmt.Errorf("make the agent pipe this user's only: %w", err)
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(sizeofSA)
	return sa, nil
}

// pipeListener hands out one connected instance of the pipe at a time.
type pipeListener struct {
	path string
	sa   *windows.SecurityAttributes

	mu     sync.Mutex
	next   windows.Handle
	closed bool
}

// instance makes one more instance of the pipe, the first refusing a
// pipe of that name that is there already.
func (l *pipeListener) instance(first bool) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(l.path)
	if err != nil {
		return 0, err
	}
	// Overlapped, so Close can cancel a read or a write another
	// goroutine waits in: a blocked read on a handle without it may not
	// end, and Close would wait for it.
	flags := uint32(windows.PIPE_ACCESS_DUPLEX | windows.FILE_FLAG_OVERLAPPED)
	if first {
		flags |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
	}
	mode := uint32(windows.PIPE_TYPE_BYTE | windows.PIPE_READMODE_BYTE | windows.PIPE_WAIT | windows.PIPE_REJECT_REMOTE_CLIENTS)
	return windows.CreateNamedPipe(name, flags, mode, windows.PIPE_UNLIMITED_INSTANCES, pipeBuffer, pipeBuffer, 0, l.sa)
}

// Accept waits for a program to open the pipe.
func (l *pipeListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	h, closed := l.next, l.closed
	l.mu.Unlock()
	if closed {
		return nil, net.ErrClosed
	}
	_, err := overlapped(h, func(o *windows.Overlapped, _ *uint32) error { return windows.ConnectNamedPipe(h, o) })
	if err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
		return nil, fmt.Errorf("agent pipe: %w", err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		// Opened by Close, to wake this.
		_ = windows.CloseHandle(h)
		return nil, net.ErrClosed
	}
	next, err := l.instance(false)
	if err != nil {
		l.closed = true
		return nil, fmt.Errorf("agent pipe: %w", err)
	}
	l.next = next
	return &pipeConn{h: h, addr: pipeAddr(l.path)}, nil
}

// Close stops listening: the instance waiting is opened once, which
// wakes Accept.
func (l *pipeListener) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	l.mu.Unlock()
	name, err := windows.UTF16PtrFromString(l.path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err == nil {
		_ = windows.CloseHandle(h)
	}
	return nil
}

// Addr is the pipe's path.
func (l *pipeListener) Addr() net.Addr { return pipeAddr(l.path) }

type pipeAddr string

func (pipeAddr) Network() string  { return "pipe" }
func (a pipeAddr) String() string { return string(a) }

// overlapped runs op, a read, a write or a connect on the overlapped
// handle h, and waits for it to end: done, failed, or cancelled by
// CancelIoEx.
func overlapped(h windows.Handle, op func(o *windows.Overlapped, n *uint32) error) (uint32, error) {
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = windows.CloseHandle(ev) }()
	o := windows.Overlapped{HEvent: ev}
	var n uint32
	err = op(&o, &n)
	if errors.Is(err, windows.ERROR_IO_PENDING) {
		err = windows.GetOverlappedResult(h, &o, &n, true)
	}
	return n, err
}

// pipeConn is one program's instance of the pipe.
type pipeConn struct {
	h    windows.Handle
	addr pipeAddr
	once sync.Once

	// ops counts the reads and writes on their way, which Close cancels
	// and waits for before it closes the handle; closed says Close has
	// begun, and no more start.
	mu     sync.Mutex
	ops    sync.WaitGroup
	closed bool
}

// begin counts one more read or write on its way, unless Close began.
func (c *pipeConn) begin() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return false
	}
	c.ops.Add(1)
	return true
}

func (c *pipeConn) Read(p []byte) (int, error) {
	if !c.begin() {
		return 0, net.ErrClosed
	}
	defer c.ops.Done()
	n, err := overlapped(c.h, func(o *windows.Overlapped, n *uint32) error { return windows.ReadFile(c.h, p, n, o) })
	switch {
	case errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED):
		return int(n), errEOF
	case errors.Is(err, windows.ERROR_OPERATION_ABORTED):
		return int(n), net.ErrClosed
	}
	return int(n), err
}

func (c *pipeConn) Write(p []byte) (int, error) {
	if !c.begin() {
		return 0, net.ErrClosed
	}
	defer c.ops.Done()
	n, err := overlapped(c.h, func(o *windows.Overlapped, n *uint32) error { return windows.WriteFile(c.h, p, n, o) })
	if errors.Is(err, windows.ERROR_OPERATION_ABORTED) {
		return int(n), net.ErrClosed
	}
	return int(n), err
}

// Close cancels the reads and writes on their way, again until each has
// ended, as one may start just after a cancel, then closes the pipe.
func (c *pipeConn) Close() error {
	var err error
	c.once.Do(func() {
		c.mu.Lock()
		c.closed = true
		c.mu.Unlock()
		ended := make(chan struct{})
		go func() {
			c.ops.Wait()
			close(ended)
		}()
		for done := false; !done; {
			_ = windows.CancelIoEx(c.h, nil)
			select {
			case <-ended:
				done = true
			case <-time.After(10 * time.Millisecond):
			}
		}
		_ = windows.DisconnectNamedPipe(c.h)
		err = windows.CloseHandle(c.h)
	})
	return err
}

func (c *pipeConn) LocalAddr() net.Addr              { return c.addr }
func (c *pipeConn) RemoteAddr() net.Addr             { return c.addr }
func (c *pipeConn) SetDeadline(time.Time) error      { return nil }
func (c *pipeConn) SetReadDeadline(time.Time) error  { return nil }
func (c *pipeConn) SetWriteDeadline(time.Time) error { return nil }

// HasOwn reports whether this computer has an SSH agent of its own for
// the shells kakel starts: SSH_AUTH_SOCK names a pipe, or Windows
// OpenSSH's agent runs.
func HasOwn() bool {
	if p := os.Getenv("SSH_AUTH_SOCK"); strings.HasPrefix(p, `\\`) {
		return true
	}
	_, err := os.Stat(`\\.\pipe\openssh-ssh-agent`)
	return err == nil
}
