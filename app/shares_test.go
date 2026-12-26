package app

import (
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/internal/testport"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// shareApp is an app with settings and its own serving files, and a key
// for a person known to its shares only.
func shareApp(t *testing.T) (*app, ssh.Signer) {
	t.Helper()
	a, _ := agentApp(t)
	set, err := settings.Load(testhome.Dir(t) + "/settings.json")
	if err != nil {
		t.Fatal(err)
	}
	a.settings = set
	dir := testhome.Dir(t)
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

// Add Key… on the Remote access page gives the key remote access: it is
// written to authorized_keys, and a server on lets it in at once. Taking
// its remote access away takes it out of authorized_keys again, and
// hangs up on it.
func TestAddingAKeyToRemoteAccessLetsItIn(t *testing.T) {
	a, bob := shareApp(t)
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	owner, _ := ssh.NewSignerFromKey(priv)
	if _, err := serve.Allow(a.serving.allowed, authorizedLine(owner.PublicKey(), "owner")); err != nil {
		t.Fatal(err)
	}
	a.handle(StartServing{Port: strconv.Itoa(testport.TCP(t))})
	if a.serving.server == nil {
		t.Fatalf("remote access did not start: %+v", a.st.Notices)
	}
	t.Cleanup(func() { _ = a.stopServing() })
	a.handle(AddPerson{Text: authorizedLine(bob.PublicKey(), "bob@laptop"), Share: settings.EverythingID})
	fp := serve.Fingerprint(bob.PublicKey())
	allowed, _, err := a.servingAllowed()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := allowed.Who(bob.PublicKey()); !ok {
		t.Fatalf("the key is not in authorized_keys; notices %+v", a.st.Notices)
	}
	if raw, err := os.ReadFile(filepath.Join(filepath.Dir(a.serving.allowed), PeopleFile)); err == nil && strings.Contains(string(raw), "bob@laptop") {
		t.Errorf("the key went to the people file as well: %q", raw)
	}
	i := slices.IndexFunc(a.st.Sharing.People, func(p Person) bool { return p.Fingerprint == fp })
	if i < 0 || !a.st.Sharing.People[i].Remote {
		t.Fatalf("the people are %+v", a.st.Sharing.People)
	}
	var w *serve.Window
	asAgent(t, a, func() {
		w, err = serve.Dial(t.Context(), serve.DialConfig{Addr: a.serving.server.Addr(), Keys: []ssh.Signer{bob}, HostKey: ssh.InsecureIgnoreHostKey()})
	})
	if err != nil {
		t.Fatalf("the key added could not connect: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	waitFor(t, a, "bob connected", func() bool { return len(a.serving.clients) == 1 })

	// Added again: kakel says it has it already.
	a.handle(AddPerson{Text: authorizedLine(bob.PublicKey(), "bob@laptop"), Share: settings.EverythingID})

	a.handle(SetPersonRemote{Fingerprint: fp})
	allowed, _, _ = a.servingAllowed()
	if _, ok := allowed.Who(bob.PublicKey()); ok {
		t.Error("the key is still in authorized_keys")
	}
	waitFor(t, a, "bob hung up on", func() bool { return len(a.serving.clients) == 0 })
}

// A key known only to a share, added on the Remote access page, moves to
// authorized_keys rather than being refused as known.
func TestAddingAKnownPersonToRemoteAccessGivesItRemoteAccess(t *testing.T) {
	a, bob := shareApp(t)
	a.handle(AddPerson{Text: authorizedLine(bob.PublicKey(), "bob")})
	a.handle(AddPerson{Text: authorizedLine(bob.PublicKey(), "bob"), Share: settings.EverythingID})
	allowed, _, err := a.servingAllowed()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := allowed.Who(bob.PublicKey()); !ok {
		t.Fatalf("the key is not in authorized_keys; notices %+v", a.st.Notices)
	}
	a.showServing()
	if n := len(a.st.Sharing.People); n != 1 {
		t.Errorf("%d people, want 1: %+v", n, a.st.Sharing.People)
	}
}

// portShare adds a share called name on a port of its own, with person
// among its people, giving the first pane's window, and turns it on.
func portShare(t *testing.T, a *app, name string, person ssh.Signer) string {
	t.Helper()
	a.handle(AddShare{Name: name})
	shares := a.settings.Shares()
	id := shares[len(shares)-1].ID
	a.handle(AddPerson{Text: authorizedLine(person.PublicKey(), name), Share: id})
	port := 0
	win, _ := a.paneWin(a.st.Panes[0].ID)
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) {
		sh.Where = settings.ShareWhere{OnPort: true, Port: &port, Reach: settings.ReachAnywhere}
		sh.Who = settings.ShareWho{People: sh.Who.People}
		sh.What.Items = []settings.ShareItem{{Kind: settings.ItemWindow, ID: itoa(win)}}
	}})
	a.handle(TurnShare{ID: id, On: true})
	if a.shares.runs[id] == nil || a.shares.runs[id].addr == "" {
		t.Fatalf("share %s did not start: %+v", name, a.st.Notices)
	}
	return id
}

// dialShare signs in at addr as key, naming user.
func dialShare(t *testing.T, a *app, addr, user string, key ssh.Signer) (*serve.Window, error) {
	t.Helper()
	var w *serve.Window
	var err error
	asAgent(t, a, func() {
		w, err = serve.Dial(t.Context(), serve.DialConfig{Addr: addr, User: user, Keys: []ssh.Signer{key}, HostKey: ssh.InsecureIgnoreHostKey()})
	})
	if err == nil {
		t.Cleanup(func() { _ = w.Close() })
	}
	return w, err
}

// newSigner is a new key.
func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// One share's port lets in that share's people and nobody else's, by
// naming the other share or not.
func TestOneSharesPortLetsInNoOtherSharesPeople(t *testing.T) {
	a, bob := shareApp(t)
	anna := newSigner(t)
	idA := portShare(t, a, "A", anna)
	idB := portShare(t, a, "B", bob)
	addrA := a.shares.runs[idA].addr
	if _, err := dialShare(t, a, addrA, serve.ShareUser(idB), bob); err == nil {
		t.Errorf("Bob, of share B only, got into B through A's port %s", addrA)
	}
	if _, err := dialShare(t, a, addrA, "", bob); err == nil {
		t.Errorf("Bob, of share B only, got in through A's port without naming a share")
	}
	if _, err := dialShare(t, a, a.shares.runs[idB].addr, "", bob); err != nil {
		t.Errorf("Bob could not get in through B's own port: %v", err)
	}
	if _, err := dialShare(t, a, addrA, "", anna); err != nil {
		t.Errorf("Anna could not get in through A's own port: %v", err)
	}
}

// Taken out of a share's People, a person in it now is sent away at
// once. Disconnected while still among them, they may come back.
func TestAPersonTakenOutOfAShareIsSentAway(t *testing.T) {
	a, bob := shareApp(t)
	id := portShare(t, a, "Pairing", bob)
	addr := a.shares.runs[id].addr
	if _, err := dialShare(t, a, addr, "", bob); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "Bob in", func() bool { return len(a.shares.clients) == 1 })
	a.handle(KickGuest{ID: a.shares.ids[a.shares.clients[0]]})
	waitFor(t, a, "Bob disconnected", func() bool { return len(a.shares.clients) == 0 })
	if _, err := dialShare(t, a, addr, "", bob); err != nil {
		t.Fatalf("Bob, still among the share's people, could not come back: %v", err)
	}
	waitFor(t, a, "Bob back", func() bool { return len(a.shares.clients) == 1 })
	a.handle(SetPersonIn{Fingerprint: serve.Fingerprint(bob.PublicKey()), Share: id})
	waitFor(t, a, "Bob sent away", func() bool { return len(a.shares.clients) == 0 })
	if _, err := dialShare(t, a, addr, "", bob); err == nil {
		t.Error("Bob got in after being taken out of the share's people")
	}
}

