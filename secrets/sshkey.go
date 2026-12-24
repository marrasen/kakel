package secrets

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/keyfile"
)

// An SSH key is a private key file and the passphrase that opens it, kept as
// one item (#516, review/ssh-keys-sync.md): the passphrase is the item's
// value, and the file, byte for byte as it was on disk and still locked with
// that passphrase, its key. The two are written, compared, synced, kept here
// and removed together, so a key and what opens it never part.

// SSHKey is a private key file with its passphrase. Public is its public key,
// as authorized_keys writes it, worked out by the vault from the key at every
// write.
const SSHKey Kind = "ssh-key"

// MostKeyFile is the largest key file kept: the largest RSA key OpenSSH makes
// is about 13 KiB locked.
const MostKeyFile = 32 << 10

// Why a key file isn't taken.
var (
	// ErrNotAKey says the file isn't a private key kakel reads.
	ErrNotAKey = errors.New("that file isn't a private SSH key kakel can read")
	// ErrSecurityKey says the file is a security key's (sk-…), which
	// signs only with its token.
	ErrSecurityKey = errors.New("kakel can't sign with a security key by itself. Keep using it through your SSH agent")
	// ErrKeyPassphrase says the passphrase doesn't open the key.
	ErrKeyPassphrase = errors.New("that passphrase doesn't open the key")
	// ErrKeyNoPassphrase says a passphrase was given for a key that has
	// none.
	ErrKeyNoPassphrase = errors.New("that key has no passphrase, so leave the passphrase empty")
	// ErrKeyTooLarge says the file is over MostKeyFile.
	ErrKeyTooLarge = errors.New("that file is too large to be a private SSH key")
	// ErrKeyUnlocksSecrets says the key is one that unlocks these secrets.
	ErrKeyUnlocksSecrets = errors.New("this key unlocks the secrets, so it can't be kept in them")
	// ErrSyncedKey says an SSH key that was synced is kept here only by
	// the sync.
	ErrSyncedKey = errors.New("that key was synced: keep it on this computer only while syncing is on")
	// ErrKeySentAlready says a passphrase asked to be kept here as an SSH
	// key went to the other computers first, made one by a settling.
	ErrKeySentAlready = errors.New("it went to your other computers already, as an SSH key, before it could be kept on this computer only. To keep it here alone from now on, choose Keep on this computer only… in its ⋯ menu")
	// ErrNotAKeyFile says the path names something other than a regular
	// file, which isn't read.
	ErrNotAKeyFile = errors.New("that isn't a file a key is kept in")
	// ErrKeyFileSlow says a key file didn't answer in time, as on a disk
	// that hangs: it isn't waited for.
	ErrKeyFileSlow = errors.New("the key file didn't answer in time")
	// ErrKeySynced says a key is an SSH key of the secrets that syncs, so
	// it is on the user's other computers, and may not unlock them.
	ErrKeySynced = errors.New("that key is an SSH key in your secrets, which go to your other computers, so it would let each of them open these secrets")
	// ErrKeyCarried says the key is one kakel carries for another of the
	// user's computers (CarriedKey).
	ErrKeyCarried = errors.New("kakel carries this key for another of your computers, so it never leaves this one")
	// ErrNotAnSSHKey says an item isn't an SSH key.
	ErrNotAnSSHKey = errors.New("secrets: that item isn't an SSH key")
	// errKeyAsValue says an SSH key's passphrase is changed only with its
	// key (ChangeKeyPassphrase).
	errKeyAsValue = errors.New("secrets: an SSH key's passphrase is changed together with its key")
)

// OpenKey opens the key file raw with pass, "" for a key with none.
func OpenKey(raw []byte, pass string) (ssh.Signer, error) {
	priv, err := openRaw(raw, pass)
	if err != nil {
		return nil, err
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		return nil, ErrNotAKey
	}
	return s, nil
}

// openRaw is the private key of raw, opened with pass.
func openRaw(raw []byte, pass string) (any, error) {
	if len(raw) > MostKeyFile {
		return nil, ErrKeyTooLarge
	}
	if securityKey(raw) {
		return nil, ErrSecurityKey
	}
	priv, err := ssh.ParseRawPrivateKey(raw)
	if _, locked := errors.AsType[*ssh.PassphraseMissingError](err); locked {
		if pass == "" {
			return nil, ErrKeyPassphrase
		}
		priv, err = ssh.ParseRawPrivateKeyWithPassphrase(raw, []byte(pass))
		if errors.Is(err, x509.IncorrectPasswordError) {
			return nil, ErrKeyPassphrase
		}
	} else if err == nil && pass != "" {
		// A passphrase kept for a key that has none opens nothing.
		return nil, ErrKeyNoPassphrase
	}
	if err != nil {
		return nil, ErrNotAKey
	}
	return priv, nil
}

