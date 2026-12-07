package serve

import (
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/session"
	"golang.org/x/crypto/ssh"
)

// heardErrors keeps what a server says went wrong.
type heardErrors struct {
	mu   sync.Mutex
	said []string
}

func (h *heardErrors) on(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.said = append(h.said, err.Error())
}

func (h *heardErrors) has(part string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, s := range h.said {
		if strings.Contains(s, part) {
			return true
		}
	}
	return false
}

// A guest by a link that makes requests without end, or opens channels
// without end, is hung up on, and why is logged. Nobody is asked, and
// the host's panes hear nothing of it.
func TestAGuestDoingTooMuchIsHungUpOn(t *testing.T) {
	for _, what := range []string{"requests", "channels"} {
		t.Run(what, func(t *testing.T) {
			var heard heardErrors
			r := serveShares(t, []Share{{ID: "s1"}}, Config{OnError: heard.on})
			w, _ := r.link(t, "s1")
			reaches(t, w, "p1")
			done := make(chan error, 1)
			go func() { done <- w.Wait() }()
			for i := 0; i < 1000; i++ {
				var err error
				if what == "requests" {
					_, _, err = w.client.SendRequest("nothing@kakel", true, nil)
				} else {
					var no *ssh.OpenChannelError
					if _, _, err = w.client.OpenChannel("nothing@kakel", nil); errors.As(err, &no) {
						err = nil
					}
				}
				if err != nil {
					break
				}
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("a guest making %s without end was not hung up on", what)
			}
			waitFor(t, "why to be logged", func() bool { return heard.has("without end") })
		})
	}
}

// A guest's limits are its seat's: one that came back to its seat finds
// them as it left them, not all of them again.
func TestAGuestComingBackKeepsItsLimits(t *testing.T) {
	var heard heardErrors
	r := serveShares(t, []Share{{ID: "s1"}}, Config{OnError: heard.on})
	w, secret := r.link(t, "s1")
	reaches(t, w, "p1")
	opens := func(w *Window, n int) (int, error) {
		for i := range n {
			var no *ssh.OpenChannelError
			if _, _, err := w.client.OpenChannel("nothing@kakel", nil); !errors.As(err, &no) {
				return i, err
			}
		}
		return n, nil
	}
	// Most of what it may open, well inside the limit.
	if n, err := opens(w, guestOpensBurst-10); err != nil {
		t.Fatalf("hung up on after %d opens: %v", n, err)
	}
	mine, _ := aKey(t, "tab")
	if err := w.Keep(mine); err != nil {
		t.Fatalf("keep: %v", err)
	}
	_ = w.Close()
	waitFor(t, "the first to go", func() bool { return len(r.srv.Clients()) == 0 })
	back, err := r.dial(t, r.srv.Addr(), BackUser, secret.HostKeyCallback(), mine)
	if err != nil {
		t.Fatalf("come back: %v", err)
	}
	// What is left, and the little that came back meanwhile, runs out
	// well before 40 more.
	if n, err := opens(back, 40); err == nil {
		t.Fatalf("came back, it opened %d more, as if its limit had started over", n)
	}
	waitFor(t, "why to be logged", func() bool { return heard.has("without end") })
}

// A person of a share, whose key is known, is held to no such limit.
func TestAPersonIsNotLimited(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1"}}, Config{})
	owner, err := r.dial(t, r.srv.Addr(), WindowUser, nil, r.owner)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2*guestRequestsBurst; i++ {
		if _, _, err := owner.client.SendRequest("nothing@kakel", true, nil); err != nil {
			t.Fatalf("remote access was hung up on after %d requests: %v", i, err)
		}
	}
}

// A guest setting a pane's size without end, through a session it is in,
// sizes the pane at the pace a screens fit is taken, not each time.
func TestAGuestResizingWithoutEndIsPaced(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1"}}, Config{})
	var mu sync.Mutex
	var attached []*echoSession
	r.srv.cfg.Attach = func(want Attached, cols, rows int) (session.Session, error) {
		s := newEchoSession(cols, rows)
		mu.Lock()
		attached = append(attached, s)
		mu.Unlock()
		return s, nil
	}
	w, _ := r.link(t, "s1")
	reaches(t, w, "p1")
	sess, err := w.Attach(Open{ID: "p1"}, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	for i := range 400 {
		if err := sess.Resize(1+i%2, 1); err != nil {
			break
		}
	}
	time.Sleep(500 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	n := 0
	for _, s := range attached {
		s.mu.Lock()
		n += len(s.sizes) - 1
		s.mu.Unlock()
	}
	if n > fitBurst+1 {
		t.Fatalf("the pane was sized %d times in half a second, want at most %d", n, fitBurst+1)
	}
}

// What a guest types into a session it is in is read at the pace its
// limits keep, as in screens: past the burst, slower, and not hung up
// on.
func TestAGuestTypingWithoutEndIsSlowed(t *testing.T) {
	r := serveShares(t, []Share{{ID: "s1"}}, Config{})
	w, _ := r.link(t, "s1")
	reaches(t, w, "p1")
	sess, err := w.Attach(Open{ID: "p1"}, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	go func() { _, _ = io.Copy(io.Discard, sess) }()
	chunk := make([]byte, 64<<10)
	start := time.Now()
	// The burst, SSH's window of about 2 MB the client may run ahead by,
	// and a second past both.
	for sent := 0; sent < guestBytesBurst+3*guestBytesRate; sent += len(chunk) {
		if _, err := sess.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if took := time.Since(start); took < 700*time.Millisecond {
		t.Fatalf("a second's typing past the burst was read in %v", took)
	}
}
