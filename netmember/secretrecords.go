package netmember

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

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
//   - KeepSecretHere is Keep on this computer only: the item goes out of the
//     vault file into this computer's own (secrets.Vault.KeepHereAt), where
//     the sync never sees it. LetSecretSync puts it back, to sync again.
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
	// WaitHere counts the records that aren't put in the vault file while
	// the file of the items kept on this computer only doesn't read: any may
	// be one kept here (secrets.SyncView.HereUnread).
	WaitHere int
	// HistoryHere are the IDs of the items of the vault file with earlier
	// values that stay on this computer: past the limits of the network's
	// history, or too large for a page by themselves (#517).
	HistoryHere []string
	// Here counts the items that stay on this computer as they can't be
	// synced: too large, a name or place to sign in too long, or too many. Out
	// says which, by their IDs in the vault file, and why (WhyNotSynced).
	Here int
	Out  []SecretOut
	// List is what it found of the list of what removed computers could
	// read (secretchange.go), and Records the synced record of each item of
	// the vault file, and of each kept here, by item ID.
	List    ListReport
	Records map[string]string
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
	add(r.WaitHere, "1 waits until the secrets kept on this computer only can be read", "%d wait until the secrets kept on this computer only can be read")
	return strings.Join(out, ", ")
}

// ErrSyncAfter says that Keep on this computer only, or Let sync, is done,
// but the settling of the synced secrets after it failed: the item moved,
// and what failed is joined to this.
var ErrSyncAfter = errors.New("the secret moved, but the sync after it failed")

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
			log.Printf("network: settling the synced passwords, notes and SSH keys: %v", err)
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
	// first are the items marked by settling.unmarked, by record.
	first map[string]string
	// hidden are the records this computer keeps out of the vault file, by
	// ID, each with the version it was then: one an item kept on this
	// computer only was, and one whose item kept here was removed here
	// (secrets.SyncView.Kept and Gone). The others keep theirs.
	hidden map[string]string
	// left is read once, for copies a kakel removed since wrote: the roster
	// versions held, the heads held, and what each kakel is called.
	left   bool
	hist   []*network.Roster
	heads  []network.SignedHead
	called func(id string) string
	// dt is how much of the time since the last settling counts, as age
	// counts it.
	dt int64
	// waiting are the records that wait for a key, and gone and top what
	// the roster versions here say of the computers removed (removedHere).
	// Where they don't go back to the first, firstKey is the newest key of the
	// first held, 0 where they do; earlier are the removals taken as before
	// that first (listTaken).
	waiting  map[string]bool
	gone     map[string]uint64
	top      uint64
	firstKey uint64
	earlier  map[string]bool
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
	// Epoch is, by record, the oldest secrets key a copy of it was seen
	// sealed with here: a computer removed that held that key could read it
	// (secretchange.go).
	Epoch map[string]uint64 `json:"epoch,omitempty"`
}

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
	// Item is the item of the file, where the file has no mark on it yet: one
	// synced for the first time (settling.unmarked).
	Item string `json:"item,omitempty"`
}

// mostJump is the most a jump of the clock counts of the 30 days that a removed
// item is kept: one that was off a long time, or set right after being behind,
// keeps it longer, and never drops it early.
const mostJump = 7 * 24 * time.Hour

// secretsNotes reads this kakel's notes: empty when there are none. Notes that
// don't read, as the file was cut short or edited by hand, are read as far as
// they do, each part on its own, and what doesn't is logged.
func (m *Member) secretsNotes() (secretsNotes, error) {
	raw, err := m.Store.SecretsNotes()
	if err != nil {
		return secretsNotes{}, err
	}
	var n secretsNotes
	if len(raw) == 0 || json.Unmarshal(raw, &n) == nil {
		return n, nil
	}
	n = secretsNotes{}
	var parts map[string]json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		log.Printf("network: the notes of the synced passwords, notes and SSH keys don't read, and are started anew")
		return n, nil
	}
	for part, into := range map[string]any{"tick": &n.Tick, "gone": &n.Gone, "wrote": &n.Wrote, "epoch": &n.Epoch} {
		if v, ok := parts[part]; ok && json.Unmarshal(v, into) != nil {
			log.Printf("network: the notes of the synced passwords, notes and SSH keys don't read (%s): what does is kept", part)
		}
	}
	return n, nil
}