// Narrowing how a share is reached sends away whoever came in the way
// that closed: the port unticked, or listening on this machine only.
func TestNarrowingAShareSendsAwayThoseInByTheWayClosed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		narrow func(*settings.Share)
	}{
		{"port unticked", func(sh *settings.Share) { sh.Where.OnPort = false; sh.Where.OnRelay, sh.Where.Relay = true, "r1" }},
		{"this machine only", func(sh *settings.Share) { sh.Where.Reach = settings.ReachHere }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, bob := shareApp(t)
			if _, err := a.settings.KeepRelay("https://127.0.0.1:1/k/abcdefghijklmnopqrstuv", ""); err != nil {
				t.Fatal(err)
			}
			r, _ := a.settings.DefaultRelay()
			id := portShare(t, a, "Pairing", bob)
			if _, err := dialShare(t, a, a.shares.runs[id].addr, "", bob); err != nil {
				t.Fatal(err)
			}
			waitFor(t, a, "Bob in", func() bool { return len(a.shares.clients) == 1 })
			a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) {
				tc.narrow(sh)
				if sh.Where.OnRelay {
					sh.Where.Relay = r.ID
				}
			}})
			if sh, _ := a.settings.Share(id); !sh.On {
				t.Fatalf("the share went off: %+v", a.st.Notices)
			}
			waitFor(t, a, "Bob sent away", func() bool { return len(a.shares.clients) == 0 })
		})
	}
}

