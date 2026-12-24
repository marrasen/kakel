package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/internal/newfile"
	"github.com/marrasen/kakel/network"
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
	// Places are the logins, user@host[:port], that another computer
	// added to a synced password and that weren't used here yet, by item
	// ID, and PlaceFrom the computer that added them where known: a
	// sign-in at one asks first, also where the password was used here
	// before (secretsfirst.go).
	Places    map[string][]string `json:"places,omitempty"`
	PlaceFrom map[string]string   `json:"placeFrom,omitempty"`
	// Lists are the lists of what removed computers could read, by network
	// ID, as this computer knows each, with the ticks made here that the
	// others may not have yet: the same on every computer of the network
	// that syncs the secrets, and this computer's alone where syncing is
	// off (secretschange.go). The file goes by the vault, which may go from
	// one network to another: no network's list goes to another. Seen
	// are the computers on it whose question the user saw here
	// (network.ChangeRemoved.Key). Change is the list as a kakel kept it
	// before lists were synced, to carry over.
	// Settled are the computers on it that a settling put together with
	// the others' copies: before, this computer may lack what the others
	// know of it, and doesn't call it done.
	Lists   map[string]network.SecretChange `json:"lists,omitempty"`
	Seen    []string                        `json:"seen,omitempty"`
	Settled []string                        `json:"settled,omitempty"`
	Change  *changeList                     `json:"change,omitempty"`
	// Edited are the items changed with Edit whose records the list didn't
	// have yet, by item ID, each with when, in Unix seconds: the next
	// settling that says the record ticks it off (editsCame).
	Edited map[string]int64 `json:"edited,omitempty"`
	// Refused is the kakel that refused this one's question to be let in,
	// by device ID, until the switch is turned on again or it is let in.
	Refused string `json:"refused,omitempty"`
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
	// Tried again while another kakel has it open (newfile.ReadShared).
	b, err := newfile.ReadShared(path)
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

// secretsLocalSave writes the file, off the program's goroutine, which never
// waits for the disk: what it holds is taken now, and a write taken later
// goes over it. A failure is logged: what it holds is for the user's sake,
// and nothing is lost by it that the vault holds.
//
// The list in the file is joined with the one written there, as another kakel
// on the same vault file may have written its ticks meanwhile.
func (a *app) secretsLocalSave() { a.secretsLocalSaveThen(nil) }

// secretsLocalSaveThen is secretsLocalSave, and then, once what it holds is on
// the disk, by this write or a later one, then runs, off the program's
// goroutine. Where the write failed it doesn't.
func (a *app) secretsLocalSaveThen(then func()) {
	a.secretsLocalRead()
	path, err := a.secretsLocalPath()
	var b []byte
	if err == nil {
		b, err = json.MarshalIndent(a.sync.local, "", "  ")
	}
	if err != nil {
		log.Printf("secrets: keep what syncing keeps here: %v", err)
		return
	}
	w := &a.sync.writes
	w.mu.Lock()
	w.taken++
	n := w.taken
	w.mu.Unlock()
	w.wg.Go(func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if n < w.wrote {
			// A later one is on the disk already.
			if w.ok && then != nil {
				then()
			}
			return
		}
		w.wrote = n
		err := os.MkdirAll(filepath.Dir(path), 0o700)
		if err == nil {
			err = newfile.Replace(path, joinedLocal(path, b), 0o600)
		}
		if w.ok = err == nil; err != nil {
			log.Printf("secrets: keep what syncing keeps here: %v", err)
			return
		}
		if then != nil {
			then()
		}
	})
}

// joinedLocal is b, what the file is to hold, with the list in it joined with
// the one the file at path holds, and the computers seen there: another kakel
// on the same vault file may have written them. b as it is where the file
// doesn't read.
func joinedLocal(path string, b []byte) []byte {
	disk, err := newfile.ReadShared(path)
	if err != nil {
		return b
	}
	var was, now secretsLocal
	if json.Unmarshal(disk, &was) != nil || json.Unmarshal(b, &now) != nil || len(was.Lists) == 0 && len(was.Seen) == 0 && len(was.Settled) == 0 {
		return b
	}
	for net, c := range was.Lists {
		if now.Lists == nil {
			now.Lists = map[string]network.SecretChange{}
		}
		now.Lists[net] = network.JoinChange(c, now.Lists[net])
	}
	for _, k := range was.Seen {
		if !slices.Contains(now.Seen, k) {
			now.Seen = append(now.Seen, k)
		}
	}
	for _, k := range was.Settled {
		if !slices.Contains(now.Settled, k) {
			now.Settled = append(now.Settled, k)
		}
	}
	out, err := json.MarshalIndent(now, "", "  ")
	if err != nil {
		return b
	}
	return out
}

// localWrites are the writes of the file under way: one at a time, the
// latest taken last.
type localWrites struct {
	mu           sync.Mutex
	wg           sync.WaitGroup
	taken, wrote uint64
	// ok says the last write got to the disk.
	ok bool
}
