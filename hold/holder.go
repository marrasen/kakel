//go:build unix

package hold

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/marrasen/kakel/session"
	"github.com/marrasen/kakel/vt"
)

// idleWait is how long a holder that keeps no shell waits for a caller before it ends.
var idleWait = 10 * time.Second

// sendWait is the longest a caller may take over its hello, its request and the screen it is sent.
const sendWait = 10 * time.Second

// Main runs the holder in dir, as kakel -hold does, until it is idle or told to stop.
func Main(dir string) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	return Serve(ctx, dir)
}

// Serve runs the holder in dir until ctx ends, which ends its shells, or it has kept no shell and had no caller for a
// while. It returns nil at once when another holder has dir.
func Serve(ctx context.Context, dir string) (err error) {
	if err := checkSocket(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Close()) }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil
		}
		return fmt.Errorf("hold: lock %s: %w", dir, err)
	}
	sock := SocketIn(dir)
	if err := os.Remove(sock); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		return errors.Join(err, ln.Close())
	}
	if err := os.WriteFile(PIDIn(dir), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		return errors.Join(err, ln.Close())
	}
	h := &holder{ln: ln, shells: map[string]*held{}, quit: make(chan struct{}), wait: idleWait}
	h.idle = time.AfterFunc(h.wait, h.stop)
	go func() {
		select {
		case <-ctx.Done():
			h.stop()
		case <-h.quit:
		}
	}()
	log.Printf("kakel's shell holder is at %s", sock)
	err = h.accept()
	h.endAll()
	// Gone, for the next kakel to start another
	if cerr := ln.Close(); !errors.Is(cerr, net.ErrClosed) {
		err = errors.Join(err, cerr)
	}
	err = errors.Join(err, removeGone(sock), removeGone(PIDIn(dir)))
	log.Printf("kakel's shell holder ended: %v", err)
	return err
}

// removeGone removes path, which may have gone already.
func removeGone(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// holder keeps shells, and serves the callers on its socket.
type holder struct {
	ln       net.Listener
	wait     time.Duration
	idle     *time.Timer
	quit     chan struct{}
	quitOnce sync.Once

	mu     sync.Mutex
	shells map[string]*held
	order  []string
	conns  int
}

// stop ends the holder: it takes no more callers.
func (h *holder) stop() {
	h.quitOnce.Do(func() {
		close(h.quit)
		_ = h.ln.Close()
	})
}

// changed starts the wait to end once nothing is held and nobody is connected, and stops it otherwise. h.mu is held.
func (h *holder) changed() {
	if h.conns == 0 && len(h.shells) == 0 {
		h.idle.Reset(h.wait)
	} else {
		h.idle.Stop()
	}
}

// accept takes callers until the holder stops, and waits out a failed Accept, as for too many open files.
func (h *holder) accept() error {
	pause := 5 * time.Millisecond
	for {
		c, err := h.ln.Accept()
		if err != nil {
			select {
			case <-h.quit:
				return nil
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			log.Printf("taking a caller: %v", err)
			select {
			case <-h.quit:
				return nil
			case <-time.After(pause):
			}
			pause = min(2*pause, time.Second)
			continue
		}
		pause = 5 * time.Millisecond
		h.mu.Lock()
		h.conns++
		h.changed()
		h.mu.Unlock()
		go func() {
			h.serve(c)
			h.mu.Lock()
			h.conns--
			h.changed()
			h.mu.Unlock()
		}()
	}
}

// endAll ends every shell.
func (h *holder) endAll() {
	h.mu.Lock()
	ids := slices.Clone(h.order)
	h.mu.Unlock()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() { h.end(id) })
	}
	wg.Wait()
}

// answer sends c the reply rep.
func answer(c net.Conn, rep reply) {
	if err := writeJSON(c, frameReply, rep); err != nil {
		log.Printf("answering a caller: %v", err)
	}
}

