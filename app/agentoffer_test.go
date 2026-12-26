package app

import (
	"bytes"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/agent"
	"github.com/marrasen/kakel/agenthost"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// offerRig is a desktop with a pane in an agent share, and a server
// kakel of its network with no share of its own, ticked for the share.
func offerRig(t *testing.T) (srv, desk *app, host, share string) {
	t.Helper()
	t.Setenv("SHELL", "/bin/sh")
	// The two kakels of a test have one settings folder.
	agentsTaken = func() bool { return false }
	t.Cleanup(func() { agentsTaken = agent.Taken })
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
	// What is typed doesn't read as what it prints.
	typed := "echo far$((40+2))"
	if runtime.GOOS == "windows" {
		typed = "echo far^42"
	}
	onBoth(t, srv, desk, func() {
		if err = c.Send(at, typed, []string{"enter"}); err != nil {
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
	if k := kakelOf(desk, host); !k.On || k.State != KakelOff || k.Place.Exe != exePath() {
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
	desk.agentsOffer()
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

// With this kakel's own keys replaced, the offers sign in with the new
// ones at once.
func TestOffersFollowReplacedKeys(t *testing.T) {
	was := agentRetry
	agentRetry = 50 * time.Millisecond
	t.Cleanup(func() { agentRetry = was })
	srv, desk, host, _ := offerRig(t)
	m, before := desk.net.m, desk.net.info.Device
	desk.networkReplaceKeys()
	waitAll(t, "the question", func() bool { return len(desk.st.Asks) > 0 }, srv, desk)
	desk.handle(AskAnswered{ID: desk.st.Asks[0].ID, Yes: true})
	waitAll(t, "the keys to be replaced", func() bool { return desk.net.info.Device != before }, srv, desk)
	now, err := m.DeviceSigner()
	if err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the offer to sign in with the new keys", func() bool {
		o := desk.agents.offers[host]
		if o == nil || kakelOf(desk, host).State != KakelReady {
			return false
		}
		o.link.mu.Lock()
		defer o.link.mu.Unlock()
		return o.link.win != nil && bytes.Equal(o.link.sign.Key.PublicKey().Marshal(), now.PublicKey().Marshal())
	}, srv, desk)
}

// The kakels ticked go with the share's code: a share with another, as a
// new one an older kakel gave the ID of one removed, has none of them.
func TestTicksGoWithTheCode(t *testing.T) {
	_, desk, host, share := offerRig(t)
	sh := desk.agents.shares[share]
	if err := desk.newAgentShareCode(share); err != nil {
		t.Fatal(err)
	}
	if !desk.agentMayFrom(share, host) {
		t.Error("New Code took the tick")
	}
	sh.code = "gt2-another"
	if desk.agentMayFrom(share, host) || len(desk.agentTags()) != 0 {
		t.Error("ticked with another code, the kakel still reaches the share")
	}
	desk.showShare()
	if kakelOf(desk, host).On {
		t.Error("the page still shows the tick")
	}
	// A tick now takes the old ones' place.
	desk.handle(SetAgentKakel{Share: share, Kakel: host, On: true})
	if saved, _ := desk.settings.Share(share); !slices.Equal(saved.Kakels, []string{host}) || !desk.agentMayFrom(share, host) {
		t.Errorf("ticked again, it has %v", saved.Kakels)
	}
}

// A kakel whose port file another one answers at takes no offers: that
// one's own agents would lose it.
func TestAnOfferLeavesAnotherKakelsAgentsAlone(t *testing.T) {
	srv, _, _, _ := offerRig(t)
	srv.agents.hosts = false
	if err := srv.stopListeningIfDone(); err != nil {
		t.Fatal(err)
	}
	agentsTaken = func() bool { return true }
	if _, err := srv.agentShares(srv.offering(t), 1); err == nil || srv.agents.server != nil {
		t.Errorf("beside another kakel it says %v", err)
	}
}

// offering is the client that offers a its agent shares.
func (a *app) offering(t *testing.T) *serve.Client {
	t.Helper()
	for _, c := range a.serving.server.Clients() {
		if c.OffersOnly() {
			return c
		}
	}
	t.Fatal("nobody offers")
	return nil
}

// Another kakel with the same settings that took the port file away with
// it has the one offered the shares put it back: agents there find it
// again. While the other still listens, the file is its own.
func TestThePortFileComesBack(t *testing.T) {
	srv, desk, host, _ := offerRig(t)
	dir, err := settings.Dir()
	if err != nil {
		t.Fatal(err)
	}
	key, err := agent.NewProofKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := agent.KeepPort(dir, 1, key); err != nil {
		t.Fatal(err)
	}
	agentsTaken = func() bool { return true }
	if _, err := srv.agentShares(srv.offering(t), 1); err != nil {
		t.Errorf("listening already, beside another, it says %v", err)
	}
	if port, _ := agent.PortIn(dir); port != 1 {
		t.Errorf("the other's port file was replaced with %d", port)
	}
	agentsTaken = func() bool { return false }
	if err := agent.DropPort(dir, 1); err != nil {
		t.Fatal(err)
	}
	// As at the next ping.
	desk.agents.offers[host].nudge()
	waitAll(t, "the port file to be back", func() bool { return agentsFind(srv.agents.server) }, srv, desk)
}

// A kakel with Everything off is said to be so, not busy.
func TestOfferToAKakelWithEverythingOff(t *testing.T) {
	srv, desk, host, _ := offerRig(t)
	var err error
	if srv.settings, err = settings.Load(filepath.Join(t.TempDir(), "settings.json")); err != nil {
		t.Fatal(err)
	}
	if err := srv.turnShare(settings.EverythingID, false); err != nil {
		t.Fatal(err)
	}
	waitKakel(t, srv, desk, host, KakelLost)
	waitAll(t, "the page to name Everything", func() bool {
		return strings.Contains(kakelOf(desk, host).Why, "Everything")
	}, srv, desk)
}
