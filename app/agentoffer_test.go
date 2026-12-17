package app

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/agent"
	"github.com/marrasen/kakel/agenthost"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/settings"
)

// offerRig is a desktop with a pane in an agent share, and a server
// kakel of its network with no share of its own, ticked for the share.
func offerRig(t *testing.T) (srv, desk *app, host, share string) {
	t.Helper()
	t.Setenv("SHELL", "/bin/sh")
	_, srv, desk = deskOnServer(t)
	var err error
	if desk.settings, err = settings.Load(filepath.Join(t.TempDir(), "settings.json")); err != nil {
		t.Fatal(err)
	}
	if err := desk.open("", Placement{}); err != nil {
		t.Fatal(err)
	}
	pane := desk.st.Panes[len(desk.st.Panes)-1].ID
	t.Cleanup(func() {
		desk.dropAgents()
		srv.agents.hosts = false
		_ = srv.stopListeningIfDone()
		for len(desk.st.Panes) > 0 {
			desk.remove(desk.st.Panes[0].ID)
		}
	})
	desk.handle(NewAgentShare{Pane: pane})
	share = desk.firstAgent().ID
	desk.handle(SetAgentMay{Share: share, Pane: pane})
	server, _ := device(desk, "server")
	ks := desk.firstAgent().Kakels
	if len(ks) != 2 || slices.ContainsFunc(ks, func(k ShareKakel) bool { return k.On || k.State != KakelOff }) {
		t.Fatalf("a new share's kakels are %+v, want the laptop and the server, not ticked", ks)
	}
	desk.handle(SetAgentKakel{Share: share, Kakel: server.ID, On: true})
	waitKakel(t, srv, desk, server.ID, KakelReady)
	return srv, desk, server.ID, share
}

// kakelOf is how the first agent share stands to the kakel id.
func kakelOf(a *app, id string) ShareKakel {
	for _, k := range a.firstAgent().Kakels {
		if k.ID == id {
			return k
		}
	}
	return ShareKakel{}
}

func waitKakel(t *testing.T, srv, desk *app, id string, want KakelState) {
	t.Helper()
	waitAll(t, "the kakel to be "+string(want), func() bool { return kakelOf(desk, id).State == want }, srv, desk)
}

// onBoth runs f on a goroutine of its own, as an agent's calls come, and
// both programs until it is done.
func onBoth(t *testing.T, srv, desk *app, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	waitAll(t, "the agent's calls", func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	}, srv, desk)
}

