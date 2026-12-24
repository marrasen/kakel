package secrets

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"time"
)

// Earlier values (#517, review/secret-history.md). Each item keeps the values
// it had, whole, until the user forgets them: the vault makes one at each
// change the user makes (Put, PutDetails, a new passphrase, an import that
// replaces, PutBack), where something changed. A settling, kakel's own renames,
// a passphrase made an SSH key, two copies of one key joined, and a move
// between the vault file and this computer's own make none.
//
// ForgetHistory takes them out, and keeps their IDs in Forgot, so that the
// sync can forget them on the other computers too, and a copy from before
// never brings them back.

// Earlier is an earlier value of an item: the item as it was, whole, with when
// it was replaced and on which computer.
type Earlier struct {
	// ID is its own, the same on every computer that has it.
	ID string `json:"id"`
	// At is when it was replaced, From the computer it was replaced on, and
	// By that computer's ID in the network, where it was synced.
	At   time.Time `json:"at"`
	From string    `json:"from,omitempty"`
	By   string    `json:"by,omitempty"`

	Kind   Kind     `json:"kind"`
	Name   string   `json:"name"`
	User   string   `json:"user,omitempty"`
	Value  string   `json:"value,omitempty"`
	URL    string   `json:"url,omitempty"`
	Notes  string   `json:"notes,omitempty"`
	Logins []string `json:"logins,omitempty"`
	// Key is an SSH key's key file, locked with Value: the two are one.
	Key []byte `json:"key,omitempty"`
	// File is the key file a passphrase opened. It is never synced.
	File string `json:"file,omitempty"`
	// Elsewhere says that the value stays on the computer From, past the
	// limits of the network's history: this is its ID alone, with when and
	// where, so that Forget History here forgets it there too. It isn't
	// shown, and has nothing to show.
	Elsewhere bool `json:"elsewhere,omitempty"`
	// Changed are the fields the change that replaced it changed, noted as
	// it was made, and synced with it: a change made apart on another
	// computer has its own. None says that it isn't known: an earlier value
	// from before they were noted, or one kept of a copy split off.
	Changed []Field `json:"changed,omitempty"`
}

// Field is a field of an item, as History says which changed.
type Field string

// The fields History tells apart. FieldValue is the password, the note's
// text, or an SSH key's key and passphrase, which are one: FieldPassphrase is
// an SSH key locked anew, the same key with another passphrase.
const (
	FieldValue      Field = "value"
	FieldPassphrase Field = "passphrase"
	FieldKind       Field = "kind"
	FieldName       Field = "name"
	FieldUser       Field = "user"
	FieldURL        Field = "url"
	FieldNotes      Field = "notes"
	FieldLogins     Field = "logins"
	FieldFile       Field = "file"
)

// sameKey reports whether two SSH key files, each with its passphrase, hold
// one key.
func sameKey(a []byte, aPass string, b []byte, bPass string) bool {
	pa, err := KeyPublic(a, aPass)
	if err != nil {
		return false
	}
	pb, err := KeyPublic(b, bPass)
	return err == nil && bytes.Equal(pa.Marshal(), pb.Marshal())
}

// changedFields are the fields that differ between a, earlier, and b, which
// replaced it.
func changedFields(a, b Earlier) []Field {
	var out []Field
	add := func(f Field, differ bool) {
		if differ {
			out = append(out, f)
		}
	}
	add(FieldKind, a.Kind != b.Kind)
	if value := a.Value != b.Value || !bytes.Equal(a.Key, b.Key); value && a.Kind == SSHKey && b.Kind == SSHKey && sameKey(a.Key, a.Value, b.Key, b.Value) {
		add(FieldPassphrase, true)
	} else {
		add(FieldValue, value)
	}
	add(FieldName, a.Name != b.Name)
	add(FieldUser, a.User != b.User)
	add(FieldURL, a.URL != b.URL)
	add(FieldNotes, a.Notes != b.Notes)
	add(FieldLogins, !slices.Equal(nonEmptyLogins(a.Logins), nonEmptyLogins(b.Logins)))
	add(FieldFile, a.File != b.File)
	return out
}

// shownEarlier counts the earlier values of h that History shows: not those
// that stay on another computer.
func shownEarlier(h []Earlier) int {
	n := 0
	for _, e := range h {
		if !e.Elsewhere {
			n++
		}
	}
	return n
}

// ErrNoSuchEarlier says that the item has no earlier value by that ID: it
// was forgotten, or the item changed, meanwhile.
var ErrNoSuchEarlier = errors.New("secrets: that earlier value isn't there any more")

// ErrPutBackKind says that an earlier value can't be put back on the item, as
// one of the two is an SSH key and the other isn't: a key is never made of a
// passphrase alone, nor a passphrase of a key.
var ErrPutBackKind = errors.New("secrets: that earlier value can't be put back on this item")

// ErrHistoryChanged says that the item has an earlier value that wasn't
// counted as Forget History asked: it came meanwhile. Nothing is forgotten.
var ErrHistoryChanged = errors.New("secrets: another earlier value came meanwhile")

