package secrets

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"strings"
)

// Duplicates says what to do about a secret an import names that the
// vault already holds.
type Duplicates int

const (
	// KeepBoth puts the new one in beside the old. The safe answer and
	// the one this takes unless told otherwise: nothing somebody
	// already has should disappear because a file said so.
	KeepBoth Duplicates = iota

	// SkipThem leaves what is here and drops the one from the file.
	SkipThem

	// ReplaceThem puts the one from the file over what is here.
	ReplaceThem
)

// columns are the header names this understands, by what they mean.
//
// There is no standard CSV. Every manager writes its own headers, so
// this reads the ones they write: Chrome and the browsers, Bitwarden,
// LastPass, KeePassXC, 1Password. Matched without case, because they
// do not agree on that either.
var columns = map[string][]string{
	"name":     {"name", "title", "account"},
	"url":      {"url", "uri", "login_uri", "website", "web site"},
	"username": {"username", "user", "login", "login_username", "email", "user name"},
	"password": {"password", "pass", "login_password"},
	"notes":    {"notes", "note", "extra", "comment", "comments"},
	"kind":     {"kind"},
	"file":     {"file"},
	"logins":   {"logins"},
	"here":     {"here"},
	"key":      {"key"},
}

// ErrNothingToRead says a file has no column an import could use.
var ErrNothingToRead = errors.New(
	"secrets: the file has no password and no notes column, so there is nothing in it to keep")

// ReadCSV reads secrets out of a file another manager wrote.
//
// The header says which column is which. A row with neither a password
// nor a note in it is passed over: it is a bookmark, not a secret.
func ReadCSV(r io.Reader) ([]Export, error) {
	rows := csv.NewReader(r)
	// Managers differ on how many columns they write per row, and a
	// trailing empty one is common. Let the rows be ragged and read
	// what is there.
	rows.FieldsPerRecord = -1
	all, err := rows.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("secrets: read the file: %w", err)
	}
	if len(all) < 2 {
		return nil, ErrNothingToRead
	}
	at := headerOf(all[0])
	if at["password"] < 0 && at["notes"] < 0 {
		return nil, ErrNothingToRead
	}
	var out []Export
	for _, row := range all[1:] {
		if e, ok := rowOf(at, row); ok {
			out = append(out, e)
		}
	}
	return out, nil
}

// headerOf says which column holds what, or -1 where the file has none.
func headerOf(head []string) map[string]int {
	at := map[string]int{}
	for what := range columns {
		at[what] = -1
	}
	for i, name := range head {
		if i == 0 {
			// Excel writes one in front of the first header, and it is
			// not whitespace, so trimming does not reach it. Left
			// there, the first column matches nothing: a file whose
			// first column is the password is refused outright.
			name = strings.TrimPrefix(name, "\ufeff")
		}
		name = strings.ToLower(strings.TrimSpace(name))
		for what, names := range columns {
			if at[what] < 0 && slices.Contains(names, name) {
				at[what] = i
			}
		}
	}
	return at
}

// rowOf turns one line into a secret, and says whether there was one.
func rowOf(at map[string]int, row []string) (Export, bool) {
	get := func(what string) string {
		i, ok := at[what]
		if !ok || i < 0 || i >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[i])
	}
	password, notes := get("password"), get("notes")
	if Kind(strings.ToLower(get("kind"))) == SSHKey {
		// The key file as it was written, not trimmed: it is the file's
		// bytes. Its passphrase may be empty.
		key := ""
		if i, ok := at["key"]; ok && i >= 0 && i < len(row) {
			key = row[i]
		}
		if strings.TrimSpace(key) == "" {
			return Export{}, false
		}
		e := Export{Item: Item{Name: get("name"), Kind: SSHKey, Notes: notes, Here: strings.EqualFold(get("here"), "yes")},
			Value: password, Key: []byte(key)}
		if e.Name == "" {
			e.Name = "SSH key"
		}
		return e, true
	}
	e := Export{Item: Item{
		Name: get("name"),
		User: get("username"),
		URL:  get("url"),
		Kind: kindOf(get("kind")),
	}}
	// Only where the file says this is a key's passphrase. A row of
	// somebody else's export naming a key file on this machine would
	// otherwise file itself against that key, and the real passphrase
	// for it could not be saved afterwards.
	if e.Kind == Passphrase {
		e.File = get("file")
	}
	// Where it signs in: it is only ever sent to the machines named.
	e.Logins = strings.Fields(get("logins"))
	// Kept on this computer only, as kakel's own export says.
	e.Here = strings.EqualFold(get("here"), "yes")
	switch {
	case e.Kind == Note:
		e.Value = notes
	case e.Kind == Passphrase, password != "":
		e.Value = password
		if e.Kind == "" {
			e.Kind = Password
		}
		// Whatever was written beside it. Most managers let a login
		// carry a note, and dropping it here threw away the part the
		// user typed by hand rather than generated.
		e.Notes = notes
	case notes != "":
		// No password, so what is kept is the note. Every manager has
		// a row like this: a licence, a recovery code, an answer to a
		// security question.
		e.Value, e.Kind = notes, Note
	default:
		// Neither. A bookmark, or a row of somebody's folder names.
		return Export{}, false
	}
	if e.Value == "" {
		return Export{}, false
	}
	if e.Name == "" {
		// A secret needs a name, and a file that gave none still gave
		// something worth keeping. What it is for is the best name
		// there is.
		e.Name = firstOf(e.URL, e.User, string(e.Kind))
	}
	return e, true
}