// An agent on the server, which finds that server's kakel by its port
// file, works in the desktop's pane with the share's code. Unticked, it
// is out at once, and the code is worth nothing there.
func TestAnAgentOnAnotherKakelWorksInAPaneHere(t *testing.T) {
	srv, desk, host, share := offerRig(t)
	code := desk.firstAgent().Code
	if srv.agents.server == nil || len(srv.st.Agents) != 0 {
		t.Fatalf("offered a share, the server listens on %v with %d shares", srv.agents.server, len(srv.st.Agents))
	}
	if n := len(srv.serving.clients); n != 1 {
		t.Errorf("the server shows %d connected, want the desktop's window alone", n)
	}

	var c *agent.Client
	var sh agent.Share
	var err error
	onBoth(t, srv, desk, func() {
		if c, err = agent.Dial(code); err == nil {
			sh, err = c.Use(code)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if len(sh.Panes) != 1 || !strings.HasSuffix(sh.Panes[0].Label, " on the user's computer "+desk.net.info.DeviceName) {
		t.Fatalf("the agent there is given %+v", sh.Panes)
	}
	waitAll(t, "the desktop to show the agent", func() bool { return kakelOf(desk, host).Working == 1 }, srv, desk)
	at := sh.Panes[0].ID
	var read string
	onBoth(t, srv, desk, func() {
		if err = c.Send(at, "echo far$((40+2))", []string{"enter"}); err != nil {
			return
		}
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			var look agent.Look
			if look, err = c.Read(at, 0); err != nil {
				return
			}
			if read = look.Screen; strings.Contains(read, "far42") {
				return
			}
		}
	})
	if err != nil || !strings.Contains(read, "far42") {
		t.Fatalf("the pane reads %q, %v", read, err)
	}

	// The prompt and the setup are for that kakel.
	desk.handle(CopyAgentPrompt{Share: share, Host: agenthost.ClaudeCode, Kakel: host})
	if n := len(desk.st.Notices); n == 0 || !strings.Contains(desk.st.Notices[n-1].Body, " on "+kakelOf(desk, host).Name+".") {
		t.Errorf("the prompt copied says %+v", desk.st.Notices)
	}
	if got := kakelOf(desk, host).Place; got.Exe != exePath() || got.Name == "" {
		t.Errorf("an agent there runs at %+v", got)
	}

	// Asked for a password, then unticked: the ask goes, and the agent.
	pane := desk.firstAgent().Panes[0].Pane
	asked := make(chan error, 1)
	go func() {
		_, err := c.Secret(at, "the password", 5*time.Second)
		asked <- err
	}()
	waitAll(t, "the ask", func() bool { return desk.terminal(pane).AskedForASecret() }, srv, desk)
	desk.handle(SetAgentKakel{Share: share, Kakel: host})
	if desk.terminal(pane).AskedForASecret() {
		t.Error("unticked, the ask is still up")
	}
	onBoth(t, srv, desk, func() {
		<-asked
		_, err = c.Read(at, 0)
	})
	if err == nil {
		t.Error("unticked, the agent there still reads the pane")
	}
	onBoth(t, srv, desk, func() { _, err = c.Use(code) })
	if err == nil {
		t.Error("unticked, the code still lets an agent in there")
	}
	if srv.agents.server == nil {
		t.Error("the server stopped listening, which puts out its agents")
	}
	if k := kakelOf(desk, host); k.On || k.Working != 0 || k.State != KakelOff || len(desk.agents.offers) != 0 {
		t.Errorf("unticked, the kakel stands as %+v", k)
	}
}

// Off and on, with a new code, and reached again after the line drops,
// the share stands to the server as it does here.
func TestAnOfferFollowsItsShare(t *testing.T) {
	was := agentRetry
	agentRetry = 50 * time.Millisecond
	t.Cleanup(func() { agentRetry = was })
	srv, desk, host, share := offerRig(t)
	use := func(code string) error {
		var err error
		onBoth(t, srv, desk, func() {
			var c *agent.Client
			if c, err = agent.Dial(code); err == nil {
				_, err = c.Use(code)
				_ = c.Close()
			}
		})
		return err
	}
	old := desk.firstAgent().Code
	if err := use(old); err != nil {
		t.Fatal(err)
	}

	if err := desk.newAgentShareCode(share); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the new code to work there", func() bool { return use(desk.firstAgent().Code) == nil }, srv, desk)
	if err := use(old); err == nil {
		t.Error("the old code still works there")
	}

	if err := desk.turnAgent(share, false); err != nil {
		t.Fatal(err)
	}
	if k := kakelOf(desk, host); !k.On || k.State != KakelOff {
		t.Errorf("off, the kakel stands as %+v", k)
	}
	waitAll(t, "the share to be gone there", func() bool { return use(desk.firstAgent().Code) != nil }, srv, desk)
	if err := desk.turnAgent(share, true); err != nil {
		t.Fatal(err)
	}
	// The desktop listens again, in the settings folder the two have in
	// common here: the server's port file is put back.
	if err := srv.stopListening(); err != nil {
		t.Fatal(err)
	}
	waitKakel(t, srv, desk, host, KakelReady)
	waitAll(t, "the code to work there again", func() bool { return use(desk.firstAgent().Code) == nil }, srv, desk)

	// The line drops, and comes back by itself.
	o := desk.agents.offers[host]
	o.link.mu.Lock()
	win := o.link.win
	o.link.mu.Unlock()
	_ = win.Close()
	waitAll(t, "the connection to be made again", func() bool {
		o.link.mu.Lock()
		defer o.link.mu.Unlock()
		return o.link.win != nil && o.link.win != win && use(desk.firstAgent().Code) == nil
	}, srv, desk)

	// Out of the network, the desktop offers nothing, and the server
	// nobody.
	desk.netDrop()
	if len(desk.agents.offers) != 0 || len(desk.firstAgent().Kakels) != 0 {
		t.Errorf("out of the network, it offers to %v", desk.agents.offers)
	}
	srv.netDrop()
	if srv.agents.server != nil {
		t.Error("out of the network, the server still listens for agents")
	}
}

// Only a kakel of the network, as its roster is now, is ticked for a
// share or reaches it, and a new share starts with none.
func TestOnlyKakelsOfTheNetworkAreTicked(t *testing.T) {
	srv, desk, host, share := offerRig(t)
	if err := desk.setAgentKakel(SetAgentKakel{Share: share, Kakel: "nobody", On: true}); err == nil {
		t.Error("a kakel of no network was ticked")
	}
	if desk.agentMayFrom(share, "nobody") || !desk.agentMayFrom(share, host) || !desk.agentMayFrom(share, "") {
		t.Error("the share is open to the wrong kakels")
	}
	// Off the roster, the tick counts for nothing.
	r := *desk.net.roster
	r.Devices = slices.DeleteFunc(slices.Clone(r.Devices), func(d network.Device) bool { return d.ID == host })
	desk.net.roster = &r
	if desk.agentMayFrom(share, host) {
		t.Error("a kakel off the roster may still use the share")
	}
	desk.agentsOffer(true)
	if len(desk.agents.offers) != 0 {
		t.Error("a kakel off the roster is still offered the share")
	}
	// A server kakel is let in to nobody, so it ticks none.
	if len(srv.shareKakels("")) != 0 || srv.agentKakel(desk.net.info.Device) {
		t.Error("a server kakel ticks kakels")
	}
	// The share made one for people lets go of its kakels.
	saved, _ := desk.settings.Share(share)
	if err := desk.agentToShare(saved, false, false); err != nil {
		t.Fatal(err)
	}
	if saved, _ = desk.settings.Share(share); len(saved.Kakels) != 0 {
		t.Errorf("for people, it is still ticked for %v", saved.Kakels)
	}
}
