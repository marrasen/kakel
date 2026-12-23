package secrets

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/kakel/internal/newfile"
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

// hereVersion is the format of HereName, and hereHistoryVersion its format
// where an item in it has earlier values, or one removed had forgotten some
// (history.go): a kakel that doesn't know them refuses the file, and drops
// none.
const (
	hereVersion        = 1
	hereHistoryVersion = 2
)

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
	// Forgot are the IDs of the earlier values the item kept here has
	// forgotten, as SyncedView gives them: no value, so that the record it
	// was forgets the same where its pages hold them, those from before it
	// was kept (#517). Those made while it was kept were never in a page.
	// Not written in the file: the item's own Forgot is.
	Forgot []string `json:"forgot,omitempty"`
	// Key is the item's SameKey, as SyncedView gives it: which SSH key with
	// which passphrase it is, so a copy joined on another computer can be
	// joined with it here. Never written.
	Key string `json:"-"`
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
	// Forgot are the IDs of the earlier values the item had forgotten: those
	// from before it was kept are forgotten on the others too, though it
	// was removed before the settling that says so (#517).
	Forgot []string `json:"forgot,omitempty"`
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

// ErrHereUnread says that the file of the items kept on this computer only
// doesn't read, so nothing is changed in it. Why is in the log.
var ErrHereUnread = errors.New("secrets: can't read the secrets kept on this computer only")

// ErrNoHere says that this vault keeps nothing on this computer only: it
// was never told where (KeepHereAt).
var ErrNoHere = errors.New("secrets: these secrets keep nothing on this computer only")

// KeepHereAt says where this computer keeps the items kept on it only:
// path, a file named HereName in its private folder. A vault that is never
// told keeps none, as the vault another kakel carries. Where the vault is
// open already, the file is read now.
func (v *Vault) KeepHereAt(path string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.herePath = path
	if v.data == nil {
		return
	}
	done, err := v.lockFiles()
	if err != nil {
		// Logged; read at the next refresh.
		v.here, v.hereGone, v.hereSaves, v.hereErr = nil, nil, 0, err
		return
	}
	defer done()
	v.loadHere()
}

// HerePath is where the items kept on this computer only are, "" for
// nowhere.
func (v *Vault) HerePath() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.herePath
}

// HereTrouble says, in a line for the user, why the items kept on this
// computer only can't be read, or what became of their file: "" for nothing
// to say. The words are in WORDING.md; what went wrong, in full, is in the
// log.
func (v *Vault) HereTrouble() string {
	line, _ := v.HereNotice()
	return line
}

// HereNotice is HereTrouble, and whether the user may dismiss the line
// (DismissHereNotice): one that says what happened, and not what still is.
func (v *Vault) HereNotice() (line string, dismiss bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	switch {
	case v.data == nil:
		return "", false
	case v.hereErr != nil && errors.Is(v.hereErr, ErrWrongKey):
		return "Can't open the secrets kept on this computer only: they were saved with other secrets", false
	case v.hereErr != nil:
		return "Can't read the secrets kept on this computer only: see the Window Log", false
	case v.hereMissing > 0:
		what := "1 secret kept on this computer only is"
		if v.hereMissing > 1 {
			what = strconv.Itoa(v.hereMissing) + " secrets kept on this computer only are"
		}
		return what + " missing: their file, " + filepath.Base(v.herePath) + ", was not found", true
	case v.hereAside != "":
		return "The secrets kept on this computer only that can't be opened were moved to " + filepath.Base(v.hereAside), true
	case !v.hereLost.IsZero():
		return "The file of the secrets kept on this computer only was deleted at " + v.hereLost.Format("15:04") + ", and saved again", true
	}
	return "", false
}

// DismissHereNotice takes away the line HereNotice says may be dismissed. Of
// items kept here that are missing, it is never said again: their file is
// written anew, empty, so that it is there, and the vault file's note of them
// goes (hereNote). A backup of the vault file put back later, with its note,
// then finds the file there too.
func (v *Vault) DismissHereNotice() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return ErrLocked
	}
	v.hereAside, v.hereLost = "", time.Time{}
	if v.hereMissing == 0 {
		return nil
	}
	done, err := v.lockFiles()
	if err != nil {
		return err
	}
	defer done()
	v.refresh()
	was := v.hereMissing
	if was == 0 {
		// Found again meanwhile.
		return nil
	}
	v.hereMissing = 0
	if err := v.saveHere(); err != nil {
		v.hereMissing = was
		return err
	}
	if err := v.save(); err != nil {
		// The file is there: nothing is said at the next unlock, and the
		// next save takes the note away.
		log.Printf("secrets: note in the secrets how many are kept on this computer only: %v", err)
	}
	log.Printf("secrets: the user was told that the secrets kept on this computer only are missing, and is told no more")
	return nil
}