// KeyPublic is the public key of the key file raw, without opening it where
// the file says it in the clear, as OpenSSH's own format does: else it is
// opened with pass.
func KeyPublic(raw []byte, pass string) (ssh.PublicKey, error) {
	if len(raw) > MostKeyFile {
		return nil, ErrKeyTooLarge
	}
	if securityKey(raw) {
		return nil, ErrSecurityKey
	}
	s, err := ssh.ParsePrivateKey(raw)
	if err == nil {
		return s.PublicKey(), nil
	}
	if m, ok := errors.AsType[*ssh.PassphraseMissingError](err); ok && m.PublicKey != nil {
		return m.PublicKey, nil
	}
	s, err = OpenKey(raw, pass)
	if err != nil {
		return nil, err
	}
	return s.PublicKey(), nil
}

// securityKey reports whether raw is an OpenSSH key file of a security key,
// whose private half is a handle that signs only with its token.
func securityKey(raw []byte) bool {
	b, _ := pem.Decode(raw)
	if b == nil || b.Type != "OPENSSH PRIVATE KEY" {
		return false
	}
	return bytes.Contains(b.Bytes, []byte("sk-ssh-ed25519@openssh.com")) ||
		bytes.Contains(b.Bytes, []byte("sk-ecdsa-sha2-nistp256@openssh.com"))
}

// RelockKey is the key file raw, opened with pass and locked again with
// newPass, in OpenSSH's format, with comment: "" for newPass leaves it with
// none.
func RelockKey(raw []byte, pass, newPass, comment string) ([]byte, error) {
	priv, err := openRaw(raw, pass)
	if err != nil {
		return nil, err
	}
	var b *pem.Block
	if newPass == "" {
		b, err = ssh.MarshalPrivateKey(priv, comment)
	} else {
		b, err = ssh.MarshalPrivateKeyWithPassphrase(priv, comment, []byte(newPass))
	}
	if err != nil {
		return nil, fmt.Errorf("kakel can't lock a key of this kind anew: %w", err)
	}
	return pem.EncodeToMemory(b), nil
}

// ReadKeyFile reads the key file at path, as it is, up to MostKeyFile.
func ReadKeyFile(path string) ([]byte, error) {
	// A regular file alone: a pipe, a device or a socket may never answer.
	fi, err := os.Stat(path)
	if err != nil {
		return nil, bare(err)
	}
	if !fi.Mode().IsRegular() {
		return nil, ErrNotAKeyFile
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, bare(err)
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, MostKeyFile+1))
	if err != nil {
		return nil, bare(err)
	}
	if len(raw) > MostKeyFile {
		return nil, ErrKeyTooLarge
	}
	return raw, nil
}

// bare is err without the path a *fs.PathError names: what went wrong alone,
// which may be logged.
func bare(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// KeyKeptError says a key is in the secrets already, under Name.
type KeyKeptError struct {
	Name string
	// ID is the SSH key's that keeps it.
	ID string
}

func (e *KeyKeptError) Error() string { return "that key is in your secrets already, as " + e.Name }

// keptAs is the name of an SSH key of the secrets with the public key pub,
// but for the item but, and whether there is one. The caller holds v.mu.
func (v *Vault) keptAs(pub ssh.PublicKey, but string) (*KeyKeptError, bool) {
	for _, e := range v.all() {
		if e.Kind != SSHKey || e.ID == but || e.Public == "" {
			continue
		}
		if pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(e.Public)); err == nil && bytes.Equal(pk.Marshal(), pub.Marshal()) {
			return &KeyKeptError{Name: e.Name, ID: e.ID}, true
		}
	}
	return nil, false
}

// SyncedKeyOf is the name of the SSH key of the secrets with the public key
// pub that syncs, not kept on this computer only, and whether there is one:
// such a key may not unlock them.
func (v *Vault) SyncedKeyOf(pub ssh.PublicKey) (string, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return "", false
	}
	return v.syncedKeyOf(pub)
}

// syncedKeyOf is SyncedKeyOf. The caller holds v.mu.
func (v *Vault) syncedKeyOf(pub ssh.PublicKey) (string, bool) {
	for _, e := range v.items {
		if e.Kind != SSHKey || e.Public == "" {
			continue
		}
		if pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(e.Public)); err == nil && bytes.Equal(pk.Marshal(), pub.Marshal()) {
			return e.Name, true
		}
	}
	return "", false
}

// publicOfKeyFile is the public key of the key file at path, read without its
// passphrase, both the file and its .pub regular files read within a time
// limit (keyfile.Public): nil where none says.
func publicOfKeyFile(path string) ssh.PublicKey { return keyfile.Public(path) }

// publicLine is pk as authorized_keys writes it.
func publicLine(pk ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pk)))
}

