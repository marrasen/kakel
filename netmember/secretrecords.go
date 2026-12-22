package netmember

import (
	"cmp"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/internal/newfile"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// The records of the synced secrets (review/secrets-versions.md). Each synced
// password or note is a record of kind secret, its version sealed with the
// secrets key. A sync keeps every copy that comes beside the copy held
// (syncer.keepBeside), and settles none: only a kakel whose secrets are open
// can tell an old copy from one made apart, or junk from a good one.
//
// So the app calls SettleSecrets at each unlock, after each sync while the
// secrets are open, and after each edit of the vault file. It compares the file
// with the store, settles what came by the table's rules (network.SettleSecret),
// writes what changed to the store and the outbox, and then to the file. The
// pages (#474) call the rest:
//
//   - RemoveSecret is the click on Remove: the only thing that deletes.
//   - RecentlyDeleted lists what was removed in the last 30 days, and
//     RestoreSecret puts one back.
//   - KeepSecretHere is Keep on this computer only, and LetSecretSync syncs
//     such an item again: a file that loses the flag doesn't.
//   - OnSecretsCame says when a sync kept a copy, to settle if the secrets are
//     open.
//
// No value, and no name, is ever logged: a record is named by its ID alone.

// SecretsFile is the vault file, as SettleSecrets reads and writes it: a
// *secrets.Vault.
type SecretsFile interface {
	SyncedView(network, device string) (secrets.SyncView, error)
	ApplySync(saves uint64, c secrets.SyncChange) error
}

// SecretsReport says what one settling did, in numbers: nothing in it names a
// secret.
type SecretsReport struct {
	// Added, Changed and Removed count the items that came, changed and went
	// in the vault file, by the others. PutBack counts those missing from the
	// file that were put back.
	Added, Changed, Removed, PutBack int
	// Sent counts the versions that went to the outbox.
	Sent int
	// KeptTwice counts the items kept twice, as two were made apart or had
	// one name, and Joined those that became one the first time.
	KeptTwice, Joined int
	// Waiting counts the records with a copy sealed with a key this computer
	// hasn't got yet, and Junk the copies that didn't open.
	Waiting, Junk int
	// Here counts the items that stay on this computer as they can't be
	// synced: too large, a name or place to sign in too long, or too many. Out
	// says which, by their IDs in the vault file, and why (WhyNotSynced).
	Here int
	Out  []SecretOut
}

// SecretOut is an item of the vault file that stays on this computer though it
// is of a kind that syncs: Item is its ID, and Why says why. Behind says that it
// was synced, and the synced copy changed since it stayed here: that copy isn't
// in the vault file, and this one doesn't go to the others. A change made on
// this computer is never behind: it goes in the file beside a kept item.
type SecretOut struct {
	Item   string
	Why    NotSynced
	Behind bool
}

// NotSynced says why an item of the vault file isn't synced (WhyNotSynced).
type NotSynced string

// Why an item isn't synced.
const (
	// NotSyncedKind is of a kind that never syncs: not a password or a note.
	NotSyncedKind NotSynced = "kind"
	// NotSyncedFile opens a key file on this computer.
	NotSyncedFile NotSynced = "file"
	// NotSyncedHere is kept on this computer only, as the user said.
	NotSyncedHere NotSynced = "here"
	// NotSyncedLarge is too large: a value and notes over 60 KiB, or too
	// much in all.
	NotSyncedLarge NotSynced = "large"
	// NotSyncedName has no name, or one over 1024 bytes.
	NotSyncedName NotSynced = "name"
	// NotSyncedLogin has an empty place to sign in, or one over 1024 bytes.
	NotSyncedLogin NotSynced = "login"
	// NotSyncedText has text that is not UTF-8.
	NotSyncedText NotSynced = "text"
	// NotSyncedMany came past the 5,000th synced record.
	NotSyncedMany NotSynced = "many"
)

// keptOut reports whether why is one the user didn't choose: the item is of a
// kind that syncs, and the record can't hold it.
func (why NotSynced) keptOut() bool {
	return why != "" && why != NotSyncedKind && why != NotSyncedFile && why != NotSyncedHere
}

// Words says r in a line for the user, "" for nothing to say.
func (r SecretsReport) Words() string {
	var out []string
	add := func(n int, one, many string) {
		switch {
		case n == 1:
			out = append(out, one)
		case n > 1:
			out = append(out, fmt.Sprintf(many, n))
		}
	}
	add(r.Added, "1 added here", "%d added here")
	add(r.Changed, "1 changed", "%d changed")
	add(r.Removed, "1 removed", "%d removed")
	add(r.PutBack, "1 put back", "%d put back")
	add(r.KeptTwice, "1 kept twice", "%d kept twice")
	add(r.Joined, "1 found on both and kept once", "%d found on both and kept once")
	add(r.Here, "1 can't be synced and is kept on this computer", "%d can't be synced and are kept on this computer")
	return strings.Join(out, ", ")
}

// errNotSynced says that an item isn't synced.
var errNotSynced = errors.New("that item isn't synced with your other computers")

// SettleSecrets settles the synced secrets with the vault file f, open, and u,
// what the open store gives. It does nothing, and fails with the error of
// SecretsKeys, where this computer may not seal: ErrSecretsOff and
// ErrNotReader say that it doesn't sync. Every other error is logged too.
func (m *Member) SettleSecrets(u Unlocked, f SecretsFile) (SecretsReport, error) {
	m.secretsMu.Lock()
	defer m.secretsMu.Unlock()
	return m.settleSecretsLocked(u, f)
}

func (m *Member) settleSecretsLocked(u Unlocked, f SecretsFile) (SecretsReport, error) {
	for try := 0; ; try++ {
		rep, err := m.settleSecrets(u, f)
		if try < 4 && (errors.Is(err, secrets.ErrVaultChanged) || errors.Is(err, network.ErrChanged)) {
			// Another window, or another process on this store, changed it
			// meanwhile: decided again on what is there now.
			continue
		}
		if err != nil && !errors.Is(err, ErrSecretsOff) && !errors.Is(err, ErrNotReader) {
			log.Printf("network: settling the synced passwords and notes: %v", err)
		}
		return rep, err
	}
}

// OnSecretsCame has f called each time a sync keeps a copy of a synced secret,
// to be settled. f must not wait on the sync. A nil f calls nothing.
func (m *Member) OnSecretsCame(f func()) {
	if f == nil {
		m.secretsNews.Store(nil)
		return
	}
	m.secretsNews.Store(&f)
}

// secretsCame says that a sync kept a copy (OnSecretsCame).
func (m *Member) secretsCame() {
	if f := m.secretsNews.Load(); f != nil {
		(*f)()
	}
}

// secretCopy is a copy of a synced secret, held or come, opened as far as it
// opens.
type secretCopy struct {
	sl  network.Sealed
	rec network.Record
	ver network.SecretVersion
	// epoch is the secrets key's it is sealed with, and above says that it is
	// above every one the roster has.
	epoch uint64
	is    copyIs
	above bool
}

// copyIs says how far a copy opened.
type copyIs int

const (
	copyOpen copyIs = iota
	// copyWaits is sealed with a secrets key newer than those held.
	copyWaits
	// copyJunk doesn't open with a key held, or isn't a version.
	copyJunk
	// copyLeft was written by a kakel that has left: an admin takes it over.
	copyLeft
)

// secretRec is a synced record's copies: the one held and those come.
type secretRec struct {
	held *secretCopy
	came []*secretCopy
}

// copies are the record's copies, the held first.
func (sr *secretRec) copies() []*secretCopy {
	if sr.held == nil {
		return sr.came
	}
	return append([]*secretCopy{sr.held}, sr.came...)
}

// settling is one settling's work.
type settling struct {
	m     *Member
	r     *network.Roster
	dring network.Keyring
	ring  network.SecretsRing
	// newest is the secrets key that is sealed with.
	newest network.NumberedKey
	now    int64
	rep    *SecretsReport
	recs   map[string]*secretRec
	// final is what each record ends at, by ID.
	final map[string]network.SecretVersion
	// notes are this kakel's own (secretsNotes), and saves the vault file's
	// count of saves as it was read.
	notes secretsNotes
	saves uint64
	// wrote are the versions made here from the vault file in this settling,
	// by record (secretsNotes.Wrote).
	wrote map[string]wroteNote
	// inFile are the IDs of the items in the vault file, and took the notes
	// of items no longer in it that an item took, in settling.keepHere.
	inFile, took map[string]bool
	// left is read once, for copies a kakel removed since wrote: the roster
	// versions held, the heads held, and what each kakel is called.
	left   bool
	hist   []*network.Roster
	heads  []network.SignedHead
	called func(id string) string
}

// secretsNotes is what this kakel notes of the synced secrets for itself, in
// its store (network.Store.SecretsNotes). Nothing in it names a secret.
type secretsNotes struct {
	// Tick is the latest time, by this computer's clock, that a settling ran.
	Tick int64 `json:"tick,omitzero"`
	// Gone is, by record, how long its item has been removed, in
	// milliseconds, as counted here (settling.age).
	Gone map[string]int64 `json:"gone,omitempty"`
	// Wrote is, by record, a version made here from the vault file and put in
	// the store, that the file doesn't say yet.
	Wrote map[string]wroteNote `json:"wrote,omitempty"`
	// Here is, by its ID in the vault file, each item kept on this computer
	// only, so that a file that comes back without saying so can't send it
	// (settling.keepHere). It is kept in keptFile, not in the store, so that
	// it outlives the network's folder.
	Here map[string]keptNote `json:"here,omitempty"`
}

// keptNote is what this kakel notes of an item kept on this computer only.
type keptNote struct {
	// Record is the synced record it was, "" for none, and Version and From
	// what its mark said: the version it was last the same as, and what that
	// was made from. So a mark made again is as it was, and a Remove clicked
	// later removes that version.
	Record  string   `json:"record,omitempty"`
	Version string   `json:"version,omitempty"`
	From    []string `json:"from,omitempty"`
	// Sum is a hash of its value and notes, keyed with this computer's vault
	// key (keptSum), "" for none: no value or notes, or no vault key. Was are
	// the sums it had before, the newest first, at most mostWas: an older copy
	// of the file may have an earlier value of it.
	Sum string   `json:"sum,omitempty"`
	Was []string `json:"was,omitempty"`
	// Name is a hash of its name, keyed as Sum (keptName): of two items with
	// its value, the one with its name is taken for it.
	Name string `json:"name,omitempty"`
	// Moved says that another item was taken for it by its value, while it
	// was out of the file, and that item's note has its sums now: it is known
	// by its ID alone. A build before Before noted so; this one notes the ID
	// in Before of the note that took it, and keeps no note of its own.
	Moved bool `json:"moved,omitempty"`
	// Before are the IDs the kept item had in the file before, the newest
	// first, at most mostBefore: another program wrote the file anew, and the
	// item was taken by its value. An older copy of the file may have it as
	// one of them, and it is known by it as by its own (settling.noteOf). So
	// one kept item has one note, however often the file is written anew.
	Before []string `json:"before,omitempty"`
	// At is when RemoveSecret took it out of the file (Unix ms), 0 for not
	// or not known: the others' copy is in Recently deleted here meanwhile.
	At int64 `json:"at,omitempty"`
	// Removed says that RemoveSecret took it out of the file while it was the
	// record Record, which the others keep as their own: it is known by its ID
	// alone, and that record isn't put in the file again as another item.
	Removed bool `json:"removed,omitempty"`
}

// mostWas is how many earlier sums a keptNote keeps, and mostBefore how many
// earlier IDs.
const (
	mostWas    = 16
	mostBefore = 64
)

// wroteNote is a version made here from the vault file, as the store got it
// and before the file said so: a stop came between, or the user saved again
// meanwhile. The item in the file is on it then (settling.local).
type wroteNote struct {
	// Local is the version's ID, and Line the start of its line.
	Local string   `json:"local"`
	Line  []string `json:"line,omitempty"`
	// Mark is the version the file's mark named, Sum the item's sum, and
	// Saves the file's count of saves, as the version was made.
	Mark  string `json:"mark"`
	Sum   string `json:"sum"`
	Saves uint64 `json:"saves"`
}

// mostJump is the most a jump of the clock counts of the 30 days that a removed
// item is kept: one that was off a long time, or set right after being behind,
// keeps it longer, and never drops it early.
const mostJump = 7 * 24 * time.Hour

// keptFile is where this computer notes its items kept here
// (secretsNotes.Here): beside the network's folder, not in it, so that leaving
// the network and joining again keeps them. They are this computer's own: by
// its IDs in the vault file and hashes keyed with its vault key.
const keptFile = "secrets-kept-here.json"

// keptPath is the path of keptFile.
func (m *Member) keptPath() string { return filepath.Join(filepath.Dir(m.Dir), keptFile) }

// secretsNotes reads this kakel's notes: empty when there are none. Notes that
// don't read, as the file was cut short or edited by hand, are read as far as
// they do, each part and each item kept here on its own, and what doesn't is
// logged, by its ID alone: an item kept here whose note is lost stays here
// while the vault file says so.
func (m *Member) secretsNotes() (secretsNotes, error) {
	raw, err := m.Store.SecretsNotes()
	if err != nil {
		return secretsNotes{}, err
	}
	n := readNotes(raw, "the notes of the synced passwords and notes", "")
	kept, err := os.ReadFile(m.keptPath())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Noted in the store, as a build before keptFile did: kept as they are.
	case err != nil:
		log.Printf("network: read the notes of the items kept on this computer only: %v", err)
		return secretsNotes{}, fmt.Errorf("read the notes of the items kept on this computer only: %w", err)
	default:
		n.Here = readNotes(kept, "the notes of the items kept on this computer only",
			": an item kept on this computer only that the vault file no longer says so of may sync").Here
	}
	return n, nil
}

