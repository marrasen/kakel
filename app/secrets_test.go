package app

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/screen"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/internal/filelock"
	"github.com/marrasen/kakel/internal/sessiontest"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/secrets"
)

// secretsApp is the program side with a home of its own, holding an
// ed25519 key at ~/.ssh/id_ed25519 and no vault yet.
func secretsApp(t *testing.T) (a *app, keyFile string) {
	t.Helper()
	home := testhome.New(t)
	t.Setenv("SSH_AUTH_SOCK", "")
	keyFile = filepath.Join(home, ".ssh", "id_ed25519")
	writeKey(t, keyFile)
	w := gunimtest.New(t, geom.Sz(400, 300), nil)
	a = newApp(w.Client(), screen.NewShells())
	a.ctx = t.Context()
	a.secretsAt = filepath.Join(home, "secrets.json")
	return a, keyFile
}

// answer answers the question waiting, once there is one.
func answer(t *testing.T, a *app, title string, yes bool, answers ...string) {
	t.Helper()
	waitFor(t, a, "the question "+title, func() bool { return len(a.st.Asks) > 0 })
	q := a.st.Asks[0]
	if q.Title != title {
		t.Fatalf("the question is %q, want %q", q.Title, title)
	}
	a.handle(AskAnswered{ID: q.ID, Yes: yes, Answers: answers})
}

// startVault starts the secrets on the key, as the user would.
func startVault(t *testing.T, a *app) {
	t.Helper()
	a.handle(ShowSecrets{})
	answer(t, a, "No secrets yet", true)
	waitFor(t, a, "the secrets pane", func() bool { return a.kindOfPane(a.st.Focus) == KindSecrets })
}

// A list read while another kakel held the secrets too long is what was read
// before: it is read again by itself once they are free, with no pane asking.
func TestAListReadAsTheSecretsWereBusyIsReadAgainOnceTheyAreFree(t *testing.T) {
	a, keyFile := secretsApp(t)
	startVault(t, a)
	// No pane looks at the files each second.
	a.handle(ClosePane{Pane: a.st.Focus})
	waitFor(t, a, "the pane closed", func() bool {
		return !a.vaultRead.running && !slices.ContainsFunc(a.st.Panes, func(p Pane) bool { return p.Kind == KindSecrets })
	})
	raw, err := os.ReadFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	other, err := secrets.Open(a.secretsAt)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Unlock([]ssh.Signer{key}); err != nil {
		t.Fatal(err)
	}
	// Another kakel on the same secrets adds one, and then holds them.
	if _, err := other.Put(secrets.Item{Name: "Pool", Kind: secrets.Password}, "p"); err != nil {
		t.Fatal(err)
	}
	wasWait, wasAgain := secrets.LockWait, vaultReadAgain
	secrets.LockWait, vaultReadAgain = 50*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { secrets.LockWait, vaultReadAgain = wasWait, wasAgain })
	lock, err := os.OpenFile(filepath.Join(filepath.Dir(a.secretsAt), "."+filepath.Base(a.secretsAt)+".lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	if ok, err := filelock.Try(lock); !ok || err != nil {
		t.Skipf("no locks on this disk: %v", err)
	}
	a.readVault(a.secrets)
	waitFor(t, a, "the read while the secrets are held", func() bool { return !a.vaultRead.running && a.vaultRead.soon })
	if hasItem(a, "Pool") {
		t.Fatal("Pool is listed while the other kakel held the secrets")
	}
	_ = filelock.Unlock(lock)
	waitFor(t, a, "Pool listed once the secrets are free", func() bool { return hasItem(a, "Pool") })
}

func TestTheSecretsStartOnTheUsualKey(t *testing.T) {
	a, keyFile := secretsApp(t)
	startVault(t, a)
	s := a.st.Secrets
	if !s.Exists || !s.Open || len(s.Keys) != 1 || s.Keys[0].Name != keyFile {
		t.Fatalf("started, the secrets read %+v", s)
	}
}

