package app

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/secrets"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// Making SSH keys, and locking them. A new key is an
// ed25519 pair, with a passphrase typed or, when the secrets are there,
// one made up and kept in them, which unlocks it from then on without
// asking.

// Intents for SSH keys.
type (
	// MakeKey writes a new key pair at Path. Generate makes up its
	// passphrase and keeps it in the secrets; otherwise Passphrase is
	// used, and may be empty.
	MakeKey struct {
		Path, Comment, Passphrase string
		Generate                  bool
	}
	// LockKeys forgets every key unlocked, and locks the secrets.
	LockKeys struct{}
	// RemoveSavedKey takes a key file off the list of saved ones, leaving
	// the file where it is.
	RemoveSavedKey struct{ Path string }
	// AddSavedKey puts a private key file that is already there on the
	// list of saved ones, which the server form offers. A leading ~ is
	// the home folder.
	AddSavedKey struct{ Path string }
)

// mostKeptKeys is how many key files are remembered.
const mostKeptKeys = 20

// makeKey writes a new key pair.
func (a *app) makeKey(in MakeKey) error {
	// ~ read as home, and nothing else guessed: a key's place is part
	// of what keeps it private, so one not given in full is refused.
	at, err := conf.Tilde(in.Path)
	if err != nil {
		return err
	}
	if !in.Generate {
		key, err := remote.MakeKey(at, strings.TrimSpace(in.Comment), in.Passphrase)
		if err != nil {
			return err
		}
		a.keyWritten(key, false)
		return nil
	}
	a.withSecrets("Couldn't create the key", func(v *secrets.Vault) error {
		switch _, err := os.Lstat(at); {
		case err == nil:
			return fmt.Errorf("there is already a key at %s", at)
		case !errors.Is(err, os.ErrNotExist):
			return fmt.Errorf("look at %s: %w", at, err)
		}
		pass, err := secrets.NewPassword(secrets.PassphraseLength)
		if err != nil {
			return err
		}
		// A passphrase kept for a key that was at this path before is
		// for a key that is gone; it stays, but no longer claims the file.
		items, _ := v.Items()
		for _, it := range items {
			if it.File == at {
				it.File = ""
				if _, err := v.PutDetails(it); err != nil {
					return err
				}
			}
		}
		// The file first: a settling that finds the passphrase makes it an
		// SSH key that syncs where syncing is on, and only once the file is
		// there (#475).
		key, err := remote.MakeKey(at, strings.TrimSpace(in.Comment), pass)
		if err != nil {
			return err
		}
		if _, err := v.Put(secrets.Item{Name: filepath.Base(at), Kind: secrets.Passphrase, File: at}, pass); err != nil {
			// Nobody could open a key whose passphrase isn't kept.
			return errors.Join(err, os.Remove(at), os.Remove(key.Pub))
		}
		a.keyWritten(key, true)
		a.secretsEdited()
		return nil
	})
	return nil
}

// removeSavedKey takes a key file off the list offered for a server.
func (a *app) removeSavedKey(path string) error {
	if a.settings == nil {
		return errors.New("the settings could not be read, so the list can't be changed")
	}
	if err := a.settings.RemoveSavedKey(path); err != nil {
		return err
	}
	a.st.KeyFiles = a.settings.Keys()
	a.worked("Removed "+filepath.Base(path)+" from saved keys", "The key file is still at "+path+".", "")
	return nil
}

// addSavedKey puts the private key at path on the saved keys' list.
func (a *app) addSavedKey(path string) error {
	if a.settings == nil {
		return errors.New("the settings could not be read, so the list can't be changed")
	}
	path = strings.TrimSpace(path)
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[1:])
		}
	}
	path = filepath.Clean(path)
	if !IsPrivateKey(path) {
		return errors.New(path + " is not a private key file")
	}
	if err := a.settings.KeepKey(path, mostKeptKeys); err != nil {
		return err
	}
	a.st.KeyFiles = a.settings.Keys()
	a.worked("Added "+filepath.Base(path)+" to saved keys", "It is offered for servers from now on.", "")
	return nil
}

// IsPrivateKey reports whether the file at path is a private key, as
// its first line says: OpenSSH's, or PEM's, of any type.
func IsPrivateKey(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, 64)
	n, _ := io.ReadFull(f, head)
	first, _, _ := strings.Cut(string(head[:n]), "\n")
	return strings.HasPrefix(first, "-----BEGIN ") && strings.Contains(first, "PRIVATE KEY")
}

// KeysHere are the private key files in ~/.ssh, by name.
func KeysHere() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	dir := filepath.Join(home, ".ssh")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".pub") {
			continue
		}
		if p := filepath.Join(dir, e.Name()); IsPrivateKey(p) {
			out = append(out, p)
		}
	}
	return out
}

// keyWritten keeps a new key's file in the list, and says how to
// install it.
func (a *app) keyWritten(key remote.NewKey, savedPassphrase bool) {
	if a.settings != nil {
		if err := a.settings.KeepKey(key.Path, mostKeptKeys); err != nil {
			a.failed("Key created, but not added to the list", err.Error())
		}
		// Offered for the next server from now on, not from the next run.
		a.st.KeyFiles = a.settings.Keys()
	}
	var b strings.Builder
	b.WriteString("Private key: " + key.Path + "\nPublic key: " + key.Pub + "\n\n")
	b.WriteString("Its public key line:\n" + key.Line + "\n\n")
	if savedPassphrase {
		b.WriteString("The passphrase is saved in your secrets.\n\n")
	}
	b.WriteString("To install it on a server, run ssh-copy-id -i " + key.Pub + " user@host, or add its public key line to ~/.ssh/authorized_keys there.\n\n")
	b.WriteString(`For OpenSSH on Windows, add it to %USERPROFILE%\.ssh\authorized_keys, unless that account is an administrator, and then only to %ProgramData%\ssh\administrators_authorized_keys. Either file has to be readable by its owner alone, or sshd ignores it and says nothing about why.`)
	if at, err := serve.AuthorizedKeysPath(); err == nil {
		b.WriteString("\n\nTo let it use " + settings.EverythingShare + " on this computer, add it to " + at + ".")
	}
	line := key.Line
	go func() {
		ans, err := a.ask(a.ctx, Ask{Title: "SSH key created", Icon: "key-round", Text: b.String(), Yes: "Copy Public Key", No: "Close"})
		if err == nil && ans.Yes {
			a.events <- func() { a.worked("Public key copied", key.Pub, line) }
		}
	}()
}

// lockKeys forgets every key unlocked, and locks the secrets.
func (a *app) lockKeys() {
	a.ring.Lock()
	a.lockSecrets()
	a.worked("SSH keys locked", "Each asks for its passphrase again when next used.", "")
}
