package app

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"slices"
	"strings"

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
	}
	// SaveSSHKeyAs writes the key file of the SSH key ID at Path, never over
	// a file.
	SaveSSHKeyAs struct{ ID, Path string }
	// ChangeSSHKey renames the SSH key ID to Name and, where NewPassphrase
	// or NoPassphrase is set, locks its file anew with the new passphrase,
	// "" with NoPassphrase. Was is its Sum as the form saw it: where it
	// changed since, nothing is written, and the form is said to look again.
	ChangeSSHKey struct {
		ID, Name, Was, NewPassphrase string
		NoPassphrase                 bool
	}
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
// the network's admin keys, and the device and host keys of its kakels, this
// one's among them. It may be called on any goroutine.
func (a *app) refuseKey(pk ssh.PublicKey) error {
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
		h.loaded, h.why, h.tried = nil, nil, nil
		return
	}
	keys, err := v.SSHKeys()
	if err != nil {
		return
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
			if h.again {
				h.again = false
				a.sshKeysShown(v, !v.Locked())
			}
			a.publishVault()
		})
	}()
}

// keyTrouble says err of an SSH key in a sentence for its row.
func keyTrouble(err error) string {
	switch {
	case errors.Is(err, secrets.ErrKeyUnlocksSecrets):
		return "This key also unlocks your secrets here, and your other computers have it now. Add another way to unlock them, and remove this key from them."
	case errors.Is(err, errNetworkKey):
		return "This is kakel's own key for your network, so kakel doesn't sign in with it."
	case errors.Is(err, secrets.ErrKeyCarried):
		return "kakel carries this key for another of your computers, so it doesn't sign in with it here."
	case errors.Is(err, secrets.ErrKeyPassphrase):
		return "Its passphrase doesn't open the key."
	case errors.Is(err, secrets.ErrSecurityKey):
		return "It is a security key, which signs only through your SSH agent."
	}
	return "kakel can't read this key."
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
	switch {
	case errors.Is(err, secrets.ErrKeyPassphrase), errors.Is(err, secrets.ErrKeyNoPassphrase):
		return "It doesn't open its key file, so it stays on this computer."
	case errors.Is(err, os.ErrNotExist):
		return "Its key file isn't there, so it stays on this computer."
	case errors.Is(err, secrets.ErrKeyUnlocksSecrets), errors.Is(err, errNetworkKey), errors.Is(err, secrets.ErrKeyCarried):
		return "Its key never leaves this computer."
	case errors.Is(err, secrets.ErrSecurityKey):
		return "Its key is a security key, so it stays on this computer."
	}
	return "Its key file doesn't read, so it stays on this computer."
}

// addSSHKey keeps the key file in.Path, with its passphrase, as an SSH key.
func (a *app) addSSHKey(in AddSSHKey) {
	at, err := conf.Tilde(strings.TrimSpace(in.Path))
	if err != nil {
		a.failed("Couldn't add the SSH key", err.Error())
		return
	}
	a.withSecrets("Couldn't add the SSH key", func(v *secrets.Vault) error {
		go func() {
			it, err := addSSHKeyOff(v, at, in.Passphrase, in.Here)
			a.toLoop(func() {
				if err != nil {
					// Said with the path the user typed; logged without it.
					a.secretNotice(NoticeFailed, "Couldn't add the SSH key", sshKeyWords(err),
						"Couldn't add an SSH key: "+keyLogWords(err))
				} else {
					a.secretNotice(NoticeWorked, "SSH key added", it.Name+" is in your secrets, with its passphrase.",
						"An SSH key was added: "+it.ID)
					a.secretsEdited()
				}
				a.showVault()
			})
		}()
		return nil
	})
}

