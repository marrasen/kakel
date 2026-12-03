package app

import (
	"testing"

	"github.com/marrasen/kakel/settings"
)

// everythingOnR1 is an app whose remote access goes through relay r1,
// reached through the saved server s1.
func everythingOnR1(t *testing.T) *app {
	t.Helper()
	a, _ := agentApp(t)
	a.settings = mustSettings(t)
	r, err := a.settings.KeepRelay("https://relay.example.com/k/abc", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.settings.EditShare(settings.EverythingID, func(sh *settings.Share) {
		sh.Where.OnRelay, sh.Where.Relay, sh.Where.RelayVia = true, r.ID, "s1"
	}); err != nil {
		t.Fatal(err)
	}
	a.showServing()
	if got := a.st.Serving.RelayVia; got != "s1" {
		t.Fatalf("remote access starts through %q", got)
	}
	return a
}

// Connect to Another kakel through r1 from this machine leaves remote
// access's Through alone: each use of a relay keeps its own.
func TestConnectingKeepsRemoteAccessesThrough(t *testing.T) {
	a := everythingOnR1(t)
	_ = a.connectWindow(ConnectWindow{Relay: RelayPick{ID: "r1", Via: ""}, Code: "ABCD-EFGH"})
	a.showServing()
	if got := a.st.Serving.RelayVia; got != "s1" {
		t.Errorf("remote access now goes through %q", got)
	}
	if got := a.settings.Everything().Where.RelayVia; got != "s1" {
		t.Errorf("Everything's Through is %q", got)
	}
}

// Share Window with Link through r1 from this machine leaves remote
// access's Through alone, and keeps its own.
func TestALinksThroughIsItsOwn(t *testing.T) {
	a := everythingOnR1(t)
	if err := a.setLinkSetup(SetLinkSetup{Name: "A", Relay: RelayPick{ID: "r1", Via: ""}}); err != nil {
		t.Fatal(err)
	}
	a.showServing()
	if got := a.st.Serving.RelayVia; got != "s1" {
		t.Errorf("remote access now goes through %q", got)
	}
	if err := a.setLinkSetup(SetLinkSetup{Name: "A", Relay: RelayPick{ID: "r1", Via: "s2"}}); err != nil {
		t.Fatal(err)
	}
	if got := a.linkSetup(); got.RelayID != "r1" || got.RelayVia != "s2" {
		t.Errorf("links are %+v", got)
	}
	a.showServing()
	if got := a.st.Serving.RelayVia; got != "s1" {
		t.Errorf("remote access now goes through %q", got)
	}
	if r, _ := a.settings.RelayByID("r1"); r.Via != "s1" {
		t.Errorf("the relay's own Through is %q", r.Via)
	}
}
