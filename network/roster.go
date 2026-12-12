package network

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// Format is the roster format this kakel writes and reads. A roster of
// a higher format needs a newer kakel.
const Format = 1

// Roster errors. Each says why a version was refused.
var (
	ErrNewerFormat  = errors.New("network: the roster needs a newer kakel")
	ErrOtherNetwork = errors.New("network: the roster is for another network")
	ErrRosterOld    = errors.New("network: the roster is not newer than the one held")
	ErrRosterGap    = errors.New("network: the roster skips a version")
	ErrRosterFork   = errors.New("network: the roster does not follow the one held")
	ErrNotAdmin     = errors.New("network: the roster is not signed by an admin of the version before")
	ErrUntrusted    = errors.New("network: the roster is not the one the invite or code names")
)

// Role says what a device may do.
type Role string

// The roles. A role this kakel does not know grants nothing.
const (
	// RoleAdmin is a laptop or desktop. It may write shared config.
	RoleAdmin Role = "admin"
	// RoleServer is a headless kakel. It writes only its own records.
	RoleServer Role = "server"
)

// Device is one kakel in the roster. Its name is not here: names go in
// sealed records, so the relay never learns them.
type Device struct {
	ID   string `json:"id"`
	Role Role   `json:"role"`
	// DeviceKey says "I am this device" to the relay and to your other
	// kakels.
	DeviceKey ed25519.PublicKey `json:"deviceKey"`
	// HostKey is the device's network host key, pinned so it is reached
	// without a fingerprint question.
	HostKey ed25519.PublicKey `json:"hostKey"`
	// BoxKey is the public half of an X25519 key that the data key is
	// wrapped for.
	BoxKey []byte `json:"boxKey"`
}