func TestASecretIsKeptAndOnlyItsNameIsShown(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	putNow(t, a, PutSecret{Name: "db", User: "admin", Kind: secrets.Password, Value: "hunter2"})
	items := a.st.Secrets.Items
	if len(items) != 1 || items[0].Name != "db" || items[0].User != "admin" {
		t.Fatalf("kept, the items are %+v", items)
	}
	if strings.Contains(strings.Join([]string{items[0].ID, items[0].Name, items[0].User, items[0].File, string(items[0].Kind)}, " "), "hunter2") {
		t.Fatal("the window was sent the secret itself")
	}
	id := items[0].ID

	a.handle(CopySecret{ID: id})
	n := a.st.Notices[len(a.st.Notices)-1]
	if n.Clipboard != "hunter2" || !n.Forget || strings.Contains(n.Title+n.Body, "hunter2") {
		t.Fatalf("copying said %+v", n)
	}
	// And it reaches the window in front, which is what puts it on the
	// clipboard: a window shows only the notices meant for it.
	if got := a.stateFor(a.cur, a.st).Notices; len(got) == 0 || got[len(got)-1].Clipboard != "hunter2" {
		t.Fatalf("the window in front was shown %+v", got)
	}

	putNow(t, a, PutSecret{ID: id, Name: "database", User: "admin", Kind: secrets.Password})
	if got := a.st.Secrets.Items; len(got) != 1 || got[0].Name != "database" || got[0].ID != id {
		t.Fatalf("renamed, the items are %+v", got)
	}
	a.handle(RevealSecret{ID: id})
	waitFor(t, a, "the secret shown", func() bool { return len(a.st.Asks) == 1 })
	if q := a.st.Asks[0]; q.Title != "database" || q.Text != "hunter2" || !q.Plain {
		t.Fatalf("shown, the dialog is %+v; renaming should keep the value", q)
	}
	a.handle(AskAnswered{ID: a.st.Asks[0].ID, Yes: true})

	a.handle(RemoveSecret{ID: id})
	if got := a.st.Secrets.Items; len(got) != 0 {
		t.Fatalf("removed, the items are %+v", got)
	}
}

func TestASecretIsTypedIntoTheTerminalUsedLast(t *testing.T) {
	a, _ := secretsApp(t)
	sess := sessiontest.New()
	quiet := screen.Hooks{Output: func() {}, Title: func(string) {}, Exit: func() {}, Clipboard: func(string) {}}
	a.next++ // the pane takes a number, as the program's own do
	a.addPane(Pane{ID: "p1", Title: "Terminal 1"}, screen.Open(sess, a.palette, quiet), Placement{})
	t.Cleanup(func() { a.remove("p1") })
	a.lastTerminal = "p1"
	startVault(t, a)
	putNow(t, a, PutSecret{Name: "db", Kind: secrets.Password, Value: "hunter2"})
	a.handle(TypeSecret{ID: a.st.Secrets.Items[0].ID})
	waitFor(t, a, "the secret typed", func() bool { return sess.Sent() == "hunter2" })
	if a.st.Focus != "p1" {
		t.Fatalf("typed, the focus is on %q, want the terminal", a.st.Focus)
	}
	// The pane says which terminal Type types into.
	if id, title := a.typeTarget(); id != "p1" || title != "Terminal 1" {
		t.Fatalf("Type types into %q, called %q", id, title)
	}
	// On a kakel removed from the network, there is nothing to type into (#475).
	a.removedFrom["p1"] = "robin-desktop was removed from Home."
	if id, title := a.typeTarget(); id != "" || title != "" {
		t.Errorf("Type types into %q, called %q, on a kakel removed", id, title)
	}
}

