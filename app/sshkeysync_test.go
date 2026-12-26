package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/sshtest"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/secrets"
)

// SSH keys synced with their passphrases (#516): the five tests of the
// issue, each with real sign-ins against the test SSH server, and the rest of
// what review/ssh-keys-sync.md promises.

// signsIn signs in to s from a, with the keys a's ring holds alone: no agent,
// and no key file, unless named are named for the server.
func signsIn(t *testing.T, a *app, s *sshtest.Server, named ...string) error {
	t.Helper()
	host, port := s.Host()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	c, err := remote.Connect(ctx, remote.Config{Host: host, Port: port, User: "tester", Ring: a.ring, NoAgent: true,
		NoIdentities: len(named) == 0, Identities: named, KeysOnly: true, HostKeyCallback: ssh.FixedHostKey(s.HostKey())})
	if err != nil {
		return err
	}
	return c.Close()
}

// serverFor is a test SSH server that takes the key s alone.
func serverFor(t *testing.T, s ssh.Signer) *sshtest.Server {
	t.Helper()
	srv := sshtest.New(t)
	srv.Accept(ssh.FingerprintSHA256(s.PublicKey()))
	return srv
}

// keyAt writes a new key file, locked with pass, in a folder of the test's
// own, and returns where, with what it holds.
func keyAt(t *testing.T, kind string, pemFile bool, pass string) (string, []byte, ssh.Signer) {
	t.Helper()
	raw, s := sshtest.KeyFile{Kind: kind, PEM: pemFile, Pass: pass}.Make(t)
	at := filepath.Join(t.TempDir(), "id_"+kind)
	if err := os.WriteFile(at, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return at, raw, s
}

// keyItem is the SSH key named name a lists, once it does.
func keyItem(t *testing.T, a *app, name string, others ...*app) SecretItem {
	t.Helper()
	waitAll(t, "the SSH key "+name, func() bool {
		return hasItem(a, name) && itemOf(t, a, name).Kind == secrets.SSHKey
	}, append([]*app{a}, others...)...)
	return itemOf(t, a, name)
}

// held waits until a's ring holds n keys from the secrets.
func heldNow(t *testing.T, a *app, n int, others ...*app) {
	t.Helper()
	waitAll(t, "the keys of the secrets in the ring", func() bool {
		a.showVault()
		return len(a.ring.Held()) == n
	}, append([]*app{a}, others...)...)
}

// noFileHas checks that no file under dirs holds raw.
func noFileHas(t *testing.T, raw []byte, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if b, err := os.ReadFile(path); err == nil && bytes.Contains(b, raw) {
				t.Errorf("%s holds the key file", path)
			}
			return nil
		})
	}
}

// Test 1 of the issue: a key and its passphrase made on one computer sign in
// from another, with no file written there: also as the key named for a server
// that isn't on that computer, and through a jump host. Locked, it signs
// nothing.
func TestAnSSHKeyAddedOnOneComputerSignsInFromAnotherWithNoFileWritten(t *testing.T) {
	desk, lap := syncedPair(t)
	at, raw, s := keyAt(t, "ed25519", false, "a long passphrase")
	srv := serverFor(t, s)
	if err := signsIn(t, lap, srv); err == nil {
		t.Fatal("the laptop signs in before it has the key")
	}
	desk.handle(AddSSHKey{Path: at, Passphrase: "a long passphrase"})
	it := keyItem(t, desk, "id_ed25519", lap)
	if it.Fingerprint != ssh.FingerprintSHA256(s.PublicKey()) || it.KeyType != "ED25519" {
		t.Errorf("listed as %+v", it)
	}
	got := keyItem(t, lap, "id_ed25519", desk)
	if got.Fingerprint != it.Fingerprint || !got.Synced {
		t.Errorf("the laptop lists %+v", got)
	}
	heldNow(t, lap, 1, desk)
	if err := signsIn(t, lap, srv); err != nil {
		t.Fatalf("the laptop doesn't sign in with the synced key: %v", err)
	}
	// A server set up on the desktop with the key's file, which the laptop
	// hasn't got.
	if err := signsIn(t, lap, srv, filepath.Join(t.TempDir(), "id_work")); err != nil {
		t.Errorf("a server named with a key file that isn't here doesn't sign in: %v", err)
	}
	// Through a jump host that takes the key too.
	jump := serverFor(t, s)
	host, port := jump.Host()
	thost, tport := srv.Host()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	c, err := remote.Connect(ctx, remote.Config{Host: host, Port: port, User: "tester", Ring: lap.ring, NoAgent: true,
		NoIdentities: true, KeysOnly: true, HostKeyCallback: ssh.FixedHostKey(jump.HostKey())})
	if err != nil {
		t.Fatalf("the jump host: %v", err)
	}
	far, err := c.Through(ctx, remote.Config{Host: thost, Port: tport, User: "tester", Ring: lap.ring, NoAgent: true,
		NoIdentities: true, KeysOnly: true, HostKeyCallback: ssh.FixedHostKey(srv.HostKey())})
	if err != nil {
		t.Errorf("through the jump host: %v", err)
	} else {
		_ = far.Close()
	}
	_ = c.Close()
	// No file holds it on the laptop: not its home, nor its network's folder.
	noFileHas(t, raw, filepath.Dir(lap.secretsAt), lap.networkAt)
	// Locked, the key is gone from memory.
	lap.handle(LockSecrets{})
	heldNow(t, lap, 0, desk)
	if err := signsIn(t, lap, srv); err == nil {
		t.Error("the laptop signs in with its secrets locked")
	}
}

