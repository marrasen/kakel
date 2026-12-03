package app

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// shareApp is an app with settings and its own serving files, and a key
// for a person known to its shares only.
func shareApp(t *testing.T) (*app, ssh.Signer) {
	t.Helper()
	a, _ := agentApp(t)
	set, err := settings.Load(t.TempDir() + "/settings.json")
	if err != nil {
		t.Fatal(err)
	}
	a.settings = set
	dir := t.TempDir()
	a.serving.hostKey, a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.stopSharesServer() })
	return a, signer
}

// A share on a port lets its person in, to the panes of the window it
// picks only; the remote-access file is never written, and Disconnect
// puts them out.
func TestASavedShareLetsItsPersonIntoItsWindow(t *testing.T) {
	a, bob := shareApp(t)
	a.handle(AddShare{Name: "Pairing with Bob"})
	shares := a.settings.Shares()
	id := shares[len(shares)-1].ID
	a.handle(AddPerson{Text: authorizedLine(bob.PublicKey(), "bob"), Share: id})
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
	if _, err := os.Stat(a.serving.allowed); err == nil {
		t.Fatal("adding a share's person wrote authorized_keys")
	}
	var w *serve.Window
	var err error
	asAgent(t, a, func() {
		w, err = serve.Dial(t.Context(), serve.DialConfig{Addr: run.addr, Keys: []ssh.Signer{bob}, HostKey: ssh.InsecureIgnoreHostKey()})
	})
	if err != nil {
		t.Fatalf("Bob could not get in: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	waitFor(t, a, "Bob in the share", func() bool {
		for _, sh := range a.st.Sharing.Shares {
			if sh.ID == id && len(sh.In) == 1 {
				return true
			}
		}
		return false
	})
	<-w.Listed()
	if !w.WatchOnly() {
		t.Error("a share that watches let Bob type")
	}
	var guest string
	for _, sh := range a.st.Sharing.Shares {
		if sh.ID == id {
			guest = sh.In[0].ID
		}
	}
	a.handle(KickGuest{ID: guest})
	waitFor(t, a, "Bob put out", func() bool { return len(a.shares.clients) == 0 })

	a.handle(TurnShare{ID: id, On: false})
	if a.shares.server != nil {
		t.Error("the shares' server runs with no share on")
	}
}

// Remember adds a guest to the one share's people, never to remote
// access.
func TestRememberKeepsAGuestToItsShare(t *testing.T) {
	a, bob := shareApp(t)
	a.handle(AddShare{Name: "Demo"})
	shares := a.settings.Shares()
	id := shares[len(shares)-1].ID
	if err := a.rememberGuest(id, bob.PublicKey(), "Bob from 10.0.0.2"); err != nil {
		t.Fatal(err)
	}
	sh, _ := a.settings.Share(id)
	if !slices.Contains(sh.Who.People, serve.Fingerprint(bob.PublicKey())) {
		t.Errorf("the share's people are %v", sh.Who.People)
	}
	if _, err := os.Stat(a.serving.allowed); err == nil {
		t.Error("remembering a guest wrote authorized_keys")
	}
	a.showServing()
	i := slices.IndexFunc(a.st.Sharing.People, func(p Person) bool { return p.Fingerprint == serve.Fingerprint(bob.PublicKey()) })
	if i < 0 || a.st.Sharing.People[i].Remote || !slices.Equal(a.st.Sharing.People[i].Shares, []string{id}) {
		t.Errorf("the people are %+v", a.st.Sharing.People)
	}
}

// A one-time link is the relay and code, then the share and the secret,
// and reads back.
func TestAShareLinkReadsBack(t *testing.T) {
	l, err := relay.ParseLink("https://relay.example.com/k/abcdefghijklmnopqrstuv#ABCD-EFGH")
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := serve.ParseLinkSecret(strings.Repeat("A", 43))
	text := shareKeyLink(l, "s2", secret)
	back, id, s, ok := parseShareKeyLink(text)
	if !ok || id != "s2" || back.String() != l.String() || s.String() != secret.String() {
		t.Fatalf("%q read back as %v %q %v %v", text, back, id, s, ok)
	}
	if _, _, _, ok := parseShareKeyLink(l.String()); ok {
		t.Error("a plain relay link read as a share link")
	}
}