// Edit sends the window that asked the secret with its value, once,
// and lets go of the value when the form is open.
func TestEditingASecretSendsItsValue(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	putNow(t, a, PutSecret{Name: "db", Kind: secrets.Password, Value: "hunter2"})
	a.handle(EditSecret{ID: a.st.Secrets.Items[0].ID})
	waitFor(t, a, "the secret sent", func() bool { return len(a.secretEditing) == 1 })
	e := a.secretEditing[0]
	if e.Value != "hunter2" || e.Item.Name != "db" {
		t.Fatalf("sent to change: %+v", e)
	}
	a.handle(SecretEditShown{Seq: e.Seq})
	if len(a.secretEditing) != 0 {
		t.Fatal("the value was kept after the form opened")
	}
}

func TestLockedSecretsShowNoNames(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	putNow(t, a, PutSecret{Name: "db", Kind: secrets.Password, Value: "hunter2"})
	a.handle(LockSecrets{})
	if s := a.st.Secrets; s.Open || len(s.Items) != 0 || len(s.Keys) != 0 {
		t.Fatalf("locked, the secrets read %+v", s)
	}
	// Locking forgot the key; it has no passphrase, so unlocking reads
	// it again and asks nothing.
	a.handle(UnlockSecrets{})
	waitFor(t, a, "the secrets open", func() bool { return a.st.Secrets.Open })
	if s := a.st.Secrets; len(s.Items) != 1 {
		t.Fatalf("unlocked, the secrets read %+v", s)
	}
}

func TestAPassphraseOpensTheSecretsWhenTheirKeyIsGone(t *testing.T) {
	a, keyFile := secretsApp(t)
	startVault(t, a)
	putNow(t, a, PutSecret{Name: "db", Kind: secrets.Password, Value: "hunter2"})
	if err := a.secrets.AddPassphrase("correct horse"); err != nil {
		t.Fatal(err)
	}
	a.handle(LockSecrets{})
	a.ring.Lock()
	if err := os.Rename(keyFile, keyFile+".gone"); err != nil {
		t.Fatal(err)
	}
	a.handle(UnlockSecrets{})
	answer(t, a, "Unlock your secrets", true, "wrong horse")
	waitFor(t, a, "a second try", func() bool { return len(a.st.Asks) > 0 })
	if !strings.Contains(a.st.Asks[0].Problem, "didn't open") {
		t.Fatalf("after a wrong passphrase, the question says %q", a.st.Asks[0].Problem)
	}
	answer(t, a, "Unlock your secrets", true, "correct horse")
	waitFor(t, a, "the secrets open", func() bool { return a.st.Secrets.Open })
	if len(a.st.Secrets.Items) != 1 {
		t.Fatalf("opened by passphrase, the items are %+v", a.st.Secrets.Items)
	}
}

