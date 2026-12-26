package app

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/relay"
)

// The first kakel in with the link kakel -serve prints is let in by its one-time code, and its key is kept.
func TestTheFirstKakelInClaimsAServedOne(t *testing.T) {
	a, b, link, keyFile := servedToClaim(t)
	b.handle(ConnectWindow{Addr: link, KeyFile: keyFile})
	claimed(t, a, b, link)
	pub, err := os.ReadFile(keyFile + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	if key := strings.Fields(string(pub))[1]; !strings.Contains(keptKeys(t, a), key) {
		t.Errorf("the key that claimed is not kept:\n%s", keptKeys(t, a))
	}
}

// A relay and the code with its one-time code, as Connect to Another kakel sends them with no key named, claim a
// served kakel with kakel's own key.
func TestARelayAndCodeClaimAServedOne(t *testing.T) {
	a, b, link, _ := servedToClaim(t)
	l, err := relay.ParseLink(link)
	if err != nil {
		t.Fatal(err)
	}
	b.handle(ConnectWindow{Relay: RelayPick{URL: l.Relay.String()}, Code: l.CodeClaim(), ViaSet: true})
	claimed(t, a, b, link)
	if keys := strings.Count(strings.TrimSpace(keptKeys(t, a)), "\n") + 1; keys != 1 {
		t.Errorf("kept %d keys:\n%s", keys, keptKeys(t, a))
	}
}

// servedToClaim is a kakel served as kakel -serve serves one, with no key allowed, and another to connect to it with
// the link it printed and a key file of its own.
func servedToClaim(t *testing.T) (a, b *app, link, keyFile string) {
	t.Helper()
	a, _ = agentApp(t)
	dir := testhome.Dir(t)
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	b, keyFile = clientOf(t, a)
	// No key may connect: what clientOf let in is taken out again
	if err := a.stopServing(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(a.serving.allowed); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	a.out = &out
	a.opts.serve = serveOptions{on: true, relay: testRelay(t)}
	if err := a.serveAsAsked(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.stopServing() })
	m := regexp.MustCompile(`Link:\s+(\S+)`).FindStringSubmatch(out.String())
	if m == nil {
		t.Fatalf("no link printed:\n%s", out.String())
	}
	if !strings.Contains(m[1], "+") {
		t.Fatalf("the link %q has no one-time code", m[1])
	}
	waitFor(t, a, "the relay to have it", func() bool { return a.st.Serving.Reached })
	return a, b, m[1], keyFile
}

// claimed waits for b, connecting to a by link, to trust a and be in, and checks a spent the one-time code and b
// does not keep it.
func claimed(t *testing.T, a, b *app, link string) {
	t.Helper()
	pumpBoth(t, a, b, "the question about the host key", func() bool { return len(b.st.Asks) > 0 })
	b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true})
	pumpBoth(t, a, b, "a terminal on the window", func() bool { return oneShell(b) })
	pumpBoth(t, a, b, "the claim spent", func() bool { return !a.serving.server.Claiming() })
	_, claim, _ := strings.Cut(link, "+")
	if strings.Contains(fmt.Sprintf("%+v", b.machines.Infos()), claim) {
		t.Errorf("the laptop keeps the one-time code: %+v", b.machines.Infos())
	}
}

// keptKeys is what a keeps as the keys allowed in.
func keptKeys(t *testing.T, a *app) string {
	t.Helper()
	kept, err := os.ReadFile(a.serving.allowed)
	if err != nil {
		t.Fatal(err)
	}
	return string(kept)
}

// Under kakel -serve, a settings write that fails ends kakel with the error; on the desktop it does not.
func TestAFailedWriteEndsServe(t *testing.T) {
	a, _ := agentApp(t)
	a.keep("the test", errors.New("the disk is full"))
	if a.stopWith != nil {
		t.Fatalf("on the desktop, a failed write ends kakel: %v", a.stopWith)
	}
	a.opts.serve.on = true
	a.keep("the test", errors.New("the disk is full"))
	if a.stopWith == nil || !strings.Contains(a.stopWith.Error(), "the disk is full") {
		t.Errorf("under -serve, a failed write leaves %v", a.stopWith)
	}
}

// A one-time code used up by wrong tries ends kakel -serve, to be started again with a new one.
func TestAWastedCodeEndsServe(t *testing.T) {
	a, _ := agentApp(t)
	a.opts.serve.on = true
	a.claimWasted()
	waitFor(t, a, "kakel -serve to end with its code used up", func() bool { return a.stopWith != nil })
}
