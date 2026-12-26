package agent

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/internal/testhome"
)

// farHome is a kakel with a share, and the kakel an agent runs on beside
// it, which passes on to it.
type farHome struct {
	win  *fakeWindow
	home *Server
	here *fakeWindow
	s    *Server
	c    *Client

	mu sync.Mutex
	// used and gone are what the home heard, as "share from".
	used, gone []string
	dials      int
	down       bool
}

// heard is one of farHome's lists, copied.
func (f *farHome) heard(l *[]string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), *l...)
}

const farCode, hereCode = "gt2-far", "gt2-here"

func newFarHome(t *testing.T) *farHome {
	t.Helper()
	testhome.New(t)
	f := &farHome{
		win:  &fakeWindow{screen: "far$ ", code: farCode},
		here: &fakeWindow{screen: "here$ ", code: hereCode},
	}
	say := func(l *[]string) func(uint64, string) {
		return func(id uint64, from string) {
			f.mu.Lock()
			defer f.mu.Unlock()
			*l = append(*l, strconv.FormatUint(id, 10)+" "+from)
		}
	}
	var err error
	f.home, err = Listen(Config{Window: f.win, OnUse: say(&f.used), OnGone: say(&f.gone),
		Far: func(string) (*Client, error) { t.Error("the home looked further"); return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.home.Close() })
	key, err := NewProofKey()
	if err != nil {
		t.Fatal(err)
	}
	f.s, err = Listen(Config{Window: f.here, Key: key, Far: func(code string) (*Client, error) {
		if CodeTag(code, "nas") != CodeTag(farCode, "nas") {
			return nil, nil
		}
		f.mu.Lock()
		f.dials++
		down := f.down
		f.mu.Unlock()
		if down {
			return nil, errors.New("desk is disconnected")
		}
		a, b := net.Pipe()
		f.home.Take(b, f.win, "nas")
		return NewClient(a)
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.s.Close() })
	dir, err := conf.Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := KeepPort(dir, f.s.Port(), key); err != nil {
		t.Fatal(err)
	}
	if f.c, err = Dial(hereCode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.c.Close() })
	return f
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
	}
}

// An agent holds a share of this kakel's and one of another's at once,
// and each pane it names is the one it was given, though both kakels
// call theirs 1.1.
func TestFarShareBesideOneHere(t *testing.T) {
	f := newFarHome(t)
	far, err := f.c.Use(farCode)
	if err != nil {
		t.Fatal(err)
	}
	here, err := f.c.Use(hereCode)
	if err != nil {
		t.Fatal(err)
	}
	if far.ID == here.ID || far.Panes[0].ID == here.Panes[0].ID {
		t.Fatalf("both shares are named %d, their panes %s and %s", far.ID, far.Panes[0].ID, here.Panes[0].ID)
	}
	if share, ok := ShareOf(far.Panes[0].ID); !ok || share != far.ID {
		t.Fatalf("pane %s is not of share %d", far.Panes[0].ID, far.ID)
	}
	for pane, want := range map[string]string{far.Panes[0].ID: "far$ ", here.Panes[0].ID: "here$ "} {
		if look, err := f.c.Read(pane, 0); err != nil || look.Screen != want {
			t.Errorf("pane %s reads %q, %v", pane, look.Screen, err)
		}
	}
	panes, err := f.c.Panes()
	if err != nil || len(panes) != 2 {
		t.Fatalf("the agent holds %+v, %v", panes, err)
	}
	if err := f.c.Send(far.Panes[0].ID, "ls", []string{"enter"}); err != nil {
		t.Fatal(err)
	}
	if f.win.sentText() != "ls" || f.here.sentText() != "" {
		t.Errorf("typed %q there and %q here", f.win.sentText(), f.here.sentText())
	}
	if got := f.heard(&f.used); len(got) != 1 || got[0] != "1 nas" {
		t.Errorf("the home heard of %v", got)
	}

	// The same code again is the same share, over the same connection.
	again, err := f.c.Use(farCode)
	if err != nil || again.ID != far.ID || f.dials != 1 {
		t.Fatalf("again it is share %d after %d dials, %v", again.ID, f.dials, err)
	}

	// The agent leaving is the home's to hear.
	_ = f.c.Close()
	until(t, "the home never heard the agent leave", func() bool { return len(f.heard(&f.gone)) == 1 })
}

// What a pane's kakel says of it names it as the agent does, and a pane
// opened or started again is named so too.
func TestFarNamesPanesAsHere(t *testing.T) {
	f := newFarHome(t)
	f.win.mayRestart, f.win.mayOpen = true, true
	far, err := f.c.Use(farCode)
	if err != nil {
		t.Fatal(err)
	}
	at := far.Panes[0].ID
	if p, err := f.c.Restart(at); err != nil || p.ID != at {
		t.Errorf("started again, it is %q, %v", p.ID, err)
	}
	p, err := f.c.Open(at)
	if err != nil {
		t.Fatal(err)
	}
	if share, _ := ShareOf(p.ID); share != far.ID || p.ID == at {
		t.Errorf("the pane opened is %q", p.ID)
	}
	f.home.HangUp(1)
	_, err = f.c.Read(at, 0)
	if err == nil || !strings.Contains(err.Error(), strconv.Quote(at)) || !strings.Contains(err.Error(), "same code again") {
		t.Errorf("put out, the agent is told %v", err)
	}
	if again, err := f.c.Use(farCode); err != nil || again.ID == far.ID {
		t.Errorf("the code lets it in again as %d (was %d), %v", again.ID, far.ID, err)
	}
}