// writeKey writes a new ed25519 key, with no passphrase, at path.
func writeKey(t *testing.T, path string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".pub", ssh.MarshalAuthorizedKey(sshPub), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestASecondKeyOpensTheSecretsAndTheLastStays(t *testing.T) {
	a, keyFile := secretsApp(t)
	startVault(t, a)
	work := filepath.Join(filepath.Dir(keyFile), "work_ed25519")
	writeKey(t, work)
	a.handle(AddSecretsKey{})
	waitFor(t, a, "the question", func() bool { return len(a.st.Asks) > 0 })
	if q := a.st.Asks[0]; len(q.Choose) != 1 || q.Choose[0] != "work_ed25519" {
		t.Fatalf("adding a key offers %+v, want work_ed25519 alone", q.Choose)
	}
	answer(t, a, "Add Secrets Key", true, "work_ed25519")
	waitFor(t, a, "a second key", func() bool { return len(a.st.Secrets.Keys) == 2 })
	first := a.st.Secrets.Keys[0]
	if first.Removing != "Another key on this computer still unlocks the secrets." {
		t.Fatalf("with two keys here, removing one says %q", first.Removing)
	}
	a.handle(RemoveSecretsKey{Fingerprint: first.Fingerprint})
	if keys := a.st.Secrets.Keys; len(keys) != 1 || keys[0].Name != work {
		t.Fatalf("after removing the first, the keys are %+v", keys)
	}
	a.handle(RemoveSecretsKey{Fingerprint: a.st.Secrets.Keys[0].Fingerprint})
	if len(a.st.Secrets.Keys) != 1 {
		t.Fatal("the last key was removed")
	}
}

func TestAPassphraseIsAddedOnce(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	a.handle(AddSecretsPassphrase{Passphrase: "correct horse"})
	waitFor(t, a, "the passphrase", func() bool { return a.st.Secrets.Passphrase })
	if keys := a.st.Secrets.Keys; len(keys) != 2 || !keys[1].Passphrase {
		t.Fatalf("with a passphrase, the ways in are %+v", keys)
	}
	notices := len(a.st.Notices)
	a.handle(AddSecretsPassphrase{Passphrase: "another"})
	if len(a.st.Notices) != notices+1 || !strings.Contains(a.st.Notices[notices].Title, "already") {
		t.Fatalf("a second passphrase said %+v", a.st.Notices[notices:])
	}
}

func TestAKeysSavedPassphraseIsUsedWithoutAsking(t *testing.T) {
	a, keyFile := secretsApp(t)
	startVault(t, a)
	locked := filepath.Join(filepath.Dir(keyFile), "locked_ed25519")
	if _, err := a.secrets.Put(secrets.Item{Name: "locked key", Kind: secrets.Passphrase, File: locked}, "s3cret"); err != nil {
		t.Fatal(err)
	}
	// Closed, with the key that opens them still unlocked, as a
	// connection that used it leaves it: they open without asking.
	// (Lock Secrets forgets that key too, so it asks.)
	a.secrets.Lock()
	got := make(chan string, 1)
	go func() {
		pass, _ := newAsker(a, "").Passphrase(t.Context(), remote.LockedKey{Path: locked})
		got <- pass
	}()
	var pass string
	waitFor(t, a, "the saved passphrase", func() bool {
		select {
		case pass = <-got:
			return true
		default:
			return false
		}
	})
	if pass != "s3cret" || len(a.st.Asks) != 0 {
		t.Fatalf("the passphrase came back %q, with questions %+v", pass, a.st.Asks)
	}
}

func TestSecretsGoOutToACSVFileAndComeBackIn(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	putNow(t, a, PutSecret{Name: "db", User: "admin", Kind: secrets.Password, Value: "hunter2"})
	putNow(t, a, PutSecret{Name: "codes", Kind: secrets.Note, Value: "1234\n5678"})
	a.handle(ExportSecrets{Path: "~/out.csv"})
	at := filepath.Join(os.Getenv("HOME"), "out.csv")
	// Asked first, naming the file, and on Cancel until answered.
	waitFor(t, a, "the question", func() bool { return len(a.st.Asks) == 1 })
	if q := a.st.Asks[0]; q.Title != "Export every secret to "+at+"?" || !q.Careful {
		t.Fatalf("the question is %+v", q)
	}
	answer(t, a, "Export every secret to "+at+"?", true)
	waitFor(t, a, "the file", func() bool { _, err := os.Stat(at); return err == nil })
	info, err := os.Stat(at)
	if err != nil {
		t.Fatalf("exported, the file: %v", err)
	}
	// On Windows the mode shows only whether the file is read-only.
	// Who may read it is the folder's access list, which in the user's
	// profile is the user's alone.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("the file can be read by others: %v", info.Mode())
	}
	// A file there already is refused before anything is asked.
	notices := len(a.st.Notices)
	a.handle(ExportSecrets{Path: at})
	if len(a.st.Asks) != 0 {
		t.Fatalf("with the file there, it asks %+v", a.st.Asks)
	}
	if last := a.st.Notices[len(a.st.Notices)-1]; len(a.st.Notices) != notices+1 || !strings.Contains(last.Body, "already there") {
		t.Fatalf("exporting over the file said %+v", last)
	}

	// Into secrets of their own, on another machine.
	b, _ := secretsApp(t)
	startVault(t, b)
	b.handle(ImportSecrets{Path: at, Duplicates: KeepBoth})
	names := map[string]bool{}
	for _, it := range b.st.Secrets.Items {
		names[it.Name] = true
	}
	if len(b.st.Secrets.Items) != 2 || !names["db"] || !names["codes"] {
		t.Fatalf("imported, the items are %+v", b.st.Secrets.Items)
	}
	b.handle(ImportSecrets{Path: at, Duplicates: SkipThem})
	if n := len(b.st.Secrets.Items); n != 2 {
		t.Fatalf("imported again, skipping, there are %d", n)
	}
	if last := b.st.Notices[len(b.st.Notices)-1]; !strings.Contains(last.Body, "0 secrets read in, 2 left as they were") {
		t.Fatalf("the second import said %q", last.Body)
	}
	// The network's own keys are left out, and it says so.
	with := filepath.Join(testhome.Dir(t), "with-keys.csv")
	if err := os.WriteFile(with, []byte("name,password,kind\nweb,x,password\nPhone key: pixel,y,phone-key\nNetwork admin key,z,network-admin-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.handle(ImportSecrets{Path: with, Duplicates: KeepBoth})
	if last := b.st.Notices[len(b.st.Notices)-1]; len(b.st.Secrets.Items) != 3 || !strings.Contains(last.Body, "1 secret read in. 2 keys of your network left out") {
		t.Fatalf("with the network's keys, %d items, and it said %q", len(b.st.Secrets.Items), last.Body)
	}
}

// A secret still on the clipboard as the window closes is taken off it;
// something copied since is left.
func TestASecretIsTakenOffTheClipboardAtExit(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	putNow(t, a, PutSecret{Name: "db", Kind: secrets.Password, Value: "hunter2"})
	board := ""
	wasRead, wasWrite := readClipboard, writeClipboard
	readClipboard = func() (string, error) { return board, nil }
	writeClipboard = func(s string) error { board = s; return nil }
	t.Cleanup(func() { readClipboard, writeClipboard = wasRead, wasWrite })

	a.handle(CopySecret{ID: a.st.Secrets.Items[0].ID})
	board = "hunter2" // as the window put it there
	a.exitNow()
	if board != "" {
		t.Fatalf("closed, the clipboard holds %q", board)
	}
	a.copied, a.copiedAt, board = "hunter2", time.Now(), "something else"
	a.takeSecretBack()
	if board != "something else" {
		t.Fatalf("what was copied since became %q", board)
	}
}

// An open secrets pane shows what changed behind its back, such as a
// secret another window kept.
func TestTheSecretsPaneReadsTheVaultAgain(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	if _, err := a.secrets.Put(secrets.Item{Name: "from elsewhere", Kind: secrets.Password}, "x"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "the secret to show", func() bool { return len(a.st.Secrets.Items) == 1 })
}

func TestSeveralSecretsAreRemovedAtOnce(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	for _, name := range []string{"one", "two", "three"} {
		putNow(t, a, PutSecret{Name: name, Kind: secrets.Password, Value: "x"})
	}
	ids := []string{a.st.Secrets.Items[0].ID, a.st.Secrets.Items[1].ID}
	a.handle(RemoveSecrets{IDs: ids})
	if len(a.st.Secrets.Items) != 1 {
		t.Fatalf("two removed, %d are left", len(a.st.Secrets.Items))
	}
}

// Saving, changing and removing a secret each say so; one removed from
// somewhere else is said as that; removing several carries on past one
// already gone.
func TestWhatIsDoneToASecretIsSaid(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	said := func(title string) bool {
		return slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Title == title })
	}
	putNow(t, a, PutSecret{Name: "db", Kind: secrets.Password, Value: "hunter2"})
	putNow(t, a, PutSecret{Name: "web", Kind: secrets.Password, Value: "swordfish"})
	putNow(t, a, PutSecret{Name: "mail", Kind: secrets.Password, Value: "letmein"})
	if !said("db saved") {
		t.Fatalf("saved, it said %+v", a.st.Notices)
	}
	items := a.st.Secrets.Items
	putNow(t, a, PutSecret{ID: items[0].ID, Name: "database", User: "admin", Kind: secrets.Password})
	if !said("database changed") {
		t.Fatalf("changed, it said %+v", a.st.Notices)
	}
	notices := len(a.st.Notices)
	putNow(t, a, PutSecret{ID: items[0].ID, Name: "database", User: "admin", Kind: secrets.Password})
	if len(a.st.Notices) != notices {
		t.Fatalf("changing nothing, it said %+v", a.st.Notices[notices:])
	}
	a.handle(RemoveSecret{ID: items[1].ID})
	if !said(items[1].Name + " removed") {
		t.Fatalf("removed, it said %+v", a.st.Notices)
	}
	a.handle(RemoveSecret{ID: items[1].ID})
	if !said("That secret was removed from somewhere else already") {
		t.Fatalf("removing one gone, it said %+v", a.st.Notices)
	}
	a.handle(CopySecret{ID: items[1].ID})
	if !slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Body == "That secret has been removed from somewhere else." }) {
		t.Fatalf("copying one gone, it said %+v", a.st.Notices)
	}
	a.handle(RemoveSecrets{IDs: []string{items[1].ID, items[0].ID, items[2].ID}})
	if len(a.st.Secrets.Items) != 0 || !said("3 secrets removed") {
		t.Fatalf("removing three, one gone already, leaves %+v and said %+v", a.st.Secrets.Items, a.st.Notices)
	}
}

