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
}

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
