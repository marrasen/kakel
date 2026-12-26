package network

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/internal/sealbox"
)

// Record kinds this kakel knows. Shared kinds are written by admin
// devices and have no owner. Own kinds belong to one device, named as
// the record's Owner, and only it writes them; their IDs start with the
// owner's IDPrefix (see NewOwnID). Kinds this kakel does not know are
// kept and passed on untouched.
const (
	KindMachine = "machine" // shared
	KindFolder  = "folder"  // shared
	KindHostKey = "hostkey" // shared
	// KindAuthKeys is the network's one list of the public keys put on
	// the shared machines, and the server kakels ticked for each (#356).
	KindAuthKeys = "authkeys" // shared
	// KindPhone is a phone's name and the kakel whose vault keeps its
	// WireGuard key, under the phone's ID (network/phones.go).
	KindPhone = "phone" // shared
	// KindPhoneSettings is the network's one record of the relays new
	// phone addresses are carried by.
	KindPhoneSettings = "phoneSettings" // shared
	// KindSheet is the network's one record of what its newest recovery
	// sheet says (SheetRecord).
	KindSheet = "sheet" // shared
	// KindSecret, a synced password or note, is shared too (secretrecord.go).

	KindDevice        = "device"         // own: the device's name and details
	KindDeviceMachine = "device-machine" // own: a machine only that device reaches
	KindLentKey       = "lent-key"       // own
	KindPort          = "port"           // own
)

func sharedKind(k string) bool {
	return k == KindMachine || k == KindFolder || k == KindHostKey || k == KindAuthKeys ||
		k == KindPhone || k == KindPhoneSettings || k == KindSheet || k == KindSecret || k == KindPhoneUnlock
}

func ownKind(k string) bool {
	return k == KindDevice || k == KindDeviceMachine || k == KindLentKey || k == KindPort || k == KindPhoneLock
}

// Record errors.
var (
	ErrMoved         = errors.New("network: the record is not the one its envelope names")
	ErrUnknownWriter = errors.New("network: the record's writer is not in the roster")
	ErrNotAllowed    = errors.New("network: the writer may not write this record")
)

// Record is one item of shared config, in the clear.
type Record struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Revision uint64 `json:"revision"`
	// Writer is the device that wrote this revision and signs it.
	Writer string `json:"writer"`
	// Owner is the device an own kind belongs to, and empty for a
	// shared kind.
	Owner string `json:"owner,omitempty"`
	// Time is when the revision was written, in Unix milliseconds. It
	// breaks a tie between two writes of one revision.
	Time int64 `json:"time"`
	// Deleted marks a record that was removed. The marker is kept, so a
	// kakel that was away cannot bring the record back with an older
	// edit.
	Deleted bool `json:"deleted,omitzero"`
	// Body is the kind's own JSON, kept as it came.
	Body json.RawMessage `json:"body,omitempty"`
	// Unknown holds the fields a newer kakel wrote that this one does
	// not know. They are signed on when an admin takes the record over.
	Unknown jsontext.Value `json:",embed"`
}

// NewOwnID returns a random ID for a record owned by a device. It starts
// with the owner's IDPrefix, so no device can name its own record with
// an ID another device's record has.
func NewOwnID(owner string) string {
	return IDPrefix(owner) + NewID()[:2*idLen-len(IDPrefix(owner))]
}

// ownIDFits reports whether a record's ID starts with its owner's
// IDPrefix.
func ownIDFits(r Record) bool { return strings.HasPrefix(r.ID, IDPrefix(r.Owner)) }

// SignedRecord is a record in the clear, its bytes exactly as signed,
// and the writer's signature.
type SignedRecord struct {
	Data []byte `json:"data"`
	Sig  []byte `json:"sig"`
}