// readNotes reads raw as notes, as far as they read, and logs what doesn't as
// what, and where none reads what is lost with them.
func readNotes(raw []byte, what, lost string) secretsNotes {
	var n secretsNotes
	if len(raw) == 0 || json.Unmarshal(raw, &n) == nil {
		return n
	}
	n = secretsNotes{}
	var parts map[string]json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		log.Printf("network: %s don't read, and are started anew%s", what, lost)
		return n
	}
	bad := func(part string) {
		log.Printf("network: %s don't read (%s): what does is kept", what, part)
	}
	if v, ok := parts["tick"]; ok && json.Unmarshal(v, &n.Tick) != nil {
		bad("tick")
	}
	if v, ok := parts["gone"]; ok && json.Unmarshal(v, &n.Gone) != nil {
		bad("gone")
	}
	if v, ok := parts["wrote"]; ok && json.Unmarshal(v, &n.Wrote) != nil {
		bad("wrote")
	}
	if v, ok := parts["here"]; ok {
		var here map[string]json.RawMessage
		if json.Unmarshal(v, &here) != nil {
			bad("here")
		}
		for _, id := range slices.Sorted(maps.Keys(here)) {
			var note keptNote
			if json.Unmarshal(here[id], &note) != nil {
				// A file edited by hand may have anything as the ID: one that
				// isn't one is not logged.
				which := "an item"
				if _, err := hex.DecodeString(id); err == nil && len(id) <= 64 {
					which = "the item " + id
				}
				log.Printf("network: the note that %s of the vault file is kept on this computer only doesn't read: it stays here while the vault file says so", which)
				continue
			}
			if n.Here == nil {
				n.Here = map[string]keptNote{}
			}
			n.Here[id] = note
		}
	}
	return n
}

// putSecretsNotes keeps n: the items kept here in keptFile first, and the rest
// in the store.
func (m *Member) putSecretsNotes(n secretsNotes) error {
	kept, err := json.Marshal(secretsNotes{Here: n.Here})
	if err != nil {
		return err
	}
	if err := newfile.Replace(m.keptPath(), kept, 0o600); err != nil {
		log.Printf("network: keep the notes of the items kept on this computer only: %v", err)
		return fmt.Errorf("keep the notes of the items kept on this computer only: %w", err)
	}
	n.Here = nil
	raw, err := json.Marshal(n)
	if err != nil {
		return err
	}
	return m.Store.PutSecretsNotes(raw)
}

