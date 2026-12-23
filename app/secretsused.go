package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/marrasen/kakel/internal/filelock"
	"github.com/marrasen/kakel/internal/newfile"
	"github.com/marrasen/kakel/secrets"
)

// What lets a synced password's first use here go without a question
// (secretsfirst.go) is written down on this computer's own disk, beside
// secrets-sync.json:
//
//   - Own marks a password made, typed, changed or imported here, or here
//     when syncing was first turned on: its value is this computer's own, and
//     it asks nowhere it goes, but at a login another computer added to it.
//   - Items are the places, user@host[:port], where each was used here, or
//     said yes to: there it asks no more.
//   - Synced says syncing is, or was, on here. Every settling writes it.
//
// Nothing else lets a password go: not what came, nor what the list on
// screen holds, nor what another kakel on the same vault settled. A value
// another computer changes drops what was noted of that item before the
// value is written here (usedSettling), so the new value asks. A note that
// is lost, as kakel quits or the disk is full, asks once more; nothing lost
// lets one go.
//
// The file is read again before each first use, and written whole, under a
// lock, from what is on the disk then: two kakels on one vault (kakel -serve
// beside the window, or KAKEL_ALONE=1) each keep what the other noted. One
// written by a newer kakel is left as it is: what is said yes to here holds
// while this kakel runs (held).
//
// A read and a write in this kakel wait for each other (usedFile), only for
// as long as the read, or the rename that puts the new file in place, takes:
// the program's goroutine reads it before a first use. Each is tried again
// for a moment where another process has the file open, as Windows refuses
// then (newfile.ReadShared). Only a file that reads and doesn't parse is
// begun again: one that can't be read is an error, and its notes stay.

// secretsUsedName is the file's name.
const secretsUsedName = "secrets-used.json"

// secretsUsedVersion is the file's version.
const secretsUsedVersion = 1

// secretsUsed is what the file holds.
type secretsUsed struct {
	Version int `json:"version"`
	// Synced says syncing was turned on here, at some time: from then on,
	// a password asks before its first use here unless this notes it.
	Synced bool `json:"synced,omitempty"`
	// Own are the items whose value is this computer's own.
	Own map[string]bool `json:"own,omitempty"`
	// Items are, by item ID, the places where each was used here, or said
	// yes to. An item listed was itself used here: typing it asks nothing.
	Items map[string][]string `json:"items,omitempty"`
	// Records are, by sync record, the item that record was here: an item
	// put back comes back under another ID, and is the same one.
	Records map[string]string `json:"records,omitempty"`
}

// errUsedNewer says the file is a newer kakel's.
var errUsedNewer = errors.New("written by a newer kakel")

// errUsedBroken says the file reads, and what it holds can't be read: it is
// begun again.
var errUsedBroken = errors.New("what it holds can't be read")

var (
	// usedMu keeps one change of the file at a time in this kakel; the
	// file's lock keeps out another kakel's.
	usedMu sync.Mutex
	// usedFile keeps a read of the file in this kakel from meeting the
	// rename of a write: on Windows the one makes the other fail.
	usedFile sync.RWMutex
	// heldMu guards held, which is, by the file's path, what was noted in
	// this kakel since it started: where the file is a newer kakel's, it is
	// what holds.
	heldMu sync.Mutex
	held   = map[string]*secretsUsed{}
)

// secretsUsedPath is where the file is, beside secrets-sync.json.
func (a *app) secretsUsedPath() (string, error) {
	p, err := a.secretsLocalPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(p), secretsUsedName), nil
}

// secretsUsedNow reads the file as it is on the disk now: none is nothing
// noted. Where it is a newer kakel's, it is what this kakel noted since it
// started, with errUsedNewer, and syncing on.
func (a *app) secretsUsedNow() (secretsUsed, error) {
	path, err := a.secretsUsedPath()
	if err != nil {
		return secretsUsed{}, err
	}
	u, err := readUsed(path)
	if errors.Is(err, errUsedNewer) {
		heldMu.Lock()
		defer heldMu.Unlock()
		out := heldAt(path).clone()
		out.Synced = true
		return out, err
	}
	return u, err
}