// Sealed is a record as the relay stores it: what it may see, the
// signed record sealed with the data key of an epoch, and the sealer's
// signature over all of it.
//
// The sealer is the device that sealed the record: its writer, or an
// admin device sealing it again under a new epoch or taking it over.
// The relay checks the sealer's signature (CheckSealed), so a device
// can push only records it may seal, and none can jam another's record
// with junk at a high revision.
type Sealed struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Revision uint64 `json:"revision"`
	Epoch    uint64 `json:"epoch"`
	Nonce    []byte `json:"nonce"`
	Box      []byte `json:"box"`
	Sealer   string `json:"sealer"`
	Sig      []byte `json:"sig"`
}

// ErrSealer says the device that sealed a record may not seal it. It is
// an ErrNotAllowed.
var ErrSealer = fmt.Errorf("%w: the record's sealer may not seal it", ErrNotAllowed)

// Newer reports whether a is a later edit than b: a higher revision,
// then a later time, then the greater writer ID, so every kakel picks
// the same one.
func Newer(a, b Record) bool {
	if a.Revision != b.Revision {
		return a.Revision > b.Revision
	}
	if a.Time != b.Time {
		return a.Time > b.Time
	}
	return a.Writer > b.Writer
}

// LaterEdit reports whether a wins a clash with b: two kakels edited
// one record apart, each on the copy it held. The edit made later in
// time wins, by its signed edit time; then the higher revision; then
// the greater writer ID, so every kakel picks the same one. Revision
// order (Newer) is for copies that follow one another; this is only for
// settling a clash, where a kakel that saved three times in a row must
// not beat one edit made after them.
func LaterEdit(a, b Record) bool {
	if a.Time != b.Time {
		return a.Time > b.Time
	}
	if a.Revision != b.Revision {
		return a.Revision > b.Revision
	}
	return a.Writer > b.Writer
}

// SignRecord signs a record with the writer's device key.
func SignRecord(network string, r Record, key ed25519.PrivateKey) (SignedRecord, error) {
	if err := r.check(); err != nil {
		return SignedRecord{}, err
	}
	data, err := jsonv2.Marshal(r)
	if err != nil {
		return SignedRecord{}, fmt.Errorf("network: encode the record: %w", err)
	}
	sig, err := sign(key, domainRecord, network, data)
	if err != nil {
		return SignedRecord{}, err
	}
	return SignedRecord{Data: data, Sig: sig}, nil
}

// sealExtra is what the seal authenticates beside the box: the record's
// place, so it cannot be moved to another ID, kind, revision or epoch.
func sealExtra(network string, s Sealed) []byte {
	b := slices.Concat([]byte("kakel-network-sealed-v1\x00"), []byte(network), []byte{0},
		[]byte(s.ID), []byte{0}, []byte(s.Kind), []byte{0})
	b = binary.BigEndian.AppendUint64(b, s.Revision)
	return binary.BigEndian.AppendUint64(b, s.Epoch)
}

// sealedSigned is what a sealer signs: the record's place and a hash of
// its nonce and box.
func sealedSigned(s Sealed) []byte {
	sum := sha256.Sum256(slices.Concat(s.Nonce, s.Box))
	b := slices.Concat([]byte(s.ID), []byte{0}, []byte(s.Kind), []byte{0})
	b = binary.BigEndian.AppendUint64(b, s.Revision)
	b = binary.BigEndian.AppendUint64(b, s.Epoch)
	return append(b, sum[:]...)
}

// Seal seals a signed record with key, the data key of the roster's
// epoch, and refuses a key that does not match the roster's check.
// sealer is the device sealing it, in the roster, and sealerKey its
// device key, which signs the sealed record. Sealing one again under a
// new epoch keeps the writer's signature as it was; the admin device
// sealing it again signs the outside. An admin device seals every
// record again that way, own records of other devices too (see
// CheckSealed).
func Seal(ro *Roster, sr SignedRecord, key DataKey, sealer string, sealerKey ed25519.PrivateKey) (Sealed, error) {
	if !key.matches(ro.KeyCheck) {
		return Sealed{}, ErrKeyCheck
	}
	d, ok := ro.Device(sealer)
	if !ok {
		return Sealed{}, ErrUnknownWriter
	}
	if len(sealerKey) != ed25519.PrivateKeySize || !d.DeviceKey.Equal(sealerKey.Public()) {
		return Sealed{}, errors.New("network: the device key does not match the sealer")
	}
	r, err := decodeRecord(sr.Data)
	if err != nil {
		return Sealed{}, err
	}
	plain, err := jsonv2.Marshal(sr)
	if err != nil {
		return Sealed{}, fmt.Errorf("network: encode the record: %w", err)
	}
	s := Sealed{ID: r.ID, Kind: r.Kind, Revision: r.Revision, Epoch: ro.Epoch}
	s.Nonce, s.Box, err = sealbox.Seal(key[:], plain, sealExtra(ro.Network, s))
	if err != nil {
		return Sealed{}, fmt.Errorf("network: seal the record: %w", err)
	}
	s.Sealer = sealer
	if s.Sig, err = sign(sealerKey, domainSealed, ro.Network, sealedSigned(s)); err != nil {
		return Sealed{}, err
	}
	return s, nil
}