// kindOf is what a file's kind column means here, and nothing for a
// word this window does not use.
//
// A file is somebody else's and says what it likes. An unknown word
// stored as a kind comes back out of the list as itself and is read by
// everything here as "not a password", which is a row nobody can
// explain.
func kindOf(said string) Kind {
	switch k := Kind(strings.ToLower(strings.TrimSpace(said))); k {
	case Password, Note, Passphrase, SSHKey, NetworkAdminKey, PhoneKey, VaultKey:
		return k
	}
	return ""
}

// OfNetwork reports whether k is a key of the user's network: its admin
// key, a phone's, or a computer's vault key. Each belongs to a network and an ID that a file
// doesn't say, so an import leaves them out. Read in as a password, one
// would open nothing, and show a private key in the list.
func (k Kind) OfNetwork() bool {
	return k == NetworkAdminKey || k == PhoneKey || k == VaultKey
}

// firstOf is the first of these that says anything.
func firstOf(of ...string) string {
	for _, one := range of {
		if one != "" {
			return one
		}
	}
	return "imported"
}

// Import is ImportSecrets in two counts: those put in, and those left as
// they were.
func (v *Vault) Import(in []Export, dup Duplicates) (added, skipped int, err error) {
	r, err := v.ImportSecrets(in, dup)
	return r.Added, r.Skipped, err
}

// Imported says what ImportSecrets did, in numbers.
type Imported struct {
	// Added counts the secrets put in, and Skipped those left as they were.
	Added, Skipped int
	// Refused counts the SSH keys left out as they can't be kept here: not
	// a key kakel reads, or one refused (Vault.Refused).
	Refused int
	// NotKept counts the secrets the file says are kept on this computer
	// only that were left out, as there was nowhere here to keep them:
	// NotKeptWhy says why (ErrHereUnread, or ErrNoHere).
	NotKept    int
	NotKeptWhy error
}

