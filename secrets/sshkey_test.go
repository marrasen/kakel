package secrets

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"github.com/marrasen/kakel/internal/sshtest"
)

// Every kind of key file kakel reads is kept as it is, with its passphrase,
// opens with it alone, and is refused with a wrong one.
func TestEveryKindOfKeyFileIsKeptWithItsPassphrase(t *testing.T) {
	for _, kind := range sshtest.KeyKinds {
		for _, pemFile := range []bool{false, true} {
			for _, pass := range []string{"", "a long passphrase"} {
				name := kind
				if pemFile {
					name += "/pem"
				}
				if pass != "" {
					name += "/locked"
				}
				t.Run(name, func(t *testing.T) {
					raw, s := sshtest.KeyFile{Kind: kind, PEM: pemFile, Pass: pass}.Make(t)
					v, key, path := aVault(t)
					got, err := OpenKey(raw, pass)
					if err != nil {
						t.Fatalf("open: %v", err)
					}
					if !bytes.Equal(got.PublicKey().Marshal(), s.PublicKey().Marshal()) {
						t.Fatal("another key opened")
					}
					if pass != "" {
						if _, err := OpenKey(raw, "wrong"); !errors.Is(err, ErrKeyPassphrase) {
							t.Fatalf("a wrong passphrase: %v", err)
						}
						if _, err := v.PutSSHKey(Item{Name: "id_" + kind}, raw, "wrong"); !errors.Is(err, ErrKeyPassphrase) {
							t.Fatalf("kept with a wrong passphrase: %v", err)
						}
					} else if _, err := OpenKey(raw, "one it hasn't"); !errors.Is(err, ErrKeyNoPassphrase) {
						t.Fatalf("a passphrase for a key without: %v", err)
					}
					it, err := v.PutSSHKey(Item{Name: "id_" + kind, Notes: "work"}, raw, pass)
					if err != nil {
						t.Fatalf("keep: %v", err)
					}
					if want := publicLine(s.PublicKey()); it.Public != want || it.Kind != SSHKey {
						t.Fatalf("kept as %+v", it)
					}
					// Read back from the file by another window.
					w, err := Open(path)
					if err != nil {
						t.Fatal(err)
					}
					if err := w.Unlock([]ssh.Signer{key}); err != nil {
						t.Fatal(err)
					}
					back, bpass, err := w.SSHKeyOf(it.ID)
					if err != nil || !bytes.Equal(back, raw) || bpass != pass {
						t.Fatalf("read back: %v, same file %v, same passphrase %v", err, bytes.Equal(back, raw), bpass == pass)
					}
					items, _ := w.Items()
					if len(items) != 1 || items[0].Public != it.Public {
						t.Fatalf("listed as %+v", items)
					}
					if _, err := w.Secret(it.ID); err != nil {
						t.Fatal(err)
					}
				})
			}
		}
	}
}

// A security key's file is refused in a sentence of its own: kakel can't sign
// with it.
func TestASecurityKeyIsRefusedPlainly(t *testing.T) {
	raw := sshtest.SecurityKeyFile(t)
	v, _, _ := aVault(t)
	if _, err := v.PutSSHKey(Item{Name: "id_ed25519_sk"}, raw, ""); !errors.Is(err, ErrSecurityKey) {
		t.Fatalf("a security key: %v", err)
	}
	if _, err := OpenKey([]byte("not a key at all"), ""); !errors.Is(err, ErrNotAKey) {
		t.Fatalf("not a key: %v", err)
	}
	if _, err := OpenKey(bytes.Repeat([]byte("x"), MostKeyFile+1), ""); !errors.Is(err, ErrKeyTooLarge) {
		t.Fatalf("too large: %v", err)
	}
}