// withPublic is e with its Public worked out from its key, where it is an SSH
// key: "" where the key doesn't say it. Nothing else of it changes.
func withPublic(e entry) entry {
	if e.Kind != SSHKey {
		return e
	}
	e.Public = ""
	if pk, err := KeyPublic(e.Key, e.Value); err == nil {
		e.Public = publicLine(pk)
	}
	return e
}

// RefuseKeys sets what says why a key can't be an SSH key item here, nil for
// a key that may: the network's admin keys, this kakel's key in the network
// and the carried ones (the app knows them). The keys that unlock these
// secrets are refused too, by the vault itself.
func (v *Vault) RefuseKeys(why func(ssh.PublicKey) error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.refuse = why
}

// Refused says why pk can't be an SSH key item here, nil where it may.
func (v *Vault) Refused(pk ssh.PublicKey) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.refused(pk)
}

// samePublic says whether two public key lines are of one key, whatever
// comment either has.
func samePublic(a, b string) bool {
	pa, _, _, _, errA := ssh.ParseAuthorizedKey([]byte(a))
	pb, _, _, _, errB := ssh.ParseAuthorizedKey([]byte(b))
	return errA == nil && errB == nil && bytes.Equal(pa.Marshal(), pb.Marshal())
}

// refused is Refused. The caller holds v.mu.
func (v *Vault) refused(pk ssh.PublicKey) error {
	if v.file != nil {
		fp := Fingerprint(pk)
		if slices.ContainsFunc(v.file.Slots, func(s slot) bool { return s.Kind == slotKindSSH && s.Fingerprint == fp }) {
			return ErrKeyUnlocksSecrets
		}
	}
	if v.data != nil {
		line := publicLine(pk)
		if slices.ContainsFunc(v.all(), func(e entry) bool { return e.Kind == CarriedKey && samePublic(e.Public, line) }) {
			return ErrKeyCarried
		}
	}
	if v.refuse != nil {
		return v.refuse(pk)
	}
	return nil
}

// PutSSHKey keeps the key file key and its passphrase pass as one item: a new
// one where it.ID is "", else in place of the SSH key, or the passphrase of a
// key file (made an SSH key so), with that ID. It refuses a key the
// passphrase doesn't open, and one that is refused here (Refused). Opening
// the key may take a moment, as OpenSSH's own format makes it.
func (v *Vault) PutSSHKey(it Item, key []byte, pass string) (Item, error) {
	return v.putSSHKey(it, key, pass, nil)
}

// PutSSHKeyAt is PutSSHKey while the file is as it was at saves.
func (v *Vault) PutSSHKeyAt(saves uint64, it Item, key []byte, pass string) (Item, error) {
	return v.putSSHKey(it, key, pass, func() error {
		if v.saves != saves {
			return ErrVaultChanged
		}
		return nil
	})
}

// ok, when given, is asked with the files locked and read again whether the
// put may go on.
func (v *Vault) putSSHKey(it Item, key []byte, pass string, ok func() error) (Item, error) {
	// Opened before the lock: it may take a moment.
	s, err := OpenKey(key, pass)
	if err != nil {
		return Item{}, err
	}
	pub := s.PublicKey()
	pk, err := KeyPublic(key, pass)
	if err != nil || !bytes.Equal(pk.Marshal(), pub.Marshal()) {
		return Item{}, ErrNotAKey
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return Item{}, ErrLocked
	}
	done, err := v.lockFiles()
	if err != nil {
		return Item{}, err
	}
	defer done()
	v.refresh()
	if ok != nil {
		if err := ok(); err != nil {
			return Item{}, err
		}
	}
	v.touch()
	if err := v.refused(pub); err != nil {
		return Item{}, err
	}
	if strings.TrimSpace(it.Name) == "" {
		return Item{}, errors.New("secrets: an item needs a name")
	}
	// A key added, or a passphrase made one, that is in the secrets already
	// under another item: never kept twice. A key changed in place, one of
	// two kept twice as they were changed apart among them, may be.
	adding := it.ID == ""
	if !adding {
		if at := slices.IndexFunc(v.all(), func(x entry) bool { return x.ID == it.ID }); at >= 0 && v.all()[at].Kind == Passphrase {
			adding = true
		}
	}
	if kept, ok := v.keptAs(pub, it.ID); adding && ok {
		return Item{}, kept
	}
	now := v.now()
	it.Kind, it.File, it.User, it.URL, it.Logins = SSHKey, "", "", "", nil
	it.Public, it.Changed = publicLine(pub), now
	e := entry{Item: it, Value: pass, Key: bytes.Clone(key)}
	if h := v.hereAt(it.ID); it.ID != "" && h >= 0 {
		if v.here[h].Kind != SSHKey {
			return Item{}, ErrNotAnSSHKey
		}
		was := cloneHere(v.here)
		e.Made, e.Here = v.here[h].Made, false
		next, err := v.changed(v.here[h].entry, e)
		if err != nil {
			return Item{}, err
		}
		v.here[h].entry = next
		if err := v.saveHere(); err != nil {
			v.here = was
			return Item{}, err
		}
		e.Here = true
		return e.Item, nil
	}
	if it.ID == "" && it.Here {
		return v.putHereEntry(e, now)
	}
	at := -1
	if it.ID == "" {
		id, err := newID()
		if err != nil {
			return Item{}, err
		}
		e.ID, e.Made, e.Here = id, now, false
	} else {
		at = slices.IndexFunc(v.items, func(x entry) bool { return x.ID == it.ID && x.Kind != VaultKey })
		if at < 0 {
			return Item{}, ErrNoSuchItem
		}
		if k := v.items[at].Kind; k != SSHKey && (k != Passphrase || v.items[at].File == "") {
			return Item{}, ErrNotAnSSHKey
		}
		e.Made = v.items[at].Made
		next, err := v.changed(v.items[at], e)
		if err != nil {
			return Item{}, err
		}
		e = next
		if it.Here && v.sent(it.ID) {
			// Made an SSH key and sent by a settling since it was read:
			// said, never moved here as though it never left.
			return Item{}, ErrKeySentAlready
		}
		if it.Here {
			// A passphrase kept in the vault file made an SSH key kept on
			// this computer only: moved, in the same step, so nothing
			// between sends it.
			return v.moveKeyHere(at, e)
		}
	}
	was := slices.Clone(v.items)
	if at < 0 {
		v.items = append(v.items, e)
	} else {
		v.items[at] = e
	}
	if err := v.save(); err != nil {
		v.items = was
		return Item{}, err
	}
	return e.Item, nil
}

