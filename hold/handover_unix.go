//go:build unix

package hold

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/marrasen/kakel/session"
	"github.com/marrasen/kakel/vt"
)

// fromEnv names the file, by its descriptor, that a holder updated to this program reads the shells handed over from.
const fromEnv = "KAKEL_HOLD_FROM"

// failedEnv says why the program a holder was updated to could not take its shells on, as it went back.
const failedEnv = "KAKEL_HOLD_FAILED"

// errUpdating is a request made while the holder hands its shells over.
var errUpdating = errors.New("hold: the holder is being updated")

// execInto runs a program in place of this one, and fileListener takes a socket on; tests stand others in.
var (
	execInto     = syscall.Exec
	fileListener = net.FileListener
)

// handover is what a holder hands the program it updates to, beside the descriptors it names.
// Back is the program handing over, for the one it runs to go back to, -1 where there is none.
type handover struct {
	Version  int      `json:"version"`
	Listener int      `json:"listener"`
	Lock     int      `json:"lock"`
	Back     int      `json:"back"`
	Shells   []handed `json:"shells"`
}

// handed is a shell handed over: Screen draws its terminal on one that is new, and Master is the descriptor of its
// pseudo-terminal, -1 once it has ended. Waited is set for a shell waited for whose output is not all read, with its
// exit status in WaitedExit.
type handed struct {
	ID         string     `json:"id"`
	Command    []string   `json:"command,omitempty"`
	Dir        string     `json:"dir,omitempty"`
	Started    time.Time  `json:"started"`
	Cols       int        `json:"cols"`
	Rows       int        `json:"rows"`
	Scrollback int        `json:"scrollback"`
	Palette    vt.Palette `json:"palette"`
	Title      string     `json:"title,omitempty"`
	Screen     string     `json:"screen"`
	Ended      bool       `json:"ended,omitempty"`
	Exit       Exit       `json:"exit"`
	PID        int        `json:"pid"`
	Master     int        `json:"master"`
	Waited     bool       `json:"waited,omitempty"`
	WaitedExit Exit       `json:"waitedExit"`
}

// exeIdentity names the program at path by the file it is, so a program put in its place is told apart.
func exeIdentity(path string) (string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "", fmt.Errorf("hold: no file status for %s", path)
	}
	return fmt.Sprintf("%v:%v:%d:%d", st.Dev, st.Ino, fi.Size(), fi.ModTime().UnixNano()), nil
}

// ownIdentity names the program this process runs, as exeIdentity does, or is "" where it cannot be told.
func ownIdentity() string {
	// The file run, even once another has taken its name
	path := "/proc/self/exe"
	if _, err := os.Stat(path); err != nil {
		if path, err = os.Executable(); err != nil {
			log.Printf("which program this is: %v", err)
			return ""
		}
	}
	id, err := exeIdentity(path)
	if err != nil {
		log.Printf("which program this is: %v", err)
	}
	return id
}

// pause is a shell's pump stopped while the holder hands it over.
type pause struct {
	// parked is closed once the pump waits, and resume closed for it to read on.
	parked, resume chan struct{}
}

// park waits, when the holder stopped the pump to hand the shell over, until it may read on. A deadline left from a
// handover that gave up is cleared.
func (sh *held) park() {
	sh.mu.Lock()
	p := sh.paused
	sh.mu.Unlock()
	if p == nil {
		if err := sh.master.SetReadDeadline(time.Time{}); err != nil {
			log.Printf("%s reads on: %v", sh.id, err)
		}
		return
	}
	close(p.parked)
	<-p.resume
}

// stopPump stops the shell's pump, with all it has read kept on the terminal.
func (sh *held) stopPump() error {
	select {
	case <-sh.pumped:
		return nil
	default:
	}
	if sh.master == nil {
		return errors.New("its terminal cannot be handed over")
	}
	p := &pause{parked: make(chan struct{}), resume: make(chan struct{})}
	sh.mu.Lock()
	sh.paused = p
	sh.mu.Unlock()
	if err := sh.master.SetReadDeadline(time.Now()); err != nil {
		return err
	}
	select {
	case <-p.parked:
	case <-sh.pumped:
	case <-time.After(sendWait):
		return errors.New("its output does not stop")
	}
	return nil
}

