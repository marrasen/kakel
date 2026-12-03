package app

import (
	"strings"
	"testing"

	"github.com/marrasen/kakel/agent"
	"github.com/marrasen/kakel/settings"
)

// A pane whose chain back to a pane the user ticked is broken allows
// reading only, never typing.
func TestABrokenChainAllowsReadingOnly(t *testing.T) {
	root := &handover{pane: "a", may: settings.AgentMay{OpenMore: true}}
	opened := &handover{pane: "b", from: root}
	g := agents{by: map[string]*handover{"b": opened}}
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
	if len(a.st.Share.Panes) != 1 || a.st.Share.Panes[0].Pane != second {
		t.Fatalf("the share holds %+v", a.st.Share.Panes)
	}
	for _, h := range a.agents.by {
		if h.from != nil {
			t.Fatalf("pane %s was handed over from %s", h.pane, h.from.pane)
		}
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
	if len(a.st.Share.Panes) != 2 || a.st.Share.Panes[1].May != may {
		t.Fatalf("the share shows %+v", a.st.Share.Panes)
	}
}