// settleSecrets is one try of SettleSecrets.
func (m *Member) settleSecrets(u Unlocked, f SecretsFile) (SecretsReport, error) {
	var rep SecretsReport
	ring, err := m.SecretsKeys(u)
	if err != nil {
		return rep, err
	}
	r, err := m.Roster()
	if err != nil {
		return rep, err
	}
	dring, err := m.Store.Keyring(m.Keys.Box)
	if err != nil {
		return rep, err
	}
	notes, err := m.secretsNotes()
	if err != nil {
		return rep, err
	}
	view, err := f.SyncedView(r.Network, m.Info.Device)
	if err != nil {
		return rep, err
	}
	st := &settling{m: m, r: r, dring: dring, ring: ring, newest: ring[0], now: Now().UnixMilli(), rep: &rep,
		recs: map[string]*secretRec{}, final: map[string]network.SecretVersion{}, notes: notes, saves: view.Saves,
		wrote: map[string]wroteNote{}}
	if err := st.load(); err != nil {
		return rep, err
	}
	// Row 29: an item kept here stays here, whatever the file came back as.
	var change secrets.SyncChange
	keys := keptKeys(u)
	st.keepHere(&view, keys, &change)
	// One file, one record per item: what another device of this network
	// marked in the file is taken here too.
	theirs := st.adopt(&view)
	marks := map[string]secrets.SyncMark{}
	for _, mk := range view.State.Marks {
		marks[mk.Record] = mk
	}
	items := map[string]secrets.Export{}
	for _, it := range view.Items {
		items[it.ID] = it
	}

	// The records held, come or marked, each settled with what the file says.
	ids := slices.Sorted(maps.Keys(st.recs))
	for id := range marks {
		if _, ok := st.recs[id]; !ok {
			ids = append(ids, id)
		}
	}
	// waiting are the records with a copy that waits for a key, and whether
	// each counts towards the most records (settling.counted).
	waiting := map[string]bool{}
	settled := map[string][]*secretCopy{}
	extra := map[string][]network.SecretVersion{}
	// splitFrom is, by an item of its own made in this settling, the record
	// it was split from (settling.order).
	splitFrom := map[string]string{}
	queue := slices.Clone(ids)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		sr := st.recs[id]
		if sr == nil {
			sr = &secretRec{}
		}
		if slices.ContainsFunc(sr.copies(), func(c *secretCopy) bool { return c.is == copyWaits }) {
			// Row 14: nothing is settled or written until the key comes.
			if _, seen := waiting[id]; !seen {
				waiting[id] = slices.ContainsFunc(sr.copies(), func(c *secretCopy) bool { return c.is == copyWaits && !c.above }) ||
					sr.held != nil && sr.held.is == copyOpen
				rep.Waiting++
			}
			continue
		}
		var held *network.SecretVersion
		if prev, done := st.final[id]; done {
			held = &prev
		} else if sr.held != nil && sr.held.is == copyOpen {
			held = &sr.held.ver
		}
		var came []network.SecretVersion
		var cs, left []*secretCopy
		if _, done := st.final[id]; !done {
			for _, c := range sr.came {
				switch c.is {
				case copyOpen:
					came = append(came, c.ver)
				case copyLeft:
					left = append(left, c)
				case copyJunk:
					// Row 16: by its ID alone.
					rep.Junk++
					log.Printf("network: a copy of the synced secret %s doesn't open: it is not taken, and the copy held goes over it", id)
				}
				cs = append(cs, c)
			}
			if sr.held != nil && sr.held.is == copyJunk {
				rep.Junk++
				log.Printf("network: the copy held of the synced secret %s doesn't open", id)
			}
			if mk, ok := marks[id]; ok {
				if local := st.local(mk, items, sr); local != nil {
					came = append(came, *local)
				}
			}
		}
		came = append(came, extra[id]...)
		end, splits := network.SettleSecret(id, held, came)
		// Row 28: a copy a kakel removed since wrote, that nothing here shows
		// it wrote while it was in, is kept as an item of its own.
		for _, c := range left {
			if end != nil && (end.V == c.ver.V || end.On(c.ver.V) || network.SameSecret(*end, c.ver)) || st.seen(sr, c.ver.V) {
				continue
			}
			if sp, ok := network.LeftSecret(id, c.ver, st.callLeft(c.rec.Writer)); ok {
				log.Printf("network: a copy of the synced secret %s was written by a kakel removed since, and nothing here shows it was written before: it is kept as an item of its own", id)
				splits = append(splits, sp)
			}
		}
		if bad := misfit(end, splits); bad != nil {
			// Never written: what came waits beside, and nothing is lost.
			log.Printf("network: the synced secret %s can't be settled, and its copies wait: %v", id, bad)
			if held != nil && sr.held != nil && sr.held.is == copyOpen {
				st.final[id] = sr.held.ver
			}
			continue
		}
		delete(extra, id)
		if len(cs) > 0 {
			settled[id] = append(settled[id], cs...)
		}
		if end != nil {
			st.final[id] = *end
		}
		for _, sp := range splits {
			rep.KeptTwice++
			extra[sp.ID] = append(extra[sp.ID], sp.Version)
			queue = append(queue, sp.ID)
			if _, ok := splitFrom[sp.ID]; !ok && sp.ID != id {
				splitFrom[sp.ID] = id
			}
		}
	}
	// Row 11: a removal 30 days old leaves only a marker.
	st.age()

	// Items of the file that aren't synced yet.
	linked := map[string]bool{}
	for _, mk := range marks {
		linked[mk.Item] = true
	}
	newMarks := map[string]secrets.SyncMark{}
	var fresh []secrets.Export
	out := map[string]NotSynced{}
	for _, it := range slices.SortedFunc(maps.Values(items), func(a, b secrets.Export) int { return strings.Compare(a.ID, b.ID) }) {
		why := WhyNotSynced(it)
		if why.keptOut() {
			out[it.ID] = why
		}
		if linked[it.ID] || why != "" || theirs[it.ID] {
			continue
		}
		fresh = append(fresh, it)
	}
	claimed := map[string]bool{}
	for _, mk := range marks {
		claimed[mk.Record] = true
	}
	later := st.behind(waiting)
	for _, it := range fresh {
		// Row 24: one equal to a record not in the file becomes one with it:
		// the first time both have some, and where the file lost its marks or
		// the record came only now.
		if id, ok := st.equalTo(it, claimed, view.Started); ok {
			claimed[id] = true
			prev := st.final[id]
			if logins := joinLogins(prev.Item.Logins, it.Logins); !slices.Equal(logins, prev.Item.Logins) {
				next := network.SecretOn(prev, m.Info.Device, m.Info.DeviceName, st.now)
				item := *prev.Item
				item.Logins = logins
				next.Item = &item
				if next.Fits() == nil {
					st.final[id] = next
				}
			}
			newMarks[id] = secrets.SyncMark{Item: it.ID, Record: id}
			rep.Joined++
			continue
		}
		if later {
			// The record it may be one with can't be read here yet: it
			// waits, and isn't made a record of its own meanwhile.
			continue
		}
		if !view.Started && st.named(it.Name) {
			it.Name = network.SecretNamedAfter(it.Name, m.Info.DeviceName)
			rep.KeptTwice++
		}
		if st.counted(waiting) >= network.MostSecrets {
			out[it.ID] = NotSyncedMany
			continue
		}
		id := network.NewSecretID()
		item := secretOf(it, nil)
		st.final[id] = network.SecretVersion{V: network.NewSecretID(), By: m.Info.Device, From: m.Info.DeviceName, At: st.now, Item: item}
		newMarks[id] = secrets.SyncMark{Item: it.ID, Record: id}
		claimed[id] = true
	}

	// What is made here from the file is noted before the store has it, so
	// that a stop, or another save of the file, before the file says so,
	// doesn't make it an edit made apart (settling.local).
	if len(st.wrote) > 0 {
		if st.notes.Wrote == nil {
			st.notes.Wrote = map[string]wroteNote{}
		}
		maps.Copy(st.notes.Wrote, st.wrote)
		if err := m.putSecretsNotes(st.notes); err != nil {
			return rep, err
		}
	}
	// The store first, then the file: a stop between leaves the file a step
	// behind, which the next settling puts right. An item of its own goes in
	// before the record it was split from, as that one's line names the
	// version the item of its own keeps: a stop between them loses nothing.
	for _, id := range order(slices.Sorted(maps.Keys(st.final)), splitFrom) {
		if err := st.write(id, settled[id]); err != nil {
			return rep, err
		}
	}
	for id, cs := range settled {
		if _, w := waiting[id]; w {
			continue
		}
		var sls []network.Sealed
		for _, c := range cs {
			sls = append(sls, c.sl)
		}
		if err := m.Store.SettledBeside(id, sls); err != nil {
			return rep, err
		}
	}

	// The file.
	behind := map[string]bool{}
	change.State = secrets.SyncState{Network: r.Network, Device: m.Info.Device}
	for _, id := range slices.Sorted(maps.Keys(st.final)) {
		end := st.final[id]
		mk, marked := marks[id]
		if nm, ok := newMarks[id]; ok {
			mk, marked = nm, true
		}
		it, has := items[mk.Item]
		if marked && has && WhyNotSynced(it) == NotSyncedHere && st.typedHere(end, mk.Version) {
			// Kept here, and the record changed on this computer since the
			// version its mark says: a value typed here in a synced item, that
			// an older copy of the file put the kept item back over. It is
			// never hidden behind the kept item: the record goes in the file
			// as an item of its own, synced, and the kept item stays as it
			// is, without the mark.
			log.Printf("network: the item %s of the vault file is kept on this computer only, and the synced record it was changed on this computer since: that record is put in the file beside it", it.ID)
			marked, has = false, false
			delete(newMarks, id)
			mk = secrets.SyncMark{}
		}
		if why := WhyNotSynced(it); marked && has && why != "" {
			// Kept here, or no longer of a kind that syncs, or one the record
			// can't hold: it is this computer's own, and the mark stays only
			// so that the record isn't added as another item.
			if !end.Gone {
				change.State.Marks = append(change.State.Marks, mk)
			}
			if why.keptOut() && mk.Version != "" && end.V != mk.Version && !end.Gone {
				// The synced copy changed since: said, so the user can tell.
				behind[it.ID] = true
			}
			continue
		}
		if end.Gone || end.Item == nil || !vaultKind(end.Item.Kind) {
			if marked && has {
				change.Remove = append(change.Remove, it.ID)
				if mk.Removed == 0 {
					rep.Removed++
				}
			}
			continue
		}
		put := exportOf(end.Item)
		switch {
		case marked && has:
			put.ID, put.Made = it.ID, it.Made
			if sumOf(it) != sumOf(put) {
				change.Put = append(change.Put, put)
				if mk.Sum == sumOf(it) {
					// Not an edit of its own: another's.
					rep.Changed++
				}
			}
		case marked:
			put.ID = mk.Item
			change.Put = append(change.Put, put)
			rep.PutBack++
		case st.dropped(id, end):
			// Removed here while it was kept here: the others' copy is theirs,
			// and isn't put in the file.
			continue
		default:
			put.ID = newItemID()
			mk = secrets.SyncMark{Item: put.ID, Record: id}
			change.Put = append(change.Put, put)
			rep.Added++
			if by, note, ok := st.keptAs(id); ok && !st.typedHere(end, note.Version) {
				// The others' copy of an item kept here, that is out of the
				// file: kept here from the start, as the next settling would
				// take it for the kept one, so that the user never sees it
				// as synced and types in it.
				st.took[by] = true
				st.notes.Here[put.ID] = keptNote{Record: note.Record, Version: note.Version, From: slices.Clone(note.From)}
				change.KeepHere = append(change.KeepHere, put.ID)
			}
		}
		change.State.Marks = append(change.State.Marks, secrets.SyncMark{Item: put.ID, Record: id, Version: end.V,
			From: slices.Clone(end.Line[:min(len(end.Line), markFrom)]), Sum: sumOf(put), Let: mk.Let && mk.Version == end.V})
	}
	for id := range waiting {
		if mk, ok := marks[id]; ok {
			change.State.Marks = append(change.State.Marks, mk)
		}
	}
	slices.SortFunc(change.State.Marks, func(a, b secrets.SyncMark) int { return strings.Compare(a.Record, b.Record) })
	if err := f.ApplySync(view.Saves, change); err != nil {
		return rep, err
	}
	// The file says all that was made from it now.
	st.notes.Wrote = nil
	st.noteKept(view, keys, change.State.Marks)
	if err := m.putSecretsNotes(st.notes); err != nil {
		return rep, err
	}
	m.sayOut(out, behind, &rep)
	return rep, nil
}

// order is ids as they are written: each item of its own, by splitFrom, before
// the record it was split from, and else by ID.
func order(ids []string, splitFrom map[string]string) []string {
	depth := func(id string) int {
		n := 0
		for seen := map[string]bool{id: true}; ; n++ {
			from, ok := splitFrom[id]
			if !ok || seen[from] {
				return n
			}
			seen[from], id = true, from
		}
	}
	d := map[string]int{}
	for _, id := range ids {
		d[id] = depth(id)
	}
	return slices.SortedStableFunc(slices.Values(ids), func(a, b string) int { return cmp.Compare(d[b], d[a]) })
}

// sayOut puts the items of the file that can't be synced in rep, those the
// others changed since behind, and logs each the first time, by its ID alone.
func (m *Member) sayOut(out map[string]NotSynced, behind map[string]bool, rep *SecretsReport) {
	said := map[string]SecretOut{}
	for _, id := range slices.Sorted(maps.Keys(out)) {
		o := SecretOut{Item: id, Why: out[id], Behind: behind[id]}
		rep.Out = append(rep.Out, o)
		said[id] = o
		switch was := m.secretsOut[id]; {
		case was.Why != o.Why:
			log.Printf("network: the item %s of the vault file can't be synced (%s): it stays on this computer", id, o.Why)
		case o.Behind && !was.Behind:
			log.Printf("network: the item %s of the vault file stays on this computer (%s), and the synced copy changed since: that copy isn't here", id, o.Why)
		}
	}
	rep.Here = len(rep.Out)
	m.secretsOut = said
}

