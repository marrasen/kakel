package app

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The first kakel in with the link kakel -serve prints is let in by its one-time code, and its key is kept.
func TestTheFirstKakelInClaimsAServedOne(t *testing.T) {
	a, _ := agentApp(t)
	dir := t.TempDir()
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	b, keyFile := clientOf(t, a)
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
	link := m[1]
	_, claim, found := strings.Cut(link, "+")
	if !found {
		t.Fatalf("the link %q has no one-time code", link)
	}
	waitFor(t, a, "the relay to have it", func() bool { return a.st.Serving.Reached })

	b.handle(ConnectWindow{Addr: link, KeyFile: keyFile})
	pumpBoth(t, a, b, "the question about the host key", func() bool { return len(b.st.Asks) > 0 })
	b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true})
	pumpBoth(t, a, b, "a terminal on the window", func() bool { return oneShell(b) })
	pumpBoth(t, a, b, "the claim spent", func() bool { return a.serving.claim == "" })

	pub, err := os.ReadFile(keyFile + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	kept, err := os.ReadFile(a.serving.allowed)
	if err != nil {
		t.Fatal(err)
	}
	if key := strings.Fields(string(pub))[1]; !strings.Contains(string(kept), key) {
		t.Errorf("the key that claimed is not kept:\n%s", kept)
	}
	if strings.Contains(fmt.Sprintf("%+v", b.machines.Infos()), claim) {
		t.Errorf("the laptop keeps the one-time code: %+v", b.machines.Infos())
	}
}
