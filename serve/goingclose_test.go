package serve

import (
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// slowChannel is a client that reads, but slowly: each line takes a
// while to be written, and is kept once it lands.
type slowChannel struct {
	ssh.Channel
	took time.Duration
	mu   *sync.Mutex
	said *[]string
}

func (c slowChannel) Write(p []byte) (int, error) {
	time.Sleep(c.took)
	var snap Snapshot
	if err := json.Unmarshal(p, &snap); err == nil && snap.Going != "" {
		c.mu.Lock()
		*c.said = append(*c.said, snap.Going)
		c.mu.Unlock()
	}
	return len(p), nil
}

func (c slowChannel) CloseWrite() error { return nil }

// Read lets go at once: the line has landed.
func (c slowChannel) Read([]byte) (int, error) { return 0, io.EOF }

// A server closed just after a share's guests were sent away tells each
// of them its own reason, not "stopped", and only once; it tells the
// guests still in "stopped". Every line has landed by the time Close
// returns, before the connections are closed under them.
func TestCloseRightAfterSendingGuestsAwayKeepsTheirReason(t *testing.T) {
	const ended = awayAtOnce + 4
	var mu sync.Mutex
	said := make([][]string, ended+1)
	s := &Server{seats: map[*seat]struct{}{}, shares: []Share{{ID: "s1"}}}
	for i := range ended + 1 {
		c := &Client{Name: fmt.Sprintf("guest %d", i)}
		if i < ended {
			// In by a key the share is about to lose.
			st := &seat{share: "s1", via: ViaPerson, signed: fmt.Sprintf("key %d", i), client: c}
			c.seat = st
			s.seats[st] = struct{}{}
		}
		s.clients = append(s.clients, c)
		s.watching = append(s.watching, newWatcher(c, slowChannel{took: 40 * time.Millisecond, mu: &mu, said: &said[i]}))
	}
	// The last guest came in some other way, and stays until the close.
	s.SetShares([]Share{{ID: "s1"}})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	for i := range ended {
		if len(said[i]) != 1 || said[i][0] != GoingKicked {
			t.Errorf("guest %d sent away was told %q by the time Close returned, want only %q", i, said[i], GoingKicked)
		}
	}
	if got := said[ended]; len(got) != 1 || got[0] != GoingStopped {
		t.Errorf("the guest still in was told %q, want only %q", got, GoingStopped)
	}
}

// A server closed while SetAllowed is still telling the clients it took
// a key from why they go tells each of them that, not "stopped", and
// only once.
func TestCloseWhileKeysAreTakenKeepsTheirReason(t *testing.T) {
	const n = 4
	var mu sync.Mutex
	said := make([][]string, n)
	s := &Server{seats: map[*seat]struct{}{}}
	for i := range n {
		c := &Client{Name: fmt.Sprintf("guest %d", i), key: fmt.Sprintf("key %d", i)}
		s.clients = append(s.clients, c)
		s.watching = append(s.watching, newWatcher(c, slowChannel{took: 40 * time.Millisecond, mu: &mu, said: &said[i]}))
	}
	taken := make(chan struct{})
	go func() {
		defer close(taken)
		s.SetAllowed(&Allowed{})
	}()
	// Close while the first is still being told.
	time.Sleep(10 * time.Millisecond)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	<-taken
	mu.Lock()
	defer mu.Unlock()
	for i := range n {
		if len(said[i]) != 1 || said[i][0] != GoingKicked {
			t.Errorf("guest %d was told %q, want only %q", i, said[i], GoingKicked)
		}
	}
}