// startPump lets a pump stopped by stopPump read on.
func (sh *held) startPump() {
	sh.mu.Lock()
	p := sh.paused
	sh.mu.Unlock()
	if p == nil {
		return
	}
	// The deadline goes first, so the pump never sees it unasked
	if err := sh.master.SetReadDeadline(time.Time{}); err != nil {
		log.Printf("%s reads on: %v", sh.id, err)
	}
	sh.mu.Lock()
	sh.paused = nil
	sh.mu.Unlock()
	close(p.resume)
}

// handed is the shell as it is handed over, its pump stopped.
func (sh *held) handed() handed {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	seq, _ := sh.term.ReplayAll()
	hs := handed{
		ID: sh.id, Command: sh.command, Dir: sh.dir, Started: sh.started, Cols: sh.cols, Rows: sh.rows,
		Scrollback: sh.scrollback, Palette: sh.palette, Title: sh.term.Title(), Screen: seq,
		Ended: sh.ended, Exit: sh.exit, PID: sh.pid, Master: -1,
	}
	if !hs.Ended {
		// Waited for, its output not yet all read: its exit status goes with it
		if waited, how := session.Waited(sh.sess); waited {
			hs.Waited, hs.WaitedExit = true, exitOf(how)
		}
	}
	return hs
}