// CheckSealed reports whether s was sealed by a device that may seal
// it. It needs no data key, so the relay checks it on every record
// pushed, and OpenRecord checks it too.
//
//   - The sealer is a device in r and signed s.
//   - A shared kind is sealed by an admin device.
//   - An own kind is sealed by the device whose IDPrefix the ID starts
//     with, or by an admin device, which seals every record again under
//     a new epoch. The record inside stays signed by its writer, so an
//     admin carries it but can't change it.
//   - A kind this kakel does not know may be shared or owned, so it is
//     sealed by an admin device or by the device whose IDPrefix the ID
//     starts with. Either way no server can seal a record whose ID is
//     another device's.
func CheckSealed(r *Roster, s Sealed) error {
	if !ValidID(s.ID) || !ValidID(s.Sealer) || s.Kind == "" || len(s.Kind) > 64 {
		return ErrMalformed
	}
	d, ok := r.Device(s.Sealer)
	if !ok {
		return ErrUnknownWriter
	}
	if err := verify(d.DeviceKey, domainSealed, r.Network, sealedSigned(s), s.Sig); err != nil {
		return err
	}
	admin := d.Role == RoleAdmin
	prefix := s.ID[:idLen]
	mine := IDPrefix(s.Sealer) == prefix
	switch {
	case sharedKind(s.Kind):
		if admin {
			return nil
		}
	case ownKind(s.Kind):
		// An admin seals a device's own records too: after a removal it
		// seals every record again under the new epoch. The record
		// inside stays signed by its owner, so this lets an admin carry
		// a device's record, not change it.
		if mine || admin {
			return nil
		}
	default:
		if mine || admin {
			return nil
		}
	}
	return ErrSealer
}

// Unseal opens a sealed record without checking who signed it. It is
// for sealing a record again under a new epoch; anything that uses a
// record opens it with OpenRecord.
func Unseal(network string, s Sealed, keys Keyring) (SignedRecord, Record, error) {
	key, ok := keys[s.Epoch]
	if !ok {
		return SignedRecord{}, Record{}, ErrNoKey
	}
	if len(s.Box) > maxSigned {
		return SignedRecord{}, Record{}, ErrMalformed
	}
	plain, err := sealbox.Open(key[:], s.Nonce, s.Box, sealExtra(network, s))
	if err != nil {
		return SignedRecord{}, Record{}, ErrNoKey
	}
	var sr SignedRecord
	if err := decodeStrict(plain, &sr); err != nil {
		return SignedRecord{}, Record{}, err
	}
	r, err := decodeRecord(sr.Data)
	if err != nil {
		return SignedRecord{}, Record{}, err
	}
	if r.ID != s.ID || r.Kind != s.Kind || r.Revision != s.Revision {
		return SignedRecord{}, Record{}, ErrMoved
	}
	return sr, r, nil
}