// ImportSecrets puts many secrets in at once, and writes each file once.
//
// One save rather than one per secret: a file of two hundred logins is
// two hundred writes otherwise, and a failure half way through leaves
// half of them in.
//
// The keys of the user's network are left out (Kind.OfNetwork), and are
// in no count.
//
// A password or note the file says is kept on this computer only (kakel's
// own export says so) goes in this computer's own file, and never in the
// vault file, which syncs: where that file can't be written, as it doesn't
// read, it is left out, counted in NotKept, and logged without a name or a
// value. It replaces only an item kept here, and else is a new one kept
// here. Any other replaces the item of the vault file that matches it, and
// never one kept here: where the vault file has none, it is a new item. So
// a kept value is only ever replaced by a row that says it is kept here, and
// an export read back in after the synced item of the same name was removed
// leaves the kept one as it is (#557).
func (v *Vault) ImportSecrets(in []Export, dup Duplicates) (Imported, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	var r Imported
	if v.data == nil {
		return r, ErrLocked
	}
	done, err := v.lockFiles()
	if err != nil {
		return r, err
	}
	defer done()
	v.refresh()
	v.touch()
	was, wasHere := slices.Clone(v.items), cloneHere(v.here)
	undo := func() { v.items, v.here = was, wasHere }
	// hereOK says whether this computer's own file takes what is kept
	// here: asked once, at the first such secret, as one sealed with
	// another data key is set aside then (hereUsable).
	var hereErr error
	asked := false
	hereOK := func() bool {
		if !asked {
			asked, hereErr = true, v.hereUsable()
		}
		return hereErr == nil
	}
	inVault, inHere := false, false
	now := v.now()
	add := func(e Export, here bool) error {
		id, err := newID()
		if err != nil {
			return err
		}
		it := e.Item
		it.Public = ""
		if e.Kind != Passphrase {
			it.File = ""
		}
		it.ID, it.Made, it.Changed, it.Here = id, now, now, false
		if it.Kind == "" {
			it.Kind = Password
		}
		// The same guard as Put: a passphrase for a key the vault
		// already has one for is passed over rather than refused, as the
		// rest of the file is worth having. Keeping both is right for a
		// password and impossible for a key's passphrase: the vault takes
		// one per key file, and two would leave the user unable to say
		// which locks the key.
		if err := v.onlyPassphraseFor(it); err != nil {
			r.Skipped++
			return nil
		}
		in := withPublic(entry{Item: it, Value: e.Value, Key: e.Key})
		if here {
			v.here = append(v.here, hereEntry{entry: in})
			inHere = true
		} else {
			v.items = append(v.items, in)
			inVault = true
		}
		r.Added++
		return nil
	}
	replace := func(it Item, e Export) entry {
		it.User, it.Changed = e.User, now
		// Only where the file says something. A file with no notes
		// column is not a file saying the notes are empty, and nothing
		// on screen shows these, so emptying them is a loss nobody would
		// see: a Chrome export over a KeePassXC import would take the
		// recovery codes with it.
		if e.URL != "" {
			it.URL = e.URL
		}
		if e.Notes != "" {
			it.Notes = e.Notes
		}
		return withPublic(entry{Item: it, Value: e.Value, Key: e.Key})
	}
	for _, e := range in {
		if strings.TrimSpace(e.Name) == "" || e.Kind.OfNetwork() {
			continue
		}
		if e.Kind == SSHKey {
			// A key kakel reads, and may keep: its public key is read
			// from the file, never from the row.
			pk, err := KeyPublic(e.Key, e.Value)
			if err == nil {
				err = v.refused(pk)
			}
			if err != nil {
				r.Refused++
				continue
			}
			e.Public = publicLine(pk)
		} else {
			e.Key = nil
		}
		here := e.Here && (e.Kind == "" || KeptHereKind(e.Kind))
		if here && !hereOK() {
			r.NotKept++
			continue
		}
		at := slices.IndexFunc(v.items, func(held entry) bool { return held.Kind != VaultKey && sameSecret(held.Item, e.Item) })
		h := slices.IndexFunc(v.here, func(held hereEntry) bool { return sameSecret(held.Item, e.Item) })
		if here {
			// Matched with what is kept here alone: a kept value never
			// goes over an item of the vault file.
			at = -1
		} else {
			// Matched with the vault file alone: one kept here by the
			// same name keeps its value.
			h = -1
		}
		switch {
		case at < 0 && h < 0:
			if err := add(e, here); err != nil {
				undo()
				return Imported{}, err
			}
		case dup == SkipThem:
			r.Skipped++
		case dup == ReplaceThem && h >= 0:
			// Kept on this computer only: replaced there, and kept here.
			next, err := v.changed(v.here[h].entry, replace(v.here[h].Item, e))
			if err != nil {
				undo()
				return Imported{}, err
			}
			v.here[h].entry = next
			inHere = true
			r.Added++
		case dup == ReplaceThem:
			next, err := v.changed(v.items[at], replace(v.items[at].Item, e))
			if err != nil {
				undo()
				return Imported{}, err
			}
			v.items[at] = next
			inVault = true
			r.Added++
		default:
			// Reading this window's own export back in with the answer it
			// offers first comes through here.
			if err := add(e, here); err != nil {
				undo()
				return Imported{}, err
			}
		}
	}
	if r.NotKept > 0 {
		r.NotKeptWhy = hereErr
		log.Printf("secrets: an import left out %d secrets kept on this computer only, as they can't be kept here: %v", r.NotKept, hereErr)
	}
	if r.Added == 0 {
		undo()
		return Imported{Skipped: r.Skipped, Refused: r.Refused, NotKept: r.NotKept, NotKeptWhy: r.NotKeptWhy}, nil
	}
	if inHere {
		if err := v.saveHere(); err != nil {
			undo()
			return Imported{}, err
		}
	}
	if inVault {
		if err := v.save(); err != nil {
			undo()
			if inHere {
				if err := v.saveHere(); err != nil {
					log.Printf("secrets: write the secrets kept on this computer only: %v", err)
				}
			}
			return Imported{}, err
		}
	}
	v.noteHere()
	return r, nil
}

// sameSecret reports whether an imported secret is one the vault
// already holds: the same name, for the same thing, of the same kind.
//
// Not the value. A password that has been changed at one end and not
// the other is the same secret with a new value, which is exactly what
// Replace is for.
func sameSecret(held, coming Item) bool {
	kind := coming.Kind
	if kind == "" {
		kind = Password
	}
	if !strings.EqualFold(held.Name, coming.Name) ||
		!strings.EqualFold(held.User, coming.User) || held.Kind != kind {
		return false
	}
	if kind == SSHKey {
		// The same key: one by the same name with another key is another.
		return held.Public == coming.Public
	}
	if kind == Passphrase {
		// And the key it opens. A passphrase is named after the file it
		// belongs to and carries no user, so two machines that each made
		// the key this window offers by default hold items that match on
		// everything else -- and Replace then put one machine's
		// passphrase over the other's, for a key it does not open. That
		// key is then locked with something that exists nowhere: the
		// vault was the only record and nothing was ever on screen.
		return held.File == coming.File
	}
	return true
}
