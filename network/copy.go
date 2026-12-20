package network

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hpke"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// Copy is all that a recovery takes beside the recovery code, as any kakel of
// the network holds it (review/network-from-nothing-plan.md, "Everything is
// lost"): the signed start, and what is sealed. Nobody opens the records
// without the code.
type Copy struct {
	// Rosters are the versions held, in order, with the one the code vouched
	// for among them, and Vouch is that.
	Rosters []SignedRoster `json:"rosters"`
	Vouch   RecoveryVouch  `json:"vouch"`
	// Keys are the data keys by epoch, each wrapped for the code.
	Keys    map[uint64][]byte `json:"keys"`
	Heads   []SignedHead      `json:"heads,omitempty"`
	Records []Sealed          `json:"records,omitempty"`
	// Heard is when the kakel that holds the copy heard of each version, in
	// Unix seconds, where it did as that was handed on. Only its word stands
	// behind that, and it is only shown.
	Heard map[uint64]int64 `json:"heard,omitempty"`
}

// ErrNotThisCode says that the copy is of a network, or of a time, whose
// recovery code is another.
var ErrNotThisCode = errors.New("network: the recovery code given isn't the one this was made for")

// Open checks the copy's roster versions with the recovery code, the only
// thing trusted: the newest is returned, and those from the vouched one on.
// ErrCodeReplaced says that the copy shows a newer code, and ErrNotThisCode
// that it has nothing to do with this one.
func (c Copy) Open(code RecoveryCode) (*Roster, []SignedRoster, error) {
	at := slices.IndexFunc(c.Rosters, func(sr SignedRoster) bool {
		v, err := sr.Version()
		return err == nil && v == c.Vouch.Version
	})
	if at < 0 {
		return nil, nil, ErrNotThisCode
	}
	r, err := Recover(c.Rosters[at:], c.Vouch.Sig, code)
	if errors.Is(err, ErrUntrusted) {
		err = ErrNotThisCode
	}
	return r, c.Rosters[at:], err
}

// Replaces reports whether sr is a roster version that c itself signed, and that
// names another recovery code: the proof that c was replaced. Nobody can make
// one without c, whatever other keys they have (Verify).
func (c RecoveryCode) Replaces(sr SignedRoster) bool {
	pub := c.AdminKey().Public().(ed25519.PublicKey)
	if !bytes.Equal(sr.Signer, pub) {
		return false
	}
	r, err := sr.open()
	return err == nil && !r.IsRecoveryKey(pub)
}

// ErrTooMany says that what was sent has more in it than any network has.
var ErrTooMany = errors.New("network: there is more in it than any network has")

// UnmarshalCopy reads b, a copy of the network as JSON or something with one in
// it, into v. The lists in it may have most entries together, counted before
// any is read: an empty record is three bytes there, and a hundred in memory.
func UnmarshalCopy(b []byte, v any, most int) error {
	d := jsontext.NewDecoder(bytes.NewReader(b))
	if t, err := d.ReadToken(); err != nil || t.Kind() != jsontext.KindBeginObject {
		return ErrMalformed
	}
	n := 0
	for d.PeekKind() != jsontext.KindEndObject {
		if _, err := d.ReadToken(); err != nil {
			return ErrMalformed
		}
		k := d.PeekKind()
		if k != jsontext.KindBeginArray && k != jsontext.KindBeginObject {
			if err := d.SkipValue(); err != nil {
				return ErrMalformed
			}
			continue
		}
		if _, err := d.ReadToken(); err != nil {
			return ErrMalformed
		}
		for d.PeekKind() != jsontext.KindEndArray && d.PeekKind() != jsontext.KindEndObject {
			if k == jsontext.KindBeginObject {
				// Its name.
				if _, err := d.ReadToken(); err != nil {
					return ErrMalformed
				}
			}
			if err := d.SkipValue(); err != nil {
				return ErrMalformed
			}
			if n++; n > most {
				return ErrTooMany
			}
		}
		if _, err := d.ReadToken(); err != nil {
			return ErrMalformed
		}
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	return nil
}

// Sum names what the copy holds, but for its keys, which are wrapped anew
// each time.
func (c Copy) Sum() []byte {
	h := sha256.New()
	put := func(b []byte) {
		h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(b))))
		h.Write(b)
	}
	for _, sr := range c.Rosters {
		put(sr.Data)
	}
	for _, e := range slices.Sorted(maps.Keys(c.Keys)) {
		put(binary.BigEndian.AppendUint64(nil, e))
	}
	sigs := make([][]byte, 0, len(c.Heads)+len(c.Records))
	for _, sh := range c.Heads {
		sigs = append(sigs, sh.Sig)
	}
	for _, sl := range c.Records {
		sigs = append(sigs, sl.Sig)
	}
	slices.SortFunc(sigs, bytes.Compare)
	for _, s := range sigs {
		put(s)
	}
	return h.Sum(nil)
}