// The key that unlocks the secrets, and any the app refuses, is never kept
// as an SSH key.
func TestTheKeysThatMayNotBeSSHKeysAreRefused(t *testing.T) {
	v, key, _ := aVault(t)
	// The vault's own key, as a file.
	raw, s := sshtest.KeyFile{Kind: "ed25519"}.Make(t)
	if err := v.AddKey(s, "id_unlock"); err != nil {
		t.Fatal(err)
	}
	if _, err := v.PutSSHKey(Item{Name: "id_unlock"}, raw, ""); !errors.Is(err, ErrKeyUnlocksSecrets) {
		t.Fatalf("the key that unlocks the secrets: %v", err)
	}
	_ = key
	other, os := sshtest.KeyFile{Kind: "ecdsa256"}.Make(t)
	admin := errors.New("this is kakel's own key for your network. It never leaves this computer")
	v.RefuseKeys(func(pk ssh.PublicKey) error {
		if bytes.Equal(pk.Marshal(), os.PublicKey().Marshal()) {
			return admin
		}
		return nil
	})
	if _, err := v.PutSSHKey(Item{Name: "admin"}, other, ""); !errors.Is(err, admin) {
		t.Fatalf("refused by the app: %v", err)
	}
	// A key kakel carries for another computer.
	carried, cs := sshtest.KeyFile{Kind: "ed25519"}.Make(t)
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(cs.PublicKey())))
	if _, err := v.Put(Item{Name: "Carried SSH key", Kind: CarriedKey, Public: line + " robin@desk"}, string(carried)); err != nil {
		t.Fatal(err)
	}
	if _, err := v.PutSSHKey(Item{Name: "carried"}, carried, ""); !errors.Is(err, ErrKeyCarried) {
		t.Fatalf("a carried key: %v", err)
	}
	// Nor through an import.
	var b bytes.Buffer
	if err := WriteCSV(&b, []Export{{Item: Item{Name: "admin", Kind: SSHKey}, Key: other}, {Item: Item{Name: "unlock", Kind: SSHKey}, Key: raw}}); err != nil {
		t.Fatal(err)
	}
	in, err := ReadCSV(&b)
	if err != nil {
		t.Fatal(err)
	}
	r, err := v.ImportSecrets(in, KeepBoth)
	if err != nil || r.Added != 0 || r.Refused != 2 {
		t.Fatalf("imported %+v, %v", r, err)
	}
	if items, _ := v.Items(); len(items) != 1 || items[0].Kind != CarriedKey {
		t.Fatalf("kept %+v", items)
	}
}

// A new passphrase locks the file anew: the old one opens it no more, the new
// one does, and it is the same key.
func TestANewPassphraseLocksTheFileAnew(t *testing.T) {
	for _, pemFile := range []bool{false, true} {
		raw, s := sshtest.KeyFile{Kind: "ecdsa384", PEM: pemFile, Pass: "old"}.Make(t)
		v, _, _ := aVault(t)
		it, err := v.PutSSHKey(Item{Name: "id_ecdsa"}, raw, "old")
		if err != nil {
			t.Fatal(err)
		}
		sum, _ := v.SSHKeySum(it.ID)
		if _, err := v.ChangeKeyPassphrase(it.ID, "not the sum", "new"); !errors.Is(err, ErrVaultChanged) {
			t.Fatalf("changed under another's form: %v", err)
		}
		if _, err := v.ChangeKeyPassphrase(it.ID, sum, "new"); err != nil {
			t.Fatal(err)
		}
		key, pass, _ := v.SSHKeyOf(it.ID)
		if pass != "new" || bytes.Equal(key, raw) {
			t.Fatal("not locked anew")
		}
		if _, err := OpenKey(key, "old"); !errors.Is(err, ErrKeyPassphrase) {
			t.Fatalf("the old one opens it: %v", err)
		}
		got, err := OpenKey(key, "new")
		if err != nil || !bytes.Equal(got.PublicKey().Marshal(), s.PublicKey().Marshal()) {
			t.Fatalf("the new one: %v", err)
		}
		// And none.
		sum, _ = v.SSHKeySum(it.ID)
		if _, err := v.ChangeKeyPassphrase(it.ID, sum, ""); err != nil {
			t.Fatal(err)
		}
		key, _, _ = v.SSHKeyOf(it.ID)
		if _, err := OpenKey(key, ""); err != nil {
			t.Fatalf("without: %v", err)
		}
	}
}