// Keys to choose between are told apart where two share a file's name.
func TestKeysToChooseAreToldApart(t *testing.T) {
	got := keyChoices(nil, []string{"/home/me/.ssh/id_ed25519", "/home/me/work/id_ed25519", "/home/me/.ssh/deploy"})
	want := []string{"/home/me/.ssh/id_ed25519", "/home/me/work/id_ed25519", "deploy"}
	if !slices.Equal(got, want) {
		t.Fatalf("the choices are %q", got)
	}
}

// Open Secrets Window gives the secrets a window of their own; asked
// for again from another window, they stay there, and that window comes
// to the front.
func TestTheSecretsGetAWindowOfTheirOwn(t *testing.T) {
	a, _ := secretsApp(t)
	a.next = 100
	a.addPane(Pane{ID: "p1", Kind: KindFileManager}, nil, Placement{})
	startVault(t, a)
	first := a.cur
	var opened *gunim.Window
	a.openWindow = func(_ *gunim.Window, _ geom.Point, s geom.Size, _ *driver.Placement) (gunim.Client, *gunim.Window, error) {
		opened = gunimtest.New(t, s, nil)
		return opened.Client(), nil, nil
	}
	a.handle(ToolWindow{Kind: KindSecrets, Size: geom.Sz(400, 300)})
	waitFor(t, a, "the window for the secrets", func() bool { return len(a.wins) == 2 })
	id := a.st.Focus
	own := a.ownerOf(id)
	if a.kindOfPane(id) != KindSecrets || own == first || len(a.panesIn(own)) != 1 {
		t.Fatalf("the secrets are %q in window %d with %d panes", id, own.id, len(a.panesIn(own)))
	}
	a.front(first)
	a.handle(ShowSecrets{})
	if a.ownerOf(id) != own || a.cur != own || opened.Offscreen().Raised() != 1 {
		t.Fatalf("asked for again, the secrets are in window %d, window %d in front, raised %d times", a.ownerOf(id).id, a.cur.id, opened.Offscreen().Raised())
	}
}

