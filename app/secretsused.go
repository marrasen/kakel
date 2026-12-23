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

// What a synced password's first use here may skip the question for
// (secretsfirst.go) is written down on this computer's own disk, beside
// secrets-sync.json: the places, user@host[:port], where each password was
// used, saved or typed on this computer. Nothing else lets a password go
// without a question: not what came, nor what the list on screen holds, nor
// what another kakel on the same vault settled. A note that is lost, as
// kakel quits or the disk is full, asks once more; nothing lost lets one go.
//
// The file is read again before each first use, and written whole, under a
// lock, from what is on the disk then: two kakels on one vault (kakel -serve
// beside the window, or KAKEL_ALONE=1) each keep what the other noted.

// secretsUsedName is the file's name.
const secretsUsedName = "secrets-used.json"

// secretsUsedVersion is the file's version: one without it was never written.
const secretsUsedVersion = 1

// secretsUsed is what the file holds.
type secretsUsed struct {
	Version int `json:"version"`
	// Synced says syncing was turned on here, at some time: from then on,
	// a password asks before its first use here unless Items notes it.
	// Before, nothing could come from elsewhere, and nothing asks.
	Synced bool `json:"synced,omitempty"`
	// Items are, by item ID, the places where each was used, saved or
	// typed here. An item listed was itself used here: typing it asks
	// nothing. A place listed signs in with no question.
	Items map[string][]string `json:"items,omitempty"`
	// Records are, by sync record, the item listed in Items that record
	// was here: an item put back comes back under another ID, and is the
	// same one, used here as it was.
	Records map[string]string `json:"records,omitempty"`
}

// usedMu keeps one write of the file at a time in this kakel; the file's
// lock keeps out another kakel's.
var usedMu sync.Mutex

// secretsUsedPath is where the file is, beside secrets-sync.json.
func (a *app) secretsUsedPath() (string, error) {
	p, err := a.secretsLocalPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(p), secretsUsedName), nil
}

// secretsUsedNow reads the file as it is on the disk now. Where there is
// none yet, it is made up from what was there before it: syncing was on if
// secrets-sync.json is there, or it is on now (syncOn), and the items noted
// there as this computer's own were used here, at no place known.
func (a *app) secretsUsedNow(syncOn bool) (secretsUsed, error) {
	path, err := a.secretsUsedPath()
	if err != nil {
		return secretsUsed{}, err
	}
	b, err := os.ReadFile(path)
	if err == nil {
		var u secretsUsed
		if err := json.Unmarshal(b, &u); err != nil {
			return secretsUsed{}, fmt.Errorf("%s: %w", path, err)
		}
		if u.Version != secretsUsedVersion {
			return secretsUsed{}, fmt.Errorf("%s is of version %d, which this kakel can't read", path, u.Version)
		}
		u.Synced = u.Synced || syncOn
		return u, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return secretsUsed{}, err
	}
	u := secretsUsed{Version: secretsUsedVersion, Synced: syncOn}
	lp, err := a.secretsLocalPath()
	if err != nil {
		return secretsUsed{}, err
	}
	b, err = os.ReadFile(lp)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return u, nil
	case err != nil:
		return secretsUsed{}, err
	}
	var was secretsLocal
	if err := json.Unmarshal(b, &was); err != nil {
		return secretsUsed{}, fmt.Errorf("%s: %w", lp, err)
	}
	u.Synced = true
	for id, mine := range was.Mine {
		if mine {
			if u.Items == nil {
				u.Items = map[string][]string{}
			}
			u.Items[id] = nil
		}
	}
	return u, nil
}

// noteUsed changes the file by change, under its lock, from what is on the
// disk now, and writes it before it returns. It may run on any goroutine. A
// note it couldn't write is logged and said: that place asks again.
func (a *app) noteUsed(change func(*secretsUsed)) error {
	usedMu.Lock()
	defer usedMu.Unlock()
	path, err := a.secretsUsedPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	unlock, err := lockUsed(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	u, err := a.secretsUsedNow(false)
	if err != nil {
		return err
	}
	change(&u)
	b, err := json.MarshalIndent(u, "", "  ")
	if err != nil {
		return err
	}
	return newfile.Replace(path, b, 0o600)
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

// usedAt notes that the item id was used here, at places, none for no place
// known, as Type uses it.
func (a *app) usedAt(id string, places ...string) {
	if id == "" {
		return
	}
	err := a.noteUsed(func(u *secretsUsed) {
		if u.Items == nil {
			u.Items = map[string][]string{}
		}
		have := u.Items[id]
		for _, p := range places {
			if p != "" && !slices.ContainsFunc(have, func(h string) bool { return secrets.SameLogin(h, p) }) {
				have = append(have, p)
			}
		}
		if have == nil {
			have = []string{}
		}
		u.Items[id] = have
	})
	if err != nil {
		log.Printf("secrets: note that a password was used here: %v. It asks again before its next use", err)
	}
}

// usedHere notes items saved or changed here: each was used here, at every
// login it has.
func (a *app) usedHere(items ...secrets.Item) {
	for _, it := range items {
		a.usedAt(it.ID, it.Logins...)
	}
}

// usedTurningOn notes, as syncing is turned on here, that it is, and, the
// first time, that every item here now was here before, at every login it
// has: none of them asks. Turned on again, it notes nothing more: what was
// saved here meanwhile was noted as it was saved, and what came before
// asks still.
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
		if u.Items == nil {
			u.Items = map[string][]string{}
		}
		for _, it := range items {
			// Those kept on this computer only too: one may sync later.
			have := u.Items[it.ID]
			for _, l := range it.Logins {
				if !slices.ContainsFunc(have, func(h string) bool { return secrets.SameLogin(h, l) }) {
					have = append(have, l)
				}
			}
			if have == nil {
				have = []string{}
			}
			u.Items[it.ID] = have
		}
	})
}

// usedByRecord keeps, as a settling writes marks, which record each item
// noted in Items is, and carries what was noted of an item to the one its
// record is now: one put back, here or elsewhere, comes back under another
// ID and was used here as it was. It may run on any goroutine.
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
					u.Records[mk.Record] = mk.Item
					changed = true
				}
			}
		}
		return changed
	}
	u, err := a.secretsUsedNow(false)
	if err != nil || !work(&u) {
		return
	}
	if err := a.noteUsed(func(u *secretsUsed) { work(u) }); err != nil {
		log.Printf("secrets: note which record a password used here is: %v. One put back asks before its next use", err)
	}
}
