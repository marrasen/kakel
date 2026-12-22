package secrets

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strconv"
)

// Items kept on this computer only (review/secrets-versions.md, "Kept on
// this computer only").
//
// A password or note the user keeps on this computer only is not in the
// vault file at all. It is moved out of it, into a file of this computer's
// own: HereName, in the folder that doesn't roam (conf.Private), sealed
// with the vault's data key as the vault file is, and written the same
// way, whole or not at all. So an older kakel, a backup of the vault file,
// another program that writes the vault file anew, or another computer
// that shares the vault file never holds a kept value, and the code that
// syncs the vault file never sees one: there is nothing in the vault file
// to lose or misread.
//
// Every way into the vault reads the two as one list: Items, Secret,
// PasswordFor, PassphraseFor, Everything, Put, PutDetails and Remove. A
// kept item says so with Item.Here.
//
// The data key is the vault's for good: a key added or removed, or a
// passphrase, wraps the same data key again, so this file stays sealed
// right. A vault made anew has another data key, and this file then
// doesn't open: that is logged and said (HereTrouble), and the file is
// kept as it is, never emptied. Keeping another item here then sets it
// aside under another name first, and says so.

// HereName is what the file of the items kept on this computer only is
// called, in this computer's private folder.
const HereName = "secrets-here.json"

// hereVersion is the format of HereName.
const hereVersion = 1

// hereExtra binds the file's seal to what it is: the vault file's can't
// stand in for it.
var hereExtra = []byte("kakel: secrets kept on this computer only")

// hereFile is HereName as it sits on disk.
type hereFile struct {
	Version int    `json:"version"`
	Nonce   []byte `json:"nonce"`
	Sealed  []byte `json:"sealed"`
}

// hereContents is what is sealed in it.
type hereContents struct {
	// Saves counts the times it has been written, as contents.Saves does.
	Saves   uint64      `json:"saves,omitempty"`
	Entries []hereEntry `json:"entries"`
	// Gone are the synced records of kept items removed here.
	Gone []HereGone `json:"gone,omitempty"`
}

// hereEntry is an item kept here, with what it was.
type hereEntry struct {
	entry
	// Was is the synced record it was when it was kept, if any.
	Was Kept `json:"was,omitzero"`
	// Moving is the ID it had in the vault file, while the vault file may
	// not say yet that it left: a stop came between the two writes. And
	// Leaving says that it is on its way into the vault file. Each is
	// settled at the next read (settleMoves).
	Moving  string `json:"moving,omitempty"`
	Leaving bool   `json:"leaving,omitempty"`
}

// Kept is which synced record an item kept here was when it was kept.
type Kept struct {
	// Item is its ID in this computer's file, in SyncView.Kept alone.
	Item string `json:"-"`
	// Network is the network's ID, Record the record's, and Version and
	// From what this computer's mark said of it then: the version the item
	// was last the same as, and what that was made from. Record is "" for
	// an item that was never synced.
	Network string   `json:"network,omitempty"`
	Record  string   `json:"record,omitempty"`
	Version string   `json:"version,omitempty"`
	From    []string `json:"from,omitempty"`
}

// HereGone is the synced record of an item kept here that Remove took from
// this computer: the others keep theirs, and it isn't put in the vault file
// here (netmember).
type HereGone struct {
	Network string `json:"network"`
	Record  string `json:"record"`
	Version string `json:"version,omitempty"`
	// At is when it was removed, in Unix milliseconds.
	At int64 `json:"at"`
}

// Keep is an item that goes from the vault file to this computer's own file
// (SyncChange.KeepHere).
type Keep struct {
	// Item is its ID in the vault file, and To its ID from now on: a new
	// one, which no copy of the vault file has, so a backup put back never
	// has an item by the kept one's ID.
	Item, To string
	// Was is the synced record it was, if any.
	Was Kept
}

// errNoHere says that this vault keeps nothing on this computer only.
var errNoHere = errors.New("secrets: these secrets keep nothing on this computer only")

// KeepHereAt says where this computer keeps the items kept on it only:
// path, a file named HereName in its private folder. A vault that is never
// told keeps none, as the vault another kakel carries. Where the vault is
// open already, the file is read now.
func (v *Vault) KeepHereAt(path string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.herePath = path
	if v.data != nil {
		v.loadHere()
	}
}

