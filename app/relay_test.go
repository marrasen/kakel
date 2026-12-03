package app

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/settings"
)

// testRelay is a relay on a port of the test's, and its URL with the
// secret.
func testRelay(t *testing.T) string {
	t.Helper()
	secret := relay.NewSecret()
	ts := httptest.NewServer(relay.NewServer(secret))
	t.Cleanup(ts.Close)
	return ts.URL + "/k/" + secret
}

func TestAWindowIsServedThroughARelay(t *testing.T) {
	a, _ := agentApp(t)
	dir := t.TempDir()
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	clientOf(t, a)
	if err := a.stopServing(); err != nil {
		t.Fatal(err)
	}
	url := testRelay(t)
	a.handle(StartServing{NoPort: true, Relay: true, Pick: RelayPick{URL: url}})
	if !a.st.Serving.On || a.st.Serving.Addr != "" {
		t.Fatalf("served %+v, notices %+v", a.st.Serving, a.st.Notices)
	}
	t.Cleanup(func() { _ = a.stopServing() })
	waitFor(t, a, "the relay to have it", func() bool { return a.st.Serving.Reached })
	first := a.st.Serving.Code
	if _, err := relay.ParseCode(first); err != nil {
		t.Fatalf("the code is %q: %v", first, err)
	}
	if l, err := relay.ParseLink(a.st.Serving.Link); err != nil || l.Code != first || l.Relay.String() != url {
		t.Fatalf("the link is %q", a.st.Serving.Link)
	}

	a.handle(NewRelayCode{})
	if a.st.Serving.Code == first || a.st.Serving.Reached {
		t.Fatalf("after a new code: %+v", a.st.Serving)
	}
	waitFor(t, a, "the relay to have the new code", func() bool { return a.st.Serving.Reached })
}

func TestServingNowhereIsRefused(t *testing.T) {
	a, _ := agentApp(t)
	if err := a.startServing(StartServing{NoPort: true}); err == nil {
		t.Fatal("served on no port and no relay")
	}
	if err := a.startServing(StartServing{NoPort: true, Relay: true, Pick: RelayPick{URL: "relay.example.com"}}); err == nil {
		t.Fatal("served through a relay URL with no secret")
	}
}

func TestAWindowConnectsThroughARelay(t *testing.T) {
	a, _ := agentApp(t)
	dir := t.TempDir()
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	b, keyFile := clientOf(t, a)
	if err := a.stopServing(); err != nil {
		t.Fatal(err)
	}
	a.handle(StartServing{NoPort: true, Relay: true, Pick: RelayPick{URL: testRelay(t)}})
	t.Cleanup(func() { _ = a.stopServing() })
	waitFor(t, a, "the relay to have it", func() bool { return a.st.Serving.Reached })
	link, err := relay.ParseLink(a.st.Serving.Link)
	if err != nil {
		t.Fatal(err)
	}

	// Typed as the two fields give it: the relay, and the code in
	// lower case with no dash.
	typed := link.Relay.String() + "#" + strings.ToLower(strings.ReplaceAll(link.Code, "-", ""))
	b.handle(ConnectWindow{Addr: typed, KeyFile: keyFile})
	pumpBoth(t, a, b, "the question about the host key", func() bool { return len(b.st.Asks) > 0 })
	if q := b.st.Asks[0].Text; !strings.Contains(q, link.Shown()) || strings.Contains(q, "/k/") {
		t.Fatalf("asked %q", q)
	}
	b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true})
	pumpBoth(t, a, b, "a terminal on the window", func() bool { return oneShell(b) })
	if got := b.machines.Name(b.st.Panes[0].Machine); got != link.Shown() {
		t.Fatalf("the window is called %q, want %q", got, link.Shown())
	}
	pumpBoth(t, a, b, "the first window to see it", func() bool { return len(a.st.Serving.Clients) == 1 })
	if from := a.st.Serving.Clients[0].From; !strings.Contains(from, "through ") {
		t.Fatalf("the client came from %q", from)
	}

	// Nothing names it by the relay's secret.
	for _, m := range b.machines.Infos() {
		if strings.Contains(m.Name, "/k/") || strings.Contains(m.Target, "/k/") {
			t.Fatalf("a machine shows the secret: %+v", m)
		}
	}
	// Saved work on it finds it again by the name it is shown by.
	if id, ok := b.machines.Find(b.keptAs(b.st.Panes[0].Machine)); !ok || id != b.st.Panes[0].Machine {
		t.Fatalf("kept as %q, found %q, %v", b.keptAs(b.st.Panes[0].Machine), id, ok)
	}

	// Typed again, it is the same window, not a second heading.
	if got := b.windowAt(serveAddr(link.String())); got != b.st.Panes[0].Machine {
		t.Fatalf("the link is known as %q, want %q", got, b.st.Panes[0].Machine)
	}
}

