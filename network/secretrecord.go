package network

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/marrasen/kakel/internal/sealbox"
)

// A synced password or note is one record of kind secret
// (review/secrets-versions.md). Inside the network's seal its body is sealed
// again with the secrets key (secrets.go), so a server and a locked laptop,
// which have the data key, read nothing of it. Inside that is one version of
// the item: its own ID, the IDs of the versions it was made from (its line),
// who made it and when, and the item, or that it was removed.

// KindSecret is a synced password or note. It is a shared kind: only a laptop
// or desktop writes one.
const KindSecret = "secret"

// Limits of a synced secret.
const (
	// MostSecretLine is how many earlier versions a version names.
	MostSecretLine = 64
	// MostSecretValue is the largest value, and notes, that are synced. A
	// larger one stays on its computer.
	MostSecretValue = 60 << 10
	// mostSecretPlain is the largest version, padded, that is opened. With the
	// fields a newer kakel adds, as a history (#517), it may be larger than one
	// value.
	mostSecretPlain = 192 << 10
	// mostChangePlain is the same of the list of what removed computers
	// could read (secretchange.go). Its box is base64 in the record's body,
	// and the record's data base64 again in the box a hub gets: so the hub's
	// most (relay.MostRecordBytes, 256 KiB) is some 16/9 of this, and a
	// little more. The most items, each ticked off once, fit.
	mostChangePlain = 128 << 10
	// MostSecrets is how many synced secrets a network has, deleted ones
	// counted. A new one past it stays on its computer.
	MostSecrets = 5000
	// MostSecretName is the longest name, and MostSecretLogin the longest
	// place to sign in, in bytes.
	MostSecretName  = 1024
	MostSecretLogin = 1024
	// mostSecretFrom is the longest name of the computer that made a version.
	mostSecretFrom = 256
	// MostSecretKey is the largest key file of an SSH key that is synced. A
	// larger one stays on its computer.
	MostSecretKey = 32 << 10
)

// KindSSHKey is the kind of a synced SSH key: its key file and passphrase.
const KindSSHKey = "ssh-key"

// Errors of a synced secret.
var (
	// ErrSecretWaits says that a secret is sealed with a secrets key newer than
	// any this kakel holds: it waits for the key.
	ErrSecretWaits = errors.New("network: the secret is sealed with a newer key than this kakel holds")
	// ErrSecretJunk says that a secret doesn't open with a key this kakel
	// holds, or isn't one.
	ErrSecretJunk = errors.New("network: the secret doesn't open")
)

// SecretItem is a synced item, as its version has it. Kind is the vault's
// kind: password, note or ssh-key, and kinds of a newer kakel's. Made and
// Changed are Unix milliseconds.
//
// Fields this kakel doesn't know are kept in Unknown and go on with every copy
// made of it.
type SecretItem struct {
	Kind   string   `json:"kind"`
	Name   string   `json:"name"`
	User   string   `json:"user,omitempty"`
	Value  string   `json:"value,omitempty"`
	URL    string   `json:"url,omitempty"`
	Notes  string   `json:"notes,omitempty"`
	Logins []string `json:"logins,omitempty"`
	// Key is an SSH key's private key file, byte for byte as it was on disk,
	// locked with Value, its passphrase (#516). The two are one value.
	Key     []byte `json:"key,omitempty"`
	Made    int64  `json:"made,omitzero"`
	Changed int64  `json:"changed,omitzero"`
	// Unknown holds the fields a newer kakel wrote that this one does not know.
	Unknown jsontext.Value `json:",embed"`
}