// moveKeyHere puts e, the item at at in the vault file made an SSH key, among
// the items kept on this computer only, with an ID of its own: the file of
// those first, saying it moves, then the vault file without it, as a move by
// Keep on this computer only goes. A stop between leaves it where the vault
// file says (settleMoves). The caller holds v.mu and the lock on the files.
func (v *Vault) moveKeyHere(at int, e entry) (Item, error) {
	if err := v.hereUsable(); err != nil {
		return Item{}, err
	}
	to, err := newID()
	if err != nil {
		return Item{}, err
	}
	from := v.items[at].ID
	wasItems, wasHere := slices.Clone(v.items), cloneHere(v.here)
	e.ID, e.Here, e.Logins = to, false, nil
	v.here = append(v.here, hereEntry{entry: e, Moving: from})
	if err := v.saveHere(); err != nil {
		v.here = wasHere
		return Item{}, err
	}
	v.items = slices.Delete(v.items, at, at+1)
	if err := v.save(); err != nil {
		v.items, v.here = wasItems, wasHere
		if err := v.saveHere(); err != nil {
			log.Printf("secrets: write the secrets kept on this computer only: %v", err)
		}
		return Item{}, err
	}
	v.here[len(v.here)-1].Moving = ""
	if err := v.saveHere(); err != nil {
		// Read again, it is where the vault file says: here.
		log.Printf("secrets: write the secrets kept on this computer only: %v", err)
	}
	v.noteHere()
	e.Here = true
	return e.Item, nil
}

// KeepKeyHere keeps the SSH key id, which was never synced, on this computer
// only: moved out of the vault file as Add SSH Key with Keep on this computer
// only puts one. One synced, which another computer has, is kept here only by
// the sync (ApplySync), which can say what becomes of the others' copies.
func (v *Vault) KeepKeyHere(id string) (Item, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return Item{}, ErrLocked
	}
	done, err := v.lockFiles()
	if err != nil {
		return Item{}, err
	}
	defer done()
	v.refresh()
	at := slices.IndexFunc(v.items, func(x entry) bool { return x.ID == id && x.Kind != VaultKey })
	switch {
	case at < 0:
		return Item{}, ErrNoSuchItem
	case v.items[at].Kind != SSHKey:
		return Item{}, ErrNotAnSSHKey
	}
	if v.sent(id) {
		return Item{}, ErrSyncedKey
	}
	return v.moveKeyHere(at, v.items[at])
}

// HoldAdoption keeps the passphrase saved for the key file at path from being
// made an SSH key by a settling (AdoptKeyFiles) until release is called: an
// add that keeps that key on this computer only reads the passphrase item and
// writes the key, and a settling in between would make it one that syncs, and
// send it. Holds of one path count up.
func (v *Vault) HoldAdoption(path string) (release func()) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.holding == nil {
		v.holding = map[string]int{}
	}
	v.holding[path]++
	var once sync.Once
	return func() {
		once.Do(func() {
			v.mu.Lock()
			defer v.mu.Unlock()
			if v.holding[path]--; v.holding[path] <= 0 {
				delete(v.holding, path)
			}
		})
	}
}