// keepHere puts Keep on this computer only back on each item of the file that
// this kakel keeps here, and that the file came back without
// (review/secrets-versions.md, row 29): an older kakel that had the file open
// saved it without the sync marks and without Keep on this computer only,
// another program wrote it, or an older copy was put back. So the item is never
// taken for one never synced (row 24), and never sent, also where it was
// renamed or changed meanwhile.
//
// What this kakel noted (secretsNotes.Here) says what is kept here, not the file: only
// LetSecretSync and RemoveSecret let one go. An item is known by its ID in the
// file; else by its mark, which names the record the kept item was (an older
// copy of the file may have it under another ID); else, for an item with no
// mark, by a hash of its value and notes (keptSum). Its mark is made again
// where the file lost it, so that the record the others keep isn't added here
// as another item.
//
// Notes are matched to items from the strongest match down, all items at each
// step before the next: by ID or mark, by name and value now, by value now, by
// name and an earlier value, by an earlier value. So an item with a value the
// kept one had before never takes the note from the item with its value now.
func (st *settling) keepHere(view *secrets.SyncView, keys [][]byte, change *secrets.SyncChange) {
	st.inFile, st.took = map[string]bool{}, map[string]bool{}
	if len(st.notes.Here) == 0 {
		return
	}
	for _, it := range view.Items {
		st.inFile[it.ID] = true
	}
	st.letGoneElsewhere(view, keys, change)
	// An item kept here, known by its ID, is the record its note says, not the
	// one an older copy of the file marks it as: a backup from before it was
	// kept, or before the record it was came back as another item. That mark
	// goes, so the record isn't hidden behind the kept item: its newest copy,
	// maybe typed here since in that other item, is put in the file.
	view.State.Marks = slices.DeleteFunc(view.State.Marks, func(mk secrets.SyncMark) bool {
		_, note, ok := st.noteOf(mk.Item)
		if !ok || !st.inFile[mk.Item] || note.Record == mk.Record {
			return false
		}
		log.Printf("network: the item %s of the vault file is kept on this computer only, and an older copy of the file marked it as a synced record it no longer is: the mark goes", mk.Item)
		return true
	})
	markOf, recMarked := map[string]secrets.SyncMark{}, map[string]bool{}
	for _, mk := range view.State.Marks {
		markOf[mk.Item], recMarked[mk.Record] = mk, true
	}
	type found struct {
		note keptNote
		// by is the ID of the note taken, "" for the item's own; byValue that
		// it was taken by a value, so the note moves to the item.
		by      string
		byValue bool
		ok      bool
	}
	finds := make([]found, len(view.Items))
	for step := range keptSteps {
		for i, it := range view.Items {
			if !syncsKind(it) || finds[i].ok {
				continue
			}
			mk, marked := markOf[it.ID]
			var f found
			switch {
			case step == 0:
				if f.by, f.note, f.ok = st.noteOf(it.ID); !f.ok && marked {
					f.by, f.note, f.ok = st.keptAs(mk.Record)
				}
			case !marked:
				f.by, f.note, f.ok = st.keptLike(it, keys, step)
				f.byValue = f.ok
			}
			if f.ok && f.by != "" {
				st.took[f.by] = true
			}
			finds[i] = f
		}
	}
	for i := range view.Items {
		it := &view.Items[i]
		_, marked := markOf[it.ID]
		f := finds[i]
		if !f.ok {
			continue
		}
		note := f.note
		switch {
		case f.byValue:
			// The kept item, written anew: its note moves to this ID, sums and
			// all, and the ID it was known by goes with it, in Before, as the
			// item may come back as that ID from another copy of the file.
			before := slices.Insert(slices.DeleteFunc(slices.Clone(note.Before), func(id string) bool { return id == f.by || id == it.ID }), 0, f.by)
			note = keptNote{Record: note.Record, Version: note.Version, From: slices.Clone(note.From),
				Sum: note.Sum, Was: slices.Clone(note.Was), Name: note.Name, Before: before[:min(len(before), mostBefore)]}
			st.notes.Here[it.ID] = note
			delete(st.notes.Here, f.by)
		case f.by != "":
			// Taken as the record it was: the others' copy of it, or an older
			// copy of the kept item. Noted by this ID too, and the note it was
			// known by stays as it is: the kept item may come back as that
			// ID, or with that value.
			note = keptNote{Record: note.Record, Version: note.Version, From: slices.Clone(note.From)}
			st.notes.Here[it.ID] = note
		}
		if note.Record != "" && !marked && !recMarked[note.Record] {
			view.State.Marks = append(view.State.Marks, secrets.SyncMark{Item: it.ID, Record: note.Record, Version: note.Version,
				From: slices.Clone(note.From)})
			recMarked[note.Record] = true
		}
		if it.KeepHere {
			continue
		}
		it.KeepHere = true
		change.KeepHere = append(change.KeepHere, it.ID)
		log.Printf("network: the item %s of the vault file is kept on this computer only, and the file came back without saying so: it stays on this computer", it.ID)
	}
}

// adopt takes, for each item of the file that this device doesn't mark, the
// mark another device of this network has on it (secrets.SyncView.Others): a
// computer that shares the file, or this one under the device ID it had before
// it was removed from the network and let in again. So an item is one record
// whichever computer settles the file, and never a new record that the other's
// comes back beside, turn after turn. A record this device marks already isn't
// taken again. Of several marks on one item, the one the item is as now goes
// first, then one on a version the store has, then by device.
//
// Where this device's own mark is on a version that another's mark on the same
// item is on, and the item is as the other's says, the item is that newer
// version: it isn't taken for an edit made here. A version the store lacks yet
// is made again from what the file says (row 25), as for this device's own.
func (st *settling) adopt(view *secrets.SyncView) map[string]bool {
	others := slices.Clone(view.Others)
	slices.SortFunc(others, func(a, b secrets.SyncState) int { return strings.Compare(a.Device, b.Device) })
	items := map[string]secrets.Export{}
	for _, it := range view.Items {
		items[it.ID] = it
	}
	mine := map[string]int{}
	for i, mk := range view.State.Marks {
		mine[mk.Item] = i
	}
	st.moved(view, items, others, mine)
	if len(others) == 0 {
		return nil
	}
	st.giveWay(view, items, others)
	mine, claimed := map[string]int{}, map[string]bool{}
	for i, mk := range view.State.Marks {
		mine[mk.Item], claimed[mk.Record] = i, true
	}
	// theirs are the items another device in the network marks as a record
	// this one has in the file as another item, or keeps out of it (a kept
	// item removed here): that device keeps them, and they are never made a
	// record of their own here, which that device would put in the file as
	// another item, turn after turn.
	theirs := map[string]bool{}
	known := func(mk secrets.SyncMark) bool {
		sr := st.recs[mk.Record]
		return sr != nil && (st.known(sr, mk.Version) != nil || st.seen(sr, mk.Version))
	}
	for _, it := range slices.SortedFunc(maps.Values(items), func(a, b secrets.Export) int { return strings.Compare(a.ID, b.ID) }) {
		if WhyNotSynced(it) != "" {
			continue
		}
		sum := sumOf(it)
		// cands are the others' marks on it, and inNet says of each that it
		// is a device's that is in the network.
		var cands []secrets.SyncMark
		var inNet []bool
		for _, o := range others {
			_, in := st.r.Device(o.Device)
			for _, mk := range o.Marks {
				if mk.Item == it.ID && mk.Removed == 0 && network.ValidID(mk.Record) {
					cands, inNet = append(cands, mk), append(inNet, in)
				}
			}
		}
		if len(cands) == 0 {
			continue
		}
		if at, ok := mine[it.ID]; ok {
			own := view.State.Marks[at]
			if own.Removed != 0 || own.Sum == sum {
				continue
			}
			for _, mk := range cands {
				if mk.Record == own.Record && mk.Sum == sum && mk.Version != own.Version && slices.Contains(mk.From, own.Version) {
					view.State.Marks[at] = secrets.SyncMark{Item: it.ID, Record: own.Record, Version: mk.Version,
						From: slices.Clone(mk.From), Sum: mk.Sum}
					break
				}
			}
			continue
		}
		rank := func(mk secrets.SyncMark) int {
			n := 0
			if mk.Sum != sum {
				n += 2
			}
			if !known(mk) {
				n++
			}
			return n
		}
		best := -1
		for i, mk := range cands {
			if claimed[mk.Record] || st.dropped(mk.Record, st.final[mk.Record]) {
				continue
			}
			if best < 0 || rank(mk) < rank(cands[best]) {
				best = i
			}
		}
		if best < 0 {
			// The record is here as another item, or kept out of the file
			// here: it isn't made a record of its own either way.
			theirs[it.ID] = slices.Contains(inNet, true)
			continue
		}
		mk := cands[best]
		view.State.Marks = append(view.State.Marks, secrets.SyncMark{Item: it.ID, Record: mk.Record, Version: mk.Version,
			From: slices.Clone(mk.From), Sum: mk.Sum})
		mine[it.ID], claimed[mk.Record] = len(view.State.Marks)-1, true
	}
	return theirs
}

// giveWay settles an item that this device marks as one record and another
// device in the network as another, as a file put back, or kept here on one of
// them, may leave it: the device with the lower ID keeps its mark, and the
// other drops its own, so each record is the same item on both, and neither
// makes the other's record another item, turn after turn. The item then takes
// the other's mark where it can (settling.adopt), and the record it was is put
// in the file as an item of its own, as any record not in it.
func (st *settling) giveWay(view *secrets.SyncView, items map[string]secrets.Export, others []secrets.SyncState) {
	me := st.m.Info.Device
	view.State.Marks = slices.DeleteFunc(view.State.Marks, func(own secrets.SyncMark) bool {
		it, ok := items[own.Item]
		if !ok || own.Removed != 0 || WhyNotSynced(it) != "" {
			return false
		}
		for _, o := range others {
			if _, in := st.r.Device(o.Device); !in || o.Device > me {
				continue
			}
			for _, mk := range o.Marks {
				if mk.Item == own.Item && mk.Removed == 0 && mk.Record != own.Record {
					log.Printf("network: the item %s of the vault file is another synced record on another computer that shares the file: its mark here goes", own.Item)
					return true
				}
			}
		}
		return false
	})
}

// letGoneElsewhere lets go each item kept here that LetSecretSync let go on
// another computer that shares the file, as that computer's mark in the file
// says: it was let go while it was the version this kakel's note says it was
// kept at (secrets.SyncMark.Let), or that computer synced the item as it is
// now on that version. The note here would only keep it here again, and the
// other computer's click undone. A mark on another version, or one of an item
// kept from the start, lets nothing go: an older copy of the file put back
// keeps an item kept since here.
func (st *settling) letGoneElsewhere(view *secrets.SyncView, keys [][]byte, change *secrets.SyncChange) {
	for i := range view.Items {
		it := &view.Items[i]
		note, ok := st.notes.Here[it.ID]
		if !ok || note.Version == "" || note.Removed || !syncsKind(*it) {
			continue
		}
		sum := sumOf(*it)
		var by *secrets.SyncMark
		for _, o := range view.Others {
			for _, mk := range o.Marks {
				if mk.Item != it.ID || mk.Removed != 0 {
					continue
				}
				if mk.Let && mk.Version == note.Version || mk.Sum == sum && mk.Version != note.Version && slices.Contains(mk.From, note.Version) {
					by = &mk
				}
			}
		}
		if by == nil {
			continue
		}
		let := &letGo{record: by.Record}
		for _, key := range keys {
			if s := keptSum(key, *it); s != "" {
				let.sums = append(let.sums, s)
			}
		}
		st.notes.letGo(it.ID, note, let)
		log.Printf("network: the item %s of the vault file was let sync again on another computer that shares the file: it syncs here too", it.ID)
		if it.KeepHere {
			it.KeepHere = false
			change.LetGo = append(change.LetGo, it.ID)
		}
	}
}