// OpenRecord opens a sealed record and checks it may be used: its
// sealer may seal it (CheckSealed), the seal holds for its ID, kind,
// revision and epoch, the writer is a device in the roster and signed
// it, and the writer may write it.
//
// prev is the copy held of the same record, nil when none is. It is
// what stops one device from taking over another's record. OpenRecord
// does not say whether the record is newer than prev; Newer and
// Heads.Check do.
func OpenRecord(r *Roster, keys Keyring, prev *Record, s Sealed) (Record, error) {
	if err := CheckSealed(r, s); err != nil {
		return Record{}, err
	}
	sr, rec, err := Unseal(r.Network, s, keys)
	if err != nil {
		return Record{}, err
	}
	d, ok := r.Device(rec.Writer)
	if !ok {
		return Record{}, ErrUnknownWriter
	}
	if err := verify(d.DeviceKey, domainRecord, r.Network, sr.Data, sr.Sig); err != nil {
		return Record{}, err
	}
	if err := Allowed(r, prev, rec); err != nil {
		return Record{}, err
	}
	return rec, nil
}

// Allowed reports whether next's writer may write it, over prev when
// one is held.
//
//   - A record with no owner is shared: only an admin device writes it.
//   - A record with an owner is written by that device, or by an admin
//     device once the owner has left the roster, to delete it or take
//     it over.
//   - An owner changes only by an admin device, and only from no owner
//     or from one that has left the roster.
//   - An owned record's ID starts with its owner's IDPrefix, so a device
//     cannot claim an ID another device's record has, even on a kakel
//     that does not hold that record yet.
//
// A kind this kakel knows must also have an owner exactly when it is an
// own kind.
func Allowed(r *Roster, prev *Record, next Record) error {
	if _, ok := r.Device(next.Writer); !ok {
		return ErrUnknownWriter
	}
	admin := r.isAdminDevice(next.Writer)
	gone := func(owner string) bool {
		_, ok := r.Device(owner)
		return !ok
	}
	switch {
	case sharedKind(next.Kind) && next.Owner != "",
		ownKind(next.Kind) && next.Owner == "":
		return fmt.Errorf("%w: the owner does not suit the kind", ErrMalformed)
	case next.Owner != "" && !ownIDFits(next):
		return fmt.Errorf("%w: the ID is not its owner's", ErrNotAllowed)
	case next.Owner == "" && !admin:
		return ErrNotAllowed
	case next.Owner != "" && next.Writer != next.Owner && !(admin && gone(next.Owner)):
		return ErrNotAllowed
	}
	if prev == nil {
		return nil
	}
	if prev.ID != next.ID || prev.Kind != next.Kind {
		return ErrMoved
	}
	if prev.Owner != next.Owner && !(admin && (prev.Owner == "" || gone(prev.Owner))) {
		return ErrNotAllowed
	}
	return nil
}

// decodeRecord reads and checks a record's signed bytes.
func decodeRecord(data []byte) (Record, error) {
	if len(data) == 0 || len(data) > maxSigned {
		return Record{}, ErrMalformed
	}
	var r Record
	if err := decodeStrict(data, &r); err != nil {
		return Record{}, err
	}
	return r, r.check()
}

// check reports whether a record is well formed.
func (r Record) check() error {
	bad := func(why string) error { return fmt.Errorf("%w: %s", ErrMalformed, why) }
	switch {
	case !ValidID(r.ID):
		return bad("record ID")
	case r.Kind == "" || len(r.Kind) > 64:
		return bad("kind")
	case r.Revision == 0 || r.Revision > MaxRevision:
		return bad("revision")
	case !ValidID(r.Writer):
		return bad("writer")
	case r.Owner != "" && !ValidID(r.Owner):
		return bad("owner")
	case r.Deleted && len(r.Body) != 0 && string(r.Body) != "null":
		return bad("a deleted record has a body")
	case len(r.Body) != 0 && !json.Valid(r.Body):
		return bad("body")
	}
	return nil
}