// serve answers one caller: its hello, then its request.
func (h *holder) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	if err := c.SetDeadline(time.Now().Add(sendWait)); err != nil {
		log.Printf("a caller: %v", err)
		return
	}
	var hi hello
	if err := readJSON(c, frameHello, &hi); err != nil {
		log.Printf("a caller said no hello: %v", err)
		return
	}
	// Every version from 1 up to this holder's own is served
	speak := min(hi.Version, Version)
	if err := writeJSON(c, frameHello, hello{Version: speak, PID: os.Getpid()}); err != nil || speak < 1 {
		return
	}
	var req request
	if err := readJSON(c, frameRequest, &req); err != nil {
		// A caller that only says hello, to see the holder is there, goes at once
		if !errors.Is(err, io.EOF) {
			log.Printf("a caller said no request: %v", err)
		}
		return
	}
	switch req.Op {
	case opList:
		answer(c, reply{Shells: h.list()})
	case opStart:
		sh, err := h.start(req)
		if err != nil {
			log.Print(err)
			answer(c, reply{Err: err.Error()})
			return
		}
		sh.attach(c, req)
	case opAttach:
		h.mu.Lock()
		sh := h.shells[req.ID]
		h.mu.Unlock()
		if sh == nil {
			answer(c, reply{Err: "hold: no shell " + req.ID})
			return
		}
		sh.attach(c, req)
	case opEnd:
		h.end(req.ID)
		answer(c, reply{})
	default:
		answer(c, reply{Err: fmt.Sprintf("hold: this holder does no %q", req.Op)})
	}
}

// list is the shells held, in the order they started.
func (h *holder) list() []Shell {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Shell, 0, len(h.order))
	for _, id := range h.order {
		out = append(out, h.shells[id].shell())
	}
	return out
}

// start starts the shell req asks for.
func (h *holder) start(req request) (*held, error) {
	st := req.Start
	if st == nil {
		return nil, errors.New("hold: start what?")
	}
	cols, rows := req.Cols, req.Rows
	if !goodSize(cols, rows) {
		cols, rows = 80, 24
	}
	sess, err := session.StartLocal(session.LocalConfig{Command: st.Command, Dir: st.Dir, Env: st.Env, Cols: cols, Rows: rows})
	if err != nil {
		return nil, fmt.Errorf("hold: %w", err)
	}
	scrollback := st.Scrollback
	if scrollback <= 0 {
		scrollback = vt.DefaultScrollback
	}
	pal := vt.DefaultPalette()
	if req.Palette != nil {
		pal = *req.Palette
	}
	var id [6]byte
	_, _ = rand.Read(id[:])
	sh := &held{
		holder: h, id: hex.EncodeToString(id[:]), command: st.Command, dir: st.Dir, started: time.Now(),
		sess: sess, term: vt.New(cols, rows, pal, scrollback, vt.Callbacks{}), cols: cols, rows: rows,
		pumped: make(chan struct{}),
	}
	h.mu.Lock()
	h.shells[sh.id] = sh
	h.order = append(h.order, sh.id)
	h.changed()
	h.mu.Unlock()
	log.Printf("started %s, %q", sh.id, st.Command)
	go sh.pump()
	return sh, nil
}

// end ends shell id, and forgets it.
func (h *holder) end(id string) {
	h.mu.Lock()
	sh := h.shells[id]
	delete(h.shells, id)
	h.order = slices.DeleteFunc(h.order, func(o string) bool { return o == id })
	h.mu.Unlock()
	if sh == nil {
		return
	}
	if err := sh.sess.Close(); err != nil {
		log.Printf("ending %s: %v", id, err)
	}
	// Let go of the caller, so a write stuck on a kakel that reads nothing ends
	sh.mu.Lock()
	to := sh.to
	sh.to = nil
	sh.mu.Unlock()
	if to != nil {
		_ = to.Close()
	}
	<-sh.pumped
	h.mu.Lock()
	h.changed()
	h.mu.Unlock()
	log.Printf("ended %s", id)
}

// held is a shell the holder keeps, with the terminal its output is kept on.
type held struct {
	holder  *holder
	id      string
	command []string
	dir     string
	started time.Time
	sess    session.Session
	// pumped is closed once the shell has ended and its output is all read.
	pumped chan struct{}
	// wmu keeps each frame to the caller attached whole.
	wmu sync.Mutex

	mu         sync.Mutex
	term       *vt.Terminal
	cols, rows int
	// to is the caller attached, and nil while kakel is away.
	to    net.Conn
	ended bool
	exit  Exit
}

// shell is what is said of the shell in a list.
func (sh *held) shell() Shell {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	return Shell{ID: sh.id, Command: sh.command, Dir: sh.dir, Title: sh.term.Title(), Started: sh.started, Ended: sh.ended}
}

// pump keeps what the shell writes on its terminal and sends it to the caller attached, until the shell ends.
func (sh *held) pump() {
	defer close(sh.pumped)
	buf := make([]byte, mostData)
	for {
		n, err := sh.sess.Read(buf)
		if n > 0 {
			sh.mu.Lock()
			_, _ = sh.term.Write(buf[:n])
			to := sh.to
			sh.mu.Unlock()
			sh.send(to, frameData, buf[:n])
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				log.Printf("reading %s: %v", sh.id, err)
			}
			break
		}
	}
	exit := exitOf(sh.sess.Wait())
	body, _ := json.Marshal(exit)
	sh.mu.Lock()
	sh.ended, sh.exit = true, exit
	to := sh.to
	sh.mu.Unlock()
	sh.send(to, frameExit, body)
	log.Printf("%s exited: %+v", sh.id, exit)
}

