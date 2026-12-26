package app

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/secrets"
)

// SSH keys in the secrets (#516, review/ssh-keys-sync.md). An SSH key is a
// private key file and its passphrase, kept as one item, which syncs as a
// password does. While the secrets are open, kakel holds each that it may use
// unlocked in its key ring, under a name and never a file, so its
// connections, jump hosts, copies, tunnels and the keys it lends sign with it;
// as they lock, those go. A file is written only by Save as File, and the
// files in ~/.ssh are only ever read.

// Intents for SSH keys in the secrets.
type (
	// AddSSHKey keeps the key file at Path, with Passphrase, as an SSH key:
	// with the passphrase the secrets keep for that file where Passphrase is
	// "", which is then the SSH key. Here keeps it on this computer only.
	AddSSHKey struct {
		Path, Passphrase string
		Here             bool
		// Seq is the form's, which is answered (KeyForm): 0 for none.
		Seq uint64
	}
	// SaveSSHKeyAs writes the key file of the SSH key ID at Path, never over
	// a file.
	SaveSSHKeyAs struct {
		ID, Path string
		Seq      uint64
	}
	// ChangeSSHKey renames the SSH key ID to Name and, where NewPassphrase
	// or NoPassphrase is set, locks its file anew with the new passphrase,
	// "" with NoPassphrase. Was is its Sum as the form saw it: where it
	// changed since, nothing is written, and the form is said to look again.
	ChangeSSHKey struct {
		ID, Name, Was, NewPassphrase string
		NoPassphrase                 bool
		Seq                          uint64
	}
	// KeepSSHKeyHere keeps the SSH key ID, or the passphrase of a key file,
	// never synced, on this computer only while syncing is off.
	KeepSSHKeyHere struct{ ID string }
)

// heldKeys is what kakel knows of the SSH keys in the secrets it holds in its
// ring, on the program's goroutine.
type heldKeys struct {
	// loaded are the keys held, by item ID, with the sum each was opened at.
	loaded map[string]heldKey
	// loading says a load runs, and again that another was asked for.
	loading, again bool
	// why says, by item ID, why kakel doesn't sign with an SSH key, and
	// stays why a passphrase of a key file isn't made an SSH key.
	why, stays map[string]string
	// tried are the passphrases of key files tried, which aren't read again
	// until the secrets open or are changed here.
	tried map[string]bool
	// edits counts the times the secrets opened or were changed here, after
	// which a key file is tried again.
	edits uint64
	// answer is the answer to the last SSH key form, and adding says an Add
	// SSH Key runs.
	answer KeyForm
	adding bool
	// queued are the SSH keys to add after the one that runs.
	queued []AddSSHKey
	// slots are the fingerprints of the keys that unlock the secrets, as
	// the keys held were looked at with them.
	slots string
}

// heldKey is a key held, and the sum of the file and passphrase it was opened
// from.
type heldKey struct {
	sum    string
	signer ssh.Signer
}

// errNetworkKey says a key is one of kakel's own keys of the network.
var errNetworkKey = errors.New("this is kakel's own key for your network. It never leaves this computer")

// refuseKey says why pk may not be an SSH key item here, nil where it may:
// the keys other kakels carried here, the network's admin keys, and the
// device and host keys of its kakels, this one's among them. It may be called
// on any goroutine.
func (a *app) refuseKey(pk ssh.PublicKey) error {
	// A key another kakel carried here, in the vault of carried keys: of
	// any type.
	if _, ok := a.carriedKey(pk); ok {
		return secrets.ErrKeyCarried
	}
	m := a.net.cur.Load()
	if m == nil {
		return nil
	}
	ck, ok := pk.(ssh.CryptoPublicKey)
	if !ok {
		return nil
	}
	ed, ok := ck.CryptoPublicKey().(ed25519.PublicKey)
	if !ok {
		return nil
	}
	if s, err := m.DeviceSigner(); err == nil && bytes.Equal(s.PublicKey().Marshal(), pk.Marshal()) {
		return errNetworkKey
	}
	r, err := m.Roster()
	if err != nil || r == nil {
		return nil
	}
	for _, k := range r.Admins {
		if bytes.Equal(k, ed) {
			return errNetworkKey
		}
	}
	for _, d := range r.Devices {
		if bytes.Equal(d.DeviceKey, ed) || bytes.Equal(d.HostKey, ed) || bytes.Equal(d.Admin, ed) {
			return errNetworkKey
		}
	}
	return nil
}