// noteOf is the note of the item with the vault ID id, kept here: its own, or,
// for an ID the kept item had before it was written anew, the note that has
// it in Before, and that note's ID. "" for its own.
func (st *settling) noteOf(id string) (string, keptNote, bool) {
	if note, ok := st.notes.Here[id]; ok {
		return "", note, true
	}
	for _, by := range slices.Sorted(maps.Keys(st.notes.Here)) {
		if note := st.notes.Here[by]; slices.Contains(note.Before, id) {
			return by, note, true
		}
	}
	return "", keptNote{}, false
}

// moved finds, for each mark of this device whose item is gone from the file
// without a click, the item it is now under another ID, before row 22 puts it
// back: another program wrote the file anew, maybe while another computer that
// shares it kept its marks. That item is one this device doesn't mark: first
// one that another device of this network marks as the record, then one just
// as the mark knew it (its sum). The mark moves to it, so the record is one
// item, never put back beside it.
func (st *settling) moved(view *secrets.SyncView, items map[string]secrets.Export, others []secrets.SyncState, mine map[string]int) {
	used := map[string]bool{}
	free := func(id string) bool {
		it, ok := items[id]
		_, marked := mine[id]
		return ok && !marked && !used[id] && WhyNotSynced(it) == ""
	}
	var gone []int
	for i, mk := range view.State.Marks {
		if _, ok := items[mk.Item]; !ok && mk.Removed == 0 {
			gone = append(gone, i)
		}
	}
	if len(gone) == 0 {
		return
	}
	ids := slices.Sorted(maps.Keys(items))
	for _, i := range gone {
		own := view.State.Marks[i]
		to, with := "", own
		for _, o := range others {
			for _, mk := range o.Marks {
				if to == "" && mk.Record == own.Record && mk.Removed == 0 && free(mk.Item) {
					to = mk.Item
					with = secrets.SyncMark{Record: own.Record, Version: mk.Version, From: slices.Clone(mk.From), Sum: mk.Sum}
				}
			}
		}
		for _, id := range ids {
			if to == "" && own.Sum != "" && free(id) && sumOf(items[id]) == own.Sum {
				to = id
			}
		}
		if to == "" {
			continue
		}
		log.Printf("network: the item %s of the vault file is gone without a click, and the item %s is the same synced record: it is taken for it", own.Item, to)
		with.Item, with.Let = to, false
		view.State.Marks[i] = with
		delete(mine, own.Item)
		mine[to], used[to] = i, true
	}
}

// keptSteps are the steps of settling.keepHere: by ID or mark, by name and
// value now, by value now, by name and an earlier value, by an earlier value.
const keptSteps = 5

// free reports whether the note of the item id can be taken by another item:
// that item is out of the file, the note wasn't taken in this settling, and it
// isn't known by its ID alone.
func (st *settling) free(id string) bool {
	note := st.notes.Here[id]
	return !st.inFile[id] && !st.took[id] && !note.Moved && !note.Removed
}

// keptAs is the note of an item kept here that is no longer in the file, and was
// the record id, and the item's ID, when there is one free.
func (st *settling) keptAs(id string) (string, keptNote, bool) {
	for _, item := range slices.Sorted(maps.Keys(st.notes.Here)) {
		if note := st.notes.Here[item]; id != "" && note.Record == id && st.free(item) {
			return item, note, true
		}
	}
	return "", keptNote{}, false
}

// dropped reports whether the record id, at end, was an item kept here that
// RemoveSecret took out of the file, and that hasn't come back: the others'
// copy isn't put in the file. Where it was changed on this computer since
// (settling.typedHere), it is: a value typed here is never hidden.
func (st *settling) dropped(id string, end network.SecretVersion) bool {
	for item, note := range st.notes.Here {
		if note.Removed && note.Record == id && !st.inFile[item] && !st.typedHere(end, note.Version) {
			return true
		}
	}
	return false
}

// typedHere reports whether end, a record's version, was made on this computer
// and is not the version since, that a kept item's mark or note says: a value
// typed here in a synced item, or settled here, after that item was kept. It is
// put in the file, never hidden behind a kept item or a removed one: this
// computer may be the only one that would show it, as the others keep or
// removed their own.
func (st *settling) typedHere(end network.SecretVersion, since string) bool {
	return since != "" && end.V != since && !end.Gone && end.Item != nil && end.By == st.m.Info.Device
}

// keptLike is the note of an item kept here that is no longer in the file, that
// it matches at step of settling.keepHere, and the item's ID, when there is one
// free.
func (st *settling) keptLike(it secrets.Export, keys [][]byte, step int) (string, keptNote, bool) {
	named, before := step == 1 || step == 3, step >= 3
	var sums, names []string
	for _, key := range keys {
		if sum := keptSum(key, it); sum != "" {
			sums = append(sums, sum)
		}
		names = append(names, keptName(key, it.Name))
	}
	for _, id := range slices.Sorted(maps.Keys(st.notes.Here)) {
		note := st.notes.Here[id]
		if !st.free(id) {
			continue
		}
		if named && (note.Name == "" || !slices.ContainsFunc(names, func(n string) bool { return hmac.Equal([]byte(n), []byte(note.Name)) })) {
			continue
		}
		had := []string{note.Sum}
		if before {
			had = note.Was
		}
		if slices.ContainsFunc(sums, func(sum string) bool { return sumIn(had, sum) }) {
			return id, note, true
		}
	}
	return "", keptNote{}, false
}

// sumIn reports whether sums has sum.
func sumIn(sums []string, sum string) bool {
	return slices.ContainsFunc(sums, func(s string) bool { return s != "" && hmac.Equal([]byte(s), []byte(sum)) })
}

// noteKept notes each item of the file kept here, as it is now, in st.notes.Here:
// its mark, and the hash of its value and notes. One the user kept here by its
// flag alone is noted from now on. One that is no longer in the file stays noted:
// it may come back, under another ID too. One in the file is taken by its value
// again, also where it was known by its ID alone.
func (st *settling) noteKept(view secrets.SyncView, keys [][]byte, marks []secrets.SyncMark) {
	markOf := map[string]secrets.SyncMark{}
	for _, mk := range marks {
		markOf[mk.Item] = mk
	}
	for _, it := range view.Items {
		if !it.KeepHere || !syncsKind(it) {
			continue
		}
		if st.notes.Here == nil {
			st.notes.Here = map[string]keptNote{}
		}
		note := st.notes.Here[it.ID]
		note.Moved, note.Removed, note.At = false, false, 0
		if mk, ok := markOf[it.ID]; ok {
			note.Record, note.Version, note.From = mk.Record, mk.Version, slices.Clone(mk.From)
		}
		sum := ""
		if len(keys) > 0 {
			sum, note.Name = keptSum(keys[0], it), keptName(keys[0], it.Name)
		}
		if note.Sum != "" && note.Sum != sum {
			note.Was = slices.Insert(slices.DeleteFunc(note.Was, func(s string) bool { return s == note.Sum || s == sum }), 0, note.Sum)
			note.Was = note.Was[:min(len(note.Was), mostWas)]
		}
		note.Sum = sum
		st.notes.Here[it.ID] = note
	}
}

// keptKeys are the keys of keptSum, from this computer's vault keys, the newest
// first.
func keptKeys(u Unlocked) [][]byte {
	var out [][]byte
	for _, k := range u.vaults() {
		mac := hmac.New(sha256.New, k.Bytes())
		mac.Write([]byte("kakel: an item kept on this computer only"))
		out = append(out, mac.Sum(nil))
	}
	return out
}

// keptSum is a hash of the value and notes of it, keyed with key, so that the
// store, which isn't sealed, says nothing of them: "" for an item with neither.
func keptSum(key []byte, it secrets.Export) string {
	if it.Value == "" && it.Notes == "" {
		return ""
	}
	raw, _ := json.Marshal(struct{ Kind, Value, Notes string }{string(it.Kind), it.Value, it.Notes})
	mac := hmac.New(sha256.New, key)
	mac.Write(raw)
	clear(raw)
	return hex.EncodeToString(mac.Sum(nil))
}

// keptName is a hash of the name of an item, keyed with key as keptSum.
func keptName(key []byte, name string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("name\x00"))
	mac.Write([]byte(name))
	return hex.EncodeToString(mac.Sum(nil))
}

// counted is how many records count towards the most a network has: those
// settled, and those that wait for a key that the roster has, by waiting.
func (st *settling) counted(waiting map[string]bool) int {
	n := len(st.final)
	for _, counts := range waiting {
		if counts {
			n++
		}
	}
	return n
}

// misfit is why end, or one of splits, can't be written: nil when all can.
func misfit(end *network.SecretVersion, splits []network.SplitSecret) error {
	if end != nil {
		if err := end.Fits(); err != nil {
			return err
		}
	}
	for _, sp := range splits {
		if err := sp.Version.Fits(); err != nil {
			return err
		}
	}
	return nil
}

// age counts how long each record's item has been removed, and leaves only a
// marker of one removed 30 days (row 11). The days are counted here, by this
// computer's clock, from when it first saw the removal: never from the time the
// removal says, which a clock behind or a forged one would make long past. A
// jump of the clock counts at most mostJump, and one back counts nothing.
func (st *settling) age() {
	var dt int64
	if st.notes.Tick > 0 {
		dt = min(max(st.now-st.notes.Tick, 0), mostJump.Milliseconds())
	}
	st.notes.Tick = max(st.notes.Tick, st.now)
	gone := map[string]int64{}
	for _, id := range slices.Sorted(maps.Keys(st.final)) {
		end := st.final[id]
		if !end.Gone || end.Item == nil {
			continue
		}
		age, seen := st.notes.Gone[id]
		if seen {
			age += dt
		}
		if age >= network.SecretsKeptGone.Milliseconds() {
			st.final[id] = network.SecretMarker(end)
			continue
		}
		gone[id] = age
	}
	for id, age := range st.notes.Gone {
		if _, ok := st.final[id]; !ok {
			// It waits: counted again when it is settled.
			gone[id] = age
		}
	}
	st.notes.Gone = gone
}