// loadHere reads the file of the items kept here, with the data key. A file
// that isn't there is none kept: said where the vault file notes that this
// computer kept some (hereNote). One that doesn't read is logged, and kept
// as it is: hereErr says why, and nothing writes over it. The caller holds
// the lock on the files, with the vault open.
func (v *Vault) loadHere() {
	was := v.hereErr
	v.here, v.hereGone, v.hereSaves, v.hereErr, v.hereNonce = nil, nil, 0, nil, nil
	if v.herePath == "" {
		return
	}
	c, nonce, err := v.readHere()
	switch {
	case errors.Is(err, os.ErrNotExist):
		if n := v.noted(); n > 0 && v.hereMissing == 0 {
			v.hereMissing = n
			log.Printf("secrets: %s, of the secrets kept on this computer only, is not found, and the secrets note that this computer kept %d: they are missing", v.herePath, n)
		}
		return
	case err != nil:
		v.hereErr = err
		// Read again at every refresh: logged once for each way it fails.
		if was == nil || was.Error() != err.Error() {
			log.Printf("secrets: the secrets kept on this computer only, in %s, can't be read, and are left as they are: %v", v.herePath, err)
		}
		return
	}
	v.hereMissing = 0
	v.here, v.hereGone, v.hereSaves, v.hereNonce = c.Entries, c.Gone, c.Saves, nonce
	v.hereDisk = max(v.hereDisk, c.Saves)
	v.settleMoves()
}

// readHere reads and opens the file of the items kept here, and returns the
// nonce it was sealed with too: no two writes have the same one.
func (v *Vault) readHere() (hereContents, []byte, error) {
	// Tried again while another process has it open (newfile.ReadShared).
	raw, err := newfile.ReadShared(v.herePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return hereContents{}, nil, err
		}
		return hereContents{}, nil, fmt.Errorf("read %s: %w", v.herePath, err)
	}
	var f hereFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return hereContents{}, nil, fmt.Errorf("read %s: %w", v.herePath, err)
	}
	if f.Version > hereHistoryVersion {
		return hereContents{}, nil, fmt.Errorf("%s was written by a newer kakel (version %d, this one reads %d)", v.herePath, f.Version, hereHistoryVersion)
	}
	plain, err := unseal(v.data, f.Nonce, f.Sealed, hereExtra)
	if err != nil {
		return hereContents{}, nil, fmt.Errorf("open %s: %w", v.herePath, err)
	}
	defer wipe(plain)
	var c hereContents
	if err := json.Unmarshal(plain, &c); err != nil {
		return hereContents{}, nil, fmt.Errorf("read what is in %s: %w", v.herePath, err)
	}
	return c, f.Nonce, nil
}

// refreshHere reads the file again where another kakel of this computer
// wrote it since, or where it didn't read last time. Another write is one
// with a higher count of saves, or the same count and another seal: two
// kakels that each wrote the next count, where there were no locks on the
// files (lock.go). The caller holds the lock on the files.
func (v *Vault) refreshHere() {
	if v.herePath == "" || v.data == nil {
		return
	}
	if v.hereErr != nil {
		v.loadHere()
		return
	}
	c, nonce, err := v.readHere()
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
	if err != nil {
		return
	}
	v.hereDisk = max(v.hereDisk, c.Saves)
	if c.Saves < v.hereSaves || c.Saves == v.hereSaves && bytes.Equal(nonce, v.hereNonce) {
		return
	}
	v.hereMissing = 0
	v.here, v.hereGone, v.hereSaves, v.hereNonce = c.Entries, c.Gone, c.Saves, nonce
	v.settleMoves()
}

// settleMoves finishes, or takes back, a move between the vault file and
// this computer's file that a stop cut between its two writes (ApplySync).
// An item on its way here whose ID the vault file still has stays there, as
// it was: what it holds is in the vault file. One on its way into the vault
// file that is there now is there alone.
//
// It runs only with the lock on the files held (lock.go), so no other kakel
// is in the middle of a move: one that is cut stopped, and isn't coming back.
// The caller holds that lock.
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
		v.noteHere()
	}
}

// hereUsable fails where the file of the items kept here can't be written:
// there is none, or it didn't read. One sealed with another data key, as the
// vault was made anew since, is set aside first, under a name of its own,
// and that is logged and said (HereTrouble). The caller holds the lock.
func (v *Vault) hereUsable() error {
	switch {
	case v.herePath == "":
		return ErrNoHere
	case v.hereErr == nil:
		return nil
	case !errors.Is(v.hereErr, ErrWrongKey):
		// What went wrong is logged (loadHere).
		return ErrHereUnread
	}
	aside := v.herePath + ".unreadable-" + strconv.FormatInt(v.now().UnixMilli(), 10)
	if err := newfile.Rename(v.herePath, aside); err != nil {
		return fmt.Errorf("secrets: set aside %s, which these secrets don't open: %w", v.herePath, err)
	}
	log.Printf("secrets: %s, which these secrets don't open, is set aside as %s", v.herePath, aside)
	v.hereAside, v.hereErr = aside, nil
	v.here, v.hereGone, v.hereSaves, v.hereNonce = nil, nil, 0, nil
	return nil
}