// sshKeysShown holds the SSH keys of the open secrets in the ring, and lets go
// of them as the secrets lock. It is called as the secrets are published, on
// the program's goroutine; each key is opened off it, once per version.
func (a *app) sshKeysShown(v *secrets.Vault, open bool) {
	h := &a.heldKeys
	if !open || v == nil {
		if len(h.loaded) > 0 || len(a.ring.Held()) > 0 {
			a.ring.ForgetHeld()
		}
		h.loaded, h.why, h.tried, h.slots = nil, nil, nil, ""
		return
	}
	keys, err := v.SSHKeys()
	if err != nil {
		return
	}
	// The keys that unlock the secrets changed: each key is looked at again,
	// as one of them may be one now (#516).
	var slots []string
	for _, k := range v.Keys() {
		slots = append(slots, k.Fingerprint)
	}
	if now := strings.Join(slots, " "); now != h.slots {
		h.slots, h.loaded = now, nil
	}
	want := map[string]string{}
	for _, k := range keys {
		want[k.ID] = secrets.KeySum(k.Key, k.Pass)
	}
	same := len(want) == len(h.loaded)
	for id, sum := range want {
		if l, ok := h.loaded[id]; !ok || l.sum != sum {
			same = false
		}
	}
	if same {
		return
	}
	if h.loading {
		h.again = true
		return
	}
	h.loading = true
	was := maps.Clone(h.loaded)
	// A connection starting meanwhile waits for these a little: just after
	// an unlock it would otherwise go without them (#516).
	loaded := a.ring.Loading()
	go func() {
		now, why := map[string]heldKey{}, map[string]string{}
		for _, k := range keys {
			sum := want[k.ID]
			if l, ok := was[k.ID]; ok && l.sum == sum {
				now[k.ID] = l
				continue
			}
			s, err := secrets.OpenKey(k.Key, k.Pass)
			if err == nil {
				err = v.Refused(s.PublicKey())
			}
			if err != nil {
				why[k.ID] = keyTrouble(err)
				// By its ID alone: never its name, nor what it holds.
				log.Printf("secrets: kakel doesn't sign with the SSH key %s: %s", k.ID, why[k.ID])
				// Loaded with no signer: it isn't opened again until it
				// changes.
				now[k.ID] = heldKey{sum: sum}
				continue
			}
			now[k.ID] = heldKey{sum: sum, signer: s}
		}
		a.toLoop(func() {
			h.loading = false
			if a.secrets != v || v.Locked() {
				a.ring.ForgetHeld()
				h.loaded = nil
				loaded()
				return
			}
			for _, name := range a.ring.Held() {
				if k := now[strings.TrimPrefix(name, remote.HeldPrefix)]; k.signer == nil {
					a.ring.Forget(name)
				}
			}
			for id, k := range now {
				if k.signer != nil {
					a.ring.Hold(remote.HeldPrefix+id, k.signer)
				}
			}
			// Kept for those that didn't open before, and weren't tried
			// again as they are the same.
			for id, w := range h.why {
				if k, ok := now[id]; ok && k.signer == nil && why[id] == "" {
					why[id] = w
				}
			}
			h.loaded, h.why = now, why
			loaded()
			if h.again {
				h.again = false
				a.sshKeysShown(v, !v.Locked())
			}
			a.publishVault()
		})
	}()
}

// keyTrouble says err of an SSH key for its row and its Edit: why kakel
// doesn't sign with it here, and what puts that right, which Edit doesn't.
func keyTrouble(err error) string {
	switch {
	case errors.Is(err, secrets.ErrKeyUnlocksSecrets):
		return "This key also unlocks your secrets here, and your other computers have it now. Add another way to unlock them, and remove this key from them."
	case errors.Is(err, errNetworkKey):
		return "This is kakel's own key for your network, so kakel doesn't sign in with it. Remove it from your secrets: kakel keeps it where it needs it."
	case errors.Is(err, secrets.ErrKeyCarried):
		return "kakel carries this key for another of your computers, so it doesn't sign in with it here. Remove one of the two to keep the other."
	case errors.Is(err, secrets.ErrKeyPassphrase):
		return "Its passphrase doesn't open the key. Remove it, and add the key file again with the passphrase that opens it."
	case errors.Is(err, secrets.ErrSecurityKey):
		return "It is a security key, which signs only through your SSH agent. Remove it, and keep using it there."
	}
	return "kakel can't read this key. Remove it, and add the key file again."
}