// update runs exe in place of this program, which takes on every shell, or returns why it could not with every shell
// kept as it was.
func (h *holder) update(exe string) (err error) {
	if !filepath.IsAbs(exe) {
		return fmt.Errorf("hold: %q is no absolute path", exe)
	}
	if err := checkAdopts(exe); err != nil {
		return err
	}
	h.mu.Lock()
	if h.updating {
		h.mu.Unlock()
		return errUpdating
	}
	shells := make([]*held, 0, len(h.order))
	// Reached only when the update failed: everything goes on as it was
	defer func() {
		for _, sh := range shells {
			sh.mu.Lock()
			sh.handing = false
			sh.mu.Unlock()
			sh.startPump()
		}
		h.mu.Lock()
		h.updating = false
		h.mu.Unlock()
	}()
	for _, id := range h.order {
		sh := h.shells[id]
		sh.mu.Lock()
		attached := sh.to != nil
		sh.handing = !attached
		sh.mu.Unlock()
		if attached {
			h.mu.Unlock()
			return fmt.Errorf("hold: a kakel is attached to %s", id)
		}
		shells = append(shells, sh)
	}
	h.updating = true
	h.mu.Unlock()
	for _, sh := range shells {
		if err := sh.stopPump(); err != nil {
			return fmt.Errorf("hold: stop %s: %w", sh.id, err)
		}
	}
	// No shell starts while descriptors are kept across the exec, to take them with it
	h.forkMu.Lock()
	defer h.forkMu.Unlock()
	var kept []int
	defer func() {
		for _, fd := range kept {
			syscall.CloseOnExec(fd)
		}
	}()
	keep := func(rc syscall.RawConn) (int, error) {
		fd := -1
		var ferr error
		if err := rc.Control(func(u uintptr) {
			fd = int(u)
			_, ferr = unix.FcntlInt(u, unix.F_SETFD, 0)
		}); err != nil {
			return -1, err
		}
		if ferr != nil {
			return -1, ferr
		}
		kept = append(kept, fd)
		return fd, nil
	}
	st := handover{Version: handoverVersion, Back: -1}
	for _, sh := range shells {
		hs := sh.handed()
		if !hs.Ended {
			rc, err := sh.master.SyscallConn()
			if err == nil {
				hs.Master, err = keep(rc)
			}
			if err != nil {
				return fmt.Errorf("hold: hand %s over: %w", sh.id, err)
			}
		}
		st.Shells = append(st.Shells, hs)
	}
	ul, ok := h.ln.(*net.UnixListener)
	if !ok {
		return fmt.Errorf("hold: a %T cannot be handed over", h.ln)
	}
	rc, err := ul.SyscallConn()
	if err == nil {
		st.Listener, err = keep(rc)
	}
	if err == nil {
		rc, err = h.lock.SyscallConn()
	}
	if err == nil {
		st.Lock, err = keep(rc)
	}
	if err != nil {
		return fmt.Errorf("hold: hand the socket over: %w", err)
	}
	// This program, for the next to go back to when it cannot take the shells on
	back, err := os.Open("/proc/self/exe")
	if err != nil {
		return fmt.Errorf("hold: no way back to this program, should the next fail: %w", err)
	}
	defer func() { err = errors.Join(err, back.Close()) }()
	if rc, err = back.SyscallConn(); err == nil {
		st.Back, err = keep(rc)
	}
	if err != nil {
		return fmt.Errorf("hold: keep this program to go back to: %w", err)
	}
	f, err := os.CreateTemp(h.dir, "handover-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if err := os.Remove(f.Name()); err != nil {
		return err
	}
	if err := json.NewEncoder(f).Encode(st); err != nil {
		return fmt.Errorf("hold: write the shells handed over: %w", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if rc, err = f.SyscallConn(); err != nil {
		return err
	}
	from, err := keep(rc)
	if err != nil {
		return err
	}
	// A shell waited for since would lose its exit status
	for i, sh := range shells {
		if hs := st.Shells[i]; !hs.Ended && !hs.Waited {
			if waited, _ := session.Waited(sh.sess); waited {
				return errShellEnded
			}
		}
	}
	log.Printf("updating to %s, with %d shells", exe, len(shells))
	err = execInto(exe, []string{exe, "-hold", h.dir}, append(os.Environ(), fromEnv+"="+strconv.Itoa(from)))
	return fmt.Errorf("hold: run %s: %w", exe, err)
}

// checkAdopts says when exe cannot take on this holder's shells.
func checkAdopts(exe string) error {
	ctx, cancel := context.WithTimeout(context.Background(), sendWait)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, "-hold", AdoptsFlag).Output()
	if err != nil {
		return fmt.Errorf("hold: ask %s which holders it takes on: %w", exe, err)
	}
	var v int
	if _, err := fmt.Sscanf(string(out), adoptsSaid+" %d", &v); err != nil || v < handoverVersion {
		return fmt.Errorf("hold: %s cannot take on this holder's shells", exe)
	}
	return nil
}

// adopt is the holder in dir that this program takes on from the one before it, which handed it the shells in the
// file whose descriptor from names. One that cannot runs the program before it again, which takes them back; failed
// says why, when this is that program.
func adopt(dir, from, failed string) (*holder, error) {
	fd, err := strconv.Atoi(from)
	if err != nil {
		return nil, fmt.Errorf("hold: %s=%q: %w", fromEnv, from, err)
	}
	f := os.NewFile(uintptr(fd), "handover")
	st := handover{Back: -1}
	if err = json.NewDecoder(f).Decode(&st); err != nil {
		err = fmt.Errorf("hold: read the shells handed over: %w", err)
	} else if st.Version < 1 || st.Version > handoverVersion {
		err = fmt.Errorf("hold: shells handed over at version %d, and this holder takes 1 to %d", st.Version, handoverVersion)
	}
	var ln net.Listener
	if err == nil {
		lf := os.NewFile(uintptr(st.Listener), SocketIn(dir))
		if ln, err = fileListener(lf); err != nil {
			err = fmt.Errorf("hold: take the socket on: %w", err)
		} else if cerr := lf.Close(); cerr != nil {
			return nil, cerr
		}
	}
	if err != nil {
		if failed != "" || st.Back <= 2 {
			return nil, errors.Join(err, f.Close())
		}
		log.Printf("going back to the program before, which keeps the shells: %v", err)
		return nil, goBack(dir, f, st.Back, err)
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	if st.Back > 2 {
		if err := syscall.Close(st.Back); err != nil {
			return nil, err
		}
	}
	syscall.CloseOnExec(st.Lock)
	lock := os.NewFile(uintptr(st.Lock), filepath.Join(dir, "lock"))
	h := newHolder(dir, ln, lock)
	var dropped []string
	for _, hs := range st.Shells {
		sh, err := h.adoptShell(hs)
		if err != nil {
			log.Printf("could not take %s on: %v", hs.ID, err)
			dropped = append(dropped, hs.ID+": "+err.Error())
			continue
		}
		h.shells[sh.id] = sh
		h.order = append(h.order, sh.id)
		go sh.pump()
	}
	switch {
	case failed != "":
		h.note = "went back to the program it ran: " + failed
	case len(dropped) > 0:
		h.note = "could not take on " + strings.Join(dropped, "; ")
	}
	log.Printf("updated to this program, with %d of %d shells", len(h.order), len(st.Shells))
	return h, nil
}

// goBack runs the program the holder ran before, from its descriptor back, to take the shells in f back, with why
// this one could not.
func goBack(dir string, f *os.File, back int, why error) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return errors.Join(why, err)
	}
	rc, err := f.SyscallConn()
	if err != nil {
		return errors.Join(why, err)
	}
	from := -1
	if err := rc.Control(func(u uintptr) { from = int(u) }); err != nil {
		return errors.Join(why, err)
	}
	exe := "/proc/self/fd/" + strconv.Itoa(back)
	env := append(os.Environ(), fromEnv+"="+strconv.Itoa(from), failedEnv+"="+why.Error())
	return errors.Join(why, execInto(exe, []string{exe, "-hold", dir}, env))
}