// HerePath is where the items kept on this computer only are, "" for
// nowhere.
func (v *Vault) HerePath() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.herePath
}

// HereTrouble says, in a line for the user, why the items kept on this
// computer only can't be read, or where they were set aside: "" for
// nothing to say.
func (v *Vault) HereTrouble() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	switch {
	case v.hereErr != nil && errors.Is(v.hereErr, ErrWrongKey):
		return "The secrets kept on this computer only are in " + v.herePath + ", which these secrets don't open. It is left as it is; keeping another secret here sets it aside."
	case v.hereErr != nil:
		return "The secrets kept on this computer only can't be read: " + v.hereErr.Error() + ". Nothing is changed in " + v.herePath + "."
	case v.hereAside != "":
		return "The secrets kept on this computer only that these secrets didn't open were set aside in " + v.hereAside + "."
	case !v.hereLost.IsZero():
		return "The file of the secrets kept on this computer only, " + v.herePath + ", was deleted at " + v.hereLost.Format("15:04") + ", and was written again from the secrets open."
	}
	return ""
}

// loadHere reads the file of the items kept here, with the data key. A file
// that isn't there is none kept. One that doesn't read is logged, and kept
// as it is: hereErr says why, and nothing writes over it. The caller holds
// the lock, with the vault open.
func (v *Vault) loadHere() {
	was := v.hereErr
	v.here, v.hereGone, v.hereSaves, v.hereErr = nil, nil, 0, nil
	if v.herePath == "" {
		return
	}
	c, err := v.readHere()
	switch {
	case errors.Is(err, os.ErrNotExist):
		return
	case err != nil:
		v.hereErr = err
		// Read again at every refresh: logged once for each way it fails.
		if was == nil || was.Error() != err.Error() {
			log.Printf("secrets: the secrets kept on this computer only, in %s, can't be read, and are left as they are: %v", v.herePath, err)
		}
		return
	}
	v.here, v.hereGone, v.hereSaves = c.Entries, c.Gone, c.Saves
	v.settleMoves()
}

// readHere reads and opens the file of the items kept here.
func (v *Vault) readHere() (hereContents, error) {
	raw, err := os.ReadFile(v.herePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return hereContents{}, err
		}
		return hereContents{}, fmt.Errorf("read %s: %w", v.herePath, err)
	}
	var f hereFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return hereContents{}, fmt.Errorf("read %s: %w", v.herePath, err)
	}
	if f.Version > hereVersion {
		return hereContents{}, fmt.Errorf("%s was written by a newer kakel (version %d, this one reads %d)", v.herePath, f.Version, hereVersion)
	}
	plain, err := unseal(v.data, f.Nonce, f.Sealed, hereExtra)
	if err != nil {
		return hereContents{}, fmt.Errorf("open %s: %w", v.herePath, err)
	}
	defer wipe(plain)
	var c hereContents
	if err := json.Unmarshal(plain, &c); err != nil {
		return hereContents{}, fmt.Errorf("read what is in %s: %w", v.herePath, err)
	}
	return c, nil
}

// refreshHere reads the file again where another window of this computer
// wrote it since, or where it didn't read last time. The caller holds the
// lock.
func (v *Vault) refreshHere() {
	if v.herePath == "" || v.data == nil {
		return
	}
	if v.hereErr != nil {
		v.loadHere()
		return
	}
	c, err := v.readHere()
	if errors.Is(err, os.ErrNotExist) && v.hereSaves > 0 {
		// Deleted while open: written again from what is open, never let
		// go empty.
		v.hereLost = v.now()
		log.Printf("secrets: %s, of the secrets kept on this computer only, is gone: it is written again from those open", v.herePath)
		if err := v.saveHere(); err != nil {
			log.Printf("secrets: write the secrets kept on this computer only: %v", err)
		}
		return
	}
	if err != nil || c.Saves <= v.hereSaves {
		return
	}
	v.here, v.hereGone, v.hereSaves = c.Entries, c.Gone, c.Saves
	v.settleMoves()
}