// An SSH key's passphrase is never changed apart from its key, nor its kind.
// Its name and notes are.
func TestAnSSHKeysValueGoesOnlyWithItsKey(t *testing.T) {
	raw, _ := sshtest.KeyFile{Kind: "ed25519", Pass: "p"}.Make(t)
	v, _, _ := aVault(t)
	it, err := v.PutSSHKey(Item{Name: "id_ed25519"}, raw, "p")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Put(it, "another"); !errors.Is(err, errKeyAsValue) {
		t.Fatalf("a value alone: %v", err)
	}
	if _, err := v.Put(Item{Name: "x", Kind: SSHKey}, "another"); !errors.Is(err, errKeyAsValue) {
		t.Fatalf("a new one without a key: %v", err)
	}
	pw := it
	pw.Kind = Password
	if _, err := v.PutDetails(pw); !errors.Is(err, errKeyAsValue) {
		t.Fatalf("made a password: %v", err)
	}
	it.Name, it.Notes, it.Public = "work key", "for the build servers", "made up"
	got, err := v.PutDetails(it)
	if err != nil {
		t.Fatal(err)
	}
	key, pass, _ := v.SSHKeyOf(it.ID)
	if !bytes.Equal(key, raw) || pass != "p" || got.Public == "made up" || got.Name != "work key" {
		t.Fatalf("details changed the key: %+v", got)
	}
}

// A vault file with an SSH key has version 2, so a released kakel, which
// reads version 1 alone, refuses it and drops nothing.
func TestAFileWithAnSSHKeyIsRefusedByAnOlderKakel(t *testing.T) {
	raw, _ := sshtest.KeyFile{Kind: "ed25519"}.Make(t)
	v, _, path := aVault(t)
	if _, err := v.Put(Item{Name: "a", Kind: Password}, "x"); err != nil {
		t.Fatal(err)
	}
	if versionOf(t, path) != fileVersion {
		t.Fatal("a file without one isn't version 1")
	}
	if _, err := v.PutSSHKey(Item{Name: "id"}, raw, ""); err != nil {
		t.Fatal(err)
	}
	if versionOf(t, path) <= 1 {
		t.Fatal("a file with an SSH key is version 1, which a released kakel reads and drops the key from")
	}
}

func versionOf(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return f.Version
}

