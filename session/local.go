package session

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/kakel/internal/build"
)

// hangupGrace is how long Close waits for a child to act on the hangup
// before killing it. A shell exits in microseconds; a child that ignores
// SIGHUP would otherwise outlive the window that started it.
const hangupGrace = 250 * time.Millisecond

// LocalConfig describes a shell to run on this machine.
type LocalConfig struct {
	// Command is the program and its arguments. Empty means the user's
	// login shell.
	Command []string

	// Dir is the working directory. Empty means the current one.
	Dir string

	// Env is added to the inherited environment. TERM is set for you
	// unless you set it here.
	Env []string

	// Cols and Rows are the initial window size.
	Cols, Rows int

	// Login starts the user's shell, when Command is empty, as a login
	// shell, as sshd and login do, so it reads the profile (/etc/profile
	// and ~/.profile for bash). It does nothing for a Command named, for
	// a shell not known to take -l, and on Windows.
	Login bool
}

// local is a shell attached to a pseudo-terminal. On Unix that is a
// classic PTY, through go-pty; on Windows it is a ConPTY, through
// internal/conpty.
type local struct {
	pty terminal
	// proc is the shell, and wait waits for it to end.
	proc *os.Process
	wait func() error

	// closeOnce guards Close: closing the pty twice is not safe, and the
	// UI can reach Close by more than one path (window closed, shell
	// exited, error on read).
	closeOnce sync.Once
	closeErr  error

	waitOnce sync.Once
	waitErr  error

	// done is closed once the child has been reaped, so Close can tell
	// whether the hangup worked without polling.
	done chan struct{}

	// detached records that this process no longer holds the pty slave,
	// which makes go-pty's own Close report a harmless double close.
	detached bool

	// ptyMu orders releasing the terminal against resizing it, because on
	// Windows a resize after the pseudoconsole is freed would use a handle
	// that no longer exists. Read and Write stay outside it: release holds
	// it while the console host drains, and a reader waiting for the lock
	// would deadlock the reaper.
	ptyMu sync.RWMutex

	// released records that the terminal has been let go of, so the close
	// that follows only has the pipes left to shut.
	released bool

	// job holds the shell and everything it starts. It kills them if
	// kakel ends without reaching Close; on Unix it is empty.
	job shellJob
}