// adoptKeyFiles makes each passphrase of a key file an SSH key, where it
// opens the file and may be one, while syncing is on here: what kakel already
// reads to sign in with it. It runs off the program's goroutine, before a
// settling, and says by item ID which stay passphrases and why.
func (a *app) adoptKeyFiles(v *secrets.Vault, tried map[string]bool) (adopted int, stays map[string]string) {
	n, out, err := v.AdoptKeyFiles(tried)
	if err != nil {
		log.Printf("secrets: making the passphrases of key files SSH keys: %v", err)
	}
	if n > 0 {
		log.Printf("secrets: %d passphrases of key files are SSH keys now, and sync", n)
	}
	stays = map[string]string{}
	for _, o := range out {
		stays[o.ID] = stayWords(o.Why)
		log.Printf("secrets: the passphrase %s stays a passphrase on this computer: %s", o.ID, stays[o.ID])
	}
	return n, stays
}

// stayWords says why a passphrase of a key file stays one.
func stayWords(err error) string {
	var kept *secrets.KeyKeptError
	switch {
	case errors.As(err, &kept):
		return "Its key is in your secrets already, as " + kept.Name + ", so this passphrase stays on this computer."
	case errors.Is(err, secrets.ErrKeyTooLarge):
		return "Its key file is too large to sync, so it stays on this computer."
	case errors.Is(err, secrets.ErrKeyPassphrase), errors.Is(err, secrets.ErrKeyNoPassphrase):
		return "It doesn't open its key file, so it stays on this computer."
	case errors.Is(err, os.ErrNotExist):
		return "Its key file isn't there, so it stays on this computer."
	case errors.Is(err, secrets.ErrKeyFileSlow):
		return "Its key file didn't answer in time, so it stays on this computer for now."
	case errors.Is(err, secrets.ErrNotAKeyFile):
		return "What it names isn't a key file, so it stays on this computer."
	case errors.Is(err, secrets.ErrKeyUnlocksSecrets), errors.Is(err, errNetworkKey), errors.Is(err, secrets.ErrKeyCarried):
		return "Its key never leaves this computer."
	case errors.Is(err, secrets.ErrSecurityKey):
		return "Its key is a security key, so it stays on this computer."
	}
	return "Its key file doesn't read, so it stays on this computer."
}

// KeyForm is the answer to the SSH key form a window sent with Seq: Done where
// what it asked was done, else Why not, said in the form, which stays open
// with what was typed in it, as the password form does.
type KeyForm struct {
	Seq  uint64
	Done bool
	Why  string
}

// Why an SSH key form couldn't be done, said in plain words (keyFormWords).
var (
	errHasPassphrase = errors.New("that key has a passphrase. Type it")
	errNotWhole      = errors.New("not a whole path")
	errIsFolder      = errors.New("a folder")
	errFileThere     = errors.New("a file is there")
	errNotOpen       = errors.New("the secrets didn't open")
)

// keyFormDone answers the form seq: done.
func (a *app) keyFormDone(seq uint64) {
	if seq != 0 {
		a.heldKeys.answer = KeyForm{Seq: seq, Done: true}
	}
}

// keyFormFailed answers the form seq with why err keeps it from being done,
// and logs it without a name, a path or what the key holds. A form that sent
// no seq is told in a notice.
func (a *app) keyFormFailed(seq uint64, title string, err error, writing bool, logged string) {
	why := keyFormWords(err, writing)
	logged += ": " + keyLogWords(err, writing)
	if seq == 0 {
		a.secretNotice(NoticeFailed, title, why, logged)
		return
	}
	log.Print(logged)
	a.heldKeys.answer = KeyForm{Seq: seq, Why: why}
}

// keyPath is the path typed in a form, ~ put out: a whole path, or
// errNotWhole.
func keyPath(typed string) (string, error) {
	at, err := conf.Tilde(strings.TrimSpace(typed))
	if err != nil || !filepath.IsAbs(at) {
		return "", errNotWhole
	}
	return at, nil
}