// A change that narrows nothing, as a share's port listening on all
// networks where it was this machine only, keeps whoever is in.
func TestWideningAShareKeepsThoseIn(t *testing.T) {
	a, bob := shareApp(t)
	id := portShare(t, a, "Pairing", bob)
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) { sh.Where.Reach = settings.ReachHere }})
	if _, err := dialShare(t, a, a.shares.runs[id].addr, "", bob); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "Bob in", func() bool { return len(a.shares.clients) == 1 })
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) { sh.Where.Reach = settings.ReachAnywhere }})
	drainApp(a, func() bool { return false })
	if len(a.shares.clients) != 1 {
		t.Error("widening the share sent Bob away")
	}
}

// As kakel starts, every share that was on is served again: one that
// gave a window from no layout too, which is not open now, and nothing
// says it is off.
func TestAtStartEveryShareIsOnAgain(t *testing.T) {
	a, bob := shareApp(t)
	picked := portShare(t, a, "Pairing", bob)
	folders := portShare(t, a, "Folders", newSigner(t))
	a.handle(EditShare{ID: folders, Edit: func(sh *settings.Share) {
		sh.What.Items = []settings.ShareItem{{Kind: settings.ItemFolder, Path: testhome.Dir(t)}}
	}})
	// As the last run closed: the shares on, then kakel gone.
	a.stopSharesServer()
	a.shares.runs = nil
	a.st.Notices = nil
	a.startShares()
	if a.shares.runs[folders] == nil || a.shares.runs[picked] == nil {
		t.Errorf("the shares were not served again: %+v", a.st.Notices)
	}
	sh, _ := a.settings.Share(picked)
	if !sh.On || !sh.What.Items[0].Gone {
		t.Errorf("the share that gave a window is %+v", sh)
	}
	if notes := a.pickNotes(sh); !notes.Empty || len(notes.Gone) != 1 {
		t.Errorf("its page says %+v", notes)
	}
	if slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Title == "Pairing is off" }) {
		t.Errorf("it was said to be off: %+v", a.st.Notices)
	}
}

// A share's folders reach its people through the share's own port, as
// the share may: read, and not written when it may only look. Nothing
// else on this computer is reached.
func TestASharesFolderReachesItsPeopleThroughItsPort(t *testing.T) {
	a, bob := shareApp(t)
	id := portShare(t, a, "Folders", bob)
	dir := filepath.Join(testhome.Dir(t), "Shared")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) {
		sh.May.Files = settings.FilesLook
		sh.What.Items = append(sh.What.Items, settings.ShareItem{Kind: settings.ItemFolder, Path: dir})
	}})
	w, err := dialShare(t, a, a.shares.runs[id].addr, "", bob)
	if err != nil {
		t.Fatal(err)
	}
	var fs *serve.FileSession
	asAgent(t, a, func() { fs, err = w.Files() })
	if err != nil {
		t.Fatalf("files: %v", err)
	}
	c, err := sftp.NewClientPipe(fs, fs)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	f, err := c.Open("/Shared/a.txt")
	if err != nil {
		t.Fatalf("open the shared file: %v", err)
	}
	b, err := io.ReadAll(f)
	_ = f.Close()
	if err != nil || string(b) != "hello" {
		t.Fatalf("read %q, %v", b, err)
	}
	if _, err := c.OpenFile("/Shared/new.txt", os.O_WRONLY|os.O_CREATE); err == nil {
		t.Error("a share that may only look let a file be made")
	}
	names, err := c.ReadDir("/")
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0].Name() != "Shared" {
		t.Errorf("the top lists %d names, want Shared alone", len(names))
	}
}

// A remote-access guest's row keeps its id as others come and go: when
// somebody listed above leaves just before Disconnect is clicked, the
// click still puts out the guest whose row it was, and only them.
func TestDisconnectFindsARemoteGuestAfterOneAboveLeft(t *testing.T) {
	a, _ := shareApp(t)
	anna := &serve.Client{Name: "anna@laptop", Addr: "10.0.0.1:5000"}
	kim := &serve.Client{Name: "kim@desk", Addr: "10.0.0.2:5000"}
	a.clientCame(anna)
	a.clientCame(kim)
	a.showSharing()
	var row string
	for _, sh := range a.st.Sharing.Shares {
		if sh.ID != settings.EverythingID {
			continue
		}
		for _, g := range sh.In {
			if g.Name == kim.Name {
				row = g.ID
			}
		}
	}
	if row == "" {
		t.Fatal("kim has no row under remote access")
	}
	// anna, listed above, leaves; the pane has not been shown again.
	a.clientWent(anna, nil)
	if err := a.kickGuest(row); err != nil {
		t.Fatalf("Disconnect on kim's row after anna left: %v", err)
	}
	a.showSharing()
	for _, sh := range a.st.Sharing.Shares {
		for _, g := range sh.In {
			if g.ID == row && g.Name != kim.Name {
				t.Fatalf("kim's row id %q now names %q", row, g.Name)
			}
		}
	}
}

