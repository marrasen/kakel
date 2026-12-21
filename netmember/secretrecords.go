package netmember

import (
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
//   - KeepSecretHere is Keep on this computer only.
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
	// Here counts the items that stay on this computer as they are too large,
	// or there are too many.
	Here int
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
	add(r.Here, "1 too large to sync, kept on this computer", "%d too large to sync, kept on this computer")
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
	// epoch is the secrets key's it is sealed with.
	epoch uint64
	is    copyIs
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
	// final is what each record ends at, and splits the records made of what
	// didn't stay, by their IDs.
	final map[string]network.SecretVersion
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
	view, err := f.SyncedView(r.Network, m.Info.Device)
	if err != nil {
		return rep, err
	}
	st := &settling{m: m, r: r, dring: dring, ring: ring, newest: ring[0], now: Now().UnixMilli(), rep: &rep,
		recs: map[string]*secretRec{}, final: map[string]network.SecretVersion{}}
	if err := st.load(); err != nil {
		return rep, err
	}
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
	waiting := map[string]bool{}
	settled := map[string][]*secretCopy{}
	extra := map[string][]network.SecretVersion{}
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
			if !waiting[id] {
				waiting[id] = true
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
		if _, done := st.final[id]; !done {
			for _, c := range sr.came {
				switch c.is {
				case copyOpen:
					came = append(came, c.ver)
				case copyJunk:
					// Row 16: by its ID alone.
					rep.Junk++
					log.Printf("network: a copy of the synced secret %s doesn't open: it is not taken, and the copy held goes over it", id)
				}
				settled[id] = append(settled[id], c)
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
		delete(extra, id)
		end, splits := network.SettleSecret(id, held, came)
		if end == nil {
			continue
		}
		if end.Gone && end.Item != nil && st.now-end.GoneAt >= network.SecretsKeptGone.Milliseconds() {
			// Row 11: only a marker stays.
			marker := network.SecretMarker(*end)
			end = &marker
		}
		st.final[id] = *end
		for _, sp := range splits {
			rep.KeptTwice++
			extra[sp.ID] = append(extra[sp.ID], sp.Version)
			queue = append(queue, sp.ID)
		}
	}

	// Items of the file that aren't synced yet.
	linked := map[string]bool{}
	for _, mk := range marks {
		linked[mk.Item] = true
	}
	newMarks := map[string]secrets.SyncMark{}
	var change secrets.SyncChange
	var fresh []secrets.Export
	for _, it := range slices.SortedFunc(maps.Values(items), func(a, b secrets.Export) int { return strings.Compare(a.ID, b.ID) }) {
		if linked[it.ID] || !syncs(it) {
			if !linked[it.ID] && syncsKind(it) && !it.KeepHere && it.File == "" {
				rep.Here++
			}
			continue
		}
		fresh = append(fresh, it)
	}
	claimed := map[string]bool{}
	for _, mk := range marks {
		claimed[mk.Record] = true
	}
	for _, it := range fresh {
		if !view.Started {
			// Row 24: the first time both have some.
			if id, ok := st.equalTo(it, claimed); ok {
				claimed[id] = true
				prev := st.final[id]
				if logins := joinLogins(prev.Item.Logins, it.Logins); !slices.Equal(logins, prev.Item.Logins) {
					next := network.SecretOn(prev, m.Info.Device, m.Info.DeviceName, st.now)
					item := *prev.Item
					item.Logins = logins
					next.Item = &item
					st.final[id] = next
				}
				newMarks[id] = secrets.SyncMark{Item: it.ID, Record: id}
				rep.Joined++
				continue
			}
			if st.named(it.Name) {
				it.Name = it.Name + " (" + m.Info.DeviceName + ")"
				rep.KeptTwice++
			}
		}
		if len(st.final)+len(waiting) >= network.MostSecrets {
			rep.Here++
			continue
		}
		id := network.NewSecretID()
		item := secretOf(it, nil)
		st.final[id] = network.SecretVersion{V: network.NewSecretID(), By: m.Info.Device, From: m.Info.DeviceName, At: st.now, Item: item}
		newMarks[id] = secrets.SyncMark{Item: it.ID, Record: id}
		claimed[id] = true
	}

	// The store first, then the file: a stop between leaves the file a step
	// behind, which the next settling puts right.
	for _, id := range slices.Sorted(maps.Keys(st.final)) {
		if err := st.write(id, settled[id]); err != nil {
			return rep, err
		}
	}
	for id, cs := range settled {
		if waiting[id] {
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
	change.State = secrets.SyncState{Network: r.Network, Device: m.Info.Device}
	for _, id := range slices.Sorted(maps.Keys(st.final)) {
		end := st.final[id]
		mk, marked := marks[id]
		if nm, ok := newMarks[id]; ok {
			mk, marked = nm, true
		}
		it, has := items[mk.Item]
		if marked && has && (it.KeepHere || !syncs(it)) {
			// Kept here, or no longer of a kind that syncs: it is this
			// computer's own, and the mark stays only so that the record isn't
			// added as another item.
			if !end.Gone {
				change.State.Marks = append(change.State.Marks, mk)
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
		default:
			put.ID = newItemID()
			mk = secrets.SyncMark{Item: put.ID, Record: id}
			change.Put = append(change.Put, put)
			rep.Added++
		}
		change.State.Marks = append(change.State.Marks, secrets.SyncMark{Item: put.ID, Record: id, Version: end.V,
			From: slices.Clone(end.Line[:min(len(end.Line), markFrom)]), Sum: sumOf(put)})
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
	return rep, nil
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
	case errors.Is(err, network.ErrUnknownWriter):
		c.is = copyLeft
		return c
	case errors.Is(err, network.ErrNoKey):
		// A data key this kakel hasn't got yet.
		c.is = copyWaits
		return c
	case err != nil || rec.Kind != network.KindSecret || rec.Deleted || rec.ID != sl.ID:
		return c
	}
	c.rec = rec
	ver, epoch, err := network.OpenSecret(st.r.Network, rec.ID, rec.Body, st.ring)
	c.epoch = epoch
	switch {
	case errors.Is(err, network.ErrSecretWaits):
		c.is = copyWaits
	case err == nil:
		c.ver, c.is = ver, copyOpen
	}
	return c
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
func (st *settling) local(mk secrets.SyncMark, items map[string]secrets.Export, sr *secretRec) *network.SecretVersion {
	me, name := st.m.Info.Device, st.m.Info.DeviceName
	base := st.known(sr, mk.Version)
	onBase := func() network.SecretVersion {
		if base != nil {
			return network.SecretOn(*base, me, name, st.now)
		}
		line := append([]string{mk.Version}, mk.From...)
		line = slices.DeleteFunc(line, func(id string) bool { return !network.ValidID(id) })
		return network.SecretVersion{V: network.NewSecretID(), Line: slices.Compact(line), By: me, From: name, At: st.now}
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
	if !ok || it.KeepHere || !syncs(it) {
		// Missing: put back. Kept here: its own.
		return nil
	}
	var baseItem *network.SecretItem
	if base != nil {
		baseItem = base.Item
	}
	if sumOf(it) != mk.Sum {
		v := onBase()
		v.Gone, v.GoneAt, v.Item = false, 0, secretOf(it, baseItem)
		return &v
	}
	if base != nil || st.seen(sr, mk.Version) {
		return nil
	}
	// Row 25: the file has a version the store lacks.
	if !network.ValidID(mk.Version) {
		return nil
	}
	line := slices.DeleteFunc(slices.Clone(mk.From), func(id string) bool { return !network.ValidID(id) || id == mk.Version })
	v := network.SecretVersion{V: mk.Version, Line: line, By: me, From: name, At: st.now, Item: secretOf(it, nil)}
	return &v
}

// seen reports whether a copy of the record is on the version v.
func (st *settling) seen(sr *secretRec, v string) bool {
	return slices.ContainsFunc(sr.copies(), func(c *secretCopy) bool { return c.is == copyOpen && c.ver.On(v) })
}

// equalTo is a record that is the same as it in every field but the places to
// sign in, and not claimed by another item, the first time.
func (st *settling) equalTo(it secrets.Export, claimed map[string]bool) (string, bool) {
	want := secretOf(it, nil)
	want.Logins, want.Made, want.Changed = nil, 0, 0
	for _, id := range slices.Sorted(maps.Keys(st.final)) {
		v := st.final[id]
		if claimed[id] || v.Gone || v.Item == nil {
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

// syncs reports whether it is synced: a password or a note that opens no key
// file, isn't kept here, and isn't too large.
func syncs(it secrets.Export) bool {
	return syncsKind(it) && it.File == "" && !it.KeepHere && len(it.Value)+len(it.Notes) <= network.MostSecretValue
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
// deleted.
func (m *Member) RemoveSecret(u Unlocked, f SecretsFile, item string) (SecretsReport, error) {
	m.secretsMu.Lock()
	defer m.secretsMu.Unlock()
	// An edit not sent yet goes first, so the removal is of what was there.
	if _, err := m.settleSecretsLocked(u, f); err != nil {
		return SecretsReport{}, err
	}
	if err := m.markSecret(f, item, func(mk *secrets.SyncMark, c *secrets.SyncChange) {
		mk.Removed = max(Now().UnixMilli(), 1)
		c.Remove = append(c.Remove, item)
	}); err != nil {
		return SecretsReport{}, err
	}
	return m.settleSecretsLocked(u, f)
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
	st := &settling{m: m, r: r, dring: dring, ring: ring}
	var out []DeletedSecret
	for _, sl := range held {
		c := st.open(sl, nil, false)
		if c.is != copyOpen || !c.ver.Gone || c.ver.Item == nil {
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