// earlierOf is e, as an earlier value replaced at, on the computer from.
func earlierOf(e entry, at time.Time, from string) (Earlier, error) {
	id, err := newID()
	if err != nil {
		return Earlier{}, err
	}
	return Earlier{ID: id, At: at.UTC().Round(time.Millisecond), From: from, Kind: e.Kind, Name: e.Name, User: e.User,
		Value: e.Value, URL: e.URL, Notes: e.Notes, Logins: slices.Clone(e.Logins), Key: bytes.Clone(e.Key), File: e.File}, nil
}

// contentSum is what tells a change of e from none: every field the user
// sees or types, and not when it was made or changed.
func contentSum(e entry) [32]byte {
	raw, _ := json.Marshal(struct {
		Kind                                Kind
		Name, User, Value, URL, Notes, File string
		Logins                              []string
		Key                                 []byte
	}{e.Kind, e.Name, e.User, e.Value, e.URL, e.Notes, e.File, nonEmptyLogins(e.Logins), e.Key})
	sum := sha256.Sum256(raw)
	clear(raw)
	return sum
}

func nonEmptyLogins(l []string) []string {
	if len(l) == 0 {
		return nil
	}
	return l
}

// changed is next, the item old becomes by a change the user made, with
// old's history, and old as an earlier value where anything changed. A
// passphrase made an SSH key is no change of the user's: it is the same
// passphrase, with the file it opens. The caller holds v.mu.
func (v *Vault) changed(old, next entry) (entry, error) {
	next.History, next.Forgot = old.History, old.Forgot
	if contentSum(old) == contentSum(next) || old.Kind == Passphrase && next.Kind == SSHKey {
		return next, nil
	}
	e, err := earlierOf(old, v.now(), v.computerName())
	if err != nil {
		return entry{}, err
	}
	now, err := earlierOf(next, time.Time{}, "")
	if err != nil {
		return entry{}, err
	}
	e.Changed = changedFields(e, now)
	next.History = append(slices.Clip(slices.Clone(old.History)), e)
	return next, nil
}

// SetComputer names this computer, as its earlier values say where they were
// replaced: the name it has in the network, where it has one. Unnamed, it is
// the system's name for it. It never waits for the files.
func (v *Vault) SetComputer(name string) { v.computer.Store(&name) }

// computerName is this computer's name, as SetComputer gave it.
func (v *Vault) computerName() string {
	if name := v.computer.Load(); name != nil && *name != "" {
		return *name
	}
	host, err := os.Hostname()
	if err != nil {
		return ""
	}
	return host
}

// History is the earlier values of the item id, the newest first, with their
// values: what the History page shows, and Show and Copy take. Those that
// stay on another computer aren't in it.
func (v *Vault) History(id string) ([]Earlier, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return nil, ErrLocked
	}
	for _, e := range v.all() {
		if e.ID == id {
			return newestFirst(slices.DeleteFunc(slices.Clone(e.History), func(h Earlier) bool { return h.Elsewhere })), nil
		}
	}
	return nil, ErrNoSuchItem
}

// newestFirst is h, the newest first, cloned: of two replaced at one time,
// the one made later first.
func newestFirst(h []Earlier) []Earlier {
	out := make([]Earlier, 0, len(h))
	for _, e := range slices.Backward(h) {
		e.Logins, e.Key = slices.Clone(e.Logins), bytes.Clone(e.Key)
		out = append(out, e)
	}
	slices.SortStableFunc(out, func(a, b Earlier) int { return b.At.Compare(a.At) })
	return out
}

// ForgetHistory forgets the earlier values of the item id: they leave it, and
// their IDs are kept in its Forgot, so that the sync forgets them on the
// other computers too (netmember). They are kept where the item never synced
// too: a first settling that stopped between writing its pages and its record
// sent them without the file knowing. A file that holds no sync is version 1
// all the same, with only those IDs. It can't be undone.
func (v *Vault) ForgetHistory(id string) error { return v.ForgetHistorySeen(id, nil) }

// ForgetHistorySeen is ForgetHistory where seen are the IDs of the earlier
// values the user was asked about: where the item has one that isn't among
// them, it came meanwhile, and ErrHistoryChanged says so, with nothing
// forgotten. Those that stay on another computer go whatever seen says. nil
// seen forgets them all.
func (v *Vault) ForgetHistorySeen(id string, seen []string) error {
	return v.changeEntry(id, func(e *entry) error {
		if len(e.History) == 0 {
			return nil
		}
		if seen != nil && slices.ContainsFunc(e.History, func(h Earlier) bool { return !h.Elsewhere && !slices.Contains(seen, h.ID) }) {
			return ErrHistoryChanged
		}
		forgot := slices.Clone(e.Forgot)
		for _, h := range e.History {
			if !slices.Contains(forgot, h.ID) {
				forgot = append(forgot, h.ID)
			}
		}
		e.History, e.Forgot = nil, forgot
		return nil
	})
}