// SecretVersion is one version of a synced item, or a page of its history
// (secrethistory.go): Of names the item's record, N is the page's number, and
// History holds its earlier values.
//
// Fields this kakel doesn't know are kept in Unknown, as on SecretItem.
type SecretVersion struct {
	// V is the version's own ID, and Line the IDs of the versions it was made
	// from, newest first: the last MostSecretLine.
	V    string   `json:"v"`
	Line []string `json:"line,omitempty"`
	// By is the kakel that made it, and From its name then, which an item of
	// its own is named after when two are kept.
	By   string `json:"by"`
	From string `json:"from,omitempty"`
	// At is when it was made, in Unix milliseconds.
	At int64 `json:"at"`
	// Gone says that a click on Remove made it, at GoneAt.
	Gone   bool  `json:"gone,omitzero"`
	GoneAt int64 `json:"goneAt,omitzero"`
	// Joined says that the item isn't removed but joined with another the
	// same, two copies of one SSH key made one (SecretJoined): it is gone, and
	// lives on in the other's record, Into, whose ID is lower than its own,
	// so that a chain of joins always ends. It isn't in Recently deleted.
	Joined bool   `json:"joined,omitzero"`
	Into   string `json:"into,omitempty"`
	// Item is the item, also a removed one, for 30 days. A marker, which
	// stays for good, has none.
	Item *SecretItem `json:"item,omitempty"`
	// Of, N and History are a page's: the record whose history it holds, its
	// number, and its earlier values and tombstones (#517).
	Of      string          `json:"of,omitempty"`
	N       int             `json:"page,omitzero"`
	History []SecretEarlier `json:"history,omitempty"`
	// Change is the list of what removed computers could read, in the record
	// of the list alone (secretchange.go). An empty one is written too, as
	// "{}", or it would read as no list.
	Change *SecretChange `json:"change,omitzero"`
	// Unknown holds the fields a newer kakel wrote that this one does not know.
	Unknown jsontext.Value `json:",embed"`
}

// SecretBody is the body of a record of kind secret: the version, sealed with
// the secrets key of Epoch.
type SecretBody struct {
	Epoch uint64 `json:"epoch"`
	Box   []byte `json:"box"`
}

// Marker says that v is a marker: removed, with nothing left of the item.
func (v SecretVersion) Marker() bool { return v.Gone && v.Item == nil }

// On reports whether v was made from the version with the ID of, or from one
// made from it.
func (v SecretVersion) On(of string) bool { return slices.Contains(v.Line, of) }

// Check reports whether v is well formed.
func (v SecretVersion) Check() error {
	bad := func(why string) error { return fmt.Errorf("%w: %s", ErrMalformed, why) }
	switch {
	case !ValidID(v.V):
		return bad("version ID")
	case len(v.Line) > MostSecretLine:
		return bad("line")
	case !ValidID(v.By):
		return bad("maker")
	case v.At <= 0 || v.GoneAt < 0:
		return bad("time")
	case len(v.From) > mostSecretFrom || !utf8.ValidString(v.From):
		return bad("name")
	case v.Change != nil:
		return v.checkChange()
	case v.Page():
		return v.checkPage()
	case v.N != 0 || len(v.History) > 0:
		return bad("history on an item")
	case v.Item == nil && !v.Gone:
		return bad("no item")
	case !v.Gone && v.GoneAt != 0:
		return bad("removed time")
	case v.Joined && (!v.Gone || v.Item != nil || !ValidID(v.Into)), !v.Joined && v.Into != "":
		return bad("joined")
	}
	for _, id := range v.Line {
		if !ValidID(id) || id == v.V {
			return bad("line")
		}
	}
	if v.Item != nil {
		return v.Item.Check()
	}
	return nil
}

// Check reports whether it is an item a version can hold.
func (it SecretItem) Check() error {
	bad := func(why string) error { return fmt.Errorf("%w: %s", ErrMalformed, why) }
	switch {
	case it.Kind == "" || len(it.Kind) > 64:
		return bad("kind")
	case it.Name == "" || len(it.Name) > MostSecretName:
		return bad("item name")
	case !utf8.ValidString(it.Name + it.User + it.Value + it.URL + it.Notes + it.Kind):
		return bad("text")
	case it.Kind == KindSSHKey && (len(it.Key) == 0 || len(it.Key) > MostSecretKey):
		return bad("key file")
	case (it.Kind == "password" || it.Kind == "note") && len(it.Key) > 0:
		// A key on a kind that has none: a kind this kakel doesn't know
		// may have one, and is passed on as it came.
		return bad("key file on a password or a note")
	}
	for _, l := range it.Logins {
		if l == "" || len(l) > MostSecretLogin || !utf8.ValidString(l) {
			return bad("place to sign in")
		}
	}
	return nil
}

