package app

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/agenthost"
	"github.com/marrasen/kakel/screen"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/agent"
	"github.com/marrasen/kakel/input"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/settings"
)

// agentApp is the program side with one terminal pane, p1, running
// the local shell, shared with an agent, and the code for the share.
// That shell is /bin/sh on Unix and cmd.exe on Windows.
func agentApp(t *testing.T) (a *app, code string) {
	t.Helper()
	t.Setenv("SHELL", "/bin/sh")
	testhome.New(t)
	w := gunimtest.New(t, geom.Sz(400, 300), nil)
	a = newApp(w.Client(), screen.NewShells())
	a.ctx = t.Context()
	if err := a.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		a.dropAgents()
		for len(a.st.Panes) > 0 {
			a.remove(a.st.Panes[0].ID)
		}
	})
	a.handle(SharePane{Pane: a.st.Panes[0].ID})
	// Ticked, a pane is Read only: these tests type.
	a.handle(SetAgentMay{Pane: a.st.Panes[0].ID})
	if a.firstAgent().Code == "" || len(a.firstAgent().Panes) != 1 {
		t.Fatalf("shared, the share reads %+v", a.firstAgent())
	}
	return a, a.firstAgent().Code
}

// firstAgent is the first agent share, as the window shows it.
func (a *app) firstAgent() Share {
	sh, _ := a.st.AgentShare("")
	return sh
}

// allHanded are the panes of every agent share.
func (a *app) allHanded() []*handover {
	var out []*handover
	for _, sh := range a.agents.shares {
		for _, h := range sh.panes {
			out = append(out, h)
		}
	}
	return out
}

// handed is pane id in the first agent share that has it, or nil.
func (a *app) handed(id string) *handover {
	for _, h := range a.allHanded() {
		if h.pane == id {
			return h
		}
	}
	return nil
}

// dropAgents throws every agent share away, and stops listening.
func (a *app) dropAgents() {
	for _, key := range a.agentKeys() {
		_ = a.removeAgentShare(key)
	}
}