// settleMoves finishes, or takes back, a move between the vault file and
// this computer's file that a stop cut between its two writes (ApplySync).
// An item on its way here whose ID the vault file still has stays there, as
// it was: what it holds is in the vault file. One on its way into the vault
// file that is there now is there alone. The caller holds the lock.
func (v *Vault) settleMoves() {
	inVault := func(id string) bool {
		return slices.ContainsFunc(v.items, func(e entry) bool { return e.ID == id && e.Kind != VaultKey })
	}
	changed := false
	var keep []hereEntry
	for _, e := range v.here {
		switch {
		case e.Moving != "" && inVault(e.Moving):
			changed = true
			log.Printf("secrets: the item %s was being kept on this computer only when a stop came: it stays in the secrets as it was", e.Moving)
			continue
		case e.Moving != "":
			e.Moving, changed = "", true
		case e.Leaving && inVault(e.ID):
			changed = true
			continue
		case e.Leaving:
			e.Leaving, changed = false, true
			log.Printf("secrets: the item %s was being let sync again when a stop came: it stays on this computer only", e.ID)
		}
		keep = append(keep, e)
	}
	v.here = keep
	if changed {
		if err := v.saveHere(); err != nil {
			log.Printf("secrets: write the secrets kept on this computer only: %v", err)
		}
	}
}

// hereUsable fails where the file of the items kept here can't be written:
// there is none, or it didn't read. One sealed with another data key, as the
// vault was made anew since, is set aside first, under a name of its own,
// and that is logged and said (HereTrouble). The caller holds the lock.
func (v *Vault) hereUsable() error {
	switch {
	case v.herePath == "":
		return errNoHere
	case v.hereErr == nil:
		return nil
	case !errors.Is(v.hereErr, ErrWrongKey):
		return fmt.Errorf("secrets: the secrets kept on this computer only can't be read, so nothing is changed there: %w", v.hereErr)
	}
	aside := v.herePath + ".unreadable-" + strconv.FormatInt(v.now().UnixMilli(), 10)
	if err := os.Rename(v.herePath, aside); err != nil {
		return fmt.Errorf("secrets: set aside %s, which these secrets don't open: %w", v.herePath, err)
	}
	log.Printf("secrets: %s, which these secrets don't open, is set aside as %s", v.herePath, aside)
	v.hereAside, v.hereErr = aside, nil
	v.here, v.hereGone, v.hereSaves = nil, nil, 0
	return nil
}

// saveHere seals the items kept here and writes their file. The caller holds
// the lock.
func (v *Vault) saveHere() error {
	if err := v.hereUsable(); err != nil {
		return err
	}
	v.hereSaves++
	raw, err := json.Marshal(hereContents{Saves: v.hereSaves, Entries: v.here, Gone: v.hereGone})
	if err != nil {
		v.hereSaves--
		return fmt.Errorf("secrets: write %s: %w", v.herePath, err)
	}
	nonce, box, err := seal(v.data, raw, hereExtra)
	wipe(raw)
	if err != nil {
		v.hereSaves--
		return err
	}
	out, err := json.MarshalIndent(hereFile{Version: hereVersion, Nonce: nonce, Sealed: box}, "", "  ")
	if err != nil {
		v.hereSaves--
		return fmt.Errorf("secrets: write %s: %w", v.herePath, err)
	}
	if err := writeRaw(v.herePath, out); err != nil {
		v.hereSaves--
		return err
	}
	return nil
}

// hereAt is the index of the item kept here with the ID id, -1 for none.
func (v *Vault) hereAt(id string) int {
	return slices.IndexFunc(v.here, func(e hereEntry) bool { return e.ID == id })
}

// cloneHere is a copy of the items kept here, deep enough to put back.
func cloneHere(h []hereEntry) []hereEntry {
	out := slices.Clone(h)
	for i := range out {
		out[i].Logins = slices.Clone(out[i].Logins)
		out[i].Was.From = slices.Clone(out[i].Was.From)
	}
	return out
}

// hereItems are the items kept here, as Items and Everything list them.
func (v *Vault) hereItems() []entry {
	out := make([]entry, 0, len(v.here))
	for _, e := range v.here {
		it := e.entry
		it.Here = true
		it.Logins = slices.Clone(it.Logins)
		out = append(out, it)
	}
	return out
}
