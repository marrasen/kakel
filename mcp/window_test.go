package mcp

import (
	"bufio"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/agent"
)

// oneWindow is a kakel window with a single pane handed over, for
// testing the whole way from an agent's JSON down to the window.
type oneWindow struct {
	mu     sync.Mutex
	code   string
	screen string
	typed  string
	taken  bool

	// lines is what the last Look was asked for, and pressed is every
	// key name a Send has carried.
	lines   int
	pressed []string

	// cmd is what this window says about the command line, which every
	// Look carries.
	cmd agent.Look

	// output is what this window says the last command printed.
	output string

	// askedFor is what the last Secret asked for, and typesSecret says
	// the user typed it.
	askedFor    string
	typesSecret bool
}

func (w *oneWindow) Use(code string) (agent.Share, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.taken || code != w.code {
		return agent.Share{}, errors.New("that code does not name a share this window is offering")
	}
	return agent.Share{ID: 1, Panes: w.inShare()}, nil
}

func (w *oneWindow) Shared(share uint64) ([]agent.Pane, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.taken || share != 1 {
		return nil, errors.New("that share is over")
	}
	return w.inShare(), nil
}

// inShare is the panes this window is sharing. The lock is already held.
func (w *oneWindow) inShare() []agent.Pane {
	return []agent.Pane{{ID: "1.1", Label: "bash on this machine", Cols: 80, Rows: 24}}
}

func (w *oneWindow) Look(id string, lines int) (agent.Look, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.taken || id != "1.1" {
		return agent.Look{}, errors.New("that is not a pane you have been handed")
	}
	w.lines = lines
	look := w.cmd
	look.Screen = w.screen
	return look, nil
}

func (w *oneWindow) Output(id string, most int) (agent.Look, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.taken || id != "1.1" {
		return agent.Look{}, errors.New("that is not a pane you have been handed")
	}
	look := w.cmd
	look.Screen = w.output
	look.Note = "this is what the last command printed"
	return look, nil
}

func (w *oneWindow) Secret(id, what string, wait time.Duration) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.askedFor = what
	return w.typesSecret, nil
}

func (w *oneWindow) Restart(id string) (agent.Pane, error) {
	return agent.Pane{ID: "1.1", Label: "bash on this machine", Cols: 80, Rows: 24}, nil
}

func (w *oneWindow) Open(id string) (agent.Pane, error) {
	return agent.Pane{ID: "1.2", Label: "bash on this machine", Cols: 80, Rows: 24}, nil
}

func (w *oneWindow) Send(id, text string, keys []string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.taken || id != "1.1" {
		return errors.New("that is not a pane you have been handed")
	}
	w.typed += text
	w.pressed = append(w.pressed, keys...)
	return nil
}

func (w *oneWindow) takeBack() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.taken = true
}

func (w *oneWindow) sentText() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.typed
}

// An agent's JSON reaches a real window and comes back.
//
// Everything in between is here: the protocol, the connection the code
// names, and the window deciding what may be asked.
func TestAnAgentReachesARealWindow(t *testing.T) {
	win := &oneWindow{screen: "root@margit:~# "}
	s, err := agent.Listen(agent.Config{Window: win, OnError: func(error) {}})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = s.Close() }()

	code, err := agent.NewPortCode(s.Port())
	if err != nil {
		t.Fatalf("code: %v", err)
	}
	win.code = code

	panes := NewWindow()
	defer func() { _ = panes.Close() }()

	// What the window calls the pane, which is what the agent is given
	// and has to hand back.
	shared, err := panes.Use(code)
	if err != nil {
		t.Fatalf("use: %v", err)
	}
	if len(shared) == 0 {
		t.Fatal("the share has no panes in it")
	}
	pane := shared[0]

	answers := talk(t, panes,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":`+
			`{"name":"use_session_code","arguments":{"code":"`+code+`"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":`+
			`{"name":"read_pane","arguments":{"pane":"`+pane.ID+`"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":`+
			`{"name":"send_keys","arguments":{"pane":"`+pane.ID+`","text":"uptime\r"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":`+
			`{"name":"list_panes","arguments":{}}}`)

	said := byID(t, answers)
	told, failed := textOf(t, said[2])
	if failed || !strings.Contains(told, "bash on this machine") {
		t.Errorf("it was not told what it has: %q", told)
	}
	screen, failed := textOf(t, said[3])
	if failed || !strings.Contains(screen, "root@margit") {
		t.Errorf("the screen never reached the agent: %q", screen)
	}
	if got := win.sentText(); got != "uptime\r" {
		t.Errorf("the window was sent %q", got)
	}
	// And the listing says what it holds, which is the one pane and its
	// size -- checked here rather than left to something an earlier
	// answer happened to mention too.
	listed, failed := textOf(t, said[5])
	if failed {
		t.Fatalf("listing failed: %q", listed)
	}
	if !strings.Contains(listed, pane.ID) || !strings.Contains(listed, "80x24") {
		t.Errorf("it listed %q", listed)
	}
}