// changeKey sets a new passphrase on a's SSH key named name, as Edit does.
func changeKey(t *testing.T, a *app, name, pass string, others ...*app) {
	t.Helper()
	it := itemOf(t, a, name)
	a.handle(ChangeSSHKey{ID: it.ID, Name: it.Name, Was: it.Sum, NewPassphrase: pass})
	waitAll(t, "the new passphrase", func() bool { return lastSaid(a, "New passphrase").Title != "" }, append([]*app{a}, others...)...)
}

// Test 2 of the issue: a passphrase changed on one computer, and every other
// computer still signs with the key, now locked with the new one.
func TestANewPassphraseOnOneComputerAndTheOthersStillSign(t *testing.T) {
	desk, lap := syncedPair(t)
	at, _, s := keyAt(t, "ecdsa256", true, "old words")
	srv := serverFor(t, s)
	desk.handle(AddSSHKey{Path: at, Passphrase: "old words"})
	keyItem(t, lap, "id_ecdsa256", desk)
	heldNow(t, lap, 1, desk)
	was := itemOf(t, lap, "id_ecdsa256").Sum
	changeKey(t, desk, "id_ecdsa256", "new words", lap)
	waitAll(t, "the new pair on the laptop", func() bool { return itemOf(t, lap, "id_ecdsa256").Sum != was }, desk, lap)
	heldNow(t, lap, 1, desk)
	v, _ := lap.vault()
	key, pass, err := v.SSHKeyOf(itemOf(t, lap, "id_ecdsa256").ID)
	if err != nil || pass != "new words" {
		t.Fatalf("the laptop has %v", err)
	}
	if _, err := secrets.OpenKey(key, "old words"); err == nil {
		t.Error("the old passphrase opens the laptop's copy")
	}
	for _, a := range []*app{lap, desk} {
		if err := signsIn(t, a, srv); err != nil {
			t.Errorf("%s doesn't sign in after the new passphrase: %v", a.net.info.DeviceName, err)
		}
	}
	// The file the key came from keeps its old passphrase: never changed.
	b, _ := os.ReadFile(at)
	if _, err := secrets.OpenKey(b, "old words"); err != nil {
		t.Errorf("the key file was changed: %v", err)
	}
}