func TestTheProxyForRelaysIsCheckedAndKept(t *testing.T) {
	a, _ := agentApp(t)
	a.settings = mustSettings(t)
	a.handle(SetRelayProxy{Proxy: "ftp://nope:21"})
	if a.st.Serving.Proxy != "" {
		t.Fatalf("a bad proxy was kept: %q", a.st.Serving.Proxy)
	}
	a.handle(SetRelayProxy{Proxy: "http://proxy.example.com:8080"})
	if a.st.Serving.Proxy != "http://proxy.example.com:8080" {
		t.Fatalf("the proxy is %q", a.st.Serving.Proxy)
	}
	pick := a.relayDialer("", nil).Proxy
	r := httptest.NewRequest("GET", "https://relay.example.com/k/x", nil)
	if u, err := pick(r); err != nil || u == nil || u.Host != "proxy.example.com:8080" {
		t.Fatalf("a relay is reached through %v, %v", u, err)
	}
	a.handle(SetRelayProxy{Proxy: relay.NoProxy})
	if a.relayDialer("", nil).Proxy != nil {
		t.Fatal("none still goes through a proxy")
	}
}

// Remote access kept by an older kakel, through a relay and on no port,
// is the Everything share now, and turns on again just as it was.
func TestEverythingServesAsRemoteAccessDid(t *testing.T) {
	a, _ := agentApp(t)
	dir := t.TempDir()
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	clientOf(t, a)
	if err := a.stopServing(); err != nil {
		t.Fatal(err)
	}
	url := testRelay(t)
	path := filepath.Join(t.TempDir(), "settings.json")
	old := `{"version": 1, "servePort": 2300, "serveReach": "anywhere", "serveOn": true,
		"relay": {"url": "` + url + `", "on": true, "noPort": true}}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := settings.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	a.settings = set
	a.showServing()
	s := a.st.Serving
	if s.Port != 2300 || !s.Anywhere || !s.RelayOn || !s.NoPort || s.RelayURL != url || s.RelayVia != "" ||
		s.RelayID != "r1" || len(s.Relays) != 1 || s.Relays[0].Host == "" || !set.ServeOn() {
		t.Fatalf("remote access reads %+v", s)
	}
	if err := a.startServing(a.servedLast()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.stopServing() })
	if a.st.Serving.Addr != "" {
		t.Errorf("it listens on %q, as it was set to listen on no port", a.st.Serving.Addr)
	}
	waitFor(t, a, "the relay to have it", func() bool { return a.st.Serving.Reached })
	if l, err := relay.ParseLink(a.st.Serving.Link); err != nil || l.Relay.String() != url {
		t.Fatalf("the link is %q", a.st.Serving.Link)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"servePort"`) || strings.Contains(string(raw), `"relay": {`) {
		t.Errorf("the old settings are still written:\n%s", raw)
	}
	e := set.Everything()
	if len(set.Relays()) != 1 || e.Where.Relay != "r1" || !e.Where.OnRelay || e.Where.OnPort || !e.On ||
		e.Where.Port == nil || *e.Where.Port != 2300 || e.Where.Reach != settings.ReachAnywhere {
		t.Errorf("Everything is kept as %+v, on %v", e.Where, e.On)
	}
}

// A kakel connects through a relay picked from its list, with the code
// typed, and offers that relay again next time.
func TestAWindowConnectsThroughARelayOnTheList(t *testing.T) {
	a, _ := agentApp(t)
	dir := t.TempDir()
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	b, keyFile := clientOf(t, a)
	b.settings = mustSettings(t)
	if err := a.stopServing(); err != nil {
		t.Fatal(err)
	}
	a.handle(StartServing{NoPort: true, Relay: true, Pick: RelayPick{URL: testRelay(t)}})
	t.Cleanup(func() { _ = a.stopServing() })
	waitFor(t, a, "the relay to have it", func() bool { return a.st.Serving.Reached })
	link, err := relay.ParseLink(a.st.Serving.Link)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := b.settings.KeepRelay(link.Relay.String(), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.connectWindow(ConnectWindow{Relay: RelayPick{ID: "r99"}, Code: link.Code}); err == nil {
		t.Fatal("connected through a relay not on the list")
	}
	b.handle(ConnectWindow{Relay: RelayPick{ID: kept.ID}, Code: strings.ToLower(link.Code), KeyFile: keyFile})
	pumpBoth(t, a, b, "the question about the host key", func() bool { return len(b.st.Asks) > 0 })
	b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true})
	pumpBoth(t, a, b, "a terminal on the window", func() bool { return oneShell(b) })
	if r, ok := b.settings.ConnectRelay(); !ok || r.ID != kept.ID {
		t.Errorf("connecting is offered %+v next time", r)
	}
	if len(b.settings.Relays()) != 1 {
		t.Errorf("the relay is on the list %d times", len(b.settings.Relays()))
	}
}