// ErrSecretTooLarge says that a version is too large to be sealed.
var ErrSecretTooLarge = fmt.Errorf("%w: the secret is too large to sync", ErrMalformed)

// Fits reports whether v is well formed and small enough to be sealed.
func (v SecretVersion) Fits() error {
	if err := v.Check(); err != nil {
		return err
	}
	raw, err := jsonv2.Marshal(v)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	n := len(raw)
	clear(raw)
	if secretPad(n) > v.most() {
		return ErrSecretTooLarge
	}
	return nil
}

// SecretItemFits reports whether it can be synced: whether every version made
// of it fits, with the longest line, and named after the computer with the
// longest name, as when two are kept (SecretNamedAfter).
func SecretItemFits(it SecretItem) error {
	if err := it.Check(); err != nil {
		return err
	}
	id := strings.Repeat("0", 2*idLen)
	v := SecretVersion{V: id, Line: slices.Repeat([]string{strings.Repeat("1", 2*idLen)}, MostSecretLine), By: id,
		From: strings.Repeat("x", mostSecretFrom), At: 1, Item: &it}
	return v.Fits()
}

// SecretNamedAfter is name, named after the computer called from: "GitHub
// (robin-laptop)". A name that would be too long with it is cut, so that the
// whole fits.
func SecretNamedAfter(name, from string) string {
	from = cutUTF8(from, mostSecretFrom)
	end := " (" + from + ")"
	if strings.HasSuffix(name, end) {
		return name
	}
	return cutUTF8(name, MostSecretName-len(end)) + end
}

// cutUTF8 is s, cut to at most n bytes, not in a character.
func cutUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// SameSecret reports whether a and b say the same: the same item, every field
// of it, and whether it is removed. Not who made it, when, or from what.
func SameSecret(a, b SecretVersion) bool {
	if a.Gone != b.Gone || (a.Item == nil) != (b.Item == nil) {
		return false
	}
	if a.Item == nil {
		return true
	}
	return sameItem(*a.Item, *b.Item)
}

// sameItem reports whether a and b are the same item, but for when it was made
// and changed.
func sameItem(a, b SecretItem) bool {
	a.Made, a.Changed, b.Made, b.Changed = 0, 0, 0, 0
	return sameJSON(a, b)
}

// SameSecretVersion reports whether a and b are the same version, in every
// field.
func SameSecretVersion(a, b SecretVersion) bool { return sameJSON(a, b) }

// NewSecretID is a random ID for a version or a synced item.
func NewSecretID() string { return NewID() }

// madeID is an ID made from parts, the same on every kakel.
func madeID(what string, parts ...string) string {
	h := sha256.New()
	h.Write([]byte("kakel-network-secret-id-v1\x00" + what))
	for _, p := range parts {
		h.Write(binary.BigEndian.AppendUint32(nil, uint32(len(p))))
		h.Write([]byte(p))
	}
	return hex.EncodeToString(h.Sum(nil)[:idLen])
}

// secretExtra is what the secrets box authenticates: the network, the
// record's ID, the epoch and the purpose. Not the revision: a version keeps
// its box as it goes up over a copy that won't open.
func secretExtra(network, id string, epoch uint64) []byte {
	b := slices.Concat([]byte("kakel-network-secret-v1\x00"), []byte(network), []byte{0}, []byte(id), []byte{0})
	return binary.BigEndian.AppendUint64(b, epoch)
}

