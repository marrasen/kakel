package netmember

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/network"
)

// Lent keys (#357). A kakel left on, such as a desktop, lends some of
// its SSH keys to the user's other kakels, so they sign in with them
// while every laptop is closed. It lists their public keys in one
// lent-key record of its own, which only it may write, so the others
// know whom to ask for which key. How each key is lent, asking each time
// or not, is kept by the lending kakel in its own network folder
// (lend.json), never taken from a record: a record is only a list of
// public keys, and nothing in it makes the lending kakel sign.

// LendMode is how a kakel lends one of its keys.
type LendMode string

// The ways a key is lent.
const (
	// LendOff lends it to nobody.
	LendOff LendMode = ""
	// LendAsk asks the user each time another kakel wants it to sign.
	LendAsk LendMode = "ask"
	// LendFree signs for the user's other kakels without asking.
	LendFree LendMode = "free"
)

// LentKey is one key a kakel lends: its public key, as authorized_keys
// writes one, with its comment.
type LentKey struct {
	Key string `json:"key"`
}

// LentBody is a lent-key record's body: the keys a kakel lends.
type LentBody struct {
	Keys []LentKey `json:"keys"`
}

// Limits on what a kakel lends.
const (
	// MostLent is the most keys one kakel lends.
	MostLent = 32
	// mostLentLine is the longest a lent key's line may be: an RSA key
	// of 16384 bits with a long comment is well under it.
	mostLentLine = 4 << 10
)

// Public is the key's public key, and the error why it doesn't read.
func (k LentKey) Public() (ssh.PublicKey, string, error) {
	if len(k.Key) > mostLentLine {
		return nil, "", errors.New("a lent key's line is too long")
	}
	pk, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(k.Key))
	if err != nil {
		return nil, "", fmt.Errorf("a lent key doesn't read: %w", err)
	}
	if _, cert := pk.(*ssh.Certificate); cert {
		return nil, "", errors.New("a lent key is a certificate")
	}
	return pk, comment, nil
}

// CheckLent checks a list of lent keys: each a public key, no two the
// same, and not too many.
func CheckLent(keys []LentKey) error {
	if len(keys) > MostLent {
		return fmt.Errorf("a kakel lends %d keys at most", MostLent)
	}
	seen := map[string]bool{}
	for _, k := range keys {
		pk, _, err := k.Public()
		if err != nil {
			return err
		}
		print := ssh.FingerprintSHA256(pk)
		if seen[print] {
			return fmt.Errorf("the key %s is lent twice", print)
		}
		seen[print] = true
	}
	return nil
}

// lentRecords opens the lent-key records the local copy holds, and
// passes each to each.
func (m *Member) lentRecords(each func(rec network.Record, keys []LentKey)) error {
	r, err := m.Roster()
	if err != nil {
		return err
	}
	ring, err := m.Store.Keyring(m.Keys.Box)
	if err != nil {
		return err
	}
	recs, err := m.Store.Records()
	if err != nil {
		return err
	}
	for _, s := range recs {
		if s.Kind != network.KindLentKey {
			continue
		}
		rec, err := network.OpenRecord(r, ring, nil, s)
		if err != nil {
			continue
		}
		var b LentBody
		if !rec.Deleted && json.Unmarshal(rec.Body, &b) != nil {
			continue
		}
		each(rec, b.Keys)
	}
	return nil
}

// OwnLent are the keys this kakel lends, as its own lent-key record in
// the local copy says.
func (m *Member) OwnLent() ([]LentKey, error) {
	var out []LentKey
	err := m.lentRecords(func(rec network.Record, keys []LentKey) {
		if rec.Owner == m.Info.Device && !rec.Deleted {
			out = keys
		}
	})
	return out, err
}

// ownLentRecord is the ID of this kakel's lent-key record, "" for none.
func (m *Member) ownLentRecord() (id string, deleted bool, err error) {
	err = m.lentRecords(func(rec network.Record, _ []LentKey) {
		if rec.Owner == m.Info.Device {
			id, deleted = rec.ID, rec.Deleted
		}
	})
	return id, deleted, err
}

