package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/internal/newfile"
)

// What this computer keeps of syncing the secrets, on its own disk: in
// kakel's private folder, which doesn't roam, beside the secrets kept on this
// computer only; beside the vault when a test says where the vault is. It
// names items by their IDs, never by name, and holds no value.

// secretsLocalName is the file's name.
const secretsLocalName = "secrets-sync.json"

// secretsLocal is what the file holds.
type secretsLocal struct {
	// Came are the synced passwords that came from another computer and
	// weren't used here yet, by item ID, each with the computer it came
	// from where that is known: the first use asks (secretsfirst.go).
	Came map[string]string `json:"came,omitempty"`
	// Mine are the items made or used here since syncing was turned on,
	// by item ID: none of them asks.
	Mine map[string]bool `json:"mine,omitempty"`
	// Change is what a computer removed could read, to change, nil for
	// none (secretschange.go). Shows counts the times the user asked to
	// see it.
	Change *changeList `json:"change,omitempty"`
	Shows  uint64      `json:"shows,omitempty"`
}

// secretsLocalPath is where the file is.
func (a *app) secretsLocalPath() (string, error) {
	if a.secretsAt != "" {
		return filepath.Join(filepath.Dir(a.secretsAt), secretsLocalName), nil
	}
	dir, err := conf.Private()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, secretsLocalName), nil
}

// secretsLocalRead reads the file, once. One that can't be read is logged,
// and what there is goes on from nothing.
func (a *app) secretsLocalRead() {
	if a.sync.read {
		return
	}
	a.sync.read = true
	path, err := a.secretsLocalPath()
	if err != nil {
		log.Printf("secrets: read what syncing keeps here: %v", err)
		return
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err == nil {
		err = json.Unmarshal(b, &a.sync.local)
	}
	if err != nil {
		log.Printf("secrets: read what syncing keeps here, %s: %v", path, err)
	}
}

// secretsLocalSave writes the file. A failure is logged: what it holds is
// for the user's sake, and nothing is lost by it that the vault holds.
func (a *app) secretsLocalSave() {
	a.secretsLocalRead()
	path, err := a.secretsLocalPath()
	if err == nil {
		var b []byte
		if b, err = json.MarshalIndent(a.sync.local, "", "  "); err == nil {
			if err = os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
				err = newfile.Replace(path, b, 0o600)
			}
		}
	}
	if err != nil {
		log.Printf("secrets: keep what syncing keeps here: %v", err)
	}
}