// markFrom is how many of a version's line its mark keeps.
const markFrom = 4

// load reads and opens the copies held and come.
func (st *settling) load() error {
	held, err := st.m.Store.RecordsOf(network.KindSecret)
	if err != nil {
		return err
	}
	for _, sl := range held {
		c := st.open(sl, nil, false)
		st.recs[sl.ID] = &secretRec{held: &c}
	}
	beside, err := st.m.Store.Beside()
	if err != nil {
		return err
	}
	for id, sls := range beside {
		sr := st.recs[id]
		if sr == nil {
			sr = &secretRec{}
			st.recs[id] = sr
		}
		var prev *network.Record
		if sr.held != nil && sr.held.is != copyJunk {
			prev = &sr.held.rec
		}
		for _, sl := range sls {
			c := st.open(sl, prev, true)
			sr.came = append(sr.came, &c)
		}
	}
	return nil
}

// open opens sl as far as it opens. A copy come is checked in full against the
// roster, over prev; the copy held was, as it was taken.
func (st *settling) open(sl network.Sealed, prev *network.Record, came bool) secretCopy {
	c := secretCopy{sl: sl, is: copyJunk}
	var rec network.Record
	var err error
	if came {
		rec, err = network.OpenRecord(st.r, st.dring, prev, sl)
	} else {
		_, rec, err = network.Unseal(st.r.Network, sl, st.dring)
	}
	switch {
	case came && errors.Is(err, network.ErrUnknownWriter):
		return st.openLeft(sl)
	case errors.Is(err, network.ErrNoKey):
		// A data key this kakel hasn't got yet.
		c.is = copyWaits
		return c
	case err != nil || rec.Kind != network.KindSecret || rec.Deleted || rec.ID != sl.ID:
		return c
	}
	return st.openSecret(c, rec)
}

// openSecret opens the version of rec, the record of the copy c.
func (st *settling) openSecret(c secretCopy, rec network.Record) secretCopy {
	c.rec = rec
	ver, epoch, err := network.OpenSecret(st.r.Network, rec.ID, rec.Body, st.ring)
	c.epoch = epoch
	switch {
	case errors.Is(err, network.ErrSecretWaits):
		// Row 14. One sealed with a key above the roster's waits only until a
		// sync finds the roster current (syncer.dropAboveRoster), and doesn't
		// count towards the most records meanwhile.
		c.is, c.above = copyWaits, aboveRoster(st.r, epoch)
	case err == nil:
		c.ver, c.is = ver, copyOpen
	default:
		c.is = copyJunk
	}
	return c
}

// aboveRoster reports whether epoch is above every secrets key that r, signed by
// an admin key, has.
func aboveRoster(r *network.Roster, epoch uint64) bool {
	return r.Secrets != nil && epoch > r.Secrets.Epoch
}

// openLeft opens sl, a copy that a kakel removed from the network since wrote,
// with the roster version that still listed it (row 28). It is taken as any
// other copy when the removed kakel's last head held here names it: it wrote it
// while it was in. Else it is copyLeft, kept as an item of its own: a removed
// kakel's key, stolen, still signs.
func (st *settling) openLeft(sl network.Sealed) secretCopy {
	c := secretCopy{sl: sl, is: copyJunk}
	if !st.left {
		hist, err := st.m.Store.History()
		if err != nil {
			c.is = copyWaits
			return c
		}
		heads, err := st.m.Store.Heads()
		if err != nil {
			c.is = copyWaits
			return c
		}
		st.left, st.hist, st.heads, st.called = true, hist, heads, st.m.called()
	}
	rec, now, ok := openLeft(st.r, st.hist, st.dring, sl)
	if !ok || now || rec.Kind != network.KindSecret || rec.Deleted || rec.ID != sl.ID {
		return c
	}
	c = st.openSecret(c, rec)
	if c.is != copyOpen {
		return c
	}
	if old, ok := listing(st.r, st.hist, sl); !ok || !headNames(old, st.heads, rec) {
		c.is = copyLeft
	}
	return c
}

// callLeft is what the removed kakel id was called, for an item of its own made
// of what it wrote.
func (st *settling) callLeft(id string) string {
	if st.called == nil {
		st.called = st.m.called()
	}
	return st.called(id)
}

// known is the version with the ID v among the record's copies, and those they
// say: nil when there is none.
func (st *settling) known(sr *secretRec, v string) *network.SecretVersion {
	for _, c := range sr.copies() {
		if c.is == copyOpen && c.ver.V == v {
			ver := c.ver
			return &ver
		}
	}
	return nil
}

// local is the version that the file's item of the mark mk is, made here, when
// it is not one the store has: an edit, a removal clicked, or one the store
// lacks as a stop came between (rows 21, 23 and 25). nil for none.
//
// Where the store has a version made from this file that the file doesn't say
// yet (wroteNote), the item is on that one: the user saved again while it was
// settled, or a stop came between the store and the file. So a value typed
// twice on one computer is one edit after another, never two made apart.
func (st *settling) local(mk secrets.SyncMark, items map[string]secrets.Export, sr *secretRec) *network.SecretVersion {
	me, name := st.m.Info.Device, st.m.Info.DeviceName
	on, from, sum := mk.Version, mk.From, mk.Sum
	if w, ok := st.notes.Wrote[mk.Record]; ok && w.Mark == mk.Version && st.saves >= w.Saves && mk.Removed == 0 {
		on, from, sum = w.Local, w.Line, w.Sum
	}
	base := st.known(sr, on)
	onBase := func() network.SecretVersion {
		if base != nil {
			return network.SecretOn(*base, me, name, st.now)
		}
		line := append([]string{on}, from...)
		line = slices.DeleteFunc(line, func(id string) bool { return !network.ValidID(id) })
		return network.SecretVersion{V: network.NewSecretID(), Line: slices.Compact(line), By: me, From: name, At: st.now}
	}
	note := func(v network.SecretVersion, sum string) *network.SecretVersion {
		st.wrote[mk.Record] = wroteNote{Local: v.V, Line: slices.Clone(v.Line[:min(len(v.Line), markFrom)]), Mark: mk.Version,
			Sum: sum, Saves: st.saves}
		return &v
	}
	if mk.Removed != 0 {
		if base != nil && base.Gone {
			return nil
		}
		v := onBase()
		v.Gone, v.GoneAt = true, mk.Removed
		if base != nil {
			v.Item = base.Item
		}
		return &v
	}
	it, ok := items[mk.Item]
	if !ok || WhyNotSynced(it) != "" {
		// Missing: put back. Kept here, or one the record can't hold: its own.
		return nil
	}
	var baseItem *network.SecretItem
	if base != nil {
		baseItem = base.Item
	}
	if sumOf(it) != sum {
		v := onBase()
		v.Gone, v.GoneAt, v.Item = false, 0, secretOf(it, baseItem)
		return note(v, sumOf(it))
	}
	if base != nil || st.seen(sr, on) {
		return nil
	}
	// Row 25: the file has a version the store lacks.
	if !network.ValidID(on) {
		return nil
	}
	line := slices.DeleteFunc(slices.Clone(from), func(id string) bool { return !network.ValidID(id) || id == on })
	v := network.SecretVersion{V: on, Line: line, By: me, From: name, At: st.now, Item: secretOf(it, nil)}
	return note(v, sumOf(it))
}

// seen reports whether a copy of the record is on the version v.
func (st *settling) seen(sr *secretRec, v string) bool {
	return slices.ContainsFunc(sr.copies(), func(c *secretCopy) bool { return c.is == copyOpen && c.ver.On(v) })
}

// equalTo is a record that is the same as it in every field but the places to
// sign in, and not claimed by another item. After the first time, a record
// this kakel keeps out of the file (settling.dropped, settling.keptAs) is not
// one.
func (st *settling) equalTo(it secrets.Export, claimed map[string]bool, started bool) (string, bool) {
	want := secretOf(it, nil)
	want.Logins, want.Made, want.Changed = nil, 0, 0
	for _, id := range slices.Sorted(maps.Keys(st.final)) {
		v := st.final[id]
		if claimed[id] || v.Gone || v.Item == nil {
			continue
		}
		if started {
			if _, _, kept := st.keptAs(id); kept || st.dropped(id, v) {
				continue
			}
		}
		got := *v.Item
		got.Logins, got.Made, got.Changed = nil, 0, 0
		if network.SameSecret(network.SecretVersion{Item: &got}, network.SecretVersion{Item: want}) {
			return id, true
		}
	}
	return "", false
}

// mostUnread is how long a synced secret the hub holds and this kakel can't
// read keeps a new item from being made a record (settling.behind): a kakel
// that has its data key seals it again with the newest at its next sync, and a
// copy a thief put on the hub never opens.
const mostUnread = 7 * 24 * time.Hour

// behind reports whether a record of the network may be one this kakel can't
// read yet: a copy waits for a secrets key the roster has (row 14), or the hub
// holds one sealed with a data key from before this kakel was let in
// (syncer.noteUnread). An item never synced then waits, as it may be that
// record, and isn't made a new one that the record comes back beside.
func (st *settling) behind(waiting map[string]bool) bool {
	for _, counts := range waiting {
		if counts {
			return true
		}
	}
	unread, err := st.m.Store.SecretsUnread()
	if err != nil {
		log.Printf("network: read which synced passwords and notes the hub holds can't be read yet: %v: new items wait", err)
		return true
	}
	for id, at := range unread {
		if _, held := st.final[id]; !held && st.now-at < mostUnread.Milliseconds() {
			return true
		}
	}
	return false
}

// named reports whether a synced item that isn't removed has the name.
func (st *settling) named(name string) bool {
	for _, v := range st.final {
		if !v.Gone && v.Item != nil && v.Item.Name == name {
			return true
		}
	}
	return false
}