// sent says whether the item id has gone to the other computers: a sync
// marks it. The caller holds v.mu.
func (v *Vault) sent(id string) bool {
	for _, st := range v.synced {
		if slices.ContainsFunc(st.Marks, func(m SyncMark) bool { return m.Item == id }) {
			return true
		}
	}
	return false
}

// SSHKeyOf is the key file and the passphrase of the SSH key id, which the
// user asked for: it counts as a use.
func (v *Vault) SSHKeyOf(id string) (key []byte, pass string, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return nil, "", ErrLocked
	}
	v.touch()
	for _, e := range v.all() {
		if e.ID == id {
			if e.Kind != SSHKey {
				return nil, "", ErrNotAnSSHKey
			}
			return bytes.Clone(e.Key), e.Value, nil
		}
	}
	return nil, "", ErrNoSuchItem
}

// HeldKey is an SSH key with its file and passphrase, as kakel signs with it.
type HeldKey struct {
	Item
	Key  []byte
	Pass string
}

// SSHKeys are the SSH keys, those kept here among them, with their files and
// passphrases: what kakel signs with. It doesn't count as a use, nor look at
// the files: it is what was read last.
func (v *Vault) SSHKeys() ([]HeldKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return nil, ErrLocked
	}
	var out []HeldKey
	for _, e := range v.all() {
		if e.Kind == SSHKey {
			out = append(out, HeldKey{Item: e.Item, Key: bytes.Clone(e.Key), Pass: e.Value})
		}
	}
	return out, nil
}

// ChangeKeyPassphrase locks the SSH key id again with newPass, "" for none,
// and keeps the new file and passphrase as one edit, while the item is as it
// was when the form opened: sum is KeySum of it then. Where it isn't, as
// another computer changed it meanwhile, it fails with ErrVaultChanged and
// writes nothing: the form is opened again on what is there now.
func (v *Vault) ChangeKeyPassphrase(id, sum, newPass string) (Item, error) {
	v.mu.Lock()
	if v.data == nil {
		v.mu.Unlock()
		return Item{}, ErrLocked
	}
	done, err := v.lockFiles()
	if err != nil {
		v.mu.Unlock()
		return Item{}, err
	}
	v.refresh()
	var e entry
	found := false
	for _, x := range v.all() {
		if x.ID == id {
			e, found = x, true
		}
	}
	done()
	v.mu.Unlock()
	switch {
	case !found:
		return Item{}, ErrNoSuchItem
	case e.Kind != SSHKey:
		return Item{}, ErrNotAnSSHKey
	case KeySum(e.Key, e.Value) != sum:
		return Item{}, ErrVaultChanged
	}
	raw, err := RelockKey(e.Key, e.Value, newPass, e.Name)
	if err != nil {
		return Item{}, err
	}
	// Another write meanwhile is no matter: only one to this key.
	return v.putSSHKey(e.Item, raw, newPass, func() error {
		for _, x := range v.all() {
			if x.ID == id {
				if x.Kind != SSHKey || KeySum(x.Key, x.Value) != sum {
					return ErrVaultChanged
				}
				return nil
			}
		}
		return ErrNoSuchItem
	})
}

// KeySum tells one SSH key's file and passphrase from another's, as a form
// opened on them saw them, without holding either.
func KeySum(key []byte, pass string) string { return sumOfKey(key, pass) }

// SSHKeySum is KeySum of the SSH key id as it is now.
func (v *Vault) SSHKeySum(id string) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return "", ErrLocked
	}
	for _, e := range v.all() {
		if e.ID == id {
			if e.Kind != SSHKey {
				return "", ErrNotAnSSHKey
			}
			return sumOfKey(e.Key, e.Value), nil
		}
	}
	return "", ErrNoSuchItem
}

// NotAdopted is a passphrase of a key file that stays one, and why.
type NotAdopted struct {
	ID  string
	Why error
}