// StartLocal runs a shell attached to a new pseudo-terminal.
func StartLocal(cfg LocalConfig) (Session, error) {
	argv := cfg.Command
	login := false
	if len(argv) == 0 {
		sh, err := defaultShell()
		if err != nil {
			return nil, err
		}
		argv = sh
		login = cfg.Login && runtime.GOOS != "windows"
	}

	// Sized before the shell starts. A shell that reads the window size
	// at startup — which is most of them — would otherwise get the
	// default 80x24 and lay out its prompt for the wrong width.
	p, err := openTerminal(cfg.Cols, cfg.Rows)
	if err != nil {
		return nil, err
	}

	// A bare name is looked for on PATH first, as exec.Command does. On
	// Windows go-pty joined it to Dir instead, so cmd.exe started in a
	// folder became that folder's cmd.exe, which isn't there.
	name := argv[0]
	if !strings.ContainsAny(name, `/\`) {
		if found, err := exec.LookPath(name); err == nil {
			name = found
		}
	}
	env := append(os.Environ(), cfg.Env...)
	if !hasEnv(cfg.Env, "TERM") {
		env = append(env, "TERM=xterm-256color")
	}
	// TERM names a kind of terminal and every terminal borrows the same
	// few names, so this is the only way a program can tell which one it
	// is talking to.
	if !hasEnv(cfg.Env, "TERM_PROGRAM") {
		env = append(env, "TERM_PROGRAM="+build.Name)
	}
	if !hasEnv(cfg.Env, "TERM_PROGRAM_VERSION") {
		env = append(env, "TERM_PROGRAM_VERSION="+build.Version())
	}

	args := argv
	if login {
		args = loginArgs(argv)
	}
	proc, wait, err := startIn(p, name, args, cfg.Dir, env)
	if err != nil {
		_ = p.Close()
		return nil, fmt.Errorf("start %s: %w", argv[0], err)
	}

	job, err := holdShell(proc.Pid)
	if err != nil {
		_ = proc.Kill()
		_ = p.Close()
		return nil, err
	}

	l := &local{pty: p, proc: proc, wait: wait, job: job, done: make(chan struct{})}

	// Hand the slave back to the child alone. With this process no
	// longer holding it, the master drains and then reports the child's
	// exit by itself, so nothing has to close the pty out from under a
	// pending read — which would throw away whatever output was still
	// buffered.
	l.detached = detachSlave(p)

	go func() {
		_ = l.Wait()
		// Closed the moment the child has been reaped, and before the
		// Close below, which takes the same lock a Close from the window
		// holds: one waiting for this channel inside that lock would
		// wait for a channel this goroutine could no longer close.
		close(l.done)
		if l.detached {
			return
		}
		// Let go of the terminal so a pending read drains the last output
		if !l.release() {
			// Nothing to let go of, so the only way to unblock a pending
			// read is to close the pty.
			_ = l.Close()
		}
	}()
	return l, nil
}

func (l *local) Read(b []byte) (int, error) {
	n, err := l.pty.Read(b)
	// The end of a session arrives in a platform-specific way: EIO on
	// Linux once the last slave closes, a broken pipe on Windows, and
	// os.ErrClosed when the reaper above closes the pty out from under a
	// blocked read. Normalising to io.EOF leaves the caller one case.
	if err != nil && n == 0 && isPtyClosed(err) {
		return 0, io.EOF
	}
	return n, err
}

// Write sends input to the child. It loops until everything is written,
// because a short write with no error is legal for an io.Writer and
// would otherwise drop the tail of a paste silently.
func (l *local) Write(b []byte) (int, error) {
	total := 0
	for total < len(b) {
		n, err := l.pty.Write(b[total:])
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

func (l *local) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	l.ptyMu.RLock()
	defer l.ptyMu.RUnlock()
	if l.released {
		// The child and its terminal are both gone, so there is nothing
		// left to resize.
		return nil
	}
	return l.pty.Resize(cols, rows)
}

func (l *local) Wait() error {
	l.waitOnce.Do(func() { l.waitErr = l.wait() })
	return l.waitErr
}

// release lets go of the terminal so a pending read drains the child's last
// output before it ends, and reports whether it could.
func (l *local) release() bool {
	l.ptyMu.Lock()
	defer l.ptyMu.Unlock()
	if !l.released && releaseTerminal(l.pty) {
		l.released = true
	}
	return l.released
}

// Close hangs the child up and then makes sure it is gone, without waiting
// for output the user is no longer going to read.
func (l *local) Close() error {
	l.closeOnce.Do(func() {
		// Closing the pty sends the child a hangup. Killing it outright
		// first would deny a shell the chance to run its exit hooks.
		var err error
		if l.release() {
			// The reaper may already have done this, and releasing twice
			// is not safe, so only the pipes are left to shut.
			err = closeReleased(l.pty)
		} else {
			err = l.pty.Close()
		}
		if l.detached && closeErrIsBenign(err) {
			// go-pty closes the slave this process already released.
			err = nil
		}
		// The job is there for a kakel that never reaches this point, so
		// a pane the user closed lets go of it rather than killing what the
		// shell started.
		l.closeErr = errors.Join(err, l.job.letGo())

		// A child that ignores SIGHUP would outlive the window, holding
		// the terminal's file descriptors and, with tabs, leaking one
		// process per closed tab.
		select {
		case <-l.done:
		case <-time.After(hangupGrace):
			_ = l.proc.Kill()
		}
	})
	return l.closeErr
}

// isPtyClosed reports whether err means the far end went away rather
// than something going wrong.
func isPtyClosed(err error) bool {
	return errors.Is(err, io.EOF) ||
		errors.Is(err, os.ErrClosed) ||
		errPtyHangup(err)
}

// hasEnv reports whether env sets key. The comparison ignores case
// because Windows environment variables are case-insensitive, and
// os/exec keeps the last of a duplicated name there — so a caller's
// "Term=dumb" would otherwise be silently overridden by an appended
// "TERM=xterm-256color".
func hasEnv(env []string, key string) bool {
	for _, e := range env {
		name, _, ok := strings.Cut(e, "=")
		if ok && strings.EqualFold(name, key) {
			return true
		}
	}
	return false
}

// loginShells are the shells that take -l, first on the line, to start
// as a login shell.
var loginShells = map[string]bool{
	"sh": true, "bash": true, "dash": true, "zsh": true, "ksh": true, "mksh": true,
	"fish": true, "tcsh": true, "csh": true, "nu": true, "pwsh": true,
}

// loginArgs is argv with the shell told to start as a login shell, or
// argv as it is for a shell not known to take -l.
//
// sshd and login say it with a dash in front of the shell's name, as
// argv[0], but go-pty starts a program under its own path and drops the
// name it is given, so -l it is.
func loginArgs(argv []string) []string {
	if !loginShells[filepath.Base(argv[0])] {
		return argv
	}
	return append([]string{argv[0], "-l"}, argv[1:]...)
}

// DefaultShell returns what a pane on this machine runs when it is
// handed no command: the user's login shell, falling back to something
// the platform is known to have.
//
// Asked once and remembered. The environment does not change under a
// running program, and a caller naming a pane asks once a pane once a
// frame.
var DefaultShell = sync.OnceValues(defaultShell)

// defaultShell returns the user's login shell, falling back to something
// that exists on the platform.
func defaultShell() ([]string, error) {
	if runtime.GOOS == "windows" {
		if c := os.Getenv("COMSPEC"); c != "" {
			return []string{c}, nil
		}
		// PowerShell is the better shell but cmd.exe is the one that is
		// always present.
		return []string{"cmd.exe"}, nil
	}
	if sh := os.Getenv("SHELL"); sh != "" {
		return []string{sh}, nil
	}
	for _, candidate := range []string{"/bin/bash", "/bin/sh"} {
		if _, err := exec.LookPath(candidate); err == nil {
			return []string{candidate}, nil
		}
	}
	return nil, errors.New("no shell found: set $SHELL or pass a command")
}