// A settings file an older kakel wrote names remote access "Everything":
// the Sharing pane shows it as Remote access all the same.
func TestRemoteAccessSavedAsEverythingShowsByItsName(t *testing.T) {
	a, _ := shareApp(t)
	if err := a.settings.EditShare(settings.EverythingID, func(sh *settings.Share) { sh.Name = "Everything" }); err != nil {
		t.Fatal(err)
	}
	if sh, _ := a.settings.Share(settings.EverythingID); sh.Name != "Everything" {
		t.Fatalf("the saved name is %q", sh.Name)
	}
	a.showSharing()
	for _, sh := range a.st.Sharing.Shares {
		if sh.ID == settings.EverythingID {
			if sh.Name != settings.EverythingName {
				t.Errorf("remote access shows as %q", sh.Name)
			}
			return
		}
	}
	t.Fatal("the Sharing pane lists no remote access")
}

// shareKeyLink is a one-time link to share id as kakel wrote it before
// links opened at relay/s/: the relay and the code it is reached by,
// then the share and the link's secret.
func shareKeyLink(l relay.Link, id string, secret serve.LinkSecret) string {
	return l.String() + "/" + id + "/" + secret.String()
}

// Off is a pause for a saved share too: whoever is in is put out, and
// the name, where, who, what, what they may do, the code, the port and
// the people all stay, so on again lets the same person back in.
func TestOffIsAPauseForASavedShare(t *testing.T) {
	a, bob := shareApp(t)
	a.handle(AddShare{Name: "Pairing with Bob"})
	shares := a.settings.Shares()
	id := shares[len(shares)-1].ID
	a.handle(AddPerson{Text: authorizedLine(bob.PublicKey(), "bob"), Share: id})
	// The share listens on it, stops and listens on it again: a port the
	// system hands out to nobody by itself meanwhile.
	port := testport.TCP(t)
	win, _ := a.paneWin(a.st.Panes[0].ID)
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) {
		sh.Where = settings.ShareWhere{OnPort: true, Port: &port, Reach: settings.ReachHere}
		sh.Who = settings.ShareWho{People: sh.Who.People}
		sh.What.Items = []settings.ShareItem{{Kind: settings.ItemWindow, ID: itoa(win)}}
		sh.May = settings.ShareMay{Type: true}
		sh.AwayMinutes = 5
	}})
	code, err := a.keptShareCode(id)
	if err != nil {
		t.Fatal(err)
	}
	a.handle(TurnShare{ID: id, On: true})
	before, _ := a.settings.Share(id)
	in := func() *serve.Window {
		t.Helper()
		run := a.shares.runs[id]
		if run == nil || run.addr == "" {
			t.Fatalf("the share is not on: notices %+v", a.st.Notices)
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
		waitFor(t, a, "Bob in the share", func() bool { return len(a.shares.clients) == 1 })
		return w
	}
	in()

	a.handle(TurnShare{ID: id, On: false})
	waitFor(t, a, "Bob put out", func() bool { return len(a.shares.clients) == 0 })
	after, _ := a.settings.Share(id)
	before.On = false
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("turned off, the share changed:\nwas %+v\nnow %+v", before, after)
	}
	if got := a.shareCodeOf(id); got != code {
		t.Fatalf("turned off, the code went from %+v to %+v", code, got)
	}

	a.handle(TurnShare{ID: id, On: true})
	again, _ := a.settings.Share(id)
	before.On = true
	if !reflect.DeepEqual(again, before) {
		t.Fatalf("on again, the share changed:\nwas %+v\nnow %+v", before, again)
	}
	if got := a.shareCodeOf(id); got != code {
		t.Fatalf("on again, the code went from %+v to %+v", code, got)
	}
	if run := a.shares.runs[id]; run == nil || !strings.HasSuffix(run.addr, ":"+strconv.Itoa(port)) {
		t.Fatalf("on again, the share is at %+v, not port %d", run, port)
	}
	in()
	a.handle(TurnShare{ID: id, On: false})
}