// putSecretsNotes keeps n in the store.
func (m *Member) putSecretsNotes(n secretsNotes) error {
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
		wrote: map[string]wroteNote{}, first: map[string]string{}}
	if err := st.load(); err != nil {
		return rep, err
	}
	// The list of what removed computers could read, and the pages of the
	// histories, are settled apart from the items (#517, #577).
	list := st.takeList()
	hist, _ := st.takePages()
	// apart are the earlier values each record keeps of what was split off
	// it in this settling: both changes made apart are in its History.
	apart := map[string][]network.SecretEarlier{}
	// Row 26: what this computer keeps out of the file, by record.
	var change secrets.SyncChange
	st.hidden = hiddenOf(view, r.Network)
	st.unmarked(&view)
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
	// Row 36: a record whose pages wait for a key waits with them.
	pagesWait := st.pagesWait(hist, ids)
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
		if pagesWait[id] || slices.ContainsFunc(sr.copies(), func(c *secretCopy) bool { return c.is == copyWaits }) {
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
		var keeps []network.SecretEarlier
		for _, sp := range splits {
			if e, ok := network.SplitEarlier(id, sp); ok {
				keeps = append(keeps, e)
			}
		}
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
		apart[id] = append(apart[id], keeps...)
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
		if id, ok := st.equalTo(it, claimed); ok {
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

	// So is which record an item synced for the first time becomes: an edit
	// that comes between is of that record, and it isn't put in the file as
	// another item, with the value from before the edit.
	for id, mk := range newMarks {
		end := st.final[id]
		st.wrote[id] = wroteNote{Local: end.V, Line: slices.Clone(end.Line[:min(len(end.Line), markFrom)]),
			Sum: sumOf(items[mk.Item]), Saves: view.Saves, Item: mk.Item}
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
	// The histories: each record's, joined with the file's item that is it,
	// and with what a removed item kept here, as it comes back.
	removed := map[string]secrets.RemovedHistory{}
	for _, rh := range view.State.Removed {
		removed[rh.Record] = rh
	}
	byRecord := map[string]secrets.Export{}
	for id, end := range st.final {
		mk, marked := marks[id]
		if nm, ok := newMarks[id]; ok {
			mk, marked = nm, true
		}
		it, has := items[mk.Item]
		if !marked || !has || WhyNotSynced(it) != "" || mk.Gone() {
			it, has = secrets.Export{}, false
		}
		if rh, ok := removed[id]; ok && !end.Gone {
			it.History = slices.Concat(it.History, rh.History)
			it.Forgot = slices.Concat(it.Forgot, rh.Forgot)
			has = true
		}
		if has {
			byRecord[id] = it
		}
	}
	orphan := func(id string) bool {
		_, marked := marks[id]
		_, waits := waiting[id]
		return st.recs[id] == nil && !marked && !waits
	}
	plan := st.planHistory(hist, byRecord, apart, keptForgot(view, r.Network), removed, orphan)
	// The store first, then the file: a stop between leaves the file a step
	// behind, which the next settling puts right. The pages go before the
	// records, so a record never goes out ahead of the values it replaced. An
	// item of its own goes in before the record it was split from, as that
	// one's line names the version the item of its own keeps: a stop between
	// them loses nothing.
	if err := st.writePages(hist, plan); err != nil {
		return rep, err
	}
	for _, id := range order(slices.Sorted(maps.Keys(st.final)), splitFrom) {
		if err := st.write(id, settled[id]); err != nil {
			return rep, err
		}
	}
	st.waiting = waiting
	st.noteEpochs(waiting, splitFrom)
	if err := st.settleList(list); err != nil {
		return rep, err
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
	// joined are the items of records joined on another computer (row 49),
	// by record, with their marks.
	var joined []secrets.Export
	var joinedMark []secrets.SyncMark
	change.State = secrets.SyncState{Network: r.Network, Device: m.Info.Device, Removed: plan.removed}
	for _, id := range slices.Sorted(maps.Keys(st.final)) {
		end := st.final[id]
		mk, marked := marks[id]
		if nm, ok := newMarks[id]; ok {
			mk, marked = nm, true
		}
		it, has := items[mk.Item]
		if why := WhyNotSynced(it); marked && has && why != "" {
			// No longer of a kind that syncs, or one the record can't hold:
			// it is this computer's own, and the mark stays only so that the
			// record isn't added as another item.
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
			if marked && has && end.Joined {
				// Joined on another computer: where it goes is told once
				// the file's other items are known, below.
				joined = append(joined, it)
				joinedMark = append(joinedMark, mk)
				continue
			}
			if marked && has {
				change.Remove = append(change.Remove, it.ID)
				if mk.Removed == 0 {
					rep.Removed++
				}
			}
			continue
		}
		put := exportOf(end.Item)
		src, hasSrc := byRecord[id]
		put.History, _ = historyFor(plan, id, src, hasSrc)
		put.Forgot = slices.Clone(src.Forgot)
		switch {
		case marked && has:
			put.ID, put.Made = it.ID, it.Made
			if sumOf(it) != sumOf(put) {
				change.Put = append(change.Put, put)
				if mk.Sum == sumOf(it) {
					// Not an edit of its own: another's.
					rep.Changed++
				}
			} else if !sameHistory(it.History, put.History) || !slices.Equal(it.Forgot, put.Forgot) {
				// Only the history changed: its pages came, or it was
				// forgotten on another computer.
				change.Put = append(change.Put, put)
			}
			if plan.here[id] {
				rep.HistoryHere = append(rep.HistoryHere, it.ID)
			}
		case marked:
			put.ID = mk.Item
			change.Put = append(change.Put, put)
			rep.PutBack++
		case st.hides(id, end):
			// Kept here, or removed here while it was: the others' copy is
			// theirs, and isn't put in the file.
			continue
		case view.HereUnread:
			// The file of the items kept here doesn't read, so this may be
			// one kept here: it waits until that file reads.
			rep.WaitHere++
			continue
		default:
			put.ID = newItemID()
			change.Put = append(change.Put, put)
			rep.Added++
		}
		change.State.Marks = append(change.State.Marks, secrets.SyncMark{Item: put.ID, Record: id, Version: end.V,
			From: slices.Clone(end.Line[:min(len(end.Line), markFrom)]), Sum: sumOf(put)})
	}
	placeJoined(&change, &rep, joinedFrom{items: items, joined: joined, marks: joinedMark, view: view, final: st.final,
		waiting: waiting, forgotten: plan.forgotten})
	for id := range waiting {
		if mk, ok := marks[id]; ok {
			change.State.Marks = append(change.State.Marks, mk)
		}
	}
	slices.SortFunc(change.State.Marks, func(a, b secrets.SyncMark) int { return strings.Compare(a.Record, b.Record) })
	if err := f.ApplySync(view.Saves, change); err != nil {
		return rep, err
	}
	st.listItems(waiting)
	rep.Records = recordsOf(change, view, r.Network)
	// The file says all that was made from it now.
	st.notes.Wrote = nil
	if err := m.putSecretsNotes(st.notes); err != nil {
		return rep, err
	}
	if rep.WaitHere > 0 {
		log.Printf("network: %d synced secrets wait until the secrets kept on this computer only can be read", rep.WaitHere)
	}
	m.sayOut(out, behind, &rep)
	return rep, nil
}

// unmarked puts in view the marks that a settling before this one had for items
// synced for the first time and couldn't write in the file, as the user saved
// it meanwhile or a stop came between (wroteNote.Item). Without them each such
// item would become a second record, and its first one another item, with the
// value from before the save. A record the store never got leaves nothing
// behind, and the item is made one anew.
func (st *settling) unmarked(view *secrets.SyncView) {
	items, records := map[string]bool{}, map[string]bool{}
	for _, mk := range view.State.Marks {
		items[mk.Item], records[mk.Record] = true, true
	}
	for _, id := range slices.Sorted(maps.Keys(st.notes.Wrote)) {
		w := st.notes.Wrote[id]
		if w.Item == "" || st.recs[id] == nil || st.saves < w.Saves || items[w.Item] || records[id] ||
			!slices.ContainsFunc(view.Items, func(it secrets.Export) bool { return it.ID == w.Item }) {
			continue
		}
		view.State.Marks = append(view.State.Marks, secrets.SyncMark{Item: w.Item, Record: id, Version: w.Local,
			From: slices.Clone(w.Line), Sum: w.Sum})
		items[w.Item], records[id] = true, true
		st.first[id] = w.Item
	}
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
				if mk.Item == it.ID && !mk.Gone() && network.ValidID(mk.Record) {
					cands, inNet = append(cands, mk), append(inNet, in)
				}
			}
		}
		if len(cands) == 0 {
			continue
		}
		if at, ok := mine[it.ID]; ok {
			own := view.State.Marks[at]
			if own.Gone() || own.Sum == sum {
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
			if claimed[mk.Record] || st.hides(mk.Record, st.final[mk.Record]) {
				continue
			}
			if best < 0 || rank(mk) < rank(cands[best]) {
				best = i
			}
		}
		if best < 0 {
			// The record is here as another item, or kept out of the file
			// here (kept on this computer only): it isn't made a record of
			// its own either way.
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
		if !ok || own.Gone() || WhyNotSynced(it) != "" {
			return false
		}
		for _, o := range others {
			if _, in := st.r.Device(o.Device); !in || o.Device > me {
				continue
			}
			for _, mk := range o.Marks {
				if mk.Item == own.Item && !mk.Gone() && mk.Record != own.Record {
					log.Printf("network: the item %s of the vault file is another synced record on another computer that shares the file: its mark here goes", own.Item)
					return true
				}
			}
		}
		return false
	})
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
		if _, ok := items[mk.Item]; !ok && !mk.Gone() {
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
				if to == "" && mk.Record == own.Record && !mk.Gone() && free(mk.Item) {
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
		with.Item = to
		view.State.Marks[i] = with
		delete(mine, own.Item)
		mine[to], used[to] = i, true
	}
}

// hiddenOf are the records this computer keeps out of the vault file of the
// network (settling.hidden): those that the items kept on this computer only
// were, and those of kept items removed here.
func hiddenOf(view secrets.SyncView, network string) map[string]string {
	out := map[string]string{}
	for _, g := range view.Gone {
		if g.Network == network && g.Record != "" {
			out[g.Record] = g.Version
		}
	}
	for _, k := range view.Kept {
		if k.Network == network && k.Record != "" {
			out[k.Record] = k.Version
		}
	}
	return out
}

// hides reports whether the record id, at end, is one this computer keeps out
// of the vault file (settling.hidden): the others' copy isn't put in the file.
// Where it was changed on this computer since (settling.typedHere), it is: a
// value typed here is never hidden.
func (st *settling) hides(id string, end network.SecretVersion) bool {
	since, ok := st.hidden[id]
	return ok && !st.typedHere(end, since)
}

// typedHere reports whether end, a record's version, was made on this computer
// and is not the version since, that a kept item was at: a value typed here in
// a synced item, or settled here, after that item was kept (a backup of the
// vault file brought the record back in). It is put in the file, never hidden:
// this computer may be the only one that would show it, as the others keep or
// removed their own.
func (st *settling) typedHere(end network.SecretVersion, since string) bool {
	return since != "" && end.V != since && !end.Gone && end.Item != nil && end.By == st.m.Info.Device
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
	st.dt = dt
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
	if w, ok := st.notes.Wrote[mk.Record]; ok && w.Mark == mk.Version && st.saves >= w.Saves && !mk.Gone() {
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
			Sum: sum, Saves: st.saves, Item: st.first[mk.Record]}
		return &v
	}
	if mk.Joined && network.ValidID(mk.Into) && mk.Into < mk.Record {
		// Joined with another the same (secrets.Vault.JoinSameKeys): the
		// version says so, and into which record, made from the one it was
		// on, so that two that join it at once make one.
		if base != nil && base.Gone {
			return nil
		}
		if base == nil {
			line := slices.DeleteFunc(slices.Clone(from), func(id string) bool { return !network.ValidID(id) || id == on })
			if !network.ValidID(on) {
				v := onBase()
				v.Gone, v.Joined, v.Into = true, true, mk.Into
				return &v
			}
			base = &network.SecretVersion{V: on, Line: line, By: me, At: 1}
		}
		v := network.SecretJoined(*base, mk.Into, me, name, st.now)
		return &v
	}
	if mk.Joined {
		// A join that doesn't say into which record, of a vault file
		// written before they did: sent as a removal, which Restore
		// undoes, rather than as a join that no one could follow.
		log.Printf("network: a synced secret joined with another doesn't say which: it is sent as removed")
		mk.Removed = max(st.now, 1)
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
		if st.first[mk.Record] == it.ID && baseItem != nil && baseItem.Name == network.SecretNamedAfter(it.Name, name) {
			// The record was named after this computer (row 24), which the
			// file doesn't say yet: it isn't a name the user typed.
			v.Item.Name = baseItem.Name
		}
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
// sign in, and not claimed by another item. A record this kakel keeps out of
// the file (settling.hidden) is not one.
func (st *settling) equalTo(it secrets.Export, claimed map[string]bool) (string, bool) {
	want := secretOf(it, nil)
	want.Logins, want.Made, want.Changed = nil, 0, 0
	for _, id := range slices.Sorted(maps.Keys(st.final)) {
		v := st.final[id]
		if claimed[id] || v.Gone || v.Item == nil {
			continue
		}
		if _, hidden := st.hidden[id]; hidden {
			continue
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
		log.Printf("network: read which synced passwords, notes and SSH keys the hub holds can't be read yet: %v: new items wait", err)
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
	sr := st.recs[id]
	if sr == nil {
		sr = &secretRec{}
	}
	return st.writeAs(id, st.final[id], sr, settled, network.SameSecretVersion)
}

// writeAs puts end, the version the record id ends at, in the store, as write
// does: same tells a copy that is end already.
func (st *settling) writeAs(id string, end network.SecretVersion, sr *secretRec, settled []*secretCopy, same func(a, b network.SecretVersion) bool) error {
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
		return c.sl.Revision == top && !(c.is == copyOpen && same(c.ver, end))
	})
	if !at {
		for _, c := range slices.Concat(sr.came, []*secretCopy{sr.held}) {
			if c == nil || c.is != copyOpen || c.sl.Revision != top || c.epoch != st.newest.Epoch || !same(c.ver, end) {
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

// syncsKind reports whether it is of a kind that syncs: a password, a note or
// an SSH key.
func syncsKind(it secrets.Export) bool { return vaultKind(string(it.Kind)) }

// vaultKind reports whether a synced item of kind goes in the vault file.
func vaultKind(kind string) bool {
	return kind == string(secrets.Password) || kind == string(secrets.Note) || kind == string(secrets.SSHKey)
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
	case it.Here:
		return NotSyncedHere
	case len(it.Value)+len(it.Notes) > network.MostSecretValue || len(it.Key) > network.MostSecretKey:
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
		Notes: it.Notes, Logins: slices.Clone(it.Logins), Key: bytes.Clone(it.Key), Made: millis(it.Made), Changed: millis(it.Changed)}
	if len(out.Key) == 0 {
		out.Key = nil
	}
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
		Logins: slices.Clone(it.Logins), URL: it.URL, Notes: it.Notes}, Value: it.Value, Key: bytes.Clone(it.Key)}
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
		Key                                 []byte `json:",omitempty"`
	}{string(it.Kind), it.Name, it.User, it.Value, it.URL, it.Notes, nonEmpty(it.Logins), it.Key})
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
// deleted.
//
// An item kept on this computer only goes from this computer's own file
// alone, and nothing is sent: what the others have is theirs. The record it
// was stays out of the vault file here, and the others' copy of it is in
// Recently deleted here for 30 days (RestoreSecret).
func (m *Member) RemoveSecret(u Unlocked, f SecretsFile, item string) (SecretsReport, error) {
	m.secretsMu.Lock()
	defer m.secretsMu.Unlock()
	switch err := m.removeKept(f, item); {
	case err == nil:
		return SecretsReport{}, nil
	case !errors.Is(err, errNotSynced):
		log.Printf("network: removing the item %s kept on this computer only: %v", item, err)
		return SecretsReport{}, err
	}
	// An edit not sent yet goes first, so the removal is of what was there.
	if _, err := m.settleSecretsLocked(u, f); err != nil {
		return SecretsReport{}, err
	}
	err := m.markSecret(f, item, func(mk *secrets.SyncMark, c *secrets.SyncChange, it secrets.Export) {
		mk.Removed = max(Now().UnixMilli(), 1)
		c.Remove = append(c.Remove, item)
		// Its own earlier values, those that stayed here past the limits,
		// and the IDs it forgot, wait for Restore: the settling keeps of
		// them what the pages don't hold (planHistory).
		if len(it.History) > 0 || len(it.Forgot) > 0 {
			c.State.Removed = slices.DeleteFunc(c.State.Removed, func(rh secrets.RemovedHistory) bool { return rh.Record == mk.Record })
			c.State.Removed = append(c.State.Removed, secrets.RemovedHistory{Record: mk.Record,
				History: slices.DeleteFunc(slices.Clone(it.History), func(e secrets.Earlier) bool { return e.Elsewhere }), Forgot: slices.Clone(it.Forgot)})
		}
	})
	if err != nil {
		log.Printf("network: removing the item %s of the vault file: %v", item, err)
		return SecretsReport{}, err
	}
	return m.settleSecretsLocked(u, f)
}

// removeKept removes the item kept on this computer only with the ID item
// from this computer's own file, and fails with errNotSynced where no item
// kept here has that ID.
func (m *Member) removeKept(f SecretsFile, item string) error {
	return m.changeKept(f, item, func(view secrets.SyncView, _ secrets.Kept) (secrets.SyncChange, error) {
		return secrets.SyncChange{State: view.State, RemoveHere: []string{item}}, nil
	})
}

// changeKept writes what change makes of the item kept here with the ID
// item, and its view, in the vault: again where the vault was saved
// meanwhile. It fails with errNotSynced where no item kept here has that ID.
func (m *Member) changeKept(f SecretsFile, item string, change func(view secrets.SyncView, k secrets.Kept) (secrets.SyncChange, error)) error {
	r, err := m.Roster()
	if err != nil {
		return err
	}
	for try := 0; ; try++ {
		view, err := f.SyncedView(r.Network, m.Info.Device)
		if err != nil {
			return err
		}
		at := slices.IndexFunc(view.Kept, func(k secrets.Kept) bool { return k.Item == item })
		if at < 0 {
			return errNotSynced
		}
		c, err := change(view, view.Kept[at])
		if err != nil {
			return err
		}
		err = f.ApplySync(view.Saves, c)
		if errors.Is(err, secrets.ErrVaultChanged) && try < 4 {
			continue
		}
		return err
	}
}

// LetSecretSync syncs the item kept on this computer only with the ID item
// again: it goes from this computer's own file back into the vault file, as it
// is. Where it was a synced record of this network that the vault file doesn't
// have as an item, it is that record again, and its value goes to the others
// as an edit of the version it was kept at; else it is a new item. An error
// that is ErrSyncAfter says that it moved all the same.
//
// Its earlier values, of while it was kept here, are forgotten here as it
// moves: LetSecretSyncWith sends them, where the user said so.
func (m *Member) LetSecretSync(u Unlocked, f SecretsFile, item string) (SecretsReport, error) {
	return m.LetSecretSyncWith(u, f, item, false)
}

// LetSecretSyncWith is LetSecretSync, with history saying whether the item's
// earlier values go with it (#517). Without, they are forgotten here, with no
// tombstones: those of the record it was, from before it was kept, come back
// from its pages. What was forgotten while it was kept is never sent.
func (m *Member) LetSecretSyncWith(u Unlocked, f SecretsFile, item string, history bool) (SecretsReport, error) {
	m.secretsMu.Lock()
	defer m.secretsMu.Unlock()
	r, err := m.Roster()
	if err != nil {
		log.Printf("network: letting an item kept here sync again: %v", err)
		return SecretsReport{}, err
	}
	err = m.changeKept(f, item, func(view secrets.SyncView, k secrets.Kept) (secrets.SyncChange, error) {
		state := view.State.Clone()
		inFile := map[string]bool{}
		for _, it := range view.Items {
			inFile[it.ID] = true
		}
		// The record is another item's already, here or on another computer
		// that shares the file: this one is an item of its own.
		taken := func(st secrets.SyncState) bool {
			return slices.ContainsFunc(st.Marks, func(mk secrets.SyncMark) bool {
				return mk.Record == k.Record && (mk.Gone() || inFile[mk.Item])
			})
		}
		if k.Network == r.Network && network.ValidID(k.Record) && !taken(state) && !slices.ContainsFunc(view.Others, taken) {
			state.Marks = slices.DeleteFunc(state.Marks, func(mk secrets.SyncMark) bool { return mk.Record == k.Record })
			// No sum: what it holds is an edit of the version it was kept
			// at (settling.local).
			state.Marks = append(state.Marks, secrets.SyncMark{Item: item, Record: k.Record, Version: k.Version, From: slices.Clone(k.From)})
		}
		c := secrets.SyncChange{State: state, LetGo: []string{item}}
		if !history {
			c.Bare = []string{item}
		}
		return c, nil
	})
	if err != nil && !errors.Is(err, secrets.ErrMoveStands) {
		log.Printf("network: letting an item kept here sync again: %v", err)
		return SecretsReport{}, err
	}
	return m.settleAfterMove(u, f, "letting an item kept here sync again")
}

// settleAfterMove settles the synced secrets after an item moved between the
// vault file and this computer's own: a failure says that the move stands
// (ErrSyncAfter), and is logged.
func (m *Member) settleAfterMove(u Unlocked, f SecretsFile, what string) (SecretsReport, error) {
	rep, err := m.settleSecretsLocked(u, f)
	if err != nil {
		log.Printf("network: %s: it is done, and the sync after it failed: %v", what, err)
		return rep, fmt.Errorf("%w: %w", ErrSyncAfter, err)
	}
	return rep, nil
}

// KeepSecretHere keeps the item with the vault ID item on this computer only:
// it goes from the vault file into this computer's own file, under a new ID,
// which it returns. With othersKeep the others keep their copies, as their
// own, and this computer's mark on it goes; else its removal is sent, as by
// Remove. Either way the record it was isn't put in the vault file here again
// while it is kept. An error that is ErrSyncAfter says that it moved all the
// same, and the ID is its own then; any other, that it didn't.
func (m *Member) KeepSecretHere(u Unlocked, f SecretsFile, item string, othersKeep bool) (string, SecretsReport, error) {
	m.secretsMu.Lock()
	defer m.secretsMu.Unlock()
	// An edit not sent yet goes first: it was typed in a synced item.
	if _, err := m.settleSecretsLocked(u, f); err != nil {
		return "", SecretsReport{}, err
	}
	r, err := m.Roster()
	if err != nil {
		return "", SecretsReport{}, err
	}
	to := newItemID()
	for try := 0; ; try++ {
		view, err := f.SyncedView(r.Network, m.Info.Device)
		if err != nil {
			return "", SecretsReport{}, err
		}
		if !view.Here {
			err := errors.New("these secrets keep nothing on this computer only")
			log.Printf("network: keeping an item on this computer only: %v", err)
			return "", SecretsReport{}, err
		}
		if at := slices.IndexFunc(view.Items, func(it secrets.Export) bool { return it.ID == item }); at < 0 || !syncsKind(view.Items[at]) {
			err := errors.New("only a password or a note in the secrets is kept on this computer only")
			log.Printf("network: keeping the item %s on this computer only: %v", item, err)
			return "", SecretsReport{}, err
		}
		state := view.State.Clone()
		was := secrets.Kept{Network: r.Network}
		if at := slices.IndexFunc(state.Marks, func(mk secrets.SyncMark) bool { return mk.Item == item && !mk.Gone() }); at >= 0 {
			mk := state.Marks[at]
			was.Record, was.Version, was.From = mk.Record, mk.Version, slices.Clone(mk.From)
			if othersKeep {
				state.Marks = slices.Delete(state.Marks, at, at+1)
			} else {
				// Its removal is sent (settling.local), and the mark
				// goes once it is.
				state.Marks[at].Removed = max(Now().UnixMilli(), 1)
			}
		}
		err = f.ApplySync(view.Saves, secrets.SyncChange{State: state, KeepHere: []secrets.Keep{{Item: item, To: to, Was: was}}})
		if errors.Is(err, secrets.ErrVaultChanged) && try < 4 {
			continue
		}
		if err != nil && !errors.Is(err, secrets.ErrMoveStands) {
			log.Printf("network: keeping the item %s on this computer only: %v", item, err)
			return "", SecretsReport{}, err
		}
		break
	}
	rep, err := m.settleAfterMove(u, f, "keeping an item on this computer only")
	return to, rep, err
}

// markSecret changes the mark of the item with the vault ID item, in the file,
// and fails with errNotSynced where it has none.
func (m *Member) markSecret(f SecretsFile, item string, edit func(mk *secrets.SyncMark, c *secrets.SyncChange, it secrets.Export)) error {
	r, err := m.Roster()
	if err != nil {
		return err
	}
	for try := 0; ; try++ {
		view, err := f.SyncedView(r.Network, m.Info.Device)
		if err != nil {
			return err
		}
		c := secrets.SyncChange{State: view.State}
		at := slices.IndexFunc(c.State.Marks, func(mk secrets.SyncMark) bool { return mk.Item == item })
		if at < 0 {
			// An item of the file only another computer sharing it marks:
			// the others' copy of a record kept here, put back. It is this
			// computer's to change as well, as the record it is.
			mk, ok := othersMark(view, item)
			if !ok {
				return errNotSynced
			}
			c.State.Marks = append(slices.Clone(c.State.Marks), mk)
			at = len(c.State.Marks) - 1
		}
		var it secrets.Export
		if i := slices.IndexFunc(view.Items, func(x secrets.Export) bool { return x.ID == item }); i >= 0 {
			it = view.Items[i]
		}
		edit(&c.State.Marks[at], &c, it)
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

// othersMark is the mark another device sharing the file has on its item
// item, of a record not removed, for a mark of this device's own.
func othersMark(view secrets.SyncView, item string) (secrets.SyncMark, bool) {
	for _, o := range view.Others {
		for _, mk := range o.Marks {
			if mk.Item == item && !mk.Gone() && network.ValidID(mk.Record) {
				return mk, true
			}
		}
	}
	return secrets.SyncMark{}, false
}

// unhide lets the record of the network, the others' copy of an item kept here
// that Remove took from this computer alone, in the vault file here again. It
// fails where that record isn't in Recently deleted here.
func (m *Member) unhide(f SecretsFile, net, record string) error {
	for try := 0; ; try++ {
		view, err := f.SyncedView(net, m.Info.Device)
		if err != nil {
			return err
		}
		if _, ok := keptGone(view, net, record); !ok {
			return errors.New("that item isn't in Recently deleted")
		}
		err = f.ApplySync(view.Saves, secrets.SyncChange{State: view.State, Unhide: []string{record}})
		if errors.Is(err, secrets.ErrVaultChanged) && try < 4 {
			continue
		}
		return err
	}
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
// latest first. f is the vault: the others' copy of an item kept on this
// computer only that was removed here is in the list here.
func (m *Member) RecentlyDeleted(u Unlocked, f SecretsFile) ([]DeletedSecret, error) {
	// Not between the writes of a settling: Remove takes the item from the
	// vault file before the record that says so is written.
	m.secretsMu.Lock()
	defer m.secretsMu.Unlock()
	out, err := m.recentlyDeleted(u, f)
	if err != nil && !errors.Is(err, ErrSecretsOff) && !errors.Is(err, ErrNotReader) {
		log.Printf("network: listing the synced passwords, notes and SSH keys removed: %v", err)
	}
	return out, err
}

func (m *Member) recentlyDeleted(u Unlocked, f SecretsFile) ([]DeletedSecret, error) {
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
	view, err := f.SyncedView(r.Network, m.Info.Device)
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
			if at, ok := keptGone(view, r.Network, sl.ID); ok {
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

// keptGone reports whether the record id of the network was an item kept here
// that Remove took from this computer alone in the last 30 days, while the
// others keep their copy, and when: that copy is in Recently deleted here.
func keptGone(view secrets.SyncView, net string, id string) (int64, bool) {
	for _, g := range view.Gone {
		if g.Network == net && g.Record == id && Now().UnixMilli()-g.At < network.SecretsKeptGone.Milliseconds() {
			return g.At, true
		}
	}
	return 0, false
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
		// The others' copy of an item kept here that Remove took from this
		// computer alone: it comes in the vault file, synced.
		err := m.unhide(f, r.Network, record)
		if err != nil {
			log.Printf("network: putting a synced item back: %v", err)
			return SecretsReport{}, err
		}
		return m.settleSecretsLocked(u, f)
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

// joinedFrom is what placeJoined goes by.
type joinedFrom struct {
	// items are the vault file's items as the settling read them, and joined
	// those of records joined on another computer, with their marks.
	items  map[string]secrets.Export
	joined []secrets.Export
	marks  []secrets.SyncMark
	view   secrets.SyncView
	// final are the records as they end, waiting those that wait, and
	// forgotten the IDs of earlier values forgotten anywhere
	// (historyPlan.forgotten).
	final     map[string]network.SecretVersion
	waiting   map[string]bool
	forgotten map[string]bool
}

// mostJoins is the longest chain of joins followed: each goes to a lower
// record, so a chain ends, and this only bounds one made up.
const mostJoins = 64

// joinedWhere is where a record joined into another ended.
type joinedWhere int

const (
	// joinedWaits: the record it went into isn't here yet, or can't be
	// told; the copy keeps its mark, and waits.
	joinedWaits joinedWhere = iota
	// joinedLive: the key that stays is the record named.
	joinedLive
	// joinedRemoved: the key that stays was removed, and is in Recently
	// deleted; joinedGone: removed for good, a marker.
	joinedRemoved
	joinedGone
)

// joinedInto follows the joins from the record id, whose version end is a
// join, to the record its item lives on in: each names the one it went into
// (SecretVersion.Into), and that one may have been joined again itself.
func joinedInto(id string, end network.SecretVersion, final map[string]network.SecretVersion, waiting map[string]bool) (string, joinedWhere) {
	cur, next := id, end.Into
	for range mostJoins {
		if !network.ValidID(next) || next >= cur {
			// Not lower: no kakel joins so. It waits, and is said.
			log.Printf("network: a synced secret was joined into a record that can't be: it waits")
			return "", joinedWaits
		}
		into, held := final[next]
		if _, w := waiting[next]; w || !held {
			return next, joinedWaits
		}
		switch {
		case into.Joined:
			cur, next = next, into.Into
			continue
		case into.Gone && into.Item != nil:
			return next, joinedRemoved
		case into.Gone || into.Item == nil:
			return next, joinedGone
		}
		return next, joinedLive
	}
	return "", joinedWaits
}

// placeJoined tells where each item of a record joined on another computer
// goes (row 49). Its record is a marker, and its pages keep only their
// tombstones: what it was lives on in the record it was joined into, which
// its version names, followed where that was joined again. Its earlier
// values go with it there, also those this computer hadn't sent yet, but for
// those forgotten anywhere; whatever its passphrase is by now, as the record
// says where it went, and no passphrase is compared:
//
//   - to that record's item in the vault file as this settling leaves it;
//   - to the item kept on this computer only that was that record, where they
//     stay, never sent, also where the others' copy was removed;
//   - to its Recently deleted entry, where it was removed, also here while it
//     was kept here (SyncState.Removed), so Restore brings them back;
//   - nowhere, where it is gone for good: the copy goes with it.
//
// Where that record isn't here yet, or the file of the items kept here
// doesn't read, the copy keeps its mark and waits: it is never left an item
// with no mark, which the next settling would send as a record of its own.
func placeJoined(change *secrets.SyncChange, rep *SecretsReport, in joinedFrom) {
	if len(in.joined) == 0 {
		return
	}
	// The items marked, as this settling leaves the file.
	byRecord := map[string]string{}
	for _, mk := range change.State.Marks {
		if !mk.Gone() {
			byRecord[mk.Record] = mk.Item
		}
	}
	puts := map[string]secrets.Export{}
	for _, put := range change.Put {
		puts[put.ID] = put
	}
	here := map[string]string{}
	if in.view.Here && !in.view.HereUnread {
		for _, k := range in.view.Kept {
			if k.Record != "" {
				here[k.Record] = k.Item
			}
		}
	}
	goneHere := map[string]bool{}
	for _, g := range in.view.Gone {
		goneHere[g.Record] = true
	}
	unforgotten := func(h []secrets.Earlier) []secrets.Earlier {
		return slices.DeleteFunc(slices.Clone(h), func(e secrets.Earlier) bool { return in.forgotten[e.ID] })
	}
	goes := func(it secrets.Export, into string) {
		change.Remove = append(change.Remove, it.ID)
		if into != "" {
			if change.Joined == nil {
				change.Joined = map[string]string{}
			}
			change.Joined[it.ID] = into
		}
	}
	carry := map[string][]secrets.Export{}
	for i, it := range in.joined {
		mk := in.marks[i]
		carries := len(it.History) > 0 || len(it.Forgot) > 0
		to, where := joinedInto(mk.Record, in.final[mk.Record], in.final, in.waiting)
		switch {
		case where == joinedLive && byRecord[to] != "":
			if carries {
				carry[byRecord[to]] = append(carry[byRecord[to]], it)
			}
			goes(it, byRecord[to])
		case where != joinedWaits && here[to] != "":
			// Kept here, it lives on here also where the others' copy of it
			// was removed since.
			if carries {
				change.JoinHere = append(change.JoinHere, secrets.JoinHere{Into: here[to], History: unforgotten(it.History), Forgot: slices.Clone(it.Forgot)})
			}
			goes(it, here[to])
		case where == joinedRemoved, where == joinedLive && goneHere[to] && !in.view.HereUnread:
			// The key that stays was removed, here while it was kept here
			// or by the sync: in Recently deleted, whose Restore brings
			// the copy's earlier values back with it.
			if carries {
				at := slices.IndexFunc(change.State.Removed, func(r secrets.RemovedHistory) bool { return r.Record == to })
				if at < 0 {
					change.State.Removed = append(change.State.Removed, secrets.RemovedHistory{Record: to})
					at = len(change.State.Removed) - 1
				}
				rh := &change.State.Removed[at]
				rh.History, rh.Forgot = secrets.JoinEarlier(rh.History, rh.Forgot, unforgotten(it.History), it.Forgot)
			}
			goes(it, "")
			if where == joinedRemoved {
				rep.Removed++
			}
		case where == joinedGone:
			goes(it, "")
			rep.Removed++
		default:
			// Not here yet, or not to be told now: it keeps its mark.
			change.State.Marks = append(change.State.Marks, mk)
		}
	}
	for _, twin := range slices.Sorted(maps.Keys(carry)) {
		put, at := puts[twin], slices.IndexFunc(change.Put, func(e secrets.Export) bool { return e.ID == twin })
		if at < 0 {
			put = in.items[twin]
		}
		put.History = unforgotten(put.History)
		for _, from := range carry[twin] {
			put.History, put.Forgot = secrets.JoinEarlier(put.History, put.Forgot, unforgotten(from.History), from.Forgot)
		}
		if at >= 0 {
			change.Put[at] = put
		} else {
			change.Put = append(change.Put, put)
		}
	}
}
