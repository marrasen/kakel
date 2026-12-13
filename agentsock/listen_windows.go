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
	flags := uint32(windows.PIPE_ACCESS_DUPLEX)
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
	err := windows.ConnectNamedPipe(h, nil)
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

// pipeConn is one program's instance of the pipe.
type pipeConn struct {
	h    windows.Handle
	addr pipeAddr
	once sync.Once
}

func (c *pipeConn) Read(p []byte) (int, error) {
	var n uint32
	err := windows.ReadFile(c.h, p, &n, nil)
	if errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED) {
		return int(n), errEOF
	}
	return int(n), err
}

func (c *pipeConn) Write(p []byte) (int, error) {
	var n uint32
	err := windows.WriteFile(c.h, p, &n, nil)
	return int(n), err
}

func (c *pipeConn) Close() error {
	var err error
	c.once.Do(func() {
		_ = windows.CancelIoEx(c.h, nil)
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