// readUsed reads the file at path, as no write of this kakel puts another in
// its place, and tried again while another process has it open.
func readUsed(path string) (secretsUsed, error) {
	usedFile.RLock()
	b, err := readUsedFile(path)
	usedFile.RUnlock()
	if errors.Is(err, fs.ErrNotExist) {
		return secretsUsed{Version: secretsUsedVersion}, nil
	}
	if err != nil {
		return secretsUsed{}, err
	}
	var u secretsUsed
	if err := json.Unmarshal(b, &u); err != nil {
		return secretsUsed{}, fmt.Errorf("%s: %w: %w", path, errUsedBroken, err)
	}
	if u.Version > secretsUsedVersion {
		return secretsUsed{}, fmt.Errorf("%s is of version %d: %w", path, u.Version, errUsedNewer)
	}
	if u.Version != secretsUsedVersion {
		return secretsUsed{}, fmt.Errorf("%s is of version %d, which this kakel can't read: %w", path, u.Version, errUsedBroken)
	}
	return u, nil
}

// readUsedFile is newfile.ReadShared: a test makes it fail.
var readUsedFile = newfile.ReadShared

// writeUsed puts u at path in place of what is there: written beside it
// first, and then renamed onto it as no read of this kakel has it open.
func writeUsed(path string, u secretsUsed) error {
	b, err := json.MarshalIndent(u, "", "  ")
	if err != nil {
		return err
	}
	r, err := newfile.Prepare(path, b, 0o600)
	if err != nil {
		return err
	}
	usedFile.Lock()
	defer usedFile.Unlock()
	return r.Put()
}

// heldAt is what this kakel noted of the file at path. Call with heldMu.
func heldAt(path string) *secretsUsed {
	h := held[path]
	if h == nil {
		h = &secretsUsed{Version: secretsUsedVersion}
		held[path] = h
	}
	return h
}

// clone is a copy of u that shares nothing with it.
func (u secretsUsed) clone() secretsUsed {
	out := u
	out.Own = make(map[string]bool, len(u.Own))
	for k, v := range u.Own {
		out.Own[k] = v
	}
	out.Items = make(map[string][]string, len(u.Items))
	for k, v := range u.Items {
		out.Items[k] = slices.Clone(v)
	}
	out.Records = make(map[string]string, len(u.Records))
	for k, v := range u.Records {
		out.Records[k] = v
	}
	return out
}