// AdoptKeyFiles makes each passphrase of a key file an SSH key, in place, but
// for those whose IDs skip says, which were tried:
// the file it opens is read, as kakel reads it to sign in with that
// passphrase, and kept with it as one item, where the passphrase opens it and
// it isn't refused here. The file is only read. Those that stay passphrases
// are said, with why. Nothing is read but the files the passphrases name.
func (v *Vault) AdoptKeyFiles(skip map[string]bool) (adopted int, out []NotAdopted, err error) {
	ready, out, err := v.keyFilesToAdopt(skip)
	if err != nil || len(ready) == 0 {
		return 0, out, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return 0, out, ErrLocked
	}
	done, err := v.lockFiles()
	if err != nil {
		return 0, out, err
	}
	defer done()
	v.refresh()
	was := slices.Clone(v.items)
	now := v.now()
	for _, m := range ready {
		at := slices.IndexFunc(v.items, func(x entry) bool { return x.ID == m.was.ID })
		// Only where it is as it was read: else it waits for the next. Nor
		// one an add is keeping on this computer only (HoldAdoption).
		if at < 0 || v.items[at].Kind != Passphrase || v.items[at].File != m.was.File || v.items[at].Value != m.was.Value || v.holding[m.was.File] > 0 {
			continue
		}
		if why := v.adoptRefused(m); why != nil {
			out = append(out, NotAdopted{ID: m.was.ID, Why: why})
			continue
		}
		e := v.items[at]
		e.Kind, e.File, e.Key, e.Changed = SSHKey, "", m.key, now
		e.Public = publicLine(m.pub)
		v.items[at] = e
		adopted++
	}
	if adopted == 0 {
		return 0, out, nil
	}
	if err := v.save(); err != nil {
		v.items = was
		return 0, out, err
	}
	return adopted, out, nil
}

// KeyFilesToAdopt is what AdoptKeyFiles would do now, and does nothing: how
// many passphrases of key files would become SSH keys, and which would stay
// passphrases, and why. Each file is read and opened as AdoptKeyFiles reads
// it, so it may take a moment: call it off the program's goroutine.
func (v *Vault) KeyFilesToAdopt(skip map[string]bool) (n int, out []NotAdopted, err error) {
	ready, out, err := v.keyFilesToAdopt(skip)
	if err != nil {
		return 0, out, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return 0, out, ErrLocked
	}
	for _, m := range ready {
		if why := v.adoptRefused(m); why != nil {
			out = append(out, NotAdopted{ID: m.was.ID, Why: why})
			continue
		}
		n++
	}
	return n, out, nil
}

// keyToAdopt is a passphrase of a key file, with the file it opens.
type keyToAdopt struct {
	was entry
	key []byte
	pub ssh.PublicKey
}

// adoptRefused says why m may not become an SSH key, nil where it may: it is
// refused here, or its key is one of the secrets' already. The caller holds
// v.mu.
func (v *Vault) adoptRefused(m keyToAdopt) error {
	if why := v.refused(m.pub); why != nil {
		return why
	}
	if kept, ok := v.keptAs(m.pub, m.was.ID); ok {
		return kept
	}
	return nil
}

// KeyFileWait is how long a key file a passphrase names has to be read before
// a settling, and AdoptsWait how long all of them have: one on a disk that
// hangs is left, and so are those after the time is up, for the next.
var (
	KeyFileWait = 2 * time.Second
	AdoptsWait  = 5 * time.Second
)

// readKey reads a key file: ReadKeyFile, but where a test waits for ever.
var readKey = ReadKeyFile

// ReadKeyFileWithin is ReadKeyFile, waited for until d at most: a read that
// doesn't end by then is left to end by itself, and ErrKeyFileSlow said.
func ReadKeyFileWithin(path string, d time.Duration) ([]byte, error) {
	return readKeyFileWithin(path, d)
}

// readKeyFileWithin is ReadKeyFileWithin.
func readKeyFileWithin(path string, d time.Duration) ([]byte, error) {
	type read struct {
		raw []byte
		err error
	}
	done := make(chan read, 1)
	go func() {
		raw, err := readKey(path)
		done <- read{raw, err}
	}()
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case r := <-done:
		return r.raw, r.err
	case <-t.C:
		return nil, ErrKeyFileSlow
	}
}

// keyFilesToAdopt reads and opens the file of each passphrase of a key file,
// but those skip names, with no lock held, as each may take a moment: each
// within KeyFileWait, and all within AdoptsWait.
func (v *Vault) keyFilesToAdopt(skip map[string]bool) (ready []keyToAdopt, out []NotAdopted, err error) {
	v.mu.Lock()
	if v.data == nil {
		v.mu.Unlock()
		return nil, nil, ErrLocked
	}
	var them []entry
	if done, err := v.lockFiles(); err == nil {
		v.refresh()
		done()
	}
	for _, e := range v.items {
		if e.Kind == Passphrase && e.File != "" && !skip[e.ID] {
			them = append(them, e)
		}
	}
	v.mu.Unlock()
	end := time.Now().Add(AdoptsWait)
	for _, e := range them {
		left := time.Until(end)
		if left <= 0 {
			// The rest wait for the next settling.
			break
		}
		raw, err := readKeyFileWithin(e.File, min(left, KeyFileWait))
		if err != nil {
			out = append(out, NotAdopted{ID: e.ID, Why: fmt.Errorf("the key file doesn't read: %w", err)})
			continue
		}
		s, err := OpenKey(raw, e.Value)
		if err != nil {
			out = append(out, NotAdopted{ID: e.ID, Why: err})
			continue
		}
		ready = append(ready, keyToAdopt{was: e, key: raw, pub: s.PublicKey()})
	}
	return ready, out, nil
}

