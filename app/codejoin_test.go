package app

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"golang.org/x/crypto/ssh/agent"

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
	code := codeOnRelay(t, r, id)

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

// A guest sent away from a share they came into by its code cannot come
// back by the same code, as USAGE.md promises: the share bars the keys
// they came with. A guest with a key in ~/.ssh came with that key, and
// a kakel started afresh on the same computer offers it again and is
// refused. kakel's own key, which the share never saw, is not offered
// behind it to walk back in on.
//
// With kakel's own key offered after the user's refused one, the guest
// was let straight back in.
func TestAGuestSentAwayWithTheirKeyCannotComeBackByTheCode(t *testing.T) {
	home := testhome.New(t)
	writeKey(t, filepath.Join(home, ".ssh", "id_ed25519"))
	t.Setenv("SSH_AUTH_SOCK", "")
	kickedAndBack(t)
}

// A guest with no key of their own came in with kakel's own, so the
// share bars that, and a kakel started afresh on the same computer is
// refused by the same code too.
func TestAGuestSentAwayWithKakelsOwnKeyCannotComeBackByTheCode(t *testing.T) {
	home := testhome.New(t)
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSH_AUTH_SOCK", "")
	kickedAndBack(t)
}

// kickedAndBack joins a share by its code, has the host disconnect the
// guest, and joins again by the same code from a kakel started afresh,
// which must be refused.
func kickedAndBack(t *testing.T) {
	t.Helper()
	r, code := codeShare(t)
	a := r.a
	b := guestApp(t)
	joinByCode(t, a, b, r.url, code)
	if len(a.shares.clients) != 1 {
		t.Fatalf("the host has %d guests, not one", len(a.shares.clients))
	}
	a.handle(KickGuest{ID: a.shares.ids[a.shares.clients[0]]})
	pumpBoth(t, a, b, "the guest disconnected", func() bool { return len(a.shares.clients) == 0 })

	c := guestApp(t)
	c.handle(ConnectWindow{Relay: RelayPick{URL: r.url}, Code: code})
	pumpBoth(t, a, c, "the guest refused", func() bool {
		c.publish()
		answerHostKey(c)
		return len(a.st.Asks) > 0 || len(c.st.Notices) > 0 ||
			len(c.st.Joined) == 1 && c.st.Joined[0].Stands == JoinedIn
	})
	if len(c.st.Joined) == 1 && c.st.Joined[0].Stands == JoinedIn {
		t.Fatal("the guest sent away came back in by the same code")
	}
	if len(a.st.Asks) > 0 {
		t.Fatalf("the host was asked about a guest it sent away: %+v", a.st.Asks[0])
	}
}

// An SSH agent that runs and holds no keys, as the Windows one often
// does, offers nothing: kakel's own key is still offered after it, and
// a computer with no key of its own joins by the code.
func TestAShareCodeJoinsWithAnEmptyAgent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the agent is reached over a Unix socket here")
	}
	home := testhome.New(t)
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(testhome.Dir(t), "agent.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	keys := agent.NewKeyring()
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() { _ = agent.ServeAgent(keys, conn); _ = conn.Close() }()
		}
	}()
	t.Setenv("SSH_AUTH_SOCK", sock)

	path, err := serve.OwnKeyPath()
	if err != nil {
		t.Fatal(err)
	}
	r, code := codeShare(t)
	b := guestApp(t)
	joinByCode(t, r.a, b, r.url, code)
	// Made only when it is offered: nothing else here could sign in.
	if _, err := os.Stat(path); err != nil {
		t.Errorf("kakel's own key was not offered: %v", err)
	}
}

// codeShare is a share of a window on a relay that lets in anyone with
// its code unasked, and that code.
func codeShare(t *testing.T) (*linkRig, string) {
	t.Helper()
	r := newLinkRig(t)
	w := r.a.addWindow(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), nil)
	r.a.front(w)
	r.terminal("p6", "sixth")
	id := r.handShare("Pairing", w)
	r.do(EditShare{ID: id, Edit: func(sh *settings.Share) { sh.Who.Ask = false }})
	return r, codeOnRelay(t, r, id)
}

// codeOnRelay is the code of share id, once the relay knows it. The
// share has its code at once, and the relay once the share has
// registered there a moment later: asked for before, the relay knows no
// kakel by it.
func codeOnRelay(t *testing.T, r *linkRig, id string) string {
	t.Helper()
	run := r.a.shares.runs[id]
	if run == nil || run.rl == nil {
		t.Fatalf("the share is not on the relay: %+v", r.a.st.Notices)
	}
	r.until("the share's code on the relay", func() bool { return run.reached })
	return run.rl.Link().Code
}

// joinByCode joins b to a's share by its code through the relay at url,
// trusting the host key when asked.
func joinByCode(t *testing.T, a, b *app, url, code string) {
	t.Helper()
	b.handle(ConnectWindow{Relay: RelayPick{URL: url}, Code: code})
	pumpBoth(t, a, b, "the share joined", func() bool {
		b.publish()
		answerHostKey(b)
		if len(a.st.Asks) > 0 || len(b.st.Notices) > 0 {
			t.Fatalf("joining: the host asked %+v, the guest was told %+v", a.st.Asks, b.st.Notices)
		}
		return len(b.st.Joined) == 1 && b.st.Joined[0].Stands == JoinedIn && len(a.shares.clients) == 1
	})
}

// answerHostKey says yes to the guest's question about the host key.
func answerHostKey(b *app) {
	if len(b.st.Asks) > 0 {
		b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true})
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
