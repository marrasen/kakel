//go:build unix

package session

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/aymanbagabas/go-pty"
	"golang.org/x/sys/unix"
)

// PTY is the master of the pseudo-terminal s runs on and its shell's process ID, for this process to hand to the
// program it runs next, which takes the shell on with Adopt. The master is made non-blocking, so a read deadline
// stops a read that waits on it. s is a shell StartLocal or Adopt started, before anything reads it.
func PTY(s Session) (*os.File, int, error) {
	var master *os.File
	var pid int
	switch s := s.(type) {
	case *local:
		u, ok := s.pty.(pty.UnixPty)
		if !ok {
			return nil, 0, errors.New("session: the shell's terminal cannot be handed over")
		}
		master, pid = u.Master(), s.proc.Pid
	case *adopted:
		master, pid = s.master, s.pid
	default:
		return nil, 0, fmt.Errorf("session: a %T cannot be handed over", s)
	}
	// Only a file Go polls takes a deadline, and only one it polls reads on when non-blocking
	if err := master.SetReadDeadline(time.Time{}); err != nil {
		return nil, 0, fmt.Errorf("session: the shell's terminal cannot be handed over: %w", err)
	}
	conn, err := master.SyscallConn()
	if err != nil {
		return nil, 0, err
	}
	var nerr error
	if err := conn.Control(func(fd uintptr) { nerr = syscall.SetNonblock(int(fd), true) }); err != nil {
		return nil, 0, err
	}
	if nerr != nil {
		return nil, 0, nerr
	}
	return master, pid, nil
}

// Waited reports whether the shell of s has ended and been waited for, and how it ended, as Wait returns it.
func Waited(s Session) (bool, error) {
	var done chan struct{}
	switch s := s.(type) {
	case *local:
		done = s.done
	case *adopted:
		done = s.done
	default:
		return false, nil
	}
	select {
	case <-done:
		return true, s.Wait()
	default:
		return false, nil
	}
}

// Adopt is shell pid, a child of this process, on the pseudo-terminal whose master is master, as a Session: a shell
// the program this process ran before started, and handed over from PTY.
func Adopt(master *os.File, pid int) Session {
	a := &adopted{master: master, pid: pid, done: make(chan struct{})}
	go func() {
		_ = a.Wait()
		close(a.done)
	}()
	return a
}

// AdoptWaited is Adopt for a shell that has ended and been waited for already, as waited says.
func AdoptWaited(master *os.File, pid int, waited error) Session {
	a := &adopted{master: master, pid: pid, done: make(chan struct{})}
	a.waitOnce.Do(func() { a.waitErr = waited })
	close(a.done)
	return a
}

// adopted is a shell Adopt took on.
type adopted struct {
	master *os.File
	pid    int
	// done is closed once the shell has been waited for.
	done chan struct{}

	waitOnce  sync.Once
	waitErr   error
	closeOnce sync.Once
	closeErr  error
}

func (a *adopted) Read(b []byte) (int, error) {
	n, err := a.master.Read(b)
	if err != nil && n == 0 && isPtyClosed(err) {
		return 0, io.EOF
	}
	return n, err
}

func (a *adopted) Write(b []byte) (int, error) {
	total := 0
	for total < len(b) {
		n, err := a.master.Write(b[total:])
		total += n
		if err != nil {
			return total, err
		}
		if n == 0 {
			return total, io.ErrShortWrite
		}
	}
	return total, nil
}

func (a *adopted) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	conn, err := a.master.SyscallConn()
	if err != nil {
		return err
	}
	var ierr error
	if err := conn.Control(func(fd uintptr) {
		ierr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(rows), Col: uint16(cols)})
	}); err != nil {
		return err
	}
	return ierr
}

func (a *adopted) Wait() error {
	a.waitOnce.Do(func() { a.waitErr = waitFor(a.pid) })
	return a.waitErr
}

// Close hangs the shell up, and kills it when it has not ended a moment later.
func (a *adopted) Close() error {
	a.closeOnce.Do(func() {
		a.closeErr = a.master.Close()
		select {
		case <-a.done:
		case <-time.After(hangupGrace):
			// Not yet waited for, so pid is still the shell's
			_ = syscall.Kill(a.pid, syscall.SIGKILL)
		}
	})
	return a.closeErr
}

// waitFor waits for child pid to end, and returns how it did as Status reads it.
func waitFor(pid int) error {
	var ws syscall.WaitStatus
	for {
		_, err := syscall.Wait4(pid, &ws, 0, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if errors.Is(err, syscall.ECHILD) {
			return errors.New("its exit status went as kakel's shell holder was updated")
		}
		if err != nil {
			return fmt.Errorf("session: wait for %d: %w", pid, err)
		}
		break
	}
	switch {
	case ws.Exited() && ws.ExitStatus() == 0:
		return nil
	case ws.Exited():
		return &ExitError{Code: ws.ExitStatus()}
	case ws.Signaled():
		return &ExitError{Code: 128 + int(ws.Signal()), Signal: ws.Signal().String()}
	}
	return fmt.Errorf("session: %d ended as %v", pid, ws)
}

// ExitError is how an adopted shell ended: its exit status, or the signal that ended it and 128 plus its number.
type ExitError struct {
	Code   int
	Signal string
}

func (e *ExitError) Error() string {
	if e.Signal != "" {
		return "signal: " + e.Signal
	}
	return fmt.Sprintf("exit status %d", e.Code)
}

// ExitStatus is the status, as Status reads it.
func (e *ExitError) ExitStatus() int { return e.Code }