// TakeOver re-signs, under an admin device, each record the removed
// device wrote last, one revision up. OpenRecord refuses a record whose
// writer has left the roster, so without this a removed device's
// records, the shared machines it added among them, would be lost with
// it.
//
// Call it in the same step as the removal: r is the roster without the
// device, held the records this kakel holds, admin and key the device
// doing the removal. Seal what it returns under r's epoch, and sign a
// new head naming the new revisions. Records others wrote last are left
// out. An own record of the removed device keeps its owner, so it stays
// that device's until an admin deletes it or gives it to another.
//
// heads are the heads this kakel holds, the removed device's among
// them. TakeOver refuses with ErrSyncFirst when held is behind them: a
// record the removed device wrote last that is not held, or one held
// at a lower revision than a head names. Re-signing a stale copy one
// revision up would tie with the newer edit, and could drop it.
func TakeOver(r *Roster, removed string, held []Record, heads Heads, admin string, key ed25519.PrivateKey, now time.Time) ([]SignedRecord, error) {
	if _, ok := r.Device(removed); ok {
		return nil, errors.New("network: the device to take over from is still in the roster")
	}
	d, ok := r.Device(admin)
	if !ok || d.Role != RoleAdmin {
		return nil, ErrNotAllowed
	}
	if len(key) != ed25519.PrivateKeySize || !d.DeviceKey.Equal(key.Public()) {
		return nil, errors.New("network: the device key does not match the admin device")
	}
	if err := behind(r, removed, held, heads); err != nil {
		return nil, err
	}
	var out []SignedRecord
	for _, old := range held {
		if old.Writer != removed {
			continue
		}
		if old.Revision >= MaxRevision {
			return nil, fmt.Errorf("%w: record %s has no revision left", ErrMalformed, old.ID)
		}
		next := old
		next.Revision++
		next.Writer = admin
		next.Time = now.UnixMilli()
		next.Body = slices.Clone(old.Body)
		next.Unknown = slices.Clone(old.Unknown)
		if err := Allowed(r, &old, next); err != nil {
			return nil, fmt.Errorf("network: take over record %s: %w", old.ID, err)
		}
		sr, err := SignRecord(r.Network, next, key)
		if err != nil {
			return nil, err
		}
		out = append(out, sr)
	}
	return out, nil
}

// ErrSyncFirst says the records held are behind the heads held: fetch
// the newer copies from the relay first.
var ErrSyncFirst = errors.New("network: a newer copy of a record is on the hub; sync before taking over")

// behind reports ErrSyncFirst when held holds a record removed wrote
// last at a lower revision than a head names. The heads that count for
// a record are removed's own and those of writers that may write it in
// r, as in Heads.Check.
//
// removed's head counts only for records that are held. A record it
// names that nobody holds can't be opened once removed has left the
// roster, and a stolen device can name made-up records there, so it
// does not stop the take-over: TakeOverMissing lists them, to say so.
func behind(r *Roster, removed string, held []Record, heads Heads) error {
	have := map[string]uint64{}
	for _, rec := range held {
		have[rec.ID] = max(have[rec.ID], rec.Revision)
	}
	if h, ok := heads[removed]; ok {
		for id, rev := range h.Revisions {
			got, ok := have[id]
			if ok && rev > got {
				return fmt.Errorf("%w: %s wrote revision %d of %s", ErrSyncFirst, removed, rev, id)
			}
		}
	}
	for _, rec := range held {
		if rec.Writer != removed {
			continue
		}
		for _, h := range heads {
			rev := h.Revisions[rec.ID]
			if rev <= rec.Revision || h.Writer == removed {
				continue
			}
			probe := rec
			probe.Writer = h.Writer
			if Allowed(r, nil, probe) != nil {
				continue
			}
			return fmt.Errorf("%w: %s wrote revision %d of %s", ErrSyncFirst, h.Writer, rev, rec.ID)
		}
	}
	return nil
}

// TakeOverMissing lists the records removed's head names that held
// lacks. TakeOver goes ahead without them: fetch them from the relay
// first if it has them, and say that the rest are lost. A stolen device
// can name records that never existed, so the list is only a warning.
func TakeOverMissing(removed string, held []Record, heads Heads) []string {
	h, ok := heads[removed]
	if !ok {
		return nil
	}
	have := map[string]bool{}
	for _, rec := range held {
		have[rec.ID] = true
	}
	var out []string
	for id := range h.Revisions {
		if !have[id] {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}