// LendKeys makes keys the keys this kakel lends: its lent-key record is
// written, or marked deleted for none, when it says something else now.
// It reports whether it wrote. The edit waits in the outbox for the
// next sync.
func (m *Member) LendKeys(keys []LentKey) (bool, error) {
	if err := CheckLent(keys); err != nil {
		return false, err
	}
	now, err := m.OwnLent()
	if err != nil {
		return false, err
	}
	if slices.Equal(now, keys) || len(now) == 0 && len(keys) == 0 {
		return false, nil
	}
	id, deleted, err := m.ownLentRecord()
	if err != nil {
		return false, err
	}
	if id == "" {
		if len(keys) == 0 {
			return false, nil
		}
		id = network.NewOwnID(m.Info.Device)
	}
	if len(keys) == 0 {
		if deleted {
			return false, nil
		}
		_, err = m.Write(id, network.KindLentKey, m.Info.Device, nil, true)
		return err == nil, err
	}
	body, err := json.Marshal(LentBody{Keys: keys})
	if err != nil {
		return false, err
	}
	_, err = m.Write(id, network.KindLentKey, m.Info.Device, body, false)
	return err == nil, err
}

// Lent are the keys the other kakels of the roster lend, by device ID,
// as their lent-key records in the local copy say. Only a laptop or
// desktop lends: a server kakel's record lends nothing, so a stolen
// server can't list the user's key as its own and take the sign-ins
// meant for it. A record whose owner left the roster lends nothing, and
// neither does one that doesn't check.
func (m *Member) Lent() map[string][]LentKey {
	out := map[string][]LentKey{}
	r, err := m.Roster()
	if err != nil {
		return out
	}
	_ = m.lentRecords(func(rec network.Record, keys []LentKey) {
		if rec.Deleted || rec.Owner == m.Info.Device || CheckLent(keys) != nil {
			return
		}
		if d, in := r.Device(rec.Owner); in && d.Role == network.RoleAdmin && len(keys) > 0 {
			out[rec.Owner] = keys
		}
	})
	return out
}

// lendFile keeps, in the network's folder, how this kakel lends each of
// its keys.
const lendFile = "lend.json"

// LendChoice is how this kakel lends one of its keys: Line is the key's
// public key with its comment, as the record lists it.
type LendChoice struct {
	Line string   `json:"line"`
	Mode LendMode `json:"mode"`
}

// LendChoices are how this kakel lends its keys, by fingerprint. Keys
// lent to nobody are not kept.
func (m *Member) LendChoices() map[string]LendChoice {
	out := map[string]LendChoice{}
	raw, err := os.ReadFile(filepath.Join(m.Dir, lendFile))
	if err != nil {
		return out
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]LendChoice{}
	}
	for print, c := range out {
		pk, _, err := LentKey{Key: c.Line}.Public()
		if err != nil || ssh.FingerprintSHA256(pk) != print || c.Mode != LendAsk && c.Mode != LendFree {
			delete(out, print)
		}
	}
	return out
}

// SetLendChoice keeps how this kakel lends the key line, and writes its
// lent-key record to list the keys it lends now.
func (m *Member) SetLendChoice(line string, mode LendMode) error {
	if mode != LendOff && mode != LendAsk && mode != LendFree {
		return fmt.Errorf("%q is no way to lend a key", mode)
	}
	pk, _, err := LentKey{Key: line}.Public()
	if err != nil {
		return err
	}
	print := ssh.FingerprintSHA256(pk)
	all := m.LendChoices()
	if mode == LendOff {
		delete(all, print)
	} else {
		all[print] = LendChoice{Line: strings.TrimSpace(line), Mode: mode}
	}
	if len(all) > MostLent {
		return fmt.Errorf("a kakel lends %d keys at most", MostLent)
	}
	raw, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	if err := writeWhole(filepath.Join(m.Dir, lendFile), raw); err != nil {
		return err
	}
	keys := make([]LentKey, 0, len(all))
	for _, c := range all {
		keys = append(keys, LentKey{Key: c.Line})
	}
	slices.SortFunc(keys, func(x, y LentKey) int { return strings.Compare(x.Key, y.Key) })
	_, err = m.LendKeys(keys)
	return err
}
