package serve

import "testing"

// What a served window calls itself, its computer's name in the network, is
// said to a client that reaches all of it, as a phone's page shows it, and
// to none held to a share's panes, whose guests are told the share's name.
func TestAWholeClientHearsWhatTheWindowCallsItself(t *testing.T) {
	v := serveViewed(t, 2, func(i int) *Scope {
		if i == 1 {
			return &Scope{Panes: []string{"p1"}}
		}
		return nil
	}, nil)
	snap := viewPanes
	snap.Window = "laptop\nin the hall"
	v.srv.Publish(snap)
	waitFor(t, "the window's name", func() bool { return v.wins[0].Name() == "laptop in the hall" })
	if got := v.wins[1].Name(); got != "" {
		t.Fatalf("a client held to a share's panes hears the window is %q", got)
	}
}