// noteUsed changes the file by change, under its lock, from what is on the
// disk now, and writes it before it returns. It may run on any goroutine. A
// file that reads and doesn't parse is begun again, as nothing noted but that
// syncing is on: what it held asks again. One that can't be read is an error,
// and is left as it is. A newer kakel's is left as it is, and the change
// holds while this kakel runs.
func (a *app) noteUsed(change func(*secretsUsed)) error {
	usedMu.Lock()
	defer usedMu.Unlock()
	path, err := a.secretsUsedPath()
	if err != nil {
		return err
	}
	heldMu.Lock()
	change(heldAt(path))
	heldMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	unlock, err := lockUsed(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	u, err := readUsed(path)
	switch {
	case errors.Is(err, errUsedNewer):
		return nil
	case errors.Is(err, errUsedBroken):
		log.Printf("secrets: %v: begun again, and every synced password asks before its next use", err)
		u = secretsUsed{Version: secretsUsedVersion, Synced: true}
	case err != nil:
		return err
	}
	change(&u)
	return writeUsed(path, u)
}

// usedLockWait is how long a write waits for another kakel's.
const usedLockWait = 5 * time.Second

// lockUsed takes the lock at path, waiting for another kakel's, and returns
// what lets it go. Where files can't be locked, the write goes on unlocked.
func lockUsed(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	by := time.Now().Add(usedLockWait)
	for pause := time.Millisecond; ; pause = min(2*pause, 20*time.Millisecond) {
		ok, err := filelock.Try(f)
		switch {
		case ok:
			return func() { _ = filelock.Unlock(f); _ = f.Close() }, nil
		case errors.Is(err, filelock.ErrUnsupported):
			return func() { _ = f.Close() }, nil
		case err != nil:
			_ = f.Close()
			return nil, err
		case !time.Now().Before(by):
			_ = f.Close()
			return nil, errors.New("another kakel holds " + path)
		}
		time.Sleep(pause)
	}
}

// addPlaces is have, with those of places it lacks after: never nil.
func addPlaces(have []string, places ...string) []string {
	for _, p := range places {
		if p != "" && !slices.ContainsFunc(have, func(h string) bool { return secrets.SameLogin(h, p) }) {
			have = append(have, p)
		}
	}
	if have == nil {
		have = []string{}
	}
	return have
}

// usedAt notes that the item id was used here, or said yes to, at places,
// none for no place known, as Type uses it.
func (a *app) usedAt(id string, places ...string) {
	if id == "" {
		return
	}
	err := a.noteUsed(func(u *secretsUsed) {
		if u.Items == nil {
			u.Items = map[string][]string{}
		}
		u.Items[id] = addPlaces(u.Items[id], places...)
	})
	if err != nil {
		log.Printf("secrets: note that a password was used here: %v. It asks again before its next use", err)
	}
}

// usedHere marks items made, typed, changed or imported here as this
// computer's own, with the logins each has now: a login another computer
// adds later asks.
func (a *app) usedHere(items ...secrets.Item) {
	if len(items) == 0 {
		return
	}
	if err := a.noteUsed(func(u *secretsUsed) { markOwn(u, items) }); err != nil {
		log.Printf("secrets: note that a password was saved here: %v. It asks before its next use", err)
	}
}

// markOwn marks items in u as this computer's own.
func markOwn(u *secretsUsed, items []secrets.Item) {
	if u.Own == nil {
		u.Own = map[string]bool{}
	}
	if u.Items == nil {
		u.Items = map[string][]string{}
	}
	for _, it := range items {
		if it.ID == "" {
			continue
		}
		u.Own[it.ID] = true
		u.Items[it.ID] = addPlaces(u.Items[it.ID], it.Logins...)
	}
}

// usedTurningOn notes, as this computer comes to have the synced secrets
// (turned on here, or given by another), that syncing is on, and, the first
// time, that every item here now is this computer's own. Once on, it notes
// nothing more: what was saved here meanwhile was marked as it was saved,
// and what came asks still.
func (a *app) usedTurningOn(v *secrets.Vault) error {
	items, err := v.ItemsRead()
	if err != nil {
		return err
	}
	return a.noteUsed(func(u *secretsUsed) {
		if u.Synced {
			return
		}
		u.Synced = true
		markOwn(u, items)
	})
}

// usedSettling notes, as a settling writes change to the vault file v,
// before it does, that syncing is on, and forgets what was noted of each
// item whose value another computer changed: the new value asks. It may run
// on any goroutine. An error leaves the change unwritten.
func (a *app) usedSettling(v *secrets.Vault, c secrets.SyncChange) error {
	var changed []string
	for _, e := range c.Put {
		if e.ID == "" {
			continue
		}
		if now, err := v.Peek(e.ID); err == nil && now != e.Value {
			changed = append(changed, e.ID)
		}
	}
	if u, err := a.secretsUsedNow(); err == nil && u.Synced && !slices.ContainsFunc(changed, func(id string) bool {
		_, noted := u.Items[id]
		return noted || u.Own[id]
	}) {
		return nil
	}
	return a.noteUsed(func(u *secretsUsed) {
		u.Synced = true
		for _, id := range changed {
			delete(u.Items, id)
			delete(u.Own, id)
		}
	})
}

// usedByRecord keeps, as a settling writes marks, which record each item
// noted is, and carries what was noted of an item to the one its record is
// now: one put back, here or elsewhere, comes back under another ID and is
// the one noted, its value as it was. It may run on any goroutine.
func (a *app) usedByRecord(marks []secrets.SyncMark) {
	if len(marks) == 0 {
		return
	}
	work := func(u *secretsUsed) bool {
		changed := false
		for _, mk := range marks {
			if mk.Item == "" || mk.Record == "" {
				continue
			}
			if _, ok := u.Items[mk.Item]; ok {
				if u.Records[mk.Record] != mk.Item {
					if u.Records == nil {
						u.Records = map[string]string{}
					}
					u.Records[mk.Record] = mk.Item
					changed = true
				}
				continue
			}
			if was, ok := u.Records[mk.Record]; ok && was != mk.Item {
				if places, ok := u.Items[was]; ok {
					u.Items[mk.Item] = slices.Clone(places)
					if u.Own[was] {
						u.Own[mk.Item] = true
					}
					u.Records[mk.Record] = mk.Item
					changed = true
				}
			}
		}
		return changed
	}
	u, err := a.secretsUsedNow()
	if err != nil || !work(&u) {
		return
	}
	if err := a.noteUsed(func(u *secretsUsed) { work(u) }); err != nil {
		log.Printf("secrets: note which record a password used here is: %v. One put back asks before its next use", err)
	}
}