// putHereEntry adds e, new, to the items kept on this computer only. The
// caller holds v.mu and the lock on the files.
func (v *Vault) putHereEntry(e entry, now time.Time) (Item, error) {
	if !KeptHereKind(e.Kind) {
		return Item{}, errors.New("secrets: only a password, a note or an SSH key is kept on this computer only")
	}
	if err := v.hereUsable(); err != nil {
		return Item{}, err
	}
	id, err := newID()
	if err != nil {
		return Item{}, err
	}
	e.ID, e.Made, e.Here = id, now, false
	was := cloneHere(v.here)
	v.here = append(v.here, hereEntry{entry: e})
	if err := v.saveHere(); err != nil {
		v.here = was
		return Item{}, err
	}
	v.noteHere()
	e.Here = true
	return e.Item, nil
}

// KeptHereKind reports whether an item of kind k may be kept on this computer
// only: a password, a note, or an SSH key.
func KeptHereKind(k Kind) bool { return k == Password || k == Note || k == SSHKey }

// sumOfKey is a hash of key and pass, each with its length.
func sumOfKey(key []byte, pass string) string {
	h := sha256.New()
	h.Write([]byte("kakel-ssh-key-sum-v1\x00"))
	h.Write(binary.BigEndian.AppendUint32(nil, uint32(len(key))))
	h.Write(key)
	h.Write([]byte(pass))
	return hex.EncodeToString(h.Sum(nil))
}

// JoinSameKeys makes one SSH key of those that are the same key with the same
// passphrase: one key file's passphrase made an SSH key on two computers, each
// before it had the other's, or two passphrases set apart made the same again
// (#516, review/ssh-keys-sync.md). The one of the lowest synced record stays,
// so every computer keeps the same one, and of those not synced the one made
// first, then the lowest ID; the logins, notes and histories of
// the others join it, and their names, where they differ, are said in its
// notes. Where one that goes is a synced record's, its mark stays, saying it
// was joined, so the sync ends that record as joined, not removed, on every
// computer (netmember). Keys the same but with passphrases that differ stay
// apart: each opens a file somewhere, and kakel signs with the key once. It
// says how many went.
func (v *Vault) JoinSameKeys() (int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return 0, ErrLocked
	}
	done, err := v.lockFiles()
	if err != nil {
		return 0, err
	}
	defer done()
	v.refresh()
	type same struct{ public, pass string }
	groups := map[same][]int{}
	for i, e := range v.items {
		if e.Kind != SSHKey || e.Public == "" {
			continue
		}
		pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(e.Public))
		if err != nil {
			continue
		}
		k := same{string(pk.Marshal()), e.Value}
		groups[k] = append(groups[k], i)
	}
	// record is the lowest synced record an item is marked as, "" for none:
	// the same on every computer, where an item's own ID isn't.
	record := func(id string) string {
		out := ""
		for _, st := range v.synced {
			for _, mk := range st.Marks {
				if mk.Item == id && !mk.Gone() && (out == "" || mk.Record < out) {
					out = mk.Record
				}
			}
		}
		return out
	}
	was, wasSynced := slices.Clone(v.items), slices.Clone(v.synced)
	gone := map[int]bool{}
	// into is the item each that goes was joined into.
	into := map[string]string{}
	for _, at := range groups {
		if len(at) < 2 {
			continue
		}
		slices.SortFunc(at, func(a, b int) int {
			// A synced one first, the lowest record: so every computer
			// keeps the same, as a record's ID is the same everywhere and
			// an item's own Made isn't (each keeps the one it had). Of
			// those not synced, which no other computer has, the one made
			// first.
			ra, rb := record(v.items[a].ID), record(v.items[b].ID)
			if ra == "" {
				ra = "~"
			}
			if rb == "" {
				rb = "~"
			}
			return cmp.Or(strings.Compare(ra, rb), cmp.Compare(v.items[a].Made.UnixMilli(), v.items[b].Made.UnixMilli()),
				strings.Compare(v.items[a].ID, v.items[b].ID))
		})
		keep := &v.items[at[0]]
		for _, i := range at[1:] {
			other := v.items[i]
			if !joinsInto(v.synced, other.ID, keep.ID) {
				continue
			}
			into[other.ID] = keep.ID
			for _, l := range other.Logins {
				if !slices.Contains(keep.Logins, l) {
					keep.Logins = append(keep.Logins, l)
					keep.Changed = time.Now()
				}
			}
			// Its notes too, both where they differ, and its name in them
			// where that differs, so nothing typed is lost.
			if n := strings.TrimSpace(other.Notes); n != "" && !strings.Contains(keep.Notes, n) {
				if keep.Notes != "" {
					keep.Notes += "\n\n"
				}
				keep.Notes += n
				keep.Changed = time.Now()
			}
			if other.Name != keep.Name && !strings.Contains(keep.Notes, other.Name) {
				if keep.Notes != "" {
					keep.Notes += "\n\n"
				}
				keep.Notes += "Also named " + other.Name + "."
				keep.Changed = time.Now()
			}
			// Both histories, so nothing either held is lost, and what
			// either forgot stays forgotten (#517).
			keep.Forgot = joinForgot(keep.Forgot, other.Forgot)
			keep.History = joinHistory(keep.History, other.History, keep.Forgot)
			gone[i] = true
		}
	}
	if len(gone) == 0 {
		return 0, nil
	}
	var items []entry
	goneIDs := map[string]bool{}
	for i, e := range v.items {
		if gone[i] {
			goneIDs[e.ID] = true
		} else {
			items = append(items, e)
		}
	}
	// The marks of those that went say so: the join is sent as such.
	v.synced = slices.Clone(v.synced)
	for s := range v.synced {
		st := v.synced[s].clone()
		for m, mk := range st.Marks {
			if goneIDs[mk.Item] {
				st.Marks[m].Joined, st.Marks[m].Into = true, markedAs(st, into[mk.Item])
			}
		}
		v.synced[s] = st
	}
	v.items = items
	wasJoins, wasJoined := slices.Clone(v.joins), maps.Clone(v.joined)
	for from, to := range into {
		v.noteJoined(from, to)
	}
	if err := v.save(); err != nil {
		v.items, v.synced, v.joins, v.joined = was, wasSynced, wasJoins, wasJoined
		return 0, err
	}
	return len(gone), nil
}

