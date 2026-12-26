// Package keyseal keeps a small secret on disk, a kakel's network keys,
// sealed the best way the computer offers: with Windows' DPAPI, with a
// key kept in the system keyring on Linux and macOS, or, where there is
// neither, in a file only the user may read.
//
// DPAPI and the keyring tie the secret to the user's sign-in on this
// computer, so a copy of the file alone, from a backup or a stolen disk
// read elsewhere, does not open. A plain file is as safe as the disk's
// own encryption, and kakel says so where it shows the keys.
package keyseal

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"strings"
	"sync/atomic"

	"github.com/marrasen/kakel/internal/newfile"
	"github.com/marrasen/kakel/internal/sealbox"
)

// How says how a secret is sealed.
type How string

// The ways a secret is sealed.
const (
	// DPAPI is Windows' data protection: only this user, signed in on
	// this computer, opens it.
	DPAPI How = "dpapi"
	// Keyring is the system keyring (the Secret Service on Linux, the
	// login keychain on macOS), which holds the key the file is sealed
	// with.
	Keyring How = "keyring"
	// Plain is a file only the user may read, with nothing more.
	Plain How = "plain"
)

// Words says how a secret is kept, as a sentence's end: "sealed with
// Windows' DPAPI".
func (h How) Words() string {
	switch h {
	case DPAPI:
		return "sealed with Windows' DPAPI, for this user on this computer"
	case Keyring:
		return "sealed with a key in the system keyring"
	}
	return "in a file only you can read, as this computer has no keyring for them"
}

// Off keeps every secret in a plain file, for tests: they must not
// write to the keyring of the person running them. Unit tests set it in
// TestMain; the end-to-end tests start their kakels with
// KAKEL_KEYSEAL=off, which sets it.
var Off = os.Getenv("KAKEL_KEYSEAL") == "off"

// file is what Write puts on disk.
type file struct {
	Seal How    `json:"seal"`
	Data []byte `json:"data"`
	// Nonce is the sealbox nonce of a secret sealed with a key in the
	// keyring.
	Nonce []byte `json:"nonce,omitempty"`
	// Entry is the keyring's entry with that key, "" for the id alone: another
	// file had that one (entryFor).
	Entry string `json:"entry,omitempty"`
}

// entry is the keyring's entry that holds the key of f, which id names.
func (f file) entry(id string) string { return cmp.Or(f.Entry, id) }

// KeyringError says that the system keyring doesn't give the key that the secret at
// Path is sealed with: it may be locked.
type KeyringError struct {
	Path string
	Err  error
}

func (e *KeyringError) Error() string {
	return fmt.Sprintf("the key that opens %s is not in the system keyring: %v", e.Path, e.Err)
}

func (e *KeyringError) Unwrap() error { return e.Err }

// errNoStore says the computer offers no store: the secret goes in a
// plain file.
var errNoStore = errors.New("keyseal: no keyring here")

// errNoKey says that the keyring answers, and has no such entry.
var errNoKey = errors.New("no such entry")

// entryFor is the keyring's entry for a key made now for id: id, unless the
// keyring has a key there, or may have one. That is another file's, as of a
// network's folder that was set aside, and nobody could open it again without it.
func entryFor(id string) string {
	if _, err := getKey(id); errors.Is(err, errNoKey) || errors.Is(err, errNoStore) {
		return id
	}
	return id + "-" + strings.ToLower(rand.Text()[:8])
}

// Write puts secret at path, sealed the best way the computer offers,
// and says how. id names the entry in the keyring. A key that is there under it
// already stays. Nothing may be at path already.
func Write(path, id string, secret []byte) (How, error) {
	f := sealed(path, id, secret)
	body, err := json.Marshal(f)
	if err != nil {
		return "", err
	}
	if err := newfile.Write(path, body, 0o600); err != nil {
		if f.Seal == Keyring {
			_ = forgetKey(f.entry(id))
		}
		return "", err
	}
	return f.Seal, nil
}

