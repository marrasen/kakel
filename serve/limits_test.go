package serve

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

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