// write puts the version the record id ends at in the store. One that came,
// sealed with the newest key, at the highest revision, is taken as it is (rows 2
// and 4). Else it is sealed and signed here, one revision above every copy, and
// goes in the outbox (rows 3, 5, 6 and on).
func (st *settling) write(id string, settled []*secretCopy) error {
	end := st.final[id]
	sr := st.recs[id]
	if sr == nil {
		sr = &secretRec{}
	}
	var top uint64
	for _, c := range append(sr.copies(), settled...) {
		top = max(top, c.sl.Revision)
	}
	var heldSig []byte
	if sr.held != nil {
		heldSig = sr.held.sl.Sig
	}
	// What a hub offered goes first: it is there already.
	at := slices.ContainsFunc(sr.copies(), func(c *secretCopy) bool {
		return c.sl.Revision == top && !(c.is == copyOpen && network.SameSecretVersion(c.ver, end))
	})
	if !at {
		for _, c := range slices.Concat(sr.came, []*secretCopy{sr.held}) {
			if c == nil || c.is != copyOpen || c.sl.Revision != top || c.epoch != st.newest.Epoch || !network.SameSecretVersion(c.ver, end) {
				continue
			}
			if c == sr.held {
				return nil
			}
			return st.m.Store.GiveWay(c.sl, heldSig)
		}
	}
	if top >= network.MaxRevision {
		return fmt.Errorf("the synced secret %s has no revision left", id)
	}
	body, err := network.SealSecret(st.r.Network, id, end, st.newest)
	if err != nil {
		return fmt.Errorf("seal the synced secret %s: %w", id, err)
	}
	rec := network.Record{ID: id, Kind: network.KindSecret, Revision: top + 1, Writer: st.m.Info.Device,
		Time: max(st.now, heldTime(sr)+1), Body: body}
	var prev *network.Record
	if sr.held != nil && sr.held.is != copyJunk && sr.held.is != copyLeft {
		prev = &sr.held.rec
	}
	if err := network.Allowed(st.r, prev, rec); err != nil {
		return fmt.Errorf("write the synced secret %s: %w", id, err)
	}
	sl, err := st.m.sealWith(st.r, st.dring, rec)
	if err != nil {
		return fmt.Errorf("write the synced secret %s: %w", id, err)
	}
	if err := st.m.Store.Settle(sl, heldSig); err != nil {
		return fmt.Errorf("write the synced secret %s: %w", id, err)
	}
	st.rep.Sent++
	return nil
}

// heldTime is the edit time of the copy held, 0 for none.
func heldTime(sr *secretRec) int64 {
	if sr.held == nil {
		return 0
	}
	return sr.held.rec.Time
}

// syncsKind reports whether it is of a kind that syncs: a password or a note.
func syncsKind(it secrets.Export) bool { return vaultKind(string(it.Kind)) }

// vaultKind reports whether a synced item of kind goes in the vault file.
func vaultKind(kind string) bool {
	return kind == string(secrets.Password) || kind == string(secrets.Note)
}

// WhyNotSynced says why the item it of the vault file isn't synced, "" when it
// is: a password or a note that opens no key file, isn't kept here, and that a
// record can hold. An item that isn't synced stays on this computer.
func WhyNotSynced(it secrets.Export) NotSynced {
	switch {
	case !syncsKind(it):
		return NotSyncedKind
	case it.File != "":
		return NotSyncedFile
	case it.KeepHere:
		return NotSyncedHere
	case len(it.Value)+len(it.Notes) > network.MostSecretValue:
		return NotSyncedLarge
	case it.Name == "" || len(it.Name) > network.MostSecretName:
		return NotSyncedName
	case slices.ContainsFunc(it.Logins, func(l string) bool { return l == "" || len(l) > network.MostSecretLogin }):
		return NotSyncedLogin
	}
	switch err := network.SecretItemFits(*secretOf(it, nil)); {
	case err == nil:
		return ""
	case errors.Is(err, network.ErrSecretTooLarge):
		return NotSyncedLarge
	default:
		return NotSyncedText
	}
}

// secretOf is the synced item of the vault's it, with the fields of base that
// this kakel doesn't know.
func secretOf(it secrets.Export, base *network.SecretItem) *network.SecretItem {
	out := &network.SecretItem{Kind: string(it.Kind), Name: it.Name, User: it.User, Value: it.Value, URL: it.URL,
		Notes: it.Notes, Logins: slices.Clone(it.Logins), Made: millis(it.Made), Changed: millis(it.Changed)}
	if len(out.Logins) == 0 {
		out.Logins = nil
	}
	if base != nil {
		out.Unknown = slices.Clone(base.Unknown)
	}
	return out
}

// exportOf is the vault's item of the synced it, with no ID yet.
func exportOf(it *network.SecretItem) secrets.Export {
	e := secrets.Export{Item: secrets.Item{Name: it.Name, Kind: secrets.Kind(it.Kind), User: it.User,
		Logins: slices.Clone(it.Logins), URL: it.URL, Notes: it.Notes}, Value: it.Value}
	if it.Made > 0 {
		e.Made = time.UnixMilli(it.Made).UTC()
	}
	if it.Changed > 0 {
		e.Changed = time.UnixMilli(it.Changed).UTC()
	}
	return e
}

// millis is t in Unix milliseconds, 0 for none.
func millis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// sumOf is what tells an item changed: a hash of what syncs of it.
func sumOf(it secrets.Export) string {
	raw, _ := json.Marshal(struct {
		Kind, Name, User, Value, URL, Notes string
		Logins                              []string
	}{string(it.Kind), it.Name, it.User, it.Value, it.URL, it.Notes, nonEmpty(it.Logins)})
	sum := sha256.Sum256(raw)
	clear(raw)
	return hex.EncodeToString(sum[:])
}

func nonEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}

// joinLogins is a, with those of b it lacks after.
func joinLogins(a, b []string) []string {
	out := slices.Clone(a)
	for _, l := range b {
		if !slices.ContainsFunc(out, func(x string) bool { return secrets.SameLogin(x, l) }) {
			out = append(out, l)
		}
	}
	return nonEmpty(out)
}

// newItemID is a new vault item's ID.
func newItemID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// RemoveSecret removes the synced item with the vault ID item: the click on
// Remove, which is the only thing that deletes one. It is gone from the file at
// once, and from the others as they settle. For 30 days it is in Recently
// deleted. An item kept on this computer only goes from this computer alone:
// what the others have is theirs.
func (m *Member) RemoveSecret(u Unlocked, f SecretsFile, item string) (SecretsReport, error) {
	m.secretsMu.Lock()
	defer m.secretsMu.Unlock()
	// An edit not sent yet goes first, so the removal is of what was there.
	if _, err := m.settleSecretsLocked(u, f); err != nil {
		return SecretsReport{}, err
	}
	// Kept here, it is known by its ID alone from now on: a new item with its
	// value isn't kept here for it, and an older copy of the file that has
	// this very item keeps it here still. That is noted before the file
	// changes: a stop between leaves the item in the file, kept here as it
	// was, and never the others' copy put in the file as the kept one.
	err := m.removeKept(f, item, func(gone *secrets.SyncMark) error { return m.forgetKept(item, nil, gone) })
	if errors.Is(err, errNotSynced) {
		err = m.markSecret(f, item, func(mk *secrets.SyncMark, c *secrets.SyncChange) {
			mk.Removed = max(Now().UnixMilli(), 1)
			c.Remove = append(c.Remove, item)
		})
	}
	if err != nil {
		log.Printf("network: removing the item %s of the vault file: %v", item, err)
		return SecretsReport{}, err
	}
	return m.settleSecretsLocked(u, f)
}

// removeKept takes the item with the vault ID item out of the file, where it is
// kept here: by the file's flag, or by what this kakel noted
// (settling.keepHere). Its mark goes with it, so that nothing is sent; one with
// a removal still to send (Keep on this computer only, where the others don't
// keep theirs) stays, and that removal is sent. before is called with the mark
// that goes, nil for none, before the file is written. It fails with
// errNotSynced for any other item.
func (m *Member) removeKept(f SecretsFile, item string, before func(gone *secrets.SyncMark) error) error {
	r, err := m.Roster()
	if err != nil {
		return err
	}
	notes, err := m.secretsNotes()
	if err != nil {
		return err
	}
	_, noted := notes.Here[item]
	for try := 0; ; try++ {
		view, err := f.SyncedView(r.Network, m.Info.Device)
		if err != nil {
			return err
		}
		at := slices.IndexFunc(view.Items, func(it secrets.Export) bool { return it.ID == item })
		if at < 0 || !syncsKind(view.Items[at]) || !noted && !view.Items[at].KeepHere {
			return errNotSynced
		}
		var gone *secrets.SyncMark
		state := view.State
		state.Marks = slices.DeleteFunc(slices.Clone(state.Marks), func(mk secrets.SyncMark) bool {
			if mk.Item != item || mk.Removed != 0 {
				return false
			}
			gone = &mk
			return true
		})
		if err := before(gone); err != nil {
			return err
		}
		err = f.ApplySync(view.Saves, secrets.SyncChange{State: state, Remove: []string{item}})
		if errors.Is(err, secrets.ErrVaultChanged) && try < 4 {
			continue
		}
		return err
	}
}

// LetSecretSync syncs the item with the vault ID item again, that was kept on
// this computer only: the only way, but RemoveSecret, that this kakel lets one
// go (settling.keepHere). Its value goes to the others as an edit of what they
// have, or as a new item.
func (m *Member) LetSecretSync(u Unlocked, f SecretsFile, item string) (SecretsReport, error) {
	m.secretsMu.Lock()
	defer m.secretsMu.Unlock()
	r, err := m.Roster()
	if err != nil {
		return SecretsReport{}, err
	}
	keys := keptKeys(u)
	for try := 0; ; try++ {
		view, err := f.SyncedView(r.Network, m.Info.Device)
		if err != nil {
			log.Printf("network: letting an item kept here sync again: %v", err)
			return SecretsReport{}, err
		}
		// Forgotten, and so are its record and value in the notes of items
		// kept here that are no longer in the file: else the item would be
		// taken for one of those, and kept here again.
		let := &letGo{}
		if at := slices.IndexFunc(view.Items, func(it secrets.Export) bool { return it.ID == item }); at >= 0 {
			for _, key := range keys {
				if sum := keptSum(key, view.Items[at]); sum != "" {
					let.sums = append(let.sums, sum)
				}
			}
		}
		if at := slices.IndexFunc(view.State.Marks, func(mk secrets.SyncMark) bool { return mk.Item == item }); at >= 0 {
			let.record = view.State.Marks[at].Record
		}
		if err := m.forgetKept(item, let, nil); err != nil {
			log.Printf("network: letting an item kept here sync again: %v", err)
			return SecretsReport{}, err
		}
		// Said in its mark, for another computer that shares the file
		// (settling.letGoneElsewhere).
		state := view.State
		state.Marks = slices.Clone(state.Marks)
		for i := range state.Marks {
			if state.Marks[i].Item == item {
				state.Marks[i].Let = true
			}
		}
		err = f.ApplySync(view.Saves, secrets.SyncChange{State: state, LetGo: []string{item}})
		if errors.Is(err, secrets.ErrVaultChanged) && try < 4 {
			continue
		}
		if err != nil {
			log.Printf("network: letting an item kept here sync again: %v", err)
			return SecretsReport{}, err
		}
		break
	}
	return m.settleSecretsLocked(u, f)
}