// The passphrase of a key file becomes an SSH key in place, with the file it
// opens, which is read and never changed. One whose file is gone or isn't
// opened by it stays a passphrase, and says why.
func TestAPassphraseOfAKeyFileBecomesAnSSHKey(t *testing.T) {
	dir := t.TempDir()
	raw, s := sshtest.KeyFile{Kind: "ed25519", Pass: "kept"}.Make(t)
	at := filepath.Join(dir, "id_ed25519")
	if err := os.WriteFile(at, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour).Round(time.Second)
	if err := os.Chtimes(at, old, old); err != nil {
		t.Fatal(err)
	}
	wrongRaw, _ := sshtest.KeyFile{Kind: "rsa", Pass: "right"}.Make(t)
	wrong := filepath.Join(dir, "id_rsa")
	if err := os.WriteFile(wrong, wrongRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	v, _, _ := aVault(t)
	p, err := v.Put(Item{Name: "id_ed25519", Kind: Passphrase, File: at}, "kept")
	if err != nil {
		t.Fatal(err)
	}
	gone, _ := v.Put(Item{Name: "gone", Kind: Passphrase, File: filepath.Join(dir, "id_gone")}, "x")
	bad, _ := v.Put(Item{Name: "id_rsa", Kind: Passphrase, File: wrong}, "not it")
	n, out, err := v.AdoptKeyFiles(nil)
	if err != nil || n != 1 || len(out) != 2 {
		t.Fatalf("adopted %d, %+v, %v", n, out, err)
	}
	for _, o := range out {
		if o.ID != gone.ID && o.ID != bad.ID {
			t.Fatalf("said of %s", o.ID)
		}
		if strings.Contains(o.Why.Error(), dir) {
			t.Fatalf("says the path: %v", o.Why)
		}
	}
	key, pass, err := v.SSHKeyOf(p.ID)
	if err != nil || !bytes.Equal(key, raw) || pass != "kept" {
		t.Fatalf("not one item: %v", err)
	}
	items, _ := v.Items()
	for _, it := range items {
		if it.ID == p.ID && (it.Kind != SSHKey || it.File != "" || it.Public != publicLine(s.PublicKey())) {
			t.Fatalf("became %+v", it)
		}
	}
	// The file is as it was.
	b, _ := os.ReadFile(at)
	fi, _ := os.Stat(at)
	if !bytes.Equal(b, raw) || !fi.ModTime().Equal(old) {
		t.Fatal("the key file was changed")
	}
	if n, _, _ := v.AdoptKeyFiles(nil); n != 0 {
		t.Fatal("adopted twice")
	}
}

// An SSH key may be kept on this computer only, out of the vault file, key and
// passphrase together.
func TestAnSSHKeyKeptHereIsOutOfTheVaultFile(t *testing.T) {
	v, key, path, _ := aVaultHere(t)
	raw, _ := sshtest.KeyFile{Kind: "ed25519", Pass: "only here"}.Make(t)
	it, err := v.PutSSHKey(Item{Name: "id_here", Here: true}, raw, "only here")
	if err != nil {
		t.Fatal(err)
	}
	if !it.Here {
		t.Fatal("not kept here")
	}
	if inVaultFile(t, path, key, "only here") {
		t.Fatal("the passphrase is in the vault file")
	}
	got, pass, err := v.SSHKeyOf(it.ID)
	if err != nil || !bytes.Equal(got, raw) || pass != "only here" {
		t.Fatalf("read back: %v", err)
	}
	keys, _ := v.SSHKeys()
	if len(keys) != 1 || !keys[0].Here {
		t.Fatalf("held: %+v", keys)
	}
}

// An export read back in keeps an SSH key's file and passphrase, byte for
// byte.
func TestAnExportReadBackKeepsTheKeyFile(t *testing.T) {
	raw, _ := sshtest.KeyFile{Kind: "rsa", PEM: true, Pass: "pem pass"}.Make(t)
	v, _, _ := aVault(t)
	it, err := v.PutSSHKey(Item{Name: "id_rsa", Notes: "old one"}, raw, "pem pass")
	if err != nil {
		t.Fatal(err)
	}
	all, _ := v.Everything()
	var b bytes.Buffer
	if err := WriteCSV(&b, all); err != nil {
		t.Fatal(err)
	}
	w, _, _ := aVault(t)
	in, err := ReadCSV(&b)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := w.ImportSecrets(in, KeepBoth); err != nil || r.Added != 1 {
		t.Fatalf("imported %+v, %v", r, err)
	}
	items, _ := w.Items()
	if len(items) != 1 || items[0].Kind != SSHKey || items[0].Public != it.Public || items[0].Notes != "old one" {
		t.Fatalf("came back as %+v", items)
	}
	key, pass, _ := w.SSHKeyOf(items[0].ID)
	if !bytes.Equal(key, raw) || pass != "pem pass" {
		t.Fatal("the file or its passphrase changed")
	}
}

// A synced SSH key isn't made a key that unlocks the secrets: its private half
// is on every other computer. One kept on this computer only may be.
func TestASyncedSSHKeyIsntMadeAWayIn(t *testing.T) {
	v, _, _, _ := aVaultHere(t)
	raw, s := sshtest.KeyFile{Kind: "ed25519", Pass: "p"}.Make(t)
	if _, err := v.PutSSHKey(Item{Name: "id_work"}, raw, "p"); err != nil {
		t.Fatal(err)
	}
	if err := v.AddKey(s, "/home/robin/.ssh/id_work"); !errors.Is(err, ErrKeySynced) {
		t.Fatalf("an SSH key the secrets sync was made a key that unlocks them: %v", err)
	}
	here, hs := sshtest.KeyFile{Kind: "ed25519"}.Make(t)
	if _, err := v.PutSSHKey(Item{Name: "id_here", Here: true}, here, ""); err != nil {
		t.Fatal(err)
	}
	if err := v.AddKey(hs, "/home/robin/.ssh/id_here"); err != nil {
		t.Errorf("a key kept here: %v", err)
	}
}

// A key in the secrets already isn't kept twice: added again, or as a
// passphrase of its file becoming one, it is said under which name.
func TestAKeyIsNeverKeptTwice(t *testing.T) {
	v, _, _ := aVault(t)
	raw, _ := sshtest.KeyFile{Kind: "ed25519", Pass: "p"}.Make(t)
	if _, err := v.PutSSHKey(Item{Name: "work"}, raw, "p"); err != nil {
		t.Fatal(err)
	}
	var kept *KeyKeptError
	if _, err := v.PutSSHKey(Item{Name: "again"}, raw, "p"); !errors.As(err, &kept) || kept.Name != "work" {
		t.Fatalf("added again: %v", err)
	}
	at := filepath.Join(t.TempDir(), "id_work")
	if err := os.WriteFile(at, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := v.Put(Item{Name: "id_work", Kind: Passphrase, File: at}, "p")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.PutSSHKey(Item{ID: p.ID, Name: "id_work"}, raw, "p"); !errors.As(err, &kept) {
		t.Errorf("its passphrase made one: %v", err)
	}
	if n, out, err := v.AdoptKeyFiles(nil); err != nil || n != 0 || len(out) != 1 || !errors.As(out[0].Why, &kept) {
		t.Errorf("adopted %d, %+v, %v", n, out, err)
	}
	// Changed in place, it is the same item: no refusal.
	items, _ := v.Items()
	id := items[slices.IndexFunc(items, func(it Item) bool { return it.Name == "work" })].ID
	sum, _ := v.SSHKeySum(id)
	if _, err := v.ChangeKeyPassphrase(id, sum, "q"); err != nil {
		t.Errorf("a new passphrase: %v", err)
	}
}

// A passphrase of a key file made an SSH key kept on this computer only moves
// out of the vault file in the same step: the vault file never holds it as an
// SSH key, which would sync.
func TestAPassphraseMadeAKeyKeptHereLeavesTheVaultFile(t *testing.T) {
	v, key, path, here := aVaultHere(t)
	raw, _ := sshtest.KeyFile{Kind: "ecdsa256", Pass: "p"}.Make(t)
	at := filepath.Join(t.TempDir(), "id_work")
	if err := os.WriteFile(at, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := v.Put(Item{Name: "id_work", Kind: Passphrase, File: at}, "p")
	if err != nil {
		t.Fatal(err)
	}
	got, err := v.PutSSHKey(Item{ID: p.ID, Name: "id_work", Here: true}, raw, "p")
	if err != nil || !got.Here || got.ID == p.ID {
		t.Fatalf("%+v, %v", got, err)
	}
	items, _ := v.Items()
	if len(items) != 1 || !items[0].Here || items[0].Kind != SSHKey {
		t.Errorf("items %+v", items)
	}
	w := openAgain(t, path, here, key)
	if wi, _ := w.Items(); len(wi) != 1 || !wi[0].Here {
		t.Errorf("read again: %+v", wi)
	}
}

// An SSH key never synced is kept here while syncing is off; one synced is
// kept here only by the sync.
func TestAnSSHKeyNeverSyncedIsKeptHere(t *testing.T) {
	v, _, _, _ := aVaultHere(t)
	raw, _ := sshtest.KeyFile{Kind: "ed25519"}.Make(t)
	it, err := v.PutSSHKey(Item{Name: "work"}, raw, "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := v.KeepKeyHere(it.ID)
	if err != nil || !got.Here {
		t.Fatalf("%+v, %v", got, err)
	}
	other, _ := sshtest.KeyFile{Kind: "ecdsa256"}.Make(t)
	it, err = v.PutSSHKey(Item{Name: "synced"}, other, "")
	if err != nil {
		t.Fatal(err)
	}
	view, err := v.SyncedView("net", "dev")
	if err != nil {
		t.Fatal(err)
	}
	st := view.State
	st.Marks = append(st.Marks, SyncMark{Item: it.ID, Record: "r", Version: "v"})
	if err := v.ApplySync(view.Saves, SyncChange{State: st}); err != nil {
		t.Fatal(err)
	}
	if _, err := v.KeepKeyHere(it.ID); !errors.Is(err, ErrSyncedKey) {
		t.Errorf("a synced key: %v", err)
	}
}

// What AdoptKeyFiles would do is said, and nothing done.
func TestKeyFilesToAdoptChangesNothing(t *testing.T) {
	v, _, _ := aVault(t)
	raw, _ := sshtest.KeyFile{Kind: "ed25519", Pass: "p"}.Make(t)
	dir := t.TempDir()
	at := filepath.Join(dir, "id_work")
	if err := os.WriteFile(at, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, it := range []Item{{Name: "id_work", Kind: Passphrase, File: at}, {Name: "id_gone", Kind: Passphrase, File: filepath.Join(dir, "id_gone")}} {
		if _, err := v.Put(it, "p"); err != nil {
			t.Fatal(err)
		}
	}
	n, out, err := v.KeyFilesToAdopt(nil)
	if err != nil || n != 1 || len(out) != 1 {
		t.Fatalf("%d, %+v, %v", n, out, err)
	}
	items, _ := v.Items()
	for _, it := range items {
		if it.Kind != Passphrase {
			t.Errorf("%+v changed", it)
		}
	}
}

// A key file whose passphrase was made an SSH key is still answered by
// PassphraseForKey: by its public key, as the item has no file now. So is the
// same key's file on another computer, where the key came by sync.
func TestPassphraseForFindsTheSSHKeyOfTheFile(t *testing.T) {
	v, _, _ := aVault(t)
	raw, _ := sshtest.KeyFile{Kind: "ed25519", Pass: "s3cret"}.Make(t)
	at := filepath.Join(t.TempDir(), "id_work")
	if err := os.WriteFile(at, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Put(Item{Name: "id_work", Kind: Passphrase, File: at}, "s3cret"); err != nil {
		t.Fatal(err)
	}
	if n, _, err := v.AdoptKeyFiles(nil); err != nil || n != 1 {
		t.Fatalf("adopted %d: %v", n, err)
	}
	if p, err := v.PassphraseForKey(at, KeyPublicOf(at)); err != nil || p != "s3cret" {
		t.Fatalf("PassphraseForKey the file made an SSH key: %q, %v", p, err)
	}
	elsewhere := filepath.Join(t.TempDir(), "id_laptop")
	if err := os.WriteFile(elsewhere, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if p, err := v.PassphraseForKey(elsewhere, KeyPublicOf(elsewhere)); err != nil || p != "s3cret" {
		t.Fatalf("PassphraseFor the same key in another file: %q, %v", p, err)
	}
	other, _ := sshtest.KeyFile{Kind: "ed25519", Pass: "s3cret"}.Make(t)
	if err := os.WriteFile(elsewhere, other, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := v.PassphraseForKey(elsewhere, KeyPublicOf(elsewhere)); !errors.Is(err, ErrNoSuchItem) {
		t.Fatalf("another key's file was answered: %v", err)
	}
}

// lockedFile is priv's key file locked with pass: each made anew, as on
// another computer, so two of one key differ byte for byte.
func lockedFile(t *testing.T, priv ed25519.PrivateKey, pass string) []byte {
	t.Helper()
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "robin@laptop", []byte(pass))
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(block)
}

// arrived puts an SSH key in v as a sync from another computer would, past
// the check that keeps a key from being added twice here.
func arrived(t *testing.T, v *Vault, name string, raw []byte, pass string, made time.Time) {
	t.Helper()
	pk, err := KeyPublic(raw, pass)
	if err != nil {
		t.Fatal(err)
	}
	id, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.items = append(v.items, entry{Item: Item{ID: id, Name: name, Kind: SSHKey, Public: publicLine(pk), Made: made, Changed: made}, Value: pass, Key: raw})
	if err := v.save(); err != nil {
		t.Fatal(err)
	}
}

// One key file's passphrase made an SSH key on two computers at once is one
// SSH key once both are here: the one made first. With passphrases that
// differ, both stay, as each opens a file somewhere.
func TestTheSameKeyFromTwoComputersIsOneSSHKey(t *testing.T) {
	v, _, _ := aVault(t)
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	first := time.Now().Add(-time.Hour)
	arrived(t, v, "id_work", lockedFile(t, priv, "s3cret"), "s3cret", first)
	arrived(t, v, "id_work (desk)", lockedFile(t, priv, "s3cret"), "s3cret", time.Now())
	arrived(t, v, "id_work (old)", lockedFile(t, priv, "other"), "other", time.Now())
	v.mu.Lock()
	v.items[0].Notes, v.items[1].Notes = "the work servers", "for the desk's backups"
	if err := v.save(); err != nil {
		t.Fatal(err)
	}
	v.mu.Unlock()

	n, err := v.JoinSameKeys()
	if err != nil || n != 1 {
		t.Fatalf("joined %d: %v", n, err)
	}
	keys, err := v.SSHKeys()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, k := range keys {
		names = append(names, k.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"id_work", "id_work (old)"}) {
		t.Fatalf("left %v, want the first made, and the one with another passphrase", names)
	}
	if n, err := v.JoinSameKeys(); err != nil || n != 0 {
		t.Fatalf("joined again %d: %v", n, err)
	}
	items, _ := v.Items()
	for _, it := range items {
		if it.Name == "id_work" {
			for _, want := range []string{"the work servers", "for the desk's backups", "id_work (desk)"} {
				if !strings.Contains(it.Notes, want) {
					t.Errorf("the notes kept are %q: %q is lost", it.Notes, want)
				}
			}
		}
	}
}

// A passphrase read to be kept here as an SSH key, that a settling made an
// SSH key and sent meanwhile, isn't moved here as though it never left: the
// add says it went already.
func TestAKeySentBeforeItCouldBeKeptHereIsSaidSo(t *testing.T) {
	v, _, _, _ := aVaultHere(t)
	raw, _ := sshtest.KeyFile{Kind: "ed25519", Pass: "p"}.Make(t)
	at := filepath.Join(t.TempDir(), "id_work")
	if err := os.WriteFile(at, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	put, err := v.Put(Item{Name: "id_work", Kind: Passphrase, File: at}, "p")
	if err != nil {
		t.Fatal(err)
	}
	// The settling: made an SSH key in place, and sent.
	if n, _, err := v.AdoptKeyFiles(nil); err != nil || n != 1 {
		t.Fatalf("adopted %d: %v", n, err)
	}
	view, err := v.SyncedView("net", "dev")
	if err != nil {
		t.Fatal(err)
	}
	st := view.State
	st.Marks = append(st.Marks, SyncMark{Item: put.ID, Record: "r", Version: "v"})
	if err := v.ApplySync(view.Saves, SyncChange{State: st}); err != nil {
		t.Fatal(err)
	}
	// The add, which read the passphrase item before.
	if _, err := v.PutSSHKey(Item{ID: put.ID, Name: "id_work", Here: true}, raw, "p"); !errors.Is(err, ErrKeySentAlready) {
		t.Fatalf("kept here after it was sent: %v", err)
	}
	items, _ := v.Items()
	for _, it := range items {
		if it.Name == "id_work" && it.Here {
			t.Fatal("moved here as though it never left")
		}
	}
}

// A file held by an add keeping its key here (HoldAdoption) isn't adopted by
// a settling meanwhile, and is once let go.
func TestAHeldKeyFileIsNotAdoptedUntilLetGo(t *testing.T) {
	v, _, _, _ := aVaultHere(t)
	raw, _ := sshtest.KeyFile{Kind: "ed25519", Pass: "p"}.Make(t)
	at := filepath.Join(t.TempDir(), "id_work")
	if err := os.WriteFile(at, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Put(Item{Name: "id_work", Kind: Passphrase, File: at}, "p"); err != nil {
		t.Fatal(err)
	}
	release := v.HoldAdoption(at)
	if n, _, err := v.AdoptKeyFiles(nil); err != nil || n != 0 {
		t.Fatalf("adopted %d while held: %v", n, err)
	}
	release()
	release() // once only
	if n, _, err := v.AdoptKeyFiles(nil); err != nil || n != 1 {
		t.Fatalf("adopted %d once let go: %v", n, err)
	}
}
