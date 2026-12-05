package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/settings"
)

// joinedMachineApps is a host with a saved share on a port, giving its
// first window to one person by their key, and that person's kakel,
// with the key file to come in with.
func joinedMachineApps(t *testing.T) (a, b *app, addr, keyFile string) {
	t.Helper()
	a, _ = shareApp(t)
	keyFile = filepath.Join(t.TempDir(), "id_ed25519")
	writeKey(t, keyFile)
	pub, err := os.ReadFile(keyFile + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	a.handle(AddShare{Name: "Pairing"})
	shares := a.settings.Shares()
	id := shares[len(shares)-1].ID
	a.handle(AddPerson{Text: strings.TrimSpace(string(pub)) + " bob", Share: id})
	port := 0
	win, _ := a.paneWin(a.st.Panes[0].ID)
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) {
		sh.Where = settings.ShareWhere{OnPort: true, Port: &port}
		sh.Who = settings.ShareWho{People: sh.Who.People}
		sh.What.Items = []settings.ShareItem{{Kind: settings.ItemWindow, ID: itoa(win)}}
	}})
	a.handle(TurnShare{ID: id, On: true})
	run := a.shares.runs[id]
	if run == nil || run.addr == "" {
		t.Fatalf("the share did not start: notices %+v", a.st.Notices)
	}
	w := gunimtest.New(t, geom.Sz(400, 300), nil)
	b = newApp(w.Client(), screen.NewShells())
	b.ctx = t.Context()
	t.Cleanup(func() {
		for _, name := range b.machines.Windows() {
			_ = b.disconnectWindow(name)
		}
		for len(b.st.Panes) > 0 {
			b.remove(b.st.Panes[0].ID)
		}
	})
	return a, b, run.addr, keyFile
}

// A saved share joined from Connect to Another kakel stands under Shared
// with you, as a window link's share does: the pane the host is in opens
// as an ordinary pane of the machine, no new shell. Leaving it ends it
// there and closes its pane here; Remove takes the card away.
func TestASavedShareJoinedStandsUnderSharedWithYou(t *testing.T) {
	a, b, addr, keyFile := joinedMachineApps(t)
	had := len(terminalsOf(a))
	b.handle(ConnectWindow{Addr: addr, KeyFile: keyFile})
	pumpBoth(t, a, b, "the question about the host key", func() bool { return len(b.st.Asks) > 0 })
	b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true})
	pumpBoth(t, a, b, "the host's pane open here", func() bool {
		a.publish()
		b.publish()
		return len(b.st.Joined) == 1 && b.st.Joined[0].Stands == JoinedIn && oneShell(b)
	})
	j := b.st.Joined[0]
	if j.Machine == "" || !isMachineShareKey(j.Key) {
		t.Fatalf("the share is %+v, want one joined as a machine", j)
	}
	if !j.Direct || j.Relay != addr {
		t.Errorf("reached at %q (direct %v), want %s", j.Relay, j.Direct, addr)
	}
	if j.CanType {
		t.Error("a share that watches says this kakel can type")
	}
	if n := len(terminalsOf(a)); n != had {
		t.Errorf("the host has %d terminals, want its %d: joining opened a shell there", n, had)
	}
	here := b.st.Panes[0]
	if here.Machine != j.Machine {
		t.Fatalf("the pane is on %q, want the share's machine %q", here.Machine, j.Machine)
	}
	if len(j.Panes) != 1 || j.Panes[0].ID != a.st.Panes[0].ID || j.Panes[0].Here != here.ID {
		t.Fatalf("the card lists %+v, want the host's pane %s open as %s", j.Panes, a.st.Panes[0].ID, here.ID)
	}
	if r, ok := b.recipeOf(here); !ok || r.Share != j.Key || r.SharePane != a.st.Panes[0].ID {
		t.Errorf("a layout keeps the pane as %+v, %v; want the host's pane of the share", r, ok)
	}

	b.handle(LeaveShare{Share: j.Key})
	pumpBoth(t, a, b, "the share to end", func() bool {
		b.publish()
		return len(b.st.Joined) == 1 && b.st.Joined[0].Stands == JoinedOver && len(b.machines.Windows()) == 0
	})
	if got := b.st.Joined[0].Title; got != "You left" {
		t.Errorf("ended saying %q, want You left", got)
	}
	if len(b.st.Panes) != 0 {
		t.Errorf("left, %d panes stay", len(b.st.Panes))
	}
	b.handle(ForgetShare{Share: j.Key})
	b.publish()
	if len(b.st.Joined) != 0 {
		t.Fatalf("removed, the card stays: %+v", b.st.Joined)
	}
}

// Remote access reached by this kakel's own key stays a machine under
// Connected: no share card.
func TestRemoteAccessStaysAMachine(t *testing.T) {
	a, _ := agentApp(t)
	dir := t.TempDir()
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	b, keyFile := clientOf(t, a)
	b.handle(ConnectWindow{Addr: a.st.Serving.Addr, KeyFile: keyFile})
	pumpBoth(t, a, b, "the question about the host key", func() bool { return len(b.st.Asks) > 0 })
	b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true})
	pumpBoth(t, a, b, "a terminal on the window", func() bool { return oneShell(b) })
	b.publish()
	if len(b.st.Joined) != 0 {
		t.Fatalf("remote access stands as a share: %+v", b.st.Joined)
	}
	if !slices.ContainsFunc(b.st.Windows, func(w RemoteWindow) bool { return w.Name == b.st.Panes[0].Machine }) {
		t.Fatalf("remote access is not a window connected to: %+v", b.st.Windows)
	}
}

// Follow brings the pane the host goes to into this kakel, beside the
// share's other panes.
func TestFollowingASavedShareOpensWhereTheHostGoes(t *testing.T) {
	a, b, addr, keyFile := joinedMachineApps(t)
	// A second pane in the shared window, which the host goes to later.
	first := a.st.Panes[0].ID
	if err := a.open("", Placement{Beside: first}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "the host's second pane", func() bool { return len(terminalsOf(a)) == 2 })
	second := terminalsOf(a)[1]
	a.focus(first)
	a.publish()
	b.handle(ConnectWindow{Addr: addr, KeyFile: keyFile})
	pumpBoth(t, a, b, "the question about the host key", func() bool { return len(b.st.Asks) > 0 })
	b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true})
	pumpBoth(t, a, b, "the host's pane open here", func() bool {
		a.publish()
		b.publish()
		return len(b.st.Joined) == 1 && b.st.Joined[0].Stands == JoinedIn && oneShell(b)
	})
	key := b.st.Joined[0].Key
	b.handle(FollowHost{Share: key, On: true})
	a.focus(second)
	a.publish()
	pumpBoth(t, a, b, "the second pane to open here", func() bool {
		a.publish()
		b.publish()
		return len(b.st.Joined) == 1 && slices.ContainsFunc(b.st.Joined[0].Panes, func(p JoinedPane) bool { return p.ID == second && p.Here != "" })
	})
	if !b.st.Joined[0].Follows {
		t.Error("following stopped by itself")
	}
}

// terminalsOf is a's terminal panes, in order.
func terminalsOf(a *app) []string {
	var out []string
	for _, p := range a.st.Panes {
		if p.Kind == KindTerminal {
			out = append(out, p.ID)
		}
	}
	return out
}