// Test 3 of the issue: passphrases changed on two computers apart are both
// kept, as for passwords, and neither locks the key: each signs in.
func TestPassphrasesChangedApartAreBothKeptAndNeitherLocksTheKey(t *testing.T) {
	desk, lap := syncedPair(t)
	at, _, s := keyAt(t, "rsa", false, "")
	srv := serverFor(t, s)
	desk.handle(AddSSHKey{Path: at})
	keyItem(t, lap, "id_rsa", desk)
	// Each changes it before it hears of the other's: straight in the vault
	// file, then each settles.
	for _, x := range []struct {
		a    *app
		pass string
	}{{desk, "desk's"}, {lap, "lap's"}} {
		v, _ := x.a.vault()
		id := itemOf(t, x.a, "id_rsa").ID
		sum, err := v.SSHKeySum(id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := v.ChangeKeyPassphrase(id, sum, x.pass); err != nil {
			t.Fatal(err)
		}
	}
	desk.secretsEdited()
	lap.secretsEdited()
	twoKeys := func(a *app) bool {
		a.secretsLook()
		n := 0
		for _, it := range a.st.Secrets.Items {
			if it.Kind == secrets.SSHKey {
				n++
			}
		}
		return n == 2
	}
	waitAll(t, "both kept on both", func() bool { return twoKeys(desk) && twoKeys(lap) }, desk, lap)
	for _, a := range []*app{desk, lap} {
		v, _ := a.vault()
		keys, _ := v.SSHKeys()
		passes := map[string]bool{}
		for _, k := range keys {
			passes[k.Pass] = true
			if _, err := secrets.OpenKey(k.Key, k.Pass); err != nil {
				t.Errorf("%s: %s doesn't open with its passphrase: %v", a.net.info.DeviceName, k.Name, err)
			}
		}
		if !passes["desk's"] || !passes["lap's"] {
			t.Errorf("%s keeps %v", a.net.info.DeviceName, passes)
		}
		// One key in the ring: the two are the same key.
		heldNow(t, a, 2, desk, lap)
		if err := signsIn(t, a, srv); err != nil {
			t.Errorf("%s doesn't sign in: %v", a.net.info.DeviceName, err)
		}
	}
}

// Test 4 of the issue: an SSH key kept on this computer only never leaves it.
func TestAnSSHKeyKeptOnThisComputerOnlyNeverLeavesIt(t *testing.T) {
	desk, lap := syncedPair(t)
	at, raw, s := keyAt(t, "ed25519", false, "only here")
	srv := serverFor(t, s)
	lap.handle(AddSSHKey{Path: at, Passphrase: "only here", Here: true})
	it := keyItem(t, lap, "id_ed25519", desk)
	if !it.Here || it.Synced {
		t.Errorf("listed as %+v", it)
	}
	// A password saved after it comes to the desktop: the sync ran.
	putNow(t, lap, PutSecret{Name: "After", User: "robin", Kind: secrets.Password, Value: "a"})
	waitAll(t, "the password after it on the desktop", func() bool { desk.secretsLook(); return hasItem(desk, "After") }, desk, lap)
	if hasItem(desk, "id_ed25519") {
		t.Fatal("the kept key is on the desktop")
	}
	heldNow(t, lap, 1, desk)
	if err := signsIn(t, lap, srv); err != nil {
		t.Errorf("the laptop doesn't sign in with its kept key: %v", err)
	}
	if err := signsIn(t, desk, srv); err == nil {
		t.Error("the desktop signs in with the laptop's kept key")
	}
	noFileHas(t, raw, filepath.Dir(desk.secretsAt), desk.networkAt, lap.networkAt)
	// Nor in the laptop's vault file, which may be shared.
	v, _ := lap.vault()
	if b, _ := os.ReadFile(v.Path()); bytes.Contains(b, []byte("only here")) {
		t.Error("the passphrase is in the vault file as text")
	}
}

// Test 5 of the issue: after a computer is removed, the list of what to change
// names its synced SSH keys first, with what changing one takes.
func TestARemovedComputerListsTheSSHKeysFirst(t *testing.T) {
	desk, lap := syncedPair(t)
	at, _, _ := keyAt(t, "ed25519", false, "x")
	desk.handle(AddSSHKey{Path: at, Passphrase: "x"})
	keyItem(t, lap, "id_ed25519", desk)
	name := lap.net.info.DeviceName
	q := removeClick(t, desk, lap.net.info.Device)
	desk.handle(asIs(q, "", nil, nil))
	answerAsk(t, name+" is removed from Home", AskAnswered{Yes: false}, desk, lap)
	c := desk.st.Secrets.Sync.Change
	if c == nil || len(c.Items) != 2 {
		t.Fatalf("the list is %+v", c)
	}
	if first := c.Items[0]; !first.Key || first.Name != "id_ed25519" || first.About != sshKeyChange || first.Server {
		t.Errorf("the first on the list is %+v", first)
	}
	if c.Items[1].Name != "Bank" {
		t.Errorf("then %+v", c.Items[1])
	}
}

// A key file whose passphrase the secrets keep comes in with it, as one item:
// the passphrase item becomes the SSH key.
func TestAKeyFileWithASavedPassphraseComesInAsOneItem(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	at, _, s := keyAt(t, "ecdsa384", false, "saved")
	v, _ := a.vault()
	p, err := v.Put(secrets.Item{Name: "work key", Kind: secrets.Passphrase, File: at}, "saved")
	if err != nil {
		t.Fatal(err)
	}
	a.handle(AddSSHKey{Path: at})
	it := keyItem(t, a, "work key")
	if it.ID != p.ID || it.Fingerprint != ssh.FingerprintSHA256(s.PublicKey()) {
		t.Errorf("came in as %+v", it)
	}
	if n := len(a.st.Secrets.Items); n != 1 {
		t.Errorf("%d items, not one", n)
	}
}

// What can't be an SSH key is said plainly: a wrong passphrase, none where the
// key has one, the key that unlocks the secrets, and a security key.
func TestWhatCantBeAnSSHKeyIsSaidPlainly(t *testing.T) {
	a, vaultKey := secretsApp(t)
	startVault(t, a)
	at, _, _ := keyAt(t, "ed25519", false, "right")
	sk := filepath.Join(t.TempDir(), "id_ed25519_sk")
	if err := os.WriteFile(sk, sshtest.SecurityKeyFile(t), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		in   AddSSHKey
		says string
	}{
		{AddSSHKey{Path: at, Passphrase: "wrong"}, "That passphrase doesn't open the key."},
		{AddSSHKey{Path: at}, "That key has a passphrase. Type it."},
		{AddSSHKey{Path: vaultKey}, "This key unlocks the secrets, so it can't be kept in them."},
		{AddSSHKey{Path: sk}, "kakel can't sign with a security key by itself. Keep using it through your SSH agent."},
		{AddSSHKey{Path: filepath.Join(t.TempDir(), "none")}, "There is no file there."},
	} {
		n := len(a.st.Notices)
		a.handle(c.in)
		waitFor(t, a, "it said", func() bool { return len(a.st.Notices) > n })
		got := a.st.Notices[len(a.st.Notices)-1]
		if got.Title != "Couldn't add the SSH key" || !strings.Contains(got.Body, c.says) {
			t.Errorf("%+v says %q: %q", c.in, got.Title, got.Body)
		}
		if strings.Contains(got.logged, c.in.Path) || strings.Contains(got.logged, "id_") {
			t.Errorf("the Window Log names the file: %q", got.logged)
		}
	}
	if len(a.st.Secrets.Items) != 0 {
		t.Errorf("kept %+v", a.st.Secrets.Items)
	}
}

// Save as File writes the key file as the secrets keep it, mode 0600, and
// never over a file that is there.
func TestSaveAsFileWritesTheKeyAndNeverOverAFile(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	at, raw, _ := keyAt(t, "ed25519", false, "p")
	a.handle(AddSSHKey{Path: at, Passphrase: "p"})
	it := keyItem(t, a, "id_ed25519")
	to := filepath.Join(t.TempDir(), "saved", "id_copy")
	a.handle(SaveSSHKeyAs{ID: it.ID, Path: to})
	waitFor(t, a, "saved", func() bool { return lastSaid(a, "Key file saved").Title != "" })
	b, err := os.ReadFile(to)
	if err != nil || !bytes.Equal(b, raw) {
		t.Fatalf("saved %v", err)
	}
	if fi, _ := os.Stat(to); fi.Mode().Perm() != 0o600 && os.PathSeparator == '/' {
		t.Errorf("saved with mode %v", fi.Mode().Perm())
	}
	// Not over a file there: not over the one in ~/.ssh it came from.
	n := len(a.st.Notices)
	a.handle(SaveSSHKeyAs{ID: it.ID, Path: at})
	waitFor(t, a, "said", func() bool { return len(a.st.Notices) > n })
	if got := a.st.Notices[len(a.st.Notices)-1]; got.Title != "Couldn't save the key file" || !strings.Contains(got.Body, "never writes over one") {
		t.Errorf("over a file: %+v", got)
	}
	if b, _ := os.ReadFile(at); !bytes.Equal(b, raw) {
		t.Error("the key file it came from was changed")
	}
}

// While syncing is on, a passphrase of a key file becomes an SSH key, with the
// file it opens, and goes to the others; the file in ~/.ssh is only read. One
// whose file is gone stays, and says why.
func TestAPassphraseOfAKeyFileBecomesASyncedSSHKey(t *testing.T) {
	desk, lap := syncedPair(t)
	home := filepath.Dir(desk.secretsAt)
	at := filepath.Join(home, ".ssh", "id_work")
	raw, s := sshtest.KeyFile{Kind: "ed25519", Pass: "kept"}.Make(t)
	if err := os.WriteFile(at, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(at)
	v, _ := desk.vault()
	if _, err := v.Put(secrets.Item{Name: "id_work", Kind: secrets.Passphrase, File: at}, "kept"); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Put(secrets.Item{Name: "id_gone", Kind: secrets.Passphrase, File: filepath.Join(home, ".ssh", "id_gone")}, "gone"); err != nil {
		t.Fatal(err)
	}
	desk.secretsEdited()
	keyItem(t, desk, "id_work", lap)
	got := keyItem(t, lap, "id_work", desk)
	if got.Fingerprint != ssh.FingerprintSHA256(s.PublicKey()) {
		t.Errorf("the laptop has %+v", got)
	}
	waitAll(t, "why the other stays", func() bool {
		desk.showVault()
		return strings.Contains(itemOf(t, desk, "id_gone").Trouble, "isn't there")
	}, desk, lap)
	if hasItem(lap, "id_gone") {
		t.Error("a passphrase that stays went to the laptop")
	}
	if b, _ := os.ReadFile(at); !bytes.Equal(b, raw) {
		t.Error("the key file was changed")
	}
	if now, _ := os.Stat(at); !now.ModTime().Equal(fi.ModTime()) {
		t.Error("the key file was written")
	}
}

// The Window Log names no SSH key, its file or its passphrase, through
// adding, changing, saving and syncing one.
func TestTheWindowLogNamesNoSSHKey(t *testing.T) {
	desk, lap := syncedPair(t)
	said := logged(t)
	at, _, _ := keyAt(t, "ed25519", false, "secret words")
	desk.handle(AddSSHKey{Path: at, Passphrase: "secret words"})
	keyItem(t, lap, "id_ed25519", desk)
	changeKey(t, desk, "id_ed25519", "other words", lap)
	desk.handle(AddSSHKey{Path: at, Passphrase: "wrong words"})
	desk.handle(SaveSSHKeyAs{ID: itemOf(t, desk, "id_ed25519").ID, Path: at})
	waitAll(t, "it said", func() bool { return lastSaid(desk, "Couldn't save the key file").Title != "" }, desk, lap)
	waitAll(t, "the settling done", func() bool { return !desk.sync.looking && !lap.sync.looking }, desk, lap)
	out := said.String()
	for _, s := range []string{"id_ed25519", "secret words", "other words", "wrong words", at, "PRIVATE KEY"} {
		if strings.Contains(out, s) {
			t.Errorf("the Window Log says %q:\n%s", s, out)
		}
	}
}

// The network's own keys are refused as SSH keys: this kakel's device key
// among them.
func TestTheNetworksOwnKeysAreRefused(t *testing.T) {
	desk, _ := syncedPair(t)
	s, err := desk.net.cur.Load().DeviceSigner()
	if err != nil {
		t.Fatal(err)
	}
	if err := desk.refuseKey(s.PublicKey()); !errors.Is(err, errNetworkKey) {
		t.Errorf("the device key: %v", err)
	}
	_, _, other := keyAt(t, "ed25519", false, "")
	if err := desk.refuseKey(other.PublicKey()); err != nil {
		t.Errorf("another key: %v", err)
	}
}

// An SSH key that comes from another computer and unlocks the secrets here is
// taken, as any synced item, but never signed with here: its row and a line
// over the list say to add another way in and take the key out of them. It
// isn't opened again and again as the list is shown.
func TestAnIncomingKeyThatUnlocksTheseSecretsIsKeptAndSaidSo(t *testing.T) {
	desk, lap := syncedPair(t)
	at, _, s := keyAt(t, "ed25519", false, "")
	v, _ := lap.vault()
	if err := v.AddKey(s, at); err != nil {
		t.Fatal(err)
	}
	srv := serverFor(t, s)
	desk.handle(AddSSHKey{Path: at})
	keyItem(t, lap, "id_ed25519", desk)
	unlocks := keyTrouble(secrets.ErrKeyUnlocksSecrets)
	waitAll(t, "it said", func() bool {
		lap.showVault()
		return itemOf(t, lap, "id_ed25519").Trouble == unlocks && lap.st.Secrets.KeyTrouble == unlocks
	}, desk, lap)
	if len(lap.ring.Held()) != 0 {
		t.Errorf("the laptop holds %v", lap.ring.Held())
	}
	if err := signsIn(t, lap, srv); err == nil {
		t.Error("the laptop signs in with the key from the store")
	}
	// Shown again, it is loaded already: nothing is opened.
	lap.showVault()
	waitAll(t, "no loading", func() bool { return !lap.heldKeys.loading }, desk, lap)
	lap.showVault()
	if lap.heldKeys.loading {
		t.Error("the refused key is opened again as the list is shown")
	}
	// The desktop, which it doesn't unlock, signs with it.
	heldNow(t, desk, 1, lap)
	if err := signsIn(t, desk, srv); err != nil {
		t.Errorf("the desktop doesn't sign in: %v", err)
	}
}

// Add SSH Key with Keep on this computer only ticked keeps the key here, also
// where the secrets keep a passphrase for that file: the two become one item,
// moved out of the vault file in the same step, and never synced.
func TestKeepHereHoldsWhereAPassphraseIsSavedForTheFile(t *testing.T) {
	desk, lap := syncedPair(t)
	other, _, _ := keyAt(t, "ed25519", false, "")
	desk.handle(AddSSHKey{Path: other, Here: true})
	if it := keyItem(t, desk, "id_ed25519", lap); !it.Here {
		t.Fatalf("with nothing saved, it isn't kept here: %+v", it)
	}
	at, raw, _ := keyAt(t, "ecdsa384", false, "saved")
	v, _ := desk.vault()
	// No settling meanwhile: one would make the passphrase an SSH key that
	// syncs before the user adds it (the sync takes no look while one runs).
	waitAll(t, "no settling", func() bool { return !desk.sync.looking }, desk, lap)
	desk.sync.looking = true
	if _, err := v.Put(secrets.Item{Name: "work key", Kind: secrets.Passphrase, File: at}, "saved"); err != nil {
		t.Fatal(err)
	}
	desk.handle(AddSSHKey{Path: at, Here: true})
	waitAll(t, "the key kept here", func() bool {
		return hasItem(desk, "work key") && itemOf(t, desk, "work key").Kind == secrets.SSHKey
	}, desk, lap)
	desk.sync.looking = false
	if desk.sync.again {
		desk.sync.again = false
		desk.secretsLook()
	}
	if it := itemOf(t, desk, "work key"); !it.Here {
		t.Errorf("Keep on this computer only was ticked, and the key syncs: %+v", it)
	}
	keys := 0
	for _, it := range desk.st.Secrets.Items {
		if it.Kind == secrets.SSHKey || it.Kind == secrets.Passphrase {
			keys++
		}
	}
	if keys != 2 {
		t.Errorf("%d keys and passphrases, not the two keys: %+v", keys, desk.st.Secrets.Items)
	}
	// A password after it reaches the laptop: the sync ran, and took no key.
	putNow(t, desk, PutSecret{Name: "After", User: "robin", Kind: secrets.Password, Value: "a"})
	waitAll(t, "the password on the laptop", func() bool { lap.secretsLook(); return hasItem(lap, "After") }, desk, lap)
	if hasItem(lap, "work key") || hasItem(lap, "id_ed25519") {
		t.Error("a key kept here is on the laptop")
	}
	b, _ := os.ReadFile(v.Path())
	if bytes.Contains(b, []byte("saved")) || bytes.Contains(b, raw) {
		t.Error("the vault file holds the key or its passphrase as text")
	}
}

// A settling that made the passphrase saved for a file an SSH key just before
// an Add of that file kept here: the key is kept here still where it hasn't
// gone out, and where it has, the form says so, and never that it stays.
func TestAKeyAdoptedJustBeforeAnAddKeptHereIsKeptHereOrSaidToHaveGone(t *testing.T) {
	for _, sent := range []bool{false, true} {
		t.Run(fmt.Sprint("sent=", sent), func(t *testing.T) {
			desk, lap := syncedPair(t)
			waitAll(t, "no settling", func() bool { return !desk.sync.looking }, desk, lap)
			desk.sync.looking = true // the settling of this test only
			at, _, _ := keyAt(t, "ed25519", false, "p")
			v, _ := desk.vault()
			put, err := v.Put(secrets.Item{Name: "work key", Kind: secrets.Passphrase, File: at}, "p")
			if err != nil {
				t.Fatal(err)
			}
			if n, _, err := v.AdoptKeyFiles(nil); err != nil || n != 1 {
				t.Fatalf("adopted %d: %v", n, err)
			}
			if sent {
				view, err := v.SyncedView("net", "dev")
				if err != nil {
					t.Fatal(err)
				}
				st := view.State
				st.Marks = append(st.Marks, secrets.SyncMark{Item: put.ID, Record: "r", Version: "v"})
				if err := v.ApplySync(view.Saves, secrets.SyncChange{State: st}); err != nil {
					t.Fatal(err)
				}
			}
			desk.handle(AddSSHKey{Path: at, Here: true, Seq: 4})
			waitAll(t, "the form answered", func() bool { return desk.heldKeys.answer.Seq == 4 }, desk)
			f := desk.heldKeys.answer
			it := itemOf(t, desk, "work key")
			switch {
			case !sent && (!f.Done || !it.Here || it.Kind != secrets.SSHKey):
				t.Errorf("not kept here, though it never left: %+v, %+v", f, it)
			case sent && (f.Done || !strings.Contains(f.Why, "other computers already")):
				t.Errorf("a key that went out isn't said to have gone: %+v", f)
			case sent && it.Here:
				t.Errorf("moved here as though it never left: %+v", it)
			}
		})
	}
}

// Copy and Type of an SSH key give its passphrase, and say so; one with no
// passphrase says it has none, and copies nothing.
func TestCopyOfAnSSHKeyGivesItsPassphraseOrSaysItHasNone(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	at, _, _ := keyAt(t, "ed25519", false, "")
	a.handle(AddSSHKey{Path: at})
	it := keyItem(t, a, "id_ed25519")
	n := len(a.st.Notices)
	a.handle(CopySecret{ID: it.ID})
	waitFor(t, a, "it said", func() bool { return len(a.st.Notices) > n })
	if got := a.st.Notices[len(a.st.Notices)-1]; got.Title != "id_ed25519 has no passphrase" || got.Clipboard != "" {
		t.Errorf("with no passphrase, Copy says %q and copies %q", got.Title, got.Clipboard)
	}
	locked, _, _ := keyAt(t, "ecdsa256", false, "words")
	a.handle(AddSSHKey{Path: locked, Passphrase: "words"})
	it = keyItem(t, a, "id_ecdsa256")
	n = len(a.st.Notices)
	a.handle(CopySecret{ID: it.ID})
	waitFor(t, a, "it said", func() bool { return len(a.st.Notices) > n })
	if got := a.st.Notices[len(a.st.Notices)-1]; got.Title != "Passphrase of id_ecdsa256 copied" || got.Clipboard != "words" {
		t.Errorf("Copy says %q and copies %q", got.Title, got.Clipboard)
	}
}

// Show of an SSH key with no passphrase says it has none, and what that means;
// never that nothing is saved.
func TestShowOfAnSSHKeyWithNoPassphraseSaysItHasNone(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	at, _, _ := keyAt(t, "ed25519", false, "")
	a.handle(AddSSHKey{Path: at})
	it := keyItem(t, a, "id_ed25519")
	a.handle(RevealSecret{ID: it.ID})
	if q := waitAsk(t, "id_ed25519", a); q.Text != sshKeyNoPassphrase {
		t.Errorf("Show says %q", q.Text)
	}
}

// The question that turns syncing on counts only the SSH keys that would go:
// a passphrase whose key file isn't there stays one, and isn't counted.
func TestTheTurnOnQuestionCountsOnlyTheKeysThatGo(t *testing.T) {
	desk, lap := syncPair(t)
	home := filepath.Dir(desk.secretsAt)
	gone := filepath.Join(home, ".ssh", "id_old")
	if _, err := os.Stat(gone); err == nil {
		t.Fatal("the file is there")
	}
	v, _ := desk.vault()
	if _, err := v.Put(secrets.Item{Name: "id_old", Kind: secrets.Passphrase, File: gone}, "old words"); err != nil {
		t.Fatal(err)
	}
	desk.showVault()
	desk.handle(SecretsSyncOn{})
	q := answerAsk(t, "Keep passwords, notes and SSH keys the same?", AskAnswered{Yes: true}, desk, lap)
	if at := slices.IndexFunc(q.Facts, func(f AskFact) bool { return f.Label == "Go too" }); at >= 0 {
		t.Errorf("the question says %q go too, and none does", q.Facts[at].Name)
	}
	waitAll(t, "syncing on, and why it stays", func() bool {
		desk.showVault()
		return desk.st.Secrets.Sync.Syncs && itemOf(t, desk, "id_old").Trouble != ""
	}, desk, lap)
	if it := itemOf(t, desk, "id_old"); it.Kind != secrets.Passphrase {
		t.Errorf("it became %+v", it)
	}
}

// A key another kakel carried here is refused as an SSH key: where the
// carried keys really are, in their own vault.
func TestAKeyCarriedHereIsRefused(t *testing.T) {
	desk, _ := syncedPair(t)
	_, _, s := keyAt(t, "ecdsa256", false, "")
	keys := []carriedPub{{pub: s.PublicKey(), comment: "robin@cabin"}}
	desk.net.carry.keys.Store(&keys)
	if err := desk.refuseKey(s.PublicKey()); !errors.Is(err, secrets.ErrKeyCarried) {
		t.Errorf("a carried key: %v", err)
	}
}

// A key file whose passphrase the secrets keep, with the secrets locked (by
// the timer, say), asks for the secrets to be unlocked and takes the
// passphrase from them. Once the settling has made that passphrase an SSH key
// its file is cleared, so the key file is found by its public key, and its
// hint, kept while the secrets are locked, by the key's fingerprint (#516).
func TestAKeyFileOpensFromLockedSecretsOnceItsPassphraseIsAnSSHKey(t *testing.T) {
	a, keyFile := secretsApp(t)
	a.settings = mustSettings(t)
	startVault(t, a)
	locked := filepath.Join(filepath.Dir(keyFile), "id_work")
	raw, _ := sshtest.KeyFile{Kind: "ed25519", Pass: "s3cret"}.Make(t)
	if err := os.WriteFile(locked, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.secrets.Put(secrets.Item{Name: "id_work", Kind: secrets.Passphrase, File: locked}, "s3cret"); err != nil {
		t.Fatal(err)
	}
	if err := a.secrets.AddPassphrase("correct horse"); err != nil {
		t.Fatal(err)
	}
	// What the settling does while syncing is on (adoptKeyFiles).
	if n, out, err := a.secrets.AdoptKeyFiles(nil); err != nil || n != 1 {
		t.Fatalf("adopted %d, %+v, %v", n, out, err)
	}
	a.showVault()
	if p := a.passphraseInHand(locked, remote.PublicOfKeyFile(locked)); p != "s3cret" {
		t.Errorf("with the secrets open, the passphrase saved for %s is no longer found: %q", locked, p)
	}
	a.handle(LockSecrets{})
	a.ring.Lock()
	if err := os.Rename(keyFile, keyFile+".gone"); err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 1)
	go func() {
		p, _ := newAsker(a, "srv").keeping(&signIns{}).Passphrase(t.Context(), remote.LockedKey{Path: locked})
		got <- p
	}()
	answer(t, a, "Unlock your secrets", true, "correct horse")
	if p := await(t, a, got); p != "s3cret" {
		t.Fatalf("the key was unlocked with %q", p)
	}
}

// A form sent with a number is answered by it: the reason it couldn't be
// done, in plain words, or that it was. The Window Log says why, naming no
// file.
func TestTheKeyFormThatAskedIsAnswered(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	said := logged(t)
	at, _, _ := keyAt(t, "ed25519", false, "p")
	gone := filepath.Join(t.TempDir(), "id_gone")
	a.handle(AddSSHKey{Path: gone, Passphrase: "p", Seq: 5})
	waitFor(t, a, "the answer", func() bool { return a.heldKeys.answer.Seq == 5 })
	if f := a.heldKeys.answer; f.Done || f.Why != "There is no file there." {
		t.Errorf("a file not there is answered %+v", f)
	}
	a.handle(AddSSHKey{Path: "id_rel", Passphrase: "p", Seq: 6})
	waitFor(t, a, "the answer", func() bool { return a.heldKeys.answer.Seq == 6 })
	if f := a.heldKeys.answer; f.Done || !strings.Contains(f.Why, "whole path") {
		t.Errorf("a path not whole is answered %+v", f)
	}
	a.handle(AddSSHKey{Path: at, Passphrase: "p", Seq: 7})
	waitFor(t, a, "the answer", func() bool { return a.heldKeys.answer.Seq == 7 })
	if f := a.heldKeys.answer; !f.Done {
		t.Errorf("a key added is answered %+v", f)
	}
	it := keyItem(t, a, "id_ed25519")
	a.handle(SaveSSHKeyAs{ID: it.ID, Path: at, Seq: 8})
	waitFor(t, a, "the answer", func() bool { return a.heldKeys.answer.Seq == 8 })
	if f := a.heldKeys.answer; f.Done || !strings.Contains(f.Why, "never writes over one") {
		t.Errorf("a file there is answered %+v", f)
	}
	out := said.String()
	if !strings.Contains(out, "A file is there already") {
		t.Errorf("the Window Log doesn't say why Save as File failed:\n%s", out)
	}
	for _, s := range []string{at, gone, "id_gone", "id_rel"} {
		if strings.Contains(out, s) {
			t.Errorf("the Window Log says %q:\n%s", s, out)
		}
	}
}

// A key file over 32 KiB is said too large, in the form and in the Window
// Log, not as one that didn't read.
func TestAKeyFileTooLargeIsSaidSo(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	said := logged(t)
	big := filepath.Join(t.TempDir(), "id_big")
	if err := os.WriteFile(big, bytes.Repeat([]byte("k"), 40<<10), 0o600); err != nil {
		t.Fatal(err)
	}
	a.handle(AddSSHKey{Path: big, Seq: 9})
	waitFor(t, a, "the answer", func() bool { return a.heldKeys.answer.Seq == 9 })
	want := sshKeyWords(secrets.ErrKeyTooLarge)
	if f := a.heldKeys.answer; f.Done || f.Why != want {
		t.Errorf("answered %+v, want %q", f, want)
	}
	if out := said.String(); !strings.Contains(out, want) || strings.Contains(out, "didn't read") {
		t.Errorf("the Window Log says:\n%s", out)
	}
}

// Keep on this computer only, from a key's menu while syncing is off, keeps
// an SSH key, and a key file's passphrase as an SSH key, out of the sync.
func TestKeepOnThisComputerOnlyKeepsAKeyOutOfTheSync(t *testing.T) {
	a, _ := secretsApp(t)
	startVault(t, a)
	at, _, _ := keyAt(t, "ed25519", false, "p")
	a.handle(AddSSHKey{Path: at, Passphrase: "p"})
	it := keyItem(t, a, "id_ed25519")
	a.handle(KeepSSHKeyHere{ID: it.ID})
	waitFor(t, a, "kept here", func() bool { return hasItem(a, "id_ed25519") && itemOf(t, a, "id_ed25519").Here })

	other, _, _ := keyAt(t, "ecdsa256", false, "q")
	v, _ := a.vault()
	put, err := v.Put(secrets.Item{Name: "id_ecdsa", Kind: secrets.Passphrase, File: other}, "q")
	if err != nil {
		t.Fatal(err)
	}
	a.showVault()
	a.handle(KeepSSHKeyHere{ID: put.ID})
	waitFor(t, a, "kept here", func() bool {
		return hasItem(a, "id_ecdsa") && itemOf(t, a, "id_ecdsa").Here && itemOf(t, a, "id_ecdsa").Kind == secrets.SSHKey
	})
}

// New SSH Key with a generated passphrase saved in the secrets, while syncing
// is on: the key goes to the other computer, as one added with Add SSH Key
// does, and opens there with its passphrase.
func TestANewKeyWithAGeneratedPassphraseSyncs(t *testing.T) {
	desk, lap := syncedPair(t)
	at := filepath.Join(filepath.Dir(desk.secretsAt), ".ssh", "id_new")
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		t.Fatal(err)
	}
	desk.handle(MakeKey{Path: at, Generate: true})
	got := keyItem(t, lap, "id_new", desk)
	raw, err := os.ReadFile(at)
	if err != nil {
		t.Fatal(err)
	}
	pass, _ := desk.secrets.PassphraseForKey(at, secrets.KeyPublicOf(at))
	s, err := secrets.OpenKey(raw, pass)
	if err != nil {
		t.Fatalf("the key doesn't open with what the secrets keep: %v", err)
	}
	if got.Fingerprint != ssh.FingerprintSHA256(s.PublicKey()) {
		t.Errorf("the laptop has %+v", got)
	}
	if mine := itemOf(t, desk, "id_new"); mine.Trouble != "" {
		t.Errorf("the desktop says %q", mine.Trouble)
	}
}