// When the agent's program goes, kakel -mcp hangs up on the window and
// ends at once, even with a wait still running.
//
// The wait's answer comes over the connection, so it was waited for
// until it ran out, and a client that killed kakel -mcp first had its
// connection torn down as a reset the window took for a failure.
func TestTheAgentGoingHangsUpDuringAWait(t *testing.T) {
	win := &oneWindow{screen: "root@margit:~# "}
	s, err := agent.Listen(agent.Config{Window: win, OnError: func(error) {}})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = s.Close() }()
	code, err := agent.NewPortCode(s.Port())
	if err != nil {
		t.Fatalf("code: %v", err)
	}
	win.code = code

	in, toRun := io.Pipe()
	fromRun, out := io.Pipe()
	ran := make(chan error, 1)
	go func() { ran <- Run(t.Context(), in, out) }()
	answers := bufio.NewScanner(fromRun)
	ask := func(message string) {
		t.Helper()
		if _, err := io.WriteString(toRun, message+"\n"); err != nil {
			t.Fatalf("write: %v", err)
		}
	}

	ask(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	ask(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":` +
		`{"name":"use_session_code","arguments":{"code":"` + code + `"}}}`)
	for range 2 {
		if !answers.Scan() {
			t.Fatalf("no answer: %v", answers.Err())
		}
	}
	// Answers still being written after this are read and thrown away,
	// so Run is never stuck on a write nobody reads.
	go func() {
		for answers.Scan() {
		}
	}()
	ask(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":` +
		`{"name":"wait_for","arguments":{"pane":"` + strconv.Itoa(s.Port()) + `/1.1",` +
		`"contains":"never there","timeout_ms":45000}}}`)
	time.Sleep(200 * time.Millisecond)
	if err := toRun.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// The wait has 45 seconds to run.
	select {
	case err := <-ran:
		if err != nil {
			t.Errorf("Run = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run waited for the wait rather than hanging up")
	}
}

// And when the user takes the pane back, the agent is told plainly
// rather than reading a screen that has stopped being true.
func TestTakingThePaneBackReachesTheAgent(t *testing.T) {
	win := &oneWindow{screen: "root@margit:~# "}
	s, err := agent.Listen(agent.Config{Window: win, OnError: func(error) {}})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = s.Close() }()
	code, err := agent.NewPortCode(s.Port())
	if err != nil {
		t.Fatalf("code: %v", err)
	}
	win.code = code

	panes := NewWindow()
	defer func() { _ = panes.Close() }()
	shared, err := panes.Use(code)
	if err != nil {
		t.Fatalf("use: %v", err)
	}
	if len(shared) == 0 {
		t.Fatal("the share has no panes in it")
	}
	pane := shared[0]

	win.takeBack()

	if _, err := panes.Read(pane.ID, 0); err == nil {
		t.Error("it read a pane the user had taken back")
	}
	if err := panes.Send(pane.ID, "x", nil); err == nil {
		t.Error("it typed into a pane the user had taken back")
	}
	if got := win.sentText(); got != "" {
		t.Errorf("the window was sent %q", got)
	}
}

// Letting go of a window twice is not a failure, and letting go of one
// that was never reached is not either.
func TestLettingGoOfTheWindowIsSafeToRepeat(t *testing.T) {
	panes := NewWindow()
	if err := panes.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := panes.Close(); err != nil {
		t.Errorf("closing again gave %v", err)
	}
}

// A code that is not a code is turned away before anything is dialled.
func TestSomethingThatIsNotACodeIsTurnedAway(t *testing.T) {
	panes := NewWindow()
	defer func() { _ = panes.Close() }()

	if _, err := panes.Use("hello"); err == nil {
		t.Error("it took something that is not a code")
	}
}