// PutBack makes the item id as its earlier value earlier was: every field of
// it, an SSH key's key and passphrase together. It is a change too, so what it
// replaces becomes an earlier value. It fails with ErrNoSuchEarlier where that
// value isn't there any more, and with ErrPutBackKind where one of the two is
// an SSH key and the other isn't.
func (v *Vault) PutBack(id, earlier string) (Item, error) {
	var out Item
	err := v.changeEntry(id, func(e *entry) error {
		at := slices.IndexFunc(e.History, func(h Earlier) bool { return h.ID == earlier && !h.Elsewhere })
		if at < 0 {
			return ErrNoSuchEarlier
		}
		h := e.History[at]
		if (h.Kind == SSHKey) != (e.Kind == SSHKey) || h.Kind == VaultKey {
			return ErrPutBackKind
		}
		next := *e
		next.Kind, next.Name, next.User, next.Value, next.URL, next.Notes = h.Kind, h.Name, h.User, h.Value, h.URL, h.Notes
		next.Logins, next.Key, next.File = slices.Clone(h.Logins), bytes.Clone(h.Key), h.File
		if next.Kind != Passphrase && next.File != "" && e.File == "" {
			// A file this computer may not have: only a passphrase names one.
			next.File = ""
		}
		next.Changed = v.now()
		changed, err := v.changed(*e, next)
		if err != nil {
			return err
		}
		*e = withPublic(changed)
		out = e.Item
		return nil
	})
	return out, err
}

// changeEntry changes the item id, in the vault file or this computer's own,
// with do, and writes the file it is in. The caller doesn't hold v.mu.
func (v *Vault) changeEntry(id string, do func(e *entry) error) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == nil {
		return ErrLocked
	}
	done, err := v.lockFiles()
	if err != nil {
		return err
	}
	defer done()
	v.refresh()
	v.touch()
	if h := v.hereAt(id); h >= 0 {
		was := cloneHere(v.here)
		e := v.here[h].entry
		e.Here = false
		if err := do(&e); err != nil {
			return err
		}
		e.Here = false
		v.here[h].entry = e
		if err := v.saveHere(); err != nil {
			v.here = was
			return err
		}
		return nil
	}
	at := slices.IndexFunc(v.items, func(e entry) bool { return e.ID == id && e.Kind != VaultKey })
	if at < 0 {
		return ErrNoSuchItem
	}
	was := slices.Clone(v.items)
	e := v.items[at]
	if err := do(&e); err != nil {
		return err
	}
	v.items[at] = e
	if err := v.save(); err != nil {
		v.items = was
		return err
	}
	return nil
}

// hasHistory reports whether any of entries has earlier values, or forgot
// some: the file is written at a version an older kakel refuses then.
func hasHistory(entries []entry) bool {
	return slices.ContainsFunc(entries, func(e entry) bool { return len(e.History) > 0 || len(e.Forgot) > 0 })
}

// joinHistory is the earlier values of a and b, each once, by time, but
// those forgot: two items kept as one keep both histories, and what either
// forgot stays forgotten. Of two with one ID, one with its value goes over
// one that stays on another computer.
func joinHistory(a, b []Earlier, forgot []string) []Earlier {
	var out []Earlier
	for _, h := range slices.Concat(a, b) {
		if slices.Contains(forgot, h.ID) {
			continue
		}
		at := slices.IndexFunc(out, func(x Earlier) bool { return x.ID == h.ID })
		switch {
		case at < 0:
			out = append(out, h)
		case out[at].Elsewhere && !h.Elsewhere:
			out[at] = h
		}
	}
	slices.SortStableFunc(out, func(x, y Earlier) int { return x.At.Compare(y.At) })
	return out
}

// joinForgot is the IDs of a and b, each once.
func joinForgot(a, b []string) []string {
	out := slices.Clone(a)
	for _, id := range b {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// cloneHistory is h, sharing nothing with it.
func cloneHistory(h []Earlier) []Earlier {
	out := slices.Clone(h)
	for i := range out {
		out[i].Logins, out[i].Key = slices.Clone(out[i].Logins), bytes.Clone(out[i].Key)
	}
	return out
}

// JoinEarlier is the earlier values of two copies of one item made one: each
// once, the oldest first, but those either forgot, and the IDs both forgot. A
// value stands in for a note that it stays on another computer (Elsewhere).
func JoinEarlier(to []Earlier, toForgot []string, from []Earlier, fromForgot []string) ([]Earlier, []string) {
	forgot := slices.Clone(toForgot)
	for _, id := range fromForgot {
		if !slices.Contains(forgot, id) {
			forgot = append(forgot, id)
		}
	}
	var out []Earlier
	for _, e := range slices.Concat(to, from) {
		if slices.Contains(forgot, e.ID) {
			continue
		}
		if at := slices.IndexFunc(out, func(o Earlier) bool { return o.ID == e.ID }); at >= 0 {
			if out[at].Elsewhere && !e.Elsewhere {
				out[at] = e
			}
			continue
		}
		out = append(out, e)
	}
	slices.SortStableFunc(out, func(a, b Earlier) int { return cmp.Or(a.At.Compare(b.At), strings.Compare(a.ID, b.ID)) })
	return out, forgot
}