// addSSHKey keeps the key file in.Path, with its passphrase, as an SSH key.
// One at a time: the form takes one press, and so does this.
func (a *app) addSSHKey(in AddSSHKey) {
	const title, logged = "Couldn't add the SSH key", "Couldn't add an SSH key"
	if a.heldKeys.adding {
		// After the one that runs: one at a time, none lost.
		a.heldKeys.queued = append(a.heldKeys.queued, in)
		return
	}
	at, err := keyPath(in.Path)
	if err != nil {
		a.keyFormFailed(in.Seq, title, err, false, logged)
		return
	}
	a.withSecretsOr(title, func(v *secrets.Vault) error {
		a.heldKeys.adding = true
		go func() {
			it, pass, err := addSSHKeyOff(v, at, in.Passphrase, in.Here)
			a.toLoop(func() {
				a.heldKeys.adding = false
				if q := a.heldKeys.queued; len(q) > 0 {
					next := q[0]
					a.heldKeys.queued = q[1:]
					defer a.addSSHKey(next)
				}
				if err != nil {
					a.keyFormFailed(in.Seq, title, err, false, logged)
				} else {
					body := it.Name + " is in your secrets, with its passphrase."
					if pass == "" {
						body = it.Name + " is in your secrets. It has no passphrase."
					}
					if it.Here {
						body += " It stays on this computer only."
					}
					a.secretNotice(NoticeWorked, "SSH key added", body, "An SSH key was added: "+it.ID)
					a.keyFormDone(in.Seq)
					a.secretsEdited()
				}
				a.showVault()
			})
		}()
		return nil
	}, func() { a.keyFormFailed(in.Seq, title, errNotOpen, false, logged) })
}

// addWait is how long Add SSH Key waits for the file it was given.
const addWait = 10 * time.Second

// addSSHKeyOff is addSSHKey's work, off the program's goroutine. The file at
// path is read, and nothing else: with the passphrase the secrets keep for it
// where pass is "", which is then made the SSH key, one item, kept on this
// computer only where here says so. It says the passphrase kept with it.
//
// Kept here, the file is held from a settling meanwhile (HoldAdoption), which
// could make the passphrase saved for it an SSH key that syncs between the
// read and the write. One that did so before the hold is kept here now, where
// it hasn't gone out yet, and else said to have gone (ErrKeySentAlready):
// never said to stay here once it has left.
func addSSHKeyOff(v *secrets.Vault, path, pass string, here bool) (secrets.Item, string, error) {
	if here {
		defer v.HoldAdoption(path)()
	}
	// Within a time limit: a file on a disk that hangs is said so, and the
	// adds after it aren't held up for ever.
	raw, err := secrets.ReadKeyFileWithin(path, addWait)
	if errors.Is(err, secrets.ErrNotAKeyFile) {
		if fi, serr := os.Stat(path); serr == nil && fi.IsDir() {
			err = errIsFolder
		}
	}
	if err != nil {
		return secrets.Item{}, "", err
	}
	it := secrets.Item{Name: baseName(path), Here: here}
	items, err := v.Items()
	if err != nil {
		return secrets.Item{}, "", err
	}
	for _, x := range items {
		if x.Kind == secrets.Passphrase && x.File == path {
			saved, err := v.Peek(x.ID)
			if err != nil {
				return secrets.Item{}, "", err
			}
			if pass == "" || pass == saved {
				// The passphrase kept for it: the two are one item now, kept
				// where the form says, moved in the same step (PutSSHKey).
				pass, it.ID, it.Name, it.Notes = saved, x.ID, x.Name, x.Notes
			}
		}
	}
	if pass == "" && it.ID == "" {
		// None saved for the file, but its key may be an SSH key of the
		// secrets already, as a settling made one of it: with its
		// passphrase, so that is what is said (KeyKeptError).
		if pk := secrets.KeyPublicOf(path); pk != nil {
			if saved, err := v.PassphraseForKey(path, pk); err == nil {
				pass = saved
			}
		}
	}
	got, err := v.PutSSHKey(it, raw, pass)
	if errors.Is(err, secrets.ErrKeyPassphrase) && pass == "" {
		err = errHasPassphrase
	}
	var kept *secrets.KeyKeptError
	if here && errors.As(err, &kept) {
		got, err = v.KeepKeyHere(kept.ID)
		if errors.Is(err, secrets.ErrSyncedKey) {
			err = secrets.ErrKeySentAlready
		}
		if err == nil {
			_, pass, _ = v.SSHKeyOf(got.ID)
		}
	}
	return got, pass, err
}

