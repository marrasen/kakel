package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/serve"
)

// newSigner makes a key for a test.
func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// After the user lets in a kakel that came by a link, its own key, the
// one it handed over, is kept as a known person: it may sign in by it.
// One that handed over nothing has nothing to be remembered by.
func TestALetInKakelIsRemembered(t *testing.T) {
	dir := t.TempDir()
	a := &app{}
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	host, err := serve.HostKey(a.serving.hostKey)
	if err != nil {
		t.Fatal(err)
	}
	asked := make(chan *serve.Client, 2)
	srv, err := serve.Listen(serve.Config{
		Addr: "127.0.0.1:0", HostKey: host, OnError: func(error) {},
		Shares:   []serve.Share{{ID: "s1", Ask: true}},
		ScopeFor: func(*serve.Client) *serve.Scope { return &serve.Scope{} },
		Ask: func(ctx context.Context, c *serve.Client) bool {
			asked <- c
			return true
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	open := func(keep ssh.Signer) *serve.Client {
		t.Helper()
		secret, err := srv.NewLink("s1", 0)
		if err != nil {
			t.Fatal(err)
		}
		key, _ := secret.Key()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		w, err := serve.Dial(ctx, serve.DialConfig{Addr: srv.Addr(), Keys: []ssh.Signer{key}, HostKey: secret.HostKeyCallback()})
		if err != nil {
			t.Fatalf("open the link: %v", err)
		}
		t.Cleanup(func() { _ = w.Close() })
		if keep != nil {
			if err := w.Keep(keep); err != nil {
				t.Fatalf("hand over a key: %v", err)
			}
		}
		select {
		case c := <-asked:
			return c
		case <-time.After(5 * time.Second):
			t.Fatal("the user was never asked")
		}
		return nil
	}

	if _, err := a.rememberClient(open(nil), "guest"); err == nil {
		t.Error("a link's client with no key of its own was remembered")
	}

	own := newSigner(t)
	name, err := a.rememberClient(open(own), "Anna's\nkakel")
	if err != nil {
		t.Fatalf("remember: %v", err)
	}
	if name != "Anna's kakel" {
		t.Errorf("remembered as %q", name)
	}
	people, err := serve.LoadAllowed(a.serving.allowed)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := people.Who(own.PublicKey()); !ok || got != "Anna's kakel" {
		t.Fatalf("the key is listed %v as %q", ok, got)
	}
	// Remembered twice is listed once.
	if _, err := a.rememberClient(open(own), "again"); err == nil {
		t.Error("a key already known was listed again")
	}
}

// Every reason a window sends a kakel away on purpose is said in words.
func TestEveryGoingIsSaid(t *testing.T) {
	for _, why := range []string{serve.GoingStopped, serve.GoingKicked, serve.GoingRefused, serve.GoingUnanswered, serve.GoingReplaced} {
		if goingSaid(why) == "" {
			t.Errorf("%q is not said", why)
		}
	}
	if goingSaid("") != "" || goingSaid("something new") != "" {
		t.Error("a reason not known is said")
	}
}