// letGo is an item kept here that syncs again: the record it is, by its mark
// or by its note, and the sums of its value now (keptSum).
type letGo struct {
	record string
	sums   []string
}

// forgetKept forgets what this kakel noted of the item with the vault ID item,
// kept here. With let nil it was removed (RemoveSecret): it is noted by its ID
// alone, so that no other item is taken for it, and a copy of the file that
// has it keeps it here; with gone, the mark it had, the record it was is noted
// too, so that the others' copy of it isn't put in the file. With let it syncs
// again (LetSecretSync): it is forgotten, and the other notes forget the record
// it is and its value now too, so that it isn't taken for an item they note and
// kept here again.
func (m *Member) forgetKept(item string, let *letGo, gone *secrets.SyncMark) error {
	notes, err := m.secretsNotes()
	if err != nil {
		return err
	}
	note, ok := notes.Here[item]
	if let == nil {
		switch {
		case gone != nil:
			if notes.Here == nil {
				notes.Here = map[string]keptNote{}
			}
			notes.Here[item] = keptNote{Record: gone.Record, Version: gone.Version, From: slices.Clone(gone.From), Removed: true,
				At: max(Now().UnixMilli(), 1)}
		case ok:
			notes.Here[item] = keptNote{}
		default:
			return nil
		}
		return m.putSecretsNotes(notes)
	}
	notes.letGo(item, note, let)
	return m.putSecretsNotes(notes)
}

// letGo forgets the note of item, kept here, that syncs again, and the other
// notes forget the record it is and its value now (let), so that it isn't
// taken for an item they note and kept here again.
func (n *secretsNotes) letGo(item string, note keptNote, let *letGo) {
	delete(n.Here, item)
	records := []string{let.record, note.Record}
	for id, o := range n.Here {
		if o.Record != "" && slices.Contains(records, o.Record) {
			o.Record, o.Version, o.From = "", "", nil
		}
		if slices.Contains(let.sums, o.Sum) {
			o.Sum = ""
		}
		o.Was = slices.DeleteFunc(o.Was, func(s string) bool { return slices.Contains(let.sums, s) })
		n.Here[id] = o
	}
}

// KeepSecretHere keeps the synced item with the vault ID item on this computer
// only. With othersKeep the others keep their copies, as their own; else it is
// removed there, as by Remove, and stays here.
func (m *Member) KeepSecretHere(u Unlocked, f SecretsFile, item string, othersKeep bool) (SecretsReport, error) {
	m.secretsMu.Lock()
	defer m.secretsMu.Unlock()
	if _, err := m.settleSecretsLocked(u, f); err != nil {
		return SecretsReport{}, err
	}
	if err := m.markSecret(f, item, func(mk *secrets.SyncMark, c *secrets.SyncChange) {
		c.KeepHere = append(c.KeepHere, item)
		mk.Let = false
		if !othersKeep {
			mk.Removed = max(Now().UnixMilli(), 1)
		}
	}); err != nil {
		return SecretsReport{}, err
	}
	return m.settleSecretsLocked(u, f)
}

// markSecret changes the mark of the item with the vault ID item, in the file,
// and fails with errNotSynced where it has none.
func (m *Member) markSecret(f SecretsFile, item string, edit func(mk *secrets.SyncMark, c *secrets.SyncChange)) error {
	r, err := m.Roster()
	if err != nil {
		return err
	}
	for try := 0; ; try++ {
		view, err := f.SyncedView(r.Network, m.Info.Device)
		if err != nil {
			return err
		}
		at := slices.IndexFunc(view.State.Marks, func(mk secrets.SyncMark) bool { return mk.Item == item })
		if at < 0 {
			return errNotSynced
		}
		c := secrets.SyncChange{State: view.State}
		edit(&c.State.Marks[at], &c)
		err = f.ApplySync(view.Saves, c)
		if errors.Is(err, secrets.ErrVaultChanged) && try < 4 {
			continue
		}
		if err != nil {
			log.Printf("network: marking a synced item: %v", err)
		}
		return err
	}
}

// restoreKeptGone puts back the others' copy of the record, an item kept here
// that RemoveSecret took from this computer alone (keptGone): the notes of it
// forget the record, so the next settling puts that copy in the file, as a
// synced item. They stay, known by their IDs alone.
func (m *Member) restoreKeptGone(u Unlocked, f SecretsFile, record string) (SecretsReport, error) {
	notes, err := m.secretsNotes()
	if err != nil {
		log.Printf("network: putting a synced item back: %v", err)
		return SecretsReport{}, err
	}
	if _, ok := keptGone(notes, record); !ok {
		err := errors.New("that item isn't in Recently deleted")
		log.Printf("network: putting a synced item back: %v", err)
		return SecretsReport{}, err
	}
	for id, note := range notes.Here {
		if note.Removed && note.Record == record {
			notes.Here[id] = keptNote{Removed: true}
		}
	}
	if err := m.putSecretsNotes(notes); err != nil {
		log.Printf("network: putting a synced item back: %v", err)
		return SecretsReport{}, err
	}
	return m.settleSecretsLocked(u, f)
}

// DeletedSecret is an item in Recently deleted.
type DeletedSecret struct {
	// Record is the synced record's ID, for RestoreSecret.
	Record string
	Name   string
	Kind   string
	// Gone is when it was removed, and From the computer it was removed on.
	Gone time.Time
	From string
}

// RecentlyDeleted lists the synced items removed in the last 30 days, the
// latest first.
func (m *Member) RecentlyDeleted(u Unlocked) ([]DeletedSecret, error) {
	out, err := m.recentlyDeleted(u)
	if err != nil && !errors.Is(err, ErrSecretsOff) && !errors.Is(err, ErrNotReader) {
		log.Printf("network: listing the synced passwords and notes removed: %v", err)
	}
	return out, err
}

func (m *Member) recentlyDeleted(u Unlocked) ([]DeletedSecret, error) {
	ring, err := m.SecretsKeys(u)
	if err != nil && len(ring) == 0 {
		return nil, err
	}
	r, err := m.Roster()
	if err != nil {
		return nil, err
	}
	dring, err := m.Store.Keyring(m.Keys.Box)
	if err != nil {
		return nil, err
	}
	held, err := m.Store.RecordsOf(network.KindSecret)
	if err != nil {
		return nil, err
	}
	notes, err := m.secretsNotes()
	if err != nil {
		return nil, err
	}
	st := &settling{m: m, r: r, dring: dring, ring: ring}
	var out []DeletedSecret
	for _, sl := range held {
		c := st.open(sl, nil, false)
		if c.is != copyOpen || c.ver.Item == nil {
			continue
		}
		if !c.ver.Gone {
			// The others' copy of an item kept here that Remove took from
			// this computer alone: here, it is removed (keptGone).
			if at, ok := keptGone(notes, sl.ID); ok {
				out = append(out, DeletedSecret{Record: sl.ID, Name: c.ver.Item.Name, Kind: c.ver.Item.Kind,
					Gone: time.UnixMilli(at), From: m.Info.DeviceName})
			}
			continue
		}
		out = append(out, DeletedSecret{Record: sl.ID, Name: c.ver.Item.Name, Kind: c.ver.Item.Kind,
			Gone: time.UnixMilli(c.ver.GoneAt), From: c.ver.From})
	}
	slices.SortFunc(out, func(a, b DeletedSecret) int {
		return cmp.Or(b.Gone.Compare(a.Gone), strings.Compare(a.Record, b.Record))
	})
	return out, nil
}

// keptGone reports whether the record id was an item kept here that
// RemoveSecret took from this computer alone, in the last 30 days, while the
// others keep their copy, and when: that copy is in Recently deleted here.
func keptGone(notes secretsNotes, id string) (int64, bool) {
	var when int64
	found := false
	for _, note := range notes.Here {
		if !note.Removed || note.Record != id || note.At != 0 && Now().UnixMilli()-note.At >= network.SecretsKeptGone.Milliseconds() {
			continue
		}
		found, when = true, max(when, note.At)
	}
	return when, found
}

// RestoreSecret puts the synced item record, in Recently deleted, back.
func (m *Member) RestoreSecret(u Unlocked, f SecretsFile, record string) (SecretsReport, error) {
	m.secretsMu.Lock()
	defer m.secretsMu.Unlock()
	ring, err := m.SecretsKeys(u)
	if err != nil {
		return SecretsReport{}, err
	}
	r, err := m.Roster()
	if err != nil {
		return SecretsReport{}, err
	}
	dring, err := m.Store.Keyring(m.Keys.Box)
	if err != nil {
		return SecretsReport{}, err
	}
	sl, ok, err := m.Store.Record(record)
	if err != nil || !ok {
		err = cmp.Or(err, errors.New("that item isn't in Recently deleted"))
		log.Printf("network: putting a synced item back: %v", err)
		return SecretsReport{}, err
	}
	var rep SecretsReport
	st := &settling{m: m, r: r, dring: dring, ring: ring, newest: ring[0], now: Now().UnixMilli(), rep: &rep,
		recs: map[string]*secretRec{}, final: map[string]network.SecretVersion{}}
	c := st.open(sl, nil, false)
	if c.is == copyOpen && !c.ver.Gone && c.ver.Item != nil {
		return m.restoreKeptGone(u, f, record)
	}
	if c.is != copyOpen || !c.ver.Gone || c.ver.Item == nil {
		err := errors.New("that item isn't in Recently deleted")
		log.Printf("network: putting a synced item back: %v", err)
		return SecretsReport{}, err
	}
	back := network.SecretOn(c.ver, m.Info.Device, m.Info.DeviceName, st.now)
	back.Gone, back.GoneAt = false, 0
	st.recs[record] = &secretRec{held: &c}
	st.final[record] = back
	if err := st.write(record, nil); err != nil {
		log.Printf("network: putting a synced item back: %v", err)
		return rep, err
	}
	more, err := m.settleSecretsLocked(u, f)
	more.Sent += rep.Sent
	return more, err
}