// addSSHKeyOff is addSSHKey's work, off the program's goroutine. The file at
// path is read, and nothing else: with the passphrase the secrets keep for it
// where pass is "", which is then made the SSH key, one item.
func addSSHKeyOff(v *secrets.Vault, path, pass string, here bool) (secrets.Item, error) {
	raw, err := secrets.ReadKeyFile(path)
	if err != nil {
		return secrets.Item{}, fmt.Errorf("%s doesn't read: %w", path, err)
	}
	it := secrets.Item{Name: baseName(path), Here: here}
	items, err := v.Items()
	if err != nil {
		return secrets.Item{}, err
	}
	for _, x := range items {
		if x.Kind == secrets.Passphrase && x.File == path {
			saved, err := v.Peek(x.ID)
			if err != nil {
				return secrets.Item{}, err
			}
			if pass == "" || pass == saved {
				// The passphrase kept for it: the two are one item now.
				pass, it.ID, it.Name, it.Notes, it.Here = saved, x.ID, x.Name, x.Notes, false
			}
		}
	}
	got, err := v.PutSSHKey(it, raw, pass)
	if errors.Is(err, secrets.ErrKeyPassphrase) && pass == "" {
		err = errors.New("that key has a passphrase: type it")
	}
	return got, err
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

// saveSSHKeyAs writes the key file of the SSH key in.ID at in.Path.
func (a *app) saveSSHKeyAs(in SaveSSHKeyAs) {
	at, err := conf.Tilde(strings.TrimSpace(in.Path))
	if err != nil {
		a.failed("Couldn't save the key file", err.Error())
		return
	}
	a.withSecrets("Couldn't save the key file", func(v *secrets.Vault) error {
		raw, _, err := v.SSHKeyOf(in.ID)
		if err == nil {
			err = remote.WriteKeyFile(at, raw)
		}
		if err != nil {
			a.secretNotice(NoticeFailed, "Couldn't save the key file", sshKeyWords(err),
				"Couldn't save an SSH key's file: "+in.ID)
			return nil
		}
		a.secretNotice(NoticeWorked, "Key file saved", at+" is the key, locked with its passphrase as the secrets keep it.",
			"An SSH key's file was saved: "+in.ID)
		return nil
	})
}

// changeSSHKey renames an SSH key, and locks its file anew with a new
// passphrase where one is asked for.
func (a *app) changeSSHKey(in ChangeSSHKey) {
	a.withSecrets("Couldn't change the SSH key", func(v *secrets.Vault) error {
		go func() {
			err := changeSSHKeyOff(v, in)
			a.toLoop(func() {
				switch {
				case errors.Is(err, secrets.ErrVaultChanged):
					a.secretNotice(NoticeFailed, "Not changed", "The key was changed somewhere else meanwhile. Look at it, and change it again.",
						"An SSH key wasn't changed: it changed meanwhile: "+in.ID)
				case err != nil:
					a.secretNotice(NoticeFailed, "Couldn't change the SSH key", sshKeyWords(err),
						"Couldn't change the SSH key "+in.ID+": "+keyLogWords(err))
				case in.NewPassphrase != "" || in.NoPassphrase:
					a.secretNotice(NoticeWorked, "New passphrase", "The key is locked anew with it, here and on your other computers. A copy of the file elsewhere keeps its old passphrase.",
						"An SSH key has a new passphrase: "+in.ID)
					a.secretsEdited()
				default:
					a.secretsEdited()
				}
				a.showVault()
			})
		}()
		return nil
	})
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

// sshKeyChange is what changing an SSH key takes, as the list of what a
// removed computer could read says it.
const sshKeyChange = "Make a new key, put it on the servers that take this one, and take this one off them."

// keyLogWords says err of an SSH key for the Window Log: never a path, a name
// or what the key holds.
func keyLogWords(err error) string {
	for _, known := range []error{secrets.ErrNotAKey, secrets.ErrSecurityKey, secrets.ErrKeyPassphrase, secrets.ErrKeyNoPassphrase,
		secrets.ErrKeyTooLarge, secrets.ErrKeyUnlocksSecrets, secrets.ErrKeyCarried, errNetworkKey, secrets.ErrLocked, secrets.ErrVaultChanged} {
		if errors.Is(err, known) {
			return sshKeyWords(known)
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "The file isn't there."
	}
	return "It didn't read or write."
}
