package app

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/agent"
	"github.com/marrasen/kakel/settings"
)

// A pane whose chain back to a pane the user ticked is broken allows
// reading only, never typing.
func TestABrokenChainAllowsReadingOnly(t *testing.T) {
	root := &handover{pane: "a", may: settings.AgentMay{OpenMore: true}}
	sh := &share{panes: map[string]*handover{}}
	opened := &handover{pane: "b", from: root, in: sh}
	root.in = sh
	sh.panes["b"] = opened
	g := agents{shares: map[string]*share{"": sh}}
	if may := g.allowed(opened); may != (settings.AgentMay{ReadOnly: true}) {
		t.Fatalf("with the pane it came from taken back, a pane allows %+v", may)
	}
}

// A pane the agent opens from one the user takes back while it opens
// is not handed over, even while another pane keeps the share open.
func TestAPaneOpenedFromOneTakenBackIsNotHandedOver(t *testing.T) {
	a, code := agentApp(t)
	first := a.st.Panes[0].ID
	if err := a.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	second := a.st.Panes[1].ID
	a.handle(SharePane{Pane: second})
	a.handle(SetAgentMay{Pane: first, May: settings.AgentMay{ReadOnly: true, OpenMore: true}})
	c, sh := dial(t, a, code)
	var opened agent.Pane
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		opened, err = c.Open(sh.Panes[0].ID)
	}()
	tookBack := false
	waitFor(t, a, "the pane to open", func() bool {
		if !tookBack && len(a.st.Panes) == 3 {
			// Opened, and not yet handed over: the user unticks the
			// pane it was opened from.
			a.handle(UnsharePane{Pane: first})
			tookBack = true
		}
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
	if !tookBack {
		t.Fatal("the pane never opened")
	}
	if err == nil {
		t.Fatalf("opened %+v from a pane taken back", opened)
	}
	if len(a.firstAgent().Panes) != 1 || a.firstAgent().Panes[0].Pane != second {
		t.Fatalf("the share holds %+v", a.firstAgent().Panes)
	}
	for _, h := range a.allHanded() {
		if h.from != nil {
			t.Fatalf("pane %s was handed over from %s", h.pane, h.from.pane)
		}
	}
}

// A pane the agent opened goes by the pane it came from: its own boxes
// cannot be set, even when the set is forced.
func TestAnOpenedPanesBoxesCannotBeSet(t *testing.T) {
	a, code := agentApp(t)
	first := a.st.Panes[0].ID
	may := settings.AgentMay{ReadOnly: true, OpenMore: true}
	a.handle(SetAgentMay{Pane: first, May: may})
	c, sh := dial(t, a, code)
	var err error
	asAgent(t, a, func() { _, err = c.Open(sh.Panes[0].ID) })
	if err != nil {
		t.Fatal(err)
	}
	opened := a.st.Panes[1].ID
	a.handle(SetAgentMay{Pane: opened, May: settings.AgentMay{Restart: true, ReadBack: true}})
	h := a.handed(opened)
	if h == nil || h.may != (settings.AgentMay{}) || a.agents.allowed(h) != may {
		t.Fatalf("a forced set on an opened pane left it %+v", h)
	}
	if got := a.firstAgent().Panes[1]; got.May != may || got.From != first {
		t.Fatalf("the share shows the opened pane as %+v", got)
	}
}

// The agent opens at most mostOpened panes under a pane the user
// ticked, however it chains them: from panes it opened too.
func TestChainedOpensStopAtTheLimit(t *testing.T) {
	a, code := agentApp(t)
	first := a.st.Panes[0].ID
	a.handle(SetAgentMay{Pane: first, May: settings.AgentMay{OpenMore: true}})
	c, sh := dial(t, a, code)
	from := sh.Panes[0].ID
	for i := 1; i <= mostOpened+1; i++ {
		var opened agent.Pane
		var err error
		asAgent(t, a, func() { opened, err = c.Open(from) })
		if i <= mostOpened {
			if err != nil {
				t.Fatalf("open %d: %v", i, err)
			}
			from = opened.ID
			continue
		}
		if err == nil {
			t.Fatalf("open %d, chained from opened panes, went through", i)
		}
	}
	if n := len(a.st.Panes); n != mostOpened+1 {
		t.Fatalf("%d panes are open", n)
	}
}

// When the user ticks a pane the agent opened before the agent's
// handover, the user's tick wins: the pane is theirs, as they set it.
func TestTheUsersTickWinsOverTheAgentsHandover(t *testing.T) {
	a, code := agentApp(t)
	first := a.st.Panes[0].ID
	a.handle(SetAgentMay{Pane: first, May: settings.AgentMay{OpenMore: true}})
	c, sh := dial(t, a, code)
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err = c.Open(sh.Panes[0].ID)
	}()
	ticked := ""
	waitFor(t, a, "the pane to open", func() bool {
		if ticked == "" && len(a.st.Panes) == 2 {
			// Opened, and not yet handed over: the user ticks it.
			ticked = a.st.Panes[1].ID
			a.handle(SharePane{Pane: ticked})
		}
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
	if ticked == "" {
		t.Fatal("the pane never opened")
	}
	if err != nil {
		t.Fatal(err)
	}
	h := a.handed(ticked)
	if h == nil || h.from != nil || h.may != startMay || a.agents.allowed(h) != startMay {
		t.Fatalf("the pane the user ticked is %+v", h)
	}
}

// Switched to Read only, a pane's pending ask ends, as when it is
// unticked: nothing of the agent's stays on a pane it may only read.
func TestReadOnlyEndsAPendingAsk(t *testing.T) {
	a, _ := agentApp(t)
	pane := a.st.Panes[0].ID
	term := a.terminal(pane)
	term.WaitForSecret("the sudo password", time.Minute)
	a.handle(SetAgentMay{Pane: pane, May: settings.AgentMay{OpenMore: true}})
	if !term.AskedForASecret() {
		t.Fatal("a box other than Read only ended the ask")
	}
	a.handle(SetAgentMay{Pane: pane, May: settings.AgentMay{ReadOnly: true}})
	if term.AskedForASecret() {
		t.Fatal("switched to Read only, the pane still asks")
	}
}

// A pane on another kakel that lets this one only watch takes nothing
// from the agent: no restart, no pane opened beside it, no ask.
func TestAWatchedPaneTakesNothingFromTheAgent(t *testing.T) {
	a, code := agentApp(t)
	first := a.st.Panes[0].ID
	a.handle(SetAgentMay{Pane: first, May: settings.AgentMay{Restart: true, OpenMore: true}})
	c, sh := dial(t, a, code)
	a.agents.watched = func(id string) bool { return id == first }
	id := sh.Panes[0].ID
	var err error
	asAgent(t, a, func() { err = c.Send(id, "ls", []string{"Enter"}) })
	if err == nil || !strings.Contains(err.Error(), "only watch") {
		t.Fatalf("typing into a watched pane said %v", err)
	}
	asAgent(t, a, func() { _, err = c.Restart(id) })
	if err == nil || !strings.Contains(err.Error(), "only watch") {
		t.Fatalf("restarting a watched pane said %v", err)
	}
	asAgent(t, a, func() { _, err = c.Open(id) })
	if err == nil || !strings.Contains(err.Error(), "only watch") {
		t.Fatalf("opening beside a watched pane said %v", err)
	}
	asAgent(t, a, func() { _, err = c.Secret(id, "the password", 0) })
	if err == nil || !strings.Contains(err.Error(), "only watch") {
		t.Fatalf("asking on a watched pane said %v", err)
	}
	if len(a.st.Panes) != 1 || a.terminal(first).AskedForASecret() {
		t.Fatalf("the panes are %+v", a.st.Panes)
	}
}

// A pane the agent opened shows what it allows in truth: what the pane
// it was opened from allows.
func TestAnOpenedPaneShowsWhatItAllows(t *testing.T) {
	a, code := agentApp(t)
	first := a.st.Panes[0].ID
	may := settings.AgentMay{ReadOnly: true, OpenMore: true}
	a.handle(SetAgentMay{Pane: first, May: may})
	c, sh := dial(t, a, code)
	var err error
	asAgent(t, a, func() { _, err = c.Open(sh.Panes[0].ID) })
	if err != nil {
		t.Fatal(err)
	}
	if len(a.firstAgent().Panes) != 2 || a.firstAgent().Panes[1].May != may {
		t.Fatalf("the share shows %+v", a.firstAgent().Panes)
	}
}

// Opens that come at once, over several connections, still stop at
// mostOpened: an open on its way counts before its pane is there.
func TestOpensAtOnceStopAtTheLimit(t *testing.T) {
	a, code := agentApp(t)
	first := a.st.Panes[0].ID
	a.handle(SetAgentMay{Pane: first, May: settings.AgentMay{OpenMore: true}})
	var clients []*agent.Client
	var from string
	for range 3 {
		c, sh := dial(t, a, code)
		clients, from = append(clients, c), sh.Panes[0].ID
	}
	var mu sync.Mutex
	went := 0
	asAgent(t, a, func() {
		var wg sync.WaitGroup
		for i := range 3 * mostOpened {
			wg.Go(func() {
				if _, err := clients[i%len(clients)].Open(from); err == nil {
					mu.Lock()
					went++
					mu.Unlock()
				}
			})
		}
		wg.Wait()
	})
	if went != mostOpened {
		t.Fatalf("%d opens went through, not %d", went, mostOpened)
	}
	if n := len(a.st.Panes); n != mostOpened+1 {
		t.Fatalf("%d panes are open", n)
	}
}

// A pane opened from an opened pane names the pane the user ticked as
// where its boxes are set, not the pane it came from.
func TestAChainedPaneIsSetOnTheUsersPane(t *testing.T) {
	a, code := agentApp(t)
	first := a.st.Panes[0].ID
	a.handle(SetAgentMay{Pane: first, May: settings.AgentMay{OpenMore: true}})
	c, sh := dial(t, a, code)
	var err error
	asAgent(t, a, func() {
		var one agent.Pane
		if one, err = c.Open(sh.Panes[0].ID); err == nil {
			_, err = c.Open(one.ID)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	panes := a.firstAgent().Panes
	if len(panes) != 3 || panes[1].From != first {
		t.Fatalf("the share holds %+v", panes)
	}
	if panes[2].From != first {
		t.Fatalf("the pane opened from an opened pane is set on %q, not %q", panes[2].From, first)
	}
}

// An agent's ask rings the window its pane is in, once: as a bell does in
// the pane in front, and as one out of sight once another pane has the
// keyboard. Calling again for the same ask rings nothing more.
func TestAnAgentsAskRingsItsWindowOnce(t *testing.T) {
	a, code := agentApp(t)
	first := a.st.Panes[0].ID
	term := a.terminal(first)
	c, sh := dial(t, a, code)
	id := sh.Panes[0].ID
	asking := func(what string) (done chan struct{}) {
		done = make(chan struct{})
		go func() {
			defer close(done)
			_, _ = c.Secret(id, what, time.Second)
		}()
		waitFor(t, a, "the ask", func() bool { return strings.Contains(term.SecretAsked(), what) })
		return done
	}
	over := func(done chan struct{}) {
		waitFor(t, a, "the call to end", func() bool {
			select {
			case <-done:
				return true
			default:
				return false
			}
		})
	}
	pings := func() Pings { return a.cur.pings }

	called := asking("the sudo password")
	if p := pings(); p.FrontAsks != 1 || p.Asks != 0 {
		t.Fatalf("asked in the pane in front, the pings are %+v", p)
	}
	// The agent calls again while the ask stands, here on a connection
	// of its own, as one call waits on another on the same.
	c2, _ := dial(t, a, code)
	again := make(chan struct{})
	go func() {
		defer close(again)
		_, _ = c2.Secret(id, "the sudo password", time.Second)
	}()
	waitFor(t, a, "the second call", func() bool { return term.SecretWaiters() == 2 })
	term.EndSecret(nil)
	over(called)
	over(again)
	if p := pings(); p.FrontAsks != 1 || p.Asks != 0 {
		t.Fatalf("asked again for the same, the pings are %+v", p)
	}

	if err := a.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	if a.st.Focus == first {
		t.Fatal("the new pane did not take the keyboard")
	}
	called = asking("the key's passphrase")
	if p := pings(); p.FrontAsks != 1 || p.Asks != 1 {
		t.Fatalf("asked in a pane out of sight, the pings are %+v", p)
	}
	term.EndSecret(nil)
	over(called)
}

// An ask nobody has looked at rings again, askRingsMost times at most;
// it stops once the window has been looked at, and once the ask ends.
func TestAnAgentsAskRingsAgainUntilSeen(t *testing.T) {
	a, _ := agentApp(t)
	pane := a.st.Panes[0].ID
	term := a.terminal(pane)
	again := func() uint64 { return a.cur.pings.AskAgain }

	ask := term.WaitForSecret("the sudo password", time.Minute)
	a.askRang(pane, ask)
	for range askRingsMost + 3 {
		a.ringAgain(ask)
	}
	if got := again(); got != askRingsMost {
		t.Fatalf("left alone, the ask rang again %d times", got)
	}
	if a.askRings[ask] != nil {
		t.Fatal("rung out, the ask is still kept to ring")
	}

	ask = term.WaitForSecret("the key's passphrase", time.Minute)
	a.askRang(pane, ask)
	a.ringAgain(ask)
	a.handle(AsksSeen{Panes: []string{"another"}})
	a.ringAgain(ask)
	if got := again(); got != askRingsMost+2 {
		t.Fatalf("another pane seen, the ask rang again %d times in all", got)
	}
	a.handle(AsksSeen{Panes: []string{pane}})
	a.ringAgain(ask)
	if got := again(); got != askRingsMost+2 {
		t.Fatalf("seen, the ask rang again %d times in all", got)
	}

	ask = term.WaitForSecret("the token", time.Minute)
	a.askRang(pane, ask)
	term.EndSecret(ask)
	a.ringAgain(ask)
	if got := again(); got != askRingsMost+2 {
		t.Fatalf("ended, the ask rang again %d times in all", got)
	}
}