// asAgent runs f on a goroutine of its own, as an agent's calls come,
// and runs the program's side until it is done.
func asAgent(t *testing.T, a *app, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	waitFor(t, a, "the agent's calls", func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
}

// dial connects as an agent and uses the code.
func dial(t *testing.T, a *app, code string) (c *agent.Client, sh agent.Share) {
	t.Helper()
	var err error
	asAgent(t, a, func() {
		c, err = agent.Dial(code)
		if err == nil {
			sh, err = c.Use(code)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, sh
}

func TestAnAgentTypesIntoASharedPaneAndReadsItBack(t *testing.T) {
	a, code := agentApp(t)
	c, sh := dial(t, a, code)
	// cmd.exe names its pane after itself on Windows: the machine is
	// what the label adds.
	if len(sh.Panes) != 1 || !strings.HasSuffix(sh.Panes[0].Label, " on this computer") {
		t.Fatalf("the share holds %+v", sh.Panes)
	}
	id := sh.Panes[0].ID
	var err error
	line, want := saysAnswer("hi")
	asAgent(t, a, func() { err = c.Send(id, line, []string{"Enter"}) })
	if err != nil {
		t.Fatal(err)
	}
	var look agent.Look
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(look.Screen, want) && time.Now().Before(deadline) {
		asAgent(t, a, func() { look, err = c.Read(id, 0) })
		if err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(look.Screen, want) {
		t.Fatalf("the agent read %q", look.Screen)
	}
	if a.firstAgent().Panes[0].Note != "an agent is working here" {
		t.Fatalf("with an agent at work, the pane's row says %q", a.firstAgent().Panes[0].Note)
	}
}

func TestAWrongCodeIsRefused(t *testing.T) {
	a, code := agentApp(t)
	wrong := code[:len(code)-4] + "aaaa"
	var err error
	asAgent(t, a, func() {
		var c *agent.Client
		if c, err = agent.Dial(wrong); err == nil {
			_, err = c.Use(wrong)
			_ = c.Close()
		}
	})
	if err == nil {
		t.Fatal("a wrong code was taken")
	}
}

func TestAReadOnlyPaneRefusesTyping(t *testing.T) {
	a, code := agentApp(t)
	a.handle(SetAgentMay{Pane: a.st.Panes[0].ID, May: settings.AgentMay{ReadOnly: true}})
	c, sh := dial(t, a, code)
	var err error
	asAgent(t, a, func() { err = c.Send(sh.Panes[0].ID, "rm -rf /", []string{"Enter"}) })
	if err == nil || !strings.Contains(err.Error(), agent.BoxReadOnly) {
		t.Fatalf("typing into a read-only pane said %v", err)
	}
}

// Taking the last pane back takes it from the agent at once, and leaves
// the share on: only its switch turns it off.
func TestTakingTheLastPaneBackKeepsTheShareOn(t *testing.T) {
	a, code := agentApp(t)
	c, sh := dial(t, a, code)
	a.handle(UnsharePane{Pane: a.st.Panes[0].ID})
	if a.firstAgent().Code != code || a.agents.server == nil {
		t.Fatalf("with nothing shared, the share is %+v and the server %v", a.firstAgent(), a.agents.server)
	}
	var err error
	asAgent(t, a, func() { _, err = c.Read(sh.Panes[0].ID, 0) })
	if err == nil {
		t.Fatal("the agent still reads a pane taken back")
	}
}

func TestAnAgentsSecretIsAnsweredWhenTheUserTypesIt(t *testing.T) {
	a, code := agentApp(t)
	c, sh := dial(t, a, code)
	pane := a.st.Panes[0].ID
	answered := make(chan bool, 1)
	go func() {
		ok, err := c.Secret(sh.Panes[0].ID, "the sudo password", 10*time.Second)
		answered <- ok && err == nil
	}()
	waitFor(t, a, "the ask on the pane", func() bool { return a.terminal(pane).AskedForASecret() })
	// The window shows what is asked for over the pane, and the program's
	// screen has none of it.
	a.publish()
	if got := a.st.Panes[0].Asking; got != "the sudo password" {
		t.Fatalf("the pane is shown asking for %q", got)
	}
	if strings.Contains(a.terminal(pane).Text(), "sudo password") {
		t.Fatalf("the ask is written on the program's screen:\n%s", a.terminal(pane).Text())
	}
	// A return alone leaves the ask standing; something typed, then
	// return, answers it.
	_, _ = a.terminal(pane).HandleKey(input.Event{Kind: input.Text, Rune: 'x', NormalText: true})
	_, _ = a.terminal(pane).HandleKey(input.Event{Kind: input.KeyPress, Key: input.KeyEnter})
	var ok bool
	waitFor(t, a, "the answer", func() bool {
		select {
		case ok = <-answered:
			return true
		default:
			return false
		}
	})
	if !ok {
		t.Fatal("the user typed, and the agent was told they did not")
	}
	// Answered, the pane is shown asking for nothing: the ask's end comes
	// as an event, which publishes.
	waitFor(t, a, "the pane to stop asking", func() bool {
		a.publish()
		return a.st.Panes[0].Asking == ""
	})
}

func TestAnAskForASecretOutlivesTheCallThatGaveUp(t *testing.T) {
	a, code := agentApp(t)
	c, sh := dial(t, a, code)
	pane := a.st.Panes[0].ID
	first := make(chan error, 1)
	go func() {
		ok, err := c.Secret(sh.Panes[0].ID, "the sudo password", time.Millisecond)
		if err == nil && ok {
			err = errors.New("the first call says the user typed")
		}
		first <- err
	}()
	waitFor(t, a, "the first call to give up", func() bool {
		select {
		case err := <-first:
			if err != nil {
				t.Fatalf("the first call: %v", err)
			}
			return true
		default:
			return false
		}
	})
	if !a.terminal(pane).AskedForASecret() {
		t.Fatal("the ask left the pane when the call gave up")
	}

	// The user answers between the two calls, and the next call is told at once.
	_, _ = a.terminal(pane).HandleKey(input.Event{Kind: input.Text, Rune: 'x', NormalText: true})
	_, _ = a.terminal(pane).HandleKey(input.Event{Kind: input.KeyPress, Key: input.KeyEnter})
	var ok bool
	var err error
	asAgent(t, a, func() { ok, err = c.Secret(sh.Panes[0].ID, "the sudo password", 10*time.Second) })
	if err != nil || !ok {
		t.Fatalf("the user typed between the calls, and the second call said %v, %v", ok, err)
	}
	if strings.Contains(a.terminal(pane).Text(), "sudo password") {
		t.Errorf("the ask is written on the program's screen:\n%s", a.terminal(pane).Text())
	}
}

func TestAnAgentOpensAPaneBesideOneItWasGiven(t *testing.T) {
	a, code := agentApp(t)
	first := a.st.Panes[0].ID
	c, sh := dial(t, a, code)
	var err error
	asAgent(t, a, func() { _, err = c.Open(sh.Panes[0].ID) })
	if err == nil || !strings.Contains(err.Error(), agent.BoxOpenMore) {
		t.Fatalf("opening without the box said %v", err)
	}
	a.handle(SetAgentMay{Pane: first, May: settings.AgentMay{OpenMore: true}})
	var opened agent.Pane
	asAgent(t, a, func() { opened, err = c.Open(sh.Panes[0].ID) })
	if err != nil {
		t.Fatal(err)
	}
	if len(a.st.Panes) != 2 || len(a.firstAgent().Panes) != 2 || !opened.May.OpenMore {
		t.Fatalf("opened %+v; panes %+v, share %+v", opened, a.st.Panes, a.firstAgent())
	}
	if a.st.Focus != first {
		t.Fatalf("the agent's pane took the keyboard from %s to %s", first, a.st.Focus)
	}
	// Taking the first back takes back what was opened from it.
	a.handle(UnsharePane{Pane: first})
	if len(a.firstAgent().Panes) != 0 {
		t.Fatalf("taken back, the share still holds %+v", a.firstAgent().Panes)
	}
}

func TestWhatAnAgentTypedIsKept(t *testing.T) {
	a, code := agentApp(t)
	c, sh := dial(t, a, code)
	var err error
	asAgent(t, a, func() { err = c.Send(sh.Panes[0].ID, "echo one\ttwo", []string{"Enter"}) })
	if err != nil {
		t.Fatal(err)
	}
	pane := a.st.Panes[0].ID
	a.handle(ShowTyped{Pane: pane})
	if len(a.st.Panes) != 2 {
		t.Fatalf("the panes are %+v", a.st.Panes)
	}
	r := a.st.Readers[a.st.Panes[1].ID]
	if last := r.Lines[len(r.Lines)-1]; !strings.HasSuffix(last, `echo one\ttwo<Enter>`) {
		t.Fatalf("the history ends %q", last)
	}
}

// With the path to the program unknown, a copied prompt warns.
func TestAnUnknownPathWarnsInThePrompt(t *testing.T) {
	a, _ := agentApp(t)
	was := exeKnown
	exeKnown = func() (string, bool) { return "", false }
	t.Cleanup(func() { exeKnown = was })
	a.copyAgentPrompt("", agenthost.ClaudeCode, "")
	if !slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Title == "kakel path not found" }) {
		t.Fatalf("with no path, the prompt said %+v", a.st.Notices)
	}
}

// From a pane that runs one command, an agent opens a shell beside it,
// not the command again.
func TestAnAgentOpensAShellBesideACommand(t *testing.T) {
	a, _ := agentApp(t)
	line := waitCommand(30)
	if err := a.runCommand(RunCommand{Line: line}); err != nil {
		t.Fatal(err)
	}
	cmd := a.st.Panes[len(a.st.Panes)-1].ID
	a.handle(SharePane{Pane: cmd})
	a.handle(SetAgentMay{Pane: cmd, May: settings.AgentMay{OpenMore: true}})
	c, sh := dial(t, a, a.firstAgent().Code)
	i := slices.IndexFunc(sh.Panes, func(p agent.Pane) bool { return strings.HasPrefix(p.Label, line) })
	if i < 0 {
		t.Fatalf("the share holds %+v", sh.Panes)
	}
	var opened agent.Pane
	var err error
	asAgent(t, a, func() { opened, err = c.Open(sh.Panes[i].ID) })
	if err != nil {
		t.Fatal(err)
	}
	shell := a.st.Panes[len(a.st.Panes)-1]
	if _, isCommand := a.commands[shell.ID]; isCommand || shell.Command || !strings.HasPrefix(opened.Label, a.localShellName(nil)) {
		t.Fatalf("opened %+v, as pane %+v", opened, shell)
	}
}

// An ask's end, however it comes, wakes the app, so the windows and a
// shared window's guests are shown the pane no longer asks.
func TestAnAsksEndIsShown(t *testing.T) {
	a, _ := agentApp(t)
	term := a.terminal(a.st.Panes[0].ID)
	ask := term.WaitForSecret("the sudo password", time.Minute)
	a.untilAskEnds(ask)
	// Asked again, as an agent's next call does: still one wait.
	a.untilAskEnds(term.WaitForSecret("the sudo password", time.Minute))
	if n := len(a.asksWatched); n != 1 {
		t.Fatalf("%d asks are waited for", n)
	}
	a.publish()
	if got := a.st.Panes[0].Asking; got != "the sudo password" {
		t.Fatalf("the pane is shown asking for %q", got)
	}
	for len(a.events) > 0 {
		(<-a.events)()
	}
	term.EndSecret(ask)
	select {
	case f := <-a.events:
		f()
	case <-time.After(5 * time.Second):
		t.Fatal("the ask ended, and the app heard nothing of it")
	}
	a.publish()
	if got := a.st.Panes[0].Asking; got != "" {
		t.Fatalf("the ask ended, and the pane is shown asking for %q", got)
	}
	if n := len(a.asksWatched); n != 0 {
		t.Fatalf("the ask ended, and %d asks are still waited for", n)
	}
}