// Replace is Write in place of the secret at path, or with none there: the old
// one stays whole when the new one can't be written, as on a full disk, and
// after a crash the one or the other is there.
func Replace(path, id string, secret []byte) (How, error) {
	body, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Write(path, id, secret)
	}
	if err != nil {
		return "", err
	}
	var old, f file
	var key []byte
	if json.Unmarshal(body, &old) == nil && old.Seal == Keyring {
		// With the key there: another under its name would shut the old one.
		// When it can't be read nobody opens the old one now, and the new one
		// is sealed as any.
		key, _ = getKey(old.entry(id))
	}
	if key != nil {
		nonce, box, err := sealbox.Seal(key, secret, []byte(id))
		if err != nil {
			return "", err
		}
		f = file{Seal: Keyring, Data: box, Nonce: nonce, Entry: old.Entry}
	} else {
		f = sealed(path, id, secret)
	}
	if body, err = json.Marshal(f); err != nil {
		return "", err
	}
	if err := replaceFile(path, body, 0o600); err != nil {
		if f.Seal == Keyring && key == nil {
			_ = forgetKey(f.entry(id))
		}
		return "", err
	}
	return f.Seal, nil
}

// replaceFile is newfile.Replace. A test has the disk be full.
var replaceFile = newfile.Replace

// noStoreSaid says that no keyring answering was said in this run.
var noStoreSaid atomic.Bool

// sealed is secret sealed the best way the computer offers, for path.
func sealed(path, id string, secret []byte) file {
	f := file{Seal: Plain, Data: secret}
	if !Off {
		sealed, err := seal(id, secret)
		switch {
		case err == nil:
			f = sealed
		case err == errNoStore: //nolint:errorlint // Bare, it means this computer has no keyring at all: nothing to say.
		case errors.Is(err, errNoStore):
			// No keyring answered, as on a server with no desktop: one
			// sentence, which a person reads where -serve -install runs,
			// once a run, however many keys are kept.
			if noStoreSaid.CompareAndSwap(false, true) {
				log.Printf("No system keyring answered, so kakel keeps its keys in a file only you can read.")
			}
		default:
			// A keyring that failed: say why, as the keys go in a plain
			// file instead. The log is the Window Log.
			log.Printf("keyseal: the system keyring didn't take the key for %s, so it is kept in a plain file: %v", path, err)
		}
	}
	return f
}

// Read opens the secret Write put at path. id is the one given to
// Write.
func Read(path, id string) ([]byte, How, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	var f file
	if err := json.Unmarshal(body, &f); err != nil {
		return nil, "", fmt.Errorf("%s is damaged: %w", path, err)
	}
	switch f.Seal {
	case Plain:
		return f.Data, Plain, nil
	case DPAPI:
		plain, err := unprotect(f.Data)
		if err != nil {
			return nil, "", fmt.Errorf("open %s with Windows' DPAPI: %w", path, err)
		}
		return plain, DPAPI, nil
	case Keyring:
		key, err := getKey(f.entry(id))
		if err != nil {
			return nil, "", &KeyringError{Path: path, Err: err}
		}
		plain, err := sealbox.Open(key, f.Nonce, f.Data, []byte(id))
		if err != nil {
			return nil, "", fmt.Errorf("the key in the system keyring does not open %s", path)
		}
		return plain, Keyring, nil
	}
	return nil, "", fmt.Errorf("%s is sealed a way this kakel does not know (%q)", path, f.Seal)
}

// Remove takes away the file at path, and its key from the keyring when
// it has one there.
func Remove(path, id string) error {
	body, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		var f file
		if json.Unmarshal(body, &f) == nil && f.Seal == Keyring {
			_ = forgetKey(f.entry(id))
		}
	}
	return newfile.Remove(path)
}

// seal seals secret with the store the computer offers.
func seal(id string, secret []byte) (file, error) {
	if b, err := protect(secret); err == nil {
		return file{Seal: DPAPI, Data: b}, nil
	} else if !errors.Is(err, errNoStore) {
		return file{}, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return file{}, err
	}
	at := entryFor(id)
	if err := setKey(at, key); err != nil {
		return file{}, err
	}
	// Read back, so a keyring that takes a key and loses it is found now.
	if back, err := getKey(at); err != nil || string(back) != string(key) {
		_ = forgetKey(at)
		return file{}, fmt.Errorf("%w: the keyring lost the key it was given", errNoStore)
	}
	nonce, box, err := sealbox.Seal(key, secret, []byte(id))
	if err != nil {
		_ = forgetKey(at)
		return file{}, err
	}
	f := file{Seal: Keyring, Data: box, Nonce: nonce}
	if at != id {
		f.Entry = at
	}
	return f, nil
}