// markedAs is the record the item id is marked as in st, not gone, "" for
// none.
func markedAs(st SyncState, id string) string {
	for _, mk := range st.Marks {
		if mk.Item == id && !mk.Gone() {
			return mk.Record
		}
	}
	return ""
}

// joinsInto reports whether the item other may be joined into keep: in each
// network where other is a synced record, keep is one too, of a lower ID. The
// join then names the record it went into, and a chain of joins always ends,
// as each goes lower.
func joinsInto(synced []SyncState, other, keep string) bool {
	for _, st := range synced {
		if o := markedAs(st, other); o != "" {
			if k := markedAs(st, keep); k == "" || k >= o {
				return false
			}
		}
	}
	return true
}

// joinsKept is how long the file notes a join (contents.Joined): 30 days by
// the clock of the kakel that saves it, and joinsKeptSaves saves of the file
// since. A clock set a year ahead drops none at once.
const (
	joinsKept      = 30 * 24 * time.Hour
	joinsKeptSaves = 100
)

// joinNote is a join noted in the file: the item From went into the item To,
// at At, in Unix milliseconds, as the file's count of saves was Saves.
type joinNote struct {
	From  string `json:"from"`
	To    string `json:"to"`
	At    int64  `json:"at"`
	Saves uint64 `json:"saves,omitempty"`
}

// joinOld reports whether the note j may go from the file, saved for the
// count saves at now.
func joinOld(j joinNote, saves uint64, now time.Time) bool {
	return now.Sub(time.UnixMilli(j.At)) > joinsKept && saves >= j.Saves+joinsKeptSaves
}

// noteJoined notes that the item from went as it was joined into the item to,
// for JoinedInto, here and in the file at its next save. The caller holds the
// lock.
func (v *Vault) noteJoined(from, to string) {
	if v.joined == nil {
		v.joined = map[string]string{}
	}
	v.joined[from] = to
	v.joins = append(slices.DeleteFunc(slices.Clone(v.joins), func(j joinNote) bool { return j.From == from }),
		joinNote{From: from, To: to, At: time.Now().UnixMilli(), Saves: v.saves})
}

// takeJoins takes the joins the file notes, as it is read: those another kakel
// on the file made too. The caller holds the lock.
func (v *Vault) takeJoins(js []joinNote) {
	v.joins = slices.Clone(js)
	for _, j := range js {
		if v.joined == nil {
			v.joined = map[string]string{}
		}
		v.joined[j.From] = j.To
	}
}

// JoinedInto is the item that the item id went into as it was joined with
// another copy of its SSH key, here or by a sync: the end of a chain of
// joins, "" where it wasn't joined while this vault was open, nor by another
// kakel on the file in the last 30 days. A page open on it follows it there.
func (v *Vault) JoinedInto(id string) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	to := ""
	for range len(v.joined) + 1 {
		next, ok := v.joined[id]
		if !ok {
			break
		}
		to, id = next, next
	}
	return to
}