// Secrets told to lock after a second unused lock themselves, and the
// key that opened them is let go, so the next use asks again.
func TestUnusedSecretsLockThemselves(t *testing.T) {
	was := lockLooks
	lockLooks = 20 * time.Millisecond
	t.Cleanup(func() { lockLooks = was })
	a, _ := secretsApp(t)
	startVault(t, a)
	a.handle(SetSecretsLockAfter{After: time.Second})
	if got := a.st.Secrets.LockAfter; got != time.Second {
		t.Fatalf("the secrets lock after %v, want 1s", got)
	}
	waitFor(t, a, "the secrets to lock", func() bool { return a.secrets.Locked() })
	if a.secrets.Unlock(a.ring.Signers()) == nil {
		t.Error("locked by the time, a key still in hand opens them again without asking")
	}
	if a.st.Secrets.Open {
		t.Error("locked, the pane still shows them open")
	}
}

// Never, which is what a vault starts with, leaves them open.
func TestSecretsWithNoTimeStayOpen(t *testing.T) {
	was := lockLooks
	lockLooks = 20 * time.Millisecond
	t.Cleanup(func() { lockLooks = was })
	a, _ := secretsApp(t)
	startVault(t, a)
	a.handle(SetSecretsLockAfter{After: time.Second})
	a.handle(SetSecretsLockAfter{After: 0})
	deadline := time.After(1500 * time.Millisecond)
	for {
		select {
		case f := <-a.events:
			f()
			continue
		case <-deadline:
		}
		break
	}
	if a.secrets.Locked() {
		t.Error("with no time to lock after, the secrets locked")
	}
}