// secretPad is the size a version of n bytes is padded to, with the four
// bytes that say n: 256 bytes, 1, 4, 16 or 64 KiB, then the next 64 KiB.
func secretPad(n int) int {
	n += 4
	for _, s := range []int{256, 1 << 10, 4 << 10, 16 << 10, 64 << 10} {
		if n <= s {
			return s
		}
	}
	return (n + 64<<10 - 1) / (64 << 10) * (64 << 10)
}

// SealSecret seals v as the body of the record id of network, with key, the
// secrets key that is newest.
func SealSecret(network, id string, v SecretVersion, key NumberedKey) (json.RawMessage, error) {
	if err := v.Check(); err != nil {
		return nil, err
	}
	if !ValidID(id) {
		return nil, ErrMalformed
	}
	raw, err := jsonv2.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("network: encode the secret: %w", err)
	}
	size := secretPad(len(raw))
	if size > v.most() {
		return nil, fmt.Errorf("%w: the secret is too large to sync", ErrMalformed)
	}
	plain := make([]byte, size)
	binary.BigEndian.PutUint32(plain, uint32(len(raw)))
	copy(plain[4:], raw)
	clear(raw)
	nonce, box, err := sealbox.Seal(key.Key.derive("kakel-network-secret-v1"), plain, secretExtra(network, id, key.Epoch))
	clear(plain)
	if err != nil {
		return nil, fmt.Errorf("network: seal the secret: %w", err)
	}
	return jsonv2.Marshal(SecretBody{Epoch: key.Epoch, Box: append(nonce, box...)})
}

// SecretEpoch is the epoch of the secrets key that body is sealed with.
func SecretEpoch(body json.RawMessage) (uint64, error) {
	var b SecretBody
	if err := decodeStrict(body, &b); err != nil {
		return 0, ErrSecretJunk
	}
	return b.Epoch, nil
}

// OpenSecret opens body, of the record id of network, with the keys of ring.
// It fails with ErrSecretWaits when the body is sealed with a key above every
// one that ring has, and with ErrSecretJunk when it doesn't open otherwise.
func OpenSecret(network, id string, body json.RawMessage, ring SecretsRing) (SecretVersion, uint64, error) {
	var b SecretBody
	if len(body) > maxSigned || decodeStrict(body, &b) != nil || b.Epoch == 0 || len(b.Box) < 24+16 {
		return SecretVersion{}, 0, ErrSecretJunk
	}
	top := uint64(0)
	for _, k := range ring {
		top = max(top, k.Epoch)
	}
	for _, k := range ring.Of(b.Epoch) {
		plain, err := sealbox.Open(k.derive("kakel-network-secret-v1"), b.Box[:24], b.Box[24:], secretExtra(network, id, b.Epoch))
		if err != nil {
			continue
		}
		v, err := readSecret(plain)
		clear(plain)
		if err != nil {
			return SecretVersion{}, b.Epoch, err
		}
		return v, b.Epoch, nil
	}
	if b.Epoch > top {
		return SecretVersion{}, b.Epoch, ErrSecretWaits
	}
	return SecretVersion{}, b.Epoch, ErrSecretJunk
}

// readSecret reads a version, padded.
func readSecret(plain []byte) (SecretVersion, error) {
	if len(plain) < 4 || len(plain) > mostChangePlain {
		return SecretVersion{}, ErrSecretJunk
	}
	n := binary.BigEndian.Uint32(plain)
	if uint64(n) > uint64(len(plain)-4) {
		return SecretVersion{}, ErrSecretJunk
	}
	var v SecretVersion
	if err := decodeStrict(plain[4:4+n], &v); err != nil {
		return SecretVersion{}, ErrSecretJunk
	}
	if err := v.Check(); err != nil || len(plain) > v.most() {
		return SecretVersion{}, ErrSecretJunk
	}
	return v, nil
}

// most is the largest v may be, padded.
func (v SecretVersion) most() int {
	if v.Change != nil {
		return mostChangePlain
	}
	return mostSecretPlain
}