// adoptShell is the shell hs, handed over. One that cannot be is hung up and waited for.
func (h *holder) adoptShell(hs handed) (sh *held, err error) {
	if hs.Ended {
		defer func() {
			if r := recover(); r != nil {
				sh, err = nil, fmt.Errorf("drawing its screen: %v", r)
			}
		}()
		sh = h.handedShell(hs)
		sh.sess = endedSession{exit: hs.Exit}
		return sh, nil
	}
	if hs.Master < 0 {
		return nil, errors.New("no terminal handed over")
	}
	syscall.CloseOnExec(hs.Master)
	// Non-blocking, for the pump to be stopped at the next update
	nerr := syscall.SetNonblock(hs.Master, true)
	master := os.NewFile(uintptr(hs.Master), "ptmx")
	var sess session.Session
	if hs.Waited {
		sess = session.AdoptWaited(master, hs.PID, hs.WaitedExit.error())
	} else {
		sess = session.Adopt(master, hs.PID)
	}
	defer func() {
		// One shell's screen that cannot be drawn costs that shell, not every one
		if r := recover(); r != nil {
			sh, err = nil, fmt.Errorf("drawing its screen: %v", r)
		}
		if err != nil {
			go func() { _ = sess.Close() }()
		}
	}()
	if !goodSize(hs.Cols, hs.Rows) {
		nerr = errors.Join(nerr, fmt.Errorf("a size of %d by %d", hs.Cols, hs.Rows))
	}
	if nerr != nil {
		return nil, nerr
	}
	sh = h.handedShell(hs)
	sh.master, sh.sess = master, sess
	return sh, nil
}

// handedShell is the held shell hs, its terminal drawn, with no session yet.
func (h *holder) handedShell(hs handed) *held {
	sh := &held{
		holder: h, id: hs.ID, command: hs.Command, dir: hs.Dir, started: hs.Started, cols: hs.Cols, rows: hs.Rows,
		palette: hs.Palette, scrollback: hs.Scrollback, pid: hs.PID, pumped: make(chan struct{}),
		term: vt.New(max(hs.Cols, 1), max(hs.Rows, 1), hs.Palette, hs.Scrollback, vt.Callbacks{}),
	}
	_, _ = sh.term.Write([]byte(hs.Screen))
	if hs.Title != "" && sh.term.Title() != hs.Title {
		_, _ = sh.term.Write([]byte("\x1b]2;" + hs.Title + "\x07"))
	}
	return sh
}

// endedSession is a shell that ended before it was handed over.
type endedSession struct{ exit Exit }

func (endedSession) Read([]byte) (int, error)  { return 0, io.EOF }
func (endedSession) Write([]byte) (int, error) { return 0, errors.New("the shell has ended") }
func (endedSession) Resize(int, int) error     { return nil }
func (endedSession) Close() error              { return nil }
func (s endedSession) Wait() error             { return s.exit.error() }