// send sends a frame to to, the caller that was attached as the frame was kept, waiting while it is slow as a
// terminal would, and lets it go when the write fails.
func (sh *held) send(to net.Conn, kind byte, body []byte) {
	if to == nil {
		return
	}
	sh.wmu.Lock()
	err := writeFrame(to, kind, body)
	sh.wmu.Unlock()
	if err != nil {
		sh.mu.Lock()
		if sh.to == to {
			log.Printf("%s: kakel is let go: %v", sh.id, err)
			sh.to = nil
		}
		sh.mu.Unlock()
		_ = to.Close()
	}
}

// resizeLocked sizes the shell and its terminal. sh.mu is held.
func (sh *held) resizeLocked(cols, rows int) {
	if sh.ended || !goodSize(cols, rows) || cols == sh.cols && rows == sh.rows {
		return
	}
	if err := sh.sess.Resize(cols, rows); err != nil {
		log.Printf("sizing %s: %v", sh.id, err)
		return
	}
	sh.term.Resize(cols, rows)
	sh.cols, sh.rows = cols, rows
}

// attach makes c the caller attached: it sends the screen, then the shell's output, and takes what c sends for the
// shell until c goes. A caller attached before is let go.
func (sh *held) attach(c net.Conn, req request) {
	sh.mu.Lock()
	if sh.to != nil {
		_ = sh.to.Close()
		sh.to = nil
	}
	if req.Palette != nil {
		sh.term.Screen().SetPalette(*req.Palette)
	}
	sh.resizeLocked(req.Cols, req.Rows)
	seq, _ := sh.term.ReplayAll()
	if len(seq)+4 > mostFrame {
		// Too much scrollback for one frame: the screen alone
		seq, _ = sh.term.Replay()
	}
	err := c.SetDeadline(time.Now().Add(sendWait))
	if err == nil {
		err = writeJSON(c, frameReply, reply{ID: sh.id})
	}
	if err == nil {
		err = writeFrame(c, frameScreen, append(sizeBody(sh.cols, sh.rows), seq...))
	}
	if err == nil && sh.ended {
		var body []byte
		if body, err = json.Marshal(sh.exit); err == nil {
			err = writeFrame(c, frameExit, body)
		}
	}
	if err == nil {
		err = c.SetDeadline(time.Time{})
	}
	if err == nil {
		sh.to = c
	}
	sh.mu.Unlock()
	if err != nil {
		log.Printf("attaching to %s: %v", sh.id, err)
		return
	}
	defer func() {
		sh.mu.Lock()
		if sh.to == c {
			sh.to = nil
		}
		sh.mu.Unlock()
	}()
	for {
		kind, body, err := readFrame(c)
		if err != nil {
			return
		}
		switch kind {
		case frameTyped:
			if _, err := sh.sess.Write(body); err != nil {
				if sh.typingFailed(c, err) {
					return
				}
			}
		case frameSize:
			if cols, rows, err := readSize(body); err == nil {
				sh.mu.Lock()
				sh.resizeLocked(cols, rows)
				sh.mu.Unlock()
			}
		case frameEnd:
			sh.holder.end(sh.id)
			return
		}
	}
}

// typingFailed reports whether the shell is ended after err, typing to it, with c told why. A shell that has ended
// already is left for its exit to say why.
func (sh *held) typingFailed(c net.Conn, err error) bool {
	select {
	case <-sh.pumped:
		return false
	case <-time.After(time.Second):
	}
	log.Printf("typing to %s: %v", sh.id, err)
	sh.mu.Lock()
	if sh.to == c {
		sh.to = nil
	}
	sh.mu.Unlock()
	body, merr := json.Marshal(Exit{Err: "typing to the shell: " + err.Error()})
	if merr == nil {
		sh.wmu.Lock()
		werr := writeFrame(c, frameExit, body)
		sh.wmu.Unlock()
		if werr != nil {
			log.Printf("telling kakel of %s: %v", sh.id, werr)
		}
	}
	sh.holder.end(sh.id)
	return true
}

// exitOf is how a shell ended, from what its Wait returned.
func exitOf(err error) Exit {
	if code, ok := session.Status(err); ok {
		return Exit{Code: code}
	}
	return Exit{Err: err.Error()}
}
