package app

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/screen"
)

// freshApp is the program side of a fresh computer: a home of its own
// with no SSH key in it, and no vault.
func freshApp(t *testing.T) (a *app, home string) {
	t.Helper()
	home = testhome.New(t)
	t.Setenv("SSH_AUTH_SOCK", "")
	w := gunimtest.New(t, geom.Sz(400, 300), nil)
	a = newApp(w.Client(), screen.NewShells())
	ctx, cancel := context.WithCancel(t.Context())
	a.ctx = ctx
	t.Cleanup(cancel)
	a.secretsAt = filepath.Join(home, "secrets.json")
	a.networkAt = netTemp(t)
	return a, home
}

// answerNewKey answers the question that starts the secrets on a key
// kakel makes, with pass typed twice.
func answerNewKey(t *testing.T, a *app, pass string) {
	t.Helper()
	answer(t, a, "No secrets yet", true, pass, pass)
}

// opensWith checks there is a key at path that pass unlocks, and only
// pass.
func opensWith(t *testing.T, path, pass string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ssh.ParsePrivateKey(b); err == nil {
		t.Fatalf("%s opens with no passphrase", path)
	}
	if _, err := ssh.ParsePrivateKeyWithPassphrase(b, []byte(pass)); err != nil {
		t.Fatalf("%s doesn't open with its passphrase: %v", path, err)
	}
	if _, err := os.Stat(path + ".pub"); err != nil {
		t.Fatal(err)
	}
}

// With no SSH key here, the secrets start on a key kakel makes, with a
// passphrase typed twice. Where it went is said, so the Window Log
// has it.
func TestTheSecretsStartOnAKeyKakelMakesWhenThereIsNone(t *testing.T) {
	a, home := freshApp(t)
	a.handle(ShowSecrets{})
	waitFor(t, a, "the question", func() bool { return len(a.st.Asks) > 0 })
	want := filepath.Join(home, ".ssh", vaultKeyName)
	if q := a.st.Asks[0]; !strings.Contains(q.Text, want) || len(q.Prompts) != 2 {
		t.Fatalf("the question doesn't say where the key goes: %+v", q)
	}
	// No passphrase, and two that differ, are asked again with why.
	answer(t, a, "No secrets yet", true, "", "")
	waitFor(t, a, "the question again", func() bool { return len(a.st.Asks) > 0 })
	if a.st.Asks[0].Problem == "" {
		t.Fatal("an empty passphrase was asked again with no reason")
	}
	answer(t, a, "No secrets yet", true, "one", "two")
	waitFor(t, a, "the question again", func() bool { return len(a.st.Asks) > 0 })
	if !strings.Contains(a.st.Asks[0].Problem, "not the same") {
		t.Fatalf("the problem is %q", a.st.Asks[0].Problem)
	}
	answerNewKey(t, a, "fresh-passphrase")
	waitFor(t, a, "the secrets pane", func() bool { return a.kindOfPane(a.st.Focus) == KindSecrets })
	s := a.st.Secrets
	if !s.Exists || !s.Open || len(s.Keys) != 1 || s.Keys[0].Name != want {
		t.Fatalf("started, the secrets read %+v", s)
	}
	opensWith(t, want, "fresh-passphrase")
	said := false
	for _, n := range a.st.Notices {
		if n.Kind == NoticeWorked && strings.Contains(n.Body, want) && strings.Contains(n.Title, "SSH key") {
			said = true
		}
	}
	if !said {
		t.Fatalf("nothing said where the key went: %+v", a.st.Notices)
	}
}

// A key made for the secrets never goes where a file already is, private
// half or public.
func TestAKeyMadeForTheSecretsWritesOverNothing(t *testing.T) {
	a, home := freshApp(t)
	dir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(dir, vaultKeyName)
	second := first + "_2"
	for path, body := range map[string]string{first: "not a key\n", second + ".pub": "a public half alone\n"} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a.handle(ShowSecrets{})
	answerNewKey(t, a, "pass")
	waitFor(t, a, "the secrets pane", func() bool { return a.kindOfPane(a.st.Focus) == KindSecrets })
	opensWith(t, first+"_3", "pass")
	if b, _ := os.ReadFile(first); string(b) != "not a key\n" {
		t.Fatalf("%s was written over: %q", first, b)
	}
	if b, _ := os.ReadFile(second + ".pub"); string(b) != "a public half alone\n" {
		t.Fatalf("%s.pub was written over: %q", second, b)
	}
	if _, err := os.Stat(second); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a private half went beside a public one that was there: %v", err)
	}
}

// Every admin lost, a fresh computer with no SSH key recovers the
// network with the code: the secrets start on a key kakel makes, and
// keep the new admin key.
func TestANetworkIsRecoveredOnAComputerWithNoSSHKey(t *testing.T) {
	l := startNetLaptop(t)
	a, home := freshApp(t)
	a.handle(NetworkRecover{Relay: l.addr, Fingerprint: relay.Fingerprint(l.srv.Pin()), Code: l.code.String()})
	waitFor(t, a, "the relay's copy", func() bool { return a.st.Network.Recover.Ready || a.st.Network.Problem != "" })
	a.handle(NetworkRecoverGo{})
	waitFor(t, a, "the list", func() bool { return len(a.st.Asks) > 0 })
	a.handle(asIs(a.st.Asks[0], "", nil, nil))
	answerNewKey(t, a, "recover-pass")
	waitFor(t, a, "the recovery", func() bool { return a.st.Network.In })
	if !a.st.Network.Admin || a.net.info.AdminItem == "" {
		t.Fatalf("recovered, this kakel holds no admin key: %+v", a.st.Network)
	}
	if a.st.Network.Name != "Home" {
		t.Fatalf("recovered, the network is called %q", a.st.Network.Name)
	}
	if _, err := a.secrets.Secret(a.net.info.AdminItem); err != nil {
		t.Fatal(err)
	}
	opensWith(t, filepath.Join(home, ".ssh", vaultKeyName), "recover-pass")
}

// Joining as a laptop keeps an admin key in the secrets, so it starts
// them on a key kakel makes too.
func TestAComputerWithNoSSHKeyJoins(t *testing.T) {
	l := startNetLaptop(t)
	a, _ := freshApp(t)
	a.handle(NetworkJoin{Invite: l.invite(t, network.RoleAdmin).Link})
	answerNewKey(t, a, "join-pass")
	waitFor(t, a, "the join", func() bool { return a.st.Network.Joining })
	if a.net.info.AdminItem == "" {
		t.Fatal("the join made no admin key")
	}
}

// Creating a network keeps its admin key in the secrets, so it starts
// them on a key kakel makes too.
func TestAComputerWithNoSSHKeyCreatesANetwork(t *testing.T) {
	was := keyseal.Off
	keyseal.Off = true
	t.Cleanup(func() { keyseal.Off = was })
	dir := testhome.Dir(t)
	claim, err := relay.NewNetworkClaim(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := relay.NewNetworkServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close() })
	a, _ := freshApp(t)
	a.handle(NetworkCreate{Name: "Home", Relay: ln.Addr().String(), Fingerprint: relay.Fingerprint(s.Pin()), Claim: claim})
	answerNewKey(t, a, "create-pass")
	waitFor(t, a, "the network made", func() bool { return a.st.Network.In })
	if !a.st.Network.Admin || a.net.info.AdminItem == "" {
		t.Fatalf("made, this kakel holds no admin key: %+v", a.st.Network)
	}
}