// A secret kept on this computer only is in a file beside the vault (in
// kakel's private folder outside tests), not in the vault file; the pane
// lists it as kept here, and copying, editing and Remove reach it.
func TestASecretKeptHereIsListedAndUsedAsAnyOther(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	putNow(t, a, PutSecret{Name: "db", User: "admin", Kind: secrets.Password, Value: "hunter2"})
	v := a.secrets
	if got, want := v.HerePath(), filepath.Join(filepath.Dir(a.secretsAt), secrets.HereName); got != want {
		t.Fatalf("the kept ones are at %q, want %q", got, want)
	}
	view, err := v.SyncedView("net", "dev")
	if err != nil {
		t.Fatal(err)
	}
	id := a.st.Secrets.Items[0].ID
	if err := v.ApplySync(view.Saves, secrets.SyncChange{State: view.State, KeepHere: []secrets.Keep{{Item: id, To: "kept-db"}}}); err != nil {
		t.Fatal(err)
	}
	a.showVault()
	if got := a.st.Secrets.Items; len(got) != 1 || got[0].ID != "kept-db" || !got[0].Here {
		t.Fatalf("kept here, the items are %+v", got)
	}
	if raw, _ := os.ReadFile(a.secretsAt); strings.Contains(string(raw), "hunter2") {
		t.Fatal("the vault file holds the value in the clear")
	}
	a.handle(CopySecret{ID: "kept-db"})
	if n := a.st.Notices[len(a.st.Notices)-1]; n.Clipboard != "hunter2" {
		t.Fatalf("copying the kept one said %+v", n)
	}
	putNow(t, a, PutSecret{ID: "kept-db", Name: "database", User: "admin", Kind: secrets.Password})
	if got := a.st.Secrets.Items; len(got) != 1 || got[0].Name != "database" || !got[0].Here {
		t.Fatalf("renamed, the items are %+v", got)
	}
	a.handle(LockSecrets{})
	if len(a.st.Secrets.Items) != 0 {
		t.Fatal("locked, the kept one is still listed")
	}
	a.handle(RemoveSecret{ID: "kept-db"})
	// Unlocked on a goroutine of its own, as the ring's key doesn't open
	// them: a read of the files may show them open a moment before the
	// removal that waited for it.
	waitFor(t, a, "the kept one removed", func() bool {
		return a.st.Secrets.Open && lastSaid(a, "database removed").Title != ""
	})
	if got := a.st.Secrets.Items; len(got) != 0 {
		t.Fatalf("removed, the items are %+v", got)
	}
}

// putNow saves in on a, as the window does, and waits for the save to end.
func putNow(t *testing.T, a *app, in PutSecret) {
	t.Helper()
	a.handle(in)
	waitFor(t, a, "the secret saved", func() bool { return a.sync.putting == 0 })
}