// A code for another window opens that window, not the one already
// reached.
//
// Two windows on one machine hand out codes of the same shape, and a
// code carries the port for exactly this reason. Offered to the wrong
// window a code names nothing, and the user would be told their code
// was refused by the window that never had it.
func TestACodeForAnotherWindowReachesThatWindow(t *testing.T) {
	first := &oneWindow{screen: "the first window"}
	one, err := agent.Listen(agent.Config{Window: first, OnError: func(error) {}})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = one.Close() }()
	first.code, err = agent.NewPortCode(one.Port())
	if err != nil {
		t.Fatalf("code: %v", err)
	}

	second := &oneWindow{screen: "the second window"}
	two, err := agent.Listen(agent.Config{Window: second, OnError: func(error) {}})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = two.Close() }()
	second.code, err = agent.NewPortCode(two.Port())
	if err != nil {
		t.Fatalf("code: %v", err)
	}

	panes := NewWindow()
	defer func() { _ = panes.Close() }()

	sharedOne, err := panes.Use(first.code)
	if err != nil {
		t.Fatalf("the first window: %v", err)
	}
	sharedTwo, err := panes.Use(second.code)
	if err != nil {
		t.Fatalf("the second window: %v", err)
	}
	if len(sharedOne) == 0 || len(sharedTwo) == 0 {
		t.Fatalf("the windows shared %d and %d panes", len(sharedOne), len(sharedTwo))
	}
	onOne, onTwo := sharedOne[0], sharedTwo[0]
	// The share id is each window's own count, so the port in front of it
	// is what keeps two windows' panes apart.
	if onOne.ID == onTwo.ID {
		t.Fatalf("both panes are called %q", onOne.ID)
	}

	// Each reads its own window, and the first is not lost by the
	// second arriving.
	for _, c := range []struct {
		pane Pane
		want string
	}{{onOne, "the first window"}, {onTwo, "the second window"}} {
		screen, err := panes.Read(c.pane.ID, 0)
		if err != nil {
			t.Fatalf("read %s: %v", c.pane.ID, err)
		}
		if screen.Screen != c.want {
			t.Errorf("%s read %q, want %q", c.pane.ID, screen.Screen, c.want)
		}
	}

	// And both are listed.
	listed, err := panes.List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(listed) != 2 {
		t.Errorf("it holds %v", listed)
	}
}

// Being asked what you have when you have nothing is an answer, not a
// failure.
func TestListingNothingIsNotAFailure(t *testing.T) {
	panes := NewWindow()
	defer func() { _ = panes.Close() }()

	got, err := panes.List()

	if err != nil {
		t.Errorf("it gave %v", err)
	}
	if len(got) != 0 {
		t.Errorf("it holds %v", got)
	}
}

// A fresh code for a window whose connection broke is dialled again
// rather than answered with the dead one.
//
// A code arriving after the connection broke is the user handing a pane
// over again. Holding on to the corpse would mean this process had to
// be restarted before their code would work.
func TestAFreshCodeAfterTheConnectionBrokeIsDialledAgain(t *testing.T) {
	win := &oneWindow{screen: "still here"}
	s, err := agent.Listen(agent.Config{Window: win, OnError: func(error) {}})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	win.code, err = agent.NewPortCode(s.Port())
	if err != nil {
		t.Fatalf("code: %v", err)
	}

	panes := NewWindow()
	defer func() { _ = panes.Close() }()
	shared, err := panes.Use(win.code)
	if err != nil {
		t.Fatalf("use: %v", err)
	}
	if len(shared) == 0 {
		t.Fatal("the share has no panes in it")
	}
	pane := shared[0]

	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := panes.Read(pane.ID, 0); err == nil {
		t.Fatal("it read a window that had gone")
	}

	// The same code again. Nothing is listening now, so what says the
	// old connection was let go of is that this tried to dial at all.
	_, err = panes.Use(win.code)
	if err == nil {
		t.Fatal("it opened a pane on a window that has gone")
	}
	if !strings.Contains(err.Error(), "is listening on port") {
		t.Errorf("it answered with the old connection rather than dialling: %v", err)
	}
}