// saveHere seals the items kept here and writes their file. Its count of
// saves is one above the highest seen, on disk or here. The caller holds the
// lock on the files.
func (v *Vault) saveHere() error {
	if err := v.hereUsable(); err != nil {
		return err
	}
	saves := max(v.hereSaves, v.hereDisk) + 1
	raw, err := json.Marshal(hereContents{Saves: saves, Entries: v.here, Gone: v.hereGone})
	if err != nil {
		return fmt.Errorf("secrets: write %s: %w", v.herePath, err)
	}
	nonce, box, err := seal(v.data, raw, hereExtra)
	wipe(raw)
	if err != nil {
		return err
	}
	version := hereVersion
	if slices.ContainsFunc(v.here, func(e hereEntry) bool { return hasHistory([]entry{e.entry}) }) ||
		slices.ContainsFunc(v.hereGone, func(g HereGone) bool { return len(g.Forgot) > 0 }) {
		version = hereHistoryVersion
	}
	out, err := json.MarshalIndent(hereFile{Version: version, Nonce: nonce, Sealed: box}, "", "  ")
	if err != nil {
		return fmt.Errorf("secrets: write %s: %w", v.herePath, err)
	}
	if err := writeRaw(v.herePath, out); err != nil {
		return err
	}
	v.hereSaves, v.hereDisk, v.hereNonce = saves, saves, nonce
	if len(v.here) > 0 {
		v.hereMissing = 0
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

// What the vault file notes of the items kept on this computer only.
//
// Their file is on this computer alone, and has no other copy: a cleaner, a
// new profile, or a home folder put back without its local part takes it away
// while kakel is closed. So the vault file, which roams and is backed up with
// the rest, notes for each computer how many items it keeps on itself only,
// with no name and no value, and the computer by a hash of its machine ID and
// the file's path. At unlock, a note of this computer's with no file says that
// they are missing (HereNotice), until the user dismisses it.
//
// It is never said falsely. The note follows the file at each save of the
// vault file: none once the last kept item is removed or let sync. Another
// computer that shares the vault file has a note of its own, or none. An older
// kakel that saves the vault file drops the notes, as it drops what it doesn't
// know: then nothing is said until this kakel saves the vault file again,
// which puts its note back.

// hereNote is one computer's note.
type hereNote struct {
	// Where is a hash of the computer's machine ID and of the file's path.
	Where string `json:"where"`
	// Count is how many items it keeps on itself only.
	Count int `json:"count"`
}

// hostName is this computer's name, which notes made before the machine ID
// (machineName) named it by: such a note of this computer's goes as it saves
// the vault file.
var hostName = os.Hostname

// hereWhere is this computer's Where. The caller holds v.mu.
func (v *Vault) hereWhere() string {
	return whereOf(machineName(), v.herePath)
}

// hereWhereBefore is the Where this computer had before it was named by its
// machine ID. The caller holds v.mu.
func (v *Vault) hereWhereBefore() string {
	host, err := hostName()
	if err != nil {
		host = ""
	}
	return whereOf(host, v.herePath)
}

// whereOf is the Where of a computer called name, with its file at path.
func whereOf(name, path string) string {
	sum := sha256.Sum256([]byte("kakel: secrets kept here\x00" + name + "\x00" + path))
	return hex.EncodeToString(sum[:16])
}

// noted is how many items the vault file notes that this computer keeps on
// itself only. The caller holds v.mu.
func (v *Vault) noted() int {
	if v.herePath == "" {
		return 0
	}
	where := v.hereWhere()
	for _, n := range v.notes {
		if n.Where == where {
			return n.Count
		}
	}
	return 0
}

// notesNow are the notes as the vault file is to have them: this computer's
// as its file is now. Where that file doesn't read, or the items in it that
// are missing are still to be said, this computer's note stays as it was.
// The caller holds v.mu.
func (v *Vault) notesNow() []hereNote {
	if v.herePath == "" || v.hereErr != nil {
		return v.notes
	}
	n := 0
	for _, e := range v.here {
		if !e.Leaving {
			n++
		}
	}
	if n == 0 && v.hereMissing > 0 {
		return v.notes
	}
	where, before := v.hereWhere(), v.hereWhereBefore()
	out := slices.DeleteFunc(slices.Clone(v.notes), func(h hereNote) bool { return h.Where == where || h.Where == before })
	if n > 0 {
		out = append(out, hereNote{Where: where, Count: n})
	}
	slices.SortFunc(out, func(a, b hereNote) int { return strings.Compare(a.Where, b.Where) })
	return out
}

// noteHere writes the vault file where its note of the items kept here is
// behind their file. A failure is logged: the next save puts it right. The
// caller holds the lock on the files.
func (v *Vault) noteHere() {
	if slices.Equal(v.notesNow(), v.notes) {
		return
	}
	if err := v.save(); err != nil {
		log.Printf("secrets: note in the secrets how many are kept on this computer only: %v", err)
	}
}
