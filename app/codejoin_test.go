package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// A share's code joins from a computer with no SSH key, as most on
// Windows are: nothing in ~/.ssh and no agent. kakel signs in with a key
// of its own, kept in its private folder, and writes nothing in ~/.ssh.
// Remember them for this share keeps that key, the same one each time.
//
// It failed with "no keys to offer: name a key file, put one in ~/.ssh,
// or add one to the SSH agent".
func TestAShareCodeJoinsWithNoSSHKey(t *testing.T) {
	home := testhome.New(t)
	ssh := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(ssh, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSH_AUTH_SOCK", "")

	r := newLinkRig(t)
	w := r.a.addWindow(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), nil)
	r.a.front(w)
	r.terminal("p6", "sixth")
	id := r.handShare("Pairing", w)
	r.do(EditShare{ID: id, Edit: func(sh *settings.Share) { sh.Who.Ask = true }})
	run := r.a.shares.runs[id]
	if run == nil || run.rl == nil {
		t.Fatalf("the share is not on the relay: %+v", r.a.st.Notices)
	}
	code := run.rl.Link().Code

	b := guestApp(t)
	a := r.a

	b.handle(ConnectWindow{Relay: RelayPick{URL: r.url}, Code: code})
	pumpBoth(t, a, b, "the question about the host key", func() bool {
		return len(b.st.Asks) > 0 || len(b.st.Notices) > 0
	})
	if len(b.st.Asks) == 0 {
		t.Fatalf("no question about the host key; notices %+v", b.st.Notices)
	}
	b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true})
	pumpBoth(t, a, b, "the host to be asked", func() bool { return len(a.st.Asks) > 0 || len(b.st.Notices) > 0 })
	if len(a.st.Asks) == 0 {
		t.Fatalf("the host was not asked; the guest was told %+v", b.st.Notices)
	}
	asked := a.st.Asks[0]
	if asked.Also != "Remember them for this share" {
		t.Fatalf("the host is asked %+v, with no Remember", asked)
	}
	a.handle(AskAnswered{ID: asked.ID, Yes: true, Answers: []string{"yes"}})
	pumpBoth(t, a, b, "the share joined", func() bool {
		b.publish()
		return len(b.st.Joined) == 1 && b.st.Joined[0].Stands == JoinedIn
	})

	if left, err := os.ReadDir(ssh); err != nil || len(left) != 0 {
		t.Errorf("~/.ssh holds %v, %v; kakel wrote into it", left, err)
	}
	path, err := serve.OwnKeyPath()
	if err != nil {
		t.Fatal(err)
	}
	own, err := serve.OwnKey(path)
	if err != nil {
		t.Fatalf("kakel's own key: %v", err)
	}
	fp := serve.Fingerprint(own.PublicKey())
	pumpBoth(t, a, b, "the guest remembered", func() bool {
		sh, _ := a.settings.Share(id)
		return slices.Contains(sh.Who.People, fp)
	})

	// Joined again by the code from a kakel started afresh on the same
	// computer, it is the same key: the host that remembered it lets it
	// in unasked.
	c := guestApp(t)
	c.handle(ConnectWindow{Relay: RelayPick{URL: r.url}, Code: code})
	pumpBoth(t, a, c, "the share joined again", func() bool {
		c.publish()
		return len(a.st.Asks) > 0 || len(c.st.Asks) > 0 || len(c.st.Notices) > 0 ||
			len(c.st.Joined) == 1 && c.st.Joined[0].Stands == JoinedIn
	})
	if len(a.st.Asks) > 0 {
		t.Fatalf("the host was asked again about a guest it remembered: %+v", a.st.Asks[0])
	}
	if len(c.st.Joined) != 1 || c.st.Joined[0].Stands != JoinedIn {
		t.Fatalf("joined again: asks %+v, notices %+v", c.st.Asks, c.st.Notices)
	}
	if again, err := serve.OwnKey(path); err != nil || serve.Fingerprint(again.PublicKey()) != fp {
		t.Errorf("kakel's own key changed: %v", err)
	}
}

// guestApp is a kakel to join a share from, with settings of its own.
func guestApp(t *testing.T) *app {
	t.Helper()
	b := newApp(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), screen.NewShells())
	b.ctx = t.Context()
	b.settings = mustSettings(t)
	t.Cleanup(func() {
		for _, name := range b.machines.Windows() {
			_ = b.disconnectWindow(name)
		}
		for len(b.st.Panes) > 0 {
			b.remove(b.st.Panes[0].ID)
		}
	})
	return b
}