// Fingerprint names the device key the way ssh names keys, for the
// approve dialog to show beside what the joining kakel shows.
func (d Device) Fingerprint() string {
	sum := sha256.Sum256(d.DeviceKey)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// Relay is a network relay and the SHA-256 of its certificate.
type Relay struct {
	Address string `json:"address"`
	Pin     []byte `json:"pin"`
}

// Roster is one version of the list of your kakels.
//
// Change one by taking Next of the version held, editing the copy and
// signing it with Sign.
type Roster struct {
	Format  int    `json:"format"`
	Network string `json:"network"`
	Version uint64 `json:"version"`
	// Prev is the Hash of the version before. Version 1 has none.
	Prev    []byte   `json:"prev,omitempty"`
	Devices []Device `json:"devices"`
	// Admins are the keys that may sign the next version.
	Admins []ed25519.PublicKey `json:"admins"`
	// RecoveryBoxKey is the box key the recovery code derives, so the
	// data key can be wrapped for it at every epoch.
	RecoveryBoxKey []byte  `json:"recoveryBoxKey,omitempty"`
	Relays         []Relay `json:"relays"`

	hash []byte
}

// SignedRoster is a roster version as it travels and is stored: its
// bytes exactly as signed, the admin key that signed them, and the
// signature.
type SignedRoster struct {
	Data   []byte            `json:"data"`
	Signer ed25519.PublicKey `json:"signer"`
	Sig    []byte            `json:"sig"`
}

// Hash is what the next version names as Prev. It is set on a roster
// that was signed or verified, and nil on one being edited.
func (r *Roster) Hash() []byte { return slices.Clone(r.hash) }

// Device finds a device by ID.
func (r *Roster) Device(id string) (Device, bool) {
	for _, d := range r.Devices {
		if d.ID == id {
			return d, true
		}
	}
	return Device{}, false
}

// DeviceByKey finds a device by its device key.
func (r *Roster) DeviceByKey(pub ed25519.PublicKey) (Device, bool) {
	for _, d := range r.Devices {
		if bytes.Equal(d.DeviceKey, pub) {
			return d, true
		}
	}
	return Device{}, false
}

// IsAdminKey reports whether pub may sign the next version.
func (r *Roster) IsAdminKey(pub ed25519.PublicKey) bool {
	return slices.ContainsFunc(r.Admins, func(a ed25519.PublicKey) bool {
		return bytes.Equal(a, pub)
	})
}

// isAdminDevice reports whether the device id is in the roster with the
// admin role.
func (r *Roster) isAdminDevice(id string) bool {
	d, ok := r.Device(id)
	return ok && d.Role == RoleAdmin
}

// Next returns a copy of r to edit into the version after it.
func (r *Roster) Next() Roster {
	n := Roster{
		Format:         Format,
		Network:        r.Network,
		Version:        r.Version + 1,
		Prev:           r.Hash(),
		Devices:        slices.Clone(r.Devices),
		RecoveryBoxKey: slices.Clone(r.RecoveryBoxKey),
		Relays:         slices.Clone(r.Relays),
	}
	for _, a := range r.Admins {
		n.Admins = append(n.Admins, slices.Clone(a))
	}
	return n
}

// Sign signs a roster version with an admin key, and returns it signed
// and as read back, with its Hash set. It checks the roster is well
// formed, not that the key may sign it: that is Verify's job, on every
// kakel that receives it.
func Sign(r Roster, admin ed25519.PrivateKey) (SignedRoster, *Roster, error) {
	r.Format = Format
	if err := r.check(); err != nil {
		return SignedRoster{}, nil, err
	}
	data, err := json.Marshal(r)
	if err != nil {
		return SignedRoster{}, nil, fmt.Errorf("network: encode the roster: %w", err)
	}
	sig, err := sign(admin, domainRoster, "", data)
	if err != nil {
		return SignedRoster{}, nil, err
	}
	s := SignedRoster{
		Data:   data,
		Signer: slices.Clone(admin.Public().(ed25519.PublicKey)),
		Sig:    sig,
	}
	back, err := s.open()
	if err != nil {
		return SignedRoster{}, nil, err
	}
	return s, back, nil
}

// Verify accepts next as the version after cur, or as the first version
// when cur is nil.
//
// A version after cur must be for the same network, exactly one up,
// name cur's hash as Prev, and be signed by one of cur's admin keys. A
// first version must be version 1 and signed by one of its own admin
// keys; whether it is the right network is for the caller to know, by
// Trust or Recover.
func Verify(cur *Roster, next SignedRoster) (*Roster, error) {
	r, err := next.open()
	if err != nil {
		return nil, err
	}
	if cur == nil {
		if r.Version != 1 {
			return nil, ErrRosterGap
		}
		if !r.IsAdminKey(next.Signer) {
			return nil, ErrNotAdmin
		}
		return r, nil
	}
	switch {
	case r.Network != cur.Network:
		return nil, ErrOtherNetwork
	case r.Version <= cur.Version:
		return nil, ErrRosterOld
	case r.Version != cur.Version+1:
		return nil, ErrRosterGap
	case !bytes.Equal(r.Prev, cur.hash):
		return nil, ErrRosterFork
	case !cur.IsAdminKey(next.Signer):
		return nil, ErrNotAdmin
	}
	return r, nil
}

// Advance verifies a run of versions after cur, in order, and returns
// the last. It stops at the first that fails.
func Advance(cur *Roster, chain []SignedRoster) (*Roster, error) {
	for _, s := range chain {
		next, err := Verify(cur, s)
		if err != nil {
			return nil, fmt.Errorf("network: roster version after %d: %w", versionOf(cur), err)
		}
		cur = next
	}
	return cur, nil
}

func versionOf(r *Roster) uint64 {
	if r == nil {
		return 0
	}
	return r.Version
}

// Trust accepts a roster whose hash an invite carries, as the first
// roster a joining kakel holds. Later versions come through Verify.
func Trust(s SignedRoster, hash []byte) (*Roster, error) {
	r, err := s.open()
	if err != nil {
		return nil, err
	}
	if len(hash) == 0 || !bytes.Equal(r.hash, hash) {
		return nil, ErrUntrusted
	}
	return r, nil
}

// Recover takes the roster a relay offers to a fresh kakel holding only
// the recovery code. chain starts at the version the code vouched for
// (see RecoveryCode.Vouch) and runs on in order; vouch is that
// signature. The code's admin key is the only thing the kakel trusts,
// and it is public, so a roster merely listing it proves nothing: the
// vouch, over that version's hash, does.
func Recover(chain []SignedRoster, vouch []byte, code RecoveryCode) (*Roster, error) {
	if len(chain) == 0 {
		return nil, ErrUntrusted
	}
	first, err := chain[0].open()
	if err != nil {
		return nil, err
	}
	admin := code.AdminKey().Public().(ed25519.PublicKey)
	if verify(admin, domainVouch, first.Network, first.hash, vouch) != nil || !first.IsAdminKey(admin) {
		return nil, ErrUntrusted
	}
	return Advance(first, chain[1:])
}

// open checks the signature and the shape of a signed roster. It does
// not say whether the signer may sign it.
func (s SignedRoster) open() (*Roster, error) {
	if len(s.Data) == 0 || len(s.Data) > maxSigned {
		return nil, ErrMalformed
	}
	if err := verify(s.Signer, domainRoster, "", s.Data, s.Sig); err != nil {
		return nil, err
	}
	var r Roster
	if err := json.Unmarshal(s.Data, &r); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	if r.Format > Format {
		return nil, ErrNewerFormat
	}
	if err := r.check(); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(s.Data)
	r.hash = sum[:]
	return &r, nil
}

// check reports whether a roster is well formed.
func (r *Roster) check() error {
	bad := func(why string) error { return fmt.Errorf("%w: %s", ErrMalformed, why) }
	switch {
	case r.Format != Format:
		return bad("unknown format")
	case !ValidID(r.Network):
		return bad("network ID")
	case r.Version == 0:
		return bad("version 0")
	case r.Version == 1 && len(r.Prev) != 0:
		return bad("version 1 names a version before it")
	case r.Version > 1 && len(r.Prev) != sha256.Size:
		return bad("no hash of the version before")
	case len(r.Admins) == 0:
		return bad("no admin key")
	case len(r.RecoveryBoxKey) != 0 && len(r.RecoveryBoxKey) != 32:
		return bad("recovery box key")
	}
	for i, a := range r.Admins {
		if len(a) != ed25519.PublicKeySize {
			return bad("admin key")
		}
		for _, b := range r.Admins[:i] {
			if bytes.Equal(a, b) {
				return bad("admin key twice")
			}
		}
	}
	for i, d := range r.Devices {
		switch {
		case !ValidID(d.ID):
			return bad("device ID")
		case d.Role == "":
			return bad("device role")
		case len(d.DeviceKey) != ed25519.PublicKeySize:
			return bad("device key")
		case len(d.HostKey) != ed25519.PublicKeySize:
			return bad("host key")
		case len(d.BoxKey) != 32:
			return bad("box key")
		}
		for _, e := range r.Devices[:i] {
			if e.ID == d.ID || bytes.Equal(e.DeviceKey, d.DeviceKey) {
				return bad("device twice")
			}
		}
	}
	for _, rl := range r.Relays {
		if rl.Address == "" || len(rl.Pin) != sha256.Size {
			return bad("relay")
		}
	}
	return nil
}