// A code nobody knows fails as it does with one kakel, and a home out
// of reach says so.
func TestFarCodeUnknownOrDown(t *testing.T) {
	f := newFarHome(t)
	if _, err := f.c.Use("gt2-nobody"); err == nil || err.Error() != ErrNoShare.Error() {
		t.Errorf("a code nobody knows says %v", err)
	}
	f.mu.Lock()
	f.down = true
	f.mu.Unlock()
	if _, err := f.c.Use(farCode); err == nil || !strings.Contains(err.Error(), "desk is disconnected") {
		t.Errorf("a home out of reach says %v", err)
	}
	// The home asked for a code it does not know does not look further:
	// newFarHome fails the test if it does.
	a, b := net.Pipe()
	f.home.Take(b, f.win, "nas")
	c, err := NewClient(a)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := c.Use("gt2-nobody"); err == nil {
		t.Error("the home took a code it does not know")
	}
}

// A wait passed on ends as the kakel between closes.
func TestCloseEndsAFarWait(t *testing.T) {
	f := newFarHome(t)
	f.win.marking()
	far, err := f.c.Use(farCode)
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() {
		_, _, err := f.c.Wait(far.Panes[0].ID, 0, Until{Contains: "never", TimeoutMS: 60_000})
		ended <- err
	}()
	time.Sleep(50 * time.Millisecond)
	_ = f.s.Close()
	select {
	case err := <-ended:
		if err == nil {
			t.Error("the wait ended as if it had seen what it waited for")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wait went on after the kakel closed")
	}
	until(t, "the home never heard the agent leave", func() bool { return len(f.heard(&f.gone)) == 1 })
}

// An agent that leaves in the middle of a wait on another kakel's pane is
// heard to there at once, and its place here is free.
func TestLeavingEndsAFarWait(t *testing.T) {
	f := newFarHome(t)
	f.win.marking()
	far, err := f.c.Use(farCode)
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_, _, _ = f.c.Wait(far.Panes[0].ID, 0, Until{Contains: "never", TimeoutMS: 60_000})
	}()
	time.Sleep(50 * time.Millisecond)
	_ = f.c.Close()
	<-ended
	until(t, "the home never heard the agent leave", func() bool { return len(f.heard(&f.gone)) == 1 })
	until(t, "the agent's place is still taken", func() bool {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		return len(f.s.talking) == 0
	})
}

// A use is never passed on for the pane it names: only for its code.
func TestAUseIsNotPassedOnByItsPane(t *testing.T) {
	f := newFarHome(t)
	far, err := f.c.Use(farCode)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.c.say(ask{Do: "use", Pane: far.Panes[0].ID, Code: hereCode})
	if err != nil || got.Share == nil || got.Share.ID >= firstFar {
		t.Errorf("a use naming a far pane says %+v, %v", got, err)
	}
	if got, err = f.c.say(ask{Do: "panes", Pane: far.Panes[0].ID}); err != nil || len(got.Panes) != 2 {
		t.Errorf("a list naming a far pane says %+v, %v", got, err)
	}
}

// Another kakel's agents have places of their own, and HangUpFrom puts
// out one kakel's alone.
func TestTakeCountsEachKakel(t *testing.T) {
	f := newFarHome(t)
	take := func(from string) *Client {
		a, b := net.Pipe()
		if !f.home.Take(b, f.win, from) {
			return nil
		}
		c, err := NewClient(a)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		if _, err := c.Use(farCode); err != nil {
			t.Fatal(err)
		}
		return c
	}
	for i := range mostFrom {
		if take("nas") == nil {
			t.Fatalf("agent %d of nas was refused", i)
		}
	}
	if take("nas") != nil {
		t.Error("nas has more agents than it may")
	}
	other := take("mini")
	if other == nil {
		t.Fatal("nas's agents used up mini's places")
	}
	f.home.HangUpFrom(1, "nas")
	if got := len(f.heard(&f.gone)); got != mostFrom {
		t.Errorf("%d agents were put out, of %d", got, mostFrom)
	}
	if _, err := other.Panes(); err != nil {
		t.Errorf("mini's agent was put out with nas's: %v", err)
	}
}

// leavingWindow puts out the agents of "nas" between its answer to a use
// and the server holding the share, as an untick then does.
type leavingWindow struct{ *fakeWindow }

func (w leavingWindow) Shared(uint64) ([]Pane, error) { return nil, ErrShareOver }

func TestAUseOverBeforeItIsHeldIsNotHeld(t *testing.T) {
	f := newFarHome(t)
	a, b := net.Pipe()
	f.home.Take(b, leavingWindow{f.win}, "nas")
	c, err := NewClient(a)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if sh, err := c.Use(farCode); err == nil {
		t.Errorf("the use gave %+v", sh)
	}
	if used, gone := f.heard(&f.used), f.heard(&f.gone); len(used) != 1 || len(gone) != 1 {
		t.Errorf("the home heard %v come and %v leave", used, gone)
	}
	f.home.mu.Lock()
	defer f.home.mu.Unlock()
	for _, h := range f.home.talking {
		if len(h.ids) > 0 {
			t.Error("the share is held")
		}
	}
}
