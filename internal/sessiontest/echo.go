package sessiontest

import (
	"bytes"
	"io"
	"sync"
)

// Echo is a session whose program prints what it was given first, then
// echoes what it is typed, as a shell's line does: Enter starts a new line
// with prompt. It keeps every size it is given, and runs until it is
// closed.
type Echo struct {
	prompt string
	mu     sync.Mutex
	// out is what is yet to be read, and wake has word as there is more.
	out   []byte
	wake  chan struct{}
	done  chan struct{}
	once  sync.Once
	sent  []byte
	sizes [][2]int
	// holder is who took it over last, and pumping says what it prints
	// is passed on to them.
	holder  *Held
	pumping bool
	// shown is the last of what it printed, for the next to take it over.
	shown []byte
}

// shownMost is how much of what an Echo printed is kept for the next to
// take it over: more than a test's screen holds.
const shownMost = 64 << 10

// NewEcho is an Echo that prints first, and then prompt.
func NewEcho(first, prompt string) *Echo {
	return &Echo{prompt: prompt, out: []byte(first + prompt), wake: make(chan struct{}, 1), done: make(chan struct{})}
}

func (s *Echo) Read(p []byte) (int, error) {
	for {
		s.mu.Lock()
		if len(s.out) > 0 {
			n := copy(p, s.out)
			s.out = s.out[n:]
			s.mu.Unlock()
			return n, nil
		}
		s.mu.Unlock()
		select {
		case <-s.wake:
		case <-s.done:
			return 0, io.EOF
		}
	}
}

func (s *Echo) Write(p []byte) (int, error) {
	s.mu.Lock()
	s.sent = append(s.sent, p...)
	s.out = append(s.out, bytes.ReplaceAll(p, []byte("\r"), []byte("\r\n"+s.prompt))...)
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return len(p), nil
}

func (s *Echo) Resize(cols, rows int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sizes = append(s.sizes, [2]int{cols, rows})
	return nil
}

func (s *Echo) Close() error {
	s.once.Do(func() { close(s.done) })
	return nil
}

func (s *Echo) Wait() error { <-s.done; return nil }

// Sent is everything it was typed.
func (s *Echo) Sent() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.sent)
}

// Size is the last size it was given, zero for none.
func (s *Echo) Size() (cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.sizes) == 0 {
		return 0, 0
	}
	last := s.sizes[len(s.sizes)-1]
	return last[0], last[1]
}

// Done is closed as the session is.
func (s *Echo) Done() <-chan struct{} { return s.done }

// Hold is e taken over from elsewhere, as a pane of kakel's is: the one
// who takes it is given what it printed before, as kakel gives the
// screen as it stands, then what it prints goes to the one who took it
// last, and closing it lets go of it, with the program running on.
func Hold(e *Echo) *Held {
	h := &Held{prog: e, out: make(chan []byte, 64), done: make(chan struct{})}
	e.mu.Lock()
	if len(e.shown) > 0 {
		h.out <- append([]byte(nil), e.shown...)
	}
	e.holder = h
	pumping := e.pumping
	e.pumping = true
	e.mu.Unlock()
	if !pumping {
		go e.pump()
	}
	return h
}

// pump passes what s prints to the one who holds it last.
func (s *Echo) pump() {
	buf := make([]byte, 4096)
	for {
		n, err := s.Read(buf)
		if err != nil {
			return
		}
		// Kept for the next to take it over, and passed to the one who
		// holds it now: one taking it over after this lock has it in
		// what was printed before.
		s.mu.Lock()
		s.shown = append(s.shown, buf[:n]...)
		if over := len(s.shown) - shownMost; over > 0 {
			s.shown = s.shown[over:]
		}
		to := s.holder
		s.mu.Unlock()
		if to == nil {
			continue
		}
		select {
		case to.out <- append([]byte(nil), buf[:n]...):
		case <-to.done:
		}
	}
}

// Held is an Echo as one who took it over has it.
type Held struct {
	prog *Echo
	out  chan []byte
	done chan struct{}
	once sync.Once
}

func (h *Held) Read(p []byte) (int, error) {
	select {
	case b := <-h.out:
		return copy(p, b), nil
	case <-h.done:
		return 0, io.EOF
	case <-h.prog.done:
		return 0, io.EOF
	}
}

func (h *Held) Write(p []byte) (int, error) { return h.prog.Write(p) }

func (h *Held) Resize(cols, rows int) error { return h.prog.Resize(cols, rows) }

// Close lets go of the program, which runs on.
func (h *Held) Close() error {
	h.once.Do(func() { close(h.done) })
	return nil
}

func (h *Held) Wait() error {
	select {
	case <-h.done:
	case <-h.prog.done:
	}
	return nil
}

// Print has the program print text, as if it wrote it by itself.
func (s *Echo) Print(text string) {
	s.mu.Lock()
	s.out = append(s.out, text...)
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