// Backup is what a backup file holds.
type Backup struct {
	Copy
	// Name is what the network is called, and Made when the file was.
	Name string    `json:"name"`
	Made time.Time `json:"made"`
}

// A backup file is a line that says what it is, which code opens it, and the
// rest, sealed with HPKE for that code's box key. So whoever finds it learns
// nothing of the network, not even who is in it.
const backupMark = "kakel backup 1 "

// MostBackup is how large a backup file may be, and MostInBackup how many
// roster versions, keys, heads and records it may hold together: well over what
// a hub lets a network have.
const (
	MostBackup   = 256 << 20
	MostInBackup = 100_000
)

// What is wrong with a backup file.
var (
	ErrNoBackup = errors.New("network: that is not a backup file of kakel, or it is damaged")
	// ErrNewerBackup says a newer kakel wrote it.
	ErrNewerBackup = errors.New("network: a newer kakel wrote that backup file")
)

// backupID names the box key pub in a backup file, with nothing given away.
func backupID(pub []byte) string {
	sum := sha256.Sum256(append([]byte("kakel-network-backup-id-v1\x00"), pub...))
	return strings.ToLower(recoveryEncoding.EncodeToString(sum[:10]))
}

// Seal writes the backup file, for the recovery box key to, a roster's
// RecoveryBoxKey.
func (b Backup) Seal(to []byte) ([]byte, error) {
	pub, err := ecdh.X25519().NewPublicKey(to)
	if err != nil {
		return nil, fmt.Errorf("network: the recovery box key: %w", err)
	}
	pk, err := hpke.NewDHKEMPublicKey(pub)
	if err != nil {
		return nil, fmt.Errorf("network: the recovery box key: %w", err)
	}
	plain, err := json.Marshal(b)
	if err != nil {
		return nil, fmt.Errorf("network: write the backup: %w", err)
	}
	mark := backupMark + backupID(to) + "\n"
	box, err := hpke.Seal(pk, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), []byte(mark), plain)
	if err != nil {
		return nil, fmt.Errorf("network: seal the backup: %w", err)
	}
	return append([]byte(mark), box...), nil
}

// IsBackup reports whether file looks like a backup file, of any version.
func IsBackup(file []byte) bool { return bytes.HasPrefix(file, []byte("kakel backup ")) }

// BackupFits reports whether code is the one that opens file. It is
// ErrNotThisCode when another does.
func BackupFits(file []byte, code RecoveryCode) error {
	_, err := openBackupMark(file, code)
	return err
}

// openBackupMark checks file's first line, and returns its length.
func openBackupMark(file []byte, code RecoveryCode) (int, error) {
	if !IsBackup(file) {
		return 0, ErrNoBackup
	}
	if !bytes.HasPrefix(file, []byte(backupMark)) {
		return 0, ErrNewerBackup
	}
	end := bytes.IndexByte(file[:min(len(file), 128)], '\n')
	if end < 0 {
		return 0, ErrNoBackup
	}
	if string(file[len(backupMark):end]) != backupID(code.BoxKey().PublicKey().Bytes()) {
		return 0, ErrNotThisCode
	}
	return end + 1, nil
}

// OpenBackup opens a backup file with the code. What is in it is checked as
// any copy is (Copy.Open).
func OpenBackup(file []byte, code RecoveryCode) (Backup, error) {
	var b Backup
	n, err := openBackupMark(file, code)
	if err != nil {
		return b, err
	}
	sk, err := hpke.NewDHKEMPrivateKey(code.BoxKey())
	if err != nil {
		return b, err
	}
	plain, err := hpke.Open(sk, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), file[:n], file[n:])
	if err != nil {
		return b, ErrNoBackup
	}
	if err := UnmarshalCopy(plain, &b, MostInBackup); err != nil {
		return Backup{}, ErrNoBackup
	}
	return b, nil
}