// baseName is the last part of a path, as a key's name.
func baseName(path string) string {
	path = strings.TrimRight(path, `/\`)
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		return path[i+1:]
	}
	return path
}

// sshKeyWords is err said for the user, as a sentence.
func sshKeyWords(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	s = strings.TrimPrefix(s, "secrets: ")
	if !strings.HasPrefix(s, "kakel") { // lower case everywhere (WORDING.md)
		s = strings.ToUpper(s[:1]) + s[1:]
	}
	return s + "."
}

// saveSSHKeyAs writes the key file of the SSH key in.ID at in.Path, never
// over a file.
func (a *app) saveSSHKeyAs(in SaveSSHKeyAs) {
	const title, logged = "Couldn't save the key file", "Couldn't save an SSH key's file"
	at, err := keyPath(in.Path)
	if err != nil {
		a.keyFormFailed(in.Seq, title, err, true, logged)
		return
	}
	a.withSecretsOr(title, func(v *secrets.Vault) error {
		raw, _, err := v.SSHKeyOf(in.ID)
		if err == nil {
			if _, e := os.Lstat(at); e == nil {
				err = errFileThere
			}
		}
		if err == nil {
			err = remote.WriteKeyFile(at, raw)
		}
		if err != nil {
			a.keyFormFailed(in.Seq, title, err, true, logged+" "+in.ID)
			return nil
		}
		a.secretNotice(NoticeWorked, "Key file saved", at+" is the key, locked with its passphrase as the secrets keep it.",
			"An SSH key's file was saved: "+in.ID)
		a.keyFormDone(in.Seq)
		return nil
	}, func() { a.keyFormFailed(in.Seq, title, errNotOpen, true, logged) })
}

// changeSSHKey renames an SSH key, and locks its file anew with a new
// passphrase where one is asked for.
func (a *app) changeSSHKey(in ChangeSSHKey) {
	const title = "Couldn't change the SSH key"
	logged := "Couldn't change the SSH key " + in.ID
	a.withSecretsOr(title, func(v *secrets.Vault) error {
		go func() {
			err := changeSSHKeyOff(v, in)
			a.toLoop(func() {
				switch {
				case err != nil:
					a.keyFormFailed(in.Seq, title, err, false, logged)
				case in.NewPassphrase != "" || in.NoPassphrase:
					a.secretNotice(NoticeWorked, "New passphrase", "The key is locked anew with it, here and on your other computers. A copy of the file elsewhere keeps its old passphrase.",
						"An SSH key has a new passphrase: "+in.ID)
					a.keyFormDone(in.Seq)
					a.secretsEdited()
				default:
					a.keyFormDone(in.Seq)
					a.secretsEdited()
				}
				a.showVault()
			})
		}()
		return nil
	}, func() { a.keyFormFailed(in.Seq, title, errNotOpen, false, logged) })
}

// changeSSHKeyOff is changeSSHKey's work, off the program's goroutine.
func changeSSHKeyOff(v *secrets.Vault, in ChangeSSHKey) error {
	items, err := v.Items()
	if err != nil {
		return err
	}
	at := slices.IndexFunc(items, func(it secrets.Item) bool { return it.ID == in.ID })
	if at < 0 {
		return secrets.ErrNoSuchItem
	}
	if sum, err := v.SSHKeySum(in.ID); err != nil {
		return err
	} else if in.Was != "" && sum != in.Was {
		return secrets.ErrVaultChanged
	}
	it := items[at]
	if name := strings.TrimSpace(in.Name); name != "" && name != it.Name {
		it.Name = name
		if it, err = v.PutDetails(it); err != nil {
			return err
		}
	}
	if in.NewPassphrase == "" && !in.NoPassphrase {
		return nil
	}
	sum, err := v.SSHKeySum(in.ID)
	if err != nil {
		return err
	}
	_, err = v.ChangeKeyPassphrase(in.ID, sum, in.NewPassphrase)
	return err
}

// keepKeyHere keeps the SSH key id, never synced, on this computer only,
// while syncing is off: nothing has gone, so nothing is asked of the
// others. A passphrase of a key file is made an SSH key so, with its file.
func (a *app) keepKeyHere(id string) {
	const title = "Couldn't keep the SSH key on this computer only"
	a.withSecrets(title, func(v *secrets.Vault) error {
		items, err := v.Items()
		if err != nil {
			return err
		}
		at := slices.IndexFunc(items, func(it secrets.Item) bool { return it.ID == id })
		if at < 0 {
			return secrets.ErrNoSuchItem
		}
		it := items[at]
		go func() {
			var err error
			if it.Kind == secrets.Passphrase && it.File != "" {
				it, _, err = addSSHKeyOff(v, it.File, "", true)
			} else {
				it, err = v.KeepKeyHere(id)
			}
			a.toLoop(func() {
				if err != nil {
					a.keyFormFailed(0, title, err, false, "Couldn't keep an SSH key on this computer only "+id)
				} else {
					a.secretNotice(NoticeWorked, it.Name+" is kept on this computer only", "It doesn't go to your other computers when syncing is turned on.",
						"secrets: an SSH key is kept on this computer only")
				}
				a.showVault()
			})
		}()
		return nil
	})
}

// sshKeyChange is what changing an SSH key takes, as the list of what a
// removed computer could read says it.
const sshKeyChange = "Make a new key, put it on the servers that take this one, and take this one off them."

// keyFormWords says err of an SSH key in plain words, for its form: never a
// system's own message, nor the path typed. writing says a file was written.
func keyFormWords(err error, writing bool) string {
	var kept *secrets.KeyKeptError
	switch {
	case errors.As(err, &kept), errors.Is(err, errHasPassphrase):
		return sshKeyWords(err)
	case errors.Is(err, errNotWhole):
		return "Type the whole path, as ~/.ssh/id_ed25519."
	case errors.Is(err, errIsFolder):
		return "That is a folder. Choose the key file in it."
	case errors.Is(err, errFileThere), errors.Is(err, fs.ErrExist):
		return "A file is there already, and kakel never writes over one. Choose another name."
	case errors.Is(err, errNotOpen):
		return "Your secrets didn't open."
	case errors.Is(err, secrets.ErrVaultChanged):
		return "The key was changed somewhere else meanwhile. Cancel, look at it, and change it again."
	case errors.Is(err, secrets.ErrNoSuchItem):
		return "That key has been removed from somewhere else."
	case errors.Is(err, fs.ErrNotExist):
		return "There is no file there."
	case errors.Is(err, fs.ErrPermission) && writing:
		return "kakel may not write there."
	case errors.Is(err, fs.ErrPermission):
		return "kakel may not read that file."
	}
	for _, known := range keyErrors {
		if errors.Is(err, known) {
			return sshKeyWords(known)
		}
	}
	if writing {
		return "The file couldn't be written there."
	}
	return "That file doesn't read."
}

// keyErrors are the errors of an SSH key whose own words say it plainly, and
// name nothing of it.
var keyErrors = []error{secrets.ErrNotAKeyFile, secrets.ErrKeyFileSlow, secrets.ErrNotAKey, secrets.ErrSecurityKey, secrets.ErrKeyPassphrase, secrets.ErrKeyNoPassphrase,
	secrets.ErrKeyTooLarge, secrets.ErrKeyUnlocksSecrets, secrets.ErrKeyCarried, errNetworkKey, secrets.ErrLocked,
	secrets.ErrSyncedKey, secrets.ErrNotAnSSHKey, secrets.ErrKeySentAlready}

// keyLogWords says err of an SSH key for the Window Log: never a path, a name
// or what the key holds. writing says a file was written.
func keyLogWords(err error, writing bool) string {
	var kept *secrets.KeyKeptError
	switch {
	case errors.As(err, &kept):
		return "The key is in the secrets already."
	case errors.Is(err, errHasPassphrase):
		return "The key has a passphrase, and none was typed."
	case errors.Is(err, errNotWhole), errors.Is(err, errIsFolder), errors.Is(err, errFileThere), errors.Is(err, errNotOpen),
		errors.Is(err, secrets.ErrVaultChanged), errors.Is(err, secrets.ErrNoSuchItem), errors.Is(err, fs.ErrExist):
		return keyFormWords(err, writing)
	case errors.Is(err, fs.ErrNotExist):
		return "The file isn't there."
	}
	for _, known := range keyErrors {
		if errors.Is(err, known) {
			return sshKeyWords(known)
		}
	}
	// What the system said, which names no path: the error number's words.
	var no syscall.Errno
	why := ""
	if errors.As(err, &no) {
		why = " (" + no.Error() + ")"
	}
	if writing {
		return "It couldn't be written" + why + "."
	}
	return "It didn't read" + why + "."
}