// What the shell said about the command line reaches the agent through
// every layer.
//
// The window says it, the wire carries it, and the tool answer words it.
// Nothing between the window and the agent's text is tested anywhere
// else: the fakes on either side of it agree with each other by
// construction.
func TestWhatTheShellSaidReachesTheAgent(t *testing.T) {
	win := &oneWindow{screen: "marcus@margit:~$ "}
	win.cmd = agent.Look{
		Marks: true, Done: 3, Status: 1, HasStatus: true, Yours: true,
	}
	s, err := agent.Listen(agent.Config{Window: win, OnError: func(error) {}})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = s.Close() }()

	code, err := agent.NewPortCode(s.Port())
	if err != nil {
		t.Fatalf("code: %v", err)
	}
	win.code = code

	panes := NewWindow()
	defer func() { _ = panes.Close() }()
	shared, err := panes.Use(code)
	if err != nil {
		t.Fatalf("use: %v", err)
	}
	if len(shared) == 0 {
		t.Fatal("the share has no panes in it")
	}
	pane := shared[0]

	win.output = "altscreen.png\nshell.png"
	answers := talk(t, panes,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":`+
			`{"name":"use_session_code","arguments":{"code":"`+code+`"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":`+
			`{"name":"read_pane","arguments":{"pane":"`+pane.ID+`"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":`+
			`{"name":"wait_for","arguments":{"pane":"`+pane.ID+`","quiet_ms":30,`+
			`"timeout_ms":5000}}}`)

	said := byID(t, answers)
	screen, failed := textOf(t, said[2])
	if failed {
		t.Fatalf("reading failed: %q", screen)
	}
	if !strings.Contains(screen, "exit 1") || strings.Contains(screen, "not yours") {
		t.Errorf("the read does not say the agent's command exited 1:\n%s", screen)
	}

	// And the wait says why it ended, which is the window's word for it
	// carried the whole way.
	waited, failed := textOf(t, said[3])
	if failed {
		t.Fatalf("waiting failed: %q", waited)
	}
	if !strings.Contains(waited, "exit 1") {
		t.Errorf("the wait does not say how the command ended:\n%s", waited)
	}

	// And the wait carries the last command's output through the same layers, with what the window said about it.
	printed := waited
	if !strings.Contains(printed, "shell.png") {
		t.Errorf("the output never reached the agent:\n%s", printed)
	}
	if !strings.Contains(printed, "this is what the last command printed") {
		t.Errorf("the answer drops what the window said about it:\n%s", printed)
	}
	if strings.Contains(printed, "marcus@margit") {
		t.Errorf("the answer carries the screen rather than the output:\n%s", printed)
	}
}

// A window that has gone does not take another window's panes with it.
//
// list_panes is how an agent finds out what it has. One dead connection
// used to fail the whole answer, for ever: the agent was handed an error
// where a list of the panes it could still reach belonged.
func TestOneWindowGoingLeavesTheOthersPanesListed(t *testing.T) {
	first := &oneWindow{screen: "the first window"}
	one, err := agent.Listen(agent.Config{Window: first, OnError: func(error) {}})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = one.Close() }()
	first.code, err = agent.NewPortCode(one.Port())
	if err != nil {
		t.Fatalf("code: %v", err)
	}

	second := &oneWindow{screen: "the second window"}
	two, err := agent.Listen(agent.Config{Window: second, OnError: func(error) {}})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = two.Close() }()
	second.code, err = agent.NewPortCode(two.Port())
	if err != nil {
		t.Fatalf("code: %v", err)
	}

	panes := NewWindow()
	defer func() { _ = panes.Close() }()
	if _, err := panes.Use(first.code); err != nil {
		t.Fatalf("the first window: %v", err)
	}
	shared, err := panes.Use(second.code)
	if err != nil {
		t.Fatalf("the second window: %v", err)
	}
	if len(shared) == 0 {
		t.Fatal("the second window shared nothing")
	}

	// The first window closes. The agent is still holding a code for it.
	if err := one.Close(); err != nil {
		t.Fatalf("closing the first window: %v", err)
	}
	// The second window is untouched, and this end has not noticed the
	// first one go yet: it finds that out inside the list itself.
	if _, err := panes.Read(shared[0].ID, 0); err != nil {
		t.Fatalf("the second window is still there: %v", err)
	}

	for i := range 3 {
		listed, err := panes.List()
		if err != nil {
			t.Fatalf("list %d: %v", i, err)
		}
		if len(listed) != 1 || listed[0].ID != shared[0].ID {
			t.Fatalf("list %d holds %v, want the pane in the window still there", i, listed)
		}
	}
}

// A window reached again on the same port is not thrown away by the
// list that found the old connection dead.
//
// A fresh code for a window whose connection broke dials again and takes
// the port back, on a goroutine of its own. list_panes runs on another,
// and it used to delete by port alone: the agent was handed panes and
// then could not reach them.
func TestForgettingAWindowLeavesTheOneThatTookItsPlace(t *testing.T) {
	one := &oneWindow{screen: "the window"}
	served, err := agent.Listen(agent.Config{Window: one, OnError: func(error) {}})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = served.Close() }()
	one.code, err = agent.NewPortCode(served.Port())
	if err != nil {
		t.Fatalf("code: %v", err)
	}

	panes := NewWindow()
	defer func() { _ = panes.Close() }()
	shared, err := panes.Use(one.code)
	if err != nil {
		t.Fatalf("use: %v", err)
	}
	if len(shared) == 0 {
		t.Fatal("the window shared nothing")
	}

	// A connection that is not the one reached, being forgotten.
	panes.forget(served.Port(), nil)

	listed, err := panes.List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != shared[0].ID {
		t.Fatalf("the list holds %v, wanted the pane still there", listed)
	}
	if _, err := panes.Read(shared[0].ID, 0); err != nil {
		t.Errorf("reading the pane it still has: %v", err)
	}
}
