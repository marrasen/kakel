package secrets

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/marrasen/kakel/internal/newfile"
	"github.com/marrasen/kakel/internal/unhurried"
)

// Name is what the vault file is called inside kakel's directory.
const Name = "secrets.json"

// fileVersion is the format written. A file from a later version is
// refused rather than guessed at: it holds the only copy of somebody's
// passwords. One that syncs is written as syncedVersion (sync.go).
const fileVersion = 1

// rename is newfile.Rename, which tries again while the vault file is open
// elsewhere for a moment, as Windows refuses then; replaced in a test that
// makes the last step of a save fail.
var rename = newfile.Rename

// file is the vault as it sits on disk.
//
// Everything here is either public or sealed. The slots say which keys
// open the vault and hold the data key wrapped for each; Sealed is the
// items under that data key.
type file struct {
	Version int    `json:"version"`
	Slots   []slot `json:"slots"`
	Nonce   []byte `json:"nonce"`
	Sealed  []byte `json:"sealed"`
}

// slot is one key that opens the vault.
//
// Challenge is what the key signs; Salt separates the slot key from the
// signature; Wrapped is the data key under that slot key. Fingerprint
// is there so the vault can say which key it wants without trying every
// key it is offered, and KeyFile is where that key was, so the window
// can offer to unlock the right one rather than asking which.
type slot struct {
	Kind        string `json:"kind"`
	Fingerprint string `json:"fingerprint"`
	KeyFile     string `json:"keyfile,omitempty"`
	Challenge   []byte `json:"challenge"`
	Salt        []byte `json:"salt"`
	Nonce       []byte `json:"nonce"`
	Wrapped     []byte `json:"wrapped"`

	// Time, Memory and Threads are what a passphrase slot's key cost to
	// derive, and nothing on a key's. They are written down rather than
	// assumed so that raising them later does not shut anybody out of a
	// vault sealed under the old ones.
	Time    uint32 `json:"time,omitempty"`
	Memory  uint32 `json:"memory,omitempty"`
	Threads uint8  `json:"threads,omitempty"`
}

// slotKindSSH is a slot opened by an SSH key. The other is
// slotKindPassphrase, which is opened by something the user knows.
//
// Fingerprint names the key on one of these. On a passphrase slot
// there is nothing to fingerprint, so it holds a name drawn at random
// instead: what it is for either way is saying which slot to remove.
const slotKindSSH = "ssh"

// readFile reads a vault file. A missing file is reported as
// os.ErrNotExist for the caller to tell apart from a broken one.
func readFile(path string) (*file, error) {
	// Tried again while another process has it open (newfile.ReadShared).
	raw, err := newfile.ReadShared(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		return nil, fmt.Errorf("secrets: read %s: %w", path, err)
	}
	var f file
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("secrets: read %s: %w", path, err)
	}
	if f.Version > syncedVersion {
		return nil, fmt.Errorf(
			"secrets: %s was written by a newer kakel (version %d, this one reads %d)",
			path, f.Version, syncedVersion)
	}
	if len(f.Slots) == 0 {
		return nil, fmt.Errorf("secrets: %s has no key that opens it", path)
	}
	return &f, nil
}

// writeFile writes a vault file, replacing whatever was there.
//
// Through a temporary file in the same directory and a rename, so a
// crash leaves either the old vault or the new one and never half of
// either. Every failure is returned: a vault whose save went wrong and
// said nothing is a vault the user thinks holds something it does not.
func writeFile(path string, f *file) error {
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return fmt.Errorf("secrets: write %s: %w", path, err)
	}
	return writeRaw(path, raw)
}

// writeRaw writes raw at path as writeFile does: whole, or not at all.
func writeRaw(path string, raw []byte) error {
	// A test stops a process here, as between two writes.
	if err := newfile.Step(path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("secrets: create somewhere for %s: %w", path, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.new")
	if err != nil {
		return fmt.Errorf("secrets: write %s: %w", path, err)
	}
	name := tmp.Name()
	// Only the user, before anything is in it.
	if err := tmp.Chmod(0o600); err != nil && !errors.Is(err, os.ErrInvalid) {
		return fmt.Errorf("secrets: write %s: %w",
			path, errors.Join(err, tmp.Close(), os.Remove(name)))
	}
	if _, err := tmp.Write(raw); err != nil {
		return fmt.Errorf("secrets: write %s: %w",
			path, errors.Join(err, tmp.Close(), os.Remove(name)))
	}
	// Flushed before the rename, or a crash can leave the new name
	// pointing at an empty file.
	if err := unhurried.Sync(tmp); err != nil {
		return fmt.Errorf("secrets: write %s: %w",
			path, errors.Join(err, tmp.Close(), os.Remove(name)))
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("secrets: write %s: %w",
			path, errors.Join(err, os.Remove(name)))
	}
	if err := rename(name, path); err != nil {
		return fmt.Errorf("secrets: write %s: %w",
			path, errors.Join(err, os.Remove(name)))
	}
	return nil
}
